// Command testsummary runs a go test -json command and summarizes it for
// the Windows CI job of design 0011 D14: it prints each package's result,
// the output of every failed test, and at the end the totals and every
// skipped test with its reason, so that the skip list is part of the log.
//
//	go run ./tools/testsummary go test -short -count=1 -json ./...
//
// It exits 1 when the command fails, a test or package fails, or no test
// ran, and 2 for a usage error; a test that starts and never ends is listed
// too, and its package's failure fails the run. With GITHUB_STEP_SUMMARY
// set, it appends the summary to that file as well.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: testsummary go test -json [flags] [packages]")
		os.Exit(2)
	}
	cmd := exec.Command(os.Args[1], os.Args[2:]...)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		fmt.Fprintln(os.Stderr, "testsummary:", err)
		os.Exit(1)
	}
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "testsummary:", err)
		os.Exit(1)
	}
	s := summarize(out, os.Stdout)
	runErr := cmd.Wait()
	var b strings.Builder
	s.write(&b)
	fmt.Print(b.String())
	if path := os.Getenv("GITHUB_STEP_SUMMARY"); path != "" {
		if err := appendStepSummary(path, b.String()); err != nil {
			fmt.Fprintln(os.Stderr, "testsummary: step summary:", err)
		}
	}
	code := 0
	if runErr != nil {
		fmt.Fprintf(os.Stderr, "testsummary: %s: %v\n", strings.Join(os.Args[1:], " "), runErr)
		code = 1
	}
	if !s.ok() {
		code = 1
	}
	os.Exit(code)
}

// event is one line of go test -json (go doc test2json).
type event struct {
	Action     string
	Package    string
	Test       string
	Output     string
	ImportPath string
}

// skip is one skipped test and the lines it logged.
type skip struct {
	pkg, test, reason string
}

// summary is what summarize found in the stream.
type summary struct {
	passed, failed, skipped int // top-level tests
	failedPkgs              []string
	incomplete              []string // tests that started and never ended
	skips                   []skip   // every skipped test and subtest
	noTests                 bool     // no test passed, failed, or skipped
}

// ok reports whether the run passed. A test without a result fails its
// package, which counts here.
func (s summary) ok() bool {
	return s.failed == 0 && len(s.failedPkgs) == 0 && !s.noTests
}

// summarize reads go test -json events from r. It writes the package
// results, build output, and the output of each failed test to w as they
// arrive.
func summarize(r io.Reader, w io.Writer) summary {
	var s summary
	logs := map[string][]string{} // output per test until its result
	running := map[string]bool{}  // tests that started and have no result
	key := func(e event) string { return e.Package + " " + e.Test }
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	for sc.Scan() {
		line := sc.Bytes()
		var e event
		if err := json.Unmarshal(line, &e); err != nil || e.Action == "" {
			fmt.Fprintf(w, "%s\n", line)
			continue
		}
		switch e.Action {
		case "build-output":
			fmt.Fprint(w, e.Output)
		case "run":
			running[key(e)] = true
		case "output":
			if e.Test == "" {
				fmt.Fprint(w, e.Output)
			} else {
				logs[key(e)] = append(logs[key(e)], e.Output)
			}
		case "pass", "skip", "fail":
			if e.Test == "" {
				if e.Action == "fail" {
					s.failedPkgs = append(s.failedPkgs, e.Package)
				}
				continue
			}
			top := !strings.Contains(e.Test, "/")
			switch e.Action {
			case "pass":
				if top {
					s.passed++
				}
			case "skip":
				if top {
					s.skipped++
				}
				s.skips = append(s.skips, skip{e.Package, e.Test, reason(logs[key(e)])})
			case "fail":
				if top {
					s.failed++
				}
				fmt.Fprintf(w, "--- FAIL: %s %s\n%s", e.Package, e.Test, strings.Join(logs[key(e)], ""))
			}
			delete(logs, key(e))
			delete(running, key(e))
		}
	}
	if err := sc.Err(); err != nil {
		fmt.Fprintln(w, "testsummary: reading the test output:", err)
		s.failedPkgs = append(s.failedPkgs, "(unreadable output)")
	}
	for k := range running {
		s.incomplete = append(s.incomplete, k)
	}
	sort.Strings(s.incomplete)
	for _, k := range s.incomplete {
		fmt.Fprintf(w, "--- NO RESULT: %s\n%s", k, strings.Join(logs[k], ""))
	}
	s.noTests = s.passed+s.failed+s.skipped == 0
	return s
}

// reason returns what a skipped test logged, without go test's own
// "=== RUN" and "--- SKIP" lines, as one line.
func reason(lines []string) string {
	var parts []string
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "=== ") || strings.HasPrefix(t, "--- SKIP") {
			continue
		}
		parts = append(parts, t)
	}
	if len(parts) == 0 {
		return "(no reason given)"
	}
	return strings.Join(parts, " / ")
}

// write prints the totals, the failures, and the skip list.
func (s summary) write(w io.Writer) {
	fmt.Fprintf(w, "\ngo test on %s/%s: %d passed, %d failed, %d skipped (top-level tests)\n",
		runtime.GOOS, runtime.GOARCH, s.passed, s.failed, s.skipped)
	for _, p := range s.failedPkgs {
		fmt.Fprintf(w, "FAIL package %s\n", p)
	}
	for _, k := range s.incomplete {
		fmt.Fprintf(w, "NO RESULT %s\n", k)
	}
	if s.noTests {
		fmt.Fprintln(w, "FAIL no test ran")
	}
	fmt.Fprintf(w, "\nSkipped tests and subtests (%d):\n", len(s.skips))
	for _, k := range s.skips {
		fmt.Fprintf(w, "SKIP %s %s: %s\n", strings.TrimPrefix(k.pkg, "github.com/neutrospec/cuttle/"), k.test, k.reason)
	}
}

// appendStepSummary appends text to the job summary file as a code block.
func appendStepSummary(path, text string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(f, "```text\n%s```\n", strings.TrimLeft(text, "\n")); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
