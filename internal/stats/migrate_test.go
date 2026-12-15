package stats

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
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

// schemaV2 is the host_hour table that schema version 2 created (design
// 0013 D13, before TASK-0065): version 1's with the action rd-gateway.
const schemaV2 = `CREATE TABLE host_hour (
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

// insertOld inserts a row into the table of schema version 1 or 2, which
// has no forward.
const insertOld = `INSERT INTO host_hour VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`

// v1Rows are the rows of the version 1 database of the migration tests.
var v1Rows = []Row{
	{Bucket: 3600, RowKey: RowKey{Host: "a.example", Action: "direct", Rule: "default", Source: "local", Interface: "wifi"},
		Counts: Counts{Connects: 3, HTTPRequests: 1, Failures: 1, BytesUp: 10, BytesDown: 200, FirstSeen: 3601, LastSeen: 3900}},
	{Bucket: 3600, RowKey: RowKey{Host: "b.example", Action: "upstream", Upstream: "gateway", Rule: "restricted", Source: "remote"},
		Counts: Counts{Connects: 2, BytesUp: 5, BytesDown: 50, FirstSeen: 3700, LastSeen: 3800}},
	{Bucket: 7200, RowKey: RowKey{Host: "c.example", Action: "block", Rule: "ads", Source: "local"},
		Counts: Counts{Connects: 4, FirstSeen: 7201, LastSeen: 7300}},
}

// v2Rows are the rows of the version 2 database of the migration tests:
// one of each action, a folded row, and rows with an interface, in key
// order.
var v2Rows = []Row{
	{Bucket: 3600, RowKey: RowKey{Host: "*", Action: "direct", Rule: "default", Source: "local", Interface: "eth-a"},
		Counts: Counts{Connects: 40, Failures: 2, BytesUp: 400, BytesDown: 4000, FirstSeen: 3601, LastSeen: 7199}},
	{Bucket: 3600, RowKey: RowKey{Host: "a.example", Action: "direct", Rule: "default", Source: "local", Interface: "wifi"},
		Counts: Counts{Connects: 3, HTTPRequests: 1, Failures: 1, BytesUp: 10, BytesDown: 200, FirstSeen: 3601, LastSeen: 3900}},
	{Bucket: 3600, RowKey: RowKey{Host: "b.example", Action: "upstream", Upstream: "gateway", Rule: "restricted", Source: "remote"},
		Counts: Counts{Connects: 2, BytesUp: 5, BytesDown: 50, FirstSeen: 3700, LastSeen: 3800}},
	{Bucket: 3600, RowKey: RowKey{Host: "pc1.internal.example", Action: "upstream", Upstream: "gateway", Rule: "restricted", Source: "local", Interface: "eth-a"},
		Counts: Counts{Connects: 14, Failures: 1, BytesUp: 96 << 20, BytesDown: 1 << 30, FirstSeen: 3605, LastSeen: 7100}},
	{Bucket: 7200, RowKey: RowKey{Host: "c.example", Action: "block", Rule: "ads", Source: "local"},
		Counts: Counts{Connects: 4, FirstSeen: 7201, LastSeen: 7300}},
	{Bucket: 7200, RowKey: RowKey{Host: "rdg.example", Action: "rd-gateway", Rule: "rdg", Source: "remote"},
		Counts: Counts{Connects: 2, BytesUp: 7, BytesDown: 9, FirstSeen: 7201, LastSeen: 7202}},
}

// writeOld creates a database at path as a binary of schema version
// version, 1 or 2, left it: WAL, incremental auto-vacuum, that version's
// table, and rows.
func writeOld(t *testing.T, path string, version int, rows []Row) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	schema := map[int]string{1: schemaV1, 2: schemaV2}[version]
	for _, q := range []string{"PRAGMA auto_vacuum = INCREMENTAL", "PRAGMA journal_mode = WAL", schema,
		fmt.Sprintf("PRAGMA user_version = %d", version)} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for _, r := range rows {
		if _, err := db.Exec(insertOld, r.Bucket, r.Host, r.Action, r.Upstream, r.Rule, r.Source, r.Interface,
			r.Connects, r.HTTPRequests, r.Failures, r.BytesUp, r.BytesDown, r.FirstSeen, r.LastSeen); err != nil {
			t.Fatal(err)
		}
	}
	// A version 1 table refuses rd-gateway.
	if version == 1 {
		if _, err := db.Exec(insertOld, 3600, "rdg.example", "rd-gateway", "", "rdg", "remote", "", 1, 0, 0, 0, 0, 3601, 3601); err == nil {
			t.Fatal("the version 1 table accepted rd-gateway")
		}
	}
}

// writeV1 creates a version 1 database at path with v1Rows.
func writeV1(t *testing.T, path string) { writeOld(t, path, 1, v1Rows) }

// writeV2 creates a version 2 database at path with v2Rows.
func writeV2(t *testing.T, path string) { writeOld(t, path, 2, v2Rows) }

// column is one column of a table as PRAGMA table_info gives it.
type column struct {
	name, typ, dflt string
	notNull         bool
	pk              int // position in the primary key, 0 outside it
}

// columns returns the columns of host_hour.
func columns(t *testing.T, db *sql.DB) []column {
	t.Helper()
	rs, err := db.Query("PRAGMA table_info(host_hour)")
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	var out []column
	for rs.Next() {
		var c column
		var cid int
		var dflt sql.NullString
		if err := rs.Scan(&cid, &c.name, &c.typ, &c.notNull, &dflt, &c.pk); err != nil {
			t.Fatal(err)
		}
		c.dflt = dflt.String
		out = append(out, c)
	}
	return out
}

// keyOf returns the primary key's columns in key order.
func keyOf(cols []column) []string {
	key := make([]string, len(cols))
	n := 0
	for _, c := range cols {
		if c.pk > 0 {
			key[c.pk-1] = c.name
			n++
		}
	}
	return key[:n]
}

// tableKind returns whether host_hour is STRICT and WITHOUT ROWID, from
// PRAGMA table_list, and the names of the database's tables.
func tableKind(t *testing.T, db *sql.DB) (strict, withoutRowid bool, tables []string) {
	t.Helper()
	rs, err := db.Query("PRAGMA main.table_list")
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	for rs.Next() {
		var schema, name, typ string
		var ncol, wr, st int
		if err := rs.Scan(&schema, &name, &typ, &ncol, &wr, &st); err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(name, "sqlite_") {
			continue
		}
		tables = append(tables, name)
		if name == "host_hour" {
			strict, withoutRowid = st == 1, wr == 1
		}
	}
	return strict, withoutRowid, tables
}

// v3Key is the primary key of schema version 3 (TASK-0065).
var v3Key = []string{"bucket", "host", "action", "upstream", "rule", "source", "interface", "forward"}

// checkV3 checks that db holds exactly the version 3 table: forward as
// the last column of the primary key, NOT NULL with an empty default,
// STRICT, WITHOUT ROWID, with WAL and incremental auto-vacuum, at
// user_version 3.
func checkV3(t *testing.T, db *sql.DB) {
	t.Helper()
	for name, want := range map[string]string{"user_version": "3", "journal_mode": "wal", "auto_vacuum": "2"} {
		if got := pragma(t, db, name); got != want {
			t.Errorf("PRAGMA %s = %s, want %s", name, got, want)
		}
	}
	cols := columns(t, db)
	if key := keyOf(cols); !reflect.DeepEqual(key, v3Key) {
		t.Errorf("primary key %v, want %v", key, v3Key)
	}
	var fwd *column
	for i := range cols {
		if cols[i].name == "forward" {
			fwd = &cols[i]
		}
	}
	if len(cols) != 15 || fwd == nil || fwd.typ != "TEXT" || !fwd.notNull || fwd.dflt != "''" {
		t.Errorf("columns %+v", cols)
	}
	strict, wr, tables := tableKind(t, db)
	if !strict || !wr || !reflect.DeepEqual(tables, []string{"host_hour"}) {
		t.Errorf("tables %v, host_hour strict %v without rowid %v", tables, strict, wr)
	}
}

// TestStoreMigration checks the migration of design 0005 D2 and 0013 D13
// from version 1: a version 1 database with rows opens as version 3, in
// one transaction that takes both steps and keeps every row with forward
// empty; its action CHECK takes rd-gateway and still refuses other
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
	checkV3(t, s.db)
	rows, err := s.Rows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rows, v1Rows) {
		t.Errorf("rows after the migration:\n got %+v\nwant %+v", rows, v1Rows)
	}
	var sqlText string
	if err := s.db.QueryRow("SELECT sql FROM sqlite_schema WHERE name = 'host_hour'").Scan(&sqlText); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sqlText, "'block', 'rd-gateway')") {
		t.Errorf("schema after the migration:\n%s", sqlText)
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

// TestStoreMigrationV3 checks the step from version 2 to 3 (design 0005
// D2, S8): a version 2 database with rows of each action, a folded row,
// and interfaces opens as version 3 in one step that keeps every row with
// forward empty; the table has forward as the last column of its primary
// key and stays STRICT and WITHOUT ROWID; WAL and incremental auto-vacuum
// stay set; two rows that differ only in forward stay apart, and each
// upsert adds to its own; and reopening changes nothing.
func TestStoreMigrationV3(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "stats.db")
	writeV2(t, path)
	s, err := OpenStore(ctx, path)
	if err != nil {
		t.Fatalf("open a version 2 database: %v", err)
	}
	checkV3(t, s.db)
	rows, err := s.Rows(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rows, v2Rows) {
		t.Errorf("rows after the migration:\n got %+v\nwant %+v", rows, v2Rows)
	}

	// A forward's row and a row that differs only in forward, the
	// migrated one, stay apart; each upsert adds to its own row.
	old := v2Rows[3]
	fwd := old
	fwd.Forward = "rdp-pc1"
	fwd.Counts = Counts{Connects: 1, BytesUp: 100, BytesDown: 1000, FirstSeen: 3700, LastSeen: 3700}
	more := old
	more.Counts = Counts{Connects: 1, Failures: 1, FirstSeen: 3500, LastSeen: 7150}
	for _, batch := range [][]Row{{fwd}, {fwd, more}} {
		if err := s.Write(ctx, batch); err != nil {
			t.Fatal(err)
		}
	}
	want := append([]Row{}, v2Rows[:4]...)
	want[3].Counts = Counts{Connects: 15, Failures: 2, BytesUp: 96 << 20, BytesDown: 1 << 30, FirstSeen: 3500, LastSeen: 7150}
	fwd2 := fwd
	fwd2.Counts = Counts{Connects: 2, BytesUp: 200, BytesDown: 2000, FirstSeen: 3700, LastSeen: 3700}
	want = append(append(want, fwd2), v2Rows[4:]...)
	rows, _ = s.Rows(ctx)
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("rows after the upserts:\n got %+v\nwant %+v", rows, want)
	}
	s.Close()

	s, err = OpenStore(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	checkV3(t, s.db)
	if rows, _ := s.Rows(ctx); !reflect.DeepEqual(rows, want) {
		t.Errorf("reopened:\n got %+v\nwant %+v", rows, want)
	}
}

// schemaOf returns the CREATE statement of host_hour, the database's
// user_version, and its number of rows.
func schemaOf(t *testing.T, db *sql.DB) (string, string, int) {
	t.Helper()
	var text string
	var n int
	if err := db.QueryRow("SELECT sql FROM sqlite_schema WHERE name = 'host_hour'").Scan(&text); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT count(*) FROM host_hour").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return text, pragma(t, db, "user_version"), n
}

// openRaw opens the database at path with one connection and no
// migration.
func openRaw(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	return db
}

// TestStoreMigrationAtomic checks S9 of design 0005: a step that fails
// leaves the database as it was, a version 2 database and a version 1
// database alike, with its version, table, and rows; a failure in the
// step to version 3 also undoes the step to version 2 that ran before it
// in the same transaction; and the step to version 2 alone still creates
// the version 2 table, without forward, from the definition kept with
// that step.
func TestStoreMigrationAtomic(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name    string
		version int
		rows    int
		// block is the statement that makes a step fail.
		block, step string
	}{
		// A view of host_hour makes the last statement of a step, the
		// rename, fail after the copy and the drop have run: SQLite
		// checks every view when it renames a table.
		{"view, version 2", 2, len(v2Rows), "CREATE VIEW recent AS SELECT host FROM host_hour", "from version 2 to 3"},
		{"view, version 1", 1, len(v1Rows), "CREATE VIEW recent AS SELECT host FROM host_hour", "from version 1 to 2"},
		// A table in the way of the step to version 3 fails its first
		// statement, after the step to version 2 has run.
		{"second step, version 1", 1, len(v1Rows), "CREATE TABLE host_hour_v3 (x INTEGER)", "from version 2 to 3"},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "stats.db")
			if c.version == 1 {
				writeV1(t, path)
			} else {
				writeV2(t, path)
			}
			db := openRaw(t, path)
			if _, err := db.Exec(c.block); err != nil {
				t.Fatal(err)
			}
			before, _, _ := schemaOf(t, db)
			if _, err := migrate(ctx, db, 3); err == nil || !strings.Contains(err.Error(), c.step) {
				t.Fatalf("migration with %q in the way: %v", c.block, err)
			}
			text, v, n := schemaOf(t, db)
			if text != before || v != fmt.Sprint(c.version) || n != c.rows {
				t.Errorf("after a failed migration: user_version %s, %d rows, table\n%s", v, n, text)
			}
			if strings.Contains(text, "forward") || c.version == 1 && strings.Contains(text, "rd-gateway") {
				t.Errorf("the table changed:\n%s", text)
			}
		})
	}

	t.Run("version 2 alone", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "stats.db")
		writeV1(t, path)
		db := openRaw(t, path)
		if _, err := migrate(ctx, db, 2); err != nil {
			t.Fatal(err)
		}
		cols := columns(t, db)
		want := []string{"bucket", "host", "action", "upstream", "rule", "source", "interface"}
		if key := keyOf(cols); len(cols) != 14 || !reflect.DeepEqual(key, want) || pragma(t, db, "user_version") != "2" {
			t.Errorf("the step to version 2: user_version %s, key %v, columns %+v", pragma(t, db, "user_version"), key, cols)
		}
		if _, err := db.Exec(insertOld, 3600, "rdg.example", "rd-gateway", "", "rdg", "remote", "", 1, 0, 0, 0, 0, 3601, 3601); err != nil {
			t.Errorf("the version 2 table refuses rd-gateway: %v", err)
		}
		if strict, wr, _ := tableKind(t, db); !strict || !wr {
			t.Errorf("version 2 table: strict %v, without rowid %v", strict, wr)
		}
	})
}

// newerThan checks the downgrade consequence of design 0005 D2 (S10): a
// version 3 database is newer than a binary of schema version known
// knows, so that binary refuses it with ErrNewerSchema and leaves it byte
// for byte untouched, which makes statistics unavailable (S5).
func newerThan(t *testing.T, known int) {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "stats.db")
	s, err := OpenStore(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	rows := append([]Row{}, v2Rows...)
	rows[3].Forward = "rdp-pc1"
	if err := s.Write(ctx, rows); err != nil {
		t.Fatal(err)
	}
	s.Close()
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	db := openRaw(t, path)
	_, err = migrate(ctx, db, known)
	if want := fmt.Sprintf("version 3, this binary knows %d", known); !errors.Is(err, ErrNewerSchema) || !strings.Contains(err.Error(), want) {
		t.Errorf("version %d rules on a version 3 database: %v", known, err)
	}
	db.Close()
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Error("the version 3 database changed")
	}
}

// TestStoreNewerThanVersion1 checks S10 for a binary of schema version 1
// (0.4.0 and earlier).
func TestStoreNewerThanVersion1(t *testing.T) { newerThan(t, 1) }

// TestStoreNewerThanVersion2 checks S10 for a binary of schema version 2
// (0.5.0 and 0.5.1).
func TestStoreNewerThanVersion2(t *testing.T) { newerThan(t, 2) }

// TestStoreMigrationRace replays the interleaving of OI-0006 BJ-R1 with
// migrateHook: an opener reads version 1 before its transaction, and
// before it takes the write lock another opener migrates the database to
// version 3 and writes a forward's row. The first opener then decides
// from the version it reads inside its transaction: a binary of version
// 3 does nothing, and a binary of version 2 refuses the database with
// ErrNewerSchema. Neither runs a step on the version 3 table, so the
// version, the table, and the forward's row stay.
func TestStoreMigrationRace(t *testing.T) {
	ctx := context.Background()
	fwd := Row{Bucket: 3600, RowKey: RowKey{Host: "pc1.internal.example", Action: "upstream", Upstream: "gateway", Rule: "restricted",
		Source: "local", Forward: "rdp-pc1"}, Counts: Counts{Connects: 1, BytesUp: 100, BytesDown: 1000, FirstSeen: 3700, LastSeen: 3700}}
	want := append(append([]Row{}, v1Rows[:2]...), fwd, v1Rows[2])
	for _, c := range []struct {
		name  string
		known int
	}{{"version 3", 3}, {"version 2", 2}} {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "stats.db")
			writeV1(t, path)
			db, err := openDB(path, 1, "_txlock", "immediate")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.Close() })
			var other bool
			migrateHook = func() {
				// The other opener's own migrate passes here too.
				migrateHook = nil
				other = true
				s, err := OpenStore(ctx, path)
				if err != nil {
					t.Fatalf("the other opener: %v", err)
				}
				defer s.Close()
				if err := s.Write(ctx, []Row{fwd}); err != nil {
					t.Fatal(err)
				}
			}
			t.Cleanup(func() { migrateHook = nil })
			migrated, err := migrate(ctx, db, c.known)
			if !other {
				t.Fatal("the hook did not run")
			}
			switch {
			case c.known == 3 && (err != nil || migrated):
				t.Errorf("version 3 after the other opener: migrated %v, %v", migrated, err)
			case c.known == 2 && (!errors.Is(err, ErrNewerSchema) || !strings.Contains(err.Error(), "version 3, this binary knows 2")):
				t.Errorf("version 2 after the other opener: migrated %v, %v", migrated, err)
			}
			checkV3(t, db)
			s, err := OpenStore(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if rows, err := s.Rows(ctx); err != nil || !reflect.DeepEqual(rows, want) {
				t.Errorf("rows %v:\n got %+v\nwant %+v", err, rows, want)
			}
		})
	}
}

// TestStoreMigrationLocked checks OI-0006 BJ-R4: while another connection
// holds the write lock, the migration of a version 2 database runs out of
// its time at the start of its transaction with an error that names the
// migration, and leaves the database at version 2.
func TestStoreMigrationLocked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stats.db")
	writeV2(t, path)
	holder := openRaw(t, path)
	c, err := holder.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.ExecContext(context.Background(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	db, err := openDB(path, 1, "_txlock", "immediate")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := migrate(ctx, db, 3); err == nil || !strings.HasPrefix(err.Error(), "migrate the statistics schema from version 2 to 3: ") {
		t.Errorf("migration under another writer's lock: %v", err)
	}
	if _, err := c.ExecContext(context.Background(), "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	c.Close()
	if v := pragma(t, db, "user_version"); v != "2" {
		t.Errorf("user_version %s after the failed migration", v)
	}
}

// TestStoreMigrationWAL checks OI-0006 BJ-R3 (design 0005 D2): the step
// from version 2 to 3 rebuilds a table of 20,000 rows, which grows the
// WAL to about the table's size, and OpenStore then truncates it, so the
// -wal file is empty while the store is open.
func TestStoreMigrationWAL(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "stats.db")
	buildV2(t, path, 20000)
	s, err := OpenStore(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v := pragma(t, s.db, "user_version"); v != "3" {
		t.Fatalf("user_version %s after OpenStore", v)
	}
	fi, err := os.Stat(path + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	if fi.Size() != 0 {
		t.Errorf("the -wal file has %d bytes after the migration, want 0", fi.Size())
	}
}

// buildV2 creates a version 2 database at path with n rows as D3's
// figures have them: 1,000 hosts an hour, each with an 8-byte interface
// name, in consecutive hours, written in key order by one statement and
// checkpointed, so that the file holds every row.
func buildV2(tb testing.TB, path string, n int) {
	tb.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		tb.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, q := range []string{"PRAGMA auto_vacuum = INCREMENTAL", "PRAGMA journal_mode = WAL", schemaV2, "PRAGMA user_version = 2"} {
		if _, err := db.Exec(q); err != nil {
			tb.Fatalf("%s: %v", q, err)
		}
	}
	const fill = `WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM n WHERE i + 1 < ?)
INSERT INTO host_hour
SELECT 1764028800 + (i / 1000) * 3600, printf('host%04d.cdn.example.com', i % 1000), 'direct', '', 'default', 'local',
  'eth-wifi', i % 7, i % 3, i % 2, i * 37 % 100000, i * 7919 % 10000000, 1764028800 + (i / 1000) * 3600 + 60,
  1764028800 + (i / 1000) * 3600 + 3000
FROM n`
	if _, err := db.Exec(fill, n); err != nil {
		tb.Fatal(err)
	}
	if _, err := db.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		tb.Fatal(err)
	}
}

// BenchmarkStoreMigration measures S14 of design 0005: OpenStore of a
// version 2 database of 720,000 and of 2,160,000 rows, D3's 30- and
// 90-day caps, which takes the step to version 3 that rebuilds the
// table, through the modernc driver that cuttle uses. Each iteration
// opens a fresh copy of the database; the time per operation is the
// migration's time, and the database's size is reported as MiB. Run it
// without the race detector:
//
//	go test -run '^$' -bench BenchmarkStoreMigration -benchtime 1x ./internal/stats
func BenchmarkStoreMigration(b *testing.B) {
	ctx := context.Background()
	for _, n := range []int{720000, 2160000} {
		b.Run(fmt.Sprintf("rows=%d", n), func(b *testing.B) {
			dir := b.TempDir()
			src := filepath.Join(dir, "v2.db")
			buildV2(b, src, n)
			data, err := os.ReadFile(src)
			if err != nil {
				b.Fatal(err)
			}
			b.ResetTimer()
			for i := range b.N {
				b.StopTimer()
				path := filepath.Join(dir, fmt.Sprintf("run%d.db", i))
				if err := os.WriteFile(path, data, 0o600); err != nil {
					b.Fatal(err)
				}
				b.StartTimer()
				s, err := OpenStore(ctx, path)
				b.StopTimer()
				if err != nil {
					b.Fatal(err)
				}
				var rows int
				if err := s.db.QueryRow("SELECT count(*) FROM host_hour WHERE forward = ''").Scan(&rows); err != nil || rows != n ||
					pragma(b, s.db, "user_version") != "3" {
					b.Fatalf("after the migration: %d rows, %v", rows, err)
				}
				s.Close()
				for _, p := range []string{path, path + "-wal", path + "-shm"} {
					os.Remove(p)
				}
			}
			// After the loop: ResetTimer drops the metrics reported
			// before it.
			b.ReportMetric(float64(len(data))/(1<<20), "MiB")
		})
	}
}
