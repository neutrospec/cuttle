# 0010 — Resolved-address rules and remote private reach

**Status** — Accepted (TASK-0027, 2026-11-27); stages A (TASK-0029), C
(TASK-0031), and D (TASK-0034) landed on 2026-11-28; G5, the check with
the user, ran with release 0.3.0 on 2026-11-29 and passed except its
PAC-direct name case, which waits for a name the gateway can reach
([compatibility matrix](../COMPATIBILITY.md#edge-and-gateway)).

## Context

Some networks publish a proxy auto-config (PAC) file that sends each
destination either `DIRECT` or to a proxy. A gateway instance inside such a
network, and an edge instance in front of it, should route as the PAC does,
so that clients of the edge reach restricted destinations from the
gateway's network position. Terms are defined in the
[glossary](../GLOSSARY.md); the edge → gateway → egress chain is in
[0003 D13][d3-13].

A deployment of this kind, which the examples in this record follow:

- An edge instance has one upstream, a gateway instance on a machine
  inside the network, reached over a private link with
  `disclosure = "via"`.
- The gateway machine has interfaces on the network, such as an Ethernet
  and a Wi-Fi, which reach the network and, through its firewall, the
  internet. Its primary interface, the one that carries its default
  route, may be on another network than those interfaces. The gateway
  may have upstreams with `disclosure = "none"`, such as egress proxies
  on private or public addresses.
- The network's PAC starts with `var dip = dnsResolve(host);` and
  `if (!isResolvable(host)) return "DIRECT";`. A long ordered list of
  `DIRECT` conditions follows, with a few `PROXY a:p` conditions
  interleaved, and a final `PROXY` ends it. Many `DIRECT` conditions
  test the resolved address (`dip == "a.b.c.d"`, `shExpMatch(dip,
  "a.b.c.*")`, `"a.b.*.*"`, `"a.b.*"`), which can collapse to several
  hundred prefixes; others test the name (`shExpMatch(host, "exact")`,
  `shExpMatch(host, "*.suffix")`, `dnsDomainIs(host, ".suffix")`).
- `DIRECT` usually means that the destination must be reached from the
  network itself, often because the destination admits only the
  network's source addresses. Many such names resolve to private
  addresses.
- The operator wants PAC `DIRECT` to leave through the gateway's
  interfaces on the network and PAC `PROXY x` to go to the matching
  upstream. The PAC's final `PROXY` maps to `proxy.default`:
  `upstream:<name>` reproduces it, and an operator may choose another
  default.

Two gaps remain that configuration cannot close:

1. **Resolved-address conditions.** `cidrs` match only IP-literal targets
   ([0002 D4][d2-4]). A name whose resolved address is in the PAC's
   address list matches no rule and falls to `proxy.default`. When that
   default leaves outside the network's position, destinations that admit
   only the network's source addresses refuse the name. At the edge the
   same name misses the edge's rule and leaves from the edge's site.
2. **Remote private reach.** From the edge, `DIRECT` names that resolve to
   private addresses get `502 destination_ip_prohibited` at the gateway,
   because remote clients never reach private addresses
   ([0003 D10][d3-10], [D11][d3-11]), even with `allow_direct` and the
   rule's `allow_private`.

A third gap appeared while designing these: with an interface list in
force, private addresses are dialed unbound through system routing
([0008 D7][d8-7]). On a gateway whose primary interface, the one that
carries its default route, is on another network than the rule's
interfaces, a private destination without a more specific route follows
the primary interface's default route, outside the network's position.
Other private destinations may have a more specific route, through one
of the rule's interfaces or through another interface such as a VPN's,
or be on-link in one of the gateway's subnets. D6 binds only the
destinations without a more specific route to the rule's interfaces and
leaves the others to system routing.

The target is a faithful equivalent of the operator's intent, not
bit-exact browser emulation. One limit of fidelity is fixed: an address
rule sees only what this instance's resolver returns (D5), while a
browser inside the network resolves with the network's own DNS.

This round of development targets Windows as well as macOS; Windows
support is TASK-0028. The decisions here are
platform-neutral; where one depends on the operating system, it is marked
**OS-specific point OS-n**, states the macOS behavior, and leaves the
Windows behavior to TASK-0028 (summary in [OS-specific points][os]).

### PAC semantics this record relies on

| Function | Behavior | Source |
| --- | --- | --- |
| `dnsResolve(host)` | Returns one address as a string, the first of the host resolver's list, or `null`. Chromium: "dnsResolve() and myIpAddress() are expected to return a single IP address", then `addresses.front()`. Firefox: the first address of the DNS record (`GetNextAddr(0, …)`), with no IPv4 filter in that file. Whether a browser always returns IPv4 is not established here. | Chromium [`proxy_resolver_v8_tracing.cc`][cr-tracing] (`SaveDnsToLocalCache`); Firefox [`ProxyAutoConfig.cpp`][ff-pac] (`ResolveAddress`) |
| `isResolvable(host)` | `dnsResolve(host) != null` | Chromium [`pac_js_library.h`][cr-lib] |
| `shExpMatch(s, p)` | `*` becomes `.*` and `.` is escaped, anchored at both ends, so `*` also matches dots: `"a.b.*"` holds for every dotted quad in `a.b.0.0/16` | Chromium [`pac_js_library.h`][cr-lib] |
| `dnsDomainIs(host, d)` | A plain suffix test with no label boundary: `".suffix"` matches strict subdomains only | Chromium [`pac_js_library.h`][cr-lib] |
| `isInNet(host, …)` | Resolves a name with `dnsResolve` before comparing | Chromium [`pac_js_library.h`][cr-lib] |

Firefox's own `shExpMatch` and `dnsDomainIs` were not read. No decision
below needs more than this table: D4 matches any of the name's addresses
instead of the first, precisely because "first" depends on the resolver.

## Decisions

### D1. Scope and principles

- Two features: an address condition on rules (D2–D5), with an option to
  bind private addresses to a rule's interfaces (D6), and an opt-in for
  remote clients to reach private addresses through rules that name them
  (D7, D8).
- A configuration that uses neither behaves exactly as before: no
  evaluation resolves a name, and every log line, counter, and message
  stays as it is, with these deliberate exceptions:
  - two validator warnings of D11 also apply to existing keys: a `cidrs`
    entry inside an earlier rule's `cidrs` entry, which extends today's
    equality check to containment, and a rule after a rule whose only
    condition is `ports`. Both are warnings, so every valid file stays
    valid. The cap of 20 warnings per rule and key (D11) applies to them
    and to the existing repeat warnings of `hosts`, `domains`, and
    `cidrs`;
  - a remote client's direct dial reads this host's own addresses fresh
    instead of from the 10 s cache (D7). An address the host has just
    gained is refused as `self` at once, and one it has just lost is no
    longer refused as `self`, instead of up to 10 s later; the
    classification of every other address is unchanged. An instance
    whose reads of its own addresses have never succeeded refuses every
    remote direct dial with `502 destination_ip_prohibited`, the detail
    "own addresses unknown", and a new warning at most once a minute,
    instead of classifying without own addresses. The cache, which local
    clients read and remote ones fall back to, keeps the last read that
    found an address: a read that fails or finds none leaves it as it
    is.
- Rules stay first-match in file order ([0002 D4][d2-4]). An address
  condition never makes a request bypass an earlier rule.
- A request is resolved at most once. The address that decided the route
  is the address that is dialed (D5).
- Defaults never carry address flags. Neither `proxy.default` nor
  `proxy.remote.default` can reach private addresses for remote clients.

### D2. Address conditions: `resolved_cidrs`

A new rule key, `resolved_cidrs`, a list of CIDRs.

| Field | Matches | Example |
| --- | --- | --- |
| `resolved_cidrs` | A name whose resolved addresses include one inside a prefix (D4), and an IP-literal target inside a prefix | `["10.20.0.0/16", "203.0.113.0/24"]` |

- It joins the destination condition of [0002 D4][d2-4]: the condition
  holds when any entry of `hosts`, `domains`, `cidrs`, or
  `resolved_cidrs` matches, and a rule matches when the destination and
  the port condition both hold. `cidrs` keeps its meaning: IP literals
  only.
- An IP literal is its own resolved address, as `dnsResolve` returns a
  literal unchanged. So one list holds a PAC's address conditions, and the
  same prefixes need not be repeated in `cidrs`.
- It is allowed with every action:
  - `direct`: the address that matched is dialed (D4).
  - `upstream:<name>`: the route is chosen by a local lookup that the
    upstream route would otherwise never make (D5). The upstream resolves
    again on its own.
  - `block`: names that resolve into a range are refused after one lookup
    and no connection.
- Each rule's prefixes compile, when the policy snapshot is built, into
  sorted, merged, disjoint ranges per address family. Matching one
  address is a binary search, so a list of several hundred prefixes, or
  several thousand within the 256 KiB file limit ([0004 D1][d4-1]),
  costs microseconds per request.

The name says what the key costs: a lookup. A separate key was chosen
over a mode on `cidrs` (see Alternatives).

### D3. The decision lookup

The decision lookup is the one name resolution a request may make while
its rules are evaluated.

- **When.** Lazily, during first-match evaluation, at the first rule that
  has `resolved_cidrs`, whose port condition holds, and whose `hosts` and
  `domains` did not match a name target. Name conditions are tested
  before the address condition, so a rule that matches by name never
  needs a lookup. IP literals need none. The remote port check
  ([0002 D4][d2-4] step 3) runs first, so a remote request to a closed
  port is never resolved.
- **Once per request.** The result, addresses or failure, is kept with the
  request. Every later address rule uses it, and a `direct` route uses it
  for the dial without a second lookup (D5). Each plain-HTTP request on a
  kept-alive client connection is decided on its own and may make its own
  lookup, as each is decided today.
- **Through the `Network` seam.** `Network.LookupNetIP`, as a direct dial
  resolves ([0002 Interfaces][d2-if]), so tests control it with
  `testenv.Net` ([0007 D3][d7-3]).
- **No cache in cuttle.** cuttle keeps no answers between requests; the
  system resolver caches. A cache of its own would need TTLs, which the
  lookup API does not report, would hold stale answers across network
  changes, and would widen the window in which a changed answer is
  ignored. **OS-specific point OS-1:** on macOS, `net.DefaultResolver`
  reaches libSystem's resolver and mDNSResponder, which caches by TTL and
  sends queries through the primary interface ([0008 D13][d8-13]),
  except for domains with their own resolver configuration (OS-11, D5).
  Which API Go uses on Windows, whether its answers are cached, and which
  interface's servers it asks are open questions for TASK-0028.
- **Budget.** The lookup is bounded by `proxy.connect_timeout`, the budget
  that already covers a direct route's lookup and connect
  ([0003 D7][d3-7]):
  - when the route is `direct`, that budget starts with the decision
    lookup and covers the connect that follows, so lookup and connect
    together still end within `proxy.connect_timeout`;
  - when the route is an upstream, the upstream's own `connect_timeout`
    starts after the decision, so the decision lookup adds up to
    `proxy.connect_timeout` before it. The chain budget of
    [0003 D7][d3-7] therefore adds the gateway's `proxy.connect_timeout`
    when an address rule comes before an upstream rule there;
  - a client that leaves cancels the lookup, and the request ends as
    `client_closed`.

  **OS-specific point OS-2:** whether a lookup returns at its deadline. On
  macOS, Go returns at the context deadline and abandons a libSystem call
  still in progress. Windows behavior is open.
- **Failure.** A lookup that fails, or returns no address, makes every
  address condition false. Evaluation continues with the next rule's
  other conditions and with later rules, and the failure is kept:
  - a later `direct` route, rule or default, answers
    `502 dns_error` at once, with no second lookup;
  - a later upstream route forwards the request, and the upstream
    resolves on its own;
  - a later `block` answers `403`.

  The decision log records the failure (D10). **OS-specific point OS-3:**
  failures are classified only by Go's `*net.DNSError` flags
  (`IsNotFound`, `IsTimeout`), as today; whether those flags are set the
  same way on Windows is open.

Relation to the PAC's first line, `if (!isResolvable(host)) return
"DIRECT";`: in a browser, an unresolvable name goes `DIRECT` and fails at
DNS, even when a later `PROXY` condition names it. cuttle does not
reproduce the jump. An unresolvable name continues to the rules below, so
a later upstream rule still forwards it, and a later `direct` route fails
with `502 dns_error` as the browser's direct attempt would. The PAC also
resolves every name at its first line; cuttle resolves only names that
reach an address rule.

### D4. Matching addresses and the dial set

- **Any address.** A name matches when at least one of its addresses, or
  the IPv4 address embedded in an IPv4-mapped or NAT64 (`64:ff9b::/96`)
  address, as classification reads it ([0003 D11][d3-11]), is inside a
  prefix. `dnsResolve` uses the first address of the resolver's list
  (Context), but that order comes from the resolver's sorting rules and
  the network, so "first" would make a decision differ between machines
  and operating systems. "Any" is independent of order and covers the
  PAC's case: when the address that `dnsResolve` returns is in the list,
  any-match holds as well. It differs only when another address of the
  name is in the list and the first is not; then the rule matches where
  the PAC would not, and the dial set below keeps the connection on the
  matched address.
- **Dial set.** When a rule matched through `resolved_cidrs`, its `direct`
  dial uses exactly the matched addresses, in the resolver's order, and
  never the name's other addresses. The match is the operator's statement
  about where the destination is, so the connection goes to an address
  the statement covered, and an authorization that depends on the match
  (D7) cannot spill onto addresses outside it. A `direct` route decided
  any other way, by a name condition, by `cidrs`, or by a default, dials
  every allowed address of the request's one lookup, as today.
- **Address policy still applies.** The [0003 D11][d3-11] classes and
  flags apply to the dial set as to any direct dial:
  - a match does not imply `allow_private` or `allow_loopback`. A name
    resolving to a private address in the rule's prefixes still needs
    `allow_private` on that rule, and one resolving to `loopback` or
    `self` needs `allow_loopback`; `unusable` addresses are always
    refused;
  - a rule that matched but whose matched addresses are all refused
    answers `502 destination_ip_prohibited`. Evaluation never falls
    through to a later rule because an address is refused, so the route
    of a request never depends on the address policy;
  - IP literals keep the literal column of the table: a local client
    reaches a private literal matched by `resolved_cidrs` without a flag.

  Requiring the flag keeps the rule of [research 0002 §7][r2-7]
  mitigation 4 visible: a name that resolves to a private address reaches
  it only through a rule the operator marked. With `resolved_cidrs`, the
  rule names a range rather than names; D8 states what that admits.
- **Order and stagger.** The dial set keeps the RFC 8305 stagger of
  [0003 D11][d3-11]. With an interface list in force, the dial set goes
  through the [0008 D7][d8-7] plan unchanged: `loopback`, `self`, and
  `private` addresses unbound in group 0, `public` addresses bound per
  listed interface, unless the rule sets `bind_private` (D6).
- **The `resolved` field** of the decision log names the first matched
  address in the resolver's order. **OS-specific point OS-4:** that order
  comes from the system resolver's address sorting (RFC 6724 on macOS's
  libSystem); it affects dial order and the logged address, never whether
  a rule matches. Windows sorting is open.

### D5. One lookup per request, across routes and hops

- **Rebinding within a request.** The decision lookup and the dial use one
  answer. For `CONNECT`, the handler passes the request's lookup result
  to the direct dialer. For plain HTTP, the direct transport's dial
  function reads the decision and its lookup result from the request
  context, as it reads the decision today ([0002 Interfaces][d2-if]). A
  rebinding answer cannot slip in between the match and the connection.
- **Pools.** One snapshot no longer decides a host and port one way,
  because answers change. Direct transports are therefore keyed by
  snapshot, client class, list in force, and the rule that decided, or
  the default, and are created when a key is first used. A pooled
  connection is reused only by a request that the same rule decided, so
  a connection opened under a rule with `allow_private`, `bind_private`,
  or `allow_remote_private` never serves a request decided by another
  rule. A request served on a pooled connection makes no dial, and its
  decision lookup only chose the route. A connection pooled under one
  answer may serve a later request of the same rule after the answer
  changed, for up to the transport's 90 s idle timeout; that request's
  own match chose the same rule.
- **Upstream routes resolve locally.** Before this record an upstream
  route made no local lookup ([0003 D11][d3-11]). A name that reaches an
  address rule is now resolved by this instance even when the route that
  follows is an upstream. Privacy consequence: this instance's resolver,
  and the network it queries through, see names that otherwise only the
  upstream would resolve. At an edge machine, the resolver of the edge's
  site sees names bound for the gateway. Mitigations: put name rules
  before address rules, so names that a list names are never resolved;
  `cuttle explain` and Test a URL say when a target needs a lookup (D9).
  Browsers may already resolve such names on the edge machine
  ([0003 D13][d3-13]).
- **Each hop decides with its own answer.** In a chain, the edge's
  lookup only selects the edge's route. The gateway resolves the name
  again with its own resolver and applies its own rules and address
  policy, which are authoritative for what the gateway dials.
- **Resolvers disagree.** The edge's resolver and the gateway's may answer
  differently, for example through split-horizon DNS or a CDN:
  - the edge places the name in range and the gateway does not: the
    gateway's remote default applies, usually `block`, and the client
    gets `502` with `received-status=403`. The failure is visible and
    fails closed;
  - the edge does not place it in range, or cannot resolve it, and the
    gateway would: the name takes the edge's own route, usually direct
    from the edge's site, and a destination that admits only the
    network's source addresses refuses it. List such names in `hosts`
    or `domains` at the edge.

- **Fidelity limit.** An address rule matches only what this instance's
  resolver returns. A browser inside the network evaluates the PAC with
  the network's own DNS; the gateway resolves through its primary
  interface (OS-1), which may be outside the network, and the edge
  through its own site's network. Where the network answers a name
  differently, or alone, an address rule follows the local answer, and a
  name that only the network's own servers know does not resolve at all.
  That is the split-horizon limitation of [0008 D13][d8-13]. A resolver
  that strips private answers, as some home routers do against
  rebinding, makes an address rule for private prefixes never match at
  that hop.
  - Workaround on macOS: a file `/etc/resolver/<domain>` naming the
    network's DNS servers sends that domain's queries to them, or the
    primary service gets those servers as its DNS servers. Both need
    administrator rights and change every application's lookups.
    **OS-specific point OS-11:** per-domain resolver configuration; the
    Windows analogue is the Name Resolution Policy Table (NRPT), open for
    TASK-0028. Per-interface lookups in cuttle remain on the roadmap's
    Later list.
  - The limit is documented only; nothing in this record works around
    it.

### D6. Private addresses under an interface list: `bind_private`

The user decided to build it now (Questions for the user, Q1).

- A new boolean key on `direct` rules with their own `interfaces`,
  default `false`. With `bind_private = true`, cuttle asks the system,
  for each `private` address of the dial set, for the route that an
  unbound dial to it would follow:
  - **Default-routed:** the route is the family's unscoped default route
    (prefix length 0), a gateway route with the default route's own next
    hop, such as a clone of it (below), or no route at all. The address joins the bound groups of the [0008 D7][d8-7] plan
    like a `public` address. Each listed interface's group holds the
    `private` and `public` addresses whose family it is online for, in
    the resolver's order, so the listed interfaces' default routes
    replace the primary interface's. An address with no route would fail
    unbound, so binding it can only help.
  - **A more specific route** with another next hop, of any interface,
    listed or not, including an on-link subnet, an on-link clone, a host
    route, or a VPN's split-tunnel route: the address stays unbound in
    group 0 and follows system routing, as without the key.
  - **The query fails** for any other reason: the address stays unbound
    in group 0, so a failed query never changes how an address is
    reached compared with today.

  **Gateway routes.** A route lookup can return a host route that the
  system cloned from its parent route when a connection last went
  through it, rather than the parent. Such a clone says nothing about
  the parent's prefix, so cuttle classifies every route with a gateway,
  other than the default route itself, by its next hop: one whose
  gateway and interface equal those of the family's unscoped default
  route is default-routed, and any other is specific. This covers a
  clone of the default route, and also a specific route with the
  default's own gateway and interface, whose traffic leaves exactly as
  default-routed traffic does (OI-0006 AF-R1). An on-link clone, which
  has no gateway, stays specific. OS-9 gives the macOS details.

  `loopback` and `self` addresses stay unbound in group 0, because their
  traffic never leaves the machine.
- This reproduces PAC `DIRECT`, which follows the system's routing,
  except that a destination the system would send through the primary
  interface's default route uses the rule's interfaces instead. Specific
  routes keep working: a split-tunnel VPN route through a `utun`
  interface, which no list can name because it has no MAC, gets its
  name at run time, and is never online without a default route
  ([0008 D4][d8-4]), stays in use, and an on-link Wi-Fi destination is
  dialed through the Wi-Fi without a bound Ethernet attempt, so it never
  demotes the Ethernet for every destination ([0008 D9][d8-9]).
- For the default-routed addresses, failover, deadlines, demotion,
  `skipped`, and the no-usable-interface answer apply exactly as to
  public addresses ([0008 D8][d8-8]–[D10][d8-10]). The list both pins and
  restricts: such an address that no listed interface reaches fails, and
  cuttle never falls back to an unbound dial for it.
- Why binding works: a bound socket follows the interface's scoped
  routes, including its scoped default route
  ([research 0003 §1][r3-bind]). A destination of the network that only
  the network's router knows is then reached through it, while an
  unbound dial follows the primary interface's default route.
- **A benefit while a listed interface is down.** The query reads the
  routes in force at dial time. Destinations with specific routes on a
  listed Ethernet (Context) are dialed unbound while the Ethernet is up.
  When it goes down, its routes leave the unscoped table. When a listed
  Wi-Fi on the same network holds only scoped copies of them, the most
  specific unscoped route becomes the primary interface's default, and
  the addresses are bound to the next listed interface, the Wi-Fi, whose
  scoped routes reach them. Without the key they would follow the
  primary interface's default route and fail.
- **Not adopted here: binding the specific route's interface first.**
  When the specific route's interface is listed, binding it first and
  failing over to the rest of the list would add failover for an
  Ethernet whose link is up but whose path is dead. It seemed to need a
  per-address interface order, while the [0008 D7][d8-7] plan orders
  groups by interface for all addresses at once. Design 0012 adopted it
  behind its own key, `failover_private`, with one rotated dial order for
  the whole dial ([0012 D3][d12-3], [D4][d12-4]); a rule with
  `bind_private` alone keeps the placement of this section exactly.
- **Cost.** One route query per private address of a `bind_private`
  dial, a local round trip without network traffic. Answers are not
  cached, because routes change with the interfaces.
- The [0008 D6][d8-6] warning that lists do not apply to private
  addresses is not shown for a rule with `bind_private`. Loopback stays
  on system routing, so such a rule with `allow_loopback`, or whose
  `cidrs` are all non-public and include loopback, gets the warning for
  loopback alone (D11).
- Remote clients with D7 get the same plan.
- **OS-specific point OS-9:** the per-address route query, a new seam
  (`netx.Routes`, Interfaces) that tests replace. On macOS:
  - cuttle sends `RTM_GET` for the address on a routing socket without
    `RTF_IFSCOPE`, the lookup an unbound dial makes, and reads the
    reply's flags, mask, gateway, and `rtm_index`. It keeps replies that
    carry `RTF_IFSCOPE`: a clone of the unscoped default route is scoped
    to the primary interface, so discarding scoped replies would lose
    exactly the case below;
  - every TCP connection through a gateway route leaves a protocol-cloned
    host route with `RTF_GATEWAY`, `RTF_HOST`, and `RTF_WASCLONED`
    (`netstat -rn` lists it with the flags `UGHWIig`, and
    `route -n get` shows it without a mask). The clone stays while
    connections use it and, after the last one, until it expires under
    `net.inet.ip.rtexpire`, which starts at 3600 s and shrinks under
    memory pressure. `RTM_GET` returns that clone instead of the
    default route, so the gateway's own browser, an earlier unbound
    attempt, or another cuttle route would otherwise make a
    default-routed address look specific, intermittently and silently,
    for as long as the clone stays;
  - classification: a reply without `RTF_HOST` whose mask is absent or
    zero is the default route. Any other reply with `RTF_GATEWAY`, a
    gateway clone (`RTF_WASCLONED`) or a specific gateway route, gets a
    second `RTM_GET` for the family's default (`0.0.0.0` or `::` with a
    zero mask), and cuttle compares gateway address, without zone, and
    `rtm_index`. Equal is default-routed; different, or no unscoped
    default, is specific. An IPv6 link-local gateway may come in the
    kernel's embedded-scope form, with the interface index in bytes 2
    and 3 of the address, or with it in `sin6_scope_id`; the comparison
    drops both, since `rtm_index` is compared on its own. A reply with
    `RTF_LLINFO` and no `RTF_GATEWAY` is an on-link clone and specific.
    Every other reply is specific. `ESRCH`, no matching route, is "no
    route"; any other error is a failed query;
  - concurrent queries: the kernel delivers every `RTM_GET` reply to
    every routing socket of its family, those of other queries in the
    process included. Each message therefore carries this process's pid
    and a sequence number unique in the process, and a query takes only
    the reply with both, within its deadline. A full receive buffer
    drops replies without a word, as when the scheduler holds back one
    query's goroutine while the others go on, so a query whose reply has
    not come within 100 ms asks again with a new number; the kernel
    answers `RTM_GET` at once. At most 8 queries are in flight at once,
    which keeps each socket's share of other queries' replies small.
    Canceling a query's context while it holds one of the 8 slots does
    not interrupt its exchange on the routing socket; the slot frees when
    the query returns, at the latest at its 1 s deadline (OI-0006 AL-R1).
    The queries of one dial run one after another, one per private
    address (OI-0006 AL-R3);
  - why a second query rather than a longest match over a `NET_RT_DUMP`
    of the table: the kernel's lookup already applies scoping and
    on-link rules that cuttle would otherwise reimplement, the second
    query costs one more local round trip only for gateway replies, and
    one decoder reads both replies. The [0008 D16][d8-16] parser reads
    only destinations and masks, so the gateway decoding is new code in
    `internal/netx`, beside its own copies of the routing constants.

  On Windows the analogue is `GetBestRoute2` with no interface and no
  source address, which returns the chosen route row. A row whose
  `DestinationPrefix` has prefix length 0 is a default route; every
  other row with a next hop is compared with the default row's
  `NextHop` and `InterfaceIndex`, as on macOS, and every other row is
  specific. The forwarding table there is not expected to hold clones
  of the macOS kind; TASK-0028 confirms this with the other details.
  Until that stage, the Windows route source fails every query with
  `netx.ErrRoutesUnsupported`, which, unlike any other failed query,
  places the address in the bound groups, where the Windows bind stub
  fails the dial, so a `bind_private` address is never dialed unbound
  there ([0011 D2](0011-windows-platform.md#d2-platform-seams-and-their-tests)).
  **OS-specific point OS-10:** the
  plan also depends on the online state and change notices of
  [0008 D4][d8-4] and [D5][d8-5], which use Darwin's interface table,
  routing socket, and kernel event socket; their Windows counterparts are
  open for TASK-0028.
- **OS-specific point OS-5:** binding semantics. On macOS, `IP_BOUND_IF`
  and `IPV6_BOUND_IF` restrict the socket to the interface's scoped
  routes, and a bound socket ignores routes through a VPN's `utun`
  interface ([0008 D7][d8-7]); the route query keeps such addresses
  unbound. Which Windows mechanism binds a socket and how it interacts
  with routes and VPN adapters is open. **OS-specific
  point OS-6:** the failover errors of [0008 D8][d8-8] are Darwin errno
  values; their Windows equivalents are open. **OS-specific point
  OS-7:** a bound dial to a private address is a local-network
  connection; under macOS local network privacy a denial ends the dial
  without failover ([OI-0007][oi-7]). Whether Windows has an equivalent
  gate is open.
- Upstreams: an upstream on a private address stays unbound
  ([0008 D11][d8-11]) unless it sets `bind_private` with its own list,
  which places its private addresses as this section does, and
  `failover_private` with it ([0012 D2][d12-2]).

### D7. Remote private reach: `allow_remote_private`

- A new boolean key on `direct` rules, default `false`. With it, a remote
  client whose request this rule decided may reach `private` addresses,
  by name and as IP literals, subject to every condition below. There is
  no global switch beyond the existing `proxy.remote.allow_direct`, which
  already gates every remote `direct` route and turns all of this off at
  once.
- Validation errors ([0004 D4][d4-4], D11):
  - on a rule whose action is not `direct`;
  - without `allow_private` on the same rule, so remote reach never
    exceeds local reach;
  - on a rule with no destination condition other than `ports`, which
    would grant private reach to every destination on those ports;
  - with a prefix in `cidrs` or `resolved_cidrs` wider than the widest
    private range of its family, `/8` for IPv4 or `/7` for IPv6, such as
    `0.0.0.0/0`, `0.0.0.0/1`, `10.0.0.0/7`, or `::/0`. Such a prefix is a
    catch-all by address. `10.0.0.0/8` and `fc00::/7` are allowed. A
    prefix that overlaps the NAT64 prefix `64:ff9b::/96` is judged by the
    IPv4 width it embeds, its length minus 96, because matching reads the
    embedded address (D4): `64:ff9b::a00:0/104` embeds `10.0.0.0/8` and
    is allowed, while `64:ff9b::/96`, which embeds every IPv4 address,
    and any shorter prefix that contains it are refused.
- Validation warning: the key on a rule while `proxy.remote.allow_direct`
  is false, "no effect while `proxy.remote.allow_direct` is false". It
  is a warning, not an error, so that turning `allow_direct` off always
  validates, reloads, and revokes every remote direct route at once,
  whatever the rules say.
- What a remote client reaches through a `direct` rule, with
  `allow_direct`:

  | Class | Rule without the key | Rule with `allow_remote_private` |
  | --- | --- | --- |
  | `unusable` | Refused | Refused |
  | `loopback` | Refused | Refused |
  | `self` | Refused | Refused |
  | `private` | Refused | Allowed, except an address inside `proxy.remote.sources` |
  | `public` | Allowed | Allowed |

  This host's own addresses are read fresh for every remote direct dial
  (below). The sources exception applies to `private` addresses only;
  `public` addresses inside `proxy.remote.sources` stay reachable as
  today.

- **Names and literals alike.** For remote clients, a private name and a
  private literal both need the flagged rule to match: a name through
  `hosts`, `domains`, or `resolved_cidrs`, and a literal through `cidrs`
  or `resolved_cidrs`. The local exception for typed literals
  ([0003 D11][d3-11]) rests on the local user typing the address; the
  gateway cannot tell a typed address from one that web content on the
  edge machine produced, and a remote client needs no more reach than
  its rules name.
- **Dial set.** A match through `resolved_cidrs` dials only the matched
  addresses (D4), so private reach never extends to a name's other
  addresses. A match through `hosts` or `domains` admits every private
  address that name resolves to, inside the rule's prefixes or not,
  because the operator named the name and the network's own names
  resolve to private hosts outside any listed prefix. D8 states what
  that admits for names under a listed domain that third parties
  control.
- **No private path to the sources.** `allow_remote_private` never
  admits a `private` address inside `proxy.remote.sources`, so the key
  gives a remote client no path to its own or another admitted source's
  private address, such as the edge machine's link address. The check
  reads the address as classification does, `Embedded(a)`, so an
  IPv4-mapped or NAT64 form of a source address is refused as well, and
  it costs one prefix test per address. It does not cover a public
  source address, which a remote client with `allow_direct` reaches as
  today, nor private hosts outside the sources; D11 warns when a flagged
  rule's prefix overlaps `proxy.remote.sources`.
- **Fresh `self`.** For every direct dial of a remote client, cuttle
  reads this host's addresses again instead of using the list cached for
  up to 10 s ([0003 D11][d3-11]), whatever class the address would
  otherwise have. An address the gateway machine just gained, such as a
  new DHCP lease on any interface, is then classified `self` and refused
  at once. The read is one system call per remote direct dial. A read
  that fails, or returns no address, falls back to the cached list,
  which holds the last successful read; when that is empty too, because
  no read has ever succeeded, the dial is refused with
  `502 destination_ip_prohibited` and the detail "own addresses unknown",
  and a warning is logged at most once a minute. The classification never
  runs with an empty list of own addresses for a remote client.
  **OS-specific point OS-8:** own addresses come from
  `net.InterfaceAddrs`, a portable API (`getifaddrs` on macOS). On macOS
  the [0008 D5][d8-5] monitor also
  invalidates the cache on change notices; the fresh read makes this
  check independent of the monitor. Whether `net.InterfaceAddrs` lists
  every own address on Windows, including virtual adapters and temporary
  IPv6 addresses, and how Windows notifies changes, is open.
- Plans: a remote request through such a rule can now have group 0
  ([0008 D7][d8-7]) with its private addresses unbound; with
  `bind_private`, the private addresses that only a default route covers
  are bound instead (D6).
- The `details` of a remote refusal stay as today: the refused classes,
  and no interface names ([0008 D10][d8-10]). The one exception is the
  refusal of an instance whose own addresses are unknown (above), whose
  detail is "own addresses unknown".

### D8. Threat model, and the revised rationale of 0003 D10 and D11

[0003 D10][d3-10] gave the reason for refusing private addresses to
remote clients: a remote `direct` route would give the edge side the
gateway machine's network position, including its loopback admin UI and
other local services. This record keeps the refusal as the default and
grants that position only for destinations a rule names and marks. The
operator who writes the configuration is trusted
([AGENTS.md](../../AGENTS.md)). The concerns are web content in browsers
on admitted sources, other devices behind an admitted source, and other
users and services on both machines.

What changes, for every client of every admitted source and every web
page in those clients' browsers:

- **The network's private hosts inside the marked prefixes or names
  become reachable**, through the rule's interfaces when the rule says
  so. This is the purpose. A browser behind the chain never sees the
  address, so its own local-network protections, such as Chrome's Local
  Network Access prompt, do not apply ([0003 D11][d3-11]).
- **Blind requests need no rebinding.** A page reaches hosts inside the
  marked prefixes by IP literal over plain HTTP, such as
  `http://10.20.0.5/`, which the flagged rule matches through `cidrs` or
  `resolved_cidrs`, and the rule's named hosts by name over HTTP and
  HTTPS, such as `https://wiki.internal.example/`. The browser sends the
  request, for a named HTTPS host with the cookies that its SameSite
  rules allow, but the page cannot read the response. An HTTPS request to
  a literal fails at the browser's certificate check before anything is
  sent, whatever the rule's ports, unless the host's certificate names
  that address.
- **DNS rebinding into the marked prefixes.** A page under a name its
  author controls can make that name resolve into a marked prefix at
  both the edge's and the gateway's resolvers. Each hop decides and
  dials with one answer per request (D5), which closes the window
  between check and connect but not rebinding between requests. Over
  plain HTTP the page can then read responses under its own origin from
  hosts that ignore the `Host` name; over HTTPS the target's certificate
  does not match the page's name, so the browser refuses the connection
  and nothing is sent or read.
- **DNS rebinding under a listed domain.** A name matched by `hosts` or
  `domains` admits every private address it resolves to (D7), not only
  addresses inside the rule's prefixes. When a listed domain delegates
  names to third parties, such as a SaaS provider's tenant names or a
  CDN's customer names, a page whose author controls one such name can
  make it resolve to any private address the gateway routes to, and then
  send blind requests to it or, over plain HTTP, read responses from it,
  as above. The network's own domains, whose names only the network
  assigns, do not give a page such a name. D13 therefore keeps
  third-party SaaS and CDN suffixes in a rule without
  `allow_remote_private`.
- **What narrows it.** `ports = [443]` on the flagged rule stops the
  plain-HTTP reads and every blind plain-HTTP request, those to literals
  included, but not blind requests to named HTTPS hosts. Listing names
  instead of prefixes removes the literal and prefix cases for the
  hosts that matter. The same exposure applies to local clients of the
  gateway through a rule with `allow_private`, by `resolved_cidrs` and by
  names. The user decides whether to accept it (Q2).
- **The gateway machine's own services stay out of reach.** Loopback
  services, the admin listener among them, are `loopback`. Services on
  the machine's own addresses, its network, uplink, and private-link
  addresses included, are `self`, read fresh for this check (D7).
  `unusable` stays refused.
- **The private link.** The gateway's own link address is `self`. The
  edge's private addresses are in `proxy.remote.sources`, which the flag
  never admits (D7). Other hosts on the link, such as the edge-side
  router in the routed case of [0003 D13][d3-13], are reachable only
  when a marked prefix covers them; the validator warns when a marked
  prefix contains one of this instance's non-loopback listener
  addresses, which usually means it
  covers the link (D11).
- **The gateway machine's LAN** is reachable inside the marked prefixes,
  including virtual-machine bridges and overlay ranges such as
  `100.64.0.0/10` if a prefix covers them. The operator keeps prefixes to
  the network's own ranges.
- **The private egress proxy** is reachable only on the remote ports,
  `[80, 443]` by default, so a proxy port such as 8080 stays closed to
  remote clients.

What `proxy.remote.sources` buys: only the listed peer addresses reach the
gateway at all, and other devices on the link or the network's LAN cannot
use it ([0003 D10][d3-10]). It is a network allowlist, not
authentication. Under NAT ([0003 D13][d3-13]) every device behind the
NAT shares the admitted source and gets the same reach. A relay that
connects from loopback still turns its clients into local clients, which
remains unsupported.

Revised text for [0003 D10][d3-10], applied on landing: "A remote `direct`
route gives the edge side the gateway machine's network position. Remote
clients therefore reach only `public` addresses, unless a `direct` rule
that names its destinations sets `allow_remote_private`
([0010 D7][d10-7]); `loopback`, `self`, `unusable`, and the private
addresses of the remote sources stay refused, so the gateway machine's own
services are never reachable." The sentence of [0003 D11][d3-11] "Remote
clients cannot reach `loopback`, `self`, or `private` addresses at all"
becomes "Remote clients cannot reach `loopback` or `self` addresses at
all, and reach `private` addresses only as [0010 D7][d10-7] allows."

### D9. Explain and Test a URL

`config.Explain` ([0009 D8][d9-8]) takes the target's addresses as an
optional input, and never resolves a name itself.

- **Without addresses**, for a name whose evaluation reaches an address
  rule, the explanation names the first rule that needs a lookup and
  gives the decision that applies when no address matches, which equals
  the decision after a failed lookup. It says that the result depends on
  the addresses.
- **With addresses**, given by the operator or looked up, it decides as
  the proxy would and names the matched address and prefix, and for a
  direct route the dial set and the address verdict for each address of
  it, by class. `self` stays unknown to a check that reads only the file
  ([0009 D8][d9-8]). For a `bind_private` rule it says that private
  addresses are bound only when a default route alone covers them or no
  route does (`RouteDefault` or `RouteNone`, D6): the route is known only
  at dial time, so neither `cuttle explain` nor Test a URL queries it.
  The same line applies to an upstream with `bind_private`, and with
  `failover_private` it adds the private addresses whose route goes
  through a listed interface, that interface first; the line names no
  key, so it stays as below for a rule with `bind_private` alone, and
  the action line lists `failover_private` among a rule's flags
  ([0012 D10][d12-10], OI-0006 AV-R3).
- **`cuttle explain`** ([0006 D3][d6-3]) gains `--address IP`, repeatable,
  which supplies addresses without DNS, and `--resolve`, which makes one
  lookup through the system resolver, the same `Network` that
  `cuttle serve` uses, and never connects. The two are exclusive, and
  either with an IP-literal target is a usage error (exit status 2).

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
  action      direct (allow_private, bind_private)
  interfaces  office-eth, office-wifi (rule pac-direct); public addresses, and private ones that only a default route or no route covers
  address     dial 10.20.0.5: allowed, private address
  ```

- **Test a URL** ([0009 D3.3][d9-33], [D3.4][d9-34]) shows the same
  lines. A "Resolves to" field supplies addresses on the page's `GET`
  without DNS. A "Look up" button posts the form with the session's CSRF
  token, and the running instance makes one lookup through its own
  `Network`, bounded by `proxy.connect_timeout`, and renders the
  addresses with the matched one marked. A `GET` never resolves. The
  lookup is the operator's own action and sends no request of cuttle's
  own to any proxy ([0003 D5][d3-5]). It is not a decision: it neither
  counts in `decision_lookups_total` nor writes a decision line or any
  other log line, and `cuttle explain --resolve` likewise.

### D10. Decision log, counters, and statistics

- **Decision log** ([0002 D8][d2-8]): two fields follow `skipped` and
  precede `outcome`, both absent when they do not apply, so lines of
  configurations without address rules do not change:
  - `lookup` is present when the decision made a lookup: `ok`,
    `not_found`, `no_address`, `timeout`, `error`, or `canceled`;
  - `resolved` is present when the rule matched through
    `resolved_cidrs`: the first matched address (D4).

  ```text
  time=2026-11-27T01:01:02.345Z level=INFO msg=decision id=7c01
  client=10.8.0.2:50511 source=remote kind=connect
  target=app.example.net:443 rule=pac-direct action=direct upstream=
  interface=office-eth lookup=ok resolved=10.20.0.5 outcome=ok status=200
  up=5321 down=88410 dur=1.402s
  ```

  The line is wrapped here for width. A lookup that failed and was
  followed by a successful upstream route logs `lookup=not_found` with
  outcome `ok`. The log never holds the name's other addresses;
  `cuttle explain --resolve` shows them.
- **Counter** ([0002 D7][d2-7]): `decision_lookups_total`, label
  `result` with the `lookup` values above. It shows how often decisions
  resolve, which the operator weighs against rule order. It counts
  decision lookups only, never the lookups of Test a URL or
  `cuttle explain --resolve` (D9), nor a direct dial's own lookup when no
  address rule was reached.
- **Statistics** ([0005](0005-statistics-and-admin.md)) do not change.
  The rule name already shows which rule decided, and addresses are
  neither stored nor used as keys, which keeps the tables bounded and
  the stored data to names.
- `cuttle status` shows the new counter with the others; nothing else in
  status changes.

### D11. Validation

Added to [0004 D4][d4-4]. Messages show prefixes as written, as other
messages do.

Errors:

- `resolved_cidrs` takes the `cidrs` errors: an invalid CIDR, host bits
  set, an IPv4-mapped prefix, and an empty list `[]`.
- A rule with none of `hosts`, `domains`, `cidrs`, `resolved_cidrs`, or
  `ports` stays an error; `resolved_cidrs` alone is a destination
  condition.
- `bind_private` on a rule whose action is not `direct`, or on a rule
  without its own `interfaces`. On Windows, which has no interface
  selection, `bind_private` is an error whatever its value, with the one
  message of
  [0011 D9](0011-windows-platform.md#d9-interface-selection-unavailable-and-platform-wording)
  and no other check (M5.4, TASK-0036); `resolved_cidrs` and
  `allow_remote_private` are portable. `failover_private = true` without
  a valid `bind_private = true` in the same table is an error of its own
  ([0012 D11][d12-11]).
- The `allow_remote_private` errors of D7.

Warnings:

- **Containment within a rule:** a `resolved_cidrs` entry equal to or
  inside another entry of the same list, and a `cidrs` entry inside a
  `resolved_cidrs` entry of the same rule, change nothing:
  `rule[4].resolved_cidrs[17] (line 210): "10.20.3.0/24" is inside
  "10.20.0.0/16" of this rule, so it changes nothing`.
- **Shadowing by an earlier rule** whose port condition covers the later
  rule's ports, extending today's repeat warning from equality to
  containment: a `resolved_cidrs` entry inside an earlier rule's
  `resolved_cidrs` entry can never match by address, and a `cidrs` entry
  inside an earlier rule's `cidrs` or `resolved_cidrs` entry can never
  match. The `cidrs`-inside-`cidrs` case also applies to configurations
  without the new keys, deliberately (D1).
- **A rule that can never be reached:** an earlier rule with no
  destination condition other than `ports` that cover this rule's ports
  matches every destination first. This applies to every rule, also in
  configurations without the new keys, deliberately (D1).
- **Entries the dial refuses:** on a `direct` rule, a `resolved_cidrs`
  entry entirely `unusable` ("names that resolve there are always
  refused"); entirely `private` without `allow_private`, or `loopback`
  without `allow_loopback` ("names that resolve there are refused for
  this rule; IP literals in it are dialed" where the literal column
  allows them).
- **A catch-all by address:** `0.0.0.0/0`, `::/0`, or `64:ff9b::/96`,
  which embeds every IPv4 address, in `resolved_cidrs`: every request
  that reaches the rule is looked up, and every name that resolves
  matches.
- **No effect:** `allow_remote_private` while `proxy.remote.allow_direct`
  is false (D7).
- **Remote reach near this instance:** on a rule with
  `allow_remote_private`, a prefix that contains one of this instance's
  non-loopback listener addresses, which usually means it covers the
  private link, and a prefix that overlaps `proxy.remote.sources`, whose
  private addresses the key never admits while other hosts in the
  overlap stay reachable (D7). Both compare `Embedded(a)` forms.
- **Count.** Containment and shadowing warnings are capped at 20 per rule
  and key, followed by one line `… and N more`, so a pasted list does not
  flood `cuttle check`.
- The [0008 D6][d8-6] warning about a rule with `interfaces` and
  `allow_private` is not shown when the rule sets `bind_private`. Such a
  rule with `allow_loopback`, or whose `cidrs` are all non-public and
  include a loopback prefix, gets `rule[N].interfaces: does not apply to
  loopback addresses, which are dialed through system routing` instead.

No warning for large lists: matching is a binary search (D2), the file
limit bounds the size, and the admin input handles long lists (D12).

### D12. Admin UI

Changes to [0009][d9]. Each key's admin part ships in the stage that adds
the key (Implementation split).

- **Field catalogue** ([0009 D4][d9-4]): `resolved_cidrs` is a list input
  in the rule editor's Match group, after CIDRs; an emptied list unsets.
  `allow_remote_private` and `bind_private` are checkboxes among the
  Direct options; unset is `false`, and a cleared checkbox unsets.
  `TestFormCoverage` covers the three keys.
- **Rule editor** ([0009 D3.4][d9-34]):
  - "Resolved CIDRs" with the hint "Names whose looked-up addresses fall
    in these prefixes, and IP literals in them. A request that reaches
    this rule is looked up once";
  - "Bind private addresses to these interfaces" (`bind_private`),
    enabled only with "Only these interfaces": it sits in the list
    editor's body, which shows only with that choice, and only that
    choice saves it, so "Use the default list" or another action drops
    the key with the list. Its hint ends "List only interfaces of the
    network that holds these addresses", and beside it "Fail over
    private addresses routed through these interfaces"
    (`failover_private`) is enabled only while it is checked
    ([0012 D12][d12-12]);
  - "Let remote clients reach private addresses through this rule"
    (`allow_remote_private`), always editable, so a set key can always be
    cleared. The live check shows the validator's messages in place: the
    error without `allow_private`, and the warning "no effect while
    `proxy.remote.allow_direct` is false". Its hint says that every page
    in a remote client's browser can reach the rule's names and prefixes,
    including any private address a name under a listed domain resolves
    to (D8).
- **Remote clients page** ([0009 D3.7][d9-37]): turning
  `allow_direct` off always saves; the review lists the D7 warning for
  each flagged rule.
- **Long lists.** A list input with more than 50 entries shows the count
  and its first entries, and edits as the text area, with no chips, so a
  list of several hundred entries stays responsive. Pasting splits as
  today ([0009 D5][d9-5]).
- **Rules chain** ([0009 D3.3][d9-33]): resolved prefixes show as chips
  marked "resolves to", after CIDRs, with "+N more"; the filter searches
  them; the flags gain "remote private" and "bind private" badges, and
  "failover private" ([0012 D12][d12-12]).
- **Test a URL**: D9.
- **Canonical form** ([0009 D6][d9-6]): rule keys in the order `name`,
  `note`, `hosts`, `domains`, `cidrs`, `resolved_cidrs`, `ports`,
  `action`, `allow_loopback`, `allow_private`, `allow_remote_private`,
  `interfaces`, `bind_private`, and `failover_private`
  ([0012 D12][d12-12]). The change summary counts entries as for
  other lists, as in `resolved_cidrs +600`.

### D13. Writing a PAC as rules, and example configurations

How each construct of a PAC like the one in Context maps:

| PAC construct | cuttle |
| --- | --- |
| `shExpMatch(host, "exact")` | `hosts = ["exact"]` |
| `shExpMatch(host, "*.suffix")`, `dnsDomainIs(host, ".suffix")` | `domains = ["suffix"]`, which also matches `suffix` itself; the PAC does not |
| `dnsDomainIs(host, "suffix")` without the dot | No exact form: the PAC's plain suffix test also matches `badsuffix`; `domains` matches on label boundaries |
| `dip == "a.b.c.d"` | `resolved_cidrs`, `"a.b.c.d/32"` |
| `shExpMatch(dip, "a.b.c.*")` | `"a.b.c.0/24"` |
| `shExpMatch(dip, "a.b.*.*")`, `shExpMatch(dip, "a.b.*")` | `"a.b.0.0/16"` |
| A glob that ends inside an octet, such as `shExpMatch(dip, "10.1.2*")` | Several prefixes, because `*` also matches digits: the third octet is 2, 20–29, or 200–255, so `"10.1.2.0/24"`, `"10.1.20.0/22"`, `"10.1.24.0/22"`, `"10.1.28.0/23"`, `"10.1.200.0/21"`, `"10.1.208.0/20"`, and `"10.1.224.0/19"`; `?` likewise stands for one character, a digit or a dot |
| `isInNet(host, "a.b.0.0", "255.255.0.0")`, `isInNet(dip, …)` | `"a.b.0.0/16"`; `isInNet` resolves the name |
| `if (!isResolvable(host)) return "DIRECT";` | Not reproduced; D3 |
| `myIpAddress()` | Not represented. On a gateway its value is a fact of the deployment; evaluate it when writing the rules |
| `return "PROXY a:p"` | A rule `action = "upstream:<name>"` |
| `return "DIRECT"` | A `direct` rule with the gateway's interfaces on the network |
| The final `return "PROXY …"` | `proxy.default`: `upstream:<name>` reproduces it; an operator may choose another default |

Order. The PAC's first true condition wins. Merging all `DIRECT`
conditions into one rule after the upstream rules is faithful when no
`PROXY` condition overlaps an earlier `DIRECT` condition; where one does,
the overlapping `DIRECT` entries go into a rule before that upstream rule.
The shadowing warnings of D11 show overlaps that the merge creates.

Third-party suffixes. A PAC's `DIRECT` names often include the suffixes
of third-party SaaS and CDN providers whose names third parties assign,
such as tenant names. Keep those in a rule of their own without
`allow_remote_private`, and without `allow_private` unless they resolve
to private addresses, and place it before the rule with the network's
own names and prefixes, so that such a name never reaches that rule's
address condition. Then no page in a remote client's browser can rebind
a name it controls to an arbitrary private address through the gateway
(D8).

Gateway, with placeholders: documentation MACs, reserved names, private
ranges, and documentation prefixes standing in for the network's own.

```toml
name = "cuttle-gateway"

[proxy]
listen = ["127.0.0.1:3128", "10.8.0.6:3128"]
default = "direct"              # the operator's choice (table above)
interfaces = ["uplink"]         # the primary interface

[proxy.remote]
sources = ["10.8.0.2/32", "192.168.1.20/32"]  # the edge's two addresses
allow_direct = true
# default stays "block": remote requests that no rule names are refused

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
address = "10.30.0.10:8080"     # egress proxy on a private address
disclosure = "none"

[[upstream]]
name = "egress-b"
address = "203.0.113.20:3128"   # second egress proxy, public address
disclosure = "none"

[[rule]]
name = "loopback"
hosts = ["localhost"]
cidrs = ["127.0.0.0/8", "::1/128"]
action = "direct"
allow_loopback = true

[[rule]]
name = "pac-proxy-a"            # one rule per PAC PROXY target and position
domains = ["partner.example"]
action = "upstream:egress"

[[rule]]
name = "pac-proxy-b"
hosts = ["files.example.org"]
action = "upstream:egress-b"

[[rule]]
name = "pac-direct-saas"        # third-party suffixes: no private reach
domains = ["saas.example.net"]
action = "direct"
interfaces = ["office-eth", "office-wifi"]

[[rule]]
name = "pac-direct"             # the network's own names and prefixes
hosts = ["app.example.com"]                       # the PAC's exact names
domains = ["internal.example", "services.example"]
resolved_cidrs = [                                # several hundred prefixes
  "10.20.0.0/16",
  "172.16.4.0/24",
  "198.51.100.0/24",
]
action = "direct"
interfaces = ["office-eth", "office-wifi"]
allow_private = true
bind_private = true             # D6, stage D (Q1)
allow_remote_private = true     # D7
```

Edge:

```toml
name = "cuttle-edge"

[proxy]
listen = ["127.0.0.1:3128"]
default = "direct"

[[upstream]]
name = "gateway"
address = "10.8.0.6:3128"
disclosure = "via"
response_timeout = "80s"  # gateway's connect + response + 10 s (0003 D7);
                          # add the gateway's proxy.connect_timeout if an
                          # address rule there precedes an upstream rule

[[rule]]
name = "loopback"
hosts = ["localhost"]
cidrs = ["127.0.0.0/8", "::1/128"]
action = "direct"
allow_loopback = true

# Before the restricted rule, so that home names never reach its lookup.
[[rule]]
name = "home-lan"
domains = ["lan", "local", "home.arpa"]
action = "direct"
allow_private = true

[[rule]]
name = "restricted"       # the PAC's names, domains, and prefixes
hosts = ["app.example.com", "files.example.org"]
domains = ["internal.example", "services.example", "partner.example",
           "saas.example.net"]
resolved_cidrs = ["10.20.0.0/16", "172.16.4.0/24", "198.51.100.0/24"]
action = "upstream:gateway"
```

At the edge, names in the lists go to the gateway without a lookup.
Other names are looked up by the edge's resolver once they reach the
`restricted` rule, and those that resolve into a prefix go to the
gateway. Since the edge's default is `direct`, those names would be
resolved there anyway. A home network numbered inside one of the
prefixes needs its own rule before `restricted`, as `home-lan` shows for
names.

## OS-specific points

For the TASK-0028 designer. Each states the macOS behavior this record
relies on; the Windows behavior is open.

| ID | Point | macOS | Windows |
| --- | --- | --- | --- |
| OS-1 | System resolver and its cache, used by the decision lookup (D3) | `net.DefaultResolver` through libSystem and mDNSResponder; cached by TTL; queries through the primary interface's resolver ([0008 D13][d8-13]) | Open: which API Go uses, caching, which interface's servers answer |
| OS-2 | Whether a lookup returns at its context deadline (D3) | Go returns at the deadline and abandons a libSystem call in progress | Open |
| OS-3 | Lookup failure classes from `*net.DNSError` `IsNotFound` and `IsTimeout` (D3, D10) | Set by Go's libSystem path | Open: whether the same flags are set |
| OS-4 | Order of returned addresses, which sets dial order and the logged `resolved` address but never matching (D4) | libSystem sorting (RFC 6724) | Open |
| OS-5 | Binding a socket to an interface, its route scope, and VPN interaction, for `bind_private` (D6) | `IP_BOUND_IF`, `IPV6_BOUND_IF`; scoped routes; `utun` routes ignored by a bound socket, so D6 keeps addresses with such routes unbound | Open |
| OS-6 | Errors that fail over to the next interface (D6, [0008 D8][d8-8]) | Darwin errno values `ENETUNREACH`, `EHOSTUNREACH`, `ENETDOWN`, `EHOSTDOWN`, `EADDRNOTAVAIL`, `ENXIO` | Open |
| OS-7 | A local-network permission gate on private destinations (D6, D7) | Local network privacy; a denial ends the dial ([OI-0007][oi-7]) | Open: whether any equivalent exists |
| OS-8 | Enumerating own addresses for `self`, read fresh for every remote direct dial, and change notices (D7) | `net.InterfaceAddrs` (`getifaddrs`); [0008 D5][d8-5] monitor invalidates the cache | Open: completeness of `net.InterfaceAddrs`, change notification |
| OS-9 | The route an unbound dial to one address would follow, classified as default-routed or specific, for `bind_private` (D6) | `RTM_GET` without `RTF_IFSCOPE`, keeping scoped replies; no mask without `RTF_HOST` is the default route; every other gateway reply, a clone (`RTF_WASCLONED`, `RTF_GATEWAY`) or not, is classified by comparing its gateway, without zone, and `rtm_index` with a second `RTM_GET` for the default; an on-link clone (`RTF_LLINFO`, no gateway) is specific; `ESRCH` is no route | Open: `GetBestRoute2` with no interface and no source; `DestinationPrefix` length 0 is a default route, and other rows with a next hop compare `NextHop` and `InterfaceIndex` with the default row; whether clones can appear is to be confirmed. Until then the route source fails closed with `netx.ErrRoutesUnsupported` |
| OS-10 | Interface online state and change notices that interface lists and D6 rely on ([0008 D4][d8-4], [D5][d8-5]) | Interface table by `ioctl`, routing socket, kernel event socket | Open |
| OS-11 | Per-domain resolver configuration, the workaround for the fidelity limit of D5 | `/etc/resolver/<domain>`, or DNS servers set on the primary service | Open: the Name Resolution Policy Table (NRPT) is the analogue |

Everything else here is portable Go: prefix ranges, matching, NAT64 and
IPv4-mapped handling through `net/netip`, the evaluation order, the dial
set, validation, and the log and counter fields.

## Interfaces

```go
// internal/policy

// Lookup supplies a name target's addresses. Decide calls it at most once,
// and only when evaluation reaches a rule whose address condition needs
// them (D3). The policy package itself still performs no I/O.
type Lookup func() ([]netip.Addr, error)

type Rule struct {
    // ...existing fields...
    Resolved           Ranges // compiled resolved_cidrs; empty when unset
    AllowRemotePrivate bool
    BindPrivate        bool
}

// Ranges is a set of prefixes compiled into sorted, disjoint ranges per
// family. Contains matches an address or its embedded IPv4 address.
type Ranges struct{ /* ... */ }

func CompileRanges(ps []netip.Prefix) Ranges
func (r Ranges) Contains(a netip.Addr) (netip.Prefix, bool)

type Decision struct {
    // ...existing fields...
    AllowRemotePrivate bool
    BindPrivate        bool
    // Looked reports that the decision called Lookup; Addrs and LookupErr
    // hold its result.
    Looked    bool
    Addrs     []netip.Addr
    LookupErr error
    // Matched holds the addresses inside the rule's resolved_cidrs, in
    // the resolver's order, when the rule matched by its address
    // condition; MatchedPrefix is the prefix of the first. A direct dial
    // uses exactly Matched when it is set (D4).
    Matched       []netip.Addr
    MatchedPrefix netip.Prefix
    // LookupAt is the 1-based position of the rule at which Decide called
    // Lookup, or 0.
    LookupAt int
}

// ErrNotResolved is what a Lookup returns when the caller must not
// resolve, as config.Explain without addresses.
var ErrNotResolved = errors.New("policy: not resolved")

func (p *Policy) Decide(t authority.Authority, k Kind, s SourceClass, lookup Lookup) Decision
```

- `Decide` stays deterministic for a given `lookup` result. A nil
  `Lookup` behaves as one that returns `ErrNotResolved`, so callers
  without a resolver never reach the network.
- `netx.Dialer.Dial(ctx, d, started time.Time)`: the budget ends at
  `started` plus `proxy.connect_timeout`, where `started` is the start of
  the decision lookup or, without one, the start of the dial. It dials
  `d.Matched` when set, else `d.Addrs` when `d.Looked` succeeded, answers
  `dns_error` at once when `d.Looked` failed, and otherwise looks up as
  today.
- `netx.Allowed(a, c, literal, d, sources)` gains the D7 row: for a
  remote client, `private` is allowed when `d.AllowRemotePrivate` is set
  and `Embedded(a)` is outside `sources`, `proxy.remote.sources`.
  `netx.ClassAllowed(c, literal, d)` is its class table without the
  sources, for `config.Explain` of a name without addresses. `Decide`
  sets `AllowRemotePrivate` for a remote client's `direct` route only.
  For every direct dial of a remote client, the
  dialer classifies with own addresses read through a new
  `SelfAddrsFresh func() ([]netip.Addr, error)` in `Deps`, which
  bypasses the cache and reports a failed read; an error or an empty
  list falls back to the cached `SelfAddrs`, and an empty cached list
  refuses the dial (D7) and calls the dialer's `SelfUnknown` hook, which
  logs the warning. Local clients keep the cached `SelfAddrs`.
  `proxy.New` fails when `SelfAddrsFresh` is nil, as it does for
  `SelfAddrs`. The system implementation is portable:
  `netx.InterfaceAddrs` returns the cached read, the fresh read, which
  replaces the cache when it succeeds, and the invalidation of
  [0008 D5][d8-5] (OS-8).
- The route seam of D6:

  ```go
  // internal/netx

  // RouteKind classifies the route an unbound dial to one address
  // would follow (design 0010 D6, OS-9). The zero RouteKind is no
  // answer, which leaves the address unbound.
  type RouteKind int

  const (
      RouteDefault  RouteKind = iota + 1 // the default route, or a gateway route with its next hop
      RouteSpecific                      // any other route, an on-link clone included
      RouteNone                          // no route at all
  )

  // RouteInfo is the classified route to one address.
  type RouteInfo struct {
      Kind  RouteKind
      Index int // the route's interface index, for logs and tests
  }

  // Routes answers per-address route queries (design 0010 D6). cmd/cuttle
  // passes the system implementation (OS-9); tests pass a fake.
  type Routes interface {
      Route(ctx context.Context, a netip.Addr) (RouteInfo, error)
  }

  // SystemRoutes is the system implementation: RTM_GET on darwin; on
  // Windows a stub that fails with ErrRoutesUnsupported (0011 D2).
  type SystemRoutes struct{}

  // ErrRoutesUnsupported places the address in the bound groups, unlike
  // any other failed query, so that it is never dialed unbound.
  var ErrRoutesUnsupported = errors.New("route queries are not available on this platform")
  ```

  `proxy.Deps` gains `Routes`. A configuration with `bind_private` and a
  nil `Routes` fails `proxy.New`, and such a reload is refused with the
  cause in `last_reload_error`, as for interface definitions without a
  source ([0008 Interfaces][d8-if]). `iface.PlanAddr` gains the route
  result as `DefaultRouted`, so `BuildPlan` places a private address of
  a `bind_private` rule whose kind is `RouteDefault` or `RouteNone`, or
  whose query failed with `ErrRoutesUnsupported`, in the bound groups
  and never in group 0. The darwin implementation decodes replies with
  a pure function over the reply bytes, in an untagged file, so its
  classification is tested without a socket on every platform (R15).
- Direct transports are keyed by snapshot, class, list in force, and the
  deciding rule's position or the default, and created on first use
  (D5).
- `config.Explain(cfg, target, source, addrs []netip.Addr)`: `nil`
  addresses means not resolved. `Explanation` gains `LookupAt` (the
  1-based position of the first rule that needed a lookup, or 0),
  `Addresses`, `MatchedAddr`, `MatchedPrefix`, and `NoMatch`, the
  decision when no address matches, set when `LookupAt` is set and no
  addresses were given.
- `testenv.Net` gains per-name answer sequences, one answer per call with
  the last repeating, so a test can rebind a name between two lookups
  ([0007 D3][d7-3]). `testenv.Routes` answers route queries from a table
  of prefixes with lengths and interface indexes that a test sets and
  changes, can fail a query, and records each query.

## Failure behavior

- A failed or empty decision lookup makes address conditions false and
  never fails the request by itself (D3). A later `direct` route answers
  `502 dns_error` without a second lookup.
- A matched rule whose dial set the address policy refuses answers
  `502 destination_ip_prohibited` and never falls through (D4).
- A `block` reached after an address rule has made one lookup and no
  connection. Policy failures before any address rule still answer before
  any lookup, which amends [0002 Failure behavior][d2-fail].
- The loop check follows the decision ([0002 D4][d2-4] step 6), so a
  request it refuses may have made one decision lookup first.
- A lookup canceled by the client ends as `client_closed`, with
  `lookup=canceled`.
- An address that `bind_private` binds never falls back to an unbound
  dial; a plan without a usable interface answers [0008 D10][d8-10]. A
  failed route query leaves the address unbound, as without the key,
  except on a platform without route queries, whose
  `ErrRoutesUnsupported` binds it, so that it fails there rather than
  dialing unbound (D6, OS-9).
- A remote client never reaches `loopback`, `self`, `unusable`, or a
  private address inside `proxy.remote.sources`, whatever the rule says
  (D7).

## Acceptance criteria

T1 tests with the mocks and `testenv.Net` of
[0007](0007-test-environment-and-gates.md), unless marked T0 or T2. Test
prefixes: `10.20.0.0/16` (private, in range), `10.21.0.0/16` (private,
outside every prefix), `203.0.113.0/24` (public, in range), and
`198.18.0.0/15` (public, outside every prefix, as in [0008][d8-ac]).
Mutation proofs ([AGENTS.md](../../AGENTS.md) work loop) are required for
R4, R5, G2, G3, and G7, and for the D7 errors in G1, because they are
security-relevant, and for R15, whose failure would be silent. Interface
tests use the `eth-a`, `eth-b`, and `wifi` rows of [0008][d8-ac] and
`testenv.Routes`.

Resolved-address rules:

| ID | Criterion | Check |
| --- | --- | --- |
| R1 | Each D11 error and warning about `resolved_cidrs` has a sample file: each error fails with the documented key path and line, and each warning appears in `cuttle check` output with exit status 0, including containment within a rule, a `cidrs` entry inside the same rule's `resolved_cidrs`, shadowing by an earlier rule with covering ports, a rule after a ports-only rule, an entirely `unusable` entry, a private entry without `allow_private`, `0.0.0.0/0` and `64:ff9b::/96`, and the cap of 20 with `… and N more`; a configuration without the new keys shows the two D1 warnings. The `bind_private` errors and warning change are in R14, and the `allow_remote_private` errors and warnings in G1. | T0 `TestConfigResolvedCIDRs` |
| R2 | Decision table with a counting `Lookup`: a name matched by `hosts` in a rule with `resolved_cidrs` makes no call; a name that passes three address rules makes one call; a rule whose ports exclude the target and a remote request on a closed port make none; an IP literal matches without a call; a name with A `198.18.0.9` and AAAA `2001:db8::5` matches `2001:db8::/32` with `Matched` holding only the AAAA; IPv4-mapped and NAT64 answers match the embedded IPv4 prefix; a failed or empty lookup continues to the next rule with `Looked` and `LookupErr` set. | T0 `TestPolicyResolved` |
| R3 | `Ranges.Contains` agrees with linear `Prefix.Contains` over random prefix sets, nested, overlapping, and adjacent, IPv4 and IPv6, from `/0` to `/32` and `/128`, and returns a containing prefix. | T0 `TestRanges` |
| R4 | A direct `CONNECT` and a plain-HTTP `GET` for a name resolving to `198.18.0.9` and `10.20.0.5`, under a rule with `resolved_cidrs = ["10.20.0.0/16"]` and `allow_private`, record one lookup and one dial, to `10.20.0.5`, and log `lookup=ok resolved=10.20.0.5`. Without `allow_private` they get `502 destination_ip_prohibited` with zero dials and no fall-through to the default. With answer sequences that rebind the name to `127.0.0.1` on the second call, each request records one lookup and dials the first answer. A name resolving only to `198.18.0.9` takes the default. | `TestResolvedDirect` |
| R5 | With NXDOMAIN, an empty answer, and a lookup delayed past `proxy.connect_timeout` (300 ms): a later upstream rule forwards to the recording upstream with zero direct dials; a later direct default answers `502 dns_error` with one lookup in total; a later `block` answers `403`. The delayed case answers within 300 ± 100 ms, and the decision lines log `lookup=not_found`, `no_address`, and `timeout`; `decision_lookups_total` counts each. | `TestResolvedLookupFailure` |
| R6 | With a lookup delayed 200 ms, `proxy.connect_timeout = "500ms"`, and a blackholed matched address, the client gets `504 connection_timeout` after 500 ± 100 ms, so the budget covers lookup and connect. | `TestResolvedBudget` |
| R7 | An upstream rule with `resolved_cidrs`: a name in range reaches the recording upstream with the client's raw target, one local lookup, and zero direct dials; a name matched by an earlier name rule makes no lookup. | `TestResolvedUpstreamRoute` |
| R8 | A plain-HTTP connection pooled under an address rule with `allow_private` is not reused, after the name's answer changes, by a request to the same host and port that the default decides under the same interface list. | `TestResolvedPools` |
| R9 | Under a rule with `interfaces = ["eth-a", "eth-b"]` (cases a–e) or `["eth-a", "wifi"]` (case f): (a) without `bind_private`, a matched private address is dialed unbound and no route query is made; with `bind_private`: (b) an address whose most specific route is the default route is dialed bound to `eth-a`, fails over to `eth-b` on `ENETUNREACH`, and logs `skipped=eth-a:unreachable`; (c) an address with a more specific route through an interface that no definition matches, as a `utun` would be, is dialed unbound with no bound dial; (d) a failed route query gives the same unbound dial; (e) with `eth-a` `link_down` and its specific route withdrawn, so that the query returns the default route, the address is bound to `eth-b` and connects, while with neither interface online it gets `503 no_interface` and no dial; (f) an on-link address whose specific route is through `wifi` is dialed unbound, with no `eth-a` dial, and `interface_state{interface="eth-a",state="demoted"}` stays 0; (g) an address with no route at all (`RouteNone`) is dialed bound to `eth-a` (OI-0006 AF-R8); (h) a route source that fails with `ErrRoutesUnsupported`, as on Windows, binds the address to `eth-a`, and with neither interface online gets `503 no_interface` and no dial. A `self` address stays unbound in every case, with no route query. | `TestBindPrivate`; T0 `TestDialBindPrivate`, `TestBindsPrivate` |
| R10 | `config.Explain` without addresses names the first rule that needs a lookup and the no-match decision; with addresses it names the matched address, prefix, dial set, and verdicts; with an injected lookup it resolves once. The `bind_private` clause moved to R14, which stage D checks (OI-0006 AF-R2). `cuttle explain --address` prints the D9 lines; `--address` or `--resolve` with an IP-literal target, or both together, exit 2. Test a URL renders "Resolves to" results on `GET` with zero lookups, and the "Look up" post resolves once through the instance's `Network`. | T0 `TestExplainResolved`; T1 `TestExplainCommand`, `TestAdminTestURLResolved` |
| R11 | The rule editor round-trips `resolved_cidrs` through review and save in canonical order; a paste of 600 prefixes saves as one list and the input shows its count; the rules chain shows "resolves to" chips; `TestFormCoverage` lists the key. | T0 `TestFormCoverage`; T1 `TestAdminRuleResolved`; T2 `scripts/admin-check` with the W26 flow extended by a pasted prefix list |
| R14 | `bind_private` on a non-`direct` rule and on a rule without its own `interfaces` fail with their key path and line, and the [0008 D6][d8-6] list warning is absent for a rule with `bind_private` and `allow_private` or private `cidrs`, while such a rule with `allow_loopback`, with `cidrs` that are all loopback, or with non-public `cidrs` that include loopback gets the loopback-only warning (D11). `config.Explain` for a `bind_private` rule says that private addresses are bound only when a default route alone covers them or no route does, with no route query (from R10). The rule editor round-trips the key, enabled only with "Only these interfaces" (shown with the list, and dropped with it by "Use the default list" or another action), and the chain shows the "bind private" badge; `TestFormCoverage` lists the key. | T0 `TestConfigBindPrivate`, `TestExplainBindPrivate`, `TestFormCoverage`; T1 `TestAdminBindPrivate`; T2 `scripts/admin-check` (W26 flow) |
| R15 | The darwin reply decoder of OS-9 classifies canned `RTM_GET` replies: the IPv4 and IPv6 default routes, with an absent and with a zero mask, as `RouteDefault`; an on-link clone (`RTF_HOST`, `RTF_LLINFO`, `RTF_WASCLONED`, a link-layer gateway) as `RouteSpecific`; a gateway clone (`RTF_HOST`, `RTF_GATEWAY`, `RTF_WASCLONED`, `RTF_IFSCOPE`, no mask) as `RouteDefault` when the canned default reply has the same gateway and `rtm_index`, and as `RouteSpecific` when either differs or the default query returns `ESRCH`; an IPv6 gateway clone whose link-local gateway is in the kernel's embedded-scope form as `RouteDefault` against a default whose gateway carries the scope in `sin6_scope_id`, and as `RouteSpecific` against another link-local gateway (OI-0006 AF-R7); a network route with a mask as `RouteDefault` through the default's own gateway and interface and as `RouteSpecific` through another (AF-R1), and an on-link subnet as `RouteSpecific`; `ESRCH`, from the write or in the reply, as `RouteNone`; and a truncated reply as an error. The request is an `RTM_GET` without `RTF_IFSCOPE`. On darwin, a real query for `127.0.0.1` returns `RouteSpecific` with `lo0`'s index and sends no packet, and concurrent read-only queries for loopback and documentation addresses, from 32 goroutines, each return the answer that the same address gets alone; a query skips other processes' replies, other queries' replies, and other message types, and asks again when its reply was dropped. | T0 `TestRouteReply`, `TestRouteMsg`, `TestRouteExchange`, `TestRouteConstantsDarwin` (darwin); T1 `TestRoutesSystem`, `TestRoutesSystemConcurrent` (darwin) |
| R16 | A configuration with `bind_private` makes `proxy.New` fail when `Deps.Routes` is nil, and a reload that adds `bind_private` to a proxy built without `Routes` is refused, the running configuration stays, and the cause appears in `last_reload_error`, as [0008 I13][d8-ac] does for interface definitions. | `TestReloadBindPrivate` |
| R12 | Decision lines carry `lookup` and `resolved` between `skipped` and `outcome` only when they apply, and lines of a configuration without address rules are unchanged. | T0 `TestDecisionLogResolved` |
| R13 | Edge (upstream rule with `resolved_cidrs`) → gateway (direct rule with `resolved_cidrs`): a name resolving to `203.0.113.9` at both reaches the origin, with one lookup at each instance. When the gateway's answer is `198.18.0.9`, the gateway answers `403` with rule `remote-default`, and the client gets `502` with `received-status=403`. | `TestChainResolved` |

Remote private reach:

| ID | Criterion | Check |
| --- | --- | --- |
| G1 | Each D7 error has a sample file that fails with its key path and line: a non-`direct` rule, no `allow_private`, a ports-only rule, and `0.0.0.0/0`, `0.0.0.0/1`, `10.0.0.0/7`, `::/6`, `64:ff9b::/96`, and `64:ff9b::/100` (embedding an IPv4 `/4`) in `cidrs` and in `resolved_cidrs`; `10.0.0.0/8`, `fc00::/7`, and `64:ff9b::a00:0/104` pass. The D11 warnings appear with exit status 0: the key while `allow_direct` is false, with the text "no effect while `proxy.remote.allow_direct` is false", a prefix containing a non-loopback listener, and one overlapping `proxy.remote.sources`. | T0 `TestConfigRemotePrivate` |
| G2 | `netx.Allowed` gives the D7 table for remote clients with and without the flag, refuses a private address inside `proxy.remote.sources` also in its IPv4-mapped and NAT64 forms, allows a public address inside the sources as today, and leaves local clients unchanged. | T0 `TestAddressPolicyRemotePrivate` |
| G3 | A remote client with `allow_direct` reaches `10.20.0.5` through a flagged rule by a domain, by `resolved_cidrs`, and as a literal in `cidrs`. It gets `502 destination_ip_prohibited` with zero dials for `10.21.0.5` as a literal outside the rule, for a name resolving to `127.0.0.1`, `192.0.2.50` (`self`), or `169.254.1.1`, for `10.8.0.1` inside `proxy.remote.sources`, through the remote default `direct`, and through a rule with `allow_private` only. With an injected `SelfAddrs` that keeps returning its stale list and a `SelfAddrsFresh` that starts returning `10.20.0.5` and `203.0.113.50`, the next remote requests for `10.20.0.5` through the flagged rule and for the public `203.0.113.50` are refused as `self`. A reload that sets `allow_direct = false` and leaves the flagged rule unchanged succeeds, and the next remote request gets `403` with rule `remote-direct`. A local client's results match [0003 N4][d3-ac]. | `TestRemotePrivateReach` |
| G4 | Edge → gateway with the D13 rules: a name resolving to `10.20.0.5` at both reaches a private-address origin mock; the gateway logs `source=remote`, `rule=pac-direct`, and `resolved=10.20.0.5`. | `TestChainRemotePrivate` |
| G5 | On the operator's machines, with the user: from the edge machine, a PAC-`DIRECT` name that resolves to a private address loads through the chain, and the gateway log names one of the rule's interfaces; a name outside every list and prefix takes the edge's own route. Results go to the [compatibility matrix](../COMPATIBILITY.md) without names or addresses. | T2, manual, with the user |
| G6 | The rule editor round-trips `allow_remote_private`; the live check shows the error without `allow_private` and the warning while `allow_direct` is false; on the Remote clients page, turning `allow_direct` off with a flagged rule saves after a review that lists the warning; the chain shows the "remote private" badge; `TestFormCoverage` lists the key. | T0 `TestFormCoverage`; T1 `TestAdminRemotePrivate`; T2 `scripts/admin-check` |
| G7 | With a `SelfAddrsFresh` that fails or returns no address, a remote request for an address that only the cached `SelfAddrs` lists as own is still refused as `self`; with the cached list empty as well, a remote direct request gets `502 destination_ip_prohibited` with "own addresses unknown", zero dials, and one warning per minute, while local clients are unaffected. | `TestRemoteSelfReadFailure` |

The gates are T0, T1, and T2 (`scripts/admin-check`) for every stage,
because each stage includes the admin part of the key it adds. G5 runs
at the close of the work alongside later work.

## Implementation split

| Stage | Contents | Criteria | Gates |
| --- | --- | --- | --- |
| A | `resolved_cidrs`: schema and its validation, the D1 warnings, `Ranges`, lazy `Decide`, dial set, budget, per-rule transports, log fields, counter, `config.Explain` and `cuttle explain` flags, `testenv.Net` sequences; admin: field, rule editor, long lists, chain chips, Test a URL with "Resolves to" and "Look up" | R1–R8, R10–R13 | T0, T1, T2 |
| C | `allow_remote_private`: validation, the sources refusal, fresh `self` for remote dials with its fallback; admin: checkbox, live messages, badge, the Remote clients review | G1–G4, G6, G7 | T0, T1, T2 |
| D | `bind_private`: validation, the route seam, its darwin implementation and reply decoder, `testenv.Routes`, plan placement, the `Deps.Routes` check; admin: checkbox and badge; after Q1 | R9, R14–R16 | T0, T1, T2 |

The stages keep the letters of iteration 1, to which Q1 refers; the
former admin stage B is folded into the stage of each key.

## Changes to other records

Applied when the change lands, so that accepted records describe landed
behavior:

- **0002:** D4 (evaluation may make one decision lookup; the field table
  and the bullets gain `resolved_cidrs`); D5 (`block` after an address
  rule, and the pool bullet: direct transports per snapshot, client
  class, list in force, and deciding rule, and a pooled connection reused
  only for requests with the same snapshot, class, list, deciding rule,
  host, and port); D7 (`decision_lookups_total`); D8 (`lookup`, `resolved`);
  Interfaces (`Decide` with `Lookup`, the new `Decision` fields); Failure
  behavior; Alternatives ("Matching resolved addresses against `cidrs`"
  is kept as rejected for `cidrs` and points to this record).
- **0003:** D7 chain budget (D3); D10 and D11 revised text (D8), the
  remote column of the D11 table (D7), and D11 step 1 (a decision
  lookup's result is reused); N3 (remote private refusals hold without
  the flag, and "without a lookup or dial" holds for a configuration
  without address rules, while a request decided after an address rule
  makes one decision lookup and no dial); Alternatives.
- **0004:** D3 rule keys `resolved_cidrs`, `allow_remote_private`, and
  `bind_private`; D4 errors and warnings (D11); a release note that older
  binaries refuse the new keys, as for `note`.
- **0006:** D3 `explain --address` and `--resolve` and the `lookup` line;
  D4 the new counter in status.
- **0007:** D3 answer sequences in `testenv.Net`, `testenv.Routes`, and
  the test prefixes above.
- **0008:** D6 (the list warning and `bind_private`); D7 (`bind_private`
  by route query, and remote plans that hold group 0); Interfaces
  (`Routes` in `Deps`, the route result in `PlanAddr`); D12 (transports
  per deciding rule); D15 (field order with `lookup` and `resolved`).
- **0009:** D3.3, D3.4, D4, D6, and D8 as in D9 and D12.
- **GLOSSARY:** "Address condition" (`resolved_cidrs`), "Decision lookup",
  and "Remote private reach".
- **ROADMAP:** the Later item "remote `direct` routes to private ranges by
  explicit rule" is delivered.

## Follow-ups

Out of scope here; the orchestrator decides whether to record them in
[OPEN_ISSUES.md](../OPEN_ISSUES.md):

- A `cuttle` PAC import command that writes rules from a PAC like this
  one, including the order splits of D13.
- A rule condition on the client class, local or remote.
- The warning for an upstream without `interfaces` while
  `proxy.interfaces` is set, which cannot be silenced for an upstream on
  a private literal. Settled by [0012 D11][d12-11]: an upstream at a
  loopback or private literal no longer gets it.
- Interface binding for upstreams on private literals, the upstream
  counterpart of D6. Settled by [0012 D2][d12-2]: `bind_private` on
  upstreams.
- A condition for names that do not resolve, the inverse of
  `isResolvable`, for example to send names that the edge cannot resolve
  to the gateway.
- Per-interface name resolution, already on the roadmap's Later list,
  which a gateway whose primary interface is not the network's needs for
  split-horizon names (D5).
- Binding the interface of a listed specific route first, with failover
  to the rest of the list, for an Ethernet whose link is up but whose
  path is dead (D6, not adopted). Settled by [0012 D3][d12-3]:
  `failover_private`.

## Questions for the user

The user answered both on 2026-11-27: build stage D now (Q1), and
accept the exposure of Q2 with the D13 split of third-party suffixes
and `ports = [443]` where the network's hosts need no plain HTTP. The
questions are kept as asked, with Q1 stated generally.

- **Q1. Build stage D, `bind_private`, now?** On a gateway whose primary
  interface is on another network than the rule's interfaces, each kind
  of route to a private PAC prefix behaves as follows:

  | Route on the gateway | Without D6 | With D6 |
  | --- | --- | --- |
  | A specific route on a listed Ethernet | Through the Ethernet, by system routing | The same while the Ethernet is up; through a listed Wi-Fi while it is down, when the Wi-Fi holds only scoped copies of those routes |
  | On-link through a listed Wi-Fi's own subnet | Through the Wi-Fi | The same, unbound, with no Ethernet attempt or demotion |
  | A specific route through an unlisted interface, such as a VPN's | Through that interface, by system routing | The same, unbound |
  | No specific route | The primary interface's default route, outside the network's position | Bound to the listed interfaces in order |

  Recommendation: build stage D now, because without it the private
  prefixes without a specific route are not reached from the network's
  position.
- **Q2. Accept the exposure of remote private reach?** Through a rule with
  `allow_remote_private`, every web page in a browser on an admitted
  source, and on every device behind it under NAT, can do the following
  through the gateway, and the browser's own local-network prompts do not
  apply behind the proxy (D8):
  - send blind requests, with no rebinding, over plain HTTP to hosts
    inside the rule's prefixes by IP literal, and over HTTP and HTTPS to
    the rule's named hosts by name; for a named HTTPS host the request
    carries the browser's cookies for it as its SameSite rules allow,
    though the page cannot read the response. An HTTPS request to a
    literal fails at the certificate check before anything is sent,
    whatever the ports, unless the host's certificate names that
    address;
  - rebind a name it controls into the rule's prefixes and read plain-HTTP
    responses from hosts there that ignore the `Host` name;
  - when a listed domain lets third parties assign names under it, such
    as a SaaS or CDN suffix, rebind such a name to any private address
    the gateway routes to, inside the prefixes or not, and do both of the
    above against it.

  The same applies to local clients of the gateway through `allow_private`
  rules. `ports = [443]` on the rule stops the plain-HTTP reads and
  every blind plain-HTTP request, those to literals included, but not
  blind requests to named HTTPS hosts. Keeping third-party suffixes in
  a rule without the key, as D13 does, confines the third case to the
  network's own domains. Recommendation: accept, with the D13 split, and with
  `ports = [443]` where the network's hosts need no plain HTTP.

## Consequences

- A gateway reproduces a PAC's `DIRECT` and `PROXY` routing for names and
  addresses with three rule keys, and an edge in front of it follows the
  same lists.
- Names that reach an address rule are resolved by the instance, also on
  upstream routes, which the resolver's network sees (D5).
- The route of a name can change with its DNS answer, within one policy
  snapshot.
- Remote clients can reach the gateway's network position for named
  destinations, and web content in their browsers can as well (D8).
- Decision lines of configurations without address rules do not change.
- Address rules follow the local resolver's answers, not the network's
  own DNS; where the two differ, routing differs from the PAC's (D5).
- A `bind_private` dial makes one local route query per private address
  and follows the routes in force at that moment (D6).

## Alternatives considered

- **A mode on `cidrs`** (`cidrs_match = "resolved"`) or a rule flag that
  makes `cidrs` match names. It changes the meaning of an existing key per
  rule, hides the lookup cost, and makes the admin field mean two things.
- **Resolving every name before evaluation**, as the PAC's first line
  does. It costs a lookup for every request, puts DNS on every upstream
  route, and sends every name to the local resolver.
- **Matching the first address**, as `dnsResolve` does. The order is the
  resolver's, so the decision would differ between machines and systems
  (D4).
- **Requiring every address to match.** A name with one address outside
  the prefixes, such as an IPv6 address for an IPv4-only list, would
  never match.
- **Dialing all addresses after an address match**, as a browser with a
  PAC does. It would extend an address-based authorization to addresses
  the prefixes do not cover (D7).
- **A match that implies `allow_private`.** It would admit rebinding into
  a prefix without a flag that says so.
- **A cache of answers in cuttle.** It needs TTLs that the lookup API
  does not report and duplicates the system resolver's cache (D3).
- **A lookup failure that fails the request.** It would break upstream
  routes for names that the local resolver cannot answer, which is the
  common case at an edge.
- **A global `proxy.remote.allow_private`.** It would open every
  `allow_private` rule to remote clients, including rules meant for the
  gateway machine's own LAN; a per-rule key names each destination.
- **Letting remote clients reach private literals without a rule**, as
  local clients do. The gateway cannot tell a typed literal from one that
  web content produced (D7).
- **Deferring the decision to the gateway**, sending everything not
  matched by name at the edge to the gateway. The gateway would then
  carry the edge's general traffic as well, through its own default
  route.

[cr-lib]: https://github.com/chromium/chromium/blob/main/services/proxy_resolver/pac_js_library.h
[cr-tracing]: https://github.com/chromium/chromium/blob/main/services/proxy_resolver/proxy_resolver_v8_tracing.cc
[d10-7]: 0010-resolved-address-rules-and-remote-private-reach.md#d7-remote-private-reach-allow_remote_private
[d2-4]: 0002-proxy-core-and-routing.md#d4-rules-and-evaluation-order
[d2-7]: 0002-proxy-core-and-routing.md#d7-byte-accounting-and-live-counters
[d2-8]: 0002-proxy-core-and-routing.md#d8-decision-log
[d2-fail]: 0002-proxy-core-and-routing.md#failure-behavior
[d2-if]: 0002-proxy-core-and-routing.md#interfaces
[d3-5]: 0003-upstream-chaining-and-exposure.md#d5-non-disclosure-toward-an-egress-proxy
[d3-7]: 0003-upstream-chaining-and-exposure.md#d7-timeouts
[d3-10]: 0003-upstream-chaining-and-exposure.md#d10-source-classes-and-remote-policy
[d3-11]: 0003-upstream-chaining-and-exposure.md#d11-destination-address-policy-for-direct-routes
[d3-13]: 0003-upstream-chaining-and-exposure.md#d13-edge-gateway-and-egress-deployment
[d3-ac]: 0003-upstream-chaining-and-exposure.md#acceptance-criteria
[d4-1]: 0004-configuration-and-reload.md#d1-file-and-format
[d4-4]: 0004-configuration-and-reload.md#d4-validation
[d6-3]: 0006-packaging-paths-and-lifecycle.md#d3-command-line
[d7-3]: 0007-test-environment-and-gates.md#d3-name-resolution-and-dial-control
[d8-4]: 0008-interface-selection.md#d4-online-state
[d8-5]: 0008-interface-selection.md#d5-reading-state-and-noticing-changes
[d8-6]: 0008-interface-selection.md#d6-interface-lists
[d8-7]: 0008-interface-selection.md#d7-dial-plan
[d8-8]: 0008-interface-selection.md#d8-failover
[d8-9]: 0008-interface-selection.md#d9-demotion
[d8-10]: 0008-interface-selection.md#d10-no-usable-interface
[d8-11]: 0008-interface-selection.md#d11-upstreams
[d8-13]: 0008-interface-selection.md#d13-name-resolution
[d8-16]: 0008-interface-selection.md#d16-dependencies-and-platform-code
[d8-if]: 0008-interface-selection.md#interfaces
[d8-ac]: 0008-interface-selection.md#acceptance-criteria
[d9]: 0009-web-configuration.md
[d9-4]: 0009-web-configuration.md#d4-field-catalogue
[d9-5]: 0009-web-configuration.md#d5-convenience-features
[d9-6]: 0009-web-configuration.md#d6-configuration-model-and-canonical-writer
[d9-8]: 0009-web-configuration.md#d8-test-a-url
[d9-33]: 0009-web-configuration.md#d33-rules
[d9-34]: 0009-web-configuration.md#d34-rule-editor
[d9-37]: 0009-web-configuration.md#d37-proxy-remote-clients-general
[d12-2]: 0012-private-route-failover-and-rechecks.md#d2-bind_private-on-upstreams
[d12-3]: 0012-private-route-failover-and-rechecks.md#d3-placing-private-addresses-by-their-route-failover_private
[d12-4]: 0012-private-route-failover-and-rechecks.md#d4-the-dial-order
[d12-10]: 0012-private-route-failover-and-rechecks.md#d10-observability
[d12-11]: 0012-private-route-failover-and-rechecks.md#d11-validation
[d12-12]: 0012-private-route-failover-and-rechecks.md#d12-admin-ui
[ff-pac]: https://github.com/mozilla/gecko-dev/blob/master/netwerk/base/ProxyAutoConfig.cpp
[oi-7]: ../OPEN_ISSUES.md#oi-0007--local-network-privacy-for-cuttle-under-launchd
[os]: #os-specific-points
[r2-7]: ../research/0002-proxy-chaining-and-interception.md#7-exposure-risks
[r3-bind]: ../research/0003-interface-selection.md#1-binding-a-tcp-connection-to-one-interface
