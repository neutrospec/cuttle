// Command cuttle is an explicit HTTP and HTTPS forward proxy with rule-based
// routing (design 0006 D3).
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/neutrospec/cuttle/internal/sysx"
)

// version is set at build time with -ldflags "-X main.version=...", as the
// Homebrew formula does. A plain go build leaves it at "dev", and init adds
// the VCS revision that the go command recorded, if any.
var version = "dev"

func init() {
	info, _ := debug.ReadBuildInfo() // nil when the binary has none
	version = buildVersion(version, info)
}

// buildVersion returns the version cuttle reports. A version set at link
// time is kept. The default "dev" becomes "dev+<revision>", the first 12
// hex digits of the recorded vcs.revision, with ".dirty" added when the
// checkout had uncommitted changes; without a recorded revision, such as
// in test binaries or a build from a source tarball, it stays "dev".
func buildVersion(v string, info *debug.BuildInfo) string {
	if v != "dev" || info == nil {
		return v
	}
	var rev string
	dirty := false
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if rev == "" {
		return v
	}
	if len(rev) > 12 {
		rev = rev[:12]
	}
	v += "+" + rev
	if dirty {
		v += ".dirty"
	}
	return v
}

// Exit statuses (design 0006 D3).
const (
	exitOK      = 0
	exitFailure = 1
	exitUsage   = 2
)

const usage = `usage: cuttle <command> [flags]

commands:
  serve [--config PATH]                     run the proxy in the foreground
  init [--config PATH]                      write the starter configuration if none exists
  check [--config PATH]                     validate the configuration
  explain [--config PATH] [--remote] [--address IP]... [--resolve] TARGET
                                            show how the configuration routes TARGET
                                            (host:port, http://URL, or https://URL);
                                            --address gives the name's addresses,
                                            --resolve looks it up once
  explain [--config PATH] [--remote] [--address IP]... [--resolve] --forward NAME
                                            show how the configuration routes the
                                            target of forward NAME for its
                                            listener's clients
  explain [--config PATH] [--remote] [--address IP]... [--resolve] --channel HOST:PORT
                                            show how the configuration routes
                                            HOST:PORT as a channel of the RD
                                            Gateway
  paths [--json]                            print resolved paths
  status [--json]                           show the running service's listeners,
                                            upstreams, interfaces, counters, and
                                            tunnels
  interfaces [--json] [--all] [--watch] [--config PATH]
                                            list the system interfaces and how they
                                            match the [[interface]] definitions
  reload                                    ask the running service to reload
                                            its configuration
  stop [--timeout DURATION]                 ask the running service to stop and
                                            wait for it to exit (default 15s)
  admin passwd [--stdin]                    set the admin password; --stdin reads
                                            one line from standard input
  rd-gateway cert [--config PATH] [--json]  show the RD Gateway's certificate
  rd-gateway export [--out FILE]            write the RD Gateway's certificate for
                                            clients to trust, with the install
                                            commands
  rd-gateway renew [--config PATH]          create a new RD Gateway key and
                                            certificate and reload the running
                                            service
  version                                   print the version
`

// usageNoInterfaces pairs each entry of usage that names interfaces with
// its form where the platform has no interface selection: status shows no
// interfaces there, and interfaces is marked macOS only (design 0011 D9,
// OI-0006 AN-R1).
var usageNoInterfaces = []string{
	`  status [--json]                           show the running service's listeners,
                                            upstreams, interfaces, counters, and
                                            tunnels
`, `  status [--json]                           show the running service's listeners,
                                            upstreams, counters, and tunnels
`,
	`  interfaces [--json] [--all] [--watch] [--config PATH]
                                            list the system interfaces and how they
                                            match the [[interface]] definitions
`, `  interfaces [--json] [--all] [--watch] [--config PATH]
                                            macOS only: list the system interfaces
                                            and how they match the [[interface]]
                                            definitions
`,
}

// usageFor returns platform p's command list; the zero Platform is
// sysx.Host(), as everywhere a Platform is taken.
func usageFor(p sysx.Platform) string {
	if p.OrHost().InterfaceSelection {
		return usage
	}
	return strings.NewReplacer(usageNoInterfaces...).Replace(usage)
}

func main() {
	os.Exit(run(os.Args[1:], os.LookupEnv, os.Stdout, os.Stderr))
}

// env looks up environment variables; it is os.LookupEnv outside tests.
type env func(string) (string, bool)

func run(args []string, lookup env, stdout, stderr io.Writer) int {
	return runFor(sysx.Host(), args, lookup, stdout, stderr)
}

// runFor is run with platform p's validation, starter file, and interface
// commands (design 0011 D9), so that tests on macOS run the Windows forms;
// the operating-system calls stay the host's. The zero Platform is
// sysx.Host().
func runFor(p sysx.Platform, args []string, lookup env, stdout, stderr io.Writer) int {
	p = p.OrHost()
	if len(args) == 0 {
		fmt.Fprint(stderr, usageFor(p))
		return exitUsage
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "serve":
		return cmdServe(p, rest, lookup, stdout, stderr)
	case "init":
		return cmdInit(p, rest, lookup, stdout, stderr)
	case "check":
		return cmdCheck(p, rest, lookup, stdout, stderr)
	case "explain":
		return cmdExplain(p, rest, lookup, stdout, stderr)
	case "paths":
		return cmdPaths(rest, lookup, stdout, stderr)
	case "status":
		return cmdStatus(rest, lookup, stdout, stderr)
	case "reload":
		return cmdReload(rest, lookup, stdout, stderr)
	case "stop":
		return cmdStop(rest, lookup, stdout, stderr)
	case "interfaces":
		return cmdInterfaces(p, rest, lookup, stdout, stderr)
	case "version", "--version", "-version":
		if len(rest) != 0 {
			fmt.Fprint(stderr, usageFor(p))
			return exitUsage
		}
		fmt.Fprintf(stdout, "cuttle %s (%s)\n", version, runtime.Version())
		return exitOK
	case "admin":
		return cmdAdmin(rest, lookup, os.Stdin, stdout, stderr)
	case "rd-gateway":
		return cmdRDGateway(p, rest, lookup, stdout, stderr)
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usageFor(p))
		return exitOK
	}
	fmt.Fprintf(stderr, "cuttle: unknown command %q\n\n%s", cmd, usageFor(p))
	return exitUsage
}

// newFlags returns a flag set that reports errors to stderr without
// exiting.
func newFlags(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet("cuttle "+name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs
}
