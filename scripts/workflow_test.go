package scripts

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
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
