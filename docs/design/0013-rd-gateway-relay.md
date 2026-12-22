# 0013 — RD Gateway relay

**Status** — Accepted (TASK-0050, 2026-12-01, after two review
iterations and the user's answers to the seven
[questions](#questions-for-the-user), recorded in
[Decisions of the user](#decisions-of-the-user)); stages M6.1 (TASK-0051),
M6.2 (TASK-0052), M6.3 (TASK-0053), M6.4 (TASK-0054), and M6.5
(TASK-0055) landed. On 2026-12-02 the user revised Q3 after device check
RD1, which made the WebSocket form stage M6.5 of M6 (TASK-0055; D5,
WS1–WS9).

**Review history** — Iteration 1 was proposed on 2026-12-01; its review
findings F1–F11 and N1–N8 are addressed in iteration 2, together with
the user's answers, which removed the one-account stage and renumbered
the conditional WebSocket stage from M6.6 to M6.5. Research 0005 was
corrected in the same change (its header lists what changed).

**Windows** — the forward and the RD Gateway are portable code and run
on Windows cuttle as on macOS; they add no platform seam (D16).

**Amended** — TASK-0065 (2026-12-15; the user approved the updated
[prototype](0013-prototype.html) on 2026-12-15; implemented by the
same task) gives the statistics a forward key: D13 Statistics replaces
"the statistics have no forward key", D14 shows each forward's own
traffic on the Forwards page and adds a Forwards table to the overview
and a forward filter to the domains page, and
[0005](0005-statistics-and-admin.md) holds the schema step and criteria
S8–S14 and A11–A14.

**Amended** — TASK-0071 (2026-12-23; the user asked for the window; the
updated [prototype](0013-prototype.html) awaits the user's approval, and
nothing is built before it) lets the traffic column of the Forwards page
follow a window chosen on the page: D14
[Traffic window of the Forwards page](#traffic-window-of-the-forwards-page),
with criteria A15–A18 in [0005](0005-statistics-and-admin.md).

## Context

Terms are defined in the [glossary](../GLOSSARY.md); this record adds
the terms below, which the glossary takes over when the first stage
lands. Evidence is in [research 0005][r5], which this record follows
unless it says otherwise.

On 2026-12-01 the user asked for cuttle to relay Remote Desktop besides
the HTTPS proxy. The clients are Windows `mstsc` and Windows App on
macOS. They are configured with an RD Gateway, the server role of
MS-TSGU, and cuttle plays that role, so that each target PC is reached
through cuttle's routing. The topology, in the terms of
[0003 D13][d3-13]:

```text
RDP client: mstsc on a Windows PC, or Windows App on the edge machine
  -> edge instance: forward 127.0.0.1:443 (TCP only, no TLS termination)
     its target rdg.internal.example:443 matches rule "restricted"
     -> upstream "gateway" 10.8.0.6:3128: CONNECT rdg.internal.example:443
  -> private link
  -> gateway instance 10.8.0.6:3128: rule "rdg", action rd-gateway
     RD Gateway: TLS with its own certificate for rdg.internal.example,
     NTLM on the HTTP requests, MS-TSGU tunnel and channel
     channel create "pc1.internal.example", port 3389
     -> rules, address policy, interface plan -> direct
  -> target PC pc1.internal.example:3389
```

The names and addresses are placeholders. The RDP session inside the
channel negotiates its own TLS and network level authentication with the
target PC end to end; cuttle relays its bytes and never sees them in
clear text ([research 0005 §3][r5-3]).

Terms used here:

- **RD Gateway.** The MS-TSGU server role. In cuttle, the `[rd_gateway]`
  endpoint of one instance (D4). In the user's topology the gateway
  instance plays it; the edge instance only forwards.
- **Forward.** A `[[forward]]` entry: a listener whose every accepted
  connection becomes one byte stream to a fixed target, routed as a
  `CONNECT` to that target would be (D2).
- **Handoff.** Passing a `CONNECT` tunnel, or a forward's connection, to
  this instance's RD Gateway in process, decided by a rule with the
  action `rd-gateway` (D3).
- **Gateway session.** What MS-TSGU calls a tunnel: the OUT and IN
  connections of one client, paired by `RDG-Connection-Id`, or its one
  WebSocket connection (D5), with their authentication result and
  packet state. This record says gateway
  session so that "tunnel" keeps its cuttle meaning, a `CONNECT` relay.
- **Channel.** The MS-TSGU channel of a gateway session: the byte stream
  to the target PC that a channel create names. A channel is a routing
  decision, like a `CONNECT` (D10).
- **Target PC.** The computer that the RDP session is for.

What research 0005 established and this record relies on:

- The HTTP transport of MS-TSGU is small: OUT and IN requests to
  `/remoteDesktopGateway/`, HTTP authentication on each, eight-byte
  packet headers, and a handful of fixed responses. The two-connection
  form serves every client; the WebSocket form is optional; neither
  client needs RPC over HTTP or the UDP side channel
  ([§1.2][r5-1-2], [§1.3][r5-1-3], [§1.7][r5-1-7]).
- NTLM is the scheme both clients share. A server that accepts any
  credentials needs no password, but its CHALLENGE must look like a
  Windows server's, with the NetBIOS computer and domain names, because
  of the November 2026 Windows updates ([§2.3][r5-2-3]).
- A byte-level forward that maps each client connection to one upstream
  connection preserves NTLM's connection binding and the OUT and IN
  pairing. The OUT connection can stay silent while a session is idle,
  so idle limits along the chain matter ([§8.2][r5-8-2]).
- Today's checks refuse a remote client's `CONNECT` to the gateway
  instance's own addresses, so reaching its RD Gateway needs an explicit
  path ([§8.3][r5-8-3]).
- The certificate must carry the name each client types for the edge,
  and the clients must trust it ([§4.1][r5-4-1], [§8.1][r5-8-1]).

This record designs the forward, the RD Gateway, and the path between
them; their configuration, observability, admin UI, and tests; and the
room for a Microsoft RD Gateway upstream that the user wants later
([research 0005 §9.3][r5-9-3]).

## Decisions

### D1. Scope and placement

- Three additions, each usable alone:
  1. **The forward** (D2), a general TCP forward to a configured name
     and port, routed by the rules. It is not specific to the RD
     Gateway: it carries any TCP service, such as SSH to a host behind
     the gateway instance, or a Microsoft RD Gateway reached by its own
     name ([research 0005 §9.1][r5-9-1]).
  2. **The RD Gateway** (D4–D11), an MS-TSGU endpoint with its own TLS
     certificate, NTLM, the HTTP transport in its two-connection and
     WebSocket forms, the packet state machine, and channels that
     cuttle's routing opens.
  3. **The `rd-gateway` action** (D3), which hands a `CONNECT` tunnel to
     this instance's RD Gateway, so that an edge instance reaches it
     through the existing chain.
- In the user's topology the edge instance runs forwards, and the
  gateway instance runs the RD Gateway with an `rd-gateway` rule. One
  instance can also do both, for clients on the gateway machine's own
  network (Configuration examples).
- The RD Gateway stays apart from the proxy port. It never serves
  `CONNECT` or plain HTTP, and the proxy port never speaks MS-TSGU; the
  only link is the explicit action. A client that reaches a Microsoft
  RD Gateway through cuttle as an HTTP proxy keeps working unchanged
  ([research 0005 §9.3][r5-9-3]).
- Out of scope: checking any account (the user chose to accept any
  credentials, Q1), the UDP side channel, RPC over HTTP, Kerberos and
  the KDC proxy, PAA cookies, Basic and Digest, smart cards, NTLM
  extended authentication (`SSPI_NTLM`), statements of health, consent
  and service messages, reauthentication, server session timeouts, iOS,
  Android, and web clients, `localhost` and IP addresses as gateway
  names (Q2), and a Microsoft RD Gateway upstream of cuttle (room kept,
  D17). The WebSocket form is stage M6.5, which the user asked for on
  2026-12-02 (D5, Q3 revised).
- No new module and no cgo. The code uses `crypto/tls`, `crypto/x509`,
  `crypto/rsa`, `crypto/hmac`, `crypto/md5`, `crypto/sha1`, `net/http`,
  `net/http/httputil`, `encoding/binary`, and `unicode/utf16` from the
  standard library; the test client's NTLMv2 responses also use
  `golang.org/x/crypto/md4`, which cuttle already requires
  ([0002 D1][d2-1]). [0007 E2][d7-ac] keeps holding: `cmd/cuttle` links
  no `golang.org/x/net` package.

### D2. The forward

```toml
[[forward]]
name = "rdg"
listen = "127.0.0.1:443"
target = "rdg.internal.example:443"
```

- **Accept.** A forward's listener follows [0003 D9][d3-9]: an `IP:port`
  literal, never a wildcard; a loopback listener that fails to bind
  stops startup; a non-loopback one requires `proxy.remote.sources` and
  is retried every 30 s while the others serve. Each connection is
  classified and limited on accept as on the proxy port, before a byte
  is read: a peer outside `proxy.remote.sources` is closed and counted
  with `reason="source"` ([0003 D10][d3-10]), and `proxy.max_connections`,
  `proxy.remote.max_connections_per_source`, and the shared warning
  budget of [0003 D12][d3-12] apply.
- **Decision.** The target is decided as a `CONNECT` to it from a client
  of that class, with kind `forward`: the rules in file order, the
  decision lookup, the defaults, `remote-direct`, and the address
  policy of [0003 D11][d3-11] apply unchanged. The port policy of
  [0002 D4][d2-4] step 3 does not: `proxy.remote.ports` limits the
  ports that remote clients choose, and a forward's client chooses
  nothing; the operator named the port. There is no `Via` and so no
  loop check at this hop; the next cuttle hop checks the `Via` entry
  that this one adds.
- **Execution.**
  - `direct`: dial as [0002 D5][d2-5] does, with the interface plan of
    [0008 D7][d8-7] and [0012][d12].
  - `upstream:<name>`: the hold of [0003 D8][d3-8], then a `CONNECT`
    with a **synthetic head**: `CONNECT <target> HTTP/1.1`, `Host:
    <target>`, and, on a `disclosure = "via"` upstream, cuttle's `Via`
    entry, and nothing else, since there is no client request to copy
    fields from. A `none` upstream thus gets no disclosure field and no
    `User-Agent`. `<target>` is the normalized authority
    ([0002 D3][d2-3]). Any 2xx establishes the stream, as in
    [0003 D3][d3-3].
  - `block`: close the connection.
  - `rd-gateway`: hand the connection to the RD Gateway (D3).
- **Relay.** Once the route is established, the tunnel relay of
  [0002 D5][d2-5] runs: 32 KiB buffers, half-close, `proxy.idle_timeout`.
  cuttle reads nothing from the client before that; bytes the client
  sent meanwhile, such as a TLS ClientHello, wait in the socket and are
  relayed first. Bytes are counted as for a tunnel ([0002 D7][d2-7]).
- **One to one.** Each accepted connection gets its own outbound
  connection, which is never pooled, reused, or shared, so NTLM's
  connection binding and the OUT and IN pairing survive the forward
  ([research 0005 §8.2][r5-8-2]).
- **Failure.** A forward has no response in which to report a failure:
  a refused decision or a failed dial closes the client connection
  without a byte, and the decision line explains it (D13). An RDP client
  then reports a generic connection error.
- **The original client.** The edge's decision line names the original
  client's address. No later hop can learn it: the forward adds nothing
  to the stream, and inside TLS nothing could be added
  ([research 0005 §8.3][r5-8-3]).

### D3. The `rd-gateway` action

A remote client's `CONNECT` to the gateway instance's own address or
loopback is refused by design ([0003 D10][d3-10], [D11][d3-11]), and
exposing the RD Gateway on the private link would need a second port and
a link that routes the edge to it. The explicit path is a rule action:

```toml
[[rule]]
name = "rdg"
hosts = ["rdg.internal.example"]
ports = [443]
action = "rd-gateway"
```

- `action = "rd-gateway"` is valid only in a `[[rule]]` and only while
  `[rd_gateway]` is configured; `proxy.default` and
  `proxy.remote.default` never take it (D12). The keys that require
  `direct` stay refused on such a rule.
- A `CONNECT` decided `rd-gateway`, after the loop check of
  [0002 D4][d2-4], gets exactly `HTTP/1.1 200 Connection
  established\r\n\r\n`. cuttle then hands the client connection, with
  any bytes the client pipelined, to the RD Gateway, which runs the TLS
  handshake on it. Nothing is dialed, and there is no destination to
  check; a lookup happens only when an earlier address rule made the
  decision lookup.
- A forward's connection decided `rd-gateway` is handed over the same
  way, without the `200`.
- A plain-HTTP request decided `rd-gateway` gets `400` with
  `Proxy-Status: <name>; error=http_request_error` and the body
  `cuttle: the RD Gateway takes only CONNECT tunnels (<target>)`, outcome
  `bad_request`.
- The port policy, the remote default, and the rest of the evaluation
  apply as to any `CONNECT`; port 443 is in the default
  `proxy.remote.ports`.
- The handed-over connection keeps its source class and client address.
  For the RD Gateway it is a connection like one on its own listener
  (D4); a remote client's channels are then decided for a remote client
  (D10).
- The tunnel's decision line is written when the RD Gateway closes the
  connection; its bytes are those of the TLS stream, its route
  `rd-gateway` (D13).

The action keeps the decision where operators read decisions: in rule
order, in `cuttle explain` and Test a URL, in the decision log, and in
the statistics. D10 and D11 of 0003 gain no exception, and no dial ever
reaches the instance's own addresses.

### D4. The RD Gateway endpoint

- `[rd_gateway]` (D12) enables the RD Gateway for handoffs. `listen`,
  optional, adds a TCP listener of its own for clients that reach the
  instance directly, such as clients on the gateway machine's own
  network. It follows the listener rules of [0003 D9][d3-9], and each
  connection is checked on accept, before TLS starts, exactly as on the
  proxy port: a peer outside `proxy.remote.sources` is closed and
  counted with `reason="source"` ([0003 D10][d3-10]), and
  `proxy.max_connections`, `proxy.remote.max_connections_per_source`,
  and the shared warning budget apply ([0003 D12][d3-12]). Handed-over
  connections passed those checks on the listener that accepted them.
- One `net/http.Server` serves both the listener and the handed-over
  connections, through `crypto/tls` with one configuration: TLS 1.2 or
  later with Go's default cipher suites, which overlap what `mstsc`
  takes ([research 0005 §4.1][r5-4-1]); the certificate of D7; no client
  certificates; HTTP/1.1 only, with `NextProtos = ["http/1.1"]` and
  HTTP/2 switched off on the server, because custom methods, hijacking,
  and the upgrade need HTTP/1.1. Server settings as on the proxy port:
  `ReadHeaderTimeout` 30 s, `IdleTimeout` 120 s, `MaxHeaderBytes`
  64 KiB, and `ErrorLog` to the cuttle log at `warn` ([0002 D2][d2-2]).
- The only resource is `/remoteDesktopGateway/` with the methods
  `RDG_OUT_DATA` and `RDG_IN_DATA` (D5). Any other path gets `404`, any
  other method on it `405`. RPC over HTTP, which uses other paths, is
  not offered.
- `Host` and the TLS server name are not checked: they carry whatever
  name the client used for the edge ([research 0005 §8.1][r5-8-1]).
- The endpoint reads `RDG-Connection-Id` or the `ConId` query
  parameter, `Authorization`, the framing fields of the IN request, and
  on `RDG_OUT_DATA` the opening-handshake fields `Upgrade`, `Connection`,
  `Sec-WebSocket-Key`, and `Sec-WebSocket-Version` (D5). It ignores
  `RDG-Correlation-Id`, `RDG-User-Id`, `User-Agent`, `Origin`,
  `Sec-WebSocket-Protocol`, `Sec-WebSocket-Extensions`, and the other
  query parameters of MS-TSGU 2.2.3.3, and logs none of these values,
  the connection id and the key included (D15).
- Responses that cuttle writes before a transport starts carry
  `Content-Type: text/plain; charset=utf-8`, `Cache-Control: no-store`,
  `Content-Length`, and a one-line body, and keep the connection open,
  except those that end it (D5).

### D5. Transport: the two-connection and WebSocket forms

The client opens OUT, then IN ([research 0005 §1.2][r5-1-2]), or one OUT
that it upgrades to a WebSocket ([§1.3][r5-1-3]); each connection runs
the authentication of D6 on its own.

The connection id is `RDG-Connection-Id`, or, when that field is absent,
the `ConId` query parameter of the request target, which MS-TSGU lets a
client send instead of the field ([MS-TSGU 2.2.3.3][tsgu-2233]); the
field wins when both are present. The checks below apply to either.

1. **OUT.** On the authenticated `RDG_OUT_DATA`, the endpoint hijacks the
   connection and writes `HTTP/1.1 200 OK\r\nContent-Type:
   application/octet-stream\r\n\r\n` followed by 10 random bytes, with
   neither `Content-Length` nor chunked encoding; from then on this
   connection carries the server's packets. The 10-byte seed is what
   FreeRDP reads and Windows Server sends; 100 bytes, as the
   specification's text says, would break FreeRDP's parsing
   ([research 0005 §1.2][r5-1-2]). The endpoint creates the gateway
   session, keyed by the connection id, with the connection's source
   class and client address and the authentication result. A missing
   id, one longer than 128 bytes or with a byte outside printable
   ASCII, or one that a live session already holds, gets `400` and the
   connection is closed. After the seed, the endpoint reads OUT only to
   notice that it closes, and discards whatever arrives on it: MS-TSGU
   has the client resend its request on the same connection after the
   OUT `200` as well, and that request carries nothing the server needs
   ([research 0005 §1.2][r5-1-2]).
2. **IN.** On the authenticated `RDG_IN_DATA`, the session with that id
   must be waiting for its IN, and the IN connection must come from the
   same source address as OUT, compared without the port. Otherwise the
   request gets `400` and the connection is closed, and OUT keeps
   waiting. On a match the endpoint hijacks the connection and writes
   `HTTP/1.1 200 OK\r\nContent-Length: 0\r\n\r\n`. The client then
   resends `RDG_IN_DATA` on the same connection, and that request's
   body carries the client's packets: the endpoint reads the resent
   head with `http.ReadRequest` from the hijacked buffered reader and
   reads the packets from its body, chunked as FreeRDP sends it, or
   delimited by `Content-Length`. An authenticated request that already
   carries a body is taken as the resent request: the endpoint still
   writes the same `200` first and then reads the packets from that
   request's body. The end of the body ends the session.
3. Server packets go on OUT; client packets come on IN. Closing either
   connection ends the session (D8).

Under the handoff the source address is the previous hop's, the edge
instance's for both connections, so the source comparison passes and
tells nothing apart, as research noted; it still keeps two clients of
different sources from joining one session ([research 0005 §8.2][r5-8-2]).

**WebSocket.** Stage M6.5, which the user asked for on 2026-12-02
(Q3, revised): device check RD1 showed Windows App 11.4.5 on macOS
asking for the upgrade first, completing NTLM on that request, and
opening the two-connection form only after the `200`. The form saves
one TLS connection and one NTLM exchange per session, and the failed
first attempt; throughput is the same. The two-connection form stays for
clients that do not ask for the upgrade, and for those whose upgrade is
declined.

- **The upgrade.** An authenticated `RDG_OUT_DATA` whose head is an
  RFC 6455 opening handshake ([RFC 6455 §4.2.1][rfc6455-421]) apart from
  its method is upgraded: `Upgrade` lists the token `websocket` and
  `Connection` the token `Upgrade`, without regard to case;
  `Sec-WebSocket-Key` decodes from base64 to 16 bytes; and
  `Sec-WebSocket-Version` is `13`. The endpoint checks the connection id
  as in step 1, creates the session with the same `400`s, hijacks the
  connection, and writes exactly

  ```text
  HTTP/1.1 101 Switching Protocols
  Upgrade: websocket
  Connection: Upgrade
  Sec-WebSocket-Accept: <accept>
  ```

  with CRLF line ends and an empty line after the head, where
  `<accept>` is the base64 of the SHA-1 of the key followed by
  `258EAFA5-E914-47DA-95CA-C5AB0DC85B11`. From then on the connection
  carries the packets in both directions; no IN joins the session, and
  an `RDG_IN_DATA` with its id gets `400` and is closed (`IN for a
  WebSocket session`).
- **Only after authentication.** The `101` answers only the request
  that completes NTLM, as Windows Server answers the last authenticated
  request ([research 0005 §1.3][r5-1-3]); the requests before it get the
  `401`s of D6, whether or not they carry the handshake fields, and the
  connection stays open between them.
- **Declined.** An authenticated `RDG_OUT_DATA` whose `Upgrade` lists
  `websocket` but that fails another check above, such as a missing
  `Connection: Upgrade`, a key that does not decode to 16 bytes, or
  another version, gets the OUT `200` of step 1 and continues in the
  two-connection form, as clients that offered the upgrade do after a
  `200` ([research 0005 §1.3][r5-1-3]; assumption A3).
- **Never on `GET`, never on IN.** `GET` gets `405` before any
  authentication (D4), so a browser's WebSocket API, which sends only
  `GET`, cannot open the RD Gateway; `RDG_IN_DATA` ignores the handshake
  fields and is the IN of step 2, never answered `101`.
- **Client frames** ([RFC 6455 §5][rfc6455-5]). Each must be masked,
  with the RSV bits clear and a defined opcode. Binary frames and their
  continuations carry the packets: their unmasked payloads form one byte
  stream, read as D8 reads IN, so a packet may span frames and a frame
  may hold several packets. A message may be fragmented, and control
  frames may come between its fragments. A payload is read as it arrives
  and never held whole, so a data frame's length is bounded only by
  RFC 6455's 63 bits and the packet limit of D8 bounds what is held.
  Control frames carry at most 125 bytes and are never fragmented.
- **Ping, pong, and close.** A ping gets a pong with its payload; a pong
  is accepted unanswered; both count as client activity for D9's idle
  limit. A client close gets a close with the client's status code, or
  1000 when it carried none, and ends the session as a closed connection
  does.
- **Server frames.** Each server packet goes out as one unmasked binary
  frame with FIN set. When the session ends for another reason, the
  server sends a close with 1002 for a protocol error, 1001 at shutdown,
  and 1000 otherwise, and then closes the connection without waiting
  for the client's close. A write still pending after one second, from
  a client that stopped reading, makes it close the connection without
  the close frame, so that such a client never holds the session open.
- **Errors.** An unmasked frame, a set RSV bit, an undefined opcode, a
  control frame over 125 bytes or without FIN, a continuation without a
  message, a new message inside a fragmented one, a 64-bit length with
  its top bit set, a close with a one-byte payload or with a code that
  RFC 6455 §7.4 does not allow, such as 1005, and a text frame each end
  the session as a protocol error of D8, with the close code 1002, or
  1003 for a text frame, since MS-TSGU sends binary only.
- **Unchanged.** The state machine, the timers and keepalives of D9, the
  channels and the opener of D10 and D17, the source check, the caps,
  and the handoff work on the one connection as on OUT and IN. A
  handed-over WebSocket session has one tunnel, so one `action=rd-gateway`
  line, where the two-connection form has two.
- **Subprotocol.** `Sec-WebSocket-Protocol` is never echoed and no
  extension is accepted. RFC 6455 fails a client only when the server
  selects a subprotocol that the client did not offer
  ([RFC 6455 §4.1][rfc6455-41]), and a filter on
  `Sec-WebSocket-Protocol: binary` in rdpgw cost Windows App its NTLM
  challenge ([research 0005 §1.3, §7.1][r5-1-3]); assumption A11 records
  the open client side.
- **Written in cuttle.** The RFC 6455 server side lives in
  `internal/rdgw` with the standard library, `crypto/sha1` for the
  accept value: `golang.org/x/net/websocket` refuses methods other than
  `GET` and is never linked into `cmd/cuttle`, and a WebSocket module
  would need a design change ([research 0005 §7.3][r5-7-3],
  [0007 E2][d7-ac]).

### D6. Authentication

HTTP authentication with NTLM, on each OUT and IN connection, with state
per TCP connection, as NTLM over HTTP requires
([research 0005 §2.4][r5-2-4]).

| Request | Answer |
| --- | --- |
| No `Authorization`, or a scheme other than `Negotiate` and `NTLM`, such as `Basic` | `401` with two fields, `WWW-Authenticate: Negotiate` and `WWW-Authenticate: NTLM`; any challenge the connection held is dropped |
| `Negotiate` or `NTLM` with a bare NTLM NEGOTIATE message | `401` with `WWW-Authenticate: <the client's scheme> <base64 CHALLENGE>`; the connection keeps the CHALLENGE |
| The same scheme with an AUTHENTICATE message, on the connection that holds the CHALLENGE | Accept any credentials below; success starts the transport (D5), failure answers as the first row |
| `Negotiate` with an SPNEGO token, whose first byte is `0x60` | `401` with only `WWW-Authenticate: NTLM` |
| An AUTHENTICATE without a CHALLENGE on this connection, or a malformed message | As the first row |

- Offering both scheme names and accepting a bare NTLM message under
  each covers FreeRDP and Windows App; Windows' Negotiate package sends
  bare NTLM when Kerberos is not possible, as Windows App did
  ([research 0005 §2.3][r5-2-3]; assumption A2). SPNEGO is not unwrapped:
  completing an SPNEGO exchange with NTLM can require a `mechListMIC`,
  which needs the NTLM session key, and a server that accepts any
  credentials never has the password from which that key derives. The
  `NTLM`-only answer invites such a client to retry with NTLM; check M1
  settles whether `mstsc` ever needs it. If M1 shows that `mstsc` sends
  SPNEGO and does not retry with `NTLM`, the expected mitigation is the
  logon method "Ask for password (NTLM)",
  `gatewaycredentialssource:i:0`, which Client configuration already
  sets; if `mstsc` still sends SPNEGO with it, the fallback is a first
  `401` that offers only `WWW-Authenticate: NTLM`, a small change to
  this table that RD1 and RD2 then check again for both clients; the
  last resort, SPNEGO with a `mechListMIC`, needs one configured account
  and is the extension under Follow-ups.
- **CHALLENGE.** Built like a Windows server's, so that clients updated
  in November 2026 accept it ([research 0005 §2.3][r5-2-3],
  [KB5135557][kb5135557]):
  - Flags: always `NEGOTIATE_UNICODE`, `REQUEST_TARGET`,
    `NEGOTIATE_NTLM`, `NEGOTIATE_ALWAYS_SIGN`, `TARGET_TYPE_SERVER`, and
    `NEGOTIATE_TARGET_INFO`; and each of
    `NEGOTIATE_EXTENDED_SESSIONSECURITY`, `NEGOTIATE_VERSION`,
    `NEGOTIATE_128`, `NEGOTIATE_56`, `NEGOTIATE_KEY_EXCH`,
    `NEGOTIATE_SIGN`, and `NEGOTIATE_SEAL` when the NEGOTIATE asked for
    it. Never `NEGOTIATE_IDENTIFY`, `NEGOTIATE_DATAGRAM`,
    `NEGOTIATE_LM_KEY`, an OEM flag, or a reserved bit. For FreeRDP's
    NEGOTIATE flags `0xE20882B7` this
    gives `0xE28A8235`, the value of a real Windows server that the
    current Windows App accepted, where go-ntlm's `0x62988255` failed.
  - `TargetInfo`: `MsvAvNbDomainName` and `MsvAvNbComputerName` set to
    the instance's NetBIOS name, `MsvAvDnsDomainName` and
    `MsvAvDnsComputerName` set to the instance name, `MsvAvTimestamp`,
    and `MsvAvEOL`. The NetBIOS name is the instance name in upper case,
    cut to 15 characters, such as `CUTTLE-GATEWAY`. The target name is
    the NetBIOS name. The version field, when negotiated, reads 10.0
    with NTLM revision 15.
  - The server challenge is 8 random bytes per CHALLENGE.
- **Accept any credentials**, as the user decided (Q1): every
  well-formed AUTHENTICATE that answers the connection's CHALLENGE
  succeeds, an anonymous one included. Nothing is verified and nothing
  secret is stored, and there is no setting. A client may type any user
  name, with or without a domain, such as `.\user`, which `mstsc` wants
  when the gateway is set in its own dialog
  ([research 0005 §2.6][r5-2-6]). Checking one account with NTLMv2 is
  not built; Follow-ups describe it as a later extension.
- The LM response, the MIC, and the encrypted session key are ignored;
  no channel binding is required, and no signing or sealing follows,
  because NTLM here only authenticates the HTTP connection.
- The result, scheme, user, domain, and workstation as the client sent
  them, stays in memory with the session for its life (D17), and is
  never logged or reported (D15).
- `rd_gateway_auth_total{result}` counts the AUTHENTICATE messages, and
  `failed` the malformed ones and those without a CHALLENGE (D13).
- **Not offered.** Basic needs a second scheme for no client that NTLM
  does not already cover, and it would carry the password, with shared
  credentials the target PC's, in clear text inside TLS
  ([research 0005 §2.5][r5-2-5]). PAA needs an `.rdp` file that carries
  a cookie instead of the gateway typed in the client
  ([§2.2][r5-2-2]). Kerberos needs a domain.
- **Credentials and the target.** With accept-any, a client set to use
  the same credentials for the gateway and the PC, "Use my RD Gateway
  credentials for the remote computer" in `mstsc` or "Use PC Credential"
  in Windows App, gets one prompt; the gateway receives only an NTLM
  response, never the password ([research 0005 §3][r5-3]).

### D7. Certificate

The user asked for a certificate that cuttle generates itself, installed
once in each client's trust store. Research 0005 supports it for both
clients, with one check left (assumption A1), so:

- **A self-signed leaf.** RSA 2048, signed with SHA-256; basic
  constraints `CA:FALSE`, critical; key usage digital signature and key
  encipherment, critical; extended key usage server authentication
  only; the subject alternative names exactly `rd_gateway.names`, all
  DNS names; the subject common name the first name; a random 128-bit
  serial; `NotBefore` one hour before creation; validity 825 days; no
  CRL distribution point, OCSP, or authority information access.
- **Why these fields.** macOS trusts a TLS server certificate only with
  the name in the SAN, SHA-2, RSA of 2048 bits or more, the
  server-authentication usage, and at most 825 days of validity
  ([research 0005 §4.2][r5-4-2]). Microsoft's requirements for a gateway
  certificate ask for the name in a SAN, the server-authentication
  usage, and, if key usage is present, key encipherment, key agreement,
  or data encipherment ([§4.1][r5-4-1]). RSA with key encipherment meets
  that check whether or not the client applies it, where an ECDSA key
  with digital signature alone might not (check M6).
- **Why self-signed rather than a private CA.** Each client installs one
  file either way. A certificate with `CA:FALSE` vouches only for its
  own names: whoever obtains its key can impersonate the gateway names,
  and nothing else. A private CA, once trusted, vouches for any name on
  every client that trusts it, and its key would have to be kept as
  carefully. On revocation, `mstsc` checks the chain below the root,
  and a trusted self-signed certificate is the root, so the question of
  a missing CRL distribution point does not arise; this is an inference
  that check M5 settles ([research 0005 §4.1][r5-4-1]). If M5 shows
  that `mstsc` refuses the self-signed certificate, a follow-up adds a
  generated private CA restricted by name constraints, with a leaf;
  until then the operator can install a pair of their own (below).
- **Storage.** `$XDG_DATA_HOME/cuttle/rd-gateway/`, directory 0700, holds
  `cert.pem` and `key.pem` (PKCS #8), both 0600; on Windows,
  `%LOCALAPPDATA%\cuttle\rd-gateway\` with the private DACLs of
  [0011 D5][d11-5] ([0006 D1][d6-1], [D2][d6-2]). Both are written with
  the atomic write of [0004 D7][d4-7], key first; a pair that does not
  match is refused at load.
- **Creation.** `cuttle serve` creates the pair at start, or at the
  reload that adds `[rd_gateway]`, when none exists, and logs `rd
  gateway certificate created` with the names, the SHA-256 fingerprint,
  `not_after`, and the export command. `cuttle rd-gateway renew` creates
  a new key and certificate for the current `names` and asks a running
  instance to reload through the control socket. That reload is the
  ordinary one of [0004 D6][d4-6]: it applies the whole `config.toml` as
  it is, so any edit saved there since the last reload applies too, and
  a file with errors is refused, which leaves the old pair in use until
  the next successful reload. `renew` says so before it starts, and
  prints the reload's result, its `restart_required` keys and warnings
  included.
- **Loading.** At start and at every reload. The key file must pass the
  private-file check of the admin password file ([0005 D6][d5-6]). When
  the pair cannot be loaded, the RD Gateway is `unavailable` with the
  reason in `cuttle status`, and the proxy serves on. Meanwhile a
  `CONNECT` decided `rd-gateway` gets `503` with
  `error=destination_unavailable` and the detail `RD Gateway
  unavailable`, outcome `unavailable`, and a forward's connection decided
  `rd-gateway` and each connection on the RD Gateway's listener are
  closed at once, with a warning at most once a minute.
- **The operator's own pair.** Any PEM certificate, with its chain, and
  matching key placed in those two files is used as it is. This is the
  way to use a private CA or a public certificate if a client needs
  one; `renew` replaces it.
- **Names.** A certificate that does not cover every entry of `names`,
  which happens after `names` changes, is still served, and `cuttle
  check`, `cuttle status`, the admin page, and a warning at start and
  reload say so with the command that fixes it. Renewing is deliberate,
  because every client must then install the new certificate.
- **Expiry.** The same places warn from 30 days before `not_after`, and
  once it has passed. There is no automatic renewal, for the same
  reason.
- **Export.** `cuttle rd-gateway export [--out FILE]` writes the
  certificate as PEM to standard output or to FILE, mode 0644, and
  prints the fingerprint and the install commands to standard error:

  ```text
  Windows, as the user who runs mstsc:
    certutil -user -addstore Root cuttle-rd-gateway.crt
  macOS, as the user who runs Windows App:
    security add-trusted-cert -r trustRoot -p ssl -k ~/Library/Keychains/login.keychain-db cuttle-rd-gateway.crt
  ```

  Both are the user's own stores and need no administrator; Windows and
  macOS each ask the user to confirm. `-p ssl` limits the macOS trust to
  TLS servers.
- **DNS names only.** The user chose one DNS name, such as
  `rdg.internal.example`, that a hosts entry on each client machine maps
  to the edge: `127.0.0.1` on the edge machine, the edge's LAN address
  elsewhere (Q2). It meets both clients' documented rules, and one SAN
  covers every client ([research 0005 §8.1][r5-8-1]). `names` therefore
  holds DNS names only: an IP literal is a configuration error, since
  whether either client matches an IP address SAN is open and an IP
  literal gives the gateway no server name; `localhost` and a name
  without a dot get a warning, since `mstsc` asks for a fully qualified
  name and whether it takes `localhost` is open (D12).

### D8. Packets and the state machine

Packets follow [research 0005 §1.4][r5-1-4]: an 8-byte header with type,
reserved, and total length, little-endian; strings as a 2-byte byte
count and UTF-16LE including the terminating zero. Client packets are
read as a byte stream across chunk boundaries, or across WebSocket
frame boundaries in that form (D5). A packet shorter than its
header or longer than 65,545 bytes, the largest data packet (an 8-byte
header, a 2-byte length, and 65,535 data bytes), ends the session as a
protocol error.

| State | Client packet | Server answer | Next state |
| --- | --- | --- | --- |
| `handshake` | Handshake request `0x01` | `0x02`: error `S_OK`, version 1.0, server version 0, `ExtendedAuth` 0 | `tunnel` |
| `tunnel` | Tunnel create `0x04`; capabilities and any PAA cookie ignored | `0x05`: status `S_OK`, a tunnel id, and capabilities `HTTP_CAPABILITY_IDLE_TIMEOUT` only | `authorize` |
| `authorize` | Tunnel authorize `0x06`; the client machine name is ignored | `0x07`: error `S_OK`, redirection flags `0x80000000` (all device redirection allowed), idle timeout 0 | `channel` |
| `channel` | Channel create `0x08` | After the channel's decision and dial (D10): `0x09` with `S_OK` and a channel id, or with the error of D11 and no id | `data`, or `channel` after an error |
| `channel` | Close channel `0x10`, after a refused create or before any | `0x11` with `S_OK`; there is no target to close | `closing` |
| `data` | Data `0x0A` | Its payload is written to the target; target bytes go back as `0x0A` packets of at most 4,086 data bytes, 4,096 bytes in all (D10) | `data` |
| `data` | Close channel `0x10` | `0x11` with `S_OK`; the target connection is closed | `closing` |
| `data` | — (the target closed or failed) | The server sends `0x10` with `S_OK` and closes the target connection | `closing` |
| `closing` | Close channel response `0x11`, the answer to the server's `0x10` | None; the session ends | — |
| `closing` | Close channel `0x10` that crossed the server's own | `0x11` with `S_OK`; the session ends | — |
| `closing` | Data `0x0A` or keepalive `0x0D` | Ignored | `closing` |
| Every state after `handshake` except `closing` | Keepalive `0x0D` | None; it counts as client activity (D9) | unchanged |
| any | Another type, a packet out of state, or a malformed one | None: the session ends as a protocol error | — |

- **Version.** The server answers 1.0, the only version clients send;
  `ExtendedAuth` 0 tells a client that asked for smart card, PAA, or
  NTLM extended authentication that none is in use, and such a client
  closes ([research 0005 §1.5][r5-1-5]).
- **Capabilities.** Never health statements, UDP, consent, service
  messages, or reauthentication, so the client tries none of them and
  never opens the UDP side channel ([research 0005 §1.7][r5-1-7]). The
  idle timeout of 0 means none.
- **Ids.** Tunnel ids count up per instance from 1, channel ids per
  session from 1.
- **Closing.** In `closing` the server has sent or answered a close and
  waits for the rest of the exchange: the client's `0x11` after a
  server close, or the client closing its HTTP connections after it got
  `0x11`. The session ends at the first of those, when either HTTP
  connection closes, or 5 s after it entered `closing`. A session also
  ends when either HTTP connection closes or fails in another state, on
  a protocol error, at the setup or idle limit of D9, or at shutdown.
  Ending closes the target connection, if any, and both HTTP
  connections, and writes the open channel's decision line; a refused
  channel's line was written when it was refused (D10).
- **One channel at a time.** After a refused channel create the session
  stays in `channel`, so the client may try again or close
  ([research 0005 §1.4][r5-1-4]). After a channel closes, the session
  ends; Windows clients open a new session for a new connection.
- **Resource names.** The first resource name of a channel create is
  the target; further and alternative names are ignored, since Windows
  clients send one ([research 0005 §6][r5-6]).

### D9. Keepalives, idle limits, and timers

- **Setup timer.** A session that has not reached `data` within 60 s of
  its OUT `200` ends with reason `setup_timeout`; the timer pauses while
  a channel dial runs, which its own timeouts bound. It covers a missing
  IN and a client that stops between packets.
- **Server keepalives.** In `data`, the server sends a keepalive `0x0D`
  on OUT, or in a binary frame on the WebSocket connection (D5), when
  `rd_gateway.keepalive`, default 1 min, has passed without
  any other server packet. `"0s"` turns them off. MS-TSGU lets both
  sides send keepalives on their own timers
  ([research 0005 §1.6][r5-1-6]); none are sent before `data`, where a
  client might not expect them (assumption A5).
- **Client keepalives** are accepted in every state after the
  handshake and never answered. Windows clients send one a minute
  (MS-TSGU note 53); the note lists Windows clients only, so whether and
  how often Windows App on macOS sends them is assumption A10, which RD1
  and RD3 record ([research 0005 §1.6][r5-1-6]).
- **Session idle.** A session ends when neither a client packet, nor a
  WebSocket ping or pong from the client (D5), nor a target byte has
  moved for `proxy.idle_timeout`; the server's own keepalives do not
  count. A client that answers each server keepalive with one of its
  own, as FreeRDP does, or that sends its own every minute, as Windows
  clients do, therefore keeps an idle session open for as long as it
  stays connected; the limit ends only sessions whose client has gone
  quiet as well. `"0s"` turns it off, as for tunnels.
- **Why.** Through the forward, OUT and IN are separate tunnels at every
  cuttle hop, each closed after `proxy.idle_timeout` without bytes in
  either direction ([0003 D7][d3-7]). IN carries the client's
  keepalives; OUT carries only server packets, and an idle target sends
  none, so without server keepalives an idle session's OUT could be
  closed at any hop, or by a middlebox, and the session with it
  ([research 0005 §8.2][r5-8-2]). With them, OUT moves bytes every
  minute at every hop. IN depends on the client: a client that sends no
  keepalives and does not answer the server's, if Windows App is one
  (A10), leaves IN silent while the session is idle, so an idle session
  of that client ends after the shortest `proxy.idle_timeout` along the
  path, one hour by default. In the WebSocket form one connection, so
  one tunnel at every hop, carries both directions: the server's
  keepalives keep it moving at every hop, and the session idle limit
  still counts only the client's packets, pings, and pongs and the
  target's bytes.
- **Budget.** `cuttle check` warns when `proxy.idle_timeout` is not
  longer than `rd_gateway.keepalive` on the same instance. Other hops'
  settings are invisible to it, so the guide states the rule for the
  whole chain: every hop's `idle_timeout` above the gateway's
  `keepalive`, as the default 1 h is.
- **Channel answer time.** The client waits about 90 s for the channel
  response ([research 0005 §1.6][r5-1-6]). The gateway instance's
  connect timeouts bound its dial and stay well below that by default;
  the guide states it.
- No session timeout, reauthentication, or connection timer runs.

### D10. Channels: routing the target

- **Target.** The first resource name and the port of the channel
  create, normalized as a `CONNECT` target is ([0002 D3][d2-3]): a name
  in lower case without a trailing dot, or an IP literal, written with
  or without brackets for IPv6. A name that fails D3, such as a
  U-label, or port 0 is refused (D11) with no lookup and no dial.
- **Decision.** As a `CONNECT` to that target from a client of the
  session's source class, with kind `channel`, through
  `policy.Decide`: the rules, the decision lookup, the defaults,
  `remote-direct`, and then the execution of [0002 D5][d2-5] and
  [0003 D3][d3-3]: a `direct` dial with the address policy of
  [0003 D11][d3-11] and the interface plan, or an upstream `CONNECT`
  with the synthetic head of D2 and the hold, or `block`. A channel
  decided `rd-gateway` is refused, because it would loop into this
  endpoint. The channel response is written after the dial connected
  or failed.
- **The session's class.** A session takes the class of its connection:
  `local` for a loopback client of the listener or for a handoff from a
  local client, `remote` otherwise. In the user's topology every session
  arrives through the edge and is `remote`, so the dial to the target PC
  is judged as a remote client's: it needs `proxy.remote.allow_direct`
  and a `direct` rule that names the PCs with `allow_private` and
  `allow_remote_private` ([0010 D7][d10-7]), and the gateway machine's
  own addresses, loopback, and the private addresses of
  `proxy.remote.sources` stay refused. Treating channels as the gateway
  instance's own traffic would give anyone who passes accept-any
  authentication a local client's reach, private literals without a
  rule included; the class keeps the reach that the operator already
  grants remote clients.
- **Ports.** For remote sessions, `rd_gateway.ports`, default `[3389]`,
  replaces `proxy.remote.ports` as the port policy of a channel; a
  refusal has rule `port`. Local sessions have no port policy, as local
  clients have none. Adding 3389 to `proxy.remote.ports` instead would
  open it to every remote `CONNECT` of the instance, not only to
  channels.
- **Name resolution.** A `direct` channel resolves the name through the
  `Network` in the gateway's network, as research expects
  ([§6][r5-6]); an upstream channel makes no local lookup unless an
  address rule needed one ([0003 D11][d3-11]).
- **Relay.** Client payload is written to the target in order; target
  bytes are read with a 4,086-byte buffer, and each read is sent as one
  data packet, so that a whole data packet, with its 8-byte header and
  2-byte length, is at most 4,096 bytes on both transports. Counted
  bytes are the payload, without packet headers ([0002 D7][d2-7]).
- **Data packet size** (2026-12-02, TASK-0059). The 4,096-byte bound
  replaces the 32 KiB buffer of the first build. In device check RD3
  ([Device checks](#device-checks)), Windows App on macOS reached a PC
  through an edge instance's forward and the gateway instance's RD
  Gateway in the WebSocket form; every session froze right after its
  first screen update, and the client reconnected every 25 to 90 s. Its
  log reported, about once a second, that its gateway receive buffer had
  no space left for the data of the lower layer, and then missed
  heartbeats. Byte counts at the gateway showed both directions relayed
  promptly and intact, and a plain forward to the same PC over the same
  chain did not stall: the client stopped reading the gateway's stream
  after data packets of up to 32,778 bytes. rdpgw, an RD Gateway that
  Windows clients use, reads target bytes with a 4,086-byte buffer and
  so sends data packets of at most 4,096 bytes (`forward` in its
  `cmd/rdpgw/protocol/common.go`, at the commit that
  [research 0005][r5-7-1] read); cuttle takes the same bound. The bound
  is the server's only: client data packets may still carry 65,535 data
  bytes (D8).
- **The opening step** is one interface between the packet state
  machine and the routing (D17): it takes the session and the target
  and returns a byte stream, or the HRESULT for the client after the
  decision line is written.

### D11. Failure mapping

A channel's decision has the outcome that a `CONNECT` with the same
decision would have, and its decision line has the status that such a
`CONNECT` would have received ([0002 D6][d2-6], [0003 D6][d3-6]). The
client receives an HRESULT in the channel response; the values are those
in FreeRDP's `tsg.h` ([research 0005 §1.4][r5-1-4]).

| Outcome | Status | HRESULT to the client |
| --- | --- | --- |
| `ok` | 200 | `S_OK` `0x00000000` |
| `bad_request`: invalid resource name or port | 400 | `E_PROXY_TS_CONNECTFAILED` `0x800759DD`; Windows Server reports an invalid resource name with this code on the RPC transport, in its `HRESULT_CODE` form `0x000059DD`, and the HTTP transport carries full HRESULTs ([research 0005 §1.4][r5-1-4]) |
| `blocked`: rule or default `block`, `port`, `remote-direct`, or a channel decided `rd-gateway` | 403 | `E_PROXY_RAP_ACCESSDENIED` `0x800759DA` |
| `prohibited`: every address refused by the address policy | 502 | `E_PROXY_RAP_ACCESSDENIED` `0x800759DA`, because it is cuttle's policy too |
| `dns_error`, `refused`, `timeout`, `unavailable`, `no_interface`, `upstream_status`, `upstream_protocol` | 502, 503, or 504 as in 0002 D6 | `E_PROXY_TS_CONNECTFAILED` `0x800759DD` |
| `internal` | 500 | `E_PROXY_INTERNALERROR` `0x800759D8` |

Failures outside a channel end the session or the connection without a
channel decision: authentication (`401`, D6), pairing (`400`, D5), the
setup timer, and protocol errors (D8). They are counted (D13) and the
pairing, setup, and protocol cases logged.

### D12. Configuration, validation, and reload

Additions to [0004 D3][d4-3]:

`[[forward]]`, zero or more:

| Key | Type | Default | Applies | Meaning |
| --- | --- | --- | --- | --- |
| `name` | string | required | reload | `^[a-z][a-z0-9-]{0,31}$`, unique; `new` is reserved |
| `listen` | `IP:port` | required | restart | The forward's listener ([0003 D9][d3-9]) |
| `target` | `host:port` | required | reload | The destination, decided as a `CONNECT` to it (D2) |
| `note` | string | none | reload | One line for the operator, at most 120 characters ([0009 D6][d9-6]) |

`[rd_gateway]`, optional; present means the RD Gateway is on:

| Key | Type | Default | Applies | Meaning |
| --- | --- | --- | --- | --- |
| `names` | array of DNS names | required | reload | The names clients use for the gateway; the certificate's SANs (D7) |
| `listen` | `IP:port` | none | restart | A listener of its own; unset, the RD Gateway is reached only through `rd-gateway` rules (D4) |
| `ports` | array of integers | `[3389]` | reload | Target ports of remote sessions' channels (D10); `[]` refuses every remote channel |
| `keepalive` | duration | `"1m"` | reload | Server keepalive interval in `data` (D9), 100 ms–10 min like the other durations; `"0s"` turns it off |

There is no authentication key: the RD Gateway accepts any credentials
(D6).

`[[rule]]` `action` gains the value `rd-gateway` (D3).

The canonical form ([0009 D6][d9-6]) writes `[rd_gateway]` after
`[proxy.remote]` with its keys in the order above, and the `[[forward]]`
tables after the upstreams and before the rules, keys in the order above.

**Errors** ([0004 D4][d4-4]), each with its key path and line:

- A forward without `name`, `listen`, or `target`; a duplicate or
  reserved name; a `listen` that is a host name, a wildcard, or equal to
  a proxy, admin, RD Gateway, or other forward listener; a non-loopback
  `listen` without `proxy.remote.sources`; a `target` that is not a
  `host:port` in the [0002 D3][d2-3] syntax; a `target` whose IP literal,
  or `localhost`, and port equal a forward listener of this instance,
  which would loop.
- `rd_gateway.names` missing, empty, longer than 16 entries, with a
  duplicate, or with an entry that is not a name in the D3 syntax, an
  IP literal included (D7); `rd_gateway.listen` under the forward's
  listener rules; a port outside 1–65535 in `ports`; `keepalive`
  outside its range.
- `action = "rd-gateway"` without `[rd_gateway]`; `proxy.default` or
  `proxy.remote.default` set to `rd-gateway`; on an `rd-gateway` rule,
  the keys that require `direct`, with their existing messages.

**Warnings:**

- An entry of `rd_gateway.names` that is `localhost` or has no dot:
  `clients may refuse a gateway name that is not fully qualified; use a
  DNS name that a hosts entry maps to the edge` (D7).
- `[rd_gateway]` without `listen` and without an `rd-gateway` rule:
  `the RD Gateway is unreachable: it has no listener and no rule hands
  tunnels to it`.
- `proxy.idle_timeout` not longer than `rd_gateway.keepalive`, unless
  either is `"0s"` (D9).
- A forward whose target the rules and default send to `block` for its
  listener's class, decided without a lookup; a target that reaches an
  address rule first gets no warning.
- `cuttle check` also reports, from the files of D7, a certificate that
  does not cover `names`, expires within 30 days, or has expired. The
  admin settings validator shows the same.

**Reload** ([0004 D6][d4-6]):

- A forward's `listen` applies at the next start; a reload that changes
  the set of forward listeners lists `forward` under
  `restart_required`. A listener whose entry a reload removed closes
  each new connection at accept and logs `forward removed; restart to
  close its listener` at most once a minute. `target` and `name` apply
  to the next connection.
- `rd_gateway.listen` applies at the next start and is listed as
  `rd_gateway.listen` while it differs. Every other `[rd_gateway]` key
  applies to the next session or channel; adding or removing the table
  turns handoffs on or off at once, and a listener started with the
  table refuses new connections after a reload removed it.
- The certificate pair is loaded again at every reload (D7).
- Established forwards, gateway sessions, and channels keep the snapshot
  they started with, as tunnels do.

The starter configuration is unchanged; the guide carries the examples.

### D13. Observability

**Decision log** ([0002 D8][d2-8]). New kinds `forward` and `channel`,
and new fields, each only where it applies:

- `forward=<name>` after `kind` on forward lines.
- `session=<id>` after `kind` on channel lines and on the lines of
  tunnels decided `rd-gateway`, once the stream reached a session; the
  id is 8 hexadecimal digits, random per session.
- `hresult=0x…` after `status` on channel lines that did not get
  `S_OK`.

`status` on forward and channel lines is the D11 status. Edge:

```text
time=2026-12-01T09:00:02.104Z level=INFO msg=decision id=5d1e
client=127.0.0.1:50123 source=local kind=forward forward=rdg
target=rdg.internal.example:443 rule=restricted action=upstream
upstream=gateway interface= outcome=ok status=200 up=48211
down=901233 dur=1h2m3.004s
```

Gateway, the handoff of the OUT connection, then the channel:

```text
time=2026-12-01T09:00:02.161Z level=INFO msg=decision id=77a0
client=10.8.0.2:51234 source=remote kind=connect session=c41f9a02
target=rdg.internal.example:443 rule=rdg action=rd-gateway upstream=
interface= outcome=ok status=200 up=2210 down=905120 dur=1h2m2.950s

time=2026-12-01T09:00:02.233Z level=INFO msg=decision id=77a2
client=10.8.0.2:51234 source=remote kind=channel session=c41f9a02
target=pc1.internal.example:3389 rule=work-pcs action=direct upstream=
interface= outcome=ok status=200 up=40112 down=880044 dur=1h2m2.871s
```

A refused channel:

```text
... kind=channel session=9b0d33e1 target=host.example.net:3389
rule=remote-default action=block upstream= interface= outcome=blocked
status=403 hresult=0x800759DA up=0 down=0 dur=0.002s
```

The lines are wrapped here for width. A channel line's `client` is the
OUT connection's peer.

**State lines** ([0006 D7][d6-7]):

- `info` `rd gateway certificate created` with `names`, `sha256`,
  `not_after`.
- `warn` `rd gateway unavailable` with `error`, at start, at reload, and
  at most once a minute while connections are refused.
- `warn` `rd gateway certificate expires soon` or `rd gateway
  certificate expired` with `not_after`, at start and at reload; `warn`
  `rd gateway certificate does not cover names` with the uncovered
  names, likewise.
- `info` `rd gateway auth failed` with `client`, `source`, `scheme`,
  and `reason` (`malformed`, or `no_challenge` for an AUTHENTICATE on a
  connection that holds no CHALLENGE).
- `warn` `rd gateway session error` with `session`, `client`, `source`,
  and `reason` (`pairing`, `protocol`, `setup_timeout`) and a fixed
  `detail`, such as `IN from another source` or `packet type 0x0B in
  state data`.
- `debug` `rd gateway request` per transport request with `client`,
  `method`, `upgrade` (`websocket` or empty), `auth` (`none`,
  `negotiate`, `authenticate`, `spnego`, `other`), `scheme`, the
  NEGOTIATE `flags`, and `body`, the request's body framing (`none`,
  `length` for a `Content-Length` above 0, or `chunked`); the request
  that a client resends on IN after its `200` gets its own line with
  `client`, `method`, `resent=true`, and `body`. A client whose
  unauthenticated requests declare a body that it never sends cannot
  complete NTLM, so the device checks record the framing (OI-0006
  BB-R1). And `debug` `rd gateway packet` per control packet,
  keepalives in both directions included, with `session`, the type, the
  connection it travelled on (`in` or `out`; in the WebSocket form `in`
  for the client's packets and `out` for the server's, on the one
  connection), and for a channel create the number of resource names
  and alternatives. These record what the device checks need (Device
  checks) without a capture, such as the client's keepalives on IN
  (A10).
- `debug` `rd gateway transport` once per session, when its OUT is
  answered, with `session`, `client`, `form` (`websocket` or
  `two-connection`), and `upgrade`: `accepted` for a `101`, `declined`
  with a fixed `detail` such as `no Connection: Upgrade` or `invalid
  Sec-WebSocket-Key` when the request named `websocket` but failed a
  check of D5, or `none`. And `debug` `rd gateway frame` per WebSocket
  control frame with `session`, `opcode` (`ping`, `pong`, or `close`),
  `conn` (`in` from the client, `out` from the server), and a close's
  `code`. Neither line carries a key, a connection id, or another
  field value.
- Forward listeners log `listener bound` and the retry warnings with
  `forward=<name>`, as proxy listeners do.

**Counters** ([0002 D7][d2-7]):

| Counter | Labels |
| --- | --- |
| `decisions_total` | `kind` gains `forward` and `channel` |
| `bytes_total` | `action` gains `rd-gateway`; channels and forwards count like tunnels |
| `forwards_active` | —; open connections of forward listeners, from accept to close |
| `rd_gateway_sessions_active` | — |
| `rd_gateway_auth_total` | `result` = `ok`, `failed` |
| `rd_gateway_session_errors_total` | `reason` = `pairing`, `protocol`, `setup_timeout` |

`tunnels_active` keeps counting `CONNECT` tunnels, the ones decided
`rd-gateway` included.

**Statistics** ([0005 D1][d5-1]). Forwards and channels count as
`connects`, under their target host and route; the route value
`rd-gateway` is new and stays an action of its own. Decided in TASK-0053
iteration 2, replacing "No schema change", which was wrong: the
`action` column's CHECK accepted only `direct`, `upstream`, and `block`,
so the first handoff made every flush roll back. The statistics schema
steps to `user_version` 2 with a table rebuild that widens the CHECK to
`('direct', 'upstream', 'block', 'rd-gateway')`. It runs as a migration
when cuttle opens the database, under the version rules of
[0005 D2][d5-2], in one transaction that keeps every row. A binary that
knows only version 1, such as 0.4.0, then finds a newer database, leaves
it untouched, and reports statistics `unavailable`, as 0005 specifies;
downgrading after an upgrade loses the statistics until the database is
removed or cuttle is upgraded again. The route filter and the queries
of 0005 D9 take `rd-gateway`, and the route totals list it after the
upstreams and before `block`. The gateway instance's totals
show an RDP session twice, once as the TLS stream of route `rd-gateway`
and once as the channel's route, because the RD Gateway ends one stream
and starts another, as two hops would.

A forward's rows also carry its name, in the column `forward` that
schema version 3 adds to the key (TASK-0065, [0005 D1, D2][d5-1]). This
replaces "the statistics have no forward key", under which a forward
that carried Remote Desktop straight to a PC, such as `127.0.0.1:13389`
to `pc1.internal.example:3389`, showed only as connections to that host,
mixed with every `CONNECT` to it, while a session through the RD
Gateway at least had the gateway name as its own host.

- **The value** is the name of the forward whose listener accepted the
  connection, as the configuration in force at the accept names it
  (D12: `name` applies at reload), whatever the route, `rd-gateway` and
  `block` included, and whatever the outcome, so that a refused target
  or a failed dial counts as a connect and a failure under the name.
  `CONNECT` tunnels, the ones decided `rd-gateway` included, plain
  HTTP, and channels have `forward` empty.
- **Bytes** are counted as for any tunnel: a flush samples an open
  forward's bytes into the hour in which they moved, and the completion
  adds the rest and the connect ([0005 D4][d5-4]). A folded row keeps
  the name, so a forward's totals stay exact when its host folds.
- **On a gateway instance**, an edge's forward arrives as a remote
  client's `CONNECT`, so its rows there carry no name; the name stays
  in the edge's statistics, where the forward is. The channels of a
  session that a forward of the same instance handed to its RD Gateway
  carry none either: the forward's own row, of route `rd-gateway`,
  holds the session's TLS stream, and the channel is another stream.
- **Renames and removals.** A reload that renames a forward records the
  next connections under the new name; the earlier rows keep the old
  one, as a renamed rule's do ([0009 D9][d9-9]), and the overview lists
  them under it until retention removes them.
- **Privacy.** The name is the operator's configuration. No client or
  listener address or port is recorded (0005 D1), and the values that
  RG12 and WS7 keep out of the rows stay out.
- **Upgrade and downgrade.** The step to version 3 keeps every row with
  an empty `forward`, so a forward's totals start at the upgrade. A
  release that knows only version 2 (0.5.0 and 0.5.1) or version 1 then
  runs with statistics `unavailable` until the database is removed, as
  for the step to version 2 above.

The Forwards page shows each forward's own traffic over the window
chosen there, 24 hours by default, the overview its totals over the
overview's window, and the domains page filters by forward (D14,
[0005 D9][d5-9]).

**`cuttle status`** ([0006 D4][d6-4]) gains:

```json
"forwards": [{"name": "rdg", "listen": "127.0.0.1:443",
              "target": "rdg.internal.example:443", "state": "bound",
              "since": "2026-12-01T00:00:00Z", "active": 1}],
"rd_gateway": {"state": "serving", "error": "",
               "listener": {"address": "", "state": "none"},
               "names": ["rdg.internal.example"],
               "certificate": {"sha256": "3f9a...", "names": ["rdg.internal.example"],
                               "not_before": "2026-11-30T23:00:00Z",
                               "not_after": "2029-03-04T23:00:00Z",
                               "covers_names": true},
               "sessions_active": 1}
```

With its own listener and a certificate that misses a name of `names`,
`listener` has `since` and `certificate` has `uncovered`; each field is
present only when it applies:

```json
"rd_gateway": {"state": "serving", "error": "",
               "listener": {"address": "127.0.0.1:18443", "state": "bound",
                            "since": "2026-12-01T00:00:00Z"},
               "names": ["rdg.internal.example", "rdg.office.example"],
               "certificate": {"sha256": "3f9a...", "names": ["rdg.internal.example"],
                               "not_before": "2026-11-30T23:00:00Z",
                               "not_after": "2029-03-04T23:00:00Z",
                               "covers_names": false,
                               "uncovered": ["rdg.office.example"]},
               "sessions_active": 0}
```

Each entry of `forwards` is a listener the instance started with, under
the name and target of the entry in effect for its address; its `state`
is that of a proxy listener, or `removed` once a reload removed its
entry, and an entry that a reload added has none until the next start
(D12). `rd_gateway.state` is `off` without the table, `serving`, or
`unavailable` with `error`; the listener's state is that of a proxy
listener, or `none`. Entries of `tunnels` gain kinds `forward` and
`channel`, with `forward` and `session` fields where they apply. The
text form:

```text
forwards    rdg 127.0.0.1:443 -> rdg.internal.example:443 bound, 1 active
rd-gateway  serving through rd-gateway rules, any credentials, 1 session
certificate rdg.internal.example, sha256 3f:9a:..., expires 2029-03-04 (824 days)
```

**`cuttle explain`** ([0006 D3][d6-3]) gains `--forward NAME`, which
explains that forward's target for its listener's class (`--remote`
overrides), and `--channel`, which explains a `host:port` target as a
channel, with `rd_gateway.ports` for `--remote`:

```text
$ cuttle explain --forward rdg
target      rdg.internal.example:443 (forward rdg, local client)
rule        restricted (#1)
action      upstream:gateway -> 10.8.0.6:3128 (disclosure via)
interfaces  system routing

$ cuttle explain --remote https://rdg.internal.example/
target      rdg.internal.example:443 (connect, remote client)
rule        rdg (#1)
action      rd-gateway (this instance's RD Gateway; nothing is dialed)

$ cuttle explain --channel --remote pc1.internal.example:3389
target      pc1.internal.example:3389 (channel, remote client)
rule        work-pcs (#2)
action      direct (allow_remote_private)
interfaces  system routing
address     checked after resolution; allows public and private addresses
```

The action line names the flags in force for the client's class, as
for any `--remote` explanation ([0010 D9][d10-9]); the address policy
still keeps the private addresses of `proxy.remote.sources` out of
reach of remote sessions (D10). The `rd-gateway` action has no
interfaces line, because nothing is dialed; for a plain-HTTP target its
action line says `400`, and for a channel that the RD Gateway refuses
`0x800759DA` (D3, D10). A remote channel refused by its port gets rule
`port (port N is not in rd_gateway.ports)`, and `--channel` exits 1 on a
configuration without `[rd_gateway]`.

### D14. Admin UI

The UI is a finished English product ([0009 D1][d9-1]). The stages that
add the keys (M6.1–M6.3) keep them editable in the Advanced editor and
in the canonical writer, so that no form save drops them, and list them
in a temporary exemption of `TestFormCoverage`; stage M6.4 adds the
pages below, after the user approves a prototype of them, and empties
the exemption. The rule editor's action control gains its option in
M6.3, because a rule with that action must stay editable.

The [prototype](0013-prototype.html) (TASK-0054) draws every screen and
state below with the shipped stylesheet and the rules that M6.4 adds to
it. Its bar switches between an edge instance with forwards and a
gateway instance with the RD Gateway, between the states, between macOS
and Windows, and between light and dark. The user approved it on
2026-12-02, at `2fb62cf`, as the visual reference: where the prototype
and this section differ on appearance, the prototype holds; on
behavior, this section holds, as for [0009][d9-2]'s prototype.
TASK-0065 updates the edge instance's Forwards, Overview, and Domains
screens in the same file for statistics per forward, and adds the
forward `rdp-pc1`, a Remote Desktop port straight to a PC; the other
screens are as approved. TASK-0071 updates only the edge instance's
Forwards screen, with the traffic window; the Domains screen that its
row menu opens is as approved before and draws 24 hours for every
window.

- **Navigation** ([0009 D2][d9-2]): two Configuration pages after
  Interfaces, "Forwards" (`/forwards`) and "RD Gateway"
  (`/rd-gateway`). Forwards shows its count. Either item shows a dot,
  with words for screen readers, while a forward listener retries, the
  certificate needs renewing, or the RD Gateway is unavailable.
- **Route color** ([0009 D11][d9-11]): `--rdgw` is `#8E3584` in light
  and `#E58AD6` in dark appearance, and `--rdgw-soft` `#F7EDF5` and
  `#3B2A39`. The text reaches 6.1:1 on its soft background and 6.4:1 on
  the paper in light appearance, 5.7:1 and 8.0:1 in dark. The badge
  reads `rd-gateway`; the chain's nodes, the action control, the stacked
  bar, the legend, and the traffic bars use the hue.
- **Forwards**: one row per forward with its name and note, then:
  - the listen address with its state: "Bound since …", "Retrying
    every 30 s" with the last bind error, "Removed" for a listener whose
    entry a reload removed, which closes new connections until the next
    start and has no menu, or a Restart badge with "Starts listening at
    the next start" for an entry that has no listener yet; and which
    clients reach it, this machine's for a loopback address and
    otherwise those that `proxy.remote.sources` allows;
  - the target, with the route that the rules give it for the
    listener's class, as Test a URL computes it, and the rule;
  - the open connections and their bytes, from the status's tunnels of
    kind `forward`;
  - the traffic over the window chosen on the page, "Last 24 hours" by
    default ([below](#traffic-window-of-the-forwards-page), TASK-0071):
    the forward's own connections and bytes, and its failures when it
    has any, from the totals per forward (D13, TASK-0065), so that two
    forwards to one target show their own numbers. Every row shows the
    totals of its name, zeros for a name without rows; a removed
    listener's row shows them only while no entry of the file has that
    name, so that one name's totals never show twice.

  The row menu has Edit, "Test the target", "Hosts in the last 24
  hours", or in the window chosen, while statistics are on, which opens
  the domain table filtered by the forward over the same window, and
  Delete…. As for rules, the review of a rename says "Statistics keep
  traffic by forward name, so forward `<new>` shows no traffic until
  connections reach it under its new name.", and the review of a delete
  starts with a sentence such as "This forward accepted 14 connections
  (2.0 GiB) in the last 24 hours.", whatever the window. The phone layout
  shows the figures in one line, as it shows a rule's. A line under the
  list repeats D15's advice. The editor, a dialog over the list, has
  Name, Listen (Restart), Target, and Note. Under its title it says
  "Each connection to this address goes to the target, routed by the
  rules as a CONNECT to it. Clients must trust the target, not cuttle."
  Under Target it shows the route that the draft gets now, as the live
  check, and a warning notice: "Any web page on a client machine can
  send to this port. Forward only to a service that uses TLS for its own
  name or authenticates its clients, such as an RD Gateway." (D15). The
  review of a new forward, or of a changed target, repeats that advice.
  Empty state: "No forwards. Add one to pass a TCP port, such as an RD
  Gateway's, through the chain."
- **RD Gateway**, from top to bottom:
  - Status: "Serving"; "Serving, but unreachable" with the D12 warning
    and a link to a new rule, prefilled with the action and the first
    name; or "Unavailable" with the reason. Then "Reached by", the
    rules with the action and the listener; the listener with its
    state, or with a Restart badge while it differs from the running
    one; the channel ports and the keepalive in force; the sentence
    "Accepts any credentials; the source allowlist decides who can
    connect." with the sources; and the D13 counters as open sessions,
    sign-ins ok and failed, and session errors.
  - Sessions: the status has no session list, so the page groups the
    status's tunnels by `session`. Each row has the channel's target
    PC, or "No channel yet", the session id, the client address and
    class, the channel's route and rule, the age, and the bytes. A
    session without a tunnel, such as one on the listener before its
    first channel, shows only in the counters. Never a user, domain,
    workstation, or machine name (D15); a line under the table says so.
  - Certificate: the names it covers, and each entry of `names` that it
    does not cover, marked; the validity with the days left; the
    SHA-256 fingerprint in four lines of eight byte pairs, with Copy;
    the key; a badge "Covers every name", or warning badges when it does
    not cover `names` or expires within 30 days; "Download certificate"
    (`GET /rd-gateway/certificate.pem`, session required, served as
    `cuttle-rd-gateway.crt`); and the Windows and macOS install commands
    of D7 in copyable blocks, each with the user who runs it. "Renew
    certificate…" opens a confirmation that says that every client must
    install the new certificate; that the reload applies `config.toml`
    as it is on disk, and that a file with errors leaves the current
    certificate in use; that open sessions continue; and, while the file
    differs from the running configuration, that this reload applies
    that change too. It then posts `POST /rd-gateway/renew` (session and
    CSRF) and reloads (D7), and the page shows the new fingerprint with
    a notice that every client must install it.
  - Client setup ([Client configuration](#client-configuration)): two
    tabs, "Windows App on macOS" and "mstsc on Windows", each with the
    hosts entry, the trust step, the client's gateway settings with the
    bypass for local addresses cleared and, for `mstsc`, the NTLM logon
    method and the `.rdp` lines, and connecting to a PC by its fully
    qualified name. Without the script both tabs show.
  - Settings: "Turn on the RD Gateway" (the table's presence; turning it
    off while a rule has the action shows the validator's error), Names
    (list input; hint "The DNS names clients type as their gateway. A
    hosts entry on each client maps the name to this machine or to the
    edge that forwards to it."), Listener (optional, Restart,
    placeholder "None: reached through rules only"), "Target ports for
    remote sessions" as three choices, "Default (3389)", "These ports"
    with a list input, and "No ports", which writes `ports = []`,
    because the empty list differs from the default as for
    `proxy.remote.ports` ([0009 D3.7][d9-37]), and Keepalive (duration,
    placeholder "1m, the default"). Saving goes through the review and
    apply of
    [0009 D7][d9-7]; a change of `names` adds a notice that the
    certificate keeps its names until it is renewed.
  - Without `[rd_gateway]` the page shows only "The RD Gateway is off",
    what turning it on does, "Turn on the RD Gateway", which opens the
    settings with Names focused, and a link to Forwards, since an edge
    instance usually needs only a forward.
- **Rule editor** ([0009 D3.4][d9-34]): the action control's option "RD
  Gateway on this instance", shown while `[rd_gateway]` is configured or
  the rule already has it, with the hint "Hands CONNECT tunnels for
  these names to this instance's RD Gateway. Use it for the gateway name
  that an edge instance forwards." and a notice that nothing is dialed
  for these names and that the rules decide the sessions' target PCs
  again. The rules chain shows the action as a badge.
- **Overview, Domains, Live** ([0009 D3.1, D3.2][d9-31]): the route
  `rd-gateway` in the totals, in the sentence ("… went to the RD
  Gateway"), and in the legend, with a note under the legend that a
  session counts twice, under `rd-gateway` and under its channel's route
  (D13); the route filter; an "RD Gateway" panel in the states row with
  the state, the open sessions, and the certificate's warnings; the
  number of forwards, and of retrying ones, in the configuration
  summary; the forward listeners and the RD Gateway in the status
  section, as `cuttle status` prints them; forwards and channels in Live
  with outlined kind badges, the forward's name linking to Forwards and
  the session id to the RD Gateway's sessions; and on these three pages
  a banner while the certificate does not cover `names` or expires
  within 30 days, or while the RD Gateway is unavailable. The
  restart-required keys link to their pages, `forward` to Forwards and
  `rd_gateway.listen` to RD Gateway (OI-0006 BA-R2). With TASK-0065, the
  overview's Forwards table, after the interfaces, with each forward's
  connections, failures, bytes, and target over the window, and the
  domains page's Forward select, both as [0005 D9][d5-9] specifies.
- **Test a URL** ([0009 D8][d9-8]): a checkbox "As an RD Gateway
  channel", shown while `[rd_gateway]` is configured, which explains a
  `host:port` as `cuttle explain --channel` does and adds the HRESULT
  that the client gets. A bare host means port 3389, and the result says
  so; a URL gets "A channel names a host and a port, such as
  pc1.internal.example:3389, not a URL."
- **Windows**: every part shows; nothing depends on interfaces. The
  install commands list Windows first there, and the client setup opens
  on `mstsc`.

**Decisions of the build** (TASK-0054), where this section or the
prototype left a behavior open, or where the landed code implied
another; none changes a contract of another record:

- **Sessions show the class, not the client address.** The status's
  tunnels carry no client address ([0006 D4][d6-4]), so a session row
  shows the class; adding the address would change the status contract.
  A session's age is that of its oldest tunnel. The sessions block
  updates every 5 s with the script, by itself, since the page also
  holds the settings form; without the script it is as of the load.
- **Download and key.** `GET /rd-gateway/certificate.pem` serves the
  certificate file, as `cuttle rd-gateway export` does; while the file
  holds another certificate than the one in use, such as after a renewal
  whose reload was refused, the panel says so. The Key line gives the
  algorithm and size from that file when it holds the certificate in
  use, and nothing otherwise; the status has no creation time, so the
  line does not show one.
- **Renew.** Without the script, "Renew certificate…" opens the
  confirmation as a page, `GET /rd-gateway/renew`; the post needs the
  CSRF token and `confirm=renew`, renews for the names of the file on
  disk as `cuttle rd-gateway renew` does, and is refused with a toast
  while the file cannot be read, has errors, or has no `[rd_gateway]`.
  It returns to the certificate with a toast that gives the start of the
  new fingerprint, and the panel's notice that every client must install
  it.
- **Turn on.** "Turn on the RD Gateway" loads
  `/rd-gateway?turn=on#settings`, which shows the settings with the box
  checked and Names focused, so that it works without the script.
- **Test the target** of a forward passes the forward's name to Test a
  URL, which explains that forward as `cuttle explain --forward` does
  while the input is its target; Test a URL as a channel adds an Answer
  line with the HRESULT, as [0009 D8][d9-8] records.
- **The editor's live check** runs once Name, Listen, and Target all
  hold a value, so that a new forward does not show "required" while it
  is typed. The Target control posts as `dest`, because `target` names
  the edited entity in every form of the pipeline.
- **Navigation.** A dot takes the place of an entry's count while it
  shows.
- **Overview and Live.** The RD Gateway panel shows while the running
  instance's RD Gateway is not off. The live counters add
  `forwards_active` where the instance has forward listeners, and the
  RD Gateway's sessions, sign-ins, and session errors where it is on.
  Live's table is "Active connections".
- **Restart banner.** Besides the overview's links, the shell's
  restart-required banner offers "Open Forwards" and "Open RD Gateway"
  for their keys (OI-0006 BA-R2).
- **The certificate warnings of D12** join the file's warnings and the
  candidate's in the admin's validator, so the Advanced page, a page's
  Check, and the review list them (OI-0006 BB-R5).
- **A forward removed from the file** whose listener still serves,
  because no reload has applied the file yet, shows "Removed" with "Not
  in the file; it serves until a reload removes it."
- **Read-only state.** The running configuration's model holds its
  forwards and `[rd_gateway]`, with the target ports in force as a list.

#### Traffic window of the Forwards page

TASK-0071, for issue #2, which asks for a forward's usage beyond 24
hours: a forward used once a week, for example, usually shows zeros over
the last 24. The window changes the traffic column and the menu item
that opens its hosts; the listeners, routes, and open connections are as
of now.

- **Control.** The presets control of the overview and the domains
  page, `1h`, `24h`, `7d`, and `30d`, with the same template and styles.
  It stands at the end of the toolbar, directly above the column it
  sets. On those two pages the window governs the whole page, so the
  control is in the page's head; in this head it would claim the
  listener states too. The presets are links, so they work without the
  script. Without forwards the page has no toolbar and no control.
- **Wording.** The window's name shows in four places:

  | `window` | Column header and row label | Toolbar line, before the control | Row menu |
  | --- | --- | --- | --- |
  | `1h` | Last hour | Traffic: last hour, since 2026-12-01 10:00 | Hosts in the last hour |
  | `24h` | Last 24 hours | Traffic: last 24 hours, since 2026-11-30 11:00 | Hosts in the last 24 hours |
  | `7d` | Last 7 days | Traffic: last 7 days, since 2026-11-24 11:00 | Hosts in the last 7 days |
  | `30d` | Last 30 days | Traffic: last 30 days, since 2026-11-01 11:00 | Hosts in the last 30 days |

  The toolbar line gives the window's start in local time, as the
  overview writes it. A preset covers whole hours, the current one
  included ([0005 D9][d5-9]), so at 10:05 "Last hour" starts at 10:00;
  without the start its low numbers would mislead. The names have one
  source with the overview's sentence ("In the last 7 days, …"). As on
  the overview, a preset longer than `stats.retention_days` counts what
  retention kept.
- **Parameter.** `GET /forwards?window=<preset>`. Missing or empty
  means `24h`. Any other value gets `400` with `unknown window "2h"; use
  1h, 24h, 7d, or 30d` as the page's first banner, as on the overview.
  The list still shows, without traffic: the column header reads
  "Traffic", no preset is marked, and the traffic line and the hosts
  items are absent. The page reads no date range: `from` and `to` are
  ignored like any parameter it does not know. The user asked for the
  presets, and the row menu leads to the domains page, which has the
  date fields and keeps the forward filter.
- **Statistics unavailable.** Without statistics the toolbar line says
  "Statistics unavailable" and the control is absent. After a failed
  query it says "Statistics unavailable: the query failed" and the
  control stays, so that the operator can choose a shorter window.
- **Links out.** "Hosts in the …" opens
  `/domains?forward=<name>&window=<preset>`, the default window
  included, so that the domain table covers the hours the row counted.
- **Edits keep the window.** The window lives in the page's address
  only, without a cookie, session value, or browser storage. A window
  other than the default travels through an edit: "Add forward", a
  forward's name, and Edit link to `/forwards/new?window=7d` or
  `/forwards/<name>?window=7d`, and the forms of the editor and of
  Delete… have the `return` value `/forwards?window=7d`, which the
  pipeline of [0009 D7][d9-7] already accepts and carries through a
  check, a refused draft, the review, a conflict, and the apply. The
  editor page's Cancel, "Back to forwards", and breadcrumb lead to the
  form's `return`, and its Discard reloads the editor with the window.
  With the default window these addresses have no query, as before. The
  editor shows no traffic, so it treats any other value of `window` as
  absent instead of refusing it.
- **Links in open the default.** The navigation, the overview's
  configuration summary, Live, the restart and reload banners, and the
  RD Gateway page link to `/forwards`. They lead to configuration, not
  to a traffic figure, and the navigation carries no window to the
  overview or the domains page either.
- **The delete's review stays at 24 hours.** Its sentence answers
  whether the forward is in use now, just before the operator removes
  it, and a rule's delete asks the same over the same 24 hours. The
  window is a choice of view: under `1h` the sentence would understate
  a forward used this morning, and one edit's review would read
  differently depending on the page it started from.
- **Rows do not depend on the window.** The page lists the file's
  entries and the running listeners. A name that only the window's rows
  have, such as a forward renamed last week, is in the overview's
  Forwards table over the same window.
- **Layout.** Below 1100 px, where the column header is hidden, the
  figures carry the row label, and the line breaks only between
  figures. On a phone the line spans the row's full width, so that
  "Last 30 days: 27,102 conn 51.3 GiB 38 failed" fits in one line at
  390 px. The toolbar line and the control wrap as one group.
- **Other pages.** Rules, Upstreams, and Interfaces, and the rule
  editor, keep the 24-hour preset of [0009 D9][d9-9]; the user asked for
  the window on the Forwards page only.

For the implementer: the totals come from the existing
`stats.ForwardTotals` with the window of `stats.PresetWindow`, one query
per load under the page's query timeout, as for the overview. The
overview's `window` function also reads `from` and `to`, so the page
needs its preset part alone. The delete's review keeps its own 24-hour
query. Schema, configuration keys, and control API do not change.

### D15. Security and privacy

The operator who writes the configuration is trusted
([AGENTS.md](../../AGENTS.md)); this section concerns remote clients,
web content in their browsers, other local users, the upstream chain,
and tracked files. The user set the trust boundary: both ends sit
behind firewalls, and cuttle's source allowlist admits only known
addresses.

- **Reach of remote clients.** A forward gives its clients the reach
  that the rules give its one target, with the port the operator named.
  The RD Gateway accepts any credentials, so anyone who reaches it,
  through its listener or a handoff, can open channels to what the
  rules grant a client of that class on `rd_gateway.ports`: for a
  remote session, the remote policy, so at most the private hosts that
  an `allow_remote_private` rule names. That equals what an admitted
  remote source could already reach with `CONNECT` on those ports; the
  allowlist is the boundary, as the user decided. Each target PC still
  requires its own login.
- **Remote clients outside the allowlist.** Both new listeners check the
  source on accept, before a byte is read or TLS starts, and apply the
  connection caps and the warning budget, as the proxy port does (D2,
  D4, [0003 D10][d3-10], [D12][d3-12]); FW5 and RG15 check it.
- **Web content and the RD Gateway.** A page in a browser behind the
  edge can make the browser `CONNECT` to the gateway name, which the
  rules hand to the RD Gateway, and complete TLS if the client machine
  trusts the certificate. It cannot drive MS-TSGU: the methods
  `RDG_OUT_DATA` and `RDG_IN_DATA` are not CORS-safelisted, so a
  cross-origin `fetch` sends a preflight `OPTIONS`, which gets `405`; a
  `GET` gets `405`, the WebSocket opening handshake of a browser's
  WebSocket API included; and the WebSocket form accepts the upgrade
  only on an authenticated `RDG_OUT_DATA` (D5).
- **Web content and forwards.** A forward is a plain TCP port, and the
  browser reaches it without cuttle's policy in between. Any web page on
  a machine that can connect to the forward's listener, the edge
  machine for a loopback listener, can make the browser write to it
  directly, since browsers never send loopback addresses through a
  proxy: the bytes reach the forward's target through the chain, as
  blind requests. Where the browser resolves a name itself, as for a PAC
  `DIRECT` result or a proxy bypass list, a page can also rebind a name
  it controls to the listener's address and read responses under its
  own origin from a plain-HTTP target that does not check `Host`. That
  bypasses the refusal of names that resolve to loopback or private
  addresses ([0003 D11][d3-11]), because the forward's target is fixed
  and the gateway instance may reach it by remote private reach.
  Browsers' own local-network protections may stop some of this, and
  cuttle does not rely on them. A target that uses TLS for its own name
  is not exposed: the browser checks its certificate against the page's
  name, which fails, and plain-text bytes end at the TLS handshake. This
  holds for the RD Gateway, whose certificate names only the gateway
  name. So forward only to services that use TLS for their own name or
  authenticate their clients; the Forwards editor's hint (D14) and the
  guide say so. The operator chooses each forward's target, so this is
  guidance, not a check.
- **Trusting the certificate.** Installing it as a trusted root lets
  every program on that client trust the gateway names. Because it is
  not a CA, it vouches for nothing else (D7). Its key lives in a private
  file of the gateway machine's user, who is trusted.
- **Other local users.** The key file is private (D7).
  A listener on loopback is reachable by other local users, as the
  proxy port is, and gives them a local client's channels, which is
  what the proxy port already gives them.
- **Upstream chain.** Synthetic `CONNECT` heads carry only the request
  line, `Host`, and on `via` upstreams cuttle's `Via` entry: toward a
  `disclosure = "none"` upstream, no disclosure field
  ([0003 D5][d3-5]).
- **Secrets and personal data.** Accepting any credentials stores
  nothing secret beyond the certificate's key. NTLM messages, which a
  client may
  derive from its PC password when credentials are shared, live only in
  memory for the exchange. User names, domains, workstation and client
  machine names, `RDG-User-Id`, `RDG-Correlation-Id`, and header values
  appear in no log line, status field, admin page, or statistic; the
  decision log keeps [0002 D8][d2-8]'s rules, so target names and client
  addresses appear as they do for tunnels.
- **Tracked files.** Examples use reserved names and generic private
  ranges; the device checks record yes, no, or short notes, never names
  or addresses.
- **Mutation proofs** ([AGENTS.md](../../AGENTS.md) work loop) are
  required for the source checks on accept of the forward listener
  (FW5) and the RD Gateway listener (RG15), RG8's remote-class
  refusals, RG9's source comparison of IN and OUT, RG12's privacy check
  and RU2's privacy check of the admin page, RH2's rule-only handoff,
  and, for the WebSocket form, WS3's refusal of unmasked frames, WS6's
  refusal of `GET` and IN upgrades and its `101` only after
  authentication, and WS7's privacy check.

### D16. Windows

- The forward and the RD Gateway are portable: sockets, TLS, and HTTP
  through the standard library, and the private-file checks of
  [0011 D5][d11-5] for the certificate's key file: on Windows it gets
  the private DACL, and loading refuses a key file whose owner or DACL
  fails the owner-only rule of the admin password file, with the same
  `icacls` fix in the message. Nothing here adds a `_windows.go` file,
  and both run in Windows cuttle as on macOS; the scope table of
  [0011 D1][d11-1] gains them.
- A forward or RD Gateway listener on a non-loopback address needs an
  inbound firewall rule for its port, as the gateway role's proxy port
  does ([0011 D11][d11-11]); the Windows guide gains it, together with
  the client-side trust command of D7. Handoffs need no new port.
- **The outside tester** ([0011 D15][d11-15]). These stages change
  decisions of 0011, D1's scope and D11's guide, so a release that
  carries them falls under D15's rule: the outside tester runs Part A of
  the [Windows checklist](../WINDOWS_CHECKLIST.md) on that release's
  zips, after it is published since the user's decision of 2026-12-15.
  That is a check of 0011 and independent of RD2. The `mstsc` check RD2
  is a milestone check of M6, which the user runs on a Windows PC of
  their own (Q6); the checklist gains no part for it.

### D17. Room for a Microsoft RD Gateway upstream

The user's deployment has none; supporting one is a later addition. The
design keeps the five openings of [research 0005 §9.3][r5-9-3]:

- **One opening step.** The packet state machine calls one interface,
  `rdgw.Opener`, to turn a channel create into a byte stream, and passes
  its HRESULT to the client unchanged; it never learns how the stream
  was made. Today the proxy's opener decides and dials (D10); a later
  opener can open a channel through an upstream Microsoft gateway with
  an MS-TSGU client, which the rules could select, for example with an
  `[[upstream]]` of a new kind.
- **The authentication result** stays with the session in memory
  (scheme, user, domain, workstation), so that a later opener could
  choose credentials per user without keeping a client secret.
- **The endpoint stays apart from `CONNECT`** (D1), so pass-through
  through cuttle as an HTTP proxy keeps working.
- **The forward's destination is a name and port** (D2), which also
  gives pass-through to a Microsoft gateway by its real name.
- **Packet encoding works in both directions**: every packet of D8 can
  be read and written by either side, which the test client already
  needs; the NTLM package builds client messages as well.

## Configuration examples

Edge instance, with the [0003 D13][d3-13] chain. Windows App runs on the
edge machine, and `mstsc` on one PC of the edge's LAN:

```toml
name = "cuttle-edge"

[proxy]
listen = ["127.0.0.1:3128"]
default = "direct"

[proxy.remote]
sources = ["192.168.1.30/32"]       # the PC that runs mstsc

[[upstream]]
name = "gateway"
address = "10.8.0.6:3128"
disclosure = "via"
response_timeout = "80s"

[[forward]]
name = "rdg"
listen = "127.0.0.1:443"            # Windows App on this machine
target = "rdg.internal.example:443"

[[forward]]
name = "rdg-lan"
listen = "192.168.1.20:443"         # mstsc on the LAN
target = "rdg.internal.example:443"

[[rule]]
name = "restricted"
domains = ["internal.example"]
action = "upstream:gateway"
```

The `restricted` rule already routes the forwards' target to the
gateway instance, for the local and the remote client alike. Port 443
keeps the gateway name free of a port, which one check has yet to show
both clients accept (M8, W4); otherwise the forwards listen on 8443 and
the clients add `:8443`. On macOS a user process may bind a port below
1024 (assumption A8). A8 did not hold (2026-12-02, device check RD3), so
on a Mac the forwards listen on 8443 and every client adds `:8443`, as
the [guide](../RD_GATEWAY.md#edge-instance) shows; Windows App accepts
that name.

Gateway instance, with the [0010 D13][d10-13] setup reduced to what
matters here:

```toml
name = "cuttle-gateway"

[proxy]
listen = ["127.0.0.1:3128", "10.8.0.6:3128"]
default = "upstream:egress"

[proxy.remote]
sources = ["10.8.0.2/32"]           # the edge's link address
default = "block"
allow_direct = true

[rd_gateway]
names = ["rdg.internal.example"]
# ports = [3389]
# keepalive = "1m"

[[upstream]]
name = "egress"
address = "proxy.internal.example:8080"
disclosure = "none"

[[rule]]
name = "rdg"                        # the gateway name, handed to the RD Gateway
hosts = ["rdg.internal.example"]
ports = [443]
action = "rd-gateway"

[[rule]]
name = "work-pcs"                   # the target PCs, for remote sessions
hosts = ["pc1.internal.example", "pc2.internal.example"]
cidrs = ["10.20.0.0/16"]
ports = [3389]
action = "direct"
allow_private = true
allow_remote_private = true

[[rule]]
name = "restricted"
domains = ["internal.example"]
action = "upstream:egress"
```

The `rdg` rule comes before `restricted`, which would otherwise send the
gateway name to the egress proxy. `work-pcs` names each target PC, by
name and by address; a channel to another name under `internal.example`
falls to `restricted` and goes to the egress proxy as `CONNECT
<name>:3389`, which such a proxy usually refuses. A client machine maps
the gateway name to its edge with a hosts entry: `127.0.0.1
rdg.internal.example` on the edge machine, `192.168.1.20
rdg.internal.example` on the LAN PC (Q2). Windows App's proxy setup on
the edge machine needs no hosts entry (W5, Client configuration).

One instance for clients on its own network, without a chain. The
sources name the client machines one by one: D10 keeps a private
address inside `proxy.remote.sources` out of a remote client's reach,
so a source prefix that covered the target PCs would refuse every
channel (corrected at the TASK-0054 landing):

```toml
[proxy.remote]
sources = ["192.168.10.21/32", "192.168.10.22/32"]   # the client machines
allow_direct = true

[rd_gateway]
names = ["rdg.office.example"]
listen = "192.168.10.5:443"
```

with a `direct` rule for the target PCs as above.

## Client configuration

The guide of stage M6.4 carries these steps; they follow
[research 0005 §5][r5-5].

- **Name**, once per client machine of a forward: the hosts entry for
  the gateway name (Configuration examples), `/etc/hosts` on macOS and
  `C:\Windows\System32\drivers\etc\hosts` on Windows, both edited as an
  administrator. Windows App's proxy setup needs none (W5).
- **Trust**, once per client machine: `cuttle rd-gateway export --out
  cuttle-rd-gateway.crt` on the gateway machine, copy the file, and run
  the command of D7 for that client.
- **Other forwards.** The guide repeats D15's advice: forward only to
  services that use TLS for their own name or authenticate their
  clients.
- **`mstsc`**: Show Options, Advanced, "Connect from anywhere",
  Settings: "Use these RD Gateway server settings", server name
  `rdg.internal.example`, logon method "Ask for password (NTLM)"; clear
  "Bypass RD Gateway server for local addresses"; check "Use my RD
  Gateway credentials for the remote computer" for one prompt. Type the
  user as `.\user` or `PC\user` ([research 0005 §2.6][r5-2-6]). The
  computer is the target PC's fully qualified name or address. An `.rdp`
  file sets `gatewayhostname:s:rdg.internal.example`,
  `gatewayusagemethod:i:1`, `gatewaycredentialssource:i:0`,
  `gatewayprofileusagemethod:i:1`, and `promptcredentialonce:i:1`.
- **Windows App on macOS**: Settings, Gateways, `+`: gateway name
  `rdg.internal.example`, credential "Use PC Credential"; per PC, Edit,
  General, Gateway: that gateway, with "Bypass for local addresses"
  cleared. Name the PC by its fully qualified name, since Windows App on
  mobile resolved short names on the client (check W6). On macOS, a
  fully qualified name that only the gateway's network resolves works
  (W6, 2026-12-03).
- Windows App follows the Mac's proxy settings for its gateway
  connection when its option "Use HTTP proxy" is on (W5, 2026-12-03).
  On the edge machine, whose proxy is the edge instance, the connection
  then reaches the edge's proxy port as
  `CONNECT rdg.internal.example:443`, which the same rules hand to the
  gateway instance's RD Gateway: that client needs no forward, no hosts
  entry, and no port in the gateway name. The guide gives this proxy
  setup for the edge machine, and the forward setup, with the option
  off and the forward's port in the gateway name since A8 failed, for
  a client that does not use the edge's proxy.

## Interfaces

```go
// internal/config

type Forward struct {
    Name   string         // name
    Note   string         // note
    Listen netip.AddrPort // listen; restart only
    Target string         // target, the normalized host:port
}

type RDGateway struct {
    Names     []string       // names: the certificate's SANs
    Listen    netip.AddrPort // listen; the zero value means none; restart only
    Ports     []uint16       // ports of remote sessions' channels; default [3389]
    Keepalive time.Duration  // keepalive; 0 turns server keepalives off
}

type Config struct {
    // ...existing fields...
    Forwards  []Forward
    RDGateway *RDGateway // nil without [rd_gateway]
}

// internal/policy

const (
    KindConnect Kind = iota
    KindHTTP
    KindForward // no port policy (design 0013 D2)
    KindChannel // rd_gateway.ports for remote sessions (D10)
)

const (
    ActionDirect Action = iota
    ActionBlock
    ActionUpstream
    // ActionRDGateway hands a CONNECT tunnel or a forward's connection
    // to this instance's RD Gateway (design 0013 D3).
    ActionRDGateway
)

// Decide applies proxy.remote.ports to KindConnect and KindHTTP,
// rd_gateway.ports to KindChannel, and no port policy to KindForward,
// for remote sources; local sources have none.

// internal/ntlm: messages and checks, no I/O

type Negotiate struct{ Flags uint32 }
type Challenge struct {
    Flags           uint32
    ServerChallenge [8]byte
    TargetInfo      []byte
}
type Authenticate struct {
    Flags                     uint32
    User, Domain, Workstation string
    NTResponse                []byte
}
type ChallengeOptions struct {
    NetBIOSName, DNSName string
    Now                  time.Time
    Rand                 io.Reader
}

func ParseNegotiate(b []byte) (Negotiate, error)
func NewChallenge(n Negotiate, o ChallengeOptions) (Challenge, []byte, error)
func ParseAuthenticate(b []byte) (Authenticate, error)

// Client side, for the test client and a later opener (D17); NTHash uses
// golang.org/x/crypto/md4. NTLMv2 verification is not built (D6).
func NTHash(password string) [16]byte
func NewNegotiate(flags uint32) []byte
func NewAuthenticate(c Challenge, user, domain, password, workstation string,
    now time.Time, rand io.Reader) ([]byte, error)

// internal/rdgw

// Packet is one MS-TSGU HTTP-transport packet, readable and writable
// from both sides (design 0013 D8, D17).
type Packet interface{ Type() uint16 }

func ReadPacket(r io.Reader) (Packet, error)
func WritePacket(w io.Writer, p Packet) error

// Auth is the result of HTTP authentication; memory only, never logged.
type Auth struct{ Scheme, User, Domain, Workstation string }

type Session struct {
    ID     string // 8 hex digits
    Client netip.AddrPort
    Source policy.SourceClass
    Auth   Auth
    // ...
}

// Channel is an open channel: the stream to the target and its record.
type Channel interface {
    net.Conn
    Count(direction string, n int) // payload bytes, for the decision line
    End(outcome string)            // writes the decision line once
}

// Opener turns a channel create into a byte stream. It takes the first
// resource name and the port as the client sent them, so that a name
// that fails D3 still gets its decision line, which only the opener
// writes; it normalizes them with authority.FromHostPort. On failure it
// returns a nil Channel and the HRESULT for the channel response, and
// has written the decision line (design 0013 D10, D11, D17). ctx ends
// with the session; its cause tells shutdown from the session's end.
type Opener interface {
    Open(ctx context.Context, s *Session, host string, port uint16) (Channel, uint32)
}

type Deps struct {
    Opener Opener
    Store  *CertStore
    Clock  func() time.Time
    Rand   io.Reader
    Log    *slog.Logger
    Live   *stats.Live
    Tick   time.Duration // how often the session timers read Clock; 100 ms by default
}

// ConnMeta is what the accepting listener knows of a connection; the
// proxy's listener wrapper returns connections that carry it (MetaConn).
type ConnMeta struct {
    Source policy.SourceClass
    Client netip.AddrPort
}

func New(cfg *config.Config, deps Deps) (*Gateway, error)
func (g *Gateway) Serve(l net.Listener) error // the listener, source-checked by its wrapper
// Handoff serves c, a CONNECT tunnel after its 200 or a forward's
// connection, with the bytes already read; it returns at once and calls
// done with the session id, if any, when c is closed.
func (g *Gateway) Handoff(c net.Conn, buffered []byte, meta ConnMeta, done func(session string))
// Available reports whether a handoff is taken now: the proxy answers 503,
// or closes a forward's connection, otherwise (D7).
func (g *Gateway) Available() bool
// SessionJoiner, when the handed-over connection implements it, learns
// the session that the connection joins, for status (D13).
type SessionJoiner interface{ JoinSession(id string) }
func (g *Gateway) Reload(cfg *config.Config) error
func (g *Gateway) Shutdown(ctx context.Context) error
func (g *Gateway) Status() Status

// CertStore holds the certificate pair under $XDG_DATA_HOME/cuttle/rd-gateway.
type CertStore struct{ Dir string }

func (s *CertStore) Load() (tls.Certificate, *x509.Certificate, error)
func (s *CertStore) Create(names []string, now time.Time, rand io.Reader) error
```

- `internal/proxy` gains the forward listeners (`tcpforward.go`, since
  `forward.go` holds the plain-HTTP forwarding), the
  `rd-gateway` action and its handoff, and the opener that decides and
  dials channels with the exchange, decision line, accounting, and
  shutdown tracking that tunnels use (`rdgateway.go`). The synthetic
  `CONNECT` head is a variant of `connectHead` without a request.
- `internal/authority` gains `FromHostPort(host string, port uint16)
  (Authority, error)`, which applies D3 to a channel's resource name.
- `internal/testenv` gains an MS-TSGU test client, in its own package
  `internal/testenv/tsgu` because `internal/rdgw` imports
  `internal/config`, whose tests import `internal/testenv`: OUT and IN
  with NTLM under either scheme, an IN body chunked or with `Content-Length`, an
  option to resend `RDG_OUT_DATA` on OUT after its `200` as MS-TSGU
  describes, every packet, keepalives on a timer and, as an option, an
  answer to each server keepalive, and both closes, with hooks to send
  malformed or out-of-state packets; with M6.5, the WebSocket form on
  one connection, with the connection id as a field or as `ConId`,
  packets split into frames of a given size or coalesced into one frame,
  pings, pongs, and closes on demand or between fragments, raw frames
  for malformed cases, and a record of the server's control frames; and
  a mock RDP target that records
  the bytes it receives and can echo, stay silent, send a given number
  of bytes, or close. Neither is linked into `cmd/cuttle`
  ([0007 E2][d7-ac]).
- `cmd/cuttle` gains `cuttle rd-gateway cert [--config PATH] [--json]`,
  `export [--out FILE]`, and `renew [--config PATH]`, and the explain
  flags of D13. `cuttle paths`
  gains a line `rd-gateway` with the directory.
- [0002 D1][d2-1]'s package table gains `internal/ntlm` and
  `internal/rdgw`.

## Failure behavior

- A forward whose decision refuses, or whose dial fails, closes the
  client connection without a byte; nothing falls back to another
  route.
- A `CONNECT` decided `rd-gateway` while the RD Gateway is unavailable
  gets `503` with `error=destination_unavailable`, and a forward's
  connection is closed, both with outcome `unavailable` (D7).
- Authentication failures answer `401` and keep the connection; pairing
  failures answer `400` and close; protocol errors and the setup timer
  end the session without a response.
- A channel refusal or dial failure answers its HRESULT (D11) and keeps
  the session in `channel`; the target is never dialed for a refused
  decision.
- A failure after the channel opened ends the session; the decision line
  keeps outcome `ok`, as a tunnel's does ([0002 Failure
  behavior][d2-fail]).
- Shutdown closes listeners in step 1 and forwards, gateway sessions,
  and their handoff tunnels in step 4 of [0006 D6][d6-6], with outcome
  `shutdown`.
- A missing or broken certificate pair makes only the RD Gateway
  unavailable; forwards and the proxy serve on.

## Acceptance criteria

T1 tests with the mocks of [0007](0007-test-environment-and-gates.md),
`testenv.Net`, `SourceListener`, the MS-TSGU test client, and the mock
RDP target, unless marked T0 or T2. `pc.cuttle.test` resolves to the
mock target at `10.20.0.5:3389` and `fwd.cuttle.test` to an origin at
`203.0.113.10`; `rdg.cuttle.test` is the gateway name; remote peers
report `10.8.0.2`; `connect_timeout = "300ms"` where a dial must fail.

M6.1, the forward:

| ID | Criterion | Check |
| --- | --- | --- |
| FW1 | Each D12 forward error has a sample file that fails with its key path and line, and each forward warning appears in `cuttle check` with exit status 0; a `[[forward]]` with a note survives the canonical writer's round trip; the keys pass on the Windows platform. | T0 `TestConfigForward`, `TestCanonicalRoundTrip` |
| FW2 | A local client of a forward to `fwd.cuttle.test:443` with a `direct` rule completes TLS with the origin and verifies its certificate; 1,048,576 bytes down and 65,536 up are counted exactly, with partial progress while open; the decision line has `kind=forward forward=<name>`, the rule, `outcome=ok status=200`, and the bytes; `forwards_active` returns to 0 and `decisions_total{kind="forward"}` is 1. | `TestForwardDirect` |
| FW3 | Through a `via` recording upstream the head is exactly `CONNECT fwd.cuttle.test:443 HTTP/1.1`, `Host: fwd.cuttle.test:443`, and one cuttle `Via` entry; through a `none` upstream, the first two lines only; a ClientHello sent before the upstream's `200` reaches the origin after it; an upstream `403` closes the client connection with no byte and logs `outcome=upstream_status status=502 upstream_status=403`; a blackholed upstream starts the hold, and the next connection is closed at once with `outcome=unavailable`. | `TestForwardUpstream` |
| FW4 | A `block` rule, a failed lookup, a name that resolves to loopback without `allow_loopback`, and a refused origin each close the client connection with no byte written, no fallback dial, and the outcome of [0002 D6][d2-6] on the line. | `TestForwardRefused` |
| FW5 | On a forward listener that reports remote peers, a source outside `proxy.remote.sources` is closed on accept and counted with `reason="source"`; an admitted one gets a forward to port 8443, outside `proxy.remote.ports`, decided by the rules with no rule `port`; with no matching rule it gets rule `remote-default`, and a `direct` rule without `allow_direct` gets `remote-direct`; `max_connections_per_source` applies. The source check is proven by mutation. | `TestForwardRemote` |
| FW6 | A forward on `192.0.2.1:18443`, absent from the host, shows `retrying` in `cuttle status` while the proxy serves; a reload that changes a forward's target sends the next connection to the new target while an open one continues; one that adds a forward lists `forward` in `restart_required`; one that removes a forward makes its listener close new connections and log one line; shutdown closes an open forward with `outcome=shutdown`. A loopback forward whose port is taken stops `cuttle serve` with exit status 1. | `TestForwardLifecycle`; binary `TestServeForwardBindFails` |
| FW7 | `cuttle explain --forward NAME`, with and without `--remote`, prints the D13 lines; an unknown name exits 1 with a message; `cuttle status` and `/v1/status` show `forwards` and the `forward` tunnel kind. | T0 `TestExplainForward`; `TestStatusForwards` |

M6.2, the RD Gateway:

| ID | Criterion | Check |
| --- | --- | --- |
| RG1 | For NEGOTIATE flags `0xE20882B7` the CHALLENGE flags are `0xE28A8235`; for a NEGOTIATE without signing, sealing, and version, those bits are clear; `NEGOTIATE_IDENTIFY`, `NEGOTIATE_DATAGRAM`, `LM_KEY`, OEM, and undefined bits are never set, also when the NEGOTIATE sets them, `0x40` included; `TargetInfo` holds non-empty `MsvAvNbComputerName` and `MsvAvNbDomainName` equal to the NetBIOS name, both DNS pairs, a timestamp, and the end marker; two challenges differ. AUTHENTICATE messages with an empty LM response, with 24 zero bytes, and with offsets outside the message parse or fail as specified. | T0 `TestNTLMChallenge`, `TestNTLMParse` |
| RG2 | Every packet of D8 encodes and decodes in both directions, strings include their terminating zero in the count, a packet over 65,545 bytes and a data packet whose length disagrees with its header are refused. | T0 `TestTSGUPackets` |
| RG3 | A created certificate is RSA 2048 with SHA-256, self-signed, `CA:FALSE` critical, key usage digital signature and key encipherment critical, extended key usage server authentication only, SANs exactly `names` as DNS names, common name the first name, `NotBefore` one hour before the injected now, at most 825 days of validity, and no CRL, OCSP, or AIA extension; Go's verifier accepts it with itself as the only root for each name. Files are 0600 in a 0700 directory, and on Windows the key file has the private DACL of [0011 D5][d11-5]; a key readable by the group, and on Windows one whose DACL grants another account read access, is refused at load; a mismatched pair is refused. | T0 `TestRDGatewayCertificate`, whose Windows cases run in the Windows CI job ([0011 D14][d11-14]) |
| RG4 | Each D12 `[rd_gateway]` error and warning has its sample, and the table survives the canonical writer. | T0 `TestConfigRDGateway`, `TestCanonicalRoundTrip` |
| RG5 | A local session on the listener: the first `RDG_OUT_DATA` gets `401` with exactly `Negotiate` and `NTLM`; under each scheme in turn the CHALLENGE comes back under that scheme; the authenticated OUT gets a `200` head with neither `Content-Length` nor `Transfer-Encoding`, followed by exactly 10 bytes; a client that resends `RDG_OUT_DATA` on OUT after the `200` gets the same session, and the resent bytes are discarded; IN gets `200` with `Content-Length: 0`; the resent IN with a chunked body and, in a second run, with `Content-Length: 1073741824`, carries the packets; the handshake, tunnel, and authorize answers have the D8 values; a channel create for `pc.cuttle.test:3389` under a `direct` rule with `allow_private` gets `S_OK` and a channel id only after the mock target accepted; 19 bytes of an X.224 request arrive at the target unchanged and 100,000 target bytes, written by the target in one write, arrive in order in data packets of at most 4,086 data bytes, so at most 4,096 bytes each; a client close gets the close response and closes the target; the decision line has `kind=channel session=` and the payload bytes; `rd_gateway_sessions_active` returns to 0. An authenticated IN that carries the body itself gets the same `200` first and works the same. | `TestRDGatewaySession` |
| RG6 | When the target closes, the client receives a close channel with `S_OK`, and the session ends after the client's answer, or 5 s without one. | `TestRDGatewayTargetClose` |
| RG7 | A remote session: a channel to port 3390 gets `0x800759DA` with rule `port`; to `10.20.0.5:3389` under a rule without `allow_remote_private`, to the `self` address `192.0.2.50`, to `127.0.0.1`, and under a `block` rule, `0x800759DA`, each without a dial; a `direct` channel with `proxy.remote.allow_direct = false` gets `0x800759DA` with rule `remote-direct` and no dial; under a rule with `allow_remote_private` and `allow_direct`, `S_OK`. A blackholed target gets `0x800759DD` after 300 ± 100 ms with `outcome=timeout status=504`; an unknown name `0x800759DD` with `dns_error`; the resource names `bücher.test` and `a..b` get `0x800759DD` with no lookup; after a refusal a second channel create on the same session succeeds. Through a recording upstream the head is `CONNECT pc.cuttle.test:3389 HTTP/1.1` and `Host` only toward `none`; its `403` gives `0x800759DD`. Only the first of two resource names is dialed. | `TestRDGatewayChannels` |
| RG8 | Remote-class refusals of RG7 are proven by mutation: treating a remote session as local makes the test fail. | Mutation proof |
| RG9 | IN with an unknown `RDG-Connection-Id` gets `400` and is closed while OUT keeps waiting; IN from another source address gets `400`; a second OUT with a live id gets `400`; an OUT without IN for 60 s by the injected clock is closed with `rd_gateway_session_errors_total{reason="setup_timeout"}` 1 and one warning. The source comparison is proven by mutation. | `TestRDGatewayPairing` |
| RG10 | A keepalive before tunnel create is accepted; an unknown packet type, a channel create before authorize, and an oversized packet end the session with `reason="protocol"`; an SPNEGO token under `Negotiate` gets `401` with only `WWW-Authenticate: NTLM`; `Basic` gets the first-row `401`; `/other` gets `404`, `GET /remoteDesktopGateway/` and `OPTIONS` get `405`; a client offering `h2` and `http/1.1` negotiates `http/1.1`; an OUT with `Upgrade: websocket` but no `Sec-WebSocket-Key` gets `401` and then `200`, never `101` (amended by M6.5, which answers a complete opening handshake with `101`, WS1). | `TestRDGatewayProtocol` |
| RG11 | With `keepalive = "1s"`, the injected clock, and a silent target, the client receives keepalives on OUT only after the channel opened, one per second without other server packets and none while target data flows; with `"0s"`, none. With `proxy.idle_timeout = "2s"`, a session whose target is silent and whose client neither sends keepalives nor answers the server's ends after 2 s although server keepalives flow; one whose client sends a keepalive every 500 ms stays, and so does one whose client answers each server keepalive. | `TestRDGatewayKeepalive` |
| RG12 | A client that sends a distinctive user, domain, workstation, `RDG-User-Id`, `RDG-Correlation-Id`, and client machine name, in a successful and in a failed attempt: none of the values appears in the log at `debug`, in `/v1/status`, or in the statistics rows. Proven by mutation. | `TestRDGatewayPrivacy` |
| RG13 | `cuttle serve` with `[rd_gateway]` and no pair creates one and logs its fingerprint; `cuttle rd-gateway cert --json` shows it; `export --out` writes the PEM with mode 0644 and prints the install commands; `renew` writes a new pair and the running instance presents it at the next handshake after the reload it requested; a key file readable by the group makes `rd_gateway.state` `unavailable` with the reason while the proxy serves; a certificate missing a name of `names` gets the D12 warning in `cuttle check` and `covers_names: false`. | binary `TestRDGatewayCLI`; `TestRDGatewayStatus` |
| RG14 | A reload that changes `ports` applies to the next channel while an open channel continues; a reload that removes `[rd_gateway]` makes the listener refuse new connections and lists `rd_gateway.listen`; shutdown ends an open session with `outcome=shutdown` on its channel line within the drain. | `TestRDGatewayReload` |
| RG15 | On an RD Gateway listener that reports remote peers, a peer outside `proxy.remote.sources` is closed on accept before a TLS byte is read or written, counted in `connections_rejected_total{reason="source"}`, and logged within the warning budget; an admitted peer gets the TLS handshake; connections over `max_connections_per_source` and `max_connections` are closed with `reason="limit"`. The source check is proven by mutation. | `TestRDGatewayListenerSources` |

M6.3, through the chain:

| ID | Criterion | Check |
| --- | --- | --- |
| RH1 | `action = "rd-gateway"` without `[rd_gateway]`, in either default, and with `allow_private` or `interfaces` fails with its key path; the unreachable warning appears without listener and rule; the canonical writer keeps the action; the policy table decides it for local and remote sources. | T0 `TestConfigRDGatewayAction`, `TestPolicyTable` |
| RH2 | A remote `CONNECT rdg.cuttle.test:443` decided by the `rd-gateway` rule gets exactly the `200`, completes TLS with the generated certificate as the client's only root, and runs a whole session to the mock target; the tunnel's line has `action=rd-gateway session=<id>` equal to the channel line's, and the test network records no dial for the tunnel. Without the rule the same `CONNECT` is decided as before, `403` with rule `remote-default`; proven by mutation. A plain-HTTP request to the name gets `400` with `outcome=bad_request`. A forward whose target the rule decides is handed over without a `200`. | `TestRDGatewayHandoff` |
| RH3 | Client → edge forward on loopback → edge upstream `gateway` (`via`) → gateway instance, which sees `10.8.0.2` → `rd-gateway` rule → RD Gateway → channel decided for a remote client under a rule with `allow_remote_private` → mock target: NTLM completes on each of the two forwarded connections, the X.224 bytes arrive, and target bytes return. The edge logs two `kind=forward` lines with the client's loopback address; the gateway logs two `action=rd-gateway` lines and one channel line with the same session and `client=10.8.0.2:<port>`. | `TestRDGatewayChain` |
| RH4 | The RH3 chain with `idle_timeout = "2s"` on both instances, `keepalive = "500ms"`, a silent target, and a test client that sends a keepalive every 500 ms on IN: the session is alive after 5 s, and both forwarded connections still carry data. With `keepalive = "0s"` the OUT connection is closed at a hop after about 2 s and the session ends. | `TestRDGatewayChainIdle` |
| RH5 | Through the chain, a refused channel reaches the client as `0x800759DA`; with the gateway upstream blackholed, the forward closes the client connection and the edge logs `outcome=timeout`. | `TestRDGatewayChainRefusal` |
| RH6 | `cuttle explain` prints the `rd-gateway` and `--channel` lines of D13; the rule editor offers the action only as D14 says and round-trips it. | T0 `TestExplainRDGateway`; T1 `TestAdminRuleRDGateway`; T2 `scripts/admin-check` |

M6.4, admin pages and guide:

| ID | Criterion | Check |
| --- | --- | --- |
| RU1 | The Forwards page lists, adds, edits, and deletes forwards through review and apply; shows each listener's state (bound, retrying, removed, or starting at the next start), the route for the listener's class, and the open connections; and maps validator messages to fields; `TestFormCoverage` lists every key of D12 and its exemption is empty. | T0 `TestFormCoverage`; T1 `TestAdminForwards` |
| RU2 | The RD Gateway page shows status, sessions, and certificate with fingerprint, expiry, and warnings, and no user, domain, workstation, or machine name that a session's client sent, proven by mutation as in RG12; the download requires a session and returns the PEM as `cuttle-rd-gateway.crt`; Renew requires CSRF and a confirmation, then shows the new fingerprint; the settings round-trip through review and apply, and the target ports' "No ports" writes `ports = []` while "Default (3389)" removes the key. | `TestAdminRDGateway` |
| RU3 | The overview, domains filter, and live page show the `rd-gateway` route and the new kinds; the banner appears within 30 days of the certificate's expiry, when `names` are not covered, and while the RD Gateway is unavailable; the restart-required link for `forward` opens Forwards; Test a URL explains a channel and reads a bare host as port 3389. | `TestAdminRDGatewayTraffic` |
| RU4 | The new pages pass the admin browser check at 1280 and 390 px in light and dark appearance, with and without the script, as [0009](0009-web-configuration.md) requires. | T2 `scripts/admin-check` |
| RU5 | The guide gives the configurations, client steps, trust commands, hosts entries, idle budget, D15's advice on forwards, and troubleshooting by the decision log, and the Windows guide gains the firewall and trust steps. | Review of the docs; link check |

M6.5, the WebSocket form (D5). The same mocks; each test runs the
session over the test client's WebSocket form unless it says otherwise.

| ID | Criterion | Check |
| --- | --- | --- |
| WS1 | A local session on the listener, under `Negotiate` and under `NTLM`: the first `RDG_OUT_DATA` with the opening-handshake fields and `Sec-WebSocket-Protocol: binary` gets `401` with exactly `Negotiate` and `NTLM`, and the NEGOTIATE a `401` with the CHALLENGE under the client's scheme, on the same connection; the AUTHENTICATE gets exactly the `101` head of D5, with `Sec-WebSocket-Accept: s3pPLMBiTxaQ9kYGzzhZRbK+xOo=` for the key `dGhlIHNhbXBsZSBub25jZQ==` of RFC 6455 §1.3 and no `Sec-WebSocket-Protocol`; the handshake, tunnel, and authorize answers have the D8 values, each in one unmasked binary frame with FIN set; a channel create for `pc.cuttle.test:3389` gets `S_OK` and a channel id; 19 bytes of an X.224 request reach the target unchanged and 100,000 target bytes, written by the target in one write, return in order in data packets of at most 4,086 data bytes, each frame, and so each packet, at most 4,096 bytes; a client close channel gets its response and closes the target; the channel line has `kind=channel session=` and the payload bytes; `rd_gateway_auth_total{result="ok"}` grows by one per session; `rd_gateway_sessions_active` returns to 0. One run names the session by `RDG-Connection-Id`, another by `ConId` alone. | `TestRDGatewayWebSocket` |
| WS2 | With each packet split into a binary frame and continuations of 1, 7, or 4,096 bytes; with the packets of each setup step coalesced into one frame; with frame boundaries inside packet headers; and with a ping, a pong, and a ping of 125 bytes between the fragments of a message, the session runs as in WS1 and the target receives the bytes unchanged, and each ping gets a pong with its payload. One binary frame of 1,048,640 bytes, 16 data packets of 65,540 bytes each, reaches the target whole. | `TestRDGatewayWebSocketFrames` |
| WS3 | Each of an unmasked frame, a set RSV1 bit, opcode `0x3`, a ping of 126 bytes, a ping without FIN, a continuation without a message, a binary frame inside a fragmented message, a 64-bit length with its top bit set, a close with a one-byte payload, a close with the code 1005, and a text frame ends the session: the client receives a close with 1002, or 1003 for the text frame, then the connection closes, and `rd_gateway_session_errors_total{reason="protocol"}` and a warning with a fixed detail record it. A data packet whose header announces 65,546 bytes, split over two frames, ends the session the same way. The refusal of unmasked frames is proven by mutation. | `TestRDGatewayWebSocketErrors` |
| WS4 | A client close with 1000, one with 4000, and one without a code get a close with 1000, 4000, and 1000, after which the gateway closes the connection, the session ends, and its channel's line has `outcome=ok`. When the target closes, the client receives the close channel packet and, after its close channel response, a close with 1000. At shutdown an open session's client receives a close with 1001, and its channel line has `outcome=shutdown`. | `TestRDGatewayWebSocketClose` |
| WS5 | With `keepalive = "1s"` and the injected clock, server keepalives arrive in binary frames only after the channel opened, one per second of silence; an upgraded session that sends no packet ends after `SetupLimit` with `reason="setup_timeout"` and a close with 1000. With `proxy.idle_timeout = "2s"`, a session whose target is silent and whose client sends nothing ends after about 2 s although server keepalives flow, while one whose client sends a keepalive packet every 500 ms, and one whose client sends only a ping every 500 ms, stay open. | `TestRDGatewayWebSocketTimers` |
| WS6 | `GET /remoteDesktopGateway/` with a complete opening handshake gets `405`, also with an NTLM `Authorization`, never `101`; an unauthenticated `RDG_OUT_DATA` with the handshake gets `401`; an `RDG_IN_DATA` with the handshake for a waiting OUT gets the IN `200` with `Content-Length: 0` and carries the session's packets; an `RDG_IN_DATA` with the id of a WebSocket session gets `400` with `IN for a WebSocket session`, and a second upgrade with a live id `400`; an authenticated OUT whose `Upgrade` names `websocket` but that lacks `Connection: Upgrade`, carries no key, a key of 15 bytes, or version 8 gets the OUT `200` and the 10-byte seed and completes a session in the two-connection form. The refusals of `GET` and IN upgrades and the `101` only after authentication are proven by mutation. | `TestRDGatewayWebSocketRefusals` |
| WS7 | `rd gateway transport` shows `form=websocket upgrade=accepted` for an upgraded session, `form=two-connection upgrade=declined` with a fixed `detail` for each declined case of WS6, and `form=two-connection upgrade=none` without the fields; `rd gateway frame` records a client ping, its pong, and the closes in both directions; `rd gateway packet` records the client's packets with `conn=in` and the server's with `conn=out`. A client that sends a distinctive `Sec-WebSocket-Key`, `Sec-WebSocket-Protocol`, `Origin`, the query parameters `ConId`, `CorId`, and `UsrId`, and the values of RG12, in a successful and in a failed attempt: none of them appears in the log at `debug`, in `/v1/status`, or in the statistics rows. Proven by mutation. | `TestRDGatewayWebSocketLog`; the declined lines in `TestRDGatewayWebSocketRefusals` |
| WS8 | A remote `CONNECT rdg.cuttle.test:443` decided by the `rd-gateway` rule and upgraded runs a whole session to the mock target over its one tunnel, which status lists with the session and which logs one `action=rd-gateway` line with the channel line's session; a channel under the remote default gets `0x800759DA` with rule `remote-default` and no dial. Through the RH3 chain, NTLM completes once, the X.224 bytes arrive, 100,000 target bytes return, the edge logs one `kind=forward` line, and the gateway one `action=rd-gateway` line and one channel line with the same session. The RH4 chain with `idle_timeout = "2s"` on both instances, a silent target, and a client keepalive every 500 ms keeps the session after 5 s with `keepalive = "500ms"`, and also with `"0s"`, because the client's keepalives move bytes on the one connection. | `TestRDGatewayWebSocketHandoff`, `TestRDGatewayWebSocketChain` |
| WS9 | Clients that do not ask for the upgrade keep the two-connection form unchanged: the tests of RG5–RG15 and RH1–RH6 pass, RG10 with its amended upgrade clause; `cmd/cuttle` links no `golang.org/x/net` package. | The existing tests; T0 E2 commands |

Statistics per forward (TASK-0065, D13, D14): the criteria are
[0005 S8–S14 and A11–A14][d5-ac], with the gates named there (T0, T1,
T2 `scripts/admin-check`, and T3 for the migration's time). They amend
`TestRDGatewayChain` and `TestRDGatewayHandoff` (S12) and
`TestAdminForwards` (A13); RU1–RU5 otherwise stand.

Traffic window of the Forwards page (TASK-0071, D14): the criteria are
[0005 A15–A18][d5-ac], T0, T1, and T2 `scripts/admin-check`.

With the user:

| ID | Criterion | Check |
| --- | --- | --- |
| RD1 | The Windows App check below is recorded. | T2, manual, with the user's approval |
| RD2 | The `mstsc` check below is recorded on the user's Windows PC. | T2, manual, with the user |
| RD3 | The end-to-end check below is recorded on the user's deployment. | T2, manual, with the user |

### Device checks

Each check records yes, no, or short notes in the
[compatibility matrix](../COMPATIBILITY.md), never names, addresses, or
fingerprints. Sandboxes follow the setup of
[0012 X1](0012-private-route-failover-and-rechecks.md#device-check-x1):
`XDG_*` and a short `XDG_RUNTIME_DIR`, the `cuttle paths` check, and the
installed service's launchd state recorded before and after. The log of
the instance that serves the RD Gateway runs at `debug` for the check,
so its `rd gateway request` and `rd gateway packet` lines record the
transport form, the scheme and flags, the channel contents, and the
keepalives on each connection (D13). Evidence that a connection went
through the RD Gateway, and not around it, is always that instance's
`kind=channel` decision line for the target, never the target's record
alone.

**H1 and H2, optional, headless.** Research 0005's H1 and H2 with
FreeRDP 3.34.0 built in a scratch prefix with Kerberos off, against a
sandbox instance on `127.0.0.1` with the mock RDP target, run with and
without `no-websockets`, and H2 through a sandbox forward with
`keepalive` on and off. They are the only independent client before the
device checks; the in-tree client shares this record's reading of the
specification. A runner can execute them once the commands are fixed;
if the client opens a window, they need the user's approval first.

**RD1 — Windows App on the operator's Mac**, after M6.2, with the
user's approval at run time, because Windows App is a GUI application,
the trust step changes the login keychain, and the hosts entry needs
`sudo`:

| # | Step | Record | Settles |
| --- | --- | --- | --- |
| 1 | Sandbox with `[rd_gateway] names = ["rdg.cuttle.test"]`, `listen = "127.0.0.1:18443"`, and `log.level = "debug"`; the starter `loopback` rule lets a local session's channel reach `127.0.0.1`. Run `go run ./tools/mockenv rdp-target -listen 127.0.0.1:18389`. The user adds `127.0.0.1 rdg.cuttle.test` to `/etc/hosts` | — | — |
| 2 | In Windows App add the gateway `rdg.cuttle.test:18443` with any credentials, and a PC `127.0.0.1:18389` that uses it, with "Bypass for local addresses" cleared. Before any trust change, connect | Refused, prompted, or continued; whether a choice is remembered | W3 |
| 3 | `cuttle rd-gateway export --out <file>`, then the macOS command of D7; connect again | Reached the channel stage without a prompt; the sandbox log has a `kind=channel` line for `127.0.0.1:18389` with `outcome=ok`, and the mock target recorded an X.224 request | A1, A6 (`name:port`), A9, W3, W4 |
| 4 | Read the sandbox log | `upgrade=` value, scheme, NTLM flags, resource names; keepalives on `in` and their interval if the session lasted a minute | W1, W2, A2, A3; A10 in part |
| 5 | Remove the trust with `security remove-trusted-cert <file>` and the certificate from the login keychain, remove the hosts line, stop the sandbox; launchd state unchanged | — | — |

**RD2 — `mstsc` on the user's Windows PC** (Q6), after M6.3, on the
user's deployment: the PC is on the edge's LAN and in the edge's
`proxy.remote.sources`, and reaches the gateway through the edge's LAN
forward, as in Configuration examples. The user adds the hosts entry
`<edge LAN address> rdg.internal.example` as an administrator, and the
gateway instance's log runs at `debug` for the check.

| # | Step | Record | Settles |
| --- | --- | --- | --- |
| 1 | Set `mstsc` as in Client configuration; before installing the certificate, connect to a work PC | The message | M5 (baseline) |
| 2 | `certutil -user -addstore Root cuttle-rd-gateway.crt`; connect to a work PC by its fully qualified name, sign in, and work | Connected without a certificate, revocation, or name warning; the edge's `kind=forward` lines with the PC's LAN address, and the gateway's `action=rd-gateway` lines, one in the WebSocket form and two in the two-connection form, and one `kind=channel` line with one session id; the scheme, flags, transport form, and channel contents in the gateway's debug lines | A1, A2, A3, A4, A7; M1, M5 (a), M6, M9, M10 |
| 3 | Only if the forward does not listen on 443: the gateway name with `:<port>` in the dialog and in `gatewayhostname` | Accepted or not | A6, M8 |
| 4 | Leave the session idle for 15 minutes, then use it | Still usable; client keepalives on `in` and server keepalives on `out` in the gateway's debug lines | A5, M12 |
| 5 | Set the gateway's log level back | — | — |

If the user wants the client items settled before M6.3, steps 1 and 2
can run earlier against a sandbox cuttle.exe on the same PC, with the
RD Gateway's listener on loopback, a hosts entry for its name, and a
channel to a closed port, which `mstsc` reports as `0x800759DD` after
every gateway phase.

**RD3 — Windows App end to end** on the user's deployment, after
M6.3, with the user: the gateway instance's `[rd_gateway]` and rules
and the edge's forward on `127.0.0.1:443` as in Configuration examples
(8443 if A8 fails), the hosts entry on the edge machine, and the trust
step. Windows App on the edge machine connects to a work PC by a name
that only the gateway's network resolves (W6), signs in, and works; the
session stays usable after 15 minutes idle (H2 on the real chain, M12).
The gateway's debug lines record the client's keepalives on `in`, with
their interval, and the server's on `out` (A5, A10), and `cuttle status`
on both instances shows the forward, the handoff tunnels, and the
channel. The installed services take the candidate only with the
user's consent; otherwise RD2 and RD3 wait for the release.

From M6.5 on, the `rd gateway transport` line names each session's form
(D13). RD2 step 2 and RD3 record it for each client, and in the
WebSocket form whether the client keeps the session with keepalive
packets or WebSocket pings, from the `rd gateway packet` and `rd gateway
frame` lines (A11, A12). RD1 ran before M6.5.

**RD3 in part, 2026-12-02.** RD3 ran with the user on their deployment
as far as one target PC, and the
[compatibility matrix](../COMPATIBILITY.md#rd3-windows-app-end-to-end)
records it. Windows App 11.4.5 on macOS 27.2.1 on the edge machine used
the edge's loopback forward on 8443, because the bind on 443 failed
(A8); the edge routed the forward's target `upstream` through the chain
to the gateway instance on another Mac, whose RD Gateway took the
session in the WebSocket form with any credentials; and the target was
a Windows PC of the gateway's network, named by its address and decided
`direct` by the gateway's rules.

- Under 0.5.0, sign-in and the channel worked and the first screen
  appeared; then every session froze, and the client reconnected again
  and again. A plain forward to the same PC over the same chain did not
  stall. The cause was the size of the server's data packets, fixed by
  TASK-0059 and released in 0.5.1 (D10, Data packet size).
- With the fix, first in a sandbox instance of the candidate and then
  with 0.5.1 installed on both machines, a session to the PC worked
  without a buffer error or a reconnect, and the client sent keepalives
  every 8 s.
- An attempt whose gateway name in the client had a wrong host name
  stayed at the credentials prompt, with `Host not found
  (authoritative)` in the client's log, and nothing reached cuttle.
- Windows App accepted the gateway name with `:8443` (A6).

**RD3 completed, 2026-12-03.** The rest of RD3 ran with the user, with
0.5.1 on both instances and the same client, and the
[compatibility matrix](../COMPATIBILITY.md#rd3-windows-app-end-to-end)
records it. RD3 is complete.

The first two steps used the forward setup, with "Use HTTP proxy" off,
so that the client connects to the gateway name itself; the last three
used the proxy setup, with the option on.

- A session to a second PC worked.
- The idle step: a session stayed open through 15 idle minutes, with
  the client sending keepalives every 8 s and no buffer error or
  reconnect, and worked afterwards (H2 on the real chain).
- W5: with "Use HTTP proxy" on, the edge instance as the Mac's HTTPS
  proxy, the gateway name without a port, and the edge machine's hosts
  entry for the gateway name still in place, the client sent its
  gateway connection to the edge's proxy port as
  `CONNECT <gateway name>:443`. The edge's rule for the gateway name
  sent it `upstream` to the gateway instance, whose `rd-gateway` rule
  handed it to the RD Gateway, and the session worked. The tunnel
  carries the client's own TLS to the RD Gateway, so the client checks
  the gateway's certificate as before, and the trust step stays.
- W6, in the same proxy setup with the hosts entry still in place: the
  gateway machine got a temporary hosts entry, removed afterwards, for
  a name that the edge machine could not resolve. A channel to that
  name was looked up by the gateway instance, decided `direct` by its
  rules, and reached the PC.
- With the edge machine's hosts entry for the gateway name removed, a
  session in the proxy setup worked again, so this setup needs no
  forward, no hosts entry, and no port in the gateway name (W5).

RD2 has not run, and M6 closes with it. Since A8 failed, a Mac edge's
LAN forward listens on 8443, so RD2 step 3 applies whenever the edge is
a Mac.

## Assumptions

| ID | Assumption | Smallest check |
| --- | --- | --- |
| A1 | `mstsc` and Windows App accept a self-signed `CA:FALSE` certificate installed as a trusted root, without a revocation failure | RD1 step 3; RD2 step 2 (M5 (a)) |
| A2 | Windows' Negotiate package sends bare NTLM under `Negotiate` when Kerberos is unavailable, as Windows App did; otherwise D6's mitigation and fallback apply | RD1 step 4; RD2 step 2 (M1) |
| A3 | Both clients continue in the two-connection form when the OUT request gets `200` | RD1 step 4; RD2 step 2 (M9); H1 |
| A4 | `mstsc` reads the OUT `200` without length and the 10-byte seed | RD2 step 2 |
| A5 | Clients accept server keepalives in the data phase | H1; RD2 step 4; RD3 |
| A6 | One DNS name mapped by hosts entries works in both clients, and so does `name:port` | RD1 step 3; RD2 steps 2–3; RD3 |
| A7 | An RSA 2048 certificate with key encipherment passes `mstsc`'s key-usage check | RD2 step 2 (M6) |
| A8 | macOS lets a user process bind a port below 1024 on a specific address | RD3 (the forward on 443); otherwise 8443. **Did not hold** (2026-12-02, RD3): the edge's forward on `127.0.0.1:443` failed with `listen tcp 127.0.0.1:443: bind: permission denied`, and, being a loopback forward, stopped `cuttle serve` at start (D2); on a Mac the forwards listen on 8443, and Windows App accepts the gateway name with `:8443` |
| A9 | Windows App honors trust settings in the user's login keychain | RD1 step 3 |
| A10 | Windows App on macOS sends keepalives on IN about once a minute, or answers the server's, as Windows clients do; MS-TSGU note 53 lists Windows clients only. Without either, an idle session of Windows App ends after the shortest `proxy.idle_timeout` along the path, one hour by default (D9) | RD3; RD1 step 4 when the session lasts a minute |
| A11 | `mstsc` and Windows App accept the `101` without `Sec-WebSocket-Protocol`, although Windows App offers `binary`, and run the session in the WebSocket form. A client that refuses it might not fall back to two connections, and nothing turns the form off (Follow-ups) | RD3 (Windows App); RD2 step 2 (`mstsc`) |
| A12 | In the WebSocket form clients send keepalive packets, or WebSocket pings, on the one connection, as they send keepalives on IN (A10) | RD3; RD2 step 4 |
| W5 | Windows App on macOS sends its gateway connection through the Mac's proxy settings when its proxy option is on, so that it reaches the edge's proxy port as a `CONNECT` to the gateway name ([research 0005 W5][r5-oq]) | RD3. **Held** (2026-12-03, RD3): with "Use HTTP proxy" on, the edge instance as the Mac's HTTPS proxy, and the gateway name without a port, the gateway connection arrived at the edge's proxy as `CONNECT` to the gateway name on 443 and reached the RD Gateway through the edge's rule and the gateway's `rd-gateway` rule, also without a hosts entry on the edge machine; with the option off, the client connects to the gateway name itself (Client configuration) |
| W6 | Windows App on macOS passes a target name to the gateway without needing to resolve it on the client, so a PC that only the gateway's network resolves can be reached ([research 0005 W6][r5-oq]) | RD3. **Held** (2026-12-03, RD3, in the proxy setup): a channel to a name that only the gateway instance resolved, and the edge machine could not, was looked up by the gateway instance, decided `direct`, and reached the PC |

## Implementation split

| Stage | Contents | Criteria | Gates |
| --- | --- | --- | --- |
| M6.1 | `[[forward]]`: schema, validation, canonical writer, listeners with the source check and caps, decision kind `forward` without port policy, synthetic `CONNECT` head, relay, logs, counters, status, explain, reload, shutdown; `TestFormCoverage` exemption | FW1–FW7 | T0, T1 |
| M6.2 | `[rd_gateway]` with its listener: `internal/ntlm` (accepting any credentials), `internal/rdgw` (packets, sessions, two-connection transport, keepalives, timers), certificate store and `cuttle rd-gateway cert`, `export`, `renew`, the opener with kind `channel` and `rd_gateway.ports`, logs, counters, status, `paths`; test client and mock target; `mockenv rdp-target` | RG1–RG15 | T0, T1 |
| M6.3 | The `rd-gateway` action, its validation and policy, the handoff for `CONNECT` and forwards, `session=` on tunnel lines, explain, the rule editor's option; the chain tests | RH1–RH6 | T0, T1, T2 (`scripts/admin-check`) |
| M6.4 | After the user approves a prototype: the Forwards and RD Gateway pages, overview, domains, live, Test a URL, the route color; `docs/RD_GATEWAY.md`, the Windows guide's additions, the README link; the exemption emptied | RU1–RU5 | T0, T1, T2 (`scripts/admin-check`) |
| M6.5 | The WebSocket form (D5, Q3 revised): the RFC 6455 server side in `internal/rdgw`, the `ConId` alternative, the transport and frame debug lines, the test client's WebSocket form with options for fragmentation and control frames, and RG10's amended clause | WS1–WS9 | T0, T1 |

M6.1 and M6.2 are independent and may land in either order; M6.3 needs
both; M6.4 needs M6.3 and the prototype. RD1 can run after M6.2 with
the listener alone; RD2 and RD3 need M6.3 and the deployment. The
device checks run alongside M6.4, as AGENTS.md allows, unless their
outcome would change it. M6.5 needs M6.3 and is independent of M6.4.
M6 closes when M6.1–M6.5 have landed with their evidence and RD1, RD2,
and RD3 pass; RD1 ran before M6.5, and RD2 and RD3 record the transport
form (A11, A12).

## Changes to other records

Applied when the stage that changes the behavior lands, so that
accepted records describe landed behavior; the roadmap section and the
design index are applied with this record.

- **0002:** D1 (packages `internal/ntlm`, `internal/rdgw`); D4 (kinds
  `forward` and `channel` and their port policies; the action
  `rd-gateway`); D5 (the synthetic `CONNECT` head; the handoff); D6 (the
  `400` for plain HTTP decided `rd-gateway`; a pointer to 0013 D11 for
  channels); D7 (the counters and labels of D13); D8 (fields `forward`,
  `session`, `hresult`); Interfaces (the new `Kind` and `Action`
  values).
- **0003:** D3 (the synthetic head); D9 (forward and RD Gateway
  listeners follow it); D10 (forwards have no port policy; channels use
  `rd_gateway.ports`; the `rd-gateway` action is how a remote client
  reaches this instance's RD Gateway, with no exception to the address
  policy); D13 (a pointer to this record's configuration examples).
- **0004:** D3 (`[[forward]]`, `[rd_gateway]`, the action value); D4
  (the D12 errors and warnings); D6 (D12's reload rules).
- **0005:** D1 (route value `rd-gateway`); D2 (schema version 2 and its
  migration, made in TASK-0053 iteration 2); D9 (the route filter, the
  certificate download and renew endpoints, the two pages).
- **CHANGELOG** (the release task that carries M6.3): an "Upgrading"
  note: "The statistics database moves to schema version 2 at the first
  start, keeping every row, so that it can record the new route
  `rd-gateway`. An earlier release then refuses it and runs without
  statistics; to downgrade, stop cuttle, remove `stats.db` and its
  `-wal` and `-shm` files, and accept the loss of the statistics."
- **0006:** D1 and D2 (the `rd-gateway` directory and its files, `cuttle
  paths`); D3 (`cuttle rd-gateway`, the explain flags); D4 (`forwards`,
  `rd_gateway`, tunnel kinds); D6 (forwards and sessions in steps 1 and
  4); D7 (the D13 lines).
- **0007:** D2 (the MS-TSGU test client and the mock RDP target,
  `mockenv rdp-target`; the client's WebSocket form, with M6.5); D8
  (H1, H2, and RD1–RD3 as M6's client checks).
- **0009:** D2, D3, D4, D6, D8, and D11 as D14 describes.
- **0011:** D1 (scope rows for the forward and the RD Gateway); D11 (the
  Windows guide's firewall and trust steps). Because these change
  decisions of 0011, the release that carries them gets the outside
  tester's Part A under D15 (D16). D15 itself and the
  [Windows checklist](../WINDOWS_CHECKLIST.md) are unchanged.
- **GLOSSARY:** RD Gateway, forward, handoff, gateway session, channel,
  target PC; the gateway session's one WebSocket connection, with
  M6.5.
- **COMPATIBILITY:** rows for H1, H2, and RD1–RD3.
- **ROADMAP:** the M6 section, placed ahead of M3.2 and M3.3 by the
  user's answer to Q7, and a Later entry for the Microsoft RD Gateway
  upstream (applied now).
- **Research 0005:** corrected with this record's iteration 2 (§1.2,
  §1.4, §1.6, §2.3; its header lists the changes).

TASK-0065, statistics per forward, applied by the implementer in the
change that lands it; 0005 and this record are amended with the design:

- **0009:** D3.1 (the overview's Forwards table), D3.2 (the domains
  page's Forward select), D3.14 ("the target's last 24 hours" becomes
  the forward's own), and D9 (a row for `ForwardTotals` and
  `Filter.Forward`; forwards, like rules, keep traffic by name).
- **README:** the statistics paragraph of "Admin UI and statistics":
  rows per host, route, rule, source, interface, and forward; the
  overview's totals per forward; the domains filter by forward.
- **RD_GATEWAY:** the Statistics section: forwards count under their
  target host and under their own name, which the Forwards page and the
  overview total, replacing "The statistics have no key per forward.";
  the downgrade bullet names schema version 3 as well.
- **CHANGELOG** `[Unreleased]`, opened above 0.5.1 unless another
  change has opened it: under Added, statistics per forward on the
  overview, the domains page, and the Forwards page; under Changed, the
  Forwards page's "Last 24 hours" in place of the target host's totals;
  under Upgrading: "The statistics database moves to schema
  version 3 at the first start, keeping every row, so that it can
  record each forward's connections under the forward's name. Rows
  from before the upgrade have no forward, so a forward's totals start
  at the upgrade. 0.5.1 and earlier then refuse the database and run
  without statistics; to downgrade, stop cuttle, remove `stats.db` and
  its `-wal` and `-shm` files, and accept the loss of the statistics."
- **GLOSSARY:** no new term; "Forward" already defines the entry whose
  name the statistics use.
- **WINDOWS_CHECKLIST:** unchanged; its A11 reads the domains page as
  before. The change touches no `_windows.go` file, `internal/sysx`, or
  decision of 0011, so by itself it does not call for the outside
  tester under 0011 D15.

TASK-0071, the traffic window of the Forwards page, applied by the
implementer in the change that lands it; 0005 and this record are
amended with the design:

- **0009:** D3.2 (the Forwards page's link to the domains page names and
  carries the window), D3.14 (the forward's own traffic over the page's
  window, 24 hours by default), and D9 (the `ForwardTotals` row, and the
  Forwards page as the exception to the 24-hour preset of the
  configuration pages, its delete review excepted).
- **RD_GATEWAY:** the Statistics section and the page list of "The admin
  UI": the Forwards page shows each forward's traffic over the last
  hour, 24 hours, 7 days, or 30 days.
- **CHANGELOG** `[Unreleased]`, under Added: the Forwards page's window,
  with the row menu's hosts link and the return after an edit.
- **README, GLOSSARY, and WINDOWS_CHECKLIST:** unchanged. No
  `_windows.go` file, `internal/sysx`, or decision of 0011 changes.

## Follow-ups

Out of scope; the orchestrator decides whether to record them in
[OPEN_ISSUES.md](../OPEN_ISSUES.md):

- A Microsoft RD Gateway upstream of cuttle (D17), once a deployment has
  one; research 0005's Q10 checks need its Windows Server.
- A generated private CA with name constraints, if check M5 shows that
  `mstsc` refuses the self-signed certificate (D7).
- A setting that turns the WebSocket form off, or an echo of
  `Sec-WebSocket-Protocol: binary`, if a device check shows a client
  that fails with the `101` instead of falling back (A11).
- One account checked with NTLMv2, if the user later wants a check
  beyond the allowlist, or if check M1 shows that `mstsc` needs SPNEGO
  with a `mechListMIC` (D6). Described here so that the seam stays
  clear; it is not part of M6. A key `rd_gateway.auth = "account"` with
  `rd_gateway.user` would verify
  `HMAC_MD5(HMAC_MD5(NTHash, UNICODE(Uppercase(user) + domain)),
  serverChallenge + blob)` against the first 16 bytes of
  `NtChallengeResponse`, in constant time, with the user and domain the
  client sent, the user compared without regard to case and the domain
  not at all, refusing NTLMv1 and anonymous messages; MS-NLMP section
  4.2.4 gives the test vector. NTLMv2 needs the NT hash, so the
  Argon2id hash of [0005 D6][d5-6] cannot serve: `cuttle rd-gateway
  passwd` would store `nthash$<32 hex digits>` in a private file under
  `$XDG_DATA_HOME/cuttle/rd-gateway/` with the atomic write of
  [0004 D7][d4-7], never in `config.toml`, and warn that the hash is a
  password equivalent for NTLM, so it must not be a target PC's
  password. IN would then also require the same verified user as OUT
  (D5), and the session's `Auth` (D17) already carries the user.
- Sources per forward, if an operator wants a forward's clients to be
  fewer than the instance's remote sources.
- UDP, PAA, Basic, and Kerberos, if a client in scope ever needs one.

## Questions for the user

The user answered all seven on 2026-12-01, each with the recommended
option: accept any credentials only (Q1, (a)); one DNS name with hosts
entries (Q2, (a)); WebSocket only if a check needs it (Q3, (a)); a
general forward (Q4, (a)); the pages after a prototype (Q5, (a)); the
user runs the `mstsc` check on a Windows PC of their own (Q6, (a)); and
M6 ahead of M3.2 and M3.3 (Q7, (a)). The questions are kept as asked
in iteration 1, when the one-account stage was M6.5 and the WebSocket
stage M6.6.

- **Q1. How should the RD Gateway authenticate clients?**
  - **(a) Accept any credentials (recommended).** The source allowlist
    and the firewalls are the boundary, as decided; clients complete the
    handshake with whatever they type, one prompt covers gateway and PC,
    and no password is stored. Stage M6.5 is not built.
  - **(b) Accept any now, one account as a later stage (M6.5).** The same
    first release; one account checked with NTLMv2 follows when wanted.
  - **(c) One account from the start.** M6.5 joins M6.2. The gateway
    then stores an NT hash, a password equivalent for NTLM, and the
    clients need that account's password, a second prompt unless it is
    also the PC's.
- **Q2. Which gateway name do the clients type?**
  - **(a) One DNS name under a domain the network uses, such as
    `rdg.internal.example`, mapped to the edge by a hosts entry on each
    client machine (recommended).** Both clients' documented rules hold,
    one certificate name covers every client, and nothing needs
    checking beyond RD1–RD3.
  - **(b) `localhost`,** for clients on the edge machine only. Whether
    `mstsc` accepts it is open (M11), and clients on the LAN still need
    (a).
  - **(c) The edge's IP address.** Whether either client matches an IP
    address in the certificate is open (M11, W7), and the gateway then
    gets no server name.
- **Q3. Should the first RD Gateway stage include the WebSocket form?**
  - **(a) No: the two-connection form only, and WebSocket only if a
    device check shows a client needs it (recommended).** It serves
    every client, and keepalives handle the idle OUT connection.
  - **(b) Yes, both forms in M6.2.** One connection and one
    authentication per session, for RFC 6455 framing written in cuttle
    and its tests, with one client behavior (the subprotocol echo) still
    open.
- **Q4. Should the forward be a general TCP forward?**
  - **(a) Yes: `[[forward]]` to any name and port, routed by the rules
    (recommended).** The same code serves the RD Gateway, other TCP
    services such as SSH behind the gateway instance, and later a
    Microsoft RD Gateway by its own name.
  - **(b) No: a forward only to an RD Gateway.** Slightly less to
    explain; the rules, logs, and limits are the same work.
- **Q5. How should the admin UI arrive?**
  - **(a) Functional stages first, editable in the Advanced editor; a
    prototype of the Forwards and RD Gateway pages for your approval;
    then M6.4 builds them (recommended).** The UI stays a finished
    product, and the device checks can start before it.
  - **(b) Each stage builds its own pages without a separate
    prototype.**
  - **(c) No new pages; TOML only.**
- **Q6. Who runs the `mstsc` check?**
  - **(a) You, on a Windows PC of the edge's LAN, if there is one
    (recommended in that case).** It also covers the LAN forward and a
    real session end to end (RD3).
  - **(b) The outside tester, through a new optional Part C of the
    Windows checklist.** It proves every gateway phase, but a full
    session needs a target PC the tester can reach.
  - **(c) Both.**
- **Q7. Where does M6 go in the roadmap?**
  - **(a) Next, after the v0.4.0 release, ahead of M3.2 and M3.3
    (recommended),** as M4 went ahead of them.
  - **(b) After M3.2 and M3.3.**

## Decisions of the user

Given on 2026-12-01 and binding for this record. With the task:

- The clients are Windows `mstsc` and Windows App on macOS; iOS,
  Android, and web clients are out of scope (D1).
- Both ends sit behind firewalls and the client sources are known
  addresses, enforced by cuttle's source allowlist; gateway
  authentication only has to satisfy the clients' handshake, and no
  hardening is added without a named attacker (D15).
- The topology: an edge port forwarded at the TCP level through the
  chain to the instance that terminates TLS and MS-TSGU and dials the
  target PC through its own routing (D1–D3).
- No Microsoft RD Gateway exists in the deployment; supporting one
  upstream comes later at lower priority, and the design leaves room
  (D17).
- A certificate that cuttle generates itself, installed once on each
  client, if research supports it (D7).
- No Kerberos, no UDP transport, no RPC over HTTP (D1).

Answers to the questions of iteration 1:

- **Q1.** Accept any credentials only. The one-account stage is
  dropped; checking an account remains a described extension
  (Follow-ups), and M6 has no authentication key, password command, or
  NT-hash file (D6, D12).
- **Q2.** Clients use one DNS name, such as `rdg.internal.example`,
  that a hosts entry maps to the edge; `localhost` and IP addresses are
  not the supported path, so `names` refuses IP literals and warns
  about `localhost` (D7, D12).
- **Q3.** The WebSocket form waits for a device check that needs it,
  as the conditional stage M6.5 (D5). Revised on 2026-12-02, below.
- **Q4.** The forward is general, to any name and port (D2).
- **Q5.** The admin pages follow the functional stages, after a
  prototype that the user approves (D14, M6.4).
- **Q6.** The user runs the `mstsc` check RD2 on a Windows PC of their
  own; the outside tester gets no part for it, and 0011 D15's release
  rule applies separately (D16).
- **Q7.** M6 goes ahead of M3.2 and M3.3, whose checks and guide run
  alongside ([roadmap](../ROADMAP.md)).

Revised on 2026-12-02:

- **Q3, revised.** Build the WebSocket form as stage M6.5 of M6. Device
  check RD1 (2026-12-01, [compatibility matrix](../COMPATIBILITY.md))
  showed Windows App 11.4.5 on macOS first sending `RDG_OUT_DATA` with
  `Upgrade: websocket`, completing NTLM on that request with NEGOTIATE
  flags `0xE208A235`, and, after the gateway's `200`, opening the
  two-connection form on new connections. The user chose to serve the
  form the client asks for first: one TLS connection and one
  authentication per session and no failed attempt; throughput is the
  same. The two-connection form stays for clients that do not ask for
  the upgrade (D5, WS1–WS9).

Given on 2026-12-23, for TASK-0071:

- The traffic column of the Forwards page follows a window chosen on
  the page: the presets `1h`, `24h`, `7d`, and `30d`, with `24h` by
  default (D14).

## Consequences

- Remote Desktop reaches the user's Windows PCs through the chain with
  forward ports on the edge instance only, or its proxy port for
  Windows App with "Use HTTP proxy" on (W5), and no new port on the
  gateway instance, and each PC is dialed under the gateway instance's
  rules, address policy, and interface plans.
- Each client machine installs the gateway certificate once and, in
  the forward setup, keeps a hosts entry for the gateway name. Renewing
  the certificate, at most every 825 days or after `names` change,
  means installing it again on every client.
- The gateway instance needs `allow_direct` and an
  `allow_remote_private` rule naming the target PCs, as remote private
  reach does elsewhere, and port 3389 is open only to channels.
- Anyone admitted by the source allowlist can open a channel that the
  rules allow, because the RD Gateway accepts any credentials; each
  PC's own login remains.
- A forward on loopback can be written to by any web page on that
  machine; forwards are meant for services that use TLS for their own
  name or authenticate their clients (D15).
- The decision log has a line per forwarded connection at the edge, per
  handoff and channel at the gateway, and the gateway's statistics show
  an RDP session under two routes.
- The first start of a release with M6.3 migrates the statistics
  database to schema version 2 (D13; TASK-0053 iteration 2). An earlier
  release then refuses that database and runs without statistics, so a
  downgrade needs the database removed, and loses its rows, before the
  older release records statistics again.
- An idle session's OUT connection carries a server keepalive every
  minute through every hop; whether its IN connection carries the
  client's depends on the client (assumption A10, D9). In the WebSocket
  form one connection carries both (A12).
- Clients that ask for the upgrade, as Windows App does, take one TLS
  connection and one NTLM exchange per session, and a handed-over
  session of theirs logs one `action=rd-gateway` line instead of two
  (D5).
- The forward gives cuttle a general TCP port forward, routed by the
  rules, for other services too.
- The same features also allow the placement the user did not choose:
  an RD Gateway on the edge instance whose channels go through the chain
  as `CONNECT` to the PC, which needs 3389 in the gateway instance's
  `proxy.remote.ports` (Alternatives considered).

## Alternatives considered

- **A forward specific to the RD Gateway.** It would save nothing:
  routing, limits, and logs are the same work, and a general forward
  also serves other services and the later Microsoft gateway (Q4).
- **The edge reaching the RD Gateway's own listener on the private-link
  address, with a `direct` route.** It needs a second exposed port on
  the gateway machine and a link that routes the edge to it, and fails
  through any proxy between the two. It stays possible with
  `rd_gateway.listen`; the handoff is the recommended path.
- **Recognizing a `CONNECT` to the RD Gateway's names without a rule.**
  Smaller, but invisible in the rules, `cuttle explain`, and Test a
  URL, and it would bypass rule order.
- **An exception in 0003 D10 and D11 for the instance's own port.** It
  would open a dial to `self` for remote clients, which those decisions
  exist to prevent.
- **Channels judged as the gateway instance's own traffic.** With
  accept-any, everyone admitted would get a local client's reach,
  private literals without a rule included (D10).
- **3389 in `proxy.remote.ports`.** It opens the port to every remote
  `CONNECT`, not only to channels (D10).
- **The RD Gateway on the edge instance, channels as `CONNECT` through
  the chain.** No forward and no handoff; but the gateway instance must
  then open 3389 to every remote `CONNECT` from the edge, each edge
  needs its own certificate and trust, and the user chose termination at
  the far end.
- **The WebSocket form first, or only.** A WebSocket-only gateway fails a
  client that does not ask for the upgrade, as one Mac client release
  did, so the form came as stage M6.5 beside the two-connection form,
  once RD1 showed Windows App asking for it first (D5, Q3 revised).
- **A private CA.** Its trusted key vouches for every name on every
  client; a self-signed `CA:FALSE` certificate vouches only for the
  gateway names (D7). It stays the fallback if check M5 fails.
- **ECDSA P-256.** Smaller and faster, but `mstsc`'s key-usage check
  might refuse a key without encipherment (M6); RSA 2048 meets every
  documented rule.
- **Automatic certificate renewal.** Every client would fail at the next
  connection until it installs the new certificate; an expiry warning
  and a deliberate `renew` are clearer.
- **Accepting SPNEGO.** An accept-any server cannot compute the
  `mechListMIC` that SPNEGO with NTLM may require (D6).
- **PAA cookies or Basic.** PAA needs distributed `.rdp` files; Basic
  carries the password in clear text inside TLS and covers no client
  that NTLM does not (D6).
- **One account checked with NTLMv2.** Proposed in iteration 1 as an
  optional stage. The user chose to accept any credentials (Q1): the
  allowlist is the boundary, and the account would add a password file
  that holds a password equivalent. It stays a described extension
  (Follow-ups), which could not keep the password as the Argon2id hash
  that the admin password uses, because NTLMv2 needs the NT hash.
- **`localhost` or IP addresses as the gateway name.** Fewer hosts
  entries, but whether `mstsc` takes `localhost` and whether either
  client matches an IP address SAN are open, and an IP literal gives the
  gateway no server name; the user chose one DNS name (Q2).
- **rdpgw, go-ntlm, or a WebSocket module.** rdpgw is not a library and
  pulls a large tree; go-ntlm has the CHALLENGE defects and a BSD
  four-clause licence; the parts cuttle needs are small enough to write
  without a new module ([research 0005 §7][r5-7-1]).
- **No server keepalives, with a longer `idle_timeout`.** It would need
  every hop and every middlebox to tolerate an hour of silence, and
  would keep dead tunnels open; a keepalive a minute costs a few bytes
  (D9).
- **Logging the client's user name.** It is personal data that the
  decision log never holds; the client address and the session id are
  enough to follow a session (D15).

TASK-0071, the traffic window of the Forwards page:

- **The control in the page's head**, where the overview and the domains
  page have it. It would sit beside "Add forward" and read as the window
  of the whole page, listener states included.
- **A date range as well.** It needs two date fields and their errors on
  a configuration page, for a question that the domains page answers
  with the forward filter kept.
- **Remembering the window** in the session or the browser. A page would
  then show different numbers at one address, and no other page
  remembers its window.
- **Leaving the page at 24 hours** and pointing to the overview, whose
  Forwards table follows the window. It answers the question in another
  place than the one where the operator looks at a forward; the user
  chose the window on the page.

[kb5135557]: https://support.microsoft.com/en-us/help/5135557
[rfc6455-41]: https://www.rfc-editor.org/rfc/rfc6455#section-4.1
[rfc6455-421]: https://www.rfc-editor.org/rfc/rfc6455#section-4.2.1
[rfc6455-5]: https://www.rfc-editor.org/rfc/rfc6455#section-5
[tsgu-2233]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/29df58fb-131e-4e46-99b0-7dfec0cc33b9
[d2-1]: 0002-proxy-core-and-routing.md#d1-toolchain-dependencies-and-layout
[d2-2]: 0002-proxy-core-and-routing.md#d2-front-end-on-nethttpserver
[d2-3]: 0002-proxy-core-and-routing.md#d3-authority-normalization
[d2-4]: 0002-proxy-core-and-routing.md#d4-rules-and-evaluation-order
[d2-5]: 0002-proxy-core-and-routing.md#d5-actions-and-forwarding
[d2-6]: 0002-proxy-core-and-routing.md#d6-responses-generated-by-cuttle
[d2-7]: 0002-proxy-core-and-routing.md#d7-byte-accounting-and-live-counters
[d2-8]: 0002-proxy-core-and-routing.md#d8-decision-log
[d2-fail]: 0002-proxy-core-and-routing.md#failure-behavior
[d3-3]: 0003-upstream-chaining-and-exposure.md#d3-connect-through-an-upstream
[d3-5]: 0003-upstream-chaining-and-exposure.md#d5-non-disclosure-toward-an-egress-proxy
[d3-6]: 0003-upstream-chaining-and-exposure.md#d6-upstream-failures-and-proxy-status
[d3-7]: 0003-upstream-chaining-and-exposure.md#d7-timeouts
[d3-8]: 0003-upstream-chaining-and-exposure.md#d8-unreachable-upstream-hold
[d3-9]: 0003-upstream-chaining-and-exposure.md#d9-listeners
[d3-10]: 0003-upstream-chaining-and-exposure.md#d10-source-classes-and-remote-policy
[d3-11]: 0003-upstream-chaining-and-exposure.md#d11-destination-address-policy-for-direct-routes
[d3-12]: 0003-upstream-chaining-and-exposure.md#d12-connection-limits
[d3-13]: 0003-upstream-chaining-and-exposure.md#d13-edge-gateway-and-egress-deployment
[d4-3]: 0004-configuration-and-reload.md#d3-schema
[d4-4]: 0004-configuration-and-reload.md#d4-validation
[d4-6]: 0004-configuration-and-reload.md#d6-reload
[d4-7]: 0004-configuration-and-reload.md#d7-atomic-write
[d5-1]: 0005-statistics-and-admin.md#d1-recorded-data
[d5-2]: 0005-statistics-and-admin.md#d2-schema
[d5-4]: 0005-statistics-and-admin.md#d4-write-path
[d5-6]: 0005-statistics-and-admin.md#d6-password
[d5-9]: 0005-statistics-and-admin.md#d9-dashboard
[d5-ac]: 0005-statistics-and-admin.md#acceptance-criteria
[d6-1]: 0006-packaging-paths-and-lifecycle.md#d1-paths
[d6-2]: 0006-packaging-paths-and-lifecycle.md#d2-permissions
[d6-3]: 0006-packaging-paths-and-lifecycle.md#d3-command-line
[d6-4]: 0006-packaging-paths-and-lifecycle.md#d4-control-socket
[d6-6]: 0006-packaging-paths-and-lifecycle.md#d6-signals-and-shutdown
[d6-7]: 0006-packaging-paths-and-lifecycle.md#d7-logging-and-rotation
[d7-ac]: 0007-test-environment-and-gates.md#acceptance-criteria
[d8-7]: 0008-interface-selection.md#d7-dial-plan
[d9-1]: 0009-web-configuration.md#d1-principles
[d9-2]: 0009-web-configuration.md#d2-information-architecture-and-navigation
[d9-6]: 0009-web-configuration.md#d6-configuration-model-and-canonical-writer
[d9-7]: 0009-web-configuration.md#d7-edit-and-save-pipeline
[d9-8]: 0009-web-configuration.md#d8-test-a-url
[d9-9]: 0009-web-configuration.md#d9-usage-and-traffic-hints
[d9-11]: 0009-web-configuration.md#d11-visual-system
[d9-31]: 0009-web-configuration.md#d31-overview
[d9-34]: 0009-web-configuration.md#d34-rule-editor
[d9-37]: 0009-web-configuration.md#d37-proxy-remote-clients-general
[d10-7]: 0010-resolved-address-rules-and-remote-private-reach.md#d7-remote-private-reach-allow_remote_private
[d10-9]: 0010-resolved-address-rules-and-remote-private-reach.md#d9-explain-and-test-a-url
[d10-13]: 0010-resolved-address-rules-and-remote-private-reach.md#d13-writing-a-pac-as-rules-and-example-configurations
[d11-1]: 0011-windows-platform.md#d1-scope-and-targets
[d11-5]: 0011-windows-platform.md#d5-private-files-and-directories
[d11-11]: 0011-windows-platform.md#d11-running-cuttle-on-windows
[d11-14]: 0011-windows-platform.md#d14-gates
[d11-15]: 0011-windows-platform.md#d15-outside-tester-and-milestone-close
[d12]: 0012-private-route-failover-and-rechecks.md
[r5]: ../research/0005-rd-gateway-relay.md
[r5-1-2]: ../research/0005-rd-gateway-relay.md#12-the-two-connection-form
[r5-1-3]: ../research/0005-rd-gateway-relay.md#13-the-websocket-form
[r5-1-4]: ../research/0005-rd-gateway-relay.md#14-packets
[r5-1-5]: ../research/0005-rd-gateway-relay.md#15-fields-a-minimal-server-must-honor
[r5-1-6]: ../research/0005-rd-gateway-relay.md#16-keepalive-close-and-timers
[r5-1-7]: ../research/0005-rd-gateway-relay.md#17-the-udp-side-channel
[r5-2-2]: ../research/0005-rd-gateway-relay.md#22-omitting-http-authentication
[r5-2-3]: ../research/0005-rd-gateway-relay.md#23-ntlm-over-http-the-minimal-server-exchange
[r5-2-4]: ../research/0005-rd-gateway-relay.md#24-connection-binding
[r5-2-5]: ../research/0005-rd-gateway-relay.md#25-basic-and-windows-app
[r5-2-6]: ../research/0005-rd-gateway-relay.md#26-client-quirks
[r5-3]: ../research/0005-rd-gateway-relay.md#3-target-login-q3
[r5-4-1]: ../research/0005-rd-gateway-relay.md#41-mstsc
[r5-4-2]: ../research/0005-rd-gateway-relay.md#42-windows-app-on-macos
[r5-5]: ../research/0005-rd-gateway-relay.md#5-client-configuration-q5
[r5-6]: ../research/0005-rd-gateway-relay.md#6-target-selection-and-cuttles-routing-q6-implications
[r5-7-1]: ../research/0005-rd-gateway-relay.md#7-prior-art-and-dependencies-q7
[r5-7-3]: ../research/0005-rd-gateway-relay.md#73-websocket
[r5-8-1]: ../research/0005-rd-gateway-relay.md#81-certificate-names
[r5-8-2]: ../research/0005-rd-gateway-relay.md#82-transport-through-a-byte-level-forward
[r5-8-3]: ../research/0005-rd-gateway-relay.md#83-reaching-the-uplinks-gateway-listener-implications
[r5-9-1]: ../research/0005-rd-gateway-relay.md#91-a-pass-through
[r5-9-3]: ../research/0005-rd-gateway-relay.md#93-what-the-minimal-gateway-should-keep-open
[r5-oq]: ../research/0005-rd-gateway-relay.md#open-questions
