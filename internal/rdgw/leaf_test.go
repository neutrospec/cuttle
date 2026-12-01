package rdgw

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/config"
)

// TestCertificateWarnings checks the certificate warnings of design 0013
// D12, which cuttle check and the admin's settings validator share
// (OI-0006 BB-R5): a certificate that covers names gives none; one that
// misses a name of names, expires within 30 days, or has expired gives
// its warning with the key path and the fix; a missing pair gives none,
// since cuttle serve creates one; an unreadable certificate file gives
// one warning; and a configuration without [rd_gateway] gives none.
func TestCertificateWarnings(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	dir := filepath.Join(t.TempDir(), "rd-gateway")
	cfg := &config.Config{RDGateway: &config.RDGateway{Names: []string{"rdg.internal.example"}}}
	if got := CertificateWarnings(cfg, "config.toml", dir, now); got != nil {
		t.Errorf("missing pair: %v", got)
	}
	if _, err := ReadLeaf(dir); !errors.Is(err, ErrNoCertificate) {
		t.Errorf("ReadLeaf of a missing pair: %v", err)
	}
	store := &CertStore{Dir: dir}
	if err := store.Create([]string{"rdg.internal.example"}, now, nil); err != nil {
		t.Fatal(err)
	}
	if got := CertificateWarnings(cfg, "config.toml", dir, now); len(got) != 0 {
		t.Errorf("a good certificate: %v", got)
	}
	if got := CertificateWarnings(&config.Config{}, "config.toml", dir, now); got != nil {
		t.Errorf("without [rd_gateway]: %v", got)
	}
	two := &config.Config{RDGateway: &config.RDGateway{Names: []string{"rdg.internal.example", "rdg.office.example"}}}
	got := CertificateWarnings(two, "config.toml", dir, now)
	if len(got) != 1 || got[0].Key != "rd_gateway.names" || got[0].File != "config.toml" ||
		got[0].Msg != "the RD Gateway certificate does not cover rdg.office.example; run cuttle rd-gateway renew, then install the new certificate on every client" {
		t.Errorf("a missed name: %+v", got)
	}
	soon := now.Add(Validity - Backdate - 10*24*time.Hour)
	if got := CertificateWarnings(cfg, "config.toml", dir, soon); len(got) != 1 || got[0].Key != "rd_gateway" ||
		!strings.HasPrefix(got[0].Msg, "the RD Gateway certificate expires on ") {
		t.Errorf("expires soon: %+v", got)
	}
	if got := CertificateWarnings(cfg, "config.toml", dir, now.Add(Validity)); len(got) != 1 ||
		!strings.HasPrefix(got[0].Msg, "the RD Gateway certificate expired on ") {
		t.Errorf("expired: %+v", got)
	}
	if err := os.WriteFile(store.CertPath(), []byte("not a certificate\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := CertificateWarnings(cfg, "config.toml", dir, now); len(got) != 1 || got[0].Key != "rd_gateway" ||
		!strings.Contains(got[0].Msg, "the RD Gateway certificate cannot be read: ") || !strings.Contains(got[0].Msg, "holds no certificate") {
		t.Errorf("unreadable: %+v", got)
	}
}
