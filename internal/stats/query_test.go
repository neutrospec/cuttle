package stats

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestStatsWindows checks the dashboard windows of design 0005 D9: a
// preset covers whole hours up to the end of the current one; a date
// range covers the hours that start within its local dates, cut to the
// retention period and the current hour.
func TestStatsWindows(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 34, 56, 0, time.UTC)
	cur := Bucket(now)
	for preset, hours := range map[string]int64{"1h": 1, "24h": 24, "7d": 168, "30d": 720} {
		w, err := PresetWindow(preset, now)
		if err != nil || w.To != cur+3600 || w.From != cur+3600-hours*3600 || w.Preset != preset {
			t.Errorf("%s: %+v %v", preset, w, err)
		}
	}
	for _, bad := range []string{"", "2h", "24H", "1d"} {
		if _, err := PresetWindow(bad, now); err == nil {
			t.Errorf("preset %q accepted", bad)
		}
	}

	day := func(s string, loc *time.Location) int64 {
		d, err := time.ParseInLocation(DateLayout, s, loc)
		if err != nil {
			t.Fatal(err)
		}
		return d.Unix()
	}
	east := time.FixedZone("UTC+3", 3*3600)
	half := time.FixedZone("UTC+5:30", 5*3600+1800)
	for _, c := range []struct {
		name, from, to string
		loc            *time.Location
		wantFrom       int64
		wantTo         int64
	}{
		{"one past day", "2026-11-20", "2026-11-20", time.UTC, day("2026-11-20", time.UTC), day("2026-11-21", time.UTC)},
		{"today ends at the current hour", "2026-11-24", "2026-11-25", time.UTC, day("2026-11-24", time.UTC), cur + 3600},
		{"local dates", "2026-11-20", "2026-11-21", east, day("2026-11-20", east), day("2026-11-22", east)},
		{"half-hour zone takes whole hours", "2026-11-20", "2026-11-20", half, day("2026-11-20", half) + 1800, day("2026-11-21", half) + 1800},
		{"cut to the retention", "2026-10-01", "2026-10-30", time.UTC, cur - 30*86400, day("2026-10-31", time.UTC)},
	} {
		w, err := DateWindow(c.from, c.to, now, c.loc, 30)
		if err != nil || w.From != c.wantFrom || w.To != c.wantTo || w.Preset != "" || w.FromDate != c.from || w.ToDate != c.to {
			t.Errorf("%s: %+v %v, want [%d, %d)", c.name, w, err, c.wantFrom, c.wantTo)
		}
		if w.From%3600 != 0 || w.To%3600 != 0 {
			t.Errorf("%s: not whole hours: %+v", c.name, w)
		}
	}
	for _, c := range [][2]string{{"2026-11-25", "2026-11-24"}, {"2026-13-01", "2026-13-02"}, {"25.11.2026", "2026-11-25"},
		{"2026-01-01", "2026-01-02"}, {"2026-11-26", "2026-11-27"}} {
		if w, err := DateWindow(c[0], c[1], now, time.UTC, 30); err == nil {
			t.Errorf("%v accepted: %+v", c, w)
		}
	}
}

// TestStatsFilterCheck checks the filter values the queries accept: a
// forward's name, which may be all, or "" for every row, and nothing else
// for the forward (design 0005 D9, S13).
func TestStatsFilterCheck(t *testing.T) {
	w, _ := PresetWindow("24h", time.Unix(7200, 0))
	for _, f := range []Filter{
		{Window: w}, {Window: w, Route: "all", Source: "all", Interface: "all"},
		{Window: w, Route: "upstream:gateway", Source: "remote", Interface: "eth-a"},
		{Window: w, Route: "block", Interface: "none"}, {Window: w, Route: "upstream", Interface: "other"},
		{Window: w, Rule: "all"}, {Window: w, Rule: "restricted"}, {Window: w, Rule: "default"}, {Window: w, Rule: "lab.v2_x-1"},
		{Window: w, Forward: ""}, {Window: w, Forward: "all"}, {Window: w, Forward: "rdp-pc1"}, {Window: w, Forward: strings.Repeat("a", 32)},
	} {
		if err := f.Check(); err != nil {
			t.Errorf("%+v: %v", f, err)
		}
	}
	for _, f := range []Filter{
		{Window: w, Route: "upstream:"}, {Window: w, Route: "upstream:Gateway"}, {Window: w, Route: "none"},
		{Window: w, Source: "both"}, {Window: w, Interface: "en0 "}, {Window: w, Interface: "Wi-Fi"}, {},
		{Window: w, Rule: "Ads"}, {Window: w, Rule: "-x"}, {Window: w, Rule: "x'; DROP"}, {Window: w, Rule: strings.Repeat("a", 65)},
	} {
		if err := f.Check(); err == nil {
			t.Errorf("%+v accepted", f)
		}
	}
	for _, fw := range []string{"RDP", "-x", "a b", "a:b", strings.Repeat("a", 33)} {
		err := Filter{Window: w, Forward: fw}.Check()
		if want := fmt.Sprintf("unknown forward %q; use a forward's name", fw); err == nil || err.Error() != want {
			t.Errorf("forward %q: %v, want %s", fw, err, want)
		}
	}
}

// TestStatsLastWriteError checks that a failed flush is kept with its time
// for cuttle status and the dashboard, and stays after a later success
// (OI-0006 Q-R5).
func TestStatsLastWriteError(t *testing.T) {
	clock := newClock(time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC))
	st, err := Open(context.Background(), Options{Path: filepath.Join(t.TempDir(), "stats.db"), RetentionDays: 30,
		MaxHostsPerHour: 1000, Clock: clock.Now, Interval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close(context.Background())
	if st.LastWriteError() != nil {
		t.Fatal("write error before any flush")
	}
	st.Recorder().Complete(&flow{key: blockKey("a.example")}, true, false)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := st.Flush(ctx); err == nil {
		t.Fatal("flush with a cancelled context succeeded")
	}
	we := st.LastWriteError()
	if we == nil || !strings.Contains(we.Msg, "context canceled") || !we.At.Equal(clock.Now()) {
		t.Fatalf("last write error %+v", we)
	}
	clock.Set(clock.Now().Add(time.Minute))
	if err := st.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if rows, _ := st.Rows(context.Background()); len(rows) != 1 {
		t.Errorf("rows after the retry: %+v", rows)
	}
	if got := st.LastWriteError(); got == nil || !got.At.Equal(we.At) {
		t.Errorf("a successful flush changed the last write error: %+v", got)
	}
}

// TestStatsQueryDuringBlockedFlush checks that the dashboard queries run
// on their own read-only connections: while another connection holds
// BEGIN EXCLUSIVE and a flush waits for the lock on the writer
// connection, a query still answers from the written rows.
func TestStatsQueryDuringBlockedFlush(t *testing.T) {
	if testing.Short() {
		t.Skip("waits for a lock")
	}
	clock := newClock(time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC))
	path := filepath.Join(t.TempDir(), "stats.db")
	st, err := Open(context.Background(), Options{Path: path, RetentionDays: 30, MaxHostsPerHour: 1000, Clock: clock.Now, Interval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close(context.Background())
	st.Recorder().Complete(&flow{key: blockKey("written.example")}, true, false)
	if err := st.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	// The query connection is read-only.
	if _, err := st.store.reader.Exec("DELETE FROM host_hour"); err == nil {
		t.Error("the reader connection wrote")
	}

	lock, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	lock.SetMaxOpenConns(1)
	conn, err := lock.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(context.Background(), "BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	st.Recorder().Complete(&flow{key: blockKey("pending.example")}, true, false)
	flushed := make(chan error, 1)
	go func() { flushed <- st.Flush(context.Background()) }()
	time.Sleep(200 * time.Millisecond) // the flush now waits for the lock

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	w, _ := PresetWindow("24h", clock.Now())
	rows, err := st.Domains(ctx, Filter{Window: w}, MaxDomainRows, 0)
	if err != nil || len(rows) != 1 || rows[0].Host != "written.example" {
		t.Errorf("query during the blocked flush: %+v %v", rows, err)
	}
	totals, err := st.RouteTotals(ctx, Filter{Window: w})
	if err != nil || len(totals) != 1 || totals[0].Requests != 1 {
		t.Errorf("totals during the blocked flush: %+v %v", totals, err)
	}
	if _, err := conn.ExecContext(context.Background(), "COMMIT"); err != nil {
		t.Fatal(err)
	}
	if err := <-flushed; err != nil {
		t.Fatalf("flush after the lock: %v", err)
	}
	rows, _ = st.Domains(context.Background(), Filter{Window: w}, MaxDomainRows, 0)
	if len(rows) != 2 {
		t.Errorf("rows after the flush: %+v", rows)
	}
}

// TestStatsRuleTotals checks the totals per rule of design 0009 D9 and the
// rule filter: each rule's requests, failures, bytes, and distinct hosts
// in the window, ordered by name; the filter narrows the totals and the
// host table to one rule.
func TestStatsRuleTotals(t *testing.T) {
	clock := newClock(time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC))
	st, err := Open(context.Background(), Options{Path: filepath.Join(t.TempDir(), "stats.db"), RetentionDays: 30,
		MaxHostsPerHour: 1000, Clock: clock.Now, Interval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close(context.Background())
	rec := func(host, action, upstream, rule string, n int, up, down int64, failed bool) {
		for range n {
			st.Recorder().Complete(&flow{key: RowKey{Host: host, Action: action, Upstream: upstream, Rule: rule, Source: "local"}, up: up, down: down}, true, failed)
		}
	}
	rec("wiki.internal.example", "upstream", "gateway", "restricted", 3, 10, 100, false)
	rec("git.internal.example", "upstream", "gateway", "restricted", 2, 5, 50, true)
	rec("ads.example", "block", "", "ads", 4, 0, 0, false)
	rec("example.com", "direct", "", "default", 1, 1, 2, false)
	if err := st.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	// An hour earlier than the 1h window, inside the 24h window.
	clock.Set(clock.Now().Add(-2 * time.Hour))
	rec("old.internal.example", "upstream", "gateway", "restricted", 1, 1, 1, false)
	if err := st.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	clock.Set(clock.Now().Add(2 * time.Hour))

	day, _ := PresetWindow("24h", clock.Now())
	got, err := st.RuleTotals(context.Background(), Filter{Window: day})
	if err != nil {
		t.Fatal(err)
	}
	want := []Total{
		{Rule: "ads", Hosts: 1, Requests: 4},
		{Rule: "default", Hosts: 1, Requests: 1, BytesUp: 1, BytesDown: 2},
		{Rule: "restricted", Hosts: 3, Requests: 6, Failures: 2, BytesUp: 41, BytesDown: 401},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("rule totals:\n got %+v\nwant %+v", got, want)
	}
	hour, _ := PresetWindow("1h", clock.Now())
	got, _ = st.RuleTotals(context.Background(), Filter{Window: hour, Rule: "restricted"})
	if len(got) != 1 || got[0].Rule != "restricted" || got[0].Requests != 5 || got[0].Hosts != 2 {
		t.Errorf("restricted in the last hour: %+v", got)
	}
	rows, err := st.Domains(context.Background(), Filter{Window: day, Rule: "restricted"}, 10, 0)
	if err != nil || len(rows) != 3 || rows[0].Host != "wiki.internal.example" {
		t.Errorf("hosts of restricted: %+v %v", rows, err)
	}
	for _, r := range rows {
		if len(r.Rules) != 1 || r.Rules[0] != "restricted" {
			t.Errorf("a row of another rule: %+v", r)
		}
	}
	if _, err := st.RuleTotals(context.Background(), Filter{Window: day, Rule: "Bad Name"}); err == nil {
		t.Error("an invalid rule filter was accepted")
	}
}

// TestStatsRDGatewayRoute checks the route rd-gateway of design 0013 D13
// in the queries: the filter accepts it and selects its rows only, and
// the route totals put it after the upstreams and before block.
func TestStatsRDGatewayRoute(t *testing.T) {
	clock := newClock(time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC))
	st, err := Open(context.Background(), Options{Path: filepath.Join(t.TempDir(), "stats.db"), RetentionDays: 30,
		MaxHostsPerHour: 1000, Clock: clock.Now, Interval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close(context.Background())
	for _, k := range []RowKey{
		{Host: "ads.example", Action: "block", Rule: "ads", Source: "local"},
		{Host: "rdg.example", Action: "rd-gateway", Rule: "rdg", Source: "remote"},
		{Host: "wiki.internal.example", Action: "upstream", Upstream: "gateway", Rule: "restricted", Source: "local"},
		{Host: "example.com", Action: "direct", Rule: "default", Source: "local"},
	} {
		st.Recorder().Complete(&flow{key: k, up: 1, down: 2}, true, false)
	}
	if err := st.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	day, _ := PresetWindow("24h", clock.Now())
	totals, err := st.RouteTotals(context.Background(), Filter{Window: day})
	if err != nil {
		t.Fatal(err)
	}
	var routes []string
	for _, tt := range totals {
		routes = append(routes, tt.Route())
	}
	if strings.Join(routes, " ") != "direct upstream:gateway rd-gateway block" {
		t.Errorf("route order %v", routes)
	}
	f := Filter{Window: day, Route: "rd-gateway"}
	if err := f.Check(); err != nil {
		t.Fatal(err)
	}
	rows, err := st.Domains(context.Background(), f, 10, 0)
	if err != nil || len(rows) != 1 || rows[0].Host != "rdg.example" || rows[0].Route() != "rd-gateway" {
		t.Errorf("rows of rd-gateway: %+v %v", rows, err)
	}
	if got, err := st.RouteTotals(context.Background(), f); err != nil || len(got) != 1 || got[0].Action != "rd-gateway" {
		t.Errorf("totals of rd-gateway: %+v %v", got, err)
	}
	if err := (Filter{Window: day, Route: "rd_gateway"}).Check(); err == nil {
		t.Error("route rd_gateway accepted")
	}
}

// TestStatsForwardQueries checks S13 of design 0005 (D4, D9): with
// max_hosts_per_hour = 1, forwards' connections to further hosts fold
// into * with the forward's name, and ForwardTotals and the forward
// filter of Domains still count them; ForwardTotals returns one total
// per forward, ordered by bytes, then connections, then name, over the
// filter's window, and none for the rows without a forward.
func TestStatsForwardQueries(t *testing.T) {
	ctx := context.Background()
	clock := newClock(time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC))
	live := NewLive()
	st, err := Open(ctx, Options{Path: filepath.Join(t.TempDir(), "stats.db"), RetentionDays: 30,
		MaxHostsPerHour: 1, Live: live, Clock: clock.Now, Interval: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close(ctx)
	rec := func(host, forward string, n int, up, down int64, failed bool, connect bool) {
		k := RowKey{Host: host, Action: "upstream", Upstream: "gateway", Rule: "restricted", Source: "local", Forward: forward}
		for i := range n {
			st.Recorder().Complete(&flow{key: k, up: up, down: down}, connect, failed && i == 0)
		}
	}
	// Two hours ago, inside 24h and outside 1h.
	clock.Set(clock.Now().Add(-2 * time.Hour))
	rec("pc1.internal.example", "rdp-pc1", 1, 1000, 1000, false, true)
	if err := st.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	clock.Set(clock.Now().Add(2 * time.Hour))
	// The current hour admits one host, pc1; the rest fold into *.
	rec("pc1.internal.example", "rdp-pc1", 3, 10, 90, true, true)
	rec("build.internal.example", "ssh-build", 1, 100, 200, false, true)
	rec("rdg.internal.example", "rdg", 2, 500, 500, false, true)
	rec("rdg.internal.example", "rdg-lan", 1, 50, 250, false, true)
	rec("rdg.internal.example", "", 5, 1000, 1000, false, true)
	rec("pc1.internal.example", "", 1, 1, 1, false, false)
	if err := st.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if n := live.Get(StatsFoldedTotal); n != 9 {
		t.Errorf("stats_folded_total %d, want 9", n)
	}
	rows, _ := st.Rows(ctx)
	folded := map[string]int64{}
	for _, r := range rows {
		if r.Host == FoldedHost {
			folded[r.Forward] = r.Connects
		}
	}
	if fmt.Sprint(folded) != fmt.Sprint(map[string]int64{"": 5, "rdg": 2, "rdg-lan": 1, "ssh-build": 1}) {
		t.Errorf("folded rows by forward %v", folded)
	}

	totals := func(preset string, f Filter) []Total {
		t.Helper()
		w, _ := PresetWindow(preset, clock.Now())
		f.Window = w
		got, err := st.ForwardTotals(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	hour := []Total{
		{Forward: "rdg", Hosts: 1, Requests: 2, BytesUp: 1000, BytesDown: 1000},
		{Forward: "rdp-pc1", Hosts: 1, Requests: 3, Failures: 1, BytesUp: 30, BytesDown: 270},
		{Forward: "rdg-lan", Hosts: 1, Requests: 1, BytesUp: 50, BytesDown: 250},
		{Forward: "ssh-build", Hosts: 1, Requests: 1, BytesUp: 100, BytesDown: 200},
	}
	if got := totals("1h", Filter{}); fmt.Sprint(got) != fmt.Sprint(hour) {
		t.Errorf("1h forward totals:\n got %+v\nwant %+v", got, hour)
	}
	day := append([]Total{{Forward: "rdp-pc1", Hosts: 1, Requests: 4, Failures: 1, BytesUp: 1030, BytesDown: 1270}}, hour[0], hour[2], hour[3])
	if got := totals("24h", Filter{}); fmt.Sprint(got) != fmt.Sprint(day) {
		t.Errorf("24h forward totals:\n got %+v\nwant %+v", got, day)
	}
	if got := totals("24h", Filter{Forward: "ssh-build"}); fmt.Sprint(got) != fmt.Sprint(hour[3:]) {
		t.Errorf("totals of ssh-build: %+v", got)
	}
	if got := totals("24h", Filter{Route: "direct"}); len(got) != 0 {
		t.Errorf("totals of another route: %+v", got)
	}

	// The forward filter of the domain table: the folded host keeps its
	// forward's connections.
	w, _ := PresetWindow("24h", clock.Now())
	for fw, want := range map[string]string{
		"ssh-build": "*:1:300", "rdg": "*:2:2000", "rdp-pc1": "pc1.internal.example:4:2300", "none": "",
	} {
		hosts, err := st.Domains(ctx, Filter{Window: w, Forward: fw}, 10, 0)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, h := range hosts {
			got = append(got, fmt.Sprintf("%s:%d:%d", h.Host, h.Requests, h.Bytes()))
		}
		if strings.Join(got, " ") != want {
			t.Errorf("hosts of forward %s: %v, want %s", fw, got, want)
		}
	}
	if _, err := st.ForwardTotals(ctx, Filter{Window: w, Forward: "RDP"}); err == nil {
		t.Error("an invalid forward filter was accepted")
	}
}
