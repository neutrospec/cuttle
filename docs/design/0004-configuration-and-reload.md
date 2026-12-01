# 0004 — Configuration and reload

**Status** — Proposed (TASK-0001, 2026-11-25; revised in iterations 2
and 3).

## Context

Operators edit routing rules by hand and, from M2, as TOML text in the
admin settings page. Both paths must produce the same validated
configuration, and a change must apply without dropping existing tunnels.
This record defines the file format, the source of truth, the schema,
validation, the starter file, reload, and the atomic write procedure.

## Decisions

### D1. File and format

- Path: `$XDG_CONFIG_HOME/cuttle/config.toml`, by default
  `~/.config/cuttle/config.toml` ([0006 D1][d6-1]). Every command accepts
  `--config PATH` to override it.
- Format: TOML 1.0, parsed with `github.com/BurntSushi/toml` v1. The
  orchestrator approved this dependency in iteration 2.
- Durations are Go duration strings such as `"10s"`. The file is limited to
  256 KiB.

Why TOML and this library:

- Operators annotate rule groups, so the format needs comments. JSON has
  none.
- The library is pure Go under the MIT licence, reports line numbers in
  parse errors, and exposes undecoded keys, so cuttle can reject unknown
  keys and typos. The implementer records `go mod graph` in the first T0
  evidence to show what it adds.
- The text editor of the settings page writes the operator's text as
  written ([0005 D10][d5-10]), so comments and order survive its edits.
  The admin forms write the canonical form of [0009 D6][d9-6]: fixed
  order and formatting with generated comments, which replace comments
  written by hand (amended by TASK-0018).
- YAML brings a larger dependency and implicit typing. A custom line format
  needs its own parser, error reporting, and documentation.

### D2. Source of truth

The configuration file is the only source of truth. SQLite holds statistics
only.

- The proxy must run before any admin UI exists (M1) and with the admin
  listener disabled.
- Hand edits, dotfile repositories, diffs, and offline `cuttle check` work
  on a file.
- The statistics database is state that may be deleted
  ([0005 D3][d5-3]); deleting it must not lose routing.
- One writer procedure (D7) serves the CLI and the UI, and nothing has to
  keep two stores in step.

cuttle does not watch the file. A change applies on reload (D6).

### D3. Schema

Unknown keys are errors. "Restart" marks keys that apply only at the next
start. M1 validates `[admin]` and `[stats]` but serves no admin UI and
writes no statistics until M2.

Top level:

| Key | Type | Default | Applies | Meaning |
| --- | --- | --- | --- | --- |
| `name` | string | required | reload | Instance pseudonym for `Via` and logs, `^[a-z][a-z0-9-]{0,62}$` ([0003 D2][d3-2]) |

`[proxy]`:

| Key | Type | Default | Applies | Meaning |
| --- | --- | --- | --- | --- |
| `listen` | array of `IP:port` | `["127.0.0.1:3128"]` | restart | Proxy listeners ([0003 D9][d3-9]) |
| `default` | action | required | reload | Action for local clients when no rule matches |
| `connect_timeout` | duration | `"10s"` | reload | Direct name lookup and TCP connect together, across all addresses and interfaces, 100 ms–10 min |
| `response_timeout` | duration | `"60s"` | reload | Direct plain-HTTP response head, 100 ms–10 min |
| `idle_timeout` | duration | `"1h"` | reload | Tunnel idle limit; `"0s"` disables |
| `max_connections` | integer | `1024` | reload | Client connection cap, 16–65536 |
| `interfaces` | array of interface names | `[]` | reload | Default interface list for `direct` routes, in priority order; `[]` follows system routing ([0008 D6][d8-6]) |
| `interface_attempt_timeout` | duration | `"3s"` | reload | Connect time one interface gets before the next interface of the list is tried, 100 ms–10 min ([0008 D8][d8-8]) |
| `interface_demotion` | duration | `"30s"` | reload | First recheck of an interface that failed while a later one connected: it stays behind the others until a recheck or a connection through it succeeds, and is first rechecked this long after the demotion, 1 s–10 min; `"0s"` disables demotion and ends every demotion ([0008 D9][d8-9], [0012 D7][d12-7], [D9][d12-9]) |
| `interface_recheck_max` | duration | `"5m"` | reload | Longest interval between rechecks of a demoted interface, which doubles from `interface_demotion` after each failed recheck, 1 s–1 h; the larger of the two is the cap ([0012 D9][d12-9]) |

`[proxy.remote]`:

| Key | Type | Default | Applies | Meaning |
| --- | --- | --- | --- | --- |
| `sources` | array of CIDR | `[]` | reload | Allowed remote sources; required for a non-loopback listener |
| `ports` | array of integers | `[80, 443]` | reload | Destination ports open to remote clients ([0003 D10][d3-10]) |
| `default` | action | `"block"` | reload | Action for remote clients when no rule matches |
| `allow_direct` | boolean | `false` | reload | Allow `direct` for remote clients |
| `max_connections_per_source` | integer | `128` | reload | Per-source cap, 1–65536 |

Local clients have no port policy.

`[[interface]]`, zero or more ([0008 D2][d8-2]):

| Key | Type | Default | Applies | Meaning |
| --- | --- | --- | --- | --- |
| `name` | string | required | reload | `^[a-z][a-z0-9-]{0,31}$`, unique; `other` and `new` are reserved |
| `mac` | string | none | reload | EUI-48 hardware address; at least one of `mac` and `device` |
| `device` | string | none | reload | BSD name such as `en0` |
| `kind` | string | none | reload | Guard: `wired`, `wifi`, or `cellular` |
| `note` | string | none | reload | One line for the operator, at most 120 characters ([0009 D6][d9-6]) |

`[[upstream]]`, zero or more:

| Key | Type | Default | Applies | Meaning |
| --- | --- | --- | --- | --- |
| `name` | string | required | reload | `^[a-z][a-z0-9-]{0,31}$`, unique; `new` is reserved |
| `address` | `host:port` | required | reload | Plain-HTTP proxy address |
| `disclosure` | string | required | reload | `via` for another cuttle instance; `none` for an egress proxy or any proxy that must not see an intermediary ([0003 D1][d3-1]) |
| `connect_timeout` | duration | `"10s"` | reload | Lookup and TCP connect, across all addresses and interfaces, 100 ms–10 min |
| `response_timeout` | duration | `"60s"` | reload | Response head for `CONNECT` and plain HTTP, 100 ms–10 min |
| `unreachable_hold` | duration | `"5s"` | reload | Fail fast after a connect failure, 100 ms–5 min; `"0s"` disables ([0003 D8][d3-8]) |
| `interfaces` | array of interface names | none | reload | Interface list for dials to this upstream's public addresses, and to its private ones under `bind_private`; unset follows system routing ([0008 D11][d8-11]) |
| `bind_private` | boolean | `false` | reload | With the upstream's own `interfaces`: its private addresses that only a default route covers, or no route does, are bound to the list like public addresses ([0012 D2][d12-2]) |
| `failover_private` | boolean | `false` | reload | With `bind_private = true`: a private address whose specific route goes through a listed interface is bound to that interface first, then to the rest of the list ([0012 D3][d12-3]) |
| `note` | string | none | reload | One line for the operator, at most 120 characters ([0009 D6][d9-6]) |

`[[rule]]`, zero or more, evaluated in file order:

| Key | Type | Default | Meaning |
| --- | --- | --- | --- |
| `name` | string | `rule-<n>` (1-based) | Shown in logs, statistics, and errors; `^[a-z0-9][a-z0-9._-]{0,63}$`, unique; `new` is reserved |
| `hosts` | array of names | `[]` | Exact names ([0002 D4][d2-4]) |
| `domains` | array of names | `[]` | Names and their subdomains |
| `cidrs` | array of CIDR | `[]` | IP-literal targets |
| `resolved_cidrs` | array of CIDR | `[]` | Address condition: names whose looked-up addresses fall inside, and IP-literal targets inside; a name that reaches it is looked up once ([0010 D2][d10-2]) |
| `ports` | array of integers | `[]` | Port condition; empty means any port |
| `action` | action | required | `direct`, `block`, `upstream:<name>`, or `rd-gateway`, which hands `CONNECT` tunnels and forwards' connections to this instance's RD Gateway and needs `[rd_gateway]` ([0013 D3][d13-3]) |
| `allow_loopback` | boolean | `false` | `direct` only: local clients may reach loopback addresses, and names that resolve to this Mac's own addresses ([0003 D11][d3-11]) |
| `allow_private` | boolean | `false` | `direct` only: local clients may reach private addresses that a name resolves to ([0003 D11][d3-11]) |
| `allow_remote_private` | boolean | `false` | `direct` only, with `allow_private`: remote clients whose request this rule decided may reach private addresses, by name and as literals, except those of `proxy.remote.sources` ([0010 D7][d10-7]) |
| `interfaces` | array of interface names | none | `direct` only: this rule's interface list, which replaces `proxy.interfaces` ([0008 D6][d8-6]) |
| `bind_private` | boolean | `false` | `direct` only, with the rule's own `interfaces`: the private addresses of the rule's dials that only a default route covers, or no route does, are bound to the rule's interfaces like public addresses, and never dialed unbound ([0010 D6][d10-6]) |
| `failover_private` | boolean | `false` | With `bind_private = true`: a private address whose specific route goes through a listed interface is bound to that interface first, then to the rest of the list; other specific routes keep system routing ([0012 D3][d12-3]) |
| `note` | string | none | One line for the operator, at most 120 characters ([0009 D6][d9-6]) |

All rule keys apply on reload.

`[[forward]]`, zero or more ([0013 D2][d13-2], [D12][d13-12]):

| Key | Type | Default | Applies | Meaning |
| --- | --- | --- | --- | --- |
| `name` | string | required | reload | `^[a-z][a-z0-9-]{0,31}$`, unique; `new` is reserved |
| `listen` | `IP:port` | required | restart | The forward's listener ([0003 D9][d3-9]) |
| `target` | `host:port` | required | reload | The destination, decided as a `CONNECT` to it with kind `forward` |
| `note` | string | none | reload | One line for the operator, at most 120 characters ([0009 D6][d9-6]) |

The canonical form writes the `[[forward]]` tables after the upstreams
and before the rules. `[[forward]]` (added by TASK-0051) is refused as
an unknown key by every binary released before it, so the release notes
of the first version with it say so for operators who downgrade.

`[rd_gateway]`, optional; present means the RD Gateway is on
([0013 D4][d13-4], [D12][d13-12]):

| Key | Type | Default | Applies | Meaning |
| --- | --- | --- | --- | --- |
| `names` | array of DNS names | required | reload | The names clients use for the gateway, at most 16; the certificate's SANs ([0013 D7][d13-7]) |
| `listen` | `IP:port` | none | restart | A listener of its own ([0003 D9][d3-9]) |
| `ports` | array of integers | `[3389]` | reload | Target ports of remote sessions' channels; `[]` refuses every remote channel |
| `keepalive` | duration | `"1m"` | reload | Server keepalive interval in the data state, 100 ms–10 min; `"0s"` turns it off |

The canonical form writes `[rd_gateway]` after `[proxy.remote]`, even
without keys, since its presence turns the RD Gateway on. Like
`[[forward]]`, `[rd_gateway]` (added by TASK-0052) is an unknown key to
every earlier binary.

`resolved_cidrs` (added by TASK-0029), `allow_remote_private` (added by
TASK-0031), and `bind_private` (added by TASK-0034) are refused as
unknown keys by every binary released before them, so the release notes
of the first version with them say so for operators who downgrade, as
for `note`. The same holds for `failover_private` and an upstream's
`bind_private` (added by TASK-0045), which 0.3.0 refuses.

`note` (added by TASK-0018, [0009 D6][d9-6]) is at most 120 characters,
counted as Unicode code points, with no control character (U+0000 to
U+001F and U+007F). It changes no behavior: the admin pages show it, and
no log line, status field, statistic, or validator message repeats it, so a
reload that changes only a note keeps every upstream's transport. A
binary released before it, v0.1.0 included, refuses a file with a note as
an unknown key; the release notes of the first version with `note` say so
for operators who downgrade.

`[admin]` (M2):

| Key | Type | Default | Applies | Meaning |
| --- | --- | --- | --- | --- |
| `listen` | `IP:port` | `"127.0.0.1:3129"` | restart | Loopback literal only; `""` disables the admin UI |

`[stats]` (M2):

| Key | Type | Default | Applies | Meaning |
| --- | --- | --- | --- | --- |
| `retention_days` | integer | `30` | reload | 1–90 ([0005 D3][d5-3]) |
| `max_hosts_per_hour` | integer | `1000` | reload | 100–100000 |

`[log]`:

| Key | Type | Default | Applies | Meaning |
| --- | --- | --- | --- | --- |
| `level` | string | `"info"` | reload | `debug`, `info`, `warn`, or `error`; decisions log at `info` |

### D4. Validation

`cuttle check`, startup, reload, and the settings page run the same
validator. Each message names the key path and, where the parser reports
it, the line.

Errors:

- TOML syntax errors, unknown keys, wrong types, and values out of range.
- A missing `name`, `proxy.default`, rule `action`, or upstream
  `disclosure`, or a `disclosure` other than `via` or `none`.
- Duplicate upstream or rule names, or an action naming an unknown
  upstream. The rule names `default`, `remote-default`, `port`, and
  `remote-direct` are reserved for decisions that no rule made.
- `new` is reserved as a rule, upstream, and interface name: the admin
  UI's page that adds one is `/rules/new`, `/upstreams/new`, or
  `/interfaces/new`, so an entity of that name would have no editor
  ([0009 D7][d9-7]).
- A rule with none of `hosts`, `domains`, `cidrs`, `resolved_cidrs`, or
  `ports`, judged by the entries the lists hold, and any of these keys set
  to an empty list, which would otherwise widen the rule. A catch-all
  belongs in `default`.
- A pattern that is not a lowercase ASCII name in the D3 syntax of
  [0002][d2-3], such as `*.example.com`, `.example.com`, a U-label, or an IP
  address in `hosts` or `domains`. The message suggests the correct field
  or the A-label form.
- An invalid CIDR, or a CIDR with host bits set.
- An IPv4-mapped CIDR, such as `::ffff:10.8.0.1/128` or `::ffff:0:0/96`, in
  `proxy.remote.sources` or a rule's `cidrs` or `resolved_cidrs`. Peers and targets are
  compared in plain IPv4 form, so it would never match. The message
  suggests the IPv4 prefix, such as `10.8.0.1/32`, and an IP address given
  where a CIDR belongs gets the same plain form in its suggestion.
- `allow_loopback` or `allow_private` on a rule whose action is not
  `direct`.
- `allow_remote_private` on a rule whose action is not `direct`, on a
  rule without `allow_private`, or on a rule whose only condition is
  `ports`; and, on a rule with it, a `cidrs` or `resolved_cidrs` prefix
  that is a catch-all by address: wider than `/8` for IPv4 or `/7` for
  IPv6, or overlapping the NAT64 prefix `64:ff9b::/96` with an embedded
  IPv4 width, its length minus 96, below 8 ([0010 D7][d10-7]).
- `bind_private` on a rule whose action is not `direct`, or on a rule
  without its own `interfaces` ([0010 D11][d10-11]); `bind_private =
  true` on an upstream without its own `interfaces`: `needs this
  upstream's own interfaces`.
- `failover_private = true` on a rule or an upstream without
  `bind_private = true` in the same table: `needs bind_private = true`;
  or, where `bind_private = true` has an error of its own, as on a rule
  whose action is not `direct`, `needs a valid bind_private; fix its
  error first` ([0012 D11][d12-11]). `failover_private = false` is
  accepted anywhere the key may appear.
- A `note` longer than 120 characters or with a control character; the
  message does not repeat the note.
- The exposure errors of [0003 D9][d3-9] and [D10][d3-10].
- An upstream address equal to a listener ([0003 D1][d3-1]): a proxy
  listener, a forward's, or the RD Gateway's ([0013 D12][d13-12]).
- An `admin.listen` that is not a loopback literal, or whose effective
  value, the default `127.0.0.1:3129` included, equals a proxy listener.
- The forward errors of [0013 D12][d13-12]: a `[[forward]]` without
  `name`, `listen`, or `target`; a duplicate or reserved name; a `listen`
  that is a host name, a wildcard, without a port, or equal to a proxy,
  admin, or other forward listener; a non-loopback `listen` without
  `proxy.remote.sources`; a `target` that is not `host:port` in the
  [0002 D3][d2-3] syntax; and a `target` whose IP literal, or
  `localhost`, and port equal a forward listener, which would loop; a
  forward's `listen` equal to `rd_gateway.listen` is refused too.
- The `[rd_gateway]` errors of [0013 D12][d13-12]: `names` missing,
  empty, longer than 16 entries, with a duplicate, or with an entry that
  is not a name in the [0002 D3][d2-3] syntax, an IP literal included;
  `listen` under the forward's listener rules; a port outside 1–65535 in
  `ports`; `keepalive` outside its range.
- A rule `action = "rd-gateway"` without `[rd_gateway]`, and
  `proxy.default` or `proxy.remote.default` set to `rd-gateway`, which
  only rules take; on an `rd-gateway` rule, the keys that require
  `direct` get their messages above ([0013 D12][d13-12]).
- The interface errors of [0008 D6][d8-6]: an `[[interface]]` without
  `mac` and `device`, an invalid `mac`, `device`, or `kind`, a duplicate
  definition name, `mac`, or `device`, the name `other`, a list naming an
  unknown or repeated interface, an empty `interfaces` list in a rule or an
  upstream, `interfaces` on a rule whose action is not `direct`, and the
  interface timeouts out of range, `proxy.interface_recheck_max` outside
  1 s–1 h among them ([0012 D11][d12-11]). No message about an
  `[[interface]]` key
  or an `interfaces` list repeats the value it is about. A TOML syntax
  error whose `LastKey` is `interface`, starts with `interface.`, or ends
  with `interfaces` is reported with its position and the fixed text
  `TOML syntax: invalid value; put it in double quotes` instead of the
  parser's message, which would quote part of an unquoted MAC. Every
  other message shows the operator's text as written ([0008 D6][d8-6]).
- On Windows, which has no interface selection, every key that selects
  interfaces, whatever its value: each `[[interface]]` table at
  `interface[N]` (an empty array or another type at `interface`),
  `proxy.interfaces`, a rule's or an upstream's `interfaces`, and a
  rule's or an upstream's `bind_private` and `failover_private`, with
  the one message `is not available on Windows: interface selection
  works only on macOS` and no other check of the key ([0012 D14][d12-14]). `proxy.interface_attempt_timeout`,
  `proxy.interface_demotion`, and `proxy.interface_recheck_max` stay
  valid and have no effect there ([0011 D9][d11-9]).

Upstream addresses need not be distinct; only upstream names must be
unique. Two `[[upstream]]` entries with one address and different
`interfaces` give one proxy two interface lists ([0008 D11][d8-11]).

Warnings, printed by `cuttle check` and the settings page:

- A later rule repeats a pattern of an earlier rule whose port condition
  covers the later rule's ports, because it has no `ports` or a superset.
  That entry of the later rule can never match. For prefixes the check is
  containment, not only equality: a `cidrs` entry inside an earlier
  rule's `cidrs` or `resolved_cidrs` entry, and a `resolved_cidrs` entry
  inside an earlier rule's `resolved_cidrs` entry ([0010 D11][d10-11]).
- A rule after a rule whose only condition is `ports` that cover the later
  rule's ports can never match.
- Within one rule, a `resolved_cidrs` entry equal to or inside another
  entry of the list, and a `cidrs` entry inside a `resolved_cidrs` entry,
  change nothing. These warnings and the repeats above are capped at 20 per
  rule and key, followed by one line `… and N more`.
- On a `direct` rule, a `resolved_cidrs` entry that is entirely
  `unusable`, entirely `private` without `allow_private`, or entirely
  `loopback` without `allow_loopback`, whose names the dial refuses; and in
  any rule a `resolved_cidrs` entry that matches every address of a
  family, such as `0.0.0.0/0` or `::/0`, or holds every NAT64 address,
  such as `64:ff9b::/96` ([0010 D11][d10-11]).
- `proxy.remote.sources` contains `0.0.0.0/0` or `::/0`, which admits every
  address that can reach a non-loopback listener.
- `allow_remote_private` while `proxy.remote.allow_direct` is false, which
  has no effect, so that turning `allow_direct` off always validates;
  and, on a rule with it, a `cidrs` or `resolved_cidrs` prefix that
  contains one of this instance's non-loopback listener addresses, or
  that overlaps `proxy.remote.sources`, compared in the forms that
  classification reads ([0010 D7][d10-7], [D11][d10-11]).
- An upstream that no action uses.
- A forward whose target the rules and default send to `block` for its
  listener's class, local for a loopback listener and remote otherwise,
  decided without a lookup ([0013 D12][d13-12]).
- An entry of `rd_gateway.names` that is `localhost` or has no dot; an
  `[rd_gateway]` without `listen` and without a rule whose action is
  `rd-gateway`, which nothing then reaches; and `proxy.idle_timeout`
  not longer than `rd_gateway.keepalive`, unless either is `"0s"`
  ([0013 D12][d13-12]).
  `cuttle check` also reports, from the files of [0013 D7][d13-7], a
  certificate that does not cover `names`, expires within 30 days, or has
  expired.
- The interface warnings of [0008 D6][d8-6]: a definition with `device`
  and neither `mac` nor `kind`; a rule with `interfaces` and
  `allow_loopback` or `allow_private`, or whose `cidrs` are all loopback or
  private, which with `bind_private` becomes a warning for loopback alone:
  for `allow_loopback`, or for all-non-public `cidrs` that include
  loopback ([0010 D11][d10-11]); an upstream without its own `interfaces` while
  `proxy.interfaces` is set, unless its address is a loopback or private
  literal, which gets system routing either way; an upstream with
  `interfaces` whose address is a loopback literal (`the address is a
  loopback literal, which is always dialed through system routing`), a
  link-local or reserved literal, or a private literal without
  `bind_private` (`the address is a private literal, which is dialed
  through system routing unless bind_private is set`); `bind_private` on
  an upstream whose address is an IP literal outside `private` (`has no
  effect: the address is not a private literal`), with no warning of its
  own for `failover_private` ([0012 D11][d12-11]);
  `proxy.interface_attempt_timeout` at or above `proxy.connect_timeout`;
  and, with a list and demotion on, a `proxy.interface_recheck_max` that
  the file sets below `proxy.interface_demotion` (`is below
  proxy.interface_demotion, which is used as the cap instead`); the
  default cap never gets it.

### D5. Starter configuration

When `cuttle serve` or `cuttle init` finds no configuration file, it
creates the directory with mode 0700 and writes this file with mode 0600
(D7). `<hex>` is 6 random hexadecimal digits. Its interface comments are
marked macOS only, and on Windows it says `this PC` where it says `this
Mac` ([0011 D9][d11-9]).

```toml
# cuttle configuration. Check changes with `cuttle check` and apply them
# with `cuttle reload`. Rules are tried in order; the first match wins.

name = "cuttle-<hex>"  # unique per instance; appears in Via headers

[proxy]
listen = ["127.0.0.1:3128"]
default = "direct"  # direct, block, or upstream:<name>
# Interfaces for direct routes, in priority order (macOS only); list them
# with `cuttle interfaces`. Unset, macOS chooses as for other applications.
# interfaces = ["eth-a", "wifi"]
# An interface that fails goes last until a background recheck reaches
# it, first after interface_demotion and at most every
# interface_recheck_max (macOS only):
# interface_demotion = "30s"
# interface_recheck_max = "5m"

[admin]
listen = "127.0.0.1:3129"  # set a password with `cuttle admin passwd`

# localhost and loopback addresses, on any port. Other names that resolve
# to loopback or to this Mac's own addresses stay refused.
[[rule]]
name = "loopback"
hosts = ["localhost"]
cidrs = ["127.0.0.0/8", "::1/128"]
action = "direct"
allow_loopback = true

# Devices on the home network by name, such as a NAS. Private IP literals
# and this Mac's own address work without a rule; names that resolve to
# private addresses need one.
# [[rule]]
# name = "home-lan"
# domains = ["lan", "local", "home.arpa"]
# action = "direct"
# allow_private = true

# Another cuttle instance as an upstream:
# [[upstream]]
# name = "gateway"
# address = "10.8.0.6:3128"
# disclosure = "via"  # "none" for an egress proxy
#
# [[rule]]
# name = "restricted"
# domains = ["internal.example"]
# action = "upstream:gateway"

# Network interfaces named for proxy.interfaces and rule lists (macOS only):
# [[interface]]
# name = "eth-a"
# mac = "00:00:5e:00:53:0a"  # from `cuttle interfaces`
#
# [[interface]]
# name = "wifi"
# device = "en0"
# kind = "wifi"
```

With the starter default `direct` on a loopback listener, a local client
has the reach it has without a proxy, on any port, with three exceptions
([0003 D11][d3-11]):

- Loopback literals need a rule with `allow_loopback`; the starter
  `loopback` rule provides it.
- Names that resolve to loopback, to this Mac's own addresses, or to
  private addresses need a rule with `allow_loopback` or `allow_private`.
- Unspecified, link-local, multicast, and reserved addresses are always
  refused.

Tests never serve this file unchanged: they replace `proxy.listen` with a
port they chose and set `admin.listen` to `""` or another port they chose
([0007 D4][d7-4]).

### D6. Reload

Triggers: `SIGHUP`, `cuttle reload` through the control socket
([0006 D4][d6-4]), and saving on the settings page
([0005 D10][d5-10]). `SIGHUP` works on macOS only: Windows never
delivers it, so there `cuttle reload` and the settings page reload
([0011 D8](0011-windows-platform.md#d8-stop-request-signals-and-shutdown)).

1. Read and validate the file, and refuse it as startup does when it is
   writable by group or others or owned by another user
   ([0006 D2][d6-2]). On failure, keep the running configuration, log the
   errors, and return them to the caller. `cuttle status` shows them as
   `last_reload_error` until a reload succeeds.
2. Re-read the interface table ([0008 D14][d8-14]) and build a new
   immutable policy snapshot: compiled rules, remote settings, upstream
   table, timeouts, name, interface definitions, and interface lists.
3. Keep the transport and reachability state of each upstream whose
   settings, `address`, `disclosure`, the timeouts, `unreachable_hold`,
   `interfaces`, `bind_private`, `failover_private`, and the `mac`,
   `device`, and `kind` of each definition that list names, are
   unchanged under the same name ([0012 D5][d12-5]). Create new ones
   for the rest, close the idle connections of the replaced transports,
   and create new direct transports for the snapshot
   ([0003 D8][d3-8]).
4. Swap the snapshot pointer atomically. Apply `log.level` and `[stats]`
   settings.
5. Record which restart-only keys, `proxy.listen` and `admin.listen`,
   differ from the values the instance started with, `forward` when
   the set of forward listeners differs, and `rd_gateway.listen` while
   it differs, a removed `[rd_gateway]` with a listener included
   ([0013 D12][d13-12]). `cuttle
   status`, `cuttle reload`, and the settings page list them as
   `restart_required`. A forward listener whose entry the reload removed
   closes each new connection at accept until the next start; a
   forward's `name` and `target` apply to its next connection. Adding or
   removing `[rd_gateway]` turns the RD Gateway on or off at once, its
   certificate pair is loaded again, and its other keys apply to the next
   gateway session or channel; open sessions keep their settings.

In-flight work:

- A request already decided keeps its snapshot. Established tunnels are
  never re-evaluated or closed by a reload, even when the new rules would
  block them; they end normally or on idle timeout.
- The next request on a kept-alive plain-HTTP connection uses the new
  snapshot, and its source is checked again ([0003 D10][d3-10]). Pooled
  outbound connections are reused only within their snapshot's transports
  ([0002 D5][d2-5]), except that an upstream kept in step 3 keeps its
  transport and pool.

### D7. Atomic write

`cuttle init`, first start, the settings page, and `cuttle admin passwd`
write files this way:

1. Resolve symbolic links in the target path. All later steps work in the
   resolved target's directory, so a dotfile manager's link stays intact,
   and the temporary file and `.bak` sit beside the link's target, not
   beside the link.
2. If the caller supplies the SHA-256 of the content it started from,
   compare it with the current file and stop with a conflict on mismatch.
   A narrow race remains between this check and the rename; it is accepted
   for a single local user.
3. Create `.<base>.tmp-<random>` in that directory with `O_EXCL` and mode
   0600, write, `fsync`, and close.
4. For the configuration file, write the previous content to `<base>.bak`
   in that directory the same way, then rename it into place.
5. Rename the temporary file over the target, then `fsync` the directory.
6. On any failure before that rename, remove the temporary file and leave
   the target unchanged. When opening or syncing the directory fails after
   the rename, the target already holds the new content: the write counts
   as saved, and the caller logs a warning and reloads (OI-0006 U-R1,
   [0009 D7][d9-7]).

The target always exists, holding the old or the new content.

On Windows ([0011 D6](0011-windows-platform.md#d6-atomic-write-directory-sync-and-log-rotation)), step 3 creates the
temporary file with the protected file DACL of
[0011 D5](0011-windows-platform.md#d5-private-files-and-directories) instead of mode 0600. The renames
of steps 4 and 5 use `MoveFileEx` with `MOVEFILE_REPLACE_EXISTING` and
`MOVEFILE_WRITE_THROUGH`, retried for up to 2 s while they fail with
`ERROR_ACCESS_DENIED` or `ERROR_SHARING_VIOLATION`, and the directory sync
does nothing, because write-through waits for the rename. A renamed file
keeps its own DACL, so the target and `.bak` are private whatever the old
target's DACL was, as they are 0600 whatever its mode was on macOS.

## Acceptance criteria

| ID | Criterion | Check |
| --- | --- | --- |
| K1 | Each D4 error has a sample file that fails with the documented key path and line, and each warning appears in `cuttle check` output with exit status 0. | T0 `TestConfigValidation`, `TestCheckCommand` |
| K2 | With `HOME` and the `XDG_*` variables set to temporary directories, `cuttle init` creates `~/.config/cuttle` (0700) and the D5 file (0600), which passes `cuttle check` and has a `cuttle-<hex>` name. `cuttle serve`, given that file with `proxy.listen` changed to a port the test chose and `admin.listen` set to `""`, serves on that port. A unit test shows that `serve` writes the same starter file when none exists. No test binds 3128 or 3129. | T1 `TestFirstRun`; T0 `TestServeWritesStarter` |
| K3 | A tunnel opened before a reload keeps transferring after it. A request after the reload follows the new rules. | T1 `TestReloadKeepsTunnels` |
| K4 | Reloading an invalid file keeps the previous policy, logs the errors, and returns them through `cuttle reload` with a non-zero exit status. `SIGHUP` behaves the same apart from the return path. | T1 `TestReloadInvalid`, `TestReloadSIGHUP` |
| K5 | Changing `proxy.listen` and reloading leaves the listeners unchanged and lists `proxy.listen` under `restart_required`. | T1 `TestReloadRestartRequired` |
| K6 | Changing an upstream's address and reloading lets an existing tunnel through the old address continue while new requests use the new one. | T1 `TestReloadUpstreamChange` |
| K7 | Atomic write: a concurrent reader never sees partial content; a symlinked configuration keeps its link, gets a new target, and has its temporary file and `.bak` beside the target; `.bak` holds the previous content; a stale SHA-256 leaves the file unchanged. | T0 `TestAtomicWrite` |

## Alternatives considered

- **Configuration in SQLite, edited only through the UI.** It hides the
  configuration from text tools and ties routing to a state file.
- **File watching with `fsnotify`.** It adds a dependency and applies
  half-saved editor states; an explicit reload is predictable.
- **Structured settings forms that rewrite the file.** They would lose
  comments without a comment-preserving TOML encoder. The user first chose
  text editing; on 2026-11-26 the user chose forms that write the canonical
  form of [0009 D6][d9-6], with generated comments and notes in place of
  comments written by hand, beside the text editor.
- **A global destination port list for every client.** It made
  `curl http://localhost:3000` fail and gave local clients less reach than
  no proxy; ports are limited for remote clients only.

[d10-2]: 0010-resolved-address-rules-and-remote-private-reach.md#d2-address-conditions-resolved_cidrs
[d10-6]: 0010-resolved-address-rules-and-remote-private-reach.md#d6-private-addresses-under-an-interface-list-bind_private
[d10-7]: 0010-resolved-address-rules-and-remote-private-reach.md#d7-remote-private-reach-allow_remote_private
[d10-11]: 0010-resolved-address-rules-and-remote-private-reach.md#d11-validation
[d11-9]: 0011-windows-platform.md#d9-interface-selection-unavailable-and-platform-wording
[d12-2]: 0012-private-route-failover-and-rechecks.md#d2-bind_private-on-upstreams
[d12-3]: 0012-private-route-failover-and-rechecks.md#d3-placing-private-addresses-by-their-route-failover_private
[d12-5]: 0012-private-route-failover-and-rechecks.md#d5-upstream-hold-pools-and-reload
[d12-7]: 0012-private-route-failover-and-rechecks.md#d7-demotion-without-expiry-revises-0008-d9
[d12-9]: 0012-private-route-failover-and-rechecks.md#d9-the-recheck-interval
[d12-11]: 0012-private-route-failover-and-rechecks.md#d11-validation
[d12-14]: 0012-private-route-failover-and-rechecks.md#d14-windows
[d2-3]: 0002-proxy-core-and-routing.md#d3-authority-normalization
[d2-4]: 0002-proxy-core-and-routing.md#d4-rules-and-evaluation-order
[d2-5]: 0002-proxy-core-and-routing.md#d5-actions-and-forwarding
[d3-1]: 0003-upstream-chaining-and-exposure.md#d1-upstreams-and-disclosure-modes
[d3-2]: 0003-upstream-chaining-and-exposure.md#d2-via-entries-and-loop-detection
[d3-8]: 0003-upstream-chaining-and-exposure.md#d8-unreachable-upstream-hold
[d3-9]: 0003-upstream-chaining-and-exposure.md#d9-listeners
[d3-10]: 0003-upstream-chaining-and-exposure.md#d10-source-classes-and-remote-policy
[d3-11]: 0003-upstream-chaining-and-exposure.md#d11-destination-address-policy-for-direct-routes
[d5-3]: 0005-statistics-and-admin.md#d3-retention-and-size
[d5-10]: 0005-statistics-and-admin.md#d10-settings
[d6-1]: 0006-packaging-paths-and-lifecycle.md#d1-paths
[d6-2]: 0006-packaging-paths-and-lifecycle.md#d2-permissions
[d6-4]: 0006-packaging-paths-and-lifecycle.md#d4-control-socket
[d7-4]: 0007-test-environment-and-gates.md#d4-instances-chains-and-loops
[d8-2]: 0008-interface-selection.md#d2-interface-definitions
[d8-6]: 0008-interface-selection.md#d6-interface-lists
[d8-8]: 0008-interface-selection.md#d8-failover
[d8-9]: 0008-interface-selection.md#d9-demotion
[d8-11]: 0008-interface-selection.md#d11-upstreams
[d8-14]: 0008-interface-selection.md#d14-reload
[d9-6]: 0009-web-configuration.md#d6-configuration-model-and-canonical-writer
[d13-2]: 0013-rd-gateway-relay.md#d2-the-forward
[d13-3]: 0013-rd-gateway-relay.md#d3-the-rd-gateway-action
[d13-4]: 0013-rd-gateway-relay.md#d4-the-rd-gateway-endpoint
[d13-7]: 0013-rd-gateway-relay.md#d7-certificate
[d13-12]: 0013-rd-gateway-relay.md#d12-configuration-validation-and-reload
[d9-7]: 0009-web-configuration.md#d7-edit-and-save-pipeline
