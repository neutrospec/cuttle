package stats

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/neutrospec/cuttle/internal/sysx"
	_ "modernc.org/sqlite" // pure Go, no cgo (design 0002 D1)
)

// SchemaVersion is the user_version of the schema this binary writes
// (design 0005 D2). Version 2 adds the action rd-gateway (design 0013
// D13), and version 3 the column forward (TASK-0065).
const SchemaVersion = 3

// ErrNewerSchema means the database has a newer schema than this binary
// knows; it is left untouched.
var ErrNewerSchema = errors.New("statistics database has a newer schema")

// Retention batches (design 0005 D3).
const (
	pruneBatch  = 5000
	vacuumPages = 1000
)

// tableV2SQL is the host_hour table of schema version 2 under a name,
// which the step from version 1 creates. It stays as version 2 had it,
// whatever later versions change, so that each user_version names
// exactly one table (design 0005 D2).
const tableV2SQL = `CREATE TABLE %s (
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

// tableV3SQL is the host_hour table of schema version 3 under a name,
// which the step from version 2 creates and a new database gets: the
// version 2 table with the column forward as the last column of the
// primary key (TASK-0065). A later version adds a step with a table of
// its own and leaves this one as it is.
const tableV3SQL = `CREATE TABLE %s (
  bucket        INTEGER NOT NULL,
  host          TEXT    NOT NULL,
  action        TEXT    NOT NULL CHECK (action IN ('direct', 'upstream', 'block', 'rd-gateway')),
  upstream      TEXT    NOT NULL DEFAULT '',
  rule          TEXT    NOT NULL,
  source        TEXT    NOT NULL CHECK (source IN ('local', 'remote')),
  interface     TEXT    NOT NULL DEFAULT '',
  forward       TEXT    NOT NULL DEFAULT '',
  connects      INTEGER NOT NULL DEFAULT 0,
  http_requests INTEGER NOT NULL DEFAULT 0,
  failures      INTEGER NOT NULL DEFAULT 0,
  bytes_up      INTEGER NOT NULL DEFAULT 0,
  bytes_down    INTEGER NOT NULL DEFAULT 0,
  first_seen    INTEGER NOT NULL,
  last_seen     INTEGER NOT NULL,
  PRIMARY KEY (bucket, host, action, upstream, rule, source, interface, forward)
) STRICT, WITHOUT ROWID`

// createTable is the host_hour table of the current schema, the table of
// the last migration step.
var createTable = fmt.Sprintf(tableV3SQL, "host_hour")

// migrations[i] takes the schema from version i+1 to i+2; each runs in
// the transaction of migrate, which then sets user_version (design 0005
// D2). SQLite cannot change a CHECK constraint or a primary key in place,
// so each step rebuilds the table with every row: it creates the table of
// its own target version under another name, copies the rows, drops the
// old table, and renames the new one.
var migrations = []string{
	// 1 to 2: the action rd-gateway (design 0013 D13).
	fmt.Sprintf(tableV2SQL, "host_hour_v2") + `;
INSERT INTO host_hour_v2 (bucket, host, action, upstream, rule, source, interface,
  connects, http_requests, failures, bytes_up, bytes_down, first_seen, last_seen)
SELECT bucket, host, action, upstream, rule, source, interface,
  connects, http_requests, failures, bytes_up, bytes_down, first_seen, last_seen
FROM host_hour;
DROP TABLE host_hour;
ALTER TABLE host_hour_v2 RENAME TO host_hour`,
	// 2 to 3: the column forward, empty for every earlier row (TASK-0065).
	fmt.Sprintf(tableV3SQL, "host_hour_v3") + `;
INSERT INTO host_hour_v3 (bucket, host, action, upstream, rule, source, interface, forward,
  connects, http_requests, failures, bytes_up, bytes_down, first_seen, last_seen)
SELECT bucket, host, action, upstream, rule, source, interface, '',
  connects, http_requests, failures, bytes_up, bytes_down, first_seen, last_seen
FROM host_hour;
DROP TABLE host_hour;
ALTER TABLE host_hour_v3 RENAME TO host_hour`,
}

// rowKeyColumns are the columns of a row's key in primary-key order. Every
// statement that names the key names all of them: the upsert's conflict
// target, the key tuple of the retention batches, and the order of Rows
// (design 0005 D2).
const rowKeyColumns = "bucket, host, action, upstream, rule, source, interface, forward"

const upsert = `INSERT INTO host_hour VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (` + rowKeyColumns + `)
DO UPDATE SET
  connects      = connects      + excluded.connects,
  http_requests = http_requests + excluded.http_requests,
  failures      = failures      + excluded.failures,
  bytes_up      = bytes_up      + excluded.bytes_up,
  bytes_down    = bytes_down    + excluded.bytes_down,
  first_seen    = min(first_seen, excluded.first_seen),
  last_seen     = max(last_seen,  excluded.last_seen)`

var pruneRows = fmt.Sprintf(`DELETE FROM host_hour
WHERE (%[1]s) IN (
  SELECT %[1]s
  FROM host_hour WHERE bucket < ? LIMIT %[2]d)`, rowKeyColumns, pruneBatch)

// Store is the SQLite statistics database (design 0005 D2). It holds a
// single writer connection and a pool of read-only connections for the
// dashboard queries, which WAL lets run while the writer writes.
type Store struct {
	db     *sql.DB
	reader *sql.DB
	path   string
}

// readerConns bounds the read-only connections.
const readerConns = 2

// OpenStore opens or creates the database at path private to the user,
// sets the per-connection PRAGMAs, and creates or checks the schema. A
// database with a newer user_version gives ErrNewerSchema and is left
// untouched.
func OpenStore(ctx context.Context, path string) (*Store, error) {
	if err := sysx.MkdirAllPrivate(filepath.Dir(path)); err != nil {
		return nil, err
	}
	if err := prepareFile(path); err != nil {
		return nil, err
	}
	db, err := openDB(path, 1, "_txlock", "immediate")
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, path: path}
	if err := migrate(ctx, db, SchemaVersion); err != nil {
		db.Close()
		return nil, err
	}
	// The reader opens after the migration, so it never creates the file
	// or the schema.
	s.reader, err = openDB(path, readerConns, "_pragma", "query_only(1)")
	if err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// openDB opens a pool of at most conns connections to the database with
// the per-connection PRAGMAs of design 0005 D2 and one more query
// parameter.
func openDB(path string, conns int, key, value string) (*sql.DB, error) {
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "synchronous(NORMAL)")
	q.Add(key, value)
	db, err := sql.Open("sqlite", dsnFor(path, q, sysx.Host() == sysx.Windows))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(conns)
	db.SetMaxIdleConns(conns)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)
	return db, nil
}

// dsnFor returns the SQLite URI of the database at path with the query
// q. On Windows the backslashes become slashes and a path that starts with
// a drive letter gets a leading slash, which gives file:///C:/..., the form
// that SQLite reads on Windows; otherwise url.URL would percent-encode the
// backslashes into a path without a leading slash, and SQLite would read
// the drive as the URI's authority and refuse the file (design 0011 D4).
func dsnFor(path string, q url.Values, windows bool) string {
	if windows {
		path = strings.ReplaceAll(path, `\`, "/")
		if len(path) >= 2 && path[1] == ':' {
			path = "/" + path
		}
	}
	return (&url.URL{Scheme: "file", Path: path, RawQuery: q.Encode()}).String()
}

// prepareFile creates the database file private to the user before SQLite
// opens it, so the -wal and -shm files, which SQLite creates with the
// database file's mode on darwin, are 0600 too; on Windows they inherit
// from the directory instead (DirWarning). An existing file and its -wal
// and -shm files become private: on darwin they lose any group and other
// permissions (design 0006 D1), and on Windows they get the file DACL after
// their owner passes the TrustedOwner rule (design 0011 D5); an untrusted
// owner makes the statistics unavailable with that reason.
func prepareFile(path string) error {
	f, err := sysx.OpenPrivate(path, os.O_RDWR|os.O_CREATE)
	if err != nil {
		return err
	}
	f.Close()
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		if err := sysx.MakePrivate(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// DirWarning returns why new statistics files in the directory of path
// may be readable by other accounts, or "": on Windows SQLite creates the
// -wal and -shm files itself, so they inherit the directory's DACL, and a
// directory that fails the PrivateDir rule makes cuttle serve log one
// warning (design 0011 D5). On darwin they take the database file's mode,
// and it returns "" without a check.
func DirWarning(path string) string { return dirWarningFor(sysx.Host(), path, sysx.CheckPath) }

// dirWarningFor is DirWarning with platform p's rule and the check passed
// in.
func dirWarningFor(p sysx.Platform, path string, check func(string, sysx.Rule) (sysx.Problem, error)) string {
	if p.OrHost() != sysx.Windows {
		return ""
	}
	pr, err := check(filepath.Dir(path), sysx.PrivateDir)
	switch {
	case err != nil:
		return err.Error()
	case !pr.OK():
		return pr.String()
	}
	return ""
}

// migrate creates the schema in a new database, migrates an older one to
// version known in one transaction that keeps every row, and refuses a
// newer one, which it leaves untouched (design 0005 D2). known is the
// version this binary writes, SchemaVersion outside tests. WAL and
// incremental auto-vacuum persist in the file and are set when it is
// created, auto-vacuum before the first table.
func migrate(ctx context.Context, db *sql.DB, known int) error {
	var v int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	switch {
	case v > known:
		return fmt.Errorf("%w: version %d, this binary knows %d", ErrNewerSchema, v, known)
	case v == known:
		return nil
	case v > 0:
		return upgrade(ctx, db, v, known)
	}
	var tables int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema").Scan(&tables); err != nil {
		return fmt.Errorf("read schema: %w", err)
	}
	if tables != 0 {
		return errors.New("statistics database has tables but no schema version")
	}
	if _, err := db.ExecContext(ctx, "PRAGMA auto_vacuum = INCREMENTAL"); err != nil {
		return fmt.Errorf("set auto_vacuum: %w", err)
	}
	var mode string
	if err := db.QueryRowContext(ctx, "PRAGMA journal_mode = WAL").Scan(&mode); err != nil {
		return fmt.Errorf("set journal_mode: %w", err)
	}
	if mode != "wal" {
		return fmt.Errorf("journal_mode is %q, not wal", mode)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, createTable); err != nil {
		return fmt.Errorf("create table: %w", err)
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", known)); err != nil {
		return err
	}
	return tx.Commit()
}

// upgrade runs the migrations from version from to version to in one
// transaction, which sets user_version last, so that a failure leaves the
// database as it was (design 0005 D2).
func upgrade(ctx context.Context, db *sql.DB, from, to int) error {
	if to-1 > len(migrations) {
		return fmt.Errorf("no migration of the statistics schema to version %d", to)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for v := from; v < to; v++ {
		if _, err := tx.ExecContext(ctx, migrations[v-1]); err != nil {
			return fmt.Errorf("migrate the statistics schema from version %d to %d: %w", v, v+1, err)
		}
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", to)); err != nil {
		return err
	}
	return tx.Commit()
}

// Path returns the database path.
func (s *Store) Path() string { return s.path }

// Write upserts rows in one transaction (design 0005 D2, D4).
func (s *Store) Write(ctx context.Context, rows []Row) error {
	if len(rows) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, upsert)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, r := range rows {
		if _, err := stmt.ExecContext(ctx, r.Bucket, r.Host, r.Action, r.Upstream, r.Rule, r.Source, r.Interface, r.Forward,
			r.Connects, r.HTTPRequests, r.Failures, r.BytesUp, r.BytesDown, r.FirstSeen, r.LastSeen); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Prune deletes the rows whose bucket is before cutoff in batches of 5,000
// rows, then frees up to 1,000 pages (design 0005 D3). It returns the
// number of rows deleted.
func (s *Store) Prune(ctx context.Context, cutoff int64) (int64, error) {
	var total int64
	for {
		res, err := s.db.ExecContext(ctx, pruneRows, cutoff)
		if err != nil {
			return total, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return total, err
		}
		total += n
		if n < pruneBatch {
			break
		}
	}
	_, err := s.db.ExecContext(ctx, fmt.Sprintf("PRAGMA incremental_vacuum(%d)", vacuumPages))
	return total, err
}

// Rows returns every row in key order.
func (s *Store) Rows(ctx context.Context) ([]Row, error) {
	rs, err := s.db.QueryContext(ctx, `SELECT `+rowKeyColumns+`,
  connects, http_requests, failures, bytes_up, bytes_down, first_seen, last_seen
FROM host_hour ORDER BY `+rowKeyColumns)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	var out []Row
	for rs.Next() {
		var r Row
		if err := rs.Scan(&r.Bucket, &r.Host, &r.Action, &r.Upstream, &r.Rule, &r.Source, &r.Interface, &r.Forward,
			&r.Connects, &r.HTTPRequests, &r.Failures, &r.BytesUp, &r.BytesDown, &r.FirstSeen, &r.LastSeen); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rs.Err()
}

// Close closes the database.
func (s *Store) Close() error {
	rerr := s.reader.Close()
	if err := s.db.Close(); err != nil {
		return err
	}
	return rerr
}
