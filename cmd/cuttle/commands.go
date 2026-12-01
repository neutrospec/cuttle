package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/neutrospec/cuttle/internal/authority"
	"github.com/neutrospec/cuttle/internal/config"
	"github.com/neutrospec/cuttle/internal/netx"
	"github.com/neutrospec/cuttle/internal/paths"
	"github.com/neutrospec/cuttle/internal/policy"
	"github.com/neutrospec/cuttle/internal/rdgw"
	"github.com/neutrospec/cuttle/internal/sysx"
)

// configPath returns --config or the resolved default.
func configPath(flagValue string, lookup env) (string, error) {
	if flagValue != "" {
		return flagValue, nil
	}
	p, err := paths.Resolve(lookup)
	if err != nil {
		return "", err
	}
	return p.Config.Path, nil
}

func cmdInit(p sysx.Platform, args []string, lookup env, stdout, stderr io.Writer) int {
	fl := newFlags("init", stderr)
	cfgFlag := fl.String("config", "", "configuration file `PATH`")
	if fl.Parse(args) != nil || fl.NArg() != 0 {
		return exitUsage
	}
	path, err := configPath(*cfgFlag, lookup)
	if err != nil {
		fmt.Fprintln(stderr, "cuttle:", err)
		return exitFailure
	}
	wrote, err := config.EnsureStarterFor(path, p)
	if wrote && errors.Is(err, config.ErrNotSynced) {
		// The file is in place (OI-0006 Z-R4).
		fmt.Fprintln(stderr, "cuttle: warning: wrote the starter configuration, but", err)
		err = nil
	}
	if err != nil {
		fmt.Fprintln(stderr, "cuttle:", err)
		return exitFailure
	}
	if !wrote {
		fmt.Fprintf(stderr, "cuttle: %s already exists; left unchanged\n", path)
	}
	fmt.Fprintln(stdout, path)
	return exitOK
}

func cmdCheck(p sysx.Platform, args []string, lookup env, stdout, stderr io.Writer) int {
	fl := newFlags("check", stderr)
	cfgFlag := fl.String("config", "", "configuration file `PATH`")
	if fl.Parse(args) != nil || fl.NArg() != 0 {
		return exitUsage
	}
	path, err := configPath(*cfgFlag, lookup)
	if err != nil {
		fmt.Fprintln(stderr, "cuttle:", err)
		return exitFailure
	}
	cfg, report, err := config.LoadFor(path, p)
	if report == nil {
		fmt.Fprintln(stderr, "cuttle:", err)
		return exitFailure
	}
	for _, e := range report.Errors {
		fmt.Fprintln(stdout, "error:", e)
	}
	// The RD Gateway's certificate, read from its files (design 0013 D12).
	if pp, perr := paths.Resolve(lookup); cfg != nil && perr == nil {
		report.Warnings = append(report.Warnings, rdgw.CertificateWarnings(cfg, path, pp.RDGateway.Path, time.Now())...)
	}
	if err := config.CheckFileSecurity(path); err != nil {
		fmt.Fprintln(stdout, "error:", strings.TrimPrefix(err.Error(), config.ErrInsecureFile.Error()+": "))
		report.Errors = append(report.Errors, config.Issue{File: path, Msg: err.Error()})
	}
	for _, w := range report.Warnings {
		fmt.Fprintln(stdout, "warning:", w)
	}
	if len(report.Errors) > 0 {
		fmt.Fprintf(stdout, "%s: %d error(s), %d warning(s)\n", path, len(report.Errors), len(report.Warnings))
		return exitFailure
	}
	fmt.Fprintf(stdout, "%s: ok, %d warning(s)\n", path, len(report.Warnings))
	return exitOK
}

// addrFlags collects the repeatable --address flag of cuttle explain.
type addrFlags []netip.Addr

func (a *addrFlags) String() string { return "" }

func (a *addrFlags) Set(s string) error {
	addr, err := netip.ParseAddr(s)
	if err != nil {
		return fmt.Errorf("%q is not an IP address", s)
	}
	*a = append(*a, addr)
	return nil
}

const explainUsage = "usage: cuttle explain [--config PATH] [--remote] [--address IP]... [--resolve] TARGET\n" +
	"       cuttle explain [--config PATH] [--remote] [--address IP]... [--resolve] --forward NAME\n" +
	"       cuttle explain [--config PATH] [--remote] [--address IP]... [--resolve] --channel HOST:PORT"

// explainNetwork is the Network of cuttle explain --resolve: the system
// resolver, which cuttle serve uses too. Tests replace it, so that they
// use no real DNS (design 0007 D3).
var explainNetwork netx.Network = netx.System{}

// cmdExplain prints how the configuration routes a target, with --forward
// the target of a forward for its listener's class, which --remote
// overrides, or with --channel a host:port as a channel of the RD
// Gateway, with rd_gateway.ports for --remote (design 0013 D13). Where p
// has no interface selection, no list can be in force, so its interfaces
// line is always system routing (design 0011 D9). A route that dials
// nothing, rd-gateway, has no interfaces line.
func cmdExplain(p sysx.Platform, args []string, lookup env, stdout, stderr io.Writer) int {
	fl := newFlags("explain", stderr)
	cfgFlag := fl.String("config", "", "configuration file `PATH`")
	remote := fl.Bool("remote", false, "explain for a remote client")
	var addrs addrFlags
	fl.Var(&addrs, "address", "an address of the target, `IP`, given without DNS; repeatable")
	resolve := fl.Bool("resolve", false, "look the target up once through the system resolver; never connects")
	forward := fl.String("forward", "", "explain the target of the forward named `NAME`")
	channel := fl.Bool("channel", false, "explain HOST:PORT as a channel of the RD Gateway")
	if fl.Parse(args) != nil || (*forward == "") != (fl.NArg() == 1) || fl.NArg() > 1 || (*channel && *forward != "") {
		fmt.Fprintln(stderr, explainUsage)
		return exitUsage
	}
	if len(addrs) > 0 && *resolve {
		fmt.Fprintln(stderr, "cuttle: --address and --resolve exclude each other")
		return exitUsage
	}
	if *forward == "" {
		parse := func(s string) (authority.Authority, error) {
			t, _, err := config.ParseTarget(s)
			return t, err
		}
		if *channel {
			// A channel names a host and a port, as a channel create does.
			parse = func(s string) (authority.Authority, error) {
				if strings.Contains(s, "://") {
					return authority.Authority{}, errors.New("--channel takes HOST:PORT, not a URL")
				}
				return authority.ParseConnect(s)
			}
		}
		t, err := parse(fl.Arg(0))
		if err != nil {
			fmt.Fprintf(stderr, "cuttle: %v\n", err)
			return exitUsage
		}
		// The addresses of a name, given or looked up (design 0010 D9).
		if (len(addrs) > 0 || *resolve) && t.IsIP() {
			fmt.Fprintln(stderr, "cuttle: --address and --resolve apply to a name, not to an IP-literal target")
			return exitUsage
		}
	}
	path, err := configPath(*cfgFlag, lookup)
	if err != nil {
		fmt.Fprintln(stderr, "cuttle:", err)
		return exitFailure
	}
	cfg, report, err := config.LoadFor(path, p)
	if err != nil {
		if report != nil {
			for _, e := range report.Errors {
				fmt.Fprintln(stderr, "error:", e)
			}
		} else {
			fmt.Fprintln(stderr, "cuttle:", err)
		}
		return exitFailure
	}
	src := policy.SourceLocal
	if *remote {
		src = policy.SourceRemote
	}
	if *channel && cfg.RDGateway == nil {
		fmt.Fprintf(stderr, "cuttle: %s has no [rd_gateway], so it has no channels\n", path)
		return exitFailure
	}
	var fwd config.Forward
	if *forward != "" {
		var ok bool
		if fwd, ok = cfg.Forward(*forward); !ok {
			fmt.Fprintf(stderr, "cuttle: %s has no forward named %q\n", path, *forward)
			return exitFailure
		}
		if !*remote {
			src = fwd.Class()
		}
		if t, _, _ := config.ParseTarget(fwd.Target); (len(addrs) > 0 || *resolve) && t.IsIP() {
			fmt.Fprintln(stderr, "cuttle: --address and --resolve apply to a name, not to an IP-literal target")
			return exitUsage
		}
	}
	// The same explanation as the admin's Test a URL (design 0009 D8). The
	// lookup of --resolve goes through the Network that cuttle serve uses,
	// bounded by proxy.connect_timeout (design 0010 D9).
	var e config.Explanation
	switch {
	case *forward != "" && *resolve:
		ctx, cancel := context.WithTimeout(context.Background(), cfg.Proxy.ConnectTimeout)
		defer cancel()
		e, err = config.ExplainForwardLookup(ctx, cfg, fwd, src, explainNetwork.LookupNetIP)
	case *forward != "":
		e, err = config.ExplainForward(cfg, fwd, src, addrs)
	case *channel && *resolve:
		ctx, cancel := context.WithTimeout(context.Background(), cfg.Proxy.ConnectTimeout)
		defer cancel()
		e, err = config.ExplainChannelLookup(ctx, cfg, fl.Arg(0), src, explainNetwork.LookupNetIP)
	case *channel:
		e, err = config.ExplainChannel(cfg, fl.Arg(0), src, addrs)
	case *resolve:
		ctx, cancel := context.WithTimeout(context.Background(), cfg.Proxy.ConnectTimeout)
		defer cancel()
		e, err = config.ExplainLookup(ctx, cfg, fl.Arg(0), src, explainNetwork.LookupNetIP)
	default:
		e, err = config.Explain(cfg, fl.Arg(0), src, addrs)
	}
	if err != nil {
		fmt.Fprintf(stderr, "cuttle: %v\n", err)
		return exitUsage
	}
	// The first column is as wide as "interfaces", also where that line
	// is left out (design 0013 D13).
	w := tabwriter.NewWriter(stdout, len("interfaces")+2, 8, 2, ' ', 0)
	fmt.Fprintf(w, "target\t%s\n", e.TargetText())
	if l := e.LookupText(); l != "" {
		if e.NoMatch {
			l += " (--resolve or --address)"
		}
		fmt.Fprintf(w, "lookup\t%s\n", l)
	}
	fmt.Fprintf(w, "rule\t%s\n", e.RuleText())
	fmt.Fprintf(w, "action\t%s\n", e.ActionText())
	if e.Dials() {
		fmt.Fprintf(w, "interfaces\t%s\n", e.InterfacesText())
	}
	if a := e.AddressText(); a != "" {
		fmt.Fprintf(w, "address\t%s\n", a)
	}
	w.Flush()
	return exitOK
}

func cmdPaths(args []string, lookup env, stdout, stderr io.Writer) int {
	fl := newFlags("paths", stderr)
	asJSON := fl.Bool("json", false, "print JSON")
	if fl.Parse(args) != nil || fl.NArg() != 0 {
		return exitUsage
	}
	p, err := paths.Resolve(lookup)
	if err != nil {
		fmt.Fprintln(stderr, "cuttle:", err)
		return exitFailure
	}
	p = p.WithPresence()
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		enc.Encode(p)
		return exitOK
	}
	w := tabwriter.NewWriter(stdout, 0, 8, 2, ' ', 0)
	for _, it := range p.Items() {
		fmt.Fprintf(w, "%s\t%s\t%s\n", it.Name, it.Path, it.Source)
	}
	w.Flush()
	return exitOK
}
