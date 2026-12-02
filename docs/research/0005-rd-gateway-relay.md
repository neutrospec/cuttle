# 0005 — RD Gateway relay: MS-TSGU over HTTPS for `mstsc` and Windows App

- Task: TASK-0050 (RD Gateway relay, no milestone yet), iteration 1.
- Date: 2026-12-01.
- Corrected on 2026-12-01 in the review of design 0013, after rereading
  MS-TSGU 3.3.5.1, 4.2.1, and section 7: §1.2 (the client resends its
  request after the OUT `200` as well, not only after the IN `200`),
  §1.4 (note 47 concerns the RPC transport and the `HRESULT_CODE` form),
  §1.6 (note 53 lists Windows clients only), and §2.3 (the flags that
  the Windows value adds and drops).
- Annotated on 2026-12-03 (TASK-0063), after device check RD3 of design
  0013: the [Windows App network settings][winapp-network] page
  documents the macOS option as "Use system proxy configuration", which
  §5.2, §9.1, and question 11 quote, while Windows App 11.4.5 shows it
  as "Use HTTP proxy", described as "Use the HTTP proxy specified in
  network settings when downloading workspaces and connecting to RD
  gateway servers." RD3 answered W5, the gateway connection follows the
  Mac's proxy with the option on, and W6, Windows App on macOS passes a
  target name to the gateway without needing to resolve it; the
  [compatibility matrix](../COMPATIBILITY.md#rd3-windows-app-end-to-end)
  records both.
- Question: what a design needs to know so that cuttle can act as a
  Remote Desktop Gateway (RD Gateway) for Windows `mstsc` on current
  Windows 11 and Windows App on current macOS: the client points its
  gateway setting at cuttle, speaks MS-TSGU over HTTPS, and cuttle opens
  the TCP connection to the target PC through its own routing. Two
  questions were added during the task: Q9, the user's topology, in which
  the edge instance forwards the client's TCP connection through the
  chain to an uplink instance that is the RD Gateway; and Q10, at lower
  priority, what an existing Microsoft RD Gateway upstream of cuttle
  would require later. The note gives facts, labelled inferences, and
  implications; it makes no design decision.
- Scope set by the user: only those two clients; the clients' sources
  are known addresses behind firewalls, enforced by cuttle's source
  allowlist, so gateway authentication only has to satisfy the clients'
  handshake (accept any credentials, or check one configured account);
  no Active Directory, no Kerberos; the RPC-over-HTTP transport only as
  far as either client still needs it; the UDP side channel only for its
  fallback. Hardening, policy servers, and attacks are out of scope.
- Environment: macOS 27.2.1 (build 26B131), arm64; Go 1.27.4
  darwin/arm64. **No Windows machine was available and no GUI client was
  started.** Every client behavior below comes from Microsoft
  documentation, open-source client and server code, or reports, and is
  labelled accordingly; the checks that settle the rest are under
  [Open questions](#open-questions).
- Sources read, with versions:
  - [MS-TSGU] protocol revision 42.0 of 2024-04-23 ([landing][tsgu]);
    [MS-NLMP] revision 38.0 of 2026-11-10; [MS-RDPBCGR] sections dated
    2025-04-07; [MS-RDSOD] example 2 of 2023-03-13. Section links are in
    [Sources](#sources).
  - rdpgw, the Go RD Gateway, at commit
    `468f70cf7524daccb17438b6dd3041f777e6aea5` (`v3.0.0-1-g468f70c`,
    2026-11-07), abbreviated `RDPGW/`.
  - FreeRDP at tag `3.34.0` (commit
    `f79a19def003495423a7b2e6a59a2252b2e37795`), abbreviated `FREERDP/`.
  - `github.com/m7913d/go-ntlm` v0.0.1 (rdpgw's NTLM library),
    `github.com/Azure/go-ntlmssp` v0.1.1, and the tabby-rdp Go gateway
    client at commit `de6d2eb86b278eb9d189b6e931ebccdd79b6ab5a`.
  - Microsoft client and server documentation, KB5135557 (2026-11-10,
    known issue added 2026-11-20), and rdpgw issues #26, #145, and #205.
    Web sources were read on 2026-12-01.
- Controlled check: one scratch Go program (H0, §2.3) built the NTLM
  CHALLENGE message that go-ntlm v0.0.1 produces. It opened no socket.
  The source repositories were cloned into `<scratch>`, outside the
  repository; nothing was installed system-wide.
- Confidence labels: **High** (specification or code read directly),
  **Medium** (Microsoft documentation for an older product, or several
  independent reports), **Low** (a single report or a project README),
  **Unverified** (no source; needs a check). Inferences are labelled.
- Terms follow the [glossary](../GLOSSARY.md). "Client" means an RDP
  client; "RD Gateway" means the MS-TSGU server role, whichever program
  plays it; "target" is the PC that the RDP session is for.

## Summary

The HTTP transport of MS-TSGU is small. The client opens an HTTPS
connection to `/remoteDesktopGateway/` with the custom method
`RDG_OUT_DATA` and, if both sides support it, upgrades it to a WebSocket;
otherwise it opens a second connection with `RDG_IN_DATA` and the two are
paired by the `RDG-Connection-Id` header. HTTP authentication runs on
each of those requests before the upgrade or the `200`. After it, both
sides exchange eight-byte-header packets: handshake, tunnel create,
tunnel authorize, channel create (which names the target and port),
then data packets, keepalives, and close. Windows clients have used this
transport by default since RDP 8.0 and fall back to RPC over HTTP only
when it is unavailable, so a cuttle gateway needs no RPC transport.

A minimal gateway for the two clients needs an HTTP/1.1 TLS listener
with a certificate the clients trust, the two-connection form (which,
by inference from §1.3, every client supports) and optionally the
WebSocket form, an NTLM server
exchange on the HTTP requests, the packet state machine with a handful of
fixed responses, and a relay from data packets to a TCP connection that
cuttle's routing opens. Everything else can be refused or left out: UDP
side channel, health statements, consent and service messages,
reauthentication, smart cards, Kerberos, and the NTLM extended
authentication mode.

NTLM is the scheme both clients share. `mstsc` does not do Basic
(Low: rdpgw README); Windows App on macOS does Basic and NTLM
(Low). The server does not need the password to accept any
credentials, but its CHALLENGE must look like a Windows server's: since
the November 2026 Windows updates, a Windows client that negotiates
signing rejects a CHALLENGE without the NetBIOS computer and domain names
in its target information (High: KB5135557, MS-NLMP 3.1.5.1.2), and the
current Windows App rejected go-ntlm's flag set (Medium: rdpgw #145; the
flags were reproduced here). Checking one configured account is NTLMv2
verification with MD4 and HMAC-MD5, both available to cuttle without a
new module. A pluggable-authentication (PAA) cookie in tunnel create is a
second way to authenticate that needs no HTTP authentication at all, but
it needs an `.rdp` file that carries the cookie.

The RDP session inside the channel negotiates its own TLS and CredSSP
with the target, end to end; the gateway only relays bytes. Gateway
authentication and target login are independent unless the client is
told to reuse one credential for both.

The large unknowns are client behaviors that only a run can settle:
whether `mstsc` checks revocation for a private-CA certificate without a
CRL distribution point, whether either client proceeds when the server
skips the `401`, whether `mstsc` honors a system proxy for its gateway
connection, how Windows App on macOS treats an untrusted gateway
certificate, and which transport form and authentication scheme each
client picks. [Open questions](#open-questions) lists each with the
smallest check and who can run it.

In the user's topology (Q9, §8), the edge forwards TCP and the uplink
terminates TLS, so the uplink's certificate must carry the name each
client uses for the edge; one DNS name that resolves to the edge on every
client machine avoids the open questions about `localhost` and IP
addresses. A forward that maps each client connection to one upstream
connection preserves NTLM's connection binding and the OUT and IN
pairing. The two-connection form's OUT connection can stay silent while a
session is idle, so idle limits along the chain or gateway keepalives
matter. Today's address checks refuse a `CONNECT` from a remote hop to
the uplink's own address, so reaching the uplink's gateway listener
needs an explicit path. The UDP side channel never starts when the
gateway does not offer it.

For a Microsoft RD Gateway upstream (Q10, §9), pass-through keeps TLS and
authentication end to end, and re-origination needs an MS-TSGU client
with a stored Windows account that the gateway's policies admit. The
minimal gateway keeps both open by putting "turn a channel create into a
byte stream" behind one step.

## 1. The HTTP transport (Q1)

### 1.1 Transports and which clients use them

- MS-TSGU has three transports: RPC over HTTP, the HTTP transport, and
  UDP for a side channel ([MS-TSGU 1.7][tsgu-17]). **High.**
- "Beginning with Windows 8, Windows Server 2012, the RDP 8.0 update for
  Windows 7 SP1 ... RDP clients always use HTTP as the default transport,
  falling back to RPC over HTTP if the pure HTTP transport is not
  available" ([Microsoft blog, 2012][ms-rdg2012]). **Medium** (Microsoft
  blog, older product).
- FreeRDP falls back to RPC over HTTP when the first HTTP response is
  `403`, `404`, or `410`, or when the server closes the TLS connection
  without answering (`FREERDP/libfreerdp/core/gateway/rdg.c`,
  `rdg_establish_data_connection`; the comment reads "MS RD Gateway seems
  to just terminate the tls connection without sending an answer if it is
  not happy with the http request"). **High** for FreeRDP.
- rdpgw implements only the HTTP transport (`RDPGW/cmd/rdpgw/protocol/`,
  no RPC code) and its README reports that `mstsc` and the Mac client
  connect through it ([rdpgw README][rdpgw-readme]). **Low** for the
  clients.
- **Inference:** neither client needs RPC over HTTP from a gateway that
  implements the HTTP transport. A gateway must not answer the first
  request with `403`, `404`, or `410`, or drop it, or a client may switch
  to RPC over HTTP and fail later with a less useful error.

### 1.2 The two-connection form

The client creates the OUT channel first, then the IN channel
([MS-TSGU 3.7.5.1][tsgu-3751]). Steps, from
[MS-TSGU 3.3.5.1][tsgu-3351] and the example in
[MS-TSGU 4.2.1][tsgu-421] (**High**):

1. TLS to the name and port the user configured.
2. `RDG_OUT_DATA /remoteDesktopGateway/ HTTP/1.1` with
   `RDG-Connection-Id: {GUID}`, caching disallowed, `Accept: */*`
   ([MS-TSGU 2.2.3.1][tsgu-2231], [2.2.3.2][tsgu-2232]). Optional
   `RDG-Correlation-Id` and `RDG-User-Id` (base64 of the user name) are
   for logging only.
3. The server answers `401` with its schemes in `WWW-Authenticate`; the
   client authenticates on the same connection until done.
4. The server answers `200 OK` with "a random entity body of limited
   size (100 bytes)" and no length, using HTTP 1.0 semantics; from then
   on the OUT response body carries server-to-client packets. "The RDG
   client resends the request on the same connection. The RDG server
   recognizes this second request as an authenticated connection
   request" ([MS-TSGU 3.3.5.1][tsgu-3351]; the 4.2.1 example says the
   same for OUT).
5. The same four steps with `RDG_IN_DATA` and the same
   `RDG-Connection-Id` on a second TLS connection; after the final
   `200`, the client again resends the request on the same connection,
   and its request body carries client-to-server packets "as
   self-delimiting chunks" ([MS-TSGU 3.3.5.2][tsgu-3352]).

**Inference:** the resent `RDG_OUT_DATA` carries nothing the server
needs, since server packets travel in the OUT response; a server can
read OUT only to notice that it closes and discard whatever arrives
there, the resent request included. Whether `mstsc` and Windows App
resend on OUT is **Unverified**. (Iteration 1 of this note read the
resend as IN only.)

What implementations do differently from the text (**High** for the
code, **Medium** for Windows Server):

- The seed body is 10 bytes, not 100. FreeRDP reads exactly 10 bytes
  after the OUT channel's `200` ("In practice it's 10 bytes",
  `rdg_skip_seed_payload`); rdpgw writes 10 random bytes and notes that
  Windows Server 2019 "responds with ab cd \* 5"
  (`RDPGW/cmd/rdpgw/transport/legacy.go`, `SendAccept`). A server that
  sent 100 bytes would break FreeRDP's packet parsing.
- rdpgw hijacks the connection after authentication and writes the
  `200` itself, without `Content-Length` or chunked encoding for OUT and
  with `Content-Length: 0` for IN, then reads the IN request's chunked
  body (`SendAccept`, `NewLegacy`). Go's `net/http` would otherwise add
  chunked encoding to an OUT response without a length. FreeRDP accepts a
  chunked OUT response too; whether `mstsc` does is **Unverified**.
- FreeRDP sends `RDG_IN_DATA` during authentication without a body and
  then once more with `Transfer-Encoding: chunked`
  (`rdg_establish_data_connection`).
- **Inference:** both connections of one session must reach the same
  gateway; Microsoft says so for load balancers
  ([Microsoft blog, 2012][ms-rdg2012]).

### 1.3 The WebSocket form

- If both sides support WebSocket, the OUT connection becomes the only,
  duplex connection after an RFC 6455 opening handshake
  ([MS-TSGU 1.3.2.1.1][tsgu-13211]). The request keeps the method
  `RDG_OUT_DATA`; the server answers the last authenticated request with
  `101` (FreeRDP: "MS RD Gateway takes this path when it answers the last
  authentication request with the WebSocket upgrade",
  `rdg_establish_data_connection`). Instead of the custom headers, the
  client may send the query
  parameters `ConId`, `CorId`, `UsrId`, `AuthS`, `ClGen`, `ClBld`, and the
  server "MUST accept these parameters as an alternative to the custom
  HTTP headers when processing a WebSocket Upgrade request"
  ([MS-TSGU 2.2.3.3][tsgu-2233]). **High.**
- The packets travel in WebSocket binary messages. FreeRDP treats the
  payload as a stream (`FREERDP/.../websocket.c`) and answers pings;
  rdpgw reassembles packets across reads (`RDPGW/.../protocol/common.go`,
  `handleMsgFrame`). **High.** **Inference:** a server should treat the
  binary payload as a byte stream of packets, not one packet per frame.
- Product behavior: WebSocket is used by Windows 10, Windows Server 2016,
  and Windows Server 2019 ([MS-TSGU 7, note 5][tsgu-7]); the HTTP
  transport itself dates from Windows Server 2012 and Windows 8 (note 4).
  **High.** **Inference:** Windows 11 `mstsc` requests the upgrade, and
  still speaks the two-connection form to Windows Server 2012 and 2012 R2
  gateways, which have no WebSocket.
- Windows App (iOS and Android builds) sends `Upgrade: websocket` with
  `Sec-WebSocket-Protocol: binary` and `User-Agent: MS-RDGateway/1.0` on
  `RDG_OUT_DATA`, and the same report's final log shows working sessions
  in the two-connection form behind an nginx front end
  ([rdpgw #145][rdpgw-145], 2026-11-27). **Low** (one detailed
  report). The macOS build is **Unverified**.
- A Mac client release (10.7.2, 2021) stopped requesting the upgrade and
  failed; 10.7.4 fixed it ([rdpgw #26][rdpgw-26]). **Low.**
- FreeRDP requests the upgrade by default
  (`FreeRDP_GatewayHttpUseWebsockets` is `TRUE`,
  `FREERDP/libfreerdp/core/settings.c`) and, when the OUT request gets
  `200` instead of `101`, continues in the two-connection form
  (`rdg_establish_data_connection`). **High.**
- RFC 6455 fails a client only when the server selects a subprotocol the
  client did not offer ([RFC 6455 §4.1][rfc6455]); answering without
  `Sec-WebSocket-Protocol` is allowed. Whether Windows App insists on the
  echo of `binary` is **Unverified**; rdpgw's upgrader does not echo it.

**Supporting one form only (Inference).** The server picks the form: a
`101` makes it WebSocket, a `200` makes it two connections, and clients
that offered the upgrade continue either way (FreeRDP by code, Windows
clients because Server 2012 R2 gateways exist). A gateway that implements
only the two-connection form therefore serves every client. A
WebSocket-only gateway fails any client that does not send the upgrade,
as the Mac 10.7.2 release did. The WebSocket form saves one TLS
connection and one authentication exchange per session.

### 1.4 Packets

Every packet starts with `HTTP_PACKET_HEADER`: `packetType` (2 bytes),
`reserved` (2), `packetLength` (4, the whole packet including the header),
all little-endian ([MS-TSGU 2.2.10.9][tsgu-22109]). Strings are
`HTTP_UNICODE_STRING`: a 2-byte byte count, then UTF-16LE; FreeRDP and
rdpgw include the terminating zero in the count. **High.**

| Step | Client sends | Server answers | Fields a minimal server must handle |
| --- | --- | --- | --- |
| Handshake | `0x01` `HTTP_HANDSHAKE_REQUEST_PACKET`: `verMajor`, `verMinor`, `clientVersion` (0), `ExtendedAuth` ([2.2.10.10][tsgu-221010]) | `0x02` `HTTP_HANDSHAKE_RESPONSE_PACKET`: `errorCode` (HRESULT), version, `serverVersion` (0), `ExtendedAuth` ([2.2.10.11][tsgu-221011]) | Version 1.0 (the example in [4.2.1][tsgu-421], FreeRDP). `ExtendedAuth` 0 = none, 1 = smart card, 2 = PAA, 4 = NTLM extended ([2.2.5.3.2][tsgu-22532]); echo the one in use. |
| (NTLM extended) | `0x03` `HTTP_EXTENDED_AUTH_PACKET` | `0x03` | Only if negotiated ([3.3.5.3][tsgu-3353]); see §2.1. |
| Tunnel create | `0x04` `HTTP_TUNNEL_PACKET`: `capsFlags`, `fieldsPresent`, reserved, optional PAA cookie ([2.2.10.18][tsgu-221018]) | `0x05` `HTTP_TUNNEL_RESPONSE`: `serverVersion`, `statusCode`, `fieldsPresent`, then optional `tunnelId`, `capsFlags`, SoH nonce and certificate, consent message ([2.2.10.20][tsgu-221020], [2.2.10.21][tsgu-221021]) | Status 0, `tunnelId` and `capsFlags` present. Capabilities ([2.2.5.3.9][tsgu-22539]): `0x2` idle timeout; never `0x1` health, `0x20` UDP, or the messaging bits unless implemented. |
| Tunnel authorize | `0x06` `HTTP_TUNNEL_AUTH_PACKET`: `fieldsPresent`, client machine name, optional statement of health ([2.2.10.14][tsgu-221014]) | `0x07` `HTTP_TUNNEL_AUTH_RESPONSE`: `errorCode`, `fieldsPresent`, then `redirFlags`, `idleTimeout` (minutes), optional SoH response ([2.2.10.16][tsgu-221016], [2.2.10.17][tsgu-221017]) | `redirFlags` `0x80000000` enables all device redirection, `0x40000000` disables all, low bits disable drives, printers, ports, clipboard, plug and play ([2.2.5.3.7][tsgu-22537]); FreeRDP applies them as policy. `idleTimeout` 0 means none. |
| Channel create | `0x08` `HTTP_CHANNEL_PACKET`: `numResources` (1–50), `numAltResources` (0–3), `port`, `protocol` (3), then the resource names ([2.2.10.2][tsgu-22102], [2.2.10.3][tsgu-22103]) | `0x09` `HTTP_CHANNEL_RESPONSE`: `errorCode`, `fieldsPresent`, then optional `channelId`, UDP port, UDP cookie ([2.2.10.4][tsgu-22104], [2.2.10.5][tsgu-22105]) | Open the TCP connection first, then answer. Include `channelId` ("channel id is required for Windows clients", `RDPGW/.../process.go`, **Low**); never the UDP fields. |
| Data | `0x0A` `HTTP_DATA_PACKET`: `cbDataLen` (2 bytes), data ([2.2.10.6][tsgu-22106]) | `0x0A` the same | At most 65 535 data bytes per packet; data arrives in order ([3.3.8][tsgu-338]). |
| Keepalive | `0x0D`, header only ([2.2.10.8][tsgu-22108]) | `0x0D` | See §1.6. |
| Close | `0x10` `HTTP_CLOSE_PACKET`: `statusCode` ([2.2.10.23][tsgu-221023]) | `0x11` close response | Either side may start; §1.6. |
| Server messages | — | `0x0B` service message, `0x0C` reauthentication | Not needed. |

Further details (**High** unless stated):

- The client must not create a channel before the tunnel is authorized,
  and only one channel exists per tunnel at a time; a client may close and
  create channels on a tunnel ([MS-TSGU 1.3.2.1.2][tsgu-13212]).
- Tunnel authorization carries no credential: it names the client
  machine and, with health checks, a statement of health
  ([MS-TSGU 3.3.5.2][tsgu-3352]). The client continues on `S_OK` and on
  `E_PROXY_QUARANTINE_ACCESSDENIED` only.
- The PAA cookie layout in the specification is inconsistent: the
  enumeration gives `HTTP_TUNNEL_PACKET_FIELD_PAA_COOKIE = 0x1`
  ([2.2.5.3.6][tsgu-22536]), while [3.7.5.2][tsgu-3752] says "set
  fieldsPresent to 2", and [2.2.10.19][tsgu-221019] places an 8-byte
  `reauthTunnelContext` before the cookie. FreeRDP sends
  `fieldsPresent = 1` and the cookie right after the reserved field
  (`rdg_send_tunnel_request`), and rdpgw parses it that way
  (`tunnelRequest`). **Inference:** that is what `mstsc` sends too,
  because rdpgw's OpenID mode depends on it.
- Error codes the server places in responses are HRESULTs. Values in
  FreeRDP's `FREERDP/libfreerdp/core/gateway/tsg.h`:
  `E_PROXY_INTERNALERROR` `0x800759D8`, `E_PROXY_RAP_ACCESSDENIED`
  `0x800759DA` (target refused by policy), `E_PROXY_TS_CONNECTFAILED`
  `0x800759DD` (target connection failed). rdpgw answers a failed dial
  with `E_PROXY_INTERNALERROR`.
- On the RPC transport, Windows Server 2008 R2 and later return
  `HRESULT_CODE(E_PROXY_TS_CONNECTFAILED)`, `0x000059DD`, when a resource
  name is not valid ([MS-TSGU 7, note 47][tsgu-7], for section
  3.2.6.1.4). **Inference:** the HTTP transport's responses carry full
  HRESULTs, so the matching value there is `0x800759DD`. (Iteration 1
  of this note attributed the note to the HTTP transport.)

### 1.5 Fields a minimal server must honor

- Versions: answer 1.0. The server may answer a lower client version
  with that version or refuse; it refuses a higher one
  ([MS-TSGU 1.7.2][tsgu-172]).
- `ExtendedAuth`: if the client asks for PAA and the server does not
  echo it, rdpgw refuses with `E_PROXY_CAPABILITYMISMATCH` while FreeRDP
  ignores the echo except for NTLM extended authentication
  (`rdg_process_handshake_response`). A client that negotiated NTLM
  extended authentication must close if the echo is missing
  ([MS-TSGU 3.3.5.3.2][tsgu-33532]).
- Capabilities: the client's `capsFlags` are informational for a
  minimal server. The negotiated set decides whether the idle timeout is
  read ([MS-TSGU 3.7.5.2][tsgu-3752]) and which close code a session
  timeout uses ([3.3.6.1][tsgu-3361]).
- Idle timeout: in minutes, enforced by the client
  ([MS-TSGU 7, note 17][tsgu-7]); 0 for none.
- Consent message: optional `HTTP_TUNNEL_RESPONSE_FIELD_CONSENT_MSG`;
  FreeRDP shows it and waits for the user (`PresentGatewayMessage`).
  **Inference:** leave it out.
- Statement of health: Windows Server 2016 and 2019 ignore it
  ([MS-TSGU 7, notes 29, 39, 41][tsgu-7]); never request it.

### 1.6 Keepalive, close, and timers

- Both sides send keepalives when their timer expires
  ([MS-TSGU 3.3.6.4][tsgu-3364]). The client default is 1 minute on
  Windows 10 and later, 8 minutes on older updates
  ([MS-TSGU 7, note 53][tsgu-7]); the note lists Windows clients only,
  and the interval of Windows App on macOS, or whether it sends
  keepalives at all, is **Unverified**. FreeRDP answers a server
  keepalive with one of its own (`rdg_process_keep_alive_packet`);
  rdpgw never sends one and fails the session if a keepalive arrives
  before channel creation (`process.go`). **High**, apart from the macOS
  client. **Inference:** a server may stay silent but
  must accept a keepalive in any state after the handshake.
- Client-initiated close: the client sends `PKT_TYPE_CLOSE_CHANNEL`, the
  server answers `PKT_TYPE_CLOSE_CHANNEL_RESPONSE`, and the client then
  closes the HTTP connections. Server-initiated close: the server sends
  `PKT_TYPE_CLOSE_CHANNEL` with a status, and the client answers. A
  tunnel close is an HTTP disconnection ([MS-TSGU 3.3.5.5][tsgu-3355],
  [3.7.5.4][tsgu-3754]). The close packet is the 8-byte header plus a
  4-byte status; FreeRDP sends 12 bytes, rdpgw sends a longer packet with
  a channel id.
- Server timers (session timeout, reauthentication, connection timer)
  run only when configured on the server, and the session timeout's
  default is zero, "no session timeout" ([MS-TSGU 3.1.2.1][tsgu-3121],
  [3.3.6][tsgu-336]). **Inference:** a minimal server runs none of them.
- Client HTTP timeouts in the Windows example: connect 1 minute, receive
  response 90 seconds ([MS-TSGU 4.2.1][tsgu-421]). **Inference:** channel
  create must be answered, after the dial, within about 90 seconds.

### 1.7 The UDP side channel

- The side channel is created only after the main channel, through a DTLS
  handshake to the gateway's UDP port, 3391 by default
  ([MS-TSGU 1.3.3][tsgu-133], [2.1.3][tsgu-213]). The client learns the
  port and an authentication cookie only from the optional channel
  response fields ([3.7.5.2][tsgu-3752]).
- FreeRDP reads but does not use them ("TODO: Got udpPort",
  `rdg_process_channel_response_optional`); rdpgw never sends them and
  works with Windows clients. **High** for the code.
- **Inference:** a server that does not advertise
  `HTTP_CAPABILITY_UDP_TRANSPORT` and sends no UDP fields gets a session
  on the HTTP channel only, without a failed UDP attempt.

## 2. Authentication (Q2)

### 2.1 Where authentication happens

1. **HTTP authentication** on each transport request (`RDG_OUT_DATA`,
   `RDG_IN_DATA`, or the WebSocket upgrade): `401` with
   `WWW-Authenticate`, then `Authorization` until done
   ([MS-TSGU 3.3.5.1][tsgu-3351]). Supported schemes: "Negotiate, NTLM,
   Digest, and Basic" ([MS-TSGU 1.7.2][tsgu-172]); the Windows server
   session uses those and "Mutual authentication is mandated"
   ([MS-TSGU 3.3.4][tsgu-334]). The Windows client "uses Negotiate as the
   preselected authentication scheme" and sends password credentials
   with the request if it has them ([MS-TSGU 3.3.5.1][tsgu-3351]).
   **High.**
2. **PAA cookie** in tunnel create, with `ExtendedAuth = 2`
   ([MS-TSGU 2.2.10.19][tsgu-221019]); the client takes it from the
   `.rdp` file (`gatewayaccesstoken`, with
   `gatewaycredentialssource:i:5`, "Use cookie-based authentication",
   [SetRdpProperty][setrdpproperty]). The server checks it and answers
   `E_PROXY_COOKIE_AUTHENTICATION_ACCESS_DENIED` if it rejects it
   (`RDPGW/.../process.go`). **High.**
3. **NTLM extended authentication**: NTLM inside
   `HTTP_EXTENDED_AUTH_PACKET`s after the handshake, announced with the
   custom scheme `SSPI_NTLM` on the HTTP requests
   ([MS-TSGU 3.3.5.3][tsgu-3353], [2.2.5.3.10][tsgu-225310]). It is not
   connection-bound at the HTTP layer, and "The RDG server MUST NOT
   require NTLM messages to use channel binding". Windows supports it only
   on Windows Server 2016 Update 7C and 2019 ([MS-TSGU 7, note 54][tsgu-7]).
   FreeRDP uses it only when configured (`GatewayHttpExtAuthSspiNtlm`).
   Whether `mstsc` or Windows App ever selects it is **Unverified**;
   neither documents a setting for it.
4. Tunnel authorization is not authentication (§1.4).

FreeRDP also has a `Bearer` mode for Entra ID (`HTTP_EXTENDED_AUTH_BEARER`
in `rdg.c`), outside this scope.

### 2.2 Omitting HTTP authentication

- In PAA mode, clients skip HTTP authentication. FreeRDP sends the
  transport requests without `Authorization` (only an `RDG-Auth-Scheme:
  PAA` header) and expects `200` or `101` (`rdg_new`,
  `rdg_establish_data_connection`). **High.** rdpgw serves the gateway
  path without any HTTP authentication when OpenID Connect is its only
  method, and writes `.rdp` files with `gatewaycredentialssource:i:5`,
  `gatewayaccesstoken`, `gatewayusagemethod:i:1`, and
  `gatewayprofileusagemethod:i:1` (`RDPGW/cmd/rdpgw/main.go`,
  `RDPGW/cmd/rdpgw/web/web.go`); its README lists OpenID Connect as
  working with `mstsc` and the Mac client. **Low** for the clients.
  Microsoft documents PAA support in the Mac client
  ([Mac client doc][rd-mac]). **Medium.**
- Without PAA, if the server answers the first request with `200` or
  `101` and no `WWW-Authenticate`, FreeRDP ends its authentication loop
  and proceeds ("The server answered without an authentication token ...
  the authentication succeeded as far as the transport is concerned",
  `rdg_establish_data_connection`). **High.** What `mstsc` and Windows
  App do is **Unverified** (checks M2, W2).
- **Inference:** the PAA cookie can serve as the "one configured
  account": a shared secret in the `.rdp` file, compared in tunnel create,
  with no HTTP authentication. It requires distributing an `.rdp` file
  rather than typing the gateway in the client's settings, and the client
  never prompts for gateway credentials.

### 2.3 NTLM over HTTP: the minimal server exchange

NTLM is three messages: the client's NEGOTIATE, the server's CHALLENGE,
the client's AUTHENTICATE ([MS-NLMP 2.2.1][nlmp-2212]). Over HTTP, the
first request gets `401` with the scheme name, the NEGOTIATE comes in
`Authorization`, the CHALLENGE goes back in a second `401`, and the
AUTHENTICATE comes on the third request, which the server answers with
`200` or `101` ([RFC 4559][rfc4559] for `Negotiate`; rdpgw
`RDPGW/cmd/rdpgw/web/ntlm.go`).

**Scheme names.** rdpgw offers `NTLM` and `Negotiate`, accepts a bare
NTLM message under either, and answers under the scheme the client used
(`getAuthPrefix`). FreeRDP authenticates with the `Negotiate` package
only (`AUTH_PKG NEGO_SSP_NAME` in `rdg.c`) and finds the server's token
by the scheme name `Negotiate`; its Negotiate package sends a bare NTLM
message when NTLM is the only usable mechanism and SPNEGO otherwise
(`FREERDP/winpr/libwinpr/sspi/Negotiate/negotiate.c`, "If the only
available mech is NTLM use it directly otherwise use spnego"). Windows
App sent a bare NTLM message in a `Negotiate` header ([rdpgw
#145][rdpgw-145]). **High** for the code, **Low** for Windows App.
**Inference:** offering both scheme names and accepting a bare NTLM
message under each covers FreeRDP and Windows App; whether `mstsc` sends
SPNEGO-wrapped tokens under `Negotiate` is **Unverified** (rdpgw parses
only bare NTLM and reports `mstsc` working).

**What the CHALLENGE must contain.**

- When NTLMv2 is used with integrity or confidentiality, a client that
  receives a CHALLENGE without both `MsvAvNbComputerName` and
  `MsvAvNbDomainName` in `TargetInfo` returns `STATUS_LOGON_FAILURE`
  ([MS-NLMP 3.1.5.1.2][nlmp-31512]). Since the updates of 2026-11-10,
  Windows clients offer NTLM signing on all connections, and Microsoft
  names "authentication proxy servers" that send an empty or incomplete
  `TargetInfo` as failing ([KB5135557][kb5135557]). If the server does not
  echo the signing flag, the client drops signing and continues (same
  KB, FAQ). **High.**
- go-ntlm v0.0.1, which rdpgw uses, answers every NEGOTIATE with the
  flags `0x62988255`, whatever the client asked for. Check H0 below
  reproduced this. The current Windows App on Android rejected exactly
  that value ("The remote server does not support the required NTLM
  features, serverFlags = 1654162005"); the reporter's working CHALLENGE
  used `0xE28A8235`, a real Windows server's value, which adds
  `NEGOTIATE_56`, `NEGOTIATE_SEAL`, and `TARGET_TYPE_SERVER` and drops
  `NEGOTIATE_IDENTIFY` and `NEGOTIATE_DATAGRAM` (`0x40`) ([rdpgw
  #145][rdpgw-145]). (Iteration 1 of this note omitted `NEGOTIATE_56`
  and called `0x40` undefined.) **Medium** (reproduced flags; client
  behavior from one report).
- In H0, go-ntlm put `MsvAvNbDomainName` and `MsvAvNbComputerName` with
  the configured values into `TargetInfo`, followed by empty DNS name
  pairs. rdpgw's helper never sets those names (`RDPGW/cmd/auth/ntlm/`,
  no setter is called), so its pairs are empty. **High.** **Inference:**
  that is the KB5135557 failure for updated Windows clients.
- With `MsvAvTimestamp` in `TargetInfo`, the client should send a zeroed
  24-byte LM response and a MIC ([MS-NLMP 3.1.5.1.2][nlmp-31512]); the
  Windows App sent an empty LM response, which go-ntlm rejects ([rdpgw
  #145][rdpgw-145]). **Inference:** a server should ignore the LM
  response.

**Accepting any credentials.** A server that sends a well-formed
CHALLENGE and answers the AUTHENTICATE with `200` or `101` without
checking it completes the exchange; the client gets no proof from the
server under NTLM, and FreeRDP proceeds when the final response carries
no token (`rdg_recv_auth_token`). **High** for FreeRDP; **Inference** for
the other clients.

**Checking one configured account.** NTLMv2 verification
([MS-NLMP 3.3.2][nlmp-332], [3.2.5.1.2][nlmp-32512]):
`ResponseKeyNT = HMAC_MD5(MD4(UNICODE(password)), UNICODE(Uppercase(user)
+ userDom))`, then `NTProofStr = HMAC_MD5(ResponseKeyNT, serverChallenge
+ temp)`, where `temp` is the client's blob after the first 16 bytes of
`NtChallengeResponse`; the message is valid when the first 16 bytes equal
`NTProofStr`. `userDom` is the domain the client sent, so the check works
whatever the client typed before the backslash. Verifying the MIC is
optional for this purpose. MD4 is in `golang.org/x/crypto/md4` (deprecated
but present in the `x/crypto` v0.58.0 that cuttle already requires); HMAC
and MD5 are in the standard library. **High.**

**Check H0 (run).** A scratch module
`<scratch>/probe/ntlmchal` with its own module cache built a NEGOTIATE
message with FreeRDP's flags `0xe20882b7`, passed it to go-ntlm v0.0.1
(`CreateServerSession(Version2, ConnectionOrientedMode)`, domain and
computer names set), and printed the CHALLENGE: flags `0x62988255`;
`TargetInfo` 52 bytes with pairs `0x0002` (14 bytes), `0x0001` (14),
`0x0004` (0), `0x0003` (0), `0x0005` (0), `0x0000`. No socket was opened.

### 2.4 Connection binding

- NTLM over HTTP authenticates the TCP connection: the CHALLENGE and the
  AUTHENTICATE must travel on the connection that carried the NEGOTIATE,
  so the server must keep that connection alive across `401` responses
  and keep its state per connection. RFC 4559 warns that a proxy "must
  take care to not share authenticated connections between different
  authenticated clients to the same server", or "the server can easily
  lose track of security context associations"
  ([RFC 4559 §6][rfc4559-6]). rdpgw keys the state by the peer address
  and port (`ntlm.go`, `Session: r.RemoteAddr`). **High.**
- In the two-connection form, OUT and IN each run the full exchange: the
  specification repeats steps 1–4 for IN ([MS-TSGU 3.3.5.1][tsgu-3351],
  [4.2.1][tsgu-421]), and FreeRDP creates a new security context per
  connection (`rdg_auth_init` in each `rdg_establish_data_connection`).
  The server must also check that both connections belong to the same
  user: rdpgw refuses an `RDG-Connection-Id` reused by another identity or
  client address (`tunnelOwnerMatches` in `gateway.go`). **High.**
- In the WebSocket form there is one exchange, on the upgrade request,
  answered by `101`. **High.**
- Channel binding to TLS is not required by Windows for the HTTP
  transport as far as the sources show; the only statement is for the
  extended mode (§2.1). **Unverified** for HTTP-level NTLM.

### 2.5 Basic and Windows App

- `gatewaycredentialssource:i:3` means "Prompt the user for their
  credentials and use basic authentication" ([SetRdpProperty][setrdpproperty]).
  **Medium.**
- rdpgw's README: "the default client on Windows `mstsc` does not
  support basic authentication", while the Mac client "supports basic
  authentication, OpenID Connect and Kerberos and can use different
  credentials" ([rdpgw README][rdpgw-readme]). A user report agrees that
  only the Microsoft mobile and macOS clients do Basic toward a gateway
  and that FreeRDP has no Basic support in its gateway transport ([rdpgw
  #205][rdpgw-205]); FreeRDP's `rdg.c` and `http.c` contain no code that
  sends Basic. **Low** for the Microsoft clients, **High** for FreeRDP.
- **Inference:** Basic would need a second scheme beside NTLM for no
  client that NTLM does not already cover. With Basic, the password
  reaches the gateway in clear text inside TLS; with "Use PC Credential"
  (§5), that is the target PC's password.

### 2.6 Client quirks

- rdpgw's README: when the gateway is configured in `mstsc` itself,
  `mstsc` connects only if the gateway credentials are saved or the user
  name carries a domain (`.\username`); otherwise "it won't send any
  packages to the gateway and it will keep on asking for new
  credentials" ([rdpgw README][rdpgw-readme]). **Low**; no Microsoft
  source was found. **Inference:** `mstsc` checks the gateway credential
  locally and wants a domain-qualified name; `.\` names the local
  machine. The NTLMv2 check of §2.3 uses whatever domain the client
  sends, so `.\user`, `MACHINE\user`, and `user` all verify against one
  configured password. Check M1.
- The same README: `mstsc` "requires a valid certificate", is
  "restrictive about SSL cipher suites", and "requires server names
  rather than IP addresses". **Low.**
- Windows App on mobile resolved the target name on the client before
  using the gateway, so a short name failed with `0x204` while a fully
  qualified one worked; `mstsc` did not ([rdpgw #145][rdpgw-145]).
  **Low.** The macOS build is **Unverified** (W6).
- Changing the gateway password in Windows App did not invalidate its
  cached credentials ([rdpgw #145][rdpgw-145]). **Low.**

## 3. Target login (Q3)

- The gateway streams the target's bytes to the client as data packets
  "in the order in which it arrived" ([MS-TSGU 3.3.8][tsgu-338]), and
  after channel creation the client sends RDP data in data packets
  ([3.7.5.3][tsgu-3753]). **High.**
- In Microsoft's example, after the tunnel and channel exist, "By proxy,
  the RDP client initiates a connection to the RD Session Host by sending
  an X.224 Connection Request" ([MS-RDSOD 3.2][rdsod-ex2]). **High.**
- Security is negotiated in that X.224 exchange: the client lists its
  protocols, the server selects one, and after the TLS or CredSSP
  handshake "all RDP traffic is encrypted using the External Security
  Protocol" ([MS-RDPBCGR 5.4.2.1][bcgr-5421]). CredSSP runs TLS first and
  then Kerberos or NTLM inside it to authenticate the user and transfer
  the credentials to the server ([MS-RDPBCGR 5.4.5.2][bcgr-5452]). **High.**
- **Inference:** TLS, NLA, and the credential transfer run end to end
  between client and target; the gateway sees the cleartext X.224
  negotiation only. Gateway authentication does not affect them.
- Reusing gateway credentials for the target:
  - `promptcredentialonce:i:1` (default 1): "a user's credentials are
    saved and used for both the Remote Desktop gateway and the remote
    computer" ([DS properties][ds-props]); the ActiveX control's
    `GatewayCredSharing` does the same and "Credential sharing does not
    support web-based password sharing" ([GatewayCredSharing][ax-credsharing]).
    **Medium.**
  - Windows App on macOS: a gateway's saved credential may be "Use PC
    Credential", the credential used for the remote PC
    ([Windows App network settings][winapp-network]). **High.**
  - The Microsoft Store client required the same user name and password
    for gateway and host ([rdpgw README][rdpgw-readme]). **Low.**
- **Inference:** with an accept-any gateway, a client set to share
  credentials sends its target credential to the gateway step: under
  NTLM only a response that proves knowledge of the password, under Basic
  the password itself.

## 4. TLS certificates (Q4)

### 4.1 `mstsc`

Microsoft's requirements for an RD Gateway certificate
([RD Gateway certificate requirements][gw-cert-req], Windows Server
2008 R2 and 2012; **Medium**):

- Subject CN, a wildcard, or a SAN must match "the FQDN, or the DNS name
  that the client uses to connect".
- "The certificate is a computer certificate", EKU Server Authentication
  (`1.3.6.1.5.5.7.3.1`), with its private key, not expired.
- If the certificate has a key usage extension, it must include key
  encipherment, key agreement, or data encipherment. **Inference:** this
  is the Windows server's check when an administrator selects the
  certificate; whether the client checks it, which matters for an ECDSA
  certificate with only digital signature, is **Unverified** (M6).
- "The certificate must be trusted on clients": the issuing CA's
  certificate in the client's Trusted Root Certification Authorities
  store. Without that, "users might be unable to connect", and a
  self-signed certificate "is not trusted by client computers"
  ([Microsoft BPA note][gw-cert-req]).
- Installing trust on Windows: the Certificates snap-in, Trusted Root
  Certification Authorities, Import, for the computer or the user account
  ([install the root certificate][gw-install-root]), or
  `certutil [-user] -addstore Root <file>` ([certutil][certutil]).
  **High.**
- Using the gateway's IP address instead of its name gives "certificate
  and host name do not match" ([Microsoft Q&A][qa-529410]). **Low.**
- Minimum TLS version and cipher suites: **Unverified** for current
  Windows 11. Go's `crypto/tls` defaults to TLS 1.2 or later with AEAD
  ECDHE suites (`go doc crypto/tls Config.MinVersion`), which overlaps the
  suite list that rdpgw's README gives for `mstsc`. **Inference:** a Go
  server with defaults is acceptable.
- Revocation: no Microsoft source states what `mstsc` does with the
  gateway certificate's revocation status. Third-party reports show
  failures when a certificate's CRL distribution point is unreachable
  from the client. **Low.** Whether a private-CA leaf certificate with no
  CRL distribution point and no OCSP URL is accepted, or fails with
  "revocation check could not be performed", is **Unverified** (M5).
  **Inference:** a self-signed certificate imported as a trusted root
  avoids the question, because chain revocation checks usually exclude
  the root; this too needs M5.
- `mstsc` offers no way to accept an untrusted gateway certificate
  (rdpgw README, community reports). **Low.**

### 4.2 Windows App on macOS

- macOS trusts a TLS server certificate only with the DNS name in the
  SAN (not the CN), SHA-2 signatures, RSA keys of 2048 bits or more, the
  `serverAuth` EKU, and, if issued after 2019-07-01, a validity of
  825 days or fewer ([Apple][apple-certs]). **High** for clients that use
  the system's trust evaluation. **Inference:** Windows App on macOS uses
  it; its Android sibling uses an OpenSSL-based TLS layer
  (`ossltlsfilter.cpp` in the error trace of [rdpgw #145][rdpgw-145]), so
  this is **Unverified** (W3).
- rdpgw's test setup with a self-signed certificate "works for MAC
  clients, but not for Windows" ([rdpgw README][rdpgw-readme]). **Low.**
  **Inference:** the Mac client offers to continue with an untrusted
  gateway certificate, as it does for untrusted host certificates;
  whether it prompts, remembers the choice, or refuses is **Unverified**
  (W3).
- Installing trust on macOS: Keychain Access, or
  `security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain <ca.pem>`
  (usage text of `security add-trusted-cert` on this Mac: `-d` adds to the
  admin store, `-r trustRoot` is the default result type). Changing trust
  settings needs the user's approval and is outside this task.

## 5. Client configuration (Q5)

### 5.1 `mstsc`

- UI: Options, Advanced, "Connect from anywhere", Settings; "Use these RD
  Gateway server settings" with the server name and a logon method;
  "Bypass RD Gateway server for local addresses", which "is selected by
  default" and makes the client connect directly when it detects that it
  can; and "Do not use an RD Gateway server". "When you specify a name
  for the RD Gateway server ... you must use a fully qualified domain
  name" ([RDC gateway settings][rdc-gw-settings]). **Medium**
  (Windows Server 2008 R2 documentation).
- `.rdp` keys ([SetRdpProperty][setrdpproperty],
  [GatewayUsageMethod][ax-usage], [GatewayCredsSource][ax-creds];
  **Medium**):
  - `gatewayhostname:s:<name>`;
  - `gatewayusagemethod:i:` 0 never, 1 always, 2 detect (bypass for local
    addresses), 3 default, 4 never with bypass;
  - `gatewaycredentialssource:i:` 0 ask for password (NTLM), 1 smart
    card, 2 current user, 3 ask for password (Basic), 4 choose at logon,
    5 cookie (PAA);
  - `gatewayprofileusagemethod:i:` 0 use the gateway profile settings if
    present, 1 use the explicit settings;
  - `promptcredentialonce:i:` (§3); `gatewayaccesstoken:s:` for PAA
    (rdpgw `RDPGW/cmd/rdpgw/rdp/rdp.go`; FreeRDP `GatewayAccessToken`).
  The current Microsoft page of supported properties no longer lists the
  gateway keys ([DS properties][ds-props], updated 2026-11-17).
- Port: Microsoft's other clients accept "port information ... (for
  example: RDGateway:443 or 10.0.0.1:443)" in the gateway name
  ([Mac client doc][rd-mac], [Windows Remote Desktop app][uwp-client]),
  and the gateway's HTTPS port is configurable
  ([RDS ports][ports-rds]). `mstsc` with `host:port` is **Unverified**
  (M8).
- System proxy: the Windows client example creates its HTTP session with
  "A proxy name is not specified" ([MS-TSGU 4.2.1][tsgu-421]).
  **Inference:** that does not say whether WinHTTP's default or automatic
  proxy applies; whether `mstsc` sends its gateway connection through a
  configured proxy is **Unverified** (M7).

### 5.2 Windows App on macOS

([Windows App network settings][winapp-network], updated 2025-04-02;
**High** for the documented UI, not observed here):

- Settings, Gateways, `+`: Gateway name, Friendly name, Saved credential
  ("Use PC Credential", an existing credential, or a new user name and
  password).
- Per PC: Edit, General, Gateway; optional "Bypass for local addresses".
- Settings, General: "Use system proxy configuration" makes Windows App
  use the Mac's proxy settings (Windows App 11.4.5 labels it "Use HTTP
  proxy", RD3, 2026-12-03).
- Port: the legacy Mac client accepted `name:port`
  ([Mac client doc][rd-mac]); the rdpgw test setup uses port 9443 with
  the Mac client ([rdpgw README][rdpgw-readme]). Windows App is
  **Unverified** (W4).
- The `rdp://` URI scheme supports `gatewayhostname` and
  `gatewayusagemethod` (1 or 2) on Mac ([RD URI scheme][rd-uri]).
  **High.** Which `.rdp` gateway keys Windows App honors from a file,
  `gatewayaccesstoken` included, is **Unverified** (W2).

### 5.3 Bypass for local addresses

- **Inference:** with bypass on, a client may connect directly to a
  target it considers local and never reach the gateway; the
  documentation advises clearing the box to test through the gateway
  ([RDC gateway settings][rdc-gw-settings]). Gateway use is predictable
  only with `gatewayusagemethod:i:1` or the box cleared.

## 6. Target selection and cuttle's routing (Q6, implications)

- The client names the target in channel create: 1 to 50 resource names
  and 0 to 3 alternatives, each a UTF-16 string, plus one port and
  `protocol = 3` ([MS-TSGU 2.2.10.2][tsgu-22102]). A name "can be an IP
  address, FQDN, or NetBIOS name" that DNS can resolve
  ([MS-TSGU 2.2.1.1][tsgu-2211]). FreeRDP sends one name, its configured
  server host name, and the configured port (`rdg_send_channel_create`).
  How `mstsc` writes an IPv6 literal is **Unverified**.
- The gateway resolves the name in its own network, connects, and only
  then answers channel create ([MS-TSGU 3.3.5.2][tsgu-3352]; rdpgw dials
  before answering). **High.**

Implications for a design (inferences, not decisions):

1. A channel create is the gateway equivalent of a `CONNECT name:port`.
   The name and port can go through the same authority normalization
   ([0002 D3](../design/0002-proxy-core-and-routing.md#d3-authority-normalization))
   and rules ([0002 D4](../design/0002-proxy-core-and-routing.md#d4-rules-and-evaluation-order)),
   and a `block` or a refused destination maps to `E_PROXY_RAP_ACCESSDENIED`,
   a failed dial or lookup to `E_PROXY_TS_CONNECTFAILED`.
2. `direct`: target PCs usually have private addresses. For a remote
   client, [0003 D10](../design/0003-upstream-chaining-and-exposure.md#d10-source-classes-and-remote-policy)
   and [0010 D7](../design/0010-resolved-address-rules-and-remote-private-reach.md#d7-remote-private-reach-allow_remote_private)
   allow that only through `allow_direct` and a `direct` rule that names
   the targets with `allow_private` and `allow_remote_private`; how RD
   Gateway clients map onto the source classes is a design question.
3. Ports: `proxy.remote.ports` defaults to `[80, 443]`, so port 3389 would
   be refused for remote clients unless the design exempts gateway
   channels or the operator adds it.
4. `upstream:<name>`: cuttle would write `CONNECT target:3389` to the
   upstream ([0003 D3](../design/0003-upstream-chaining-and-exposure.md#d3-connect-through-an-upstream)),
   with no client request to copy header fields from, so the design must
   say which fields the head carries under each disclosure mode. Another
   cuttle instance in the chain needs 3389 in its remote ports; an egress
   proxy may refuse `CONNECT` to ports other than 443. No local lookup
   happens on an upstream route without an address condition (0003 D11),
   which suits names that only the gateway network resolves, unless the
   client resolves first (§2.6, W6).
5. Interface selection: the dial can use the plan of
   [0008 D7](../design/0008-interface-selection.md#d7-dial-plan), and
   private targets the route-bound failover of
   [0012 D3](../design/0012-private-route-failover-and-rechecks.md#d3-placing-private-addresses-by-their-route-failover_private).
6. Observability: a channel is a tunnel for the decision log and the
   counters; data packet framing is overhead that the design can count or
   not. Keepalives every minute keep an idle session open under a tunnel
   idle limit only if they count as activity, and only on the connection
   that carries them (§8.2).
7. Several resource names: a minimal server can dial the first; Windows
   clients send one as far as the sources show.

## 7. Prior art and dependencies (Q7)

### 7.1 rdpgw

- Apache-2.0 ([LICENSE][rdpgw-tree]); 332 commits since 2020-06-30;
  v3.0.0 and one later commit (2026-11-07); maintained, with security
  fixes in 2026 such as honoring `X-Forwarded-For` only from trusted
  proxies and restricting the helper's socket (commit log). **High.**
- Layout: everything lives under `cmd/` in one module,
  `github.com/bolkedebruin/rdpgw`: `cmd/rdpgw/protocol` (packets, state
  machine, the gateway handler; 18 Go files), `cmd/rdpgw/transport` (legacy
  hijack and WebSocket through `gorilla/websocket`), `cmd/rdpgw/web`
  (HTTP authentication handlers, `.rdp` generation), `cmd/auth`
  (`rdpgw-auth`, a separate privileged helper reached over gRPC that does
  PAM and NTLM with go-ntlm). **High.**
- Its `go.mod` requires gRPC, Prometheus, gokrb5, OIDC, gorilla, koanf,
  PAM, and others; the protocol package imports `gorilla/websocket`,
  `google/uuid`, `patrickmn/go-cache`, and Prometheus. **High.**
- Known defects relevant here: go-ntlm's CHALLENGE (§2.3), the
  `Sec-WebSocket-Protocol: binary` filter that removes the NTLM challenge
  for Windows App (`main.go` line 305, [rdpgw #145][rdpgw-145]), a
  keepalive before channel creation ending the session, and the IN
  channel's `Drain` reading the resent request head with one unbuffered
  read (`legacy.go`). **High** for the code.
- **Inference:** a reference for packet layouts, the legacy hijack, and
  the server state machine, not a dependency: the packages are not meant
  as a library, the dependency tree is large, and the authentication path
  needs a separate process.

### 7.2 NTLM in Go

- go-ntlm (`github.com/m7913d/go-ntlm` v0.0.1, from Thomson Reuters'
  library): server and client sessions; **BSD 4-clause** with the
  advertising clause ("All advertising materials mentioning features or
  use of this software must display the following acknowledgement");
  4 stars, last push 2024-05-04; CHALLENGE defects in §2.3. **High.**
- `github.com/Azure/go-ntlmssp` v0.1.1: MIT, NTLM client and HTTP
  negotiator only, active (last push 2026-11-30). **High.** Useful for
  tests and for Q10 (b).
- **Inference:** the server side that a gateway needs is small: parse
  NEGOTIATE, build a CHALLENGE with Windows-like flags and `TargetInfo`,
  parse AUTHENTICATE, and optionally verify NTLMv2 (§2.3), with
  `x/crypto/md4` and the standard library.

### 7.3 WebSocket

- The standard library has no WebSocket server. `golang.org/x/net/websocket`
  refuses any method other than `GET` (`hybi.go`, `req.Method != "GET"`)
  and is allowed only in tests: design 0002 D1 lists it as "never linked
  into `cmd/cuttle`", and acceptance criterion E2 of
  [0007](../design/0007-test-environment-and-gates.md) forbids linking
  any `x/net` package. `gorilla/websocket` (BSD-2-Clause) and
  `coder/websocket` (ISC) are maintained alternatives; rdpgw rewrites the
  method to `GET` before calling gorilla's upgrader. **High.**
- **Inference:** the server side of RFC 6455 that MS-TSGU needs (the
  accept hash, unmasking client frames, binary, ping, pong, and close) is
  small enough to write; a module would need a design change.

### 7.4 FreeRDP and other clients

- FreeRDP 3.34.0, Apache-2.0: the most complete open client
  implementation of the HTTP transport, with both forms, NTLM and
  Kerberos through winpr, PAA, bearer tokens, and RPC fallback
  (`FREERDP/libfreerdp/core/gateway/rdg.c`, `http.c`, `websocket.c`).
  **High.** It is the reference for packet formats in this note and an
  open client that can run headless against a prototype (H1).
- Go clients: tabby-rdp `helper/internal/gateway` (MIT; WebSocket form
  with NTLM sign-in; no legacy, Kerberos, PAA, or UDP; 6 stars, active)
  and osat `internal/rdgateway` (GPL-3.0, which cuttle's MIT licence
  cannot take in). rdpgw's `protocol/client.go` covers packets only.
  **High.**

### 7.5 cuttle's dependency policy

`go.mod` requires `BurntSushi/toml`, `golang.org/x/crypto`, `x/net`
(test-only websocket), `x/sys`, `x/term`, and `modernc.org/sqlite`, and
"Any other dependency needs a design change"
([0002 D1](../design/0002-proxy-core-and-routing.md#d1-toolchain-dependencies-and-layout)).
**Inference:** a gateway built from `crypto/tls`, `net/http` with
hijacking, `x/crypto/md4`, and hand-written WebSocket framing adds no
module.

## 8. Edge forward to an uplink gateway (Q9)

The user's topology:

```text
RDP client (mstsc, or Windows App on macOS)
  -> edge instance: a forward port, TCP only, no TLS termination
  -> the existing chain (upstream CONNECT over the private link)
  -> uplink instance: the RD Gateway, which terminates TLS and MS-TSGU
  -> the work PC on port 3389, dialed by the uplink through its own
     rules and interface selection
```

"Uplink" is the cuttle instance at the far end of the chain, a gateway
instance in glossary terms, which here also plays the RD Gateway role.

### 8.1 Certificate names

- The client compares the certificate with the gateway name it was given,
  not with the machine that serves it: the name in the certificate "must
  match the FQDN, or the DNS name that the client uses to connect to the
  RD Gateway server" ([RD Gateway certificate requirements][gw-cert-req]),
  and macOS checks the DNS name in the SAN ([Apple][apple-certs]).
  **Medium** for `mstsc`, **High** for the macOS rule. **Inference:** the
  uplink's certificate must carry the name each client types for the
  edge. TLS runs end to end between client and uplink; the edge sees
  ciphertext and the TLS server name indication (SNI).
- Candidate names:
  - `localhost`, for a client on the edge machine: a DNS SAN `localhost`
    from a private CA. `mstsc` warns that the gateway name must be an
    FQDN ([RDC gateway settings][rdc-gw-settings]); whether it refuses
    `localhost` or only warns is **Unverified** (M11).
  - An IP literal: `mstsc` reported a name mismatch for a gateway IP
    address against a certificate without it ([Microsoft Q&A][qa-529410],
    **Low**); whether either client matches an IP address SAN is
    **Unverified** (M11, W7). SNI cannot carry an IP literal
    ([RFC 6066 §3][rfc6066]), so the uplink then gets no server name.
  - One DNS name that resolves to the edge on every client machine, to
    `127.0.0.1` on the edge machine and to the edge's LAN address
    elsewhere, through a hosts entry or local DNS: one DNS SAN covers all
    clients and meets both clients' documented rules. **Inference:** the
    option with the fewest unknowns.
- SNI: the uplink receives the name the client used for the edge; a
  server that picks certificates by SNI must know those names.
  **Inference.**
- `Host`: requests carry the gateway name the client used; FreeRDP sets
  `Host` to its gateway host name (`rdg_new`), and rdpgw never checks
  `Host`. **High** for both. **Inference:** the uplink must accept the
  edge's name in `Host`, with or without a port.
- Port: the certificate has no port, so a non-443 forward port changes
  nothing in the name check; whether `mstsc` takes `name:port` is
  **Unverified** (M8), and Microsoft's other clients take it (§5).

### 8.2 Transport through a byte-level forward

- One client TCP connection becomes one forwarded connection and one TLS
  session between client and uplink. NTLM authenticates the connection
  it ran on (§2.4). **Inference:** a forward that maps each accepted
  connection to exactly one upstream connection, and never pools, reuses,
  or splits one, preserves NTLM's connection binding.
- Two-connection form: OUT and IN are two client connections, so two
  forwarded connections, each with its own NTLM exchange end to end. The
  pairing travels in `RDG-Connection-Id` inside TLS, which the forward
  neither sees nor changes. FreeRDP opens IN to the peer address of OUT
  ("Establish IN connection with the same peer/server as OUT connection,
  even when server hostname resolves to different IP addresses",
  `rdg_connect`), so both reach the same edge. **High** for FreeRDP.
  **Inference:** if the uplink, like rdpgw (`tunnelOwnerMatches`), also
  compares the client address of the two halves, both show the address of
  the hop before the uplink, so the check passes and distinguishes
  nothing.
- WebSocket form: one connection, one forward. **Inference.**
- Idle limits and keepalives:
  - cuttle closes a tunnel after `proxy.idle_timeout` (default 1 h) with
    "No bytes in either direction"
    ([0003 D7](../design/0003-upstream-chaining-and-exposure.md#d7-timeouts)),
    and the forward and every `CONNECT` hop are such tunnels.
  - Clients send keepalives every minute on Windows 10 and later (§1.6).
    In the two-connection form, client packets travel on IN, while OUT
    carries only server-to-client bytes after its `200`. **Inference:**
    while a session is idle, OUT may carry no bytes at all unless the
    target sends some or the gateway sends its own keepalives
    ([MS-TSGU 3.3.6.4][tsgu-3364]); an idle limit at any hop could then
    close OUT and end the session. Whether an idle RDP target sends
    periodic data is **Unverified**. The WebSocket form carries the
    client's keepalives on its only connection.
  - Client HTTP timeouts: receive 30 seconds and receive response 90
    seconds in the Windows example ([MS-TSGU 4.2.1][tsgu-421]). Every
    response, and channel create after the uplink's dial to the PC, must
    come back through the chain within them. **Inference.**
  - Failure reporting: the edge accepts the TCP connection before it
    knows whether the chain works, and can only close it on failure. A
    client that sees TLS end without an answer may try RPC over HTTP
    (FreeRDP's `rpcFallback`) and report a generic error. **Inference**
    for the Windows clients.

### 8.3 Reaching the uplink's gateway listener (implications)

- Through `CONNECT`: the edge forward sends `CONNECT <name>:<port>` on its
  upstream route like any destination, and the uplink dials its own
  gateway listener.
  - At the uplink, the previous hop is a remote client. The port must be
    in `proxy.remote.ports`, and the destination is the uplink's own
    address or loopback, which remote clients never reach: "`loopback`,
    `self`, `unusable`, and the private addresses of the remote sources
    stay refused, so the gateway machine's own services are never
    reachable"
    ([0003 D10](../design/0003-upstream-chaining-and-exposure.md#d10-source-classes-and-remote-policy),
    the class table of
    [D11](../design/0003-upstream-chaining-and-exposure.md#d11-destination-address-policy-for-direct-routes)).
    Today's checks therefore refuse this path by design. **Inference:** a
    design needs an explicit path, for example an uplink that recognizes
    a `CONNECT` to its own gateway endpoint and hands the stream to its
    gateway handler in process, without a dial.
  - Hops between edge and uplink, if any, see an ordinary `CONNECT` to
    the uplink's address, subject to their own rules and remote ports.
  - The edge writes the `CONNECT` head without a client HTTP request to
    copy fields from
    ([0003 D3](../design/0003-upstream-chaining-and-exposure.md#d3-connect-through-an-upstream)),
    and an upstream route makes no local lookup (0003 D11), so the name
    reaches the uplink unresolved.
- Directly: the uplink's gateway listens on its private-link address, a
  non-loopback listener that requires `proxy.remote.sources`
  ([0003 D9](../design/0003-upstream-chaining-and-exposure.md#d9-listeners)),
  and the edge forward dials that address. That works only where the
  link routes the edge to the uplink without a proxy in between.
  **Inference.**
- Source attribution: the uplink sees the previous hop's address, never
  the RDP client's. **Inference:** the allowlist that matters for RDP
  clients is the edge's (a loopback client is local, a LAN client must be
  in the edge's remote sources), the uplink's decision log can name the
  original client only if the edge passes it, and inside TLS nothing can
  be added.
- Ports along the path: the client to the edge's forward port (any, for
  example 8443); the edge to the uplink's gateway port (remote ports or an
  exception); the uplink to the PC on 3389, under the uplink's own rules.
  Whether that last dial is judged by the remote-client policy (then a
  private PC needs `allow_private` and `allow_remote_private`, §6) or as
  the uplink's own traffic is a design question.

### 8.4 The UDP side channel

- The forward carries TCP only. The side channel exists only after the
  main channel and only from the optional fields of the channel response
  ([MS-TSGU 1.3.3][tsgu-133], [3.7.5.2][tsgu-3752]); Microsoft: "UDP
  connections can't be created as stand-alone"
  ([Microsoft blog, 2012][ms-rdg2012]). **High.** FreeRDP never uses
  it, and rdpgw never offers it to Windows clients (§1.7).
- **Inference:** an uplink that offers neither the UDP capability nor the
  UDP fields gets sessions on the HTTP transport only, and the clients
  have nothing to fall back from. If a gateway did offer UDP, the client
  would send DTLS to the gateway name, that is the edge, on port 3391;
  how fast each client then gives up is **Unverified**, and offering
  nothing avoids the question.

## 9. A Microsoft RD Gateway upstream (Q10, brief)

Other deployments may already have a Microsoft RD Gateway beyond cuttle.
Lower priority: what adding support later would take, and what the
minimal gateway should keep open.

### 9.1 (a) Pass-through

The client's TLS gateway connection reaches the Microsoft gateway
unchanged, so certificate validation and authentication stay end to end
and the target login too (§3).

- Through cuttle as an HTTP proxy: Windows App on macOS uses the Mac's
  proxy settings when "Use system proxy configuration" is on
  ([Windows App network settings][winapp-network]; Windows App 11.4.5
  labels it "Use HTTP proxy", RD3, 2026-12-03); its gateway
  connection would then arrive as `CONNECT gw.example:443`, which
  cuttle's existing `CONNECT` path already routes. Whether the gateway
  connection, and not only other traffic, follows the setting is
  **Unverified** (W5); whether `mstsc` uses a proxy at all is
  **Unverified** (M7).
- Through the Q9 forward with a Microsoft gateway as its fixed
  destination: the client must use the Microsoft gateway's real name,
  resolving to the edge through a hosts entry or local DNS, because the
  certificate check of §8.1 applies to that gateway's certificate.
  **Inference.**
- A TLS-terminating reverse proxy in front of the gateway is anticipated
  by MS-TSGU ("When the RDG server connects with a reverse proxy, the
  connection from the RDG client is terminated and another connection to
  the RDG server is created", [MS-TSGU 2.1.2][tsgu-212]), and Microsoft
  publishes RD Gateway behind Entra application proxy that way, with the
  client's gateway name set to the proxy's URL and "Passthrough"
  pre-authentication for "Any other operating system that supports the
  Microsoft Remote Desktop application"
  ([Entra application proxy for RDS][entra-rds]). **High** for the
  specification, **Medium** for the product. The client's NTLM exchange
  then needs one upstream connection per client connection (§2.4), and
  fails if the gateway enforces channel binding, which is **Unverified**.

### 9.2 (b) Re-origination

cuttle terminates MS-TSGU (§1–§2) and runs an MS-TSGU client toward the
Microsoft gateway, which opens the channel to the target.

- Credentials: the Microsoft gateway authenticates Windows accounts with
  Negotiate (Kerberos or NTLM) or a smart card on the HTTP transport
  (§2.1), and its connection authorization policies admit users by
  group, written `Domain\Group`
  ([Win32_TSGatewayConnectionAuthorizationPolicy][win32-cap]); resource
  authorization policies admit targets. **Medium.** Local groups on a
  workgroup gateway are reported in Microsoft Q&A threads (**Low**), so a
  domain is not strictly required, and NTLM works unless policy
  restricts it. PAA needs a third-party plug-in: "Windows does not
  implement any authentication plug-ins" ([MS-TSGU 7, note 37][tsgu-7]).
  Whether a Windows gateway offers Basic is **Unverified**. **Inference:**
  cuttle would store the password of one account that the gateway's
  policies admit. Passing each client's own NTLM exchange through is NTLM
  relaying and fails under channel binding or target-name checks
  (**Unverified**).
- Target login: the RDP bytes cross both gateways unchanged, so TLS and
  NLA still run end to end between client and target. **Inference** from
  §3.
- Client reference code: FreeRDP `rdg.c` (Apache-2.0, complete),
  tabby-rdp `helper/internal/gateway` (MIT, Go, WebSocket form and NTLM
  only), `Azure/go-ntlmssp` (MIT) for the NTLM client messages; osat is
  GPL-3.0 and not usable in MIT cuttle (§7).

### 9.3 What the minimal gateway should keep open

Inferences:

- Put target selection and the dial behind one step that turns a channel
  create into a byte stream to `(name, port)`: today "route and dial",
  later "open a channel through an upstream gateway". The packet state
  machine and the relay should not know which produced the stream, and
  the step should return an HRESULT that is passed to the client
  unchanged.
- Keep the result of HTTP authentication (scheme, user, domain) next to
  the session, so that a later re-origination could pick credentials per
  user, without keeping any client secret.
- Keep the gateway endpoint apart from the `CONNECT` path, so that
  clients that reach a Microsoft gateway through cuttle as a proxy keep
  working unchanged.
- Keep the Q9 forward's destination configurable as a name and port
  rather than tied to a cuttle uplink, which also gives form (a) through
  the forward.
- Keep the MS-TSGU packet encoding usable from the client side (both
  directions of every packet of §1.4) if it is written for the server
  first.

## Design implications

What a minimal cuttle RD Gateway must implement for the two clients,
derived from the findings above (inferences unless a section says
otherwise):

1. An HTTPS listener restricted to HTTP/1.1 (rdpgw disables HTTP/2 by
   clearing `TLSNextProto`; custom methods, hijacking, and the upgrade need
   HTTP/1.1), with a certificate whose SAN carries the gateway name, signed
   by a CA the clients trust (§4).
2. The path `/remoteDesktopGateway/` and the methods `RDG_OUT_DATA` and
   `RDG_IN_DATA`, paired by `RDG-Connection-Id` and checked to belong to
   the same authenticated user and source; the OUT `200` with a 10-byte
   seed and no length, the IN `200` with `Content-Length: 0`, and a
   chunked IN body (§1.2). The WebSocket form on `RDG_OUT_DATA` is
   optional (§1.3); if present, `ConId` must be accepted as the connection
   id.
3. HTTP authentication with `NTLM` and `Negotiate` carrying bare NTLM
   messages, state per TCP connection, a Windows-like CHALLENGE with
   non-empty NetBIOS computer and domain names, and either acceptance of
   any AUTHENTICATE or NTLMv2 verification against one configured account
   (§2.3–§2.4). PAA (§2.2) and Basic (§2.5) are optional alternatives.
4. The packet state machine: handshake 1.0, tunnel response with a
   tunnel id and the idle-timeout capability only, tunnel authorization
   with redirection flags and an idle timeout, channel response with a
   channel id after the dial, data relay with packets of at most
   65 535 data bytes, keepalives accepted in any state, and close in both
   directions (§1.4–§1.6).
5. A channel create routed through cuttle's rules, routes, address
   policy, ports, and interface plans, with the HRESULTs of §1.4 for
   refusals and failures (§6).
6. Left out: RPC over HTTP, UDP, health statements, consent and service
   messages, reauthentication, smart cards, Kerberos and KDC proxy, NTLM
   extended authentication, and Basic unless Windows App needs it.
7. Privacy: the gateway receives NTLM responses, user and machine names,
   and with Basic or PAA a secret; none belongs in logs. The client's
   machine name, user name (`RDG-User-Id`), and correlation id are
   logging aids in MS-TSGU and personal data in cuttle's decision log.
8. For the user's topology (§8): an uplink certificate whose SANs carry
   the names clients use for the edge; an edge forward that maps each
   client connection to one upstream connection and never pools or
   reuses one; idle limits along the path that tolerate a silent OUT
   connection, or gateway keepalives that prevent the silence; an
   explicit way for the edge's forward to reach the uplink's gateway
   listener, which today's `self` and `loopback` refusals for remote
   clients block; and the edge as the place that knows and logs the
   original client.
9. For later support of a Microsoft RD Gateway upstream (§9.3): one step
   that turns a channel create into a byte stream, the authentication
   result kept with the session, the gateway endpoint kept apart from
   `CONNECT`, a forward destination given as a name and port, and packet
   encoding usable from both sides.

## Open questions

Each item names the smallest check that settles it and who can run it:
**H** headless on this Mac (loopback, an ephemeral port, scratch
directories, never the installed service on ports 3128 and 3129),
**W** Windows App on the operator's Mac (a GUI app: only with the
user's approval), **M** `mstsc` on Windows 11 through the outside tester
([0011 D15](../design/0011-windows-platform.md#d15-outside-tester-and-milestone-close)).
Several W and M items can share one prototype run.

1. **H1 — Protocol phases against a real client.** Does a prototype
   gateway complete both forms, NTLM, PAA, keepalive, and close with
   FreeRDP? Check: build FreeRDP 3.34.0 in a scratch prefix (no install),
   run a Go prototype gateway on `127.0.0.1:<ephemeral>` with a scratch CA,
   and a mock target that records the X.224 Connection Request and closes;
   run the client against it with
   `/gateway:g:<name>:<port>,u:<user>,p:<password>,usage-method:direct,type:http`,
   once more with `,no-websockets`, and once with `access-token:<token>`
   instead of the password (syntax of the `gateway` option in
   `FREERDP/client/common/cmdline.h`), trusting the scratch CA for that
   run only. Record each request head and packet. A runner can execute
   it once the commands are fixed.
2. **W1 / M9 — Transport form.** Does each client send
   `Upgrade: websocket` on `RDG_OUT_DATA`, with which
   `Sec-WebSocket-Protocol`, and does it continue in the two-connection
   form when the gateway answers `200`? Check: a prototype that logs
   request heads and answers `200`, then one that answers `101` without
   echoing a subprotocol.
3. **M1 / W2 — Schemes and quirks.** Which scheme does each client pick
   when the `401` offers `NTLM` and `Negotiate` (and `Basic` for W2)?
   Does `mstsc` send bare NTLM or SPNEGO under `Negotiate`? Does `mstsc`
   reach the gateway with a domainless user name typed in its prompt, and
   with `.\user`? Check: a prototype that logs the `Authorization` scheme
   and the first bytes of each token, with gateway settings typed in each
   client's UI.
4. **M2 / W2 — No `401`.** With user-and-password gateway settings, does
   the client proceed when the first request is answered `200` or `101`
   without authentication? Check: the same prototype in that mode.
5. **M3 / W2 — PAA.** Does each client send the cookie from an `.rdp`
   file with `gatewaycredentialssource:i:5` and `gatewayaccesstoken`, and
   skip HTTP authentication? Check: open such a file with each client.
6. **M4 — Basic on `mstsc`.** Does `gatewaycredentialssource:i:3`
   make `mstsc` send Basic? Check: the prototype offering only Basic.
7. **M5 — Revocation.** Does `mstsc` accept (a) a self-signed
   certificate imported into Trusted Root, (b) a private-CA leaf without
   CRL distribution point or OCSP URL, (c) the same with an unreachable
   CRL distribution point? Check: three certificates from a scratch CA,
   each with the CA imported by `certutil -user -addstore Root`; record
   the client's message for each.
8. **M6 / W3 — Key types.** Do the clients accept an ECDSA P-256
   certificate with key usage digital signature only, and an RSA-2048
   one? Check: two certificates, the same run.
9. **W3 — Untrusted certificate on macOS.** With the CA not trusted, does
   Windows App refuse, prompt, or remember a choice; with the CA added to
   the System keychain, does it connect without a prompt? Check: one run
   before and one after `security add-trusted-cert`, with the user's
   approval for both the app and the trust change.
10. **M8 / W4 — Port.** Does a gateway name `name:8443` work in each
    client's UI and in `gatewayhostname`? Check: the prototype on 8443.
11. **M7 / W5 — Proxy.** Does the gateway connection follow a configured
    proxy: `mstsc` with the Windows proxy setting and with
    `netsh winhttp set proxy`, Windows App with "Use system proxy
    configuration" ([Windows App network settings][winapp-network];
    Windows App 11.4.5 labels it "Use HTTP proxy", RD3, 2026-12-03)?
    Check: point the proxy at a cuttle instance in a sandbox and read
    its decision log for a `CONNECT` to the gateway. This also settles
    the proxy variant of Q10 (a).
12. **W6 — Client-side resolution.** Does Windows App on macOS resolve the
    target name before using the gateway? Check: a target name that only
    the gateway's resolver knows, such as one in a scratch hosts file the
    prototype uses.
13. **M10 — Channel create contents.** How many resource names does
    `mstsc` send, and how does it write an IPv6 literal and a name typed
    with a port? Check: log the channel create packets.
14. **M11 / W7 — Gateway names through the forward (Q9).** Which
    gateway names does each client accept: `localhost` against a DNS SAN
    `localhost`; an IP literal against an IP address SAN; a DNS name from
    a hosts entry pointing at the edge? Does `mstsc` refuse a non-FQDN
    name or only warn? Check: one scratch CA and one certificate with all
    three SANs on the prototype, behind a TCP forward on the client
    machine, trying each name in turn.
15. **H2 — Forward and idle OUT connection (Q9).** Through a loopback TCP
    forward that maps one connection to one, does a FreeRDP session in
    the two-connection form complete NTLM on both connections, and how
    long does OUT go without bytes while the session is idle and the
    gateway sends no keepalives? Check: part of H1, with a byte counter
    and timestamps per direction on each forwarded connection and a mock
    target that stays silent after its X.224 answer; repeat in the
    WebSocket form. Whether a real Windows target sends periodic data on
    an idle session needs M12: the same counter on the uplink side of an
    `mstsc` session left idle for 15 minutes.
16. **Q10 — A Microsoft RD Gateway.** Whether it offers Basic, enforces
    channel binding on the HTTP transport, and admits a local account on
    a workgroup server: these need a Windows Server with the RD Gateway
    role, which this project does not have; record them for a deployment
    that has one.

Not run, by choice: no GUI client, no certificate trust change, no
listener of any kind (H0 needed none), and no FreeRDP build, which is
H1's first step.

## Sources

[tsgu]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/0007d661-a86d-4e8f-89f7-7f77f8824188
[tsgu-17]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/721c9886-fc29-4b83-9a2f-be179a63034e
[tsgu-172]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/dc5eb4e5-1fc8-4cf9-840f-53693b6bf5c7
[tsgu-13211]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/fa943bcd-51a6-4a81-9322-2b2258bf3e4c
[tsgu-13212]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/1a1cb507-6f25-4236-a90f-11a44a39e648
[tsgu-133]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/095c0a0b-22ba-4e5c-ab54-4003abdf61c4
[tsgu-212]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/9532a7c5-299d-4503-8fa1-15c2335a2fde
[tsgu-213]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/d41a3aeb-36b9-4dc9-a849-4dd0950e48b5
[tsgu-2211]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/1122401f-8c21-4e69-91d3-a8c74c468a27
[tsgu-2231]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/bbead7e7-1b47-46d6-897f-a892271d60ed
[tsgu-2232]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/edb9c474-f368-4734-84a2-0be70f11171e
[tsgu-2233]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/29df58fb-131e-4e46-99b0-7dfec0cc33b9
[tsgu-22532]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/801ded3f-e14e-48f8-9b23-744914291edc
[tsgu-22536]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/9db25d79-5e4a-4406-b72b-5429ef927b00
[tsgu-22537]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/082ce217-d8fd-43ed-a564-bf161277695f
[tsgu-22539]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/451c2bbf-10a2-4949-bfef-aef592d5c165
[tsgu-225310]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/9b57a67a-cd79-41b8-9b0a-05c7d099eb0f
[tsgu-22102]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/b5e6da9f-f0ea-4f1f-859b-33c13b822410
[tsgu-22103]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/681964b7-9375-484d-90b0-d4e59827edb0
[tsgu-22104]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/f6e253f6-3350-42fc-86e3-3f155df2cddb
[tsgu-22105]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/7de58876-5946-43c4-9a8d-aa24fad57656
[tsgu-22106]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/5993d7bb-c0dd-4800-878a-e52faecffd25
[tsgu-22108]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/d46f8f3b-0794-4259-be04-65ae9f3260ad
[tsgu-22109]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/158c24f6-cabc-4c48-b429-28509f9b4f5d
[tsgu-221010]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/56aaa57c-51aa-4476-a294-f3ae32427d1b
[tsgu-221011]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/45ddc65a-889a-4218-b267-99bac4667b86
[tsgu-221014]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/f9144da5-118e-40d6-add3-cdce4c1f5791
[tsgu-221016]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/72b350ac-6b62-4bab-b8db-575377d79cb3
[tsgu-221017]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/f4325322-fb8d-47df-bc44-9a5a4ec4868a
[tsgu-221018]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/4c7da523-596b-4332-94c2-e20a7f34f5e5
[tsgu-221019]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/dff3285e-05de-483b-950b-8c6388e55713
[tsgu-221020]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/c5fc4d37-ad2d-482f-8f8f-921ef37275ca
[tsgu-221021]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/1e6be853-9f5d-41eb-81ba-bf8d1298c6d8
[tsgu-221023]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/0472acd1-8ea4-46c7-a4c8-f2ea3e99c5bb
[tsgu-3121]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/6f59191d-6e44-491e-9b9f-ee366010c304
[tsgu-334]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/2fb8467a-81a2-4760-9b48-5ea48176993a
[tsgu-3351]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/f4de010f-ee2b-4f6f-bf26-7792ac1b38e4
[tsgu-3352]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/daea1f13-63f6-4753-8ed1-720705923ad3
[tsgu-3353]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/8e15df09-575f-40fe-949a-45ed4f7fead8
[tsgu-33532]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/ef025f5a-23a9-4c02-b6db-5c5679feff10
[tsgu-3355]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/0dc46e20-6ebf-44c6-bfc3-997ea0e72cf3
[tsgu-336]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/12fcdb63-6c23-49da-8913-038d66450ee8
[tsgu-3361]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/246a51f6-350e-440c-8c8c-ca5fea431208
[tsgu-3364]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/1c80ecf0-73ed-4909-b9f8-51799e0f2a46
[tsgu-338]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/92a6e7cd-82f0-421f-ae0c-cd651a4275c1
[tsgu-3751]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/64b0204e-da53-4c1e-8aa9-1182661c330a
[tsgu-3752]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/390deecf-4c75-4838-8be5-64be3083d3eb
[tsgu-3753]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/1b12af79-afe2-4545-ad1a-b6a261f51680
[tsgu-3754]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/5ea5a3d9-6838-4eb9-8a32-c9cc961dbf84
[tsgu-421]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/4675ba6f-dc46-4018-93a7-a2e30879b50b
[tsgu-7]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-tsgu/e63f32e6-39ec-43c8-aae5-3ffa1c408966
[nlmp-2212]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-nlmp/801a4681-8809-4be9-ab0d-61dcfe762786
[nlmp-31512]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-nlmp/c0250a97-2940-40c7-82fb-20d208c71e96
[nlmp-32512]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-nlmp/f9e6fbc4-a953-4f24-b229-ccdcc213b9ec
[nlmp-332]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-nlmp/5e550938-91d4-459f-b67d-75d70009e3f3
[bcgr-5421]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/db98be23-733a-4fd2-b086-002cd2ba02e5
[bcgr-5452]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/8e11581d-094f-461a-9fde-ba51af90cf8b
[rdsod-ex2]: https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdsod/68276a0e-896c-41ee-862e-d05fdcbc2d2b
[kb5135557]: https://support.microsoft.com/en-us/help/5135557
[ms-rdg2012]: https://techcommunity.microsoft.com/blog/microsoft-security-blog/what8217s-new-in-windows-server-2012-remote-desktop-gateway/247611
[winapp-network]: https://learn.microsoft.com/en-us/windows-app/network-gateway-proxy-settings
[rd-mac]: https://learn.microsoft.com/en-us/windows-server/remote/remote-desktop-services/clients/remote-desktop-mac
[uwp-client]: https://learn.microsoft.com/en-us/previous-versions/remote-desktop-client/remote-desktop-windows-urdc
[rd-uri]: https://learn.microsoft.com/en-us/windows-server/remote/remote-desktop-services/remote-desktop-uri
[ds-props]: https://learn.microsoft.com/en-us/azure/virtual-desktop/rdp-properties
[setrdpproperty]: https://learn.microsoft.com/en-us/previous-versions/windows/apps/hh994953(v=win.10)
[ax-usage]: https://learn.microsoft.com/en-us/windows/win32/termserv/imsrdpclienttransportsettings-gatewayusagemethod
[ax-creds]: https://learn.microsoft.com/en-us/windows/win32/termserv/imsrdpclienttransportsettings-gatewaycredssource
[ax-credsharing]: https://learn.microsoft.com/en-us/windows/win32/termserv/imsrdpclienttransportsettings2-gatewaycredsharing
[rdc-gw-settings]: https://learn.microsoft.com/en-us/previous-versions/windows/it-pro/windows-server-2008-R2-and-2008/gg675318(v=ws.10)
[gw-cert-req]: https://learn.microsoft.com/en-us/previous-versions/windows/it-pro/windows-server-2008-r2-and-2008/dd320345(v=ws.10)
[gw-install-root]: https://learn.microsoft.com/en-us/previous-versions/windows/it-pro/windows-server-2008-r2-and-2008/gg675313(v=ws.10)
[certutil]: https://learn.microsoft.com/en-us/windows-server/administration/windows-commands/certutil
[ports-rds]: https://learn.microsoft.com/en-us/troubleshoot/windows-server/remote/ports-used-by-rds
[qa-529410]: https://learn.microsoft.com/en-us/answers/questions/529410/remote-desktop-gateway-fails-with-mstsc-from-windo
[entra-rds]: https://learn.microsoft.com/en-us/entra/identity/app-proxy/application-proxy-integrate-with-remote-desktop-services
[win32-cap]: https://learn.microsoft.com/en-us/windows/win32/termserv/win32-tsgatewayconnectionauthorizationpolicy
[apple-certs]: https://support.apple.com/en-us/103769
[rfc6455]: https://www.rfc-editor.org/rfc/rfc6455#section-4.1
[rfc4559]: https://www.rfc-editor.org/rfc/rfc4559#section-4
[rfc4559-6]: https://www.rfc-editor.org/rfc/rfc4559#section-6
[rfc6066]: https://www.rfc-editor.org/rfc/rfc6066#section-3
[rdpgw-tree]: https://github.com/bolkedebruin/rdpgw/tree/468f70cf7524daccb17438b6dd3041f777e6aea5
[rdpgw-readme]: https://github.com/bolkedebruin/rdpgw/blob/468f70cf7524daccb17438b6dd3041f777e6aea5/README.md
[rdpgw-26]: https://github.com/bolkedebruin/rdpgw/issues/26
[rdpgw-145]: https://github.com/bolkedebruin/rdpgw/issues/145
[rdpgw-205]: https://github.com/bolkedebruin/rdpgw/issues/205

Code read at the pinned versions, by path:

- rdpgw: <https://github.com/bolkedebruin/rdpgw/tree/468f70cf7524daccb17438b6dd3041f777e6aea5/cmd>
  (`rdpgw/main.go`, `rdpgw/protocol/{gateway,process,common,tunnel,types,client}.go`,
  `rdpgw/transport/{legacy,websocket}.go`, `rdpgw/web/{ntlm,basic,mux,web}.go`,
  `rdpgw/rdp/rdp.go`, `auth/ntlm/ntlm.go`).
- FreeRDP: <https://github.com/FreeRDP/FreeRDP/tree/3.34.0/libfreerdp/core/gateway>
  (`rdg.c`, `http.c`, `websocket.c`, `tsg.h`),
  <https://github.com/FreeRDP/FreeRDP/blob/3.34.0/winpr/libwinpr/sspi/Negotiate/negotiate.c>,
  `libfreerdp/core/settings.c`, and `client/common/cmdline.h`.
- go-ntlm v0.0.1: <https://github.com/m7913d/go-ntlm> (`License`, `ntlm/`).
- go-ntlmssp v0.1.1: <https://github.com/Azure/go-ntlmssp/tree/v0.1.1>.
- tabby-rdp: <https://github.com/meanaverage/tabby-rdp/blob/de6d2eb86b278eb9d189b6e931ebccdd79b6ab5a/helper/internal/gateway/gateway.go>.
- osat: <https://github.com/brunomick/osat> (licence and file list only).
- `golang.org/x/net` v0.61.0 `websocket/hybi.go` and `golang.org/x/crypto`
  v0.58.0 `md4/md4.go` from the module cache.
