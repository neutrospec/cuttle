package scripts

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// stepScript returns the run script of the step called name in the
// workflow file, without its indentation.
func stepScript(t *testing.T, workflow, name string) string {
	t.Helper()
	b, err := os.ReadFile(workflow)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(b), "\n")
	indent := func(l string) int { return len(l) - len(strings.TrimLeft(l, " ")) }
	start := -1
	for i, l := range lines {
		if strings.TrimSpace(l) == "- name: "+name {
			if start >= 0 {
				t.Fatalf("%s has two steps %q", workflow, name)
			}
			start = i
		}
	}
	if start < 0 {
		t.Fatalf("%s has no step %q", workflow, name)
	}
	step := indent(lines[start])
	var out []string
	for i := start + 1; i < len(lines); i++ {
		l := lines[i]
		if strings.TrimSpace(l) != "" && indent(l) <= step {
			break // the next step
		}
		if strings.TrimSpace(l) != "run: |" {
			continue
		}
		key := indent(l)
		body := -1
		for _, r := range lines[i+1:] {
			if strings.TrimSpace(r) == "" {
				out = append(out, "")
				continue
			}
			if indent(r) <= key {
				break
			}
			if body < 0 {
				body = indent(r)
			}
			out = append(out, r[body:])
		}
		return strings.Join(out, "\n") + "\n"
	}
	t.Fatalf("the step %q has no run script", name)
	return ""
}

// TestReleaseWorkflowInputs runs the "Validate the inputs" step of
// windows-release.yml with bash, as the runner does for shell: bash, for
// each kind of run (design 0011 D13): a tag push starts a release; a
// dispatch must run the workflow of main and builds a tag or main, a
// release only for a tag; everything else fails without an output.
func TestReleaseWorkflowInputs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("not on Windows: the step runs with bash on the Linux runner")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	script := filepath.Join(t.TempDir(), "validate.sh")
	if err := os.WriteFile(script, []byte(stepScript(t, "../.github/workflows/windows-release.yml", "Validate the inputs")), 0o600); err != nil {
		t.Fatal(err)
	}
	push := func(ref string) []string { return []string{"EVENT=push", "RUN_REF=" + ref} }
	dispatch := func(from, ref, dry string) []string {
		return []string{"EVENT=workflow_dispatch", "RUN_REF=" + from, "INPUT_REF=" + ref, "INPUT_DRY_RUN=" + dry}
	}
	for _, c := range []struct {
		name string
		env  []string
		out  string // GITHUB_OUTPUT, or "" for a failure
		err  string // the error annotation of a failure
	}{
		{"a tag push", push("refs/tags/v1.2.3"), "ref=v1.2.3\ncheckout=refs/tags/v1.2.3\nrelease=true\n", ""},
		{"a branch push", push("refs/heads/main"), "", "not a tag push"},
		{"a push of another tag", push("refs/tags/v1.2"), "", "ref must be a tag vX.Y.Z or main"},
		{"a dry run on main", dispatch("refs/heads/main", "main", "true"), "ref=main\ncheckout=refs/heads/main\nrelease=false\n", ""},
		{"a dry run of a tag", dispatch("refs/heads/main", "v1.2.3", "true"), "ref=v1.2.3\ncheckout=refs/tags/v1.2.3\nrelease=false\n", ""},
		{"a release of a tag again", dispatch("refs/heads/main", "v1.2.3", "false"), "ref=v1.2.3\ncheckout=refs/tags/v1.2.3\nrelease=true\n", ""},
		{"a release of main", dispatch("refs/heads/main", "main", "false"), "", "dry_run=false needs a tag"},
		{"a dispatch from another branch", dispatch("refs/heads/side", "v1.2.3", "false"), "", "a dispatch must run the workflow of main"},
		{"a dispatch from a tag", dispatch("refs/tags/v1.2.3", "v1.2.3", "true"), "", "a dispatch must run the workflow of main"},
		{"a ref with a second line", dispatch("refs/heads/main", "v1.2.3\nmain", "true"), "", "ref must be a tag vX.Y.Z or main"},
		{"a full tag ref", dispatch("refs/heads/main", "refs/tags/v1.2.3", "true"), "", "ref must be a tag vX.Y.Z or main"},
		{"a prerelease tag", dispatch("refs/heads/main", "v1.2.3-rc1", "true"), "", "ref must be a tag vX.Y.Z or main"},
		{"no dry_run", dispatch("refs/heads/main", "main", ""), "", "dry_run must be true or false"},
		{"another event", []string{"EVENT=schedule", "RUN_REF=refs/heads/main"}, "", "not a tag push or a dispatch"},
	} {
		t.Run(c.name, func(t *testing.T) {
			output := filepath.Join(t.TempDir(), "output")
			if err := os.WriteFile(output, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(bash, "--noprofile", "--norc", "-eo", "pipefail", script)
			cmd.Env = append([]string{"PATH=/usr/bin:/bin", "GITHUB_OUTPUT=" + output}, c.env...)
			var stdout bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stdout
			err := cmd.Run()
			var ee *exec.ExitError
			if err != nil && !errors.As(err, &ee) {
				t.Fatal(err)
			}
			got, _ := os.ReadFile(output)
			switch {
			case c.out != "" && (err != nil || string(got) != c.out):
				t.Errorf("%v, output %q, want %q; stdout %q", err, got, c.out, stdout.String())
			case c.out == "" && (err == nil || len(got) != 0 || !strings.Contains(stdout.String(), "::error::"+c.err)):
				t.Errorf("%v, output %q; stdout %q, want a failure with %q", err, got, stdout.String(), c.err)
			}
		})
	}
}

// TestWorkflowsReadThePin runs the "Read the pinned Go version" step that
// windows-release.yml and windows-test.yml share with bash, as the runner
// does: tools/release/main.go holds the only pin of the toolchain (design
// 0011 D13, Toolchain), and neither workflow names a Go version itself.
func TestWorkflowsReadThePin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("not on Windows: the step runs with bash on the Linux runner")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	const step = "Read the pinned Go version"
	release := stepScript(t, "../.github/workflows/windows-release.yml", step)
	if test := stepScript(t, "../.github/workflows/windows-test.yml", step); test != release {
		t.Fatalf("the workflows read the pin differently:\n%s\n%s", release, test)
	}
	for _, w := range []string{"windows-release.yml", "windows-test.yml"} {
		b, err := os.ReadFile("../.github/workflows/" + w)
		if err != nil {
			t.Fatal(err)
		}
		if m := regexp.MustCompile(`go-version:.*[0-9]`).Find(b); m != nil {
			t.Errorf("%s names a Go version: %s", w, m)
		}
	}
	src, err := os.ReadFile("../tools/release/main.go")
	if err != nil {
		t.Fatal(err)
	}
	pin := regexp.MustCompile(`pinnedGo = "go([0-9]+\.[0-9]+\.[0-9]+)"`).FindSubmatch(src)
	if pin == nil {
		t.Fatal("tools/release/main.go has no pinnedGo goX.Y.Z")
	}
	for _, c := range []struct {
		name, main string
		out        string // GITHUB_OUTPUT, or "" for a failure
	}{
		{"this checkout's pin", string(src), "version=" + string(pin[1]) + "\n"},
		{"a pin without its patch", strings.Replace(string(src), string(pin[0]), `pinnedGo = "go1.27"`, 1), ""},
		{"no pin", strings.Replace(string(src), string(pin[0]), `pinned = "go`+string(pin[1])+`"`, 1), ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, filepath.Join(dir, "tools", "release", "main.go"), []byte(c.main))
			writeFile(t, filepath.Join(dir, "step.sh"), []byte(release))
			output := filepath.Join(dir, "output")
			writeFile(t, output, nil)
			cmd := exec.Command(bash, "--noprofile", "--norc", "-eo", "pipefail", "step.sh")
			cmd.Dir = dir
			cmd.Env = []string{"PATH=/usr/bin:/bin", "GITHUB_OUTPUT=" + output}
			out, err := cmd.CombinedOutput()
			got, _ := os.ReadFile(output)
			switch {
			case c.out != "" && (err != nil || string(got) != c.out):
				t.Errorf("%v, output %q, want %q; %s", err, got, c.out, out)
			case c.out == "" && (err == nil || len(got) != 0 || !strings.Contains(string(out), "::error::no pinned Go version")):
				t.Errorf("%v, output %q; %s", err, got, out)
			}
		})
	}
	// The Windows tests set up the version that the pin job read.
	b, err := os.ReadFile("../.github/workflows/windows-test.yml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "    needs: pin\n") || !strings.Contains(string(b), "          go-version: ${{ needs.pin.outputs.version }}\n") {
		t.Error("windows-test.yml does not set up the version that its pin job reads")
	}
}
