# Changelog

Notable changes to cuttle. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions
follow [Semantic Versioning](https://semver.org/). Before 1.0, a small
improvement raises the last number, and a substantial feature, a change
that affects upgrading, or the end of a platform's support the middle
one.

## [Unreleased]

### Removed

- Support for macOS 15 and older, from 0.7.0 on: cuttle supports macOS 26
  and later. Homebrew has no prebuilt bottle for the older versions; it
  may still build cuttle from source there, but no release is tested on
  them.

## [0.7.0] - 2026-12-23

The Forwards page shows each forward's traffic over the last hour, 24
hours, 7 days, or 30 days instead of the last 24 hours only.

### Added

- The Forwards page shows each forward's traffic over the last hour, 24
  hours, 7 days, or 30 days, chosen above the list, with 24 hours by
  default as before
  ([design 0013 D14](docs/design/0013-rd-gateway-relay.md#traffic-window-of-the-forwards-page)).
  The row menu opens the forward's hosts over the same window, and
  adding, editing, or deleting a forward returns to it. A delete's
  review still gives the last 24 hours.

### Changed

- The Windows zips are built with Go 1.27.5.

## [0.6.0] - 2026-12-15

Statistics per forward: traffic through a forward, such as Remote
Desktop straight to a PC, now shows under the forward's name. The
statistics database moves to a new schema at the first start; see
Upgrading before going back to an earlier version.

### Added

- Statistics per forward: cuttle records each forward's connections
  under the forward's name as well as under its target host, so that
  two forwards to one target keep their own numbers
  ([design 0005 D9](docs/design/0005-statistics-and-admin.md#d9-dashboard)).
  The overview gains a Forwards table with each forward's connections,
  failures, and bytes over its window, the domains page a Forward
  filter, and the Forwards page a menu item that opens the forward's
  hosts. A renamed forward starts again at zero under its new name, and
  its rename review says so; a delete's review gives the forward's last
  24 hours.

### Changed

- The Forwards page's "Last 24 hours" shows each forward's own
  connections, bytes, and failures in place of its target host's
  totals, which also counted every `CONNECT` to that host
  ([design 0013 D14](docs/design/0013-rd-gateway-relay.md#d14-admin-ui)).

### Upgrading

- The statistics database moves to schema version 3 at the first start,
  keeping every row, so that it can record each forward's connections
  under the forward's name. Rows from before the upgrade have no
  forward, so a forward's totals start at the upgrade. 0.5.1 and
  earlier then refuse the database and run without statistics; to
  downgrade, stop cuttle, remove `stats.db` and its `-wal` and `-shm`
  files, and accept the loss of the statistics.
- The upgrade rebuilds the statistics table, so `stats.db` grows to
  about twice its size; the old table's space then holds new rows or
  returns to the disk at up to 4 MB an hour. The `-wal` file is emptied
  as soon as the upgrade is done.

## [0.5.1] - 2026-12-02

A fix for Remote Desktop through the RD Gateway with Windows App on
macOS. Nothing else changes, and configuration files need no edits.

### Fixed

- Windows App sessions through the RD Gateway froze right after the
  first screen update, and the client reconnected every 25 to 90
  seconds: the gateway sent the target's bytes in data packets of up to
  32 KiB, which Windows App on macOS could not take, and the client
  stopped reading the gateway's stream. Data packets now stay within
  4,096 bytes, 4,086 of them data, on both transports
  ([design 0013 D10](docs/design/0013-rd-gateway-relay.md#d10-channels-routing-the-target)).

## [0.5.0] - 2026-12-02

cuttle can now carry Remote Desktop from Windows `mstsc` and from Windows
App on macOS through its chain: an edge instance forwards a TCP port to
a gateway instance, which serves as the clients' RD Gateway and decides
each target PC by its own rules (roadmap milestone M6,
[design 0013](docs/design/0013-rd-gateway-relay.md)). The
[RD Gateway guide](docs/RD_GATEWAY.md) gives the setup. Windows App on
macOS has passed its device check; the check with `mstsc` and the check
on a deployment end to end are still open
([What is still to be checked](docs/RD_GATEWAY.md#what-is-still-to-be-checked)).

### Added

- Forwards: a `[[forward]]` table with `name`, `listen`, `target`, and
  an optional `note` adds a listener whose every connection becomes one
  byte stream to the `host:port` target. The target is routed as a
  `CONNECT` to it from a client of the listener's class would be,
  without the remote port policy, and the stream is relayed as a tunnel
  with an outbound connection of its own. A forward carries any TCP
  service, such as an RD Gateway's port or SSH. Its listener follows the
  rules of the proxy's: a non-loopback one needs `proxy.remote.sources`,
  checks each peer before it reads a byte, and shares the connection
  limits. Toward an upstream, the `CONNECT` carries only `Host` and, on
  a `disclosure = "via"` upstream, cuttle's `Via` entry. A refused or
  failed route closes the connection without a byte, and the decision
  line, of the new kind `forward`, says why
  ([design 0013 D2](docs/design/0013-rd-gateway-relay.md#d2-the-forward)).
  Forward only to services that use TLS for their own name or
  authenticate their clients: any web page in a browser on a machine
  that reaches the listener can write to it
  ([D15](docs/design/0013-rd-gateway-relay.md#d15-security-and-privacy)).
- The RD Gateway: an `[rd_gateway]` table with `names`, and the
  optional `listen`, `ports`, and `keepalive`, makes the instance serve
  the server role of MS-TSGU to clients that set it as their gateway.
  It runs TLS 1.2 or later with a certificate for `names` that cuttle
  creates, and authenticates each connection with NTLM under
  `Negotiate` and `NTLM`, accepting any credentials: the source
  allowlist decides who can connect, and each target PC still asks for
  its own sign-in. It serves both forms of the HTTP transport: one
  connection upgraded to a WebSocket, which Windows App on macOS takes,
  and two connections, OUT and IN, for clients that do not ask for the
  upgrade. No user name, domain, or machine name that a client sends is
  logged or shown
  ([D4–D6](docs/design/0013-rd-gateway-relay.md#d4-the-rd-gateway-endpoint)).
- The RD Gateway's certificate is a self-signed RSA 2048 leaf for the
  DNS names of `rd_gateway.names`, valid for 825 days, which `cuttle
  serve` creates when none exists, in the `rd-gateway` directory that
  `cuttle paths` lists; an operator's own PEM pair placed there is used
  as it is. `cuttle rd-gateway cert` shows it, `cuttle rd-gateway export
  [--out FILE]` writes it with the commands that make a Windows or macOS
  user trust it, and `cuttle rd-gateway renew` creates a new key and
  certificate and reloads the running instance. `cuttle check`, `cuttle
  status`, and the admin UI warn when the certificate does not cover
  `names`, from 30 days before it expires, and once it has expired
  ([D7](docs/design/0013-rd-gateway-relay.md#d7-certificate)).
- The rule action `rd-gateway`, valid in a `[[rule]]` while
  `[rd_gateway]` is configured, hands a `CONNECT` tunnel, or a forward's
  connection, to this instance's RD Gateway in process, with nothing
  dialed. An edge instance's forward thus reaches a gateway instance's
  RD Gateway through the existing chain and its proxy port, without a
  port or an address exception of its own. A plain-HTTP request decided
  `rd-gateway` gets `400`
  ([D3](docs/design/0013-rd-gateway-relay.md#d3-the-rd-gateway-action)).
- Channels: each target PC that a client asks for is decided by the
  rules as a `CONNECT` to it from a client of the session's class would
  be, with the decision kind `channel`, and opened as that `CONNECT`
  would be, directly or through an upstream. Sessions that arrive
  through an edge instance are remote, so their PCs need
  `proxy.remote.allow_direct = true` and a `direct` rule with
  `allow_private` and `allow_remote_private`, and
  `rd_gateway.ports`, default `[3389]`, takes the place of
  `proxy.remote.ports` for their channels. A refused or failed channel
  reaches the client as an HRESULT, which its decision line records as
  `hresult`
  ([D10, D11](docs/design/0013-rd-gateway-relay.md#d10-channels-routing-the-target)).
- `cuttle check` validates the new tables: it refuses, among others, a
  forward or RD Gateway listener that repeats another listener of the
  instance, a forward whose target is one of the instance's forward
  listeners, an upstream at a forward or RD Gateway listener, an IP
  literal in `rd_gateway.names`, and the action `rd-gateway` without
  `[rd_gateway]` or as a default. It warns about a gateway name without
  a dot, an RD Gateway that no listener or rule reaches, a
  `proxy.idle_timeout` not longer than `rd_gateway.keepalive`, and a
  forward whose target the rules block. A reload applies every new key
  except the listeners, which apply at the next start and are listed
  under `restart_required` as `forward` and `rd_gateway.listen`
  ([D12](docs/design/0013-rd-gateway-relay.md#d12-configuration-validation-and-reload)).
- `cuttle explain --forward NAME` explains a forward's target for its
  listener's class, and `cuttle explain --channel HOST:PORT` a target PC
  as a channel, with `rd_gateway.ports` under `--remote`. A target that
  an `rd-gateway` rule takes is explained as handed to this instance's
  RD Gateway, with nothing dialed. Test a URL in the admin UI has "As an
  RD Gateway channel", which adds the HRESULT that the client gets.
- Observability: decision lines of the kinds `forward` and `channel`,
  with the fields `forward`, `session`, and `hresult` where they apply;
  in `cuttle status` and `/v1/status`, the forward listeners, the RD
  Gateway's state, listener, certificate, and open sessions, and tunnels
  of the kinds `forward` and `channel`; the counters `forwards_active`,
  `rd_gateway_sessions_active`, `rd_gateway_auth_total`, and
  `rd_gateway_session_errors_total`, and the label values
  `kind="forward"`, `kind="channel"`, and `action="rd-gateway"`; and
  log lines for the certificate, failed sign-ins, and session errors,
  with debug lines that record each session's transport form, requests,
  packets, and WebSocket control frames without the values of the
  client's fields
  ([D13](docs/design/0013-rd-gateway-relay.md#d13-observability)).
- The admin UI has a Forwards page, which lists each forward with its
  listener's state, the clients that reach it, the route of its target,
  and its connections, and adds, edits, and deletes forwards through
  the review. Its RD Gateway page shows the state, what reaches the RD
  Gateway, the open sessions, the certificate with "Download
  certificate" and "Renew certificate…", the client setup for Windows
  App on macOS and `mstsc` on Windows, and the `[rd_gateway]` settings,
  through which it turns the RD Gateway on, edits it, and turns it off
  through the review.
  The rule editor offers the action "RD Gateway on this instance", and
  the overview, domains, and live pages show the route `rd-gateway` in
  a color of its own, an RD Gateway panel, forwards and channels, and a
  banner while the certificate needs renewing or the RD Gateway is
  unavailable
  ([D14](docs/design/0013-rd-gateway-relay.md#d14-admin-ui)).
- The [RD Gateway guide](docs/RD_GATEWAY.md): the configurations of an
  edge and a gateway instance and of one instance alone, the
  certificate, the hosts entry, trust step, and gateway settings on each
  client machine, idle timeouts along the chain, statistics, checking
  the setup, and troubleshooting.

### Changed

- The statistics database moves to schema version 2, which can also
  record the route `rd-gateway` (see Upgrading). The admin UI's route
  totals list `rd-gateway` after the upstreams and before `block`, and
  its route filter offers it. On a gateway instance an RDP session
  counts twice, once as its TLS stream under `rd-gateway` and once under
  its channel's route, as two hops would
  ([D13](docs/design/0013-rd-gateway-relay.md#d13-observability)).
- `cuttle status` prints an `rd-gateway` line, `off` without
  `[rd_gateway]`, and `cuttle paths` an `rd-gateway` line with the
  certificate's directory. `/v1/status` and `cuttle status --json` gain
  `forwards` and `rd_gateway`, and `cuttle paths --json` gains
  `rd_gateway`.
- The admin UI's Live page lists forwards and channels with the
  tunnels, under the title "Active connections".
- On Windows, forwards and the RD Gateway are built as on macOS
  ([0013 D16](docs/design/0013-rd-gateway-relay.md#d16-windows)); the
  Windows CI builds them and runs their unit tests, and no step of the
  Windows checklist runs them yet. The
  [Windows guide](docs/WINDOWS.md#forwards-and-the-rd-gateway) adds the
  inbound firewall rule that a forward or RD Gateway listener on a
  non-loopback address needs, and, for `mstsc` on the PC, the hosts
  entry, which needs an administrator, and the trust step with
  `certutil -user`, which does not. Its removal steps also remove these
  firewall rules, the trusted certificate, and the hosts line.

### Fixed

- On Windows, when the instance exits between `cuttle stop`'s status
  request and its watch, `cuttle stop` now exits 1 before it sends the
  stop request, as on macOS. Before, Windows let it watch the exited
  process, whose object stays while any handle to it is open, and send
  the request anyway
  ([design 0011 D8](docs/design/0011-windows-platform.md#d8-stop-request-signals-and-shutdown)).

### Upgrading

- Run `cuttle check` before restarting with 0.5.0: on macOS after
  `brew upgrade cuttle` and before `brew services restart cuttle`, and
  on Windows as the [Windows guide](docs/WINDOWS.md#upgrade) says. A
  file that 0.4.0 accepted stays valid and routes as before;
  `[[forward]]`, `[rd_gateway]`, and the action `rd-gateway` are
  optional, and nothing listens or is created for them until the file
  has them.
- The statistics database moves to schema version 2 at the first
  start, keeping every row, so that it can record the new route
  `rd-gateway`. An earlier release then refuses it and runs without
  statistics; to downgrade, stop cuttle, remove `stats.db` and its
  `-wal` and `-shm` files, and accept the loss of the statistics.
- A script that reads `cuttle status` or `cuttle paths` line by line
  finds the new `rd-gateway` line in each.
- 0.4.0 and earlier refuse a file that contains a `[[forward]]` or
  `[rd_gateway]` table, as an unknown key, or a rule with the action
  `rd-gateway`. Before downgrading, remove them from the configuration.

## [0.4.0] - 2026-12-01

On macOS, a direct rule or an upstream can now let its private
addresses fail over between the interfaces of its list, so that an
upstream proxy on a private address fails over as one on a public
address does, and a demoted interface comes back only after a
background recheck or a connection through it succeeds
([design 0012](docs/design/0012-private-route-failover-and-rechecks.md)).

### Added

- `bind_private` on an `[[upstream]]` with its own `interfaces`, on
  macOS: the upstream's private addresses that only the default route
  covers, or no route, are bound to its interfaces, as a rule's are.
  Without the key, an upstream's private addresses keep system routing.
  `cuttle check` warns that the key has no effect on an upstream whose
  address is a literal that is not private
  ([design 0012 D2](docs/design/0012-private-route-failover-and-rechecks.md#d2-bind_private-on-upstreams)).
- `failover_private` on a `direct` rule and on an upstream, with
  `bind_private = true` in the same table, on macOS: a private address
  whose own route goes through a listed interface starts on that
  interface and moves to the rest of the list, in order, with the
  attempt timeout, demotion, and `skipped` field that public addresses
  get. An upstream on a private address then reaches the next listed
  interface when the path through its route's interface fails, instead
  of starting the upstream hold. Routes through unlisted interfaces,
  such as a VPN's, keep system routing. A failover reaches the next
  interface's network, where the same private address can be another
  host, so list only interfaces of the network that holds these
  addresses
  ([design 0012 D3, D4](docs/design/0012-private-route-failover-and-rechecks.md#d3-placing-private-addresses-by-their-route-failover_private)).
- The admin UI's upstream editor has "Bind private addresses to these
  interfaces" and "Fail over private addresses routed through these
  interfaces", the rule editor has the second one, the upstream list
  shows "bind private" and "failover private" badges, and the rules
  chain a "failover private" badge.
  `cuttle explain` and Test a URL say how the list places private
  addresses under the keys.
- Rechecks of a demoted interface, on macOS: once it is due, the next
  request that connects through an interface it would have preceded
  starts one TCP connection through it in the background, to the address
  and port that the request reached; that connection writes no byte and
  is closed at once. A recheck that connects restores the interface; one
  that fails doubles the wait for the next, from
  `proxy.interface_demotion` up to the new key
  `proxy.interface_recheck_max`, default `"5m"`, 1 s–1 h, or up to
  `interface_demotion` when that is longer; `cuttle check` warns when
  the file sets `interface_recheck_max` below `interface_demotion`. A
  refused recheck keeps the interface demoted without lengthening the
  wait. Each recheck that does not connect logs an `interface recheck`
  line with the decision id of the request that started it, and
  `interface_rechecks_total` counts the recorded rechecks by
  `interface` and `result`: `connected`, `failed`, or `inconclusive`
  ([design 0012 D8, D9](docs/design/0012-private-route-failover-and-rechecks.md#d8-the-recheck)).
- The admin UI's Proxy page has "Longest recheck interval", and its
  "Demotion" field is now "First recheck after demotion".

### Changed

- A demotion no longer expires. A demoted interface stays last in every
  list until a recheck or a connection through it succeeds, so requests
  no longer wait on a dead path each time a demotion would have ended,
  and `proxy.interface_demotion` is now the wait before the first
  recheck. A change of the interface's state, such as a new address,
  makes it due for a recheck at once instead of ending the demotion, and
  a reload that sets `interface_demotion = "0s"` ends every demotion.
  The `interface restored` line's `cause` is `rechecked`, `connected`,
  or `disabled`, never `expired` or `state_changed`; it carries
  `demoted_for`, and for `rechecked` and `connected` the decision id.
  The `interface demoted` line has `recheck_in` instead of `for`. Every
  end of a demotion closes the idle pooled connections of the direct
  routes and upstreams whose lists hold the interface, and an interface
  that comes back online while demoted closes none
  ([design 0012 D7](docs/design/0012-private-route-failover-and-rechecks.md#d7-demotion-without-expiry-revises-0008-d9)).
- `cuttle status` and `/v1/status` drop `demoted_until` from each
  interface and add `recheck_at`, `recheck_interval`, and
  `rechecks_failed`, which are empty or zero unless the interface is
  demoted. The text form shows `demoted, recheck in 3m12s (every 4m0s,
  3 failed)`, or `recheck due` once that time has passed, instead of
  `demoted until`. The admin UI's interface states read "Demoted,
  recheck in 3 min, every 4 min" or "Demoted, recheck due" instead of
  "Demoted until" and a time
  ([design 0012 D10](docs/design/0012-private-route-failover-and-rechecks.md#d10-observability)).
- The decision log's `skipped` field lists interfaces in the dial
  order, which differs from the list only when `failover_private` puts
  a route's interface first.
- `cuttle check` words its warning about a list on an upstream at a
  non-public literal by the address: a loopback literal, a private
  literal, which it warns about only without `bind_private`, or a
  link-local or reserved literal. It no longer warns that an upstream at
  a loopback or private literal has no interfaces while
  `proxy.interfaces` is set.
- The starter configuration that `cuttle init` and the first `cuttle
  serve` write shows `interface_demotion` and `interface_recheck_max` in
  its interface comments.
- On Windows, `bind_private` and `failover_private` on an upstream and
  `failover_private` on a rule are configuration errors, whatever their
  value, like every other key that selects interfaces, and
  `proxy.interface_recheck_max` is accepted and has no effect, like the
  other interface timings
  ([Windows guide](docs/WINDOWS.md#not-available-on-windows)).

### Upgrading

- Run `cuttle check` before restarting with 0.4.0: on macOS after
  `brew upgrade cuttle` and before `brew services restart cuttle`, and
  on Windows as the [Windows guide](docs/WINDOWS.md#upgrade) says. A
  file that 0.3.0 accepted stays valid.
- Every configuration with an interface list, in `proxy.interfaces` or
  on a rule or an upstream, gets the new demotion: a demoted interface
  no longer returns to its place when `proxy.interface_demotion` has
  passed, but stays last until a recheck or a connection through it
  succeeds, and cuttle now opens those rechecks, TCP connections without
  data, through the demoted interface. A recheck uses the address family
  that the request connected with, so an interface that is online for
  IPv4 or IPv6 only can stay demoted, with `recheck due`, while every
  request through a later interface connects with the other family.
  `interface_demotion = "0s"` still turns demotion off, and with it
  every recheck. A configuration without lists sees no change. A script
  that looks for the `interface restored` causes `expired` or
  `state_changed`, or for the `interface demoted` line's `for`, no
  longer finds them.
- A script that reads `demoted_until` from `/v1/status` or `cuttle status
  --json` finds no such field: test `state` for `demoted`, and read
  `recheck_at` for the next recheck.
- 0.3.0 and earlier refuse a file that contains a `failover_private`
  key, a `bind_private` key in an `[[upstream]]` table, or
  `proxy.interface_recheck_max`, as an unknown key. Before downgrading,
  remove every such line from the configuration.

## [0.3.0] - 2026-11-29

cuttle now runs on Windows, with attested release zips for x64 and Arm64
(roadmap milestone M5,
[design 0011](docs/design/0011-windows-platform.md)), and rules can match
names by their looked-up addresses and let remote clients reach the
private addresses that they name
([design 0010](docs/design/0010-resolved-address-rules-and-remote-private-reach.md)).

### Added

- Windows: cuttle runs on Windows 11 and Windows 10 22H2, on x64 (amd64)
  and Arm64, where it routes, chains, accepts remote clients, serves the
  admin UI and statistics, reloads with `cuttle reload` or the admin UI,
  and stops with `cuttle stop`. Its files live in
  `%LOCALAPPDATA%\cuttle`, with the `XDG_*` variables as overrides. The
  files and folders it creates get private access lists, which admit
  only the user, SYSTEM, and Administrators, and it refuses a
  configuration that another account can change, or a password file that
  another account can read, naming the `icacls` command that fixes it.
  Interface selection is not available on Windows: every key that
  selects interfaces, `bind_private` included, is a configuration error
  there, `cuttle interfaces` says so, and the admin UI shows no interface
  settings. The binaries are not code-signed. The
  [Windows guide](docs/WINDOWS.md) covers installing from the release
  zips, unsigned binaries and Smart App Control, running cuttle in a
  console or at logon with a per-user scheduled task, clients, upgrade,
  removal, a gateway instance's firewall rule, name resolution, and the
  limits.
- Windows release zips: each release from this one on attaches
  `cuttle-X.Y.Z-windows-amd64.zip`, `cuttle-X.Y.Z-windows-arm64.zip`, and
  `SHA256SUMS`. A release workflow builds them reproducibly with the
  pinned Go, smoke-tests them on Windows x64 and Arm64, and attests them,
  so that `gh attestation verify` shows that the workflow built a zip on
  GitHub's runners
  ([Download and check](docs/WINDOWS.md#download-and-check)).
- Address conditions: a rule's `resolved_cidrs` matches names whose
  looked-up addresses fall inside its prefixes, and IP literals inside
  them, so a proxy auto-config file's `dnsResolve` conditions can be
  written as rules
  ([design 0010](docs/design/0010-resolved-address-rules-and-remote-private-reach.md)).
  A name that reaches such a rule is looked up once; the address that
  decided the route is the address that is dialed, and a direct dial uses
  only the addresses that matched. `cuttle check` warns about prefixes
  that change nothing, can never match, match every address, or that the
  dial refuses. The rule editor has a "Resolved CIDRs" list, and the
  rules chain marks those prefixes "resolves to".
- `cuttle explain --address IP` decides with given addresses, and
  `cuttle explain --resolve` looks the name up once; a `lookup` line says
  where a lookup is needed. Test a URL in the admin UI has "Resolves to"
  and "Look up" for the same.
- Decision lines carry `lookup` and `resolved` when a decision made a
  lookup or matched by address, and `decision_lookups_total` counts the
  lookups by result.
- Remote private reach: a `direct` rule with `allow_remote_private`, and
  `allow_private`, lets remote clients, such as an edge instance, reach
  the private addresses that the rule names by host, domain, or prefix,
  when `proxy.remote.allow_direct` is on
  ([design 0010 D7](docs/design/0010-resolved-address-rules-and-remote-private-reach.md#d7-remote-private-reach-allow_remote_private)).
  Loopback, this host's own addresses, and the private addresses of
  `proxy.remote.sources` stay refused. `cuttle check` refuses the key on
  a rule that is not `direct`, without `allow_private`, on a rule with
  only `ports`, or with a prefix wider than `/8` (IPv4) or `/7` (IPv6),
  and warns while `proxy.remote.allow_direct` is false, when a prefix
  holds one of this instance's listeners, and when it overlaps
  `proxy.remote.sources`. The rule editor has the checkbox with its
  messages in place, and the rules chain shows a "remote private" badge.
- `bind_private` on a `direct` rule with its own `interfaces`, on macOS:
  a private address that only the default route covers, or no route at
  all, is bound to the rule's interfaces in order, like a public address,
  and never dialed through system routing; one with a more specific
  route, such as a VPN's or a local subnet's, keeps that route
  ([design 0010 D6](docs/design/0010-resolved-address-rules-and-remote-private-reach.md#d6-private-addresses-under-an-interface-list-bind_private)).
  cuttle asks the routing table once per private address when it dials,
  without sending traffic. `cuttle check` refuses the key on a rule that
  is not `direct` or has no `interfaces` of its own. For a rule with the
  key it no longer warns that the list does not apply to private
  addresses, only that it does not apply to loopback addresses, where
  the rule reaches them. The rule editor shows the checkbox with "Only
  these interfaces", and the rules chain shows a "bind private" badge.
- `cuttle stop [--timeout DURATION]` asks the running instance to stop
  through the control socket's new `POST /v1/stop`. The instance drains
  as on `SIGINT`: in-flight plain-HTTP requests get up to 5 s, and
  tunnels close. `cuttle stop` waits until it has exited, 15 s by
  default, and prints `stopped (pid N)`; the log line reads
  `msg=stopping cause=stop_request`
  ([design 0011 D8](docs/design/0011-windows-platform.md#d8-stop-request-signals-and-shutdown)).
  Under `brew services`, launchd starts cuttle again after `cuttle stop`;
  use `brew services stop cuttle` there.

### Changed

- A remote client's direct dial reads this host's own addresses fresh
  instead of from the 10 s cache, so an address the host has just gained
  is refused at once. If no read of the host's addresses has ever
  succeeded, remote direct dials are refused with
  `502 destination_ip_prohibited` and "own addresses unknown", and a
  warning is logged at most once a minute.
- `cuttle check` also warns about a `cidrs` entry inside an earlier
  rule's prefix, not only an equal one, and about a rule that can never
  match because an earlier rule has only a `ports` condition that covers
  its ports. These warnings, and the existing warnings about a `hosts`,
  `domains`, or `cidrs` entry that repeats an earlier rule, stop at 20
  per rule and key, followed by one line `… and N more`.
- In the admin UI, a list with more than 50 entries shows its count and
  first entries and is edited as text, without chips, so that a long list
  stays responsive.
- The starter configuration that `cuttle init` and the first `cuttle
  serve` write marks its interface comments as macOS only.
- An `XDG_RUNTIME_DIR` that is set to an absolute path but is missing,
  not a private directory, or too long for the control socket no longer
  falls back to the default socket in `$TMPDIR`, which can belong to
  another cuttle, such as the installed service. `cuttle status`,
  `reload`, and `stop` exit 1 with the reason, `cuttle serve` runs
  without a control socket and logs a warning, and `cuttle paths` ends
  the control line with `no control socket`. An unset, empty, or
  relative `XDG_RUNTIME_DIR` falls back as before.

### Upgrading

- On macOS, run `cuttle check` after `brew upgrade cuttle` and before
  `brew services restart cuttle`. A file that 0.2.0 accepted stays valid,
  but `cuttle check` may now warn about entries and rules that can never
  match.
- An `XDG_RUNTIME_DIR` that is set, in your shell or in the service's
  `cuttle.env`, must name an existing private directory that is short
  enough for the socket; otherwise cuttle now runs without a control
  socket instead of using the default one. `cuttle paths` shows the
  reason.
- 0.2.0 and earlier refuse a file that contains a `resolved_cidrs`,
  `allow_remote_private`, or `bind_private` key, as an unknown key.
  Before downgrading, remove every such line from the configuration.

## [0.2.0] - 2026-11-26

The whole configuration can now be edited in the admin UI, without
opening `config.toml` (roadmap milestone M4,
[design 0009](docs/design/0009-web-configuration.md)).

### Added

- Settings pages for rules, upstreams, interfaces, the proxy, remote
  clients, and general settings. Rules are added, edited, duplicated,
  deleted, and reordered; upstreams show their live state; interfaces are
  defined from the ones detected on this Mac.
- Review before apply: every change opens a review with the diff of the
  file, and nothing is written until Apply changes. Applying checks that
  the file did not change since the review, writes it atomically, keeps
  the previous file as `config.toml.bak`, and reloads without dropping
  tunnels.
- Restore: the Advanced page shows the previous version and restores it
  through the same review.
- The domains page filters by rule as well as by route, source, and
  interface, and each rule name links to its page.
- Route a host: "Route…" on the overview, domains, and live pages sends a
  host direct, through an upstream, or to block with a new rule or by
  adding it to an existing rule.
- Test a URL on the rules page and in the rule editor shows the matching
  rule and route, with the same logic as `cuttle explain`.
- `cuttle explain` prints an `address` line: for an IP literal on a direct
  route, whether the address is allowed or refused, as the dial would
  decide; for a name, which address classes are allowed after
  resolution.
- An optional `note` key on rules, upstreams, and interfaces: one line of
  up to 120 characters for the operator, shown in the admin UI.
- The account page changes the admin password with the current password.
  The first password is still set with `cuttle admin passwd`.

### Changed

- The overview opens with one sentence and a bar that show where traffic
  went, followed by the top hosts of each route.
- The admin UI has one visual system with light and dark themes and
  layouts for phone widths. A small same-origin script adds dialogs and
  other conveniences; every page also works without it.
- A save from a settings form rewrites the whole file in cuttle's
  canonical form with short generated comments. Comments written by hand
  are not kept; the previous file stays in `config.toml.bak`.
- The settings page is now the Advanced page. It still edits the file as
  TOML text, a save goes through the review, and the text is written as
  typed, so comments written there are kept.
- `new` is reserved as a rule, upstream, and interface name, because
  `/rules/new`, `/upstreams/new`, and `/interfaces/new` add one.

### Fixed

- When the directory sync after an atomic write fails, the file already
  holds the new content. cuttle now reports the configuration, the admin
  password, and the starter configuration as saved with a warning, and
  the admin UI reloads the saved configuration, instead of reporting a
  failure.

### Upgrading

- Run `cuttle check` after `brew upgrade cuttle` and before
  `brew services restart cuttle`. A configuration that names a rule,
  upstream, or interface `new` is now invalid, and `cuttle serve` refuses
  to start with it; `cuttle check` names the entry to rename.
- cuttle 0.1.0 refuses a file that contains a `note` key, as an unknown
  key. Before downgrading to 0.1.0, remove every `note` line from the
  configuration.

## [0.1.0] - 2026-11-26

The first release.

### Added

- An explicit forward proxy for macOS clients: HTTPS `CONNECT` tunnels,
  plain `http://` requests, and WebSocket upgrades. Tunnels stay
  end-to-end TLS; cuttle never decrypts traffic and caches nothing.
- Routing by ordered rules on host name, domain, IP prefix, and port, to
  `direct`, `upstream:<name>`, or `block`. Direct routes reach loopback
  addresses, and private addresses reached by name, only through a rule
  that allows them; they always refuse link-local addresses; remote
  clients reach only public addresses; and a failed upstream never falls
  back to `direct`.
- Upstream chaining through plain HTTP proxies, such as an edge instance,
  a gateway instance, and an egress proxy. `disclosure = "via"` adds one
  cuttle `Via` entry, which stops loops between instances;
  `disclosure = "none"` sends requests that disclose no intermediary. An
  unreachable upstream is held, so later requests fail at once with
  `503`.
- Listeners for remote clients over a private link, with a source
  allowlist, their own ports and default, and connection limits.
- Interface selection: named Wi-Fi, Ethernet, or tethered-phone
  interfaces in priority order, with per-rule and per-upstream lists and
  failover to the next interface.
- `cuttle init`, `check`, `explain`, `paths`, `interfaces`, `status`, and
  `reload`; reload keeps established tunnels, and `SIGTERM` drains
  in-flight requests.
- A decision log with rotation, live counters, and hourly per-host
  statistics in SQLite with retention.
- A password-protected admin UI on loopback: a dashboard of domains per
  route over a chosen window, live tunnels, and a settings page that edits
  the configuration as TOML text. The password is set with
  `cuttle admin passwd` and stored as an Argon2id hash.
- A Homebrew formula in the `neutrospec/tap` tap that runs cuttle as a
  user-level service under `brew services`, with paths that follow the
  XDG Base Directory specification.

[Unreleased]: https://github.com/neutrospec/cuttle/compare/v0.7.0...HEAD
[0.7.0]: https://github.com/neutrospec/cuttle/compare/v0.6.0...v0.7.0
[0.6.0]: https://github.com/neutrospec/cuttle/compare/v0.5.1...v0.6.0
[0.5.1]: https://github.com/neutrospec/cuttle/compare/v0.5.0...v0.5.1
[0.5.0]: https://github.com/neutrospec/cuttle/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/neutrospec/cuttle/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/neutrospec/cuttle/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/neutrospec/cuttle/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/neutrospec/cuttle/releases/tag/v0.1.0
