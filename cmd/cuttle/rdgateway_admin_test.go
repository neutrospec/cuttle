package main

import (
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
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

// TestAdminRDGatewayPrivacy checks the privacy part of RU2 of design 0013
// (D14, D15) in a running binary, as RG12 does for the log, status, and
// statistics: a client signs in to the RD Gateway with a distinctive
// user, domain, and workstation, sends distinctive RDG-User-Id,
// RDG-Correlation-Id, and User-Agent fields and a distinctive client
// machine name, and opens a channel; while its session is open, the RD
// Gateway page, its sessions block, Live, and the overview show the
// session and its target but none of those values. It also downloads the
// certificate through the admin and compares it with the file.
func TestAdminRDGatewayPrivacy(t *testing.T) {
	if testing.Short() {
		t.Skip("binary test")
	}
	sb := testenv.NewSandbox(t, testenv.BuildCuttle(t))
	local, gw := testenv.Port(sb.FreePort()), testenv.Port(sb.FreePort())
	adminAddr := testenv.Port(sb.FreePort())
	target := holdingTarget(t)
	writeConfig(t, sb, strings.Replace(serveConfig([]string{local}, gatewayExtra(gw, "rdg.cuttle.test")),
		"[admin]\nlisten = \"\"", fmt.Sprintf("[admin]\nlisten = %q", adminAddr), 1))
	if r := sb.RunInput(10*time.Second, "correct horse battery\n", "admin", "passwd", "--stdin"); r.Code != 0 {
		t.Fatalf("admin passwd: %d %s", r.Code, r.Stderr)
	}
	proc := sb.Start(local, "serve")
	waitLog(t, sb, `msg="admin UI listening"`)
	waitLog(t, sb, `msg="rd gateway certificate created"`)
	dir := filepath.Join(sb.DataHome, "cuttle", "rd-gateway")
	pemData, err := os.ReadFile(filepath.Join(dir, "cert.pem"))
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(pemData)

	userID := base64.StdEncoding.EncodeToString([]byte("zq-userid-7731"))
	secrets := []string{"zq-user-7731", "ZQDOM7731", "ZQWS7731", "zq-userid-7731", userID, "ZQCORR7731", "ZQPC7731"}
	c, err := tsgu.Dial(tsgu.Options{
		Dial:       func() (net.Conn, error) { return net.DialTimeout("tcp", gw, 5*time.Second) },
		ServerName: "rdg.cuttle.test", Roots: roots, User: "zq-user-7731", Domain: "ZQDOM7731", Password: "pw", Workstation: "ZQWS7731",
		Headers: map[string]string{"RDG-User-Id": userID, "RDG-Correlation-Id": "{ZQCORR7731}", "User-Agent": "MS-RDGateway/1.0 ZQWS7731"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, _, _, err := c.Setup("ZQPC7731"); err != nil {
		t.Fatal(err)
	}
	host, port, _ := net.SplitHostPort(target)
	p, _ := strconv.Atoi(port)
	if res, err := c.Channel(uint16(p), 10*time.Second, host); err != nil || res.ErrorCode != rdgw.SOK {
		t.Fatalf("channel %+v, %v", res, err)
	}
	if got, _, err := c.ReadData(5, 10*time.Second); err != nil || string(got) != "hello" {
		t.Fatalf("through the channel: %q, %v", got, err)
	}
	st := statusJSON(t, sb)
	i := slices.IndexFunc(st.Tunnels, func(x control.Tunnel) bool { return x.Kind == "channel" })
	if i < 0 {
		t.Fatalf("no channel in %+v", st.Tunnels)
	}
	session := st.Tunnels[i].Session

	base := "http://" + adminAddr
	hc := adminClient(t)
	res, body, tok := adminGet(t, hc, base+"/login")
	if res.StatusCode != http.StatusOK || tok == "" {
		t.Fatalf("/login: %d\n%s", res.StatusCode, body)
	}
	if res, _ = adminPost(t, hc, base+"/login", url.Values{"login_token": {tok}, "password": {"correct horse battery"}}); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("login: %d", res.StatusCode)
	}
	pages := map[string]string{}
	for _, path := range []string{"/rd-gateway", "/live", "/"} {
		res, body, _ := adminGet(t, hc, base+path)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d\n%s", path, res.StatusCode, body)
		}
		pages[path] = body
	}
	req, _ := http.NewRequest(http.MethodGet, base+"/rd-gateway", nil)
	req.Header.Set("Cuttle-Fragment", "1")
	if res, err := hc.Do(req); err == nil {
		var b strings.Builder
		buf := make([]byte, 32<<10)
		for {
			n, err := res.Body.Read(buf)
			b.Write(buf[:n])
			if err != nil {
				break
			}
		}
		res.Body.Close()
		pages["/rd-gateway (sessions)"] = b.String()
	} else {
		t.Fatal(err)
	}
	// What the pages must show, so that the check below reads real pages.
	if !strings.Contains(pages["/rd-gateway"], `<span class="mono">`+session+`</span>`) || !strings.Contains(pages["/rd-gateway"], target) ||
		!strings.Contains(pages["/live"], "session "+session) || !strings.Contains(pages["/rd-gateway (sessions)"], session) {
		t.Fatalf("the pages do not show session %s to %s", session, target)
	}
	for _, s := range secrets {
		for path, body := range pages {
			if strings.Contains(strings.ToLower(body), strings.ToLower(s)) {
				t.Errorf("%q appears on %s", s, path)
			}
		}
	}

	// The download is the certificate file, named for the trust commands.
	res, body, _ = adminGet(t, hc, base+"/rd-gateway/certificate.pem")
	if res.StatusCode != http.StatusOK || body != string(pemData) || res.Header.Get("Content-Disposition") != `attachment; filename="cuttle-rd-gateway.crt"` {
		t.Errorf("download: %d %q", res.StatusCode, res.Header.Get("Content-Disposition"))
	}
	c.Close()
	waitLog(t, sb, "kind=channel session="+session)
	if code := proc.Stop(); code != 0 {
		t.Errorf("exit %d", code)
	}
}
