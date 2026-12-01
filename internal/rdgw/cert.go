package rdgw

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/neutrospec/cuttle/internal/config"
	"github.com/neutrospec/cuttle/internal/sysx"
)

// Certificate settings of design 0013 D7.
const (
	// Validity is the generated certificate's validity, the most that
	// macOS accepts for a TLS server certificate.
	Validity = 825 * 24 * time.Hour
	// Backdate is how long before its creation the certificate's
	// validity starts.
	Backdate = time.Hour
	// ExpiryWarning is how long before not_after the expiry warnings
	// start.
	ExpiryWarning = 30 * 24 * time.Hour
	keyBits       = 2048
	// CertFile and KeyFile are the store's files.
	CertFile = "cert.pem"
	KeyFile  = "key.pem"
	// maxPEM bounds each file that Load reads.
	maxPEM = 256 << 10
)

// ErrNoCertificate is wrapped by Load's error when the store holds neither
// file.
var ErrNoCertificate = errors.New("no RD Gateway certificate")

// CertStore holds the certificate pair under $XDG_DATA_HOME/cuttle/
// rd-gateway, or %LOCALAPPDATA%\cuttle\rd-gateway on Windows: cert.pem and
// key.pem (PKCS #8), both private to the user in a private directory
// (design 0013 D7).
type CertStore struct {
	Dir string
	// check checks the open key file; nil is sysx.CheckFile. Tests
	// replace it, as for the admin password file.
	check func(*os.File, sysx.Rule) (sysx.Problem, error)
}

// CertPath and KeyPath return the files' paths.
func (s *CertStore) CertPath() string { return filepath.Join(s.Dir, CertFile) }
func (s *CertStore) KeyPath() string  { return filepath.Join(s.Dir, KeyFile) }

// Exists reports whether the store holds either file, so that serve
// creates a pair only when none exists and never replaces a broken one.
func (s *CertStore) Exists() (bool, error) {
	for _, p := range []string{s.CertPath(), s.KeyPath()} {
		_, err := os.Lstat(p)
		if err == nil {
			return true, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
	}
	return false, nil
}

// Create writes a new self-signed certificate for names and its key
// (design 0013 D7): RSA 2048 signed with SHA-256, basic constraints
// CA:FALSE and key usage digital signature and key encipherment, both
// critical, extended key usage server authentication only, the subject
// alternative names exactly names as DNS names, the common name the first
// name, a random 128-bit serial, NotBefore an hour before now, a validity
// of 825 days, and no CRL distribution point, OCSP, or AIA. The directory
// is created private, and both files are written with the atomic write of
// design 0004 D7, key first, mode 0600. It replaces an existing pair.
func (s *CertStore) Create(names []string, now time.Time, rnd io.Reader) error {
	if len(names) == 0 {
		return errors.New("rd gateway certificate: no names")
	}
	if rnd == nil {
		rnd = rand.Reader
	}
	key, err := rsa.GenerateKey(rnd, keyBits)
	if err != nil {
		return err
	}
	var sn [16]byte
	if _, err := io.ReadFull(rnd, sn[:]); err != nil {
		return err
	}
	sn[0] &= 0x7f
	sn[0] |= 0x40 // never zero, never negative
	notBefore := now.Add(-Backdate).UTC().Truncate(time.Second)
	tmpl := &x509.Certificate{
		SerialNumber:          new(big.Int).SetBytes(sn[:]),
		Subject:               pkix.Name{CommonName: names[0]},
		NotBefore:             notBefore,
		NotAfter:              notBefore.Add(Validity),
		SignatureAlgorithm:    x509.SHA256WithRSA,
		BasicConstraintsValid: true,
		IsCA:                  false,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:              append([]string(nil), names...),
	}
	der, err := x509.CreateCertificate(rnd, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	if err := sysx.MkdirAllPrivate(s.Dir); err != nil {
		return err
	}
	if err := writePrivate(s.KeyPath(), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})); err != nil {
		return fmt.Errorf("write %s: %w", s.KeyPath(), err)
	}
	if err := writePrivate(s.CertPath(), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})); err != nil {
		return fmt.Errorf("write %s: %w", s.CertPath(), err)
	}
	return nil
}

// writePrivate writes data with the atomic write and makes the mode
// exactly 0600, whatever the umask was. A failed sync of the directory
// after the rename is ignored: the file holds data.
func writePrivate(path string, data []byte) error {
	if err := config.WriteAtomic(path, data, config.WriteOptions{}); err != nil && !errors.Is(err, config.ErrNotSynced) {
		return err
	}
	return os.Chmod(path, 0o600)
}

// Load reads and checks the pair (design 0013 D7): the key file must pass
// the private-file check of the admin password file, on darwin mode 0600
// and owned by the user, on Windows the owner-only rule of design 0011
// D5; the certificate file holds the leaf first and any chain after it;
// and the key must match the leaf. It returns the TLS certificate, with
// its leaf parsed, and the leaf.
func (s *CertStore) Load() (tls.Certificate, *x509.Certificate, error) {
	keyPEM, err := s.readKey()
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	certPEM, err := readLimited(s.CertPath())
	if errors.Is(err, fs.ErrNotExist) {
		return tls.Certificate{}, nil, fmt.Errorf("%s is missing", s.CertPath())
	}
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return tls.Certificate{}, nil, fmt.Errorf("the certificate and key in %s do not form a pair: %w", s.Dir, err)
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return tls.Certificate{}, nil, fmt.Errorf("%s: %w", s.CertPath(), err)
	}
	pair.Leaf = leaf
	return pair, leaf, nil
}

// readKey reads the key file after its private-file check, which reads
// the open file itself, so that the check and the content belong to the
// same version.
func (s *CertStore) readKey() ([]byte, error) {
	f, err := os.Open(s.KeyPath())
	if errors.Is(err, fs.ErrNotExist) {
		if ok, _ := s.Exists(); !ok {
			return nil, fmt.Errorf("%w in %s", ErrNoCertificate, s.Dir)
		}
		return nil, fmt.Errorf("%s is missing", s.KeyPath())
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", s.KeyPath())
	}
	check := s.check
	if check == nil {
		check = sysx.CheckFile
	}
	pr, err := check(f, sysx.OwnerOnly)
	switch {
	case err != nil:
		return nil, fmt.Errorf("%s cannot be checked: %w", s.KeyPath(), err)
	case pr.OK():
	case pr.Kind == sysx.WrongMode:
		return nil, fmt.Errorf("the key file %s has mode %04o, not 0600; run chmod 600 %s", s.KeyPath(), pr.Mode, s.KeyPath())
	case pr.Kind == sysx.UnknownOwner:
		return nil, fmt.Errorf("the key file %s has an unknown owner", s.KeyPath())
	case pr.Kind == sysx.ForeignOwner:
		return nil, fmt.Errorf("the key file %s is owned by another user", s.KeyPath())
	case pr.Kind == sysx.PlatformProblem:
		// The Windows rule's finding names the account and an icacls fix
		// (design 0011 D5).
		return nil, fmt.Errorf("the key file %s is not private: %s", s.KeyPath(), pr.Text)
	default:
		return nil, fmt.Errorf("the key file %s cannot be checked: %s", s.KeyPath(), pr.String())
	}
	data, err := io.ReadAll(io.LimitReader(f, maxPEM+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxPEM {
		return nil, fmt.Errorf("%s is too large", s.KeyPath())
	}
	return data, nil
}

func readLimited(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxPEM+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxPEM {
		return nil, fmt.Errorf("%s is too large", path)
	}
	return data, nil
}

// ExportPEM returns the leaf certificate as PEM, for cuttle rd-gateway
// export and the admin download (design 0013 D7).
func ExportPEM(leaf *x509.Certificate) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leaf.Raw})
}

// CertInfo describes the certificate in use for status displays (design
// 0013 D13).
type CertInfo struct {
	// SHA256 is the fingerprint of the leaf, in lower-case hexadecimal.
	SHA256    string
	Names     []string
	NotBefore time.Time
	NotAfter  time.Time
	// Uncovered are the entries of rd_gateway.names that the certificate
	// does not cover; CoversNames reports that there are none.
	Uncovered   []string
	CoversNames bool
}

// Describe returns the information on leaf for the configured names.
func Describe(leaf *x509.Certificate, names []string) CertInfo {
	sum := sha256.Sum256(leaf.Raw)
	info := CertInfo{SHA256: hex.EncodeToString(sum[:]), Names: append([]string{}, leaf.DNSNames...),
		NotBefore: leaf.NotBefore.UTC(), NotAfter: leaf.NotAfter.UTC()}
	info.Uncovered = Uncovered(leaf, names)
	info.CoversNames = len(info.Uncovered) == 0
	return info
}

// Uncovered returns the names that leaf does not cover, judged as a client
// checks a server name, so that an operator's wildcard certificate counts.
func Uncovered(leaf *x509.Certificate, names []string) []string {
	out := []string{}
	for _, n := range names {
		if leaf.VerifyHostname(n) != nil {
			out = append(out, n)
		}
	}
	return out
}

// ExpiryState says whether the certificate expires within ExpiryWarning
// of now ("expires soon"), has expired ("expired"), or neither ("").
func ExpiryState(notAfter, now time.Time) string {
	switch {
	case !now.Before(notAfter):
		return "expired"
	case notAfter.Sub(now) <= ExpiryWarning:
		return "expires soon"
	}
	return ""
}

// Fingerprint groups a hexadecimal fingerprint in pairs with colons, as
// the text form of cuttle status shows it.
func Fingerprint(hexSum string) string {
	var b strings.Builder
	for i := 0; i < len(hexSum); i += 2 {
		if i > 0 {
			b.WriteByte(':')
		}
		b.WriteString(hexSum[i:min(i+2, len(hexSum))])
	}
	return b.String()
}

// InstallCommands are the trust commands that export prints and the guide
// repeats (design 0013 D7); file is the exported file's name.
func InstallCommands(file string) string {
	return "Windows, as the user who runs mstsc:\n" +
		"  certutil -user -addstore Root " + file + "\n" +
		"macOS, as the user who runs Windows App:\n" +
		"  security add-trusted-cert -r trustRoot -p ssl -k ~/Library/Keychains/login.keychain-db " + file + "\n"
}
