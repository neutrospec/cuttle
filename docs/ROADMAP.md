# Roadmap

Each milestone lists observable outcomes. The detailed acceptance criteria
and their checks are in the [design records](design/README.md), and the
gate tiers are defined in [AGENTS.md](../AGENTS.md#evidence-by-git-tree) and
[design 0007](design/0007-test-environment-and-gates.md#d7-gates). A
milestone closes when every stage has evidence on the same candidate tree
and an independent review is complete.

## M1 — Routing proxy core with the mock environment

cuttle routes `CONNECT` tunnels and plain `http://` requests to `direct`,
an upstream proxy, or `block`; protects a remote listener; reaches an
egress proxy through an edge → gateway chain without disclosing an
intermediary; reports live traffic; and chooses the network interface of
each connection by priority and per destination. Acceptance uses T0 and T1
with Go, raw-socket, and curl clients against the mocks, plus the T2 M1
client check with headless Chrome and `/usr/bin/curl` against cuttle
binaries and the mocks ([design 0007 D8][d7-8]) and the M1.5 device check
on the user's interfaces ([design 0008][d8-dc]). No installation, no
Safari, no system proxy setting, and no keychain change.

Each stage uses only features of its own or earlier stages. Live counters
exist in memory from M1.1, and tests read them through the Go API; M1.4
exposes them through the control socket and proves exact byte accounting.

| Stage | Done when |
| --- | --- |
| M1.1 — Direct and block for local clients | The starter configuration is created, and `cuttle check`, `explain`, and `paths` work. `net/http` serves the proxy port. `CONNECT` and plain HTTP reach controlled origins on `direct` rules with certificates verified and the client's raw target kept, local clients reach any port, and `block` rules and defaults answer `403` without any lookup or dial. Direct routes refuse loopback, own, and private addresses reached by name unless a rule allows them, and always refuse link-local addresses. Targets are normalized, and CFNetwork's bracketless IPv6 form is a documented limitation. Each request on a reused connection is routed on its own. WebSocket works over `CONNECT` and absolute-form upgrades. Forwarded requests carry no disclosure field and no added `Accept-Encoding` or default `User-Agent`. Every decision is logged, and the log rotates. Criteria: 0002 C1–C11 and C14; 0003 N4; 0004 K1, K2, and K7; 0006 P1, P3, P6, and P7. |
| M1.2 — Exposure | Listeners accept only explicit addresses, and `cuttle serve` accepts non-loopback listeners. Sources are classified on accept: remote sources need the allowlist, get their own ports and default, and cannot go `direct` unless allowed, and then only to public addresses. Direct connection pools are kept apart per client class. Connection limits apply. Upstream routes stay unsupported until M1.3, and every listener must bind at startup until M1.4 adds the retry. Criteria: 0002 C15; 0003 N1, N2, N3, and N6. |
| M1.3 — Upstreams and chaining | `disclosure = "via"` upstreams receive one cuttle `Via` entry; `disclosure = "none"` upstreams receive requests that disclose no intermediary, shown by the non-disclosure chain test. Any upstream 2xx yields exactly `200`; `CONNECT` failures map to `502`, `503`, or `504` with `Proxy-Status`, plain-HTTP responses pass through, and nothing falls back to `direct`. An unreachable upstream is held so later requests fail at once. Edge → gateway → inspecting egress mock delivers a leaf signed by the inspection root CA, and an edge ↔ gateway loop stops after two `CONNECT` requests. Criteria: 0003 U1–U12. |
| M1.4 — Live operation | Live counters show exact byte deltas during and after a controlled transfer. `cuttle status` and `cuttle reload` work over the control socket. A reload keeps established tunnels; after it removes a source, that source's kept-alive connections close at their next request, while its established tunnels survive until they close or reach the idle timeout. A non-loopback listener that cannot bind is retried while the other listeners serve, and shows as retrying. `SIGTERM` drains and exits within 8 s. Criteria: 0002 C12–C13; 0003 N5 and N7; 0004 K3–K6; 0006 P2, P4, and P5. |
| M1.5 — Interface selection | `[[interface]]` definitions match system interfaces by MAC or BSD name with an optional kind guard and are online only with an active link, a usable address, and a default route of the family, read without probe traffic and refreshed on routing and kernel event notices. `direct` routes follow `proxy.interfaces` or a rule's own list, which pins and restricts, and bind each public-address dial with `IP_BOUND_IF` or `IPV6_BOUND_IF`; loopback, own, and private addresses stay on system routing. A local or path connect error, or a 3 s attempt timeout, moves to the next listed interface, a refusal does not, an interface that failed while a later one connected is demoted for 30 s in every list, and a list with no usable interface answers `503`. Upstreams keep system routing unless they set a list, which binds only their public addresses; two upstream entries with one address give one proxy two lists. Pools follow the list, reload applies definitions, and `cuttle status`, `cuttle interfaces`, the decision log, and per-interface counters show the interface used. DNS stays on the primary interface as a documented limitation, so a dead uplink behind the primary fails names before failover ([OI-0008][oi-8]). No new module and no cgo. Criteria: 0008 I1–I19, and the I20 device check with the user. |

M1 also needs the test environment criteria 0007 E1–E7, the M1 client
check, and the M1.5 device check. The client check covers direct HTTPS and
HTTP, block, upstream, WebSocket over `CONNECT` to port 80, the edge →
gateway chain, and `mockenv check-disclosure` comparing Chrome and curl
requests sent directly to a mock and through edge → gateway with
`disclosure = "none"`. The device check runs [design 0008][d8-dc] I20 on
the user's Mac with the user's Wi-Fi, Ethernet adapters, and tethered
phones.

Changes from the suggested split, with reasons:

- The decision log and its rotation are in M1, not M3. Browsers show the
  same error for every failed tunnel, so the log is the only per-request
  explanation before the M2 dashboard, and an unrotated log would grow
  during M1 use.
- Reload is in M1. Hand edits are the only way to change settings before
  M2, and a restart drops tunnels. M2's settings page reuses the same
  reload.
- The M1 client check moves headless Chrome and curl coverage to M1 close,
  as the user approved, so M1 meets the AGENTS.md T2 trigger for milestone
  acceptance.
- Exposure comes before upstreams. The chain tests need remote source
  classes, the allowlist, and the remote default, so the stage that
  delivers them goes first.
- Interface selection (M1.5) comes after live operation and before M1
  closes, as the user decided. It reuses M1.4's reload, status, and
  counters, and it puts the interface into the decision log and counters
  before M2, so the M2 statistics carry it from their first schema.

## M2 — Statistics and admin

The operator sees which domains went to each upstream, which went direct,
and which were blocked over a chosen period, and edits the configuration as
TOML text in a password-protected page reachable only from the same Mac.
Acceptance uses T0, T1, and the T2 headless Chrome admin check.

| Stage | Done when |
| --- | --- |
| M2.1 — Statistics | Hourly per-host rows in SQLite match the traffic, writes never delay forwarding, retention and folding bound the size, and the proxy runs without the database. Criteria: 0005 S1–S7. |
| M2.2 — Admin access | Only `127.0.0.1` and `localhost` Host values reach the loopback admin listener; the password is set through the CLI and hashed with Argon2id; sessions, CSRF protection, and login backoff behave as specified. Criteria: 0005 A1–A7. |
| M2.3 — Dashboard | Domain tables per upstream, direct, and blocked over `1h`, `24h`, `7d`, `30d`, or a date range; live tunnels and upstream states. Criteria: 0005 A8 and A10. |
| M2.4 — Settings | The configuration is edited as text, validated, written atomically with conflict detection, and reloaded without dropping tunnels. Criteria: 0005 A9. |

## M3 — Install and deploy

cuttle installs from a Homebrew tap, runs under user-level
`brew services`, works in Chrome, Safari, and curl, and has a verified
chained deployment. Acceptance uses T0, T1, and full T2.

| Stage | Done when |
| --- | --- |
| M3.1 — Homebrew tap and service | `brew install`, `brew test`, and `brew audit` pass; `brew services` start, stop, and restart behave as designed, including `SIGTERM` handling, relaunch, the `.env` override, and log locations. Criteria: 0006 P8–P12. Depends on [OI-0003][oi-3] and [OI-0004][oi-4]. |
| M3.2 — Client verification | The [design 0007 D8][d7-8] M3 matrix is recorded in the [compatibility matrix](COMPATIBILITY.md) for Chrome, Safari, and `/usr/bin/curl`, with admin login in Chrome and Safari. Depends on [OI-0002][oi-2] and [OI-0005][oi-5]. |
| M3.3 — Chained deployment | A deployment guide gives the [design 0003 D13][d3-13] configuration, all three private-link cases (routed, NAT, and a link that ends on the edge machine), the trust steps and their consequences, the timeout budget, and verification commands. The two-instance chain is verified with `tools/mockenv`. On the example deployment of D13, the user confirms on the real egress proxy that requests through the gateway instance with `disclosure = "none"` work as direct requests from Chrome on the gateway machine do, or defers that with the user's consent. Depends on [OI-0001][oi-1]. |

## M4 — Full configuration in the web admin

The operator configures everything that `config.toml` holds from the admin
UI, without opening the file: rules, upstreams, interfaces, the proxy and
remote-client settings, and the general settings, plus a password change.
The user put M4 ahead of M3.2 and M3.3 on 2026-11-26. Acceptance uses T0,
T1, and the T2 headless Chrome admin check extended to the form flows.

Decisions (user, 2026-11-26):

- All UI text is English.
- The UI is a finished product, not one form field per configuration
  key: it is designed for appearance and convenience as well as coverage,
  with one visual system across the dashboard and the settings, light and
  dark themes, phone-width layouts, field-level validation, and guidance
  in place of the starter file's comments. The design includes a
  clickable prototype that the user approves before implementation.
- A form save rewrites the whole file in cuttle's canonical TOML form,
  with short generated comments; comments written by hand are not kept.
  The previous file stays in `.bak`, and the page shows the change as a
  diff before it is applied. The TOML text editor stays as an advanced
  page.
- Every form save goes through the existing validation, conflict check,
  atomic write, and reload of [design 0005 D10][d5-10].

| Stage | Done when |
| --- | --- |
| M4.1 — Configuration model and writer | Any valid file read, written in canonical form, and read again gives the same configuration; form edits apply to the current file through one save path with a diff preview, the `base` conflict check, and reload. |
| M4.2 — Rules and upstreams | Rules are listed, added, edited, deleted, and reordered; upstreams are added, edited, and deleted with their live state; "Test a URL" shows the matching rule as `cuttle explain` does. |
| M4.3 — Other settings | Interfaces are defined from the detected system interfaces, and the proxy, remote-client, and general settings have forms; the admin password can be changed with the current password, while the first password is still set with `cuttle admin passwd`. |
| M4.4 — Dashboard integration | A domain on the domains or live page can be routed with a new rule in a few clicks, and the headless Chrome check covers the form flows. |

## M5 — Windows proxy core

Proposed in TASK-0028 by [design 0011](design/0011-windows-platform.md),
on [research 0004](research/0004-windows-platform.md), and accepted on
2026-11-28. cuttle builds for
Windows 11 and Windows 10 22H2 on amd64 and arm64 without cgo. On
Windows it routes, chains, accepts remote clients, serves the admin UI
and statistics, reloads, and stops with a drain, and it misbehaves
nowhere silently: Winsock errors read as errno values do on macOS,
cuttle's files are private through owner-only ACLs, paths come from
`%LOCALAPPDATA%`, and `cuttle stop` drains through the control socket.
Every key that selects interfaces is a configuration error there. Each
release tag gets attested Windows zips on the GitHub release, built and
smoke-tested on GitHub's Windows runners by a workflow and checked before
publication. There is no Windows machine in the project: acceptance uses
macOS T0 with the Windows cross-builds, `go vet`, and unit tests of the
Windows logic, macOS T1 and the admin check, the release workflow's
smoke job, and the outside tester's [checklist](WINDOWS_CHECKLIST.md).

Decisions (user, 2026-11-27): the Windows binaries ship only as assets of
the `neutrospec/cuttle` release, a person outside the project tests on
Windows, and the binaries are not signed. Scope (orchestrator,
2026-11-27): the proxy core first, no interface selection, no service
registration code, and the gateway role with an administrator's firewall
rule. Release (user, 2026-11-28): the next release, 0.3.0, waits until
M5 is complete and ships design 0010's rule keys together with the first
Windows assets. Repository settings (orchestrator, at the user's request,
2026-11-29): the default workflow permission of `neutrospec/cuttle` is
read and immutable releases are enabled. Release testing (user,
2026-12-15): a release is published once the asset check passes,
without waiting for the outside tester, who runs Part A on its published
zips.

| Stage | Done when |
| --- | --- |
| M5.1 — Windows build and seams | `GOOS=windows` builds and `go vet` pass for amd64 and arm64 in T0, and every test compiles for Windows; connection errors classify through one table per platform, so Winsock codes give the reasons and outcomes that errno values give on macOS; paths resolve under `%LOCALAPPDATA%` with the `XDG_*` overrides, without `HOME`; the interface source and bound dial have Windows stubs, and the file checks fail closed until M5.2. It starts after TASK-0029 lands. macOS behavior is unchanged. Criteria: 0011 H1–H3 and H20. |
| M5.2 — File security and the control socket | Files and directories that cuttle creates on Windows get owner-only DACLs; the configuration, password, `.bak`, and socket-directory checks read the owner and DACL instead of mode bits, and their messages give an `icacls` fix; atomic writes replace with write-through and retry sharing violations; a stale socket is replaced after a hard termination. Criteria: 0011 H4–H6 and H11. |
| M5.3 — Stop request and shutdown | `cuttle stop` and `POST /v1/stop` drain on every platform; closing a Windows console window gets a 4 s drain; the log closes before it rotates; panics on Windows go to `crash.log`. Criteria: 0011 H7–H10. |
| M5.4 — Interface selection unavailable | On Windows, `[[interface]]`, every `interfaces` list, and `bind_private` are configuration errors with one clear message, `cuttle interfaces` says the feature is unavailable, the admin UI hides interface fields and explains why, and the UI says "this PC". Criteria: 0011 H12–H14. |
| M5.5 — Windows guide | `docs/WINDOWS.md` and the README give installation, console use, the per-user logon task with its 72-hour, battery, and priority settings fixed, upgrade, removal, the gateway's firewall rule, clients, unsigned binaries, and the limits. |
| M5.6 — Release tooling | A workflow on each tag builds reproducible zips, smoke-tests them on `windows-2025` and `windows-11-arm`, attests them, and creates a draft release; `scripts/release-asset-check` checks the draft's assets for local values, with a binary scan against a baseline, and for the tagged `Main.Version`; the user approves publication, and the outside tester tests the published release's own zips when design 0011 D15 asks for it. A defect in the tagged tree ships as the next patch version. Criteria: 0011 H15–H17. |
| M5.7 — Windows CI | `go test -short ./...` runs on both Windows runners after each push to `main`. Criteria: 0011 H18. |

M5 closes when every stage has landed with its evidence, the smoke job
has passed on both runners, and Part A of the checklist passes on at
least one Windows 11 machine as a standard user, on the zips of a
published release (0011 H19).

## M6 — RD Gateway relay

Proposed in TASK-0050 by [design 0013](design/0013-rd-gateway-relay.md),
on [research 0005](research/0005-rd-gateway-relay.md), and accepted on
2026-12-01. Stages M6.1 to M6.5 have landed (TASK-0051 to TASK-0055)
and are released in 0.5.0; the Windows App check RD1 has passed. The
end-to-end check RD3 has passed: on 2026-12-02, under 0.5.0, Windows
App sessions through the chain froze after the first screen, and 0.5.1
fixed the cause (TASK-0059); on 2026-12-03, with 0.5.1, a second PC, a
PC reached by a name that only the gateway's network resolves (W6), and
the idle step worked, and so did Windows App's gateway connection
through the edge's proxy port without a forward (W5). The `mstsc`
check RD2 has not run.
The user put M6 ahead of M3.2 and M3.3 on 2026-12-01; their checks and
the deployment guide run alongside it. Remote Desktop clients, Windows
`mstsc` and Windows App on macOS, reach Windows PCs through cuttle's
routing: an edge instance forwards a TCP
port through the chain to a gateway instance that serves as their RD
Gateway, and that instance dials each PC through its own rules, address
policy, and interface plans. Acceptance uses T0 and T1 with an in-tree
MS-TSGU test client and a mock RDP target, the T2 admin check, optional
headless FreeRDP runs, and device checks with Windows App on the
operator's Mac, `mstsc` on the user's Windows PC, and the user's
deployment end to end.

Decisions (user, 2026-12-01): the clients are `mstsc` and Windows App on
macOS; both ends sit behind firewalls and cuttle's source allowlist
admits only known addresses, so gateway authentication only satisfies
the clients' handshake; the edge forwards at the TCP level and the far
instance terminates TLS and MS-TSGU; no Microsoft RD Gateway exists in
the deployment, and support for one upstream comes later; cuttle
generates its own certificate if research supports it; no Kerberos, UDP
transport, or RPC over HTTP. Answers to the design's questions (user,
2026-12-01): the RD Gateway accepts any credentials and checks no
account; clients use one DNS name that a hosts entry maps to the edge;
the WebSocket form waits for a device check that needs it; the forward
is general; the admin pages follow the functional stages after a
prototype the user approves; and the user runs the `mstsc` check on a
Windows PC of their own. Revised (user, 2026-12-02): after the Windows
App check RD1 showed the client asking for the WebSocket form first and
falling back to two connections, the WebSocket form is stage M6.5 of
M6.

| Stage | Done when |
| --- | --- |
| M6.1 — TCP forward | A `[[forward]]` listener hands each connection, one to one, to its configured `host:port` target, decided by the rules as a `CONNECT` to it from a client of the listener's class, without the remote port policy, and relayed as a tunnel; upstream routes get a synthetic `CONNECT` head; refusals close the connection and the decision line explains them; status, explain, reload, and shutdown cover forwards. Criteria: 0013 FW1–FW7. |
| M6.2 — RD Gateway | `[rd_gateway]` serves MS-TSGU on its own listener over TLS 1.2+ and HTTP/1.1 with a self-signed RSA certificate that cuttle creates, exports, and renews; NTLM under `Negotiate` and `NTLM` with a Windows-like CHALLENGE accepts any credentials; the two-connection transport, the packet state machine, server keepalives, and the setup and idle timers work; channels are decided by the rules for the session's class with `rd_gateway.ports`, and refusals and failures reach the client as HRESULTs; no user name or machine name is logged; the listener checks sources on accept. Criteria: 0013 RG1–RG15. |
| M6.3 — Through the chain | A rule with `action = "rd-gateway"` hands a `CONNECT` tunnel or a forward's connection to the instance's RD Gateway without a dial, so that an edge forward reaches it through the chain, with one decision line per hop and the session id on both sides of the RD Gateway; keepalives keep an idle session open across every hop. Criteria: 0013 RH1–RH6. |
| M6.4 — Admin pages and guide | After the user approves a prototype, the Forwards and RD Gateway pages, the certificate download and renewal, the route in the dashboard, and Test a URL for channels; a deployment guide with client steps and trust commands. Criteria: 0013 RU1–RU5. |
| M6.5 — WebSocket | The RD Gateway also serves the WebSocket form of the HTTP transport: an authenticated `RDG_OUT_DATA` with an RFC 6455 opening handshake gets `101` and carries the whole session on its one connection, with masked client frames, fragmented and coalesced frames, ping, pong, and close in both directions, and the keepalives and timers of the two-connection form; the connection id may come as `ConId`; `GET` and `RDG_IN_DATA` never upgrade, and clients that do not ask for the upgrade, or whose upgrade is declined, keep the two-connection form; debug lines name each session's form. Criteria: 0013 WS1–WS9. |

M6 closes when M6.1–M6.5 have landed with their evidence and the
Windows App check RD1, the `mstsc` check RD2 on the user's Windows PC,
and the end-to-end check RD3 pass; the stages, RD1, the 0.5.1 fix, and
RD3 are done, so RD2 closes it. RD2 and RD3 also record which transport
form each client uses; RD3 has recorded the WebSocket form for Windows
App. A release that carries M6 changes decisions of design 0011, so the
outside tester's Part A runs on its published zips under 0011 D15.

## Later

- Interface selection on Windows, after checks W1–W6 of research 0004
  ([design 0011 D16](design/0011-windows-platform.md#d16-later-interface-selection-on-windows)).
- Scoop or WinGet, and code signing, if the user wants them.
- T1 on Windows runners, with the race detector on amd64.
- T3 baselines for tunnel throughput, `CONNECT` latency, memory, and open
  descriptors, including the `ProcessType` comparison, then numeric
  targets.
- Upstream failover lists, TLS connections to upstream proxies, and
  upstream authentication, if a need appears.
- Statistics grouped by registrable domain, and metrics export.
- Converting U-labels. Remote `direct` routes to private ranges by
  explicit rule are delivered by `allow_remote_private`
  ([design 0010 D7](design/0010-resolved-address-rules-and-remote-private-reach.md#d7-remote-private-reach-allow_remote_private)).
- Closing established tunnels that a reload newly blocks.
- Name lookups per interface, so that a pinned destination resolves
  through its own interface and a dead uplink behind the primary interface
  no longer fails names ([design 0008 D13][d8-13]).
- Moving long-lived tunnels back to a preferred interface when it returns.
- A PAC file, SOCKS, and Linux support.
- A Microsoft RD Gateway upstream of cuttle, once a deployment has one
  ([design 0013 D17](design/0013-rd-gateway-relay.md#d17-room-for-a-microsoft-rd-gateway-upstream)).

## Non-goals

- **Response caching.** cuttle never terminates client TLS, so it cannot
  cache HTTPS content. Caching only plain `http://` would add storage,
  freshness, and privacy rules for a shared cache (`Vary`,
  `Cache-Control`) for little gain, because browsers keep their own caches.
  Caching HTTPS content would require TLS interception.
- **TLS interception** and filtering on URL paths, headers, or bodies.
- **Hiding anything beyond the request contents** from an egress proxy,
  such as timing, connection reuse, the gateway machine's address, or the
  client's own identity ([design 0003 D5][d3-5]).
- **Transparent proxying.** Clients configure cuttle explicitly.
- **Authentication on the proxy listener.** cuttle never answers `407`.
- **System-wide installation.** No `sudo brew services` and no
  LaunchDaemon.

[d3-5]: design/0003-upstream-chaining-and-exposure.md#d5-non-disclosure-toward-an-egress-proxy
[d3-13]: design/0003-upstream-chaining-and-exposure.md#d13-edge-gateway-and-egress-deployment
[d7-8]: design/0007-test-environment-and-gates.md#d8-client-checks
[d8-13]: design/0008-interface-selection.md#d13-name-resolution
[d8-dc]: design/0008-interface-selection.md#device-check-i20
[oi-1]: OPEN_ISSUES.md#oi-0001--real-egress-proxy-and-private-link-in-the-example-deployment
[oi-2]: OPEN_ISSUES.md#oi-0002--safari-and-cfnetwork-behavior-unverified
[oi-3]: OPEN_ISSUES.md#oi-0003--homebrew-and-launchd-behavior-unverified
[oi-4]: OPEN_ISSUES.md#oi-0004--tap-hosting-repository-remote-and-licence
[oi-5]: OPEN_ISSUES.md#oi-0005--private-root-trust-through-the-chain
[oi-8]: OPEN_ISSUES.md#oi-0008--interface-behavior-on-the-users-devices
[d5-10]: design/0005-statistics-and-admin.md#d10-settings
