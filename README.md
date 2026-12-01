# cuttle

`cuttle` is a small explicit forward proxy for macOS clients such as Chrome,
Safari, and command-line tools. It also runs on Windows, without
interface selection ([Windows](#windows)). It is released under the
[MIT licence](LICENSE).

cuttle routes each HTTPS `CONNECT` tunnel and each plain `http://` request by
ordered rules on host name, domain, IP prefix, looked-up address, and port:

| Action | Behavior |
| --- | --- |
| `direct` | cuttle connects to the destination itself. |
| `upstream:<name>` | A configured HTTP proxy, possibly another cuttle, carries the request. A failed upstream never falls back to `direct`. |
| `block` | cuttle answers `403` without contacting the destination. |
| `rd-gateway` | cuttle hands the `CONNECT` tunnel to its own RD Gateway without dialing anything; a plain `http://` request gets `400`. |

- Tunnels stay end-to-end TLS; cuttle never decrypts traffic and caches
  nothing.
- Chains such as edge instance → gateway instance → egress proxy are
  supported, with loop detection and source and destination controls for
  listeners reachable over a private link. Requests toward an egress proxy
  disclose no intermediary.
- Rules can match names by their looked-up addresses, as the `dnsResolve`
  conditions of a proxy auto-config file do, and a rule can let remote
  clients, such as an edge instance, reach the private destinations that
  it names.
- Remote Desktop from Windows `mstsc` and from Windows App on macOS goes
  through the chain: an edge instance forwards a TCP port to a gateway
  instance, which serves as the clients' RD Gateway and decides each
  target PC by its own rules ([RD Gateway guide](docs/RD_GATEWAY.md)).
  Forwards carry other TCP services too.
- On macOS, where connection costs differ, cuttle can choose the network
  interface of each connection: named Wi-Fi, Ethernet, or tethered-phone
  interfaces in priority order, with per-rule and per-upstream lists that
  pin a destination to some of them. A connection that fails on one
  interface moves to the next, private addresses too where a rule or an
  upstream opts in, and an interface that failed stays last until a
  background recheck finds that it works again.
- Live counters, a decision log, hourly per-domain statistics in SQLite, and
  a password-protected admin UI on loopback show where traffic went. The
  admin UI also edits the whole configuration and shows each change for
  review before it is applied.
- cuttle installs from a Homebrew tap, runs under `brew services`, and
  follows the XDG Base Directory specification ([Install](#install)). On
  Windows it runs from a release zip in a console or at logon
  ([Windows](#windows)).

## Install

On macOS, cuttle installs from the `neutrospec/tap` Homebrew tap and
runs as a user-level LaunchAgent under `brew services`; no step needs
`sudo`. On Apple Silicon with macOS 15 or later, Homebrew pours a prebuilt
bottle, including on a macOS newer than any bottle. Elsewhere, such as on
Intel Macs, it builds cuttle from source with Homebrew's `go`.

```sh
brew install neutrospec/tap/cuttle
brew services start cuttle    # starts now and at every login
cuttle status                 # listeners, upstreams, counters, and paths
cuttle admin passwd           # then sign in at http://127.0.0.1:3129/
```

The first start writes the starter configuration to
`~/.config/cuttle/config.toml`, with the proxy on `127.0.0.1:3128` and the
admin UI on `http://127.0.0.1:3129/`; point clients at
`http://127.0.0.1:3128`. Edit the configuration on the admin settings
pages, or by hand followed by `cuttle check` and `cuttle reload`. Sign-in
stays disabled until `cuttle admin passwd` has set a password; a new
password needs no restart. `cuttle paths` lists every file the CLI uses.

The service sees no `XDG_*` variable from your shell. If your shell sets
`XDG_CONFIG_HOME`, `XDG_DATA_HOME`, `XDG_STATE_HOME`, or `XDG_RUNTIME_DIR`
to a value other than the default, put the same `KEY=value` lines in
Homebrew's per-service environment file `cuttle.env`, which must not be
writable by group or others, and restart the service:

```sh
# $XDG_CONFIG_HOME/homebrew/services when XDG_CONFIG_HOME is set,
# otherwise ~/.homebrew/services
dir=${XDG_CONFIG_HOME:+$XDG_CONFIG_HOME/homebrew}
dir=${dir:-$HOME/.homebrew}/services
mkdir -p "$dir"
printf 'XDG_STATE_HOME=%s\n' "$XDG_STATE_HOME" >>"$dir/cuttle.env"
brew services restart cuttle
cuttle status                 # warns when the service's paths differ
```

Logs:

- `~/.local/state/cuttle/cuttle.log` is cuttle's own log, with the
  decision log; cuttle rotates it at 10 MiB and keeps five old files.
- `$(brew --prefix)/var/log/cuttle.log` receives what launchd captures:
  configuration errors at start, output from before cuttle's own log
  opens, and crashes. launchd restarts cuttle after a crash and, while the
  configuration is invalid, every 10 s until the file is fixed.

After an upgrade, check the configuration before restarting the service,
because a new version can refuse a file that the old one accepted; the
[changelog](CHANGELOG.md) lists such changes, and other changes that an
upgrade brings, under "Upgrading":

```sh
brew upgrade cuttle
cuttle check                  # fix what it reports before restarting
brew services restart cuttle
```

To remove cuttle and everything it created:

```sh
brew services stop cuttle
brew uninstall cuttle
brew services cleanup
rm -rf ~/.config/cuttle ~/.local/share/cuttle ~/.local/state/cuttle
rm -f "$(brew --prefix)/var/log/cuttle.log"
# with non-default XDG_* values, their cuttle directories and cuttle.env
```

Stop the service before uninstalling: `brew uninstall` leaves it running
from the deleted files, and `brew services cleanup` then skips it. If that
happened, run `launchctl bootout gui/$(id -u)/sh.brew.cuttle` and then
`brew services cleanup`. Uninstalling alone also leaves the configuration,
password, statistics, and logs in place.

### Windows

cuttle runs on Windows 11 and Windows 10 22H2, on x64 and Arm64, from the
zips attached to its GitHub releases, `cuttle-X.Y.Z-windows-amd64.zip` and
`cuttle-X.Y.Z-windows-arm64.zip`. The steps are meant to need no
administrator, except the firewall rules of non-loopback listeners, the
hosts entry of an RD Gateway client, and the optional NRPT rule and
WinHTTP proxy setting. The
[Windows guide](docs/WINDOWS.md) gives the PowerShell commands to check
and unblock the download, run cuttle in a console or start it at logon
with a per-user scheduled task, upgrade, and remove it. Its files live in
`%LOCALAPPDATA%\cuttle`, with private access lists, which admit only the
user, SYSTEM, and Administrators, in place of file modes. Windows zips
are attached to releases from 0.3.0 on.

To upgrade on Windows, stop cuttle with `cuttle stop`, unpack the new zip
with the guide's install commands, run `cuttle check` and fix what it
reports, and then start cuttle again
([Upgrade](docs/WINDOWS.md#upgrade)); the [changelog](CHANGELOG.md)
lists under "Upgrading" the changes that make a new version refuse a
file that the old one accepted, and other changes that an upgrade
brings.

On Windows:

- Interface selection is not available: every key that selects
  interfaces is a configuration error, and `cuttle interfaces` says so.
- The binaries are not code-signed, and where Smart App Control is On,
  Windows blocks them.
- `cuttle reload` and the admin UI reload the configuration; there is no
  `SIGHUP`. Stop cuttle with `cuttle stop`: signing out or shutting down
  ends it without a drain.
- Name lookups can reach the resolvers of every connected network.

## Status

Milestones M1, M2, and M4 and stage M3.1 are implemented, with the
device check of M1.5 still open; Safari and the client matrix (M3.2) and
a verified chained deployment (M3.3) remain. The rule keys of
[design 0010](docs/design/0010-resolved-address-rules-and-remote-private-reach.md),
the private-route failover and demotion rechecks of
[design 0012](docs/design/0012-private-route-failover-and-rechecks.md),
and the stages M5.1 to M5.7 of the Windows milestone M5 are implemented
as well. So are the TCP forward and the RD Gateway of milestone M6
([design 0013](docs/design/0013-rd-gateway-relay.md)), stages M6.1 to
M6.5, released in 0.5.0, which carry Remote Desktop from `mstsc` and
Windows App through the chain. Windows App on macOS passed its device
check RD1; the `mstsc` check RD2 and the end-to-end check RD3 on a
deployment are still open and close M6, and the
[RD Gateway guide](docs/RD_GATEWAY.md) gives the setup. The
[roadmap](docs/ROADMAP.md) defines each milestone and what closes it,
and the [changelog](CHANGELOG.md) lists the changes of each release.

Stages M1.1 to M1.5 provide `direct`, `block`, and `upstream:<name>`
routes, the starter configuration, the decision log with rotation, and
`cuttle init`, `check`, `explain`, and `paths`, for local clients and for
remote clients on non-loopback listeners. Remote clients
need an address in `proxy.remote.sources` and get their own ports, default,
and connection limits
([0003 D9–D12](docs/design/0003-upstream-chaining-and-exposure.md#d9-listeners)).
Upstreams are plain HTTP proxies without authentication. Toward another
cuttle instance, `disclosure = "via"` adds one cuttle `Via` entry, which
stops loops between instances; toward an egress proxy,
`disclosure = "none"` sends requests that disclose no intermediary. An
upstream that cannot be reached is held for `unreachable_hold`, and
requests routed to it fail at once with `503`; nothing falls back to
`direct`
([0003 D1–D8](docs/design/0003-upstream-chaining-and-exposure.md#d1-upstreams-and-disclosure-modes)).
cuttle tells remote from local clients only by the peer address, so a
relay that hands remote connections to cuttle from loopback, such as an
`ssh -L` forward or a VPN client that delivers connections from loopback,
gives them a local client's full reach; such setups are unsupported
([0003 D13](docs/design/0003-upstream-chaining-and-exposure.md#d13-edge-gateway-and-egress-deployment)).
`cuttle status` shows the listeners, upstreams, live counters, and open
tunnels over a control socket under `XDG_RUNTIME_DIR` or `$TMPDIR`, and
`cuttle reload` or `SIGHUP` applies an edited configuration without
dropping tunnels
([0006 D4](docs/design/0006-packaging-paths-and-lifecycle.md#d4-control-socket),
[0004 D6](docs/design/0004-configuration-and-reload.md#d6-reload)). An
`XDG_RUNTIME_DIR` that is set but missing, not private, or too long for
the socket leaves cuttle without a control socket rather than falling
back to `$TMPDIR`, and `cuttle paths` says why. A
non-loopback listener that cannot bind, for example while a private link
is down, is retried every 30 s and shows as `retrying`. `SIGTERM` and
`cuttle stop` drain in-flight requests for up to 5 s and close tunnels;
`cuttle stop` waits until the service has exited
([0011 D8](docs/design/0011-windows-platform.md#d8-stop-request-signals-and-shutdown)).
Under `brew services`, launchd starts cuttle again after `cuttle stop`,
so stop the service with `brew services stop cuttle` instead.

The admin UI covers stages M2.2 to M2.4 and milestone M4
([0005 D5–D10](docs/design/0005-statistics-and-admin.md#d5-admin-listener-and-host-allowlist),
[0009](docs/design/0009-web-configuration.md)).
`cuttle admin passwd` stores an Argon2id hash of the admin password in
`~/.local/share/cuttle/admin-password`, and `cuttle serve` answers on
`admin.listen`, `http://127.0.0.1:3129/` by default, with a sign-in page.
Once signed in, the overview says in one sentence where traffic went over
the last hour, 24 hours, 7 days, 30 days, or a date range, splits the
bytes by route in a bar, and lists the top hosts sent direct, through each
upstream, and blocked, with totals per interface, upstream and interface
states, a configuration summary, and the statistics status. The domain
table filters by route, rule, source, and interface, and the live page
lists open tunnels. "Route…" beside a host on these pages sends it direct,
through an upstream, or to block, with a new rule or by adding it to an
existing one.

The settings pages edit everything the configuration holds: rules, which
are added, edited, duplicated, deleted, and reordered, with "Test a URL"
showing the matching rule as `cuttle explain` does; upstreams with their
live state; interfaces defined from the ones detected on this Mac; the
proxy, remote-client, and general settings; and, on the Account page, the
admin password, changed with the current one. Every change opens a review
with the diff of the file, and nothing is written before Apply changes.
A save rewrites the whole file in canonical form with short generated
comments, so comments written by hand are not kept. It is written
atomically with the previous file kept as `config.toml.bak`, refused when
the file changed after the review, and reloaded without dropping tunnels.
The Advanced page edits the file as TOML text, validates it with line
numbers, applies it through the same review, and restores the previous
version. The pages are rendered on the server; one same-origin script
adds dialogs and other conveniences, and every page works without it.

A rule can also match names by their looked-up addresses with
`resolved_cidrs`, as the `dnsResolve` conditions of a proxy auto-config
file do; a name that reaches such a rule is looked up once, and a direct
route dials only the addresses that matched
([design 0010](docs/design/0010-resolved-address-rules-and-remote-private-reach.md),
stage A). `cuttle explain --address` and `--resolve`, and "Resolves to"
and "Look up" in Test a URL, show how such a name routes. A `direct` rule
with `allow_remote_private` (and `allow_private`) lets remote clients,
such as an edge instance, reach the private addresses that the rule
names, while `proxy.remote.allow_direct` is on; loopback, this host's
own addresses, and the private addresses of the remote sources stay
refused (stage C). On macOS, with
`bind_private` on a `direct` rule with its own `interfaces`, a private
address that only the default route covers, or no route, is bound to the
rule's interfaces instead of following the default route, while one
with a more specific route keeps it (stage D). An upstream with its own
`interfaces` can set `bind_private` too, and a rule or an upstream with
`bind_private` can add `failover_private`, so that a private address
whose route goes through a listed interface starts there and fails over
to the rest of the list. A failover reaches the next interface's
network, where the same private address can be another host, so such a
list holds only interfaces of the network that holds these addresses
([design 0012](docs/design/0012-private-route-failover-and-rechecks.md)).

Only the Host values `127.0.0.1:<port>` and `localhost:<port>` are
served. `cuttle status` shows whether the admin listener is listening,
unavailable with the bind error, or disabled. Sessions live in memory
and end after 30 idle minutes, after 12 hours, at logout, when the
password changes, and when cuttle restarts. After three failed sign-ins
in a row, each attempt must wait, from 1 s doubling up to 300 s.

Stage M2.1 records hourly per-host statistics in
`~/.local/state/cuttle/stats.db`: requests, failures, and bytes per host,
route, rule, source, and interface, written every 10 s and at shutdown,
and kept for `stats.retention_days`
([0005 D1–D4](docs/design/0005-statistics-and-admin.md#d1-recorded-data)).
The proxy never waits for the database; when it cannot be opened,
`cuttle status` shows `stats  unavailable` with the reason and the proxy
serves without statistics. A failed write is retried at the next flush,
and `cuttle status` and the dashboard show the last one with its time.

Interface selection, on macOS only, is implemented for stage M1.5
([design 0008](docs/design/0008-interface-selection.md)); its check on
real adapters and tethered phones is still to be run with the user
([OI-0008](docs/OPEN_ISSUES.md#oi-0008--interface-behavior-on-the-users-devices)).
The configuration names interfaces in `[[interface]]` tables by MAC
address or BSD name, which `cuttle interfaces` lists, and orders them in
`proxy.interfaces`; a `direct` rule or an upstream can carry its own
`interfaces` list. An interface that is not online is skipped, and a
fast local connect failure or a 3 s attempt timeout moves to the next
interface of the list. An interface that failed while a later one
connected is demoted: it goes last in every list, so requests stop
waiting on it, until a connection through it succeeds. It becomes due
`proxy.interface_demotion` (30 s) after the demotion, and each failed
recheck doubles that wait, up to `proxy.interface_recheck_max` (5 min).
Once it is due, the next request that connects through a later interface
of its list starts a recheck in the background: one TCP connection
through the demoted interface to the same address and port, closed
without a byte written
([0012 D7–D9](docs/design/0012-private-route-failover-and-rechecks.md#d7-demotion-without-expiry-revises-0008-d9)).
`cuttle status` shows each interface's state and, for a demoted one,
when its next recheck is due.
Two limits matter in practice. Name lookups
still go through the interface that macOS treats as primary, so set the
macOS network service order to match `proxy.interfaces`. When that primary
interface keeps its link but loses its internet connection, names fail to
resolve before cuttle can move to another interface
([0008 D13](docs/design/0008-interface-selection.md#d13-name-resolution)).
With `proxy.interfaces` or a rule list set, `direct` connections to public
addresses leave through the listed interface and bypass full-tunnel and
split-tunnel VPN routes; private addresses keep system routing unless
the rule or upstream sets `bind_private`, which binds those that only
the default route or no route covers, and `failover_private`, which
binds those whose route goes through a listed interface to that
interface first
([0008 D7](docs/design/0008-interface-selection.md#d7-dial-plan),
[0012 D3](docs/design/0012-private-route-failover-and-rechecks.md#d3-placing-private-addresses-by-their-route-failover_private)).

Milestone M6 adds forwards and the RD Gateway
([design 0013](docs/design/0013-rd-gateway-relay.md),
[RD Gateway guide](docs/RD_GATEWAY.md)). A `[[forward]]` listener
passes each connection, one to one, to its `host:port` target, routed
by the rules as a `CONNECT` to that target. `[rd_gateway]` makes an
instance serve as an RD Gateway: TLS with a certificate that cuttle
creates and `cuttle rd-gateway export` writes for the clients to trust,
NTLM that accepts any credentials, so that the source allowlist decides
who connects, and channels to the target PCs that the rules decide as
they decide a `CONNECT`, with `rd_gateway.ports` as the port policy of
remote sessions. A rule with `action = "rd-gateway"` hands a tunnel to
the instance's own RD Gateway, so that an edge instance's forward
reaches it through the chain. `cuttle explain --forward` and
`--channel` show how a forward's target and a target PC route, and the
admin UI's Forwards and RD Gateway pages edit both and show their
state, sessions, and certificate.

Try it from a checkout without installing:

```sh
go build -o cuttle ./cmd/cuttle
./cuttle init                 # writes ~/.config/cuttle/config.toml
./cuttle check
./cuttle explain https://example.com/
./cuttle interfaces           # network interfaces and their MACs
./cuttle serve                # proxy on 127.0.0.1:3128; Ctrl-C stops it
curl -x http://127.0.0.1:3128 https://example.com/
./cuttle status               # in another terminal
./cuttle reload               # after editing the configuration
./cuttle admin passwd         # then open http://127.0.0.1:3129/ and sign in
./cuttle stop                 # drains and stops the serve above
```

The log is `~/.local/state/cuttle/cuttle.log`; `cuttle paths` lists every
path. Go's server rejects CFNetwork's bracketless IPv6 `CONNECT` form before
cuttle sees it, a documented limitation
([0002 D2](docs/design/0002-proxy-core-and-routing.md#d2-front-end-on-nethttpserver)).

## Development

The module path is `github.com/neutrospec/cuttle`. Building needs Go 1.26
or later; the gates use the Homebrew `go`. A plain `go build` reports its
version as `dev+<revision>` (`.dirty` with uncommitted changes); release
builds set it with `-ldflags "-X main.version=..."`. The Homebrew formula's
source is [packaging/homebrew/cuttle.rb](packaging/homebrew/cuttle.rb),
which is copied into the tap at each release; the tap's CI builds the
bottles ([design 0006 D8](docs/design/0006-packaging-paths-and-lifecycle.md#release-procedure)
has the release procedure). Run the
gate tiers of [AGENTS.md](AGENTS.md#evidence-by-git-tree) from the
repository root with `scripts/gate`, which runs exactly the commands of
[design 0007 D7](docs/design/0007-test-environment-and-gates.md#d7-gates):

```sh
scripts/gate t0   # gofmt, go mod tidy -diff, vet, build, unit tests,
                  # no tracked keys, cmd/cuttle free of test-only packages
                  # and golang.org/x/net, no cgo files in its packages,
                  # a build without cgo, and the Windows cross-checks:
                  # build, vet, and link the test binaries for
                  # windows/amd64 and windows/arm64, and the same
                  # dependency and cgo checks for the Windows cmd/cuttle
scripts/gate t1   # every test with -race, including integration and
                  # binary tests; needs /usr/bin/curl (or CUTTLE_CURL)
scripts/admin-check  # T2: headless Chrome signs in to the admin UI of a
                     # sandboxed cuttle (0005 A10) and checks every admin
                     # page in both appearances and at phone width (0009)
```

The Windows cross-checks of
[design 0011 D14](docs/design/0011-windows-platform.md#d14-gates) run alone
as:

```sh
tests=$(mktemp -d)
for arch in amd64 arm64; do
	GOOS=windows GOARCH=$arch CGO_ENABLED=0 go build ./...
	GOOS=windows GOARCH=$arch go vet ./...
	GOOS=windows GOARCH=$arch CGO_ENABLED=0 go test -c -o "$tests/$arch/" ./...
done
rm -rf "$tests"
```

`go vet` type-checks the test files as well, so every test compiles for
Windows, and `go test -c` links each package's Windows test binary into
the temporary directory; `tools/mockenv` builds only on macOS. Windows
support is milestone M5 of the [roadmap](docs/ROADMAP.md), and Windows
zips are attached to releases from 0.3.0 on.

The Windows CI job,
[.github/workflows/windows-test.yml](.github/workflows/windows-test.yml)
([design 0011 D14](docs/design/0011-windows-platform.md#d14-gates)), runs
`go vet ./...`, `go build ./...`, and the short tests on Windows Server 2025
(amd64) and Windows 11 on Arm64 with Go 1.27.4, without `-race`, after a
push to `main` and on a manual dispatch. It runs the tests through
`tools/testsummary`, which ends the log and the job summary with every
skipped test and its reason:

```sh
go run ./tools/testsummary go test -short -count=1 -json ./...
```

A test that relies on Unix modes, `/tmp`, signals, process groups, curl,
Chrome, or the macOS interface and routing sockets either has a Windows
form or skips there with a reason that names the assumption, through
`testenv.SkipOnWindows` where the package may import `internal/testenv`.
Tests that expect interface selection pass `sysx.Darwin` rather than the
zero Platform, which is the host's everywhere.

The Windows release assets are built by
[`windows-release.yml`](.github/workflows/windows-release.yml) at each
tag, which creates a draft release, and checked with
`scripts/release-asset-check` before the draft is published
([design 0011 D13](docs/design/0011-windows-platform.md#d13-release-assets)).
`tools/release` builds them the same way anywhere: from a clean checkout
whose `HEAD` carries the tag, with the pinned Go and an output directory
outside the checkout,

```sh
go run ./tools/release build -ref vX.Y.Z -out <directory>   # or -ref main for a snapshot
go run ./tools/release notes X.Y.Z                           # the release body
```

and two builds of the same tag give byte-identical zips.

Tests use only loopback, generated certificates in temporary directories,
mock origins, and a test network instead of DNS
([design 0007](docs/design/0007-test-environment-and-gates.md)). They never
bind 3128 or 3129 or touch `~/.config/cuttle`. Record the macOS version,
`go version`, and `/usr/bin/curl --version` with gate evidence.

The M1 client check (T2) runs headless Chrome and `/usr/bin/curl` against
cuttle binaries and the mocks of `tools/mockenv`, on loopback only, with
throwaway profiles and no system setting changed
([design 0007 D8](docs/design/0007-test-environment-and-gates.md#d8-client-checks)):

```sh
go run ./tools/mockenv m1-check                  # both clients, all cases
go run ./tools/mockenv m1-check -clients curl    # one client
go run ./tools/mockenv serve                     # the mocks alone, for manual checks
```

## Documentation

- [Changelog](CHANGELOG.md), with the upgrade steps of each release
- [Windows guide](docs/WINDOWS.md)
- [RD Gateway guide](docs/RD_GATEWAY.md): Remote Desktop through cuttle
- [Roadmap and milestones](docs/ROADMAP.md)
- [Design records](docs/design/README.md), starting with
  [0002 — Proxy core and routing](docs/design/0002-proxy-core-and-routing.md)
- [Glossary](docs/GLOSSARY.md) of project terms
- [Development workflow and agent roles](AGENTS.md)
- [Documentation index](docs/README.md)
