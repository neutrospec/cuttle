package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/neutrospec/cuttle/internal/config"
	"github.com/neutrospec/cuttle/internal/control"
	"github.com/neutrospec/cuttle/internal/paths"
	"github.com/neutrospec/cuttle/internal/rdgw"
	"github.com/neutrospec/cuttle/internal/sysx"
)

const rdGatewayUsage = "usage: cuttle rd-gateway cert [--config PATH] [--json]\n" +
	"       cuttle rd-gateway export [--out FILE]\n" +
	"       cuttle rd-gateway renew [--config PATH]"

// exportName is the file name that the trust commands name by default.
const exportName = "cuttle-rd-gateway.crt"

// cmdRDGateway runs cuttle rd-gateway cert, export, and renew (design 0013
// D7, Interfaces).
func cmdRDGateway(p sysx.Platform, args []string, lookup env, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, rdGatewayUsage)
		return exitUsage
	}
	switch args[0] {
	case "cert":
		return cmdRDGatewayCert(p, args[1:], lookup, stdout, stderr)
	case "export":
		return cmdRDGatewayExport(args[1:], lookup, stdout, stderr)
	case "renew":
		return cmdRDGatewayRenew(p, args[1:], lookup, stdout, stderr)
	}
	fmt.Fprintln(stderr, rdGatewayUsage)
	return exitUsage
}

// readLeaf reads the certificate file of the store in dir and returns its
// first certificate, the leaf.
func readLeaf(dir string) (*x509.Certificate, error) {
	s := &rdgw.CertStore{Dir: dir}
	data, err := os.ReadFile(s.CertPath())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("no RD Gateway certificate in %s; cuttle serve creates one when [rd_gateway] is configured, or run cuttle rd-gateway renew", dir)
	}
	if err != nil {
		return nil, err
	}
	for {
		var b *pem.Block
		b, data = pem.Decode(data)
		if b == nil {
			return nil, fmt.Errorf("%s holds no certificate", s.CertPath())
		}
		if b.Type == "CERTIFICATE" {
			leaf, err := x509.ParseCertificate(b.Bytes)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", s.CertPath(), err)
			}
			return leaf, nil
		}
	}
}

// configuredNames returns rd_gateway.names of the configuration at path,
// or nil when it cannot be read or has no [rd_gateway].
func configuredNames(p sysx.Platform, path string) []string {
	cfg, _, err := config.LoadFor(path, p)
	if err != nil || cfg.RDGateway == nil {
		return nil
	}
	return cfg.RDGateway.Names
}

// certJSON is the output of cuttle rd-gateway cert --json.
type certJSON struct {
	Path string `json:"path"`
	control.RDGatewayCertificate
	// Expiry is "", "expires soon", or "expired" (design 0013 D7).
	Expiry string `json:"expiry"`
}

func cmdRDGatewayCert(p sysx.Platform, args []string, lookup env, stdout, stderr io.Writer) int {
	fl := newFlags("rd-gateway cert", stderr)
	cfgFlag := fl.String("config", "", "configuration file `PATH`, whose rd_gateway.names the certificate must cover")
	asJSON := fl.Bool("json", false, "print JSON")
	if fl.Parse(args) != nil || fl.NArg() != 0 {
		fmt.Fprintln(stderr, rdGatewayUsage)
		return exitUsage
	}
	pp, err := paths.Resolve(lookup)
	if err != nil {
		fmt.Fprintln(stderr, "cuttle:", err)
		return exitFailure
	}
	leaf, err := readLeaf(pp.RDGateway.Path)
	if err != nil {
		fmt.Fprintln(stderr, "cuttle:", err)
		return exitFailure
	}
	cfgPath := *cfgFlag
	if cfgPath == "" {
		cfgPath = pp.Config.Path
	}
	info := rdgw.Describe(leaf, configuredNames(p, cfgPath))
	out := certJSON{Path: (&rdgw.CertStore{Dir: pp.RDGateway.Path}).CertPath(), RDGatewayCertificate: control.RDGatewayCertificate{
		SHA256: info.SHA256, Names: info.Names, NotBefore: info.NotBefore, NotAfter: info.NotAfter,
		CoversNames: info.CoversNames, Uncovered: info.Uncovered}, Expiry: rdgw.ExpiryState(info.NotAfter, time.Now())}
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		enc.Encode(out)
		return exitOK
	}
	w := tabwriter.NewWriter(stdout, 0, 8, 2, ' ', 0)
	fmt.Fprintf(w, "path\t%s\n", out.Path)
	fmt.Fprintf(w, "names\t%s\n", strings.Join(info.Names, ", "))
	fmt.Fprintf(w, "sha256\t%s\n", rdgw.Fingerprint(info.SHA256))
	fmt.Fprintf(w, "not before\t%s\n", info.NotBefore.Format(time.RFC3339))
	fmt.Fprintf(w, "not after\t%s (%s)\n", info.NotAfter.Format(time.RFC3339), expiryText(info.NotAfter, time.Now()))
	if info.CoversNames {
		fmt.Fprintln(w, "covers names\tyes")
	} else {
		fmt.Fprintf(w, "covers names\tno: %s; run cuttle rd-gateway renew\n", strings.Join(info.Uncovered, ", "))
	}
	w.Flush()
	return exitOK
}

// expiryText says how long a certificate has left: "824 days", "expires
// soon, 12 days", or "expired".
func expiryText(notAfter, now time.Time) string {
	days := int(notAfter.Sub(now).Hours() / 24)
	switch rdgw.ExpiryState(notAfter, now) {
	case "expired":
		return "expired"
	case "expires soon":
		return fmt.Sprintf("expires soon, %d days", days)
	}
	return fmt.Sprintf("%d days", days)
}

func cmdRDGatewayExport(args []string, lookup env, stdout, stderr io.Writer) int {
	fl := newFlags("rd-gateway export", stderr)
	outFlag := fl.String("out", "", "write the certificate to `FILE`, mode 0644, instead of standard output")
	if fl.Parse(args) != nil || fl.NArg() != 0 {
		fmt.Fprintln(stderr, rdGatewayUsage)
		return exitUsage
	}
	pp, err := paths.Resolve(lookup)
	if err != nil {
		fmt.Fprintln(stderr, "cuttle:", err)
		return exitFailure
	}
	leaf, err := readLeaf(pp.RDGateway.Path)
	if err != nil {
		fmt.Fprintln(stderr, "cuttle:", err)
		return exitFailure
	}
	data := rdgw.ExportPEM(leaf)
	file := exportName
	if *outFlag != "" {
		file = *outFlag
		if err := os.WriteFile(file, data, 0o644); err != nil {
			fmt.Fprintln(stderr, "cuttle:", err)
			return exitFailure
		}
		// The certificate is public; the mode is exact whatever the umask.
		if err := os.Chmod(file, 0o644); err != nil {
			fmt.Fprintln(stderr, "cuttle:", err)
			return exitFailure
		}
	} else {
		stdout.Write(data)
	}
	info := rdgw.Describe(leaf, nil)
	fmt.Fprintf(stderr, "cuttle: RD Gateway certificate for %s, sha256 %s\n", strings.Join(info.Names, ", "), rdgw.Fingerprint(info.SHA256))
	fmt.Fprintf(stderr, "Install it once on each client as a trusted root:\n%s", rdgw.InstallCommands(file))
	return exitOK
}

func cmdRDGatewayRenew(p sysx.Platform, args []string, lookup env, stdout, stderr io.Writer) int {
	fl := newFlags("rd-gateway renew", stderr)
	cfgFlag := fl.String("config", "", "configuration file `PATH`")
	if fl.Parse(args) != nil || fl.NArg() != 0 {
		fmt.Fprintln(stderr, rdGatewayUsage)
		return exitUsage
	}
	pp, err := paths.Resolve(lookup)
	if err != nil {
		fmt.Fprintln(stderr, "cuttle:", err)
		return exitFailure
	}
	cfgPath := *cfgFlag
	if cfgPath == "" {
		cfgPath = pp.Config.Path
	}
	cfg, report, err := config.LoadFor(cfgPath, p)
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
	if cfg.RDGateway == nil {
		fmt.Fprintf(stderr, "cuttle: %s has no [rd_gateway]; nothing to renew\n", cfgPath)
		return exitFailure
	}
	// Said before anything changes (design 0013 D7).
	fmt.Fprintln(stderr, "cuttle: renewing replaces the RD Gateway's key and certificate; every client must install the new certificate.")
	fmt.Fprintln(stderr, "cuttle: the running instance then reloads "+cfgPath+" as it is on disk, any edit saved since the last reload included.")
	sysx.Umask077()
	store := &rdgw.CertStore{Dir: pp.RDGateway.Path}
	if err := store.Create(cfg.RDGateway.Names, time.Now(), nil); err != nil {
		fmt.Fprintln(stderr, "cuttle: renew:", err)
		return exitFailure
	}
	leaf, err := readLeaf(pp.RDGateway.Path)
	if err != nil {
		fmt.Fprintln(stderr, "cuttle:", err)
		return exitFailure
	}
	info := rdgw.Describe(leaf, cfg.RDGateway.Names)
	fmt.Fprintf(stdout, "renewed: %s, sha256 %s, not after %s\n", strings.Join(info.Names, ", "), rdgw.Fingerprint(info.SHA256),
		info.NotAfter.Format(time.RFC3339))

	cp, err := controlPaths(lookup)
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), controlTimeout)
		defer cancel()
		var res *control.ReloadResult
		var ok bool
		res, ok, err = control.NewClient(cp.Control.Path).Reload(ctx)
		if err == nil {
			for _, w := range res.Warnings {
				fmt.Fprintln(stdout, "warning:", w)
			}
			if len(res.RestartRequired) > 0 {
				fmt.Fprintf(stdout, "restart required: %s\n", strings.Join(res.RestartRequired, ", "))
			}
			if !ok {
				for _, e := range res.Errors {
					fmt.Fprintln(stderr, "error:", e)
				}
				fmt.Fprintln(stderr, "cuttle: the reload was refused; the running instance keeps the old certificate until the next successful reload")
				return exitFailure
			}
			fmt.Fprintln(stdout, "reloaded; the RD Gateway presents the new certificate from its next handshake")
			fmt.Fprintf(stdout, "export it with cuttle rd-gateway export --out %s\n", exportName)
			return exitOK
		}
	}
	fmt.Fprintf(stderr, "cuttle: no running instance reloaded (%v); the new certificate applies at the next start or reload\n", err)
	fmt.Fprintf(stdout, "export it with cuttle rd-gateway export --out %s\n", exportName)
	return exitOK
}

// certificateWarnings reports, from the files of design 0013 D7, a
// certificate that does not cover rd_gateway.names, expires within 30
// days, or has expired, for cuttle check (D12). A missing certificate is
// no warning: cuttle serve creates one.
func certificateWarnings(cfg *config.Config, cfgPath string, dir string, now time.Time) []config.Issue {
	if cfg.RDGateway == nil {
		return nil
	}
	leaf, err := readLeaf(dir)
	if err != nil {
		if _, statErr := os.Stat((&rdgw.CertStore{Dir: dir}).CertPath()); errors.Is(statErr, fs.ErrNotExist) {
			return nil
		}
		return []config.Issue{{File: cfgPath, Key: "rd_gateway", Msg: "the RD Gateway certificate cannot be read: " + err.Error()}}
	}
	const fix = "; run cuttle rd-gateway renew, then install the new certificate on every client"
	var out []config.Issue
	if missing := rdgw.Uncovered(leaf, cfg.RDGateway.Names); len(missing) > 0 {
		out = append(out, config.Issue{File: cfgPath, Key: "rd_gateway.names",
			Msg: "the RD Gateway certificate does not cover " + strings.Join(missing, ", ") + fix})
	}
	switch rdgw.ExpiryState(leaf.NotAfter, now) {
	case "expired":
		out = append(out, config.Issue{File: cfgPath, Key: "rd_gateway",
			Msg: "the RD Gateway certificate expired on " + leaf.NotAfter.UTC().Format(time.RFC3339) + fix})
	case "expires soon":
		out = append(out, config.Issue{File: cfgPath, Key: "rd_gateway",
			Msg: "the RD Gateway certificate expires on " + leaf.NotAfter.UTC().Format(time.RFC3339) + fix})
	}
	return out
}
