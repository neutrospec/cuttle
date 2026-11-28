package proxy

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/neutrospec/cuttle/internal/stats"
	"github.com/neutrospec/cuttle/internal/testenv"
)

// resolvedUnitConfig blocks names that resolve into 10.20.0.0/16, so a
// decision with a lookup needs no dial; 203.0.113.0/24 names are
// blocked by name or address too.
const resolvedUnitConfig = `
name = "cuttle-test"

[proxy]
default = "block"

[admin]
listen = ""

[[rule]]
name = "named"
hosts = ["named.cuttle.test"]
action = "block"

[[rule]]
name = "office"
resolved_cidrs = ["10.20.0.0/16"]
action = "block"
`

// serveUnit serves one request for a local client without a listener.
func serveUnit(p *Proxy, req *http.Request) *httptest.ResponseRecorder {
	tc := &trackedConn{Conn: idleConn{}, source: 0, peer: netip.MustParseAddr("127.0.0.1"), p: p}
	req = req.WithContext(context.WithValue(req.Context(), connKey{}, tc))
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	return rec
}

// idleConn is a net.Conn that does nothing, for trackedConn.
type idleConn struct{ net.Conn }

// decisionKeys returns the keys of a decision line in order.
func decisionKeys(line string) []string {
	var keys []string
	for _, f := range strings.Fields(line) {
		if k, _, ok := strings.Cut(f, "="); ok {
			keys = append(keys, k)
		}
	}
	return keys
}

// TestDecisionLogResolved checks R12 of design 0010: decision lines carry
// lookup and resolved between skipped and outcome, lookup only when the
// decision made a lookup and resolved only when the rule matched through
// resolved_cidrs, and the lines of a configuration without address rules
// keep the fields they had. decision_lookups_total counts each lookup by
// result.
func TestDecisionLogResolved(t *testing.T) {
	n := testenv.NewNet()
	n.Map("inside.cuttle.test", "198.18.0.9", "10.20.0.5")
	n.Map("outside.cuttle.test", "198.18.0.9")
	logs := &logBuffer{}
	p, err := New(mustParse(t, resolvedUnitConfig), Deps{Network: n, SelfAddrs: testenv.SelfAddrs, SelfAddrsFresh: testenv.SelfAddrsFresh,
		Listeners: []net.Listener{idleListener{}}, Logger: newTestLogger(logs)})
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"inside.cuttle.test:443", "outside.cuttle.test:443", "gone.cuttle.test:443", "named.cuttle.test:443",
		"10.20.0.7:443"} {
		if rec := serveUnit(p, httptest.NewRequest("CONNECT", target, nil)); rec.Code != http.StatusForbidden {
			t.Fatalf("%s: %d", target, rec.Code)
		}
	}
	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	if len(lines) != 5 {
		t.Fatalf("lines:\n%s", logs.String())
	}
	base := []string{"time", "level", "msg", "id", "client", "source", "kind", "target", "rule", "action", "upstream", "interface"}
	tail := []string{"outcome", "status", "up", "down", "dur", "error", "detail"}
	join := func(parts ...[]string) string {
		var all []string
		for _, p := range parts {
			all = append(all, p...)
		}
		return strings.Join(all, " ")
	}
	for i, c := range []struct {
		keys     string
		lookup   string
		resolved string
		rule     string
	}{
		{join(base, []string{"lookup", "resolved"}, tail), "ok", "10.20.0.5", "office"},
		{join(base, []string{"lookup"}, tail), "ok", "", "default"},
		{join(base, []string{"lookup"}, tail), "not_found", "", "default"},
		// A rule that matched by name made no lookup: the line is as
		// before.
		{join(base, tail), "", "", "named"},
		// An IP literal matched by resolved_cidrs is its own resolved
		// address, without a lookup.
		{join(base, []string{"resolved"}, tail), "", "10.20.0.7", "office"},
	} {
		d := parseLogLine(lines[i])
		if got := strings.Join(decisionKeys(lines[i]), " "); got != c.keys {
			t.Errorf("line %d keys\n got %s\nwant %s", i+1, got, c.keys)
		}
		if d["lookup"] != c.lookup || d["resolved"] != c.resolved || d["rule"] != c.rule {
			t.Errorf("line %d: %v", i+1, d)
		}
	}
	if got := strings.Join(n.Lookups(), ","); got != "inside.cuttle.test,outside.cuttle.test,gone.cuttle.test" {
		t.Errorf("lookups %s", got)
	}
	for result, want := range map[string]int64{"ok": 2, "not_found": 1, "no_address": 0} {
		if got := p.Live().Get(stats.DecisionLookupsTotal, "result", result); got != want {
			t.Errorf("decision_lookups_total{result=%q} = %d, want %d", result, got, want)
		}
	}

	// The same requests under a configuration without address rules: the
	// fields of design 0002 D8, no lookup, and no counter.
	logs2 := &logBuffer{}
	n2 := testenv.NewNet()
	p2, err := New(mustParse(t, strings.Replace(resolvedUnitConfig, `resolved_cidrs = ["10.20.0.0/16"]`, `cidrs = ["10.20.0.0/16"]`, 1)),
		Deps{Network: n2, SelfAddrs: testenv.SelfAddrs, SelfAddrsFresh: testenv.SelfAddrsFresh, Listeners: []net.Listener{idleListener{}}, Logger: newTestLogger(logs2)})
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"inside.cuttle.test:443", "10.20.0.7:443"} {
		serveUnit(p2, httptest.NewRequest("CONNECT", target, nil))
	}
	for _, line := range strings.Split(strings.TrimSpace(logs2.String()), "\n") {
		if got := strings.Join(decisionKeys(line), " "); got != join(base, tail) {
			t.Errorf("without address rules\n got %s\nwant %s", got, join(base, tail))
		}
	}
	if len(n2.Events()) != 0 || p2.Live().Sum(stats.DecisionLookupsTotal) != 0 {
		t.Errorf("events %v, lookups counted %d", n2.Events(), p2.Live().Sum(stats.DecisionLookupsTotal))
	}
}
