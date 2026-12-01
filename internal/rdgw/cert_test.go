package rdgw

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/asn1"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/sysx"
)

// Extension identifiers that the certificate must have critical, and
// those it must not have (design 0013 D7).
var (
	oidBasicConstraints = asn1.ObjectIdentifier{2, 5, 29, 19}
	oidKeyUsage         = asn1.ObjectIdentifier{2, 5, 29, 15}
	oidCRLDistribution  = asn1.ObjectIdentifier{2, 5, 29, 31}
	oidAIA              = asn1.ObjectIdentifier{1, 3, 6, 1, 5, 5, 7, 1, 1}
)

// TestRDGatewayCertificate checks RG3 (design 0013 D7): a created
// certificate is RSA 2048 with SHA-256, self-signed, CA:FALSE critical,
// key usage digital signature and key encipherment critical, extended key
// usage server authentication only, SANs exactly the names as DNS names,
// the common name the first name, NotBefore one hour before the injected
// now, 825 days of validity, and no CRL, OCSP, or AIA; Go's verifier
// accepts it with itself as the only root for each name. The files are
// private, 0600 in a 0700 directory, and on Windows the private DACLs of
// design 0011 D5; a key readable by the group, or on Windows by Everyone,
// is refused at load, and so is a mismatched pair. Its Windows cases run
// in the Windows CI job (design 0011 D14).
func TestRDGatewayCertificate(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	names := []string{"rdg.cuttle.test", "rdg.office.example"}
	s := &CertStore{Dir: filepath.Join(t.TempDir(), "cuttle", "rd-gateway")}
	if ok, err := s.Exists(); ok || err != nil {
		t.Fatalf("empty store exists: %v, %v", ok, err)
	}
	if _, _, err := s.Load(); !errors.Is(err, ErrNoCertificate) {
		t.Fatalf("empty store: %v", err)
	}
	if err := s.Create(names, now, nil); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.Exists(); !ok {
		t.Fatal("store does not exist after Create")
	}
	pair, leaf, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if pair.Leaf != leaf {
		t.Error("the pair's leaf is not set")
	}
	pub, ok := leaf.PublicKey.(*rsa.PublicKey)
	if !ok || pub.N.BitLen() != 2048 {
		t.Errorf("public key %T", leaf.PublicKey)
	}
	if leaf.SignatureAlgorithm != x509.SHA256WithRSA {
		t.Errorf("signature algorithm %v", leaf.SignatureAlgorithm)
	}
	// CheckSignatureFrom wants a CA parent; the signature is checked
	// with the leaf's own key instead.
	if err := leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature); err != nil {
		t.Errorf("not self-signed: %v", err)
	}
	if leaf.Issuer.String() != leaf.Subject.String() || leaf.Subject.CommonName != names[0] {
		t.Errorf("subject %q, issuer %q", leaf.Subject, leaf.Issuer)
	}
	if !leaf.BasicConstraintsValid || leaf.IsCA {
		t.Errorf("basic constraints valid %v, CA %v", leaf.BasicConstraintsValid, leaf.IsCA)
	}
	if leaf.KeyUsage != x509.KeyUsageDigitalSignature|x509.KeyUsageKeyEncipherment {
		t.Errorf("key usage %b", leaf.KeyUsage)
	}
	if !reflect.DeepEqual(leaf.ExtKeyUsage, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}) || len(leaf.UnknownExtKeyUsage) > 0 {
		t.Errorf("extended key usage %v %v", leaf.ExtKeyUsage, leaf.UnknownExtKeyUsage)
	}
	if !reflect.DeepEqual(leaf.DNSNames, names) || len(leaf.IPAddresses)+len(leaf.URIs)+len(leaf.EmailAddresses) > 0 {
		t.Errorf("SANs %v %v %v %v", leaf.DNSNames, leaf.IPAddresses, leaf.URIs, leaf.EmailAddresses)
	}
	if !leaf.NotBefore.Equal(now.Add(-time.Hour)) {
		t.Errorf("NotBefore %v, want an hour before %v", leaf.NotBefore, now)
	}
	if v := leaf.NotAfter.Sub(leaf.NotBefore); v > 825*24*time.Hour || v < 824*24*time.Hour {
		t.Errorf("validity %v", v)
	}
	if len(leaf.CRLDistributionPoints)+len(leaf.OCSPServer)+len(leaf.IssuingCertificateURL) > 0 {
		t.Error("CRL, OCSP, or AIA present")
	}
	if leaf.SerialNumber.Sign() <= 0 || leaf.SerialNumber.BitLen() > 128 || leaf.SerialNumber.BitLen() < 120 {
		t.Errorf("serial %v", leaf.SerialNumber)
	}
	critical := map[string]bool{}
	for _, e := range leaf.Extensions {
		critical[e.Id.String()] = e.Critical
		if e.Id.Equal(oidCRLDistribution) || e.Id.Equal(oidAIA) {
			t.Errorf("extension %v present", e.Id)
		}
	}
	for _, id := range []asn1.ObjectIdentifier{oidBasicConstraints, oidKeyUsage} {
		if c, ok := critical[id.String()]; !ok || !c {
			t.Errorf("extension %v: present %v, critical %v", id, ok, c)
		}
	}
	roots := x509.NewCertPool()
	roots.AddCert(leaf)
	for _, name := range names {
		if _, err := leaf.Verify(x509.VerifyOptions{DNSName: name, Roots: roots, CurrentTime: now,
			KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err != nil {
			t.Errorf("verify %s: %v", name, err)
		}
	}
	if _, err := leaf.Verify(x509.VerifyOptions{DNSName: "other.cuttle.test", Roots: roots, CurrentTime: now}); err == nil {
		t.Error("verified for a name it does not carry")
	}

	// The files are private: 0600 in a 0700 directory on darwin, the
	// private DACLs on Windows.
	for _, p := range []string{s.CertPath(), s.KeyPath()} {
		if pr, err := sysx.CheckPath(p, sysx.OwnerOnly); err != nil || !pr.OK() {
			t.Errorf("%s: %+v, %v", p, pr, err)
		}
		if runtime.GOOS != "windows" {
			if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o600 {
				t.Errorf("%s mode %v", p, fi.Mode())
			}
		}
	}
	if pr, err := sysx.CheckPath(s.Dir, sysx.PrivateDir); err != nil || !pr.OK() {
		t.Errorf("directory: %+v, %v", pr, err)
	}

	// Describe and the expiry states.
	info := Describe(leaf, []string{"rdg.cuttle.test"})
	if !info.CoversNames || len(info.SHA256) != 64 || !reflect.DeepEqual(info.Names, names) || !info.NotAfter.Equal(leaf.NotAfter) {
		t.Errorf("info %+v", info)
	}
	if info := Describe(leaf, []string{"rdg.cuttle.test", "new.cuttle.test"}); info.CoversNames || !reflect.DeepEqual(info.Uncovered, []string{"new.cuttle.test"}) {
		t.Errorf("uncovered %+v", info)
	}
	for _, c := range []struct {
		at   time.Time
		want string
	}{
		{now, ""},
		{leaf.NotAfter.Add(-31 * 24 * time.Hour), ""},
		{leaf.NotAfter.Add(-29 * 24 * time.Hour), "expires soon"},
		{leaf.NotAfter, "expired"},
	} {
		if got := ExpiryState(leaf.NotAfter, c.at); got != c.want {
			t.Errorf("at %v: %q, want %q", c.at, got, c.want)
		}
	}
	if got := Fingerprint("3f9a01"); got != "3f:9a:01" {
		t.Errorf("fingerprint %q", got)
	}

	// A mismatched pair is refused.
	other := &CertStore{Dir: filepath.Join(t.TempDir(), "other")}
	if err := other.Create(names, now, nil); err != nil {
		t.Fatal(err)
	}
	cert, _ := os.ReadFile(other.CertPath())
	mixed := &CertStore{Dir: t.TempDir()}
	keyData, _ := os.ReadFile(s.KeyPath())
	if err := writePrivate(mixed.KeyPath(), keyData); err != nil {
		t.Fatal(err)
	}
	if err := writePrivate(mixed.CertPath(), cert); err != nil {
		t.Fatal(err)
	}
	if _, _, err := mixed.Load(); err == nil || !strings.Contains(err.Error(), "do not form a pair") {
		t.Errorf("mismatched pair: %v", err)
	}
	// A missing certificate with its key is an error of its own.
	if err := os.Remove(mixed.CertPath()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := mixed.Load(); err == nil || errors.Is(err, ErrNoCertificate) || !strings.Contains(err.Error(), "missing") {
		t.Errorf("missing certificate: %v", err)
	}

	// The Windows decision refuses the key with its finding; on a host
	// other than Windows no descriptor can be read (sysx.WindowsOnly).
	if sysx.Host() != sysx.Windows {
		win := &CertStore{Dir: s.Dir, check: func(f *os.File, r sysx.Rule) (sysx.Problem, error) {
			return sysx.CheckFileFor(sysx.Windows, f, r)
		}}
		if _, _, err := win.Load(); err == nil || !strings.Contains(err.Error(), "is not private: "+sysx.WindowsOnly) {
			t.Errorf("Windows decision: %v", err)
		}
	}

	// A key that another account can read is refused at load: readable by
	// the group on darwin, by Everyone on Windows.
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("icacls", s.KeyPath(), "/grant", "*S-1-1-0:(R)").CombinedOutput(); err != nil {
			t.Fatalf("icacls: %v: %s", err, out)
		}
		if _, _, err := s.Load(); err == nil || !strings.Contains(err.Error(), "S-1-1-0") || !strings.Contains(err.Error(), "icacls") {
			t.Errorf("key readable by Everyone: %v", err)
		}
	} else {
		if err := os.Chmod(s.KeyPath(), 0o640); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.Load(); err == nil || !strings.Contains(err.Error(), "has mode 0640, not 0600") {
			t.Errorf("key readable by the group: %v", err)
		}
	}
	// Create replaces the pair and makes the key private again.
	if err := s.Create([]string{"rdg.cuttle.test"}, now, nil); err != nil {
		t.Fatal(err)
	}
	if _, leaf2, err := s.Load(); err != nil || leaf2.SerialNumber.Cmp(leaf.SerialNumber) == 0 {
		t.Errorf("renewed pair: %v", err)
	}
}
