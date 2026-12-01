# Research notes

Use `NNNN-topic.md` for a focused question about HTTP, TLS, client behavior,
upstream proxies, or operating-system networking. Include the question,
findings, open questions, and primary sources. Record the version, environment,
and commands for observations that depend on a concrete setup. Label inferences
and state what evidence would confirm them.

## Notes

| Note | Topic |
| --- | --- |
| [0001](0001-homebrew-launchd-xdg.md) | Homebrew tap and service, launchd environment, XDG paths, Go SQLite drivers. |
| [0002](0002-proxy-chaining-and-interception.md) | CONNECT and HTTP forwarding through chained and TLS-inspecting proxies, client behavior, exposure risks. |
| [0003](0003-interface-selection.md) | Binding connections to one network interface on macOS, interface state and naming, DNS scope, VPN and local network privacy interactions. |
| [0004](0004-windows-platform.md) | Windows equivalents of every macOS-specific part: interfaces and bound dials, name resolution, paths and ACLs, control socket, signals, background operation, distribution and signing, firewall, clients, tests and CI. |
| [0005](0005-rd-gateway-relay.md) | RD Gateway relay: MS-TSGU HTTP and WebSocket transports, NTLM and PAA authentication, certificates and configuration for `mstsc` and Windows App on macOS, routing of the target, an edge forward to an uplink gateway, and an upstream Microsoft gateway. |
