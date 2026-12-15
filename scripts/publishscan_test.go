package scripts

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// publishPattern matches only the texts that the cases plant.
const publishPattern = "planted-leak-[0-9]+"

// The fixtures' generated identities: the maintainer is the allowed one,
// and the contributor and the forge stand for an outside contributor and
// the merge commits that GitHub makes for a pull request.
const (
	maintainer  = "Example Maintainer <maintainer@example.com>"
	contributor = "Example Contributor <contributor@example.com>"
	forge       = "Example Forge <forge@example.com>"
)

// publishEnv is the fixture of TestPublishScan: a working repository whose
// main holds two commits by the maintainer, tagged v0.1.0 and v0.2.0, and
// a bare remote that serves main and the tags. The scan is a copy of
// publish-scan in a directory without .env, so that it reads only the
// test's pattern and identities.
type publishEnv struct {
	t      *testing.T
	root   string
	script string
	work   string
	remote string
	env    []string
}

func newPublishEnv(t *testing.T) *publishEnv {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("not on Windows: the scan is a POSIX sh script that runs /usr/bin/grep")
	}
	if _, err := os.Stat("/usr/bin/grep"); err != nil {
		t.Skip("/usr/bin/grep is missing")
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	e := &publishEnv{t: t, root: t.TempDir()}
	e.work = filepath.Join(e.root, "work")
	e.remote = filepath.Join(e.root, "remote.git")
	home := filepath.Join(e.root, "home")
	tmp := filepath.Join(e.root, "tmp")
	scripts := filepath.Join(e.root, "checkout", "scripts")
	for _, d := range []string{home, tmp, scripts} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	src, err := os.ReadFile("publish-scan")
	if err != nil {
		t.Fatal(err)
	}
	e.script = filepath.Join(scripts, "publish-scan")
	if err := os.WriteFile(e.script, src, 0o700); err != nil {
		t.Fatal(err)
	}
	e.env = []string{
		"PATH=" + filepath.Dir(git) + ":/usr/bin:/bin",
		"HOME=" + home,
		"TMPDIR=" + tmp,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
	}

	e.run(e.root, "", "", "git", "init", "-q", "-b", "main", e.work)
	e.commit(maintainer, "README.md", "fixture\n", "Start the fixture")
	e.tag(maintainer, "v0.1.0", "HEAD")
	e.commit(maintainer, "docs/notes.md", "notes\n", "Add notes")
	e.tag(maintainer, "v0.2.0", "HEAD")
	e.run(e.root, "", "", "git", "init", "-q", "--bare", "-b", "main", e.remote)
	e.push("main", "v0.1.0", "v0.2.0")
	return e
}

// run runs name in dir with author and committer as Git's identities, or
// none when they are "", and returns its trimmed output.
func (e *publishEnv) run(dir, author, committer, name string, args ...string) string {
	e.t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(append([]string(nil), e.env...),
		"GIT_AUTHOR_DATE=2026-01-02T03:04:05Z", "GIT_COMMITTER_DATE=2026-01-02T03:04:05Z")
	for _, id := range []struct{ role, who string }{{"AUTHOR", author}, {"COMMITTER", committer}} {
		if id.who == "" {
			continue
		}
		n, m, ok := strings.Cut(strings.TrimSuffix(id.who, ">"), " <")
		if !ok {
			e.t.Fatalf("identity %q is not Name <email>", id.who)
		}
		cmd.Env = append(cmd.Env, "GIT_"+id.role+"_NAME="+n, "GIT_"+id.role+"_EMAIL="+m)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		e.t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// git runs git in the working repository as who.
func (e *publishEnv) git(who string, args ...string) string {
	e.t.Helper()
	return e.run(e.work, who, who, "git", args...)
}

// commit writes file and commits it on the current branch as who.
func (e *publishEnv) commit(who, file, content, message string) string {
	e.t.Helper()
	return e.commitAs(who, who, file, content, message)
}

// commitAs writes file and commits it on the current branch with author
// and committer.
func (e *publishEnv) commitAs(author, committer, file, content, message string) string {
	e.t.Helper()
	full := filepath.Join(e.work, filepath.FromSlash(file))
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		e.t.Fatal(err)
	}
	e.git("", "add", "-A")
	e.run(e.work, author, committer, "git", "commit", "-q", "-m", message)
	return e.git("", "rev-parse", "HEAD")
}

// tag makes the annotated tag name at target as who.
func (e *publishEnv) tag(who, name, target string) {
	e.t.Helper()
	e.git(who, "tag", "-a", "-m", "Release "+name, name, target)
}

// push pushes refspecs from the working repository to the remote.
func (e *publishEnv) push(refspecs ...string) {
	e.t.Helper()
	e.git("", append([]string{"push", "-q", e.remote}, refspecs...)...)
}

// pullRequest serves pull request n as GitHub does: refs/pull/n/head is
// the contributor's commit of file on top of main, and refs/pull/n/merge
// the forge's merge of that commit into main. main stays where it was;
// the commits are returned.
func (e *publishEnv) pullRequest(n int, file, content, message string) (head, merge string) {
	e.t.Helper()
	return e.pullRequestBy(n, contributor, contributor, file, content, message)
}

// pullRequestBy is pullRequest with the head commit's author and
// committer.
func (e *publishEnv) pullRequestBy(n int, author, committer, file, content, message string) (head, merge string) {
	e.t.Helper()
	base := e.git("", "rev-parse", "main")
	e.git("", "checkout", "-q", "-b", fmt.Sprintf("contrib-%d", n))
	head = e.commitAs(author, committer, file, content, message)
	merge = e.run(e.work, forge, forge, "git", "commit-tree", head+"^{tree}", "-p", base, "-p", head,
		"-m", fmt.Sprintf("Merge pull request %d", n))
	e.git("", "checkout", "-q", "main")
	e.push(fmt.Sprintf("%s:refs/pull/%d/head", head, n), fmt.Sprintf("%s:refs/pull/%d/merge", merge, n))
	return head, merge
}

type publishResult struct {
	code           int
	stdout, stderr string
}

// scan runs script, or the scan when script is "", on the remote with the
// fixture's pattern and allowed as the identities.
func (e *publishEnv) scan(script, allowed string, args ...string) publishResult {
	e.t.Helper()
	if script == "" {
		script = e.script
	}
	cmd := exec.Command("sh", append(append([]string{script}, args...), e.remote)...)
	cmd.Dir = e.root
	cmd.Env = append(append([]string(nil), e.env...),
		"CUTTLE_PUBLISH_SCAN_PATTERNS="+publishPattern, "CUTTLE_PUBLISH_IDENTITIES="+allowed)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		code = ee.ExitCode()
	case err != nil:
		e.t.Fatal(err)
	}
	return publishResult{code, stdout.String(), stderr.String()}
}

// scratch writes a copy of the scan beside it with old replaced by new,
// and fails when old does not occur exactly once.
func (e *publishEnv) scratch(name, old, new string) string {
	e.t.Helper()
	b, err := os.ReadFile(e.script)
	if err != nil {
		e.t.Fatal(err)
	}
	if n := strings.Count(string(b), old); n != 1 {
		e.t.Fatalf("scratch %s: %q occurs %d times", name, old, n)
	}
	p := filepath.Join(filepath.Dir(e.script), "scratch-"+name)
	if err := os.WriteFile(p, []byte(strings.Replace(string(b), old, new, 1)), 0o700); err != nil {
		e.t.Fatal(err)
	}
	return p
}

// publishOutput is the scan's output without --show: every check at its
// passing value except those in over, and the verdict for code.
func publishOutput(over map[string]string, code int) string {
	var b strings.Builder
	for _, c := range []struct{ label, pass string }{
		{"refs", "ok"}, {"pull refs", "0"}, {"contents", "0"}, {"messages", "0"},
		{"tag messages", "0"}, {"tip tree", "0"}, {"path names", "0"}, {"ref names", "0"},
		{"identity text", "0"}, {"identities", "ok (1)"},
	} {
		v, ok := over[c.label]
		if !ok {
			v = c.pass
		}
		fmt.Fprintf(&b, "%-13s %s\n", c.label, v)
	}
	if code == 0 {
		b.WriteString("publish-scan: pass\n")
	} else {
		b.WriteString("publish-scan: FAIL\n")
	}
	return b.String()
}

// TestPublishScan checks the scan of a remote that serves GitHub's
// pull-request refs (OI-0009): their objects, identities included, are
// matched against the pattern like everything else, and only the ref
// check and the exact-set identity check leave them out, while main, the
// tags, and any other ref are checked as before.
func TestPublishScan(t *testing.T) {
	const pullRefs = "2 (scanned; identities not checked against the allowed set)"
	// A planted author of a pull request's commit, and the identity that a
	// maintainer's commit onto a pull request, such as a branch update,
	// can carry.
	const (
		plantedAuthor     = "Planted-leak-1 Person <planted-leak-2@example.com>"
		plantedMaintainer = "Example Maintainer <planted-leak-3@example.com>"
	)
	contribution := func(e *publishEnv) { e.pullRequest(1, "contrib.txt", "a contribution\n", "Add a contribution") }
	for _, c := range []struct {
		name    string
		setup   func(e *publishEnv)
		allowed string
		code    int
		over    map[string]string
	}{
		{"main and tags", func(*publishEnv) {}, maintainer, 0, nil},
		{"a pull request by an outside contributor", contribution, maintainer, 0,
			map[string]string{"pull refs": pullRefs}},
		{"a match in a pull request's file", func(e *publishEnv) {
			e.pullRequest(1, "contrib.txt", "a planted-leak-1234\n", "Add a contribution")
		}, maintainer, 1, map[string]string{"pull refs": pullRefs, "contents": "1"}},
		{"a match in a pull request's message", func(e *publishEnv) {
			e.pullRequest(1, "contrib.txt", "a contribution\n", "Add planted-leak-5678")
		}, maintainer, 1, map[string]string{"pull refs": pullRefs, "messages": "1"}},
		{"a match in a pull request's path name", func(e *publishEnv) {
			e.pullRequest(1, "planted-leak-9012.txt", "a contribution\n", "Add a contribution")
		}, maintainer, 1, map[string]string{"pull refs": pullRefs, "path names": "1"}},
		{"a match in a pull request's author", func(e *publishEnv) {
			e.pullRequestBy(1, plantedAuthor, contributor, "contrib.txt", "a contribution\n", "Add a contribution")
		}, maintainer, 1, map[string]string{"pull refs": pullRefs, "identity text": "1"}},
		{"a match in a pull request's committer", func(e *publishEnv) {
			e.pullRequestBy(1, contributor, plantedMaintainer, "contrib.txt", "a contribution\n", "Add a contribution")
		}, maintainer, 1, map[string]string{"pull refs": pullRefs, "identity text": "1"}},
		{"a match in the tagger of a tag that only a pull ref reaches", func(e *publishEnv) {
			head, _ := e.pullRequest(1, "contrib.txt", "a contribution\n", "Add a contribution")
			e.tag(plantedMaintainer, "review", head)
			e.push("review:refs/pull/2/head")
		}, maintainer, 1, map[string]string{"pull refs": "3 (scanned; identities not checked against the allowed set)",
			"identity text": "1"}},
		{"an allowed identity that matches the pattern", func(e *publishEnv) {
			e.commit(plantedAuthor, "docs/more.md", "more\n", "Add more notes")
			e.push("main")
		}, maintainer + "; " + plantedAuthor, 0, map[string]string{"identities": "ok (2)"}},
		{"an outside identity on main", func(e *publishEnv) {
			e.commit(contributor, "docs/more.md", "more\n", "Add more notes")
			e.push("main")
		}, maintainer, 1, map[string]string{"identities": "1 unexpected, 0 allowed but absent"}},
		{"a pull request merged into main", func(e *publishEnv) {
			_, merge := e.pullRequest(1, "contrib.txt", "a contribution\n", "Add a contribution")
			e.push(merge + ":refs/heads/main")
		}, maintainer, 1, map[string]string{"pull refs": pullRefs, "identities": "2 unexpected, 0 allowed but absent"}},
		{"an allowed identity only in a pull request", contribution, maintainer + "; " + contributor, 1,
			map[string]string{"pull refs": pullRefs, "identities": "0 unexpected, 1 allowed but absent"}},
		{"an outside tagger of an inner tag", func(e *publishEnv) {
			e.tag(contributor, "inner", "main")
			e.tag(maintainer, "v0.3.0", "inner")
			e.git("", "tag", "-d", "inner")
			e.push("v0.3.0")
		}, maintainer, 1, map[string]string{"identities": "1 unexpected, 0 allowed but absent"}},
		{"another branch", func(e *publishEnv) { e.push("main:refs/heads/other") }, maintainer, 1,
			map[string]string{"refs": "1 unexpected"}},
		{"other refs beside a pull request", func(e *publishEnv) {
			contribution(e)
			e.push("main:refs/t3/checkpoints/1", "main:refs/remotes/origin/main", "main:refs/pulls/1/head")
		}, maintainer, 1, map[string]string{"refs": "3 unexpected", "pull refs": pullRefs}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := newPublishEnv(t)
			c.setup(e)
			r := e.scan("", c.allowed)
			if want := publishOutput(c.over, c.code); r.code != c.code || r.stdout != want {
				t.Fatalf("exit %d, want %d\nstdout:\n%s\nwant:\n%s\nstderr:\n%s", r.code, c.code, r.stdout, want, r.stderr)
			}
		})
	}

	t.Run("show lists the pull refs", func(t *testing.T) {
		t.Parallel()
		e := newPublishEnv(t)
		contribution(e)
		r := e.scan("", maintainer, "--show")
		want := fmt.Sprintf("%-13s %s\n    refs/pull/1/head\n    refs/pull/1/merge\n", "pull refs", pullRefs)
		if r.code != 0 || !strings.Contains(r.stdout, want) {
			t.Fatalf("exit %d, want 0 and %q\nstdout:\n%s\nstderr:\n%s", r.code, want, r.stdout, r.stderr)
		}
	})

	t.Run("show lists the matching identities", func(t *testing.T) {
		t.Parallel()
		e := newPublishEnv(t)
		e.pullRequestBy(1, plantedAuthor, contributor, "contrib.txt", "a contribution\n", "Add a contribution")
		r := e.scan("", maintainer, "--show")
		want := fmt.Sprintf("%-13s 1\n    %s\n%-13s ok (1)\n", "identity text", plantedAuthor, "identities")
		if r.code != 1 || !strings.Contains(r.stdout, want) {
			t.Fatalf("exit %d, want 1 and %q\nstdout:\n%s\nstderr:\n%s", r.code, want, r.stdout, r.stderr)
		}
	})

	// A command of the identity checks that fails stops the scan with
	// status 2 instead of letting it pass.
	t.Run("failing commands", func(t *testing.T) {
		t.Parallel()
		e := newPublishEnv(t)
		contribution(e)
		for _, f := range []struct{ name, script, err string }{
			{"a failing tag walk", e.scratch("rev-list", "git rev-list --objects --no-object-names --exclude=",
				"git rev-list --no-such-option --exclude="), "git rev-list failed"},
			{"a failing type lookup", e.scratch("batch-check", "git cat-file --batch-check='%(objecttype)",
				"git cat-file --no-such-option='%(objecttype)"), "git cat-file --batch-check failed"},
			{"a failing tag read", e.scratch("tag-read", "\tgit cat-file tag \"$oid\" >\"$d/tag\" || die \"git cat-file failed for $oid\"\n\tsed -n -e '/^$/q' -e '/^tagger /{'",
				"\tgit cat-file tag nonexistent >\"$d/tag\" || die \"git cat-file failed for $oid\"\n\tsed -n -e '/^$/q' -e '/^tagger /{'"), "git cat-file failed for"},
			{"a failing identity log", e.scratch("log", "git log --no-use-mailmap --no-show-signature --exclude=",
				"git log --no-such-option --exclude="), "git log failed"},
			{"a failing identity text log", e.scratch("text-log", "git log --no-use-mailmap --no-show-signature --all --format='%an",
				"git log --no-such-option --all --format='%an"), "git log failed"},
			{"a failing identity text comm", e.scratch("text-comm", `comm -23 "$d/all-ids"`, `comm -23 /nonexistent`), "comm failed"},
		} {
			r := e.scan(f.script, maintainer)
			if r.code != 2 || !strings.Contains(r.stderr, f.err) || strings.Contains(r.stdout, "publish-scan: pass") {
				t.Errorf("%s: exit %d, want 2 and %q\nstdout:\n%s\nstderr:\n%s", f.name, r.code, f.err, r.stdout, r.stderr)
			}
		}
	})
}
