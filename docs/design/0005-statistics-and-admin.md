# 0005 — Statistics and admin

**Status** — Proposed (TASK-0001, 2026-11-25; revised in iteration 2).

**Amended** — TASK-0065 (2026-12-15; the user approved the
[prototype](0013-prototype.html) on 2026-12-15; implemented by the
same task) adds statistics per forward: the column `forward` (D1),
schema version 3 with its migration (D2), folding that keeps the
forward (D4), the forward filter, the totals per forward, and their
places on the overview and the domains page (D9), and criteria S8–S14
and A11–A14.

**Amended** — TASK-0071 (2026-12-23; the updated
[prototype](0013-prototype.html) awaits the user's approval, and nothing
is built before it) gives the Forwards page the presets of D9 for its
traffic column ([0013 D14][d13-window]), with criteria A15–A18.

## Context

The operator wants a dashboard of traffic over a chosen period: which
domains went to each upstream proxy, which went direct, and which were
blocked. The dashboard and the settings page require a password and are
reachable from the same Mac only. Storage stays at SQLite or lighter.

This record defines the statistics data, schema, write path, retention, the
admin listener, authentication, sessions, CSRF protection, the dashboard,
and settings management. Live counters are defined in
[0002 D7][d2-7] and configuration editing rules in
[0004](0004-configuration-and-reload.md).

## Decisions

### D1. Recorded data

cuttle aggregates per hour, host, action, upstream, rule, source class,
interface, and forward.

| Field | Meaning |
| --- | --- |
| `host` | Normalized name or IP literal ([0002 D3][d2-3]); IPv6 without brackets; `*` for folded rows (D4) |
| `action`, `upstream` | Route taken, `direct`, `upstream`, `block`, or `rd-gateway` for a connection handed to the RD Gateway ([0013 D13][d13-13]); `upstream` is empty unless the action is `upstream` |
| `rule` | Rule name, or `default`, `remote-default`, `port`, `remote-direct` |
| `source` | `local` or `remote` ([0003 D10][d3-10]) |
| `interface` | The interface that carried the outbound connection: a configured interface name, `other`, or empty without one, with the decision-log value of [0008 D15][d8-15] |
| `forward` | The name of the forward whose listener accepted the connection ([0013 D2][d13-2]), as the configuration in force when it was accepted names it, whatever the route and outcome; empty for `CONNECT` tunnels, plain HTTP, and RD Gateway channels ([0013 D13][d13-13]) |
| `connects` | `CONNECT` decisions, and the decisions of forwards' connections and RD Gateway channels ([0013 D13][d13-13]) |
| `http_requests` | Plain-HTTP decisions |
| `failures` | Decisions with outcome `loop`, `dns_error`, `prohibited`, `refused`, `timeout`, `unavailable`, `no_interface`, `upstream_status`, `upstream_protocol`, or `internal` |
| `bytes_up`, `bytes_down` | Bytes per [0002 D7][d2-7] |
| `first_seen`, `last_seen` | Unix seconds of the first and last decision or byte transfer in the hour |

Not recorded: malformed requests and rejected connections, which have no
host and appear only in live counters and the log; ports; client
addresses; listener addresses; paths and other request content. A
forward's name is the operator's own configuration: it says which
forward accepted a connection, never which client made it. The database
is a host-level browsing history for the retention period and is kept
with mode 0600, or on Windows the private DACL of
[0011 D5](0011-windows-platform.md#d5-private-files-and-directories) (D4).

### D2. Schema

The database is `$XDG_STATE_HOME/cuttle/stats.db`
([0006 D1][d6-1]), opened with modernc.org/sqlite
([research 0001 §6][r1-6]).

```sql
PRAGMA journal_mode = WAL;     -- persistent; set when the file is created
PRAGMA auto_vacuum = INCREMENTAL;  -- set before the first table
PRAGMA synchronous = NORMAL;   -- per connection
PRAGMA busy_timeout = 5000;    -- per connection
PRAGMA user_version = 3;       -- schema version

CREATE TABLE host_hour (
  bucket        INTEGER NOT NULL,  -- start of the UTC hour, Unix seconds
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
) STRICT, WITHOUT ROWID;
```

Version 3 adds the column `forward` and makes it the last column of the
primary key (TASK-0065), so that a forward's connections and the
`CONNECT` tunnels to the same host in the same hour, route, rule,
source, and interface are separate rows. Version 2 added the action
`rd-gateway`, the route of connections handed to the RD Gateway
([0013 D13][d13-13]; made in TASK-0053 iteration 2). Version 1 had the
version 2 table with `CHECK (action IN ('direct', 'upstream',
'block'))`, and version 2 had the version 3 table without `forward`.

Each flushed key is one upsert, with the values in column order:
`bucket`, `host`, `action`, `upstream`, `rule`, `source`, `interface`,
`forward`, then the counts and times. Every statement that names the key
names all eight columns: the upsert's conflict target, the key tuple of
the retention batches (D3), and the order of the rows a test reads back.

```sql
INSERT INTO host_hour VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (bucket, host, action, upstream, rule, source, interface, forward)
DO UPDATE SET
  connects      = connects      + excluded.connects,
  http_requests = http_requests + excluded.http_requests,
  failures      = failures      + excluded.failures,
  bytes_up      = bytes_up      + excluded.bytes_up,
  bytes_down    = bytes_down    + excluded.bytes_down,
  first_seen    = min(first_seen, excluded.first_seen),
  last_seen     = max(last_seen,  excluded.last_seen);
```

A dashboard window is a range scan on the primary key prefix:

```sql
SELECT host, sum(connects) + sum(http_requests), sum(failures),
       sum(bytes_up), sum(bytes_down), min(first_seen), max(last_seen)
FROM host_hour
WHERE bucket >= :from AND bucket < :to
  AND action = 'upstream' AND upstream = :name
GROUP BY host
ORDER BY sum(bytes_up) + sum(bytes_down) DESC
LIMIT 500 OFFSET :offset;
```

Migrations run at start inside a transaction and raise `user_version`. A
database with a newer `user_version` than the binary knows is left
untouched, and statistics are `unavailable` with that reason (S5).

The transaction takes the write lock (`BEGIN IMMEDIATE`) and reads
`user_version` again, and that value decides, not the one read before
it: equal to the binary's version, nothing is left to do; higher, the
database is newer and left untouched; lower, the steps run from that
version (S15). Another process may have migrated the database while this
one waited for the lock, and a step run on a table of another version
would rebuild it wrongly and could set the version back ([OI-0006][oi]
BJ-R1). This holds for 0.6.0 and later binaries and for every later
step. 0.5.0 and 0.5.1 still decide from the version they read before the
lock: one of them that starts at the moment a later binary migrates a
version 1 database can run its step to version 2 on the version 3 table,
which leaves a version 2 database with every row, on which the later
binary's writes fail until its next start migrates it again.

- Version 1 to 2: SQLite cannot change a CHECK constraint in place, so
  the migration creates the version 2 table under another name, copies
  every row into it, drops the old table, renames the new one to
  `host_hour`, and sets `user_version = 2`, all in one transaction; a
  failure at any step leaves the version 1 database as it was. WAL and
  incremental auto-vacuum persist in the file; the dropped table's pages
  return through the hourly `incremental_vacuum` (D3).
- Version 2 to 3: SQLite cannot change a primary key in place either,
  and a `WITHOUT ROWID` table's key is its primary key, so the migration
  rebuilds the table the same way: it creates the version 3 table under
  another name, copies every row into it with `forward = ''`, drops the
  old table, renames the new one, and sets `user_version = 3`, in one
  transaction that a failure leaves undone.
- A version 1 database takes both steps in that one transaction and
  opens as version 3. Each step creates the table of its own target
  version from a definition kept with that step, never from the current
  definition, so that each `user_version` names exactly one table: the
  step to version 2 still creates the version 2 table, without
  `forward`.
- Rows written before version 3 have no forward. A forward's totals
  therefore start at the upgrade, and its earlier connections stay
  counted under their target host only; the release notes say so.
- The rebuild holds a second copy of the table until it commits, so
  `stats.db` grows to about twice the table's size; the freed pages hold
  new rows or return through `incremental_vacuum` (D3), up to 1,000
  pages, about 4 MB, at start and every hour. The rebuild also writes
  every page of the new table to the WAL. SQLite's automatic checkpoints
  copy them into the database file but keep the `-wal` file at that
  size until the last connection closes, which is when cuttle stops, so
  after the migration commits cuttle runs `PRAGMA
  wal_checkpoint(TRUNCATE)` on its writer connection, which empties the
  `-wal` file (S16). A checkpoint that fails or that another process's
  reader blocks only logs the warning `statistics WAL not truncated
  after the migration; it shrinks when cuttle stops`.
- The migration runs at start after the control socket and before the
  listeners bind ([0006 D5][d6-5] step 6), within the 10 s that
  `cuttle serve` gives the statistics to open, migrate, and prune; a
  migration that runs out of that time rolls back, and statistics are
  `unavailable` with the reason until the next start tries again, so a
  database far beyond D3's caps, too large to copy in 10 s, stays
  `unavailable` at every start. With SQLite 3.55 through Python's
  `sqlite3` on the development Mac, the step copied 720,000 rows, D3's
  30-day cap, in 0.6 s and 2,160,000 rows, the 90-day cap, in 1.8 s;
  S14 measures it with the driver that cuttle uses.
- Downgrade: a binary of version 2 (0.5.0 and 0.5.1) or of version 1
  (0.4.0 and earlier) finds version 3 newer, leaves the file untouched,
  and runs with statistics `unavailable`, `statistics database has a
  newer schema: version 3, this binary knows 2` (S5). To record
  statistics with it again, the operator stops cuttle and removes
  `stats.db` with its `-wal` and `-shm` files, which loses the rows; the
  release notes say so ([0013 Changes to other records][d13-changes]).

### D3. Retention and size

- At start and every hour, cuttle deletes rows with `bucket` older than
  `stats.retention_days` (default 30, range 1–90) in batches of 5,000 rows,
  then runs `PRAGMA incremental_vacuum(1000)`. A row is older when its
  `bucket` is before the start of the current hour minus the retention,
  so the oldest kept hour began exactly `retention_days` days before the
  current one.
- `stats.max_hosts_per_hour` (default 1,000) bounds distinct hosts per hour
  (D4).

Expected size, assuming about 110 bytes per row on disk (assumption B3),
which includes a short interface name:

| Case | Rows | Size |
| --- | --- | --- |
| Typical: 300 hosts an hour for 12 hours a day, 30 days | 108,000 | about 12 MB |
| Cap: 1,000 hosts every hour, 30 days | 720,000 | about 79 MB |
| Cap with 90-day retention | 2,160,000 | about 238 MB |

A host that used several interfaces in one hour, for example after a
failover ([0008 D8][d8-8]), has one row per interface, so the typical case
can grow slightly; the cap bounds hosts, not rows. Likewise a forward's
target host has a row per forward beside its rows of `CONNECT` tunnels.
The column `forward` adds one byte to a row without a forward and the
name's length to a forward's row, so the figures stand.

The WAL file is checkpointed automatically and stays small at this write
rate; after the rebuild of a migration, cuttle truncates it (D2).

### D4. Write path

- The forwarding path updates an in-memory aggregator under a short
  mutex: once when a tunnel, an upgraded connection, or a plain-HTTP
  exchange starts relaying, which registers it for sampling, and once
  when its decision completes. It never calls SQLite.
- Bytes use the counters behind the decision line and the live counters.
  On each flush, the flusher takes the deltas of every registered
  exchange and adds them to the current hour; a completing exchange adds
  its final delta. A long tunnel therefore spreads its bytes over the
  hours in which they moved, with 10-second resolution.
- A decision counts in the hour in which it completes, as its decision
  line does, so a tunnel open across an hour boundary has bytes in both
  hours and its `connects` in the later one. `first_seen` and
  `last_seen` are the times at which the aggregator recorded a
  completion or a flush found bytes.
- Every 10 s and at shutdown, the flusher swaps the map and writes all keys
  in one transaction over a single writer connection. The shutdown flush
  has 1 s ([0006 D6][d6-6]); a write that is still waiting for a lock then
  gives up, and its rows are lost.
- If a write fails, the batch is merged back and retried at the next flush,
  `stats_write_errors_total` increases, and an error is logged at most once
  a minute. `cuttle status` and the dashboard show the last failed write
  since start with its time and message, as `stats_last_write_error` and
  `stats_last_write_error_at`; a later successful flush leaves it in place
  ([OI-0006][oi] Q-R5).
- More than 20,000 pending keys, or a host beyond `max_hosts_per_hour` for
  its hour, folds into host `*` with the same hour, action, upstream, rule,
  source, interface, and forward; `stats_folded_total` counts it. A
  forward's totals therefore stay exact when its target host folds. The
  host cap counts hosts seen since start, so after a restart within an
  hour it may admit up to twice the cap for that hour.
- If the database cannot be opened, migrated, or written at start, cuttle
  logs the reason and runs without statistics. `cuttle status` and the
  dashboard show `stats: unavailable` with the reason. Forwarding never
  depends on SQLite. The first retention run at start (D3) is the write
  check.
- Dashboard data lags traffic by at most one flush interval.
- The database file is created with mode 0600 before SQLite opens it, so
  SQLite gives its `-wal` and `-shm` files the same mode, and existing
  files lose their group and other bits. On Windows
  ([0011 D5](0011-windows-platform.md#d5-private-files-and-directories)) the database file is
  created with the protected file DACL, and each existing file gets it
  after its owner passes the trusted-owner rule; an owner outside the
  trusted principals makes statistics `unavailable` with that reason.
  SQLite creates `-wal` and `-shm` itself, so they inherit the directory's
  DACL, and `cuttle serve` logs one warning when that directory fails the
  private-directory rule.

### D5. Admin listener and Host allowlist

- The admin UI is a `net/http.Server` with a `ServeMux` on `admin.listen`,
  which must be a loopback literal (default `127.0.0.1:3129`); `""`
  disables it ([0004 D3][d4-3]). Header read timeout 10 s, idle timeout
  60 s.
- Before anything else, every request's `Host` must be `127.0.0.1:<port>`
  or `localhost:<port>`, or `[::1]:<port>` when listening on `::1`, with
  the listen port and without regard to case. Anything else gets `403`.
  This defeats DNS rebinding, which Go's server does not check by default
  ([research 0002 §7][r2-7]).
- Remote proxy clients cannot reach the admin port: it listens on loopback,
  and they have no route to loopback ([0003 D11][d3-11]).
- Every response carries `Content-Security-Policy: default-src 'self';
  frame-ancestors 'none'; form-action 'self'; base-uri 'none'`,
  `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, and
  `X-Content-Type-Options: nosniff`. Authenticated pages also carry
  `Cache-Control: no-store`.
- Pages are rendered with `html/template`. Styles and one script are
  embedded with `embed`; the pages load nothing from other origins. The
  same-origin script enhances the pages, which work without it
  ([0009 D10](0009-web-configuration.md#d10-javascript)).

### D6. Password

- `cuttle admin passwd` is the only way to set the first password. On a
  terminal it prompts twice without echo (`golang.org/x/term`); with
  `--stdin` it reads one line. Passwords are 12–128 bytes. A signed-in
  operator can change the password on the Account page with the current
  one; the change shares the login backoff and failure count of D8 and
  ends the other sessions
  ([0009 D12](0009-web-configuration.md#d12-security-and-privacy)).
- It writes `$XDG_DATA_HOME/cuttle/admin-password` with the atomic write of
  [0004 D7][d4-7] and mode 0600. The file holds one PHC string:
  `$argon2id$v=19$m=19456,t=2,p=1$<salt>$<key>`, with a 16-byte random
  salt and a 32-byte key, both unpadded base64. The parameters are OWASP's
  minimum for Argon2id ([research 0002 §7][r2-7]).
- The service reads the file at each login attempt, so a new password
  needs no restart.
- If the file is missing, unreadable, not mode 0600, or owned by another
  user, login is disabled and `/login` shows the command to run. There is
  no default password. On Windows the owner and DACL must pass the
  owner-only rule of [0011 D5](0011-windows-platform.md#d5-private-files-and-directories): owned
  by the user, SYSTEM, or Administrators, with a DACL, and with no entry
  that lets another account read or change the file; the reason names the
  account, its SID, and an `icacls` fix.
- Verification compares in constant time. At most one Argon2id computation
  runs at a time, which bounds memory to about 19 MiB.

### D7. Sessions

- Sessions live in memory with 256-bit random IDs. A restart ends them,
  which removes the session-key file that
  [research 0001 §3][r1-3] proposed.
- Cookie `cuttle_session`: `HttpOnly`, `SameSite=Strict`, `Path=/`, no
  `Domain`, no `Max-Age`. It has no `Secure` attribute and no `__Host-`
  prefix, because the UI is plain HTTP on loopback and Safari's handling of
  both there is not established ([research 0002 §7][r2-7],
  [OI-0002][oi]).
- Login always issues a new ID. The idle timeout is 30 minutes and the
  absolute timeout 12 hours. Logout deletes the session. A request for
  `/live`, which reloads itself every 5 s (D9), does not restart the idle
  timeout, so a forgotten tab cannot keep a session alive.
- A session stores the SHA-256 of the password file at login. When the
  file changes, every session ends. The hash is cached by inode, size, and
  modification time.
- Browsers scope cookies by host, not port, so a browser sends the cookie
  to any other server on `127.0.0.1` it visits. The short idle timeout
  limits the exposure; the risk is accepted for a single-user Mac.
- Port squatting is the same exposure from the other side. A program that
  binds the admin port before cuttle does, for example while cuttle is
  stopped, receives the browser's requests to that address, with the
  session cookie of an earlier session and whatever the operator types
  into a look-alike sign-in form. cuttle cannot reserve the port. When
  its own bind fails it logs an error and serves the proxy without the
  admin UI, and `cuttle status` shows the admin listener as `unavailable`
  with the bind error, so the operator learns that something else answers
  on that port ([0006 D4][d6-4], [OI-0006][oi] P-R2). The risk is accepted
  for a single-user Mac.

### D8. CSRF and login limits

- State changes use `POST` only.
- `http.CrossOriginProtection` wraps the mux and rejects cross-origin
  non-safe requests by `Sec-Fetch-Site` or `Origin`
  ([research 0002 §7][r2-7]).
- Every form also carries the session's CSRF token, compared in constant
  time, so a request without either header still needs the token, as
  OWASP recommends.
- `GET /login` sets a 10-minute `cuttle_login` cookie and puts the same
  random value in the form. `POST /login` requires both to match, which
  stops login CSRF.
- `CrossOriginProtection` does not stop DNS rebinding, because the rebound
  `Origin` and `Host` match; the Host allowlist does (D5).
- A failed login answers `401` with "Invalid password." and nothing more.
  After n consecutive failures, with n of 3 or more, an attempt sooner than
  2^(n−3) seconds after the last failure gets `429` with `Retry-After`; the
  wait is capped at 300 s. Refused attempts run no Argon2id and do not
  extend the delay. Success resets the count. Each failure is logged
  without the password.

### D9. Dashboard

Windows are `1h`, `24h` (default), `7d`, and `30d`, or `from` and `to` as
local calendar dates, inclusive, within the retention period. A preset
covers whole hourly buckets, including the current one; the page shows the
exact range. The overview and the domains page take both forms. The
Forwards page takes the presets only, for its traffic column, and shows
the window's start ([0013 D14][d13-window]); every other page has no
window.

| Method | Path | Access | Purpose |
| --- | --- | --- | --- |
| `GET` | `/login` | Host check | Login form; sets `cuttle_login` |
| `POST` | `/login` | Host check, login token | Verify the password, start a session |
| `POST` | `/logout` | Session, CSRF | End the session |
| `GET` | `/` | Session | Overview: totals per route, per interface, and per forward, top hosts, live counters, upstream and interface states, configuration and statistics status |
| `GET` | `/domains` | Session | Host table filtered by `route`, `rule`, `source`, `interface`, `forward`, and window |
| `GET` | `/live` | Session | Active tunnels; refreshes every 5 s, through the admin script, which waits while a menu or dialog is open ([0009 D10](0009-web-configuration.md#d10-javascript)), or through a `<noscript>` `<meta http-equiv="refresh">` |
| `GET` | `/settings` | Session | Configuration editor (D10) and the previous version ([0009 D3.10](0009-web-configuration.md#d310-advanced)) |
| `GET` | `/settings/backup` | Session | The previous version, `.bak`, and its diff with the current file |
| `POST` | `/settings/validate` | Session, CSRF | Validate text without saving |
| `POST` | `/settings` | Session, CSRF | Validate, save, reload |
| `POST` | `/config/draft` | Session, CSRF | Check, review, or return to editing a draft; never writes ([0009 D7](0009-web-configuration.md#d7-edit-and-save-pipeline)) |
| `POST` | `/config/apply` | Session, CSRF | Write a reviewed candidate and reload |
| `POST` | `/config/reload` | Session, CSRF | Reload the file as it is |
| `GET` | `/interfaces`, `/interfaces/new`, `/interfaces/{name}` | Session | Interface definitions and the detected table; the definition editor, with the `?device=` prefill of Define… ([0009 D3.6](0009-web-configuration.md#d36-interfaces)) |
| `GET` | `/proxy`, `/remote`, `/general` | Session | Settings forms ([0009 D3.7](0009-web-configuration.md#d37-proxy-remote-clients-general)) |
| `GET` | `/account` | Session | Password change and sessions ([0009 D3.9](0009-web-configuration.md#d39-account)) |
| `GET` | `/forwards`, `/forwards/new`, `/forwards/{name}` | Session | Forwards with their listeners' state, routes, open connections, and traffic over the preset `window`, and the forward editor, which returns to that window ([0013 D14][d13-14]) |
| `GET` | `/rd-gateway` | Session | The RD Gateway's status, sessions, certificate, client setup, and settings ([0013 D14][d13-14]) |
| `GET` | `/rd-gateway/certificate.pem` | Session | The RD Gateway's certificate as `cuttle rd-gateway export` writes it, saved as `cuttle-rd-gateway.crt` |
| `GET` | `/rd-gateway/renew` | Session | The renewal's confirmation, for a browser without the script |
| `POST` | `/rd-gateway/renew` | Session, CSRF, `confirm=renew` | Create a new key and certificate for the names of the file on disk and reload, as `cuttle rd-gateway renew` does ([0013 D7][d13-7]) |
| `POST` | `/account/password` | Session, CSRF | Change the password with the current one ([0009 D12](0009-web-configuration.md#d12-security-and-privacy)) |
| `POST` | `/account/sessions` | Session, CSRF | End every other session |
| `GET` | `/static/*` | Host check | Embedded styles |

`rule` is a rule name, one of the decisions without a rule (`default`,
`remote-default`, `remote-direct`, `port`), or `all`; its select lists the
running configuration's rules and keeps a well-formed name that it no
longer has ([0009 D3.2](0009-web-configuration.md#d32-domains-and-live)).
`route` is `direct`, `upstream` (all upstreams), `upstream:<name>`,
`block`, `rd-gateway` ([0013 D13][d13-13]), or `all`; the select offers
`rd-gateway` while the running configuration has `[rd_gateway]` or the
window has rows of that route ([0013 D14][d13-14]). `source` is `local`, `remote`, or `all`. `interface` is
a configured interface name, `other`, `none` for rows without an
interface, or `all`. The filter selects list the running configuration's
upstreams and interfaces; a well-formed name that it no longer has, such
as an upstream a reload removed, still selects its rows. `forward` is a
forward's name, matching `^[a-z][a-z0-9-]{0,31}$` ([0013 D12][d13-12]),
and selects the rows of the connections that forward accepted; absent
or empty, it selects every row. It has no `all`, because a forward may
be named `all`, and no value for the rows without a forward, which no
page needs. Its select, "Forward", shows while the running configuration
has a forward, the window has rows of one, or the request names one; it
offers "all traffic", the running configuration's forwards in file
order, the names that only the window's rows have, by name, and a
requested name that neither has, as the rule select keeps a renamed
rule. When it is set, the page says "Accepted by forward `<name>` only."
with a link that drops it, as for a rule. Any other value, an unknown
preset, an incomplete or reversed date range, a range wholly outside the
retention period, and an offset that is not a multiple of 500 get `400`
with the reason; for `forward`, `unknown forward "<value>"; use a
forward's name`.

A date range covers the hourly buckets that start within its local
dates, so in a time zone with a half-hour offset each day starts at the
next whole UTC hour. It is cut to the retention period and to the end of
the current hour, and the page shows the exact hours it covers.

The overview answers the operator's questions directly: domains sent to
each upstream, domains sent direct, and domains blocked. It shows the
totals per route, in the order `direct`, upstreams by name,
`rd-gateway`, `block`, the totals per interface when the configuration
defines interfaces, and the ten hosts with the most bytes on each route,
or the most requests on `block`, with a link to that route's full table.
The domain table shows host, route, rules, requests (`connects` plus
`http_requests`), failures, bytes in each direction, and first and last
seen, ordered by bytes in both directions, then requests, then host, 500
rows a page. A host that took several routes appears once per route.
Bars drawn with CSS widths stand in for charts; the widths come from
classes in the embedded stylesheet in steps of 5 %, because the D5
`Content-Security-Policy` refuses inline styles.

After the totals per interface, the overview's **Forwards** table gives
each forward's connections, failures, and bytes in each direction over
the window, with a bar of its share of the forwards' bytes, and its
target from the running configuration. It lists every forward with rows
in the window and every forward of the running configuration, the
latter with zeros when it has none, ordered like the domain table: by
bytes in both directions, then connections, then name. A name that the
running configuration no longer has, such as a renamed or removed
forward, keeps its rows, as a renamed rule does ([0009 D9][d9-9]), and
its target reads "Not in the configuration". Each name links to the
domain table filtered by that forward over the same window. The section
shows while either list is not empty, and its line says that the
forwards' bytes also count in their routes above, so that the table
reads as a view of the same traffic rather than an addition. A gateway
instance without forwards therefore shows no such section: the forwards
of an edge reach it as `CONNECT` tunnels ([0013 D13][d13-13]).

The totals per forward come from one query over the filter's rows:

```sql
SELECT forward, count(DISTINCT host), sum(connects) + sum(http_requests),
       sum(failures), sum(bytes_up), sum(bytes_down)
FROM host_hour
WHERE bucket >= :from AND bucket < :to AND forward <> ''
GROUP BY forward
ORDER BY sum(bytes_up) + sum(bytes_down) DESC,
         sum(connects) + sum(http_requests) DESC, forward;
```

`stats.ForwardTotals(ctx, f)` runs it, beside `RouteTotals`,
`InterfaceTotals`, and `RuleTotals`, and `stats.Filter` gains `Forward`
for the domain table. It replaces `HostTotals`, which summed a
forward's target host over every route for the Forwards page, mixed
with every `CONNECT` to that host; the page now shows the forward's own
totals ([0013 D14][d13-14]), and nothing else uses `HostTotals`.

The queries run on their own read-only SQLite connections, so a page
never waits for a flush that waits for a lock (D4).

The pages are rendered on the server; there is no JSON API and no
`/explain` page, because no consumer needs them. Operators use
`cuttle explain` and `cuttle status` from the terminal
([0006 D3][d6-3]), and tests exercise the query functions in
`internal/stats` directly.

### D10. Settings

- `/settings` shows the configuration path, its text in an editor, the
  SHA-256 of that text as `base`, when the running configuration was loaded,
  `restart_required` keys, the last reload result, and validator warnings.
- Browsers submit a text area's line breaks as CRLF; the page stores them
  as LF. The editor starts on a new line after its tag, so a leading empty
  line of the file survives the round trip.
- `POST /settings` checks the CSRF token and the 256 KiB size limit, which
  gets `413`, and that `base` is a lowercase hex SHA-256, which gets `400`
  otherwise, then:
  1. validates the text with the [0004 D4][d4-4] validator; on errors it
     answers `422` with the messages and keeps the submitted text, and the
     file is unchanged;
  2. writes it with the [0004 D7][d4-7] procedure and the `base` hash; on a
     conflict it answers `409` and shows both the file and the submitted
     text, with the file's current hash as the new `base`, so saving again
     deliberately replaces the other change;
  3. reloads ([0004 D6][d4-6]) and shows the result and any
     `restart_required` keys. If the reload refuses the file it was just
     given, for example because the file changed again in between, the page
     answers `422` with the errors, and the running configuration stays.
- One save at a time runs from the write through the reload.
- The page's primary action is Review changes, which shows the diff
  before anything is written and applies through `POST /config/apply`
  ([0009 D3.10, D7](0009-web-configuration.md#d310-advanced)); `POST
  /settings` stays as the direct save and shares its save function with
  that endpoint. The page also offers the previous version, `.bak`, for
  comparison and restore.
- `POST /settings/validate` runs the same checks and the validator on the
  submitted text and never writes: `200` when the text is valid, `422`
  with the messages otherwise.
- The whole file is editable. Validation already refuses unsafe values,
  such as a non-loopback admin listener or a non-loopback proxy listener
  without sources. The password and statistics are not settings.
- If the file on disk is invalid, the page shows it with the errors, and
  the running configuration stays in force until a valid save.

## Acceptance criteria

T1 tests unless marked otherwise. Tests use an injected clock for hours and
timeouts.

| ID | Criterion | Check |
| --- | --- | --- |
| S1 | After a scripted mix of direct `CONNECT` to two hosts, one of them through a test interface of [0008][d8], plain HTTP through upstream `gateway`, and blocked requests, `host_hour` rows match the expected counts, bytes, and interfaces and agree with the live counters. | `TestStatsRowsMatchTraffic` |
| S2 | While another connection holds `BEGIN EXCLUSIVE` on the database, 100 proxied requests complete before the lock is released; the pending batch is written afterwards. | `TestStatsNeverBlocksForwarding` |
| S3 | A tunnel open across an hour boundary splits its bytes between the two hours within one flush interval of data. | `TestStatsHourAttribution` |
| S4 | Rows older than the retention are deleted; hosts beyond `max_hosts_per_hour` and keys beyond 20,000 pending fold into `*`. | `TestStatsRetentionAndFolding` |
| S5 | With an unopenable database or a newer `user_version`, the proxy serves and status reports `stats: unavailable`. | `TestStatsUnavailable` |
| S6 | 100,000 synthetic rows, each with an 8-byte interface name, take at most 160 bytes per row after a checkpoint; the test reports the figure. | `TestStatsRowSize` |
| S7 | Bytes of tunnels closed by shutdown are in the database after the process exits. | `TestStatsShutdownFlush` |
| S8 | A version 2 database with rows of each action, a folded `*` row, and an interface opens as version 3 in one step that keeps every row with `forward` empty; the table has `forward` as the last column of its primary key and stays `STRICT` and `WITHOUT ROWID`, WAL and incremental auto-vacuum stay set, two rows that differ only in `forward` stay apart and each upsert adds to its own, and reopening changes nothing. A version 1 database opens as version 3 with every row. | `TestStoreMigration` (from version 1, amended), `TestStoreMigrationV3` |
| S9 | A failed step, by a view of `host_hour` that stops the rename, leaves a version 2 database, and a version 1 database, with its version, table, and rows. The step to version 2 alone still creates the version 2 table, without `forward`. | `TestStoreMigrationAtomic` (amended) |
| S10 | A version 3 database is newer than a binary of schema version 2 or 1 knows: each refuses it with `ErrNewerSchema` and `version 3, this binary knows N` and leaves the file byte for byte unchanged. | `TestStoreNewerThanVersion1` (amended), `TestStoreNewerThanVersion2` |
| S11 | A forward `rdp` on loopback to the mock target under a `direct` rule, a `CONNECT` to the same target, a plain-HTTP request, a forward whose target a `block` rule decides, and a forward whose dial is refused: the forward's connection has its own row with `forward = 'rdp'`, `connects` 1, and its exact bytes; a flush while it is open writes the bytes so far under that key, and the completion adds the rest; the `CONNECT` and plain-HTTP rows have `forward` empty; the blocked forward counts one connect under its name, and the refused one a connect and a failure. After a reload that renames the forward, the next connection counts under the new name, and the earlier row keeps the old one. | `TestStatsForwardRows` |
| S12 | On the chain of [0013 RH3][d13-ac], the edge's forward row carries the forward's name, and the gateway's rows, the tunnel of route `rd-gateway` and the channel, carry none. A forward on one instance whose target a rule hands to its RD Gateway counts under its name with route `rd-gateway`, and the session's channel counts with none. | `TestRDGatewayChain`, `TestRDGatewayHandoff` (both amended) |
| S13 | With `max_hosts_per_hour = 1`, a forward's connection to a second host folds into `*` with the forward's name, and `ForwardTotals` and the forward filter of `Domains` still count it. `ForwardTotals` returns one total per forward in the D9 order and none for rows without a forward. `Filter.Check` accepts `""`, and `all` as a forward's name, and refuses `RDP`, `-x`, `a b`, `a:b`, and a name of 33 characters. | `TestStatsForwardQueries`, `TestStatsFilterCheck` (amended) |
| S14 | The step from version 2 to 3 of 720,000 and of 2,160,000 rows, D3's 30- and 90-day caps, through the modernc driver without the race detector: the benchmark reports each time, and the task report records them with the machine. A time above 5 s at the 90-day cap, half the start budget, returns the design for a decision before landing. | T3 `BenchmarkStoreMigration`, once on the candidate |
| S15 | An opener that read version 1 before its transaction, while another opener migrates the database to version 3 and writes a forward's row before the first takes the write lock, decides from the version it reads inside its transaction: a binary of version 3 does nothing, and one of version 2 refuses the database with `ErrNewerSchema`. Version 3, its table, and the forward's row stay ([OI-0006][oi] BJ-R1). | `TestStoreMigrationRace` |
| S16 | After the step from version 2 to 3 of 20,000 rows, the `-wal` file is empty while the store is open. | `TestStoreMigrationWAL` |
| S17 | While another connection holds the write lock, a migration that runs out of its time fails with `migrate the statistics schema from version 2 to 3: ` and the driver's reason, and leaves the database at version 2 ([OI-0006][oi] BJ-R4). | `TestStoreMigrationLocked` |
| A1 | `Host: evil.example:3129` gets `403` before authentication; `127.0.0.1:<port>` and `localhost:<port>` are served. | `TestAdminHostAllowlist` |
| A2 | `cuttle admin passwd --stdin` writes a 0600 Argon2id PHC string with `m=19456,t=2,p=1` and refuses an 11-byte password. Login with it sets `cuttle_session` with `HttpOnly` and `SameSite=Strict`; a wrong password gets `401` with the generic message. | `TestAdminPassword`, `TestAdminLogin` |
| A3 | Without a password file, `/login` names `cuttle admin passwd`, and `POST /login` fails without running Argon2id. | `TestAdminNoPassword` |
| A4 | After 3 consecutive failures, an immediate attempt gets `429` with `Retry-After: 1`; each further failure doubles the wait up to 300 s; a success resets the count. | `TestAdminLoginBackoff` |
| A5 | A `POST` with `Sec-Fetch-Site: cross-site`, without the CSRF token, or a login without the `cuttle_login` cookie gets `403`. | `TestAdminCSRF` |
| A6 | A session ends after 30 idle minutes, after `cuttle admin passwd` changes the file, and after logout. | `TestAdminSessionEnd` |
| A7 | Every admin response carries the D5 security headers. | `TestAdminHeaders` |
| A8 | After S1's traffic, the query for `upstream:gateway`, `direct`, and `block` over `24h` returns exactly the expected hosts, and `1h` excludes rows from earlier hours. `/domains` renders those rows, and `/live` lists an open tunnel. | `TestStatsDomainsQuery`, `TestAdminPages` |
| A9 | A valid save replaces the file (0600, `.bak` written), reloads, and an open tunnel survives; invalid text gets `422` with line numbers and leaves the file; a stale `base` gets `409` and leaves the file; a `proxy.listen` change shows `restart_required`. | `TestAdminSettings` |
| A10 | Headless Chrome with a throwaway profile and `--use-mock-keychain` logs in at `http://127.0.0.1:<port>/` and renders the overview. No window opens. | T2 at M2 close: `scripts/admin-check` runs `TestAdminChrome`, [0007 D7][d7-7] |
| A11 | With rows of three forwards, one of them no longer in the running configuration, and a configured forward without rows: the overview's Forwards table lists the four with their connections, failures, bytes, and targets, "Not in the configuration" for the old name and zeros for the idle one, in the D9 order, and each name links to `/domains` with `forward=<name>` and the window. Without forwards and forward rows, and without statistics, the section is absent. | `TestAdminForwardTraffic` |
| A12 | `/domains?forward=<name>` lists only that forward's hosts, says "Accepted by forward `<name>` only.", and links to the page without the filter; the select offers the configured forwards and a name that only the window's rows have; `forward=RDP`, `forward=-x`, and a name of 33 characters get `400` with the reason; without forwards, forward rows, and a requested name the select is absent. | `TestAdminForwardTraffic` |
| A13 | The Forwards page, without a window chosen, shows each forward's own connections, bytes, and failures of the last 24 hours, so that two forwards to one target show their own numbers; a removed listener's row shows its name's totals while no entry of the file has that name; the row menu links to the forward's hosts; the toolbar says "Traffic: last 24 hours" with the window's start (A15), or why it is unavailable. A rename's review says that statistics keep traffic by forward name, and a delete's review gives the forward's last 24 hours. | `TestAdminForwards` (amended) |
| A14 | The overview with its Forwards table, the domains page with the Forward select, and the Forwards page pass the admin browser checks at 1280 and 390 px in light and dark appearance, with and without the script. With interfaces and forwards configured, the domains page keeps the From and To dates on one row ([OI-0006][oi] BJ-R2). | T2 `scripts/admin-check`: `TestAdminScreensRoute`, `TestAdminScreensRDGateway` (amended) |
| A15 | With rows of one forward in the current hour, 3 hours, 3 days, and 20 days ago, `/forwards?window=` `1h`, `24h`, `7d`, and `30d` each show the totals of exactly the rows inside the window, and `/forwards` those of `24h`. The column header, the row label, the toolbar line with the window's start, and the row menu's item read as the table of [0013 D14][d13-window] says for each preset; only the preset in force has `aria-current`, and the presets link to `/forwards?window=<preset>`. The menu item links to `/domains?forward=<name>&window=<preset>`, and the rows of that page add up to the forward's figures. Under `30d`, two forwards to one target keep their own numbers, and a removed listener's row follows A13. | `TestAdminForwardsWindow` |
| A16 | `/forwards?window=2h` gets `400` with `unknown window "2h"; use 1h, 24h, 7d, or 30d`, and lists the forwards with their listeners' state and open connections, without figures, hosts items, the traffic line, or a marked preset. `window=` shows the default. `/forwards?from=2026-11-01&to=2026-11-02` gets `200` with the 24-hour totals. Without forwards the page has no control; without statistics it says "Statistics unavailable" and has none; after a failed query it says "Statistics unavailable: the query failed" and keeps it. `/rules?window=7d` and `/upstreams?window=7d` still say "Traffic: last 24 hours". | `TestAdminForwardsWindow` |
| A17 | From `/forwards?window=7d`: the links to the editor carry `window=7d`; adding, editing, and deleting a forward through review and apply each redirect to `/forwards?window=7d`; a draft refused with `422`, and a review refused with `409` for a changed file, keep that `return`; and the editor page's Cancel, breadcrumb, and Discard keep the window. From `/forwards` and `/forwards?window=24h`, the editor links have no query and the redirect goes to `/forwards`. `/forwards/<name>?window=2h` gets `200` and returns to `/forwards`. The navigation links to `/forwards` from every window. The delete's review gives the last 24 hours under `window=1h` and `window=30d`. | `TestAdminForwardsWindowReturn` |
| A18 | In Chrome at 1280, 900, and 390 px, in light and dark appearance, choosing each preset changes the header or row label, the figures, and the menu item without sideways scrolling or console errors; at 390 px the traffic line of a forward with a five-digit connection count and failures is one line under `30d`, and no figure breaks inside. A forward edited through the dialog under `7d` returns to `7d`. Without the script the presets work as links. | T2 `scripts/admin-check`: `TestAdminScreensRDGateway` (amended) |

TASK-0065 runs T0 and T1 for S8–S13 and A11–A13; T2
`scripts/admin-check` for A14, because the overview gains a section and
the domains page a filter whose layout at 390 px only the browser checks
measure (headless, with no window); and T3 for the figure of S14. The
column carries the operator's names only, and RG12 and WS7 of 0013
already prove that no value a client sends reaches the rows, so no
mutation proof is added.

TASK-0066 runs T0 and T1 for S15–S17 and P4 of 0006, with mutation
proofs of S15 and P4, and T2 `scripts/admin-check` for the amended A14.

TASK-0071 runs T0 and T1 for A15–A17 and the amended A13, and T2
`scripts/admin-check` for A18. It changes no security or privacy
behavior, so it needs no mutation proof, and it makes no performance
claim: the page runs the overview's query over the same windows.

## Assumptions

| ID | Assumption | Smallest check |
| --- | --- | --- |
| B1 | Chrome and Safari keep a non-`Secure`, `SameSite=Strict` cookie for `http://127.0.0.1`. | A10 for Chrome; Safari login in M3 ([OI-0002][oi]) |
| B2 | Argon2id with these parameters takes under 200 ms on the target Macs. | T0 benchmark `BenchmarkPasswordHash`, reported in M2 evidence |
| B3 | A row takes about 110 bytes on disk, including the interface name. | S6 |

## Alternatives considered

- **One row per decision.** Size grows with traffic instead of with hosts
  and hours.
- **Grouping by registrable domain** with `golang.org/x/net/publicsuffix`.
  Useful for CDN-heavy sites; deferred until hosts prove too noisy.
- **Signed stateless cookies with a key file.** They survive restarts, but
  add a secret file; re-login after a restart is acceptable.
- **bcrypt or scrypt.** OWASP prefers Argon2id, and bcrypt truncates at 72
  bytes.
- **A JavaScript chart library or a Prometheus endpoint.** Not needed for
  the stated views; later topics.
- **Editing settings through forms that rewrite the file.** Rejected in
  [0004](0004-configuration-and-reload.md#alternatives-considered).

TASK-0065, statistics per forward:

- **A separate `forward_hour` table** keyed by hour and forward. Its
  migration would only create a table, but it needs a second
  aggregation in the write path and a second fold rule, duplicates the
  bytes of `host_hour`, and loses the route, rule, and host of a
  forward's connections, which the domain table shows through the
  filter.
- **Keying by the listener address** instead of the name. It survives a
  rename, but D1 records no ports and no listener addresses, and every
  page, log line, and status names forwards by name, as statistics name
  rules.
- **Keeping the target host's totals on the Forwards page** beside the
  forward's own. Two numbers for one forward invite a subtraction that
  the reader cannot check; the domain table and the overview's top hosts
  still give a host's totals over every forward and tunnel.
- **`all` and `none` values for the forward filter**, like the
  interface filter's. A forward may be named `all` or `none`, and
  reserving the names now would make valid files invalid; no page needs
  the rows without a forward.
- **A partial index on `forward`.** The totals per forward scan the
  window as the totals per route, interface, and rule already do, and an
  index adds schema to migrate and to keep for little gain at these row
  counts.
- **Giving a channel the name of the forward that carried its
  session.** The RD Gateway ends one stream and starts another, as two
  hops would ([0013 D13][d13-13]); the forward's own row already holds
  the session's TLS stream.

[d2-3]: 0002-proxy-core-and-routing.md#d3-authority-normalization
[d2-7]: 0002-proxy-core-and-routing.md#d7-byte-accounting-and-live-counters
[d3-10]: 0003-upstream-chaining-and-exposure.md#d10-source-classes-and-remote-policy
[d3-11]: 0003-upstream-chaining-and-exposure.md#d11-destination-address-policy-for-direct-routes
[d4-3]: 0004-configuration-and-reload.md#d3-schema
[d4-4]: 0004-configuration-and-reload.md#d4-validation
[d4-6]: 0004-configuration-and-reload.md#d6-reload
[d4-7]: 0004-configuration-and-reload.md#d7-atomic-write
[d6-1]: 0006-packaging-paths-and-lifecycle.md#d1-paths
[d6-4]: 0006-packaging-paths-and-lifecycle.md#d4-control-socket
[d6-5]: 0006-packaging-paths-and-lifecycle.md#d5-first-run
[d6-6]: 0006-packaging-paths-and-lifecycle.md#d6-signals-and-shutdown
[d6-3]: 0006-packaging-paths-and-lifecycle.md#d3-command-line
[d7-7]: 0007-test-environment-and-gates.md#d7-gates
[d8]: 0008-interface-selection.md
[d8-8]: 0008-interface-selection.md#d8-failover
[d8-15]: 0008-interface-selection.md#d15-status-command-line-logging-counters-and-statistics
[d9-9]: 0009-web-configuration.md#d9-usage-and-traffic-hints
[d13-2]: 0013-rd-gateway-relay.md#d2-the-forward
[d13-7]: 0013-rd-gateway-relay.md#d7-certificate
[d13-12]: 0013-rd-gateway-relay.md#d12-configuration-validation-and-reload
[d13-13]: 0013-rd-gateway-relay.md#d13-observability
[d13-14]: 0013-rd-gateway-relay.md#d14-admin-ui
[d13-window]: 0013-rd-gateway-relay.md#traffic-window-of-the-forwards-page
[d13-ac]: 0013-rd-gateway-relay.md#acceptance-criteria
[d13-changes]: 0013-rd-gateway-relay.md#changes-to-other-records
[oi]: ../OPEN_ISSUES.md
[r1-3]: ../research/0001-homebrew-launchd-xdg.md#3-xdg-base-directory-specification
[r1-6]: ../research/0001-homebrew-launchd-xdg.md#6-go-sqlite-drivers
[r2-7]: ../research/0002-proxy-chaining-and-interception.md#7-exposure-risks
