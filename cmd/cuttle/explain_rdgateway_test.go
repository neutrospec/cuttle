package main

import (
	"fmt"
	"strings"
	"testing"
)

// explainGatewayConfig is the gateway instance of design 0013's
// configuration examples, reduced to what explain reads.
const explainGatewayConfig = `name = "cuttle-gateway"

[proxy]
listen = ["127.0.0.1:3128", "10.8.0.6:3128"]
default = "upstream:egress"

[proxy.remote]
sources = ["10.8.0.2/32"]
default = "block"
allow_direct = true

[admin]
listen = ""

[rd_gateway]
names = ["rdg.internal.example"]

[[upstream]]
name = "egress"
address = "proxy.internal.example:8080"
disclosure = "none"

[[rule]]
name = "rdg"
hosts = ["rdg.internal.example"]
ports = [443]
action = "rd-gateway"

[[rule]]
name = "work-pcs"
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
`

// TestExplainRDGateway checks the explain part of RH6 of design 0013:
// cuttle explain prints the rd-gateway and --channel lines of D13; the
// rd-gateway action has no interfaces line and says what it does for a
// plain-HTTP request and for a channel, which it refuses; a remote
// channel meets rd_gateway.ports, a local one has no port policy, and a
// CONNECT to the same target meets proxy.remote.ports; --channel takes
// HOST:PORT only, excludes --forward, and needs [rd_gateway].
func TestExplainRDGateway(t *testing.T) {
	lookup, vars := tempEnv(t)
	path := writeTempConfig(t, vars, explainGatewayConfig)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--remote", "https://rdg.internal.example/"}, `target      rdg.internal.example:443 (connect, remote client)
rule        rdg (#1)
action      rd-gateway (this instance's RD Gateway; nothing is dialed)
`},
		{[]string{"--channel", "--remote", "pc1.internal.example:3389"}, `target      pc1.internal.example:3389 (channel, remote client)
rule        work-pcs (#2)
action      direct (allow_remote_private)
interfaces  system routing
address     checked after resolution; allows public and private addresses
`},
		{[]string{"rdg.internal.example:443"}, `target      rdg.internal.example:443 (connect, local client)
rule        rdg (#1)
action      rd-gateway (this instance's RD Gateway; nothing is dialed)
`},
		{[]string{"http://rdg.internal.example:443/"}, `target      rdg.internal.example:443 (http, local client)
rule        rdg (#1)
action      rd-gateway (400: the RD Gateway takes only CONNECT tunnels)
`},
		{[]string{"--channel", "rdg.internal.example:443"}, `target      rdg.internal.example:443 (channel, local client)
rule        rdg (#1)
action      rd-gateway (refused with 0x800759DA: a channel would loop into this RD Gateway)
`},
		{[]string{"--channel", "--remote", "pc1.internal.example:3390"}, `target      pc1.internal.example:3390 (channel, remote client)
rule        port (port 3390 is not in rd_gateway.ports)
action      block (403)
interfaces  system routing
`},
		{[]string{"--channel", "pc1.internal.example:22"}, `target      pc1.internal.example:22 (channel, local client)
rule        restricted (#3)
action      upstream:egress -> proxy.internal.example:8080 (disclosure none)
interfaces  system routing
`},
		{[]string{"--remote", "pc1.internal.example:3389"}, `target      pc1.internal.example:3389 (connect, remote client)
rule        port (port 3389 is not in proxy.remote.ports)
action      block (403)
interfaces  system routing
`},
		{[]string{"--channel", "--remote", "--address", "10.20.0.5", "pc1.internal.example:3389"}, `target      pc1.internal.example:3389 (channel, remote client)
lookup      given: 10.20.0.5
rule        work-pcs (#2)
action      direct (allow_remote_private)
interfaces  system routing
address     dial 10.20.0.5: allowed, private address
`},
	} {
		code, out, errOut := runCLI(lookup, append([]string{"explain"}, c.args...)...)
		if code != exitOK || out != c.want {
			t.Errorf("explain %v: exit %d\n%s%s\nwant\n%s", c.args, code, out, errOut, c.want)
		}
	}
	for _, args := range [][]string{
		{"explain", "--channel", "https://pc1.internal.example/"},
		{"explain", "--channel", "--forward", "rdg"},
		{"explain", "--channel"},
	} {
		if code, out, errOut := runCLI(lookup, args...); code != exitUsage || out != "" || errOut == "" {
			t.Errorf("%v: exit %d %q %q", args, code, out, errOut)
		}
	}
	// Without [rd_gateway] there are no channels.
	off := strings.Replace(explainGatewayConfig, "[rd_gateway]\nnames = [\"rdg.internal.example\"]\n", "", 1)
	path = writeTempConfig(t, vars, strings.Replace(off, "action = \"rd-gateway\"", "action = \"block\"", 1))
	code, out, errOut := runCLI(lookup, "explain", "--channel", "pc1.internal.example:3389")
	if code != exitFailure || out != "" || errOut != fmt.Sprintf("cuttle: %s has no [rd_gateway], so it has no channels\n", path) {
		t.Errorf("no [rd_gateway]: exit %d %q %q", code, out, errOut)
	}
}
