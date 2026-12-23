# Lessons

Repeated failures and how to avoid them. Read this file before starting any
task. The [lesson rules](../AGENTS.md#lessons) say who writes, edits, and
removes entries. Append new entries at the end, oldest first.

```text
### YYYY-MM-DD — role — short task name

- Task: Task ID if any, and what the agent was trying to do.
- Attempts: Number of attempts.
- What failed: Failure and the relevant command or tool call.
- What to do instead: The working approach.
```

## Entries

### 2026-11-25 — researcher — Homebrew, launchd, and XDG research

- Task: TASK-0001, running shell commands for research note 0001.
- Attempts: 2.
- What failed: The Bash tool runs zsh, which aborts a command when an
  unquoted glob matches nothing. `grep -rn PATTERN DIR --include=*.rb`
  failed with `no matches found: --include=*.rb`, and
  `curl -sSf https://api.github.com/repos/OWNER/REPO/tags?per_page=1`
  failed with `no matches found: https://...?per_page=1`. zsh also does not
  word-split unquoted variables, so `set -- $q` inside a loop put the whole
  string in `$1`.
- What to do instead: Quote every argument that contains `*`, `?`, or `[`,
  for example `--include='*.rb'` and `"https://...?per_page=1"`. For loops
  that split strings into fields, write a POSIX script file and run it with
  `sh script.sh`.

### 2026-11-25 — researcher — proxy chaining and interception research

- Task: TASK-0001, client tests of proxy failure responses for research note
  0002.
- Attempts: 1 visible failure, recorded because it reached the user's screen.
- What failed: A command-line Swift probe used `URLSession` with a per-session
  proxy and default authentication handling
  (`./cfnet/probe certs/ca.pem ... https://s407.cuttle.test/cf-c407`). The mock
  proxy answered `407` with `Proxy-Authenticate: Basic`, and macOS showed a
  proxy sign-in dialog on the user's desktop. Go `Transport`,
  `/usr/bin/curl`, and headless Chrome with `--use-mock-keychain` showed no
  dialog for the same response.
- What to do instead: Never let a mock proxy answer `407` to an Apple-framework
  client (`URLSession`, `CFNetwork`, Safari) on the user's desktop. If the case
  must be tested, refuse the challenge in the client's authentication handler.
  Get user approval before any client test that can open a window.

### 2026-11-25 — researcher — WebKit sources for Safari behavior

- Task: TASK-0001, Safari proxy behavior for research note 0002.
- Attempts: 2.
- What failed: `bugs.webkit.org` timed out with `curl -sSL -m 60` (exit 28)
  and with the web fetch tool.
- What to do instead: Use the Safari release notes on `webkit.org` or the
  WebKit source on GitHub. Do not retry `bugs.webkit.org` more than once.

### 2026-11-25 — reviewer — publication scan in the Bash tool

- Task: TASK-0003, checking that the history scan finds every hit.
- Attempts: 1 hidden failure, recorded because it can make a leak scan
  report 0.
- What failed: In the agent Bash tool, `grep` is a shell function that runs
  ugrep with `-I --ignore-files`, so a plain `grep` over files silently
  skips binary and gitignored files. `git grep -I` also skips binary files
  without a message.
- What to do instead: For scans that must not miss anything, call
  `/usr/bin/grep` or run the script with `sh`, and do not pass `-I` to
  `git grep`. Add a positive control that plants a known hit.

### 2026-11-25 — implementer — strict gate script under `sh`

- Task: TASK-0004, making `scripts/gate` fail when a command inside a check
  fails.
- Attempts: 1, recorded because the obvious fix silently does nothing.
- What failed: Under `sh` with `set -e`, a failing command on the left of
  `&&`, as in `out=$(false) && test -z "$out"`, does not stop the script,
  and neither does one inside `test -z "$(cmd)"`.
- What to do instead: Capture with a plain assignment, `out=$(cmd)`, which
  takes the command's exit status, then run `test -z "$out"` on its own
  line. Verify by injecting a failing command and checking that the script
  exits non-zero.

### 2026-11-25 — reviewer — injecting failures into a gate script

- Task: TASK-0004, proving that `scripts/gate` fails when a command fails.
- Attempts: 1, recorded because it exhausted the machine's process slots.
- What failed: Wrapper scripts placed first on `PATH` called the real tool
  through `command -v <tool>`. For `git`, that resolved to another wrapper
  that looks up `git` on `PATH` again, so the two wrappers called each other
  in a loop until `fork: Resource temporarily unavailable`.
- What to do instead: Do not shadow tools on `PATH`. Inject failures by
  editing a scratch copy of the script with `sed`, for example
  `go list -deps ./cmd/no-such-pkg`. If a wrapper is unavoidable, point it
  at an absolute path that you have checked is the real binary.

### 2026-11-25 — implementer — unquoted grep patterns again

- Task: TASK-0005, searching the tree for identifiers while implementing
  M1.2.
- Attempts: 2, recorded because the 2026-11-25 researcher entry already
  covers the failure and it still recurred.
- What failed: `grep -rn PATTERN docs README.md --include=*.md` and
  `grep -rn PATTERN --include=*.go .` both stopped with
  `(eval):1: no matches found: --include=*.md` before grep ran, because
  the Bash tool's zsh expands the unquoted glob in the current directory.
- What to do instead: Quote every `--include` value, as in
  `grep -rn 'PATTERN' --include='*.go' .`, every time, also in quick
  one-off searches.

### 2026-11-25 — implementer — mutation checks in a scratch copy

- Task: TASK-0006, proving the M1.3 tests by applying one mutation per
  scratch copy of the worktree with a Python script and running the
  targeted test.
- Attempts: 3 for one mutation, recorded because the script reported
  "PATTERN NOT FOUND" twice and a silently skipped mutation looks like a
  passing check.
- What failed: The first pattern was written from memory and did not
  match the code. The fix was then applied with
  `python3 - <<EOF ... s.replace('''"\\tcase ...''', ...) EOF`: the
  unquoted heredoc let the shell rewrite the backslashes, so the script
  file was left unchanged and the run reported the same miss.
- What to do instead: Copy the pattern from the file, for example with
  `/usr/bin/grep -n -A12 '^func (h \*hold) admit' FILE | od -c`, and edit
  helper scripts with a quoted heredoc (`<<'EOF'`), passing paths as
  arguments. Make the mutation script fail loudly when a pattern is
  missing, and count a mutation as checked only when the targeted test
  fails. A mutation that survives may also mean that the test does not
  reach the code: Go's `Transport.CloseIdleConnections` also closes
  connections that become idle later, until the next request queues on
  the transport, so a pooled-connection test needs such a request.

### 2026-11-25 — reviewer — stopping a backgrounded binary in `sh`

- Task: TASK-0007, probing `cuttle serve` shutdown from a script.
- Attempts: 1, recorded because it left a `cuttle serve` process running.
- What failed: With `run()` defined as a shell function, `run serve &` made
  `$!` the PID of a subshell, so `kill -TERM $!` stopped the subshell and
  left the `cuttle` process running.
- What to do instead: Background the binary itself (`./cuttle serve &`), or
  record its PID another way, and confirm with `pgrep` that no `cuttle`
  process remains before finishing.

### 2026-11-25 — orchestrator — scripted edits of the task board

- Task: TASK-0001 to TASK-0008, updating and closing entries in
  docs/TASKS.md with short Python scripts.
- Attempts: 2 failures of the same kind.
- What failed: The scripts located text with `s.index(...)` and assumed an
  order. Once, `s.index('- Status: design')` matched the entry template
  above the real entry and rewrote the template. Later, closing TASK-0007
  sliced from `### TASK-0007` to the first `### TASK-0008`, which came
  earlier in the file, so `s[:start] + s[end:]` duplicated two entries.
- What to do instead: Search from the start of the target entry, assert
  that each start index is below its end index and that each heading
  occurs once, and print the board's headings after every edit before
  committing.

### 2026-11-25 — implementer — mutations that do not compile

- Task: TASK-0009, proving each M1.5 test against a mutation in a scratch
  copy of the worktree.
- Attempts: 2; five mutations and one test had to be redone.
- What failed: Mutations that replaced a condition with `false`, or a
  function body with a constant, left a loop variable, a local, or an
  import unused, for example `if i < len(groups)-1 {` → `if false {` and
  `return strings.Join(list, ",")` → `return ""`. The scratch copy failed
  with `declared and not used` or `imported and not used`, `go test`
  exited 1, and only the script's check for `[build failed]` kept those
  runs from counting as proofs. Separately, a test whose failure path read
  a result channel a second time blocked until `-timeout 120s` instead of
  failing with its message.
- What to do instead: Keep the original expression inside the mutation,
  as in `if false && i < len(groups)-1 {` or
  `return strings.Join(nil, ",")`, and count a run as a proof only when
  the targeted test fails with its own message, not a build error or a
  timeout. Make every failure path of a test finish, for example by
  remembering a value already received from a channel.

### 2026-11-25 — reviewer — probing `cuttle serve` by hand

- Task: TASK-0011, a live probe of the admin listener with a built binary.
- Attempts: 1, recorded because it touched the real control socket path.
- What failed: The probe set `XDG_CONFIG_HOME`, `XDG_DATA_HOME`, and
  `XDG_STATE_HOME` but not `XDG_RUNTIME_DIR`, so the control socket fell
  back to `$TMPDIR/cuttle/control.sock`, the path a real instance uses.
- What to do instead: Set `XDG_RUNTIME_DIR` to a short 0700 directory under
  `/tmp` as well, together with `HOME` and the other `XDG_*` variables,
  whenever a probe runs `cuttle serve` outside the test helpers.

### 2026-11-25 — implementer — mutation run against the wrong package

- Task: TASK-0012, proving `tools/mockenv` tests with one mutation per
  scratch copy, where the mutation script ran
  `go test -run <Test> ./<directory of the mutated file>`.
- Attempts: 2 for one mutation, recorded because the failure looks like a
  test gap rather than a script error.
- What failed: A mutation in `internal/testenv/upstream.go` meant for
  `TestServeSession` in `tools/mockenv` ran
  `go test -run TestServeSession ./internal/testenv`. No test matched, so
  `go test` printed `ok ... [no tests to run]`, exited 0, and the script
  reported the mutation as surviving. A second mutation was killed, but
  the script's expected-message pattern used spaces where Go prints
  subtest names with underscores, so it was reported as failing without
  the expected message.
- What to do instead: Give each mutation the package of the test that
  should catch it, and treat `no tests to run` in the output as an
  invalid run. Match expected messages against the test's own failure
  text, and for subtests use the underscore form, as in
  `TestCheckDisclosure/disclosure_field_outside_the_case_targets`.

### 2026-11-26 — infra — Homebrew checks leave state outside the tap

- Task: TASK-0015, installing a formula from a throwaway tap and running
  `brew services` checks that had to leave nothing behind.
- Attempts: 1, recorded because the obvious cleanup (`brew services stop`,
  `brew uninstall`, `brew untap`) misses three side effects, and one of
  them defeats `brew services cleanup`.
- What failed: `brew install --dry-run <user>/<tap>/<formula>` already
  added the formula to `trustedformulae` in
  `$HOMEBREW_USER_CONFIG_HOME/trust.json`. `brew uninstall` with the
  service running left the job running from the deleted keg, with its
  plist in `~/Library/LaunchAgents`, and `brew services cleanup` printed
  `Service sh.brew.cuttle not managed by brew services => skipping`. The
  build created `$(brew --cache)/go_mod_cache` and `go_cache`, about
  500 MB, and `brew services start` left `"sh.brew.cuttle" => enabled`
  under `disabled services` in `launchctl print gui/$(id -u)`, which only
  root can remove.
- What to do instead: Before the check, record `shasum -a 256` of
  `trust.json`, `launchctl print gui/$(id -u) | grep <name>`, and the
  birth times (`stat -f %SB`) of the cache directories. Always run
  `brew services stop` before `brew uninstall`; for a job left running,
  run `launchctl bootout gui/$(id -u)/<label>` and then
  `brew services cleanup`. `brew untap` removes the trust entry. Remove the
  Go caches only when their birth time shows the check created them, with
  `GOMODCACHE=<cache>/go_mod_cache/pkg/mod go clean -modcache` first,
  because module files are read-only. Report the launchd record.

### 2026-11-26 — reviewer — identity controls in a shell harness

- Task: TASK-0015, positive controls for `scripts/publish-scan`'s
  identity check, written as POSIX `sh` functions in a scratch harness.
- Attempts: 2 for two controls.
- What failed: `GIT_AUTHOR_NAME=Bob as_alice git commit …` did not make
  Bob the author, because `as_alice` set `GIT_AUTHOR_*` as a prefix on its
  own `git` command, and that inner prefix overrides the caller's. The
  control looked like a missed identity (the scan exited 0).
- What to do instead: Set the identity variables directly on each `git`
  command of a control, and check the planted value with `git log
  --format='%an <%ae>'` before counting a pass as a miss.

### 2026-11-26 — implementer — TOML samples inside Go string literals

- Task: TASK-0018, changing one line of a TOML sample written as a
  double-quoted Go string in `internal/config/edit_test.go`.
- Attempts: 3 for one sample line.
- What failed: `sed -i '' "s/.../.../"` with the Go escapes of TOML
  quotes (`\"`, `\\`) matched nothing and exited 0, so the file was
  unchanged. A Python replacement then wrote `'it"s'` into the Go string,
  which ended the literal (`expected ';', found s`). After that, the
  sample `t = """\""""` had been written as `\"\"\"\\\"\"\"`, which is
  `"""\"""` in TOML, an unterminated string; the comment counter under
  test still returned a count, and only a check added later showed that
  the sample was not TOML.
- What to do instead: Write TOML samples in tests as Go raw strings
  (backticks) where they hold no backtick, edit them with the exact-text
  Edit tool rather than `sed`, and assert in the test that the sample
  decodes with `toml.Decode` before using it, so an invalid sample fails
  loudly.

### 2026-11-26 — implementer — waiting on a DOM change in a browser check

- Task: TASK-0019, checking in `TestAdminScreens` that Validate replaces
  the Advanced page's result block through a fragment request.
- Attempts: 3.
- What failed: The check clicked `[data-fragment="settings-result"]` and
  polled for `#settings-result .issue-list`. The poll returned at once,
  because the page already listed the file's warnings, and the check read
  the old block. After that was fixed, the selector matched the block's
  own root element, which also carried `data-fragment`, before the
  button, so the click did nothing and the poll timed out.
- What to do instead: Capture the node that the request replaces
  (`const old = document.querySelector("#target > [data-block]")`) and
  poll until a different node is there. Keep trigger and content markers
  apart: triggers carry `data-fragment="<target id>"`, and fragment roots
  carry `data-block="<name>"`.

### 2026-11-26 — implementer — the first match in a page with a shell

- Task: TASK-0019 iteration 2, browser checks in `TestAdminScreens` for
  the refused-fragment messages and the phone table rows.
- Attempts: 2 failures of the same kind as the entry above, and one
  check that a mutation survived.
- What failed: `document.querySelector('input[name="csrf"]')` returned the
  sidebar's sign-out form, which comes before the editor in the page, so
  the probe changed the wrong token, the request succeeded, and the check
  saw no refusal. Separately, a check for misaligned phone rows compared
  `getBoundingClientRect().left` of the cells; the defect was padding
  inside the cell, so the check passed with the defect restored.
- What to do instead: The admin shell repeats the navigation and the
  sign-out form (sidebar and phone menu), so scope every selector to the
  element under test, such as `.editor-form input[name="csrf"]`. Measure
  what the operator sees: the content edge (`left` plus border and
  padding) or the text's `Range` rects, and prove each layout check by
  restoring the defect once.

### 2026-11-26 — implementer — plus signs in html/template output

- Task: TASK-0020, asserting on the review's diff marks and change
  summary in the rendered admin pages.
- Attempts: 2 failures of the same kind.
- What failed: `html/template` writes `+` in text as `&#43;`. A regular
  expression over the diff rows compared the mark cell with `"+"`
  (`mark "&#43;" for " add"`), and after that was fixed, a check for
  `"Rule <code>restricted</code>: domains +1"` failed the same way.
- What to do instead: Unescape captured text with `html.UnescapeString`
  before comparing it, or write the expected literal in its escaped form
  (`domains &#43;1`). `&#34;` and `&#39;` replace `"` and `'` the same
  way.

### 2026-11-26 — reviewer — browser checks from two worktrees at once

- Task: TASK-0021 and TASK-0022, run in parallel worktrees, each running
  `scripts/admin-check`.
- Attempts: 2 (the TASK-0021 implementer and the TASK-0022 reviewer each
  hit it once).
- What failed: the script ends with `/usr/bin/pgrep -f
  'cuttle-bin-|TestAdminChrome|TestAdminScreens'`, which matched the other
  worktree's concurrent run, so it printed `admin-check: processes left:
  <pid>` and exited 1 although every test passed.
- What to do instead: before counting that failure, check whose checkout
  the process belongs to with `lsof -a -p <pid> -d cwd` and its start
  time, and rerun when `pgrep` finds nothing. OI-0006 AB-R4 tracks
  scoping the pattern to the run's own temporary directories.

### 2026-11-26 — reviewer — mutation run against a package that does not build the file

- Task: TASK-0022, a mutation of `cmd/cuttle/serve.go`.
- Attempts: 2.
- What failed: `go test -run '^TestEnsureStarterNotSynced$'
  ./internal/config` ran an existing test that never compiles
  `cmd/cuttle`, so it passed and looked like a surviving mutation; the
  `no tests to run` check from the 2026-11-25 entry does not catch this.
- What to do instead: run each mutation against the package that contains
  the mutated file, or one that imports it, and confirm with `go list
  -deps <pkg> | grep <mutated package>`.

### 2026-11-26 — implementer — multi-file edit scripts that stop halfway

- Task: TASK-0021 iteration 2, editing several files with one
  `python3 - a b c <<'EOF'` script that asserted each pattern just before
  replacing it in that file.
- Attempts: 2 failures of the same kind.
- What failed: a pattern copied from memory did not match (`gofmt` had
  written `"`+fd.Name+`"` without the spaces I typed, and one test line had
  changed in an earlier step), so the script raised `AssertionError` after
  it had already written the files before it. The first time nothing was
  written; the second time three of four files were changed and the run
  looked like a total failure, so the partial state was easy to miss.
- What to do instead: read every pattern from the file first (`grep -n`
  or `sed -n`), and in the script check all patterns of all files before
  writing any file; after a failure, run `git diff --stat` to see what
  was written.

### 2026-11-26 — implementer — html/template and `data-*action*` attributes

- Task: TASK-0023, a Route… button carrying the chosen route in
  `data-action="upstream:gateway"`.
- Attempts: 1, recorded because the failure is silent.
- What failed: `html/template` treats any attribute whose name contains
  `action` (also `src`, `href`, `uri`, `url`) as a URL, so a value such as
  `upstream:gateway` reads as an unsafe scheme and is replaced with
  `#ZgotmplZ`; nothing fails at build or render time.
- What to do instead: name such attributes without those words (here
  `data-route`), and assert the rendered attribute value in a test.

### 2026-11-26 — reviewer — planting a process for a leftover-process control

- Task: TASK-0023, a positive control for the `pgrep -f "$run_tmp"` check
  in `scripts/admin-check`.
- Attempts: 2.
- What failed: `cp /bin/sleep "$run_tmp/planted"; "$run_tmp/planted" 30 &`
  died at once with `Killed: 9`, because macOS kills a copied platform
  binary, so the control printed `matched=[]` and looked like a miss.
  `set -e` then stopped the script at `kill`, before `rm -rf`, and left two
  `/tmp/cuttle-ac.*` directories.
- What to do instead: plant a shell script and run it as `sh
  "$run_tmp/planted.sh" &`, so the process's command line names the path;
  check that the planted PID is alive before reading the result; put
  cleanup in a `trap … EXIT`, or use `|| true` on `kill`.


### 2026-11-27 — orchestrator — early "completed" notices for a background poller

- Task: TASK-0026, waiting for a tap workflow run with a background
  `gh run view` poller.
- Attempts: 3.
- What failed: right after `t3_background_wait` on a background Bash
  poller, a "Background command … completed (exit code 0)" notice
  arrived while the poller was still running. Its output file was empty
  and had no `[exited with code N]` footer, and `gh run view` still
  showed `in_progress`. Starting a new poller on each false notice left
  three pollers running, which were killed later (exit 144).
- What to do instead: before acting on such a notice, read the output
  file and require the `[exited with code N]` footer and the poller's
  own final line, or query the state directly; check `ps` for leftover
  pollers before starting another. For pull request checks, use
  `watch_pull_request` instead of a poller.

### 2026-11-27 — researcher — fetching Microsoft Learn pages

- Task: TASK-0028, a research subagent reading learn.microsoft.com pages
  for research note 0004.
- Attempts: more than 3.
- What failed: the web fetch tool returned whole learn.microsoft.com
  pages of 40–60 KB even with a narrow prompt, so the quotes had to be
  found again in the full text each time.
- What to do instead: download the page into a new scratch directory with
  `curl -sSL -A "Mozilla/5.0" -o <scratch>/page.html <url>`, strip the
  markup with a small script run as `python3 -I <script> <file>`, and
  search the text. For Chromium and Go sources on googlesource.com, append
  `?format=TEXT` to the URL and decode with `base64 -d`.

### 2026-11-28 — implementer — text of adjacent elements in page checks

- Task: TASK-0029, asserting Test a URL results in `TestAdminTestURLResolved`
  and in the W26 Chrome flow.
- Attempts: 2 failures of the same kind.
- What failed: the admin tests' `textOf` drops inline tags without
  adding a space, so `<code>10.20.0.5</code><span class="badge
  ok">matched</span>` read as `10.20.0.5matched`; in Chrome,
  `textContent` joins a `<dt>` and its `<dd>` the same way, so the check
  for `"Lookup looked up:"` failed on `Lookuplooked up:` although the page
  was right.
- What to do instead: put a space in the template between inline
  elements that a reader sees as separate words, and in browser checks
  match the text of one element (`dd`) or a phrase that lies inside one
  element, never one that spans a `dt` and its `dd`.

### 2026-11-28 — implementer — mutations that do not compile, again

- Task: TASK-0032, mutation proofs for the Windows stubs and the D3 error
  classes, one mutation per scratch copy with a Python script that runs
  `go test -run '^<Test>$' <package>`.
- Attempts: 2 failures of the same kind in one run, recorded because the
  2026-11-25 entry on mutations that do not compile already covers them.
- What failed: `return fmt.Errorf("bind to interface %d: %w", index,
  ErrBindUnsupported)` → `return nil` left `fmt` imported and not used,
  because that line was its only use in `internal/netx/bind.go`; and
  `return i > 0 && i < len(rest)-1` → `return false` left `rest` and `i`
  declared and not used. Both runs ended `[build failed]`, which the
  script reported as `INVALID RUN`, so the proofs had to be redone.
- What to do instead: keep the original expression in every mutation, as
  in `if false { return fmt.Errorf(...) }; return nil` and
  `return false && i > 0 && i < len(rest)-1`, and check before the run
  whether the replaced text holds a file's only use of an import or the
  only read of a local.

### 2026-11-28 — reviewer — shell mutations that keep the removed check

- Task: TASK-0032 review, mutating `scripts/binary-scan`.
- Attempts: 1 wasted mutation run.
- What failed: a mutation written as `true || A && B || die …` was meant
  to remove the check `B`, but shell `||` and `&&` group left to right,
  so `B` still ran; the mutation "survived" and proved nothing.
- What to do instead: replace the whole condition, as in
  `true || die …`, and read the mutated line's logic before counting a
  survivor.

### 2026-11-28 — implementer — header line numbers of config samples

- Task: TASK-0031, writing validator samples under
  `internal/config/testdata/remote/` whose `# want:` and `# warn:` header
  lines name the line of each expected issue.
- Attempts: 2 failures of the same kind, and one shell expansion.
- What failed: the line numbers were counted by hand without the header
  lines themselves, so `wide-cidrs.toml` and `listener.toml` both
  expected each issue one line early, and the test printed the same
  issues as missing. Before that, samples written by
  `cat > file <<EOF` in a `for key in …` loop got `rule[1].c` instead of
  `rule[1].cidrs[1]`: in the Bash tool's zsh, `$key[1]` inside an
  unquoted heredoc is an array subscript, the first character of
  `$key`.
- What to do instead: generate samples with a script that computes each
  header's line from the body (header count plus the body line), or
  check the numbers with `grep -n '' <file>` before running the test.
  Write `${key}[1]`, or generate the file in Python, when a heredoc
  needs a variable followed by `[`.

### 2026-11-28 — reviewer — waiting on a background script with `pgrep -f`

- Task: TASK-0031 review, waiting until a backgrounded mutation script
  (`python3 -I …/tools/mutate.py`) had exited.
- Attempts: 3 waiters, none of which ever exited.
- What failed: `until ! pgrep -f 'tools/mutate.py' >/dev/null; do sleep 5;
  done` matched the waiter's own shell, whose command line contains the
  pattern, so the loops ran on after the script ended, until `TaskStop`.
- What to do instead: wait for the task's own completion notice, or write
  a done-marker file at the end of the script and wait for that; if
  `pgrep` is unavoidable, use a pattern that cannot match itself, such as
  `pgrep -f '[t]ools/mutate.py'`.

### 2026-11-28 — reviewer — waiting on a background mutation script in T3

- Task: TASK-0034 review, waiting for a background `python3 -I …/mutate.py`
  run and then for a background `until [ -f done ]` waiter.
- Attempts: 2.
- What failed: `t3_background_wait` with `waiting: true` returned
  `{"matched":[…]}` while both tasks were still running; the done marker
  was absent and the log was still growing.
- What to do instead: have the script write a done-marker file, and wait
  with `Monitor` running `until [ -f <marker> ] || grep -q '^exit ' <log>;
  do sleep 3; done; echo …`. Act only on its event or on the marker, never
  on `matched` alone.

### 2026-11-28 — implementer — expected messages of a mutation run

- Task: TASK-0034, mutation proofs with a script that counts a mutation
  as killed only when the targeted test fails with an expected
  substring.
- Attempts: 3 for one mutation.
- What failed: the first expected text, `default list`, also occurs in
  the admin page that a failing `TestAdminBindPrivate` prints, so the
  script counted a kill on the page's "Use the default list" label, not
  on the test's message. Two guessed replacements,
  `bind_private_test.go:126: default list:` and then `:114:`, both
  reported "failed without expected message", because the mutation
  failed the test one step earlier, at the review that answered 422.
- What to do instead: run each mutated test once by hand in a scratch
  copy, `go test -count=1 -run '^<Test>$' <pkg> 2>&1 | grep -E
  '<file>_test.go:[0-9]+'`, and copy the first failing line, file and
  line number included, as the expected text; never use a phrase that a
  page or a fixture can contain.

### 2026-11-28 — implementer — task IDs for `t3_background_wait`

- Task: TASK-0034 iteration 2, waiting on a backgrounded
  `scripts/gate t1` with `t3_background_wait`.
- Attempts: 2 failures of the same kind.
- What failed: the call was made in the same response as the Bash call
  that started the command, so the task ID was typed before the result
  that names it had arrived. Each time the call failed with
  `None of these IDs is running background work on this thread`, and the
  wait was registered only on a second call.
- What to do instead: start the background command, read its result, and
  copy the ID from its line `Command running in background with ID:
  <id>` into a separate `t3_background_wait` call; never guess or type an
  ID before that result is in.

### 2026-11-28 — implementer — CLI commands with a watch mode in mutation runs

- Task: TASK-0036, a mutation that removed the Windows refusal of
  `cuttle interfaces`.
- Attempts: 1 run lost to go test's 600 s timeout.
- What failed: without the refusal, `cuttle interfaces --watch` blocked
  until the test binary's timeout, so the mutation looked like a hang
  rather than a kill.
- What to do instead: call any command with a watch or follow mode
  through a helper that bounds it, such as 10 s, and fails the test with
  its own message when the bound expires.

### 2026-11-28 — implementer — byte-identity snapshots of the admin pages

- Task: TASK-0038, proving that the macOS admin pages stay byte-identical
  by rendering every page through the test fixture before and after the
  change and diffing the two directories.
- Attempts: 3 baseline captures, recorded because each diff first showed
  a false difference.
- What failed: the pages show file times from the wall clock, not the
  fixture's clock: the Advanced page's `<dt>Saved</dt><dd>…</dd>` and
  the Account page's `Changed on … at HH:MM`. Normalizing only the CSRF
  and login tokens and the temporary paths left a one-minute difference
  in `page_account.html`, and the baseline had to be captured again.
- What to do instead: render the baseline twice and diff the two runs
  before the change, and normalize everything that differs, here with
  `(<dt>Saved</dt><dd>)[^<]+(</dd>)` and
  `(<span class="muted">Changed )[^<]+(</span>)`. Capture the baseline
  from a plain export of the base commit, `git archive <base> | tar -x -C
  <scratch>/base`, with the harness test copied in, rather than stashing
  the work tree; never commit the harness.

### 2026-11-28 — implementer — a workflow step name that ends in a colon

- Task: TASK-0039, writing `.github/workflows/windows-test.yml`.
- Attempts: 1, recorded for M5.6, which writes `windows-release.yml`.
- What failed: the step `- name: Private temporary directory on C:` made
  the file invalid YAML. A colon followed by a line end or a space starts
  a mapping, so `ruby -ryaml -e 'YAML.load_file(ARGV[0])'` failed with
  `mapping values are not allowed in this context`, and GitHub would
  have refused the workflow after the push, where no gate sees it.
- What to do instead: quote any plain scalar that contains `: ` or ends
  in `:`, or reword it (`on drive C`), and run
  `actionlint .github/workflows/<file>.yml` (installed with Homebrew)
  before committing a workflow; it parses the file and checks action
  inputs and expressions.

### 2026-11-28 — reviewer — finding SQLite's C functions in modernc.org/sqlite

- Task: TASK-0039 review, checking how SQLite's Windows VFS reads a
  `file:///C:/…` URI.
- Attempts: 3.
- What failed: `grep 'winFullPathname' $(go list -m -f '{{.Dir}}'
  modernc.org/sqlite)/lib/sqlite_windows.go` found only function-pointer
  tables, and `lib/libsqlite3_windows.go` holds only a helper; in v1.63.0
  the generated bodies live in shared, build-tagged `lib/sqlite_g_*.go`
  files.
- What to do instead: search the whole directory with `/usr/bin/grep -rl
  '<func>' <module>/lib`, then read the file whose `//go:build` line
  matches the target.

### 2026-11-28 — reviewer — a stale `Main.Version` at a tag and `GOPROXY=off`

- Task: TASK-0040 review, rebuilding release zips at a scratch tag.
- Attempts: 2.
- What failed: a build at the tag stamped a pseudo-version; the cause was
  taken to be the module cache in general.
- What to do instead: Go 1.27.4 reuses a cached pseudo-version for a
  commit only with `GOPROXY=off` (`cmd/go/internal/modfetch/cache.go:480`,
  `readDiskStatByHash`). Check `GOPROXY` first; a fresh `GOMODCACHE`, or
  any proxy other than `off`, avoids it.

### 2026-11-28 — implementer — a sandbox runtime directory that is too long

- Task: TASK-0040, rehearsing the release smoke job's `cuttle serve`,
  `cuttle status --json`, and `cuttle stop` on macOS in a sandbox with
  `HOME` and every `XDG_*` variable set.
- Attempts: 1, recorded because the 2026-11-25 reviewer entry on probing
  `cuttle serve` by hand covers it and it still reached the installed
  service.
- What failed: `XDG_RUNTIME_DIR` was a 0700 directory in the session's
  scratch directory, whose socket path exceeds the macOS limit of 104
  bytes, so cuttle fell back to `$TMPDIR/cuttle/control.sock`, the
  installed service's socket. `cuttle status --json` read the installed
  service, `cuttle stop` sent it `POST /v1/stop` (its 0.2.0 build answered
  `404`, so it kept running), and the sandbox `cuttle serve` exited with
  `another cuttle instance is running`.
- What to do instead: make the runtime directory with
  `mktemp -d /tmp/cs.XXXXXX`, short and 0700, and before any command that
  uses the control socket, stop unless `cuttle paths` names a control path
  inside it: `ctl=$(cuttle paths | awk '$1 == "control" { print $2 }')`,
  then `case $ctl in "$R"/*) ;; *) exit 1 ;; esac`. Afterwards check with
  `launchctl print gui/$(id -u)/sh.brew.cuttle` that the service's PID and
  run count are unchanged.

### 2026-12-01 — implementer — decision lines of CONNECT requests in proxy tests

- Task: TASK-0045, table tests in `internal/proxy` that send a `CONNECT`
  or a plain-HTTP request through an upstream route and then read its
  decision line.
- Attempts: 2 failures of the same kind.
- What failed: `e.raw(connectReq(target))` on a `CONNECT` answered `200`
  read the body until EOF, because `http.ReadResponse(br, nil)` has no
  `CONNECT` request to tell it that a 2xx has no body; the tunnel stayed
  open, its decision line was never written, and the run hung until the
  `-timeout`. After that fix, a helper read `len(e.logs.decisions())`
  right after the answer and waited for that many lines, but a tunnel's
  line is written when the tunnel closes, after the answer, so the count
  was 0 and indexing the last line panicked with `index out of range
  [-1]`.
- What to do instead: read a `CONNECT` answer with
  `http.ReadResponse(br, &http.Request{Method: http.MethodConnect})` and
  close the connection at once, as `env.ask` in
  `internal/proxy/failover_private_test.go` does, and count the decisions
  the test expects (`n++`, then `e.lastDecision(n)`) instead of reading
  the log's current count.

### 2026-12-01 — implementer — wrapped Markdown in scripted doc edits

- Task: TASK-0046, editing design records with a `python3 - <<'EOF'`
  script that asserts each old text once before writing any file.
- Attempts: 2 failures of the same kind.
- What failed: the old texts were typed from an earlier, partial view
  of the paragraph. In `docs/design/0004-configuration-and-reload.md`
  the pattern ended `interface timeouts out of range.` at a line end,
  but the file continues `No message about ...` on the same line; in
  `docs/design/0012-private-route-failover-and-rechecks.md` the pattern
  started `  for the next dial that meets all three.`, but the file
  breaks the line before `for`. Both scripts stopped with
  `AssertionError` before writing, so nothing was lost, but each edit
  had to be redone.
- What to do instead: print the exact lines with `sed -n 'A,Bp' <file>`
  right before writing the script and copy the old text from that
  output, line breaks included; never rebuild a wrapped paragraph from
  memory or from a `grep` hit that shows one line of it. Keep the
  all-patterns-first assertion, and run `git diff --stat <file>` after
  a failure.

### 2026-12-01 — docs — release changelog edited after the gates started

- Task: TASK-0047, preparing the `## [0.4.0]` section of `CHANGELOG.md`
  and running `scripts/gate t0` and `scripts/gate t1` in the background
  on the staged tree.
- Attempts: 3 gate runs, two stopped with `TaskStop`.
- What failed: the gates were started before a last read of the whole
  section. That read found a missing claim (a `cuttle check` warning),
  and the Edit that added it rewrapped only part of the paragraph and
  left a short line, which `go run ./tools/release notes 0.4.0` showed.
  Each fix changed the tree that the gates were testing, so both runs
  had to be stopped and started again. `TestRepositoryChangelog` reads
  `CHANGELOG.md`, so a docs-only edit there still needs T0 and T1 when
  `tools/release` is in the change.
- What to do instead: finish the wording first: print the final section
  with `sed -n` and the release body with `go run ./tools/release notes
  X.Y.Z`, check every claim and every wrapped paragraph after each Edit,
  and only then stage, run `git write-tree`, and start the gates. Record
  the tree before and after the gate run to show that it did not change.

### 2026-12-01 — implementer — decision lines of forwards that never close

- Task: TASK-0051, proxy and binary tests of `[[forward]]` that wait for
  a forward's decision line after the client is done.
- Attempts: 3 failures of the same kind.
- What failed: a forward's line, like a tunnel's, is written only when
  both directions of the relay have ended. `TestForwardDirect` and
  `TestForwardUpstream` timed out in `waitDecisions` because the TLS
  helper read its response and returned without closing the client
  connection. In `TestStatusForwards`, the mock destination wrote its
  bytes and then waited for the test to end, so after the client
  closed, cuttle half-closed toward it and the tunnel stayed open;
  `testenv.Sandbox.Start`'s readiness probe of the forward port left
  another such tunnel. Each time `waitLog` or `waitFor` ran into its
  10 s limit.
- What to do instead: close the client connection in every helper that
  is done with it, give mock destinations an end, such as
  `io.Copy(io.Discard, c)` followed by `Close`, so that the client's
  close ends them, and start the binary on the proxy listener's address,
  never on a forward's. Before waiting for a line, name which side
  closes each direction.

### 2026-12-01 — implementer — wrapped Markdown in scripted doc edits, again

- Task: TASK-0052, marking OI-0006 items settled in `docs/OPEN_ISSUES.md`
  with a `python3 - <<'EOF'` script that asserts every old text before
  writing.
- Attempts: 2, recorded because the 2026-12-01 entry on wrapped Markdown
  already covers the failure and it still recurred.
- What failed: the BA-R1 paragraph had been printed with `sed -n`, but
  the old text was typed again from the brief's quotation, which wraps
  `connection, multiplying one client connection up to` differently;
  the script stopped with `miss` before writing anything.
- What to do instead: paste the old text from the `sed -n` output of the
  same turn, never from a brief or a review that quotes the record.

### 2026-12-01 — implementer — imports added to internal/testenv

- Task: TASK-0052, adding the MS-TSGU test client to `internal/testenv`,
  which imported `internal/rdgw`, which imports `internal/config`.
- Attempts: 1, recorded because the failure shows only in other
  packages and forced a move of the finished client.
- What failed: `internal/config`'s tests import `internal/testenv`, so
  `go vet ./...` (and `go test ./internal/config`) stopped with `import
  cycle not allowed in test` once testenv imported a package that
  imports `internal/config`; the gateway's own tests still passed.
- What to do instead: before importing a cuttle package into
  `internal/testenv`, check `go list -deps <package> | grep
  internal/config`; put a helper that needs such a package into a
  sub-package, as `internal/testenv/tsgu` does, and run `go vet ./...`
  after adding it.

### 2026-12-02 — implementer — edit scripts with patterns typed from memory, again

- Task: TASK-0054, editing Go files and their doc comments with
  `python3 - <<'EOF'` scripts that assert each old text and replace it.
- Attempts: 2 failures of the same kind, recorded because the
  2026-11-26 entry on multi-file edit scripts already covers it.
- What failed: the old text of a doc comment was typed from memory, in
  `internal/admin/rdgateway.go` ("tunnels by their session: each"
  wrapped differently) and in `internal/admin/config.go` ("besides the
  editor paths …"). The first script stopped before writing; the second
  asserted per file, so it had already written `internal/admin/forms.go`
  when the `config.go` assertion stopped it, and only `git diff --stat`
  showed the half-applied state. Separately, the Bash tool's removal
  safety check refused `rm -rf "$R"` with `R=$(mktemp -d …)`, and once a
  long heredoc with no removal at all.
- What to do instead: print the lines with `grep -n -A3` or `sed -n`
  first and paste the old text from that output; write the script to a
  file in the scratchpad and run it with `python3 -I script.py ROOT`,
  checking every pattern of every file before writing any; and give
  scratch directories literal paths, such as `/tmp/cuttle-ac-<tag>`, so
  that their removal names a literal path.

### 2026-12-02 — orchestrator — a board edit that slices to a fixed heading drops the entries in between

- Task: TASK-0054, moving its board entry to review with a
  `python3 - <<'EOF'` script.
- What failed: the script took the entry as the text from
  `### TASK-0054` to `### TASK-0048`, then cut it after its
  `- Next action:` line and wrote the result back. TASK-0055 had been
  opened between those two headings, so its whole entry was deleted in
  commit `178a8f9`, and nothing complained until a later edit could not
  find it.
- What to do instead: bound an entry by the next `### TASK-` or `## `
  heading after its own, never by a fixed later task; after any board
  edit, list the headings with `grep -n "^### TASK-\|^## " docs/TASKS.md`
  and compare them with the open tasks before committing.

### 2026-12-02 — implementer — paths and timer counts in tests that run on Windows

- Task: TASK-0056, two `windows-test` failures after the M6 push that T0
  on macOS could not show, because it only compiles the Windows tests.
- Attempts: 1, recorded because each failure shows only in the Windows CI
  job, after an approved push to `main`.
- What failed: `TestConfigRDGatewayAction` skipped a sample with
  `strings.HasSuffix(path, "/interfaces.toml")` on a `filepath.Glob`
  result; on Windows the path is `testdata\rdaction\invalid\interfaces.toml`,
  so the sample was not skipped and the test failed on both runners.
  `TestRouteExchange` required at least 3 resends of 20 ms within a 100 ms
  deadline from a fake whose `Read` sleeps in real time; on
  windows-11-arm only 2 fit, because a wake there can come a timer tick
  (about 15.6 ms) late or more.
- What to do instead: compare paths from `filepath.Glob`, `WalkDir`,
  `Join`, or `Rel` with `filepath.Base`, `filepath.Dir`, or a
  `filepath.ToSlash` copy, never with a string containing `/`, and never
  use package `path` on them. In a test that counts events paced by real
  sleeps, give the deadline many intervals of margin and assert the
  smallest count that proves the behavior, plus bounds that hold by
  construction, such as an elapsed time of at least the deadline.

### 2026-12-15 — implementer — two single quotes in a Go doc comment

- Task: TASK-0065, writing doc comments about SQL that name the empty
  string, in `internal/stats/query.go` and `internal/stats/migrate_test.go`.
- Attempts: 2 failures of the same kind.
- What failed: a doc comment with `''`, such as "the default ''" or
  "AND forward <> ''", came back from `gofmt -w` as a right double
  quotation mark (U+201D): since Go 1.19, gofmt formats doc comments and
  turns a pair of single quotes into that typographic quote. The build
  and tests pass, so only reading the diff showed it.
- What to do instead: never write `''` in a Go comment that precedes a
  declaration; say "an empty default" or "the rows without a forward"
  instead. After `gofmt`, run `grep -rn "”\|“" --include='*.go' .` and
  reword any match.

### 2026-12-15 — reviewer — probe files in a clone that is running a gate

- Task: TASK-0066 review, probing the statistics migration while
  `sh scripts/gate t1` ran in the background in the same scratch clone.
- Attempts: the `internal/stats` package had to be rerun on a clean
  tree; separately, `sh scripts/admin-check` failed once with `Chrome
  closed the DevTools pipe` while a heavy Go probe ran in parallel in a
  second clone, and passed when rerun alone.
- What failed: a probe `_test.go` written into the clone a gate was
  using, moved out a few seconds later, could not be shown to have
  stayed out of that run's test binary, so the gate's result for the
  package no longer counted as evidence for the candidate tree.
- What to do instead: put probes and mutations in a second clone
  (`git clone --no-hardlinks -q <worktree> <scratch>`), never in the
  clone a gate is running in. Run `scripts/admin-check` with no other
  heavy work on the machine before counting a failure, and rerun it
  alone once before reporting one.

### 2026-12-15 — reviewer — shell quirks in probe harnesses

- Task: TASK-0068 re-check, building probe repositories for
  `scripts/publish-scan` from the Bash tool and from `sh` scripts.
- Attempts: probes had to be rebuilt after each quirk.
- What failed: in the Bash tool's zsh, `"$C:refs/heads/main"` applies the
  `:r` modifier to `$C` and pushes `<oid>efs/heads/main` (`src refspec
  … does not match`). In a harness run by macOS `sh` (bash in POSIX
  mode), `VAR=x shellfunc` leaves `VAR` set after the call, so later
  probes ran with the wrong allowed set.
- What to do instead: write `"${C}:refs/heads/main"`, or put the commands
  in an `sh` script file. Set per-call variables in a subshell, such as
  `(VAR=x; export VAR; shellfunc)`, or reset them on purpose after the
  call.

### 2026-12-15 — designer — Edit replacements that end mid-line

- Task: TASK-0070, rewording wrapped paragraphs of design records with
  the Edit tool.
- Attempts: four paragraphs had to be rewrapped after the first edit,
  one of them twice.
- What failed: the old text started or ended inside a wrapped line, as
  `split\nD3's` in the status of design 0011 did, and the new text
  rewrapped only its own part, so the rest of the file's line was
  joined to the new text's last line. The 0011 status, its AGENTS.md
  summary, and the 0013 D16 paragraph were left with lines of over 100
  characters, which `git diff --check` does not report.
- What to do instead: start and end the old text at line ends, so that
  it covers whole lines of the paragraph, and after each Edit print the
  lengths with `sed -n 'A,Bp' FILE | awk '{print length": "$0}'` or read
  `git diff` before committing.

### 2026-12-23 — designer — Ad hoc headless Chrome without the updater flag

- Task: TASK-0071, checking a prototype with headless Chrome outside the
  repository's harness.
- Attempts: the first run used a throwaway profile and
  `--use-mock-keychain` only, as the brief said; later runs added the
  flag below.
- What failed: without `--disable-updater-scheduler`, Chrome can start
  the user's Google updater (`GoogleUpdater --install` and `--wake`
  under the real home directory), which a throwaway profile does not
  prevent. The updater's log showed no new entry this time.
- What to do instead: copy the flags of `internal/testenv/chrome.go`
  into any ad hoc run, `--disable-updater-scheduler` among them, and
  name that file in a brief that asks for headless Chrome.

### 2026-12-23 — orchestrator — macOS checks cancelled without a runner

- Task: TASK-0072, waiting for the tap's `test-bot (macos-26)` and
  `audit`.
- Attempts: seven runs of the macOS jobs on pull request #7, three on
  `macos-15` and four on `macos-26`, before one was picked up.
- What failed: each job was `cancelled` after 15 minutes with zero steps
  and the annotation "The job was not acquired by Runner of type hosted
  even after multiple attempts". It is GitHub's shortage of macOS arm64
  runners (`actions/runner-images` issue 15291), not a failure of the
  change.
- What to do instead: confirm the annotation with
  `gh api repos/<owner>/<repo>/check-runs/<job id>/annotations`, leave the
  workflow and the formula alone, and rerun only the cancelled checks at
  spaced intervals, such as every 30 minutes, until a runner takes them.
