package stats

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// schemaV1 is the host_hour table that schema version 1 created (design
// 0005 D2 before design 0013 D13).
const schemaV1 = `CREATE TABLE host_hour (
  bucket        INTEGER NOT NULL,
  host          TEXT    NOT NULL,
  action        TEXT    NOT NULL CHECK (action IN ('direct', 'upstream', 'block')),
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

// v1Rows are the rows of the version 1 database of the migration test.
var v1Rows = []Row{
	{Bucket: 3600, RowKey: RowKey{Host: "a.example", Action: "direct", Rule: "default", Source: "local", Interface: "wifi"},
		Counts: Counts{Connects: 3, HTTPRequests: 1, Failures: 1, BytesUp: 10, BytesDown: 200, FirstSeen: 3601, LastSeen: 3900}},
	{Bucket: 3600, RowKey: RowKey{Host: "b.example", Action: "upstream", Upstream: "gateway", Rule: "restricted", Source: "remote"},
		Counts: Counts{Connects: 2, BytesUp: 5, BytesDown: 50, FirstSeen: 3700, LastSeen: 3800}},
	{Bucket: 7200, RowKey: RowKey{Host: "c.example", Action: "block", Rule: "ads", Source: "local"},
		Counts: Counts{Connects: 4, FirstSeen: 7201, LastSeen: 7300}},
}

// writeV1 creates a version 1 database at path, as a binary of schema
// version 1 left it, with v1Rows.
func writeV1(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, q := range []string{"PRAGMA auto_vacuum = INCREMENTAL", "PRAGMA journal_mode = WAL", schemaV1, "PRAGMA user_version = 1"} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for _, r := range v1Rows {
		if _, err := db.Exec(insertV1, r.Bucket, r.Host, r.Action, r.Upstream, r.Rule, r.Source, r.Interface,
			r.Connects, r.HTTPRequests, r.Failures, r.BytesUp, r.BytesDown, r.FirstSeen, r.LastSeen); err != nil {
			t.Fatal(err)
		}
	}
	// The fixture is a version 1 table: it refuses rd-gateway.
	if _, err := db.Exec(insertV1, 3600, "rdg.example", "rd-gateway", "", "rdg", "remote", "", 1, 0, 0, 0, 0, 3601, 3601); err == nil {
		t.Fatal("the version 1 table accepted rd-gateway")
	}
}

const insertV1 = "INSERT INTO host_hour VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)"

// TestStoreMigration checks the migration of design 0005 D2 and 0013 D13:
// a version 1 database with rows opens as version 3 in one transaction that keeps
// every row, its action CHECK takes rd-gateway and still refuses other
// values, the table stays STRICT and WITHOUT ROWID, WAL and incremental
// auto-vacuum stay set, and reopening changes nothing more.
func TestStoreMigration(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "stats.db")
	writeV1(t, path)
	s, err := OpenStore(ctx, path)
	if err != nil {
		t.Fatalf("open a version 1 database: %v", err)
	}
	for name, want := range map[string]string{"user_version": "3", "journal_mode": "wal", "auto_vacuum": "2"} {
		if got := pragma(t, s.db, name); got != want {
			t.Errorf("PRAGMA %s = %s, want %s", name, got, want)
		}
	}
	rows, err := s.Rows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rows, v1Rows) {
		t.Errorf("rows after the migration:\n got %+v\nwant %+v", rows, v1Rows)
	}
	var tables []string
	rs, err := s.db.Query("SELECT name, sql FROM sqlite_schema WHERE type = 'table'")
	if err != nil {
		t.Fatal(err)
	}
	var sqlText string
	for rs.Next() {
		var name, text string
		rs.Scan(&name, &text)
		tables = append(tables, name)
		sqlText = text
	}
	rs.Close()
	if len(tables) != 1 || tables[0] != "host_hour" || !strings.Contains(sqlText, "'block', 'rd-gateway')") ||
		!strings.Contains(sqlText, "STRICT, WITHOUT ROWID") {
		t.Errorf("schema after the migration: %v\n%s", tables, sqlText)
	}
	rdg := Row{Bucket: 7200, RowKey: RowKey{Host: "rdg.example", Action: "rd-gateway", Rule: "rdg", Source: "remote"},
		Counts: Counts{Connects: 2, BytesUp: 7, BytesDown: 9, FirstSeen: 7201, LastSeen: 7202}}
	if err := s.Write(ctx, []Row{rdg}); err != nil {
		t.Fatalf("write rd-gateway after the migration: %v", err)
	}
	bad := rdg
	bad.Action = "none"
	if err := s.Write(ctx, []Row{bad}); err == nil {
		t.Error("action none accepted after the migration")
	}
	s.Close()

	s, err = OpenStore(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rows, _ = s.Rows(ctx)
	if want := append(append([]Row{}, v1Rows...), rdg); !reflect.DeepEqual(rows, want) || pragma(t, s.db, "user_version") != "3" {
		t.Errorf("reopened:\n got %+v\nwant %+v", rows, want)
	}
}

// TestStoreMigrationAtomic checks that a migration that fails leaves the
// version 1 database as it was: its version, table, and rows.
func TestStoreMigrationAtomic(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "stats.db")
	writeV1(t, path)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	// A view of host_hour makes the last statement, the rename, fail
	// after the copy and the drop have run: SQLite checks every view
	// when it renames a table.
	if _, err := db.Exec("CREATE VIEW recent AS SELECT host FROM host_hour"); err != nil {
		t.Fatal(err)
	}
	if err := migrate(ctx, db, 2); err == nil || !strings.Contains(err.Error(), "from version 1 to 2") ||
		!strings.Contains(err.Error(), "recent") {
		t.Fatalf("migration with a view in the way: %v", err)
	}
	if got := pragma(t, db, "user_version"); got != "1" {
		t.Errorf("user_version %s after a failed migration", got)
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM host_hour").Scan(&n); err != nil || n != len(v1Rows) {
		t.Errorf("rows after a failed migration: %d, %v", n, err)
	}
}

// TestStoreDowngrade checks that a binary of schema version 2
// refuses a version 3 database with ErrNewerSchema and leaves it
// byte for byte untouched, which makes statistics unavailable (design
// 0005 D2, S5).
func TestStoreDowngrade(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "stats.db")
	s, err := OpenStore(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Write(ctx, v1Rows); err != nil {
		t.Fatal(err)
	}
	s.Close()
	before, _ := os.ReadFile(path)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	err = migrate(ctx, db, 2)
	if !errors.Is(err, ErrNewerSchema) || !strings.Contains(err.Error(), "version 3, this binary knows 2") {
		t.Errorf("version 2 rules on a version 3 database: %v", err)
	}
	db.Close()
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Error("the version 3 database changed")
	}
}
