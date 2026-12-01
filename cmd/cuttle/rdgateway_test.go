package main

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/control"
	"github.com/neutrospec/cuttle/internal/rdgw"
	"github.com/neutrospec/cuttle/internal/testenv"
	"github.com/neutrospec/cuttle/internal/testenv/tsgu"
)

// gatewayExtra is the [rd_gateway] table of the binary tests.
func gatewayExtra(listen string, names ...string) string {
	return fmt.Sprintf("\n[rd_gateway]\nnames = [\"%s\"]\nlisten = %q\n", strings.Join(names, `", "`), listen)
}

// presented returns the SHA-256 fingerprint of the certificate that the RD
// Gateway at addr presents for rdg.cuttle.test.
func presented(t *testing.T, addr string) string {
	t.Helper()
	c, err := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", addr,
		&tls.Config{ServerName: "rdg.cuttle.test", InsecureSkipVerify: true})
	if err != nil {
		t.Fatalf("TLS to the RD Gateway: %v", err)
	}
	defer c.Close()
	sum := sha256.Sum256(c.ConnectionState().PeerCertificates[0].Raw)
	return hex.EncodeToString(sum[:])
}

// certOutput runs cuttle rd-gateway cert --json.
func certOutput(t *testing.T, sb *testenv.Sandbox) certJSON {
	t.Helper()
	r := sb.Run(10*time.Second, "rd-gateway", "cert", "--json")
	if r.Code != 0 {
		t.Fatalf("rd-gateway cert: exit %d: %s", r.Code, r.Stderr)
	}
	var out certJSON
	if err := json.Unmarshal([]byte(r.Stdout), &out); err != nil {
		t.Fatalf("rd-gateway cert --json: %v\n%s", err, r.Stdout)
	}
	return out
}

// TestRDGatewayCLI checks RG13 in a running binary (design 0013 D7, D12,
// D13): cuttle serve with [rd_gateway] and no pair creates one and logs its
// fingerprint, which cuttle rd-gateway cert --json and the listener show;
// export --out writes the PEM with mode 0644 and prints the install
// commands; renew writes a new pair, and the running instance presents it
// from the next handshake after the reload it requested; a certificate
// that misses a name of names gets the warning in cuttle check and
// covers_names false; and a key file readable by the group makes the RD
// Gateway unavailable with the reason while the proxy serves.
func TestRDGatewayCLI(t *testing.T) {
	if testing.Short() {
		t.Skip("binary test")
	}
	sb := testenv.NewSandbox(t, testenv.BuildCuttle(t))
	local, gw := testenv.Port(sb.FreePort()), testenv.Port(sb.FreePort())
	base := serveConfig([]string{local}, gatewayExtra(gw, "rdg.cuttle.test"))
	writeConfig(t, sb, base)
	if r := sb.Run(10*time.Second, "rd-gateway", "cert"); r.Code != 1 || !strings.Contains(r.Stderr, "no RD Gateway certificate") {
		t.Errorf("cert before serve: exit %d %q", r.Code, r.Stderr)
	}
	proc := sb.Start(local, "serve")
	log := waitLog(t, sb, `msg="rd gateway certificate created" names=rdg.cuttle.test sha256=`)
	m := regexp.MustCompile(`msg="rd gateway certificate created" names=rdg\.cuttle\.test sha256=([0-9a-f]{64}) not_after=(\S+) export=`).FindStringSubmatch(log)
	if m == nil {
		t.Fatalf("created line:\n%s", log)
	}
	first := m[1]
	dir := filepath.Join(sb.DataHome, "cuttle", "rd-gateway")
	for _, p := range []string{dir, filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")} {
		fi, err := os.Stat(p)
		want := os.FileMode(0o600)
		if p == dir {
			want = 0o700
		}
		if err != nil || fi.Mode().Perm() != want {
			t.Errorf("%s: %v %v, want %04o", p, fi.Mode(), err, want)
		}
	}
	c := certOutput(t, sb)
	if c.SHA256 != first || !slices.Equal(c.Names, []string{"rdg.cuttle.test"}) || !c.CoversNames || c.Path != filepath.Join(dir, "cert.pem") ||
		c.NotAfter.Format(time.RFC3339) != m[2] || c.Expiry != "" {
		t.Errorf("cert --json %+v", c)
	}
	if r := sb.Run(10*time.Second, "rd-gateway", "cert"); r.Code != 0 || !strings.Contains(r.Stdout, "sha256        "+rdgw.Fingerprint(first)) ||
		!strings.Contains(r.Stdout, "covers names  yes") {
		t.Errorf("cert text:\n%s%s", r.Stdout, r.Stderr)
	}
	if got := presented(t, gw); got != first {
		t.Errorf("presented %s, want %s", got, first)
	}

	// export --out writes the PEM, mode 0644, and prints the commands.
	out := filepath.Join(sb.Root, "cuttle-rd-gateway.crt")
	r := sb.Run(10*time.Second, "rd-gateway", "export", "--out", out)
	if r.Code != 0 || r.Stdout != "" {
		t.Fatalf("export: exit %d\n%s%s", r.Code, r.Stdout, r.Stderr)
	}
	for _, want := range []string{"sha256 " + rdgw.Fingerprint(first), "certutil -user -addstore Root " + out,
		"security add-trusted-cert -r trustRoot -p ssl -k ~/Library/Keychains/login.keychain-db " + out} {
		if !strings.Contains(r.Stderr, want) {
			t.Errorf("export lacks %q:\n%s", want, r.Stderr)
		}
	}
	fi, err := os.Stat(out)
	if err != nil || fi.Mode().Perm() != 0o644 {
		t.Errorf("exported file mode %v, %v", fi.Mode(), err)
	}
	data, _ := os.ReadFile(out)
	b, rest := pem.Decode(data)
	if b == nil || b.Type != "CERTIFICATE" || len(strings.TrimSpace(string(rest))) != 0 {
		t.Fatalf("exported PEM %q", data)
	}
	if sum := sha256.Sum256(b.Bytes); hex.EncodeToString(sum[:]) != first {
		t.Error("exported certificate is not the one in use")
	}
	if r := sb.Run(10*time.Second, "rd-gateway", "export"); r.Code != 0 || r.Stdout != string(data) {
		t.Errorf("export to standard output: exit %d %q", r.Code, r.Stdout)
	}

	// renew: a new pair, and the running instance presents it after the
	// reload it requested.
	r = sb.Run(30*time.Second, "rd-gateway", "renew")
	if r.Code != 0 || !strings.Contains(r.Stdout, "renewed: rdg.cuttle.test") || !strings.Contains(r.Stdout, "reloaded;") ||
		!strings.Contains(r.Stderr, "every client must install the new certificate") || !strings.Contains(r.Stderr, "as it is on disk") {
		t.Fatalf("renew: exit %d\n%s%s", r.Code, r.Stdout, r.Stderr)
	}
	second := certOutput(t, sb).SHA256
	if second == first {
		t.Error("renew kept the fingerprint")
	}
	if got := presented(t, gw); got != second {
		t.Errorf("presented after renew %s, want %s", got, second)
	}

	// A name the certificate misses.
	writeConfig(t, sb, serveConfig([]string{local}, gatewayExtra(gw, "rdg.cuttle.test", "new.cuttle.test")))
	r = sb.Run(10*time.Second, "check")
	if r.Code != 0 || !strings.Contains(r.Stdout, "rd_gateway.names: the RD Gateway certificate does not cover new.cuttle.test; run cuttle rd-gateway renew") ||
		!strings.Contains(r.Stdout, "ok, 1 warning(s)") {
		t.Errorf("check: exit %d\n%s", r.Code, r.Stdout)
	}
	if c := certOutput(t, sb); c.CoversNames || !slices.Equal(c.Uncovered, []string{"new.cuttle.test"}) {
		t.Errorf("cert --json after the names changed %+v", c)
	}
	if r := sb.Run(10*time.Second, "reload"); r.Code != 0 {
		t.Fatalf("reload: %s", r.Stderr)
	}
	waitLog(t, sb, `msg="rd gateway certificate does not cover names" uncovered=new.cuttle.test`)
	if st := statusJSON(t, sb); st.RDGateway.Certificate == nil || st.RDGateway.Certificate.CoversNames || st.RDGateway.State != "serving" {
		t.Errorf("status after the names changed %+v", st.RDGateway)
	}

	// A key file readable by the group: unavailable, the proxy serves on.
	if err := os.Chmod(filepath.Join(dir, "key.pem"), 0o640); err != nil {
		t.Fatal(err)
	}
	if r := sb.Run(10*time.Second, "reload"); r.Code != 0 {
		t.Fatalf("reload: %s", r.Stderr)
	}
	st := statusJSON(t, sb)
	if st.RDGateway.State != "unavailable" || !strings.Contains(st.RDGateway.Error, "has mode 0640, not 0600") || st.RDGateway.Certificate != nil {
		t.Errorf("status with a loose key %+v", st.RDGateway)
	}
	if code := getStatus(t, proxyClient(t, local), "http://blocked.cuttle.test/"); code != 403 {
		t.Errorf("proxy answered %d", code)
	}
	waitLog(t, sb, `msg="rd gateway unavailable" error="the key file `)
	if tc, err := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", gw,
		&tls.Config{ServerName: "rdg.cuttle.test", InsecureSkipVerify: true}); err == nil {
		tc.Close()
		t.Error("TLS handshake while unavailable")
	}
	if r := sb.Run(10*time.Second, "status"); !strings.Contains(r.Stdout, "rd-gateway  unavailable: the key file ") {
		t.Errorf("text status:\n%s", r.Stdout)
	}
	if code := proc.Stop(); code != 0 {
		t.Errorf("exit %d", code)
	}
}

// TestRDGatewayStatus checks the status part of RG13 (design 0013 D13):
// with one open session and channel, GET /v1/status, read by cuttle status
// --json, shows the RD Gateway serving with its listener, names,
// certificate, and one session, and the channel as a tunnel of kind
// channel with its session; the text form shows the rd-gateway and
// certificate lines; paths names the certificate directory.
func TestRDGatewayStatus(t *testing.T) {
	if testing.Short() {
		t.Skip("binary test")
	}
	sb := testenv.NewSandbox(t, testenv.BuildCuttle(t))
	local, gw := testenv.Port(sb.FreePort()), testenv.Port(sb.FreePort())
	target := holdingTarget(t)
	writeConfig(t, sb, serveConfig([]string{local}, gatewayExtra(gw, "rdg.cuttle.test")))
	proc := sb.Start(local, "serve")
	dir := filepath.Join(sb.DataHome, "cuttle", "rd-gateway")
	waitLog(t, sb, `msg="rd gateway certificate created"`)
	pemData, err := os.ReadFile(filepath.Join(dir, "cert.pem"))
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(pemData)
	c, err := tsgu.Dial(tsgu.Options{
		Dial:       func() (net.Conn, error) { return net.DialTimeout("tcp", gw, 5*time.Second) },
		ServerName: "rdg.cuttle.test", Roots: roots, User: "user", Domain: ".", Password: "pw",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, _, _, err := c.Setup("PC"); err != nil {
		t.Fatal(err)
	}
	host, port, _ := net.SplitHostPort(target)
	p, _ := strconv.Atoi(port)
	res, err := c.Channel(uint16(p), 10*time.Second, host)
	if err != nil || res.ErrorCode != rdgw.SOK {
		t.Fatalf("channel %+v, %v", res, err)
	}
	if got, _, err := c.ReadData(5, 10*time.Second); err != nil || string(got) != "hello" {
		t.Fatalf("through the channel: %q, %v", got, err)
	}
	st := statusJSON(t, sb)
	g := st.RDGateway
	if g.State != "serving" || g.Error != "" || g.Listener.Address != gw || g.Listener.State != "bound" || g.SessionsActive != 1 ||
		!slices.Equal(g.Names, []string{"rdg.cuttle.test"}) || g.Certificate == nil || !g.Certificate.CoversNames ||
		len(g.Certificate.SHA256) != 64 || g.Certificate.NotAfter.Sub(g.Certificate.NotBefore) != rdgw.Validity {
		t.Errorf("rd_gateway %+v %+v", g, g.Certificate)
	}
	i := slices.IndexFunc(st.Tunnels, func(x control.Tunnel) bool { return x.Kind == "channel" })
	if i < 0 {
		t.Fatalf("no channel in %+v", st.Tunnels)
	}
	if x := st.Tunnels[i]; x.Target != target || len(x.Session) != 8 || x.Action != "direct" || x.Source != "local" || x.Down != 5 {
		t.Errorf("channel tunnel %+v", x)
	}
	if st.Counters["rd_gateway_sessions_active"] != 1 || st.Counters[`rd_gateway_auth_total{result="ok"}`] != 2 {
		t.Errorf("counters %v", st.Counters)
	}
	if st.Paths.RDGateway.Path != dir {
		t.Errorf("paths rd_gateway %+v", st.Paths.RDGateway)
	}
	r := sb.Run(10*time.Second, "status")
	fp := rdgw.Fingerprint(g.Certificate.SHA256)
	for _, want := range []string{"rd-gateway   serving on " + gw + " (bound), any credentials, 1 session\n",
		"certificate  rdg.cuttle.test, sha256 " + fp + ", expires " + g.Certificate.NotAfter.Format("2006-01-02") + " (82",
		target + "  channel  direct", "  rd-gateway  " + dir} {
		if !strings.Contains(r.Stdout, want) {
			t.Errorf("text status lacks %q:\n%s", want, r.Stdout)
		}
	}
	if r := sb.Run(10*time.Second, "paths"); !strings.Contains(r.Stdout, "rd-gateway  "+dir) {
		t.Errorf("paths:\n%s", r.Stdout)
	}
	c.Close()
	waitLog(t, sb, "kind=channel session="+st.Tunnels[i].Session+" target="+target)
	if code := proc.Stop(); code != 0 {
		t.Errorf("exit %d", code)
	}
}
