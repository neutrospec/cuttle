# 0006 — Packaging, paths, and lifecycle

**Status** — Proposed (TASK-0001, 2026-11-25; revised in iteration 2).
D8 and the C2–C4 assumptions revised in TASK-0015 (M3.1) after checks with
the installed Homebrew. Bottles, the release procedure, P13, C5, and C6
added in TASK-0026. macOS 15 no longer supported from 0.7.0 on, by the
user's decision of 2026-12-23 (TASK-0073).

**Windows** — [0011](0011-windows-platform.md) (accepted, TASK-0028)
gives the Windows counterparts of D1 (paths under `%LOCALAPPDATA%`), D2
(owner-only DACLs), D3 (`cuttle stop`, and `cuttle interfaces` refused),
D4 (`POST /v1/stop`, AF_UNIX on Windows), D5–D7 (no umask, the stop
request and the console-close budget, rotation that closes first,
`crash.log`), and extends the D8 release procedure with Windows release
assets. This record stays the macOS contract until the stages of 0011
land and update it; M5.1 (TASK-0032) landed the Windows paths of D1,
M5.2 (TASK-0033) the private DACLs and checks of D2 and the Windows
control socket rules of D4, and M5.3 (TASK-0035) `cuttle stop` and
`POST /v1/stop` (D3, D4), the crash file and the stop request's drain
(D5, D6), and rotation that closes first (D7), on both platforms where
they apply, and M5.4 (TASK-0036) the refusal of `cuttle interfaces` on
Windows (D3) and `open files  n/a` (D4). M5.6 (TASK-0040) added the
Windows release assets to the release procedure (D8).

## Context

cuttle installs from a personal Homebrew tap and runs as a user-level
`brew services` LaunchAgent. It follows the XDG Base Directory
specification. launchd passes no `XDG_*` variables, Go's directory helpers
return `~/Library` paths on darwin, and launchd neither rotates logs nor
waits long after `SIGTERM` by default ([research 0001][r1]). This record
defines paths, permissions, the CLI, the control socket, first run,
signals, logging, and the formula.

## Decisions

### D1. Paths

cuttle resolves each XDG variable itself: it uses the value when it is
non-empty and absolute, and otherwise the specification's `$HOME` default
([research 0001 §3][r1-3], [§4][r1-4]). `HOME` must be set. cuttle never
calls `os.UserConfigDir` or `os.UserCacheDir`.

| Item | Path | Mode |
| --- | --- | --- |
| Configuration | `$XDG_CONFIG_HOME/cuttle/config.toml`, plus `config.toml.bak` beside it, or beside the link's target when the path is a symbolic link ([0004 D7][d4-7]) | 0600 |
| Admin password hash | `$XDG_DATA_HOME/cuttle/admin-password` | 0600 |
| RD Gateway certificate | `$XDG_DATA_HOME/cuttle/rd-gateway/cert.pem` and `key.pem` ([0013 D7][d13-7]) | directory 0700, files 0600 |
| Statistics | `$XDG_STATE_HOME/cuttle/stats.db`, plus `-wal` and `-shm` | 0600 |
| Log | `$XDG_STATE_HOME/cuttle/cuttle.log`, plus `.1` to `.5` | 0600 |
| Control socket | `$XDG_RUNTIME_DIR/cuttle/control.sock`, or `$TMPDIR/cuttle/control.sock` when `XDG_RUNTIME_DIR` is unset, empty, or relative | directory 0700 |
| launchd stdout and stderr | `$(brew --prefix)/var/log/cuttle.log` | set by launchd |

- `XDG_RUNTIME_DIR` is used only when it is absolute, owned by the user,
  and mode 0700, and when the socket path under it fits the Unix socket
  path limit: 103 bytes, because the 104-byte `sun_path` of a darwin
  `sockaddr_un` ends with a NUL. macOS does not set it; `$TMPDIR` is the
  per-user 0700 directory that the shell and the LaunchAgent share
  ([research 0001 §2][r1-2]). Only an unset, empty, or relative value
  falls back to `$TMPDIR`, as the specification says; the source names a
  relative one, as in `TMPDIR; XDG_RUNTIME_DIR not absolute`.
- A set, absolute `XDG_RUNTIME_DIR` that is missing, not a directory, not
  owned by the user, not 0700, or too long leaves cuttle without a control
  socket. cuttle never falls back to `$TMPDIR` then: the default socket can
  belong to another instance, such as the installed service, which a
  `cuttle stop` meant for a sandbox would otherwise stop. The control line
  shows the path under `XDG_RUNTIME_DIR` with the reason, such as
  `XDG_RUNTIME_DIR path too long (120 bytes, limit 103); no control socket`.
  `cuttle serve` logs one warning, `control socket unavailable; running
  without it`, with the path and the reason, and runs without the socket;
  `cuttle status`, `reload`, and `stop` exit 1 before they dial, naming the
  variable, its value, and the reason (D3).
- When the `$TMPDIR` socket path is too long, the source adds
  `too long (N bytes, limit 103): no control socket`. `cuttle serve` then
  logs one error and runs without the socket, and `cuttle status`,
  `cuttle reload`, and `cuttle stop` exit 1 with the same cause before
  they dial.
- Missing directories are created with mode 0700. Existing directories keep
  their modes, as the specification requires.
- On Windows ([0011 D4](0011-windows-platform.md#d4-paths)) the same four
  XDG variables apply, and every base defaults to `%LOCALAPPDATA%`, which
  must be set and absolute, a drive letter with `\` or a UNC path;
  `HOME` and `TMPDIR` are not read. The files are
  `%LOCALAPPDATA%\cuttle\config.toml`, `admin-password`, `stats.db`,
  `cuttle.log`, and the `rd-gateway` directory, each source naming
  `LOCALAPPDATA` and the unused
  variable, such as `LOCALAPPDATA; XDG_CONFIG_HOME unset`. The control
  socket is `%XDG_RUNTIME_DIR%\cuttle\control.sock` when that directory
  passes the private-directory check and the path fits 107 bytes, and
  `%LOCALAPPDATA%\cuttle\control.sock`, never under `%TEMP%`, when the
  variable is unset, empty, or relative; a set one that fails either test
  leaves cuttle without a control socket, as on macOS.
  The private-directory check is the `PrivateDir` rule of
  [0011 D5](0011-windows-platform.md#d5-private-files-and-directories), which refuses a symbolic
  link or junction.
- The service sees only default XDG paths unless the user copies non-default
  `XDG_*` values into `$HOMEBREW_USER_CONFIG_HOME/services/cuttle.env`,
  which Homebrew merges into the plist ([research 0001 §2][r1-2]). The
  service logs its paths at start, `cuttle status` reports them, and the
  CLI warns when they differ from its own.

`cuttle paths` prints the resolved paths and where each came from:

```text
config      /Users/me/.config/cuttle/config.toml          XDG_CONFIG_HOME unset
password    /Users/me/.local/share/cuttle/admin-password  missing
stats       /Users/me/.local/state/cuttle/stats.db        XDG_STATE_HOME unset
log         /Users/me/.local/state/cuttle/cuttle.log      XDG_STATE_HOME unset
control     /var/folders/<id>/T/cuttle/control.sock       TMPDIR
rd-gateway  /Users/me/.local/share/cuttle/rd-gateway      XDG_DATA_HOME unset
```

`--json` prints the same as an object.

### D2. Permissions

- `cuttle serve` sets umask 077. Files it creates are 0600 and directories
  0700.
- Startup fails if the configuration file is writable by group or others,
  or owned by another user, since that user could reroute traffic.
- The password file rules are in [0005 D6][d5-6].
- The control socket directory must be a directory, not a symbolic link,
  owned by the user with mode 0700. Otherwise cuttle warns and runs
  without the control socket. `cuttle status` and `cuttle reload` check
  the directory the same way before they dial and exit 1 otherwise, so
  another user's directory, such as a planted `/tmp/cuttle`, can neither
  answer a status request nor receive a reload.
- On Windows ([0011 D5](0011-windows-platform.md#d5-private-files-and-directories)) there is no
  umask: files and directories that cuttle creates get a protected DACL
  that grants full access to the user, SYSTEM, and Administrators only,
  inheritable on directories. Four rules replace the mode checks: the
  configuration file and the `.bak` must be owned by a trusted principal
  and grant no other account a write-class right; the password file
  must grant no other account a read-class right either; the socket
  directory and `XDG_RUNTIME_DIR` must be directories, not reparse
  points, that pass the password file's rule with inheritable entries
  counted; and an existing statistics, log, or crash file must be owned by
  a trusted principal before cuttle writes to it. The messages name the
  account, its SID, and an `icacls` fix, never `chmod`.

### D3. Command line

| Command | Purpose |
| --- | --- |
| `cuttle serve [--config PATH]` | Run the proxy, admin UI, and control socket in the foreground |
| `cuttle init [--config PATH]` | Write the starter configuration if none exists ([0004 D5][d4-5]) and print its path |
| `cuttle check [--config PATH]` | Validate the configuration and print errors and warnings |
| `cuttle explain [--config PATH] [--remote] [--address IP]... [--resolve] TARGET` | Show how the configuration routes `TARGET`; `--address` gives a name's addresses, `--resolve` looks it up once ([0010 D9][d10-9]) |
| `cuttle explain [--config PATH] [--remote] [--address IP]... [--resolve] --forward NAME` | Show how the configuration routes the target of forward `NAME` for a client of its listener's class, which `--remote` overrides; an unknown name exits 1 ([0013 D13][d13-13]) |
| `cuttle explain [--config PATH] [--remote] [--address IP]... [--resolve] --channel HOST:PORT` | Show how the configuration routes `HOST:PORT` as a channel of the RD Gateway, with `rd_gateway.ports` as the port policy for `--remote`; a configuration without `[rd_gateway]` exits 1. A target decided `rd-gateway` shows what the action does and no interfaces line ([0013 D13][d13-13]) |
| `cuttle reload` | Ask the running service to reload ([0004 D6][d4-6]) |
| `cuttle stop [--timeout DURATION]` | Ask the running service to stop with the drain of D6 and wait for it to exit ([0011 D8][d11-8]) |
| `cuttle status [--json]` | Show the running service's listeners, upstreams, interfaces, counters, tunnels, and paths |
| `cuttle paths [--json]` | Print resolved paths (D1) |
| `cuttle interfaces [--json] [--all] [--watch] [--config PATH]` | List the system interfaces with their kind, MAC, media, addresses, and default routes, and how they match the configuration's `[[interface]]` definitions; `--watch` prints state changes ([0008 D15][d8-15]) |
| `cuttle admin passwd [--stdin]` | Set the admin password ([0005 D6][d5-6]) |
| `cuttle rd-gateway cert [--config PATH] [--json]` | Show the RD Gateway's certificate: names, SHA-256 fingerprint, validity, and whether it covers `rd_gateway.names` ([0013 D7][d13-7]) |
| `cuttle rd-gateway export [--out FILE]` | Write the certificate as PEM to standard output or `FILE`, mode 0644, and print the fingerprint and the trust commands to standard error |
| `cuttle rd-gateway renew [--config PATH]` | Create a new key and certificate for the current `names` and ask the running service to reload, which applies `config.toml` as it is on disk |
| `cuttle version`, `cuttle --version` | Print the version and Go version |

- Exit status 0 means success, 1 failure, and 2 a usage error. Warnings
  from `cuttle check` leave the status at 0. `cuttle check` reports a file
  that `cuttle serve` would refuse under D2, writable by group or others or
  owned by another user, as an error.
- `cuttle status`, `reload`, and `stop`, the commands that dial the
  control socket, resolve it as D1 does and exit 1 before they dial when
  there is none: a `$TMPDIR` path over the limit, or a set
  `XDG_RUNTIME_DIR` that cannot hold the socket. They never try another
  socket:

  ```text
  $ XDG_RUNTIME_DIR=/tmp/absent cuttle stop
  cuttle: XDG_RUNTIME_DIR=/tmp/absent cannot hold the control socket: missing; while XDG_RUNTIME_DIR is set, cuttle uses no other socket, so point it at a short private directory or unset it
  ```
- `cuttle stop` checks the socket directory as `cuttle status` does,
  reads the service's PID from its status, opens a watch on that process
  (a kqueue `NOTE_EXIT` event on macOS), sends `POST /v1/stop` (D4),
  requires the answer to name the watched PID, waits for the exit, and
  prints `stopped (pid N)`. `--timeout`, 15 s by default like the
  formula's `stop_timeout`, bounds the whole command; when it passes, the
  command prints that the service is still running and exits 1. Under
  `brew services`, launchd restarts the service after `cuttle stop`,
  because the service keeps it alive; stop it with `brew services stop
  cuttle` there ([0011 D8][d11-8]).
- On Windows, `cuttle interfaces` parses its flags, so that a usage
  error still exits 2, then prints `cuttle: interface selection is not
  available on Windows; cuttle interfaces works only on macOS` to stderr
  and nothing to stdout, reads no interface table, and exits 1
  ([0011 D9][d11-9]).
- `explain` reads the file, not the running service. `TARGET` is
  `host:port` for a tunnel, or an `http://` or `https://` URL, which maps to
  a plain-HTTP request or a tunnel to port 443. Example:

  ```text
  $ cuttle explain https://wiki.internal.example/
  target      wiki.internal.example:443 (connect, local client)
  rule        restricted (#2)
  action      upstream:gateway -> 10.8.0.6:3128 (disclosure via)
  interfaces  system routing
  ```

  The `interfaces` line names the interface list in force and its
  source: a rule, `proxy.interfaces`, or an upstream's own list, or
  `system routing` when none applies ([0008 D15][d8-15]).

  A direct route adds an `address` line, the destination address check
  of [0003 D11][d3-11] as far as the file decides it, without DNS
  ([0009 D8][d9-8]): for an IP literal, `allowed: <class> address` or
  `refused: <class> address, 502 destination_ip_prohibited`; for a name,
  the address classes that the dial accepts after resolution. The admin
  UI's Test a URL shows the same explanation, from `config.Explain`.

  ```text
  $ cuttle explain http://169.254.169.254/
  target      169.254.169.254:80 (http, local client)
  rule        default (proxy.default)
  action      direct
  interfaces  system routing
  address     refused: unusable address, 502 destination_ip_prohibited
  ```

  A name that reaches a rule with `resolved_cidrs` gets a `lookup` line
  after `target` ([0010 D9][d10-9]). Without addresses it names the first
  rule that needs a lookup, and the `rule` line gives the decision that
  applies when no address matches. `--address IP`, repeatable, supplies
  addresses without DNS, and `--resolve` makes one lookup through the
  system resolver, the `Network` that `cuttle serve` uses, bounded by
  `proxy.connect_timeout`, and never connects; the `rule` line then names
  the matched address and prefix, and the `address` line the dial set
  with each address's verdict. The two flags exclude each other, and
  either with an IP-literal target is a usage error (exit status 2). The
  lookup of `--resolve` is not a decision: it is not counted and logs
  nothing.

  ```text
  $ cuttle explain https://app.example.net/
  target      app.example.net:443 (connect, local client)
  lookup      needed at rule pac-direct (#5); not performed (--resolve or --address)
  rule        default (proxy.default), when no address is in a resolved_cidrs prefix
  action      direct
  interfaces  uplink (proxy.interfaces); public addresses only
  address     checked after resolution; allows public addresses

  $ cuttle explain --address 10.20.0.5 --address 2001:db8::5 https://app.example.net/
  target      app.example.net:443 (connect, local client)
  lookup      given: 10.20.0.5, 2001:db8::5
  rule        pac-direct (#5), 10.20.0.5 in 10.20.0.0/16
  action      direct (allow_private)
  interfaces  office-eth, office-wifi (rule pac-direct); public addresses only
  address     dial 10.20.0.5: allowed, private address
  ```

### D4. Control socket

- An HTTP/1.1 server on a Unix stream socket, socket mode 0600 in a 0700
  directory. File system permissions are the access control; there is no
  password. The package is `internal/control`.
- At start, if the socket accepts a connection, another instance is running
  and `cuttle serve` exits with status 1 before it binds a listener. A
  stale socket is removed. If the socket cannot be created, or its path
  exists and is not a socket, cuttle logs a warning and runs without it.
  The socket closes, and its file is removed, at the first step of
  shutdown (D6).
- On Windows ([0011 D7](0011-windows-platform.md#d7-control-socket)) the socket is
  an AF_UNIX socket that is not `chmod`ed: it takes its DACL from the
  directory's inheritable owner-only entries. An entry at the socket path
  that refuses connections is removed as stale, and logged at `info`,
  when it is a socket or a regular file, because some Windows 10 builds
  report socket files as regular files; a directory, a symbolic link, or
  a junction is never removed.

| Method | Path | Response |
| --- | --- | --- |
| `GET` | `/v1/status` | Version, PID, start time, name, paths, listeners with state, the admin listener with state, upstreams with state, interfaces with state ([0008 D15][d8-15]), forward listeners with state and the RD Gateway with its listener, certificate, and sessions ([0013 D13][d13-13]), configuration state, counters ([0002 D7][d2-7]), up to 500 active tunnels, statistics state with the last failed write, log state with the rotation failure count, open-file limit |
| `POST` | `/v1/reload` | `200` with `restart_required` and warnings, or `422` with errors |
| `POST` | `/v1/stop` | `202` with `{"pid": <pid>, "stopping": true}`, then the shutdown of D6 with the full budget; a repeated request changes nothing ([0011 D8][d11-8]) |

```json
{"version": "0.1.0", "name": "cuttle-edge", "pid": 4242,
 "started_at": "2026-11-25T00:00:00Z",
 "paths": {"config": {"path": "...", "source": "XDG_CONFIG_HOME unset"}},
 "listeners": [{"address": "127.0.0.1:3128", "state": "bound",
                "since": "2026-11-25T00:00:00Z"},
               {"address": "10.8.0.6:3128", "state": "retrying",
                "error": "listen tcp 10.8.0.6:3128: bind: can't assign requested address",
                "since": "2026-11-25T00:00:00Z"}],
 "admin": {"address": "127.0.0.1:3129", "state": "listening",
           "since": "2026-11-25T00:00:00Z"},
 "upstreams": [{"name": "gateway", "address": "10.8.0.6:3128",
                "state": "down", "since": "2026-11-25T00:58:00Z",
                "down_s": 42.3, "failed_fast": 17,
                "last_error": "connection_timeout"}],
 "interfaces": [{"name": "eth-a", "device": "en7", "state": "online",
                 "reason": "", "families": ["ipv4"],
                 "primary": ["ipv4"], "since": "2026-11-25T00:00:00Z",
                 "recheck_at": "", "recheck_interval": "",
                 "rechecks_failed": 0}],
 "config": {"path": "/Users/me/.config/cuttle/config.toml",
            "sha256": "9f2c...", "loaded_at": "2026-11-25T00:00:00Z",
            "restart_required": [], "last_reload_error": ""},
 "counters": {"tunnels_active": 3, "connections_active": 5},
 "tunnels": [{"target": "example.com:443", "kind": "connect",
              "action": "direct", "source": "local",
              "interface": "eth-a", "age_s": 42,
              "up": 3120, "down": 88000}],
 "stats": "enabled",
 "stats_last_write_error": "database is locked",
 "stats_last_write_error_at": "2026-11-25T00:41:10Z",
 "log": {"path": "/Users/me/.local/state/cuttle/cuttle.log",
         "rotation_failures": 0},
 "rlimit_nofile": 10240}
```

- `paths` equals the output of `cuttle paths --json` for the service's
  environment (D1). `counters` holds every live counter by its key, such
  as `bytes_total{action="direct",direction="up"}` or
  `decision_lookups_total{result="ok"}` ([0002 D7][d2-7]), and `cuttle
  status` lists them all.
- An upstream's `down_s` is the time since the first failure of the
  current outage while it is `down` or `probing`, and 0 when it is `up`;
  `failed_fast` counts the requests answered at once during the current
  or last outage ([0003 D8][d3-8]). A tunnel's `kind` is `connect`,
  `forward` for a forward's connection with the forward's name in
  `forward`, or `upgrade` for a connection upgraded after a `101`, and
  `upstream` names the upstream of an upstream route. `forwards` lists
  the forward listeners the instance started with, each with the `name`
  and `target` of the entry in effect for its address, its `listen`,
  `state` (`bound`, `retrying` with `error`, or `removed` once a reload
  removed its entry), `since`, and `active` connections; the text form
  shows one line per forward, such as `forwards    rdg 127.0.0.1:443 ->
  rdg.internal.example:443 bound, 1 active` ([0013 D13][d13-13]). A
  channel of the RD Gateway is a tunnel of kind `channel` with its
  gateway session in `session`; a `CONNECT` tunnel or a forward's
  connection handed to the RD Gateway has the route `rd-gateway` and,
  once it joined a gateway session, that session in `session`
  ([0013 D3][d13-3]). `rd_gateway` has `state` (`off`,
  `serving`, or `unavailable` with `error`), its `listener` with an
  `address`, the state of a proxy listener or `none`, and `since` while
  it is bound or retrying, its `names`, the `certificate` in use
  (`sha256`, `names`, `not_before`, `not_after`, `covers_names`, and
  `uncovered`, the entries of `names` that it does not cover, when there
  are any), and `sessions_active`; it never holds a name that a client
  sent. The text form adds a line such as
  `rd-gateway  serving on 127.0.0.1:18443 (bound), any credentials, 1
  session` and the certificate's names, fingerprint, and expiry. A
  tunnel's `interface` is the decision-log value of [0008 D15][d8-15]: a
  configured interface name, `other`, or empty. `interfaces` lists the
  `[[interface]]` definitions in
  configuration order with their state, and is empty without
  definitions; it never contains a MAC address. A demoted interface's
  `since` is the start of its demotion, `recheck_at` when it is or was
  due for a recheck, `recheck_interval` its current interval as a Go
  duration, and `rechecks_failed` the failed rechecks of the demotion;
  these are empty or 0 otherwise, and `recheck_at` is empty while a
  demoted interface is offline. The text form shows `demoted, recheck in
  3m12s (every 4m0s, 3 failed)`, or `recheck due` once `recheck_at` has
  passed ([0012 D10](0012-private-route-failover-and-rechecks.md#d10-observability)).
  `demoted_until`, which 0.3.0 had, is removed: a demotion has no end
  time. `stats` is `enabled`,
  or `unavailable` when the database could not be opened, migrated, or
  written at start, with the reason in `stats_error`; the text form
  prints `stats  unavailable: <reason>` ([0005 D4][d5-4]).
  `stats_last_write_error` and `stats_last_write_error_at` hold the last
  failed flush since start and are absent while none has failed; the text
  form prints `last write error at <time>: <message>` under `stats`.
- `admin` is the admin listener of [0005 D5][d5-5] as the instance
  started it: `listening` on `address`, `unavailable` with the bind error
  in `error`, or `disabled` with an empty `address` when `admin.listen` is
  `""`. The text form prints `admin  <address> listening since <time>`,
  `admin  <address> unavailable: <error>`, or `admin  disabled`. A
  changed `admin.listen` applies at the next start and shows under
  `restart_required` meanwhile.
- `log.rotation_failures` counts the failed rotations and reopens since
  start (D7), so an operator sees a log that cannot rotate without reading
  the launchd file.
- `rlimit_nofile` is the soft limit on open files. It is 0 where there is
  none, as on Windows, or where it could not be read, and the text form
  then prints `open files  n/a` ([0011 D2][d11-2]).
- `cuttle status` prints these fields as text, and `--json` prints the
  object. When a path the service reports differs from the one the command
  resolves, the command writes a warning per path to stderr and still
  exits 0.
- `cuttle reload` exits 0 after a reload and prints `restart required:`
  with the keys of `restart_required` and each warning. When the service
  refuses the file it prints each error to stderr and exits 1.
- Without a reachable socket, `cuttle status`, `cuttle reload`, and
  `cuttle stop` exit 1 and name the socket path. Another method on a
  path gets `405`.
- `listeners` follows the order of `proxy.listen`, retrying listeners
  included.

### D5. First run

`cuttle serve`:

1. Resolves paths and sets umask 077.
2. Opens the log (D7).
3. Writes the starter configuration if none exists and logs its path.
4. Loads and validates the configuration. On errors it writes them to the
   log and stderr and exits with status 1. Under launchd it is relaunched
   about every 10 s and starts by itself once the file is fixed.
5. Opens the control socket; failure is not fatal. A socket on which
   another instance answers stops startup with status 1 before step 6,
   so a second `cuttle serve` never opens the statistics database of a
   running instance, and a newer one never migrates it under that
   instance ([OI-0006][oi] BD-R1).
6. Opens the statistics database (M2); failure is not fatal
   ([0005 D4][d5-4]). The control socket accepts connections from step 5
   and answers them once the listeners have bound, so a command sent
   while the statistics open, for at most 10 s, waits for its answer.
7. Binds listeners ([0003 D9][d3-9]).
8. Logs the version, name, paths, and listeners. Without a password file it
   logs that admin login stays disabled until `cuttle admin passwd` runs.

On Windows ([0011 D5, D6](0011-windows-platform.md#d6-atomic-write-directory-sync-and-log-rotation))
step 1 sets no umask, because the private DACLs of D2 replace it, and
after step 2 cuttle opens `crash.log` beside the log for appending and
makes it the runtime's crash output, so that a panic leaves its trace
there. A `crash.log` whose owner is not a trusted principal, or that
cannot be opened, logs one warning, `crash output unavailable; running
without it`, and cuttle runs without crash output. On macOS launchd
captures the crash output (D7), and no `crash.log` is created.

### D6. Signals and shutdown

On `SIGTERM`, `SIGINT`, or a stop request (`POST /v1/stop`, D4, which
`cuttle stop` sends):

1. Close the proxy, forward ([0013 D2][d13-2]), RD Gateway
   ([0013 D4][d13-4]), admin, and control listeners.
2. Close idle client connections and stop reading new requests.
3. Wait up to 5 s for in-flight plain-HTTP exchanges, and stop retrying
   listeners that have not bound ([0003 D9][d3-9]).
4. Close every tunnel, every forward's connection, also one still
   deciding or dialing, every connection handed to the RD Gateway
   ([0013 D3][d13-3]), every gateway session with its channel, every
   connection upgraded after a `101`
   ([0002 D5][d2-5]), and every remaining connection with outcome
   `shutdown`. An exchange still in flight when the drain ends also logs
   `shutdown`. Then wait, for at most 1 s, until every request handler
   has returned, so every decision line is written before `stopped`.
5. Flush statistics within 1 s and close SQLite. The flush writes every
   pending row, including the final bytes and decisions of the tunnels
   that step 4 closed, so it cannot start before step 4 ends; a write
   still waiting for a lock when the second ends gives up, and its rows
   are lost ([0005 D4][d5-4]).
6. Log `stopped` and exit with status 0.

The steps take at most 5 s + 1 s + 1 s = 7 s, which leaves 1 s of P5's
8 s for closing the log and exiting, and stays below the formula's
`stop_timeout 15`; launchd's default of 5 s observed in research is too
short ([research 0001 §2][r1-2]). A flush of the 20,000 keys that
statistics hold at most before folding (0005 D4) took 72 ms in
`TestStatsRowSize` without the race detector, so 1 s is ample. The log
line `stopping` names the signal (`signal=terminated`,
`signal=interrupt`) or `cause=stop_request`. Once the shutdown has
started, by a signal or a stop request, a further `SIGTERM` or `SIGINT`
exits at once with status 1. `SIGHUP` reloads the configuration. A Go
panic exits with status 2 and writes to stderr, which launchd sends to
`$(brew --prefix)/var/log/cuttle.log`.

On Windows ([0011 D8][d11-8]) Ctrl+C and Ctrl+Break arrive as `SIGINT`
and get the 7 s budget above, as every stop request does. Closing the
console window arrives as `SIGTERM`, after which Windows ends the
process at 5 s, so that `SIGTERM` gets 2.5 s for in-flight exchanges,
0.5 s for handlers, and 1 s for the flush, 4 s in all. Windows never delivers
`SIGHUP`; `cuttle reload` and the admin UI reload there. Logoff,
shutdown, and Task Scheduler's End terminate cuttle without a drain.

### D7. Logging and rotation

- `log/slog` text lines go to `$XDG_STATE_HOME/cuttle/cuttle.log`, and also
  to stderr when stderr is a terminal.
- cuttle rotates its own log: before a write would take the file past
  10 MiB, it closes the current file, renames `.4` to `.5` and so on down
  to the current file to `.1`, then opens a new file. Closing first means
  that cuttle's own handle never blocks the rename, which Windows refuses
  for an open file ([0011 D6][d11-6]). Five rotated files bound the total
  at 60 MiB. The writer is in-house and needs no dependency
  ([research 0001 §7][r1-7]).
- A failed rotation never stops logging. When a rename keeps failing, the
  writer reopens the current file and keeps appending to it, which then
  grows past 10 MiB, and tries again after each further 10 MiB. On
  Windows a viewer that holds a log file open without delete sharing
  blocks its rename, which counts as such a failure. When the file cannot
  be reopened, that line is lost and the next write tries again. Every
  failure is counted, `cuttle status` shows the count as
  `log.rotation_failures` (D4), and the first failure of each run of
  failures is written to stderr, which under launchd is the launchd file.
  A current file deleted by someone else is not a failure: the next
  rotation opens a new one without shifting the rotated files. Until that
  rotation, lines go to the deleted file and are lost. A deleted log
  directory is recreated only at the next start: until then the rotation
  cannot open a new file, and each later line is lost and counted as a
  failure.
- The launchd file receives only output from before the log opens,
  configuration errors at start (D5 step 4), the first failure of each run
  of log failures, and runtime panics, so it stays small without rotation.
  Windows has no launchd file: panics and fatal errors also go to
  `crash.log` beside the log (D5), which cuttle never rotates.
- Levels: `debug` adds tunnel-open and connection events; `info` has
  decisions, lifecycle events, interfaces coming online or leaving
  demotion (`interface restored` with `cause` `rechecked`, `connected`,
  or `disabled`), and rechecks that do not connect (`interface recheck`
  with `result`, `reason`, `next_in`, and the triggering decision's
  `id`, [0012 D10](0012-private-route-failover-and-rechecks.md#d10-observability));
  `warn` has rejected sources and connection limits, retrying
  listeners, with `forward=<name>` for a forward's, the listener of a
  forward that a reload removed (`forward removed; restart to close its
  listener`, at most once a minute, [0013 D12][d13-12]), statistics
  write errors, interfaces going offline or demoted,
  the interface identity warnings ([0008 D3][d8-3]), and the RD
  Gateway's state lines of [0013 D13][d13-13]: `rd gateway unavailable`,
  the certificate's coverage and expiry, and `rd gateway session error`;
  `info` also has `rd gateway certificate created` and `rd gateway auth
  failed`, and `debug` the `rd gateway request` and `rd gateway packet`
  lines that the device checks read;
  `error` has failures that stop a component. Rejected-source and limit
  warnings come at most once per source per minute and at most 60 per
  minute in all. One `warnings suppressed` line per minute then gives the
  `count` of rejected or limited connections that got no warning line and
  were not covered by a line of the same kind for the same source within
  the last minute, which also shows the size of a flood
  ([0003 D12][d3-12]).
- Privacy rules are in [0002 D8][d2-8].

### D8. Tap and formula

- The tap is the public GitHub repository `neutrospec/homebrew-tap`, tapped
  as `neutrospec/tap`, with `Formula/cuttle.rb`. The source repository is
  the public `neutrospec/cuttle`, MIT-licensed ([OI-0004][oi]). Since
  Homebrew 6, users install with the fully qualified name or trust the tap
  first ([research 0001 §1][r1-1]); `brew install neutrospec/tap/cuttle`
  also records the formula in the user's trust store, so later
  `brew services` and `brew test` commands need no separate trust step.
- The formula's source of truth is
  [packaging/homebrew/cuttle.rb](../../packaging/homebrew/cuttle.rb). At
  each release it is copied into the tap with `url` naming the new tag and
  `sha256` set to that tag tarball's checksum: a tag's tarball cannot
  contain its own checksum, so the repository copy holds a placeholder.
  The source file never has a `bottle do` block. `brew pr-pull` writes that
  block in the tap, and the next release's copy drops it, because it
  describes the previous version's bottles. The header comment, the same
  in both copies, says so.
- Releases are tags `vX.Y.Z` with GitHub's source tarball. `head` tracks
  `main` for development. The tap serves prebuilt bottles where one fits
  the Mac and otherwise builds from source; see
  [Bottles](#bottles) and the [release procedure](#release-procedure)
  below.

```ruby
class Cuttle < Formula
  desc "Explicit HTTP and HTTPS forward proxy with rule-based routing"
  homepage "https://github.com/neutrospec/cuttle"
  url "https://github.com/neutrospec/cuttle/archive/refs/tags/v0.1.0.tar.gz"
  sha256 "<sha256 of that tarball>"
  license "MIT"
  head "https://github.com/neutrospec/cuttle.git", branch: "main"

  depends_on "go" => :build
  depends_on :macos

  allow_network_access! :test

  def fetch
    system "go", "mod", "download"
  end

  def install
    ENV["CGO_ENABLED"] = "0"
    system "go", "build", *std_go_args(ldflags: "-X main.version=#{version}"), "./cmd/cuttle"
  end

  def caveats
    # Paths, the admin URL, the cuttle.env override, stopping before
    # uninstalling, and the files uninstalling leaves; see the source file.
  end

  service do
    run [opt_bin/"cuttle", "serve"]
    keep_alive true
    process_type :interactive
    stop_timeout 15
    log_path var/"log/cuttle.log"
    error_log_path var/"log/cuttle.log"
  end

  test do
    # XDG_RUNTIME_DIR in testpath, a block-default config on free_port,
    # `cuttle check`, then under with_test_process a raw CONNECT over
    # TCPSocket must get "HTTP/1.1 403", and `cuttle version` must print
    # the formula version; see the source file.
  end
end
```

The Homebrew 7.0 API the formula uses, checked against the installed
Homebrew and in TASK-0015 with a throwaway tap ([OI-0003][oi]):

- `fetch` is a public formula method. It runs after unpacking, with
  network access, and `go mod download` fills Homebrew's package-manager
  cache (`GOPATH` and `GOCACHE` under `$(brew --cache)`). `install` then
  runs with all network denied and only those caches writable, so
  `go build` works offline from the downloaded modules; no `GOFLAGS` or
  `GOPROXY` setting is needed. The `go` directive must not exceed the
  Homebrew `go`, because Homebrew sets `GOTOOLCHAIN=local`.
- `std_go_args(ldflags: ...)` expands to `-trimpath -o=<bin>/cuttle
  -ldflags=-s -w -X main.version=<version>`.
- `CGO_ENABLED=0` makes the build independent of the C toolchain; cuttle
  has no cgo files ([0008 D16][d8-16]), and the built binary records
  `CGO_ENABLED=0`. modernc.org/sqlite is pure Go and builds this way.
- `depends_on :macos`, because cuttle does not build for Linux (interface
  binding is darwin-only).
- Network access is allowed in every phase unless the formula restricts
  it. `allow_network_access! :test` allows it for `test` and denies it for
  `build` and `postinstall`; `fetch` keeps network access regardless. The
  test needs it: with `deny_network_access! :test`, the sandbox refuses
  even Homebrew's own `free_port` (`Errno::EPERM` from `bind(2)`), so
  loopback TCP is network access to the test sandbox.
- `free_port` and `with_test_process` are public test helpers;
  `with_test_process` sends `SIGTERM` when the block ends and `SIGKILL`
  after 5 s. The test sandbox sets `HOME` and `XDG_CONFIG_HOME` inside
  `testpath` and `TMPDIR` to `HOMEBREW_TEMP`; the test sets
  `XDG_RUNTIME_DIR` to a 0700 directory in `testpath`, so the control
  socket does not land in the shared `$HOMEBREW_TEMP/cuttle`.
- The test sends the `CONNECT` itself over `TCPSocket` instead of running
  curl: it then depends on no curl version or proxy environment variable,
  and `brew audit --strict` rejects curl's `-w '%{http_connect}'` under
  RuboCop's `Style/FormatStringToken`.
- `service do` accepts `run`, `keep_alive`, `process_type`,
  `stop_timeout`, `log_path`, and `error_log_path`. `brew services start`
  writes `~/Library/LaunchAgents/sh.brew.cuttle.plist` with label
  `sh.brew.cuttle` and merges `cuttle.env` into `EnvironmentVariables`.
- The per-service environment file is
  `$HOMEBREW_USER_CONFIG_HOME/services/cuttle.env`:
  `$XDG_CONFIG_HOME/homebrew/services/cuttle.env` when the shell that runs
  `brew` sets `XDG_CONFIG_HOME`, otherwise `~/.homebrew/services/cuttle.env`.
  Homebrew skips a group- or world-writable file. It applies at the next
  `brew services start` or `restart`.

The service block decisions:

- No `--config` and no `XDG_*` in the block. cuttle resolves paths at run
  time, and the `.env` file covers custom values
  ([research 0001 §5][r1-5]).
- `keep_alive true` restarts after crashes and failed starts. A Go panic
  exits with status 2, not a signal, so `keep_alive crashed: true` would
  miss it. `brew services stop` uses `bootout`, which launchd does not undo.
  Observed: a clean exit after `SIGTERM` (`last exit code = 0`) and a
  `SIGKILL` are relaunched at once, and an invalid configuration exits 1
  and is relaunched every 10 s until the file is fixed.
- `stop_timeout 15` covers the D6 budget; `launchctl print` reports
  `exit timeout = 15`.
- `process_type :interactive`, because an unset `ProcessType` lets launchd
  throttle CPU and I/O, and cuttle carries interactive browser traffic
  ([research 0001 §2][r1-2]); `launchctl print` reports
  `spawn type = interactive`. Assumption C1.
- No `require_root`; `sudo brew services` is unsupported.

Uninstalling leaves the XDG files, the `var/log` file, and the
`cuttle.env` file. `brew uninstall` does not stop the service: the job
stays loaded and running from the deleted keg, its plist stays in
`~/Library/LaunchAgents`, and `brew services cleanup` skips it ("not
managed by `brew services`"), because it stops only running jobs whose
formula is still installed and removes only plists of jobs that are not
running. The caveats and the README therefore say to stop first:
`brew services stop cuttle`, `brew uninstall cuttle`,
`brew services cleanup`, then removal of the three XDG directories, the
log, and any `cuttle.env`. After an uninstall without a stop,
`launchctl bootout gui/$(id -u)/sh.brew.cuttle` stops the job and
`brew services cleanup` then removes its plist. `brew services start` also
runs `launchctl enable`, which leaves an `sh.brew.cuttle => enabled`
record in launchd's per-user override database; it is launchd's default
state, harmless, and removing it needs root.

#### Bottles

The tap's own GitHub Actions build the bottles with Homebrew's standard
flow, from the workflows that `brew tap-new` generates (Homebrew 7.0.16,
`.github/workflows/tap-new-tests.yml` and `tap-new-publish.yml`):

- `tests.yml` runs `brew test-bot` for each pull request that changes
  `Formula/cuttle.rb` and keeps the bottles as workflow artifacts. Pushes
  to the tap's `main` do not run it.
- `publish.yml` is dispatched by hand with the pull request number and
  its head commit, both required. `brew pr-pull` and `brew pr-upload` load
  the pull request's formula in a job that holds `contents: write`,
  `id-token: write`, and `attestations: write`, so a first step refuses
  the run unless all of these hold:
  - the head commit is given as 40 hex digits and is the pull request's
    current head;
  - the pull request is open against `main` and comes from a branch
    `bump-cuttle-X.Y.Z` of the tap itself, not from a fork, whose author
    could push a new head after the checks;
  - the pull request changes `Formula/cuttle.rb` and no other file, both
    in its full file list, read across all pages, and in each of its
    commits. No other file then reaches `main`, and `tests.yml` ran as it
    is on `main`, so its artifacts are the bottles that `brew test-bot`
    built;
  - the newest `tests.yml` run for the head commit has completed and
    succeeded. `brew pr-pull` alone takes the newest completed run,
    passed or failed.

  It then runs `brew pr-pull --no-upload`, attests the bottles with
  `actions/attest`, uploads them with `brew pr-upload`, pushes the pull
  request's commits and the bottle commit to `main`, and deletes the pull
  request branch if it still points at the published commit. The pull
  request stays open: GitHub neither closes it for the deleted branch nor
  acts on the `Closes #N.` that `brew pr-pull` adds, because the push is
  made with `github.token`, so the release procedure closes it by hand.
  Attesting before the upload is what homebrew-core's own publish
  workflow does.
- `install-check.yml` is dispatched by hand with the release version and
  reproduces an install on another computer (release procedure, step 5).

The build matrix is `macos-26`, GitHub's standard runner for Apple
Silicon macOS 26, which gives the bottle tag `arm64_tahoe`:

- cuttle supports macOS 26 and later. Up to 0.6.0 the matrix also had
  `macos-15` for `arm64_sequoia`. On 2026-12-23 the user ended the
  support of macOS 15 from 0.7.0 on: three attempts of the 0.7.0 pull
  request got no `macos-15` runner, each cancelled after 15 minutes,
  during a shortage that others report too (actions/runner-images issue
  15291), and each release's `arm64_sequoia` bottle had at most five
  downloads, the project's own checks included. The formula does not
  refuse an older macOS: Homebrew may still build cuttle from source
  there, untested, so an existing installation can upgrade where Apple's
  Command Line Tools are installed.
- Homebrew's Tier 1 on Apple Silicon is macOS 27 (Golden Gate), 26, and
  15. Intel macOS is Tier 3: Homebrew no longer builds Intel bottles and
  removes Intel support in or after September 2027 (`docs/Support-Tiers.md`,
  reviewed 2026-11-19). homebrew-core's `go` 1.27.4 has no Intel macOS
  bottle, and `brew test-bot` bottles a formula only when its build
  dependencies are bottled for the runner's macOS, so an Intel runner
  would yield no bottle. Intel Macs build from source.
- The only macOS 27 runner, `xcode-27`, announced generally available on
  2026-11-23 (actions/runner-images announcement 15397), is also the only
  runner newer than every bottle tag. It therefore stays out of the build
  matrix and runs the install check, where it proves the older-OS
  fallback below (C5), the path that macOS 27 and any later macOS take
  until a bottle exists for them. A native `arm64_golden_gate` bottle
  would add nothing for a binary whose minimum macOS is 13.
- The labels are pinned, because `macos-latest` moves to new macOS
  versions on GitHub's schedule and would change the tags silently. When a
  runner image retires, as macOS 14 did on 2026-11-02, or a runner for a
  macOS newer than 27 appears, revisit the matrix: keep one runner newer
  than every bottle tag for the install check, and change the `tests.yml`
  matrix and the expected tags in `install-check.yml` together.

On a Mac with no bottle for its macOS, Homebrew pours the newest bottle
for an older macOS on the same architecture (`find_older_compatible_tag`
in `Library/Homebrew/extend/os/mac/utils/bottles.rb`; `brew bottle` writes
the tags newest first). macOS 27 on Apple Silicon therefore pours
`arm64_tahoe`. Only Homebrew's developer mode on a prerelease macOS with
`HOMEBREW_SKIP_OR_LATER_BOTTLES` turns this off. An older bottle is safe
for cuttle: Go records the minimum macOS in the binary whatever the build
machine runs (`LC_BUILD_VERSION` `minos 13.0` with Go 1.27), and with
`CGO_ENABLED=0` the binary links only `libSystem`, `libresolv`,
CoreFoundation, and Security. Assumption C5.

Without a fitting bottle, on Intel, on Apple Silicon before macOS 26
(unsupported), with `--build-from-source`, or with `--HEAD`, `brew
install` builds from source with Homebrew's `go` as before: `depends_on
"go" => :build`, `fetch`, and `install` are unchanged. A version already
built from source stays so until the next upgrade or `brew reinstall
cuttle`.

The bottles are hosted on the tap's GitHub Releases, at
`https://github.com/neutrospec/homebrew-tap/releases/download/cuttle-<version>/`,
the root URL that `brew test-bot` gives a formula of a tap other than
homebrew/core (`Library/Homebrew/test_bot/formulae.rb`). Downloads need no
token. GitHub Packages, the `--github-packages` choice of `brew tap-new`,
would need `packages: write` and a registry token and adds nothing for a
public tap. When a user sets `HOMEBREW_VERIFY_ATTESTATIONS`, Homebrew
checks a tap bottle's build provenance against the tap repository and
refuses a bottle without one (`check_formula_attestation` in
`Library/Homebrew/attestation.rb`), so every bottle is attested.

The workflows use `github.token`. The tap's default workflow permission
is read, its `main` has no protection or rulesets, and each job declares
its permissions:

- `tests.yml`: `actions`, `checks`, `contents`, and `pull-requests`, all
  read, as in the template.
- `publish.yml`: `contents: write` to create the release, upload the
  bottles, push `main`, and delete the branch; `actions: read` for the
  workflow run and its artifacts; `checks: read` to match the pull
  request's check suites to `tests.yml`; `pull-requests: read` for its
  commits, files, labels, and reviews; `issues: read` for the issue
  listing in `brew pr-pull`; `attestations: write` and `id-token: write`
  for the attestation. The template's `pull-requests: write` is lowered to
  read, because neither `brew pr-pull` nor `brew pr-upload` writes to a
  pull request. Assumption C6.
- `install-check.yml`: `contents: read` and `attestations: read`.

A push made with `github.token` starts no workflow, so the bottle commit
does not run the tap's `audit.yml`.

The tap also carries `Formula/canopy.rb`, which canopy's release bot
pushes to `main` and which builds from source by design. Because
`tests.yml` runs only for pull requests that change `Formula/cuttle.rb`
and `publish.yml` refuses pull requests that change any other file,
canopy still runs `audit.yml` alone and gets no bottles. The dependency
runs the other way: `brew test-bot --only-tap-syntax` runs `brew style`,
whose actionlint step covers every workflow, `brew readall`, and
`brew audit` over the whole tap, so a defect in canopy's formula or in
`audit.yml` fails a cuttle pull request until it is fixed.

#### Release procedure

Each step that pushes to a remote or dispatches a workflow needs the
user's approval.

The workflows must be on the tap's `main` before any release pull
request: GitHub dispatches `publish.yml` only from the default branch, and
`publish.yml` accepts only pull requests that change `Formula/cuttle.rb`
alone. The one-time bootstrap (TASK-0026) therefore first pushes the
workflows commit to the tap's `main`, and only then pushes
`bump-cuttle-0.2.0` and opens its pull request. That branch changes only
the header comment, because 0.2.0 is already in the tap; from there on
the steps below apply.

Before each push to the tap, the orchestrator runs this check from the
main checkout's root, which holds `.env`. `scripts/publish-scan` does not
fit the tap: it scans everything a remote serves, and although it
accepts GitHub's `refs/pull/*` refs and leaves the identities of the
commits that only they reach out of its exact identity set (OI-0009),
the tap's `main` holds canopy's bot commits, whose identities are not in
`CUTTLE_PUBLISH_IDENTITIES`. The check applies the same pattern and the
same `grep` to what the push sends: the patches and messages of
`origin/main..<ref>` and the branch name. It refuses a range that
contains a merge commit, because `git log -p` shows no diff for a merge
and the release flow never makes one. It also requires every
author and committer of those commits to be one of
`CUTTLE_PUBLISH_IDENTITIES`. Save it in a scratch directory and run
`sh <file> <tap clone> <local ref>`, for example
`sh tap-push-check.sh <tap clone> bump-cuttle-X.Y.Z`. It prints
`tap push check: pass` and exits 0 only when every count is 0:

```sh
set -eu
export LC_ALL=C
tap=$1 ref=$2
test -f .env || { echo "run from the main checkout's root, which holds .env" >&2; exit 1; }
git -C "$tap" fetch --quiet origin
range="origin/main..$ref"
p=$(. ./.env >/dev/null 2>&1 && printf '%s' "${CUTTLE_PUBLISH_SCAN_PATTERNS-}")
ids=$(. ./.env >/dev/null 2>&1 && printf '%s' "${CUTTLE_PUBLISH_IDENTITIES-}")
test -n "$p" || { echo "no CUTTLE_PUBLISH_SCAN_PATTERNS in ./.env" >&2; exit 1; }
test -n "$ids" || { echo "no CUTTLE_PUBLISH_IDENTITIES in ./.env" >&2; exit 1; }
d=$(mktemp -d)
trap 'rm -rf "$d"' EXIT
git -C "$tap" rev-list "$range" >"$d/commits"
test -s "$d/commits" || { echo "$range is empty" >&2; exit 1; }
test -z "$(git -C "$tap" rev-list --merges "$range")" ||
	{ echo "$range contains a merge commit" >&2; exit 1; }
git -C "$tap" -c core.quotePath=false log -p --text --no-ext-diff --no-textconv \
	--no-use-mailmap --no-show-signature --format=%B "$range" >"$d/text"
printf '%s\n' "$ref" >>"$d/text"
n=$(/usr/bin/grep -a -i -E -c -e "$p" "$d/text" || test $? -eq 1)
git -C "$tap" log --no-use-mailmap --format='%an <%ae>%n%cn <%ce>' "$range" >"$d/ids-raw"
sort -u "$d/ids-raw" >"$d/ids"
printf '%s\n' "$ids" | tr ';' '\n' | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//' |
	sort -u >"$d/allowed"
comm -23 "$d/ids" "$d/allowed" >"$d/unexpected"
echo "commits $(wc -l <"$d/commits" | tr -d ' '), matches $n," \
	"unexpected identities $(wc -l <"$d/unexpected" | tr -d ' ')"
test "$n" -eq 0
test ! -s "$d/unexpected"
echo "tap push check: pass"
```

1. After the tag `vX.Y.Z` is published in `neutrospec/cuttle`, take the
   sha256 of
   `https://github.com/neutrospec/cuttle/archive/refs/tags/vX.Y.Z.tar.gz`.
   Copy `packaging/homebrew/cuttle.rb` to `Formula/cuttle.rb` on a new
   branch `bump-cuttle-X.Y.Z` of the tap from its `main`, change only
   `url` and `sha256`, and commit as `cuttle vX.Y.Z`. The copy drops the
   previous version's `bottle do` block. The branch follows Homebrew's
   `bump-<formula>-<version>` convention, which also keeps its name apart
   from the release tag `cuttle-X.Y.Z`.
2. Run the check above for `bump-cuttle-X.Y.Z`, push the branch, and open
   a pull request against `main`.
3. Wait until `tests.yml` is green for the pull request's head commit,
   with the artifact `bottles_macos-26`. Fix failures with further commits
   on the branch that also change only `Formula/cuttle.rb`, each pushed
   after the check. When the tap's workflows change on `main` while the
   pull request is open, rebase the branch on `main` and push it with
   `--force-with-lease` after the check: a rerun uses the workflow of the old
   merge commit, and a pull request reopened soon after may too.
4. Dispatch `publish.yml` with the pull request number and the full head
   commit SHA, both required. Check that the release `cuttle-X.Y.Z` holds
   `cuttle-X.Y.Z.arm64_tahoe.bottle.tar.gz` (with `.bottle.N.` and a
   `rebuild N` line when the version was bottled again, as the first 0.2.0
   bottles were with `rebuild 1`, since 0.2.0 was already in the tap); that
   `main` ends with the pull request's commit and `cuttle: add X.Y.Z
   bottle.`, whose `bottle do` block names the tag and the release URL;
   that the branch is gone; and that the tap lists the attestations. Then
   close the pull request with a comment that names the published commits.
   If a
   run fails after publishing the release but before pushing `main`,
   delete the release and its tag `cuttle-X.Y.Z` in the tap and dispatch
   again, because `brew pr-upload` replaces assets only in a draft
   release.
5. Dispatch `install-check.yml` with `X.Y.Z`. On clean runners, `brew
   install neutrospec/tap/cuttle` must pour the expected bottle,
   `arm64_tahoe` on `macos-26` and on `xcode-27` (macOS 27), install no
   formula besides cuttle and no `go`, and leave a receipt that says the
   keg was poured from a bottle. Then `cuttle version` must print `cuttle
   X.Y.Z`, `brew test` must pass, and a reinstall with
   `HOMEBREW_VERIFY_ATTESTATIONS=1` must verify the attestation.
6. On the Mac that runs the service, run `brew update` and
   `brew upgrade cuttle`, which pours the bottle, then `cuttle check` and
   `brew services restart cuttle`, as the README says.

`publish.yml` pushes a release's new `url` together with its bottle
commit, so the tap's `main` never offers a version without bottles for
the matrix.

The tap receives only these refs, the counterpart of the public-ref rule
for `neutrospec/cuttle` in AGENTS.md:

- `main`: changes the user approves, such as to the tap's workflows,
  canopy's release bot commits, and `publish.yml`'s push of each
  release's commits and bottle commit;
- one branch `bump-cuttle-X.Y.Z` per release, which `publish.yml`
  deletes;
- tags `cuttle-X.Y.Z`, which GitHub creates when `publish.yml` publishes
  the release of that name with its bottles and their attestations.

The tap never receives `vX.Y.Z` tags; they belong to `neutrospec/cuttle`.

#### Windows release assets

Every tag `vX.Y.Z` also gets a GitHub release of `neutrospec/cuttle` with
the Windows zips and `SHA256SUMS`
([0011 D13](0011-windows-platform.md#d13-release-assets)). The tap's steps
above do not change and may run alongside these. Each push, workflow
dispatch, publication, and draft deletion needs the user's approval at the
time. Every dispatch of the workflow runs its file from `main`, which
the workflow enforces:

```sh
gh workflow run windows-release.yml --repo neutrospec/cuttle --ref main -f ref=<tag|main> -f dry_run=<bool>
```

A dry run (`-f ref=main -f dry_run=true`, or a tag with `dry_run=true`)
builds and smoke-tests only.

1. Before the tag: `pinnedGo` in `tools/release/main.go` is the latest
   patch release of its minor version that
   `https://go.dev/dl/?mode=json` lists; if it is not, move it in its own
   commit on `main` with T0 and T1 evidence
   ([0011 D13, Toolchain](0011-windows-platform.md#toolchain)).
   `CHANGELOG.md` has the version's section, and the commit to tag is on
   `main` and has passed T0 including the Windows cross-checks. Before
   the first Windows release, the user sets the repository's default
   workflow permission to read and enables immutable releases.
2. The approved push of `vX.Y.Z`, followed by its post-push
   `scripts/publish-scan` of `origin`, starts `windows-release.yml`, which
   builds, smoke-tests on `windows-2025` and `windows-11-arm`, attests,
   and creates a draft. It never publishes and never changes an existing
   release.
3. From the main checkout's root, run
   `sh scripts/release-asset-check vX.Y.Z`; it must pass. It uses the Go
   that the tag pins, and when the local `go` is another version, the go
   command fetches that one into the module cache with checksum
   verification, which needs the network. Download the
   draft's assets into the orchestrator's scratch directory with
   `gh release download vX.Y.Z --repo neutrospec/cuttle --dir <scratch>/vX.Y.Z`;
   their `SHA256SUMS` must equal the one that the check printed, and is
   the kept `SHA256SUMS`. The orchestrator records its two lines in the
   task entry; hashes are not private.
4. With the user's approval, publish the draft with
   `gh release edit vX.Y.Z --repo neutrospec/cuttle --draft=false`.
   Publication does not wait for the outside tester.
5. Run
   `sh scripts/release-asset-check --published vX.Y.Z <scratch>/vX.Y.Z/SHA256SUMS`;
   it must pass, which requires the published release to be immutable.
6. When [0011 D15](0011-windows-platform.md#d15-outside-tester-and-milestone-close)
   asks for it, as it does until Part A has passed once: the user sends
   the zip for the tester's machine, the kept `SHA256SUMS`, and the link
   of the guide at the tag,
   `https://github.com/neutrospec/cuttle/blob/vX.Y.Z/docs/WINDOWS.md`, to
   the outside tester, who runs Part A on them when they can. The hash
   that the tester reports from checklist step A3 must equal that zip's
   line of the kept `SHA256SUMS`. A failure becomes findings of the task
   that owns the code, and the fix ships as the next patch version.

A failed workflow run leaves no release or only a draft. A defect in the
workflow is fixed on `main`, any draft that the failed run left is
deleted, and the tag is dispatched again with `-f ref=vX.Y.Z
-f dry_run=false`. That run's attestations name `main` and main's commit
rather than the tag's, so steps 3 and 5 for its draft add `--dispatched`
to the asset check. A defect in the tagged tree ships as the next patch
version, and the tag stays. A
draft is deleted only by the user on the release page, or by the
orchestrator with the user's approval, for the release ID that the
releases listing gives for the tag, which the asset check also prints:
`gh api repos/neutrospec/cuttle/releases/<id> --jq .draft` must
print `true`, then `gh api -X DELETE repos/neutrospec/cuttle/releases/<id>`.
Never by tag name, never with the tag, and never for a published release.
Agents never upload or replace release assets and never create a release
outside the workflow.

## Acceptance criteria

| ID | Criterion | Check |
| --- | --- | --- |
| P1 | For each XDG variable unset, empty, relative, and absolute, the resolved paths match D1; the runtime directory falls back to `$TMPDIR` when `XDG_RUNTIME_DIR` is unset, empty, or relative, and when it is set but missing, not a directory, not 0700, or too long there is no control socket: `cuttle serve` logs one warning and creates no socket, and `cuttle status`, `reload`, and `stop` exit 1 with the reason and connect to no instance, the built `cuttle stop` included while another instance listens on the `$TMPDIR` socket. | T0 `TestPaths`; T1 `TestUnusableRuntimeDir`, `TestServeUnusableRuntimeDir`, `TestStopUnusableRuntimeDir` |
| P2 | `cuttle paths --json` equals the `paths` of `/v1/status` for the same environment; with a different `XDG_STATE_HOME` the CLI prints the mismatch warning. | T1 `TestPathsMatchService` |
| P3 | After first run, every created directory is 0700 and every file 0600. A group-writable configuration stops `cuttle serve` with an error. | T1 `TestPermissions` |
| P4 | `cuttle status` and `cuttle reload` work over the socket; a second `cuttle serve` exits with status 1, before it opens the statistics database, whose `user_version` and bytes stay unchanged; a stale socket is replaced; a 0755 socket directory leaves the service running without a control socket and logs a warning. | T1 `TestControlSocket`, `TestServeRunningLeavesStats` |
| P5 | The built binary, sent `SIGTERM` with an open tunnel and an in-flight 2 s plain-HTTP response, completes the response, closes the tunnel, and exits 0 within 8 s; a second signal exits at once. `cuttle stop` gets the same drain: [0011 H8][d11-ac]. | T1 `TestServeSIGTERM`; `TestStopCommand` |
| P6 | With a test threshold of 64 KiB, rotation keeps exactly five rotated files. | T1 `TestLogRotation` |
| P7 | `cuttle explain` prints the D3 fields for direct, upstream, block, and `--remote` targets, the `lookup` line, `--address`, and `--resolve` of [0010 D9][d10-9], and exits 2 for their misuse; `cuttle check` exits 0, 1, or 2 as specified. | T1 `TestExplainCommand`, `TestCheckCommand` |
| P8 | `brew install --build-from-source neutrospec/tap/cuttle`, `brew test cuttle`, and `brew audit --strict neutrospec/tap/cuttle` pass. | T2 at M3 |
| P9 | `brew services start cuttle` writes `~/Library/LaunchAgents/sh.brew.cuttle.plist` with `KeepAlive`, `ExitTimeOut` 15, `ProcessType` `Interactive`, and the log paths; the service serves on `127.0.0.1:3128`; `cuttle status` reaches it and its paths equal `cuttle paths`. | T2 at M3 |
| P10 | `brew services stop cuttle` logs `stopped` within 15 s without `SIGKILL`; `restart` works; after `kill -9` launchd relaunches it; with an invalid configuration it is relaunched with errors in the log and serves once the file is fixed. | T2 at M3 |
| P11 | With `XDG_STATE_HOME` in `cuttle.env`, the service uses that state directory after `brew services restart`. | T2 at M3 |
| P12 | Under the service, the application log rotates and `var/log/cuttle.log` holds only start-up output. | T2 at M3 |
| P13 | After `publish.yml`, `brew install neutrospec/tap/cuttle` on a clean runner pours `arm64_tahoe` on `macos-26` and `xcode-27`, installs no `go` and no formula besides cuttle, prints the release version, passes `brew test`, and verifies the attestation. | T2 at each release: the tap's `install-check.yml` (D8, release procedure, step 5) |
| P14 | Each tag's Windows release assets: [0011 H17][d11-ac]. | Post-landing and at each release (D8, Windows release assets) |

## Assumptions

| ID | Assumption | Smallest check |
| --- | --- | --- |
| C1 | `process_type :interactive` avoids throttling that the default would apply. | T3: latency under `brew services` with the key unset and set ([research 0001, open question 3][r1-oq]) |
| C2 | `brew test` can use loopback TCP, possibly with `allow_network_access! :test`. | Settled in TASK-0015: loopback TCP needs network access in the test phase, which the default and `allow_network_access! :test` give and `deny_network_access! :test` takes away (D8). |
| C3 | launchd sends `SIGTERM` and waits `ExitTimeOut` from `stop_timeout`. | Settled in TASK-0015: `brew services stop` delivers `SIGTERM` and `launchctl print` reports `exit timeout = 15`. cuttle exits within milliseconds, so the `SIGKILL` at 15 s was not reached. |
| C4 | The `.env` override reaches the agent's environment. | Settled in TASK-0015 with P11. |
| C5 | A bottle built on macOS 26 runs on macOS 27, because the binary sets its own minimum macOS and links only system libraries and frameworks. | Settled in TASK-0026: the first `install-check.yml` run poured `arm64_tahoe` on `xcode-27` (macOS 27.0.1) and passed `brew test` and the attestation check. |
| C6 | The `publish.yml` permissions in D8 suffice for `brew pr-pull`, the attestation, the release upload, the push to `main`, and the branch deletion. | Settled in TASK-0026: the first `publish.yml` run passed every step with them. A refusal before `brew pr-upload` leaves nothing behind in the tap. |

## Alternatives considered

- **Homebrew's `etc` and `var` for configuration and state.** Conventional
  for formulae, but shared across users and contrary to the XDG
  requirement ([research 0001 §5][r1-5]).
- **`github.com/adrg/xdg`.** It maps to `~/Library` on darwin
  ([research 0001 §4][r1-4]).
- **newsyslog rotation.** Needs sudo, which the install avoids
  ([research 0001 §7][r1-7]).
- **A PID file.** launchd tracks the process; the control socket guards
  against a second instance.

[d10-9]: 0010-resolved-address-rules-and-remote-private-reach.md#d9-explain-and-test-a-url
[d2-5]: 0002-proxy-core-and-routing.md#d5-actions-and-forwarding
[d2-7]: 0002-proxy-core-and-routing.md#d7-byte-accounting-and-live-counters
[d2-8]: 0002-proxy-core-and-routing.md#d8-decision-log
[d13-2]: 0013-rd-gateway-relay.md#d2-the-forward
[d13-3]: 0013-rd-gateway-relay.md#d3-the-rd-gateway-action
[d13-4]: 0013-rd-gateway-relay.md#d4-the-rd-gateway-endpoint
[d13-7]: 0013-rd-gateway-relay.md#d7-certificate
[d13-12]: 0013-rd-gateway-relay.md#d12-configuration-validation-and-reload
[d13-13]: 0013-rd-gateway-relay.md#d13-observability
[d3-8]: 0003-upstream-chaining-and-exposure.md#d8-unreachable-upstream-hold
[d3-9]: 0003-upstream-chaining-and-exposure.md#d9-listeners
[d3-11]: 0003-upstream-chaining-and-exposure.md#d11-destination-address-policy-for-direct-routes
[d3-12]: 0003-upstream-chaining-and-exposure.md#d12-connection-limits
[d4-5]: 0004-configuration-and-reload.md#d5-starter-configuration
[d4-6]: 0004-configuration-and-reload.md#d6-reload
[d4-7]: 0004-configuration-and-reload.md#d7-atomic-write
[d5-4]: 0005-statistics-and-admin.md#d4-write-path
[d5-5]: 0005-statistics-and-admin.md#d5-admin-listener-and-host-allowlist
[d5-6]: 0005-statistics-and-admin.md#d6-password
[d8-3]: 0008-interface-selection.md#d3-matching-system-interfaces
[d8-15]: 0008-interface-selection.md#d15-status-command-line-logging-counters-and-statistics
[d8-16]: 0008-interface-selection.md#d16-dependencies-and-platform-code
[d9-8]: 0009-web-configuration.md#d8-test-a-url
[d11-2]: 0011-windows-platform.md#d2-platform-seams-and-their-tests
[d11-6]: 0011-windows-platform.md#d6-atomic-write-directory-sync-and-log-rotation
[d11-8]: 0011-windows-platform.md#d8-stop-request-signals-and-shutdown
[d11-9]: 0011-windows-platform.md#d9-interface-selection-unavailable-and-platform-wording
[d11-ac]: 0011-windows-platform.md#acceptance-criteria
[oi]: ../OPEN_ISSUES.md
[r1]: ../research/0001-homebrew-launchd-xdg.md
[r1-1]: ../research/0001-homebrew-launchd-xdg.md#1-homebrew-formula-for-a-go-program-in-a-personal-tap
[r1-2]: ../research/0001-homebrew-launchd-xdg.md#2-service-do-and-brew-services-without-sudo
[r1-3]: ../research/0001-homebrew-launchd-xdg.md#3-xdg-base-directory-specification
[r1-4]: ../research/0001-homebrew-launchd-xdg.md#4-xdg-on-macos
[r1-5]: ../research/0001-homebrew-launchd-xdg.md#5-homebrew-conventions-versus-xdg
[r1-7]: ../research/0001-homebrew-launchd-xdg.md#7-log-handling-under-launchd
[r1-oq]: ../research/0001-homebrew-launchd-xdg.md#open-questions
[r2-6]: ../research/0002-proxy-chaining-and-interception.md#6-what-clients-show-for-proxy-generated-failures
