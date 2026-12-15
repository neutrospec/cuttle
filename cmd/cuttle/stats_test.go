package main

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/neutrospec/cuttle/internal/stats"
	"github.com/neutrospec/cuttle/internal/testenv"
)

// statsPath is the sandbox's statistics database (design 0006 D1).
func statsPath(sb *testenv.Sandbox) string {
	return filepath.Join(sb.StateHome, "cuttle", "stats.db")
}

// openTunnel sends CONNECT target through the proxy at addr, then one
// request for n bytes through the tunnel, and returns the open tunnel.
func openTunnel(t *testing.T, addr, target string, n int) net.Conn {
	t.Helper()
	c, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	c.SetDeadline(time.Now().Add(20 * time.Second))
	io.WriteString(c, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n")
	br := bufio.NewReader(c)
	if res, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect}); err != nil || res.StatusCode != 200 {
		t.Fatalf("CONNECT: %v %v", res, err)
	}
	io.WriteString(c, "GET /bytes?n="+strconv.Itoa(n)+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n")
	res, err := http.ReadResponse(br, nil)
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("request through the tunnel: %v %v", res, err)
	}
	if got, _ := io.Copy(io.Discard, res.Body); got != int64(n) {
		t.Fatalf("read %d bytes, want %d", got, n)
	}
	return c
}

// TestStatsShutdownFlush checks S7: the bytes of tunnels that shutdown
// closes are in the database after the process exits, together with their
// decisions (design 0005 D4, 0006 D6 step 5).
func TestStatsShutdownFlush(t *testing.T) {
	if testing.Short() {
		t.Skip("binary test")
	}
	origin := testenv.NewOrigin(t, testenv.OriginOptions{})
	sb := testenv.NewSandbox(t, testenv.BuildCuttle(t))
	addr := testenv.Port(sb.FreePort())
	writeConfig(t, sb, serveConfig([]string{addr}, ""))
	proc := sb.Start(addr, "serve")
	if st := statusJSON(t, sb); st.Stats != statsEnabled || st.StatsErr != "" || st.Counters[stats.StatsWriteErrorsTotal] != 0 {
		t.Errorf("status stats %q %q, counters %v", st.Stats, st.StatsErr, st.Counters)
	}
	target := origin.Addr.String()
	openTunnel(t, addr, target, 70000)
	openTunnel(t, addr, target, 30000)

	start := time.Now()
	proc.Signal(syscall.SIGTERM)
	code, exited := proc.Wait(8 * time.Second)
	if !exited || code != 0 {
		t.Fatalf("exit %d after %v (exited %v)", code, time.Since(start), exited)
	}

	// The decision lines give each tunnel's bytes.
	log, _ := os.ReadFile(sb.LogPath())
	var up, down, tunnels int64
	for _, line := range strings.Split(string(log), "\n") {
		if !strings.Contains(line, "msg=decision") || !strings.Contains(line, "kind=connect target="+target) {
			continue
		}
		if !strings.Contains(line, "outcome=shutdown") {
			t.Errorf("decision line %q", line)
		}
		tunnels++
		for _, f := range strings.Fields(line) {
			if v, ok := strings.CutPrefix(f, "up="); ok {
				n, _ := strconv.ParseInt(v, 10, 64)
				up += n
			}
			if v, ok := strings.CutPrefix(f, "down="); ok {
				n, _ := strconv.ParseInt(v, 10, 64)
				down += n
			}
		}
	}
	if tunnels != 2 || down < 100000 || up == 0 {
		t.Fatalf("%d tunnel decisions, up %d down %d:\n%s", tunnels, up, down, log)
	}
	if i, j := strings.Index(string(log), "kind=connect target="+target), strings.Index(string(log), "msg=stopped"); i < 0 || j < i {
		t.Errorf("stopped before the decisions:\n%s", log)
	}

	s, err := stats.OpenStore(context.Background(), statsPath(sb))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rows, err := s.Rows(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var got stats.Counts
	for _, r := range rows {
		if r.RowKey != (stats.RowKey{Host: "127.0.0.1", Action: "direct", Rule: "loopback", Source: "local"}) {
			t.Errorf("unexpected row %+v", r)
			continue
		}
		got.Connects += r.Connects
		got.BytesUp += r.BytesUp
		got.BytesDown += r.BytesDown
	}
	if got.Connects != 2 || got.BytesUp != up || got.BytesDown != down {
		t.Errorf("database: connects %d up %d down %d, want 2, %d, %d", got.Connects, got.BytesUp, got.BytesDown, up, down)
	}
}

// TestStatsUnavailable checks S5: with an unopenable database or one with
// a newer user_version, the proxy serves and status reports stats
// unavailable with the reason; the newer database is left untouched
// (design 0005 D2, D4).
func TestStatsUnavailable(t *testing.T) {
	if testing.Short() {
		t.Skip("binary test")
	}
	origin := testenv.NewOrigin(t, testenv.OriginOptions{})
	cases := []struct {
		name    string
		prepare func(t *testing.T, path string)
		reason  string
	}{
		{"directory", func(t *testing.T, path string) {
			if err := os.MkdirAll(path, 0o700); err != nil {
				t.Fatal(err)
			}
		}, "stats.db"},
		{"newer schema", func(t *testing.T, path string) {
			os.MkdirAll(filepath.Dir(path), 0o700)
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			for _, q := range []string{"PRAGMA journal_mode = WAL", "CREATE TABLE host_hour (x INTEGER)", "PRAGMA user_version = 4"} {
				if _, err := db.Exec(q); err != nil {
					t.Fatal(err)
				}
			}
		}, "newer schema: version 4, this binary knows 3"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sb := testenv.NewSandbox(t, testenv.BuildCuttle(t))
			path := statsPath(sb)
			tc.prepare(t, path)
			before, _ := os.ReadFile(path)
			addr := testenv.Port(sb.FreePort())
			writeConfig(t, sb, serveConfig([]string{addr}, ""))
			proc := sb.Start(addr, "serve")

			c := proxyClient(t, addr)
			if code := getStatus(t, c, "http://"+origin.Addr.String()+"/bytes?n=10"); code != 200 {
				t.Errorf("direct request: %d", code)
			}
			if code := getStatus(t, c, "http://blocked.example/"); code != 403 {
				t.Errorf("blocked request: %d", code)
			}
			st := statusJSON(t, sb)
			if st.Stats != statsUnavailable || !strings.Contains(st.StatsErr, tc.reason) {
				t.Errorf("status stats %q, error %q, want unavailable with %q", st.Stats, st.StatsErr, tc.reason)
			}
			if _, ok := st.Counters[stats.StatsWriteErrorsTotal]; ok {
				t.Errorf("counters without statistics: %v", st.Counters)
			}
			r := sb.Run(10*time.Second, "status")
			if !strings.Contains(r.Stdout, "unavailable: ") || !strings.Contains(r.Stdout, tc.reason) {
				t.Errorf("status text:\n%s", r.Stdout)
			}
			waitLog(t, sb, `msg="statistics unavailable; running without them"`)
			if code := proc.Stop(); code != 0 {
				t.Errorf("exit %d", code)
			}
			if tc.name == "newer schema" {
				if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
					t.Error("the newer database changed")
				}
			}
		})
	}
}

// statsV2 is the statistics table of schema version 2, which 0.5.0 and
// 0.5.1 write (design 0013 D13).
const statsV2 = `CREATE TABLE host_hour (
  bucket        INTEGER NOT NULL,
  host          TEXT    NOT NULL,
  action        TEXT    NOT NULL CHECK (action IN ('direct', 'upstream', 'block', 'rd-gateway')),
  upstream      TEXT    NOT NULL DEFAULT '',
  rule          TEXT    NOT NULL,
  source        TEXT    NOT NULL CHECK (source IN ('local', 'remote')),
  interface     TEXT    NOT NULL DEFAULT '',
  connects      INTEGER NOT NULL DEFAULT 0,
  http_requests INTEGER NOT NULL DEFAULT 0,
  failures      INTEGER NOT NULL DEFAULT 0,
  bytes_up      INTEGER NOT NULL DEFAULT 0,
  bytes_down    INTEGER NOT NULL DEFAULT 0,
  first_seen    INTEGER NOT NULL,
  last_seen     INTEGER NOT NULL,
  PRIMARY KEY (bucket, host, action, upstream, rule, source, interface)
) STRICT, WITHOUT ROWID`

// TestServeRunningLeavesStats checks the start order of design 0006 D5
// (OI-0006 BD-R1): a serve that finds another instance on the control
// socket exits with status 1 before it opens the statistics, so the
// version 2 database of the running instance keeps its user_version and
// every byte, and no listener is bound.
func TestServeRunningLeavesStats(t *testing.T) {
	lookup, vars := tempEnv(t)
	dir := filepath.Join(vars["XDG_CONFIG_HOME"], "cuttle")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(serveConfig([]string{"127.0.0.1:18080"}, "")), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := prepareServe(lookup, "", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()

	path := s.paths.Stats.Path
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	for _, q := range []string{"PRAGMA auto_vacuum = INCREMENTAL", "PRAGMA journal_mode = WAL", statsV2, "PRAGMA user_version = 2",
		`INSERT INTO host_hour VALUES (3600, 'a.example', 'direct', '', 'default', 'local', '', 3, 1, 0, 10, 200, 3601, 3900)`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	startFakeInstance(t, s.paths.Control.Path)
	var bound []string
	listen := func(network, address string) (net.Listener, error) {
		bound = append(bound, address)
		return net.Listen(network, "127.0.0.1:0")
	}
	var stderr bytes.Buffer
	if code := s.run(&stderr, listen, make(chan os.Signal)); code != exitFailure ||
		!strings.Contains(stderr.String(), "another cuttle instance is running") {
		t.Fatalf("serve beside a running instance: exit %d %q", code, stderr.String())
	}
	if len(bound) != 0 {
		t.Errorf("bound %v beside a running instance", bound)
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) {
		t.Errorf("the running instance's statistics database changed (%v)", err)
	}
	db, err = sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil || v != 2 {
		t.Errorf("user_version %d (%v), want 2", v, err)
	}
}
