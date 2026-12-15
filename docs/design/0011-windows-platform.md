# 0011 — Windows platform: proxy core, file security, lifecycle, and release

**Status** — Accepted (TASK-0028: proposed on 2026-11-27, Q1–Q4
answered by the user on 2026-11-28); stages M5.1 to M5.7 landed on
2026-11-28; H19, Part A of the [Windows checklist](../WINDOWS_CHECKLIST.md)
by the outside tester, waits for the tester, who since the user's
decision of 2026-12-15 runs it on the zips of a published release (D15,
TASK-0070). M5.1 (TASK-0032) split
D3's `host_down` class from `net_down`, settled the binary scan's in-tree
check, normalization, and platform check (D13), and named the landed
interfaces. M5.2 (TASK-0033) gave the `icacls` fix for a directory its
inheritable grant, stated which rules follow links and how `OpenPrivate`
tells a new file from an existing one (D5), and named its landed
interfaces. M5.3 (TASK-0035) stated how the stop request writes its
answer before the shutdown, how `cuttle stop` bounds its steps, that any
signal after the shutdown has started exits at once, and the crash
output's warning (D6, D8), moved `OpenPrivate`'s create-or-open sequence
into untagged code (D5), and named its landed interfaces. M5.4
(TASK-0036) added `bind_private` to the refusal of D9, stated how the
refusal treats a `bind_private` of any value and an `interface` value
that is not a non-empty array, which pages lose their interface parts
and how a form save keeps the interface keys and timings, and named its
landed interfaces. M5.5 (TASK-0037) wrote the
[Windows guide](../WINDOWS.md) from D10–D12. M5.7 (TASK-0039) added the
Windows CI job and the link of the Windows test binaries in T0, stated
how the job prints its skip list and keeps its temporary files private
on C: (D14), made the zero Platform the host's in every function that
takes one, and named its landed interfaces. M5.6 (TASK-0040) landed
`tools/release`, `windows-release.yml`, and
`scripts/release-asset-check` (D13), settled how the workflow attests,
pins Go, binds its jobs to the build's bytes, and checks existing
releases and dispatches, how the asset check reads the release, its
provenance, and its immutability and rebuilds, and the module-cache trap
under `GOPROXY=off`, and named the landed interfaces.

## Context

cuttle builds and runs only on macOS. [Research 0004][r4] lists every
macOS-specific part of cuttle with its Windows counterpart: the build
blockers found by cross-compiling, the code that compiles but misbehaves
on Windows, and sixteen checks, W1–W16, that need a Windows machine. The
project has no Windows machine.

The user decided on 2026-11-27, binding for this record:

- Windows binaries ship as assets of the GitHub release of
  `neutrospec/cuttle` for each release tag. There is no Scoop, WinGet,
  MSI, or other channel for now. The repository has no GitHub releases and
  no `.github/workflows` today.
- A person outside the project, the **outside tester**, tests on Windows.
  The project's own evidence is that cuttle builds for Windows, plus every
  check that runs on macOS. Research 0004's W1–W16 become the
  [Windows checklist](../WINDOWS_CHECKLIST.md), with exact steps and
  expected results.
- The binaries are not code-signed. The documentation explains
  SmartScreen, the Mark of the Web, and the Smart App Control limitation.

The orchestrator set the scope, following research 0004's
recommendations and the user's "Windows only needs to build well":

- Targets: Windows 11 and Windows 10 22H2, amd64 and arm64, built with
  `CGO_ENABLED=0`, one native binary per architecture.
- The first Windows milestone is the proxy core: rules, upstreams and
  chaining, remote clients and listeners, the admin UI, statistics, the
  CLI, the control socket, logging, and reload. It must not misbehave
  silently at run time, so every run-time trap that research 0004 found
  is fixed here.
- Interface selection is not in it. Every key that selects interfaces is
  a configuration error on Windows, and `cuttle interfaces` says the
  feature is unavailable. This record still says how interface selection
  would come later.
- No service registration code. The documentation shows how to run
  cuttle in a console and how to start it at logon with a per-user Task
  Scheduler task, and cuttle gains a stop request that drains.
- The gateway role is allowed on Windows with a firewall rule that an
  administrator adds.
- Evidence on macOS: T0 gains Windows cross-builds and `go vet`, and unit
  tests of the Windows-specific logic that run on macOS, with the
  operating-system calls behind seams.

Terms follow the [glossary](../GLOSSARY.md). In this record, "the user"
is the Windows account that runs cuttle, identified by its security
identifier (SID); "Administrators" is the built-in group `S-1-5-32-544`,
and "SYSTEM" is the LocalSystem account `S-1-5-18`. Windows paths use
`C:\Users\<user>` as a placeholder. [Design 0010][d10] (TASK-0027) adds
`resolved_cidrs`, `allow_remote_private`, and `bind_private` and names
eleven [OS-specific points][d10-os], OS-1 to OS-11, which D10 answers for
Windows.

## Decisions

### D1. Scope and targets

| Area | First Windows milestone (M5) | Later, or not planned |
| --- | --- | --- |
| Proxy | Rules, `direct`, `block`, upstreams, chaining, disclosure modes, loop detection, the unreachable hold, `CONNECT`, plain HTTP, WebSocket | — |
| Exposure | Listeners, remote clients, sources, ports, limits; the gateway role with an administrator's firewall rule (D11) | — |
| Forwards | From M6.1 ([design 0013][d13] D2, TASK-0051): `[[forward]]` listeners with the source check and limits, decided by the rules as on macOS; the guide gives the firewall rule of a non-loopback forward listener (D11, M6.4) | — |
| RD Gateway | From M6.2 ([design 0013][d13] D4–D11, D16, TASK-0052): `[rd_gateway]` with its listener, the generated certificate in `%LOCALAPPDATA%\cuttle\rd-gateway\` with the private DACLs of D5, and `cuttle rd-gateway`, as on macOS; the guide gives the firewall rule of its listener and the client's trust step (D11, M6.4) | — |
| Operation | CLI, control socket, `cuttle stop` (D8), reload through `cuttle reload` and the admin UI, logging and rotation, admin UI, statistics | Reload on `SIGHUP`, which Windows never delivers |
| Interfaces | Refused with a clear message (D9) | Interface selection after checks W1–W6 (D16) |
| Background | A console window, or a per-user logon task that the guide documents (D11) | A Windows service, service registration code, the Event Log |
| Distribution | Zip assets on the GitHub release, built by a workflow (D13) | Scoop, WinGet, MSI, code signing |
| Evidence | macOS T0 cross-checks and unit tests (D14), Windows CI (D14), the release smoke job (D13), the outside tester (D15) | T1 on Windows |

- **Versions.** Windows 11 and Windows 10 22H2. Go needs Windows 10, the
  control socket's AF_UNIX needs 1803, and no Windows Server version is a
  target ([research 0004 §10][r4-10]).
- **Architectures.** amd64 and arm64, each with its own binary, because
  Windows 10 on Arm cannot run amd64 binaries. Both are cross-compiled
  with `CGO_ENABLED=0`, as on macOS ([0008 D16][d8-16]); neither relies on
  emulation.
- **Dependencies.** No new module. `golang.org/x/sys` v0.49.0, which the
  Windows build already links indirectly, becomes a direct requirement
  for `x/sys/windows` ([research 0004 §13][r4-13]). This record is the
  design change that the [0002 D1][d2-1] module table asks for.
- **Changes visible on macOS.** `cuttle stop` and `POST /v1/stop` (D8);
  the log writer closes its file before renaming it (D6), which no reader
  can tell apart; and the starter file marks its interface block as
  macOS-only (D9). Everything else keeps its macOS behavior, which each
  stage shows with the existing T0 and T1 suites.

### D2. Platform seams and their tests

Each Windows difference is split in two. The operating-system call is
small and lives in a `_windows.go` or `_darwin.go` file. What cuttle
decides from its result is portable code in an untagged file that takes
the platform's data as a parameter, so tests on macOS run the Windows
decisions.

- **`internal/sysx`**, a new package, holds the platform calls that
  several packages share: the umask, the no-follow and non-blocking open
  flags, the open-file limit, creating private files and directories,
  checking them (D5), the replace used by atomic writes (D6), the
  directory sync, waiting for a process to exit (D8), and the crash
  output file (D6). Its darwin implementation wraps today's code without
  changing it.
- **Platform description.** `sysx.Platform` names the target: `GOOS`,
  `InterfaceSelection` (true on darwin, false on windows), and
  `HostNoun` (`this Mac` or `this PC`). `sysx.Host()` returns the running
  platform, and `sysx.Darwin` and `sysx.Windows` are fixed values that
  tests pass. Validation, the CLI, the admin UI, path resolution, and
  error classification take a `Platform` wherever they differ.
- **Tables as literals.** Data that differs by platform, such as error
  numbers (D3), the socket path limit (D4), the security descriptors and
  trusted SIDs (D5), and the drain budgets (D8), is written as literals
  in untagged files, so every platform's table compiles and is tested on
  macOS. A darwin test checks each darwin literal against `syscall`; a
  windows test checks each Windows literal against `x/sys/windows` and
  runs only on Windows (D14).
- **The Windows OS layer** converts the system's answer into the portable
  form and decides nothing: the owner and DACL into `sysx.SecurityInfo`,
  a Winsock error into its `syscall.Errno`. These files are compiled and
  vetted by T0 on macOS and run only on Windows.
- **Stubs.** On Windows, `netx.BindControl` returns a control function
  that fails the dial with `netx.ErrBindUnsupported`, so a binding that
  reached the dialer would fail instead of dialing unbound, and
  `iface.System` returns `iface.ErrUnsupported` from `Read` and `Watch`.
  M5 reaches neither, because D9 refuses every configuration that binds.
  The route seam of design 0010's stage D (`netx.Routes`, `RTM_GET` on
  darwin) gets a Windows stub that returns an error; whichever of stage D
  and M5.1 lands second adds it, because T0 cross-builds for Windows from
  M5.1 on. Stage D (TASK-0034) landed second and added it:
  `netx.SystemRoutes` fails every query with `netx.ErrRoutesUnsupported`,
  which, unlike any other failed query, places the address in the bound
  groups, where `BindControl` fails the dial, so a `bind_private` address
  is never dialed unbound on Windows either.
- **File checks before M5.2.** M5.1 moves today's owner and mode checks
  behind `sysx.CheckFile` and `sysx.CheckPath` with the darwin code
  unchanged. Their Windows form in M5.1 is a fail-closed stub that
  refuses every file with `file security checks are not implemented on
  Windows yet`, so a Windows build of M5.1 refuses every configuration
  rather than accepting one unchecked. M5.2 replaces the stub with D5.
- **Open-file limit.** Windows has no `RLIMIT_NOFILE`; a process may hold
  millions of handles. `sysx.OpenFileLimit` reports none there,
  `rlimit_nofile` in `/v1/status` is 0, the text form prints
  `open files  n/a`, and the raise of the soft limit in
  [0003 D12][d3-12] does not apply.
- **Tests compile for Windows.** Tests that need darwin-only APIs, such as
  FIFOs, `IP_BOUND_IF`, the notice sockets, and `Setpgid`, move to
  `_darwin_test.go` files. `internal/testenv` compiles for Windows, and
  its Chrome, curl, and process-group helpers skip the calling test there
  with a reason. `tools/mockenv` is darwin-only (`//go:build darwin`) in
  M5. `GOOS=windows go vet ./...` then type-checks every package and test
  (D14).

### D3. Connection errors

On Windows, `syscall.ECONNREFUSED` and its kin are invented numbers that
no socket returns; sockets return Winsock codes such as `WSAECONNREFUSED`
(10061) ([research 0004 §1][r4-1], [§3][r4-3]). Without a fix, no
reason would read right, a reset during a plain-HTTP exchange would read
`http_protocol_error`, and no refusal would be told from another error.
`internal/netx` therefore classifies errors once, through one table per
platform:

| Class | darwin | Windows | Used for |
| --- | --- | --- | --- |
| `refused` | `ECONNREFUSED` (61) | `WSAECONNREFUSED` (10061) | Reason `connection refused`; ends a dial plan with `refused` ([0008 D8][d8-8]); a closed exchange in `internal/proxy` |
| `reset` | `ECONNRESET` (54) | `WSAECONNRESET` (10054), `WSAECONNABORTED` (10053), `ERROR_NETNAME_DELETED` (64) | Reason `connection reset`; ends a plan with `refused`; a closed exchange |
| `pipe` | `EPIPE` (32) | `WSAESHUTDOWN` (10058) | A closed upstream exchange (`isConnClosed`) |
| `net_unreachable` | `ENETUNREACH` (51) | `WSAENETUNREACH` (10051) | Reason; failover |
| `host_unreachable` | `EHOSTUNREACH` (65) | `WSAEHOSTUNREACH` (10065) | Reason; failover |
| `net_down` | `ENETDOWN` (50) | `WSAENETDOWN` (10050) | Reason `network down`; failover; a stale interface table |
| `host_down` | `EHOSTDOWN` (64) | `WSAEHOSTDOWN` (10064) | Reason `network down`; failover |
| `addr_not_avail` | `EADDRNOTAVAIL` (49) | `WSAEADDRNOTAVAIL` (10049) | Reason; failover; a stale interface table |
| `no_interface` | `ENXIO` (6) | none | Reason; failover; a stale interface table |
| `not_permitted` | `EPERM` (1), `EACCES` (13) | `WSAEACCES` (10013) | Reason `not permitted`; ends a plan |
| `timed_out` | `ETIMEDOUT` (60) | `WSAETIMEDOUT` (10060) | A timeout where `net.Error.Timeout()` is false |

- `netx.ErrorClass(err)` takes the first `syscall.Errno` in the error
  chain (`errors.As`) and looks it up in the running platform's table;
  `errorClass(err, table)` is the pure form that tests call with either
  table. An error without an errno, or with one outside the table, is
  `other`.
- The callers switch from `errors.Is(err, syscall.E…)` to the class:
  `netx.IsFailover`, `isStale`, `errReason`, the `refused` result of the
  dial plan, `internal/proxy`'s forwarding error switch, and
  `isConnClosed`. On darwin the table gives the answer that today's
  comparisons give for every errno, so macOS behavior is unchanged, and
  the existing failover and forwarding tests pass as they are.
- `WSAECONNABORTED` counts as a reset, as Go's own `net` treats it, and
  so does `ERROR_NETNAME_DELETED` (64), which Go's `internal/poll`
  (`fd_windows.go`) and its `net` tests treat like `WSAECONNRESET`.
  `pipe` maps to `WSAESHUTDOWN`, the closest Winsock code; a write to a
  connection that the peer closed usually reports a reset on Windows,
  which `reset` covers (inference).
  `timed_out` is needed because `syscall.Errno.Timeout()` on Windows
  reports only invented numbers; cuttle's timeout checks accept the class
  as well. On darwin `ETIMEDOUT` already reports `Timeout()`.
- `ENXIO` has no Winsock counterpart. It marks a vanished interface index,
  which belongs to interface selection (D16).
- `host_down` is its own class (TASK-0032): `isStale` never counted
  `EHOSTDOWN`, so a `net_down` class that held both would have marked the
  interface table stale after an `EHOSTDOWN` on darwin, against the rule
  that the table gives today's answers.
- `netx.ErrorClassFor(err, platform)` classifies with another platform's
  table, so that the tests of `internal/proxy` check its decisions with
  Winsock codes on macOS. The tables are ordered lists, and the first
  number of a class is the one that `PlatformErrno` returns.
- The failures that `internal/testenv` injects use the platform's number,
  `netx.PlatformErrno(class)`, so refusal tests mean the same on Windows.

**Slow refusals.** After an RST, Windows repeats the SYN before it reports
`WSAECONNREFUSED`, and Go shortens that only for loopback destinations, so
a refused connection to a remote host takes about one to two seconds
([research 0004 §3][r4-3]; the delay is unverified). Decision: keep the
default. The outcome is still `502 connection_refused`, the RFC 8305
stagger starts the next address after 300 ms regardless, and an upstream's
first refusal starts the hold, which answers later requests at once. The
fix that `SIO_TCP_INITIAL_RTO` with no SYN retransmissions offers would
make one lost SYN fail a healthy connect. The guide lists the delay among
the limits (D11), and check W4 times it.

### D4. Paths

`HOME` is not set on Windows, and the `/tmp` fallback is not an absolute
Windows path ([research 0004 §6][r4-6]). On Windows cuttle keeps its four
XDG bases, so overrides and the test sandbox work as on macOS, and
defaults every base to `%LOCALAPPDATA%`:

| Item | With the XDG variable set and absolute | Default |
| --- | --- | --- |
| Configuration | `%XDG_CONFIG_HOME%\cuttle\config.toml`, `.bak` beside it | `%LOCALAPPDATA%\cuttle\config.toml` |
| Admin password hash | `%XDG_DATA_HOME%\cuttle\admin-password` | `%LOCALAPPDATA%\cuttle\admin-password` |
| Statistics | `%XDG_STATE_HOME%\cuttle\stats.db`, `-wal`, `-shm` | `%LOCALAPPDATA%\cuttle\stats.db` |
| Log | `%XDG_STATE_HOME%\cuttle\cuttle.log`, `.1` to `.5` | `%LOCALAPPDATA%\cuttle\cuttle.log` |
| Crash output (D6) | `%XDG_STATE_HOME%\cuttle\crash.log` | `%LOCALAPPDATA%\cuttle\crash.log` |
| Control socket | `%XDG_RUNTIME_DIR%\cuttle\control.sock`, when that directory passes the private-directory rule of D5 and the path fits; otherwise none | `%LOCALAPPDATA%\cuttle\control.sock` |

- `LOCALAPPDATA` must be set and absolute, a drive letter with `\` or a
  UNC path; otherwise every command that resolves paths fails with
  `LOCALAPPDATA is not set` or `LOCALAPPDATA is not an absolute path`, as
  `HOME` does on macOS. Windows does not read `HOME`.
- Why Local and not Roaming AppData: the configuration describes one
  machine's listeners and, later, its interfaces, and statistics and logs
  are local data. Why one directory: one place to back up and to remove.
- The control socket never falls back to `%TEMP%`, which Storage Sense
  may clean while cuttle runs.
- Only an unset, empty, or relative `XDG_RUNTIME_DIR` falls back to
  `%LOCALAPPDATA%\cuttle\control.sock`, with the source
  `LOCALAPPDATA; XDG_RUNTIME_DIR unset` or
  `LOCALAPPDATA; XDG_RUNTIME_DIR not absolute`. A set, absolute one that
  is missing, fails the D5 rule, or gives a path over the limit leaves
  cuttle without a control socket, because the `%LOCALAPPDATA%` socket
  belongs to the logon task's instance: the control line shows
  `%XDG_RUNTIME_DIR%\cuttle\control.sock` with the reason and
  `; no control socket`, `cuttle serve` runs without the socket, and
  `cuttle status`, `reload`, and `stop` exit 1 before they dial
  ([0006 D1][d6-1]).
- The socket path limit is 107 bytes of UTF-8 on Windows
  (`UNIX_PATH_MAX` 108 with the terminating NUL) and stays 103 on darwin.
  A longer default path makes `cuttle serve` run without the control
  socket, as [0006 D1][d6-1] says. Whether AF_UNIX accepts a profile path
  with non-ASCII characters is assumption V4; if it does not, the user
  sets `XDG_RUNTIME_DIR` to a private ASCII directory (D11).
- `cuttle paths` names each source, for example
  `LOCALAPPDATA; XDG_CONFIG_HOME unset`:

  ```text
  config    C:\Users\<user>\AppData\Local\cuttle\config.toml      LOCALAPPDATA; XDG_CONFIG_HOME unset
  password  C:\Users\<user>\AppData\Local\cuttle\admin-password   LOCALAPPDATA; XDG_DATA_HOME unset; missing
  stats     C:\Users\<user>\AppData\Local\cuttle\stats.db         LOCALAPPDATA; XDG_STATE_HOME unset
  log       C:\Users\<user>\AppData\Local\cuttle\cuttle.log       LOCALAPPDATA; XDG_STATE_HOME unset
  control   C:\Users\<user>\AppData\Local\cuttle\control.sock     LOCALAPPDATA; XDG_RUNTIME_DIR unset
  ```

- Seam: `paths.ResolveFor(lookupEnv, platform)` holds the rules. The
  Windows flavor brings its own absolute-path test and joiner, so the
  Windows rules run on macOS with Windows-style values. `paths.Resolve`
  passes `sysx.Host()`.

### D5. Private files and directories

On Windows, `os.FileMode` is `0666` for every file and `0777` for every
directory, and `os.Getuid` returns -1 ([research 0004 §1][r4-1]). Today's
checks would refuse every configuration file, keep admin login disabled,
and never accept the control socket directory. The Windows form of mode
0600, mode 0700, and umask 077 is a protected DACL; this decision defines
how cuttle creates it and the rules that replace the mode checks, so that
[0006 D2][d6-2] keeps its intent: no other unprivileged account can change
the configuration and reroute traffic, read the password hash, or reach
the control socket.

**Trusted principals.** T = the user's SID (the process token's user,
which an elevated process shares), SYSTEM (`S-1-5-18`), Administrators
(`S-1-5-32-544`), CREATOR OWNER (`S-1-3-0`), and OWNER RIGHTS
(`S-1-3-4`). SYSTEM and Administrators can take any file anyway, the
counterpart of root on macOS, and Administrators often own the files that
an elevated shell creates (assumption V2), which a later run as the
standard user must accept. CREATOR OWNER and OWNER RIGHTS stand for the
owner.

**Creating.** The counterpart of umask 077:

- A directory that cuttle creates gets
  `D:P(A;OICI;FA;;;<user SID>)(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)`: a
  protected DACL, so no parent entry is inherited, whose entries new files
  and subdirectories inherit.
- A file that cuttle creates, the temporary file and `.bak` of an atomic
  write, the password file, each log file, the crash file, and
  `stats.db`, gets `D:P(A;;FA;;;<user SID>)(A;;FA;;;SY)(A;;FA;;;BA)`.
  `sysx.OpenPrivate` passes it to `CreateFile` in the security attributes
  with `CREATE_NEW` for `O_EXCL` and `OPEN_ALWAYS` for `O_CREAT`; Windows
  ignores the descriptor for a file that already exists, so an existing
  file keeps its own. Files that cuttle opens this way share read, write,
  and delete access, so cuttle's own renames are never blocked by its own
  handle (D6).
- Existing directories keep their DACLs, as existing directories keep
  their modes on macOS. Existing statistics files get the file DACL at
  open, as macOS's `chmod` strips their group and other bits today.
  SQLite creates `-wal` and `-shm` itself, so they inherit from the
  statistics directory; when that directory fails the private-directory
  rule below, `cuttle serve` logs one warning that new statistics files
  there are readable by other accounts.
- An existing file that cuttle opens to write, a statistics file, a log
  file, or `crash.log`, is refused when its owner is outside T (the
  `TrustedOwner` rule below), before cuttle sets its DACL. An owner may
  always change a file's DACL, so a file that another account planted
  would stay under that account's control whatever DACL cuttle set.
  Statistics then become `unavailable` with the reason
  ([0005 D4][d5-4]); a log file that cannot be opened stops
  `cuttle serve` at start, as it does today; and a refused `crash.log`
  leaves cuttle without crash output and logs one warning.

**Checking.** Four rules replace the mode checks. Each reads the owner
and DACL with `GetSecurityInfo` on the opened handle, or
`GetNamedSecurityInfo` on the path where no handle is open, and decides in
portable code:

| Rule | Replaces | Used for | Refused when |
| --- | --- | --- | --- |
| `NoForeignWrite` | Writable by group or others, or owned by another user | Configuration file ([0006 D2][d6-2], [0004 D6][d4-6]); the `.bak` offered for restore ([0009 D12][d9-12]) | The owner is not in T; or an allow entry grants a write-class right to a SID outside T; or the file has no DACL |
| `OwnerOnly` | Mode 0600 and owner | Password file ([0005 D6][d5-6]) | As `NoForeignWrite`, or an allow entry grants a read-class right to a SID outside T |
| `PrivateDir` | A directory, not a link, owned by the user, mode 0700 | Control socket directory ([0006 D2][d6-2]); `XDG_RUNTIME_DIR` (D4) | Not a directory, or a reparse point (symbolic link or junction), or `OwnerOnly` fails with inheritable entries counted |
| `TrustedOwner` | — (new on Windows) | Existing statistics, log, and crash files, before cuttle opens them to write | The owner is not in T |

- **Write-class rights:** `FILE_WRITE_DATA`, `FILE_APPEND_DATA`,
  `FILE_WRITE_EA`, `FILE_WRITE_ATTRIBUTES`, `FILE_DELETE_CHILD`, `DELETE`,
  `WRITE_DAC`, `WRITE_OWNER`, `GENERIC_WRITE`, and `GENERIC_ALL`, mask
  `0x500D0156`. On a directory the same bits mean adding files and
  subdirectories and deleting children.
- **Read-class rights:** `FILE_READ_DATA` (listing, on a directory),
  `FILE_READ_EA`, `GENERIC_READ`, and `GENERIC_ALL`, mask `0x90000009`.
  `FILE_READ_ATTRIBUTES`, `READ_CONTROL`, and `SYNCHRONIZE` reveal no
  content and are not counted.
- **Entries.** `ACCESS_ALLOWED_ACE` (type 0) is checked;
  `ACCESS_DENIED_ACE` (type 1) is skipped, because it only removes access;
  any other entry type makes the check fail as unsupported, so an entry
  cuttle cannot read never passes. On a file, inherit-only entries are
  skipped, because they apply to no file. On a directory under
  `PrivateDir` they count: they become the DACL of the socket file that
  cuttle creates there.
- **No DACL** means full access for everyone and is refused. An empty DACL
  grants access to nobody but the owner and passes.
- **Messages** keep each check's current text on macOS. On Windows they
  name the path, the account and SID that holds the access (the name from
  `LookupAccountSid` when it resolves), and a fix in `icacls` form:
  `icacls "<path>" /inheritance:r /grant:r "<user account>:F"` when the
  entry is inherited, and `icacls "<path>" /remove:g "<account>"` when it
  is explicit. They never say `chmod`. `cuttle check` reports a refused
  configuration file as an error, as [0006 D3][d6-3] does. For a
  directory the grant is `"<user account>:(OI)(CI)F"`, so that the socket
  file still inherits an owner-only entry after the fix; a SID without a
  name appears as `*<SID>` (TASK-0033).
- **Links.** `CheckPath` follows symbolic links and junctions as
  `os.Stat` does, except under `PrivateDir`, which opens the entry itself
  with `FILE_FLAG_OPEN_REPARSE_POINT` and refuses a reparse point; on
  darwin `PrivateDir` keeps following links and leaves links to its
  callers ([OI-0006](../OPEN_ISSUES.md) AI-R4, TASK-0033).
- **New or existing.** `OpenPrivate` with `O_CREATE` and no `O_EXCL`
  tries `CREATE_NEW` first and opens the existing file only when that
  fails with `ERROR_FILE_EXISTS`, because `OPEN_ALWAYS` reports an
  existing file only through `GetLastError`; the owner check then applies
  to the file it opened rather than created (TASK-0033). The sequence is
  untagged code with the `CreateFile` calls injected, so that its owner
  check runs on macOS too (TASK-0035, [OI-0006](../OPEN_ISSUES.md) AK-R2).
- **The password cache key** compares the previous file with
  `os.SameFile`, its size, and its modification time, which replaces
  `Dev` and `Ino` on both platforms.
- **`O_NOFOLLOW` and `O_NONBLOCK`** for the `.bak` ([0009 D12][d9-12]):
  on Windows, `sysx.NoFollow` is `FILE_FLAG_OPEN_REPARSE_POINT`, which
  `os.OpenFile` accepts in its flag's high bits since Go 1.26, so a link
  is opened as itself and refused by the existing not-a-regular-file
  check, with the symbolic-link wording when the mode says so;
  `sysx.NonBlock` is 0, because a Windows path names no FIFO.
- **Umask.** `sysx.Umask077` is `syscall.Umask(0o077)` on darwin and does
  nothing on Windows, where the creation rules above replace it.
- Seam: `sysx.CheckFile(f, rule)` and `sysx.CheckPath(path, rule)` call
  the OS layer, which returns `SecurityInfo{Owner, DACL, NullDACL, Dir,
  Reparse}` with each entry as `ACE{Type, Flags, Mask, SID}`, and the pure
  `checkSecurity(info, userSID, rule)` decides. The descriptor strings come
  from the pure `privateSDDL(userSID, dir)`.

GitHub's Windows runners run as administrators with UAC off, so a pass
there does not prove the standard-user case; the outside tester checks it
(W7, W8).

### D6. Atomic write, directory sync, and log rotation

[0004 D7][d4-7] holds on Windows with three changes
([research 0004 §6][r4-6]):

- **Replace.** `sysx.Replace(from, to)` is `os.Rename` on darwin. On
  Windows it is `MoveFileEx` with `MOVEFILE_REPLACE_EXISTING` and
  `MOVEFILE_WRITE_THROUGH`, retried while it fails with
  `ERROR_ACCESS_DENIED` (5) or `ERROR_SHARING_VIOLATION` (32), for up to
  2 s with waits from 10 ms doubling to 200 ms. Antivirus scanners and
  indexers open new files briefly without delete sharing; Go's own tools
  retry the same errors for the same reason. A program that keeps the
  configuration open without delete sharing makes the save fail after
  2 s with the target unchanged and the temporary file removed (step 6),
  and the admin UI and `cuttle admin passwd` report the sharing violation.
  The new file keeps the temporary file's owner-only DACL.
- **Directory sync.** `sysx.SyncDir` opens and syncs the directory on
  darwin, as today. On Windows it does nothing: `FlushFileBuffers` needs
  write access, which a directory handle opened for reading lacks, so
  every save would report `ErrNotSynced`; `MOVEFILE_WRITE_THROUGH` waits
  for the rename to reach the disk instead.
- **Log rotation.** The writer closes the current file, renames it to
  `.1`, and opens a new one. When the rename fails, it reopens the same
  path for appending and continues; [0006 D7][d6-7]'s failure rules, the
  retry after a further 10 MiB, and the `log.rotation_failures` count are
  unchanged. Closing first means that cuttle's own handle never blocks the
  rename, on either platform. A viewer that holds a log file open without
  delete sharing still blocks the shift of that file, which counts as a
  failure. Rotation does not use `sysx.Replace`'s retry, because it holds
  the log's lock.
- **Crash output.** Nothing on Windows captures stderr as launchd does
  ([0006 D7][d6-7]). On Windows, `cuttle serve` opens
  `<state>\cuttle\crash.log` for appending with the file DACL and passes
  it to `runtime/debug.SetCrashOutput` before it loads the configuration,
  so a panic or fatal error leaves its trace there. Configuration errors
  at start already go to the log ([0006 D5][d6-5] step 4). A file that
  cannot be opened or set, such as one that D5's `TrustedOwner` rule
  refuses, logs one warning, `crash output unavailable; running without
  it`, with the path and the error, and cuttle serves without crash
  output (TASK-0035). On macOS nothing changes and no file is created.

### D7. Control socket

The [0006 D4][d6-4] HTTP API stays, on an AF_UNIX stream socket, which
Go supports on Windows 10 1803 and later ([research 0004 §7][r4-7]).

- The socket's directory is created with the directory DACL of D5 and
  checked with `PrivateDir`, by the server before it listens and by
  `cuttle status`, `reload`, and `stop` before they dial. A failing
  directory leaves `cuttle serve` running without the control socket and
  makes the commands exit 1, as on macOS. A set `XDG_RUNTIME_DIR` that
  fails `PrivateDir` when the paths are resolved has the same effect
  (D4): neither the server nor the commands use the `%LOCALAPPDATA%`
  socket in its place.
- On Windows, cuttle does not `chmod` the socket after `bind`; the socket
  file takes its DACL from the directory's inheritable owner-only entries
  (assumption V3, check W8). "The connecting process should have write
  permission on the socket", so another account gets no connection.
- **Stale sockets.** A logoff or Task Scheduler's End terminates cuttle
  without a shutdown (D8), so stale sockets are common on Windows. Some
  Windows 10 builds do not mark socket files as reparse points, and Go
  then reports them as regular files. On Windows, an entry at the socket
  path that refuses a connection is removed as stale and logged at
  `info`, unless it is a directory or a reparse point of another kind,
  such as a symbolic link or a junction; only trusted principals can
  create files in the private directory. On macOS the entry must still be
  a socket.
- If W8 shows that the socket file does not take the directory's DACL, or
  that another account can connect, the control socket moves to a named
  pipe with an explicit DACL, `PIPE_REJECT_REMOTE_CLIENTS`, and
  `FILE_FLAG_FIRST_PIPE_INSTANCE`, on `x/sys/windows`; that is a new
  record.
- A second `cuttle serve` is detected by the socket probe, as on macOS.

### D8. Stop request, signals, and shutdown

Windows delivers no `SIGHUP`, delivers `SIGTERM` only for console close,
logoff, and shutdown, and has no way for one process to ask another to
stop gracefully ([research 0004 §8][r4-8]). A logon task without a console
can therefore only be killed. A stop request on the control socket gives
every platform the drain of [0006 D6][d6-6].

- **`POST /v1/stop`** answers `202` with `{"pid": <pid>, "stopping":
  true}`, writes the response, and then starts the shutdown of 0006 D6
  with the full budget, as `SIGINT` does. Duplicate requests change
  nothing. The log line is `msg=stopping cause=stop_request`; signals keep
  `signal=<name>`. Another method on the path gets `405`. The server
  writes the whole answer with its `Content-Length` and flushes it before
  the shutdown starts, which closes the control socket, so the client
  always reads it (TASK-0035). The control socket is the only channel: the
  proxy and admin listeners have no stop request.
- **`cuttle stop [--timeout DURATION]`** checks the socket directory,
  reads the instance's PID with `GET /v1/status`, and opens a watch on
  that process before it sends the request: `OpenProcess` with
  `SYNCHRONIZE` on Windows, and a kqueue `EVFILT_PROC` event with
  `NOTE_EXIT` on darwin. A PID that Windows reuses after the exit can
  then never be mistaken for the instance. It sends the request, requires
  the `202`'s PID to equal the one it watches, waits for the exit, and
  prints `stopped (pid N)` with exit status 0. The default timeout is
  15 s, the formula's `stop_timeout`; when it passes, the command prints
  that the instance is still running and exits 1. Without a reachable
  socket it exits 1 and names the socket path, as `cuttle status` does.
  The timeout bounds the whole command, the two requests included; a
  timeout that is not positive is a usage error (exit status 2). A watch
  that cannot open exits 1 before the request is sent, and a `202` with
  another PID exits 1 without waiting (TASK-0035). Windows keeps the
  object of an exited process, and with it the PID, while any handle to
  it is open, so `OpenProcess` also opens a process that has exited. The
  watch therefore refuses a handle that a wait of 0 ms finds signaled,
  as kqueue refuses an exited process with `ESRCH`, so on both platforms
  an instance that exits between the status request and the watch makes
  the command exit 1 before the request is sent, unless a running
  process has already taken its PID; the request is then sent, and the
  failed dial or the `202` PID check exits 1 (TASK-0049).
- On macOS under `brew services`, launchd restarts the service after
  `cuttle stop`, because the service keeps it alive; the README says to
  use `brew services stop` there.
- **Reload.** `cuttle reload` and the admin UI's save reload on Windows;
  `SIGHUP` stays registered and is never delivered.
- **Signals on Windows.** Ctrl+C and Ctrl+Break arrive as `SIGINT` and get
  the full budget. Closing the console window arrives as `SIGTERM`, and
  Windows ends the process 5 s later, so `SIGTERM` on Windows gets a
  shorter budget: 2.5 s for in-flight exchanges, 0.5 s for handlers, and
  1 s for the statistics flush, 4 s in all. A second signal still exits at
  once; once the shutdown has started, by a signal or a stop request, any
  `SIGTERM` or `SIGINT` exits at once with status 1 (TASK-0035).

  | Cause | Exchanges | Handlers | Statistics | Total |
  | --- | --- | --- | --- | --- |
  | darwin `SIGTERM`, `SIGINT`; any stop request; Windows `SIGINT` | 5 s | 1 s | 1 s | 7 s |
  | Windows `SIGTERM` (console close) | 2.5 s | 0.5 s | 1 s | 4 s |

  `drainBudget(goos, cause)` in `cmd/cuttle` is the pure selection; the
  proxy's handler wait takes the budget's second part
  (`Proxy.ShutdownWithin`, TASK-0035).
- **Without a drain.** At logoff and shutdown, Windows terminates
  interactive processes without an event, and Task Scheduler's End calls
  `TerminateProcess`. cuttle then loses at most the last 10 s of
  statistics ([0005 D4][d5-4]); decision lines are already written, and
  the next start replaces the stale socket (D7). The guide says to stop
  with `cuttle stop`.

### D9. Interface selection unavailable, and platform wording

- **Validation.** Where `Platform.InterfaceSelection` is false, each of
  these is an error at its key path and line, with one message, `is not
  available on Windows: interface selection works only on macOS`:
  every `[[interface]]` table (`interface[N]`), `proxy.interfaces`,
  `rule[N].interfaces`, `upstream[N].interfaces`, and
  `rule[N].bind_private` once design 0010's stage D has built it; whichever
  of stage D and M5.4 lands second adds that key to this refusal. Stage D
  (TASK-0034) landed first, and M5.4 (TASK-0036) added it. Design 0012
  stage A (TASK-0045) added `upstream[N].bind_private`,
  `upstream[N].failover_private`, and `rule[N].failover_private`, each
  refused the same way whatever its value
  ([0012 D14](0012-private-route-failover-and-rechecks.md#d14-windows)). The other
  checks of those keys, such as the MAC format, do not run there, so each
  key gets this one error, and a refused list counts as absent for the
  checks and warnings that depend on it. `bind_private` and
  `failover_private` are refused whatever their value, `false` and a
  wrong type included, and an
  `interface` value that is an empty array or not an array gets the error
  at `interface`. `proxy.interface_attempt_timeout`,
  `proxy.interface_demotion`, and `proxy.interface_recheck_max`
  ([0012 D14](0012-private-route-failover-and-rechecks.md#d14-windows))
  stay valid and have no effect, since no monitor runs, so nothing is
  demoted or rechecked. `cuttle
  check`, `cuttle explain`, `cuttle serve`, reload, and the admin UI's
  review, Advanced editor, and previous version all use this
  validation.
- **`cuttle interfaces`** on Windows parses its flags, prints `cuttle:
  interface selection is not available on Windows; cuttle interfaces
  works only on macOS` to stderr, prints nothing to stdout, reads no
  interface table, and exits 1; a bad flag, an extra argument, and
  `--json` with `--watch` still exit 2.
- **Status and explain.** `interfaces` in `/v1/status` is empty, and the
  text form shows no interface section, as without definitions.
  `cuttle explain` prints `interfaces  system routing`.
- **Serving.** On Windows, `cuttle serve` passes no interface source
  (`Deps.Interfaces` nil), so no monitor runs, and `self` refreshes every
  10 s ([0003 D11][d3-11]).
- **Admin UI.** On Windows the navigation has no Interfaces entry;
  `/interfaces`, `/interfaces/new`, and `/interfaces/{name}` show the
  existing empty-state panel with "Interface selection is not available
  on Windows" and "Direct routes and upstreams follow Windows routing."
  and read neither the file nor the interface table; no page links to
  them, so the overview has no interface states panel and no interface
  count; the rule, upstream, and proxy forms render no interface field
  and no `bind_private` or `failover_private` checkbox, and the lists no
  badge of them, so no form save writes one: the rule
  and upstream forms keep their interface choice in a hidden input, and
  the Proxy page drops its Interfaces section and carries the three
  timings, `interface_recheck_max` included, in hidden inputs, so a save
  keeps them; and the domains page
  has no interface filter. The panel uses an existing
  component of the [0009][d9] visual system; the orchestrator decided that
  these text and visibility changes need no prototype round.
- **Wording.** `Platform.HostNoun` replaces "this Mac" in the starter
  file, the admin templates, and messages: `this Mac` on darwin, `this
  PC` on Windows. The starter's interface comment block is marked
  `(macOS only)`. "BSD name" and `lo0` appear only on interface pages and
  in `device` messages, which Windows never shows.
- **Platform texts** (TASK-0038, [OI-0006](../OPEN_ISSUES.md) AN-R1).
  The admin UI and the CLI take these from the `Platform` they are given;
  on macOS each stays as it was:

  | Text | macOS | Windows |
  | --- | --- | --- |
  | Restart line of the restart banner and a save's toast | Restart with `brew services restart cuttle` to use the new values. | Restart cuttle (`cuttle stop`, then start it again) to use the new values. |
  | Review shortcut of the settings forms and Advanced | Command-Enter reviews. | Ctrl+Enter reviews. |
  | Password file rule on the disabled sign-in page | must have mode 0600 | must have an owner-only access list |
  | Live page | an Interface column | no Interface column |
  | Connect hint | all addresses and interfaces together | all addresses together |
  | `cuttle` usage, `status` and `interfaces` | upstreams, interfaces, counters, and tunnels; list the system interfaces … | upstreams, counters, and tunnels; macOS only: list the system interfaces … |
  | `cuttle interfaces` usage | `Usage of cuttle interfaces:`; lo0 and utun included | `Usage of cuttle interfaces (macOS only):`; loopback and tunnels included |

  The script takes Command-Enter and Control-Enter on both platforms. The
  restart line fits both ways of running cuttle in D11, a console and
  the logon task.
- Design 0010's `resolved_cidrs` and `allow_remote_private` are portable
  and work on Windows when their stages land; `bind_private` gets the
  error above.

### D10. Name resolution and the OS points of design 0010

cuttle keeps `net.DefaultResolver` on Windows, never with `PreferGo`.
Go then calls `GetAddrInfoW` through the DNS Client service, which
applies the Name Resolution Policy Table (NRPT) and the adapters'
servers; Go's own resolver would skip the NRPT and every adapter without a
gateway ([research 0004 §5][r4-5]). Each of design 0010's
[OS-specific points][d10-os]:

| ID | Point | Windows | In M5 |
| --- | --- | --- | --- |
| OS-1 | System resolver and cache | `GetAddrInfoW` through the DNS Client service, which caches by TTL. A name goes first to the first server of the adapter with the lowest metric, and after 1 s to the first server of every adapter; smart multi-homed resolution may query all networks in parallel; the NRPT routes listed namespaces to their servers | Yes: decision lookups and direct dials resolve this way |
| OS-2 | Lookup at the deadline | Go returns at the context deadline and lets `GetAddrInfoW` finish in its goroutine, with at most 500 calls at once, as darwin abandons `getaddrinfo` | Yes, unchanged |
| OS-3 | `*net.DNSError` flags | Read in Go 1.27.4's `net/lookup_windows.go`: `IsNotFound` for `WSAHOST_NOT_FOUND` (11001), `DNS_ERROR_RCODE_NAME_ERROR` (9003), and `DNS_INFO_NO_RECORDS` (9501); `IsTimeout` only at the context deadline. `WSATRY_AGAIN` (11002) after the DNS Client's own retries, and most likely `WSANO_DATA` (11004) for a name without address records, set neither flag (assumption V15) | Yes; such a failure is a lookup error, not "not found" |
| OS-4 | Address order | The system's prefix policy table (`netsh interface ipv6 show prefixpolicies`), an RFC 3484 sort | Yes; design 0010 D4 matches any address, so only dial order and the logged address change |
| OS-5 | Binding and route scope | Not available: lists and `bind_private` are refused (D9). Later: `IP_UNICAST_IF` and `IPV6_UNICAST_IF`, whose strictness is unknown (W1), with Windows' built-in VPN disabling LAN default routes and filtering-platform kill switches blocking bound sockets (D16) | No |
| OS-6 | Failover errors | The Winsock table of D3; a vanished index most likely fails `setsockopt` with `WSAEINVAL` or `WSAEADDRNOTAVAIL` (W2) | The table, yes; failover, no |
| OS-7 | Local-network permission | None for desktop applications. The firewall filters inbound connections only by default, and Chrome's Local Network Access does not apply to proxied requests | Yes: nothing gates private dials |
| OS-8 | Own addresses | `net.InterfaceAddrs` reads `GetAdaptersAddresses` and returns every unicast and anycast address of every adapter, down adapters and virtual ones (Hyper-V, WSL, VPN) included, so they are all `self`. No change notices in M5, so the cache refreshes every 10 s, and design 0010 D7's fresh read per remote direct dial does not depend on notices | Yes |
| OS-9 | The route an unbound dial would follow | `GetBestRoute2` from `iphlpapi.dll` with no interface and no source address, not wrapped by `x/sys/windows` v0.49.0 and callable as a lazy procedure: the returned `MIB_IPFORWARD_ROW2` gives the prefix length, 0 for a default route, its `NextHop`, and its `InterfaceIndex`; as on macOS (design 0010 D6, OS-9, OI-0006 AF-R1), every other row with a next hop is compared with the default row's `NextHop` and `InterfaceIndex`, equal being default-routed, and every other row is specific. Until D16 builds this, the route source fails every query with `netx.ErrRoutesUnsupported`, which binds (D2). Neighbor entries live in their own table (`GetIpNetTable2`), so the forwarding table holds no clones of the macOS kind, and an on-link destination returns its subnet's route; the table does hold host routes for the machine's own addresses, which are `self` and never reach the query (inference from the documented tables, for the probe of D16 to confirm) | No |
| OS-10 | Interface state and notices | `GetAdaptersAddresses`, `GetIfEntry2Ex`, `GetIpForwardTable2`, and the three `Notify…Change` callbacks registered once (D16) | No |
| OS-11 | Per-domain resolvers | The NRPT: an administrator runs `Add-DnsClientNrptRule -Namespace ".internal.example" -NameServers "192.0.2.53"`, which the system resolver, and so cuttle, honors | Yes, documented in the guide |

Consequences that the guide states:

- **Privacy.** On macOS every lookup goes to the primary network's
  resolver. On Windows a name that the preferred adapter's first server
  does not answer within a second reaches every connected network's
  resolver, a VPN's or a tethered phone's included. Group Policy's
  `DisableSmartNameResolution` (administrators) turns off the parallel
  queries; the 1 s fallback stays.
- **Design 0010 D5.** A decision lookup on Windows may be answered by any
  adapter's server, or through the NRPT by the restricted network's own
  servers. Name rules before address rules still keep listed names from
  being resolved.
- **Check W15** records which servers see a query, for the guide's text;
  it is optional for M5.

### D11. Running cuttle on Windows

The stage that writes `docs/WINDOWS.md`, the Windows guide, uses these
commands. They are Windows PowerShell 5.1 or
PowerShell 7, as the user who runs cuttle, without elevation unless a
step says administrator. The guide and the README never recommend
disabling a security feature; they state the effect and leave the choice
to the user.

**Install.** The binary goes to `%LOCALAPPDATA%\Programs\cuttle`, the
per-user programs folder, which keeps a stable path for the logon task and
a firewall rule:

```powershell
$v    = "X.Y.Z"
$arch = if ((Get-CimInstance Win32_Processor).Architecture -eq 12) { "arm64" } else { "amd64" }
$zip  = "cuttle-$v-windows-$arch.zip"
$base = "https://github.com/neutrospec/cuttle/releases/download/v$v"
Set-Location "$env:USERPROFILE\Downloads"
curl.exe -fLO "$base/$zip"
curl.exe -fLO "$base/SHA256SUMS"
(Get-FileHash -Algorithm SHA256 $zip).Hash.ToLower()   # must equal the line below
Select-String -Path SHA256SUMS -SimpleMatch $zip
Unblock-File $zip
$dir = "$env:LOCALAPPDATA\Programs\cuttle"
Expand-Archive -Path $zip -DestinationPath $dir -Force
Get-ChildItem $dir | Unblock-File
$key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey("Environment", $true)
$p = [string]$key.GetValue("Path", "", "DoNotExpandEnvironmentNames")
if (($p -split ";") -notcontains $dir) {
    $key.SetValue("Path", (@(@($p -split ";") | Where-Object { $_ }) + $dir) -join ";", "ExpandString")
}
$key.Close()
$env:Path += ";$dir"   # this window; others after the next sign-in
```

`gh attestation verify $zip --repo neutrospec/cuttle --signer-workflow
neutrospec/cuttle/.github/workflows/windows-release.yml
--deny-self-hosted-runners` checks the build provenance for users with
the GitHub CLI (D13). The user `Path` is
edited through the registry, reading it unexpanded and writing it back as
`REG_EXPAND_SZ`, because `[Environment]::SetEnvironmentVariable` would
rewrite it as `REG_SZ` and freeze every `%VARIABLE%` entry in it. The
registry write notifies no running program, so the new `Path` reaches
other windows after the next sign-in; the last line adds it to the
current one.

**In a console.**

```powershell
cuttle init                                    # writes %LOCALAPPDATA%\cuttle\config.toml
notepad "$env:LOCALAPPDATA\cuttle\config.toml"
cuttle check
cuttle admin passwd                            # then sign in at http://127.0.0.1:3129/
cuttle serve                                   # Ctrl+C stops it with the full drain
```

From another window: `cuttle status`, `cuttle reload`, and `cuttle stop`.
Closing the window also stops cuttle, with the shorter drain of D8.

**At logon, with a per-user task.** Microsoft's task protocol
documentation implies that a standard user may register a task for their
own account without an administrator; research 0004 §9 labels this an
inference, and assumption V7 and checklist A22 check it. The settings fix Task Scheduler's defaults: no
72-hour limit, no stop or skipped start on battery, normal instead of
below-normal priority (the default priority 7 runs the process in
`BELOW_NORMAL_PRIORITY_CLASS`), one instance, and restarts after a
failure:

```powershell
$exe  = "$env:LOCALAPPDATA\Programs\cuttle\cuttle.exe"
$user = [System.Security.Principal.WindowsIdentity]::GetCurrent().Name
$action    = New-ScheduledTaskAction -Execute $exe -Argument "serve"
$trigger   = New-ScheduledTaskTrigger -AtLogOn -User $user
$principal = New-ScheduledTaskPrincipal -UserId $user -LogonType Interactive -RunLevel Limited
$settings  = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) `
    -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -Priority 4 `
    -MultipleInstances IgnoreNew -RestartCount 3 -RestartInterval (New-TimeSpan -Minutes 1)
Register-ScheduledTask -TaskName "cuttle" -Description "cuttle proxy" `
    -Action $action -Trigger $trigger -Principal $principal -Settings $settings
Start-ScheduledTask -TaskName "cuttle"
```

- `ExecutionTimeLimit` zero is `PT0S`, which lets the task run
  indefinitely. `Get-ScheduledTask -TaskName cuttle` shows the settings.
- The interactive task most likely opens a console window at logon
  (research 0004 §9 rates this medium; checklist A22 checks it);
  minimizing it is fine, and closing it stops cuttle. Stop with `cuttle stop`, not with
  Task Scheduler's End or `Stop-ScheduledTask`, which terminate without a
  drain. Start again with `Start-ScheduledTask -TaskName cuttle`.
- Without a window: `-LogonType S4U` in place of `Interactive` runs the
  task without a desktop. Whether a standard user may register it, and
  whether `LOCALAPPDATA` and the control socket work for it, is
  assumption V8; the guide offers it only after check W11 passes.
- Whether a non-zero exit, such as an invalid configuration, counts as a
  failure that Task Scheduler restarts is assumption V7; until W11
  settles it, the guide says to run `cuttle check` after every edit and
  to read `cuttle.log` when cuttle is not running.
- Remove with `Unregister-ScheduledTask -TaskName cuttle -Confirm:$false`.

**Upgrade.** `cuttle stop`, then the install commands with the new
version (`Expand-Archive -Force` replaces `cuttle.exe`, which fails while
it runs), then `cuttle check` and `Start-ScheduledTask -TaskName cuttle`.
The changelog's "Upgrading" notes apply as on macOS.

**Remove.**

```powershell
cuttle stop
Unregister-ScheduledTask -TaskName "cuttle" -Confirm:$false
$dir = "$env:LOCALAPPDATA\Programs\cuttle"
Remove-Item -Recurse -Force $dir, "$env:LOCALAPPDATA\cuttle"
$key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey("Environment", $true)
$p = [string]$key.GetValue("Path", "", "DoNotExpandEnvironmentNames")
$key.SetValue("Path", (@(@($p -split ";") | Where-Object { $_ -and $_ -ne $dir }) -join ";"), "ExpandString")
$key.Close()
```

With `XDG_*` user variables set for cuttle, the guide's second Remove
block deletes their `cuttle` directories, skipping a value that is not an
absolute path, the variables, and `C:\cuttle-run`; an administrator
removes the firewall rule of a gateway.

**Logs.** `%LOCALAPPDATA%\cuttle\cuttle.log`, with the decision log, and
`crash.log` after a crash (D6). There is no launchd file.

**Gateway role.** A non-loopback listener ([0003 D9][d3-9]) needs an
inbound allow rule that an administrator creates. When a standard user
starts such a listener, Windows may show a prompt, and whatever is chosen
it creates block rules, which win over allow rules, so the administrator
also removes them ([research 0004 §11][r4-11]). In an administrator
PowerShell, with the gateway's listener and `proxy.remote.sources` as
examples:

```powershell
$exe = "C:\Users\<user>\AppData\Local\Programs\cuttle\cuttle.exe"
Get-NetFirewallApplicationFilter -Program $exe | Get-NetFirewallRule |
    Where-Object { $_.Action -eq "Block" } | Remove-NetFirewallRule
New-NetFirewallRule -DisplayName "cuttle gateway listener" -Direction Inbound -Action Allow `
    -Program $exe -Protocol TCP -LocalAddress 198.51.100.6 -LocalPort 3128 `
    -RemoteAddress 198.51.100.2 -Profile Any
```

The local and remote addresses confine the rule to the private link,
whatever network profile Windows gives its adapter; `-RemoteAddress`
takes the same sources as `proxy.remote.sources`, comma-separated.

**Forwards and the RD Gateway** ([0013 D16][d13-16], M6.4). A forward
or RD Gateway listener on a non-loopback address needs the same kind of
rule for its port, with the display name `"cuttle forward listener"` or
`"cuttle RD Gateway listener"`; a loopback listener needs none, and a
handoff to the RD Gateway arrives on the proxy port. On a PC that runs
`mstsc`, the guide adds the hosts entry for the gateway name, as an
administrator, and the trust step of [0013 D7][d13-7], as the user who
runs `mstsc`, without elevation:

```powershell
certutil -user -addstore Root cuttle-rd-gateway.crt
```

The [RD Gateway guide](../RD_GATEWAY.md) carries the rest.

**Clients.**

- Chrome and Edge use the system proxy (Settings, Network & internet,
  Proxy, Manual proxy setup), or `--proxy-server=http://127.0.0.1:3128`.
  A system proxy on `127.0.0.1` cuts packaged (Microsoft Store) apps off
  the network, by Windows' design, so the guide prefers per-application
  settings ([research 0004 §12][r4-12]).
- `curl.exe -x http://127.0.0.1:3128 …` or `$env:HTTPS_PROXY`. Schannel
  fetches certificate revocation data through WinHTTP's own proxy
  setting, not cuttle's. On a machine that reaches the internet only
  through cuttle, curl can run with `--ssl-revoke-best-effort`, or an
  administrator can set `netsh winhttp set proxy 127.0.0.1:3128`. That
  setting is machine-wide: Windows Update and the other services that run
  as SYSTEM, and the WinHTTP clients of every account, then depend on a
  per-user cuttle process and fail while the user is signed out or cuttle
  is stopped; whenever that process is not running, the user signed out
  included, any other local account can listen on `127.0.0.1:3128` and
  receive that traffic, seeing the host names of HTTPS connections and
  reading and answering plain-HTTP requests (TASK-0037 review); and
  packaged apps whose WinHTTP traffic goes to a proxy on loopback lose it,
  by Windows' design ([research 0004 §12][r4-12]). The guide states these
  effects and leaves the choice to the user.

**Limits** that the guide lists: no interface selection; refused remote
connections answer after about 1–2 s (D3); logoff, shutdown, and End stop
cuttle without a drain (D8); names may reach every network's resolver
(D10); Smart App Control (D12); a socket path over 107 bytes (D4).

### D12. Unsigned binaries

The guide's section on running an unsigned binary, and the release notes
(D13), say:

- **Mark of the Web.** A browser marks a downloaded file with a
  `Zone.Identifier` stream. `Unblock-File` removes it; the install
  commands run it on the zip before extracting, so the extracted files
  carry no mark either, and once more on the extracted files.
- **SmartScreen.** A marked, unsigned file opened from Explorer shows
  "Windows protected your PC"; "More info" and "Run anyway" start it.
  Each new version starts again without reputation. Unblocked files do
  not show it. Files started from a console most likely do not either,
  by a secondary source (research 0004 §10), and nothing documents Task
  Scheduler's case; the guide relies only on unblocking.
- **Smart App Control.** Where Smart App Control is on, Windows blocks
  every unsigned executable without positive reputation, wherever it came
  from, and offers no exception for one file. cuttle does not run on such
  a machine. Its state is in Windows Security, App & browser control,
  Smart App Control. Turning it off affects the whole machine; the guide
  states that and does not recommend it.
- **Antivirus.** Go binaries draw false positives. Verify the download
  with `SHA256SUMS` and the attestation first; a detection can be reported
  to the vendor, for Microsoft Defender through Microsoft's file
  submission page.

### D13. Release assets

#### Where the build runs

| | A: workflow in `neutrospec/cuttle` on the tag | B: the orchestrator builds locally and uploads with `gh release` |
| --- | --- | --- |
| Provenance | `actions/attest`, the action that the bottles use ([0006 D8][d6-8]), in its default build-provenance mode (`actions/attest-build-provenance` is a wrapper of it since v4), signs each zip's digest through Sigstore for the workflow and for the ref and commit that started the run: the tag and its commit for the tag's push; `main` and main's commit, not the tag's, for a dispatch that builds the tag again after a workflow fix. Users run `gh attestation verify` with `--signer-workflow` | None that a user can verify, unless the user signs with a credential of their own |
| Reproducibility | Pinned Go on a clean runner and a deterministic zip tool; the asset check rebuilds locally and records whether the binaries match (V13), as an observation | Depends on the local toolchain and checkout; the tool refuses a dirty tree, but nothing records the environment |
| Credentials | On GitHub, only the workflow's `GITHUB_TOKEN`, limited to this repository and declared per job. Locally, the user's `gh` token, which the asset check uses to read the draft and the publish step to publish it | The user's `gh` token for reading, uploading, and publishing at every release |
| Push rule | One push of the workflow to `main` (approved); the tag push that each release already makes starts it; it creates no ref. Publishing the draft is one new approved step | A new kind of outward action, uploading assets with the user's credentials, at every release |

**Decision: A.** It gives users verifiable provenance, builds nothing on
the local machine, and keeps the rule that agents push only `main` and
tags to `origin`. The workflow creates a draft, so the asset check and
the user's approval come before the release page lists the assets; the
outside tester's Part A (D15) runs on the published zips. A draft is
not secret, though: anyone
signed in to GitHub can download a public repository's workflow
artifacts, so the build job keeps its artifact for one day
(`retention-days: 1`), and the attestations put the zips' digests on
Sigstore's public log when the workflow runs.

#### The workflow

`.github/workflows/windows-release.yml`:

- **Triggers.** `push` of a tag matching `v*`, and `workflow_dispatch`
  with two inputs: `ref` (required), a tag `vX.Y.Z` or `main`, and
  `dry_run` (boolean, default `true`). `dry_run=false` requires `ref` to
  be a tag. A dispatch runs the workflow file of `main` against `ref`,
  always as
  `gh workflow run windows-release.yml --repo neutrospec/cuttle --ref main -f ref=<tag|main> -f dry_run=<bool>`:
  the validate step fails a dispatch whose `github.ref` is not
  `refs/heads/main`, and every event other than a tag push or a dispatch.
  `TestReleaseWorkflowInputs` runs that step with bash.
- **Permissions.** `permissions: {}` at the workflow level, and each job
  declares its own. Before the first release, the user sets the
  repository's default workflow permission to read.
- **Hygiene.** Every third-party action is pinned to a full commit SHA
  with its version in a comment, `actions/setup-go` runs with
  `cache: false`, and checkouts use `persist-credentials: false`. The
  actions that this workflow shares with `windows-test.yml` (D14), such
  as `actions/checkout` v7.0.1 and `actions/setup-go` v7.0.0, carry the
  same pins, and both workflows are bumped together, to a version
  released at least 14 days before. `GH_TOKEN` is set only on the steps
  that call `gh`. `ref` is
  validated against `^v[0-9]+\.[0-9]+\.[0-9]+$` or `main` before any use
  and reaches scripts only through environment variables.
- **Concurrency and scope.** One run per ref at a time
  (`concurrency: windows-release-<ref>`, never cancelled), so two runs for
  a tag cannot both find no release; every job has a timeout; and the
  build job, which every other job needs, runs only in
  `neutrospec/cuttle`.

Jobs:

1. **build** (`ubuntu-24.04`, `contents: read`): check out `ref` with
   `fetch-depth: 0`, which the ancestor check needs, and its tag visible,
   and fetch `main`. For a tag: fail at once when
   `gh api repos/neutrospec/cuttle/releases/tags/<tag>` finds a published
   release, which this job's read token can see; require the tag's commit
   to be an ancestor of `origin/main`, so that no tag on an unreviewed
   branch is built for release; and require a `## [X.Y.Z]` section in
   `CHANGELOG.md`. Set up the pinned Go with `GOTOOLCHAIN=local`: the
   version comes from `pinnedGo` in `tools/release/main.go` of the
   checked-out ref, the only pin, which `tools/release` also requires of
   `go` ([Toolchain](#toolchain)); run
   `GOOS=windows go vet ./...` for both architectures; run
   `go run ./tools/release build -ref "$REF" -out "$RUNNER_TEMP/dist"`,
   which builds outside the checkout, zips, writes `SHA256SUMS` and the
   notes, and verifies its own output; record the SHA-256 of
   `SHA256SUMS` and of `notes.md` as job outputs; upload
   `$RUNNER_TEMP/dist` as an artifact with `retention-days: 1`. Every
   later job first checks the artifact's `SHA256SUMS` (and the release job
   `notes.md`) against those outputs and the zips against `SHA256SUMS`,
   so each works on the bytes that the build job made.
2. **smoke** (matrix `windows-2025` and `windows-11-arm`,
   `contents: read`): download the artifact, check `SHA256SUMS` with
   `Get-FileHash`, and extract the zip of the runner's architecture. Set
   every `XDG_*` variable to a directory under `%TEMP%`, which is on `C:`:
   the images' `D:` drive, which holds `RUNNER_TEMP`, moves to ReFS on
   2026-11-30, and AF_UNIX there is unverified. Require the runner's
   operating-system architecture,
   `[System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture`,
   to be the matrix architecture (`PROCESSOR_ARCHITECTURE` is the
   process's, which emulation changes) and the zip to hold exactly its
   three files. Make the runtime directory private with
   the guide's `icacls` command, then require:
   - `cuttle version` prints `cuttle X.Y.Z`, or the snapshot version of a
     dry run on `main`;
   - `cuttle init` and `cuttle check` exit 0;
   - after `icacls <config> /grant *S-1-5-11:(M)`, `cuttle check` exits 1,
     and after `icacls <config> /remove:g *S-1-5-11`, 0;
   - a configuration with `proxy.default = "block"` on `127.0.0.1:18128`
     and `admin.listen = ""` serves, and `curl.exe -x` with a `CONNECT`
     gets `403`;
   - `cuttle status --json` exits 0 and reports `stats` as `enabled`
     (V11, on both architectures);
   - `cuttle stop` exits 0, the process is gone, and the log ends with
     `msg=stopped`.
3. **attest** (`ubuntu-24.04`; needs smoke; skipped for a dry run;
   `contents: read`, `id-token: write`, `attestations: write`): check
   `SHA256SUMS` with `sha256sum --strict --check` and attest both zips
   with `actions/attest`, the same pinned action as the tap's
   `publish.yml`.
4. **release** (`ubuntu-24.04`; needs attest; skipped for a dry run;
   `contents: write`): check `SHA256SUMS` again, list every release with
   `gh api --paginate`,
   drafts included, which only a token with write access sees, and fail
   if one has the tag; otherwise run
   `gh release create "$TAG" --draft --verify-tag --title "cuttle X.Y.Z" --notes-file notes.md`
   with the two zips and `SHA256SUMS`. `--verify-tag` makes the command
   fail instead of creating a missing tag. The job never replaces or
   deletes a release.

A dry run on `main` stamps `snapshot-<12 hex digits of the commit>` as
the version and runs build and smoke only. M5.6 dispatches one after it
lands, with the user's approval:
`gh workflow run windows-release.yml --repo neutrospec/cuttle --ref main -f ref=main -f dry_run=true`.

**Failures and fixes.**

- A failure before the release job leaves no release.
- A defect in the workflow or its infrastructure, such as a runner outage
  or an error in the workflow file, is fixed on `main`. Any draft that the
  failed run left is deleted first by the approved step below, and then
  the tag is dispatched again with the user's approval:
  `gh workflow run windows-release.yml --repo neutrospec/cuttle --ref main -f ref=vX.Y.Z -f dry_run=false`.
  Its attestations name `main` and main's commit, so both asset checks
  of that draft run with `--dispatched`. The new run rebuilds from the
  unchanged tagged tree, but
  nothing assumes that its binaries equal the earlier ones: the new
  draft goes through the whole asset check again.
- A defect in the tagged tree, found by the smoke job or the asset
  check, is never rebuilt under the same tag. The fix lands on `main`
  and ships as the next patch version; the tag stays, and its draft is
  deleted.
- A defect that Part A finds is in a published release, which is never
  deleted or rebuilt. It becomes findings of the task that owns the
  code, and the fix ships as the next patch version (D15).
- Deleting a draft is one narrow step: the user deletes it on the release
  page, or approves the orchestrator running, for the release ID that the
  listing gave for the tag,
  `gh api repos/neutrospec/cuttle/releases/<id> --jq .draft`, which must
  print `true`, and then
  `gh api -X DELETE repos/neutrospec/cuttle/releases/<id>`. Never by tag
  name, never with the tag, and never for a published release.
- A version whose draft is deleted gets no GitHub release. The tap may
  still ship it for macOS ([0006 D8][d6-rp]); the changelog of the next
  patch version says that its Windows assets replace the withdrawn ones.

#### Names and contents

- `cuttle-X.Y.Z-windows-amd64.zip` and `cuttle-X.Y.Z-windows-arm64.zip`,
  each holding, flat and in this order, `cuttle.exe`, `LICENSE`, and
  `README.txt`.
- `SHA256SUMS`: one `<64 hex digits>  <zip name>` line per zip, sorted by
  name, LF line endings.
- Every zip entry carries the tagged commit's time in UTC, is deflated,
  and has no extra field besides Go's extended timestamp, so
  `tools/release` writes identical bytes for identical inputs.
- For a tag, `build` also writes `notes.md`, the release body, beside the
  assets; the release job passes it to `gh release create`, and it is not
  an asset. A snapshot's names and `README.txt` carry
  `snapshot-<12 hex digits>`, its `README.txt` links the guide at the
  commit, and it has no `notes.md`.
- `README.txt`:

  ```text
  cuttle X.Y.Z for Windows (<arch>)

  cuttle is an explicit HTTP and HTTPS forward proxy with rule-based
  routing. Run "cuttle help" for its commands.

  Install, start at logon, upgrade, and remove:
  https://github.com/neutrospec/cuttle/blob/vX.Y.Z/docs/WINDOWS.md

  This build is not code-signed. Where Smart App Control is on, Windows
  blocks it. Check the download against SHA256SUMS on the release page.

  LICENSE holds the MIT licence.
  ```

#### Build flags

```sh
CGO_ENABLED=0 GOOS=windows GOARCH=<amd64|arm64> GOAMD64=v1 GOARM64=v8.0 \
GOTOOLCHAIN=local GOFLAGS=-mod=readonly \
go build -trimpath -buildvcs=true -ldflags="-s -w -X main.version=X.Y.Z" \
  -o <out>/cuttle.exe ./cmd/cuttle
```

- `-trimpath` removes file system paths from the binary, which the
  privacy rule requires; `-s -w` matches the formula's `std_go_args`.
  `-X main.version` sets what `cuttle version` prints, which the smoke job
  checks on Windows.
- `-buildvcs=true` fails without a checkout and records `vcs.revision`,
  `vcs.modified`, and `vcs.time`, which Go writes in UTC (Go 1.27.4's
  `cmd/go/internal/load/pkg.go`), so no local time zone enters the
  binary. At a clean checkout whose `HEAD` carries the tag, Go also stamps
  the main module's version, `Main.Version`, as `vX.Y.Z`; without the tag
  it records a pseudo-version, and with uncommitted or untracked files it
  appends `+dirty`. The bytes of a build therefore depend on the tags its
  checkout sees, and a build made before the tag differs from the
  release (D15).
- `-out` must lie outside the checkout, because an untracked `dist/`
  inside it would set `vcs.modified=true`. `tools/release` refuses an
  output directory inside the repository, resolved through symbolic
  links, and one that is not empty, and checks that
  `git status --porcelain --untracked-files=normal` is empty before and
  after the build. That form counts untracked files whatever
  `status.showUntrackedFiles` says; go's own `vcs.modified` follows the
  setting (OI-0006 AI-R3).
- `tools/release` passes go none of the caller's `CGO_ENABLED`, `GOOS`,
  `GOARCH`, `GOAMD64`, `GOARM64`, `GOFLAGS`, `GOTOOLCHAIN`, `GOWORK`,
  `GOEXPERIMENT`, or `GOFIPS140`, nor the variables that point git at
  another repository; it sets `GOTOOLCHAIN=local` and `GOWORK=off` and
  requires `go env GOVERSION` to be `pinnedGo`.
- `tools/release verify` reads each binary with `debug/buildinfo` and
  requires `Main.Version` to be `vX.Y.Z` for a release, or for a dry run
  a pseudo-version of `HEAD` whose time is `vcs.time`, or the release
  version of a tag at `HEAD`; `vcs.revision` equal to the commit;
  `vcs.modified=false`; `-trimpath=true`; `CGO_ENABLED=0`;
  `GOOS=windows`; the zip's `GOARCH` with `GOAMD64=v1` or `GOARM64=v8.0`;
  `-buildmode=exe` and `-compiler=gc`; the main package
  `github.com/neutrospec/cuttle/cmd/cuttle`; no `-race`, `-tags`,
  `-gcflags`, `-ldflags`, `GOEXPERIMENT`, `GOFIPS140`, or similar
  setting; and the pinned Go version. Build
  info omits `-ldflags` under `-trimpath` (go.dev/issue/52372), so
  `verify` does not read the `-X` value; `Main.Version` at a clean tagged
  `HEAD` proves the tag instead. `verify` also fails when the binary
  contains, as text, the build's working directory, `HOME`, `GOROOT`,
  `GOPATH`, or `GOMODCACHE`; `build` adds `GOCACHE`, the checkout, and
  its output and build directories.
- **A cached pseudo-version under `GOPROXY=off`** (Go 1.27.4,
  `cmd/go/internal/modfetch/cache.go:480`, `readDiskStatByHash`). go
  records the version that it stamps for a commit in
  `$GOMODCACHE/cache/download/github.com/neutrospec/cuttle/@v/<version>.info`.
  Only when `GOPROXY` is `off` does a later build of the same commit find
  that file by the commit hash instead of reading the tags, so a build
  made before the tag makes every later build at the tag with the same
  module cache and `GOPROXY=off` carry the pseudo-version, which `verify`
  refuses; `build` then names the cause. With any other `GOPROXY`, a
  build at the tag stamps the tag. The tests run with `GOPROXY=off` and
  fixed commit hashes, which is why each fixture has its own module
  cache. The safeguards stay: the workflow's runner starts with an empty
  cache and the default proxy, and the asset check's rebuild (step 7)
  uses an empty module cache, filled from the existing one as a file
  proxy ahead of the configured `GOPROXY`, so it never runs with `off`
  alone. A commit that carries two release tags stamps the higher one,
  so only that one can be released.

#### Toolchain

`pinnedGo` in `tools/release/main.go` is the only pin of the release
toolchain. `windows-release.yml` and, since TASK-0069, `windows-test.yml`
(D14) read it from that line with the same step, which
`TestWorkflowsReadThePin` runs; `tools/release build` requires
`go env GOVERSION` to equal it; and the asset check reads it from the
tag that it checks. The tags v0.3.0 to v0.6.0 pin go1.27.4.

- **The pin follows the patch releases.** Before each release tag, the
  pin moves to the latest patch release of its minor version: the newest
  stable `goX.Y.N` with the same `X.Y` that
  `https://go.dev/dl/?mode=json` lists, so that the Windows binaries
  carry the current patch fixes (the user's decision of 2026-12-15). The
  move is a commit on `main` with T0 and T1 evidence, since it changes
  `tools/release`, and `windows-test.yml` runs with the new pin after its
  approved push. Moving to another minor version is a toolchain change
  of its own, outside the release procedure.
- **How the checks get the pinned toolchain.**
  `scripts/release-asset-check` reads the pin from the tag's
  `tools/release/main.go` with the workflow's pattern and exits 2 when
  the tag pins no `goX.Y.Z`; `scripts/binary-scan` takes the version
  from the binary's build information. Both call
  `sh scripts/go-toolchain goX.Y.Z`, which prints the `bin` directory of
  exactly that version: the `go` on `PATH` when it is that version, and
  otherwise the toolchain that the go command fetches with
  `GOTOOLCHAIN=goX.Y.Z go env GOROOT`. That command downloads the module
  `golang.org/toolchain@v0.0.1-goX.Y.Z.<os>-<arch>` through `GOPROXY`
  into the module cache, verifies it against the checksum database, and
  makes its commands executable; nothing is installed anywhere else, and
  later runs find it there. The caller puts the directory first on
  `PATH`, unsets `GOROOT`, runs every `go` command with
  `GOTOOLCHAIN=local` as before, and prints which toolchain it used and
  whether it was fetched, without its path. A Go update on the local
  machine therefore no longer stops the checks
  ([LESSONS](../LESSONS.md), 2026-12-15).
- **Refusals.** For `golang.org/toolchain`, the go command consults the
  checksum database even with `GOSUMDB=off` or a matching `GONOSUMDB`,
  except when `GOPROXY` is a single `file://` URL or
  `GIT_HTTP_USER_AGENT` names `proxy.golang.org`, where those settings
  apply again (`useSumDB` in Go 1.27.5's
  `cmd/go/internal/modfetch/sumdb.go`). `scripts/go-toolchain`
  therefore refuses to fetch, with exit 2, when `GOSUMDB` is `off`, when
  `GOPRIVATE` or `GONOSUMDB` covers `golang.org/toolchain` under the go
  command's module path pattern rule, and when `GOINSECURE` covers it,
  which would allow a download without HTTPS. A pattern with a bracket
  or a backslash, which `sh` and Go read differently, counts as
  covering. It reads each setting with `go env`, so a value from the go
  env file counts too, and its message names the setting, never its
  value, which may hold private module paths. It also refuses a
  toolchain that the go command took from a `goX.Y.Z` command on `PATH`,
  which the go command prefers to a download and which nothing has
  verified: the `GOROOT` it prints must be the module's directory in the
  module cache. When the `go` on `PATH` is the version, nothing is
  fetched and these settings do not matter.
- **Reproduction.** A toolchain fetched this way rebuilds the release
  byte for byte: with go1.27.4 from `scripts/go-toolchain` first on
  `PATH`, `go run ./tools/release build -ref v0.6.0` in a clean clone at
  the tag wrote the `SHA256SUMS` that the v0.6.0 draft check kept
  (TASK-0069).
- **Tests** (T1, never the network). `TestGoToolchain`
  (`scripts/gotoolchain_test.go`) puts a fake `go` first on `PATH`, the
  only test seam: it claims a version of the test's choosing, passes
  every other command to the real go, and answers the fetch by linking
  the real `GOROOT` into a temporary module cache, or by failing as the
  go command does for a version that it cannot provide.
  `TestBinaryScan` uses the same fake for a fetched toolchain, one that
  cannot be fetched, and a refused fetch, and `TestReleaseAssetCheck` for
  a fetched toolchain and a refused fetch. The asset check's fixture
  pins the test's own Go, so that the
  test runs with any local Go, and a copy of the script whose own
  `tools/release` pins another version still passes with the tag's pin.

#### Release notes

`tools/release notes X.Y.Z` writes the release body: the `CHANGELOG.md`
section for the version, with relative links rewritten to
`https://github.com/neutrospec/cuttle/blob/vX.Y.Z/…`, followed by:

```markdown
## Windows

Windows builds for x64 (amd64) and Arm64 are attached:
`cuttle-X.Y.Z-windows-amd64.zip` and `cuttle-X.Y.Z-windows-arm64.zip`.
They need Windows 10 22H2 or Windows 11. Install, start at logon, and
the limits on Windows are in the
[Windows guide](https://github.com/neutrospec/cuttle/blob/vX.Y.Z/docs/WINDOWS.md).
Interface selection works only on macOS.

The builds are not code-signed. SmartScreen may warn when a downloaded
file is opened from Explorer, and Windows blocks cuttle where Smart App
Control is on. Check a download with `Get-FileHash -Algorithm SHA256`
against `SHA256SUMS`, or with
`gh attestation verify <zip> --repo neutrospec/cuttle
--signer-workflow neutrospec/cuttle/.github/workflows/windows-release.yml
--deny-self-hosted-runners`, which also checks that the release workflow
built it on GitHub's runners.

On macOS, `brew upgrade cuttle` installs this version once the tap has
published its bottles.
```

#### The release asset check

Assets are a new kind of published content that `scripts/publish-scan`
does not see: it scans refs and blobs, and it does not decode zip files.
`scripts/release-asset-check`, a POSIX `sh` script, covers them. The
orchestrator runs it from the main checkout's root, which holds `.env`:

```text
sh scripts/release-asset-check [--show] [--dispatched] vX.Y.Z                               draft
sh scripts/release-asset-check [--show] [--dispatched] --published vX.Y.Z <SHA256SUMS>     after publication
sh scripts/release-asset-check [--show] --dir <directory> vX.Y.Z <tree>                     offline, for tests
```

`--dispatched` is for a draft that a dispatch on `main` made after a
workflow fix (Failures and fixes), whose attestations name `main`.

Its inputs come from the environment, or else from `./.env`, as
`scripts/binary-scan` reads its own:
`CUTTLE_PUBLISH_SCAN_PATTERNS`, which must not be empty, and
`CUTTLE_RELEASE_ACCEPTED_TEXTS`, the texts accepted by the triage below,
separated by `;` or newlines, which may be empty. M5.1 adds the second
variable to `.env.example` with a placeholder. `CUTTLE_GH` names the `gh`
binary, for tests. The draft and published forms read the repository in
the current directory, its tag, `origin`, and `LICENSE`; with `--dir`,
`<tree>` is that repository and `<directory>` holds what
`tools/release build` wrote, whose `notes.md` stands for the release
body, with the title `cuttle X.Y.Z`. The script finds `tools/release`,
`scripts/binary-scan`, and `scripts/go-toolchain` beside itself, and
`tools/release` reads the zips and the releases listing (`check-assets`,
`release`).

1. **Precondition and the release.** The tag's push has had its
   post-push `scripts/publish-scan` of `origin`, which showed no match
   beyond those OI-0004 accepts (AGENTS.md); the binary scan in step 6
   relies on it for cuttle's own strings. Check that the pattern
   compiles. Resolve the tag's commit here, require `origin`'s tag
   (`git ls-remote origin`, peeled) to name the same commit, and require
   the commit to be an ancestor of `origin`'s `main`, which must be
   present here. Read `pinnedGo` from the tag's `tools/release/main.go`
   and put that toolchain first on `PATH` ([Toolchain](#toolchain)); a
   tag that pins no `goX.Y.Z`, a toolchain that cannot be fetched, and a
   refused fetch exit 2. With `gh api --paginate`, drafts included,
   require exactly one release for the tag, a draft (or, with `--published`, a
   published release), not a prerelease, titled `cuttle X.Y.Z`, with
   exactly the two zips and `SHA256SUMS`, each uploaded, and download them
   by asset ID into a new temporary directory; a `digest` that the
   release lists must be the file's. With `--published`, the release's
   `immutable` must be `true` (Q4): `false` is a finding, and a listing
   without the field exits 2. For the draft it is only printed.
2. **Checksums and contents.** Check `SHA256SUMS` against the files.
   With `--published`, also require it to equal the `SHA256SUMS` file
   given, the one that the draft check kept and that the tester's hashes
   must match, so that the published zips are the checked and tested
   ones (D15). Require each
   zip to hold exactly `cuttle.exe`, `LICENSE`, and `README.txt`, and
   extract each into its own new directory.
3. **Build info.** Run `tools/release verify` with `-go` set to the
   tag's pin on each `cuttle.exe`, and require `LICENSE` to equal the
   tag's.
4. **Worktree.** Add a detached temporary worktree at the tag, which the
   next steps read and which is removed on exit.
5. **Text scan.** Count the pattern matches with `/usr/bin/grep -a -i -E`
   in the C locale in `README.txt`, `LICENSE`, `SHA256SUMS`, the release
   title and body, the asset names, and the output of `go version -m` for
   each binary. Every count must be 0.
6. **Binary scan** of each `cuttle.exe` with the worktree as its tree,
   below. It must exit 0.
7. **Reproduce, as an observation.** In the worktree, run
   `tools/release build` with the tag's pinned Go and an empty module
   cache (Build flags) and print, per architecture, whether `cuttle.exe`
   and the zip are byte-identical to the downloaded ones (V13). A rebuild
   that fails
   is printed as not reproduced. A
   mismatch is recorded in the task report and in
   [OPEN_ISSUES.md](../OPEN_ISSUES.md) and does not fail the check: the
   tested binary is the published one by identity (D15), and the
   attestation shows where it was built.
8. **Attestations.** For the draft, so that H17's attestations are
   checked before publication, and with `--published`, run
   `gh attestation verify` for each zip against `neutrospec/cuttle`, with
   `--signer-workflow neutrospec/cuttle/.github/workflows/windows-release.yml`,
   `--deny-self-hosted-runners`, and the run's source:
   `--source-ref refs/tags/vX.Y.Z --source-digest <the tag's commit>` for
   the tag's push, or `--source-ref refs/heads/main` with `--dispatched`;
   not with `--dir`.
9. Print `release asset check: pass` and exit 0 only when steps 1–6 and
   8 passed; exit 1 for a finding and 2 for a usage or setup error,
   including an input that is missing, unreadable, or empty, and any
   command that fails. For the draft, the output ends with its
   `SHA256SUMS`.

**Binary scan.** The patterns also match the Go runtime, the standard
library, and the dependencies, not only cuttle's own data: a Windows
binary embeds Windows' time-zone names, more than a hundred
"… Standard Time" strings in package `time`, among them the name of the
zone that a local time-zone marker pattern describes, and short
case-insensitive patterns can match arbitrary bytes in a binary of about
15 MB. The scan therefore compares the distinct matched texts of the
binary with those of a baseline: a program that blank-imports every
package `cmd/cuttle` links except cuttle's own, built from the tag's
`go.mod` and `go.sum` with the same toolchain, flags, and architecture.
The script is [`scripts/binary-scan`](../../scripts/binary-scan), which
M5.1 (TASK-0032) landed and runs by hand (H20) and the asset check runs as
it is:

```text
scripts/binary-scan [--show] <cuttle.exe> <amd64|arm64> <tree>
```

`<tree>` is a clean checkout at the commit the binary came from, such as
the asset check's temporary worktree at the tag. The script runs with
`sh` from the main checkout's root, which holds `.env`. Exit status: 0 no
unexplained new text and none in the tree; 1 an unexplained new text, or
a new text that occurs in `<tree>`; 2 a usage or setup error. `--show`
prints the texts behind a 1 to stderr.

- **Inputs and the binary.** `CUTTLE_PUBLISH_SCAN_PATTERNS` must not be
  empty and must compile for `/usr/bin/grep -a -i -E`;
  `CUTTLE_RELEASE_ACCEPTED_TEXTS` may be empty. Each comes from the
  environment, or else from `./.env`, read in a subshell as
  `scripts/publish-scan` reads its own. The binary's build information
  (`go version -m`) must name `GOOS=windows` and the architecture given
  (OI-0006 AG-R4). The baseline is built with the toolchain that it
  names, the `go` on `PATH` or one that `scripts/go-toolchain` fetches
  ([Toolchain](#toolchain)), and every `go` command runs with
  `GOTOOLCHAIN=local`, so the baseline matches the binary.
- **Baseline.** `go list -deps` of the tree's `./cmd/cuttle` for the
  architecture, without the main module's own packages, internal
  packages, and the standard library's `vendor/` packages, gives the
  imports of an empty `main` built from copies of the tree's `go.mod` and
  `go.sum` with `CGO_ENABLED=0 GOFLAGS=-mod=readonly go build -trimpath
  -ldflags='-s -w'`.
- **New, accepted, and in the tree.** `found` lists the distinct
  normalized texts that the pattern matches in a file: a first `grep`
  pass keeps the matching lines and an `-o` pass reads only those. A new
  text is one that the binary has and the baseline lacks; it is accepted
  when its normalized form is among the accepted texts. A new text is in
  the tree when `found` over the blobs of the tree's `HEAD`, symbolic link
  targets and binary files included and each blob ending its last line,
  gives the same normalized text: a match of the pattern itself, not a
  fixed-string search for the trimmed text, so that a bounded pattern
  does not count an ordinary word that merely contains its token
  (OI-0006 AG-R1). Every new text is checked, accepted ones included.
- **Failing closed.** Every command whose failure would hide a match
  either has its status checked or runs under `set -e`, and the `EXIT`
  trap turns every non-zero status other than the deliberate finding
  into 2. `grep` writes its output to a file and its status is checked
  for 0 or 1, never read through a pipeline, which would mask a 2
  ([LESSONS](../LESSONS.md), 2026-11-25, strict gate script under
  `sh`); the normalization writes each stage to a file and checks it
  (OI-0006 AG-R2). An input that is missing, unreadable, or empty, an
  unclean tree, a failing `go list`, `go build`, `git` command, or
  normalization stage, a binary for another `GOOS` or architecture, and
  a binary whose toolchain cannot be fetched or whose fetch
  `scripts/go-toolchain` refuses all exit 2. The script drops the
  variables that would
  point `git` at another repository, as `scripts/publish-scan` does.
- **Time.** BSD `grep -o` with a long alternation reads about 51 s per
  MB, so the first pass keeps only the matching lines and `-o` reads
  those. The review measured 11 s and 22 s for the two passes over 8 MB,
  with the same output as one pass, so the four scans of a release, each
  binary and its baseline, take about five minutes, plus a first pass
  over the tree's blobs.
- **Normalizing.** Texts are lowercased, and only punctuation, white
  space, and control bytes are trimmed from their ends, so that texts
  with non-ASCII bytes stay distinct (OI-0006 X-R2). The matched texts,
  never the bytes around them, are compared, so the result does not
  depend on how the linker lays out strings.
- **What the baseline can hide.** A text that cuttle's own code adds and
  that the baseline also contains, such as a copy of a public string,
  is not new. cuttle's own source is covered instead by the tag's
  post-push `scripts/publish-scan`, which step 1 requires.
- **Tests.** `TestBinaryScan` (`scripts/binaryscan_test.go`, T1) runs the
  script with fixture patterns, a fixture tree, and fixture binaries in
  its temporary directory, never `.env`, and covers each exit status
  above, including scratch copies whose `grep` passes, normalization
  stages, `go list`, baseline build, or `git cat-file` fail, and since
  TASK-0040 a binary of another toolchain (OI-0006 AI-R2), whose
  toolchain the scan fetches since TASK-0069 and which exits 2 when that
  toolchain cannot be fetched, a tree under a
  `go.work`, and untracked files hidden by `status.showUntrackedFiles`
  (AI-R3), which the script handles with `GOWORK=off` and
  `--untracked-files=normal`. `TestReleaseAssetCheck`
  (`scripts/releaseassetcheck_test.go`, T1) runs the asset check the same
  way on a fixture repository with an origin, assets that
  `tools/release` built, and a fake `gh`.

**Triage** of each new text, which the scan prints to the operator's
terminal only with `--show`, in this order:

1. It occurs in the tagged tree (the pattern matches the tag's blobs with
   the same normalized text, binary files included), which the script
   checks for every new text, accepted ones included, and OI-0004 does not
   accept that match: a leak in the repository that `scripts/publish-scan`
   should have caught. Stop, do not publish, and handle it as OI-0004
   handles a pre-push match.
2. It occurs in the source of a module that `go version -m` lists for the
   binary, at that version in the module cache, or in `GOROOT`: public
   code that the baseline does not link.
3. Each of its occurrences in the binary has fewer than 8 printable bytes
   among the 16 bytes before it and the 16 after it: noise in binary
   data.
4. Anything else stops the release until it is explained.

For cases 2 and 3, the user decides whether to accept the text before
publication. An accepted text goes into `CUTTLE_RELEASE_ACCEPTED_TEXTS`
in the main checkout's `.env`, and nowhere else. OI-0004, the task
report, and every other tracked or shared record name only a generic
description, such as "the local time-zone marker", the module or
`GOROOT` package, and a count, never the text or the pattern it
matched. An accepted text stays accepted for later releases while it
matches and stays out of the tree. Nobody shortens the patterns or skips
the scan to make it pass.

#### Release procedure

The [0006 D8 release procedure][d6-rp] gains these steps for every tag.
The tap's steps do not change and may run alongside them.

1. Before the tag: `pinnedGo` is the latest patch release of its minor
   version that `https://go.dev/dl/?mode=json` lists, moved in its own
   commit on `main` with T0 and T1 evidence if it was not
   ([Toolchain](#toolchain)); `CHANGELOG.md` has the version's section;
   and the commit to tag is on `main` and has passed T0 including the
   Windows cross-checks. Before the first Windows release, the user sets
   the repository's default workflow permission to read and enables
   immutable releases (Q4).
2. The approved push of `vX.Y.Z`, followed by its post-push
   `scripts/publish-scan` of `origin`, starts `windows-release.yml`. When
   it succeeds, a draft release exists.
3. Run `sh scripts/release-asset-check vX.Y.Z`; it must pass. Download
   the draft's assets into the orchestrator's scratch directory with
   `gh release download vX.Y.Z --repo neutrospec/cuttle --dir <scratch>/vX.Y.Z`;
   their `SHA256SUMS` must equal the one that the check printed, and is
   the kept `SHA256SUMS`. The orchestrator records its two lines in the
   task entry; hashes are not private.
4. With the user's approval, publish the draft with
   `gh release edit vX.Y.Z --repo neutrospec/cuttle --draft=false`.
   Publication does not wait for the outside tester (D15).
5. Run `sh scripts/release-asset-check --published vX.Y.Z <kept SHA256SUMS>`;
   it must pass, which requires the published release to be immutable.
6. When D15 asks for it, as it does until Part A has passed once: the
   user sends the zip for the tester's machine, the kept `SHA256SUMS`, and
   the link of the guide at the tag,
   `https://github.com/neutrospec/cuttle/blob/vX.Y.Z/docs/WINDOWS.md`, to
   the outside tester, who runs Part A on them when they can. The hash
   that the tester reports from checklist step A3 must equal that zip's
   line of the kept `SHA256SUMS` (OI-0006 AG-R3). The results go to the
   compatibility matrix, and a failure is handled as D15 says.

A draft that a dispatch made after a workflow fix goes through steps 3
and 5 with `--dispatched`.

Agents never upload or replace release assets, never create a release
outside the workflow, never delete a published release, and delete a
draft only by the approved step under Failures and fixes. A release is
not a ref, so the rule that `origin` receives only `main` and tags is
unchanged, and `scripts/publish-scan` still runs on `origin` after every
push.

#### macOS binaries

Not proposed. The user did not ask for them, and Homebrew's attested
bottles already serve macOS. A raw macOS binary would need notarization
to open without Gatekeeper's quarantine prompt. If wanted later, the same
workflow can attach `cuttle-X.Y.Z-darwin-arm64.tar.gz` built on a macOS
runner.

### D14. Gates

**T0 on macOS** gains, after the existing commands of
[0007 D7][d7-7], in `scripts/gate t0`:

```sh
# next to the existing deps=$(mktemp), whose trap now removes both files:
wdeps=$(mktemp)
wtest=$(mktemp -d) # M5.7
trap 'rm -f "$deps" "$wdeps"; rm -rf "$wtest"' EXIT
for arch in amd64 arm64; do
	GOOS=windows GOARCH=$arch CGO_ENABLED=0 go build ./...
	GOOS=windows GOARCH=$arch go vet ./...
	# M5.7:
	GOOS=windows GOARCH=$arch CGO_ENABLED=0 go test -c -o "$wtest/$arch/" ./...
	rm -rf "${wtest:?}/$arch"
done
GOOS=windows GOARCH=amd64 go list -deps ./cmd/cuttle >"$wdeps"
rc=0
grep -E 'internal/testenv|^golang\.org/x/net/' "$wdeps" || rc=$?
test "$rc" -eq 1
out=$(CGO_ENABLED=1 GOOS=windows GOARCH=amd64 go list -deps -f '{{if .CgoFiles}}{{.ImportPath}}{{end}}' ./cmd/cuttle)
test -z "$out"
```

- `go vet` type-checks test files as well, so every test compiles for
  Windows (D2). The existing `trap` gains `$wdeps` rather than being
  replaced, so `$deps` is still removed, and the capture rules of
  0007 D7 apply.
- Since M5.7, `go test -c` also links every package's Windows test binary
  for both architectures, which the Windows CI job then runs, so a test
  that type-checks but does not link fails T0 on macOS. The binaries go to
  a temporary directory that the gate removes after each architecture.
- The unit tests of the Windows logic are untagged and run in the
  existing `go test -short ./...` on macOS.
- T0 applies to every change that touches Go code, as today. T1 and T2
  stay on macOS; the binary tests gain `cuttle stop` (D8).
- `GOOS=windows go test` is not run on macOS; a Windows test binary needs
  Windows.

**Windows CI** (stage M5.7; the user chose to build it, Q2):
`.github/workflows/windows-test.yml` on `push` to `main` and on
`workflow_dispatch`, with the matrix `windows-2025` and `windows-11-arm`:
the Go that `tools/release` pins, which a `pin` job reads with the
release workflow's step (since TASK-0069; the workflow named 1.27.4
before), `go vet ./...`, `go build ./...`, and
`go test -short -count=1 ./...`, including the windows-only tests of D2
and D5. Tests that rely on Unix modes, `/tmp`, or Unix-only APIs either
gain a Windows form or skip with a reason that names the assumption, and
the job prints the skip list. It runs only after a push to `main`, and
every push needs the user's approval, so its result is evidence after
landing: a failure reopens the task that landed the change or opens a new
one. Without `-race` at first, because the race detector needs cgo on
windows/amd64 and does not exist on windows/arm64. The runners are
administrators with UAC off (D5). Socket tests keep their files under
`%TEMP%` on `C:`, because the images' `D:` drive moves to ReFS on
2026-11-30 and AF_UNIX there is unverified.

As built in M5.7 (TASK-0039):

- **Hygiene.** `actions/checkout` and `actions/setup-go` are pinned to
  full commit SHAs with their versions in comments, `permissions:
  contents: read`, no secrets, `persist-credentials: false`,
  `cache: false`, a concurrency group per ref, a 30-minute timeout, and
  `fail-fast: false`, so one runner's failure does not hide the other's
  result. `GOTOOLCHAIN=local` and `CGO_ENABLED=0` match the release build
  (D13).
- **Checkout.** `core.autocrlf` is false before the checkout, because the
  tests compare files and golden samples byte for byte with LF endings.
- **Temporary files.** The job fails unless `%TEMP%` is on `C:`, prints
  its DACL, and points `TEMP` and `TMP` at a subdirectory whose protected
  DACL grants full access to the runner's account, SYSTEM, and
  Administrators only. Tests that write a configuration with
  `os.WriteFile` into `t.TempDir()` then see the inherited DACL that V1
  expects of a profile; V1 itself stays with W7.
- **Skip list.** `go run ./tools/testsummary go test -short -count=1
  -json ./...` runs the tests and prints each package's result and the
  output of each failed test as they come, and at the end the totals and
  every skipped test and subtest with the lines it logged, in the log and
  in the job summary. It exits 1 when `go test` fails, a test or package
  fails, or no test ran.
- **Windows forms and skips.** Tests that need interface selection pass
  `sysx.Darwin`, since the zero Platform and the host functions (`Parse`,
  `Load`, `DocOf`, `run`, `prepareServe`, `admin.New`) give Windows
  validation there; every function that takes a Platform reads the zero
  value as `Host()` (OI-0006 AN-R4, AO-R2). Mode checks become the D5
  rules (`testenv.CheckPrivateFile`, `CheckPrivateDir`), group or other
  write and read become `icacls` grants to Everyone and Users
  (`testenv.LetOthersWrite`, `LetOthersRead`), XDG_RUNTIME_DIR comes from
  `testenv.RuntimeDir`, and injected socket errors use
  `netx.PlatformErrno`. Tests that need a directory sync to fail, a
  directory that chmod makes unwritable or unreadable, the darwin path
  rules on real directories, a reader that never pauses during a replace,
  or the `no_interface` class, which has no Winsock code, skip on Windows
  with that reason.
- **Product fixes found by the reading.** The statistics database's SQLite
  URI is `file:///C:/…` on Windows (`stats.dsnFor`); `url.URL` had
  percent-encoded the backslashes into `file://C:%5C…`, which SQLite
  refuses as a URI authority, so statistics were unavailable. The admin
  UI serves its static files with fixed media types, because
  `mime.TypeByExtension` reads the Windows registry, where `.js` and
  `.css` may name other types. The Windows review shortcut reads
  `Ctrl+Enter` (OI-0006 AO-R1).

### D15. Outside tester and milestone close

- The [Windows checklist](../WINDOWS_CHECKLIST.md) turns W1–W16 into
  steps. Part A, steps A1–A24, covers what M5 delivers: W4 and W7–W14,
  plus Smart App Control, the stop request, console close, the stale
  socket, statistics on Arm64, and the guide's install and removal
  commands (A24, TASK-0037). Part B covers the later interface
  stage: W1–W3 and W6 with a probe, and W5 and W15, which can run now.
  W16 is the CI job of D14, not a tester step.
- The tester works as a standard user in a sandbox under
  `%USERPROFILE%\cuttle-check`, on ports 18128 and 18129, and reports pass,
  fail, or skip per step with short notes, never a MAC address, IP
  address, user name, host name, or network name. The orchestrator
  records the results in the [compatibility matrix](../COMPATIBILITY.md)
  under a new Windows section, and defects become findings of the task
  that owns the code.
- **The tester tests the release's own zips** (option (b) of Q1, which
  the user chose, with the timing that the user changed on 2026-12-15,
  below). The tag is pushed, the workflow builds the draft, the asset
  check passes, the user approves publication, and the published check
  passes; then the user sends the release's zips, the kept `SHA256SUMS`,
  and the link of the guide at the tag to the tester (D13, release
  procedure steps 3–6). Publishing a draft does not change its assets,
  the published check requires their SHA-256 to be the kept ones, and
  the hash from checklist step A3 ties them to the tester's copy, so the
  tested binary is the published one by identity. A build made
  elsewhere could not show that, because the version Go stamps depends
  on the tags the checkout sees, and a build before the tag differs
  from the release (D13). V13 therefore gates nothing.
- **Publication does not wait for the tester** (the user's decision of
  2026-12-15: "Publish them on GitHub without the test"). Under option
  (b) as chosen on 2026-11-28, a draft was published only after Part A
  passed. The decision replaces that timing, not the choice to test the
  release's own zips. That day, with the user's approval, the drafts of
  v0.3.0, v0.4.0, v0.5.0, v0.5.1, and v0.6.0, each of which had passed
  the asset check, were published before any Part A had run. The tester
  runs Part A on the zips of a published release when they can.
- **The cost:** users can download Windows zips that nobody has yet
  started on Windows as a standard user, the cost that Q1 names for
  option (c); the smoke job and the asset check still pass before
  publication.
- **When Part A fails**, the published release stays: it is never
  deleted or rebuilt. The failure becomes findings of the task that owns
  the code, the fix lands on `main` and ships as the next patch version,
  and the tester tests that version the same way.
- **When the tester runs.** On a published release, when the tester
  can, until Part A's required steps have passed once; after that, for
  every later release whose changes since the last tested release touch
  a `_windows.go` file, `internal/sysx`, or a decision of this record.
  Other releases rely on T0, the smoke job, and the asset check, and the
  release procedure skips step 6.
- **M5 closes** when every stage has landed with its evidence, the smoke
  job has passed on both runners, and Part A's required steps pass on at
  least one Windows 11 machine as a standard user, on the zips of a
  published release. As [AGENTS.md][agents] allows, the next
  milestone's work may run while the tester works.

### D16. Later: interface selection on Windows

Interface selection comes in its own milestone after Part B of the
checklist, with a probe that the project sends the tester. In outline
([research 0004 §2][r4], [§3][r4-3]):

1. **Evidence first.** A small probe, `tools/winprobe`, never linked into
   cuttle, prints the adapter rows (W5), sets `IP_UNICAST_IF` in both byte
   orders (W3), dials bound to one interface and reports the error, its
   timing, and the local address (W1, W2), and logs the three change
   notices with timestamps (W6).
2. **Identity and kind.** `mac` stays the primary key; `device` matches
   the adapter alias that `cuttle interfaces` shows, with the warning that
   users can rename it. Kind comes from `PhysicalMediumType` (802.11 →
   `wifi`, WirelessWan → `cellular`, 802.3 → `wired`), then `IfType`, with
   adapters without the hardware and connector flags as `other`.
3. **Online state.** `OperStatus` up, a usable unicast address, and a
   default route on the interface in `GetIpForwardTable2` that
   `DisableDefaultRoutes` does not disable. "Primary" becomes the lowest
   effective metric for the family.
4. **Notices.** `NotifyIpInterfaceChange`,
   `NotifyUnicastIpAddressChange`, and `NotifyRouteChange2`, each
   registered once per process with `windows.NewCallback` and fanned out
   to watchers, because callbacks are never freed; the 200 ms debounce and
   the 30 s safety re-read stay.
5. **Bound dials.** `IP_UNICAST_IF` (index in network byte order) and
   `IPV6_UNICAST_IF` (host order), after checking that the interface holds
   a default route of the family, so cuttle's table rather than an
   undocumented error decides the no-route case. The "only these
   interfaces" promise of [0008 D6][d8-6] is made only if W1 shows strict
   egress; otherwise the record adds a source-address bind under the
   strong host model and states what remains.
6. **Failover errors.** The D3 table, plus whatever W2 shows for a
   vanished index at `setsockopt`.
7. **`bind_private`.** The route query through `GetBestRoute2` (OS-9).
   `failover_private` also needs the interface index of the route that
   `GetBestRoute2` returns, which its row carries (`InterfaceIndex`), and
   evidence that a socket bound to an interface takes that interface's
   specific routes, as
   [0012 B1](0012-private-route-failover-and-rechecks.md#binding-semantics-this-record-relies-on)
   says for macOS
   ([0012 D14](0012-private-route-failover-and-rechecks.md#d14-windows)).
8. **DNS per interface** becomes possible without cgo through
   `DnsQueryEx` with an interface index, which macOS lacks.

## Interfaces

```go
// internal/sysx

// Platform describes the target where behavior differs (D2).
type Platform struct {
	GOOS               string // "darwin" or "windows"
	InterfaceSelection bool   // false on windows (D9)
	HostNoun           string // "this Mac" or "this PC"
}

var Darwin, Windows Platform // fixed values for tests
func Host() Platform         // the running platform
// OrHost is Host() for the zero Platform, which every function that takes
// a Platform reads as the running platform (TASK-0038, OI-0006 AN-R2;
// TASK-0039, AO-R2).
func (p Platform) OrHost() Platform

func Umask077()                       // darwin: syscall.Umask(0o077); windows: nothing
var NoFollow, NonBlock int            // open flags for the .bak check (D5), constant per OS
func IsLinkError(err error) bool      // darwin: ELOOP; windows: false
func OpenFileLimit() (uint64, bool)   // darwin: RLIMIT_NOFILE; windows: 0, false

// OpenPrivate opens or creates path with os.OpenFile's flags; a file it
// creates is owner-only: mode 0600 under the umask, or the file DACL (D5).
func OpenPrivate(path string, flag int) (*os.File, error)
func MkdirAllPrivate(dir string) error // missing directories get 0700 or the directory DACL
func MakePrivate(path string) error     // statistics files: darwin drops group and other bits; windows sets the file DACL
func Replace(from, to string) error     // D6
func SyncDir(dir string) error          // D6
func CrashOutput(path string) error     // windows: debug.SetCrashOutput; darwin: nil
// WatchProcess opens a watch on pid before the stop request, so a reused
// PID is never mistaken for the instance (D8): OpenProcess(SYNCHRONIZE)
// on windows, a kqueue EVFILT_PROC NOTE_EXIT event on darwin.
func WatchProcess(pid int) (ProcessWatch, error)
type ProcessWatch interface {
	Wait(timeout time.Duration) error // nil after the exit; ErrStillRunning at the timeout
	Close() error
}
// Landed in M5.3 (TASK-0035): the decisions are untagged, with the
// system calls injected.
var ErrStillRunning error
type handleWatch struct{ h; wait; close }      // the Windows watch's results
func openHandleWatch(pid int, h uintptr, wait, close) (*handleWatch, error) // refuses a signaled handle (TASK-0049)
func waitMillis(d time.Duration) uint32       // rounds up, below INFINITE
type winOpen struct{ create; open; security; close; user; name } // OpenPrivate's sequence (D5, AK-R2)
func ownerRefusal(si SecurityInfo, user, path string, name func(string) string) error
func crashOutputFor(p Platform, path string, open func(string, int) (*os.File, error), set func(*os.File) error) error

// Rule is one of the D5 checks.
type Rule int

const (
	NoForeignWrite Rule = iota
	OwnerOnly
	PrivateDir
	TrustedOwner
)

// CheckFile and CheckPath return the zero Problem when the file passes
// rule (D5). Landed in M5.1 (TASK-0032): a Problem has a Kind; callers
// word the darwin kinds (Writable, WrongMode, ForeignOwner, ...) as before
// the seam and refuse every other kind with its String(), and
// PlatformProblem carries the platform's wording in Text, which the M5.1
// Windows stub sets to "file security checks are not implemented on
// Windows yet". CheckFileFor and CheckPathFor take the Platform whose
// decision applies, for tests of the callers.
type Problem struct {
	Kind ProblemKind
	Mode fs.FileMode // darwin: the permission bits
	UID  int         // darwin: the owner
	Text string      // PlatformProblem
}
func CheckFile(f *os.File, rule Rule) (Problem, error)
func CheckPath(path string, rule Rule) (Problem, error)
func CheckFileFor(p Platform, f *os.File, rule Rule) (Problem, error)
func CheckPathFor(p Platform, path string, rule Rule) (Problem, error)

// Portable form of a Windows security descriptor, and the pure check.
type ACE struct {
	Type, Flags uint8
	Mask        uint32
	SID         string // "S-1-5-…"
}
type SecurityInfo struct {
	Owner         string
	DACL          []ACE
	NullDACL      bool
	Dir, Reparse  bool
}
// Landed in M5.2 (TASK-0033): checkSecurity returns a finding, which
// finding.problem words with the path and an account-name lookup.
func checkSecurity(si SecurityInfo, user string, rule Rule) finding
func (f finding) problem(path, user string, dir bool, name func(sid string) string) Problem
func privateSDDL(user string, dir bool) string
func followLinks(rule Rule) bool                // false only for PrivateDir
const WindowsOnly = "Windows file security can be read only on Windows" // the Windows decision on another host
var ErrUntrustedOwner error                     // OpenPrivate and MakePrivate on Windows: an existing file's owner outside T
func openSpecFor(flag int) (openSpec, error)    // the CreateFile access and mode of OpenPrivate's flags
type replacer struct{ rename; now; sleep }      // Replace's calls, injected by TestReplaceRetry
func syncDirFor(p Platform, dir string) error

// internal/netx

type ErrClass uint8 // D3: ErrClassOther, ErrClassRefused, ErrClassReset, …
func ErrorClass(err error) ErrClass
func ErrorClassFor(err error, p sysx.Platform) ErrClass
func errorClass(err error, table []errnoEntry) ErrClass
var darwinErrnos, winsockErrnos []errnoEntry // ordered {errno, class} literals
func IsTimeout(err error) bool // net.Error.Timeout(), or class timed_out
func PlatformErrno(c ErrClass) syscall.Errno // for internal/testenv
var ErrBindUnsupported = errors.New("interface binding is not available on this platform")

// internal/paths

func ResolveFor(lookupEnv func(string) (string, bool), p sysx.Platform) (Paths, error)

// internal/config

// ParseFor, LoadFor, and DocOfFor validate with platform p's decision;
// Parse, Load, and DocOf use sysx.Host() (D9). Landed in M5.4
// (TASK-0036), with the D9 message as InterfacesUnavailable. The zero
// Platform is sysx.Host() here too since TASK-0038.
const InterfacesUnavailable = "is not available on Windows: interface selection works only on macOS"
func ParseFor(data []byte, file string, p sysx.Platform) (*Config, *Report)
func LoadFor(path string, p sysx.Platform) (*Config, *Report, error)
func DocOfFor(data []byte, file string, p sysx.Platform) (*Doc, *Config, *Report)
// The starter file with p.HostNoun in place of "this Mac" (D9).
func StarterFor(p sysx.Platform) ([]byte, error)
func StarterTemplateFor(p sysx.Platform) string
func EnsureStarterFor(path string, p sysx.Platform) (bool, error)

// internal/control

// Listen creates the directory with MkdirAllPrivate, checks it, and on
// Windows logs the removal of a stale entry to log and does not chmod the
// socket (D7, landed in M5.2).
func Listen(path string, log *slog.Logger) (net.Listener, error)
func staleSocket(p sysx.Platform, mode fs.FileMode) bool // H11

// internal/stats

// DirWarning is the Windows warning for a statistics directory that
// fails PrivateDir; "" on darwin (D5, landed in M5.2).
func DirWarning(path string) string

// Server: POST /v1/stop answers 202 {"pid":…, "stopping":true} and then
// calls Options.Stop once (D8). Landed in M5.3 (TASK-0035) as a method of
// Service, which the server calls at most once, after it has flushed the
// 202.
type StopResult struct{ PID int; Stopping bool }
func (c *Client) Stop(ctx context.Context) (pid int, err error)

// cmd/cuttle

func drainBudget(goos string, cause stopCause) budget // D8
// Landed in M5.3 (TASK-0035): causeTerminate, causeInterrupt, and
// causeStopRequest; budget{exchanges, handlers, stats}.
// Landed in M5.4 (TASK-0036): run with platform p's validation, starter
// file, and interface commands, for tests on macOS; and the interface
// source that serve gives the proxy, nil where p has no interface
// selection (D9).
func runFor(p sysx.Platform, args []string, lookup env, stdout, stderr io.Writer) int
func interfaceSourceFor(p sysx.Platform, injected iface.Source, log *slog.Logger) iface.Source

// internal/admin, M5.4 (TASK-0036)

// Options.Platform is the platform whose validation and wording the
// pages use; the zero value means sysx.Host() (D9). The templates read it
// through hostNoun, host, and interfaceSelection, and since TASK-0038
// through reviewKey and passwordRule.
type Options struct{ Platform sysx.Platform /* … */ }

// internal/proxy, M5.3 (TASK-0035)

func (p *Proxy) ShutdownWithin(ctx context.Context, handlers time.Duration) error

// internal/logx, M5.3 (TASK-0035): the rename and open of the rotation,
// injected by TestRotateClosesFirst.
func openWith(path string, maxBytes int64, keep int, rename, openFile) (*Writer, error)

// M5.7 (TASK-0039)

// internal/stats: the SQLite URI of the database; on Windows file:///C:/…,
// without which SQLite read the drive as the URI's authority.
func dsnFor(path string, q url.Values, windows bool) string

// internal/testenv: the Windows forms and skips of the tests (D14). Each
// does the darwin step on darwin: a 0700 directory under /tmp, chmod, and
// the mode checks; on Windows the directory DACL under %TEMP%, icacls
// grants to Everyone (write) and Users (read) and their removal, and the
// OwnerOnly and PrivateDir rules.
func RuntimeDir(t testing.TB) string
func SkipOnWindows(t testing.TB, reason string)
const NoDirSyncFailure, UnixModes string // shared skip reasons
func LetOthersWrite(t testing.TB, path string, mode fs.FileMode) string
func LetOthersRead(t testing.TB, path string, mode fs.FileMode)
func MakePrivateAgain(t testing.TB, path string)
func CheckPrivateFile(t testing.TB, path string) bool
func CheckPrivateDir(t testing.TB, dir string) bool

// tools/testsummary: runs go test -json and prints the failures, the
// totals, and the skip list with reasons (D14).

// tools/release, M5.6 (TASK-0040): package main, standard library only,
// with the subcommands build, verify, notes, check-assets, and release.
const pinnedGo = "go1.27.5" // the only pin of the toolchain; the workflows and the asset check read it
func build(o buildOpts) error // the assets of a clean HEAD at the tag, or a snapshot
func verifyBinary(path string, e expect) error
func checkInfo(bi *debug.BuildInfo, e expect) []string
func writeZip(w io.Writer, entries []entry, mtime time.Time) error
func sums(digests map[string]string) []byte // SHA256SUMS
func releaseNotes(changelog []byte, version string) ([]byte, error)
func checkAssets(dir, version string, notes bool, digests map[string]string, out string) error
func selectRelease(all []ghRelease, tag string, draft bool) (ghRelease, error)
```

The names are a guide for the implementer; the behavior is what the
decisions and criteria fix.

## Failure behavior

| Situation | Behavior |
| --- | --- |
| The process token's user cannot be read | Every command that checks files fails at start with the error |
| A security descriptor cannot be read | The check fails with the error; for the configuration, `cuttle serve` and `cuttle check` exit 1 |
| A file fails its D5 rule | As the mode check does today: the configuration stops `serve` and fails `check`; the password keeps login disabled; a socket directory leaves `serve` without the control socket and makes the commands exit 1 |
| `sysx.Replace` keeps failing with a sharing violation | After 2 s the save fails, the target keeps its old content, and the temporary file is removed |
| A log rename fails | The writer keeps appending and counts the failure ([0006 D7][d6-7]) |
| The socket path is too long, or AF_UNIX refuses it | `cuttle serve` runs without the control socket; `cuttle stop` cannot reach it, and the guide gives `XDG_RUNTIME_DIR` as the fix |
| `cuttle stop` times out | It exits 1 with the PID; the instance continues its drain or keeps running |
| Console close | The 4 s drain; Windows ends the process at 5 s |
| Logoff, shutdown, End | Terminated without a drain; at most 10 s of statistics lost; the next start replaces the stale socket |
| A configuration with interface keys on Windows | Validation error at each key; the running configuration stays on reload |
| A release workflow job fails | No release, or no draft; nothing is published. A workflow defect is fixed on `main` and dispatched again for the same tag; a defect in the tagged tree ships as the next patch version (D13) |
| A release for the tag exists already, a draft included | The release job fails and changes nothing |
| The release asset check fails | The draft stays unpublished; the cause decides between a new dispatch and the next patch version, as for a failed job |
| The binary scan finds a new match | The D13 triage: a leak stops the release; public code or binary noise needs the user's acceptance before publication, and the accepted text goes only into `.env`, while tracked records name a generic description, the module, and a count |
| A scan input is missing, unreadable, or empty, or a scan command fails | Exit 2 with no pass line; the release waits until the check runs to the end |
| Part A fails on a published release | The release stays published and is never deleted or rebuilt; the failure becomes findings of the task that owns the code, and the fix ships as the next patch version, tested the same way (D15) |
| An existing statistics, log, or crash file has an owner outside T | Refused: statistics `unavailable`, `cuttle serve` stops at start for the log, no crash output for `crash.log` (D5) |

## Acceptance criteria

T0 and T1 run on macOS with the [0007](0007-test-environment-and-gates.md)
mocks unless marked otherwise.

| ID | Criterion | Check |
| --- | --- | --- |
| H1 | `GOOS=windows` builds and `go vet` pass for amd64 and arm64 with `CGO_ENABLED=0`; the Windows `cmd/cuttle` links neither `internal/testenv` nor any `golang.org/x/net/` package, and none of its packages has cgo files. | T0 gate (D14) |
| H2 | For every darwin errno and every Winsock code of D3, wrapped as `*net.OpError` around `os.NewSyscallError("connectex", …)`, `errorClass` gives the D3 class with each table; `IsFailover`, `isStale`, `errReason`, the plan's `refused` result, the forwarding switch, and `isConnClosed` give, for each Winsock code, the answer they give today for its darwin errno; `10061` reads `connection refused` and does not fail over; `ERROR_NETNAME_DELETED` (64) is a reset; an unknown errno and an error without one are `other`. A darwin test checks the darwin literals against `syscall`. The existing failover and forwarding tests pass unchanged. | T0 `TestErrorClasses`, `TestErrnoTablesDarwin`; T1 existing suite |
| H3 | With the Windows platform and Windows-style values: `LOCALAPPDATA` alone gives the five D4 paths and sources; each absolute `XDG_CONFIG_HOME`, `XDG_DATA_HOME`, and `XDG_STATE_HOME` value is used, and an empty or relative one falls back with its source; `HOME` is ignored; a missing or relative `LOCALAPPDATA` fails with its name; an unset, empty, or relative `XDG_RUNTIME_DIR` falls back to `LOCALAPPDATA` with its source; a set one with a 107-byte socket path is used, and one with a 108-byte path, a missing one, or one that fails `PrivateDir` (injected) gives no control socket, with the reason in the source and an error naming `XDG_RUNTIME_DIR`, never the `LOCALAPPDATA` socket. The darwin results match P1. | T0 `TestPathsWindows`, `TestPaths` |
| H4 | `checkSecurity` passes a protected DACL of the user, SYSTEM, and Administrators, an inherited DACL of the same principals, an empty DACL, an owner of Administrators or SYSTEM, a deny entry for Everyone, and read-attributes, read-control, and synchronize for Everyone under `OwnerOnly`; it refuses, naming the SID and an `icacls` fix, write for Everyone, modify for Authenticated Users, `GENERIC_ALL`, `GENERIC_WRITE`, `WRITE_DAC` alone, and `DELETE` alone under `NoForeignWrite`; read and execute for Users under `OwnerOnly` but not under `NoForeignWrite`; an inherit-only write entry for Everyone on a directory under `PrivateDir` but not on a file; a null DACL; another user as owner; an unknown entry type; and a reparse point under `PrivateDir`; under `TrustedOwner` it passes an owner in T and refuses another account's. `privateSDDL` gives the two D5 strings. | T0 `TestCheckSecurity`, `TestPrivateSDDL` |
| H5 | On Windows, a file and a directory made by `OpenPrivate` and `MkdirAllPrivate` read back with the D5 DACLs and pass their rules, and a Winsock and errno literal test passes. | Windows CI (D14) `TestPrivateFilesWindows`, `TestErrnoTablesWindows`; otherwise the checklist's W7 |
| H6 | `Replace` with an injected rename and clock retries errors 5 and 32 until success within 2 s, does not retry other errors, and returns the last error after 2 s; the darwin form calls `os.Rename` once. `SyncDir` on the Windows flavor returns nil. | T0 `TestReplaceRetry` |
| H7 | With an injected open and rename that refuse to rename an open file, as Windows does, rotation at a 64 KiB threshold keeps exactly five rotated files and loses no line; a refused rename leaves the writer appending to the current file with one counted failure. P6 passes unchanged. | T0 `TestRotateClosesFirst`; T1 `TestLogRotation` |
| H8 | The built binary, with an open tunnel and an in-flight 2 s plain-HTTP response, gets `cuttle stop`: the response completes, the tunnel closes with outcome `shutdown`, the log has `msg=stopping cause=stop_request` and then `msg=stopped`, the service exits 0 within 8 s, and `cuttle stop` prints `stopped (pid N)` after the exit and exits 0. A second `cuttle stop` exits 1 naming the socket path; with a 0755 socket directory it exits 1 before dialing. | T1 `TestStopCommand` |
| H9 | `POST /v1/stop` answers `202` with the PID before the stop callback runs, calls it once for two requests, and `GET` gets `405`. | T0 `TestControlStop` |
| H10 | `drainBudget` gives 5 s, 1 s, and 1 s for darwin `SIGTERM` and `SIGINT`, for any stop request, and for Windows `SIGINT`, and 2.5 s, 0.5 s, and 1 s for Windows `SIGTERM`. | T0 `TestDrainBudget` |
| H11 | On the Windows flavor, an entry at the socket path that refuses connections is stale whether or not its mode is `ModeSocket`, and a directory, a symbolic link, or a junction is not; on darwin only a socket is stale. | T0 `TestStaleSocketRule` |
| H12 | With the Windows platform, each `[[interface]]` table, `proxy.interfaces`, a rule's and an upstream's `interfaces` (and `bind_private` once design 0010's stage D has landed) fails with the D9 message at its key path and line, with no MAC or device message; `interface_attempt_timeout` and `interface_demotion` pass; the starter file passes `cuttle check`; and a file without those keys gives the same result on both platforms. | T0 `TestConfigInterfacesUnavailable` |
| H13 | With the Windows platform, `cuttle interfaces` with no flag, `--json`, `--all`, and `--watch` exits 1 with the D9 message and empty stdout, and an unknown flag exits 2; `cuttle explain` prints `system routing`; the status text prints `open files  n/a` for a zero `rlimit_nofile`. | T0 `TestInterfacesUnavailable`, `TestStatusTextWindows` |
| H14 | With the Windows platform, the admin navigation has no Interfaces entry, `/interfaces` and `/interfaces/new` answer `200` with the D9 panel, the rule, upstream, and proxy forms render no interface field, a rule saved from its form has no `interfaces` key, the domains page has no interface filter, and the pages say `this PC` where macOS says `this Mac`. The admin check renders the panel at 1280 and 390 px in both appearances without sideways scrolling or console errors. | T1 `TestAdminWindowsPlatform`; T2 `TestAdminScreensSettings` via `scripts/admin-check` |
| H15 | `tools/release` writes zips whose entries are exactly `cuttle.exe`, `LICENSE`, and `README.txt` in that order with the commit time; two runs on the same inputs give identical bytes; `SHA256SUMS` lists both zips, sorted; `notes` extracts a sample changelog's section, rewrites relative links to the tag, appends the Windows paragraph, and fails for a missing version. | T0 `TestReleaseZip`, `TestReleaseNotes` |
| H16 | `tools/release verify` accepts binaries that `build` made at a clean tagged `HEAD` and refuses ones whose `Main.Version` is not the tag, among them a build made before the tag, which carries a pseudo-version; ones built from a dirty tree (`+dirty`, `vcs.modified=true`), without `-trimpath`, with cgo, or for the other architecture. `build` refuses an output directory inside the checkout. `scripts/release-asset-check --dir` passes on assets that `build` made and fails on a planted pattern match in `README.txt`, an extra asset, a wrong `SHA256SUMS` line, an extra zip entry, and a binary with a planted matching string that the baseline lacks; `--published` with a `SHA256SUMS` other than the assets' fails. The D13 binary scan exits 1 for a new text and for an accepted text that occurs in the tree, 0 when every new text is accepted and outside the tree, and 2 for a missing, unreadable, or empty input, an empty or invalid pattern, an unclean tree, a failing baseline build, and scratch copies whose first-pass or `-o` `grep` call is replaced by a command that exits 2; no run that exits 2 prints a pass line. | T1 `TestReleaseVerify`, `TestReleaseAssetCheck` |
| H17 | After the workflow lands, a `dry_run` dispatch on `main` passes build and smoke on `windows-2025` and `windows-11-arm`, smoke including the refused `S-1-5-11` grant and `stats` `enabled`. At each release, the release job refuses a tag that already has a release, the draft holds exactly the three assets with attestations, the asset check passes on the draft, and after publication it passes with the draft's kept `SHA256SUMS`. | Post-landing and at each release (D13) |
| H18 | Windows CI: `go test -short ./...` passes on both runners, and every skipped test names its reason. | Post-landing (D14) |
| H19 | Part A of the Windows checklist passes on at least one Windows 11 machine as a standard user, on the zips of a published release, with the results in the compatibility matrix. | T2, manual, outside tester (D15) |
| H20 | On the M5.1 candidate, the orchestrator runs the D13 binary scan on `GOOS=windows` builds for both architectures, made with `-trimpath -ldflags='-s -w'`, with the `.env` patterns and a clean worktree at the candidate, and records its exit status and distinct-text counts and, for each new text, only its triage case, a generic description, its module or `GOROOT` package, and a count, never the text or the pattern; accepted texts go into `CUTTLE_RELEASE_ACCEPTED_TEXTS` in `.env`. The method is thus proven before a release depends on it. | M5.1, manual, orchestrator |

## Implementation split

Each stage is one task with one producer, lands on its own, and keeps
macOS behavior, which the full T0 and T1 show. Windows builds before M5.6
are not released.

| Stage | Contents | Criteria | Gates |
| --- | --- | --- | --- |
| M5.1 — Windows build and seams | `internal/sysx` with umask, flags, open-file limit, and `Platform`; the owner and mode checks behind `sysx`, with fail-closed Windows stubs (D2); the D3 error classes and their callers; the D4 paths; the bind, interface-source, and (if stage D of 0010 has landed) route stubs; test files tagged or made portable; `tools/mockenv` darwin-only; the T0 additions in `scripts/gate` and the README; the early binary scan | H1, H2, H3, H20 | T0, T1 |
| M5.2 — File security and the control socket | Private creation and the four rules (D5) for the configuration, password, `.bak`, socket directory, `XDG_RUNTIME_DIR`, and the existing statistics, log, and crash files; `Replace`, `SyncDir` (D6); the Windows control socket rules (D7) | H4, H5 (if CI exists), H6, H11 | T0, T1 |
| M5.3 — Stop request and shutdown | `POST /v1/stop`, `cuttle stop`, `WatchProcess`, the drain budgets, rotation that closes first, crash output (D6, D8) | H7, H8, H9, H10 | T0, T1 |
| M5.4 — Interface selection unavailable and wording | Validation, with `bind_private` if stage D of 0010 has landed; `cuttle interfaces`, status and explain, the admin UI, `HostNoun`, the starter's block (D9) | H12, H13, H14 | T0, T1, T2 admin check |
| M5.5 — Windows guide | `docs/WINDOWS.md` from D10–D12, the README's Windows install section, the changelog | Review against D10–D12 | none (docs) |
| M5.6 — Release tooling | `tools/release`, `windows-release.yml`, `scripts/release-asset-check` with the binary scan, the release procedure in 0006 D8 and AGENTS.md (D13); one `dry_run` dispatch on `main` after landing | H15, H16, H17 (dry run) | T0, T1; post-landing dry run |
| M5.7 — Windows CI (Q2) | `windows-test.yml`, Windows forms or skips of Unix-only tests (D14) | H5, H18 | Post-landing |

M5.1 starts after TASK-0029, stage A of design 0010, has landed,
because both change `internal/netx` and `internal/config`. M5.1 comes
first in M5. M5.2 and M5.4 depend only on it and may run in parallel
worktrees, since their files barely overlap. M5.3 follows M5.2,
whose `OpenPrivate` and `CheckPath` it uses for the crash file and the
client's directory check. M5.5 follows M5.3 and M5.4, whose commands it
documents, and M5.6 follows M5.5, whose guide the zip's `README.txt`
links. M5.7 follows M5.3 and M5.4. Against design 0010's stage D,
whichever of stage D and M5.1 lands second adds the Windows stub of its
route seam (D2), and whichever of stage D and M5.4 lands second adds
`bind_private` to the D9 refusal. The milestone closes as D15 says.

## Assumptions

Each is checked by the [Windows checklist](../WINDOWS_CHECKLIST.md) or
at the first release.

| ID | Assumption | Smallest check |
| --- | --- | --- |
| V1 | New directories and files under `%LOCALAPPDATA%` and the user profile inherit entries only for the user, SYSTEM, and Administrators, so a directory that the user made there passes `PrivateDir`. | W7 |
| V2 | Files that an elevated administrator creates are owned by that user or by Administrators. | W7 |
| V3 | The socket file takes the private directory's inheritable entries, and another standard user cannot connect to it. | W8 |
| V4 | AF_UNIX accepts a socket path under a profile with non-ASCII characters, and SQLite opens a statistics path there. | W8, optional step |
| V5 | Notepad does not keep the configuration open, so a save from the admin UI succeeds while Notepad shows the file; a program that holds it without delete sharing makes the save fail after 2 s. | W9 |
| V6 | `MOVEFILE_WRITE_THROUGH` renames succeed on NTFS for the configuration and the password file. | W9, W10 |
| V7 | A standard user can register the interactive logon task of D11 with a logon trigger for their own account, and Task Scheduler restarts it after a non-zero exit within its restart settings. | W11 |
| V8 | A standard user can register the S4U variant, which shows no window, has `LOCALAPPDATA`, and whose control socket the interactive session reaches. | W11 |
| V9 | Loopback listeners raise no firewall prompt. | W12 |
| V10 | A refused remote connect ends with `WSAECONNREFUSED` after about 1–2 s. | W4 |
| V11 | `modernc.org/sqlite` works on windows/arm64, which runs its amd64 transpilation. | Checklist A11 on Arm64 |
| V12 | The password prompt works in Windows Terminal, PowerShell, and `cmd.exe`; terminals without a console, such as Git Bash's, need `--stdin`. | W14 |
| V13 | A `cuttle.exe` built locally at the tag with the Go that the tag pins, the `go` on `PATH` or the official toolchain module that `scripts/go-toolchain` fetches, is byte-identical to the workflow's build with the official release of that Go. An observation only: it gates nothing, because the tested binary is the published one by identity (D15). | Every release, asset check step 7, recorded |
| V14 | After a console window closes, the 4 s drain finishes and `msg=stopped` is logged before Windows ends the process. | Checklist A16 |
| V15 | A name without address records fails with `WSANO_DATA`, so it is a lookup error rather than "not found" (inference from the Go source). | W15 notes, optional |
| V16 | For a tag's push, the attestation's source ref is `refs/tags/vX.Y.Z` and its source digest the tagged commit, also for an annotated tag, as the asset check's step 8 requires; a dispatch on `main` names `refs/heads/main`. | The asset check of the first release's draft (H17) |

## Changes to other records

Applied by the stage that lands each change, so that accepted records
describe landed behavior; this commit adds only the pointers to this
record in 0006, 0007, and 0008, and the roadmap proposal.

- **0002:** D1 module table (`golang.org/x/sys` direct, for
  `x/sys/windows`) and package table (`internal/sysx`, `tools/release`);
  Context (Windows clients).
- **0003:** D9 (the Windows firewall, D11); D12 (no `RLIMIT_NOFILE` on
  Windows).
- **0004:** D4 (the D9 errors); D6 (`SIGHUP` on macOS only); D7 (the D6
  replace and directory sync).
- **0005:** D6 (`OwnerOnly` on Windows); D4 (statistics files' DACL).
- **0006:** D1 (the D4 table); D2 (D5); D3 (`cuttle stop`, and
  `cuttle interfaces` on Windows); D4 (`POST /v1/stop`, D7); D5 (no umask
  and the crash file on Windows); D6 (the stop request and budgets); D7
  (rotation that closes first, `crash.log`); D8 and the release procedure
  (D13); acceptance (pointers to H8 and H17).
- **0007:** D1 (the Windows CI layer, if built); D6 (the outside
  tester's sandbox); D7 (the T0 additions, D14); E2 (the Windows
  dependency checks).
- **0008:** D1 (macOS only; Windows refuses, D9); D16 (the Windows
  stubs); Consequences.
- **0009:** D2 and D3 (no Interfaces entry and the panel on Windows);
  `HostNoun` in the screens' wording.
- **[0010][d10]:** its [OS-specific points][d10-os] answered by D10,
  `bind_private` refused on Windows, and the Windows stub of the stage D
  route seam.
- **AGENTS.md** "Checkout and landing": releases are drafts made only by
  `windows-release.yml`, published after `scripts/release-asset-check`
  passes and with the user's approval, and tested by the outside tester
  after publication when D15 asks for it; agents never upload or
  replace assets, never delete a published release, and delete a draft
  only by the approved step of D13.
- **`.env.example`** (M5.1): `CUTTLE_RELEASE_ACCEPTED_TEXTS`, the texts
  that the binary scan's triage accepted, with a placeholder (D13).
- **Repository settings** (the user, before the first Windows release):
  the default workflow permission set to read, and immutable releases
  (Q4).
- **README.md:** Windows install and limits, pointing to the guide; the
  gate's Windows commands under Development.
- **GLOSSARY:** "Outside tester", "Stop request", "Private DACL", and
  "Release assets".
- **COMPATIBILITY.md:** a Windows section at M5 close.

## Questions for the user

The user answered all four on 2026-11-28: option (b) for Q1, as D15
describes; yes to Q2, so M5.7 is built; no macOS binaries (Q3); and yes
to Q4, so immutable releases are enabled before the first Windows
release. The questions are kept as asked. On 2026-12-15 the user changed
the timing of Q1's option (b): a release is published without waiting
for Part A, which the tester runs on its published zips (D15).

- **Q1. How should the first Windows release be tested?** Go stamps the
  release version into the binary from the tag, so a binary built before
  the tag is not the release (D13). Three ways:
  - **(a)** Tag the commit locally without pushing, build the zips with
    the official Go 1.27.4 toolchain, record their hashes, and have the
    tester test them; then push the tag and require the workflow's zips
    to have the recorded hashes. Nothing is public before the test, but
    the gate rests on the workflow reproducing a local build bit for bit
    (V13), which no release has shown yet.
  - **(b)** Push the tag, let the workflow build the draft, have the
    tester test the draft's zips, and publish the draft after Part A
    passes. The tested binary is the published one by identity. The
    cost: a public tag `vX.Y.Z` exists before the Windows test passes,
    and a failure costs that version its Windows assets, because the fix
    ships as the next patch version. The pushed tag's source also stays
    available for good: once anyone fetches that version through the Go
    module proxy, the proxy keeps it, and the next version's `go.mod` can
    only `retract` it.
  - **(c)** Publish first and test afterwards. Users can download
    binaries that nobody has yet started on Windows as a standard user.

  Recommendation: (b), as D15 describes.
- **Q2. Build the optional Windows CI job (M5.7)?** The release
  workflow's smoke job already runs cuttle on `windows-2025` and
  `windows-11-arm` at every tag, so the CI job adds only `go test -short`
  on both runners after every approved push to `main`. That catches
  defects in the Windows logic between releases, before a tag exists.
  Public repositories run it at no cost; its cost is the work of making
  the unit tests portable. Recommendation: yes.
- **Q3. Attach macOS binaries to the release?** Recommendation: no
  (D13).
- **Q4. Enable GitHub's immutable releases on `neutrospec/cuttle`?** A
  published release's assets and its tag can then be neither changed nor
  deleted, so a published Windows zip stays the attested and tested one.
  Drafts stay editable and deletable, which the release procedure needs.
  It applies only to releases published after it is enabled, and it
  supplements the workflow's own existing-release checks rather than
  replacing them. Recommendation: yes, before the first Windows release.

## Consequences

- Windows users download two zips per release and run cuttle from a
  console or a per-user logon task; there is no installer and no service.
- The Windows build routes, chains, and serves the admin UI and
  statistics like the macOS build, without interface selection.
- Every macOS release also publishes Windows assets after a check that
  the user approves; a release now has two independent outward steps, the
  tap's and the draft's.
- A release and its Windows zips are public before the outside tester's
  Windows test runs, and a Windows defect that Part A finds stays in
  that published version: the fix ships as the next patch version. A
  defect in the tagged tree that the smoke job or the asset check finds
  costs that version its Windows assets (D13, D15).
- Windows defects surface after landing, through the smoke job, the
  CI job, and the outside tester; the macOS gates only show that
  cuttle builds for Windows and that its Windows decisions are right in
  isolation.
- Unsigned binaries do not run where Smart App Control is on.
- On Windows, names may reach every connected network's resolver, and a
  logoff ends cuttle without a drain.
- `cuttle stop` gives macOS a portable stop as well, and T1 tests the
  stop path that Windows relies on.

## Alternatives considered

- **A Windows service through `x/sys/windows/svc`.** It would give a stop
  control and a shutdown budget, but needs an administrator to install,
  runs in another profile, and is the system-wide installation that the
  roadmap excludes on macOS; and the scope excludes service registration
  code.
- **`cuttle service install`, writing the logon task.** Less typing for
  users, but it is service registration code, which the scope excludes;
  the guide's PowerShell does the same.
- **A named pipe for the control endpoint.** It works on every Windows
  version and has a clearer access model, but needs a new listener and
  transport, while AF_UNIX keeps the HTTP server on a `net.Listener`. It
  is the fallback if W8 fails (D7).
- **Roaming AppData, or `os.UserConfigDir`.** The configuration is
  machine-specific, and reading `LOCALAPPDATA` through the injected
  environment keeps the resolution testable, as [0006 D1][d6-1] keeps it
  for XDG.
- **Keeping the mode checks.** Windows reports `0666` for every file, so
  every check would refuse everything or nothing.
- **Refusing files owned by Administrators.** An elevated `cuttle init`
  would leave files that the standard user's next run refuses.
- **`ReplaceFile` for atomic writes.** It keeps the replaced file's DACL,
  so a loose ACL would survive a save, and `x/sys/windows` does not wrap
  it.
- **`os.Root` and `Root.Rename` with POSIX semantics.** It tolerates
  readers that share delete access, but its behavior against readers that
  do not is undocumented, and it would change every file path in cuttle;
  close-first rotation and the retried replace cover the known cases.
- **No SYN retransmission after a refusal** (`SIO_TCP_INITIAL_RTO`). It
  would answer refusals at once, but one lost SYN would fail a healthy
  connect (D3).
- **`SO_EXCLUSIVEADDRUSE` on listeners.** It guards a port against a
  second socket bound with `SO_REUSEADDR`; research 0004 did not settle
  whether another account can do that, nor how the option interacts with
  quick restarts. Left for the later Windows review.
- **Go's own resolver (`PreferGo`).** It skips the NRPT and adapters
  without a gateway (D10).
- **A local build uploaded with `gh release`** (D13, B).
- **Testing a build made before the tag, or at a local tag, and comparing
  hashes later** (Q1, option (a)). It keeps the tag private until the
  test passes, but a build before the tag carries another `Main.Version`
  than the release, and at a local tag the gate would rest on bit-for-bit
  reproduction across toolchains (V13), which no release has shown.
- **A GUI-subsystem binary (`-H windowsgui`)** to avoid the console
  window. It has no standard handles, so the CLI could not print.
- **The Event Log.** Registering a source needs an administrator; cuttle's
  own log carries over.
- **Scoop, WinGet, or MSI now; signing.** The user chose release assets
  only, unsigned.

[agents]: ../../AGENTS.md#work-loop
[d2-1]: 0002-proxy-core-and-routing.md#d1-toolchain-dependencies-and-layout
[d3-9]: 0003-upstream-chaining-and-exposure.md#d9-listeners
[d3-11]: 0003-upstream-chaining-and-exposure.md#d11-destination-address-policy-for-direct-routes
[d3-12]: 0003-upstream-chaining-and-exposure.md#d12-connection-limits
[d4-6]: 0004-configuration-and-reload.md#d6-reload
[d4-7]: 0004-configuration-and-reload.md#d7-atomic-write
[d5-4]: 0005-statistics-and-admin.md#d4-write-path
[d5-6]: 0005-statistics-and-admin.md#d6-password
[d6-1]: 0006-packaging-paths-and-lifecycle.md#d1-paths
[d6-2]: 0006-packaging-paths-and-lifecycle.md#d2-permissions
[d6-3]: 0006-packaging-paths-and-lifecycle.md#d3-command-line
[d6-4]: 0006-packaging-paths-and-lifecycle.md#d4-control-socket
[d6-5]: 0006-packaging-paths-and-lifecycle.md#d5-first-run
[d6-6]: 0006-packaging-paths-and-lifecycle.md#d6-signals-and-shutdown
[d6-7]: 0006-packaging-paths-and-lifecycle.md#d7-logging-and-rotation
[d6-8]: 0006-packaging-paths-and-lifecycle.md#d8-tap-and-formula
[d6-rp]: 0006-packaging-paths-and-lifecycle.md#release-procedure
[d7-7]: 0007-test-environment-and-gates.md#d7-gates
[d8-6]: 0008-interface-selection.md#d6-interface-lists
[d8-8]: 0008-interface-selection.md#d8-failover
[d8-16]: 0008-interface-selection.md#d16-dependencies-and-platform-code
[d9]: 0009-web-configuration.md
[d10]: 0010-resolved-address-rules-and-remote-private-reach.md
[d13]: 0013-rd-gateway-relay.md
[d13-7]: 0013-rd-gateway-relay.md#d7-certificate
[d13-16]: 0013-rd-gateway-relay.md#d16-windows
[d10-os]: 0010-resolved-address-rules-and-remote-private-reach.md#os-specific-points
[d9-12]: 0009-web-configuration.md#d12-security-and-privacy
[r4]: ../research/0004-windows-platform.md
[r4-1]: ../research/0004-windows-platform.md#1-inventory-of-macos-specific-code
[r4-3]: ../research/0004-windows-platform.md#3-bound-dials-0008-d7-d8
[r4-5]: ../research/0004-windows-platform.md#5-name-resolution-0008-d13-task-0027
[r4-6]: ../research/0004-windows-platform.md#6-paths-and-permissions-0006-d1-d2-0004-d7
[r4-7]: ../research/0004-windows-platform.md#7-control-socket-0006-d4
[r4-8]: ../research/0004-windows-platform.md#8-signals-and-lifecycle-0006-d5-d6
[r4-10]: ../research/0004-windows-platform.md#10-distribution
[r4-11]: ../research/0004-windows-platform.md#11-listening-on-non-loopback-addresses-0003-d9
[r4-12]: ../research/0004-windows-platform.md#12-clients-on-windows
[r4-13]: ../research/0004-windows-platform.md#13-dependencies
