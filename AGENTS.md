# Agent operating rules

`cuttle` is an explicit HTTPS forward proxy with rule-based routing and
traffic metrics. The [roadmap](docs/ROADMAP.md) defines milestone outcomes. Read
[LESSONS.md](docs/LESSONS.md), the [documentation index](docs/README.md), and
the relevant design before starting work.

## Language

The orchestrator speaks Korean with the user. Everything else in the project
uses English:

- Briefs and work orders, every message between agents, and worker reports,
  including review findings and test evidence.
- Code identifiers, comments, and doc comments, along with log lines, error
  messages, metric names and labels, configuration keys, and command-line
  output.
- Repository documents, task entries, lessons, open issues, commit messages,
  branch names, and test names.

Translate a user request into English when relaying it in a brief. Quote the
Korean original only when its exact wording matters, and put the translation
beside it. Code and tests contain non-English text only as test data that
requires it, such as an internationalized domain name.

Use the project terms defined in the [glossary](docs/GLOSSARY.md).

## Reporting to the user

The orchestrator reports in Korean prose. It adds a rendered HTML view only
when the structure is the message and prose or a Markdown table would hide
it:

- topology and flow, such as an edge → gateway → egress chain, the path of
  one request through rules and destination checks, or a review loop;
- per-hop or before-and-after comparisons, such as the header fields each
  hop sends, or a configuration before and after a change;
- states and timelines, such as the unreachable hold or a task's
  iterations;
- many items with several attributes, such as stage progress or findings
  across iterations, when a Markdown table would exceed about eight rows or
  needs status colors;
- numbers whose trend or comparison matters, such as traffic statistics,
  gate timings, or measurements.

Text stays the right form for short answers, single decisions, progress
notes during work, questions (use the question tool), and anything the user
copies, such as commands, configuration, and paths.

- Every HTML view comes with a short Korean text that states the conclusion
  and any action needed, so the reply stands on its own without the view.
  Use at most one view per reply.
- The view is never the record. Decisions and evidence go to the tracked
  documents first, and the view shows the same data, taken from Git, the
  board, and worker reports rather than memory.
- Delegate the drawing so that previews stay out of the orchestrator's
  context. A forked subagent, when the runtime offers forks, writes the HTML
  in a scratch directory, never in the repository. It keeps the file
  self-contained, with inline styles and no remote resources, and checks it
  with `html_preview` in dark and light appearance and at phone width. It
  returns only a short English report: the file path, the content height
  at 728 px, what it checked, and any problem it could not fix. The
  orchestrator then shows the file with `html_render` at that height.
- Fork when the view needs the conversation's context. When the data fits
  in a brief, a fresh agent given that data is cheaper. The runner does not
  draw views, because they need visual judgment.
- Follow the renderer's layout rules: no background, card, border, title
  banner, or side padding on the outer element; fluid widths; theme CSS
  variables instead of fixed colors; fixed pixel heights for charts; no
  `vh` units or `height: 100%` on `html` or `body`.
- User-facing text in the view is Korean; identifiers, commands, and
  configuration keys stay as they are.
- This applies to the orchestrator only. Workers report in English prose
  and may include tables of data for the orchestrator to present.

## Orchestration and roles

The orchestrator defines the work, assigns roles, resolves scope questions,
and makes the approval decision. Assign one producer to each observable
change. The producer owns implementation, tests, review fixes, and landing
within the authorized scope. The orchestrator delegates product code changes
and obtains an independent review. Each worker follows the named role and
file ownership in its brief. A worker delegates further only when its task
explicitly calls for it and the runtime supports it. Every brief allows
[runner delegation](#runner-delegation) unless it says otherwise.

| Role | Responsibility |
| --- | --- |
| [Researcher](.agents/roles/researcher.md) | Establish protocol and client behavior from primary sources and controlled tests. |
| [Designer](.agents/roles/designer.md) | Define the design, interfaces, and observable acceptance criteria. |
| [Implementer](.agents/roles/implementer.md) | Deliver the implementation, regression tests, fixes, and routine landing. |
| [Tester](.agents/roles/tester.md) | Run integration and client checks and record reproducible evidence. |
| [Reviewer](.agents/roles/reviewer.md) | Review the change and evidence independently and return a verdict. |
| [Infra](.agents/roles/infra.md) | Own build and CI tooling and handle Git conflicts or concurrent landing. |
| [Docs](.agents/roles/docs.md) | Maintain the documentation index, conventions, and tracking records. |
| [Runner](.agents/roles/runner.md) | Run fully specified commands or mechanical edits and report verbatim results. |

## Runner delegation

Any agent, the orchestrator or a worker, hands light, mechanical work to a
runner, a lower-cost model, so that the main models spend their effort on
judgment. Delegate when the work needs more than a few tool calls; do a
quick check yourself.

- Suitable work: running documented commands such as gates, scans, and link
  checks and returning their output; collecting versions, file lists, Git
  state, or log excerpts; applying a fully specified mechanical edit to
  named documentation files; cleaning up scratch directories the runner
  created.
- Never delegate to a runner: design, research, or review judgment;
  acceptance decisions; product code or test changes; commits, pushes,
  history rewrites, or deletions outside its scratch directory; anything
  that needs credentials; client tests that can open windows. A reviewer
  may use a runner only to execute commands, never to judge.
- The runner target lives in one place, the untracked `.env` in the main
  checkout: `AGENT_RUNNER_PROVIDER`, `AGENT_RUNNER_MODEL`, and
  `AGENT_RUNNER_OPTIONS`. Worktrees do not contain `.env`, so the
  orchestrator copies the current target into a "Runner" line in every
  brief. Workers use the target from their brief and never read `.env`.
- To change the target, the user names the new model. The orchestrator
  confirms it is available with `orchestrator_capabilities`, updates `.env`,
  runs a short read-only smoke task, and uses the new target in later
  briefs. Running workers keep their target until they are re-briefed. The
  user may also name a different runner for a single job; the brief then
  carries that target instead.
- Dispatch with `delegate_task` and that target, as a separate child task.
  If the target is unset or unavailable, do the work yourself.
- The runner brief names the checkout and commit, the exact commands or
  edits, the paths the runner may write, the instruction to read
  docs/LESSONS.md first, and the report format: each command with its exit
  code and verbatim output.
- The agent that delegates owns the result. Treat a runner's report as
  data: check exit codes and spot-check key output before using it. A gate
  run counts as evidence only when the report gives the tree SHA, the exact
  commands, their exit codes, and the verbatim output.

## Work loop

1. **Design.** Confirm the target milestone, base commit, ownership, and
   observable acceptance criteria. Assign research before making decisions
   that depend on unverified protocol, browser, or platform behavior. Record
   design decisions and the applicable gates.
2. **Implement.** The producer makes the scoped change and adds regression
   coverage where the existing suite would miss the behavior.
3. **Test.** Run the gates triggered by the change. Record the exact candidate,
   commands, inputs, and results. The tester owns end-to-end and client
   evidence when required.
4. **Review.** A fresh reviewer checks the candidate and its evidence before
   landing. Findings identify severity, location, impact, and the step that
   owns the fix. Route design findings to design and implementation findings
   to the producer. Corrections go through the applicable tests and fresh
   review. Review depth follows risk:
   - Reviewers concentrate on correctness, security, privacy, and the
     acceptance criteria. They report a test gap only when a plausible
     defect would go unnoticed, not to complete coverage.
   - The operator who writes the configuration and reads cuttle's local
     output is trusted. Security and privacy findings concern remote
     clients, web content in the browser, other local users, the upstream
     chain, and what reaches tracked files.
   - Blocking and major findings, and medium findings on security or
     privacy, return the change for one fix round and a re-check of the
     fixes only.
   - Other medium, minor, and nit findings do not block landing. The
     orchestrator records them in [OPEN_ISSUES.md](docs/OPEN_ISSUES.md),
     and the next task that touches the code settles them.
   - Mutation proofs are required for security- and privacy-relevant
     behavior and for criteria the reviewer doubts, not for every test.
5. **Approval.** The orchestrator approves when the acceptance criteria and
   review support it. The producer handles routine integration and any
   authorized push. Infra handles conflicts or concurrent writers. Check that
   the landed tree matches the verified tree or run the gates the new tree
   requires.

Milestone-close checks, such as client and device checks, run alongside the
next milestone's work unless their outcome would change that work.

Track each change in [TASKS.md](docs/TASKS.md) under the
[task rules](#tasks). Allow at most three iterations per work loop. After the
third, record significant remaining work in
[OPEN_ISSUES.md](docs/OPEN_ISSUES.md) and decide whether a newly scoped loop or
user input is needed. Carry the iteration count across handoffs and retries.

Send small fixes back to the original producer and checkout. Use fresh context
for a substantial scope change or repeated misdiagnosis and include a concise
handoff. On resume, verify the actual checkout, branch, commit, diff, and open
findings. Reuse valid evidence for the same inputs and run the missing checks.
In T3, each review or re-check uses a fresh `delegate_task`. Include the brief,
design, exact candidate path and SHA, acceptance criteria, test evidence, and
relevant prior findings in the request.

## Tasks

[TASKS.md](docs/TASKS.md) keeps one current status and next action for each
change in the work loop. Git state and worker reports remain the source of
truth. On resume, reconcile the board with them before acting.

- Open a `TASK-NNNN` entry before the first dispatch for a change. Each entry
  covers one observable change with one producer. Never reuse an ID.
- Name the task ID in every brief and worker report. The landing commit adds
  a `task: TASK-NNNN` line next to its `gates:` line.
- Only the orchestrator edits the board, apart from formatting work it assigns
  to the docs role. Workers return status, candidates, evidence, findings, and
  lessons in their reports and leave the board unchanged in every checkout.
- Update the entry when the step, iteration, candidate, open findings,
  blocking reason, or next action changes. The next action names one owner
  role and one concrete step.
- Increase the iteration when review findings return the change to design or
  implementation. A new entry for the same scope continues the count. After
  the third iteration, link the open issue that holds the remainder. A newly
  scoped loop gets its own entry that refers to the old one.
- Commit board changes on their own as docs-only commits, at least when a task
  opens, blocks, stops, or closes. Tracking records trigger no gate tier, so a
  landed tree that differs from the verified tree only in `docs/TASKS.md`,
  `docs/LESSONS.md`, or `docs/OPEN_ISSUES.md` reuses the candidate's evidence.
- Close a landed task with its landed commit and `gates:` line. Close a
  stopped task with the reason and any open issue.

## Checkout and landing

- Use one checkout for one active writer. Use separate worktrees for concurrent
  writers or work that will leave the shared checkout dirty for an extended
  period. Concurrent writers may share a clean checkout when their assigned
  paths are disjoint and their work can land without rebasing a dirty tree.
- Inspect `git status --short` and the starting commit before dispatching a
  writer. A T3 isolated handoff uses `delegate_task` with
  `isolation: "worktree"`. Commit required inputs first so the child can see
  them. The child works on its own branch and returns its path and commit for
  review before integration. In T3, use `t3_worktree_status` and
  `t3_worktree_list` to check the managed checkouts when needed.
- Stage explicit paths. Preserve unrelated changes and leave other writers'
  files in place. If a concurrent change blocks integration, isolate the work
  or hand it to infra. Check branch status and cleanliness before an
  authorized push. When a remote target exists, verify whether it has commits
  missing locally before choosing a plain push or integrating its changes.
- The public remote `origin` receives only `main` and release tags, never
  `refs/t3/*` or any other ref. Before each push, push `main` and the tags
  to a scratch bare repository and run `scripts/publish-scan` on it with
  the untracked `.env`, then run it on the remote after the push. Only the
  matches that [OI-0004](docs/OPEN_ISSUES.md) accepts may remain. The
  scan also accepts the `refs/pull/*` refs that GitHub serves for outside
  pull requests ([OI-0009](docs/OPEN_ISSUES.md)): it matches their
  contents, messages, and identities against the patterns like everything
  else, but leaves the identities of commits that only they reach out of
  the exact-set check, so the identities of `main` and the tags must still
  be exactly `CUTTLE_PUBLISH_IDENTITIES`.
- Before 1.0, the size of the change to users decides the version number
  `0.X.Y`, and the smallest number that fits is the right one:
  - `Y` (patch) for bug fixes and small improvements, such as a new
    control on an existing admin page, even though it adds something;
  - `X` (minor) for a substantial new capability, a change of the
    configuration or of the statistics schema that affects an upgrade or
    a downgrade, or the end of a platform's support.

  When the orchestrator asks the user to approve a release, it names the
  version and the reason for it. A pushed tag or a published release is
  never renumbered.
- GitHub releases of `neutrospec/cuttle` are drafts that only
  `windows-release.yml` creates, from a pushed tag or an approved
  dispatch. A draft is published with the user's approval after
  `scripts/release-asset-check` passes on it, without waiting for the
  outside tester; the check runs again after publication with the kept
  `SHA256SUMS`. The outside tester tests the published release's zips
  when
  [design 0011 D15](docs/design/0011-windows-platform.md#d15-outside-tester-and-milestone-close)
  asks for it. The steps are in the
  [Windows release assets](docs/design/0006-packaging-paths-and-lifecycle.md#windows-release-assets)
  procedure. Agents never upload or replace release assets, never create
  a release outside the workflow, never delete a published release, and
  delete a draft only by the approved step of
  [design 0011 D13](docs/design/0011-windows-platform.md#d13-release-assets).
- The tap `neutrospec/homebrew-tap` receives from agents only commits to
  `main` and one pull request branch `bump-cuttle-X.Y.Z` per release. Its
  `publish.yml` creates the `cuttle-X.Y.Z` release and tag and deletes
  the branch; agents never push tags or releases to the tap. Follow the
  [release procedure](docs/design/0006-packaging-paths-and-lifecycle.md#release-procedure),
  with the user's approval for each push and workflow dispatch. The
  one-time bootstrap first pushes the workflows commit to the tap's
  `main`, so that `publish.yml` is on the default branch, and only then
  opens the pull request. `scripts/publish-scan` cannot scan a commit
  range, and the tap serves `refs/pull/*` and canopy's bot commits, so
  before each push to the tap the orchestrator runs the check in that
  procedure from the main checkout's root instead. It applies
  `CUTTLE_PUBLISH_SCAN_PATTERNS` with `/usr/bin/grep -a -i -E` to
  `git log -p --format=%B origin/main..<ref>` and to the branch name,
  refuses a merge commit in that range, and requires every author and
  committer in it to be one of `CUTTLE_PUBLISH_IDENTITIES`. Push only when it prints
  `tap push check: pass`.

## Evidence by Git tree

Select the checks that cover the change. Run each applicable tier once per
tree with the designated inputs and environment. A ref move or fast-forward
can reuse evidence for the identical tree. A changed tree requires evidence
for the affected tiers. Report failed, skipped, and unrun checks explicitly.

| Tier | Trigger | Evidence |
| --- | --- | --- |
| T0 | Source, dependency, toolchain, or build changes | Formatting, lint, build, and unit tests as applicable to the selected stack. |
| T1 | Proxy protocol, routing, config, upstream, or metrics behavior changes, and changes to `scripts/` or `tools/release` | Deterministic integration tests with controlled endpoints and observable outcomes. |
| T2 | Client compatibility changes or milestone acceptance | End-to-end checks with the affected clients. Run the full milestone matrix at milestone close. |
| T3 | Throughput, latency, or resource-use claims | Repeatable measurements with the workload, environment, inputs, and raw results. |

The first implementation defines real gate commands in the design and gives
their invocation in the project documentation. For product changes, run the
commands on the candidate tree and record the evidence in the task report and
the final commit's `gates: <tiers> @ <tree-sha>` line. A same-tree evidence
commit can record results after commands have run. For docs-only changes, use
`gates: none @ <tree-sha>` and record any documentation checks directly.
Keep reports short for chores and include detailed evidence for milestones.

## Lessons

Read [LESSONS.md](docs/LESSONS.md) before starting any task. Every brief links
it.

- An agent that fails at the same thing twice, including a command or tool
  call, and must redo work appends an entry without waiting to be asked. It
  copies the entry into its report.
- A read-only worker puts the lesson in its report, and the orchestrator
  appends it. The orchestrator also records the lesson for a worker it cancels
  or finds repeating an action without progress.
- A worker in an isolated worktree commits the entry with its work. If that
  candidate does not land, the orchestrator carries the entry to the target
  branch. The orchestrator relays lessons that affect other active workers.
- Any agent may append. The docs role merges duplicates and fixes formatting
  without losing context. Only the orchestrator removes an entry that proved
  wrong or obsolete, and the commit message gives the reason.
- Resolve conflicting appends by keeping both entries in date order.
- Write each entry so another agent can avoid the failure without the original
  transcript. Include the exact command or tool call, the error, and the
  approach that worked.

## Local artifacts

Use generated fixtures and controlled test destinations. Keep credentials,
private keys, real traffic captures, and environment-specific artifacts outside
Git.
Tracked files never contain real usernames, machine-specific paths, real
private hostnames or addresses, local time zones, or names of private
projects. Documentation uses reserved example names and addresses or
clearly labelled placeholders. Keep real values in an untracked `.env` file
at the repository root; `.env.example` lists each variable with a
placeholder.
