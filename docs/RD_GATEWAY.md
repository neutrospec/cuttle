# Remote Desktop through cuttle

New to cuttle? [Quick start 2](QUICKSTART.md#quick-start-2-remote-desktop-with-windows-app)
sets up Windows App on a Mac in six steps, on top of the chain that
Quick start 1 builds; this guide is the full reference.

cuttle can carry Remote Desktop from Windows `mstsc` and from Windows
App on macOS to Windows PCs that only another network reaches. An edge
instance carries each client's gateway connection through the chain to
a gateway instance, which serves as the clients' RD Gateway and dials
each target PC through its own rules. Windows App on the edge machine
can send that connection to the edge's proxy port; other clients
connect to a forward, a TCP port that the edge passes on. This guide
gives the configurations, the certificate, the steps on each client
machine, and how to check and troubleshoot the setup.
[Design 0013](design/0013-rd-gateway-relay.md) records the decisions
behind it, the [glossary](GLOSSARY.md) defines the terms, and the
[Windows guide](WINDOWS.md) gives the Windows steps for cuttle itself.

The names and addresses below are placeholders; use your own:

| Placeholder | Stands for |
| --- | --- |
| `rdg.internal.example` | The gateway name that the clients type |
| `pc1.internal.example`, `pc2.internal.example` | Target PCs |
| `10.20.0.0/16` | The network of the target PCs |
| `10.8.0.6`, `10.8.0.2` | The gateway machine and the edge machine on the private link |
| `192.168.1.20` | The edge machine on its LAN |
| `192.168.1.30` | A PC on the edge's LAN that runs `mstsc` |
| `proxy.internal.example:8080` | The egress proxy of the gateway's network |

## How it works

```text
Windows App on the edge machine        mstsc on a LAN PC, or Windows App
(proxy setup, "Use HTTP proxy" on)     with the option off (forward setup)
  |  CONNECT rdg.internal.example:443    |  TLS to rdg.internal.example:8443,
  v                                      v  which a hosts entry maps to a forward
edge instance: proxy port              edge instance: forward
  127.0.0.1:3128                         192.168.1.20:8443 or 127.0.0.1:8443
  |                                      |  (TCP only)
  +------------------+-------------------+
                     |  rule "restricted" -> upstream "gateway":
                     |  CONNECT rdg.internal.example:443
                     v  (private link)
gateway instance 10.8.0.6:3128: rule "rdg", action rd-gateway (handoff)
  |  RD Gateway: TLS with its own certificate, NTLM, gateway session
  |  channel to pc1.internal.example:3389, decided by the rules -> direct
  v
target PC pc1.internal.example:3389
```

**Transport.** The RD Gateway serves both forms of the HTTP transport.
A client that asks for a WebSocket upgrade on its first request gets
one TLS connection for the whole session; any other client opens two,
OUT and IN. Windows App on macOS takes the WebSocket form (device
checks RD1 and RD3); which form `mstsc` takes is still to be checked.
The upgrade is answered only on an authenticated `RDG_OUT_DATA`, never
on `GET`, so a web page cannot open the gateway.

- **The edge** takes each client connection on its proxy port, as a
  `CONNECT` tunnel to the gateway name, or on a forward, a plain TCP
  listener. Neither terminates TLS or adds anything to the stream, and
  each client connection gets its own connection through the chain,
  which NTLM and the two connections of a gateway session need.
- **The edge's rules** decide the gateway name on port 443, the
  `CONNECT`'s target or the forward's, as they decide any `CONNECT`:
  here `restricted` sends it to the gateway instance.
- **The handoff.** At the gateway instance, a rule with
  `action = "rd-gateway"` passes the tunnel to the instance's own RD
  Gateway in process. Nothing is dialed, and the RD Gateway needs no
  port of its own.
- **The RD Gateway** runs TLS with a certificate that cuttle creates
  for the gateway name, HTTP authentication with NTLM, and the MS-TSGU
  transport. When the client names its target PC in a channel, the
  gateway instance decides that target with its rules, as a `CONNECT`
  from a remote client, and dials it.
- **The RDP session** inside the channel negotiates its own TLS and
  network level authentication with the target PC, end to end. cuttle
  relays its bytes and never sees them in clear text.

**Who can connect.** The RD Gateway accepts any user name and password.
It checks no account, stores no password, and has no setting for it.
The boundary is the source allowlist, `proxy.remote.sources` on each
instance, together with the firewalls in front of the machines: anyone
who reaches the RD Gateway, through an edge's forward or proxy port or
a listener of its own, can open channels to whatever the gateway
instance's rules grant a remote client on `rd_gateway.ports`. That is
what such a client could already reach with `CONNECT` on those ports.
Each target PC still asks for its own sign-in.

**Not offered.** Kerberos, smart cards, Basic, and PAA cookies; the UDP
side channel; RPC over HTTP; iOS, Android, and web clients;
`localhost` or an IP address as the gateway name.

## Steps at a glance

1. Configure the gateway instance: `[rd_gateway]`, the `rd-gateway`
   rule, and a `direct` rule for the target PCs
   ([Gateway instance](#gateway-instance)).
2. Configure the edge instance: the rule that sends the gateway name to
   the gateway instance, and a forward for each place where clients of
   the forward setup run; restart it after adding a forward
   ([Edge instance](#edge-instance)). Windows App on the edge machine
   can use the proxy setup instead, which needs no forward.
3. Export the certificate on the gateway machine
   ([The certificate](#the-certificate)).
4. On each client machine, once: the trust step, the client's gateway
   settings, and, for the forward setup, a hosts entry
   ([On each client machine](#on-each-client-machine)).
5. Check both instances, connect, and read the decision lines
   ([Checking the setup](#checking-the-setup)).

## Gateway instance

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

- **`[rd_gateway]`** turns the RD Gateway on. `names` lists the DNS
  names that clients type as their gateway, at most 16; the certificate
  carries exactly these names. An IP address in `names` is an error,
  and `localhost` or a name without a dot gets a warning, because the
  clients ask for a fully qualified name.
- **No listener.** Without `rd_gateway.listen`, the RD Gateway is
  reached only through `rd-gateway` rules, so nothing new listens on the
  gateway machine. Without a listener and without such a rule,
  `cuttle check` warns `the RD Gateway is unreachable: it has no
  listener and no rule hands tunnels to it`.
- **The `rdg` rule** hands a `CONNECT` to the gateway name on port 443
  to the RD Gateway. It must come before `restricted`, which would
  otherwise send the gateway name to the egress proxy. Port 443 is in
  the default `proxy.remote.ports`; if you set that list, keep 443 in
  it. A plain-HTTP request to the name gets `400`, and neither
  `proxy.default` nor `proxy.remote.default` can be `rd-gateway`.
- **Remote sessions.** Every session arrives through the edge, so it is
  a remote client's session, and its channels are judged as a remote
  client's `CONNECT`. Reaching a target PC therefore needs
  `proxy.remote.allow_direct = true` and a `direct` rule that names the
  PCs, by name and by address, with `allow_private` and
  `allow_remote_private`
  ([remote private reach](design/0010-resolved-address-rules-and-remote-private-reach.md#d7-remote-private-reach-allow_remote_private)).
  Loopback, the gateway machine's own addresses, and the private
  addresses inside `proxy.remote.sources` stay refused.
- **Channel ports.** `rd_gateway.ports`, default `[3389]`, is the port
  policy of remote sessions' channels in place of `proxy.remote.ports`,
  so port 3389 is open to channels only, not to every remote `CONNECT`.
  `ports = []` refuses every remote channel. Add a port if a PC's Remote
  Desktop listens on another one.
- **Name every PC.** A channel to a name under `internal.example` that
  `work-pcs` does not list falls to `restricted` and goes to the egress
  proxy as `CONNECT <name>:3389`, which such a proxy usually refuses.
- **`keepalive`** is the interval of the server's keepalives
  ([Idle sessions and timeouts](#idle-sessions-and-timeouts)).

Changes to `[rd_gateway]` apply to the next session or channel at the
next reload, except `listen`, which applies at the next start:
`cuttle reload` then prints `restart required: rd_gateway.listen`.
Adding or removing the table turns handoffs on or off at once. Open
sessions keep the settings they started with.

## Edge instance

Windows App runs on the edge machine, a Mac whose proxy settings point
at the edge instance, and `mstsc` on one PC of the edge's LAN:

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
response_timeout = "80s"            # the gateway's connect + response + 10 s

[[forward]]                         # optional: Windows App here, forward setup
name = "rdg"
listen = "127.0.0.1:8443"
target = "rdg.internal.example:443"

[[forward]]
name = "rdg-lan"
listen = "192.168.1.20:8443"        # mstsc on the LAN
target = "rdg.internal.example:443"

[[rule]]
name = "restricted"
domains = ["internal.example"]
action = "upstream:gateway"
```

- **Two setups.** Windows App on the edge machine can send its gateway
  connection to the edge's proxy port, `127.0.0.1:3128`: the proxy
  setup ([Windows App on macOS](#windows-app-on-macos)). It needs no
  forward, and the `rdg` forward above can go. A forward serves the
  clients of the forward setup, which connect to the gateway name
  themselves: `mstsc`, whose use of a proxy is unchecked, and Windows
  App with "Use HTTP proxy" off, as on a Mac that does not use the
  edge's proxy.
- **The rule for the gateway name.** Both setups need an edge rule that
  sends the gateway name on port 443 to the gateway instance, here
  `restricted`, with no earlier rule that matches the name. A rule with
  `ports` must list 443. Its action is `upstream`, so the edge passes
  the name on without needing to resolve it, and the edge machine needs
  no hosts entry for the proxy setup (device check RD3).
  `cuttle explain rdg.internal.example:443` shows the decision
  ([Checking the setup](#checking-the-setup)).
- **Forwards.** Each `[[forward]]` passes every connection on its
  `listen` address to its `target`, decided by the rules as a `CONNECT`
  to the target from a client of the listener's class. `listen` is an
  `IP:port`, never a wildcard or a host name.
- **Who reaches a forward.** A loopback forward serves the edge machine
  itself, here Windows App in the forward setup. A forward on a LAN
  address serves the clients that `proxy.remote.sources` admits, here
  the PC that runs `mstsc`; such a forward needs `proxy.remote.sources`,
  and a peer outside it is closed before a byte is read. The PC reaches
  only the forward, because the proxy port stays on loopback.
- **Routing.** `restricted` already sends the forwards' target to the
  gateway instance, for the local and the remote client alike. A
  forward has no port policy: `proxy.remote.ports` limits the ports
  that remote clients choose, and a forward's client chooses nothing.
  `cuttle check` warns about a forward whose target the rules block.
- **Port 8443.** On macOS a user's process cannot bind a port below
  1024 on a specific address: a forward on `127.0.0.1:443` fails with
  `listen tcp 127.0.0.1:443: bind: permission denied` (device check
  RD3). The forwards therefore listen on 8443, and every client of a
  forward adds the port to the gateway name:
  `rdg.internal.example:8443`. Windows App accepts such a name (device
  checks RD1 and RD3); for `mstsc` it is still to be checked
  ([What is still to be checked](#what-is-still-to-be-checked)). Only
  the client's hop uses 8443: the forwards' target and the gateway
  instance's `rdg` rule stay on 443. The proxy setup needs no port in
  the gateway name: Windows App's `CONNECT` goes to the proxy port and
  names port 443.
- **A forward that cannot bind.** A loopback forward that cannot bind
  stops `cuttle serve` at start, and with it the edge's proxy: a forward
  on `127.0.0.1:443` on a Mac takes the whole edge instance down. A
  forward on another address is retried every 30 s and shows `retrying`
  in `cuttle status` meanwhile, for example while the LAN is down; on a
  Mac, one on port 443 would stay `retrying`.
- **A Windows edge.** Whether a Windows edge can bind 443 for a
  forward, which would spare its clients the port, is still to be
  checked: no check has run a forward on Windows yet. The
  [Windows guide](WINDOWS.md#listeners-and-the-firewall) uses this
  example's 8443 and opens the forward's own port in the firewall.
- **Restart.** A forward's `listen` applies at the next start. After
  you add a forward or change its address, `cuttle reload` prints
  `restart required: forward`, and the listener starts with the next
  `cuttle serve`: `brew services restart cuttle` under Homebrew, or
  `cuttle stop` and then the logon task or `cuttle serve` on Windows.
  `target` and `name` apply to the next connection. A listener whose
  entry a reload removed closes new connections until the next start.
- **Windows.** On a Windows edge, a forward on a LAN address needs an
  inbound firewall rule
  ([Windows guide](WINDOWS.md#forwards-and-the-rd-gateway)).

## One instance without a chain

When the clients are on the gateway machine's own network, one instance
serves them with a listener of its own:

```toml
name = "cuttle-lan"

[proxy]
listen = ["127.0.0.1:3128"]
default = "direct"

[proxy.remote]
sources = ["192.168.10.21/32", "192.168.10.22/32"]   # the client machines
allow_direct = true

[rd_gateway]
names = ["rdg.lan.example"]
listen = "192.168.10.5:8443"        # this machine's LAN address

[[rule]]
name = "lan-pcs"                    # the target PCs
hosts = ["pc1.lan.example", "pc2.lan.example"]
cidrs = ["192.168.10.50/32", "192.168.10.51/32"]
ports = [3389]
action = "direct"
allow_private = true
allow_remote_private = true
```

- `rd_gateway.listen` follows the rules of a forward's listener: an
  `IP:port` literal, `proxy.remote.sources` for a non-loopback address,
  and the source check on accept, before TLS starts. It applies at the
  next start. On a Mac it cannot use port 443, as a forward cannot
  ([Port 8443](#edge-instance)), so the clients type the gateway name
  with the port, `rdg.lan.example:8443`.
- The clients on the LAN are remote clients, so their channels need
  `allow_direct` and a `direct` rule as through a chain. A remote
  session never reaches a private address inside
  `proxy.remote.sources`, so list the client machines there, not their
  whole network, when the target PCs share it. `cuttle check` warns
  when a rule's `cidrs` overlap the sources.
- Each client maps the gateway name to the listener with the hosts
  entry `192.168.10.5 rdg.lan.example`.

## The admin UI

The admin UI has a page for each part, under Configuration:

- **Forwards** (`/forwards`) lists the forwards with each listener's
  state, the route that the rules give the target, the open
  connections, and the traffic over the last hour, 24 hours, 7 days, or
  30 days, and adds, edits, and deletes them.
- **RD Gateway** (`/rd-gateway`) shows the RD Gateway's state, how it is
  reached, its open sessions, and the certificate with its fingerprint
  and expiry. "Download certificate" gives the same file as
  `cuttle rd-gateway export`, "Renew certificate…" does what
  `cuttle rd-gateway renew` does, and the client setup repeats the
  steps of this guide. Its settings edit `[rd_gateway]`.

Every change goes through the same review and apply as the other
settings pages. The rule editor offers the action "RD Gateway on this
instance" while `[rd_gateway]` is configured, and Test a URL can
explain a `host:port` as a channel, as `cuttle explain --channel` does.
[Design 0013 D14](design/0013-rd-gateway-relay.md#d14-admin-ui)
describes the pages in detail.

## The certificate

The RD Gateway presents a certificate that cuttle creates for
`rd_gateway.names`, and each client machine trusts it once
([Trust](#trust)).

**Creation.** `cuttle serve` creates the key and certificate at start,
or at the reload that adds `[rd_gateway]`, when neither file exists, and
logs a line such as this one, wrapped here:

```text
time=2026-12-01T09:00:00.512Z level=INFO msg="rd gateway certificate created"
names=rdg.internal.example sha256=3f9a… not_after=2029-03-04T23:00:00Z
export="cuttle rd-gateway export --out cuttle-rd-gateway.crt"
```

It is a self-signed certificate: RSA 2048 signed with SHA-256, basic
constraints `CA:FALSE`, server authentication only, the names as its
DNS names, and 825 days of validity, the most that macOS accepts.
Because it is not a CA, trusting it vouches for the gateway names and
nothing else.

**Files.** `cert.pem` and `key.pem` in the `rd-gateway` directory, which
`cuttle paths` names:

- macOS: `$XDG_DATA_HOME/cuttle/rd-gateway/`, by default
  `~/.local/share/cuttle/rd-gateway/`. The directory is 0700 and both
  files are 0600.
- Windows: `%LOCALAPPDATA%\cuttle\rd-gateway\`, with the private DACL of
  cuttle's other files ([Windows guide](WINDOWS.md#files-and-privacy)).

The key file must stay private. cuttle loads it only when it passes the
check of the admin password file, and otherwise the RD Gateway is
unavailable. Whoever has the key can pose as the gateway names to every
client that trusts the certificate. Never copy the key: the export holds
the certificate only.

**Show it.** `cuttle rd-gateway cert` prints the certificate in use;
`--json` prints JSON, and `--config PATH` checks the names of another
configuration file:

```text
path          ~/.local/share/cuttle/rd-gateway/cert.pem
names         rdg.internal.example
sha256        3f:9a:…
not before    2026-11-30T23:00:00Z
not after     2029-03-04T23:00:00Z (824 days)
covers names  yes
```

**Export.** On the gateway machine, as the user who runs cuttle and
with the same `XDG_*` variables:

```sh
cuttle rd-gateway export --out cuttle-rd-gateway.crt
```

It writes the certificate as PEM with mode 0644, or to standard output
without `--out`, and prints the fingerprint and the trust commands to
standard error:

```text
cuttle: RD Gateway certificate for rdg.internal.example, sha256 3f:9a:…
Install it once on each client as a trusted root:
Windows, as the user who runs mstsc:
  certutil -user -addstore Root cuttle-rd-gateway.crt
macOS, as the user who runs Windows App:
  security add-trusted-cert -r trustRoot -p ssl -k ~/Library/Keychains/login.keychain-db cuttle-rd-gateway.crt
```

The admin UI's "Download certificate" gives the same file. Copy it to
each client machine by any means; it holds no secret. To check that it
arrived unchanged, compare its fingerprint with the one above, for
example with
`openssl x509 -in cuttle-rd-gateway.crt -noout -fingerprint -sha256` on
macOS, which prints the pairs in upper case.

**Renew.** `cuttle rd-gateway renew` creates a new key and certificate
for the current `names` and asks the running instance to reload. It
says before it starts:

```text
cuttle: renewing replaces the RD Gateway's key and certificate; every client must install the new certificate.
cuttle: the running instance then reloads <path of config.toml> as it is on disk, any edit saved since the last reload included.
```

- Every client must then install the new certificate, and may remove
  the old one ([Trust](#trust)).
- The reload is the ordinary one: it applies `config.toml` as it is on
  disk. A file with errors is refused, and the running instance keeps
  the old certificate until the next successful reload; `renew` then
  prints the errors and `cuttle: the reload was refused; the running
  instance keeps the old certificate until the next successful reload`
  and exits 1. The new files are already in place, so fix the file and
  run `cuttle reload`.
- On success it prints the new fingerprint, any warnings and
  `restart required` keys of the reload, and `reloaded; the RD Gateway
  presents the new certificate from its next handshake`. Open sessions
  continue. Without a running instance, the new certificate applies at
  the next start.
- `renew` refuses to start while `config.toml` has errors or no
  `[rd_gateway]`, and changes nothing then.

**Warnings.** cuttle never renews on its own, because every client
would fail until it installs the new certificate. Instead
`cuttle check`, `cuttle status`, the admin pages, and a log line at
start and at each reload warn from 30 days before `not_after`, once it
has passed, and when the certificate does not cover every entry of
`names`, which happens after `names` changes. Such a certificate is
still served. `cuttle check` says, for example:

```text
warning: <path>: rd_gateway.names: the RD Gateway certificate does not cover rdg.lan.example; run cuttle rd-gateway renew, then install the new certificate on every client
```

**Your own pair.** Any PEM certificate, with its chain after it, and
its matching key placed in `cert.pem` and `key.pem` is used as it is,
for example one from a private CA or a public CA. The key file must be
private like the generated one, the names count as a client checks
them, wildcards included, and `cuttle reload` loads the pair. `renew`
replaces it with a generated one.

## On each client machine

Each client machine needs, once, the certificate as a trusted root and
the client's gateway settings. The forward setup also needs a hosts
entry for the gateway name.

### Hosts entry

In the forward setup, the gateway name must resolve to the forward
that the client uses. Windows App's proxy setup needs no hosts entry:
the client hands the name to the edge's proxy, and the edge passes it
on to the gateway instance by name (device check RD3).

| Client machine | Hosts entry |
| --- | --- |
| The edge machine, with a loopback forward | `127.0.0.1 rdg.internal.example` |
| A PC on the edge's LAN | `192.168.1.20 rdg.internal.example` |
| A client of one instance with `rd_gateway.listen` | `192.168.10.5 rdg.lan.example` |

- macOS: add the line to `/etc/hosts` as an administrator, for example
  with `sudo nano /etc/hosts`. `ping -c 1 rdg.internal.example` then
  prints the address in its first line, whether or not a reply comes.
- Windows: open Notepad with "Run as administrator", open
  `C:\Windows\System32\drivers\etc\hosts` (choose "All files"), add the
  line, and save. `ping -n 1 rdg.internal.example` then shows the
  address in brackets.

Use the DNS name in `rd_gateway.names`, never an IP address: the
certificate names only DNS names, and `mstsc` asks for a fully
qualified name. The hosts entry maps the name alone; the port goes into
the client's gateway name, `rdg.internal.example:8443` for a forward on
8443.

### Trust

Copy `cuttle-rd-gateway.crt` to the client machine and run the command
for its system as the user who runs the client, without administrator
rights; both are that user's own stores:

```powershell
certutil -user -addstore Root cuttle-rd-gateway.crt
```

```sh
security add-trusted-cert -r trustRoot -p ssl -k ~/Library/Keychains/login.keychain-db cuttle-rd-gateway.crt
```

- Windows shows a security warning that names the certificate and asks
  whether to install it; answer Yes. macOS asks you to confirm the
  change to your certificate trust settings.
- The certificate then counts as a trusted root for that user. Because
  it is not a CA, it vouches only for the gateway names; `-p ssl` also
  limits the macOS trust to TLS servers.
- To remove it later on Windows, open `certmgr.msc`, the current user's
  certificates, then Trusted Root Certification Authorities,
  Certificates, and delete the certificate issued to
  `rdg.internal.example`.
- To remove it later on macOS, run
  `security remove-trusted-cert cuttle-rd-gateway.crt` with the
  installed file, then delete the certificate from the login keychain,
  with Keychain Access or with
  `security delete-certificate -c rdg.internal.example ~/Library/Keychains/login.keychain-db`
  while only one certificate of that name is there.

### mstsc on Windows

1. Run `mstsc` and choose Show Options.
2. On the Advanced tab, under "Connect from anywhere", choose Settings.
3. Choose "Use these RD Gateway server settings": server name
   `rdg.internal.example:8443`, with the port of the forward that this
   PC uses, or without a port for a forward on 443; logon method "Ask
   for password (NTLM)". Whether `mstsc` accepts a port there is still
   to be checked.
4. Clear "Bypass RD Gateway server for local addresses", so that every
   connection goes through the gateway.
5. Check "Use my RD Gateway credentials for the remote computer", for
   one sign-in prompt: the gateway accepts any credentials, and the
   same ones go to the PC.
6. On the General tab, enter the computer by its fully qualified name,
   such as `pc1.internal.example`, or its address, and the user as
   `.\user` or `PC\user`, the account on the target PC. `mstsc` may keep
   asking for credentials when the gateway is set in its own dialog and
   the user name has no domain part.

An `.rdp` file carries the same settings:

```text
full address:s:pc1.internal.example
gatewayhostname:s:rdg.internal.example:8443
gatewayusagemethod:i:1
gatewaycredentialssource:i:0
gatewayprofileusagemethod:i:1
promptcredentialonce:i:1
```

`gatewayhostname` takes the same value as the server name in the dialog,
`gatewayusagemethod:i:1` always uses the gateway,
`gatewaycredentialssource:i:0` asks for a password with NTLM,
`gatewayprofileusagemethod:i:1` uses these settings rather than a
profile's, and `promptcredentialonce:i:1` uses one sign-in for the
gateway and the PC. The [Windows guide](WINDOWS.md) covers cuttle
itself on a Windows PC.

### Windows App on macOS

Windows App reaches the edge in one of two ways, and its option "Use
HTTP proxy" chooses between them. Windows App 11.4.5 describes the
option as "Use the HTTP proxy specified in network settings when
downloading workspaces and connecting to RD gateway servers." With it
on, the gateway connection goes to the Mac's proxy; with it off,
Windows App connects to the gateway name itself. Device check RD3 ran
both setups.

**Proxy setup**, on the edge machine, whose proxy settings point at
the edge instance. It is the simpler one: no forward, no hosts entry,
and no port in the gateway name.

1. In the Mac's proxy settings (System Settings, Network), "Secure web
   proxy (HTTPS)" is the edge instance's listener, `127.0.0.1:3128`.
2. In Windows App, open Settings and turn "Use HTTP proxy" on.
3. In Settings, Gateways, choose `+`: gateway name
   `rdg.internal.example`, without a port, credential "Use PC
   Credential".

Windows App then sends its gateway connection to the edge's proxy port
as `CONNECT rdg.internal.example:443`. The edge's rule for the gateway
name sends it to the gateway instance, whose `rdg` rule hands it to the
RD Gateway ([Edge instance](#edge-instance)). The TLS inside the tunnel
is still the client's own, so Windows App checks the gateway's
certificate itself, and the trust step stays ([Trust](#trust)). A
gateway name with a port, such as `rdg.internal.example:8443`, would
arrive as `CONNECT rdg.internal.example:8443`, which the `rdg` rule,
limited to port 443, does not hand to the RD Gateway.

**Forward setup**, for a Mac that does not use the edge's proxy:

1. In Windows App, open Settings and turn "Use HTTP proxy" off; with it
   on and a proxy set on the Mac, the gateway connection goes to that
   proxy instead of the forward.
2. Add the hosts entry for the forward ([Hosts entry](#hosts-entry)).
3. In Settings, Gateways, choose `+`: gateway name
   `rdg.internal.example:8443`, with the port of the forward, credential
   "Use PC Credential". Windows App accepts the port (device checks RD1
   and RD3); the name before it must be the one in the hosts entry
   ([Windows App stays at the credentials prompt](#windows-app-stays-at-the-credentials-prompt)).

**Each PC**, in both setups:

1. Choose Edit, then General, Gateway: that gateway, with "Bypass for
   local addresses" cleared. With the box set, Windows App connected to
   the PC directly and never contacted the gateway in device check RD1.
2. Name the PC by its fully qualified name, such as
   `pc1.internal.example`. A name that only the gateway's network
   resolves works in both setups: Windows App passes the name to the
   gateway in its channel request, and the gateway instance looks it
   up. Device check RD3 showed this in the proxy setup. The forward
   setup changes only how the gateway connection reaches the edge, not
   the channel request, so the name is resolved at the gateway there
   too. Windows App on mobile systems has resolved short names on the
   client before using the gateway, so a short name may fail.

Before the certificate is trusted, Windows App asks whether to trust
it and can continue; once it is trusted, it connects without asking
(device check RD1).

A PC connection without a gateway does not use the Mac's proxy
settings, even with "Use HTTP proxy" on (device check RD1), so the
edge's proxy port alone cannot carry Remote Desktop to a PC: use the RD
Gateway, in either setup, or a forward to the PC.

## Other forwards

A forward is a general TCP forward: it can carry SSH to a host behind
the gateway instance, or a Microsoft RD Gateway reached by its own name.
**Forward only to services that use TLS for their own name or
authenticate their clients.**

- A forward is a plain TCP port, and a browser reaches it without
  cuttle's policy in between. Any web page in a browser on a machine
  that can connect to the forward's listener, the edge machine for a
  loopback listener, can make the browser write to it: browsers never
  send loopback addresses through a proxy. The bytes reach the
  forward's target through the chain as blind requests.
- Where the browser resolves names itself, as for a PAC `DIRECT` result
  or a proxy bypass list, a page can also rebind a name it controls to
  the listener's address and read responses under its own origin from a
  plain-HTTP target that does not check `Host`. This bypasses cuttle's
  refusal of names that resolve to loopback or private addresses,
  because the forward's target is fixed. Browsers' own local-network
  protections may stop some of this; cuttle does not rely on them.
- A target that uses TLS for its own name is not exposed: the browser
  checks the certificate against the page's name, which fails, and
  plain-text bytes end at the TLS handshake. The RD Gateway is such a
  target, since its certificate names only the gateway name, and a web
  page cannot drive MS-TSGU through it.

cuttle does not check this: you choose each forward's target.
[Design 0013 D15](design/0013-rd-gateway-relay.md#d15-security-and-privacy)
gives the reasoning.

## Idle sessions and timeouts

Through a forward or the edge's proxy port, a gateway session's
connections are tunnels at every cuttle hop, each closed after
`proxy.idle_timeout` without bytes in either direction: one connection
in the WebSocket form, two in the other form, OUT and IN. OUT carries
only the server's packets, and an idle PC sends none.

- **Server keepalives.** Once a channel is open, the RD Gateway sends a
  keepalive on OUT whenever `rd_gateway.keepalive`, default `1m`, passes
  without another server packet. `"0s"` turns them off; the range is
  100 ms to 10 min.
- **The budget.** Keep every hop's `proxy.idle_timeout` above the
  gateway's `keepalive`, as the default of 1 h is. `cuttle check`
  checks only its own instance:

  ```text
  warning: <path>:<line>: rd_gateway.keepalive: 1m0s is not shorter than proxy.idle_timeout (30s), so an idle session's OUT connection can be closed between keepalives; keep every hop's idle_timeout above it
  ```

  It cannot see the edge's setting, nor the idle limits of a NAT,
  firewall, or VPN along the private link; those must also stay above
  the keepalive.
- **The client's keepalives** keep IN open. Windows clients send one
  about every minute, and Windows App on macOS one every 8 s (device
  checks RD1 and RD3); its session through the chain stayed open
  through 15 idle minutes and worked afterwards (device check RD3). A
  client that sent none would see an idle session end after the
  shortest `proxy.idle_timeout` along the path, one hour by default.
- **Session idle.** The RD Gateway also ends a session when neither the
  client nor the PC has sent anything for the gateway instance's
  `proxy.idle_timeout`; the server's keepalives do not count. `"0s"`
  turns it off, as for tunnels.
- **Channel answer time.** The client waits about 90 s for the answer
  to its channel. The gateway instance dials a `direct` channel within
  `proxy.connect_timeout`, 10 s by default, and one routed to an
  upstream within that upstream's `connect_timeout` plus
  `response_timeout`, 70 s by default. Keep them below 90 s.

## Checking the setup

On each instance, after every edit:

```sh
cuttle check          # <path>: ok, N warning(s)
cuttle reload         # or a restart, for a new forward or rd_gateway.listen
```

`cuttle status` on the gateway instance shows the RD Gateway and its
certificate (the fingerprint shortened here):

```text
rd-gateway   serving through rd-gateway rules, any credentials, 1 session
certificate  rdg.internal.example, sha256 3f:9a:…, expires 2029-03-04 (824 days)
```

With a listener of its own, the first line reads
`serving on 192.168.10.5:8443 (bound), any credentials, 0 sessions`. In
the certificate line, `(expires soon, 12 days)` or `(expired)` takes
the place of the days left, and `, does not cover <names>` follows
when the certificate misses a name. On the edge instance, one line per
forward listener, here with one session open through `rdg` in the
two-connection form (the WebSocket form holds one):

```text
forwards    rdg 127.0.0.1:8443 -> rdg.internal.example:443 bound, 2 active
            rdg-lan 192.168.1.20:8443 -> rdg.internal.example:443 bound, 0 active
rd-gateway  off
```

A listener that cannot bind reads `retrying (<bind error>)`, and one
whose entry a reload removed reads `removed`. The tunnels list shows
forwards with kind `forward <name>`, handoffs with route `rd-gateway`,
and channels with kind `channel`; `cuttle status --json` adds each
one's `session`. The counters include `forwards_active`,
`rd_gateway_sessions_active`, `rd_gateway_auth_total`, and
`rd_gateway_session_errors_total`.

`cuttle explain` shows how each hop routes. On the edge, a forward is
explained for its listener's class, which `--remote` overrides:

```text
$ cuttle explain --forward rdg
target      rdg.internal.example:443 (forward rdg, local client)
rule        restricted (#1)
action      upstream:gateway -> 10.8.0.6:3128 (disclosure via)
interfaces  system routing
```

In the proxy setup, Windows App's `CONNECT` is a local client's; give
the target as `host:port`, or as an `https://` URL, which means port
443:

```text
$ cuttle explain rdg.internal.example:443
target      rdg.internal.example:443 (connect, local client)
rule        restricted (#1)
action      upstream:gateway -> 10.8.0.6:3128 (disclosure via)
interfaces  system routing
```

On the gateway, the edge's `CONNECT` and a channel to a target PC:

```text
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

`--channel` takes `HOST:PORT`, uses `rd_gateway.ports` with `--remote`,
and exits 1 on a configuration without `[rd_gateway]`. Add `--resolve`
to look the PC up once through the gateway machine's resolver, or
`--address 10.20.0.5` to give its address; the address line then says
whether each address is allowed.

Then connect. Each session leaves these decision lines, wrapped here
(the log is `cuttle.log`, which `cuttle paths` names):

- On the edge, one `kind=forward` line per forwarded connection, one
  per session in the WebSocket form and two in the other form, written
  when the connection closes:

  ```text
  time=2026-12-01T09:00:02.104Z level=INFO msg=decision id=5d1e
  client=127.0.0.1:50123 source=local kind=forward forward=rdg
  target=rdg.internal.example:443 rule=restricted action=upstream
  upstream=gateway interface="" outcome=ok status=200 up=48211
  down=901233 dur=1h2m3.004s
  ```

  For `mstsc` on the LAN, the line has the PC's address,
  `source=remote`, and `forward=rdg-lan`. In the proxy setup, the line
  for Windows App has `kind=connect` and no `forward` field. No later
  hop learns the client's address.
- On the gateway, one `action=rd-gateway` line per handed-over
  connection, one or two per session as on the edge, and one
  `kind=channel` line, all with the same `session`:

  ```text
  time=2026-12-01T09:00:02.161Z level=INFO msg=decision id=77a0
  client=10.8.0.2:51234 source=remote kind=connect session=c41f9a02
  target=rdg.internal.example:443 rule=rdg action=rd-gateway upstream=""
  interface="" outcome=ok status=200 up=2210 down=905120 dur=1h2m2.950s

  time=2026-12-01T09:00:02.233Z level=INFO msg=decision id=77a2
  client=10.8.0.2:51234 source=remote kind=channel session=c41f9a02
  target=pc1.internal.example:3389 rule=work-pcs action=direct upstream=""
  interface="" outcome=ok status=200 up=40112 down=880044 dur=1h2m2.871s
  ```

  A channel line's `client` is the OUT connection's peer, here the
  edge. A channel that did not get `S_OK` adds `hresult=` after
  `status`.

To find a session's lines:

```sh
grep 'session=c41f9a02' ~/.local/state/cuttle/cuttle.log
```

```powershell
Select-String -Path "$env:LOCALAPPDATA\cuttle\cuttle.log" -Pattern 'session=c41f9a02'
```

The log records target names and client addresses as for any tunnel,
and never a user name, domain, workstation, or client machine name.

## Statistics

- On the gateway instance, an RDP session counts twice: once as its TLS
  stream under the route `rd-gateway`, and once under its channel's
  route, such as `direct`. The RD Gateway ends one stream and starts
  another, as two hops would. The admin overview notes it under the
  legend.
- Forwards count as connections to their target host, such as
  `rdg.internal.example` on the edge, under the route the rules gave
  them, and under their own name. The Forwards page shows each forward's
  traffic over the last hour, 24 hours, 7 days, or 30 days, chosen above
  the list, with 24 hours by default; the overview totals each forward
  over its window; and the domains page filters by forward. A renamed
  forward starts again at zero under its new name; its earlier rows keep
  the old one.
- **Downgrading.** The first start of a release with the RD Gateway's
  route `rd-gateway` moves the statistics database to schema version 2,
  and the first start of a release with statistics per forward moves it
  to schema version 3, each keeping every row. An earlier release, such
  as 0.4.0 for version 2 or 0.5.1 for version 3, then refuses that
  database and runs without statistics. To downgrade, stop cuttle,
  remove `stats.db` and its `-wal` and `-shm` files, which
  `cuttle paths` names, and accept the loss of the statistics.

## Troubleshooting

Start with the decision lines: the edge's line for the client's
connection, `kind=forward` or, in Windows App's proxy setup,
`kind=connect`, then the gateway's lines for the same time. A
connection that a source check refused on accept has no decision line;
the instance logs `rejected source` with the address, at most once a
minute per address, and counts it in
`connections_rejected_total{reason="source"}`.

### A refused channel

The gateway's `kind=channel` line names the cause, and its `hresult=`
field is the HRESULT that the client received; the client shows its
own message for it: Windows App reports `0x800759DA` as "Your user
account is not listed in the permission list of the Remote Desktop
Gateway", error code `0x5000002` (device check RD1). The session stays
open, so the client may try again.

| HRESULT | Channel line | Cause and fix |
| --- | --- | --- |
| `0x800759DA` access denied | `outcome=blocked rule=port` | The port is not in `rd_gateway.ports`; add it. |
| | `outcome=blocked rule=remote-default` | No rule matched the PC, so `proxy.remote.default` applied; name the PC in the `direct` rule. |
| | `outcome=blocked rule=remote-direct` | The `direct` rule matched, but `proxy.remote.allow_direct` is off. |
| | `outcome=blocked`, a `block` rule | A `block` rule comes first; check the rule order. |
| | `outcome=blocked action=rd-gateway` | The PC's name matched the `rd-gateway` rule, and a channel cannot loop into the RD Gateway; narrow that rule to the gateway name and port 443. |
| | `outcome=prohibited status=502` | Every address of the PC was refused: a private address without `allow_private` and `allow_remote_private` on the rule, an address inside `proxy.remote.sources`, loopback, or the gateway machine's own. `cuttle explain --channel --remote --resolve` shows each address. |
| `0x800759DD` connect failed | `outcome=dns_error` | The gateway machine cannot resolve the name. Use the fully qualified name, and check DNS there. |
| | `outcome=refused` | Nothing accepts on the port: Remote Desktop is off on the PC, or its firewall rejects the gateway machine. |
| | `outcome=timeout status=504` | No answer within `proxy.connect_timeout`: the PC is off or unreachable, or a firewall drops the connection. |
| | `outcome=upstream_status`, `outcome=upstream_protocol` | The channel went to an upstream, which refused or failed, such as an egress proxy that refuses `CONNECT` to port 3389; the PC is missing from the `direct` rule. |
| | `outcome=unavailable` | The channel's upstream is in its unreachable hold. |
| | `outcome=no_interface` | On macOS, no interface of the rule's list is online. |
| | `outcome=bad_request status=400` | The resource name or port is invalid, such as a name with non-ASCII letters or port 0; use the name's ASCII form or the address. |
| `0x800759D8` internal error | `outcome=internal` | An error inside cuttle; report it with the log lines. |

The `error=` and `detail=` fields at the end of a refused line say more,
such as `error=destination_ip_prohibited`.

### The forward closes the connection at once

A forward has no response in which to report a failure: a refused
decision or a failed dial closes the client's connection without a
byte, and the RDP client reports a generic connection error. The edge's
`kind=forward` line explains it:

| Edge line | Cause | Check |
| --- | --- | --- |
| None | The connection never reached the forward, or a source check refused it | The client's hosts entry, and the port in its gateway name, which must be the forward's; the forward's state in `cuttle status`; after a reload that added the forward, a restart; `rejected source` in the edge's log; on Windows, the firewall rule |
| `outcome=blocked` | The edge's rules block the target for the client's class | `rule=` names the rule or default; `restricted` must cover the gateway name |
| `outcome=timeout` or `refused`, `action=upstream` | The edge cannot reach the gateway instance | The private link and the gateway's proxy listener |
| `outcome=unavailable` | The gateway upstream is in its unreachable hold after a failure | As above; the hold ends after `unreachable_hold` |
| `outcome=upstream_status upstream_status=403` | The gateway instance refused the `CONNECT` | The gateway's line for `rdg.internal.example:443`: its `rdg` rule is missing or comes after a rule that matched first, or `rule=port` when its `proxy.remote.ports` lacks 443 |
| `outcome=upstream_status upstream_status=503` | The gateway's RD Gateway is unavailable | [Below](#rd-gateway-unavailable) |
| `outcome=ok` | The gateway took the stream | The gateway's lines |

When the gateway's line for `rdg.internal.example:443` has
`action=upstream`, the `rdg` rule did not match first, and the stream
went to the egress proxy instead of the RD Gateway.

### The proxy setup does not reach the gateway

In Windows App's proxy setup, the edge answers a refused `CONNECT` with
its error status instead of closing a forward's connection, and its
`kind=connect` line for `rdg.internal.example:443` reads as in the
table above, apart from the first row:

- No line at all: the gateway connection never reached the edge's
  proxy. Check that "Use HTTP proxy" is on in Windows App, that the
  Mac's "Secure web proxy (HTTPS)" is the edge's listener,
  `127.0.0.1:3128`, and that the Mac's list of hosts that bypass the
  proxy does not cover the gateway name.
- A line for another port, such as `rdg.internal.example:8443`: the
  gateway name in Windows App has a port. The `rdg` rule on the gateway
  hands only port 443 to the RD Gateway, so remove the port
  ([Windows App on macOS](#windows-app-on-macos)).

### RD Gateway unavailable

A `CONNECT` decided `rd-gateway` gets `503` with
`error=destination_unavailable` and the detail `RD Gateway unavailable`,
and a forward's connection or one on the RD Gateway's listener is
closed at once. The certificate pair did not load, and the proxy and
forwards serve on. `cuttle status` gives the reason:

```text
rd-gateway  unavailable: the key file <path>/key.pem has mode 0640, not 0600; run chmod 600 <path>/key.pem
```

The log has `rd gateway unavailable` with the same `error`, at start,
at each reload, and at most once a minute while connections are
refused. Fix the cause and run `cuttle reload`, which loads the pair
again:

- A key file that others can read: `chmod 600` on macOS, or on Windows
  the `icacls` command that the message gives.
- A key that does not match the certificate, or one file missing:
  cuttle creates a pair only when neither file exists, and never
  replaces a broken one. `cuttle rd-gateway renew` writes a new pair,
  which every client must then install.

### Sign-in fails

The RD Gateway accepts any credentials, so a failed sign-in at the
gateway is never a wrong password; a failed sign-in at the PC is the
PC's own.

- `mstsc` keeps asking for the gateway credentials: type the user as
  `.\user` or `PC\user`, and check the logon method "Ask for password
  (NTLM)", `gatewaycredentialssource:i:0` in an `.rdp` file.
- The log line `rd gateway auth failed` gives `client`, `source`,
  `scheme`, and `reason`: `malformed` for an NTLM message that cuttle
  could not read, `no_challenge` for an answer on a connection that
  holds no challenge, which happens when something between the client
  and the gateway does not keep each connection to itself.
- `rd gateway session error` gives `reason`: `pairing` when the two
  connections of a session do not match, such as an IN connection from
  another address than its OUT, `protocol` for a packet out of order,
  and `setup_timeout` when a session has no open channel 60 s after it
  started.
- For more, set `level = "debug"` under `[log]` on the gateway instance
  and reload. `rd gateway request` lines then record each HTTP request
  with `method`, `auth` (`none`, `negotiate`, `authenticate`, `spnego`,
  or `other`), `scheme`, the client's NTLM `flags`, and `body`, and
  `rd gateway packet` lines record each control packet with `session`,
  `type`, and the connection, `in` or `out`. A client that sends
  `auth=spnego` again and again and never `negotiate` needs the NTLM
  logon method. Set the level back afterwards.

### Windows App stays at the credentials prompt

In the forward setup, Windows App asks for credentials and never
connects, and nothing reaches cuttle: through an edge, the edge has no
`kind=forward` line for the attempt; with one instance and
`rd_gateway.listen`, the instance logs nothing for it. Windows App
could not resolve the gateway name, and its log shows `Host not found
(authoritative)` (device check RD3). The gateway name in Windows App
must be the name of the hosts entry, spelled the same, followed by the
port of the forward or of `rd_gateway.listen`, such as
`rdg.internal.example:8443`. Check the entry with
`ping -c 1 rdg.internal.example` ([Hosts entry](#hosts-entry)). The
proxy setup needs no hosts entry: the edge's proxy takes the name as it
is, and the Mac need not resolve it (device check RD3).

### The session freezes after the first screen

Sign-in works and the PC's first screen appears, and then the session
stops responding; Windows App reconnects again and again, every 25 to
90 s, and each new session freezes the same way. Its log reports `Not
enough space left to read extra data from lower layer!` from its HTTPS
gateway endpoint, and then its heartbeat monitor drops the connection
after missed heartbeats (device check RD3).

Before 0.5.1, the RD Gateway sent the PC's bytes in data packets of up
to 32 KiB, which Windows App on macOS could not take; from 0.5.1 on,
data packets stay within 4,096 bytes ([changelog](../CHANGELOG.md)).
Upgrade both instances to 0.5.1 or later. The gateway instance's
version is the one that matters, because its RD Gateway writes the
packets; the edge's forward only relays the bytes. `cuttle version`
prints the version on each machine.

### Sessions end while idle

An idle session that ends after a while points at an idle limit along
the path ([Idle sessions and timeouts](#idle-sessions-and-timeouts)):

- Compare the time it lasted with each hop's `proxy.idle_timeout` and
  with the idle limits of NATs, firewalls, and VPNs on the private link.
- With the debug level, `rd gateway packet` lines with `type=0x0d` are
  keepalives: `conn=out` the server's, `conn=in` the client's. Without
  any on `in`, the client sends none, and the session ends after the
  shortest `proxy.idle_timeout` on the path.
- The debug line `rd gateway session ended` gives the reason, such as
  `idle` or `closed`.

### Certificate warnings in the client

- **Not trusted.** The trust step is missing, or it ran as another user
  than the one who runs the client. Run it again as that user
  ([Trust](#trust)).
- **Name mismatch.** The client uses a name that the certificate does
  not cover, such as an address or a short name, or `names` changed
  after the certificate was made: `cuttle status` then says
  `does not cover`. Use a name of `rd_gateway.names`, or renew.
- **Expired.** `cuttle status` says `expired`; renew, and install the
  new certificate on every client.
- **Revocation.** If `mstsc` reports that it cannot check the
  certificate's revocation, record it: that case is still to be
  checked. Until it is settled, a pair of your own is the way around
  it ([Your own pair](#the-certificate)).

## What is still to be checked

These points rest on research, not yet on the clients themselves;
device checks RD1 and RD3 settled the others for Windows App on macOS.
[Design 0013](design/0013-rd-gateway-relay.md#assumptions) lists them,
its [device checks](design/0013-rd-gateway-relay.md#device-checks)
settle them, and the [compatibility matrix](COMPATIBILITY.md) records
the outcomes:

- `mstsc` accepts the self-signed certificate installed as a trusted
  root, without a revocation failure. Windows App does.
- `mstsc` sends plain NTLM, not SPNEGO, with the logon method "Ask for
  password (NTLM)" that this guide sets.
- A gateway name with a port, such as `rdg.internal.example:8443`,
  works in `mstsc` as it does in Windows App. An `mstsc` client of a
  Mac edge needs it, because macOS does not let a user's cuttle bind
  port 443 on a specific address (device check RD3).
- A Windows edge can bind port 443 for a forward, which would spare
  its clients the port.
- Which transport form `mstsc` takes, and, if it asks for the
  WebSocket upgrade, whether it accepts cuttle's `101`, which echoes no
  subprotocol. Windows App does.
