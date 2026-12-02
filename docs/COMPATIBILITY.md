# Client compatibility

This matrix records outcomes observed on real clients with cuttle. For each
check, record the client and macOS versions, the proxy configuration, the
case from the [client checks][cc], the tested commit and tree, and a link
to evidence. Verify both the client outcome and the route, using the
decision log and the mock records. For a block, record the client-visible
error and confirm that no outbound connection was made. Account for each
client's proxy bypass rules. Only the tester updates rows, and only for
checks actually performed.

## Proxy

"Non-disclosure" means that `mockenv check-disclosure` passes: requests a
mock records through edge → gateway with `disclosure = "none"` carry no
disclosure field of [design 0003 D5][nd], not even one the client sent,
and no value with an instance name or the original client address, and they
match the direct run in method, target, and body bytes.

| Client | Check | Proxy configuration | Direct HTTPS | Direct HTTP | Upstream HTTPS | WebSocket | Block | Chain through a TLS-inspecting proxy | Non-disclosure | IPv6 literal | Evidence |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Chrome on macOS, headless | M1 | `--headless=new --use-mock-keychain`, throwaway profile, `--proxy-server=http://127.0.0.1:<port>`, `--proxy-bypass-list="<-loopback>"` | PASS | PASS | PASS | PASS | PASS | PASS | PASS | Not in M1 | [M1 run](#m1-client-check-run-2026-11-25) |
| `/usr/bin/curl` | M1 | `--proxy http://127.0.0.1:<port>`, `-g` | PASS | PASS | PASS | NOT RUN, Chrome only | PASS | PASS | PASS | Not in M1 | [M1 run](#m1-client-check-run-2026-11-25) |
| Chrome on macOS | M3 | `--proxy-server=http://127.0.0.1:3128` with a throwaway profile, or the macOS proxy settings | Pending | Pending | Pending | Pending | Pending | Pending | Pending | Pending | — |
| Safari on macOS | M3, with approval | System Settings → Network → Proxies: "Web proxy (HTTP)" and "Secure web proxy (HTTPS)" both `127.0.0.1:3128` | Pending | Pending | Pending | Pending | Pending | Pending | Pending | Pending | — |
| `/usr/bin/curl` | M3 | `--proxy http://127.0.0.1:3128`, or lowercase `http_proxy` and `https_proxy` | Pending | Pending | Pending | Not run | Pending | Pending | Pending | Pending | — |

### M1 client check run, 2026-11-25

TASK-0014 ran the [M1 client check][cc] once, from the repository root,
against mocks only:

```sh
go run ./tools/mockenv m1-check -out <evidence directory>
```

It exited 0 and printed `M1 client check: pass`, so no rerun was needed.
Every case passed with both clients. WebSocket and the LNA observation run
with Chrome only: curl's are `NOT RUN`, and Chrome's LNA observation is
`OBSERVED`. The evidence directory, with each client's session records,
configurations, decision logs, Chrome DOMs, and `report.txt`, stays outside
Git.

| Item | Value |
| --- | --- |
| Tested commit | `7f246072e0d0256df0ebd439dd816b03f4359581`, tree `22a5a09f4c4c169e465fd5f9c73c6ed09ef80236`. It differs from the TASK-0012 landing `169df68` (tree `607aa63`) only in `docs/TASKS.md`. |
| Chrome | Google Chrome 158.0.8127.37, headless; it sent `HeadlessChrome/158.0.0.0` in `User-Agent` |
| macOS | 27.2.1 (26B131) |
| curl | `curl 8.7.1 (x86_64-apple-darwin26.0) libcurl/8.7.1 (SecureTransport) LibreSSL/3.3.6 zlib/1.2.12 nghttp2/1.69.0` |
| Cleanup | After the run, `pgrep` found no cuttle, mockenv, or Chrome process of the run, and no new `cuttle-*` directory remained under `/tmp`. |

What the check verified, per case:

- Direct HTTPS and Direct HTTP: the origin's echo in Chrome's DOM and in
  curl's body; decision `rule=loopback action=direct outcome=ok`.
- Block: Chrome's DOM was empty; curl printed
  `curl: (56) CONNECT tunnel failed, response 403` with
  `%{http_connect}` `403`; decision `outcome=blocked status=403`; no mock
  received `blocked.cuttle.test`.
- Upstream: the echo, and the recording upstream's
  `CONNECT origin.cuttle.test:443` with one
  `Via: 1.1 cuttle-single (cuttle)`.
- WebSocket (Chrome): `CONNECT ws.cuttle.test:80` recorded by the
  recording upstream, the page's message recorded by the origin, and the
  page status `echo: hello from ws.html`.
- Chain: the echo of `/chain`; curl trusted only the inspection root; the
  inspecting egress mock decrypted `GET /chain` with a leaf signed by the
  inspection root CA, and its `CONNECT` heads carried no `Via` or other
  disclosure field.
- Non-disclosure: `check-disclosure` exited 0 for Chrome (4 case targets,
  48 `egress-direct` and 6 `egress-chain` requests, 0 failures) and for
  curl (5 case targets, 5 and 5 requests, 0 failures).

#### LNA observation

The page `https://lna.cuttle.test/lna.html`, loaded through
`cuttle-single`, fetched three literals in `no-cors` mode and printed these
permission states:

```text
permission local-network-access => prompt
permission local-network => prompt
permission loopback-network => prompt
```

| Fetch | Page outcome | Decision by `cuttle-single` | Origin received it |
| --- | --- | --- | --- |
| `https://10.20.0.5/echo`, private | `response type=opaque` | Yes, `rule=test-literals action=upstream upstream=recording outcome=ok` | Yes, one `GET /echo` for `10.20.0.5` |
| `http://127.0.0.1:<origin port>/echo`, loopback | `response type=opaque` | Yes, `rule=loopback action=direct outcome=ok` | Yes, one `GET /echo` |
| `https://203.0.113.10/echo`, public control | `response type=opaque` | Yes, `rule=test-literals action=upstream upstream=recording outcome=ok` | Yes, one `GET /echo` for `203.0.113.10` |

The decision lines, in the order of the table:

```text
time=2026-11-25T12:56:02.573Z level=INFO msg=decision id=b8f04e48 client=127.0.0.1:58441 source=local kind=connect target=10.20.0.5:443 rule=test-literals action=upstream upstream=recording interface="" outcome=ok status=200 up=2558 down=2938 dur=7ms
time=2026-11-25T12:56:02.567Z level=INFO msg=decision id=0f55f34e client=127.0.0.1:58442 source=local kind=http target=127.0.0.1:58183 rule=loopback action=direct upstream="" interface="" outcome=ok status=200 up=0 down=642 dur=1ms
time=2026-11-25T12:56:02.572Z level=INFO msg=decision id=8363bcc5 client=127.0.0.1:58444 source=local kind=connect target=203.0.113.10:443 rule=test-literals action=upstream upstream=recording interface="" outcome=ok status=200 up=2625 down=2941 dur=7ms
```

Chrome 158 headless sent the private-literal fetch through cuttle with no
permission request: cuttle logged a decision, the recording upstream
recorded `CONNECT 10.20.0.5:443`, the origin received the request with
`Sec-Fetch-Site: cross-site` and `Sec-Fetch-Mode: no-cors`, the page got a
response, and the permission states stayed `prompt`. The origin recorded
no `OPTIONS` preflight. This is the observation that assumption A6 of
[design 0003][a6] and OI-0006 V6 call for. The check has no run without a
proxy, so it does not show whether this Chrome build would ask for the
permission on a direct connection.

## Admin UI

| Client | Check | Login and session | Dashboard | Settings save | Evidence |
| --- | --- | --- | --- | --- | --- |
| Chrome on macOS, headless | M2 | Pending | Pending | Pending | — |
| Chrome on macOS | M3 | Pending | Pending | Pending | — |
| Safari on macOS | M3, with approval | Pending | Pending | Pending | — |

## Interfaces

The M1.5 device check of [design 0008][dc] runs on the user's Mac with the
user typing the commands. Rows record outcomes only: yes, no, or short
notes, and no MAC address, IP address, network name, or serial number.
Step numbers refer to the check.

| Check | Steps | Built-in Wi-Fi | Ethernet adapters | Phones over USB | Evidence |
| --- | --- | --- | --- | --- | --- |
| Kind, media, and default route shown by `cuttle interfaces` | 1 | Pending | Pending | Pending | — |
| Distinct BSD names and MACs for devices of one kind | 1 | Not applicable | Pending | Pending | — |
| MAC and BSD name kept across replugging, port change, and reboot | 2, 3 | Not applicable | Pending | Pending | — |
| Same-model replacement takes over a BSD name; the MAC match stays `absent` | 4 | Not applicable | Optional | Not run | — |
| Time to a state change on cable pull, unplug, sharing off, and Wi-Fi off; index after replugging | 5 | Pending | Pending | Pending | — |
| First listed interface carries the flow, by address and byte count | 6, 8 | Not applicable | Pending | Not applicable | — |
| Bound flow leaves through a non-primary interface, by address and byte count | 9, 10 | Not applicable | Pending | Pending | — |
| `link_down` skip, and `503 no_interface` for a pinned interface that is gone | 7, 10 | Not applicable | Pending | Pending | — |
| Phone without cellular data: failover reason and demotion | 11 | Not applicable | Not applicable | Pending | — |
| Dead uplink behind the primary: `dns_error` for names, failover for an address | 12 | Not applicable | Optional | Not applicable | — |

## Edge and gateway

Check G5 of [design 0010][g5] runs on the user's two Macs with the user:
an edge whose restricted rule sends the PAC's names, domains, and
`resolved_cidrs` to a gateway, and a gateway whose PAC-direct rule has
`resolved_cidrs`, `allow_private`, `allow_remote_private`, its own
interfaces, and `bind_private`, with the third-party suffixes in a rule
of their own before it (0010 D13). Rows record outcomes and the fields of
the decision lines only: no name, address, or network name.

| Check | Outcome | Edge decision | Gateway decision |
| --- | --- | --- | --- |
| A PAC-direct private address that only the gateway's default route covers, as a literal through `resolved_cidrs`, from the edge with curl | PASS: `302` and `200` | `rule=<restricted> action=upstream resolved=<address> outcome=ok` | `source=remote rule=<PAC-direct> action=direct interface=<the rule's first interface> resolved=<address> outcome=ok` |
| A name of the network that resolves to a private address and that the gateway sends to its egress proxy, opened in the user's browser through the macOS proxy settings | PASS: the page loads | `rule=<restricted> action=upstream outcome=ok` | `source=remote action=upstream lookup=ok outcome=ok`; the lookup is that of the PAC-direct rule's `resolved_cidrs`, which the address is outside |
| A PAC-direct name that resolves to a private address | NOT RUN: no such name was reachable from the gateway. Those tried timed out on both of the rule's interfaces, and a probe on the gateway that binds to each interface and one with system routing timed out as well. Under 0.2.0, the same requests from the edge were refused with `destination_ip_prohibited` | `rule=<restricted> action=upstream` | `source=remote rule=<PAC-direct> skipped=<both interfaces>:timeout outcome=timeout` |
| A name outside every list and prefix, from the edge with curl | PASS: `200` | `rule=default action=direct lookup=ok outcome=ok` | none |

| Item | Value |
| --- | --- |
| Date | 2026-11-29 |
| cuttle | 0.3.0 (go1.27.4) on both Macs, poured from the tap's `arm64_tahoe` bottle |
| macOS | 27.2.1 on both Macs |
| Configuration | The edge's and the gateway's files passed `cuttle check` with 0.3.0 before each reload; the gateway warns only that its egress upstream has no interfaces |

## RD Gateway

Device check RD1 of [design 0013][rd-dc] ran with the user on the
operator's Mac: Windows App against a sandbox cuttle built from `main` at
`75ffb05` (M6.1–M6.3), serving the RD Gateway at `rdg.cuttle.test:18443`
on loopback with `log.level = "debug"`, and the mock RDP target of
`mockenv rdp-target` in silent mode on loopback. The user added hosts
entries for `rdg.cuttle.test` and `pc.cuttle.test`, typed placeholder
credentials, and removed the trust, the certificate, and the hosts
entries afterwards. The installed service's launchd state was the same
before and after. Rows record outcomes and decision-line fields only.

| Step | Outcome | Evidence | Settles |
| --- | --- | --- | --- |
| PC on loopback, gateway selected, "Bypass for local addresses" left on | Windows App connected to the PC directly and never contacted the gateway, for an IP literal and for a name that resolves to loopback | No request in the gateway's log; the mock target recorded the direct X.224 requests | Confirms the bypass caveat (0013 F9); clear it |
| Bypass cleared, certificate not trusted | Windows App asked whether to trust the certificate; continuing reached the channel stage | `kind=channel session=… rule=rd1-pc action=direct outcome=ok up=19` | W3 |
| Certificate trusted in the login keychain | No prompt; two sessions reached the channel stage | Two `kind=channel … rule=loopback outcome=ok up=19` lines; the mock target recorded each X.224 connection request | A1 (Windows App), A9, W3, W4 |
| Gateway name with a port | `rdg.cuttle.test:18443` works | as above | A6 (Windows App) |
| Transport | Windows App first sends `RDG_OUT_DATA` with a WebSocket upgrade; when the gateway does not upgrade, it falls back to the two-connection form, accepts the `200` without length and the 10-byte seed, and resends IN with chunked framing | `rd gateway request … upgrade=websocket`, then `upgrade=""` on OUT and IN, `resent=true body=chunked` | W1, A3, A4 (Windows App); M6.5 not needed for Windows App |
| Authentication | NTLM through the `401` exchange with any credentials; NEGOTIATE flags `0xE20882B7` on the two-connection form (`0xE208A235` on the WebSocket attempt); every authentication leg without a body | `auth=negotiate scheme=NTLM`, `auth=authenticate`, `body=none` | W2, A2 (Windows App); OI-0006 BB-R1 does not arise for Windows App |
| Channel | One resource name, no alternatives, the name and port as typed | `type=0x08 … resources=1 alternatives=0` | — |
| Keepalives | The client sends a keepalive on IN every 8 s; the server's keepalive on OUT after a minute is accepted | `type=0x0d conn=in` every 8 s; `type=0x0d conn=out` | A10, A5 in part |
| "Use HTTP proxy" on, PC without a gateway | The direct connection to the PC did not use the system proxy: Windows App sent its SYN to the PC's address, and the proxy logged nothing | Socket state of Windows App; the proxy's log | A direct PC connection cannot be routed through cuttle as an HTTP proxy; the RD Gateway or a forward is needed |
| Cancel with a silent target | Cancelling in Windows App left the gateway connections open until the target closed; the channel lines were then written with `outcome=ok` | Socket state; the three `kind=channel` lines | — |

| Item | Value |
| --- | --- |
| Date | 2026-12-01 |
| cuttle | `main` at `75ffb05` (go1.27.4), sandbox |
| Windows App | 11.4.5, which labels its proxy option "Use HTTP proxy" and describes it as "Use the HTTP proxy specified in network settings when downloading workspaces and connecting to RD gateway servers." |
| macOS | 27.2.1 |

### RD1 again with the WebSocket form

The same sandbox and steps ran on 2026-12-02 with the M6.5 candidate
`cb3c8b2` (TASK-0055), which serves the WebSocket form, and a newly
created certificate trusted for the run and removed afterwards.

| Step | Outcome | Evidence | Settles |
| --- | --- | --- | --- |
| Upgrade | Windows App asked for the upgrade on `RDG_OUT_DATA`, completed NTLM on that request, and accepted the `101` without a subprotocol echo; the whole session used one TLS connection | `rd gateway transport … form=websocket upgrade=accepted`; one socket from Windows App to the gateway | A11 (Windows App) |
| Channel | Reached the mock target | `kind=channel … rule=rd1-pc outcome=ok up=19`, about 4 min 52 s | — |
| Keepalives | The client sent a keepalive packet every 8 s on the WebSocket connection; the server's keepalives every minute were accepted | `type=0x0d conn=in` every 8 s; `type=0x0d conn=out` each minute | A12 (Windows App) |
| Close | Close frames with code 1000 in both directions when a session ended | `rd gateway frame … opcode=close code=1000` | — |
| A channel to a name that the rules refuse | Windows App showed "Your user account is not listed in the permission list of the Remote Desktop Gateway", error code `0x5000002` | `kind=channel … outcome=prohibited hresult=0x800759DA` | — |

### RD3, Windows App end to end

Device check RD3 of [design 0013][rd-dc] ran with the user on their
deployment, as far as one target PC on 2026-12-02 and to its end on
2026-12-03. Up to and including the idle step, Windows App on the
edge machine had "Use HTTP proxy" off and used a gateway name that a
hosts entry maps to the edge instance's loopback forward on port 8443:
the forward setup. The edge's rules sent the forward's target
`upstream` over the private link to the gateway instance on another
Mac, whose `rd-gateway` rule handed it to its RD Gateway; the session
took the WebSocket form, with any credentials. The targets were Windows
PCs of the gateway's network, which the gateway's rules decided
`direct`; they were named by their addresses except in the W6 step.
The last three steps used the proxy setup, through the edge's proxy
port instead of the forward: the first two with the edge machine's
hosts entry for the gateway name still in place, the last without it.
Rows record outcomes and quoted messages only: no name, address, or
count of the deployment.

| Step | Outcome | Evidence | Settles |
| --- | --- | --- | --- |
| The forward on `127.0.0.1:443` | macOS refused the bind, so the edge's `cuttle serve` stopped at start and its proxy was down until the forward moved to 8443 | `listen tcp 127.0.0.1:443: bind: permission denied` | A8: a user process cannot bind port 443 on a specific address |
| Gateway name with `:8443` | Windows App accepted it | The sessions below | A6 (Windows App), again |
| A wrong host name in the client's gateway name | Windows App stayed at the credentials prompt and never connected | Windows App's log: `Host not found (authoritative)`; nothing reached cuttle | — |
| A session under 0.5.0 | Sign-in and the channel worked and the first screen appeared; then the session froze, and the client reconnected every 25 to 90 s | Windows App's log: `Not enough space left to read extra data from lower layer!` from its HTTPS gateway endpoint, then its heartbeat monitor dropping the connection after 12 missed heartbeats | The data packet size of [0013 D10][d13-10], fixed in 0.5.1 (TASK-0059) |
| A plain forward to the same PC over the same chain, under 0.5.0 | Worked without a stall | — | Places the stall in the RD Gateway, not the chain |
| A session with the fix: a sandbox instance of the TASK-0059 candidate, then 0.5.1 installed on both Macs | Worked without a buffer error or a reconnect | Client keepalives every 8 s | A10 and A12 (Windows App), again, through the chain |
| A session to a second PC, under 0.5.1, in the forward setup | Worked | — | — |
| The idle step, in the forward setup: a session left idle for 15 minutes, then used | Stayed open, with no buffer error and no reconnect, and worked afterwards | Client keepalives every 8 s throughout | The idle step of RD3 (H2 on the real chain); A10 and A12 (Windows App), again |
| The proxy setup: "Use HTTP proxy" on, the edge instance as the Mac's HTTPS proxy (`127.0.0.1:3128`), the gateway name without a port, and the edge machine's hosts entry for the gateway name still in place | Windows App sent its gateway connection to the edge's proxy as `CONNECT` to the gateway name on port 443; the edge's rule for the gateway name, on port 443 with an `upstream` action toward the gateway instance, carried it there, and the gateway's `rd-gateway` rule handed it to the RD Gateway. The session worked | The edge's `kind=connect` decision for the gateway name on port 443 | W5: with the option on, the gateway connection follows the Mac's proxy settings; with it off, the client connects to the gateway name itself (the forward setup) |
| In the same proxy setup, with the hosts entry still in place: a channel to a name that only the gateway instance resolves, from a temporary hosts entry on the gateway machine, removed afterwards; the edge machine could not resolve the name | The gateway instance looked the name up, its rules decided it `direct`, and the session reached the PC | The gateway's decision for the channel | W6: Windows App on macOS passes the target name to the gateway without needing to resolve it |
| The proxy setup again, with the edge machine's hosts entry for the gateway name removed | The session worked | — | W5: the proxy setup needs no forward, no hosts entry, and no port in the gateway name |

| Item | Value |
| --- | --- |
| Date | 2026-12-02, up to the session with the fix; 2026-12-03, from the second PC on |
| cuttle | 0.5.0 at first; then the TASK-0059 candidate in a sandbox instance; then 0.5.1 (go1.27.4) on both Macs, for every step on 2026-12-03 |
| Windows App | 11.4.5 |
| macOS | 27.2.1 on the edge machine |

RD3 is complete. The `mstsc` check RD2 has not run, and M6 closes with
it.

## Known client behavior

From [research 0002](research/0002-proxy-chaining-and-interception.md);
these are inputs to the design, not recorded compatibility checks.

| Behavior | Clients | Design response |
| --- | --- | --- |
| Only an exact `200` opens a tunnel | Chrome | cuttle always sends exactly `200` |
| IPv6 literal sent without brackets in `CONNECT` | CFNetwork; Safari unverified ([OI-0002][oi-2]) | Go's server answers `400`; a documented limitation until OI-0002 |
| Raw UTF-8 host for an IDN | curl 8.7.1 | `400`; use the A-label |
| `ws://` tunnelled with `CONNECT` to port 80 | Chrome | Local clients have no port policy; remote clients need port 80 in `proxy.remote.ports`, which it is by default |
| localhost, loopback, and link-local never proxied | Chrome | The admin UI is reached directly; the M1 check removes the bypass with `<-loopback>` |
| No implicit loopback bypass | curl | The starter `loopback` rule allows `localhost`, `127.0.0.0/8`, and `::1` on any port |
| `Proxy-Connection` sent on every request | Chrome, curl, CFNetwork | Removed by standard hop-by-hop handling on every route |
| Exit status for a failed `CONNECT` is 56 in 8.7.1 and 7 later | curl | Tests check `%{http_connect}` |
| A `407` raises a proxy credential prompt | CFNetwork and Safari | cuttle never sends or relays `407`; mocks never send it to Apple clients |

Configuration references: [Chromium proxy support](https://chromium.googlesource.com/chromium/src/+/HEAD/net/docs/proxy.md#manual-proxy-settings), [macOS proxy settings](https://support.apple.com/en-am/guide/mac-help/mchlp2591/27/mac/27), [curl `--proxy`](https://curl.se/docs/manpage.html#-x).

[a6]: design/0003-upstream-chaining-and-exposure.md#assumptions
[cc]: design/0007-test-environment-and-gates.md#d8-client-checks
[d13-10]: design/0013-rd-gateway-relay.md#d10-channels-routing-the-target
[dc]: design/0008-interface-selection.md#device-check-i20
[g5]: design/0010-resolved-address-rules-and-remote-private-reach.md#acceptance-criteria
[nd]: design/0003-upstream-chaining-and-exposure.md#d5-non-disclosure-toward-an-egress-proxy
[oi-2]: OPEN_ISSUES.md#oi-0002--safari-and-cfnetwork-behavior-unverified
[rd-dc]: design/0013-rd-gateway-relay.md#device-checks
