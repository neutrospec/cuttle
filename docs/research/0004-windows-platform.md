# 0004 — Windows platform: what each macOS-specific part of cuttle needs

- Task: TASK-0028 (Windows support, no milestone yet), iteration 1.
- Date: 2026-11-27.
- Environment: macOS 27.2.1 (build 26B131), arm64; Go 1.27.4
  darwin/arm64 from the Homebrew `go` bottle; modules from `go.sum` at
  base commit `3c57a53`: `golang.org/x/sys` v0.49.0, `golang.org/x/term`
  v0.47.0, `modernc.org/sqlite` v1.63.0, `modernc.org/libc` v1.80.1.
  **No Windows machine was available.** Every Windows behavior below
  comes from documentation, source code, or cross-compilation, and
  everything that needs a running Windows system is labelled unverified
  and listed under [Verification on Windows](#verification-on-windows).
- Path abbreviations: `GOSRC/` is `/opt/homebrew/Cellar/go/1.27.4/libexec/src`
  (<https://github.com/golang/go/tree/go1.27.4/src>), and `XSYS/` is
  `golang.org/x/sys` v0.49.0 in the module cache
  (<https://github.com/golang/sys/tree/v0.49.0>). Web sources were read on
  2026-11-27.
- Controlled checks, all on the macOS host, with scratch output kept
  outside the repository in `<scratch>`:
  - `GOOS=windows GOARCH=amd64|arm64 CGO_ENABLED=0 go build -gcflags=all=-e ./...`
    on the base tree, then on a scratch copy (`git archive HEAD`) that
    received stub files until it built, to list every blocker (§1);
  - `go test -gcflags=-e -c -o /dev/null <pkg>` with `GOOS=windows` for
    every package, to list the test blockers;
  - a scratch probe program that calls the Windows APIs a port needs,
    built for windows/amd64 and windows/arm64 with `CGO_ENABLED=0` (§13).
    It was never run.
- Confidence labels: **High** (primary source or code read directly),
  **Medium** (secondary source, older source, or inference from several
  primary facts), **Low** (single secondary report), **Unverified** (no
  source found; needs a check on Windows). Inferences are labelled as such.
- Terms follow the [glossary](../GLOSSARY.md). Where this note says
  "macOS", it means the behavior recorded in [research 0001][r1] and
  [research 0003][r3].

## Summary

cuttle does not build for Windows today. Eleven production sites block
the build: the bound dial and the interface source (`IP_BOUND_IF`,
`SIOCGIFMEDIA`, routing and kernel event sockets), five owner checks
through `syscall.Stat_t`, `O_NOFOLLOW`, `Umask`, and `RLIMIT_NOFILE`. With
those stubbed, everything else builds for windows/amd64 and windows/arm64
without cgo, including `modernc.org/sqlite`.

The larger risk is code that compiles and is wrong. On Windows,
`syscall.ECONNREFUSED` and its kin are invented numbers that never match a
real Winsock error, so no dial would fail over and every connect error
would read `error`. `os.FileMode` reports `0666` for every file, so
`cuttle serve` would refuse every configuration file as writable by
others, admin login would stay disabled, and the control socket directory
would never pass its check. `HOME` is not set, `SIGHUP` never arrives, the
log rotation renames a file that Go opened without delete sharing, and
`os.Process.Signal(SIGTERM)` fails.

Every Windows mechanism cuttle needs is reachable from pure Go through
`golang.org/x/sys/windows`, which is already in `go.sum` and already linked
into the Windows build: interface tables (`GetAdaptersAddresses`,
`GetIfEntry2Ex`, `GetIpForwardTable2`), change callbacks
(`NotifyIpInterfaceChange` and friends with `windows.NewCallback`),
`IP_UNICAST_IF`, DACLs, AF_UNIX through `net`, and the `svc` packages. No
new module and no cgo are needed, except that the race detector on
windows/amd64 needs cgo in CI.

Four areas cannot be settled without Windows:

1. **Bound dials.** `IP_UNICAST_IF` selects the outgoing interface, and
   VPN products use it to escape their own tunnels, but Microsoft does not
   say whether it restricts the route lookup the way `IP_BOUND_IF` does,
   nor which error a bound connect returns when the interface has no
   route. 0008 D6's promise that a list is "the only set of interfaces a
   request may use" therefore needs a Windows check before it can be made.
2. **Interface identity and kind.** Windows has no BSD name; the alias is
   user-editable, the index is reused, and the GUID and LUID are stable.
   Tethered phones most likely report as Ethernet, and nothing documents
   the iPhone driver.
3. **Owner-only files and the control socket.** The Windows form of
   0600 is a protected DACL, which Go's standard library cannot create.
   AF_UNIX sockets are protected by file permissions, but how the socket
   file inherits a directory's DACL is not documented.
4. **The service model.** Nothing on Windows matches a per-user
   LaunchAgent. Windows services need admin and run in another profile;
   a Task Scheduler logon task works for a standard user but has harmful
   defaults (a 72-hour limit, stop on battery) and stops a windowless
   program without a graceful signal.

Distribution fits a Scoop bucket kept in the source repository, which
changes only `main`, with zip assets on the source repository's GitHub
Releases. WinGet needs a pull request to `microsoft/winget-pkgs` for every
release. Unsigned binaries are blocked outright where Smart App Control
enforces, so signing is a decision for the user.

## 1. Inventory of macOS-specific code

### Build blockers

`GOOS=windows GOARCH=amd64 go build ./...` and the same for `arm64` stop
at two packages, because the compiler skips every package that imports a
failed one:

```text
internal/paths/paths.go:147:34: undefined: syscall.Stat_t
internal/netx/system.go:32:15: undefined: BindControl
```

The scratch copy received stubs one round at a time until
`go build -gcflags=all=-e ./...` exited 0 for both architectures. The full
list:

| File | Line | Construct | Purpose |
| --- | --- | --- | --- |
| `internal/netx/bind_darwin.go` | all | `IP_BOUND_IF`, `IPV6_BOUND_IF` | Bound dial ([0008 D7][d8-7]) |
| `internal/iface/system_darwin.go` | all | `SIOCGIFMEDIA`, `SIOCGIFFUNCTIONALTYPE`, `RouteRIB`, `AF_ROUTE` and `AF_SYSTEM` sockets | Interface table and notices ([0008 D5][d8-5]) |
| `internal/paths/paths.go` | 147 | `syscall.Stat_t` | Owner of `XDG_RUNTIME_DIR` |
| `internal/config/validate.go` | 1064 | `syscall.Stat_t` | Owner of the configuration file |
| `internal/control/control.go` | 84 | `syscall.Stat_t` | Owner of the socket directory |
| `internal/admin/password.go` | 182, 193 | `syscall.Stat_t` (`Uid`, `Dev`, `Ino`) | Owner check and cache key of the password file |
| `internal/admin/backup.go` | 54, 74 | `O_NOFOLLOW`, `O_NONBLOCK`, `Stat_t` | The previous-version file |
| `cmd/cuttle/serve.go` | 160 | `syscall.Umask` | [0006 D2][d6-2] |
| `cmd/cuttle/admin.go` | 64 | `syscall.Umask` | 0006 D2 |
| `cmd/cuttle/serve.go` | 474 | `Getrlimit(RLIMIT_NOFILE)` | `rlimit_nofile` in status |
| `cmd/cuttle/serve.go`, `admin.go`, `interfaces.go` | 259, 177, 25 | `iface.System` | The darwin interface source |

Test support and tests:

| File | Construct |
| --- | --- |
| `internal/testenv/chrome.go` | `SysProcAttr{Setpgid}`, `syscall.Kill(-pid)`, `ExtraFiles` for `--remote-debugging-pipe`, `/Applications/…` Chrome path, `/usr/bin/pgrep` |
| `internal/testenv/binary.go` | `Stat_t`, mode 0700 check, `Process.Signal(SIGTERM)` |
| `internal/testenv/util.go` | `/usr/bin/curl`, `PATH=/usr/bin:/bin` |
| `tools/mockenv/m1check.go` | `Setpgid`, `syscall.Kill`, `/usr/bin/pgrep`, Chrome and curl paths, mode 0700 check |
| `internal/admin/backup_test.go` | `syscall.Mkfifo` |
| `internal/iface/iface_test.go` | `iface.ReadNotices` and `iface.WatchOpened` (from `export_darwin_test.go`), `SO_TYPE` |
| `internal/netx/iface_test.go` | `IP_BOUND_IF`, `IPV6_BOUND_IF` |
| `internal/config/atomic_darwin_test.go`, `internal/iface/export_darwin_test.go`, `internal/iface/notice_darwin_test.go` | darwin-only files |

Every other package already compiled for both architectures, among them
`internal/stats` with `modernc.org/sqlite`, `internal/proxy`,
`internal/policy`, `internal/logx`, and `tools/mockenv` apart from the
lines above. Only two files carry build tags (`//go:build darwin`). The
scripts `scripts/gate`, `scripts/admin-check`, and `scripts/publish-scan`
are POSIX `sh` and use `/usr/bin/grep`, `/usr/bin/pgrep`, and
`mktemp -d /tmp/…`; `packaging/homebrew/cuttle.rb` says
`depends_on :macos`.

### Differences that compile but behave wrongly

None of these needs a build tag, so a clean Windows build would hide
them. Each is read from the code and the Go source; none was run.

1. **Error numbers.** On Windows, `syscall.ECONNREFUSED`, `ENETUNREACH`,
   `EHOSTUNREACH`, `ENETDOWN`, `EHOSTDOWN`, `EADDRNOTAVAIL`, `ENXIO`,
   `ECONNRESET`, `EPERM`, `EACCES`, `EPIPE`, `ELOOP`, and `ENOBUFS` are
   "invented values" starting at `APPLICATION_ERROR` (`1 << 29`)
   ([`GOSRC/syscall/zerrors_windows.go`][go-zerr]), while sockets return
   Winsock codes such as `WSAECONNREFUSED` (10061) as `syscall.Errno`.
   `Errno.Is` maps only the permission, existence, and unsupported classes
   ([`GOSRC/syscall/syscall_windows.go`][go-syswin]), and Go's own `net`
   compares `WSAECONNRESET` and `WSAECONNABORTED` directly
   ([`GOSRC/net/error_windows.go`][go-neterr]); a Go maintainer confirmed
   that the comparison "doesn't work on Windows" ([golang/go#45621][go45621]).
   Affected: `netx.failoverErrnos`, `netx.isStale`, `netx.errReason`,
   `proxy/forward.go` line 162, and `isConnClosed` in `proxy/upstream.go`
   line 369. On Windows no dial would fail over, no stale-table re-read
   would run, every reason would read `error`, and a reset during a
   plain-HTTP exchange would most likely be reported as
   `http_protocol_error` instead of `connection_refused`. **High.**
2. **File modes.** `os.FileMode` on Windows is `0666`, or `0444` with the
   read-only attribute, and `0777` for directories
   ([`GOSRC/os/types_windows.go`][go-ostypes], `fileStat.mode`). So
   `config.CheckFileSecurity` (`Perm()&0o022`) refuses every configuration
   file and `cuttle serve` never starts; the admin server reports every
   password file as "mode 0666, not 0600" and keeps login disabled;
   `control.CheckDir` (`!= 0o700`) never accepts the socket directory;
   `paths.checkRuntimeDir` never accepts `XDG_RUNTIME_DIR`; and
   `stats.prepareFile` runs `Chmod` on the database files at every start
   without effect. **High.**
3. **Owners.** `os.Getuid` returns -1 on Windows ([`GOSRC/os/proc.go`][go-osproc]),
   and `syscall.Stat_t` does not exist. Every owner check needs the file's
   owner SID instead (§6). **High.**
4. **Paths.** `paths.Resolve` requires `HOME`, which Windows does not set,
   and its last fallback is `/tmp`, which `filepath.IsAbs` rejects on
   Windows because it has no volume. `paths.MaxSocketPath` is darwin's 103
   bytes; Windows allows 107 (§7). **High.**
5. **Log rotation.** `logx.Writer.rotate` renames the current log file
   while it is still open, and `os.OpenFile` opened it without
   `FILE_SHARE_DELETE` ([`GOSRC/syscall/syscall_windows.go`][go-syswin],
   `Open`). On Windows, "Delete access allows both delete and rename
   operations" ([CreateFileW][ms-createfile]), so that rename most likely
   fails every time. The writer would then count a rotation failure every
   10 MiB, and the current file would grow without bound. An external
   reader, such as an editor holding a rotated file, would block the shift
   as well (§6). **High** for the cause, **unverified** for the observed
   error.
6. **Directory sync.** `config.syncDir` opens the directory read-only and
   calls `Sync`, which is `FlushFileBuffers` and needs `GENERIC_WRITE`
   ([FlushFileBuffers][ms-flush]). Most likely every save on Windows
   returns `ErrNotSynced`, which the callers log as a warning (§6).
   **Unverified.**
7. **Signals.** `SIGHUP` is never delivered, and `SIGTERM` arrives only for
   console close, logoff, and shutdown (§8). `Process.Signal` with anything
   but `os.Kill` returns `EWINDOWS`, so the binary tests' graceful stop
   fails. **High.**
8. **Refused connections are slow.** Go shortens `ConnectEx`'s SYN retries
   only for loopback destinations: "This makes ConnectEx() fails faster if
   the target port on the localhost is not reachable, instead of waiting
   for 2s" ([`GOSRC/net/fd_windows.go`][go-fdwin]). A refused dial to a
   remote host therefore takes about one to two seconds on Windows, where
   macOS answers at once (§3). Tests dial `127.0.0.1` and would not see
   this. **High** for the source, **unverified** for the delay.
9. **Test helpers.** `cmd.ExtraFiles` "is not supported on Windows"
   ([`GOSRC/os/exec/exec.go`][go-exec]), so `testenv.StartChrome`'s
   `--remote-debugging-pipe` on descriptors 3 and 4 needs another
   transport (§14). The Chrome path, `/usr/bin/curl`, `/usr/bin/pgrep`,
   and `PATH=/usr/bin:/bin` are macOS paths. **High.**
10. **Names in the configuration and the UI.** `device` is validated as a
    BSD name (`^[a-z]+[0-9]+$`), `lo0` is the loopback device, and the
    starter file, validation messages, and admin UI say "this Mac" and
    "BSD name" (`internal/config/validate.go`, [0009][d9]). **High.**

## 2. Interfaces (0008 D2–D5)

### Enumeration and identity

`GetAdaptersAddresses` returns one `IP_ADAPTER_ADDRESSES` per adapter.
`x/sys/windows` v0.49.0 exposes every field the interface table needs:
`PhysicalAddress`, `AdapterName`, `IfIndex`, `Ipv6IfIndex`, `Luid`,
`FriendlyName`, `Description`, `IfType`, `OperStatus`, `TunnelType`,
`ConnectionType`, `FirstUnicastAddress`, `FirstGatewayAddress` (with
`GAA_FLAG_INCLUDE_GATEWAYS`), `Ipv4Metric`, `Ipv6Metric`, `DnsSuffix`, and
`FirstDnsServerAddress` ([IP_ADAPTER_ADDRESSES][ms-iaa],
[`XSYS/windows/types_windows.go`][xsys-types]). Go's `net.Interfaces` is
built on the same call ([`GOSRC/net/interface_windows.go`][go-ifwin]).
"Starting with Windows 10, the order in which adapters appear in the list
is determined by the IPv4 or IPv6 route metric" ([GetAdaptersAddresses][ms-gaa]).
**High.**

| macOS identifier | Windows counterpart | Stability |
| --- | --- | --- |
| MAC (`mac`) | `PhysicalAddress`; its length is zero "for interfaces that do not have a data-link layer" ([IP_ADAPTER_ADDRESSES][ms-iaa]); `MIB_IF_ROW2.PermanentPhysicalAddress` also exists ([MIB_IF_ROW2][ms-ifrow2]) | As on macOS for hardware. Wi-Fi can use random hardware addresses ([Microsoft support][ms-randmac]); how they appear in `PhysicalAddress` is **unverified** |
| BSD name (`device`) | None. `FriendlyName` is the NDIS `ifAlias`, and the user can rename it: "Only the name, or interface alias, can be changed" ([Rename-NetAdapter][ms-rename]). Go's `net.Interface.Name` is this alias | Not stable: user-editable |
| — | `AdapterName` and `InterfaceGuid`: the adapter name "is permanent and cannot be modified by the user" ([IP_ADAPTER_ADDRESSES][ms-iaa]); a provider "should save the GUID and reuse the GUID" after a restart ([NET_IF_INFORMATION][ms-ifinfo]) | Stable per adapter (**medium**); a USB adapter moved to another port is **unverified** |
| — | `Luid`: NET_LUIDs "Must persist when the computer restarts" ([NDIS interface services][ms-ndisif]) | Stable (**high**, as a driver requirement) |
| Index | `IfIndex` "should not be considered persistent", and "NDIS reuses the lowest available interface index" ([IP_ADAPTER_ADDRESSES][ms-iaa], [NDIS interface services][ms-ndisif]) | Not stable; reused, as on macOS |

- `IfIndex` is 0 when IPv4 is disabled on an adapter; Go then uses
  `Ipv6IfIndex` ([`GOSRC/net/interface_windows.go`][go-ifwin]). **High.**
- A bound dial takes the index at dial time, as on macOS, so the 0008 D7
  race on a reused index (assumption F7) carries over. **Inference.**

### Kind

| 0008 kind | macOS source | Windows signal |
| --- | --- | --- |
| `wired` | functional type 2 | `IfType` 6 (`IF_TYPE_ETHERNET_CSMACD`) and `PhysicalMediumType` `NdisPhysicalMedium802_3`, which "does not include devices that emulate 802.3" ([OID_GEN_PHYSICAL_MEDIUM][ms-physmed]) |
| `wifi` | functional type 3 | `IfType` 71: "wireless network cards are reported as IF_TYPE_IEEE80211" ([IP_ADAPTER_ADDRESSES][ms-iaa]); `NdisPhysicalMediumNative802_11` ([MIB_IF_ROW2][ms-ifrow2]) |
| `cellular` | functional type 5 | Mobile broadband: `IfType` 243 (`IF_TYPE_WWANPP`) or 244, with `NdisPhysicalMediumWirelessWan` ([MB INF requirements][ms-mbinf], [MB attributes][ms-mbattr]) |

- **USB-tethered phones look like Ethernet.** Android's RNDIS follows the
  in-box template with `*IfType = 6` and `*PhysicalMediaType = 14`
  (802.3) ([RNDIS INF template][ms-rndisinf]), and Microsoft now
  recommends USB NCM devices ([USB classes][ms-usbclass]). No source gives
  the `IfType`, medium, MAC behavior, or flags of Apple's "Apple Mobile
  Device Ethernet" driver, which Apple Devices or iTunes installs
  ([Apple support][apple-win]). `MIB_IF_ROW2`'s `EndPointInterface` flag
  "can be set by devices such as smart phones which use networking
  infrastructure to communicate to the PC but do not provide connectivity
  to an external network" ([MIB_IF_ROW2][ms-ifrow2]); whether a tethering
  driver sets it is unknown. The phone's kind is also still open on macOS
  (0008 assumption F3). **Medium** for RNDIS, **unverified** for the
  iPhone.
- `x/sys/windows` names `IfType` 1, 6, 9, 23, 24, 37, 71, 131, and 144
  only. 53 (`IF_TYPE_PROP_VIRTUAL`, which Wintun reports for WireGuard and
  Tailscale), 243, and 244 must be defined in cuttle, as wireguard-windows'
  `winipcfg` does ([winipcfg types][wg-types], [wintun.c][wintun]).
  **High.**
- Virtual adapters report 6 as well: VirtualBox host-only adapters set
  `IF_TYPE_ETHERNET_CSMACD` with `NdisPhysicalMediumUnspecified`, no
  connector, and a locally administered MAC ([VBoxNetAdp][vbox]); no
  source was found for Hyper-V `vEthernet` adapters. `IfType` alone
  therefore cannot serve as the `kind` guard. `PhysicalMediumType` and the
  `HardwareInterface` and `ConnectorPresent` flags of `MIB_IF_ROW2` can
  tell hardware from virtual adapters (inference from the cited fields).
  **Medium.**

### Online state (0008 D4)

| 0008 check | Windows source |
| --- | --- |
| 1. One row matches, kind agrees | `GetAdaptersAddresses` rows, matched by MAC or a stable key |
| 2. `IFF_UP` | `MIB_IF_ROW2.AdminStatus == NET_IF_ADMIN_STATUS_UP`, which means enabled "but … not necessarily ready to transmit" ([MIB_IF_ROW2][ms-ifrow2]) |
| 3. Media active | `OperStatus == IfOperStatusUp`: NDIS sets it down when the adapter "is not in a media-connected state" or its port "is not authenticated" ([NDIS_OPER_STATE][ms-operstate]); `MediaConnectState` and the `NotMediaConnected` flag ("If a network cable is unplugged … this would be set") give the reason ([MIB_IF_ROW2][ms-ifrow2]) |
| 4. Usable address | `FirstUnicastAddress`, or `GetUnicastIpAddressTable`, which also gives the duplicate-address state that macOS does not read |
| 5. Default route on the interface | `GetIpForwardTable2`: a row with a zero prefix length is a default route, and the table "may contain multiple" ([MIB_IPFORWARD_ROW2][ms-fwdrow2]) |

- Go's `net`, Tailscale, and WireGuard all gate on `OperStatus` up
  ([`GOSRC/net/interface_windows.go`][go-ifwin],
  [Tailscale interfaces_windows.go][ts-ifaces],
  [wireguard-windows mtumonitor.go][wg-mtu]). **High.**
- **No primary interface.** Windows keeps several default routes active
  and uses the one with the lowest effective metric, the route's `Metric`
  plus the interface's `MIB_IPINTERFACE_ROW.Metric`
  ([MIB_IPFORWARD_ROW2][ms-fwdrow2], [MIB_IPINTERFACE_ROW][ms-ipifrow]).
  The automatic metric "assigns a higher metric to the slower network
  interface" ([automatic metric][ms-autometric]). No API names a primary
  interface; `GetBestInterfaceEx` (wrapped in `x/sys`) and
  `GetBestRoute2` (not wrapped) answer per destination. Tailscale picks
  "the lowest route-plus-interface metric among /0 routes"
  ([Tailscale interfaces_windows.go][ts-ifaces]). The 0008 `primary`
  field and `Route{Scoped, Primary}` can map to "lowest effective metric
  for the family" (inference). **High** for the sources.
- **Disabled default routes.** `MIB_IPINTERFACE_ROW.DisableDefaultRoutes`
  "can be used by VPN clients to restrict split tunneling"
  ([MIB_IPINTERFACE_ROW][ms-ipifrow]). An online check should count an
  interface with this flag as having no default route (inference).
  **Medium.**

### Change notices (0008 D5)

- `NotifyIpInterfaceChange`, `NotifyUnicastIpAddressChange`,
  `NotifyRouteChange2`, and `CancelMibChangeNotify2` are in
  `x/sys/windows` v0.49.0 with a `uintptr` callback, and
  `windows.NewCallback` creates the callback without cgo
  ([`XSYS/windows/syscall_windows.go`][xsys-sys]); the scratch probe
  compiled this for amd64 and arm64. Go runs a callback on a thread it did
  not create by borrowing an `m` ([`GOSRC/runtime/asm_amd64.s`][go-asm]).
  **High.**
- "The invocation of the callback function … is serialized"; the initial
  notification "does not indicate a change occurred"; the row passed in
  "contains incomplete data"; and `CancelMibChangeNotify2` "must not be
  called directly as part of the notification callback routine"
  ([NotifyIpInterfaceChange][ms-notifyif]). **High.**
- Callbacks are a process-wide resource: "at least 1024 callbacks can
  always be created", and their memory "is never released"
  ([`GOSRC/syscall/syscall_windows.go`][go-syswin]). The runtime reuses the
  slot for the same function value ([`GOSRC/runtime/syscall_windows.go`][go-rtsys]).
  cuttle's `Watch`, which opens and closes its sources for each call, must
  therefore register three package-level callbacks once and fan out to
  watchers, as wireguard-windows does
  ([winipcfg interface_change_handler.go][wg-ifchange]). **High.**
- **Coverage.** Adapter arrival and removal come as IP-interface
  `MibAddInstance` and `MibDeleteInstance`, which WireGuard waits on
  ([wireguard-windows interfacewatcher.go][wg-watch]). Microsoft does not
  say whether a cable pull or a Wi-Fi disassociation raises
  `NotifyIpInterfaceChange`; Tailscale's comment says interface callbacks
  cover "changes to interface metrics, enabled address families, and
  connectivity" ([Tailscale netmon_windows.go][ts-netmon]). A link loss
  normally removes the default route and addresses, which the route and
  address notices report (inference). **Medium**; the 30 s safety re-read
  stays.
- Tailscale keeps a ticker as well, because "Go's runtime doesn't know
  about callbacks registered with Windows", and debounces for 1 s
  ([Tailscale netmon_windows.go][ts-netmon], [netmon.go][ts-netmon2]).
  0008's 200 ms debounce fits (inference).
- No source lists a privilege requirement for these calls; Tailscale and
  WireGuard call them from user-mode components. **Medium.**

## 3. Bound dials (0008 D7, D8)

### `IP_UNICAST_IF` and `IPV6_UNICAST_IF`

- The IPv4 option "Gets or sets the outgoing interface for sending IPv4
  traffic. This option does not change the default interface for
  receiving IPv4 traffic". Its value "must be an interface index in
  network byte order", and zero resets it to unspecified
  ([IPPROTO_IP options][ms-ipopts]). The IPv6 option takes "a 4-byte
  interface index of the desired outgoing interface in host byte order"
  ([IPPROTO_IPV6 options][ms-ip6opts]). Both are 31 (`ws2ipdef.h`;
  Tailscale's `sockoptBoundInterface = 31`, [netns_windows.go][ts-netns]).
  Neither the standard library nor `x/sys/windows` v0.49.0 defines them;
  `x/sys/unix` has a Linux `IP_UNICAST_IF` of 50, which must not be
  reused. **High.**
- Every implementation read converts the IPv4 index to big-endian and
  passes the IPv6 index as is: Tailscale ("For IPv4 (but NOT IPv6) the
  interface index must be passed as a big-endian integer (regardless of
  platform endianness)", [netns_windows.go][ts-netns]), wireguard-go
  ([bind_windows.go][wg-bind]), and Microsoft's ctsTraffic
  ([ctsConfig.cpp][ctstraffic]). A wrong byte order fails `setsockopt`
  with `WSAEADDRNOTAVAIL` (10049) ([shadowsocks-rust#1266][ssr1266],
  secondary). **High.**
- The option works for TCP. ctsTraffic uses it for outbound connections
  through `ConnectEx`, and Wine's conformance tests, which are checked
  against Windows, set it on TCP sockets ([Wine sock.c][wine-sock]). It is
  set before `bind`. In Go, `Dialer.Control` runs before the wildcard
  `bind` that `ConnectEx` needs ("ConnectEx windows API requires an
  unconnected, previously bound socket", [`GOSRC/net/fd_windows.go`][go-fdwin])
  and receives `tcp4` or `tcp6`. `RawConn.Control` passes the socket
  `Handle`, which `windows.SetsockoptInt` takes. **High.**

### Strict egress or route selection

- Microsoft documents only "outgoing interface". It does not say whether
  the route lookup is restricted to that interface, as `IP_BOUND_IF`'s is,
  or what happens when the interface has no route. **High** (absence).
- Practice treats it as "route via this interface". Psiphon notes that it
  "is not as strong as Linux SO_BINDTODEVICE. It is effectively 'route this
  socket via interface X'" ([tun_windows.go][psiphon]). WireGuard used it
  to force packets onto the default-route interface while its own tunnel
  held the default route ([netquirk.md, v0.3][wg-quirk03]). Tailscale
  binds sockets to the interface that holds a non-Tailscale default route
  and leaves a socket unbound when none exists
  ([netns_windows.go][ts-netns], [interfaces_windows.go][ts-ifaces]).
  **High** that it bypasses a VPN's routes when the bound interface has a
  default route; **unverified** for a destination that only another
  interface's on-link route reaches. One 2019 report shows a UDP reply
  that left through the right NIC but carried the bound interface's source
  address ([WireGuard list][wg-list]). **Low.**
- Tailscale's comment records one TCP failure: binding a localhost
  connection gives "connectex: The requested address is not valid in its
  context" (`WSAEADDRNOTAVAIL`), not a silent fallback
  ([netns_windows.go][ts-netns]). This fits the 0008 D7 rule that
  loopback, `self`, and private addresses dial unbound in group 0.
  **High** that it happened.
- Which error `connect` returns for a bound interface with no default
  route, with no address of the family, or with a vanished index is not
  documented. `WSAENETUNREACH` (10051) is the documented "no route" code
  ([Winsock error codes][ms-wsaerr]); a vanished index may fail
  `setsockopt` with `WSAEINVAL` or `WSAEADDRNOTAVAIL`. **Unverified.**
- A full-tunnel VPN with a filtering-platform kill switch, such as
  WireGuard's for a single peer on `/0`, blocks everything but the tunnel
  service, so a bound socket cannot escape it ([netquirk.md][wg-quirk]).
  Windows' built-in VPN "automatically disables the default routes of LAN
  interfaces" ([Cable Guy 2007][ms-cableguy]), which leaves a bound LAN
  interface without a default route. **Medium.**

### Binding the source address instead

Windows uses the strong host model for sends by default since Vista: "the
host can only send packets on an interface if the interface is assigned
the source IP address", and "if the sending application … specifies a
source address of 192.168.17.48, the lookup selects the default route for
the intranet interface" ([Cable Guy 2007][ms-cableguy]).
`MIB_IPINTERFACE_ROW` says the same: a packet "can be sent out a specific
interface that does not have the lowest metric for a route by binding the
socket to the source address of the specific interface"
([MIB_IPINTERFACE_ROW][ms-ipifrow]). **High.**

- Unlike on macOS, where research 0003 §1 found that `LocalAddr` alone
  does not pick the interface, `net.Dialer.LocalAddr` is a documented
  route selector on Windows. It stops working when weak host send is
  enabled on the interface (`netsh interface ipv4 set interface …
  weakhostsend=enabled`), which some VPN products set
  ([golang/go#39293][go39293], secondary), and an unreachable destination
  then fails slowly with `WSAETIMEDOUT` ([golang/go#34171][go34171]). It
  also needs a current address of each family, and an address that
  changes between the table read and the dial fails with
  `WSAEADDRNOTAVAIL`. **Medium.**
- No source tests a source bind combined with `IP_UNICAST_IF`.
  **Unverified.**

### Error mapping for 0008 D8

Errors arrive as `syscall.Errno` Winsock values wrapped by
`os.NewSyscallError("connectex", …)`, so `errors.Is(err,
windows.WSAECONNREFUSED)` works and `errors.Is(err, syscall.ECONNREFUSED)`
does not (§1 item 1). `syscall` exports only `WSAEACCES`,
`WSAENOPROTOOPT`, `WSAECONNABORTED`, and `WSAECONNRESET`; `x/sys/windows`
has the full range 10004–10112 ([golang/go#31360][go31360]). **High.**

| 0008 D8 class | darwin | Windows ([Winsock error codes][ms-wsaerr]) | Observed |
| --- | --- | --- | --- |
| Failover | `ENETUNREACH` | `WSAENETUNREACH` 10051, "knows no route to reach the remote host" | No |
| Failover | `EHOSTUNREACH` | `WSAEHOSTUNREACH` 10065 | No |
| Failover | `ENETDOWN`, `EHOSTDOWN` | `WSAENETDOWN` 10050, `WSAEHOSTDOWN` 10064 | No |
| Failover | `EADDRNOTAVAIL` | `WSAEADDRNOTAVAIL` 10049; also a bound loopback dial (Tailscale) and a wrong byte order at `setsockopt` | Partly |
| Failover | `ENXIO` | No direct counterpart; a vanished index most likely fails `setsockopt` with `WSAEINVAL` 10022 or `WSAEADDRNOTAVAIL` | No |
| End | `ECONNREFUSED` | `WSAECONNREFUSED` 10061, after SYN retries (below) | [golang/go#45621][go45621] |
| End | `ECONNRESET` | `WSAECONNRESET` 10054; `WSAECONNABORTED` 10053 for a local abort; `ERROR_NETNAME_DELETED` 64, which Go's `internal/poll` and its `net` tests treat like `WSAECONNRESET` | — |
| End | `EACCES`, `EPERM` | `WSAEACCES` 10013, "forbidden by its access permissions"; whether the firewall or another filter returns it is not documented | No |
| Timeout | context deadline | context deadline; an operating-system `WSAETIMEDOUT` 10060 is not reported by `Errno.Timeout()`, which checks only invented values ([`GOSRC/syscall/syscall_windows.go`][go-syswin]) | — |

**Refused connections are slow.** Windows retries the SYN after an RST:
"a pending connection will keep attempting to issue SYN packets until a
maximum retry value is reached (… defaults to 3 extra times)", where many
Unix systems fail "immediately upon the receipt of the first ACK/RST"
(KB 175523, [mirror][kb175523], from 1998; **medium**). Go's own fix covers
loopback only (§1 item 8), and a Go issue measured "almost exactly a
second" for a failed `ConnectEx` ([golang/go#23366][go23366]; **medium**).
`SIO_TCP_INITIAL_RTO` with `TCP_INITIAL_RTO_NO_SYN_RETRANSMISSIONS` makes
the failure immediate from build 16299 ([TCP_INITIAL_RTO_PARAMETERS][ms-rto]),
at the cost that one lost SYN fails the attempt; `x/sys/windows` has
`WSAIoctl` but not these constants. For cuttle, a refused destination
answers `502` one or two seconds later than on macOS, and since that is
within the 3 s attempt timeout, a refusal still ends the dial as D8
requires (inference).

## 4. Address classes and `self` (0003 D11)

- `net.InterfaceAddrs` calls `GetAdaptersAddresses` and returns unicast
  and anycast addresses of every adapter ([`GOSRC/net/interface_windows.go`][go-ifwin]),
  so `netx.InterfaceAddrs` works unchanged. Addresses of Hyper-V, WSL, and
  VPN adapters become `self`, which is what D11 intends. **High.**
- The address classes in 0003 D11 are cuttle's own constants, the same on
  every platform. The loopback interface on Windows reports `IfType` 24
  (`IF_TYPE_SOFTWARE_LOOPBACK`), which Go maps to `FlagLoopback`, so
  "loopback rows never match" (0008 D3) carries over without `lo0`.
  **High.**
- Whether a listener can bind any address in `127.0.0.0/8` without
  configuration, which is commonly reported for Windows, was not found in
  a Microsoft page. It changes nothing in cuttle's policy, whose
  `loopback` class is the fixed range, and today's tests bind only
  `127.0.0.1` and `::1`; other loopback addresses in the tests are
  reported by `testenv.SourceListener`, not bound. **Unverified.**
- IPv6 zones carry the interface alias on Windows, because Go names zones
  through its interface table ([`GOSRC/net/lookup_windows.go`][go-lookupwin],
  `zoneCache`). D10 refuses every zoned peer anyway. **High.**
- The `self` refresh after each interface re-read (0008 D5) maps to the
  Windows notices of §2. **Inference.**

## 5. Name resolution (0008 D13, TASK-0027)

### Go's resolver on Windows

- On Windows, as on darwin, Go prefers the system resolver:
  `goosPrefersCgo` returns true for `windows` "for better compatibility",
  although that path "doesn't use the cgo tool" ([`GOSRC/net/conf.go`][go-conf]).
  `Resolver.lookupIP` then calls `syscall.GetAddrInfoW` in a goroutine and
  retries `WSATRY_AGAIN` within the configured attempts and timeout
  ([`GOSRC/net/lookup_windows.go`][go-lookupwin]). `CGO_ENABLED=0` keeps
  the system resolver. **High.**
- **Cancellation.** When the context ends, `lookupIP` returns at once and
  lets the call "finish": canceling `GetAddrInfoW` "would require
  conditionally using GetAddrInfoEx with lpOverlapped"
  ([`GOSRC/net/lookup_windows.go`][go-lookupwin]). At most 500 calls run at
  once (`concurrentThreadsLimit`). darwin behaves the same way:
  `doBlockingWithCtx` returns on cancellation and frees the slot only when
  `getaddrinfo` returns, with a limit derived from `RLIMIT_NOFILE`
  ([`GOSRC/net/cgo_unix.go`][go-cgounix]). Timeouts and cancellation as
  cuttle sees them therefore match macOS. **High.**
- **Order.** On this path Go keeps `GetAddrInfoW`'s order, as it keeps
  `getaddrinfo`'s on darwin. Windows sorts by its prefix policy table:
  "Windows Vista … and later versions of Windows implement RFC 3484 and
  use a prefix table" (`netsh interface ipv6 show prefixpolicies`)
  ([IPv6 in Windows][ms-ipv6cfg]). **High.**
- **Pure-Go resolver.** With `GODEBUG=netdns=go` or `Resolver{PreferGo:
  true}`, Go reads its servers from `GetAdaptersAddresses`, taking only
  adapters that are up and "have at least one gateway"
  ([`GOSRC/net/dnsconfig_windows.go`][go-dnscfgwin]), reads the hosts file
  under the system directory ([`GOSRC/net/hook_windows.go`][go-hookwin]),
  and sorts with its own built-in RFC 6724 table
  ([`GOSRC/net/addrselect.go`][go-addrsel]). It therefore bypasses the DNS
  Client service, its cache, and the Name Resolution Policy Table, and it
  ignores DNS servers on adapters without a gateway, such as many VPN and
  private-link adapters. Chromium treats any NRPT rule as a configuration
  its own resolver cannot handle and falls back to the system resolver
  ([win_dns_system_settings.cc][cr-nrpt]). **High** for the code.

### The DNS Client service

- With several adapters, Windows "sends the name query to the first DNS
  server on the preferred adapter's list of DNS servers and waits one
  second", then to "the first DNS servers on all adapters that are still
  under consideration" for two seconds, then to "all DNS servers on all
  adapters", with waits of two, four, and eight seconds before a time-out
  ([DNS queries and lookups][ms-dnsq]). The preferred adapter is "the most
  preferred interface based on the interface metric"
  ([VPN name resolution][ms-vpndns]). With one adapter and three or more
  servers, all are queried together only at 4 s
  ([DNS client timeouts][ms-dnstimeout]). **High.**
- Smart multi-homed name resolution "improves performance by issuing
  parallel DNS, link local multicast name resolution (LLMNR) and NetBIOS
  over TCP/IP (NetBT) queries across all networks", choosing among
  positive answers by binding order; a policy turns it off
  (`DisableSmartNameResolution`) ([DNSClient policy][ms-smhnr]). **High.**
- The NRPT is "a table of namespaces that determines the DNS client's
  behavior", consulted after the cache, and VPN profiles set it per
  namespace ([VPN name resolution][ms-vpndns]). **High.**
- Per-interface lookups exist on Windows: `DNS_QUERY_REQUEST` for
  `DnsQueryEx` (Windows 8+) has `InterfaceIndex`, "the interface index over
  which the query is sent", and `pDnsServerList`
  ([DNS_QUERY_REQUEST][ms-dnsqreq]); `GetAddrInfoExW` takes an interface
  index through `ADDRINFOEX3` (Windows 8.1+) ([ADDRINFOEX3][ms-addrinfoex3]).
  Both are callable through `x/sys/windows` lazy procedures without cgo
  (inference). **High** for the API.

### Consequences for 0008 D13 and TASK-0027

- **Privacy changes.** On macOS every lookup goes to the primary
  network's resolver. On Windows, a name that the preferred adapter's
  first server does not answer within a second goes to the first server
  of every adapter, and smart multi-homed resolution may query all
  networks in parallel at once. A name pinned to one interface can
  therefore reach every connected network's resolver, including a
  tethered phone's (inference from the cited behavior). **Medium.**
- **Dead uplink behind the preferred adapter.** Windows moves to the other
  adapters' servers after 1–3 s, so the 0008 D13 limitation (assumption
  F8), where names fail at DNS before failover, is likely milder on
  Windows (inference). **Medium.**
- **Later per-interface DNS** (Roadmap Later) has a native route on
  Windows through `DnsQueryEx` with `InterfaceIndex`, which macOS lacks
  without cgo (inference).
- **TASK-0027** (rule conditions on resolved addresses): the system
  resolver's order follows Windows' RFC 3484 policy table, and answers may
  come from any adapter's server, including a split-horizon server on a
  VPN adapter through the NRPT. Rules on resolved addresses should not
  depend on address order or on which network's resolver answered, and
  cuttle should keep the system resolver on Windows, because the pure-Go
  resolver skips NRPT namespaces and gateway-less adapters (inference).

## 6. Paths and permissions (0006 D1, D2; 0004 D7)

### Where things go

| Item | macOS today | Windows candidate | Source |
| --- | --- | --- | --- |
| Home | `HOME`, required | `%USERPROFILE%` (`os.UserHomeDir`); Windows itself sets no `HOME` | [`GOSRC/os/file.go`][go-osfile] |
| Configuration | `$XDG_CONFIG_HOME/cuttle` | `%AppData%\cuttle` (`os.UserConfigDir`, roams) or `%LocalAppData%\cuttle` | same |
| Password, statistics, log | `$XDG_DATA_HOME`, `$XDG_STATE_HOME` | `%LocalAppData%\cuttle` (`os.UserCacheDir` returns `%LocalAppData%`) | same |
| Control socket | `$XDG_RUNTIME_DIR` or `$TMPDIR` | a directory under `%LocalAppData%\cuttle` (§7) | — |
| Service output | `$(brew --prefix)/var/log/cuttle.log` | none; cuttle's own log, plus `debug.SetCrashOutput` for panics (§9) | — |

- `paths.Resolve` fails with `HOME is not set` today, and its `/tmp`
  fallback is not absolute on Windows (§1 item 4). **High.**
- Local AppData "does not get copied if the user profile roams", and
  caches belong there ([Old New Thing, 2005][oldnew-appdata]). The
  statistics database and logs fit Local. The configuration holds MACs and
  device names of one machine (0008 D2), which argues against roaming
  (inference). **Medium.**
- A process that runs as LocalSystem sees the system profile:
  `%APPDATA%` is `C:\Windows\System32\config\systemprofile\AppData\Roaming`
  ([Defender exclusions overview][ms-sysprofile]), and
  `HKEY_CURRENT_USER` "is associated with the default user, not the current
  user" ([LocalSystem account][ms-localsystem]). A LocalSystem service
  would not find the user's files. **High.**
- Binary tests and `mockenv` sandbox cuttle through `XDG_*` variables
  ([0007 D4][d7-4]). If Windows paths come from known folders, the tests
  need an override that the Windows resolution also honors (inference).

### Owner-only files

- `os.FileMode` carries no ACL (§1 item 2), and `os.Chmod` uses "only the
  0o200 bit (owner writable)" ([`GOSRC/os/file.go`][go-osfile]). There is
  no umask: a new file's DACL is "inherited from its parent directory", or
  comes from the creator's token when nothing is inheritable
  ([file security][ms-filesec], [DACL for a new object][ms-newdacl]).
  **High.**
- The Windows form of 0600 is a protected DACL with explicit entries, in
  SDDL `D:P(A;;FA;;;<user SID>)(A;;FA;;;SY)`, optionally with
  `(A;;FA;;;BA)` for Administrators, and with `OICI` on directories so that
  new files inherit it ([SDDL format][ms-sddl], [ACE strings][ms-acestr]).
  `P` sets `SE_DACL_PROTECTED`, which stops the parent's inheritable
  entries from merging in ([DACL for a new object][ms-newdacl]). **High.**
- To create a file that way atomically, pass the descriptor to `CreateFile`
  with `CREATE_NEW`, because "CreateFile ignores the lpSecurityDescriptor
  member when opening an existing file" ([CreateFileW][ms-createfile]),
  and wrap the handle with `os.NewFile`. Go's `os.OpenFile` and `os.Mkdir`
  pass no descriptor ([`GOSRC/syscall/syscall_windows.go`][go-syswin]).
  `x/sys/windows` has `SecurityDescriptorFromString`, `CreateFile`,
  `CreateDirectory`, `GetSecurityInfo`, `GetNamedSecurityInfo`,
  `SetNamedSecurityInfo`, and the token calls that return the user's SID;
  the scratch probe compiled with them. **High.**
- To check a file on load, read the owner and DACL with `GetSecurityInfo`
  on the opened handle and refuse any entry that grants write access or
  `WRITE_DAC` to a SID other than the user, SYSTEM, and Administrators
  (inference). The owner matters, because "An object's owner implicitly
  has WRITE_DAC access" ([owner of a new object][ms-owner]). Two facts need
  Windows: the ACL that a new file under `%AppData%` inherits (community
  answers say SYSTEM, Administrators, and the user with full control; no
  Microsoft page lists it), and whether an elevated administrator's files
  are owned by `BUILTIN\Administrators` instead of the user. **Medium.**

### Atomic replace

- `os.Rename` calls `MoveFileEx(from, to, MOVEFILE_REPLACE_EXISTING)`
  ([`GOSRC/internal/syscall/windows/syscall_windows.go`][go-iswin]), and Go
  warns that "on non-Unix platforms Rename is not an atomic operation"
  ([`GOSRC/os/file.go`][go-osfile]). Microsoft documents no atomicity for
  it, and recommends `ReplaceFile` for the write-then-replace pattern
  ([TxF deprecation][ms-txf]). **High.**
- A replace fails while another process holds the target open without
  `FILE_SHARE_DELETE`: "A file cannot be renamed if a file with the same
  name exists and has open handles" ([FILE_RENAME_INFORMATION][ms-renameinfo]).
  Go's `syscall.Open` never sets `FILE_SHARE_DELETE`; the proposal to set
  it by default was declined ([golang/go#32088][go32088]), and so was an
  opt-in flag ([golang/go#34681][go34681]). Go's own tools retry
  `ERROR_ACCESS_DENIED`, `ERROR_FILE_NOT_FOUND`, and
  `ERROR_SHARING_VIOLATION` for up to 2 s, because they "may occur if the
  file is concurrently read or overwritten"
  ([`GOSRC/cmd/internal/robustio`][go-robustio]). **High.**
- `os.Root` behaves differently on Windows. It opens files with
  `FILE_SHARE_READ|FILE_SHARE_WRITE|FILE_SHARE_DELETE`, and `Root.Rename`
  sets `FILE_RENAME_REPLACE_IF_EXISTS | FILE_RENAME_POSIX_SEMANTICS` and
  falls back to a plain rename where the file system refuses
  ([`GOSRC/internal/syscall/windows/at_windows.go`][go-atwin], `Renameat`).
  POSIX semantics "allow replacing a file even if there are existing
  handles to it" ([FILE_RENAME_INFORMATION][ms-renameinfo]). This is a
  standard-library route to a replace that tolerates readers which opened
  the target with delete sharing, and to a log file that can be renamed
  while cuttle writes it. Whether the POSIX rename also succeeds against a
  reader that opened the target without `FILE_SHARE_DELETE`, as plain
  `os.Open` does, is not documented. **High** for the code,
  **unverified** for the behavior.
- `ReplaceFile` keeps the replaced file's DACL, so a loose ACL on the old
  target would survive, while a rename keeps the temporary file's own DACL
  ([ReplaceFileA][ms-replacefile], [file security][ms-filesec]).
  `x/sys/windows` does not wrap `ReplaceFile`. **High.**
- `File.Sync` is `FlushFileBuffers`, which needs `GENERIC_WRITE`
  ([FlushFileBuffers][ms-flush]). No directory flush exists in the
  documentation read; `MOVEFILE_WRITE_THROUGH` makes the move wait for the
  disk instead. See §1 item 6 for `config.syncDir`. **Medium.**

### Symbolic links and junctions

- Creating a symbolic link needs elevation unless Developer Mode is on
  (`SYMBOLIC_LINK_FLAG_ALLOW_UNPRIVILEGED_CREATE`, Windows 10 1703)
  ([CreateSymbolicLinkW][ms-symlink]). **High.**
- Since Go 1.23, junctions have neither `ModeSymlink` nor `ModeDir` but
  `ModeIrregular`, `filepath.EvalSymlinks` "no longer evaluates mount
  points", and Unix socket files report `ModeSocket` ([Go 1.23][go123],
  [`GOSRC/os/types_windows.go`][go-ostypes], [`GOSRC/doc/godebug.md`][go-godebug]).
  `config.resolveLinks` follows `ModeSymlink` only, so a linked
  configuration file keeps its link, and a junction in a parent directory
  is traversed by the system as usual. **High.**
- `syscall.O_NOFOLLOW` does not exist on Windows. `O_CREAT|O_EXCL` already
  adds `FILE_FLAG_OPEN_REPARSE_POINT` ("don't follow symlinks"), and
  `os.OpenFile` accepts Windows `FILE_FLAG_*` values in the flag's high
  bits ([`GOSRC/syscall/syscall_windows.go`][go-syswin], `fileFlagsMask`;
  [Go 1.26][go126]), which gives `admin/backup.go` a Windows form of its
  `O_NOFOLLOW` open. **High.**

## 7. Control socket (0006 D4)

**AF_UNIX.** Windows supports `AF_UNIX` stream sockets from Insider build
17063, released in Windows 10 1803 ([AF_UNIX comes to Windows][ms-afunix],
[1803 post][ms-1803]). There is only `SOCK_STREAM`, with no ancillary
data, no autobind, and no `socketpair`. The socket file "is a custom NTFS
reparse point", removed with `DeleteFile`. "Communication over unix
sockets can be secured by controlling the file (or directory)
permissions", and "the connecting process should have write permission on
the socket" ([AF_UNIX comes to Windows][ms-afunix]). **High.**

- Go supports `net.Listen("unix", path)` on Windows since Go 1.12
  ([golang/go#26072][go26072]); `unixgram` and `unixpacket` do not work
  ([`GOSRC/net/unixsock.go`][go-unixsock]). `UnixListener.Close` deletes
  the file as on darwin ([`GOSRC/net/unixsock_posix.go`][go-unixposix]).
  Go detects support at run time and needs build 17063
  ([`GOSRC/internal/syscall/windows/version_windows.go`][go-winver],
  `SupportUnixSocket`). **High.**
- The path limit is `UNIX_PATH_MAX = 108`; Go rejects a 108-byte path
  because it needs the terminating NUL, so 107 bytes is the longest
  ([`GOSRC/syscall/syscall_windows.go`][go-syswin], `SockaddrUnix.sockaddr`).
  **High.**
- Before Go 1.23 `os.Stat` failed on socket files ([golang/go#33357][go33357]);
  since Go 1.23 it reports `ModeSocket` ([Go 1.23][go123]). Some Windows 10
  versions do not report `FILE_ATTRIBUTE_REPARSE_POINT` for socket files
  ([golang/go#33357 comment][go33357c]), and Go's own suite skips one
  test as "unix sockets not reliable on windows"
  ([`GOSRC/net/unixsock_test.go`][go-unixtest], `TestUnixConnReadEOF`).
  **Medium** for checks on the socket file itself.
- No source covers setting a DACL on the socket file after `bind`, and
  `ListenConfig.Control` runs before `bind` without a way to pass a
  descriptor. A directory created with a protected owner-only DACL whose
  entries are inheritable would give the socket file that DACL at
  creation, which closes the race (inference from the default-descriptor
  rule). This is the Windows form of 0006 D2's 0700 directory.
  **Unverified.**
- `control.Listen` calls `os.Chmod(path, 0o600)`, which on Windows only
  clears the read-only attribute. **High.**

**Named pipes.** A pipe `\\.\pipe\<name>` with the default security
descriptor grants "read access to members of the Everyone group and the
anonymous account" ([CreateNamedPipeA][ms-pipe]), so a pipe needs an
explicit DACL. `PIPE_REJECT_REMOTE_CLIENTS` refuses remote clients, and
`FILE_FLAG_FIRST_PIPE_INSTANCE` fails creation with `ERROR_ACCESS_DENIED`
when another process already created the name, which detects squatting.
Clients must never get `FILE_GENERIC_WRITE`, because it includes the right
to create pipe instances ([named pipe security][ms-pipesec]). **High.**

- The standard library has no pipe listener. `github.com/Microsoft/go-winio`
  v0.6.4 has `winio.ListenPipe` with an SDDL, but it is a new module and
  requires `github.com/sirupsen/logrus` too ([go-winio][winio]); its pipe
  code is about 590 lines on top of a 340-line completion-port file layer.
- A listener on `x/sys/windows` alone is feasible: `CreateNamedPipe`,
  `ConnectNamedPipe`, `GetOverlappedResult`, and `CancelIoEx` are there,
  and since Go 1.25 `os.NewFile` "supports handles opened for asynchronous
  I/O", which gives reads, writes, and deadlines through the runtime
  ([Go 1.25][go125]). Estimate: 250–400 lines plus tests. The delicate
  part is completing `ConnectNamedPipe` before the handle goes to
  `os.NewFile`. **Medium** (not built).

| | AF_UNIX | Named pipe |
| --- | --- | --- |
| Go support | `net`; only paths and ACLs are new | A new listener on `x/sys/windows`, or a new module |
| Minimum Windows | 10 1803 | All |
| Access control | DACL of the socket file or its directory | Explicit DACL required; the default grants Everyone read |
| Squatting | Directory owner and DACL check, as 0006 D2 | `FILE_FLAG_FIRST_PIPE_INSTANCE` |
| Code shared with macOS | Yes: HTTP over a `net.Listener` | A second transport under the same HTTP server |
| Known issues | Reparse-point reporting on some Windows 10 builds | — |

## 8. Signals and lifecycle (0006 D5, D6)

**What Go delivers.** The runtime's console handler turns `CTRL_C_EVENT`
and `CTRL_BREAK_EVENT` into `SIGINT` (`os.Interrupt`), and
`CTRL_CLOSE_EVENT`, `CTRL_LOGOFF_EVENT`, and `CTRL_SHUTDOWN_EVENT` into
`syscall.SIGTERM`. For `SIGTERM` it blocks the handler so the program can
clean up, because "Windows terminates the process after this handler
returns" ([`GOSRC/runtime/os_windows.go`][go-ctrl], `ctrlHandler`; since
[Go 1.14][go114]). The process "will still get terminated unless it
exits" ([os/signal, Windows][go-signal-win]). **High.**

- `syscall.SIGHUP` is one of the "invented values" for signals
  ([`GOSRC/syscall/types_windows.go`][go-sigtypes]) and is never
  delivered. 0006 D6's reload on `SIGHUP` has no Windows counterpart.
  **High.**
- Windows waits 5000 ms after `CTRL_CLOSE_EVENT` (`SPI_GETHUNGAPPTIMEOUT`)
  before it ends the process. `CTRL_LOGOFF_EVENT` and `CTRL_SHUTDOWN_EVENT`
  reach only services: interactive applications "are terminated at logoff"
  ([HandlerRoutine][ms-handler]). A process that loads `user32.dll` or
  `gdi32.dll` gets no logoff or shutdown event at all
  ([SetConsoleCtrlHandler][ms-setctrl]); the Go runtime does not load
  `user32`. **High.**
- No standard-library call asks another process to stop gracefully:
  `os.Process.Signal` returns `EWINDOWS` for everything but `os.Kill`,
  which calls `TerminateProcess` ([`GOSRC/os/exec_windows.go`][go-execwin]).
  `GenerateConsoleCtrlEvent` reaches only processes "that share the same
  console as the calling process" ([GenerateConsoleCtrlEvent][ms-gencc]).
  Go's own `CTRL_BREAK_EVENT` test starts the child with
  `CREATE_NEW_PROCESS_GROUP` and sends the event to that group
  ([`GOSRC/os/signal/signal_windows_test.go`][go-sigtest]). **High.**

Consequences (inference):

- **Reload** maps to the control channel only: `cuttle reload` and the
  admin settings page; for a service also a user-defined control code
  (128–255), which local authenticated users may send by default, unlike
  `SERVICE_CONTROL_PARAMCHANGE`, which needs `SERVICE_PAUSE_CONTINUE`
  ([ControlService][ms-controlsvc], [service access rights][ms-svcsec]).
- **Stop.** In the foreground, Ctrl+C has no timeout, so the D6 drain
  fits, while closing the console window gives 5 s, less than D6's 7 s
  budget. A background instance without a console needs a stop request,
  such as a new control endpoint, or a service stop control. Task
  Scheduler's End sends `WM_CLOSE` and then terminates
  ([AllowHardTerminate][ms-hardterm]); a windowless Go program never sees
  `WM_CLOSE` and ends without a drain.
- **Drain budget.** A service gets about 20 s at system shutdown
  (`WaitToKillServiceTimeout`, [HandlerRoutine][ms-handler],
  [HandlerEx][ms-handlerex]) and, through `SERVICE_CONTROL_PRESHUTDOWN`, a
  default of 10 s since build 15063 ([SERVICE_PRESHUTDOWN_INFO][ms-preshut]).
  D6's 7 s fits both. A non-service process is terminated at logoff
  without an event.
- **Single instance.** 0006 D4 probes the control socket, which carries
  over. A named mutex can be squatted: "a malicious user can create this
  mutex before you do … To limit your application to one instance per
  user, create a locked file in the user's profile directory"
  ([CreateMutexW][ms-mutex]). Go sets no `SO_REUSEADDR` on Windows
  listeners ([`GOSRC/net/sockopt_windows.go`][go-sockopt]), and Microsoft
  asks servers to set `SO_EXCLUSIVEADDRUSE`; without it a second socket
  of the same user can bind the same port with `SO_REUSEADDR`
  ([SO_EXCLUSIVEADDRUSE][ms-exclusive]). **High** for the sources.
- **Tests.** Binary tests stop `cuttle serve` with
  `Process.Signal(SIGTERM)` (`internal/testenv/binary.go`), which fails on
  Windows. They need `CREATE_NEW_PROCESS_GROUP` and `CTRL_BREAK_EVENT`, as
  Go's own test does, or the stop request.

## 9. Running in the background

### Options

| | Windows service (`x/sys/windows/svc`) | Per-user service | Task Scheduler logon task | Run key or Startup folder |
| --- | --- | --- | --- | --- |
| Install needs admin | Yes: only Administrators "are able to open handles to the SCM that can be used by the CreateService" ([service security][ms-svcsec]) | Yes; templates are OS-defined (below) | No, for a task on one's own account ([MS-TSCH][ms-tsch], [security contexts][ms-tasksec]) | No |
| Runs as | LocalSystem by default, which sees the system profile (§6); a user account needs its password, and "Log on as a service" is restricted to built-in accounts by default ([service accounts][ms-svcacct], [log on as a service][ms-logonsvc]) | The logged-on user | The user (interactive or S4U logon) | The user |
| Starts | At boot | At logon | At the user's logon | After logon, possibly delayed: "The system does not provide guarantees about how promptly the programs in the Run key are run" ([Run keys][ms-runkey]) |
| Restart on failure | SCM recovery actions (`mgr.SetRecoveryActions`); a clean non-zero exit needs `SetRecoveryActionsOnNonCrashFailures(true)` ([`XSYS/windows/svc/mgr/recovery.go`][xsys-recovery]) | As for services | `RestartOnFailure` with `Interval` and `Count` ([RestartOnFailure][ms-restart]); whether it fires on a non-zero exit is **unverified** | None documented |
| Graceful stop | Stop control; about 20 s at shutdown, 125 s from the Services snap-in ([HandlerEx][ms-handlerex]) | As for services | End sends `WM_CLOSE`, then terminates ([AllowHardTerminate][ms-hardterm]) | None |
| Console window | None | None | A console binary in an interactive task most likely shows a window (Syncthing's practice; **medium**) | Same |

- **Per-user services** are created "based on templates defined in the
  registry" under `HKEY_LOCAL_MACHINE`, and the page lists only Windows'
  own services ([per-user services][ms-peruser]). `CreateServiceW`
  documents no per-user type ([CreateServiceW][ms-createsvc]), and
  `x/sys/windows` defines no `SERVICE_USER_*` constant. Not usable for
  third-party software. **Medium.**
- **Task Scheduler defaults would hurt a proxy.** "By default, a task will
  be stopped 72 hours after it starts to run … A value of PT0S will enable
  the task to run indefinitely" ([ExecutionTimeLimit][ms-exectime]);
  `DisallowStartIfOnBatteries` and `StopIfGoingOnBatteries` both default to
  true ([1][ms-battery1], [2][ms-battery2]). A logon trigger for any user
  needs admin, while one for the registering user does not
  ([MS-TSCH][ms-tsch]); `schtasks /sc onlogon` runs "whenever a user (any
  user) logs on" ([schtasks create][ms-schtasks]), so a standard user
  needs an XML task or `Register-ScheduledTask` with the user named in
  the trigger (inference, **unverified**). A non-admin "do[es] not need to
  specify a password … if you register the task to run under the security
  context of your account and you use the S4U or interactive logon type"
  ([security contexts][ms-tasksec]); an S4U task runs without a desktop,
  which would also avoid the console window (inference, **unverified**).
  **High** for the defaults.
- **Hiding the console otherwise.** `-H windowsgui` builds a GUI-subsystem
  binary ([`GOSRC/cmd/link/doc.go`][go-linkdoc]), which then has no
  standard handles ([GetStdHandle][ms-stdhandle]), so the CLI could not
  print. The console allocation policy `detached` needs Windows 11 24H2
  ([console allocation policy][ms-consolealloc]). **High.**
- **What projects do.** Syncthing recommends starting at logon through
  Task Scheduler or the Startup folder as "the preferred approach for
  almost any end-user scenario" and uses NSSM for services
  ([Syncthing autostart][syncthing-auto]). Tailscale installs a
  LocalSystem service with `x/sys/windows/svc/mgr` and nine restart
  actions ([install_windows.go][ts-svc]). Caddy uses `svc.Run`
  ([service_windows.go][caddy-svc]); WinSW sends Ctrl+C and waits up to
  15 s ([WinSW][winsw]). **High.**

### Fit with cuttle's model

The `brew services` model is a per-user agent that starts at login,
restarts after a crash, reads the user's XDG files, and stops with a
drain. The logon task is the closest fit for a standard user: no admin,
the user's own profile, start at logon, and a restart setting. It lacks a
graceful stop, which a control-channel stop request supplies, and its
restart-on-exit behavior needs a Windows check. A Windows service fits a
machine-wide gateway better than a per-user edge, needs admin, and runs
outside the user's profile, which the roadmap's non-goal "System-wide
installation" excludes on macOS (inference).

### Logs

- The Event Log needs a source registered under
  `HKEY_LOCAL_MACHINE\SYSTEM\CurrentControlSet\Services\EventLog`, which
  needs admin ([event sources][ms-eventsrc]). cuttle's own rotated log
  under `%LocalAppData%\cuttle` carries over. **High.**
- Nothing on Windows plays launchd's role of capturing stderr for
  configuration errors at start and for panics (0006 D7). Since Go 1.23,
  `runtime/debug.SetCrashOutput` writes "unhandled panics and other fatal
  errors" to an additional file ([`GOSRC/runtime/debug/stack.go`][go-crash]),
  which can take that role. **High** for the API.
- Rotation needs a rename that tolerates cuttle's own open handle: close,
  rename, and reopen, or open the log through `os.Root`, which shares
  delete access, and rename with `Root.Rename` (§6). **Inference.**

## 10. Distribution

### Channels

| | Scoop bucket | WinGet community repository | MSI | ZIP on GitHub Releases |
| --- | --- | --- | --- | --- |
| Where the manifest lives | A Git repository of JSON manifests; a `bucket/` directory is used when present ([Buckets][scoop-buckets], [buckets.ps1][scoop-buckets-ps1]), so the source repository can serve as the bucket (inference) | A pull request to `microsoft/winget-pkgs` per version: "Only one pull request per package version is allowed" ([manifest][ms-winget-manifest]); checks, antivirus scans, and a moderator ([repository][ms-winget-repo]) | — | — |
| Install | Per user, no admin, under `C:\Users\<user>\scoop` with shims on `PATH` ([README][scoop-readme]) | zip with a nested portable executable (client 1.5+), per user under `%LOCALAPPDATA%\Microsoft\WinGet\Packages`, linked into a `Links` directory on `PATH` ([installer schema][winget-installer], [settings][winget-settings], [portable spec][winget-portable-spec]) | WiX; per-user packages must not install services ([single package authoring][ms-msi-single]) | Manual, including `PATH` |
| Upgrade | `scoop update cuttle`; refuses while the program runs unless `IGNORE_RUNNING_PROCESSES` is set ([install.ps1][scoop-install-ps1]) | `winget upgrade`; a running portable reports the file in use ([portable spec][winget-portable-spec]) | Installer | Manual |
| Service or autostart | `post_install` runs PowerShell ([App manifests][scoop-manifest]); registering a task there is possible but unsourced | No script or service field in the schema; service setup belongs to an installer (**medium**) | `ServiceInstall`, per-machine only | — |
| Mark of the Web | Not set, per a former SmartScreen engineer's blog ([Lawrence][lawrence-motw]; **medium-low**) | Set: "An initial MotW is always set to URLZONE_INTERNET" ([DownloadFlow.cpp][winget-motw]) | Depends on the download | Set by browsers |
| What a release must provide | Per-architecture `url` and SHA-256 `hash` (`64bit`, `arm64`) ([App manifests][scoop-manifest]) | HTTPS installer URL at "the ISV's release location" and its SHA-256 ([policies][winget-policy]); GitHub release assets qualify | A built `.msi` | The zip |
| Tooling | None beyond the manifest | GoReleaser's open-source edition can open the pull request ([GoReleaser winget][goreleaser-winget]) | WiX 7 enforces its EULA, with a fee for organizations above $10,000 revenue ([OSMF][wix-osmf]); GoReleaser MSI is Pro-only ([GoReleaser msi][goreleaser-msi]) | None |

- Scoop's install check falls back from `arm64` to `64bit` on Windows 11
  when no `arm64` entry exists (manifest code, **medium**). A Scoop
  install moves to a new versioned directory on each update behind a
  `current` link (Scoop's layout, **unverified** here), which matters for
  a firewall rule that names the program path (§11).
- A self-hosted WinGet REST source needs a server (the reference uses
  Azure and CosmosDB), and adding a source "requires administrator
  privileges" ([winget source][winget-source]). **High.**

### What a release needs, and the push constraint

Every channel needs prebuilt `cuttle.exe` zips for amd64 and arm64 at a
stable HTTPS URL with their SHA-256. The source repository has no
workflows or GitHub Releases today. A workflow in `neutrospec/cuttle` on
`push: tags` can build the zips and attach them to the release of that
tag ([workflow events][gh-events]); its `GITHUB_TOKEN` is "limited to the
repository that contains your workflow" ([GITHUB_TOKEN][gh-token]), so it
creates no ref beyond the pushed tag. A Scoop manifest in the source
repository's `bucket/` directory changes only `main`. A separate bucket
repository or a WinGet pull request needs a token for another repository,
and each counts as a new outward-facing action that needs the user's
approval under [AGENTS.md][agents-landing]. **High** for the sources; the
fit is an inference.

### Architectures and Windows versions

- Go 1.21 and later require "Windows 10 and higher or Windows Server 2016
  and higher" ([MinimumRequirements][go-minreq], [Go 1.21][go121]);
  windows/arm64 exists since [Go 1.17][go117]. **High.**
- "Windows 10 on Arm also supports emulation, but only for x86 apps", while
  Windows 11 on Arm emulates x64 too ([x86 emulation][ms-armemu]). An
  amd64-only build would not run on Windows 10 on Arm. **High.**
- AF_UNIX needs Windows 10 1803 (§7), and `TCP_INITIAL_RTO_NO_SYN_RETRANSMISSIONS`
  build 16299 (§3).

### Signing and reputation

- Unsigned files that carry the Mark of the Web get "Windows protected
  your PC" and need "Run anyway"; reputation starts at zero "for each new
  version" of an unsigned file; "EV certificates no longer bypass
  SmartScreen" ([SmartScreen reputation][ms-smartscreen]). Files run from
  `cmd.exe` or PowerShell "do not trigger security checks or prompts"
  ([Lawrence][lawrence-motw], secondary). **High** for Microsoft's page.
- **Smart App Control blocks unsigned code everywhere:** "Smart App
  Control will block execution of unsigned files unless the file has a
  positive reputation. Smart App Control signature checks apply to all
  executable files, not just those downloaded from the Internet"
  ([SmartScreen reputation][ms-smartscreen]). "Recent Windows updates allow
  Smart App Control to be enabled without requiring a clean installation"
  ([What is Smart App Control][ms-sac]). On a machine where it enforces,
  an unsigned `cuttle.exe` from any channel will not run (inference).
  **High.**
- Go binaries draw antivirus false positives: "This is a common
  occurrence, especially on Windows machines, and is almost always a false
  positive" ([Go FAQ][go-faq-virus]). **High.**
- Options:
  - Azure Artifact Signing (renamed from Trusted Signing): from $9.99 per
    month; "Individual developers must be located in the United States or
    Canada", so individuals elsewhere are not eligible, while
    organizations in a list of countries need a legal entity and
    validation of 1–30 business days
    ([quickstart][ms-artifact], [SmartScreen reputation][ms-smartscreen]).
    **High.**
  - SignPath Foundation: free for open-source projects; "The code signing
    certificate is issued to SignPath Foundation. This means that SignPath
    Foundation is the publisher"; "Every release needs manual approval for
    signing"; binaries "must be built from source code in a verifiable
    way" ([SignPath terms][signpath]). **High.**
  - An OV certificate from a commercial CA (not researched in detail).

## 11. Listening on non-loopback addresses (0003 D9)

- Apps "issue a listen call", and without an allow rule "a dialog box
  prompts the user … the first time the app is launched or tries to
  communicate in the network". For a non-admin user, "block rules are
  created. It doesn't matter what option is selected"; an admin who
  answers No also gets block rules; the rules persist until deleted; and
  creating rules "require[s] user interaction and administrative
  privilege" ([firewall rules][ms-fwrules]). **High.**
- A gateway instance on Windows therefore needs an allow rule created by
  an administrator, for the program path or the listener port, and for the
  profile of the private-link interface. Public is "the default profile
  for unidentified networks", and the default blocks "all incoming
  traffic, unless solicited or matching a rule" ([Windows Firewall][ms-fw]);
  a VPN or overlay adapter is often unidentified (inference). A rule on a
  Scoop version directory would break at each update (inference). The
  command-line guide shows `-NotifyOnListen False` to turn the prompt off
  ([firewall command line][ms-fwcli]). **High** for the sources.
- **Loopback listeners.** No Microsoft page states that a listener on
  `127.0.0.1` raises no prompt. Go fixed a prompt in its test suite by
  using "a localhost-only port" ([Go commit f00c541][go-fwfix]); in
  [golang/go#64560][go64560] a loopback test still prompted, with a
  multicast listener involved. **Medium**; needs a Windows check, which
  also matters for the edge default `127.0.0.1:3128` and the admin
  listener.
- **Reserved ports.** Hyper-V and WinNAT reserve port ranges that make a
  `bind` fail with `WSAEACCES` (`netsh interface ipv4 show
  excludedportrange protocol=tcp`), usually in the dynamic range above
  49152 (community reports, e.g. [docker/for-win#9272][docker9272];
  **low**). 3128 and 3129 lie below it.
- Listeners should set `SO_EXCLUSIVEADDRUSE` through
  `ListenConfig.Control` (§8). **High** for Microsoft's guidance.

## 12. Clients on Windows

- **System proxy.** WinINET settings are "typically per-user", and "Most
  applications respect the WinINET proxy setting" ([IEInternals][ie-proxy]);
  the Settings page holds the address and the "Don't use the proxy server
  for local (intranet) addresses" box ([use a proxy][ms-proxyui]). WinHTTP
  keeps a separate setting, set with `netsh winhttp import proxy
  source=ie` or `set advproxy` ([netsh winhttp][ms-winhttp-netsh]), and
  Windows Update scans through WinHTTP first ([Windows Update proxy][ms-wu-proxy]).
  **High.**
- **Chrome and Edge** use "the system network settings", with WinINET as
  "the de facto system proxy settings on Windows"
  ([Chromium network settings][cr-netsettings]). Chromium's implicit
  bypass covers localhost names and link-local and unspecified literals,
  "on Windows we will also recognize `loopback`", and `<-loopback>`
  subtracts the implicit rules; `<local>` matches host names without a
  dot ([proxy.md][cr-proxy]). A `CONNECT` proxy on `127.0.0.1` works for
  these clients as on macOS, because the bypass concerns targets, not the
  proxy address (inference). **High.**
- **curl.exe** ships with Windows since build 17063 with Schannel
  ([curl for Windows][curl-ms]). It reads `http_proxy`, `HTTPS_PROXY`,
  `ALL_PROXY`, and `NO_PROXY`, and on Windows `HTTP_PROXY` works too
  because environment names are case-insensitive ([libcurl-env][curl-env]);
  no source says it reads the system proxy. `--cacert` with Schannel needs
  curl 7.60 ([curl manpage][curl-manpage]). **High.**
- **Certificate revocation bypasses cuttle.** Schannel checks revocation
  through CryptoAPI, which "internally uses the WinHTTP API to download"
  with WinHTTP's own proxy configuration, independent of the
  application's proxy ([CryptoAPI proxy][ms-capi-proxy]). A client that
  can reach the internet only through cuttle, with only `HTTPS_PROXY` set,
  most likely fails revocation and aborts unless it passes
  `--ssl-no-revoke` or `--ssl-revoke-best-effort` ([curl manpage][curl-manpage])
  or the server staples OCSP; with the system proxy pointing at cuttle,
  those fetches arrive as plain `http://` requests (inference). On an
  edge machine with direct access, the fetches go direct and skip
  cuttle's rules and interface lists (inference). **Medium.**
- **Store apps cannot use a loopback proxy.** "loopback connections for
  IPC are blocked by default for packaged applications", and exempting an
  app needs administrator privileges ([UWP IPC][ms-uwp-ipc]). Microsoft's
  networking support team: setting "WinHttp proxy / WinInet proxy … to
  the loopback address will lead to the traffic from any UWP applications
  that leverage those network components to be dropped by WFP. This is
  by-design behavior" ([network isolation][ms-netiso]). Setting the system
  proxy to cuttle on `127.0.0.1` therefore breaks packaged apps. **High.**
- **Local network permission.** Windows has no counterpart of Apple's
  local network privacy: "Desktop apps … are not affected by the setting
  that allows apps to have access to a capability" ([privacy settings][ms-privacy]),
  and no such permission was found (**medium**). [OI-0007][oi-7] has no
  Windows form. Chrome's Local Network Access prompt, from Chrome 142,
  covers requests "from the public network to a local network or loopback
  destination" ([Chrome LNA][chrome-lna]), and Edge's policy for it lists
  Windows ([Edge policy][edge-lna]). Chromium maps a proxied request's
  address space to unknown and treats unknown as public
  ([ip_address_space_util.cc][cr-ipspace]), consistent with the M1
  observation that Chrome sent a private literal through cuttle without an
  LNA request ([0003 D11][d3-11]). **High.**
- **A client on the host's own LAN address** is classified by 0003 D10 as
  remote, because only loopback peers are local. Whether the firewall
  treats such a connection as loopback is undocumented
  ([filtering condition flags][ms-wfpflags]). **Unverified.**

## 13. Dependencies

| Module | Windows support | Evidence |
| --- | --- | --- |
| `modernc.org/sqlite` v1.63.0 | windows/amd64 and windows/arm64 | `lib/sqlite_windows.go` is generated for windows/amd64 and carries `//go:build windows && (amd64 || arm64)`, so arm64 runs the amd64 transpilation (both are 64-bit LLP64); `modernc.org/libc` v1.80.1 has `libc_windows_amd64.go` and `libc_windows_arm64.go` with assembly. `internal/stats` cross-compiled for both. **High** for the build, **unverified** for arm64 behavior. |
| `golang.org/x/term` v0.47.0 | Yes | `term_windows.go`: `readPassword` clears `ENABLE_ECHO_INPUT` and `ENABLE_LINE_INPUT` with `SetConsoleMode` ([term_windows.go][xterm-win]). It needs a console handle; under a terminal without one, such as some MSYS terminals, `GetConsoleMode` fails (inference) and `--stdin` remains. **High.** |
| `golang.org/x/sys` v0.49.0 | Yes; indirect today | Already linked into the Windows build of `cmd/cuttle` through `x/term` and `modernc.org/libc` (`go list -deps` with `GOOS=windows`). Importing `x/sys/windows` or its `svc` packages makes it a direct requirement of the same version, not a new module. **High.** |
| `golang.org/x/crypto`, `github.com/BurntSushi/toml` | Pure Go | Cross-compiled with the rest. **High.** |

`x/sys/windows` v0.49.0 covers every Windows call the port needs:
`GetAdaptersAddresses`, `GetIfEntry2Ex` (`MibIfRow2`),
`GetIpForwardTable2` (`MibIpForwardRow2`, `Rows`), `GetIpInterfaceTable`,
`GetUnicastIpAddressTable`, the three `Notify*` calls,
`CancelMibChangeNotify2`, `NewCallback`, `SetsockoptInt` on a `Handle`,
`SecurityDescriptorFromString`, `GetNamedSecurityInfo`,
`SetNamedSecurityInfo`, `CreateFile`, `CreateDirectory`,
`CreateNamedPipe`, `MoveFileEx`, and `svc`, `svc/mgr`, and `svc/eventlog`.
It lacks `IP_UNICAST_IF`, `IPV6_UNICAST_IF`, `IfType` 53, 243, and 244,
the `InterfaceAndOperStatusFlags` bits, `SIO_TCP_INITIAL_RTO`, and
`ReplaceFile`, which cuttle would define with their header names, as
0008 D16 does for darwin. **High.**

**Probe.** A scratch program called `NotifyIpInterfaceChange` with a
callback from `windows.NewCallback`, `GetAdaptersAddresses` with
`GetIfEntry2Ex`, `GetIpForwardTable2`, a `net.Dialer.Control` that sets
`IP_UNICAST_IF` with the index in network byte order and `IPV6_UNICAST_IF`
in host order, `net.Listen("unix", …)`, `SetNamedSecurityInfo` with a
protected DACL from SDDL, and `svc.IsWindowsService`. It built with
`CGO_ENABLED=0` for windows/amd64 and windows/arm64;
`CGO_ENABLED=1 go list -deps -f '{{if .CgoFiles}}{{.ImportPath}}{{end}}'`
listed no package; and `go version -m` showed `CGO_ENABLED=0` with
`golang.org/x/sys v0.49.0` as the only dependency. It was not run.

## 14. Tests and gates (0007)

### Tests that assume Unix

| Assumption | Where |
| --- | --- |
| Mode bits: `Chmod` and expected `0o600`/`0o700` | `cmd/cuttle` (`main`, `serve`, `control`, `admin`, `dashboard`, `stats`, `interfaces`, `notsynced` tests), `internal/admin` (most tests), `internal/config`, `internal/paths`, `internal/control`, `internal/logx`, `internal/stats`, `internal/testenv`, `tools/mockenv/disclosure_test.go` |
| `/tmp` paths for short socket paths | `cmd/cuttle/main_test.go`, `internal/paths`, `internal/testenv`, `internal/control`, `tools/mockenv/disclosure_test.go` |
| `SIGTERM`, `SIGHUP`, `Process.Signal` | `cmd/cuttle` binary tests through `testenv` |
| Unix sockets | `cmd/cuttle/control_test.go`, `internal/control/control_test.go` |
| Symbolic links (need Developer Mode or elevation) | `internal/config/config_test.go`, `internal/admin/backup_test.go`, `internal/control/control_test.go` |
| `/usr/bin/curl`, `CUTTLE_CURL` | `internal/proxy/http_test.go`, `tools/mockenv` tests |
| FIFO, `IP_BOUND_IF`, darwin notice sockets | §1 |

### The mock environment

- Portable as designed: mocks listen on `127.0.0.1:0`, `testenv.Net`
  translates test addresses to those listeners in-process, name
  resolution is a map in `testenv.Net`, and the interface source and
  timers are injected ([0007 D3][d7-3]). None of it touches the system
  resolver or routing. **High** (code).
- Not portable: the binary-test sandbox through `XDG_*` and a `/tmp`
  runtime directory ([0007 D4][d7-4]), the curl client of
  [0007 D5][d7-5], and headless Chrome. Chrome on Windows takes its
  DevTools pipe as two handle values in `--remote-debugging-io-pipes`
  ([devtools_agent_host_impl.cc][cr-iopipes], **medium**), which Go can
  pass with `SysProcAttr.AdditionalInheritedHandles`
  ([`GOSRC/syscall/exec_windows.go`][go-execsys]). **High** for Go.
- The tests' curl runs with `PATH=/usr/bin:/bin` and a temporary `HOME`;
  on Windows Go adds `SYSTEMROOT` to a child's environment when it is
  missing ([`GOSRC/os/exec/exec.go`][go-exec]), but the curl path, `-w`
  formats, and `--cacert` with Schannel need a Windows run. **Unverified.**

### A Windows CI job

- GitHub-hosted runners: `windows-2025` (also `windows-latest` since
  September 2025) and `windows-2022` for amd64, and `windows-11-arm` for
  arm64, free for public repositories ([runner images][gh-images],
  [arm64 GA][gh-arm64-ga], [hosted runners][gh-hosted]). The
  `windows-2025` image caches Go 1.27.4; `windows-11-arm` defaults to Go
  1.24, so the job must pin Go with `setup-go`. Chrome and Edge are
  preinstalled; curl.exe ships with Windows ([curl on Windows][ms-curl]).
  **High.**
- Runners "run as administrators with User Account Control (UAC)
  disabled" ([hosted runners][gh-hosted]). Symbolic-link tests pass there,
  and owner and DACL checks may see `BUILTIN\Administrators` as the owner
  of new files (§6), so a pass on CI does not prove the standard-user
  case (inference). **High** for the source.
- The race detector exists on windows/amd64 but not windows/arm64
  ([`GOSRC/internal/platform/supported.go`][go-race]), and on Windows
  `-race` requires cgo ([`GOSRC/cmd/go/internal/work/init.go`][go-workinit]:
  "On macOS, -race does not require cgo"), so the T1 job needs
  `CGO_ENABLED=1` and a C compiler on amd64 and runs without `-race` on
  arm64. Whether the image provides that compiler was not checked.
  **High** for Go, **unverified** for the image.
- From 2026-11-30 the images' `D:` drive uses ReFS, and the arm64
  workspace moves to `D:` ([runner images][gh-images]). The AF_UNIX
  socket file is an NTFS reparse point (§7); sockets on ReFS are
  **unverified**, so tests should keep sockets under the system temporary
  directory on `C:`.
- `scripts/gate` is POSIX `sh`; on Windows runners `shell: bash` uses Git
  for Windows' Bash (GitHub workflow syntax; not fetched here, **medium**).
- **Evidence timing.** A workflow on `push: branches: [main]`, `push:
  tags`, and `workflow_dispatch` suffices for builds, tests, and release
  assets ([workflow events][gh-events]), and a manual run needs the file
  on the default branch. Because agents push only `main` and tags, a
  Windows CI run happens only after a change lands; candidates cannot get
  Windows evidence before review unless the user runs the checks on a
  Windows machine (inference from AGENTS.md).
- Cheap now: `GOOS=windows GOARCH=amd64|arm64 go vet ./...` and `go build
  ./...` run on macOS and catch build blockers before any Windows run.

## macOS-specific points and their Windows equivalents

| Design point | macOS mechanism | Windows equivalent | Confidence | § |
| --- | --- | --- | --- | --- |
| [0008 D3][d8-3] identity | MAC, BSD name | MAC; alias (editable), GUID, or LUID | High | 2 |
| 0008 D3 kind | `SIOCGIFFUNCTIONALTYPE` | `PhysicalMediumType`, `IfType`, `MIB_IF_ROW2` flags; phones look wired | Medium | 2 |
| [0008 D4][d8-4] link | `SIOCGIFMEDIA` | `OperStatus`, `MediaConnectState` | High | 2 |
| 0008 D4 default route, primary | Routing dump, `RTF_IFSCOPE` | `GetIpForwardTable2`; lowest effective metric; `DisableDefaultRoutes` | High | 2 |
| [0008 D5][d8-5] notices | Routing and kernel event sockets | `Notify*Change` callbacks, registered once | High; link events Medium | 2 |
| [0008 D7][d8-7] bound dial | `IP_BOUND_IF` | `IP_UNICAST_IF` (strictness unverified); source bind under strong host | Medium | 3 |
| [0008 D8][d8-8] errors | `errno` | `WSAE*` from `x/sys/windows`; refused takes ~1–2 s | High | 3 |
| [0008 D13][d8-13] DNS | `getaddrinfo`, primary only | `GetAddrInfoW`, multi-adapter DNS Client, NRPT | High | 5 |
| [0003 D9][d3-9] listeners | No prompt for loopback | Firewall prompt and admin rule for non-loopback; loopback unverified | High / Medium | 11 |
| [0003 D11][d3-11] `self` | `getifaddrs` | `GetAdaptersAddresses` | High | 4 |
| [0003 D12][d3-12] `RLIMIT_NOFILE` | Raised to the hard limit | No descriptor limit of that kind; status field needs a Windows meaning | High | 1 |
| [0004 D7][d4-7] atomic write | `rename`, directory `fsync` | `MoveFileEx` or `Root.Rename` (POSIX semantics); no directory flush | High / Unverified | 6 |
| [0006 D1][d6-1] paths | XDG under `HOME` | `%LocalAppData%`, `%AppData%`; no `HOME` | High | 6 |
| [0006 D2][d6-2] permissions | umask 077, modes, uid | Protected DACLs, owner SID | High / Medium | 6 |
| [0006 D4][d6-4] control socket | Unix socket in a 0700 directory | AF_UNIX in an owner-only DACL directory, or a named pipe | High / Unverified | 7 |
| [0006 D6][d6-6] signals | `SIGTERM` drain, `SIGHUP` reload | Ctrl+C, console close (5 s), service controls; a stop request; reload over control only | High | 8 |
| [0006 D7][d6-7] logging | Own rotation; launchd stderr | Own rotation with delete sharing; `debug.SetCrashOutput` | High | 9 |
| [0006 D8][d6-8] packaging and service | Homebrew tap, `brew services` LaunchAgent | Scoop bucket or WinGet; logon task or Windows service | High / Medium | 9, 10 |
| [0005 D6][d5-6] password file | Mode 0600, `x/term` | DACL check; `x/term` on a console | High | 6, 13 |
| [0007 D5][d7-5] curl | `/usr/bin/curl` (SecureTransport or LibreSSL) | `curl.exe` with Schannel; revocation through WinHTTP | High | 12 |
| [0007 D7][d7-7] gates | macOS T0, T1 with `-race` | Windows job after landing; `-race` needs cgo on amd64, absent on arm64 | High | 14 |
| [0007 D8][d7-8] Chrome | `--remote-debugging-pipe` on fds 3, 4 | `--remote-debugging-io-pipes` with inherited handles | Medium | 14 |
| [OI-0007][oi-7] | Local network privacy | None for desktop apps | Medium | 12 |
| UI and messages | "this Mac", "BSD name", `lo0` | Platform-neutral wording | High | 1 |

## Risks, ranked

1. **Silent misbehavior after a clean build.** Error-number comparisons,
   mode checks, `HOME`, rotation, and signals compile and fail at run
   time (§1). Likelihood certain without Windows tests; impact: no start,
   no failover, wrong outcomes. Mitigation: per-OS error and permission
   code with tests that run on Windows.
2. **Bound dials may not restrict egress.** If `IP_UNICAST_IF` only steers
   route selection, pinned traffic could leave through another interface
   or a VPN, breaking 0008 D6's restriction and the cost control it
   serves (§3). Unverified.
3. **No pre-landing Windows evidence.** With no Windows machine and CI
   only on `main` and tags, every Windows defect is found after landing,
   and admin runners hide standard-user permission defects (§14).
4. **Control socket and file security on Windows rest on DACL behavior
   that no source settles**, such as socket-file inheritance and the owner
   of files created by an elevated user (§6, §7).
5. **Unsigned binaries.** Smart App Control blocks them outright, and
   antivirus false positives are common for Go binaries (§10). Signing
   needs money, an eligible identity, or a third-party publisher name.
6. **Background operation.** No per-user agent equivalent: Task Scheduler
   defaults stop a long-running proxy after 72 hours or on battery, its
   End stops without a drain, and its restart behavior is unverified;
   services need admin and the system profile (§9).
7. **Interface identity and kind.** No stable short name, phones that
   look like Ethernet, virtual adapters with `IfType` 6, and undocumented
   iPhone behavior (§2).
8. **Name lookups reach every network's resolver** through the DNS
   Client's multi-adapter fallback and smart multi-homed resolution,
   unlike macOS's primary-only lookups (§5).
9. **System proxy on loopback breaks packaged apps**, and revocation
   fetches bypass cuttle (§12).
10. **Gateway instances need an administrator's firewall rule**, and a
    standard user's prompt silently creates block rules (§11).
11. **Refused connections take one to two seconds** instead of failing at
    once (§3).
12. **Reserved port ranges** can make a chosen port unavailable (§11).
    Low.

## Design questions

Recommendations are the researcher's; the designer and the user decide.

1. **Target versions and architectures.** Recommendation: Windows 11 and
   Windows 10 22H2, amd64 and arm64, both native builds; no Windows
   Server target. Go needs Windows 10, AF_UNIX needs 1803, and Windows 10
   on Arm cannot emulate amd64.
2. **Is interface selection part of the first Windows milestone?**
   Recommendation: no. Ship the proxy core, upstreams, exposure, live
   operation, statistics, and the admin UI first, with `[[interface]]`
   refused on Windows by a clear validation error, and add interface
   selection as a later stage after checks W1–W6 settle `IP_UNICAST_IF`
   and the notices. If the user needs it at once, the stage should state
   on Windows only what the checks prove.
3. **Bound-dial mechanism.** Recommendation: `IP_UNICAST_IF` and
   `IPV6_UNICAST_IF` with an explicit check that the bound interface holds
   a default route of the family before the dial, so that the "no route"
   case is decided by cuttle's table rather than by an undocumented error.
   Evaluate adding a source-address bind if W1 shows that egress is not
   restricted.
4. **Identity keys on Windows.** Recommendation: keep `mac` as the primary
   key and `kind` as the guard. On Windows, `device` matches the
   interface alias that `cuttle interfaces` shows, with the 0008 D6
   warning extended, because the alias is editable; do not expose GUIDs or
   LUIDs in the configuration unless W5 shows MACs are unreliable.
5. **Kind mapping.** Recommendation: `PhysicalMediumType` first (802.11 →
   `wifi`, WirelessWan → `cellular`, 802.3 → `wired`), then `IfType`, and
   virtual adapters (no hardware flag or connector) as `other`. Tethered
   phones are `wired` until W5 shows otherwise.
6. **Paths.** Recommendation: everything under `%LocalAppData%\cuttle`,
   because the configuration is machine-specific, with `XDG_*` values
   still honored when set, so the tests' sandbox and power users keep
   working. `cuttle paths` names the source as today.
7. **Owner-only files.** Recommendation: create files and directories
   with a protected DACL for the user and SYSTEM (and Administrators, if
   W7 shows elevated ownership needs it), and on load refuse a file whose
   owner is not the user (or Administrators) or whose DACL grants write or
   `WRITE_DAC` to anyone else. Message texts drop `chmod`.
8. **Control endpoint.** Recommendation: AF_UNIX under an owner-only
   directory in `%LocalAppData%\cuttle`, keeping the HTTP API; fall back to
   a named pipe on `x/sys/windows` only if W8 shows the socket does not
   inherit the directory's DACL or write access is not enforced.
9. **Stop and reload.** Recommendation: add a stop request on the control
   socket (for example `POST /v1/stop` and `cuttle stop`) with the D6
   drain; reload only over the control socket and the admin page; Ctrl+C
   and console close keep the signal path.
10. **Background model.** Recommendation: a per-user Task Scheduler logon
    task that `cuttle` registers and removes itself (for example `cuttle
    service install|uninstall`, writing task XML for `schtasks`), with
    `ExecutionTimeLimit` `PT0S`, both battery settings off,
    `IgnoreNew` for multiple instances, restart on failure, and S4U or
    another console-free start if W11 confirms it. No Windows service in
    the first milestone, because it needs admin and the system profile.
11. **Distribution.** Recommendation: zips for amd64 and arm64 built by a
    workflow on tag pushes and attached to the source repository's
    release, plus a Scoop manifest in the source repository's `bucket/`
    directory; WinGet later, since each release needs a third-party pull
    request.
12. **Signing.** Recommendation: the user decides between SignPath
    Foundation (free, publisher name is the foundation, manual approval
    per release), Azure Artifact Signing (paid; individuals outside the
    United States and Canada are not eligible, and an organization needs a
    legal entity in a listed country), or shipping unsigned with a
    documented Smart App Control
    limitation.
13. **Gateway instances on Windows.** Recommendation: support the edge
    role first; document the administrator firewall rule for a gateway
    and test it in a later stage.
14. **Evidence model.** Recommendation: add the Windows cross-compile and
    cross-vet to T0 on macOS now; run a Windows T0/T1 job on `main` after
    each landing as a post-landing gate whose failure reopens the task;
    and run checks W1–W12 on a Windows machine with the user at the
    milestone, as the device check I20 does on macOS.
15. **Refused-connection delay.** Recommendation: keep Windows' default
    and document it; revisit `TCP_INITIAL_RTO_NO_SYN_RETRANSMISSIONS` only
    if W4 shows a user-visible cost.
16. **Log rotation and crash output.** Recommendation: open the log
    through `os.Root` and rotate with `Root.Rename`, or close before the
    rename, and set `debug.SetCrashOutput` to a file next to the log.
17. **System proxy guidance.** Recommendation: document per-application
    proxy settings and the packaged-app limitation instead of recommending
    the system proxy on loopback.

## Verification on Windows

Each check is the smallest that settles its question. None needs a LAN
address except where noted. W1–W6 need the user's adapters and phones;
the rest run on any Windows 11 machine or VM, and W7, W8, and W11 need a
standard (non-admin) user account.

1. **W1 — `IP_UNICAST_IF` strictness.** With Ethernet primary and Wi-Fi
   connected, a TCP connect bound to Wi-Fi to a public test host the user
   controls; record the interface the flow uses (`Get-NetTCPConnection`
   with the local address, or `pktmon`). Repeat to a destination that only
   the Ethernet subnet's on-link route reaches, and with a full-tunnel VPN
   up.
2. **W2 — No-route errors.** Bound connects through an interface with no
   default route, with no IPv4 address, with no IPv6 default route, and
   with an index that does not exist; record the error at `setsockopt` and
   at `connect`, and its timing.
3. **W3 — Byte order.** `IP_UNICAST_IF` with the index in host order fails
   `setsockopt`; in network order it succeeds and `getsockopt` returns the
   index in host order.
4. **W4 — Refused and silent destinations.** Time a refused connect to a
   remote closed port with and without `SIO_TCP_INITIAL_RTO`, and confirm
   the error is `WSAECONNREFUSED`.
5. **W5 — Adapter rows.** For Wi-Fi, two USB Ethernet adapters, an iPhone
   over USB, and an Android phone over USB, record `IfType`,
   `PhysicalMediumType`, the `MIB_IF_ROW2` flags, MAC length, and whether
   the alias, GUID, LUID, and MAC survive replugging into another port and
   a reboot. No values are recorded in tracked files.
6. **W6 — Notices.** With the scratch probe's callbacks and timestamps,
   record which notices arrive for a cable pull, adapter removal, Wi-Fi
   disconnect, phone tethering off, and a VPN connecting.
7. **W7 — Default ACLs and owners.** Run `icacls` on a new file and
   directory under `%AppData%` and `%LocalAppData%` as a standard user and
   as an elevated administrator; record the inherited entries and the
   owner. Check whether a second standard user can read them.
8. **W8 — AF_UNIX security.** Create the control directory with a
   protected owner-only DACL, listen on a socket inside it, and record the
   socket file's DACL (`icacls`), `os.Stat` mode, and whether a second
   standard user can connect; repeat with a DACL that denies write.
9. **W9 — Rename under readers.** `os.Rename` and `Root.Rename` over a
   target held open by `os.Open`, by `Get-Content -Wait`, and by Notepad;
   rotation of a log opened through `os.Root` while cuttle writes; record
   the errors.
10. **W10 — Directory sync.** `os.Open(dir)` followed by `Sync()`; record
    the error.
11. **W11 — Logon task.** As a standard user, register a logon task for
    cuttle with the recommended settings, interactive and S4U; record
    whether a console window appears, whether a non-zero exit and a crash
    are restarted, what End does, and whether logoff gives any event.
12. **W12 — Firewall.** Start `cuttle serve` on `127.0.0.1:3128` and the
    admin listener as a standard user and record whether a prompt
    appears; then on a non-loopback address, and record the rules created
    (`Get-NetFirewallRule`).
13. **W13 — Clients.** Chrome and Edge with the system proxy set to
    cuttle on `127.0.0.1`, curl.exe with `HTTPS_PROXY`, and the
    `mockenv` M1 check adapted to Windows; record revocation behavior with
    and without `--ssl-revoke-best-effort`, and whether a Store app
    (for example Microsoft Store) loses connectivity.
14. **W14 — Console password prompt.** `cuttle admin passwd` in Windows
    Terminal, PowerShell, `cmd.exe`, and Git Bash.
15. **W15 — DNS fan-out.** With two adapters, resolve a name that only
    the second adapter's resolver answers, and capture which servers
    receive the query (`pktmon` on port 53); record the timing.
16. **W16 — CI.** On `windows-2025` and `windows-11-arm`, T0 and T1 of
    the ported tree; `-race` on amd64 with the image's C compiler; socket
    tests on `C:` and on the ReFS `D:` drive.

[go-addrsel]: https://github.com/golang/go/blob/go1.27.4/src/net/addrselect.go
[go-asm]: https://github.com/golang/go/blob/go1.27.4/src/runtime/asm_amd64.s
[go-atwin]: https://github.com/golang/go/blob/go1.27.4/src/internal/syscall/windows/at_windows.go
[go-cgounix]: https://github.com/golang/go/blob/go1.27.4/src/net/cgo_unix.go
[go-conf]: https://github.com/golang/go/blob/go1.27.4/src/net/conf.go
[go-crash]: https://github.com/golang/go/blob/go1.27.4/src/runtime/debug/stack.go
[go-ctrl]: https://github.com/golang/go/blob/go1.27.4/src/runtime/os_windows.go
[go-dnscfgwin]: https://github.com/golang/go/blob/go1.27.4/src/net/dnsconfig_windows.go
[go-exec]: https://github.com/golang/go/blob/go1.27.4/src/os/exec/exec.go
[go-execsys]: https://github.com/golang/go/blob/go1.27.4/src/syscall/exec_windows.go
[go-execwin]: https://github.com/golang/go/blob/go1.27.4/src/os/exec_windows.go
[go-fdwin]: https://github.com/golang/go/blob/go1.27.4/src/net/fd_windows.go
[go-godebug]: https://github.com/golang/go/blob/go1.27.4/doc/godebug.md
[go-hookwin]: https://github.com/golang/go/blob/go1.27.4/src/net/hook_windows.go
[go-ifwin]: https://github.com/golang/go/blob/go1.27.4/src/net/interface_windows.go
[go-iswin]: https://github.com/golang/go/blob/go1.27.4/src/internal/syscall/windows/syscall_windows.go
[go-linkdoc]: https://github.com/golang/go/blob/go1.27.4/src/cmd/link/doc.go
[go-lookupwin]: https://github.com/golang/go/blob/go1.27.4/src/net/lookup_windows.go
[go-neterr]: https://github.com/golang/go/blob/go1.27.4/src/net/error_windows.go
[go-osfile]: https://github.com/golang/go/blob/go1.27.4/src/os/file.go
[go-osproc]: https://github.com/golang/go/blob/go1.27.4/src/os/proc.go
[go-ostypes]: https://github.com/golang/go/blob/go1.27.4/src/os/types_windows.go
[go-race]: https://github.com/golang/go/blob/go1.27.4/src/internal/platform/supported.go
[go-robustio]: https://github.com/golang/go/tree/go1.27.4/src/cmd/internal/robustio
[go-rtsys]: https://github.com/golang/go/blob/go1.27.4/src/runtime/syscall_windows.go
[go-sigtest]: https://github.com/golang/go/blob/go1.27.4/src/os/signal/signal_windows_test.go
[go-sigtypes]: https://github.com/golang/go/blob/go1.27.4/src/syscall/types_windows.go
[go-sockopt]: https://github.com/golang/go/blob/go1.27.4/src/net/sockopt_windows.go
[go-syswin]: https://github.com/golang/go/blob/go1.27.4/src/syscall/syscall_windows.go
[go-unixposix]: https://github.com/golang/go/blob/go1.27.4/src/net/unixsock_posix.go
[go-unixsock]: https://github.com/golang/go/blob/go1.27.4/src/net/unixsock.go
[go-unixtest]: https://github.com/golang/go/blob/go1.27.4/src/net/unixsock_test.go
[go-winver]: https://github.com/golang/go/blob/go1.27.4/src/internal/syscall/windows/version_windows.go
[go-workinit]: https://github.com/golang/go/blob/go1.27.4/src/cmd/go/internal/work/init.go
[go-zerr]: https://github.com/golang/go/blob/go1.27.4/src/syscall/zerrors_windows.go
[go-faq-virus]: https://go.dev/doc/faq#virus
[go-fwfix]: https://go.googlesource.com/go/+/f00c541
[go-minreq]: https://go.dev/wiki/MinimumRequirements
[go-signal-win]: https://pkg.go.dev/os/signal#hdr-Windows
[go114]: https://go.dev/doc/go1.14
[go117]: https://go.dev/doc/go1.17
[go121]: https://go.dev/doc/go1.21
[go123]: https://go.dev/doc/go1.23
[go125]: https://go.dev/doc/go1.25
[go126]: https://go.dev/doc/go1.26
[go23366]: https://github.com/golang/go/issues/23366
[go26072]: https://github.com/golang/go/issues/26072
[go31360]: https://github.com/golang/go/issues/31360
[go32088]: https://github.com/golang/go/issues/32088#issuecomment-540096478
[go33357]: https://github.com/golang/go/issues/33357
[go33357c]: https://github.com/golang/go/issues/33357#issuecomment-855226842
[go34171]: https://github.com/golang/go/issues/34171
[go34681]: https://github.com/golang/go/issues/34681#issuecomment-574782746
[go39293]: https://github.com/golang/go/issues/39293
[go45621]: https://github.com/golang/go/issues/45621
[go64560]: https://github.com/golang/go/issues/64560
[xsys-recovery]: https://github.com/golang/sys/blob/v0.49.0/windows/svc/mgr/recovery.go
[xsys-sys]: https://github.com/golang/sys/blob/v0.49.0/windows/syscall_windows.go
[xsys-types]: https://github.com/golang/sys/blob/v0.49.0/windows/types_windows.go
[xterm-win]: https://github.com/golang/term/blob/v0.47.0/term_windows.go
[winio]: https://github.com/microsoft/go-winio
[ms-addrinfoex3]: https://learn.microsoft.com/en-us/windows/win32/api/ws2def/ns-ws2def-addrinfoex3
[ms-autometric]: https://learn.microsoft.com/en-us/troubleshoot/windows-server/networking/automatic-metric-for-ipv4-routes
[ms-cableguy]: https://learn.microsoft.com/en-us/previous-versions/technet-magazine/cc137807(v=msdn.10)
[ms-dnsq]: https://learn.microsoft.com/en-us/windows-server/networking/dns/queries-lookups
[ms-dnsqreq]: https://learn.microsoft.com/en-us/windows/win32/api/windns/ns-windns-dns_query_request
[ms-dnstimeout]: https://learn.microsoft.com/en-us/troubleshoot/windows-server/networking/dns-client-resolution-timeouts
[ms-fwdrow2]: https://learn.microsoft.com/en-us/windows/win32/api/netioapi/ns-netioapi-mib_ipforward_row2
[ms-gaa]: https://learn.microsoft.com/en-us/windows/win32/api/iphlpapi/nf-iphlpapi-getadaptersaddresses
[ms-iaa]: https://learn.microsoft.com/en-us/windows/win32/api/iptypes/ns-iptypes-ip_adapter_addresses_lh
[ms-ifinfo]: https://learn.microsoft.com/en-us/windows-hardware/drivers/ddi/ndis/ns-ndis-_net_if_information
[ms-ifrow2]: https://learn.microsoft.com/en-us/windows/win32/api/netioapi/ns-netioapi-mib_if_row2
[ms-ip6opts]: https://learn.microsoft.com/en-us/windows/win32/winsock/ipproto-ipv6-socket-options
[ms-ipifrow]: https://learn.microsoft.com/en-us/windows/win32/api/netioapi/ns-netioapi-mib_ipinterface_row
[ms-ipopts]: https://learn.microsoft.com/en-us/windows/win32/winsock/ipproto-ip-socket-options
[ms-ipv6cfg]: https://learn.microsoft.com/en-us/troubleshoot/windows-server/networking/configure-ipv6-in-windows
[ms-mbattr]: https://learn.microsoft.com/en-us/windows-hardware/drivers/network/mb-adapter-general-attribute-requirements
[ms-mbinf]: https://learn.microsoft.com/en-us/windows-hardware/drivers/network/mb-miniport-driver-inf-requirements
[ms-ndisif]: https://learn.microsoft.com/en-us/windows-hardware/drivers/network/ndis-network-interface-services
[ms-notifyif]: https://learn.microsoft.com/en-us/windows/win32/api/netioapi/nf-netioapi-notifyipinterfacechange
[ms-operstate]: https://learn.microsoft.com/en-us/windows-hardware/drivers/ddi/ntddndis/ns-ntddndis-_ndis_oper_state
[ms-physmed]: https://learn.microsoft.com/en-us/windows-hardware/drivers/network/oid-gen-physical-medium
[ms-randmac]: https://support.microsoft.com/en-us/windows/how-to-use-random-hardware-addresses-in-windows-ac58de34-35fc-31ff-c650-823fc48eb1bc
[ms-rename]: https://learn.microsoft.com/en-us/powershell/module/netadapter/rename-netadapter
[ms-rndisinf]: https://learn.microsoft.com/en-us/windows-hardware/drivers/network/remote-ndis-inf-template
[ms-rto]: https://learn.microsoft.com/en-us/windows/win32/api/mstcpip/ns-mstcpip-tcp_initial_rto_parameters
[ms-smhnr]: https://learn.microsoft.com/en-us/windows/client-management/mdm/policy-csp-admx-dnsclient
[ms-usbclass]: https://learn.microsoft.com/en-us/windows-hardware/drivers/usbcon/supported-usb-classes
[ms-vpndns]: https://learn.microsoft.com/en-us/windows/security/operating-system-security/network-security/vpn/vpn-name-resolution
[ms-wfpflags]: https://learn.microsoft.com/en-us/windows/win32/fwp/filtering-condition-flags-
[ms-wsaerr]: https://learn.microsoft.com/en-us/windows/win32/winsock/windows-sockets-error-codes-2
[kb175523]: https://techshelps.github.io/MSDN/KB/Source/win32sdk/q175523.htm
[ms-1803]: https://devblogs.microsoft.com/commandline/windows10v1803/
[ms-acestr]: https://learn.microsoft.com/en-us/windows/win32/secauthz/ace-strings
[ms-afunix]: https://devblogs.microsoft.com/commandline/af_unix-comes-to-windows/
[ms-createfile]: https://learn.microsoft.com/en-us/windows/win32/api/fileapi/nf-fileapi-createfilew
[ms-filesec]: https://learn.microsoft.com/en-us/windows/win32/fileio/file-security-and-access-rights
[ms-flush]: https://learn.microsoft.com/en-us/windows/win32/api/fileapi/nf-fileapi-flushfilebuffers
[ms-localsystem]: https://learn.microsoft.com/en-us/windows/win32/services/localsystem-account
[ms-newdacl]: https://learn.microsoft.com/en-us/windows/win32/secauthz/dacl-for-a-new-object
[ms-owner]: https://learn.microsoft.com/en-us/windows/win32/secauthz/owner-of-a-new-object
[ms-pipe]: https://learn.microsoft.com/en-us/windows/win32/api/winbase/nf-winbase-createnamedpipea
[ms-pipesec]: https://learn.microsoft.com/en-us/windows/win32/ipc/named-pipe-security-and-access-rights
[ms-renameinfo]: https://learn.microsoft.com/en-us/windows-hardware/drivers/ddi/ntifs/ns-ntifs-_file_rename_information
[ms-replacefile]: https://learn.microsoft.com/en-us/windows/win32/api/winbase/nf-winbase-replacefilea
[ms-sddl]: https://learn.microsoft.com/en-us/windows/win32/secauthz/security-descriptor-string-format
[ms-symlink]: https://learn.microsoft.com/en-us/windows/win32/api/winbase/nf-winbase-createsymboliclinkw
[ms-sysprofile]: https://learn.microsoft.com/en-us/defender-endpoint/microsoft-defender-antivirus-exclusions-overview
[ms-txf]: https://learn.microsoft.com/en-us/windows/win32/fileio/deprecation-of-txf
[oldnew-appdata]: https://devblogs.microsoft.com/oldnewthing/20050701-09/?p=35133
[ms-consolealloc]: https://learn.microsoft.com/en-us/windows/console/console-allocation-policy
[ms-controlsvc]: https://learn.microsoft.com/en-us/windows/win32/api/winsvc/nf-winsvc-controlservice
[ms-createsvc]: https://learn.microsoft.com/en-us/windows/win32/api/winsvc/nf-winsvc-createservicew
[ms-eventsrc]: https://learn.microsoft.com/en-us/windows/win32/eventlog/event-sources
[ms-exclusive]: https://learn.microsoft.com/en-us/windows/win32/winsock/using-so-reuseaddr-and-so-exclusiveaddruse
[ms-exectime]: https://learn.microsoft.com/en-us/windows/win32/taskschd/tasksettings-executiontimelimit
[ms-battery1]: https://learn.microsoft.com/en-us/windows/win32/taskschd/tasksettings-disallowstartifonbatteries
[ms-battery2]: https://learn.microsoft.com/en-us/windows/win32/taskschd/tasksettings-stopifgoingonbatteries
[ms-gencc]: https://learn.microsoft.com/en-us/windows/console/generateconsolectrlevent
[ms-handler]: https://learn.microsoft.com/en-us/windows/console/handlerroutine
[ms-handlerex]: https://learn.microsoft.com/en-us/windows/win32/api/winsvc/nc-winsvc-lphandler_function_ex
[ms-hardterm]: https://learn.microsoft.com/en-us/windows/win32/taskschd/tasksettings-allowhardterminate
[ms-logonsvc]: https://learn.microsoft.com/en-us/previous-versions/windows/it-pro/windows-10/security/threat-protection/security-policy-settings/log-on-as-a-service
[ms-mutex]: https://learn.microsoft.com/en-us/windows/win32/api/synchapi/nf-synchapi-createmutexw
[ms-peruser]: https://learn.microsoft.com/en-us/windows/application-management/per-user-services-in-windows
[ms-preshut]: https://learn.microsoft.com/en-us/windows/win32/api/winsvc/ns-winsvc-service_preshutdown_info
[ms-restart]: https://learn.microsoft.com/en-us/windows/win32/taskschd/taskschedulerschema-restartonfailure-settingstype-element
[ms-runkey]: https://learn.microsoft.com/en-us/windows/win32/setupapi/run-and-runonce-registry-keys
[ms-schtasks]: https://learn.microsoft.com/en-us/windows-server/administration/windows-commands/schtasks-create
[ms-setctrl]: https://learn.microsoft.com/en-us/windows/console/setconsolectrlhandler
[ms-stdhandle]: https://learn.microsoft.com/en-us/windows/console/getstdhandle
[ms-svcacct]: https://learn.microsoft.com/en-us/windows/win32/services/service-user-accounts
[ms-svcsec]: https://learn.microsoft.com/en-us/windows/win32/services/service-security-and-access-rights
[ms-tasksec]: https://learn.microsoft.com/en-us/windows/win32/taskschd/security-contexts-for-running-tasks
[ms-tsch]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsch/d90eccec-83e9-450c-b144-17633c47be9a
[ie-proxy]: https://learn.microsoft.com/en-us/archive/blogs/ieinternals/understanding-web-proxy-configuration
[ms-capi-proxy]: https://learn.microsoft.com/en-us/previous-versions/troubleshoot/browsers/security-privacy/description-of-cryptography-api-proxy-from-crl
[ms-curl]: https://devblogs.microsoft.com/commandline/tar-and-curl-come-to-windows/
[ms-fw]: https://learn.microsoft.com/en-us/windows/security/operating-system-security/network-security/windows-firewall/
[ms-fwcli]: https://learn.microsoft.com/en-us/windows/security/operating-system-security/network-security/windows-firewall/configure-with-command-line
[ms-fwrules]: https://learn.microsoft.com/en-us/windows/security/operating-system-security/network-security/windows-firewall/rules
[ms-netiso]: https://techcommunity.microsoft.com/blog/coreinfrastructureandsecurityblog/diagnosing-network-isolation-issues/2511562
[ms-privacy]: https://support.microsoft.com/en-us/windows/privacy/windows-privacy-settings-that-apps-use
[ms-proxyui]: https://support.microsoft.com/en-us/windows/use-a-proxy-server-in-windows-03096c53-0554-4ffe-b6ab-8b1deee8dae1
[ms-uwp-ipc]: https://learn.microsoft.com/en-us/windows/uwp/communication/interprocess-communication
[ms-winhttp-netsh]: https://learn.microsoft.com/en-us/windows/win32/winhttp/netsh-exe-commands
[ms-wu-proxy]: https://learn.microsoft.com/en-us/troubleshoot/windows-server/installing-updates-features-roles/windows-update-client-determines-proxy-server-connect
[edge-lna]: https://learn.microsoft.com/en-us/deployedge/microsoft-edge-browser-policies/localnetworkaccessrestrictionsenabled
[goreleaser-msi]: https://goreleaser.com/customization/msi/
[goreleaser-winget]: https://goreleaser.com/customization/winget/
[lawrence-motw]: https://textslashplain.com/2016/04/04/downloads-and-the-mark-of-the-web/
[ms-armemu]: https://learn.microsoft.com/en-us/windows/arm/apps-on-arm-x86-emulation
[ms-artifact]: https://learn.microsoft.com/en-us/azure/trusted-signing/quickstart
[ms-msi-single]: https://learn.microsoft.com/en-us/windows/win32/msi/single-package-authoring
[ms-sac]: https://support.microsoft.com/en-us/windows/what-is-smart-app-control-285ea03d-fa88-4d56-882e-6698afdb7003
[ms-smartscreen]: https://learn.microsoft.com/en-us/windows/apps/package-and-deploy/smartscreen-reputation
[ms-winget-manifest]: https://learn.microsoft.com/en-us/windows/package-manager/package/manifest
[ms-winget-repo]: https://learn.microsoft.com/en-us/windows/package-manager/package/repository
[scoop-buckets]: https://github.com/ScoopInstaller/Scoop/wiki/Buckets
[scoop-buckets-ps1]: https://github.com/ScoopInstaller/Scoop/blob/master/lib/buckets.ps1
[scoop-install-ps1]: https://github.com/ScoopInstaller/Scoop/blob/master/lib/install.ps1
[scoop-manifest]: https://github.com/ScoopInstaller/Scoop/wiki/App-Manifests
[scoop-readme]: https://github.com/ScoopInstaller/Scoop/blob/master/README.md
[signpath]: https://signpath.org/terms
[winget-installer]: https://github.com/microsoft/winget-pkgs/blob/master/doc/manifest/schema/1.12.0/installer.md
[winget-motw]: https://github.com/microsoft/winget-cli/blob/master/src/AppInstallerCLICore/Workflows/DownloadFlow.cpp
[winget-policy]: https://learn.microsoft.com/en-us/windows/package-manager/package/windows-package-manager-policies
[winget-portable-spec]: https://github.com/microsoft/winget-cli/blob/master/doc/specs/%23182%20-%20Support%20for%20installation%20of%20portable%20standalone%20apps.md
[winget-settings]: https://github.com/microsoft/winget-cli/blob/master/doc/Settings.md
[winget-source]: https://learn.microsoft.com/en-us/windows/package-manager/winget/source
[wix-osmf]: https://docs.firegiant.com/wix/osmf/
[gh-arm64-ga]: https://github.blog/changelog/2025-08-07-arm64-hosted-runners-for-public-repositories-are-now-generally-available/
[gh-events]: https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows
[gh-hosted]: https://docs.github.com/en/actions/reference/runners/github-hosted-runners
[gh-images]: https://github.com/actions/runner-images/blob/main/README.md
[gh-token]: https://docs.github.com/en/actions/concepts/security/github_token
[apple-win]: https://support.apple.com/en-us/111785
[caddy-svc]: https://github.com/caddyserver/caddy/blob/master/service_windows.go
[chrome-lna]: https://developer.chrome.com/blog/local-network-access
[cr-iopipes]: https://chromium.googlesource.com/chromium/src/+/main/content/browser/devtools/devtools_agent_host_impl.cc
[cr-ipspace]: https://chromium.googlesource.com/chromium/src/+/main/services/network/public/cpp/ip_address_space_util.cc
[cr-netsettings]: https://www.chromium.org/developers/design-documents/network-settings/
[cr-nrpt]: https://chromium.googlesource.com/chromium/src/+/main/net/dns/public/win_dns_system_settings.cc
[cr-proxy]: https://chromium.googlesource.com/chromium/src/+/HEAD/net/docs/proxy.md
[ctstraffic]: https://github.com/microsoft/ctsTraffic/blob/master/ctsTraffic/ctsConfig.cpp
[curl-env]: https://curl.se/libcurl/c/libcurl-env.html
[curl-manpage]: https://curl.se/docs/manpage.html
[curl-ms]: https://curl.se/windows/microsoft.html
[docker9272]: https://github.com/docker/for-win/issues/9272
[psiphon]: https://github.com/Psiphon-Labs/psiphon-tunnel-core/blob/master/psiphon/common/tun/tun_windows.go
[ssr1266]: https://github.com/shadowsocks/shadowsocks-rust/issues/1266
[syncthing-auto]: https://github.com/syncthing/docs/blob/main/users/autostart.rst
[ts-ifaces]: https://github.com/tailscale/tailscale/blob/main/net/netmon/interfaces_windows.go
[ts-netmon]: https://github.com/tailscale/tailscale/blob/main/net/netmon/netmon_windows.go
[ts-netmon2]: https://github.com/tailscale/tailscale/blob/main/net/netmon/netmon.go
[ts-netns]: https://github.com/tailscale/tailscale/blob/main/net/netns/netns_windows.go
[ts-svc]: https://github.com/tailscale/tailscale/blob/main/cmd/tailscaled/install_windows.go
[vbox]: https://www.virtualbox.org/svn/vbox/trunk/src/VBox/HostDrivers/VBoxNetAdp/win/VBoxNetAdp-win.cpp
[wg-bind]: https://github.com/WireGuard/wireguard-go/blob/master/conn/bind_windows.go
[wg-ifchange]: https://github.com/WireGuard/wireguard-windows/blob/master/tunnel/winipcfg/interface_change_handler.go
[wg-list]: https://lists.zx2c4.com/pipermail/wireguard/2019-September/004493.html
[wg-mtu]: https://github.com/WireGuard/wireguard-windows/blob/master/tunnel/mtumonitor.go
[wg-quirk]: https://github.com/WireGuard/wireguard-windows/blob/master/docs/netquirk.md
[wg-quirk03]: https://github.com/WireGuard/wireguard-windows/blob/v0.3/docs/netquirk.md
[wg-types]: https://github.com/WireGuard/wireguard-windows/blob/master/tunnel/winipcfg/types.go
[wg-watch]: https://github.com/WireGuard/wireguard-windows/blob/master/tunnel/interfacewatcher.go
[wine-sock]: https://github.com/wine-mirror/wine/blob/master/dlls/ws2_32/tests/sock.c
[wintun]: https://github.com/WireGuard/wintun/blob/master/driver/wintun.c
[winsw]: https://github.com/winsw/winsw/blob/v3/docs/xml-config-file.md
[agents-landing]: ../../AGENTS.md#checkout-and-landing
[d3-9]: ../design/0003-upstream-chaining-and-exposure.md#d9-listeners
[d3-11]: ../design/0003-upstream-chaining-and-exposure.md#d11-destination-address-policy-for-direct-routes
[d3-12]: ../design/0003-upstream-chaining-and-exposure.md#d12-connection-limits
[d4-7]: ../design/0004-configuration-and-reload.md#d7-atomic-write
[d5-6]: ../design/0005-statistics-and-admin.md#d6-password
[d6-1]: ../design/0006-packaging-paths-and-lifecycle.md#d1-paths
[d6-2]: ../design/0006-packaging-paths-and-lifecycle.md#d2-permissions
[d6-4]: ../design/0006-packaging-paths-and-lifecycle.md#d4-control-socket
[d6-6]: ../design/0006-packaging-paths-and-lifecycle.md#d6-signals-and-shutdown
[d6-7]: ../design/0006-packaging-paths-and-lifecycle.md#d7-logging-and-rotation
[d6-8]: ../design/0006-packaging-paths-and-lifecycle.md#d8-tap-and-formula
[d7-3]: ../design/0007-test-environment-and-gates.md#d3-name-resolution-and-dial-control
[d7-4]: ../design/0007-test-environment-and-gates.md#d4-instances-chains-and-loops
[d7-5]: ../design/0007-test-environment-and-gates.md#d5-clients
[d7-7]: ../design/0007-test-environment-and-gates.md#d7-gates
[d7-8]: ../design/0007-test-environment-and-gates.md#d8-client-checks
[d8-3]: ../design/0008-interface-selection.md#d3-matching-system-interfaces
[d8-4]: ../design/0008-interface-selection.md#d4-online-state
[d8-5]: ../design/0008-interface-selection.md#d5-reading-state-and-noticing-changes
[d8-7]: ../design/0008-interface-selection.md#d7-dial-plan
[d8-8]: ../design/0008-interface-selection.md#d8-failover
[d8-13]: ../design/0008-interface-selection.md#d13-name-resolution
[d9]: ../design/0009-web-configuration.md
[oi-7]: ../OPEN_ISSUES.md#oi-0007--local-network-privacy-for-cuttle-under-launchd
[r1]: 0001-homebrew-launchd-xdg.md
[r3]: 0003-interface-selection.md
