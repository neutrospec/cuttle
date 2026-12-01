package rdgw

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/neutrospec/cuttle/internal/config"
)

// ReadLeaf reads the certificate file of the store in dir and returns its
// first certificate, the leaf, for cuttle rd-gateway cert and export, the
// certificate warnings, and the admin download (design 0013 D7, D14). It
// reads only the public certificate, never the key.
func ReadLeaf(dir string) (*x509.Certificate, error) {
	s := &CertStore{Dir: dir}
	data, err := readLimited(s.CertPath())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w in %s; cuttle serve creates one when [rd_gateway] is configured, or run cuttle rd-gateway renew", ErrNoCertificate, dir)
	}
	if err != nil {
		return nil, err
	}
	for {
		var b *pem.Block
		b, data = pem.Decode(data)
		if b == nil {
			return nil, fmt.Errorf("%s holds no certificate", s.CertPath())
		}
		if b.Type == "CERTIFICATE" {
			leaf, err := x509.ParseCertificate(b.Bytes)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", s.CertPath(), err)
			}
			return leaf, nil
		}
	}
}

// CertificateWarnings reports, from the files of design 0013 D7 in dir, a
// certificate that does not cover rd_gateway.names, expires within
// ExpiryWarning, or has expired, as the warnings of cuttle check and of
// the admin's settings validator (D12, OI-0006 BB-R5). A missing
// certificate is no warning: cuttle serve creates one. cfgPath names the
// file in the issues.
func CertificateWarnings(cfg *config.Config, cfgPath, dir string, now time.Time) []config.Issue {
	if cfg == nil || cfg.RDGateway == nil || dir == "" {
		return nil
	}
	leaf, err := ReadLeaf(dir)
	if err != nil {
		if _, statErr := os.Stat((&CertStore{Dir: dir}).CertPath()); errors.Is(statErr, fs.ErrNotExist) {
			return nil
		}
		return []config.Issue{{File: cfgPath, Key: "rd_gateway", Msg: "the RD Gateway certificate cannot be read: " + err.Error()}}
	}
	const fix = "; run cuttle rd-gateway renew, then install the new certificate on every client"
	var out []config.Issue
	if missing := Uncovered(leaf, cfg.RDGateway.Names); len(missing) > 0 {
		out = append(out, config.Issue{File: cfgPath, Key: "rd_gateway.names",
			Msg: "the RD Gateway certificate does not cover " + strings.Join(missing, ", ") + fix})
	}
	switch ExpiryState(leaf.NotAfter, now) {
	case "expired":
		out = append(out, config.Issue{File: cfgPath, Key: "rd_gateway",
			Msg: "the RD Gateway certificate expired on " + leaf.NotAfter.UTC().Format(time.RFC3339) + fix})
	case "expires soon":
		out = append(out, config.Issue{File: cfgPath, Key: "rd_gateway",
			Msg: "the RD Gateway certificate expires on " + leaf.NotAfter.UTC().Format(time.RFC3339) + fix})
	}
	return out
}
