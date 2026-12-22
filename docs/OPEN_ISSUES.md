# Open issues

Record significant work that carries beyond the three-iteration limit or
blocks a milestone. Give each item an `OI-NNNN` ID, origin, affected milestone,
iterations used, responsible step, status, blocking reason, and next action.
Move resolved items to Closed with their resolving commit or evidence.

## Open

### OI-0001 — Real egress proxy and private link in the example deployment

- Origin: TASK-0001 design, [0003 assumptions][d3-a] A1–A4 and the
  [private-link cases of 0003 D13][d3-13]; research 0002
  [open question 6][r2-oq].
- Affected milestone: M3.3.
- Iterations used: none; recorded in TASK-0001 iteration 1 and revised in
  iteration 2.
- Responsible step: test, run by the user on the gateway and edge machines
  of the example deployment in [0003 D13][d3-13].
- Status: open.
- Blocking reason: Only the user can reach that egress proxy and private
  link, and research was not allowed to contact a real proxy. The user
  requires that requests reach the egress proxy without disclosing an
  intermediary, so the design uses `disclosure = "none"` toward it and
  assumes the proxy accepts such requests with standard header handling.
  It also assumes the re-signed leaves meet Safari's requirements, a
  listener bound to the private-link address survives a link restart, and
  the macOS firewall prompt appears on the first non-loopback bind. Whether
  the edge-side link server routes or masquerades edge LAN traffic is
  unknown.
- Next action: tester — give the user steps to:
  1. Start the gateway instance with the placeholder
     `sources = ["192.0.2.1/32"]`, send one request from the edge machine
     through the edge instance, and read the gateway log's rejected-source
     warning: the edge machine's LAN address means routed, the link
     server's address means NAT. Set `sources` accordingly.
  2. Confirm `disclosure = "none"` against the real egress proxy: load a
     few restricted destinations in Chrome on the gateway machine directly
     through the egress proxy, then from Chrome and curl on the edge
     machine through the edge → gateway chain, and record that each
     succeeds or fails the same way. Before that, point the gateway
     instance's `egress` upstream at a local recording mock once and
     confirm that the recorded requests disclose neither cuttle hop.
  3. Record how the egress proxy refuses a site and its `CONNECT` timeout,
     and run
     `openssl s_client -proxy <egress>:<port> -connect <site>:443 -showcerts`
     to record SAN, EKU, and validity.
  4. Restart the private link under a bound gateway listener and connect
     from the edge machine; note any firewall prompt, also after an
     upgrade.

  The step inputs come from the root `.env` (see
  [`.env.example`](../.env.example)).

### OI-0002 — Safari and CFNetwork behavior unverified

- Origin: research 0002 [open questions 1, 7, and 8][r2-oq];
  [0005 assumption B1][d5-a].
- Affected milestone: M3.2. In M1, Go's server rejects CFNetwork's
  bracketless IPv6 `CONNECT` with `400`, a documented limitation. The
  Safari check decides whether cuttle must accept that form (research open
  question 8).
- Iterations used: none; recorded in TASK-0001 iteration 1.
- Responsible step: test.
- Status: open.
- Blocking reason: Safari checks change the macOS system proxy settings and
  can open windows, which needs user approval.
- Next action: tester — with user approval, run the Safari rows of the
  [0007 D8 M3 matrix][d7-8], recording the IPv6 `CONNECT` spelling, the
  error UI for `403`, `502`, and `504`, for `ws://` both the proxy entry
  Safari uses and whether it sends `CONNECT` to port 80 or an absolute-form
  upgrade, whether Safari bypasses loopback, whether the non-disclosure
  properties hold for Safari, and whether the admin session cookie is kept;
  restore the settings.

### OI-0005 — Private-root trust through the chain

- Origin: research 0002 [open questions 3 and 4][r2-oq]; [0003 D13][d3-13].
- Affected milestones: M3.2 and M3.3.
- Iterations used: none; recorded in TASK-0001 iteration 1.
- Responsible step: test.
- Status: open.
- Blocking reason: Trusting a root in the keychain changes the user's trust
  settings and should happen only in a disposable account or VM, with user
  approval.
- Next action: tester — in a disposable account or VM, mark the mockenv
  inspection root CA "Always Trust", load the chain case in Chrome without
  the SPKI flag and in Safari, and run `/usr/bin/curl` without CA options;
  record the results for the deployment guide.

### OI-0007 — Local network privacy for cuttle under launchd

- Origin: research 0003 [local network privacy][r3-lnp], TASK-0008.
- Affected milestones: M1.5, M3.1, and M3.3.
- Iterations used: none; recorded in TASK-0008.
- Responsible step: research, then design.
- Status: open.
- Blocking reason: macOS 15 and later apply local network privacy to
  outgoing connections toward local network addresses. It covers launchd
  agents, so cuttle under `brew services` may need the user's permission
  before it can reach a LAN destination, such as a private destination
  behind an `allow_private` rule or an egress proxy on the gateway
  machine's LAN. Processes started from Terminal or SSH are exempt, so the
  current tests and manual runs do not show it. A denial fails at once and
  could look like an interface or upstream failure. Design 0008 D8 treats
  `EPERM` and `EACCES` as refusals that never fail over and dials
  loopback, own, and private addresses unbound, so it relies on the denial
  returning such an error for local network addresses only (assumption
  F6). If a denial returns a failover error instead, a LAN numbered with
  public addresses is the unprotected case, and the deployment guide must
  name it.
- Next action: researcher — on the user's machine, run cuttle as a
  LaunchAgent with the user's approval, connect to a LAN address, and
  record whether a prompt appears, the exact errno a denial returns, and
  how approval persists; the M1.5 and M3 designs then name the outcome and
  the deployment guide step.

### OI-0008 — Interface behavior on the user's devices

- Origin: research 0003 [open questions][r3-oq] 1–6 and 9; design 0008
  [assumptions][d8-a] F1–F5, F7, and F8; the review of TASK-0008
  iteration 1 (I-R2, I-R3).
- Affected milestones: M1.5 and M1 close.
- Iterations used: 3 of 3 in TASK-0008, for the design; the check itself
  has not run.
- Responsible step: test, with the user.
- Status: open.
- Blocking reason: the design rests on source reading and on observations
  without phones or USB adapters attached. Whether tethered phones keep
  their MACs and BSD names, what kind and media they report, how fast
  notices arrive, what a phone without cellular data does to a connect,
  and whether a bound flow leaves through a non-primary interface need the
  user's devices and presence. A dead uplink behind the primary interface's
  live link fails names at DNS (`502 dns_error` after up to
  `connect_timeout`) before any interface is chosen, so failover and
  demotion help only IP literals and cached names there; the user accepted
  this as a documented limitation in iteration 2, and per-interface name
  lookups are on the roadmap's Later list.
- Next action: tester — run the [0008 device check][d8-dc] with the user
  after M1.5 is implemented, including the optional dead-uplink step if the
  user can cut the router's uplink, and record the results in the
  compatibility matrix. If phone MACs prove unstable (F2), the identity
  question returns to the user before M1 closes. In steps 8–10, record an
  idle baseline `Ibytes` delta over the same time as the downloads, or use
  a larger download, so background traffic cannot satisfy the byte check
  (K-R5 from the TASK-0008 final re-check).

### OI-0009 — Outside pull requests and the remote scan

- Origin: the post-push scan of `origin` in TASK-0067, 2026-12-15.
- Affected milestone: none; every later push to `origin`.
- Iterations used: none.
- Responsible step: user decision, then infra.
- Status: open for BL-R3 and BM-R1; the scan itself is settled in
  TASK-0068.
- Blocking reason: an outside contributor opened pull request #1 on
  `neutrospec/cuttle` on 2026-12-15. GitHub now serves
  `refs/pull/1/head` and `refs/pull/1/merge`, and keeps such refs after
  a pull request closes, so `scripts/publish-scan` of `origin` reports
  `refs 2 unexpected` and `identities 3 unexpected` (the contributor's
  and GitHub's merge identities) after every push. Contents and
  messages still show only the two matches OI-0004 accepts, so nothing
  of ours leaked; the scan's rule that the remote serves only `HEAD`,
  `main`, and tags no longer fits a public repository that accepts pull
  requests, as 0006 D8 already found for the tap.
- Decision (user, 2026-12-15): the scan keeps scanning the contents
  and messages of `refs/pull/*` but leaves those refs out of the ref
  check and their commits' identities out of the identity check; the
  identities of `main` and the tags must still be exactly the allowed
  set. Pull request #1 was closed the same day with a comment that
  0.6.0 ships the same feature and how to drop a database its branch
  wrote.
- BM-R1 (from the TASK-0068 re-check, minor, design; with BL-R3): the
  counts of messages and identities read `git log --format` output,
  which Git converts out of the encoding a commit's `encoding` header
  names; a crafted pull-only commit with `encoding IBM037` hid a
  planted author and message (`identity text 0`, `messages 0`, exit
  0), and `git fsck --strict` accepts it; on `main` it fails safe as an
  unexpected identity. No ordinary commit produces such an encoding.
  Read raw commit and tag objects with `git cat-file --batch` and match
  their headers, less the allowed identity lines, and their messages
  as stored; that also settles BL-R3.
- BL-R3 (from the TASK-0068 review, minor, pre-existing, design; X-R3
  again): the
  scan counts no commit header field other than author and committer,
  on `main` as on pull refs; a `mergetag` header, which `git merge` of
  a signed tag writes with the tag's name, tagger, and message, passed
  a probe with planted values in it. The release flow merges no signed
  tags. Match the raw commit headers, less the allowed identity lines,
  against the patterns.
- Settled in TASK-0068 (landed `c7d7493` and `d2c14dc`): the scan
  accepts `refs/pull/*`, reports them on their own line, scans
  everything they reach, matches every identity outside the allowed
  set against the patterns (`identity text`), and keeps the exact-set
  check for what `HEAD` and the other refs reach; OI-0004 rule 5,
  AGENTS.md, `.env.example`, and 0006 D8 say so. Its first run against
  `origin` after the landing showed `refs ok`, `pull refs 1` (GitHub
  dropped `refs/pull/1/merge` when the pull request closed), `identity
  text 0`, `identities ok (1)`, and only the two OI-0004 matches.
- Next action: design — settle BM-R1 and BL-R3 by reading raw objects,
  with the next change to `scripts/publish-scan`.

### OI-0006 — Design follow-ups from the TASK-0001 final review

- Origin: TASK-0001 iteration 3 review of candidate `a1e1e61`, verdict
  "approve with minor fixes", findings V1–V12. Landed in `dc52251`. P1
  comes from the TASK-0002 review.
- Affected milestones: M1.2, M1.3, M1.4, and M1 close; V5 also M3.2; P1
  M3.3.
- Iterations used: 3 of 3, so the fixes move to the first M1 task instead of
  another design loop.
- Responsible step: design for wording and criteria, implementer for tests.
- Status: open.
- Blocking reason: None of the findings blocks approval, but each must be
  settled before the stage it affects closes.
- Items:
  - V1 (design): 0003 N3 asserts an upstream route in M1.2, which is
    delivered in M1.3; limit N3 to decisions M1.2 can show. Move the
    roadmap's non-loopback bind retry sentence from M1.2 to M1.4. Settled
    in TASK-0005 (M1.2): N3 now asserts a `block` rule's `403`, the
    `remote-default`, `remote-direct`, and `port` refusals with
    `source=remote` decision lines, and the `allow_direct` address limits;
    the remote upstream route is left to the M1.3 chain tests (U6, U8,
    U12). The roadmap's M1.2 row no longer promises the retry, and the M1.4
    row now says that a non-loopback listener that cannot bind is retried
    and shows as retrying (N7). The retry itself is settled in TASK-0007
    (M1.4): `TestListenerBindRetry` shows `192.0.2.1` as `retrying` in
    `cuttle status` while the loopback listener serves, a busy loopback
    listener still stops startup, and a retried listener that binds later
    serves remote clients.
  - V2 (implementer): add checks that client-sent `Forwarded` and
    `X-Forwarded-*` fields pass unchanged on `disclosure = "via"` routes,
    on the CONNECT head and the plain-HTTP copy-back (U1, U5). Add an
    `HTTP_PROXY` environment check to C3 or drop the 0002 D5 claim that
    every row has a check. The `HTTP_PROXY` half is settled in `8af7956`
    (TASK-0004): C3 and `TestHTTPDirect` check it. The `via` half is
    settled in TASK-0006 (M1.3): `TestUpstreamConnectVia` checks the
    client's `Forwarded` and `X-Forwarded-*` fields in the `CONNECT` head,
    and `TestUpstreamHTTP` checks them after the plain-HTTP copy-back.
  - V3 (design, implementer): check the unreachable hold in the handler
    before `ReverseProxy`, as for CONNECT, and close idle pooled connections
    when an upstream goes down (0003 D4, D8, U11). Settled in TASK-0006
    (M1.3): 0003 D4 now states both, and the plain-HTTP subtest of
    `TestUpstreamUnreachableHold` uses its own upstream, so it passes alone
    and in any order. It checks that a held request never reaches a
    pooled connection and that the probe after an outage dials instead of
    reusing one.
  - V4 (implementer, before M1 close): isolate headless Chrome's background
    requests in the M1 client check. mockenv configs use
    `default = "block"` with rules only for `cuttle.test` and loopback,
    recording upstreams answer 403 outside `cuttle.test`,
    `check-disclosure` compares only the case targets and fails on an
    unmatched one, and the Block evidence names `blocked.cuttle.test`.
    The recording upstream's part is settled in TASK-0006 (M1.3): a name
    without a chosen mode gets 403 outside `cuttle.test` (0007 D2,
    `TestRecordingUpstream`). The rest is settled in TASK-0012 (M1
    close): the single, edge, and gateway configurations that
    `tools/mockenv serve` writes use `default = "block"` with rules only
    for `cuttle.test` and loopback, plus the single instance's rule for
    the two test literals of the V6 observation, which reach only the mock
    origins (0007 D8, `TestServeSession`). `check-disclosure` compares
    only the case targets and fails on one that is missing or unmatched
    (E7, `TestCheckDisclosure`), and the Block evidence names
    `blocked.cuttle.test`. In the implementer's Chrome smoke run,
    egress-direct answered 41 background requests of Chrome to Google
    services with 403, and `check-disclosure` compared only the four case
    targets.
  - V5 (design): Go rejects the bracketless IPv6 CONNECT before any handler,
    so the M3 IPv6 row points the client at the recording mock directly, as
    research 0002 did. Tracked with OI-0002.
  - V6 (user decision, 2026-11-25): private IP literals and this Mac's own
    address stay allowed for local clients without a rule. Record in 0003
    D11 that this is an assumption, and add to the M1 headless Chrome check
    whether a public-origin page's fetch of a private literal through cuttle
    still triggers Chrome's Local Network Access permission. If it does not,
    return the decision to the user. The design half is settled in
    TASK-0012: 0003 D11 cites the new assumption A6, and the M1 client
    check's LNA observation (0007 D8) loads
    `https://lna.cuttle.test/lna.html` through cuttle. The page fetches a
    private, a loopback, and a public literal, and the check records for
    each the page's outcome, whether cuttle logged a decision, and the
    permission states. Remaining: the tester's M1 client check run records
    the observation. In the implementer's smoke run of the tooling with
    Chrome 157 headless, Chrome sent all three fetches through cuttle with
    no permission request, and the page reported `local-network-access` as
    `prompt`. If the tester's run confirms this, A6 does not hold, and the
    orchestrator returns the D11 decision to the user.
    Observed in TASK-0014 (`6cec471`, COMPATIBILITY.md "M1 client check
    run, 2026-11-25"): Chrome 158 headless sent all three `no-cors`
    fetches through cuttle with no permission request; each got an opaque
    response, cuttle logged `outcome=ok` for each, and the origin received
    each once, with no preflight. The page reported all three permission
    names as `prompt`. A6 does not hold in this run, so the D11 decision is
    returned to the user. The run has no direct comparison, so it does not
    show whether this build would ask without a proxy.
    Settled on 2026-11-26: the user kept D11 (private literals and this
    Mac's own address allowed for local clients without a rule) and
    accepted the risk; 0003 D11 records it and A6 is withdrawn.
  - V7 (implementer): mention Go's 500 header-value cap
    (`DefaultMaxHeaderValueCount`) in 0002 D2 and build the C11 60 KiB head
    from fewer than 500 field lines. Settled in `8af7956` (TASK-0004):
    0002 D2 and C11, `TestHeadSizeLimit`.
  - V8 (design, docs): wording fixes in 0002 D5 (the sentence that
    `RequestURI()` returns `URL.Opaque` unchanged, although it prefixes
    `scheme:` for `//` opaque values), 0003 D5 (where the disclosure filter
    is called), the 0003 alternative "Forwarding request heads byte for
    byte", OI-0001 step 2, the 0007 D7 `check-disclosure` flags, the 0007
    D8 chain evidence, 0005 A10 "T2-lite", the COMPATIBILITY curl M3
    WebSocket cell, and ragged wraps in 0003. The two 0007 items are
    settled in TASK-0012: `-names` and `-client` default to the chain's
    instance names and the loopback client address, so D7's `-dir`
    alone is complete, and the D8 Chain row states what shows the
    inspection root CA.
    The 0005 A10 wording is settled in TASK-0013, which names
    `scripts/admin-check` as the T2 check.
  - V9 (implementer): C4 sends the direct request before the block request,
    because cuttle's own responses close the connection. Settled in
    `8af7956` (TASK-0004): 0002 C4, `TestHTTPReusedConnRoutesPerRequest`.
  - V10 (implementer): add a `/status?code=` endpoint to the mock origin for
    C10; mockenv refuses 407 on it. Settled in `8af7956` (TASK-0004): the
    origin answers 407 only when a test sets `Allow407` (0007 D2, 0002 C10,
    `TestHTTPExpectAnd407`, `TestOriginStatus`). E4, mockenv's own refusal,
    is settled in TASK-0012: `TestMockenvRefuses407`.
  - V11 (docs): add Consequences sections to records 0003–0007 or relax the
    convention in the design README.
  - V12 (design): note `proxy.remote.ports` in the 0003 D13 deployment notes
    for restricted destinations on ports other than 80 and 443. Settled
    in TASK-0045.
  - P1 (from the TASK-0002 review; design): a private link can drop a
    packet whose inner source address it does not expect; WireGuard, for
    example, drops one that is not in the peer's `AllowedIPs`. In the
    routed case of 0003 D13 without the edge LAN listed, the request then
    never reaches the gateway instance, and the D13 observation step shows
    no rejected-source warning. This is an inference and was not tested.
    Do not change the design until the inference is confirmed. Settle it
    with a researcher from the private link's published routing rules
    before M3.3.
  - W1–W3 (from the TASK-0002 re-check; docs): in 0003 D5, word "so a
    strict upstream has nothing to reject" as a definition rather than a
    guarantee, since assumption A1 is unconfirmed, and rewrap that
    paragraph. Optionally mention the start-up log line in the glossary
    Instance entry (0004 D3, 0006 D5). In P1, say the edge LAN must be in
    the gateway side's `AllowedIPs` or the link's equivalent, and add to
    OI-0001 step 1: if no warning appears, see OI-0006 P1.
  - R5 (from the TASK-0004 review; implementer at M1.4): after a `101`,
    `httputil.ReverseProxy` owns the hijacked client connection. `Shutdown`
    neither closes nor logs it, and no idle limit applies to it, so 0006
    D6 step 4 and P5 need such upgraded connections tracked like tunnels.
    The C13 remainder of 0002 D7 belongs to the same stage: socket-exact
    plain-HTTP `up`, and exact totals after a `101`. Settled in TASK-0007
    (M1.4): an upgraded connection is tracked like a tunnel, listed in
    status with kind `upgrade`, closed by the idle limit, and closed by
    `Shutdown` with outcome `shutdown` (0002 D5, 0006 D6,
    `TestUpgradedConnections`). Plain-HTTP `up` is counted as the outbound
    socket writes accept body bytes, and after a `101` every byte written to
    either side counts, so the totals are exact (0002 D7,
    `TestHTTPByteCounters`, `TestUpMeter`).
  - Z1–Z4 (from the TASK-0004 final re-check): Z1 (implementer, M1.2):
    the `proxy.remote.sources` `/0` warning, the "repeats rule" warnings,
    and `rule` or `upstream` elements after a non-table element still name
    positions in the filtered list; keep each element's original position
    and add samples. Settled in TASK-0005 (M1.2): the validator keeps the
    written index of every table, rule pattern, and source, and the samples
    `sources-index.toml`, `repeat-index.toml`, and `table-index.toml` list
    each position, which the base code got wrong. Z2 (docs): the 0002 D7
    `decisions_total` row also counts `action=none` for a connection
    without a source class. Z3
    (docs, status half at M1.4): 0006 D7 should say that lines written to
    a deleted log file before the next rotation are lost, that a deleted
    log directory is recreated only after restart, and whether the
    rotation failure count is shown by `cuttle status`. Z4 (implementer,
    only if it flakes): relax the lower bound in
    `TestHTTPClientClosesMidBody`. Z2 is settled in TASK-0029: the
    `decisions_total` row of 0002 D7 names both cases of `action=none`.
    Z3 is settled in TASK-0007 (M1.4):
    0006 D4 and D7 show the count as `log.rotation_failures` in `cuttle
    status` and state that lines written to a deleted file before the next
    rotation are lost and that a deleted log directory is recreated only
    at the next start.
  - G1–G2 (from the TASK-0005 final re-check; implementer, next change
    to `internal/proxy/warn.go`): G1, the comments at `warn.go:35-36` and
    `:126-127` say "within the interval" where the code and 0003 D12 use a
    sliding last minute; say "within one interval before it". G2, optional:
    end the flood before `late()` in one minute of the "sustained flood"
    case, so it also detects a missing `onTimer` reschedule. G1 is
    settled in TASK-0031: both comments say "within one interval before"
    the warning.
  - W-R1–W-R2 (from the TASK-0006 final re-check): W-R1 (docs): 0003 D5
    l.163 and l.169 say "trace fields", which the glossary retires; say
    "fields that reveal a hop", and optionally note in the D6 known limit
    that `splitMembers` drops bytes outside 0x20–0x7E and trims members.
    W-R2 (implementer, optional): send a harmless `HTTP_USER_AGENT` field
    in TestHTTPDirect "raw client disclosure fields" and assert it arrives.
    Both settled in TASK-0007 (M1.4): 0003 D5 says "fields that reveal a
    hop", the D6 known limit notes what `splitMembers` drops and trims,
    and `TestHTTPDirect` checks that `HTTP_USER_AGENT` arrives.
  - M-R1–M-R4 (from the TASK-0007 re-check): M-R1 (implementer): assert
    exit 1, the "cannot reach the running service at <path>" message, and
    the socket path for `status` and `reload` with a private directory but
    no socket and with a missing directory. M-R2 (design, M2): 0006 D6
    adds up to 5 s drain + 1 s handler wait + 2 s statistics flush = 8 s
    once M2 lands, leaving no slack for P5; state how the steps overlap or
    shorten one bound. M-R3 (implementer, nit): move the `upgrade` helper
    in `internal/proxy/live_test.go` above the TestUpgradedConnections doc
    comment. M-R4 (implementer, optional): `ctlSrv.Close()` does not wait
    for a reload in progress, so its `reloaded` line can follow `stopped`;
    take `s.reloadMu` before logging `stopped`. M-R1, M-R3, and M-R4 are
    settled in TASK-0009 (M1.5): `TestControlUnreachable` asserts exit 1,
    the "cannot reach the running service at <path>" message, and the
    socket path for `status` and `reload` with a missing directory and with
    a private directory without a socket; the `upgrade` helper sits above
    the `TestUpgradedConnections` doc comment; and serve takes `s.reloadMu`
    before it logs `stopped`, which `TestStopWaitsForReload` checks.
    M-R2 is settled in TASK-0010 (M2.1): 0006 D6 shortens the statistics
    flush to 1 s, so the steps take at most 5 s + 1 s + 1 s = 7 s and
    leave 1 s of P5's 8 s. The flush cannot overlap the earlier steps,
    because it writes the final bytes of the tunnels that step 4 closes.
    A 20,000-row flush took 72 ms in `TestStatsRowSize`, and
    `TestStatsShutdownFlush` and `TestServeSIGTERM` check the order and
    the 8 s bound.
  - O-R1 and gate items (from the TASK-0009 re-check): O-R1 (design,
    implementer): the MAC redaction in validation messages also hides
    12-hex-digit labels, `xxxx.xxxx.xxxx` hex names, six-pair dashed labels,
    instance names such as `cuttle-0123456789ab`, and IPv6 addresses
    written with six leading two-digit groups. The operator is trusted
    (AGENTS.md), so narrow or drop the redaction and record the rule in
    0008 D6. O-R1 is settled in TASK-0013: the blanket redaction is
    dropped; messages about `[[interface]]` keys and `interfaces` lists
    still never repeat their value, and a syntax error under those keys
    still gets the fixed hint, while every other message, parser messages
    included, shows the operator's text as written (0008 D6, 0004 D4,
    `TestConfigInterfaces`, `TestConfigEchoesOperatorText`). Gate (infra):
    the cgo step's `go list` returns nothing when `CGO_ENABLED=0` is set in
    the environment; run it as `CGO_ENABLED=1 go list -deps -f
    '{{if .CgoFiles}}{{.ImportPath}}{{end}}' ./cmd/cuttle` in
    `scripts/gate` and 0007 D7. The gate item is settled in TASK-0010
    (M2.1): `scripts/gate` and 0007 D7 run the step with `CGO_ENABLED=1`.
    In a scratch copy with an `import "C"` file in `internal/paths`,
    `CGO_ENABLED=0 sh scripts/gate t0` now fails at that step, which lists
    `runtime/cgo` and `squid/internal/paths`, where the old command listed
    nothing; without the file the gate passes.
  - Q-R1–Q-R8 (from the TASK-0010 review; M2.3 and docs): Q-R1
    (implementer): test that `prepareFile` tightens an existing 0644
    `stats.db`, `-wal`, and `-shm` to 0600. Q-R1 is settled in TASK-0033:
    `TestPrepareFileTightens` tightens 0644, 0664, and 0640 files to 0600
    and creates no `-wal` or `-shm`. Q-R2 (implementer): do not
    count or log a flush failure caused by cancelling the service context
    at shutdown. Q-R3 (docs): 0005 D2 and S5 should say a newer schema's
    content is left untouched (its mode is tightened). Q-R4 (design): a
    second `cuttle serve` runs retention before it finds the running
    instance; move statistics after the control-socket step or defer
    retention. Q-R4 is settled in TASK-0066: statistics open after the
    control socket (0006 D5). Q-R5 (design, M2.3): show the last statistics write error in
    status or on the dashboard. Q-R5 is settled in TASK-0013 (M2.3): 0005 D4
    and 0006 D4 add `stats_last_write_error` and its time to status, and the
    overview shows it (`TestStatsLastWriteError`, `TestAdminDashboard`,
    `TestAdminPages`). Q-R6 (implementer): a host whose key folds
    at the 20,000-key cap still uses a `max_hosts_per_hour` slot. Q-R7
    (docs): state that `stats_folded_total` counts folded records. Q-R8
    (docs): rewrap the long line in 0006 D6. Q-R8 is settled in
    TASK-0035, which rewrapped that paragraph of 0006 D6 while adding the
    stop request.
  - P-R2–P-R7 (from the TASK-0011 review; M2.3 and docs): P-R2 (design):
    an admin port that cannot bind is only logged; show the admin listener
    state in `cuttle status` and record the port-squatting risk next to the
    cookie-scope risk in 0005 D7. P-R2 is settled in TASK-0013 (M2.3):
    `cuttle status` shows `admin` as `listening`, `unavailable` with the
    bind error, or `disabled` (0006 D4, `TestAdminListenerBusy`,
    `TestControlSocket`, `TestAdminPages`), and 0005 D7 records the
    port-squatting risk beside the cookie-scope risk. P-R3 (implementer):
    make the uid lookup injectable so the password file's owner check has
    a test. P-R4
    (design): responses `net/http` writes before the handler (`400` for a
    missing, duplicate, or malformed Host, `431`, `OPTIONS *`) carry no D5
    headers; record them as the A7 exception. P-R5 (design): one global
    login backoff lets another local user keep the operator locked out;
    record it as an accepted availability risk in D8. P-R6 (docs): record
    in 0005 D5 and D8 that the listen literal is also accepted, that the
    signed `cuttle_login` token carries its expiry, and that `no-store` is
    on every page except the styles. P-R7 (docs): note `golang.org/x/sys`
    as a transitive dependency in 0002 D1.
  - S-R1–S-R2 (from the TASK-0012 review; docs and test): S-R1 (docs,
    minor): `mockenv check-disclosure -dir <dir>` alone checks only the
    four default case targets, so a hand run skips the body comparison of
    the curl-only `http://plain.cuttle.test/post`; 0007 D7 and the V8 note
    should say to use the rerun line that `m1-check` prints, which lists
    every target with `-target`. `m1-check` itself checks every curl
    target. S-R2 (implementer, nit): the check for an instance name or the
    client address in a request target (`tools/mockenv/disclosure.go`) has
    no test case; disabling it leaves `TestCheckDisclosure` passing.
  - U-R1–U-R5 (from the TASK-0013 review; M2 follow-ups): U-R1
    (implementer, minor): `writeReplace` (`internal/config/atomic.go`) can
    fail after the rename succeeded, when opening or syncing the directory
    fails; the settings page then says the file is unchanged and skips the
    reload, although the file holds the new text. Treat a directory-sync
    failure after the rename as saved, log a warning, and reload. U-R2
    (docs, minor): 0008 D6 says the settings page never shows a MAC
    written where a MAC belongs, but the editor and the 409 view show the
    whole file; say "validation messages on the settings page", and state
    that key names are echoed even inside `[[interface]]`. U-R3
    (implementer, nit): on `/domains`, a date range leaves the window
    select at `1h`, a preset change has no effect while the dates are set,
    and clearing the dates falls back to `1h` instead of `24h`. U-R4
    (implementer, nit): the 409 view's `<pre class="disk">` drops a leading
    empty line of the file on disk; add a newline after the tag as the
    editor does. U-R5 (test, nit): `expectRe` in
    `internal/config/config_test.go` cannot express a key that contains
    `:`, so three MAC-key fixtures no longer check the reported key path.
    U-R1 and U-R5 are settled in TASK-0018 (M4.1 task A): `WriteAtomic`
    returns a wrapped `ErrNotSynced` only after the final rename, and the
    settings page treats it as saved and reloads (`TestAtomicWriteDirSync`,
    `TestAdminSettingsDirSync`); `expectRe` accepts keys with `:`, and the
    three fixtures check their key paths again.
    U-R3 and U-R4 are settled in TASK-0019 (M4.1 task B2): `/domains`
    offers the windows as links that drop a date range, its filter form
    carries the preset in force, a date range marks no preset, and
    clearing both dates returns to `24h` (`TestAdminDomainsWindow`); the
    409 view's `<pre class="disk">` starts on a new line after its tag
    (`TestAdminSettingsForm`).
  - X-R1–X-R5 (from the TASK-0015 reviews; infra unless noted): X-R1
    (minor): `scripts/publish-scan` loses a failing `sed` inside the
    command substitution that tests whether a tag points to a tree, so the
    tree is skipped and the scan can pass; capture the type with `|| die`
    first, and add `|| die` to the next line. X-R2 (minor, also docs):
    `LC_ALL=C` makes `-i` fold ASCII letters only and `.` match one byte;
    say so in the script header and OI-0004 rule 5, and write each case
    form of non-ASCII text in the pattern. X-R3 (minor): the tagger and
    message in a commit's `mergetag` header are not scanned. X-R4 (minor):
    once a pull request exists, GitHub serves `refs/pull/*` and the refs
    check fails; decide whether to allow and scan them. X-R4 is settled
    in TASK-0068 (OI-0009); X-R3 came back as BL-R3 there. X-R5
    (implementer, nit): `buildVersion` ignores `info.Main.Version`, so
    `go install …/cmd/cuttle@<tag>` reports `dev`.
  - Y-R1–Y-R5 (from the TASK-0017 final re-check; binding requirements for
    M4 task B1, design 0009): Y-R1: `POST /config/apply` checks the
    `reviewed` digest, not the `GET`-time `base`; extend W8 so an apply
    after a notice-row review writes, and a file that changed after the
    review and back to the `base` content still gets `409`; fix the two
    0009 sentences that still say `base` (D7 apply and the alternatives).
    Y-R2: a delete posts the entity's rendered values, and if the current
    entity differs, the review warns that deleting removes the other
    change. Y-R3: `route.host` "Add to rule" answers `409` when the target
    rule no longer has the chosen action or now has `ports`; add the case
    to W25. Y-R4 (nit): D4 lists every choice control (interface identity,
    "Use the default list", "System routing") as mapping by the table, so
    a hidden sub-field cannot keep a key the choice removes. Y-R5 (nit):
    the conflict notice names the fields that changed elsewhere and stay.
    Settled in TASK-0020 (M4.1 task B1), apart from the W25 case of Y-R3:
    apply checks `reviewed` and 0009 D7 and the alternatives say so, and
    W8 has both cases (`TestAdminDraftConflict`); a delete op posts the
    rendered values and its review warns (Y-R2); the pipeline answers
    `409` for `config.ErrRuleChanged` at the draft step, proved with a
    test-only "Add to rule" op, and the `route.host` op with its W25 case
    stays with task E; D4 says every choice maps by the table, and
    `form.Choice` compares and writes a choice with its chosen option's
    sub-fields only (`TestFieldState`, Y-R4); the notice names the fields
    that changed elsewhere and stay (Y-R5).
  - Z-R1–Z-R9 (from the TASK-0018 review; M4 tasks): Z-R1 (B1, minor): no
    valid sample uses inline arrays of tables (`rule = [{...}]`), so a
    `rawTables` defect that drops them on a form save goes unnoticed; add
    one to `internal/config/testdata/canonical/`. Z-R2 (B1, minor): no test
    shows that a failure before or at the final rename is not
    `ErrNotSynced` (the reverse of U-R1); a 0500 directory makes the write
    fail. Z-R3 (minor): a TOML syntax error inside a rule or upstream
    `note` repeats up to about 10 characters of it in the message; give a
    `LastKey` ending in `note` a generic message. Z-R4 (D, minor):
    `WritePasswordFile` and `EnsureStarter` still treat `ErrNotSynced` as a
    failure, so the D12 password change would report a failure after the
    new hash is in place. Z-R5 (orchestrator, minor): the release that
    ships `note` must warn that v0.1.0 refuses a file with notes (0004
    D3). Z-R6 (nit): 0009 W2 names `TestCanonicalFixedPoint`, which is
    checked inside `checkCanonical`. Z-R7 (nit): an escaped quote in a
    single-line basic string is untested in `HandComments`. Z-R8 (B1,
    nit): when the directory sync fails and the reload is also refused,
    the settings notice drops the sync warning. Z-R9 (nit): the canonical
    fixtures use `nas.lan`; prefer a reserved name. B1 also carries
    `TestAdminSettingsDirSync` over to `/config/apply` (W14).
    Z-R3 is settled in TASK-0021: a syntax error under a key that ends in
    `note` gives a fixed message (`TestNoteSyntaxError`).
    Z-R6 and Z-R9 are settled in TASK-0029: 0009 W2 names
    `TestCanonicalRoundTrip`, `FuzzCanonical`, and `TestCanonicalGolden`,
    and the canonical fixtures use `nas.home.arpa`.
    Z-R1, Z-R2, Z-R8, and the W14 carry-over are settled in TASK-0020:
    `testdata/canonical/inline-tables.toml`; `TestAtomicWriteDirSync`
    (0500 directory) and `TestAtomicWriteFinalRename` (immutable target)
    show that those failures are not `ErrNotSynced` and leave the file;
    the toast and the settings notice keep the sync warning when the
    reload refuses the file, and `TestAdminApply` covers both on
    `/config/apply`.
    Z-R5 is settled in TASK-0024: the "Upgrading" section of the 0.2.0
    entry in `CHANGELOG.md` says that 0.1.0 refuses a file with `note`
    keys, so a downgrade needs the notes removed.
  - T-R1–T-R3 (from the TASK-0019 reviews; M4 tasks): T-R1 (minor, UI):
    `overflow-wrap: break-word` on `td.host` (`admin.css:435`) also
    applies to host cells that are not the lead of a phone row (Overview
    Upstreams "Address", Interface states "Device"), so a long hostname
    without hyphens makes those panels scroll sideways on a phone; add
    `table.resp td.host:not(.lead-cell) { overflow-wrap: anywhere; }` in
    the phone media query and test with a name without hyphens. T-R2
    (infra or tester): headless Chrome in the browser checks woke the
    real user's Google updater (`GoogleUpdater --wake`) although `HOME`
    points at the test directory; find a launch flag or setting that
    stops it. T-R3 (B1): on Advanced, Command-Enter presses "Save and
    reload"; once B1 adds the review, the primary action must open the
    review (0009 D5). T-R3 is settled in TASK-0020: the primary action is
    Review changes, and `TestAdminScreens` presses Command-Enter in the
    editor and sees the review dialog without a save.
  - AA-R1–AA-R8 (from the TASK-0020 review; M4 tasks): AA-R1 (C, minor,
    UI): after a refused review, a later successful review leaves the old
    "The configuration has errors" block in the `data-alt` target, behind
    the dialog and after Back to editing or Cancel; clear or replace it
    when the answer goes to the main target. AA-R2 (C, minor): a review
    that says "No change to the configuration." still offers Apply, and
    applying replaces the real previous `.bak`; offer no Apply or skip the
    write. AA-R3 (C, test gap): no test applies after "Review again"; a
    defect that carries `reviewed` would make every such apply answer 409.
    AA-R4 (nit): `textdiff.Apply` with context 0 returns `ok=true` with
    wrong text; only tests call it, at context 3. AA-R5 (C, nit): `addOp`
    should refuse form field names that collide with the review form's
    hidden inputs (`text`, `reviewed`, `csrf`, `intent`). AA-R6 (C, nit):
    the 409 notice on `/settings` still says "saving again replaces it",
    but the button is now Review changes. AA-R7 (D, nit): on a settings
    page the same-key warning starts in lowercase with no entity. AA-R8
    (nit, UI): the info banner is an untinted card unlike the others, and
    applying a restore from Advanced leaves without the unsaved-changes
    prompt, losing unsaved editor text.
    AA-R1–AA-R3, AA-R5, and AA-R6 are settled in TASK-0021: an answer to
    the request's own target puts back what a refused review replaced in
    the `data-alt` target (`TestAdminScreensRules`); a candidate equal to
    the file offers no Apply, and an apply of it writes nothing, so `.bak`
    stays (`TestAdminNoChange`); `TestAdminApplyAfterReviewAgain` applies
    after Review again; `addOp` panics on a reserved field name
    (`TestAddOpReservedNames`); and the 409 notice of `/settings` names
    Review changes (`TestAdminSettingsConflictNotice`).
    Z-R4, AA-R7, U-R2, and T-R1 are settled in TASK-0022:
    `WritePasswordFile` keeps mode 0600 and reports `ErrNotSynced` when
    the new hash is in place, `EnsureStarter` reports such a file as
    written, and the password change, `cuttle admin passwd`, `cuttle
    init`, and `cuttle serve` treat it as saved with a warning
    (`TestPasswordWriteNotSynced`, `TestEnsureStarterNotSynced`,
    `TestWritesNotSynced`); the same-key notice on a settings page starts
    with the key paths (`TestAdminSettingsCarry`); 0008 D6 and D15 say
    "validation messages on the admin settings pages", that key names are
    echoed inside `[[interface]]`, and where MACs appear; and non-lead
    host cells of a stacked phone row break anywhere
    (`TestAdminScreensSettings`, overview at 390 px).
  - AB-R1–AB-R10 (from the TASK-0022 review; M4 tasks): AB-R1 (minor,
    UI): `.editor-dialog` keeps 16 px side gutters at 390 px because its
    width outranks the phone `dialog { width: 100% }`; set
    `.editor-dialog { width: 100% }` in the phone media query. AB-R2
    (minor, a11y): Account errors appear only under their fields, without
    the error summary that D3.13 asks of forms. AB-R3 (nit, test gap):
    `cuttle serve` treating an unsynced starter file as written
    (`serve.go:106`) is untested. AB-R4 (infra, nit): the leftover-process
    check at the end of `scripts/admin-check` matches another worktree's
    concurrent run; scope the `pgrep` pattern to this run's temporary
    directories. AB-R5 (nit): `GET /interfaces/new` shadows a definition
    named `new`, which the name pattern allows; task C's editor routes may
    do the same. AB-R6 (nit): the password change loads `pw` before taking
    `loginMu`, so two concurrent changes can both succeed; load it under
    the lock. AB-R7 (nit): the "Ended N sessions" toast also counts expired
    sessions. AB-R8 (nit): a manual Add with both `mac` and `device` filled
    is retitled "Define <device>" after a re-render. AB-R9 (nit):
    `TestFormCoverageSettings` uses a hard-coded schema list; merge it with
    task C's `TestFormCoverage` at M4 close, and test the interface rename
    summary wording. AB-R10 (C or E, condition of the TASK-0022 review):
    the real rule and upstream editors use `form.IfList` and the `iflist`
    block, and W21 is proven again on them.
    AB-R1, AB-R5, AB-R9, and AB-R10 are settled in TASK-0021: the phone
    media query sets `dialog.editor-dialog { width: 100% }`, which both
    editor dialogs use; the validator reserves the name `new` for rules,
    upstreams, and interfaces, and `config.ValidName` refuses it, so
    `/rules/new`, `/upstreams/new`, and `/interfaces/new` never hide an
    editor (`TestReservedNewName`; 0004 D4, 0008 D2); one
    `TestFormCoverage` derives every key of the schema from the model and
    replaces `TestFormCoverageSettings`; and the rule and upstream
    editors use the interface list editor with its choice
    (`TestAdminEditorInterfaceLists`, `TestAdminScreensRules`).
  - AC-R1–AC-R4 (from the TASK-0021 re-check; M4 tasks): AC-R1 (minor,
    UI): the interface list hint ("Requests use only these interfaces…")
    sits outside `.ifl-body` in `fields.html`, so it stays visible while
    "Use the default list" or "System routing" is chosen, and for upstreams
    it should speak of connections to the upstream. AC-R2 (nit): Discard
    on a duplicated rule (`/rules/new?from=x`) goes to a blank
    `/rules/new` and drops the copy's prefill. AC-R3 (orchestrator, at
    release): reserving the name `new` makes a v0.1.0 file that uses it
    invalid; `cuttle serve` then refuses to start after an upgrade, and
    `cuttle check` names the fix. The release notes or the README upgrade
    section say to run `cuttle check` before `brew services restart
    cuttle`, together with Z-R5. AC-R4 (nit, design): 0009 D3.13 says every
    form asks before leaving with unsaved changes, but the interface and
    upstream editor dialogs are deliberately unguarded; add the exception.
    The W25 case of Y-R3, T-R2, AA-R4, AA-R8, AB-R2–AB-R4, AB-R6–AB-R8,
    AC-R1, AC-R2, and AC-R4 are settled in TASK-0023: the `route.host` op
    answers `409` when the rule of "Add to rule" no longer has the chosen
    action, now has `ports`, or is gone (`TestAdminRouteHost`); every
    Chrome of the browser checks gets `--disable-updater-scheduler`, and
    `Chrome.Close` fails when Chrome started the updater (T-R2);
    `textdiff.Apply` starts each hunk at its old line, so hunks of any
    context rebuild the text (`TestTextDiff`, AA-R4); the info banner is
    tinted, and a review's Apply leaves without asking only when it posts
    the edit of every watched form with unsaved changes, so a restore over
    unsaved editor text asks first (`TestAdminScreens`, AA-R8); the
    Account page and every form on a full page show an error summary that
    links to the fields and takes the focus
    (`TestAdminAccountErrorSummary`, `TestAdminScreensRoute`, AB-R2);
    `TestServeStarterNotSynced` (AB-R3); `scripts/admin-check` runs with
    its own `TMPDIR` and checks only processes that name it (AB-R4); the
    password change reads the password file under `loginMu`
    (`TestAdminPasswordChangeUnderLock`, AB-R6); "Ended N sessions" counts
    live sessions (`TestAdminSessionsEndedCount`, AB-R7); the interface
    editor's title follows the rendered values (`TestAdminInterfaceAddTitle`,
    AB-R8); the interface list hint sits in the part that hides with the
    choice and speaks of connections to the upstream in the upstream
    editor (`TestAdminInterfaceListHint`, AC-R1); Discard on a duplicate
    loads the copy again (`TestAdminDuplicateDiscard`, AC-R2); and 0009
    D3.13 names the unguarded editor dialogs (AC-R4).
    AC-R3 is settled in TASK-0024: the "Upgrading" section of the 0.2.0
    entry in `CHANGELOG.md` and the README upgrade steps say to run
    `cuttle check` before `brew services restart cuttle`.
  - AD-R1–AD-R5 (from the TASK-0023 review): AD-R1 (minor, UI): when
    every request in the window failed and moved no bytes, the Overview
    says "No traffic in this window" while the top-host panels list the
    failed hosts; show the empty state only when there are no routes, and
    give requests-only routes their own sentence. AD-R2 (nit): rounding
    can show "100%" next to "<1%"; cap a share at 99% when another route
    has a non-zero share. AD-R3 (nit, test gap): no test covers
    `cleanReturn` in `getRouteHost`; add `return=https://evil.example/`
    expecting Cancel to point at `/rules`. AD-R4 (accepted deviation):
    Route… is an icon-only button with `aria-label` and `title` on Domains
    and Live at desktop width, unlike the prototype's labelled button,
    because the labelled button made the Domains table overflow at 1280
    px; the orchestrator accepted it on 2026-11-26. AD-R5 (nit): the W26
    interface flow's failure message should name its cause (no
    non-loopback interface with a six-byte hardware address).
    AD-R1–AD-R3 and AD-R5 are settled in TASK-0024: the overview shows
    the empty state only for a window without any route, and routes whose
    requests moved no bytes get a sentence of their own and legend entries
    with their requests (`TestRouteHero`, `TestAdminOverviewNoBytes`,
    `TestAdminScreensRoute`; 0009 D3.1); no share shows more than 99 %
    next to a route below half a percent (`TestRouteHero`); Route a host
    falls back to `/rules` for a return path that `cleanReturn` refuses,
    `https://evil.example/` included (`TestAdminRouteHostReturn`); and the
    W26 interface flow says that the Mac needs an interface that is not
    loopback and has a six-byte hardware address, or that the table could
    not be read.
  - AE-R1 (from the first bottle publication in TASK-0026, nit): the
    header comment of the tap's `.github/workflows/publish.yml` says that
    deleting the pull request branch leaves the pull request closed. It
    does not: GitHub acts on neither the deleted branch nor the `Closes
    #N.` of a push made with `github.token`, so pull request 1 was closed
    by hand. 0006 D8 is corrected and its release procedure closes the
    pull request by hand. The next change to the tap's workflows corrects
    the comment, or lets `publish.yml` close the pull request itself with
    `pull-requests: write`.
  - AF-R1 (from the TASK-0027 design re-check, minor): design 0010 D6
    "Gateway clones" classifies a specific route with the default's own
    gateway and interface as default-routed, while OS-9 and R15 compare
    next hops only for clones. Stage D either classifies every gateway
    reply other than the default by next hop (one more `RTM_GET`; on
    Windows, compare `NextHop` and `InterfaceIndex` with the default row)
    or rewords D6 to the clone case and records the flip as a limitation.
  - AF-R2 (minor): R10 sits in stage A but its N2 clause needs
    `bind_private`, which arrives in stage D. Stage A moves that clause
    to R14 or marks it as checked from stage D.
  - AF-R3 (nit): D9's "bound only when a default route alone covers
    them" and the D9 example omit `RouteNone`, which D6 also binds.
  - AF-R4 (nit): D1's exception should list that an instance whose
    own-address reads never succeeded refuses every remote direct dial
    with "own addresses unknown" and a new warning, also without the new
    keys; its detail text departs from D7's "the refused classes".
  - AF-R5 (nit): the D6 intro says "the most specific unscoped route";
    it should say "the route an unbound dial would follow", as the OS-9
    row does.
  - AF-R6 (nit): OS-9 cites `UGHWIig`, which is `netstat -rn` notation,
    and "for up to an hour", which is neither a bound nor typical,
    because `rtexpire` drops under pressure and a clone in use has no
    expiry.
  - AF-R7 (nit): R15 has no IPv6 gateway clone with a link-local
    gateway in the kernel's embedded-scope form. The existing 0008 D16
    parser reads only destination and mask, so gateway decoding is new
    code, not a reuse.
  - AF-R8 (nit): R9 has no `RouteNone` case.
  - AG-R1 (from the TASK-0028 design re-check, medium, correctness): the
    binary scan of design 0011 D13 decides "in the tree" with `git grep -F
    -i` on the trimmed text. A bounded pattern whose match is trimmed of
    its punctuation or control boundary then matches inside ordinary words
    of the tree, so the check exits 1 and accepting the text cannot clear
    it. M5.1 (H20) defines "in the tree" as a pattern match over the
    tree's files, intersected with the new texts, or searches the
    untrimmed match.
  - AG-R2 (minor): `norm` in the same script is a pipeline whose first
    stages' status is not checked, so a failing `tr` or `sed` empties
    every list and exits 0. The script writes each stage to a file and
    checks it, or H16 adds a `norm` case; `set -o pipefail` is not
    portable to `dash`.
  - AG-R3 (nit): release procedure step 4 should say the tester's hash
    must equal that zip's line of the kept `SHA256SUMS`.
  - AG-R4 (nit): the binary scan does not check that the binary's GOARCH
    matches its argument; only the by-hand H20 run is exposed.
  - AH-R1 (from the TASK-0029 review, minor, test gap): no test asserts
    that a remote client with `allow_direct` gets `502
    destination_ip_prohibited` through a `resolved_cidrs` rule that
    matches a private address; a mutation of the `Allowed` filter over
    the dial set (`internal/netx`) that lets remote clients through
    survives the suites. The behavior is correct today. Stage C rewires
    that check for `allow_remote_private`, so its G3 case "through a rule
    with `allow_private` only" must cover plain, NAT64, and IPv4-mapped
    answers.
  - AH-R2 (nit): 0010 D1 and the changelog omit that the cap of 20
    warnings per rule and key also applies to the existing `hosts`,
    `domains`, and `cidrs` repeat warnings; 0004 D4 already says so.
  - AH-R3 (nit): `netx.LookupResults` is exported and unused.
  - AI-R1 (from the TASK-0032 review, minor, process): `TestBinaryScan`
    skips under `-short`, so it runs only in T1, while a change to
    `scripts/binary-scan` alone triggers only T0 under the tier table.
    0007 D7 or the gate-selection rule should make any change to the
    script run its test.
  - AI-R2 (nit, test gap): the AG-R4 toolchain check of
    `scripts/binary-scan` is untested; replacing it with `true` survives
    `TestBinaryScan`. Settle in M5.6.
  - AI-R3 (nit): `scripts/binary-scan` does not set `GOWORK=off`, and
    `git status --porcelain` follows `status.showUntrackedFiles`; both
    tend toward extra findings. Settle in M5.6.
  - AI-R4 (note for M5.2): `sysx.CheckPath` follows links, which darwin's
    runtime-dir check relies on; the Windows `PrivateDir` rule of 0011 D5
    must read without following reparse points. Settled in TASK-0033: on
    Windows `CheckPath` opens the entry with `FILE_FLAG_OPEN_REPARSE_POINT`
    under `PrivateDir` and refuses a reparse point (`followLinks`,
    `TestFollowLinks`, the reparse cases of `TestCheckSecurity`, and the
    junction case of the Windows-only `TestPrivateFilesWindows`); darwin
    keeps following links.
  - TASK-0031 settled AF-R4 and AH-R1–AH-R3: 0010 D1 lists the refusal
    with "own addresses unknown" and its warning, D7 names that detail as
    the one exception to the refused classes, and D1 and the changelog say
    that the cap of 20 also applies to the `hosts`, `domains`, and `cidrs`
    repeat warnings; `TestRemotePrivateReach` asserts `502
    destination_ip_prohibited` for a remote client through a
    `resolved_cidrs` rule with `allow_private` only, with plain, NAT64,
    and IPv4-mapped answers, and a mutation that lets remote clients
    through the dial filter fails it; and `netx.LookupResults` is removed.
  - AJ-R1 (from the TASK-0031 review, minor, test gap): no test covers the
    production wiring `SelfAddrsFresh: selfFresh` in `cmd/cuttle/serve.go`;
    a mutation that wires the 10 s cache as the fresh reader survives
    `./cmd/cuttle`. Move the reader selection into a tested helper, or
    assert in a serve test that the fresh reader is not the cached one.
    Settled in TASK-0035: `selfDeps` in `cmd/cuttle/serve.go` sets the
    three readers of `proxy.Deps`, and `TestSelfDeps` checks that the
    fresh reader is the system's fresh read, not its cache, and that an
    injected reader answers both; a mutation that wires the cache as the
    fresh reader fails it.
  - AJ-R2 (nit): the sources-overlap warning of `allow_remote_private`
    fires on public overlaps too, where its text about the sources'
    private addresses says nothing useful; warn only when the overlap
    contains private addresses.
  - AJ-R3 (nit): the rule editor's hint for the checkbox says "the remote
    sources stay out of reach"; only their private addresses do (D7).
    Settled in TASK-0036: the hint says that loopback, this host's own
    addresses, and the private addresses of the remote sources stay out
    of reach.
  - AJ-R4 (nit): 0010 D1 and 0003 D11's `self` row should say that the
    own-address cache keeps the last read that found an address, also for
    local clients. Settled in TASK-0045.
  - AJ-R5 (nit): `TestDecideRemotePrivate` adds a `nas.lan` fixture where
    Z-R9 prefers reserved names such as `nas.home.arpa`.
  - AJ-R6 (nit, performance): `ownAddrs.fresh` reads interfaces under the
    readers' shared mutex, which serializes remote direct dials; look at it
    only if T3 measurements show contention.
  - AK-R1 (from the TASK-0033 review, minor, test gap): `TestCheckSecurity`
    has no case with a deny entry before a foreign allow entry, and none
    that pins CREATOR GROUP (`S-1-3-1`) as untrusted; a scan that stops at
    the first deny entry, or a trusted CREATOR GROUP, survives. The
    reviewer checked two added cases that catch both. Settled in
    TASK-0035: `TestCheckSecurity` has a deny entry before a foreign
    write entry and before a foreign read entry, and CREATOR GROUP as a
    writer, as an inherit-only reader of a directory, and as an owner;
    both mutations fail it.
  - AK-R2 (minor, test gap): the owner check of an existing file in the
    Windows `openPrivate` (`created`, the `OPEN_EXISTING` path) and
    `makePrivate` has no test on any platform. Add a Windows test that
    plants a file with an untrusted owner (`SeRestorePrivilege` on the
    elevated runner), or move the create-or-open sequence into untagged
    code with an injected `CreateFile`. Settle in M5.7 at the latest.
    The `openPrivate` half is settled in TASK-0035: the create-or-open
    sequence and the owner check are untagged (`winOpen`,
    `ownerRefusal`), and `TestOpenPrivateSequence` covers a new file, an
    existing file with a trusted and an untrusted owner, read-only and
    `O_EXCL` opens, a file removed between the calls, and an unreadable
    descriptor. The `makePrivate` half remains for M5.7: its sequence
    shares `ownerRefusal` but is still Windows-only code. Settled in
    TASK-0039: the Windows-only `TestUntrustedOwnerWindows` makes Users
    (`S-1-5-32-545`) a real file's owner on a thread that impersonates the
    process with `SeRestorePrivilege` enabled, and checks that
    `MakePrivate` and `OpenPrivate`'s three opens to write refuse it with
    `ErrUntrustedOwner` and the SID, leave its DACL and content unchanged,
    that `TrustedOwner` names the SID, and that a read-only open still
    opens it; the Windows CI job (0011 D14) runs it.
  - AK-R3 (minor, design, defense in depth): on Windows the socket file's
    own DACL protects the control socket, because Everyone may bypass
    traverse checks; nothing checks it after `bind`. Check the socket file
    with `OwnerOnly` after `net.Listen`, opened without following reparse
    points, or at least cover an existing directory without inheritable
    entries in W8.
  - AK-R4 (nit): the junction case of `TestPrivateFilesWindows` only logs
    when `mklink /J` fails; it should fail the test, and an `os.Symlink`
    case can run on the elevated runners. Settle in M5.7. Settled in
    TASK-0039: a failing `mklink /J` fails the test, and a directory
    symbolic link made with `os.Symlink` must fail `PrivateDir` with the
    symbolic-link wording.
  - AK-R5 (nit, unverified): the D5 read class leaves out `FILE_EXECUTE`
    and `GENERIC_EXECUTE`; if execute-only mappings are readable, add the
    execute bits for files under `OwnerOnly`. Research first.
  - Note for M5.3: the brief carries the D5 `crash.log` rule, the
    `TrustedOwner` check through `OpenPrivate` with one warning when it
    refuses. Done in TASK-0035: `sysx.CrashOutput` opens `crash.log`
    through `OpenPrivate` with write flags (`TestCrashOutput`,
    `TestOpenPrivateSequence`), and `cuttle serve` logs one warning when
    it refuses (`TestCrashOutputWarning`).
  - TASK-0029 settled AF-R2 and AF-R3: the `bind_private` clause of R10
    moved to R14, with `TestExplainBindPrivate` for stage D; D9 and its
    example say that private addresses are bound when a default route
    alone covers them or no route does.
  - TASK-0032 (design 0011 M5.1) settled AG-R1, AG-R2, AG-R4, P-R3, and
    P-R7. AG-R1: `scripts/binary-scan` decides "in the tree" by matching
    the pattern itself over the blobs of the tree's `HEAD` and comparing
    the normalized texts with the new ones, so a bounded pattern no longer
    counts a word that merely contains its token (`TestBinaryScan`, "a
    bounded text and a word that contains it", and the converse case).
    AG-R2: the normalization writes each stage to a file and checks it,
    and a scratch copy with a failing `tr` or `sed` exits 2. AG-R4: the
    scan requires the binary's build information to name `GOOS=windows`,
    the architecture given, and the toolchain on `PATH`. P-R3: the
    password file's check is injectable (`passwordFile.check`), the owner
    decision is tested with an injected user ID (`sysx.TestCheckMode`),
    and its wording through the hook (`TestPasswordFileProblems`). P-R7:
    0002 D1 lists `golang.org/x/sys`, a direct requirement since M5.1.
  - TASK-0040 (design 0011 M5.6) settled AG-R3, AI-R1–AI-R3, and
    AQ-R1–AQ-R3. AG-R3: the release procedure (0011 D13 and 0006 D8)
    requires the hash that the tester reports from A3 to equal that zip's
    line of the kept `SHA256SUMS`. AI-R1: 0007 D7 and the AGENTS.md tier
    table run T1 for every change under `scripts/` or `tools/release`.
    AI-R2: `TestBinaryScan` has a binary of another toolchain, made by
    changing the Go version in a copy. AI-R3: `scripts/binary-scan` sets
    `GOWORK=off` and runs `git status --porcelain --untracked-files=normal`,
    with a tree under a `go.work` and a hidden untracked file in
    `TestBinaryScan`. AQ-R1: 0011 D11's Remove section describes the
    guide's block for `XDG_*` variables. AQ-R2: A24's pre-check lists
    `XDG_*` variables and skips A24 and A22 when it finds one. AQ-R3: the
    guide's variable Remove block uses `-LiteralPath` and skips a value
    that is not an absolute path; A22 step 4 quotes
    `rule[1].check_invalid: unknown key`; A9's QuickEdit part and the
    guide's note use `http://127.0.0.1:9/`, which cuttle refuses itself
    with `502` after the decision line; A24 part 2 says where to
    continue; the checklist's Conventions note, the "line 75 note" the
    finding names, covers A24; and the release procedure and D15 send the
    guide's link at the tag.
  - TASK-0034 (design 0010 stage D) settled AF-R1 and AF-R5–AF-R8.
    AF-R1: every gateway reply other than the default route, a clone or
    a specific route, is compared by next hop with the unscoped default
    (one more `RTM_GET`), so D6's "same gateway and interface" rule and
    OS-9 agree; 0010 OS-9 says how Windows compares `NextHop` and
    `InterfaceIndex` with the default row (`TestRouteReply`, the network
    routes through the default's next hop and through another router).
    AF-R5: the D6 intro asks for "the route that an unbound dial to it
    would follow". AF-R6: OS-9 attributes `UGHWIig` to `netstat -rn` and
    says that a clone stays while in use and then until `rtexpire`, which
    shrinks under pressure, instead of "up to an hour". AF-R7: R15 and
    `TestRouteReply` have an IPv6 gateway clone whose link-local gateway
    is in the kernel's embedded-scope form, against a default whose
    gateway carries the scope in `sin6_scope_id`; OS-9 says that the
    gateway decoding is new code. AF-R8: R9 has case (g), an address with
    no route, bound to the first interface (`TestBindPrivate`).
  - AL-R1 (from the TASK-0034 re-check, nit): canceling the context while
    a route query holds one of the 8 slots does not interrupt the exchange;
    the slot frees when the query returns, at worst at its 1 s deadline.
    Say so in the doc comment and in 0010 OS-9. Settled in TASK-0045:
    the `routeSlots` doc comment and 0010 OS-9 say so.
  - AL-R2 (nit, test evidence): no test proves the in-flight cap of 8
    route queries; it is a load-dependent mitigation that correctness does
    not rely on.
  - AL-R3 (note, performance): `placePrivate` queries private addresses one
    at a time, and a slot is held through resends, so many private
    addresses or lost replies can use most of a dial's budget and leave
    default-routed addresses unbound; look at it if T3 measurements or
    G5 show it. Settled in TASK-0045: G5 showed no such cost, and the
    queries stay one after another, since an upstream has one address
    and a dial set a few private ones; the `placePrivate` doc comment
    and 0010 OS-9 say so.
  - AM-R1 (from the TASK-0035 review, minor, test gap): no test reaches
    serve's passing of the handler part of the drain budget
    (`p.ShutdownWithin(ctx, b.handlers)` in `cmd/cuttle/serve.go`); a fixed
    1 s survives. It matters only for a Windows console close, where the
    drain could take 4.5 s of the 5 s. Hold a handler open in
    `TestShutdownBudgetWindows`, or record the bound through an injected
    shutdown; settle with M5.7 or the next change to serve. Settled in
    TASK-0036: serve calls the proxy's shutdown through an injectable
    `shutdownWithin`, and `TestShutdownBudgetWindows` checks that the
    handlers get 0.5 s on a Windows `SIGTERM` and 1 s on a stop request;
    a fixed 1 s fails it.
  - AM-R2 (nit): a line of 0006 D6 in the paragraph that Q-R8 rewrapped is
    77 characters wide.
  - AN-R1 (from the TASK-0036 review, minor, Windows wording): macOS-only
    texts still show on Windows: the restart banner's `brew services
    restart cuttle` (`internal/admin/shell.go`), "mode 0600" on the
    sign-in page, "Command-Enter" in the settings forms, the Live page's
    Interface column, the Connect hint's "interfaces", and the usage text
    of `cuttle interfaces` ("lo0 and utun"). Fix them in code before the
    first Windows release (M5.6); the guide (M5.5) describes restarting.
    Settled in TASK-0038: each text takes its Windows form from the
    `Platform`, as design 0011 D9's platform texts table lists, and the
    `cuttle` usage's `status` entry no longer lists interfaces there;
    `TestAdminPlatformWording` and `TestUsagePlatform` check both forms,
    and the macOS pages and usage stay byte-identical.
  - AN-R2 (nit): a zero `sysx.Platform` means "no interface selection" in
    `config.ParseFor` but `sysx.Host()` in `admin.Options`; default zero to
    `Host()` in config as well, or document the difference. Settled in
    TASK-0038: `sysx.Platform.OrHost` reads the zero Platform as
    `Host()`, and `ParseFor`, `LoadFor`, `DocOfFor`, `StarterTemplateFor`,
    and `admin.New` use it; no caller passed a zero Platform to config.
  - AN-R3 (nit, docs): the M5.3 note in design 0011's Interfaces block now
    sits under the `internal/admin, M5.4` heading; move it after
    `drainBudget` under `cmd/cuttle`. Settled in TASK-0038.
  - AN-R4 (note for M5.7): `Parse`, `Load`, `DocOf`, `prepareServe`, and
    `admin.New` with a zero Platform use the host platform, so on the
    Windows runners every test that expects darwin interface validation
    gets the D9 refusal; pin those tests to `sysx.Darwin` or skip them on
    Windows. Since TASK-0038 (AN-R2) `ParseFor`, `LoadFor`, and
    `DocOfFor` with a zero Platform do the same. Settled in TASK-0039:
    the admin fixture (`newFixtureAt`) and its fake backend, and the
    `config.Parse`, `Load`, and `DocOf` calls of the admin, proxy, and
    `cmd/cuttle` tests and of the config tests whose samples hold
    interface keys, pass `sysx.Darwin`; a scratch run on macOS with the
    zero and host Platform of validation and wording forced to Windows,
    and the Winsock errno table, failed no test but the four that compare
    with `sysx.Host()` itself. `TestConfigInterfacesUnavailableHost` keeps
    the host calls on purpose.
  - AO-R1 (from the TASK-0038 review, nit): the Windows key name should be
    "Ctrl+Enter", as Windows UI text and 0011 write "Ctrl+C"
    (`internal/admin/wording.go`, the D9 platform texts table). Settled in
    TASK-0039: the Windows review shortcut, 0011 D9's platform texts
    table, and 0009's wording paragraph say Ctrl+Enter.
  - AO-R2 (nit, the rest of AN-R2): a zero `sysx.Platform` still means "no
    interface selection" in `usageFor`, `cmdInterfaces`,
    `interfaceSourceFor`, and the admin fixture `withExampleOn`, and darwin
    in `sysx.CheckPathFor`/`CheckFileFor`, `netx.errnoTable`, and
    `paths.flavorFor`; production passes `Host()` everywhere. With AN-R4
    in M5.7: either every `…For(p)` uses `OrHost`, or the zero Platform is
    documented as valid only in config and admin. Settled in TASK-0039:
    every function that takes a Platform reads the zero value as
    `Host()`: `runFor`, `usageFor`, `cmdInterfaces`, `prepareServeFor`,
    `interfaceSourceFor`, admin's `wordingFor` and the `withExampleOn`
    fixture, `sysx.CheckFileFor`, `CheckPathFor`, `syncDirFor`, `replace`,
    and `crashOutputFor`, `netx.errnoTable`, `paths.flavorFor`, and
    `stats.dirWarningFor`; the `sysx.Platform` doc comment says so. No
    caller passed a zero Platform, so no behavior changed.
  - AP-R1 (from the TASK-0037 review, nit, research first): Smart App
    Control in Evaluation can turn itself On later, after which unsigned
    cuttle and its logon task stop starting; research 0004 does not cover
    it. Confirm, then add it to the guide's unsigned-binaries section.
  - AP-R2 (nit, research first): the guide and 0011 D11 say revocation
    fetches do not go through cuttle; research 0004 §12 infers that with
    the system proxy pointing at cuttle they arrive as plain `http://`
    requests. Settle the wording with the research.
  - AQ-R1 (from the TASK-0037 re-check, minor, before the first Windows
    release): 0011 D11's Remove section still says that the `cuttle`
    directories of non-default `XDG_*` values remain, which contradicts
    the guide's new Remove block.
  - AQ-R2 (minor, before the first Windows release): checklist A24's
    pre-check does not look for `XDG_*` variables set for the account;
    with one set, A22 step 4 edits a file that `serve` never reads and A24
    part 2 leaves A22's files. Add `Get-ChildItem Env:XDG_*` to the
    pre-check and skip A24 and A22 when it lists one.
  - AQ-R3 (nits, before the first Windows release): the guide's variable
    Remove block should use `-LiteralPath` and skip non-absolute values;
    A22 step 4's expected text can quote `rule[1].check_invalid: unknown
    key`; the QuickEdit part of A9 and the guide's note should use a local
    target such as `http://127.0.0.1:9/` (a buffered 502) rather than a
    site that happens to answer chunked; A24 part 2 should say where to
    continue; the guide's line 75 note now applies to A24 too; 0011 D13
    step 4 and D15 should say the user also sends the guide's link at the
    tag.
  - AR-R1 (from the TASK-0039 review, minor, test gap, privacy): on Windows
    `testenv.CheckPrivateFile` and `CheckPrivateDir` check only the
    `OwnerOnly` and `PrivateDir` rules, which a DACL inherited from the
    workflow's private `%TEMP%` also passes; a creation path that skips
    `sysx.OpenPrivate` would pass Windows CI. Also require a protected DACL
    with no inherited entries, keeping SQLite's `-wal`/`-shm` files on the
    plain rule.
  - AR-R2 (nit): `windows-test.yml` has `cancel-in-progress: true`, so a
    second push or dispatch on `main` can cancel the H18 run of an earlier
    landing; use `cancel-in-progress: false`.
  - AR-R3 (nit): `tools/testsummary` stops reading after a scanner error,
    so `go test` blocks and the job fails only at its timeout; drain the
    reader with `io.Copy(io.Discard, r)`.
  - AR-R4 (nit): a skip without a reason is listed but does not fail the
    run; optionally exit 1 on one.
  - AR-R5 (nit): `cmd/cuttle/notsynced_test.go` repeats the
    `testenv.NoDirSyncFailure` text as a literal.
  - AS-R1 (from the TASK-0040 re-check, nit): `TestReleaseWorkflowInputs`
    supplies `EVENT`, `RUN_REF`, `INPUT_REF`, and `INPUT_DRY_RUN` itself
    and never checks the validate step's `env:` mapping in
    `windows-release.yml`; a drift there would go unseen, though most
    plausible drifts fail every run closed.
  - AT-R1 (from the TASK-0041 review, minor, safety of the test helper):
    `testenv` `inRuntimeDir` accepts, by its lexical branch, a `TMPDIR` or
    `XDG_RUNTIME_DIR` override that leads outside the sandbox's run
    directory through a symlink inside it; such a link to the real
    `$TMPDIR` would let a test dial the installed service's socket. No
    test makes one. Require the real path of the longest existing
    ancestor to lie inside `realPath(RuntimeDir)`.
  - AT-R2 (nit): the guide's Troubleshooting entry for `control socket
    unavailable` does not list a missing `XDG_RUNTIME_DIR` folder.
  - AT-R3 (nit): the 0011 Failure behavior row on a too-long socket path
    does not cover a set but unusable `XDG_RUNTIME_DIR`.
  - AT-R4 (nit): `checkRuntimeDirFor` reports every `os.Stat` error as
    "missing" (ENOTDIR included), and the label now reaches the commands'
    messages.
  - AT-R5 (nit): serve logs WARN for an unusable `XDG_RUNTIME_DIR` but
    ERROR, without `path`, for a too-long fallback path, and its `started`
    line shows `control=<path>` when there is no socket.
  - AU-R1 (from the TASK-0042 producer, nit): designs 0002 to 0009 and
    their rows in the design index still read Proposed, although M1, M2,
    M3.1, and M4 landed on them. Mark each accepted with the task that
    landed it, as TASK-0042 did for 0010 and 0011.
  - AV-R1 (from the TASK-0044 iteration 2 re-check, minor): design 0012
    D8 starts no recheck when the demoted interface cannot carry the
    connected address's family. A list whose demoted interface has
    IPv4 only, before a dual-stack carrier, with IPv6 connecting first
    every time, therefore keeps the demotion with "recheck due"
    indefinitely, and D9's "the cap bounds how long traffic stays on
    the next interface" does not hold there. State the limit in D8, D9,
    and Consequences (stage B). A fallback such as a real attempt after
    a full cap without a qualifying dial would reopen the user's
    decision that a demotion ends only on confirmed recovery. Settled in
    TASK-0046: 0012 D8 states the limit, without a fallback, and D9 and
    Consequences point to it.
  - AV-R2 (minor, stage B): 0012 Interfaces under-specifies
    `Monitor.Context()` and the canceled recheck. The monitor starts a
    new run with a new cancel after a reload removes and re-adds every
    definition, so `Context()` must return the current run's context.
    `EndRecheck` needs a release-only outcome for a canceled recheck,
    so that `context.Canceled` never counts as inconclusive. Add a K4
    case: remove every definition, add them back, demote, and see a
    recheck run. Settled in TASK-0046: `Context()` returns the current
    run's context, `RecheckCanceled` only releases the reservation, and
    K4 has the case (0012 D8, Interfaces).
  - AV-R3 (nit, stage A): 0012 D10's explain line appends
    `(bind_private)`, which changes `cuttle explain` for existing
    `bind_private` rules. Record it under 0010 D9 and in P7, or drop
    the suffix there. Settled in TASK-0045: the line names no key, so
    it stays the same for a `bind_private` rule; 0012 D10 and 0010 D9
    say so.
  - AV-R4 (nit, stage A): 0012 D11 defines the `failover_private` error
    for a table without `bind_private = true`, but also gives it to an
    `upstream:` rule that sets `bind_private = true`. Define the
    trigger as "without a valid `bind_private`" and word the message so,
    or suppress it when `bind_private` already has an error. Settled in
    TASK-0045: the trigger is "without a valid `bind_private = true`",
    and where `bind_private = true` has its own error the message reads
    `needs a valid bind_private; fix its error first` (0012 D11).
  - AV-R5 (nit, stage B): 0012 "Changes to other records" misses the
    0008 D8 target-case row "Once per demotion period" and the 0008
    Consequences sentences "cannot tell either case without probes" and
    "for 30 s"; the replacement 0003 D5 row should keep "the hold (D8)
    learns only from client requests". Settled in TASK-0046: the list
    names them, and 0008 and 0003 carry the changes.
  - AV-R6 (nit, device check X1): the recovery line compares step 7's
    `route -n get <U>` with step 1's whole answer, but traffic can leave
    a cloned host route with the same gateway and interface. Compare the
    gateway and interface, or check that the dead next hop is absent.
  - AV-R7 (nit, stage A): 0012 D13's remote-client bullet says reach is
    unchanged; with a list that mixes networks, `failover_private` can
    reach a different host at the same private address. Point the
    bullet to D3's "Which network a failover reaches", as the upstream
    chain bullet does. Settled in TASK-0045.
  - AV-R8 (nit, stage A): 0012 assumption A4 names device check step 2
    as its check, but a sandbox `cuttle serve` started from Terminal is
    exempt from local network privacy; name G5 as the evidence. Settled
    in TASK-0045.
  - AW-R1 (from the TASK-0046 iteration 2 re-check, nit): when the file
    sets `proxy.interface_recheck_max` to an invalid value, such as
    `"500ms"` or an integer, beside an `interface_demotion` above the
    default cap, the error comes with a second warning that describes the
    5 min default as the cap. Set the "key is set" flag only when the
    value parses (`internal/config/validate.go`).
  - AX-R1 (from the TASK-0047 review, nit, docs): the ROADMAP M1.5 "Done
    when" text still says an interface is "demoted for 30 s in every
    list" and that upstreams bind only their public addresses; design
    0012 revised both. Mark the row as the M1.5 criteria of its time, or
    point it to 0012.
  - AY-R1 (from the `windows-test` run on the 0.4.0 push, minor, test):
    `TestWatchProcessWindows` failed once on the Arm64 runner with
    "watched the exited pid": after the child exited and the test closed
    its handles, `WatchProcess` still opened the PID and `Wait(0)`
    reported the exit, because another handle kept the process object.
    The check fails on an exited process object, which Windows keeps
    while any handle is open; fail only on a still-running reuse, or
    retry after a short wait. `internal/sysx` was unchanged since 0.3.0.
    The rerun failed the same way, so TASK-0049 takes it. Settled in
    TASK-0049: the Windows watch refuses a handle that is already
    signaled, as darwin's kqueue refuses an exited process, and the test
    checks the exited PID while its own handles keep the object, so the
    PID names no other process.
  - AZ-R1 (from the TASK-0050 iteration 2 re-check, minor, device
    check RD1): RD1 now names the gateway `rdg.cuttle.test` through a
    hosts entry instead of `localhost`. With Windows App's "Use system
    proxy configuration" on, the gateway connection may go to the Mac's
    installed cuttle as a `CONNECT` to that name, which resolves to a
    loopback address and is refused or routed elsewhere; the
    `kind=channel` evidence prevents a false pass, but the step fails
    for a reason unrelated to the gateway. RD1 step 2 should record the
    setting and turn it off for the run, or record W5 when it is on.
  - AZ-R2 (from the TASK-0050 iteration 2 re-check, nit, docs): the
    third row of 0013 D6's table still reads "The mode's check below"
    although modes are gone; say "Accept any credentials below".
    Settled in TASK-0052: the row reads "Accept any credentials below".
  - AZ-R3 (from the TASK-0050 iteration 2 re-check, nit, M6.2 test):
    RG1 lists the never-set CHALLENGE flags as `NEGOTIATE_IDENTIFY`,
    `LM_KEY`, OEM, and undefined bits, while D6 also names
    `NEGOTIATE_DATAGRAM` and the reserved bit; the exact-value case
    uses FreeRDP's flags, which lack `0x40`, so an implementation that
    echoed `DATAGRAM` would pass. Add a NEGOTIATE with `0x40` set.
    Settled in TASK-0052: `TestNTLMChallenge` checks FreeRDP's flags with
    `0x40` added and other NEGOTIATEs that set it, and RG1 names
    `NEGOTIATE_DATAGRAM`.
  - AZ-R4 (from the TASK-0050 iteration 2 re-check, nit, docs): 0013
    Consequences says an idle session sends a keepalive every minute
    through every hop; that holds for OUT only, and IN depends on
    assumption A10, as D9 says. Align the wording. Settled in TASK-0052:
    the bullet names OUT and leaves IN to A10 and D9.
  - BA-R1 (from the TASK-0051 review, minor, config): the check that
    refuses an upstream address equal to one of this instance's
    listeners (`internal/config/validate.go`) looks only at
    `proxy.listen`; an upstream pointed at a forward listener makes each
    forward connection's synthetic `CONNECT` land on another forward
    connection, multiplying one client connection up to
    `proxy.max_connections`. 0004 D4's wording covers every listener;
    include the forward listeners. Settled in TASK-0052: the check also
    refuses an upstream at a forward's or the RD Gateway's listener,
    with the sample `upstream-own-listeners.toml`, and 0004 D4 says so.
  - BA-R2 (from the TASK-0051 review, nit, M6.4): `keyPage` in
    `internal/admin/overview.go` has no case for `forward`, so the
    restart-required link for a forward falls back to `/general`, where
    forwards cannot be edited. Point it to `/settings` until M6.4's
    Forwards page exists, then to that page. Settled in TASK-0054:
    `forward` links to `/forwards` and `rd_gateway.listen` to
    `/rd-gateway`, in the overview's summary and as actions of the
    restart banner, checked by `TestAdminRDGatewayTraffic` (proven by
    mutation).
  - BB-R1 (from the TASK-0052 review, minor, M6.3): a client whose
    unauthenticated IN or OUT legs declare a body length and send no
    body cannot complete NTLM: Go closes the connection after the `401`
    when the unread body is 256 KiB or more, and waits for a small one.
    FreeRDP sends its legs without a body, and a cheap fix does not
    exist. Add the request's body framing (`none`, `length`, `chunked`)
    to the debug `rd gateway request` line so that RD1 and RD2 record
    it, including the framing of the resent IN. Settled in TASK-0053:
    the line has `body` (`none`, `length`, `chunked`), the resent IN
    logs its own line with `resent=true` and `body`, 0013 D13 says so,
    and `TestRDGatewayRequestFraming` checks each form.
  - BB-R2 (from the TASK-0052 review, minor, test): two behaviors have
    no test that fails when they break: server keepalives written off
    the timer goroutine (`internal/rdgw/session.go`), so that a client
    that stops reading OUT cannot hold its session past the idle limit,
    and the per-request source re-check (`admitted` in
    `internal/rdgw/gateway.go`). Add a test for each. Settled in
    TASK-0053: `TestRDGatewayBlockedOut` (a client that stops reading
    OUT while the target sends 64 MiB) and `TestRDGatewayRequestSources`
    (a reload that removes the source closes the kept-alive connection
    at its next request), each proven by mutation.
  - BB-R3 (from the TASK-0052 review, nit, docs): the status fields
    `certificate.uncovered` and `listener.since` appear neither in 0013
    D13's JSON example nor in 0006 D4's field list. Settled in
    TASK-0053: 0013 D13 has a second example with both, and 0006 D4
    lists them.
  - BB-R4 (from the TASK-0052 review, nit now, M6.3): `channelOpener.Open`
    (`internal/proxy/rdgateway.go`) treats every action other than
    `block` and `direct` as an upstream; once M6.3 adds the `rd-gateway`
    action, a channel decided by it would dereference a nil upstream in
    the IN goroutine and end the process. Refuse it with `0x800759DA`
    as D10 requires, with a test. Settled in TASK-0053: the opener
    refuses `rd-gateway` with outcome `blocked`, status `403`, and
    `0x800759DA`, answers any other unknown route as an internal error,
    and `TestRDGatewayHandoff` checks the refusal (proven by mutation).
  - BB-R5 (from the TASK-0052 review, nit, M6.4): D12 says the admin
    settings validator shows the certificate warnings, but
    `certificateWarnings` lives in `cmd/cuttle` and only `cuttle check`
    uses it; move it to a shared package when the admin page needs it.
    Settled in TASK-0054: `rdgw.CertificateWarnings` and `rdgw.ReadLeaf`
    serve `cuttle check`, `cuttle rd-gateway`, and the admin's validator,
    whose file report and candidates add the warnings
    (`TestCertificateWarnings`; `TestAdminRDGateway`, proven by
    mutation).
  - BB-R6 (from the TASK-0052 review, nit, logging): the `listener bound`
    line of the RD Gateway listener after a retry carries the
    `listener` key twice (`internal/proxy/proxy.go`). Settled in
    TASK-0053: the line carries `listener=rd_gateway` once, checked by
    `TestRDGatewayListenerRetry` (proven by mutation).
  - BC-R1 (from the TASK-0053 review, nit, implementation): a reload
    that removes `[rd_gateway]` or breaks its certificate between
    `Available()` and the gateway's `refuse()` sends the client `200`
    and then a close, while the decision line says `outcome=ok
    status=200`; `refuse()` can also log "rd gateway removed; restart to
    close its listener" for a handoff, which has no listener
    (`internal/rdgw/gateway.go`).
  - BD-R1 (from the TASK-0053 re-check, minor, 0006 D5 order): `cuttle
    serve` migrates the statistics database before the single-instance
    check (`cmd/cuttle/serve.go`), so a newer `serve` started while an
    older instance runs migrates the database and then exits; the older
    instance keeps writing but runs without statistics after its next
    restart. Migrate only after the control socket is held, or record
    the consequence. Since version 3 (TASK-0065) the older instance no
    longer keeps writing: its 14-value upsert fails at once against the
    version 3 table (BJ-R1). Settled in TASK-0066 where the socket check
    runs: statistics open after the control socket (0006 D5), so a
    second `serve` refused as another instance leaves the database
    unchanged (`TestServeRunningLeavesStats`, proven by mutation); BK-R1
    holds the rest.
  - BD-R2 (from the TASK-0053 re-check, nit, statistics):
    `user_version` is read outside the `BEGIN IMMEDIATE` transaction of
    the migration (`internal/stats/store.go`); harmless for version 2,
    but a later version 3 migration raced by a version 2 binary could
    rebuild the table and set the version back. Read the version again
    inside the transaction. Reachable since TASK-0065 added version 3;
    see BJ-R1. Settled in TASK-0066 (BJ-R1).
  - BD-R3 (from the TASK-0053 re-check, nit, docs): the version 2
    rebuild roughly doubles `stats.db` until incremental vacuum returns
    the pages, the `-wal` stays at the new table's size until cuttle
    stops, and a database far beyond the default bounds would time out
    on every start; say so in 0005 D2. Settled in TASK-0066: 0005 D2
    covers the doubling, the WAL truncation, and a database too large
    to migrate in 10 s.
  - BD-R4 (from the TASK-0053 re-check, nit, M6.4): the Domains route
    list shows `rd-gateway` only when it is already chosen
    (`internal/admin/dashboard.go`). Settled in TASK-0054: the list
    offers it while the running configuration has `[rd_gateway]` or the
    window has rows of the route (`TestAdminRDGatewayRowsOffer`, proven
    by mutation).
  - BD-R5 (from the TASK-0053 re-check, nit, statistics): the
    migration's `BeginTx` error is returned unwrapped, so the log does
    not name the migration. Settled in TASK-0066 (BJ-R4).
  - BE-R1 (from the TASK-0054 prototype check, nit, admin CSS): diff line
    numbers on added lines in the review dialog have 4.25:1 contrast in
    dark mode. Settled in TASK-0054: the line numbers of added and
    removed lines use `--ink-2`, 7.0:1 or more in both appearances,
    checked by `TestContrastTokens` (proven by mutation).
  - BF-R1 (from the TASK-0054 review, minor, admin): the Forwards
    "Target, 24 h" column skips statistics rows folded into `*`, so it
    undercounts on a busy instance while its header says "all
    connections to the target" (`internal/stats/query.go` `HostTotals`,
    `internal/admin/forwards.go`); say so in the column's title. Settled
    in TASK-0065: the column shows the forward's own rows through
    `ForwardTotals`, a fold keeps the forward, and `HostTotals` is gone.
  - BF-R2 (from the TASK-0054 review, minor, admin): when the file has
    `[rd_gateway]` and the running instance has none, the certificate
    panel says "The certificate pair did not load" beside "Not running
    yet"; say instead that cuttle creates the certificate at the reload
    that turns the gateway on (`internal/admin/templates/rdgateway.html`).
  - BF-R3 (from the TASK-0054 review, nit, admin): counter names on the
    Live tiles break mid-word, such as
    `rd_gateway_session_errors_total`.
  - BF-R4 (from the TASK-0054 review, nit, admin): the overview's link
    still reads "Active tunnels" while the Live page says "Active
    connections" (`internal/admin/templates/overview.html`).
  - BF-R5 (from the TASK-0054 review, nit, docs): the column alignment
    of 0013 D13's `cuttle status` text example differs from the code's
    output.
  - BG-R1 (from the TASK-0055 review, medium, not security; partly
    settled): the WebSocket `101` never echoes `Sec-WebSocket-Protocol`,
    even when the client offers `binary`, and nothing turns the form off.
    Device check RD1 run again on 2026-12-02 showed Windows App 11.4.5
    accepting the `101` without the echo; `mstsc` is unverified (RD2).
    Echo `binary` when the client offers it, and add a switch such as
    `rd_gateway.websocket = false` only if a client fails without falling
    back.
  - BG-R2 (from the TASK-0055 review, minor, design): a handed-over
    WebSocket session gets no `1001` close frame at shutdown, because the
    tunnel shutdown closes its connection before `gw.Shutdown`
    (`internal/proxy/proxy.go`); limit D5's `1001` to the listener's
    sessions, or leave WebSocket sessions to `gw.Shutdown`.
  - BG-R3 (from the TASK-0055 review, minor, implementation): the RD
    Gateway's `Shutdown` ends sessions one after another without checking
    its context, and each WebSocket session can wait up to 1 s for a
    pending write and 1 s for its close frame (`internal/rdgw/gateway.go`,
    `session.go`); end them concurrently or bound the loop by the context.
  - BG-R4 (from the TASK-0055 review, nit): a close frame's reason is not
    checked as UTF-8 (RFC 6455 §5.5.1 would answer 1007).
  - BG-R5 (from the TASK-0055 review, nit): a shutdown between
    `attachWebSocket` and the `101` head can write a close frame where the
    HTTP response belongs.
  - BG-R6 (from the TASK-0055 review, nit): a client ping during a channel
    dial is answered only after the dial ends.
  - BH-R1 (from the TASK-0056 review, nit, test): `TestPermissions` in
    `cmd/cuttle/main_test.go` compares `filepath.Rel` results with
    `/`-containing paths; harmless while the binary sandbox skips Windows,
    but a port of the sandbox needs `filepath.ToSlash`.
  - BI-R1 (from device check RD3, medium, design): a loopback forward
    that cannot bind stops `cuttle serve` at start (design 0013 D2, as the
    RD Gateway guide says). On the deployment, a forward on
    `127.0.0.1:443`, which macOS refuses to a user process, took the
    edge's whole proxy down until the forward moved to 8443. Candidates:
    `cuttle check` warns about a port below 1024 on a specific address on
    macOS, and the loopback forward is retried like other forwards
    instead of failing the start.
  - BI-R2 (from the TASK-0059 review, nit): the `[Unreleased]` and design
    notes stated the packet-size cause before a device confirmed it; the
    RD3 rerun on the candidate confirmed it, so the wording stands.
  - BI-R3 (from the TASK-0062 review, nit, design): design 0011 Q1
    alternative (a) says no release has shown a local build reproduced by
    the workflow (V13); 0.3.0 to 0.5.1 each reproduced identically in
    the asset check, and the TASK-0062 review rebuilt v0.5.1 from the tag
    with identical sums.
  - BJ-R1 (from the TASK-0065 review, minor, statistics): BD-R2 is now
    reachable. `migrate` reads `user_version` outside the `BEGIN
    IMMEDIATE` transaction (`internal/stats/store.go` `migrate` and
    `upgrade`). With a version 1 database, a 0.5.x binary that read
    version 1 waits on the lock while this binary migrates to 3, then
    runs its own step to 2 on the version 3 table and commits; the
    result is version 2 without `forward`, and this binary's upserts
    fail (`table host_hour has 14 columns but 15 values were supplied`)
    until its next start migrates again. The window is the whole
    migration, seconds long; no rows are lost. Read the version again
    inside the transaction (equal: done; higher: `ErrNewerSchema`;
    lower: start from it), test the interleaving, and update BD-R1.
    Settled in TASK-0066 for 0.6.0 and later: the version read again
    after `BEGIN IMMEDIATE` decides (`TestStoreMigrationRace`, proven by
    mutation); 0005 D2 states that 0.5.0 and 0.5.1 still decide before
    the lock.
  - BJ-R2 (from the TASK-0065 review, minor, admin layout): with
    interfaces configured, the domains page's Forward select splits the
    From and To date pair: at 1280 px To and Show wrap to a second row,
    and at 390 px the rows become Forward and From, then To and Show
    (`internal/admin/templates/domains.html`). The prototype drew no
    interface or date fields. Keep the date pair on one row. Settled in
    TASK-0066: the date pair wraps as one group (`TestAdminScreensRoute`,
    proven by mutation).
  - BJ-R3 (from the TASK-0065 review, nit, statistics; the open part of
    BD-R3): after the step to version 3 the `-wal` stays about the new
    table's size until cuttle stops (72.8 MB at 720,000 rows, about
    0.2 GB at the 90-day cap), while 0005 D3 says the WAL stays small.
    Run `PRAGMA wal_checkpoint(TRUNCATE)` after the upgrade commits, or
    say so in 0005 D2 and the changelog's Upgrading section. Settled in
    TASK-0066: `wal_checkpoint(TRUNCATE)` after the upgrade commits
    (`TestStoreMigrationWAL`, proven by mutation); BK-R3 holds the rest.
  - BJ-R4 (from the TASK-0065 review, nit, statistics; BD-R5 again):
    the migration's `BeginTx` error is still returned unwrapped
    (`internal/stats/store.go`), so a locked database at start logs
    `context deadline exceeded` or `database is locked` without naming
    the migration. Settled in TASK-0066 (`TestStoreMigrationLocked`,
    proven by mutation).
  - BJ-R5 (from the TASK-0065 review, nit, docs): one line of README's
    statistics paragraph is 98 characters and was not rewrapped.
    Settled in TASK-0066.
  - BK-R1 (from the TASK-0066 review, nit, design): 0006 D5 and the
    comment in `cmd/cuttle/serve.go` say a second `cuttle serve` never
    opens or migrates a running instance's statistics, which holds only
    when the socket check runs. When the second instance's socket is
    unavailable (a runtime directory error, an insecure directory, or
    `EADDRINUSE` in a simultaneous start) or the running instance runs
    without its socket, the second instance still opens and migrates
    the database before its loopback bind fails, and an older running
    instance's upserts then fail. Say "when the socket answers" or
    record the case.
  - BK-R2 (from the TASK-0066 review, nit, statistics): the `noTables`
    check for a version 0 file runs outside the transaction
    (`internal/stats/store.go` `migrate`), so a second opener of a new
    file that loses a microsecond race reports "statistics database has
    tables but no schema version" for that run; the next start works,
    and the old code did the same. Read `user_version` again when the
    check fails, or leave the decision to the check under the lock.
  - BK-R3 (from the TASK-0066 review, nit, statistics): the
    `wal_checkpoint(TRUNCATE)` after a migration waits up to the 5 s
    `busy_timeout` while another process holds a read snapshot (a probe
    took 5.11 s), out of the same 10 s budget as the migration and the
    first prune; if the budget runs out, the prune fails and statistics
    are `unavailable` for that run although the migration committed.
    Only an outside reader such as the `sqlite3` shell causes it. Give
    the checkpoint its own short limit, or state the delay in 0005 D2.
  - BN-R1 (from the TASK-0069 review, nit, implementation):
    `scripts/go-toolchain` refuses only `GOSUMDB=off`; a `GOSUMDB` that
    names another checksum database with its own key is accepted, and
    the go command then verifies the toolchain against that database
    while the `toolchain:` line does not say so. Only the operator can
    set it. Accept only `sum.golang.org` (or `sum.golang.google.cn`),
    or name the database in the `toolchain:` line.
  - BN-R4 (from the TASK-0069 review, nit, docs): the outside tester's
    expected `cuttle X.Y.Z (goA.B.C)` line in `docs/WINDOWS_CHECKLIST.md`
    names "the Go version that built it", which the tester cannot know;
    let the brief or the checklist name the tag's `pinnedGo`. The asset
    check's step 3 already checks the build info.
  - BO-R1 (from the TASK-0070 review, nit, implementation): the header
    of `scripts/release-asset-check` (line 15) still calls the
    `--published` `SHA256SUMS` the one "the tester's hashes matched";
    since TASK-0070 the tester runs after the published check. Reword
    it in the next task that touches the script.
  - BO-R3 (from the TASK-0070 review, nit, docs): partial rewraps left
    short lines in AGENTS.md ("Checkout and landing", a line holding
    only "when") and in design 0011 (the status line and the D13
    decision text). Rewrap them the next time the files change.
  - BO-R4 (from the TASK-0070 review, nit, docs): under Install in
    `docs/WINDOWS.md`, "Build the zips from the tag" still comes before
    "Download and check", although downloading is now the main path;
    swap them at the next guide change.
  - BP-R1 (from the TASK-0071 review, nit, implementation, test gap):
    the phone rule in `internal/admin/static/admin.css` that keeps the
    "Open now" cell of a forward's row inside the two-column grid
    (`.ent.fwd .e-use`) has no check: without it
    `TestAdminScreensRDGateway` still passes, while the same change to
    `.r-traffic` fails it. Assert the cell's width at 390 px the next
    time that test changes.
- Next action: orchestrator — include the open items (V5, V8, V11, P1,
  W1–W3, Z4, G2, P-R4–P-R6, Q-R2, Q-R3, Q-R6, Q-R7, S-R1–S-R2,
  X-R1–X-R5, Z-R7, AE-R1, AJ-R2, AJ-R5, AJ-R6, AK-R3,
  AK-R5, AL-R2, AM-R2, AP-R1–AP-R2, AR-R1–AR-R5, AS-R1, AT-R1–AT-R5, AU-R1, AV-R6, AW-R1, AX-R1, AZ-R1, BC-R1, BF-R2–BF-R5, BG-R1–BG-R6, BH-R1, BI-R1, BI-R3,
  BK-R1–BK-R3, BN-R1, BN-R4, BO-R1, BO-R3, BO-R4, and
  BP-R1) in the
  briefs of the stages they affect; the producer closes each item with
  the commit that settles it. TASK-0066 settled BD-R1–BD-R3, BD-R5,
  BJ-R1–BJ-R5, and Q-R4. TASK-0065 settled BF-R1. TASK-0063 settled BI-R4, the
  proxy option for Windows App (W5 held in RD3); TASK-0060 settled BI-R2;
  TASK-0054 settled BA-R2, BB-R5, BD-R4, and
  BE-R1; TASK-0053 settled BB-R1–BB-R4 and BB-R6;
  TASK-0052 settled AZ-R2–AZ-R4 and BA-R1;
  TASK-0049 settled AY-R1; TASK-0046 settled
  AV-R1, AV-R2, and AV-R5;
  TASK-0045 settled V12, AJ-R4, AL-R1,
  AL-R3, AV-R3, AV-R4, AV-R7, and AV-R8; TASK-0040 settled AG-R3, AI-R1–AI-R3, and
  AQ-R1–AQ-R3; TASK-0039 settled AK-R2 (the `makePrivate`
  half), AK-R4, AN-R4, AO-R1, and AO-R2; TASK-0038 settled AN-R1–AN-R3;
  TASK-0036 settled AJ-R3 and AM-R1;
  TASK-0035 settled AJ-R1, AK-R1, Q-R8, and
  the `openPrivate` half of AK-R2; TASK-0034 settled AF-R1 and
  AF-R5–AF-R8; TASK-0033 settled AI-R4 and Q-R1; TASK-0031 settled G1,
  AF-R4, and AH-R1–AH-R3; TASK-0032 settled AG-R1, AG-R2, AG-R4, P-R3,
  and P-R7; TASK-0029 settled Z2, Z-R6, Z-R9, AF-R2, and AF-R3;
  TASK-0024 settled Z-R5, AC-R3, AD-R1–AD-R3, and AD-R5; TASK-0023
  settled the W25 case of Y-R3, T-R2, AA-R4, AA-R8, AB-R2–AB-R4,
  AB-R6–AB-R8, AC-R1, AC-R2, and AC-R4; TASK-0022 settled
  Z-R4, AA-R7, U-R2, and T-R1; TASK-0021 settled AA-R1–AA-R3, AA-R5,
  AA-R6, Z-R3, AB-R1, AB-R5, AB-R9, and AB-R10.
  The M1.4 items, R5 with the C13 remainder, the per-request source
  recheck of 0003 D10 with N5, the bind retry of V1, Z3, W-R1, and W-R2,
  are settled in TASK-0007.

## Closed

### OI-0004 — Tap hosting, repository remote, and licence

- Origin: research 0001 [open question 7][r1-oq]; [0006 D8][d6-8].
- Affected milestone: M3.1.
- Iterations used: none; recorded in TASK-0001 iteration 1.
- Responsible step: user decision, then infra.
- Status: closed in TASK-0016: `main` and `v0.1.0` are published at
  `neutrospec/cuttle`, and the formula is in the tap. Rules 1–5 govern
  every later push (AGENTS.md "Checkout and landing").
- Decisions (user, 2026-11-26): the repository is the public GitHub
  repository `neutrospec/cuttle`, the formula goes into the user's existing
  public tap `neutrospec/homebrew-tap` as `Formula/cuttle.rb`, and the
  licence is MIT. K1: the user accepts the home-relative checkout path in
  all six commits, so they are not rewritten. Creating the repository and
  every push still need the user's confirmation at that time.
  Publication of v0.1.0 (user, 2026-11-26): confirmed. The pre-push scan
  of `main` and `v0.1.0` found exactly two matches, both the local
  time-zone marker: blob `66bdffd` (an earlier `internal/stats` test,
  fixed in `5cb88c6`) and the message of `5cb88c6`. Every commit date
  already carries the same offset, which the user accepted, so the user
  accepted both; later scans pass when these two are the only matches.
  Rule 6: the user chose to delete the bundle and `.git/filter-repo/`;
  both were deleted on 2026-11-26.
- Prepared in TASK-0015: `LICENSE` (MIT), the module path
  `github.com/neutrospec/cuttle`, the formula source
  `packaging/homebrew/cuttle.rb`, and `scripts/publish-scan`, which
  settles K2–K4.
- Next action: orchestrator — publish after the user confirms, then copy
  the formula into the tap with the tag tarball's `sha256`. Publication
  follows these rules, because the
  TASK-0003 history rewrite left pre-rewrite history in local refs and
  files:
  1. Before the first push, run `git config --get-regexp '^remote\.'` and
     confirm that no remote has `mirror` set and that there is no push or
     mirror refspec whose source is `refs/*` or `refs/t3/*` (for example
     `+refs/*:refs/*`). The default fetch refspec,
     `+refs/heads/*:refs/remotes/<name>/*`, is fine.
  2. Push only `refs/heads/main` and tags, never `--mirror`, a `refs/*`
     refspec, or anything else that syncs `refs/t3/*`.
  3. Keep `refs/t3/*` private permanently. They contain pre-rewrite
     history, and T3 keeps adding checkpoints that can capture untracked
     files.
  4. The reflogs, `.git/filter-repo/`, the backup bundle, and the commit
     map hold pre-rewrite history. Never copy or share the working folder
     or the bundle. The TASK-0030 rebuild of 2026-11-28 left pre-rebuild
     commits in the reflogs and in the local branches and worktrees that
     started before it; they stay local, and work from those branches
     lands on `main` only by squash.
  5. Before and after each push, run `scripts/publish-scan <remote-url>`
     from the main checkout's root. It checks that the remote serves only
     `HEAD`, `refs/heads/main`, tags, and the `refs/pull/*` refs that
     GitHub serves for pull requests, which it reports on their own line
     (OI-0009, TASK-0068), makes a fresh mirror clone of everything the
     remote serves, pull-request refs included, in a temporary directory
     that it removes on exit, and counts the matches
     of `CUTTLE_PUBLISH_SCAN_PATTERNS` in every blob of the clone (the
     files of every commit, symbolic link targets, binary files, and blobs
     that only a tag points to); the commit messages without the author
     and committer lines; the name and message of every tag object, inner
     tags of nested tags included; the tip tree; every file and directory
     name, also in trees that a tag points to; the ref names; and the
     distinct author, committer, and tagger identities of every commit
     and tag object, pull-request objects included, other than the
     allowed ones (`identity text`). Every
     check uses `/usr/bin/grep -a -i -E` in the C locale, so the pattern
     means the same everywhere; UTF-16 text and compressed content are
     not decoded. Every count must be 0. It also checks that the distinct
     author, committer, and tagger identities of the commits and tag
     objects that `HEAD` or a ref outside `refs/pull/*` reaches are
     exactly `CUTTLE_PUBLISH_IDENTITIES`; objects that only `refs/pull/*`
     reach are left out of this exact-set check but not out of any
     count. It ignores `GIT_DIR` and the other
     variables that would point git at another repository. Both values are
     local, so they live in the untracked root `.env` (see
     [`.env.example`](../.env.example)), and the script reads only those
     two variables from it. `--show` prints the matching lines. Exit
     status 0 is a pass, 1 a finding, and 2 a usage or setup error, such
     as an empty or invalid pattern or a failed clone; the script never
     reports a pass after a failed command. Never point it at the working
     repository's path: a path serves every local ref, `refs/t3/*`
     included. Before the first push, scan exactly what the push will send
     by pushing it to a scratch bare repository first:

     ```sh
     d=$(mktemp -d)
     git init -q --bare -b main "$d/pre.git"
     git push -q "$d/pre.git" main 'refs/tags/*:refs/tags/*'
     scripts/publish-scan "$d/pre.git"
     rm -rf "$d"
     ```
  6. Delete or securely store the bundle and the commit map once the user
     approves.

  Before the first push, also settle these items from the TASK-0003 final
  re-check (K1–K4):
  - K1 (user): an early home-relative checkout path appears in
    docs/TASKS.md in `77530ad` and `c335b45`, which the user accepted, and
    again in `3dccaa7`, `de59bc6`, `0cbc9aa`, and `02a2781`. Ask whether
    the acceptance covers the later four; if not, rewrite them before the
    first push.
  - K2 (infra, required): remove `-I` from both `git grep` calls in rule 5,
    so a hit inside a binary file is counted, and add a count over all
    path names, for example `git rev-list --all --objects | cut -s -d' '
    -f2- | grep -i -E -e "$p" | wc -l`. Settled in TASK-0015 by
    `scripts/publish-scan`. The suggested command misses path names:
    `rev-list --objects` prints each object once, under the first path it
    meets, so a file whose content equals an earlier file's goes unseen,
    which the positive control showed. The script lists every commit's
    tree with `git ls-tree -r -t` instead. The TASK-0015 review (F1, F2,
    F4, F5) then found that `git grep` skips symbolic link targets and
    reads `\b` and similar escapes differently from `grep`, that a
    `GIT_DIR` in the environment redirected the scan, and that blobs and
    inner tags reachable only through tags went unscanned; the script now
    reads every blob and tag object with one `grep`, and positive
    controls cover each case.
  - K3 (infra): run the block in a subshell, stop if the clone or `cd`
    fails, check that the pattern compiles and is not empty, read only the
    one variable instead of `set -a`, and clean up with
    `trap 'rm -rf "$d"' EXIT`. Settled in TASK-0015 by the script, which
    runs as its own process and reads `.env` in a subshell.
  - K4 (infra): check that the set of distinct author, committer, and
    tagger identities is exactly the allowed one, because rule 5 skips
    those lines. Settled in TASK-0015 by the script's identity check.

### OI-0003 — Homebrew and launchd behavior unverified

- Origin: research 0001 [open questions 1, 2, 4, 5, and 8][r1-oq];
  [0006 assumptions][d6-a] C2–C4; [0003 assumption A5][d3-a].
- Affected milestone: M3.1.
- Iterations used: none; recorded in TASK-0001 iteration 1.
- Responsible step: test, with infra for the tap tooling.
- Status: closed in TASK-0016; TASK-0015 settled everything except the
  final P8, which passed after publication.
- Approval (user, 2026-11-26): the M3.1 checks may install a throwaway
  local tap and the cuttle formula, and load and unload the user-level
  agent with `brew services`, including `kill -9` relaunch, provided
  everything is stopped, uninstalled, and cleaned up afterwards, nothing
  else holds `127.0.0.1:3128` during the checks, and the user's own cuttle
  configuration and data are only read.
- Results (TASK-0015, Homebrew 7.0.16, a throwaway tap `cuttle-check/local`
  with a `file://` tarball of the candidate commit, every `XDG_*` of the
  service in scratch directories through `cuttle.env`; details in 0006 D8):
  - Build: `fetch` runs `go mod download` with network access, then
    `go build` runs offline from Homebrew's Go caches; modernc.org/sqlite
    and the other modules build with `CGO_ENABLED=0`; 10 s from source.
  - `brew test` passes. Loopback TCP needs network access in the test
    phase: with `deny_network_access! :test` even `free_port` fails with
    `EPERM`, so the formula declares `allow_network_access! :test` (C2).
  - `brew audit --strict` passes, with no complaint about the `file://`
    URL.
  - P9: `~/Library/LaunchAgents/sh.brew.cuttle.plist`, label
    `sh.brew.cuttle`, with `KeepAlive`, `ExitTimeOut` 15, `ProcessType`
    `Interactive`, both log paths, and the `cuttle.env` values; the
    service serves on `127.0.0.1:3128`, and `cuttle status` paths equal
    `cuttle paths`.
  - P10: `brew services stop` delivered `SIGTERM` 0.33 s after the
    command; cuttle closed an open tunnel (`outcome=shutdown`) and logged
    `stopped` 2 ms after the signal, far inside `exit timeout = 15` (C3);
    `restart` gives a new PID in 0.5 s; after a direct `SIGTERM`
    (`last exit code = 0`) and after `kill -9`
    (`last terminating signal = Killed: 9`) launchd relaunched it at once;
    an invalid configuration exits 1 and is relaunched every 10 s with the
    error in both logs, and the service served again at the first
    relaunch after the fix.
  - P11: a changed `XDG_STATE_HOME` in `cuttle.env` reached the plist and
    the service after `brew services restart`; the CLI with the old value
    printed the per-path mismatch warnings (C4).
  - P12: 24,400 decision lines rotated `cuttle.log` at 10 MiB
    (`cuttle.log.1` 10,485,586 bytes, `rotation failures 0`), while
    `var/log/cuttle.log` held only the start-up configuration errors.
  - 0003 A5: the agent's `rlimit_nofile` is 138,240 (`launchctl limit
    maxfiles` 256 soft, unlimited hard), well above 4,096.
  - Uninstall leftovers: `brew uninstall` does not stop the service; the
    job keeps running from the deleted keg with its plist, and
    `brew services cleanup` skips it as "not managed by `brew services`".
    `launchctl bootout gui/<uid>/sh.brew.cuttle` followed by
    `brew services cleanup` removes it. The README and caveats say to
    stop first. `brew services start` leaves an `sh.brew.cuttle =>
    enabled` record in launchd's override database, which needs root to
    remove and is harmless.
  - Side effects outside the tap: installing a fully qualified tap
    formula, even with `--dry-run`, adds it to `trustedformulae` in the
    user's trust store, and `brew untap` removes it again; `brew test`
    installs Homebrew's own test gems into its vendor bundle.
- Final P8 (TASK-0016, 2026-11-26): with the published tag `v0.1.0` and
  the tap at `c54ee0c`, `brew install --build-from-source
  neutrospec/tap/cuttle`, `brew test cuttle`, and `brew audit --strict
  neutrospec/tap/cuttle` exit 0, and `cuttle version` prints `cuttle
  0.1.0`. The user's service then started under `brew services` and
  routed a direct HTTPS and HTTP request. C1 stays with the T3 baseline
  under Later.
[d3-13]: design/0003-upstream-chaining-and-exposure.md#d13-edge-gateway-and-egress-deployment
[d3-a]: design/0003-upstream-chaining-and-exposure.md#assumptions
[d5-a]: design/0005-statistics-and-admin.md#assumptions
[d6-8]: design/0006-packaging-paths-and-lifecycle.md#d8-tap-and-formula
[d6-a]: design/0006-packaging-paths-and-lifecycle.md#assumptions
[d7-8]: design/0007-test-environment-and-gates.md#d8-client-checks
[d8-a]: design/0008-interface-selection.md#assumptions
[d8-dc]: design/0008-interface-selection.md#device-check-i20
[r1-oq]: research/0001-homebrew-launchd-xdg.md#open-questions
[r2-oq]: research/0002-proxy-chaining-and-interception.md#open-questions
[r3-lnp]: research/0003-interface-selection.md#local-network-privacy
[r3-oq]: research/0003-interface-selection.md#open-questions
