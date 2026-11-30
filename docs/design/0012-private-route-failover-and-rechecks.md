# 0012 — Private-route failover and demotion rechecks

**Status** — Accepted (TASK-0044, 2026-12-01, after two review
iterations and the user's decisions below); stages A (TASK-0045) and B
(TASK-0046) landed, and the device check X1 has not run.

**Windows** — interface selection stays macOS-only
([0011 D9](0011-windows-platform.md#d9-interface-selection-unavailable-and-platform-wording)).
The new keys `bind_private` on upstreams and `failover_private` are
refused there, and the new timing key is valid and has no effect (D14).

## Context

Terms are defined in the [glossary](../GLOSSARY.md). The deployment is
the edge → gateway → egress chain of [0003 D13][d3-13] with a gateway
configured as in [0010 D13][d10-13]:

- The gateway machine has an office Ethernet and an office Wi-Fi on the
  same network, a phone tether that is the primary interface and the
  only entry of `proxy.interfaces` for `proxy.default = "direct"`, and
  one more interface with a public uplink. An edge instance uses the
  gateway as its only upstream, with `disclosure = "via"`.
- The gateway has two upstreams with `disclosure = "none"`: the
  network's egress proxy on a private literal, and a second egress proxy
  on a public literal with `interfaces = ["office-eth", "office-wifi"]`.
- A PAC-direct rule has `interfaces = ["office-eth", "office-wifi"]`,
  `allow_private`, `allow_remote_private`, and `bind_private`; upstream
  rules send many names to the egress proxy.
- The network's prefixes, the egress proxy's among them, have unscoped
  gateway routes through the Ethernet's router, because the Ethernet's
  network service ranks above the Wi-Fi's. The Wi-Fi holds only
  `RTF_IFSCOPE` copies of the same routes through its own router. Each
  interface has its own scoped default route.

**The failure.** The Ethernet kept its link while its router stopped
answering ARP, for hours. Direct dials to public addresses, and the
default-routed private addresses of the `bind_private` rule, failed over
to the Wi-Fi as designed, with `skipped=office-eth:timeout` and then
`skipped=office-eth:demoted`. The egress-proxy upstream could not:
[0008 D11][d8-11] dials every non-public upstream address unbound, and
`cuttle check` warns that a list on it has no effect. Its unbound dial
followed the Ethernet's unscoped route, ended with `connection_timeout`
and later "host unreachable", and started the upstream hold, so every
route through that upstream answered `503 destination_unavailable` at
once, which the edge turned into `502` for the user's browser. A TCP
probe bound with `IP_BOUND_IF` to the Wi-Fi reached the proxy's port at
once; the same probe bound to the Ethernet timed out. Under
[0010 D6][d10-6], the `bind_private` rule's private destinations with
specific routes on the Ethernet stay unbound as well and fail the same
way.

**The demotion cycle.** While the path stayed dead, each demotion of
the Ethernet expired after `proxy.interface_demotion`, the next plan put
the Ethernet first again, and the requests that arrived then waited
`proxy.interface_attempt_timeout` before failing over and demoting it
again. The log alternated `interface restored cause=expired` and
`interface demoted reason=timeout` for as long as the outage lasted.

This record designs the two Follow-ups of [0010][d10-fu], "interface
binding for upstreams on private literals" and "binding the interface of
a listed specific route first, with failover to the rest of the list",
and the user's decision of 2026-12-01 that a demotion ends only when a
recheck confirms recovery, with a growing interval between rechecks.

The goal: with the new keys set, cuttle reaches the egress proxy, and
the PAC-direct rule's specific-route private destinations, through the
next listed interface by itself, with the failover, deadlines, demotion,
and logging that public addresses already get. It keeps what
[0008 D11][d8-11] and [0010 D6][d10-6] protect: a private link that ends
on this Mac, VPN `utun` routes, on-link destinations of unlisted
interfaces, and loopback and own addresses. Every configuration that
sets neither new key keeps its placement of private addresses, existing
`bind_private` rules included.

**Iteration 2** applied the user's answers of 2026-12-01 (route-first
binding behind its own key, `failover_private`; the recheck cap; the
device check's optional steps; partial path failures documented, not
damped; a state change makes a recheck due without ending the demotion)
and the first review's findings: demotion disabled on reload (D7),
recheck targets (D8), stale recheck results (D8), the 0003 probe
statements (Changes to other records), the device check's safety
(X1), the hold after a refusal (D5), the network a failover reaches
(D3), and smaller points in D4, D9, D10, and the Interfaces.

## Binding semantics this record relies on

[Research 0003 §1][r3-bind] established that a bound socket uses only
routes "using the same interface". The decisions below need two finer
points: which route a socket bound to R takes when R holds an unscoped
specific route, and which route a socket bound to another interface Y
takes when Y holds a scoped copy of it or only its scoped default. Both
come from XNU's `rt_lookup_common` at the tag research 0003 read
([route.c l.3159–3454][xnu-lookup]).

| ID | Behavior | Source | Status |
| --- | --- | --- | --- |
| B1 | A socket bound to R whose destination has an unscoped specific route through R takes that route. The lookup keeps the unscoped result when its interface is R ("Right interface, except that this route isn't marked with RTF_IFSCOPE … Keep the original result"), searches R's scoped routes, and returns the unscoped result when that search finds only R's scoped default ("the result from the scoped search is a scoped default route, and the original (non-scoped) result is not a default route") | [route.c l.3336–3346, l.3372–3386][xnu-lookup] | Source, and observed read-only on the operator's gateway for the egress proxy (device check step 1): the lookup scoped to the Ethernet returned the same route as the unbound lookup, with the same gateway and interface. The incident's probe bound to the Ethernet timed out as the unbound dial did |
| B2 | A socket bound to Y ignores an unscoped route through another interface (`rn0 = NULL` for a scope that the caller gave, other than loopback) and takes the longest route scoped to Y: Y's `RTF_IFSCOPE` copy of the specific route when Y holds one, else Y's scoped default; with no route scoped to Y, only the unscoped default, and only when Y is primary | [route.c l.3318–3334, l.3350–3370, l.3389–3396][xnu-lookup]; `rn_match_ifscope` matches only `RTF_IFSCOPE` entries of that scope ([route.c l.894–908][xnu-matchscope]) | Source, and observed read-only twice. On the operator's gateway, the lookup for the egress proxy scoped to the Wi-Fi returned the Wi-Fi's scoped copy of the proxy's prefix route through the Wi-Fi's router. On the designer's Mac, a LAN address that the wired primary holds unscoped resolved, with the Wi-Fi's scope, to the Wi-Fi's own scoped on-link route; an address that only defaults cover resolved to the Wi-Fi's scoped default; the primary's scope gave the unscoped default. The incident's probe bound to the Wi-Fi reached the egress proxy |
| B3 | A TCP connect on a bound socket makes that lookup: `in_pcbladdr` takes the bound interface as the scope and calls `rtalloc_scoped`; with no route it fails with `ENETUNREACH` | [in_pcb.c l.1600–1602, l.1632, l.1655][xnu-pcbladdr] | Source; [research 0003 §1][r3-bind] observed the no-route errors |
| B4 | An unbound lookup uses the primary interface as its scope and, when the unscoped result goes through another interface, searches that interface's scoped routes. The route query of [0010 OS-9][d10-os], an `RTM_GET` without `RTF_IFSCOPE`, makes the same lookup, so its reply's `rtm_index` names the interface an unbound connect would use | [route.c l.3285–3290, l.3329–3331][xnu-lookup]; [rtsock.c l.497–502, l.642–655][xnu-rtsock] | Source, and observed on the operator's gateway: the unbound lookup for the egress proxy returned a host route cloned (`WASCLONED`, carrying `IFSCOPE`) through the Ethernet's router from the unscoped static gateway route for the proxy's prefix (`STATIC`, `PRCLONING`). The unscoped default route is the phone tether's, so OS-9 classifies the proxy's address as specific through the Ethernet |

So a dial bound to the interface that an address's route goes through
takes the same route as today's unbound dial (B1, B4), and a dial bound
to another listed interface takes that interface's own scoped routes
(B2), as the probe through the Wi-Fi did.

## Decisions

### D1. Scope

- Two changes. **Private-route failover** (D2–D6): an upstream may set
  `bind_private`, and a new key, `failover_private`, on rules and
  upstreams that set `bind_private`, binds a private address whose route
  goes through a listed interface to that interface first, with failover
  to the rest of the list. **Demotion rechecks** (D7–D9): a demotion no
  longer expires; it ends only when a connection through the interface
  succeeds, in a plan or in a recheck that a request's dial starts in
  the background, and a change of the interface's state makes that
  recheck due at once.
- Placement changes only where a new key is set: `bind_private` on an
  upstream (D2) and `failover_private` on a rule or an upstream (D3).
  Existing `bind_private` rules keep [0010 D6][d10-6] exactly, and every
  upstream without the keys keeps [0008 D11][d8-11]. Demotion rechecks
  apply to every configuration with an interface list, as the user
  decided; a configuration without lists sees no change.
- Nothing here widens what a request may reach. The rules and the
  destination address policy run first; placement only chooses
  interfaces, and a recheck dials only the address that the request has
  just connected to (D8).
- No new module and no cgo. The route query, binding, and monitor are
  those of [0008 D16][d8-16] and [0010 OS-9][d10-os].
- Out of scope, as Follow-ups: per-interface name resolution, moving
  long-lived tunnels back to a preferred interface, failover between
  different upstream proxies, and interface selection on Windows.

### D2. `bind_private` on upstreams

- A new boolean key in `[[upstream]]`, default `false`, valid only with
  the upstream's own `interfaces` (D11). With it, the `private`
  addresses of every dial to the upstream's own address are placed by
  D3, as a `bind_private` rule's private addresses are. `loopback`,
  `self`, and `unusable` addresses stay unbound in group 0, as
  [0008 D11][d8-11] places them.
- Without the key nothing changes: every non-public upstream address is
  dialed unbound, with or without a list ([0008 D11][d8-11]).
- The key has one meaning on both tables: "bind this list's private
  addresses that only a default route covers, or no route does", so the
  admin UI, `cuttle explain`, and the operator learn one concept.
- Why a key and not a new meaning of `interfaces` on an upstream: an
  existing upstream with a list and a private address would change
  without an edit. An edge whose `gateway` upstream is reached through a
  LAN router by its default route would move from system routing to
  the list, and a full-tunnel VPN that replaces the default route would
  be bypassed for it (D3). [0010 D6][d10-6] made the same choice for
  rules.

### D3. Placing private addresses by their route: `failover_private`

- **`failover_private`**, a new boolean key on `direct` rules and on
  upstreams, default `false`. It needs `bind_private = true` in the
  same table (D11), and so the table's own `interfaces`.
- **Name.** It pairs with `allow_private` and `bind_private` and says
  what it adds: private addresses fail over. It avoids "route
  failover", which the [glossary](../GLOSSARY.md#interfaces) and
  [0008 D1][d8-1] use for moving between actions.
- **Requires, does not imply, `bind_private`.** Each key keeps one
  meaning, and the file shows both. Without `bind_private`, an address
  whose specific route leaves the table, as when the Ethernet's link
  goes down, would fall back to the primary interface's default route
  unbound, outside the network; with it, the address is then
  default-routed and bound to the list, the benefit of
  [0010 D6][d10-6]. A key that implied `bind_private` would switch two
  behaviors at once, and clearing it would drop both.

With `bind_private`, cuttle queries the route of each `private` address
as [0010 D6][d10-6] does (OS-9) and places it by the answer:

| Route an unbound dial would follow | `bind_private` | `bind_private` and `failover_private` |
| --- | --- | --- |
| Default-routed: the unscoped default route, a gateway route with its next hop, or no route (`RouteDefault`, `RouteNone`) | The bound groups, in the dial order, like a `public` address ([0010 D6][d10-6]) | The same |
| A specific route through a **listed** interface R that is online for the address's family | Group 0, unbound, through system routing ([0010 D6][d10-6], unchanged) | **Route-bound:** R first, then the rest of the list (D4) |
| A specific route through any other interface: one that no listed definition matches, such as a `utun`, a LAN-only interface, or `lo0`, or a listed one that is offline or not online for the family | Group 0, unbound | Group 0, unbound |
| The query failed | Group 0, unbound | Group 0, unbound |
| `ErrRoutesUnsupported` | The bound groups (unreachable on Windows, which refuses the keys) | The same |

Without `bind_private` no route is queried and every private address is
dialed unbound, as before.

- R is found by comparing the reply's `rtm_index` (`RouteInfo.Index`)
  with the indexes of the listed interfaces in the current table. An
  index that no listed, online row has, as after a re-read that has not
  happened yet, leaves the address in group 0.
- **Why this is safe.** The first attempt bound to R takes the route
  that the unbound dial takes (B1). While R's path works, nothing
  changes but the binding. When it fails, the attempt timeout ends the
  attempt and the next listed interface carries the dial through its own
  scoped routes (B2), with the failover, deadlines, demotion, `skipped`,
  and no-usable-interface answer of [0008 D8][d8-8]–[D10][d8-10].
- **Which network a failover reaches.** A route-bound address that fails
  over is dialed through the next listed interface's own scoped routes,
  usually its scoped default route (B2), which leads into that
  interface's network. The same private address can be a different host
  there. List only interfaces of the network that holds these
  addresses, as the deployment of Context does with an Ethernet and a
  Wi-Fi of one network. With a list that mixes networks, a request
  through an upstream on a private literal, with its header fields and,
  for plain HTTP, its whole content, would go to whatever host holds
  that address on the other network. `bind_private`'s default-routed
  addresses have the same property ([0010 D6][d10-6]).
- **Kept on system routing.** A private link that ends on this Mac, a
  split-tunnel VPN's routes, and VPN routes installed as two half
  defaults (`0.0.0.0/1` and `128.0.0.0/1`) all go through a `utun`,
  which no list names (its name is assigned at run time and it has no
  MAC, [0008 D11][d8-11]), so those addresses stay in group 0. So do
  on-link destinations of unlisted interfaces, and `loopback` and
  `self` addresses, which are never queried.
- **On-link routes through a listed interface** are route-bound like
  gateway routes: a destination on the Wi-Fi's own subnet is dialed
  through the Wi-Fi first and never starts with a bound Ethernet attempt,
  so it never demotes the Ethernet while the Wi-Fi works, as
  [0010 D6][d10-6] intended. Only when the Wi-Fi fails does the
  Ethernet get the address, through its own scoped routes (B2), which
  reach that subnet only if the network routes to it.
- **Full-tunnel VPN.** A VPN that replaces the unscoped default route
  makes a private address default-routed, so `bind_private` binds it to
  the list and bypasses the VPN, as [0010 D6][d10-6] already does for
  rules and [0008 D7][d8-7] for public addresses. This is a documented
  consequence of the opt-in.
- **Demotion is global.** A route-bound attempt on R that fails over
  while a later interface connects demotes R for every destination, as
  [0008 D9][d8-9] does for public addresses. A dead next hop on R, the
  case of the incident, fails all of R's traffic, so global demotion is
  right there. When only some of R's routes fail, such as one dead
  specific route while R's default route works, R cycles between
  demoted and restored, and a dial through the dead route waits once per
  cycle (D7, partial failures).

### D4. The dial order

The plan keeps one interface order for all of a dial's bound addresses,
as [0008 D7][d8-7] does, and orders the groups by it:

1. The **dial order** is the list in force, unless the dial set holds a
   route-bound address (only under `failover_private`): then it is that
   address's route interface R, taken from the first route-bound address
   in the resolver's order, followed by the rest of the list in its
   order. When R is already first, the two are equal.
2. Demotion then places demoted interfaces after the others, keeping
   their relative order ([0008 D9][d8-9]). The order before this step is
   the **order before demotion**, which decides rechecks (D8).
3. Group 0 holds the unbound addresses and runs first. Then each
   interface of the dial order gets one group with the bound addresses
   (public, default-routed, and route-bound) of the families it is
   online for. Offline interfaces are passed over with their reason and
   `no_family` as before, and a plan without a group answers D10.

Group deadlines, the failover and refusal rules, the stagger within a
group, the budget, and the demotion trigger are those of
[0008 D8][d8-8] and [D9][d8-9], unchanged.

Why one order and not one per address: [0010 D6][d10-6] rejected
route-first binding because the plan orders groups by interface for all
addresses at once. Rotating the whole dial to R keeps that shape, so the
planner, `skipped`, demotion, and their tests change in one place. The
cases that need per-address orders are rare: an upstream usually has one
address, and a name of the network resolves into the network's prefixes,
whose routes share one interface. In the rare cases:

- A dial set with route-bound and public or default-routed addresses
  tries all of them on R first, even when R is later in the list.
- A second route-bound address whose route goes through another listed
  interface R2 is tried on R first, where R's scoped routes carry it
  (B2), and on R2 in its turn. Its first attempt is then not the one
  system routing would make. If the first address's host is silent and
  R's scoped routes do not reach the second address, R's group fails
  and R2's group connects, which demotes R although R's path works; a
  recheck of R to that second address then fails too (D8), so R stays
  demoted while such dials continue.

Plans in the deployment of Context, with `["office-eth",
"office-wifi"]`, `bind_private`, and `failover_private`:

| Address and its route | Dial order | Groups |
| --- | --- | --- |
| Egress proxy `10.30.0.10`, unscoped route through the Ethernet | office-eth, office-wifi | office-eth, office-wifi |
| A PAC-direct address on the Wi-Fi's own subnet | office-wifi, office-eth | office-wifi, office-eth |
| A PAC-direct address with no specific route | office-eth, office-wifi | office-eth, office-wifi (default-routed, [0010 D6][d10-6]) |
| An address behind a split-tunnel VPN | — | group 0 only |
| The egress proxy while office-eth is demoted | office-eth, office-wifi (order before demotion) | office-wifi, office-eth |

Without `failover_private`, the first two rows are group 0 only, as
today.

When office-eth's path dies, the first dial to the egress proxy waits at
most `interface_attempt_timeout` on office-eth, or fails over at once on
`EHOSTUNREACH` once ARP has given up, and connects through office-wifi;
office-eth is demoted, and later dials start on office-wifi without
waiting (D7).

### D5. Upstream hold, pools, and reload

- **Hold.** [0003 D8][d3-8] makes the failure of an upstream with a list
  that of the whole plan, and D2 extends that to the upstream's private
  addresses. The plan fails, and the hold starts, as for public
  addresses: when every group has failed with failover errors or
  deadlines, or when a refusal or another error on a bound group ends
  the dial after that group ([0008 D8][d8-8]); a refused connect is a
  failure to reach the upstream ([0003 D8][d3-8]). A failover error or a
  deadline on one interface never starts the hold while a later group
  remains. A plan without a usable interface answers `503 no_interface`
  and leaves the hold unchanged ([0008 D10][d8-10]). The hold is checked
  first, as before.
- **Pools.** An upstream's transport may pool connections on any
  interface of its list ([0008 D12][d8-12]). cuttle closes the idle
  connections of every transport whose list holds interface X when X
  becomes `online` while it is not demoted, and when X's demotion ends
  (D7), with any cause. An interface that comes back online while
  demoted closes nothing, since new plans still place it last until its
  recheck. New dials after an end plan with X in its place. Established
  tunnels keep their interface until they close.
- **Reload.** An upstream whose `bind_private` or `failover_private`
  changed counts as changed and gets a new transport, pool, and hold
  state, as a changed `interfaces` does ([0003 D8][d3-8],
  [0008 D14][d8-14]).
- `proxy.New` fails, and a reload is refused with the cause in
  `last_reload_error`, when an upstream sets `bind_private` and
  `Deps.Routes` is nil, as for a rule ([0010 Interfaces][d10-if]).

### D6. Cost

- One route query per `private` address of each dial under
  `bind_private`, and a second one when the reply is a gateway route
  ([0010 OS-9][d10-os]): a local round trip on a routing socket, with
  no network traffic. `failover_private` adds no query; it reads the
  interface index of the reply that `bind_private` already gets. For an
  upstream that is one or two queries per upstream dial: per `CONNECT`
  tunnel and per new pooled plain-HTTP connection. A request served on
  a pooled connection makes no dial and no query.
- Answers are not cached, as in [0010 D6][d10-6]: routes change with
  the interfaces, and the query is what makes D3 follow them.
- Matching R against the listed indexes reads the monitor's table, which
  every plan already reads.
- Rechecks add at most one TCP connection per demoted interface per
  interval (D8, D9).

### D7. Demotion without expiry (revises 0008 D9)

- **Trigger** (unchanged). In one dial, the group of interface X failed
  over, and a later group through another interface connected. Dials for
  remote clients count.
- **Effect.** While X is demoted, it comes after the non-demoted
  interfaces in every list that holds it, keeping its place among
  demoted ones, as before. X stays usable: a list with X alone, or whose
  other interfaces fail, still dials X. What changes is the end: the
  demotion period no longer expires. After the recheck interval (D9) X
  becomes **due**, which only allows a recheck (D8); X stays last, so no
  request waits on it.
- **End.** A demotion ends only on evidence that X carries traffic, or
  when demotion is turned off:
  - a recheck through X connects (`cause=rechecked`, D8);
  - a connection through X succeeds in a plan, for example after the
    interfaces before it failed or in a list with X alone
    (`cause=connected`);
  - a start or a reload with `proxy.interface_demotion = "0s"` ends
    every demotion (`cause=disabled`). Without this end, a demotion that
    a reload left in place could never become due, since rechecks are
    off, and would last until a plan happened to reach X.

  Every end resets X's recheck interval to the base (D9), closes idle
  pooled connections (D5), and makes the result of a recheck still in
  flight stale (D8). `cause=expired` and `cause=state_changed` no longer
  occur.
- **State change.** A re-read that changes X's row, its index, device,
  online state, reason, families, or usable addresses, does not end the
  demotion ([0008 D9][d8-9] ended it with `state_changed`). It makes X
  due at once and resets its interval to the base, so the next dial
  that qualifies rechecks X in the background and no request waits on
  X. A replugged cable, a new lease, or a reattached adapter that fixed
  the path is therefore found by the next such dial. The usable
  addresses join the row comparison so that a new lease counts; an IPv6
  temporary address rotation then costs one recheck. While X is offline
  it is skipped with its reason as before, it is never due, and its
  demotion waits until it is online again.
- A trigger on an interface that is already demoted changes nothing; its
  schedule stays.
- With `proxy.interface_demotion = "0s"` nothing is demoted or
  rechecked.
- **Partial failures.** When X fails only for some destinations, such
  as one dead specific route on X while X's default route works, or a
  server that drops traffic from X's provider, a recheck of another
  destination connects and restores X, and the next dial to a failing
  destination tries X first, waits up to `interface_attempt_timeout`,
  and demotes X again. While traffic to both kinds of destination
  continues, a dial to a failing destination waits about once per base
  interval, as with the timed demotion of [0008 D9][d8-9]. The user
  chose to document this, not to damp it; demotion per route or prefix
  is a Follow-up. A dead path that fails every destination through X,
  the incident's case, does not cycle: its rechecks fail, and no
  request waits after the first.
- **Revision of a past decision.** [0008][d8] recorded that cuttle
  sends no probe traffic (Context, [D4][d8-4], Alternatives "Probing
  reachability"), and [0003 D5][d3-5] and [D8][d3-8] that it sends no
  health checks or background probes. On 2026-12-01 the user chose
  rechecks instead: one TCP connection opened and closed, through a
  demoted interface, to the address and port that a request has just
  connected to through an interface that X would have preceded, at most
  once per interval per interface. cuttle still never invents a target,
  sends no data on a recheck, and sends nothing while no interface is
  demoted; the online state of [0008 D4][d8-4] is still read without
  traffic, and the upstream hold still learns only from client requests.

### D8. The recheck

- **When.** A dial that connected through the bound group of interface C
  starts a recheck of interface X when all of these hold:
  1. X is demoted, online, and due, and no recheck of X is running;
  2. X comes before C in the dial's order before demotion (D4), so the
     dial would have tried X before C had X not been demoted;
  3. X's group in the plan holds the address that connected, so X is
     online for its family and the plan would have bound it to X.

  A dial that group 0 carried, a dial that failed, and a dial whose group
  for X ran start none: a group for X that ran made a real attempt,
  which ends the demotion when it connects and changes nothing when it
  fails. Direct and upstream dials count, for local and remote clients
  alike.
- **Why these conditions.** Each one makes a failed recheck blame X's
  path and nothing else. The destination is known to be reachable, on
  that address and port, through an interface that X would have
  preceded; a recheck to an address that no interface reached, or
  through an X that a carrier ahead of it would have beaten anyway, says
  nothing about X. With `failover_private` the order before demotion is
  the rotated one, so a dial to a Wi-Fi subnet address that the Wi-Fi
  carries never rechecks a demoted Ethernet.
- **Target.** The address that connected, at the dial's port, bound to
  X. When conditions 1 and 2 hold and 3 does not, as for an IPv6 address
  while X is online for IPv4 only, no recheck starts and X stays due for
  the next dial that meets all three. No result is recorded: an
  inconclusive one would push the next recheck a full interval away on
  evidence that says nothing about X.
- **Limit: a family mismatch** (OI-0006 AV-R1). When X is online for one
  family only and every dial that connects through a later interface
  connects with the other family, as with an IPv4-only X ahead of a
  dual-stack carrier whose dials all connect over IPv6, no dial meets
  condition 3. X then stays demoted and "recheck due" for as long as that
  traffic lasts, and the cap of D9 does not bound it. There is no
  fallback: a real attempt through X, or a recheck to an address that no
  interface reached, would end or extend a demotion on evidence that the
  user ruled out (Decisions of the user). A change of X's row, or a dial
  with X's family, rechecks it as usual.
- **Order.** The recheck starts after the request's own dial has
  connected, never alongside it, so it never competes with the request's
  own connection attempt.
- **Concurrency and stale results.** At most one recheck per interface
  is in flight, in the whole process; the first qualifying dial starts
  it, and concurrent dials start none. The reservation belongs to the
  interface's name, not to its definition entry, so a recheck that was
  running when a reload replaced the entry holds it until it ends, and
  the new entry's first recheck waits for that. Each recheck carries a
  token of X's definition entry, its demotion, and its row at the start.
  A result whose token no longer matches is dropped and counts nothing:
  the definition changed on reload (any of `mac`, `device`, or `kind`),
  the demotion ended or another one began, or the row changed. A row change
  has already made X due at once with the base interval (D7), so a
  stale `ENXIO` from a reattached adapter neither doubles the interval
  nor counts as a failure, and the next qualifying dial rechecks X once
  the stale recheck has ended.
- **Deadline.** `proxy.interface_attempt_timeout`, the time X would get
  as a group of a plan, independent of the request's budget. The recheck
  runs detached from the request, so the request's end, success, or
  cancellation never cuts it short; shutdown and the end of the
  monitor's run, when a reload removes the last definition, cancel it,
  and a canceled recheck only releases its reservation: it records
  nothing, never counts as inconclusive, and leaves X due (OI-0006
  AV-R2).
- **The close.** A recheck that connects is closed at once with a normal
  close; it writes no byte, so no TLS handshake, no `CONNECT`, and no
  request reaches the destination or an upstream. It is never handed to
  the request: the request already has its own connection when the
  recheck starts, so handing over would give one request two
  connections, the interface race that [0008][d8-alt] rejected, and
  would make the request's interface depend on timing. Closing makes the
  recheck a pure observation; the request's route, interface, bytes, and
  decision line never depend on it.
- **Results.**

  | Recheck result | Effect |
  | --- | --- |
  | Connected | Closed at once; X's demotion ends with `cause=rechecked`; its interval returns to the base |
  | A failover error of [0008 D8][d8-8] or the deadline | **Failed:** X stays demoted; the interval doubles up to the cap (D9) |
  | Any other error: refused, reset, local policy (`EACCES`, `EPERM`), unknown | **Inconclusive:** X stays demoted; the interval stays; X is due again one interval later |

  A refusal is not success: the same address answered through another
  interface, so a refusal through X means that X's path reaches a
  different answer, and restoring X would make the next requests end in
  `502`, because a refusal ends a dial ([0008 D8][d8-8]). It is not a
  failure either, because it says nothing certain about X's path, so it
  does not lengthen the interval.
- A recheck error that shows a stale table (`ENXIO`, `EADDRNOTAVAIL`,
  `ENETDOWN`) causes a re-read like any bound dial ([0008 D5][d8-5]).
- Rechecks never trigger a demotion and never appear in `skipped` or in
  any decision line (D10).

### D9. The recheck interval

- **Base.** `proxy.interface_demotion`, default `30s` (its range and
  `"0s"` are unchanged). X becomes due one base interval after its
  demotion.
- **Growth.** Each failed recheck doubles the interval, up to the cap. X
  is due again one interval after the recheck ended. With the defaults:
  30 s, 1 min, 2 min, 4 min, then every 5 min.
- **Cap.** A new key, `proxy.interface_recheck_max`, default `"5m"`,
  range 1 s–1 h, applied on reload; the user accepted these values on
  2026-12-01. The effective cap is the larger of the key and
  `proxy.interface_demotion`, so a configuration that sets a long
  demotion stays valid; a cap below the base is a warning (D11). 5 min
  bounds how long traffic stays on the next interface after the path
  returns without any state change, as long as qualifying dials come
  (D8; a family mismatch can keep X due longer, D8 Limit), while a dead
  path costs a handful of connections per hour. A deployment whose next
  interface is costly, such as a phone, may lower it.
- **Reset.** Every end of a demotion (D7) returns the interval to the
  base for X's next demotion, and a change of X's row returns it to the
  base and makes X due at once. An inconclusive recheck keeps it.
- **Reload.** A definition whose `mac`, `device`, and `kind` are
  unchanged keeps its demotion, interval, due time, and failed count
  ([0008 D14][d8-14]); a changed one starts fresh, and the result of a
  recheck that was running for it is dropped (D8). A reload clamps each
  demotion's interval to the new effective cap, and its due time to no
  later than the reload plus that interval, so a lowered cap takes
  effect at once. A changed `interface_demotion` applies from the next
  reset; `"0s"` ends every demotion (D7).
- **Clock.** The proxy's injected clock times demotion, due times, and
  intervals, as it times the upstream hold; tests advance it. The
  recheck's own deadline is a context deadline, as group deadlines are,
  which tests shorten with `interface_attempt_timeout`.

Timeline of the incident with the defaults and both keys on the
egress upstream:

| Time | What happens |
| --- | --- |
| 0 | office-eth's path dies. The first dial to the egress proxy waits on office-eth until the attempt timeout, or less once ARP fails with `EHOSTUNREACH`, and connects through office-wifi: `interface=office-wifi skipped=office-eth:timeout`, `interface demoted`, recheck in 30 s |
| 0–30 s | Every dial starts on office-wifi: `skipped=office-eth:demoted`, no wait |
| 30 s | The first dial that connects through office-wifi with office-eth ahead in its order before demotion starts a recheck on office-eth, to the address it connected to; it fails after the attempt timeout: `interface recheck result=failed`, next in 1 min |
| later | Rechecks after 1, 2, and 4 min, then every 5 min, each in the background of one connecting dial |
| path returns | The next recheck connects: `interface restored cause=rechecked`; idle connections pooled on office-wifi close; new dials start on office-eth |

### D10. Observability

**Decision log** ([0008 D15][d8-15]):

- For a dial to a route-bound or default-routed private address,
  `interface` names the bound interface that carried it, as for public
  addresses, instead of the attribution by local address of an unbound
  dial.
- `skipped` follows the **dial order** (D4) where [0008 D15][d8-15] says
  list order. The two are equal unless `failover_private` put a route
  interface first; then an interface after R that was never tried is not
  listed. Its reasons are unchanged.
- Neither key adds a field; the interface that carried the dial and
  `skipped` show the order. Rechecks are not decisions and add no field
  to any decision line.

```text
time=2026-12-01T01:02:03.456Z level=INFO msg=decision id=7c02
client=10.8.0.2:50512 source=remote kind=connect
target=partner.example:443 rule=pac-proxy-a action=upstream
upstream=egress interface=office-wifi skipped=office-eth:timeout
outcome=ok status=200 up=5321 down=88410 dur=3.402s
```

The line is wrapped here for width.

**State lines** ([0008 D9][d8-9], [D15][d8-15]):

- `warn` on demotion: `msg="interface demoted" interface=office-eth
  device=en7 reason=timeout recheck_in=30s`; `recheck_in` replaces
  `for`.
- `info` per recheck that does not connect: `msg="interface recheck"
  interface=office-eth device=en7 result=failed reason=timeout
  next_in=1m0s id=7c02`, where `result` is `failed` (with `reason`
  `timeout` or `unreachable`) or `inconclusive` (with `reason`
  `refused` or `error`), `next_in` is the time until X is due again,
  and `id` is the decision id of the request whose dial started the
  recheck. The line names no address or target; the decision line with
  that `id` has the target. A stale result writes no line.
- `info` when a demotion ends: `msg="interface restored"
  interface=office-eth cause=rechecked demoted_for=2h41m3s id=7c02`,
  with `cause` `rechecked` or `connected`, which carry the `id` of the
  dial, or `disabled`, which carries none.

**Counters** ([0002 D7][d2-7]): `interface_rechecks_total` with labels
`interface` and `result` = `connected`, `failed`, `inconclusive`. The
labels stay bounded, and stale results are not counted.
`interface_state` keeps `demoted` at 1 from the demotion to its end,
through every recheck, while the interface is online; while it is
offline the gauge shows `offline`, as before.

**`cuttle status`** ([0006 D4][d6-4]): each `interfaces` entry gains
three fields, empty or zero unless the interface is demoted:

```json
{"name": "office-eth", "device": "en7", "state": "demoted", "reason": "",
 "families": ["ipv4"], "primary": [], "since": "2026-12-01T00:58:00Z",
 "recheck_at": "2026-12-01T01:06:30Z", "recheck_interval": "4m0s",
 "rechecks_failed": 3}
```

`since` is the start of the demotion; `recheck_at` is when the interface
is or was due, which lies in the past while it waits for a qualifying
dial; and `rechecks_failed` counts the failed rechecks of this demotion.
The text form shows `demoted, recheck in 3m12s (every 4m0s, 3 failed)`,
or `recheck due` once `recheck_at` has passed. While a demoted interface
is offline, `state` is `offline` with its reason and `recheck_at` is
empty, since it cannot be due (D7).

`demoted_until` is removed rather than kept empty. A demotion has no end
time any more, and a field that is always empty would tell a script that
tests it that no interface is demoted. cuttle's own CLI and admin views
change in the same stage, and the release notes name the removed field.

**`cuttle explain` and Test a URL** ([0008 D15][d8-15],
[0010 D9][d10-9]) never query routes. The interfaces line says how the
keys in force place private addresses:

```text
interfaces  office-eth, office-wifi (upstream egress); public addresses, and private ones that only a default route or no route covers
interfaces  office-eth, office-wifi (upstream egress); public addresses, and private ones that only a default route or no route covers or whose route goes through a listed interface, that interface first
```

The first line is [0010 D9][d10-9]'s rule text, now also for upstreams.
Neither line names a key, so `cuttle explain` prints the same line as
before for an existing `bind_private` rule; the action line lists
`failover_private` after `bind_private` among a rule's direct flags
(OI-0006 AV-R3).
The Test a URL hint for the line says, in one sentence each: a private
address that only a default route covers, or no route does, uses this
list; with `failover_private`, one whose route goes through a listed
interface uses that interface first and the rest after it; any other
uses system routing.

### D11. Validation

Added to [0004 D4][d4-4].

Errors:

- `bind_private = true` on an upstream without its own `interfaces`:
  `upstream[2].bind_private (line 31): needs this upstream's own
  interfaces`.
- `failover_private = true` on a rule or an upstream without a valid
  `bind_private = true` in the same table: `rule[4].failover_private
  (line 60): needs bind_private = true`. Because `bind_private` itself
  needs a `direct` rule and the table's own `interfaces`, a rule that
  breaks those gets the `bind_private` error and this one, which then
  reads `needs a valid bind_private; fix its error first`, so that it
  does not contradict a table that sets `bind_private = true`
  (OI-0006 AV-R4).
- On Windows, `upstream[N].bind_private`, `upstream[N].failover_private`,
  and `rule[N].failover_private`, whatever their value, each with the
  one message of [0011 D9][d11-9] and no other check (D14).
- `proxy.interface_recheck_max` outside 1 s–1 h.

Like `bind_private`, `failover_private = false` is accepted wherever the
key may appear and changes nothing.

Warnings:

- `bind_private` on an upstream whose address is an IP literal outside
  `private`: `upstream[2].bind_private: has no effect: the address is
  not a private literal`. `failover_private` there gets no warning of
  its own.
- The warning on an upstream with `interfaces` and a non-public literal
  ([0008 D6][d8-6]) splits in two: for a loopback literal, `the address
  is a loopback literal, which is always dialed through system
  routing`; for a private literal without `bind_private`, `the address
  is a private literal, which is dialed through system routing unless
  bind_private is set`. A private literal with `bind_private` gets
  neither.
- The warning on an upstream without `interfaces` while
  `proxy.interfaces` is set is no longer shown for an upstream whose
  address is a loopback or private literal. System routing is what such
  an upstream gets without a list, and also with one unless it sets
  `bind_private`; the warning was meant for upstreams on public
  addresses, where it stays, and for host names, which cuttle cannot
  classify. This settles the [0010 Follow-up][d10-fu] that it could not
  be silenced for an upstream on a private literal.
- `proxy.interface_recheck_max` below `proxy.interface_demotion`, when
  the file sets `interface_recheck_max`, a list exists, and demotion is
  on: `is below proxy.interface_demotion, which is used as the cap
  instead`. A file that sets only a long `interface_demotion`, as a
  0.3.0 file may, gets no warning about the default cap.

Messages follow [0008 D6][d8-6]: they name the key path, the line, and
the rule in words, and repeat no address.

### D12. Admin UI

Changes to [0009][d9]; each ships in the stage that adds its key
(Implementation split).

- **Upstream editor** ([0009 D3.5][d9-35]): two checkboxes in the
  interface list editor's body, shown only with "Only these interfaces
  in this order" and dropped with the list by "System routing", as on
  the rule editor ([0010 D12][d10-12]):
  - "Bind private addresses to these interfaces" (`bind_private`), hint:
    "Private addresses that only a default route covers use these
    interfaces. Other private addresses, such as a VPN's, follow macOS
    routing. List only interfaces of the network that holds these
    addresses."
  - Beside it, "Fail over private addresses routed through these
    interfaces" (`failover_private`), enabled only while the first box
    is checked; clearing the first box clears and disables it. Hint: "A
    private address whose own route goes through one of these interfaces
    starts on that interface and moves to the others, in this order,
    when it fails. List only interfaces of the network that holds these
    addresses."
  - The upstream list shows "bind private" and "failover private"
    badges.
- **Rule editor**: the same second checkbox beside `bind_private`, with
  the same enabling and hint, and dropped with the list by "Use the
  default list" or another action; the `bind_private` hint gains the
  last sentence above. The rules chain shows a "failover private" badge.
- **Interfaces page and overview** ([0009 D3.6][d9-36], [D3.1][d9-31]):
  a demoted interface's badge reads "demoted" with "recheck in 3 min,
  every 4 min" or "recheck due", replacing "demoted until a time".
- **Proxy page** ([0009 D3.7][d9-37]): "Longest recheck interval"
  (`interface_recheck_max`, duration text, placeholder "5m, the
  default") after "Demotion", which becomes "First recheck after
  demotion" with the hint "A demoted interface is tried again in the
  background after this long, and after twice as long each time it still
  fails, up to the longest interval. 0s turns demotion off."
- **Field catalogue** ([0009 D4][d9-4]): `[[upstream]] bind_private` and
  `[[upstream]] failover_private`, and `[[rule]] failover_private`,
  checkboxes, unset is `false`, cleared unsets, and dropped with their
  list or with `bind_private`; `proxy.interface_recheck_max`, duration
  text, cleared unsets. `TestFormCoverage` lists all four.
- **Canonical form** ([0009 D6][d9-6]): upstream keys in the order
  `name`, `note`, `address`, `disclosure`, `connect_timeout`,
  `response_timeout`, `unreachable_hold`, `interfaces`, `bind_private`,
  `failover_private`; rule keys end with `interfaces`, `bind_private`,
  `failover_private`; `interface_recheck_max` after `interface_demotion`
  in `[proxy]`.
- **Windows** ([0011 D9][d11-9]): no checkboxes or badges; the Proxy
  page carries `interface_recheck_max` in a hidden input with the other
  two timings.
- These are checkboxes that copy an existing one, a duration field among
  existing ones, and badge text, all in components of the
  [0009 D11][d9-11] visual system. The orchestrator decides whether they
  need a prototype round, as it did for the Windows texts of
  [0011 D9][d11-9].

### D13. Security and privacy

The operator who writes the configuration is trusted
([AGENTS.md](../../AGENTS.md)); this section concerns remote clients,
web content in their browsers, other local users, the upstream chain,
and tracked files.

- **Remote clients and web content.** Reach is unchanged. Placement
  chooses interfaces only for addresses that the policy already allowed
  for the request, or for the upstream's own address, which the operator
  wrote. One exception follows from D3's "Which network a failover
  reaches": with a list that mixes networks, a route-bound address that
  fails over can reach a different host with the same private address
  on the next interface's network, so the operator lists only interfaces
  of the network that holds the addresses, as the hints say (OI-0006
  AV-R7). A remote client's request, or a page in its browser, can cause
  at most one recheck per interval per demoted interface, to the address
  and port that the same request has just connected to through a later
  interface of its list; the recheck sends no data and returns nothing
  to anyone. It adds no reach and no amplification beyond one TCP
  handshake per interval.
- **Other local users.** No new listener, socket, or file.
- **Upstream chain.** A recheck toward an upstream opens and closes one
  TCP connection and writes no byte: no request, no disclosure field,
  nothing of [0003 D5][d3-5]'s list. Interface selection still never
  sends a request of cuttle's own. An egress proxy may log an empty
  connection from the gateway machine, which it already sees. A
  route-bound upstream address that fails over goes to the next listed
  interface's network (D3); the operator lists only interfaces of the
  network that holds the address, as the hints say, so that requests do
  not reach another host with the same address.
- **Destination privacy.** A recheck shows a destination's address and
  port to the network behind the demoted interface. That interface is in
  the list the operator chose for that traffic, and the same destination
  would use it if it were healthy. Under the review rules this is the
  operator's chosen behavior, not a finding.
- **VPN and private link.** Routes through unlisted interfaces keep
  system routing, so a private link that ends on this Mac and
  split-tunnel or half-default VPN routes are not bypassed; a VPN that
  replaces the default route is bypassed for default-routed private
  addresses, as for public ones (D3).
- **Tracked files.** Examples use reserved names and documentation or
  generic private ranges only; the gateway observation in B1, B2, and B4
  names no address, device, or interface.
- **Mutation proofs** ([AGENTS.md](../../AGENTS.md) work loop) are
  required for P3 (f), (i), and (j), which keep VPN and private-link
  routes, upstreams without the keys, and `bind_private` without
  `failover_private` on today's placement, and for K2 (j) and (k), which
  keep a recheck silent and limited to the address the request reached.

### D14. Windows

- `upstream[N].bind_private`, `upstream[N].failover_private`, and
  `rule[N].failover_private` are configuration errors on Windows,
  whatever their value, with the one message of [0011 D9][d11-9]: `is
  not available on Windows: interface selection works only on macOS`.
- `proxy.interface_recheck_max` is valid and has no effect there, like
  `proxy.interface_attempt_timeout` and `proxy.interface_demotion`. No
  monitor runs, so nothing is demoted or rechecked.
- The admin UI renders neither the checkboxes nor the badges, and keeps
  the timing in a hidden input (D12).
- For [0011 D16][d11-16]: when interface selection comes to Windows,
  `failover_private` needs the interface index of the route that
  `GetBestRoute2` returns, which its row already carries
  (`InterfaceIndex`, OS-9), and whether a socket bound to an interface
  takes that interface's specific routes as B1 says for macOS; D7–D9
  are portable logic.

## Configuration examples

Gateway, with placeholders: documentation MACs, reserved names, and
generic private ranges. Only the keys this record adds or relies on are
shown; the rest is as in [0010 D13][d10-13].

```toml
name = "cuttle-gateway"

[proxy]
listen = ["127.0.0.1:3128", "10.8.0.6:3128"]
default = "direct"
interfaces = ["uplink"]            # the primary interface
# interface_attempt_timeout = "3s"
# interface_demotion = "30s"       # first recheck after a demotion
# interface_recheck_max = "5m"     # longest interval between rechecks

[[interface]]
name = "office-eth"
mac = "00:00:5e:00:53:0a"
kind = "wired"

[[interface]]
name = "office-wifi"
device = "en0"
kind = "wifi"

[[interface]]
name = "uplink"
mac = "00:00:5e:00:53:1a"

[[upstream]]
name = "egress"
address = "10.30.0.10:8080"        # egress proxy on a private address
disclosure = "none"
interfaces = ["office-eth", "office-wifi"]   # one network only (D3)
bind_private = true                # D2
failover_private = true            # D3: its route's interface first

[[upstream]]
name = "egress-b"
address = "203.0.113.20:3128"      # second egress proxy, public address
disclosure = "none"
interfaces = ["office-eth", "office-wifi"]

[[rule]]
name = "pac-direct"
domains = ["internal.example"]
resolved_cidrs = ["10.20.0.0/16", "172.16.4.0/24"]
action = "direct"
allow_private = true
allow_remote_private = true
interfaces = ["office-eth", "office-wifi"]
bind_private = true
failover_private = true            # opt-in; without it, as in 0010 D6
```

With these keys, the egress proxy is dialed through `office-eth`, whose
specific route carries it, and through `office-wifi` when that fails,
and the `pac-direct` rule's addresses with specific routes through the
Ethernet behave the same way. A dead Ethernet path then costs one
attempt timeout when it starts, after which rechecks run in the
background; a partial failure costs one attempt timeout per cycle (D7).
A `pac-direct` rule that keeps only `bind_private` behaves exactly as
before.

Edge: unchanged from [0010 D13][d10-13]. Its `gateway` upstream sets
neither key: when the private link ends on the edge machine, its route
goes through a `utun`, which D3 would leave unbound anyway, and when it
ends on a LAN router the default route already reaches it. An edge with
several interfaces on that LAN may set `interfaces`, `bind_private`, and
`failover_private` on it, so that the link's address fails over between
them.

## Interfaces

```go
// internal/config

type Rule struct {
    // ...existing fields...
    FailoverPrivate bool // failover_private (design 0012 D3)
}

type Upstream struct {
    // ...existing fields...
    BindPrivate     bool // bind_private (design 0012 D2)
    FailoverPrivate bool // failover_private (design 0012 D3)
}

type Proxy struct {
    // ...existing fields...
    InterfaceRecheckMax time.Duration // interface_recheck_max (design 0012 D9)
}

// internal/policy

type Decision struct {
    // ...existing fields...
    FailoverPrivate bool // of the deciding direct rule, with BindPrivate
}

// internal/netx

// WithDecisionID returns ctx carrying the id of the decision whose
// request dials, for the recheck log lines (design 0012 D10).
func WithDecisionID(ctx context.Context, id string) context.Context

// DecisionID returns the id that WithDecisionID stored, or "".
func DecisionID(ctx context.Context) string

// internal/iface

type PlanAddr struct {
    Addr          netip.AddrPort
    Unbound       bool
    DefaultRouted bool
    // RouteIndex is the interface index of the specific route that an
    // unbound dial to this private address would follow, from the route
    // query of a rule or upstream with failover_private; 0 for none or
    // without the key. BuildPlan makes the address route-bound when a
    // listed interface online for its family has this index (design
    // 0012 D3).
    RouteIndex int
}

type Plan struct {
    // ...existing fields...
    // Order is the dial order before demotion: List, or the route
    // interface of the first route-bound address followed by the rest of
    // List (design 0012 D4). Skipped follows it, and rechecks compare
    // positions in it (D8).
    Order []string
}

type PlanState struct {
    // ...existing fields...
    Due bool // demoted, online, and due for a recheck (design 0012 D8)
}

// Results of a recheck (design 0012 D8) and the new end causes (D7);
// CauseExpired and CauseStateChanged are removed.
const (
    RecheckConnected    = "connected"
    RecheckFailed       = "failed"
    RecheckInconclusive = "inconclusive"
    CauseRechecked      = "rechecked"
    CauseDisabled       = "disabled"
)

// RecheckCanceled is release-only: a recheck that shutdown or the end of
// the monitor's run canceled releases its reservation and records
// nothing (OI-0006 AV-R2).
const RecheckCanceled = "canceled"

// RecheckToken ties a recheck to the definition entry, the demotion,
// and the row it started under (design 0012 D8).
type RecheckToken struct{ /* entry, demotion and row generations */ }

// Configure applies the definitions, interface_demotion, and
// interface_recheck_max at start and on every reload (D9).
func (m *Monitor) Configure(defs []Def, demotion, recheckMax time.Duration) error

// Report records a dial's outcome; id is its decision id, which the
// restored line with cause connected carries.
func (m *Monitor) Report(tried []Tried, carried, id string)

// BeginRecheck reserves the one recheck of a demoted, online, due
// interface and returns its token and index; ok is false when the
// interface is not demoted, not online, not due, or already being
// rechecked, also under an entry that a reload has since replaced, or
// the monitor is not running.
func (m *Monitor) BeginRecheck(name string) (t RecheckToken, index int, ok bool)

// EndRecheck releases the reservation and records the result unless the
// token is stale: a reload replaced the definition's entry, the demotion
// ended or another began, the row changed since BeginRecheck, or the run
// ended. A stale result, and RecheckCanceled, change nothing, count
// nothing, and write no line. Connected ends the demotion with cause
// rechecked; failed doubles the interval up to the cap; inconclusive
// keeps it. id is the decision id for the log.
func (m *Monitor) EndRecheck(t RecheckToken, result, reason, id string)

// Context returns the current run's context: a reload that removes every
// definition ends the run and cancels it, and one that adds them back
// starts a new run with a new context (OI-0006 AV-R2). A monitor that is
// not running returns a canceled context. Rechecks run under it.
func (m *Monitor) Context() context.Context

// SetRecheckHook sets the test hook that EndRecheck calls with the
// interface, the result, and whether it was recorded.
func (m *Monitor) SetRecheckHook(f func(name, result string, recorded bool))

// Plan.Due lists the demoted interfaces that were due when the plan was
// built, and Plan.Rechecks returns those that a dial carried by the
// group of carried, through addr, qualifies to recheck (D8).
func (p Plan) Rechecks(tried []Tried, carried string, addr netip.AddrPort) []string
```

- `Monitor.Configure` takes `interface_recheck_max` as its third
  argument, on start and reload, beside `interface_demotion`; the
  monitor's options are fixed at construction. The monitor bumps a
  demotion's generation at every end and every new demotion, and a
  row's generation at every row change; a reload that replaces an entry
  replaces its generations with it. On start and on reload with
  `interface_demotion = "0s"` it ends every demotion with
  `CauseDisabled`, and on reload it clamps intervals and due times (D9).
  `Report` keeps its demotion trigger; the expiry of `displayLocked` is
  replaced by the due flag.
- The monitor's row comparison adds the usable addresses, and a changed
  row of a demoted interface makes it due at once with the base interval
  instead of restoring it (D7).
- `netx.UpstreamDialer` gains `BindPrivate`, `FailoverPrivate`, and
  `Routes Routes`. Both dialers' `placePrivate` keep `DefaultRouted`
  for `RouteDefault`, `RouteNone`, and `ErrRoutesUnsupported`, and set
  `RouteIndex` from a `RouteSpecific` answer only under
  `failover_private`.
- `dialList`, after a dial connected through a bound group, calls
  `BeginRecheck` for each interface that `Plan.Rechecks` returns: due
  in the plan, before the carrying interface in `Plan.Order`, with a
  group that holds the connected address, and not run in the dial (D8).
  Each recheck runs in a goroutine under `Monitor.Context()` with
  `interface_attempt_timeout`: one `Network.DialContext` bound to the
  interface, `Close` on success, then `EndRecheck` with the id from
  `netx.DecisionID`; a recheck that the run's end canceled ends with
  `RecheckCanceled`.
- The proxy wraps every request's context with `netx.WithDecisionID` as
  soon as the decision id exists and before any dial, for `CONNECT`,
  plain HTTP, and upgrades, direct and upstream. `netx` cannot read the
  proxy's own `exchangeKey`, which only the plain-HTTP forward path
  sets.
- The status entry and the admin views read the demotion fields from the
  monitor's display state.
- Tests use `testenv.Routes` with specific routes whose interface index
  is that of a test row, `testenv.Net`'s per-interface behaviors, and
  the injected clock; they wait for a recheck's end through
  `interface_rechecks_total`, or for a stale one through a test hook on
  `EndRecheck`, with a bounded helper (5 s), and `testenv.Net` counts
  the bytes written on each connection it returns.

## Failure behavior

- A route-bound address fails over from its route interface to the rest
  of the list on the [0008 D8][d8-8] failover errors and the attempt
  timeout; a refusal or another error on a bound group ends the dial.
- An address whose route goes through an unlisted, offline, or unknown
  interface, or whose query failed, is dialed unbound as before, and gets
  no failover; so is every private address with a specific route under
  `bind_private` without `failover_private`.
- An upstream with `bind_private` starts its hold when its plan fails:
  every group failed, or a refusal or another error ended it (D5); no
  usable interface answers `503 no_interface` without touching the hold.
- A demoted interface is never waited on while another interface of the
  list works. A recheck that cannot run, whose result is stale, or that
  shutdown or the end of the monitor's run canceled, records nothing.
- A recheck never changes a request's outcome: it starts after the
  request's dial connected, writes nothing, and is closed.
- With `interface_demotion = "0s"` nothing is demoted or rechecked, and
  turning it off ends every demotion.

## Acceptance criteria

T1 tests with the mocks of [0007](0007-test-environment-and-gates.md),
`testenv.Net`, `testenv.Routes`, an injected interface source, and the
injected clock, unless marked T0 or T2. Interfaces are the `eth-a`,
`eth-b`, and `wifi` rows of [0008][d8-ac], and prefixes those of
[0010][d10-ac]: `10.20.0.0/16` private, `203.0.113.0/24` and
`198.18.0.0/15` public. A route "through eth-a" is a `testenv.Routes`
entry whose interface index is eth-a's row index; "through utun" uses an
index that no row has. Unless a case says otherwise,
`interface_attempt_timeout = "300ms"` and `connect_timeout = "2s"`.

Private-route failover (stage A):

| ID | Criterion | Check |
| --- | --- | --- |
| P1 | Each D11 error has a sample file that fails with its key path and line: `bind_private = true` on an upstream without `interfaces`; `failover_private = true` without `bind_private` on a rule and on an upstream; both keys on an `upstream:` rule, which gets both errors; and `interface_recheck_max` of `500ms` and `2h`. `failover_private = false` without `bind_private` passes. Each D11 warning appears in `cuttle check` with exit status 0: `bind_private` on upstreams at `203.0.113.20:3128` and `127.0.0.1:3128`, with no warning for their `failover_private`; `interfaces` on an upstream at `127.0.0.1:3128`, and at `10.30.0.10:8080` without `bind_private`, each with its new text; no list warning for `10.30.0.10:8080` with `bind_private`; with `proxy.interfaces` set, the "has no interfaces" warning for upstreams at `203.0.113.20:3128` and `proxy.example:3128` but not at `10.30.0.10:8080` or `127.0.0.1:3128`; and `interface_recheck_max = "10s"` with `interface_demotion = "30s"`, but no warning for `interface_demotion = "6m"` with a list and no `interface_recheck_max`. With the Windows platform, `upstream[N].bind_private = false`, `upstream[N].failover_private = false`, and `rule[N].failover_private = false` each get the one [0011 D9][d11-9] error, and `interface_recheck_max` none. | T0 `TestConfigFailoverPrivate` |
| P2 | `BuildPlan` places addresses by D3 and D4: `RouteIndex` of a listed online interface makes the address bound and that interface first; of an unlisted index, of a listed interface that is offline, and of one online only for the other family, it stays in group 0; a route interface that is demoted comes last while `Order` keeps it first; with a public and a route-bound address the order is the route interface first for both; with two route-bound addresses through eth-b and eth-a, in that resolver order, the order is eth-b, eth-a, wifi; `DefaultRouted` addresses keep list order; `Order` equals `List` without a route-bound address; `Skipped` lists in `Order`, so a dial ordered wifi, eth-a that connected on wifi has no `skipped`. | T0 `TestDialPlanRouteFirst` |
| P3 | An upstream `egress` at `10.20.0.10:8080` with `interfaces = ["eth-a", "eth-b"]`, `bind_private`, and `failover_private`, its route through eth-a, behind the recording upstream: (a) one dial, bound to eth-a, `interface=eth-a` and no `skipped`; (b) eth-a blackholed: the eth-b dial starts 300 ± 100 ms after eth-a's, the request succeeds, the line has `interface=eth-b skipped=eth-a:timeout`, one `interface demoted` line, and `upstream_state` stays `up`; (c) eth-a failing `EHOSTUNREACH`: eth-b starts within 50 ms; (d) eth-a refusing: `502 connection_refused`, no eth-b dial, `skipped=eth-a:refused`, and the hold starts, since the refusal ends the plan after one group; (e) both blackholed: `504` after 2 s ± 200 ms and the hold starts, once; (f) the route through utun: exactly one dial, unbound, and no bound dial; (g) a failed route query: one unbound dial; (h) `RouteDefault`: eth-a first; a route through eth-b: eth-b first, then eth-a; (i) with neither key: one unbound dial and no route query; (j) with `bind_private` alone: the route through eth-a gives one unbound dial, as today, and `RouteDefault` gives eth-a, then eth-b; (k) default-routed with both interfaces `link_down`: `503 no_interface`, no dial, the hold unchanged; route through eth-a with eth-a `link_down`: one unbound dial; (l) an upstream at `127.0.0.1` with both keys: unbound, no route query. Each case holds for `CONNECT` and for plain HTTP. | `TestUpstreamFailoverPrivate` |
| P4 | A direct rule with `interfaces = ["eth-a", "wifi"]`, `allow_private`, `bind_private`, and `failover_private`: an address with a specific route through eth-a is bound to eth-a, and to wifi when eth-a is blackholed; an on-link address whose route is through wifi is bound to wifi, eth-a is never dialed while wifi connects, and `interface_state{interface="eth-a",state="demoted"}` stays 0; a route through utun stays unbound. A remote client with `allow_remote_private` gets the same plans. Without `failover_private`, [0010 R9][d10-ac] holds unchanged. | `TestRuleFailoverPrivate` |
| P5 | Edge → gateway → a recording egress mock at a private test address, with the gateway's upstream as in P3 and eth-a blackholed at the gateway: the edge's client gets `200` for `CONNECT` and for a plain-HTTP `GET`; the gateway logs `interface=eth-b skipped=eth-a:timeout` on the first and `skipped=eth-a:demoted` on the second, which makes no eth-a dial; no hold starts. | `TestChainPrivateUpstreamFailover` |
| P6 | A reload that sets or clears an upstream's `bind_private` or `failover_private` gives it a new transport and hold state, while an unchanged upstream keeps its pooled connection; `proxy.New` fails for an upstream with `bind_private` and nil `Routes`, and such a reload is refused with the cause in `last_reload_error`. With eth-a offline the upstream pools a plain-HTTP connection on eth-b; a notice that brings eth-a online closes it, and the next request dials eth-a. | `TestReloadUpstreamBindPrivate` |
| P7 | `config.Explain` prints the D10 interfaces lines for an upstream and a rule with `bind_private` alone and with both keys, and the old line without them, with no route query. | T0 `TestExplainFailoverPrivate`; `TestExplainBindPrivate` keeps the 0010 line |
| P8 | The upstream editor round-trips both keys and the rule editor `failover_private`: the second checkbox is enabled only while `bind_private` is checked, clearing `bind_private` drops `failover_private`, and "System routing", "Use the default list", or another action drops both; the lists show the badges; the canonical writer places `failover_private` after `bind_private`; `TestFormCoverage` lists the three keys; with the Windows platform the editors render no checkbox. | T0 `TestFormCoverage`; T1 `TestAdminFailoverPrivate`; T2 `scripts/admin-check` |

Demotion rechecks (stage B):

| ID | Criterion | Check |
| --- | --- | --- |
| K1 | With the injected clock, `interface_demotion = "30s"`, and `interface_recheck_max = "5m"`: a demotion at 0 is due at 30 s; failed rechecks ending at 30 s, 1 m 30 s, 3 m 30 s, 7 m 30 s, and 12 m 30 s make it due 1 m, 2 m, 4 m, 5 m, and 5 m later; an inconclusive one keeps the interval; `BeginRecheck` is false before the due time, while a recheck runs, and while the interface is offline, and true once; ends with `rechecked` and `connected` reset the next demotion to 30 s; a change of the row's index, reason, families, or usable addresses keeps the interface demoted, makes it due at once, and resets the interval to 30 s; a trigger while demoted changes nothing; with `interface_recheck_max = "10s"` the intervals stay 30 s; a monitor started with `"0s"` demotes nothing; neither `expired` nor `state_changed` is ever a cause. Stale tokens: a token taken before a row change, one taken before a `connected` end and a new demotion, and one taken before a reload that changed only the definition's `kind` each make `EndRecheck` with `failed` change no interval, count nothing, and write no line; while the last one is still out, the new entry, demoted and due, gets no `BeginRecheck` until it ends. | T0 `TestDemotionRecheck` |
| K2 | With `proxy.interfaces = ["eth-a", "eth-b"]`, `interface_demotion = "1s"`, and `interface_recheck_max = "4s"`, after eth-a was demoted on a blackhole: (a) before the due time, requests make no eth-a dial; (b) after the clock passes 1 s, the next request connects through eth-b with no eth-a dial in its plan, and then exactly one eth-a dial starts, to the address and port that connected, after the eth-b connection; it ends after 300 ± 100 ms, one `interface recheck` line has `result=failed reason=timeout next_in=2s` and the request's `id`, and `interface_rechecks_total{interface="eth-a",result="failed"}` is 1; (c) no recheck starts before the next due time, 2 s after the first recheck ended, and the following failed rechecks are due 4 s and 4 s after each other; (d) 20 concurrent requests while due make exactly one recheck dial; (e) with eth-a routing again, the next recheck connects, its connection has zero bytes written and is closed, `interface restored cause=rechecked` is logged, `interface_state` shows eth-a `online`, the idle plain-HTTP connection pooled on eth-b is closed, and the next request dials eth-a first; (f) eth-a refusing the recheck: `result=inconclusive reason=refused`, the interval unchanged, eth-a still demoted; (g) while eth-a is demoted and not due, a notice that changes its row and leaves it online makes it due at once: the next request still connects on eth-b without an eth-a attempt, then starts a recheck, and the interval is back at 1 s; with eth-a `link_down` no recheck starts, and a notice that brings it back online closes no idle eth-b connection; (h) with a rule pinned to `["eth-a"]` while eth-a is demoted and due, the request dials eth-a in its plan and no separate recheck runs; (i) a remote client's request starts a recheck like a local one; (j) on an upstream route with `interfaces = ["eth-a", "eth-b"]`, the recheck dials the upstream's address, writes zero bytes, and the recording upstream records no request from it; (k) while eth-a is due, no recheck starts for a dial that group 0 carried (a name with a private address that connects unbound and a public one), for a dial whose carrier came first in its order before demotion (a rule with `interfaces = ["eth-a", "eth-b"]`, `bind_private`, and `failover_private` and an address whose route is through eth-b), or for an IPv6 address that connected while eth-a is online for IPv4 only; eth-a stays due, and the next IPv4 dial through eth-b rechecks it with that dial's address; (l) shutdown while a recheck runs cancels it and records no result; (m) a notice that changes eth-a's row while its recheck is in flight, which then fails with `ENXIO`, leaves the interval at 1 s and the counter unchanged, and the next qualifying dial after that recheck ended starts a new one. No decision line carries a recheck. | `TestInterfaceRecheck` |
| K3 | `cuttle status` and `/v1/status` show `recheck_at`, `recheck_interval`, and `rechecks_failed` for a demoted interface, empty or zero otherwise, and no `demoted_until`; the text form shows `recheck in` and `recheck due`; a demoted interface that is offline shows `offline` and an empty `recheck_at`. | `TestStatusInterfaces` (fields, empty values); `TestStatusInterfaceConsistency` (demoted fields, `recheck in` and `recheck due`, offline) |
| K4 | A reload that keeps eth-a's definition keeps its demotion, interval, due time, and failed count; one that changes its `mac` starts it fresh, and the result of a recheck that was running then is dropped. A reload that sets `interface_demotion = "0s"` while eth-a is demoted and a recheck runs ends the demotion with `interface restored cause=disabled`, closes eth-b's idle pooled connection, drops the recheck's result, and the next request dials eth-a first. A reload that lowers `interface_recheck_max` from `4s` to `2s` while eth-a is due 4 s later makes it due within 2 s of the reload. A reload that removes every definition and one that adds them back, then a demotion of eth-a and a qualifying dial once it is due, run a recheck that is recorded as `failed`, not canceled (OI-0006 AV-R2). | `TestReloadInterfaces` |
| K5 | The Interfaces page and the overview show "demoted" with "recheck in …, every …" and "recheck due"; the Proxy page round-trips `interface_recheck_max` in canonical order; with the Windows platform the field is a hidden input that a save keeps; `TestFormCoverage` lists the key. | T0 `TestFormCoverage`; T1 `TestAdminInterfacesRecheck`; T2 `scripts/admin-check` |

With the user:

| ID | Criterion | Check |
| --- | --- | --- |
| X1 | The device check below is recorded on the gateway machine. | T2, manual, with the user |

Mutation proofs are required for P3 (f), (i), and (j) and K2 (j) and
(k) (D13).

### Device check (X1)

The user types every command in Terminal on the gateway machine; the
tester prepares the configuration with the user and records the
results. Results go to the [compatibility matrix](../COMPATIBILITY.md)
as yes, no, or short notes, without names, addresses, or device names.
Nothing here touches the installed service, its ports, or its control
socket, except the optional steps that say so.

**Step 1 ran** on 2026-12-01 for the egress proxy, read-only, before any
candidate existed; its results are in B1, B2, and B4. It runs again only
for U, when the optional steps 3–5 run.

**Before and after.** Following [LESSONS](../LESSONS.md) (2026-11-28),
record the installed service's launchd state before the setup and again
after step 7; both values must match:

```sh
launchctl print gui/$(id -u)/sh.brew.cuttle | grep -E '^[[:space:]]*(pid|runs) ='
```

**Setup**, in window 1, as in [0008 I20][d8-dc] with a short runtime
directory:

```sh
mkdir -p "$HOME/cuttle-check" && cd "$HOME/cuttle-check"
cp /path/to/candidate/cuttle .
R=$(mktemp -d /tmp/cs.XXXXXX); echo "$R"
export XDG_CONFIG_HOME="$PWD/config" XDG_DATA_HOME="$PWD/data" \
  XDG_STATE_HOME="$PWD/state" XDG_RUNTIME_DIR="$R"
./cuttle init
ctl=$(./cuttle paths | awk '$1 == "control" { print $2 }')
case $ctl in "$R"/*) echo "sandbox ok" ;; *) echo "STOP: not the sandbox" ;; esac
```

Every other window (windows 2 and 3) first runs `cd
"$HOME/cuttle-check"`, sets `R` to the path that window 1 printed, runs
the same `export` line, and repeats the `ctl` and `case` lines; it runs
`./cuttle status` or any other control command only after `sandbox ok`.

The user edits `config/cuttle/config.toml`: `proxy.listen =
["127.0.0.1:18128"]`, `admin.listen = ""`, `interface_attempt_timeout =
"1s"`, `interface_demotion = "5s"`, `interface_recheck_max = "20s"`; the
two office definitions copied from the installed configuration; an
upstream `check-egress` with the egress proxy's address,
`disclosure = "none"`, `interfaces = ["office-eth", "office-wifi"]`,
`bind_private = true`, and `failover_private = true`, and a rule sending
`example.com` to it. For the optional steps only, a direct rule for one
host U of the network, a host that serves HTTPS on port 443, has a
specific route through the Ethernet, is not the egress proxy, and that
nobody needs for ten minutes, with `cidrs = ["<U>/32"]`,
`allow_private`, the same `interfaces`, `bind_private`, and
`failover_private`. The file stays in the scratch directory and is
deleted in step 7.

**Recovery.** If the check stops for any reason after step 3 and before
step 5 has run, or if step 7's `route -n get <U>` differs from step 1's,
run `sudo route -n delete -host <U> -ifscope <ethernet device>` at once.
A route added in step 3 otherwise stays until the next reboot.

| # | Step | Record | Settles |
| --- | --- | --- | --- |
| 1 | Done for the egress proxy. For U, only before optional step 3, read-only and without traffic: `route -n get <U>`, `route -n get -ifscope <ethernet device> <U>`, and `route -n get -ifscope <wifi device> <U>` | For each: the interface, whether the destination is the network prefix or `default`, and whether the Ethernet-scoped answer's gateway equals the unscoped one | B1, B2 on the real routes |
| 2 | In window 1 run `./cuttle serve`. In window 2 run `curl -x http://127.0.0.1:18128 -sS -o /dev/null -w '%{http_code}\n' https://example.com/`, then `grep 'msg=decision' state/cuttle/cuttle.log \| tail -1`; with U chosen, also `curl -x http://127.0.0.1:18128 -k -sS -o /dev/null -w '%{http_code}\n' https://<U>/` and its line | `interface=office-eth` and no `skipped` on each line | D3, D4 |
| 3 | **Optional with steps 4 and 5**, only with the user's consent given at run time, and with `sudo`: a dead path for U only. Pick an address N on the Ethernet's subnet that no host uses, run `sudo route -n add -host <U> <N> -ifscope <ethernet device>`, and check with `route -n get <U>` that it names N. Every application on this Mac, the installed service included, loses U until step 5. Repeat the U `curl` twice | First line: `interface=office-wifi` with `skipped=office-eth:timeout` or `:unreachable`, `dur` about 1 s or less, and one `interface demoted` line; second line: `skipped=office-eth:demoted` and a short `dur` | D3, D4, D7 |
| 4 | **Optional, with step 3.** In window 2 keep U busy: `while :; do curl -x http://127.0.0.1:18128 -k -sS -o /dev/null https://<U>/; sleep 2; done`. After one minute, in window 3, `grep 'interface recheck' state/cuttle/cuttle.log` and `./cuttle status` | `result=failed` lines with `next_in` 10s, 20s, 20s; status `recheck_interval` 20s and the failed count; no request line with `skipped=office-eth:timeout` after the first | D8, D9 |
| 5 | **Optional, with step 3.** With the loop still running in window 2, run `sudo route -n delete -host <U> -ifscope <ethernet device>` in window 3; wait up to 30 s, then stop the loop with Ctrl-C | One `interface restored interface=office-eth cause=rechecked`, and later request lines with `interface=office-eth` | D7, D8 |
| 6 | Optional: unplug the Ethernet's cable for a few seconds and plug it back while the sandbox runs. This also interrupts every application's traffic through the Ethernet, the installed service's included, for those seconds | `interface offline` and `interface online`; requests through office-wifi meanwhile; after it returns, `interface=office-eth` | [0010 D6][d10-6] unchanged |
| 7 | Stop `cuttle serve` with Ctrl-C. If step 3 ran, check that `route -n get <U>` shows step 1's answer, else follow Recovery. Run the launchd check above, then `cd && rm -rf "$HOME/cuttle-check" "$R"` | launchd `pid` and `runs` unchanged | — |

The upstream's failover over a dead path is not run against the real
egress proxy, because a dead route for it would cut every application
on the machine off from it; P3 and P5 cover it with mocks, and steps 1
and 2 check its routes and binding.

## Assumptions

| ID | Assumption | Smallest check |
| --- | --- | --- |
| A1 | B1 holds for a non-primary interface with an unscoped specific route, so a route-bound first attempt takes today's path. Observed for the egress proxy on the operator's gateway: the Ethernet-scoped lookup returned the unbound lookup's route. Were it to fail elsewhere, the first attempt would take R's scoped default instead, which still leaves through R; only a specific route whose gateway differs from R's default gateway would change its first hop. | Device check step 1, done for the egress proxy |
| A2 | A dead next hop on the head interface ends a bound connect with the attempt timeout or a failover error, never with `ECONNREFUSED`: observed in the incident as `connection_timeout` and then "host unreachable". | Device check step 3 (optional); P3 (b) and (c) with mocks |
| A3 | A TCP connection opened and closed without data harms neither origins nor egress proxies; browsers' preconnects do the same (inference). | Device check steps 4 and 5 (optional): U keeps answering the loop's requests |
| A4 | Local network privacy treats a bound dial to a private address like an unbound one: [0010 G5][d10-ac] bound the PAC-direct rule's first interface under the installed service. | G5 of 0010, done; device check step 2 cannot show it, because a sandbox `cuttle serve` started from Terminal is exempt from local network privacy (OI-0006 AV-R8) |

## Implementation split

| Stage | Contents | Criteria | Gates |
| --- | --- | --- | --- |
| A | `bind_private` on upstreams and `failover_private` on rules and upstreams: schema, validation, the D3 placement and D4 order in `BuildPlan`, `Plan.Order` and `skipped`, the upstream dialer's route queries, reload, `proxy.New` check, explain; admin: checkboxes, badges, hints, canonical order | P1–P8, without P1's `interface_recheck_max` cases | T0, T1, T2 (`scripts/admin-check`) |
| B | Demotion rechecks: the monitor's schedule, due state, tokens, `BeginRecheck` and `EndRecheck`, the recheck in `dialList`, `netx.WithDecisionID`, the address comparison, `CauseDisabled` and the reload clamp, `interface_recheck_max`, logs, counter, status; admin: state texts and the Proxy field | K1–K5, and P1's `interface_recheck_max` cases, which need the key | T0, T1, T2 (`scripts/admin-check`) |

Stage A fixes the incident's outage; stage B removes the repeated wait.
Either may land first; if B lands first, its recheck order before
demotion is the list until A adds route-first orders. X1 runs after
both, alongside later work.

## Changes to other records

Applied when the change lands, so that accepted records describe landed
behavior:

- **0002:** D7 (`interface_rechecks_total`); D8 (`skipped` in the dial
  order); Interfaces (`Decision.FailoverPrivate`, the decision id in the
  dial context).
- **0003:** D5, the table row "Requests of cuttle's own: None: no health
  checks, probes, or keep-alive requests" becomes "None: no health
  checks or keep-alive requests; while an interface is demoted, a
  recheck opens and closes one TCP connection without data
  ([0012 D8](0012-private-route-failover-and-rechecks.md#d8-the-recheck))",
  and keeps its clause "the hold (D8) learns only from client requests"
  (OI-0006 AV-R5);
  D8, the sentence "cuttle sends no background probes" gains "of an
  upstream; interface rechecks send no data and never change the hold";
  D8 (the plan failure, a refusal included, also for an upstream's
  private addresses under `bind_private`); D11 (upstreams with the two
  keys); D13 (an edge's `gateway` upstream may set them).
- **0004:** D3 (`[[upstream]] bind_private` and `failover_private`,
  `[[rule]] failover_private`, `proxy.interface_recheck_max`, the new
  meaning of `interface_demotion`); D4 (D11 errors and warnings); D5
  (starter comment for the cap); D6 (the upstream keys change an
  upstream).
- **0006:** D4 (status fields, `demoted_until` removed); D7 (the recheck
  and restored lines).
- **0007:** D3 (`testenv.Net` byte counts per connection, the
  `EndRecheck` test hook).
- **0008:** Context and Alternatives (the probe revision, D7); D6 (the
  warnings of D11); D8 (the target-case row "Once per demotion period",
  OI-0006 AV-R5); D9 (D7–D9 here); D11 (`bind_private` and
  `failover_private`); D12 (idle connections closed at every end of a
  demotion, and not when a demoted interface comes online); D14
  (recheck state on reload, `"0s"`, the clamp); D15 (status, lines,
  counter, dial order); I8 and I10 (rechecks instead of expiry);
  Consequences (the sentences "cannot tell either case without probes"
  and "for 30 s", OI-0006 AV-R5).
- **0009:** D3.1, D3.3, D3.4, D3.5, D3.6, D3.7, D4, and D6 as in D12.
- **0010:** D6 (the "Not adopted" paragraph now points to
  `failover_private`, and "Upstreams are not covered" to D2 here); D9
  (explain line with `failover_private`); D11 (the `failover_private`
  error); D12 (the second checkbox and hints); Follow-ups (the three
  settled ones). R9 is unchanged.
- **0011:** D9 (`upstream[N].bind_private`,
  `upstream[N].failover_private`, and `rule[N].failover_private`
  refused; `interface_recheck_max` valid without effect); D16 (D14
  here).
- **GLOSSARY:** "Demotion" (ends on a recheck or a connection, never by
  time), "Bound dial" (route-bound private addresses under
  `failover_private`), and a new "Recheck".
- **COMPATIBILITY:** rows for X1, with step 1's result for the egress
  proxy.

## Follow-ups

Out of scope; the orchestrator decides whether to record them in
[OPEN_ISSUES.md](../OPEN_ISSUES.md):

- Per-interface name resolution (roadmap Later list), which a dead
  uplink behind the primary interface needs ([OI-0008][oi-8]).
- Moving long-lived tunnels back to a preferred interface after it
  returns ([0008 D12][d8-12]).
- Failover between different upstream proxies.
- Interface selection on Windows ([0011 D16][d11-16]).
- Demotion per route or per prefix, which would end the partial-failure
  cycle of D7; the user chose to document the cycle for now.
- A decision-log field that names the route interface when D4 put it
  first, if operators find the dial order hard to read from `skipped`.

## Decisions of the user

The user answered on 2026-12-01; the questions of iteration 1 are kept
with their answers.

- **Q1. Fold route-first binding into the existing `bind_private`?**
  Answer: no; it is opt-in through its own key. D3 adds
  `failover_private`, and existing `bind_private` rules keep
  [0010 D6][d10-6] exactly.
- **Q2. Recheck cap of 5 min, configurable as
  `proxy.interface_recheck_max`?** Answer: yes, default 5 min, range
  1 s–1 h (D9).
- **Q3. Run the optional dead-path steps of the device check?** Answer:
  deferred; steps 3–5 stay optional and need the user's consent at run
  time (X1).
- **State change.** Confirmed: a row change resets the interval and makes
  a background recheck due at once, without ending the demotion (D7).
- **Partial path failures.** Documented, not damped (D7, Consequences).

## Consequences

- An upstream on a private address can fail over between listed
  interfaces when it sets `bind_private` and `failover_private`, so a
  dead path behind a live link no longer holds every route through it.
- Private destinations of a rule with both keys fail over the same way
  when their route goes through a listed interface; a rule with
  `bind_private` alone behaves as before.
- VPN and private-link routes, on-link subnets of unlisted interfaces,
  and loopback and own addresses keep system routing; a VPN that
  replaces the default route is bypassed for default-routed private
  addresses under `bind_private`.
- A failover reaches the next listed interface's network, so lists for
  these keys hold only interfaces of the network that holds the
  addresses (D3).
- A dead path that fails every destination through an interface costs
  one attempt timeout when it starts; afterwards its rechecks fail in
  the background and no request waits. A partial failure, where only
  some destinations fail through the interface, cycles between
  demotion and restoration, and a dial to a failing destination waits
  one attempt timeout about once per base interval while traffic to
  both kinds continues (D7).
- cuttle now opens a TCP connection of its own, without data, while an
  interface is demoted: at most one per interval per interface, to an
  address and port that a request has just connected to.
- A demoted interface that is online for one family only stays demoted
  while every dial through a later interface connects with the other
  family, since no such dial can recheck it; the cap does not bound
  that case (D8 Limit, OI-0006 AV-R1).
- One dead specific route on an interface demotes it for every
  destination until a recheck through another destination succeeds.
- Decision lines name the bound interface for these dials, and `skipped`
  follows the dial order. `cuttle status` loses `demoted_until`.

## Alternatives considered

- **A new meaning for `interfaces` on upstreams.** It changes existing
  configurations without an edit (D2).
- **Route-first binding as part of `bind_private`.** Proposed in
  iteration 1; the user chose a separate key, so that existing
  `bind_private` rules keep their behavior (Decisions of the user, Q1).
- **`failover_private` without `bind_private`, or implying it.** Alone,
  an address whose route leaves the table would fall back to the
  primary interface's default route; implied, one key would switch two
  behaviors (D3).
- **Binding every private upstream address to the list, ignoring
  routes.** It would bypass a private link that ends on this Mac and
  split-tunnel VPN routes ([0008 D11][d8-11]).
- **One interface order per address.** It needs a plan that is not
  groups by interface, with its own `skipped`, deadlines, and demotion
  rules; D4's single rotated order covers the cases that occur
  ([0010 D6][d10-6]).
- **Falling back to an unbound dial after the list fails.** It breaks
  the rule that a list pins and restricts, and the unbound dial follows
  the same dead route (B4).
- **Starting route-bound addresses on the list's first interface.** On
  an on-link or specific route of a later interface, it would start on a
  path that system routing does not use and demote the first interface
  for nothing.
- **A recheck alongside the request's own dial.** The destination would
  not yet be known reachable, so a failed recheck could not blame the
  interface, and the two attempts would compete.
- **Rechecks to any address of the demoted interface's group, or after
  any connecting dial.** Iteration 1 did this; a failed recheck to an
  address that no interface reached, or behind a carrier that came first
  anyway, lengthened the interval on no evidence (D8).
- **An inconclusive result when the demoted interface cannot carry the
  connected address.** It would push the next recheck a full interval
  away; starting none leaves the interface due for a suitable dial (D8).
- **Keeping a connected recheck for the request.** One request would
  hold two connections, the interface race of [0008][d8-alt]; the
  request's interface would depend on timing.
- **Treating a refused recheck as success.** The next requests through
  the interface would end in `502`, because a refusal ends a dial.
- **Rechecks to a fixed target, or in the background without traffic.**
  cuttle would invent destinations, which the user ruled out; with no
  traffic there is nothing to restore an interface for.
- **A fixed interval, or no cap.** A fixed short interval sends a
  recheck every 30 s through a dead path for hours; no cap lets the
  interval grow past any useful recovery time.
- **Damping the partial-failure cycle.** The user chose to document it
  (D7); per-route demotion is a Follow-up.
- **Expiry followed by a real attempt, as before.** It is the cycle that
  the incident showed: requests at each expiry waited on the dead
  interface.
- **Ending a demotion on a state change, as [0008 D9][d8-9] did.** A
  replugged cable or a new lease that did not fix the path would make
  the next requests wait on the interface again; making it due at once
  finds a fixed path just as fast, in the background (D7).
- **Keeping a demotion when demotion is turned off.** With rechecks off
  it could never become due (D7, `cause=disabled`).

[d10-6]: 0010-resolved-address-rules-and-remote-private-reach.md#d6-private-addresses-under-an-interface-list-bind_private
[d10-9]: 0010-resolved-address-rules-and-remote-private-reach.md#d9-explain-and-test-a-url
[d10-12]: 0010-resolved-address-rules-and-remote-private-reach.md#d12-admin-ui
[d10-13]: 0010-resolved-address-rules-and-remote-private-reach.md#d13-writing-a-pac-as-rules-and-example-configurations
[d10-ac]: 0010-resolved-address-rules-and-remote-private-reach.md#acceptance-criteria
[d10-fu]: 0010-resolved-address-rules-and-remote-private-reach.md#follow-ups
[d10-if]: 0010-resolved-address-rules-and-remote-private-reach.md#interfaces
[d10-os]: 0010-resolved-address-rules-and-remote-private-reach.md#os-specific-points
[d11-9]: 0011-windows-platform.md#d9-interface-selection-unavailable-and-platform-wording
[d11-16]: 0011-windows-platform.md#d16-later-interface-selection-on-windows
[d2-7]: 0002-proxy-core-and-routing.md#d7-byte-accounting-and-live-counters
[d3-5]: 0003-upstream-chaining-and-exposure.md#d5-non-disclosure-toward-an-egress-proxy
[d3-8]: 0003-upstream-chaining-and-exposure.md#d8-unreachable-upstream-hold
[d3-13]: 0003-upstream-chaining-and-exposure.md#d13-edge-gateway-and-egress-deployment
[d4-4]: 0004-configuration-and-reload.md#d4-validation
[d6-4]: 0006-packaging-paths-and-lifecycle.md#d4-control-socket
[d8]: 0008-interface-selection.md
[d8-1]: 0008-interface-selection.md#d1-scope
[d8-4]: 0008-interface-selection.md#d4-online-state
[d8-5]: 0008-interface-selection.md#d5-reading-state-and-noticing-changes
[d8-6]: 0008-interface-selection.md#d6-interface-lists
[d8-7]: 0008-interface-selection.md#d7-dial-plan
[d8-8]: 0008-interface-selection.md#d8-failover
[d8-9]: 0008-interface-selection.md#d9-demotion
[d8-10]: 0008-interface-selection.md#d10-no-usable-interface
[d8-11]: 0008-interface-selection.md#d11-upstreams
[d8-12]: 0008-interface-selection.md#d12-connection-pools-and-tunnels
[d8-14]: 0008-interface-selection.md#d14-reload
[d8-15]: 0008-interface-selection.md#d15-status-command-line-logging-counters-and-statistics
[d8-16]: 0008-interface-selection.md#d16-dependencies-and-platform-code
[d8-ac]: 0008-interface-selection.md#acceptance-criteria
[d8-alt]: 0008-interface-selection.md#alternatives-considered
[d8-dc]: 0008-interface-selection.md#device-check-i20
[d9]: 0009-web-configuration.md
[d9-4]: 0009-web-configuration.md#d4-field-catalogue
[d9-6]: 0009-web-configuration.md#d6-configuration-model-and-canonical-writer
[d9-11]: 0009-web-configuration.md#d11-visual-system
[d9-31]: 0009-web-configuration.md#d31-overview
[d9-35]: 0009-web-configuration.md#d35-upstreams
[d9-36]: 0009-web-configuration.md#d36-interfaces
[d9-37]: 0009-web-configuration.md#d37-proxy-remote-clients-general
[oi-8]: ../OPEN_ISSUES.md#oi-0008--interface-behavior-on-the-users-devices
[r3-bind]: ../research/0003-interface-selection.md#1-binding-a-tcp-connection-to-one-interface
[xnu-lookup]: https://github.com/apple-oss-distributions/xnu/blob/xnu-12377.121.6/bsd/net/route.c#L3159-L3454
[xnu-matchscope]: https://github.com/apple-oss-distributions/xnu/blob/xnu-12377.121.6/bsd/net/route.c#L894-L908
[xnu-pcbladdr]: https://github.com/apple-oss-distributions/xnu/blob/xnu-12377.121.6/bsd/netinet/in_pcb.c#L1600-L1655
[xnu-rtsock]: https://github.com/apple-oss-distributions/xnu/blob/xnu-12377.121.6/bsd/net/rtsock.c#L497-L655
