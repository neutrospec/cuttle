# Quick start

Two short setups for someone new to cuttle. Both follow one scenario:
you work on a laptop on a public network, such as café or hotel Wi-Fi,
and want to reach your homelab. A private link, such as a WireGuard
VPN, connects the laptop to a Mac in the homelab.

- [Quick start 1](#quick-start-1-reach-your-homelab-through-a-second-cuttle)
  sends the homelab's names and addresses from the laptop over the link
  to the homelab Mac, and everything else direct.
- [Quick start 2](#quick-start-2-remote-desktop-with-windows-app) adds
  Remote Desktop from Windows App on the laptop to a Windows PC in the
  homelab. It builds on Quick start 1.

In cuttle's terms, the laptop is the edge machine and runs the edge
instance, the homelab Mac is the gateway machine and runs the gateway
instance, and the homelab's services are the restricted destinations
([glossary](GLOSSARY.md)). The names and addresses below are
placeholders; use your own:

| Placeholder | Stands for |
| --- | --- |
| `10.8.0.2` | The laptop's address on the private link |
| `10.8.0.6` | The homelab Mac's address on the private link |
| `lab.example`, `nas.lab.example` | The homelab's names, and one web service among them |
| `10.20.0.0/24` | The homelab LAN |
| `rdg.lab.example` | The RD Gateway name that Windows App uses (Quick start 2) |
| `pc1.lab.example`, `10.20.0.5` | The Windows PC (Quick start 2) |

The guides edit `~/.config/cuttle/config.toml`. Every setting in them
also has a page in the admin UI at `http://127.0.0.1:3129/`, once
`cuttle admin passwd` has set a password; it reviews each change before
saving, and a save there drops comments written by hand.

## Quick start 1: reach your homelab through a second cuttle

```text
browser or curl on the laptop
  -> edge instance on the laptop, 127.0.0.1:3128
       lab.example, 10.20.0.0/24  -> upstream "gateway"
       everything else            -> direct, from the public network
  -> private link, 10.8.0.2 -> 10.8.0.6
  -> gateway instance on the homelab Mac, 10.8.0.6:3128
       lab.example, 10.20.0.0/24  -> direct
  -> nas.lab.example and the other homelab services
```

Before you start: both machines are Macs with Homebrew, and the private
link is up, with a fixed address at each end. The link only has to
carry traffic between those two addresses: the homelab Mac reaches the
rest of the homelab and looks up its names, so the laptop needs no
homelab DNS. If the link ends on a homelab router rather than on the
Mac, use the Mac's address that the laptop reaches, and see
[which source address the gateway sees](design/0003-upstream-chaining-and-exposure.md#d13-edge-gateway-and-egress-deployment).

### 1. Install cuttle on both Macs

```sh
brew install neutrospec/tap/cuttle
brew services start cuttle    # starts now and at every login
cuttle status                 # listeners, upstreams, counters, and paths
```

You should see: `127.0.0.1:3128  bound` under `listeners` on each Mac.
The first start writes the starter `~/.config/cuttle/config.toml`.

### 2. On the homelab Mac: let the laptop in

In `~/.config/cuttle/config.toml`, replace the `listen` line under
`[proxy]` with the first line below, and add the rest at the end of the
file:

```toml
listen = ["127.0.0.1:3128", "10.8.0.6:3128"]  # loopback and this Mac's link address

[proxy.remote]
sources = ["10.8.0.2/32"]     # the laptop's link address
default = "block"             # the default: only rules open routes to the laptop
allow_direct = true           # lets the rule below send the laptop's requests direct
# ports = [80, 443]           # the default; add the ports of your services

[[rule]]
name = "lab"
domains = ["lab.example"]     # the homelab's names
cidrs = ["10.20.0.0/24"]      # the homelab LAN
action = "direct"
allow_private = true          # names that resolve to private addresses
allow_remote_private = true   # the same for remote clients, here the laptop
```

Then run `cuttle check` and `brew services restart cuttle`. A new
`listen` address takes a restart; later edits that leave `listen` alone
take only `cuttle reload`, which prints `restart required: proxy.listen`
when one is needed. If the Mac's firewall is on, macOS may ask whether
cuttle may accept incoming connections; allow it. Services on the
homelab Mac itself stay out of the laptop's reach: cuttle never lets a
remote client reach the gateway machine's own addresses.

You should see: `ok, 0 warning(s)` from `cuttle check`, and
`10.8.0.6:3128  bound` under `listeners` in `cuttle status`; `retrying`
there means that the link is down.

### 3. On the laptop: send the homelab to the gateway

Add at the end of `~/.config/cuttle/config.toml`:

```toml
[[upstream]]
name = "gateway"
address = "10.8.0.6:3128"     # the homelab Mac's link address
disclosure = "via"            # cuttle to cuttle: adds Via, which stops loops

[[rule]]
name = "lab"
domains = ["lab.example"]     # the homelab's names
cidrs = ["10.20.0.0/24"]      # the homelab LAN
action = "upstream:gateway"
```

Then run `cuttle check`, `cuttle reload`, and
`cuttle explain https://nas.lab.example/`. Rules are tried in order,
and the first match wins; what no rule matches goes `direct`, as the
starter's `default = "direct"` says.

You should see: `reloaded`, then `rule lab (#2)` and
`action upstream:gateway -> 10.8.0.6:3128 (disclosure via)`.

### 4. On the laptop: try it

```sh
curl -x http://127.0.0.1:3128 https://nas.lab.example/   # a web service of your homelab
grep 'target=nas.lab.example' ~/.local/state/cuttle/cuttle.log | tail -n 1
cuttle status                 # read the "upstreams" section
```

You should see: the service's page; a decision line with
`kind=connect target=nas.lab.example:443 rule=lab action=upstream
upstream=gateway` and `outcome=ok`; and `gateway  10.8.0.6:3128  up`
under `upstreams`. On the homelab Mac, the same request's line has
`source=remote` and `rule=lab action=direct`. A service whose
certificate the laptop does not trust stops curl with a certificate
error, but the decision line still shows the route.

### 5. On the laptop: point your apps at cuttle

In System Settings, Network, choose the network service you use, such
as Wi-Fi, then Details…, then Proxies, and turn on:

```text
Web proxy (HTTP)            server 127.0.0.1   port 3128
Secure web proxy (HTTPS)    server 127.0.0.1   port 3128
```

Choose OK, and set the same on each network service you use. Keep the
homelab's names and addresses out of the list of hosts that bypass the
proxy.

You should see: a browser that uses these settings, such as Chrome,
opens `https://nas.lab.example/`, and other sites load as before.
Safari is not checked yet ([compatibility matrix](COMPATIBILITY.md)).
Command-line tools ignore these settings; use `curl -x` as in step 4, or
set `https_proxy=http://127.0.0.1:3128`.

### If something fails

Each Mac's log is `~/.local/state/cuttle/cuttle.log`, with one decision
line per request.

| What you see | What to do |
| --- | --- |
| curl reports `502`, `503`, or `504`, and the laptop's `cuttle status` shows `gateway` `down` with a `last error` | The laptop cannot reach `10.8.0.6:3128`. Check the private link, the homelab Mac's firewall, and that the homelab Mac lists `10.8.0.6:3128  bound`. After a failure, requests get `503` at once for 5 s. |
| The homelab Mac logs `rejected source` | Add the address after `source=` to `sources` as `<address>/32`, and run `cuttle reload` there. |
| The homelab Mac's line has `rule=port` | Add the service's port to `ports` under `[proxy.remote]`, such as `ports = [80, 443, 8080]`, and run `cuttle reload` there. |
| The homelab Mac's line has `rule=remote-default` | The name or address is outside its `lab` rule; add it there. |
| The homelab Mac's line has `outcome=dns_error` | The homelab Mac cannot look the name up; check its DNS. |

### Another HTTP proxy as the upstream

An upstream can also be an HTTP proxy that is already there, such as
one that a network provides, instead of a second cuttle. Nothing is
needed on its side: declare it with `disclosure = "none"`, so that
requests reach it without disclosing an intermediary, and send a rule
to it. Upstreams are plain HTTP proxies without authentication.

```toml
[[upstream]]
name = "proxy"
address = "proxy.example.net:8080"   # the proxy's host and port
disclosure = "none"                  # disclose no intermediary to a third-party proxy

[[rule]]
name = "via-proxy"
domains = ["example.org"]
action = "upstream:proxy"
```

A gateway instance can send its rules to such a proxy as well;
[design 0003 D13](design/0003-upstream-chaining-and-exposure.md#d13-edge-gateway-and-egress-deployment)
gives that chain.

## Quick start 2: Remote Desktop with Windows App

Windows App on the laptop reaches a Windows PC in the homelab through
the chain of Quick start 1. The homelab Mac's cuttle serves as the RD
Gateway: Windows App sends its gateway connection to the laptop's
proxy, the laptop's `lab` rule passes it to the homelab Mac, and that
Mac's RD Gateway connects to the PC. Neither Mac looks the gateway name
up, so it needs no DNS or hosts entry. Device check RD3 confirmed this
setup with Windows App 11.4.5
([compatibility matrix](COMPATIBILITY.md#rd3-windows-app-end-to-end)).

```text
Windows App on the laptop, "Use HTTP proxy" on
  |  CONNECT rdg.lab.example:443
  v
edge instance on the laptop, 127.0.0.1:3128: rule "lab" -> upstream "gateway"
  |  private link
  v
gateway instance on the homelab Mac: rule "rdg" -> its own RD Gateway
  |  channel to pc1.lab.example:3389: rule "lab" -> direct
  v
Windows PC pc1.lab.example, Remote Desktop on
```

Before you start: Quick start 1 works, including step 5;
`cuttle version` prints 0.5.1 or later on both Macs; and Remote Desktop
is on in the PC's settings.

### 1. On the homelab Mac: turn on the RD Gateway

Paste this above the `lab` rule in `~/.config/cuttle/config.toml`. The
`rdg` rule must come first, or `lab` would send the gateway name
`direct`:

```toml
[rd_gateway]
names = ["rdg.lab.example"]   # the gateway name that Windows App uses

[[rule]]
name = "rdg"                  # hands the gateway name to the RD Gateway
hosts = ["rdg.lab.example"]
ports = [443]
action = "rd-gateway"
```

Then run `cuttle check` and `cuttle reload`: adding `[rd_gateway]`
needs no restart, and the reload creates the RD Gateway's certificate.
The `lab` rule already sends the PC `direct`, by name or by address,
and `rd_gateway.ports` admits Remote Desktop's port 3389 by default;
`cuttle explain --channel --remote pc1.lab.example:3389` shows
`rule lab (#3)` and `action direct (allow_remote_private)`.

You should see in `cuttle status`:
`rd-gateway  serving through rd-gateway rules, any credentials, 0 sessions`
and `certificate  rdg.lab.example, sha256 …, expires … (824 days)`. To
check the rule order, `cuttle explain --remote rdg.lab.example:443`
should print `rule rdg (#2)` and
`action rd-gateway (this instance's RD Gateway; nothing is dialed)`;
`rule lab` there means that `rdg` is below `lab`: move it up and reload.

### 2. Trust the RD Gateway's certificate on the laptop

```sh
# on the homelab Mac:
cuttle rd-gateway export --out cuttle-rd-gateway.crt
# copy cuttle-rd-gateway.crt to the laptop by any means; it holds no secret
# on the laptop, as the user who runs Windows App:
security add-trusted-cert -r trustRoot -p ssl -k ~/Library/Keychains/login.keychain-db cuttle-rd-gateway.crt
```

You should see: the export prints the certificate's fingerprint, and
macOS asks you to confirm the change to your certificate trust
settings. The certificate is not a CA, so it vouches only for
`rdg.lab.example`.

### 3. On the laptop: check the gateway name's route

```sh
cuttle explain rdg.lab.example:443
```

You should see: `rule lab (#2)` and
`action upstream:gateway -> 10.8.0.6:3128 (disclosure via)`. There is
nothing to edit: the `lab` rule of Quick start 1 already sends every
name under `lab.example` to the homelab Mac. A gateway name outside
`lab.example` needs a rule of its own on the laptop, for that name on
port 443 with `action = "upstream:gateway"`, above any other rule that
matches it.

### 4. In Windows App: the proxy and the gateway

```text
Settings:  Use HTTP proxy       on
Settings, Gateways, +:
  Gateway name                  rdg.lab.example    (no port)
  Credentials                   Use PC Credential
```

"Use HTTP proxy" sends the gateway connection to the Mac's HTTPS proxy,
the laptop's cuttle. Keep the port out of the gateway name: the `rdg`
rule takes port 443 only. The RD Gateway accepts any user name and
password, so the PC's own sign-in serves for it; a credential of its
own, such as `x` and `x`, works as well.

You should see: `rdg.lab.example` in the list of gateways.

### 5. In Windows App: add the PC and connect

```text
+, Add PC, General:
  PC name                       pc1.lab.example    (or 10.20.0.5)
  Gateway                       rdg.lab.example
  Bypass for local addresses    cleared
```

Name the PC as the homelab knows it: Windows App passes the name to
the RD Gateway, and the homelab Mac looks it up. With "Bypass for local
addresses" set, Windows App would connect to the PC directly and never
use the gateway. Then open the PC and sign in with its Windows account.

You should see: the PC's desktop.

### 6. Check that it went through cuttle

While the session is open, run on each Mac:

```sh
cuttle status                 # the RD Gateway at the top; the tunnels before the paths
```

You should see: on the laptop, the tunnel
`rdg.lab.example:443  connect  upstream:gateway`; on the homelab Mac,
`rd-gateway  serving through rd-gateway rules, any credentials, 1 session`
and a tunnel of kind `channel` to `pc1.lab.example:3389`. When the
session ends, the laptop's log gets the line
`kind=connect target=rdg.lab.example:443 rule=lab action=upstream
upstream=gateway`, and the homelab Mac's log gets `rule=rdg
action=rd-gateway` and `kind=channel session=… target=pc1.lab.example:3389
rule=lab action=direct`. For a PC added by its address, the channel's
target is that address, such as `10.20.0.5:3389`.

### If something fails

| What you see | What to do |
| --- | --- |
| Windows App never connects, for example it stays at the credentials prompt | Search the laptop's log for `rdg.lab.example`. No line: turn on "Use HTTP proxy" and check the Mac's "Secure web proxy (HTTPS)" ([Quick start 1, step 5](#5-on-the-laptop-point-your-apps-at-cuttle)). A line for another name or port: type the gateway name exactly as in `rd_gateway.names`, without a port. |
| The laptop's line for `rdg.lab.example:443` has `upstream_status=502`, and the homelab Mac's has `rule=lab action=direct` | The `rdg` rule is below `lab` on the homelab Mac: move it above, run `cuttle reload` there, and check with `cuttle explain --remote rdg.lab.example:443` (step 1). |
| The session freezes after the first screen, and Windows App reconnects every 25 to 90 s | Upgrade cuttle to 0.5.1 or later on both Macs, above all the homelab Mac: `brew upgrade cuttle`, `cuttle check`, `brew services restart cuttle`. |
| Windows App asks whether to trust the certificate | Run the trust command of step 2 on the laptop, as the user who runs Windows App. If the homelab Mac's `cuttle status` says `does not cover`, run `cuttle rd-gateway renew` there and trust the new certificate. |
| "Your user account is not listed in the permission list of the Remote Desktop Gateway" | The homelab Mac refused the PC, and its `kind=channel` line names the rule: name the PC under `lab.example` or by an address in `10.20.0.0/24`, or add it to the `lab` rule. |

The [RD Gateway guide](RD_GATEWAY.md) is the full reference:
[`mstsc` on Windows](RD_GATEWAY.md#mstsc-on-windows), the forward setup
for a client that does not use the laptop's proxy
([Windows App on macOS](RD_GATEWAY.md#windows-app-on-macos),
[edge instance](RD_GATEWAY.md#edge-instance)), one instance for clients
on the homelab LAN itself
([one instance without a chain](RD_GATEWAY.md#one-instance-without-a-chain)),
and [troubleshooting](RD_GATEWAY.md#troubleshooting).
