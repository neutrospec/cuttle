# cuttle

`cuttle` is an explicit HTTP and HTTPS forward proxy for macOS with
rule-based routing and traffic statistics. You point browsers and
command-line tools at it, and for each connection it decides by your rules
whether to connect directly, pass the connection to another proxy, or
block it. It also runs on Windows, without interface selection. It is
released under the [MIT licence](LICENSE).

- **Rules** on host name, domain, IP prefix, looked-up address, and port
  route each HTTPS `CONNECT` tunnel and each plain `http://` request.
- **Chains** hand traffic from one instance to another over a private
  link, such as a VPN, and on through that network's egress proxy without
  disclosing an intermediary.
- **No decryption:** tunnels stay end-to-end TLS, and nothing is cached.
- **Remote Desktop** and other TCP services can reach PCs inside another
  network, through forwards and a built-in RD Gateway.
- **Interfaces:** on macOS, cuttle can choose the network interface of
  each connection, such as Ethernet before Wi-Fi before a tethered phone,
  and fail over to the next.
- **Visibility:** live counters, a decision log, hourly per-host
  statistics, and a password-protected admin UI on loopback, which also
  edits the whole configuration with a review of each change.

New to cuttle? The [quick start guides](docs/QUICKSTART.md) set up a
laptop that reaches a homelab through a second instance, and then
Remote Desktop with Windows App, in a few steps each.

## Status

The [changelog](CHANGELOG.md) names the current release and lists the
changes and upgrade notes of each release, and the
[roadmap](docs/ROADMAP.md) lists what is planned.

- **Platforms:** macOS 26 and later, installed with Homebrew; Windows 11
  and Windows 10 22H2 on x64 and Arm64, from the zips on each GitHub
  release ([Windows](#windows)).
- **Checked:** an automated client check runs headless Chrome and
  `/usr/bin/curl` on macOS through cuttle against test servers; an edge
  and a gateway instance have been checked together on two Macs; and
  Windows App on macOS works through an edge and a gateway instance on a
  real deployment. The [compatibility matrix](docs/COMPATIBILITY.md)
  records the checks.
- **Not checked yet:** Safari; Windows `mstsc` through the RD Gateway;
  interface selection on real adapters and tethered phones; and cuttle on
  a Windows machine, beyond the automated builds and tests on GitHub's
  Windows runners.

## Install

On macOS, cuttle installs from the `neutrospec/tap` Homebrew tap and runs
as a user-level LaunchAgent under `brew services`; no step needs `sudo`.
cuttle supports macOS 26 and later. On Apple Silicon Homebrew pours a
prebuilt bottle, also on a macOS newer than any bottle; on Intel Macs it
builds cuttle from source with Homebrew's `go`. Homebrew may still build
it on macOS 15 or older, but no release is tested there.

```sh
brew install neutrospec/tap/cuttle
brew services start cuttle    # starts now and at every login
cuttle status                 # listeners, upstreams, counters, and paths
cuttle admin passwd           # then sign in at http://127.0.0.1:3129/
```

The first start writes a starter configuration to
`~/.config/cuttle/config.toml`, with the proxy on `127.0.0.1:3128` and the
admin UI on `http://127.0.0.1:3129/`. Point clients at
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
  decision log. cuttle rotates it at 10 MiB and keeps five old files.
- `$(brew --prefix)/var/log/cuttle.log` receives what launchd captures:
  configuration errors at start, output from before cuttle's own log
  opens, and crashes. launchd restarts cuttle after a crash and, while the
  configuration is invalid, every 10 s until the file is fixed.

After an upgrade, check the configuration before restarting the service,
because a new version can refuse a file that the old one accepted. The
changelog lists such changes, and the other changes an upgrade brings,
under "Upgrading":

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
`brew services cleanup`. Uninstalling alone leaves the configuration,
password, statistics, and logs in place.

To try cuttle without installing it, build it inside a clone of this
repository with Go 1.26 or later. It uses the same files and ports as the
service, so stop that first:

```sh
go build -o cuttle ./cmd/cuttle
./cuttle init                 # optional: only writes the starter file
./cuttle serve                # Ctrl-C stops it
curl -x http://127.0.0.1:3128 https://example.com/   # in another terminal
```

### Windows

cuttle runs on Windows 11 and Windows 10 22H2, on x64 and Arm64, from
`cuttle-X.Y.Z-windows-amd64.zip` or `cuttle-X.Y.Z-windows-arm64.zip`.
Every release from 0.3.0 on attaches these zips and their `SHA256SUMS` to
its [GitHub release](https://github.com/neutrospec/cuttle/releases);
follow the [Windows guide](docs/WINDOWS.md) to download, check, and
install them. You can instead build the zips from a release tag on a Mac
or a Linux machine, with `X.Y.Z` the newest version in the changelog:

```sh
git clone https://github.com/neutrospec/cuttle.git
cd cuttle
git -c advice.detachedHead=false checkout vX.Y.Z
pinned=$(awk -F'"' '/pinnedGo =/ { print $2 }' tools/release/main.go)
goroot=$(GOTOOLCHAIN=$pinned go env GOROOT) && export PATH="$goroot/bin:$PATH"
go version   # the pinned version, such as go1.27.4 for v0.3.0 to v0.6.0
go run ./tools/release build -ref vX.Y.Z -out ../cuttle-zips
```

`tools/release` runs the `go` command on your `PATH` and accepts only
the Go version that `tools/release/main.go` pins at the tag
(`pinnedGo`), whatever `GOTOOLCHAIN` says. The block reads that version
and puts it first on `PATH`: when your `go` is another version, Go 1.21
or later downloads the pinned one into its module cache, checks it
against the Go checksum database, and prints where it is. You can
instead download that version's archive for your system from
<https://go.dev/dl/>, unpack it, and put its `go/bin` directory first on
`PATH`.

The output directory then holds both zips and their `SHA256SUMS`, the
same files that the release publishes. Put the zip for your processor
and `SHA256SUMS` in Downloads on the PC and follow the
[Windows guide](docs/WINDOWS.md) from its
[download check](docs/WINDOWS.md#download-and-check), without its two
`curl.exe` lines.

The guide gives the PowerShell commands to check and unpack the zip, run
cuttle in a console or at logon with a per-user scheduled task, upgrade,
and remove it. Only the firewall rules of non-loopback listeners, the
hosts entry of an RD Gateway client, and the optional NRPT rule and
WinHTTP proxy setting need an administrator. cuttle keeps its files in
`%LOCALAPPDATA%\cuttle`, with access lists that admit only you, SYSTEM,
and Administrators. To upgrade, run `cuttle stop`, unpack the new zip with
the guide's install commands, run `cuttle check` and fix what it reports,
and start cuttle again ([Upgrade](docs/WINDOWS.md#upgrade)).

On Windows, every key that selects interfaces is a configuration error.
The binaries are not code-signed, and where Smart App Control is On,
Windows blocks them. There is no `SIGHUP`: reload with `cuttle reload` or
the admin UI, and stop cuttle with `cuttle stop`, because signing out or
shutting down ends it without a drain. Name lookups can reach the
resolvers of every connected network. Steps not yet tried on a Windows
machine are marked **Unverified** in the guide.

## Routing rules

The configuration file is `~/.config/cuttle/config.toml` on macOS and
`%LOCALAPPDATA%\cuttle\config.toml` on Windows. Its `[[rule]]` entries are
tried in file order, and the first match wins; a request that no rule
matches takes `proxy.default`. Each rule names one action:

| Action | Behavior |
| --- | --- |
| `direct` | cuttle connects to the destination itself. |
| `upstream:<name>` | A configured HTTP proxy, possibly another cuttle, carries the request. A failed upstream never falls back to `direct`. |
| `block` | cuttle answers `403` without contacting the destination. |
| `rd-gateway` | cuttle hands the `CONNECT` tunnel to its own RD Gateway without dialing anything; a plain `http://` request gets `400`. |

For local clients, which connect from loopback, a `direct` route reaches
loopback addresses only through a rule with `allow_loopback`, as the
starter `loopback` rule has, and private addresses reached by name only
through a rule with `allow_private`; private IP literals need no rule.
Link-local and other unusable addresses are always refused.

`cuttle explain https://example.com/` shows which rule matches a URL and
where the request would go, as "Test a URL" does in the admin UI. The
decision log has one line per request with its target, rule, action,
upstream, interface, outcome, and byte counts, and never paths, queries,
header values, or bodies.

A rule can also match names by their looked-up addresses with
`resolved_cidrs`, as the `dnsResolve` conditions of a proxy auto-config
file do. A name that reaches such a rule is looked up once, and a
`direct` route then dials only the addresses that matched.
`cuttle explain --address IP` and `--resolve`, and "Resolves to" and "Look
up" in Test a URL, show how such a name routes.

## Chains and remote clients

An `[[upstream]]` is a plain HTTP proxy, possibly another cuttle instance,
with a required `disclosure`. `disclosure = "via"` adds one cuttle `Via`
entry, which stops loops between instances; use it toward another cuttle.
`disclosure = "none"` sends requests that disclose no intermediary; use it
toward an egress proxy. When cuttle cannot reach an upstream, it holds it
for `unreachable_hold`, 5 s by default, and answers requests routed there
with `503` at once. Nothing falls back to `direct`.

A listener on a non-loopback address, such as a private-link address,
needs `proxy.remote.sources` and serves only clients from those
addresses. These remote clients get their own `proxy.remote.default`
(`block` unless set), `proxy.remote.ports` (80 and 443 unless set), and
connection limits. They go `direct` only while
`proxy.remote.allow_direct` is on, and then only to public addresses,
unless a `direct` rule with `allow_private` and `allow_remote_private`
lets them reach the private addresses that it names; loopback, the host's
own addresses, and the private addresses of the sources stay refused. A
non-loopback listener that cannot bind, for example while the private
link is down, is retried every 30 s and shows as `retrying`.

In a typical chain, the edge instance that clients use sends restricted
domains to an upstream `gateway` with `disclosure = "via"`, as the
commented example in the starter file shows. The gateway instance
listens on its private-link address, admits the edge machine in
`proxy.remote.sources`, and sends those domains to an upstream `egress`,
its network's egress proxy, with `disclosure = "none"`. cuttle needs no
certificate for this; when the egress proxy inspects TLS, the edge's
clients must trust its inspection root CA. The
[deployment details](docs/design/0003-upstream-chaining-and-exposure.md#d13-edge-gateway-and-egress-deployment)
give both configurations in full, which source address the gateway sees
for each kind of private link, timeouts, and trust.

cuttle tells remote from local clients only by the peer address. A relay
that hands remote connections to cuttle from loopback, such as an
`ssh -L` forward or a VPN client that delivers connections from loopback,
gives them a local client's full reach; such setups are unsupported.

## Running cuttle

- `cuttle status` shows the listeners, upstreams, interfaces, live
  counters, and open tunnels, over a control socket under
  `XDG_RUNTIME_DIR` or `$TMPDIR`. An `XDG_RUNTIME_DIR` that is set but
  missing, not private, or too long for the socket leaves cuttle without
  a control socket rather than falling back to `$TMPDIR`, and
  `cuttle paths` says why.
- `cuttle reload`, `SIGHUP` on macOS, and every save in the admin UI apply
  an edited configuration without dropping tunnels. New listener
  addresses, in `proxy.listen`, `admin.listen`, forwards, or
  `rd_gateway.listen`, take effect at the next start, and `cuttle reload`
  prints `restart required` with the keys.
- `cuttle stop` and `SIGTERM` give in-flight plain-HTTP requests up to
  5 s, close tunnels, and write the statistics; `cuttle stop` waits until
  cuttle has exited, 15 s by default. Under `brew services`, launchd starts
  cuttle again after `cuttle stop`, so use `brew services stop cuttle`
  there.

## Admin UI and statistics

`cuttle admin passwd` stores an Argon2id hash of the admin password in
`~/.local/share/cuttle/admin-password`. The admin UI answers on
`admin.listen`, `http://127.0.0.1:3129/` by default, on loopback only and
only to the Host values `127.0.0.1:<port>`, `localhost:<port>`, and its
own listen address; `cuttle status` shows whether it is listening,
unavailable with the bind error, or disabled. Sessions live in memory and
end after 30 idle minutes, after 12 hours, at sign-out, when the password
changes, and when cuttle restarts. After three failed sign-ins in a row,
each attempt must wait, from 1 s doubling up to 300 s.

The overview shows where traffic went over the last hour, 24 hours,
7 days, 30 days, or a date range: bytes by route, the top hosts of each
route, totals per interface and per forward, upstream and interface
states, and a configuration summary. The domains table filters by route,
rule, source, interface, and forward, and the Live page lists open
tunnels, forwards, and channels. "Route…" beside a host sends it direct,
through an upstream, or to block, with a new rule or by adding it to an
existing one.

The settings pages edit rules, with Test a URL; upstreams with their live
state; interfaces, picked from those this Mac detects; forwards and the
RD Gateway; the proxy, remote-client, and general settings; and, on the
Account page, the admin password. Every change opens a review with the
diff of the file, and nothing is written before Apply changes. A save
rewrites the whole file in canonical form with short generated comments,
so comments written by hand are lost; the previous file stays as
`config.toml.bak`, and a save is refused when the file changed after the
review. The Advanced page edits the file as TOML text, written as typed,
and restores the previous version. Every page works without JavaScript.

cuttle records hourly statistics in `~/.local/state/cuttle/stats.db`:
requests, failures, and bytes per host, route, rule, source, interface,
and forward, written every 10 s and at shutdown, and kept for
`stats.retention_days`, 30 by default. The proxy never waits for the
database. When it cannot be opened, `cuttle status` shows
`stats  unavailable` with the reason, and the proxy serves without
statistics; a failed write is retried at the next flush.

## Interface selection on macOS

Name interfaces in `[[interface]]` tables by MAC address or BSD name, as
`cuttle interfaces` lists them, and order them in `proxy.interfaces`. A
`direct` rule or an upstream can carry its own `interfaces` list, which
keeps its destinations on those interfaces.

- An interface that is not online is skipped, and a fast local connect
  failure or a 3 s attempt timeout moves to the next interface of the
  list.
- An interface that failed while a later one connected is demoted: it
  goes last in every list, so requests stop waiting on it, until a
  recheck or a connection through it succeeds. A recheck is one TCP
  connection through it that sends no data, started in the background by
  a request that connects through a later interface, first
  `proxy.interface_demotion` (30 s) after the demotion; each failed
  recheck doubles the wait, up to `proxy.interface_recheck_max` (5 min).
  `cuttle status` shows when the next recheck is due.
- Connections to public addresses leave through the listed interfaces and
  so bypass full-tunnel and split-tunnel VPN routes. Private addresses
  keep system routing unless the rule or upstream sets `bind_private`,
  which binds those that only the default route, or no route, covers.
  With `failover_private` as well, a private address routed through a
  listed interface starts there and fails over to the rest of the list.
  The same private address can be another host on another network, so
  such a list should hold only interfaces of the network that holds these
  addresses ([details](docs/design/0012-private-route-failover-and-rechecks.md)).

Two limits matter in practice. Name lookups still go through the
interface that macOS treats as primary, so set the macOS network service
order to match `proxy.interfaces`. When that primary interface keeps its
link but loses its internet connection, names fail to resolve before
cuttle can move to another interface.

## Forwards and Remote Desktop

A `[[forward]]` listener passes each connection, one to one, to its
`host:port` target, which the rules route as a `CONNECT` to that target.
Forward only to services that use TLS for their own name or authenticate
their clients: any web page in a browser on a machine that reaches the
listener can write to it.

`[rd_gateway]` makes an instance serve as an RD Gateway for Windows App on
macOS and Windows `mstsc`. It uses TLS with a certificate that cuttle
creates and `cuttle rd-gateway export` writes for the clients to trust,
and NTLM that accepts any credentials, so that the source allowlist
decides who connects; each PC still asks for its own sign-in. The rules
decide each target PC as they decide a `CONNECT`, with `rd_gateway.ports`,
3389 by default, as the port policy of remote sessions. A rule with
`action = "rd-gateway"` hands a tunnel to the instance's own RD Gateway,
so that an edge instance's forward, or its proxy port for Windows App
with "Use HTTP proxy" on, reaches a gateway instance's RD Gateway
through the chain. `cuttle explain --forward NAME` and
`--channel HOST:PORT` show how a forward's target and a target PC route,
and the admin UI's Forwards and RD Gateway pages edit both and show their
state, sessions, and certificate. The
[RD Gateway guide](docs/RD_GATEWAY.md) gives the setup for both clients
step by step, and
[what is still to be checked](docs/RD_GATEWAY.md#what-is-still-to-be-checked)
for `mstsc`.

## Known limitations

- Go's HTTP server rejects CFNetwork's `CONNECT` to an IPv6 literal
  without brackets with `400` before cuttle sees it, so cuttle can neither
  route nor log it. Whether Safari sends this form is not checked yet
  ([details](docs/design/0002-proxy-core-and-routing.md#d2-front-end-on-nethttpserver)).
- A host name in raw UTF-8 gets `400`; clients must send the ASCII
  `xn--` form of an internationalized name.
- Upstreams are plain HTTP proxies without authentication, and the proxy
  listener never asks its clients for credentials.

## Development

The module path is `github.com/neutrospec/cuttle`. Building needs Go 1.26
or later; the gates use the Homebrew `go`, and release builds use the Go
version pinned in `tools/release`. A plain `go build` reports its version
as `dev+<revision>`, with `.dirty` for uncommitted changes. The Homebrew
formula's source is [packaging/homebrew/cuttle.rb](packaging/homebrew/cuttle.rb),
which each release copies into the tap, whose CI builds the bottles
([release procedure](docs/design/0006-packaging-paths-and-lifecycle.md#release-procedure)).

Run the gate tiers of [AGENTS.md](AGENTS.md#evidence-by-git-tree) from
the repository root; `scripts/gate` runs exactly the commands of
[design 0007 D7](docs/design/0007-test-environment-and-gates.md#d7-gates):

```sh
scripts/gate t0      # gofmt, go mod tidy -diff, vet, build, unit tests,
                     # the key, dependency, and cgo checks, and the
                     # Windows cross-builds and test binaries
scripts/gate t1      # every test with -race, including integration and
                     # binary tests; needs /usr/bin/curl (or CUTTLE_CURL)
scripts/admin-check  # T2: headless Chrome checks every admin page of a
                     # sandboxed cuttle in both appearances and at phone width
go run ./tools/mockenv m1-check   # T2: the client check, headless Chrome
                                  # and /usr/bin/curl against the mocks
go run ./tools/mockenv serve      # the mocks alone, for manual checks
```

Tests use only loopback, generated certificates in temporary directories,
mock origins, and a test network instead of DNS; they never bind 3128 or
3129 or touch `~/.config/cuttle`, and the client check uses throwaway
browser profiles and changes no system setting
([design 0007](docs/design/0007-test-environment-and-gates.md)). Record
the macOS version, `go version`, and `/usr/bin/curl --version` with gate
evidence.

The Windows CI job, [windows-test.yml](.github/workflows/windows-test.yml),
runs `go vet`, `go build`, and the short tests on Windows Server 2025
(amd64) and Windows 11 on Arm64 after each push to `main`, and lists every
skipped test with its reason;
[design 0011 D14](docs/design/0011-windows-platform.md#d14-gates) gives
its commands and the rules for tests that cannot run on Windows. At each
tag, [windows-release.yml](.github/workflows/windows-release.yml) builds
the Windows zips into a draft release, which `scripts/release-asset-check`
checks before the user publishes it. The outside tester then checks
the published zips of the first release they can test, and of later
releases that change Windows code
([D13](docs/design/0011-windows-platform.md#d13-release-assets),
[D15](docs/design/0011-windows-platform.md#d15-outside-tester-and-milestone-close)).
`tools/release` builds the same zips outside the workflow, byte for byte,
from a clean checkout whose `HEAD` carries the tag, with the pinned Go
and an output directory outside the checkout:

```sh
go run ./tools/release build -ref vX.Y.Z -out <directory>   # or -ref main for a snapshot
go run ./tools/release notes X.Y.Z                           # the release body
```

## Documentation

- [Changelog](CHANGELOG.md), with the upgrade steps of each release
- [Quick start](docs/QUICKSTART.md): a chain to a homelab, and Remote
  Desktop through it
- [Windows guide](docs/WINDOWS.md)
- [RD Gateway guide](docs/RD_GATEWAY.md): Remote Desktop through cuttle
- [Compatibility matrix](docs/COMPATIBILITY.md): checks on real clients
- [Roadmap](docs/ROADMAP.md)
- [Design records](docs/design/README.md), starting with
  [0002 — Proxy core and routing](docs/design/0002-proxy-core-and-routing.md)
- [Glossary](docs/GLOSSARY.md) of project terms
- [Development workflow and agent roles](AGENTS.md)
- [Documentation index](docs/README.md)
