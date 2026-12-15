# Glossary

The documentation uses these terms. Use them in documents, briefs, reports,
code comments, and messages. A particular network setup is an instance of
these terms, not a separate concept: the maintainer's own setup appears
only as the labelled example deployment in [0003 D13][d3-13]. Earlier
commits and the research notes use older wording; the
[mapping table](#mapping-from-earlier-wording) at the end translates it.

## Deployment

- **Instance.** One running cuttle process with its own configuration. Its
  instance name, the top-level `name`, appears in the `Via` entries it adds
  on `via` routes and in its `Proxy-Status` members ([0003 D2][d3-2],
  [D6][d3-6]).
- **Edge instance.** The cuttle instance that clients point at.
- **Gateway instance.** A cuttle instance inside another network. It
  accepts allowlisted remote clients, usually edge instances, and forwards
  to restricted destinations through that network's egress proxy.
- **Edge machine, gateway machine.** The host that runs the edge or gateway
  instance.
- **Restricted destinations.** Destinations reachable only from inside
  another network or through its egress proxy.
- **Private link.** The network path between instances, such as a VPN,
  WireGuard, or Tailscale.
- **Edge → gateway → egress chain.** The chained deployment of
  [design 0003 D13][d3-13]. The edge instance sends restricted
  destinations over a private link to a gateway instance, which forwards
  them through its network's egress proxy.
- **Example deployment.** The maintainer's own setup, mapped onto these
  terms in one labelled subsection of [0003 D13][d3-13].
- **Stop request.** `POST /v1/stop` on the control socket, which
  `cuttle stop` sends. The instance answers with its PID and then shuts
  down with the full drain, as `SIGINT` does; the control socket is
  the only channel that takes it ([0006 D6][d6-6], [0011 D8][d11-8]).

## Proxies and upstreams

- **Upstream.** A named plain-HTTP proxy, declared in `[[upstream]]`, that
  carries requests on an `upstream:<name>` route. It may be another cuttle
  instance or a third-party proxy.
- **Egress proxy.** A third-party upstream proxy that a network requires
  for outbound traffic. It may inspect TLS.
- **TLS-inspecting proxy.** A proxy that terminates TLS inside tunnels and
  re-signs server certificates with its own root.
- **Inspection root CA.** The private root a TLS-inspecting proxy signs
  with. Clients must trust it.
- **Strict upstream.** An upstream that rejects or mishandles requests that
  reveal an intermediary.
- **Disclosure mode.** The required per-upstream setting `disclosure`.
  `via` adds one cuttle `Via` entry for loop detection, and `none` sends
  requests that disclose no intermediary ([0003 D1][d3-1]).
- **Disclosure fields.** Header fields that reveal an intermediary or the
  original client address, such as `Via`, `Forwarded`, `X-Forwarded`,
  and `X-Forwarded-*`. [0003 D5][d3-5] gives the full list.
- **Disclosure filter.** The one function that removes every disclosure
  field, the client's own included, on `direct` routes and toward
  `disclosure = "none"` upstreams.
- **Non-disclosure.** The rule that a request on a `direct` route or toward
  a `disclosure = "none"` upstream discloses no intermediary: it carries no
  disclosure field and nothing else that reveals a hop ([0003 D5][d3-5]).
- **Loop detection.** An instance refuses a request whose `Via` already
  names it with `502 proxy_loop_detected` ([0003 D2][d3-2]).
- **Unreachable hold.** After cuttle fails to reach an upstream, it answers
  requests routed there with `503` at once for `unreachable_hold` instead
  of dialing again ([0003 D8][d3-8]).

## Clients and routing

- **Local client.** A client that connects from a loopback address. It has
  the reach it would have without a proxy and faces no port policy.
- **Remote client.** A client that connects from an address in
  `proxy.remote.sources`, such as an edge instance reaching a gateway
  instance. Remote clients have their own default, ports, and limits
  ([0003 D10][d3-10]).
- **Remote private reach.** A remote client's reach to `private`
  addresses through a `direct` rule that sets `allow_remote_private`,
  which also needs `allow_private` and named destinations; `loopback`,
  `self`, `unusable`, and the private addresses of `proxy.remote.sources`
  stay refused ([0010 D7][d10-7]).
- **Original client address.** The address of the client that sent the
  request to the edge instance.
- **Rule.** A `[[rule]]` entry that matches destinations by host name,
  domain, IP prefix, resolved address, and port and names an action. Rules
  are tried in file order, and the first match wins ([0002 D4][d2-4]).
- **Address condition.** A rule's `resolved_cidrs`: it matches a name
  whose looked-up addresses include one inside a prefix, and an IP literal
  inside one. A `direct` route then dials only the addresses that matched
  ([0010 D2][d10-2], [D4][d10-4]).
- **Decision lookup.** The one name resolution a request may make while
  its rules are evaluated, at the first address condition the name
  reaches; its result serves every later rule and the dial, so the
  address that decided the route is the address that is dialed
  ([0010 D3][d10-3]).
- **Action.** What cuttle does with a request: `direct`, `block`, or
  `upstream:<name>`. The action, with its upstream, is the request's route.
- **Direct.** cuttle resolves and connects to the destination itself,
  subject to the destination address policy ([0003 D11][d3-11]).
- **Block.** cuttle answers `403` without a connection, and without any
  lookup unless the name reached an address condition first.
- **Default.** The action for a request that no rule matches:
  `proxy.default` for local clients and `proxy.remote.default` for remote
  clients.
- **Decision log.** One log line per routing decision with the target,
  rule, action, upstream, outcome, and byte counts, and never paths,
  queries, header values, or bodies ([0002 D8][d2-8]).

## Forwards and the RD Gateway

- **Forward.** A `[[forward]]` entry: a listener whose every accepted
  connection becomes one byte stream to a fixed target, decided as a
  `CONNECT` to that target with kind `forward`, without a port policy,
  and relayed with its own outbound connection ([0013 D2][d13-2]).
- **RD Gateway.** The MS-TSGU server role; in cuttle, the
  `[rd_gateway]` endpoint of one instance ([0013 D4][d13-4]).
- **Handoff.** Passing a `CONNECT` tunnel, or a forward's connection,
  to this instance's RD Gateway in process, decided by a rule with the
  action `rd-gateway` ([0013 D3][d13-3]).
- **Gateway session.** What MS-TSGU calls a tunnel: the OUT and IN
  connections of one client, paired by `RDG-Connection-Id`, or its one
  WebSocket connection, with their authentication result and packet
  state. "Tunnel" keeps its cuttle
  meaning, a `CONNECT` relay ([0013 D5][d13-5]).
- **Channel.** The MS-TSGU channel of a gateway session: the byte
  stream to the target PC that a channel create names, decided like a
  `CONNECT` ([0013 D10][d13-10]).
- **Target PC.** The computer that an RDP session is for.

## Interfaces

- **System interface.** A network interface as macOS reports it, with a
  BSD name such as `en0`, an index, and usually a MAC address.
- **Interface.** A named `[[interface]]` definition that matches one
  system interface by MAC address, BSD name, or both, with an optional
  kind guard ([0008 D2][d8-2]). Lists, logs, counters, and statistics use
  its name; the MAC stays in the configuration file.
- **Online.** The state of an interface whose link is active and that has
  a usable address and a default route for at least one address family,
  read from the system without sending traffic ([0008 D4][d8-4]).
- **Interface list.** An ordered list of interface names:
  `proxy.interfaces` for `direct` routes, a rule's own `interfaces`, or an
  upstream's `interfaces`. The list in force is the only set of interfaces
  a request may use, and its order is the priority ([0008 D6][d8-6]).
- **Bound dial.** A TCP connection restricted to one interface with the
  socket option `IP_BOUND_IF` or `IPV6_BOUND_IF`. An unbound dial follows
  system routing ([0008 D7][d8-7]). Public addresses are bound under a
  list in force, and so are the private addresses that only a default
  route covers when the deciding rule or the upstream sets `bind_private`
  ([0010 D6][d10-6]). With `failover_private` as well, a private address
  whose specific route goes through a listed interface is
  **route-bound**: bound to that interface first, then to the rest of
  the list, the **dial order** of the plan ([0012 D3][d12-3]).
- **System routing.** macOS's own choice of interface for an unbound
  dial: the primary interface's default route, or a more specific route
  such as a VPN's.
- **Primary interface.** The interface that holds the unscoped default
  route. It carries name lookups and unbound dials ([0008 D13][d8-13]).
- **Failover.** Moving to the next interface in the list in force after a
  fast connect failure or an attempt timeout ([0008 D8][d8-8]). It keeps
  the route: it is neither a fallback from an upstream to `direct` nor a
  move to another upstream.
- **Demotion.** Placing an interface after the others in every list after
  it failed while a later interface connected ([0008 D9][d8-9]). It
  applies to all destinations at once and never ends by time: only a
  recheck or a connection through the interface that succeeds ends it, or
  turning demotion off with `interface_demotion = "0s"`
  ([0012 D7][d12-7]).
- **Recheck.** One TCP connection that cuttle opens in the background
  through a demoted interface that is **due**, to the address and port
  that a request has just reached through an interface the demoted one
  would have preceded, and closes at once without writing a byte. A
  recheck that connects ends the demotion; one that fails doubles the
  interval until the next, from `interface_demotion` up to
  `interface_recheck_max` ([0012 D8][d12-8], [D9][d12-9]).

## Admin UI

- **Canonical form.** The layout in which the admin forms write
  `config.toml`: a fixed order of tables and keys, fixed formatting, and
  generated comments ([0009 D6][d9-6]).
- **Candidate.** The whole configuration text that a save would write:
  the current file with one form edit applied, the Advanced editor's
  text, or the previous version ([0009 D7][d9-7]).
- **Review.** The step before every write from the admin UI. It shows
  the change summary, notices, and the diff between the current file and
  the candidate ([0009 D3.11][d9-311]).
- **Base.** The SHA-256 of the file content that a page or a review
  started from. A write whose base no longer matches the file is refused
  as a conflict ([0005 D10][d5-10]).
- **Note.** The optional one-line `note` of a rule, upstream, or
  interface, which the canonical form keeps where comments written by
  hand are lost ([0009 D6][d9-6]).

## Windows

- **Private DACL.** The protected DACL that cuttle gives the files and
  directories it creates on Windows, in place of modes 0600 and 0700: full
  access for the user, SYSTEM, and Administrators, and no entry inherited
  from the parent; on directories the entries are inherited by new files
  and subdirectories ([0011 D5][d11-5]).
- **Trusted principals.** The accounts that the Windows file checks
  accept as owner or in a DACL: the user, SYSTEM, Administrators, CREATOR
  OWNER, and OWNER RIGHTS ([0011 D5][d11-5]).
- **Logon task.** The per-user Task Scheduler task named `cuttle` that
  starts `cuttle serve` at each sign-in, which the
  [Windows guide](WINDOWS.md#start-at-logon) registers in place of a
  service ([0011 D11][d11-11]).
- **Release assets.** The files attached to a GitHub release of
  `neutrospec/cuttle`: `cuttle-X.Y.Z-windows-amd64.zip`,
  `cuttle-X.Y.Z-windows-arm64.zip`, and `SHA256SUMS`. Only
  `windows-release.yml` makes them, as a draft, and
  `scripts/release-asset-check` checks them before and after the user
  publishes the draft ([0011 D13][d11-13]).
- **Outside tester.** A person outside the project who runs the
  [Windows checklist](WINDOWS_CHECKLIST.md) on a Windows machine, on a
  published release's own zips, and reports pass, fail, or skip per step
  without private values ([0011 D15][d11-15]).

## Testing

- **Mocks.** Controlled origins and upstream proxies in `internal/testenv`
  that record exactly what they receive ([0007 D2][d7-2]).
- **Recording upstream.** A mock proxy that records every request byte for
  byte and answers with a status the test chooses.
- **Inspecting egress mock.** A mock TLS-inspecting egress proxy that signs
  leaves with a generated inspection root CA.
- **mockenv.** `tools/mockenv`, the development command that runs the mocks
  for client checks. `mockenv check-disclosure` compares the requests a
  mock recorded directly and through the chain ([0007 D8][d7-8]).
- **Gate tiers.** T0 to T3, the evidence levels defined in
  [AGENTS.md](../AGENTS.md#evidence-by-git-tree) with commands in
  [0007 D7][d7-7].

## Mapping from earlier wording

Use this table to read the git history before TASK-0002 and the research
notes, which keep their original wording.

| Earlier wording | Current term |
| --- | --- |
| corporate proxy, `corp` | egress proxy |
| intercepting proxy, re-signs TLS | TLS-inspecting proxy |
| corporate root | inspection root CA |
| home cuttle, `cuttle-home` | edge instance, `cuttle-edge` |
| office cuttle, `cuttle-office` | gateway instance, `cuttle-gateway` |
| home Mac, office Mac | edge machine, gateway machine |
| upstream `office` | upstream `gateway` |
| upstream `corp` | upstream `egress` |
| office-only sites, rule `office-only` | restricted destinations, rule `restricted` |
| `corp.example` in examples | `internal.example` |
| VPN, WireGuard | private link |
| home client address | original client address |
| home → office → corporate | edge → gateway → egress chain |
| `trace` (upstream setting) | `disclosure` |
| trace mode | disclosure mode |
| trace fields | disclosure fields |
| trace filter | disclosure filter |
| no trace of proxying, no-trace rule | non-disclosure; discloses no intermediary |
| `TestNoTraceChain` | `TestNoDisclosureChain` |
| `mockenv check-trace`, `TestCheckTrace` | `mockenv check-disclosure`, `TestCheckDisclosure` |
| intercepting mock, intercepting upstream, corporate mock | inspecting egress mock |
| `TestChainIntercepting` | `TestChainInspecting` |
| `corp-direct.jsonl`, `corp-chain.jsonl` | `egress-direct.jsonl`, `egress-chain.jsonl` |

[d10-2]: design/0010-resolved-address-rules-and-remote-private-reach.md#d2-address-conditions-resolved_cidrs
[d10-3]: design/0010-resolved-address-rules-and-remote-private-reach.md#d3-the-decision-lookup
[d10-4]: design/0010-resolved-address-rules-and-remote-private-reach.md#d4-matching-addresses-and-the-dial-set
[d10-6]: design/0010-resolved-address-rules-and-remote-private-reach.md#d6-private-addresses-under-an-interface-list-bind_private
[d10-7]: design/0010-resolved-address-rules-and-remote-private-reach.md#d7-remote-private-reach-allow_remote_private
[d11-5]: design/0011-windows-platform.md#d5-private-files-and-directories
[d11-8]: design/0011-windows-platform.md#d8-stop-request-signals-and-shutdown
[d11-11]: design/0011-windows-platform.md#d11-running-cuttle-on-windows
[d11-13]: design/0011-windows-platform.md#d13-release-assets
[d11-15]: design/0011-windows-platform.md#d15-outside-tester-and-milestone-close
[d12-3]: design/0012-private-route-failover-and-rechecks.md#d3-placing-private-addresses-by-their-route-failover_private
[d12-7]: design/0012-private-route-failover-and-rechecks.md#d7-demotion-without-expiry-revises-0008-d9
[d12-8]: design/0012-private-route-failover-and-rechecks.md#d8-the-recheck
[d12-9]: design/0012-private-route-failover-and-rechecks.md#d9-the-recheck-interval
[d13-2]: design/0013-rd-gateway-relay.md#d2-the-forward
[d13-3]: design/0013-rd-gateway-relay.md#d3-the-rd-gateway-action
[d13-4]: design/0013-rd-gateway-relay.md#d4-the-rd-gateway-endpoint
[d13-5]: design/0013-rd-gateway-relay.md#d5-transport-the-two-connection-and-websocket-forms
[d13-10]: design/0013-rd-gateway-relay.md#d10-channels-routing-the-target
[d2-4]: design/0002-proxy-core-and-routing.md#d4-rules-and-evaluation-order
[d2-8]: design/0002-proxy-core-and-routing.md#d8-decision-log
[d3-1]: design/0003-upstream-chaining-and-exposure.md#d1-upstreams-and-disclosure-modes
[d3-2]: design/0003-upstream-chaining-and-exposure.md#d2-via-entries-and-loop-detection
[d3-5]: design/0003-upstream-chaining-and-exposure.md#d5-non-disclosure-toward-an-egress-proxy
[d3-6]: design/0003-upstream-chaining-and-exposure.md#d6-upstream-failures-and-proxy-status
[d3-8]: design/0003-upstream-chaining-and-exposure.md#d8-unreachable-upstream-hold
[d3-10]: design/0003-upstream-chaining-and-exposure.md#d10-source-classes-and-remote-policy
[d3-11]: design/0003-upstream-chaining-and-exposure.md#d11-destination-address-policy-for-direct-routes
[d3-13]: design/0003-upstream-chaining-and-exposure.md#d13-edge-gateway-and-egress-deployment
[d5-10]: design/0005-statistics-and-admin.md#d10-settings
[d6-6]: design/0006-packaging-paths-and-lifecycle.md#d6-signals-and-shutdown
[d7-2]: design/0007-test-environment-and-gates.md#d2-mocks
[d7-7]: design/0007-test-environment-and-gates.md#d7-gates
[d7-8]: design/0007-test-environment-and-gates.md#d8-client-checks
[d8-2]: design/0008-interface-selection.md#d2-interface-definitions
[d8-4]: design/0008-interface-selection.md#d4-online-state
[d8-6]: design/0008-interface-selection.md#d6-interface-lists
[d8-7]: design/0008-interface-selection.md#d7-dial-plan
[d8-8]: design/0008-interface-selection.md#d8-failover
[d8-9]: design/0008-interface-selection.md#d9-demotion
[d8-13]: design/0008-interface-selection.md#d13-name-resolution
[d9-6]: design/0009-web-configuration.md#d6-configuration-model-and-canonical-writer
[d9-7]: design/0009-web-configuration.md#d7-edit-and-save-pipeline
[d9-311]: design/0009-web-configuration.md#d311-review
