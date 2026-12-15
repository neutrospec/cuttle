# Tasks

The orchestrator tracks each change in the work loop here. The
[task rules](../AGENTS.md#tasks) cover ownership, updates, and closing.

## Status values

| Status | Meaning |
| --- | --- |
| `design` | Research or design is in progress. |
| `implement` | The producer is making the change or fixing findings. |
| `test` | Gate or client evidence is being collected for a candidate. |
| `review` | A fresh reviewer is checking the candidate and its evidence. |
| `approval` | Review has passed. Approval or landing is pending. |
| `blocked` | Work waits on user input or an external dependency. The status line names it. |

Closed tasks are either landed or stopped.

## Entry format

```text
### TASK-NNNN — short title

- Milestone: M1.x or none
- Status: design
- Iteration: 1/3
- Workers: role and branch (never a local path or a tool-internal ID)
- Base: commit SHA
- Candidate: commit and tree SHA, or none
- Evidence: gate tiers with commands and results, or report links
- Findings: open findings with severity and owning step, or none
- Next action: owner role — one concrete step
```

A closed task becomes one line under Closed:

```text
- TASK-NNNN — short title — landed <commit>, gates: <tiers> @ <tree-sha>
- TASK-NNNN — short title — stopped: <reason>, OI-NNNN
```

## Active

### TASK-0069 — Release toolchain that survives a local Go update

- Milestone: none
- Status: implement
- Iteration: 1/3
- Workers: infra, branch from the commit after this entry
- Base: the commit after this entry; the user asked for it once the
  0.6.0 Homebrew release was done, which it is (TASK-0067 waits only on
  the outside tester)
- Scope: a Homebrew update moved the local Go to 1.27.5 and stopped
  `scripts/release-asset-check` for v0.6.0, which needs the pinned
  go1.27.4 (LESSONS 2026-12-15). The user approved two changes: the
  release preparation moves `pinnedGo` to the latest patch of its
  minor version, and the asset check and the binary scan fetch the
  pinned toolchain themselves through the go command, with its
  checksum verification, instead of requiring it first on `PATH`
- Candidate: none
- Evidence: none
- Findings: none
- Next action: infra — fetch the pinned toolchain in the release checks,
  move the pin to go1.27.5, and add the pin step to the release
  preparation

### TASK-0068 — Remote scan with outside pull requests

- Milestone: none (OI-0009)
- Status: review
- Iteration: 2/3
- Workers: infra, `t3/publish-scan-pull-refs` from `141f748`; a fresh
  reviewer
- Base: `141f748`
- Candidate: `2b4b906`, tree `4fe8ccf` (iteration 2, on `362b2df`)
- Evidence: the infra report on tree `e460b01`: `sh scripts/gate t0`
  and `sh scripts/gate t1` exit 0; `TestPublishScan` (13 subtests)
  runs in both; mutation proofs of the pull refs' content scan, the
  identity exclusion, the tag walk, and the ref pattern
- Findings: the review returned `362b2df`: BL-R1 (medium, privacy) —
  the identities of objects only `refs/pull/*` reach are in no check,
  so a maintainer's commit on an outside pull request could publish a
  private identity and still pass; the orchestrator confirmed that
  matching those identities, less the allowed ones, against the
  patterns fits the user's decision. BL-R2 (minor): `.env.example`
  still describes the identities as the exact set. BL-R3 (minor,
  pre-existing): commit header fields such as `mergetag` are in no
  count, recorded in OI-0009. OI-0004 rule 5 needs the amended scan
  text at landing, and X-R4 in OI-0006 is settled by the change
- Fixes: `identity text` matches the identities outside the allowed
  set, pull-only ones included, against the patterns (BL-R1);
  `.env.example` reworded (BL-R2); peeled `^{}` lines no longer count
  twice; `sh scripts/gate t0` and `t1` exit 0 on `4fe8ccf`;
  `TestPublishScan` has 18 subtests; mutations E–H killed
- Next action: reviewer — re-check the iteration 2 fixes

### TASK-0067 — Publish v0.6.0

- Milestone: none (TASK-0065 and TASK-0066)
- Status: test
- Iteration: 1/3
- Workers: orchestrator; the user
- Base: `b51f88b` (`Prepare the 0.6.0 changelog`), tree `d6b89f7`: the
  reviewed `[Unreleased]` entries of TASK-0065 and TASK-0066 stamped
  `0.6.0` with a summary
- Candidate: `b51f88b`, tagged `v0.6.0` (annotated, `cuttle 0.6.0`)
- Evidence: `go run ./tools/release notes 0.6.0` exits 0;
  `sh scripts/gate t0` passes on tree `d6b89f7`, with the Windows
  cross-checks; the pre-push scan of `main` and the tags in a scratch
  bare repository shows only the two matches OI-0004 accepts
- Pushed: `main` (`f3ac665`) and `v0.6.0` with the user's approval;
  the remote scan shows contents 1 and messages 1, the two OI-0004
  matches, and `refs 2 unexpected` and `identities 3 unexpected` from
  an outside pull request (OI-0009); `windows-test` run 49458839143
  passed; `windows-release` run 49458838987 made draft release
  482655011
- Assets: `scripts/release-asset-check v0.6.0` passes with Go 1.27.4
  first on `PATH` (the official archive, checksum checked, in a scratch
  directory, because the local Go is 1.27.5): both binaries verified
  at the tag with go1.27.4, the text scan and both binary scans clean,
  both zips reproduced identically, and both attestations verified.
  Kept `SHA256SUMS`:
  `cc39cd10f3c52d6878f3b67c0e8c368ffbe8e00b8fe1413fdb0a98bf2689439c  cuttle-0.6.0-windows-amd64.zip`
  and
  `0765b40877762142d71b72fdd689cdce42962cf359a43b8bbe5709bf19b97ca6  cuttle-0.6.0-windows-arm64.zip`
- Tap: `bump-cuttle-0.6.0` (`6f0bbc3`, only `url` and `sha256`, the
  bottle block dropped) passed the tap push check and was pushed with
  the user's approval; pull request #6 passed `audit` and `test-bot` on
  `macos-15` and `macos-26` with both bottle artifacts; `publish.yml`
  run 49461741972, dispatched with the user's approval, published the
  release `cuttle-0.6.0` with the `arm64_sequoia` and `arm64_tahoe`
  bottles, whose sums match the formula and whose attestations verify;
  the tap's `main` ends with `f22ba64` (`cuttle v0.6.0`, the tree of
  `6f0bbc3`) and `411dfe8` (`cuttle: add 0.6.0 bottle.`), the branch is
  gone, and the pull request is closed with a comment naming those
  commits
- Findings: none
- Machines: with the user's approval both instances took 0.6.0 from
  the `arm64_tahoe` bottle, after their files and statistics databases
  were kept beside them as `*.pre-060`; `cuttle check` passed on both,
  both services restarted, and each statistics database moved to
  version 3 with every row kept and no warning; through the edge, the
  proxy setup and the forward setup both reached the gateway instance's
  RD Gateway (`401` to `RDG_OUT_DATA`)
- Install check: `install-check.yml` run 49462386127, dispatched with
  the user's approval, passed on `macos-15`, `macos-26`, and `xcode-27`
  at the first attempt
- Next action: user — the outside tester's Part A on the 0.6.0 Windows
  draft, with the earlier drafts

### TASK-0060 — Publish v0.5.1

- Milestone: M6 (design 0013), the TASK-0059 fix
- Status: test
- Iteration: 1/3
- Workers: orchestrator; the user
- Base: `b193e3d` (`Prepare the 0.5.1 changelog`), tree `0b3c094`: the
  reviewed TASK-0059 `[Unreleased]` entry stamped `0.5.1` with a one-line
  summary
- Candidate: `b193e3d`, tagged `v0.5.1` and pushed with `main` (`1b00b91`)
  with the user's approval, after the pre-push scan showed only the two
  matches OI-0004 accepts; draft release for `v0.5.1` from
  `windows-release` run 46856766004
- Evidence: `go run ./tools/release notes 0.5.1` exits 0;
  `sh scripts/gate t0` passes on tree `0b3c094`, with the Windows
  cross-checks; the remote scan after the push showed only the two
  OI-0004 matches; `windows-test` run 46856762520 passed;
  `scripts/release-asset-check v0.5.1` passes: both binaries verified at
  the tag with go1.27.4, the text scan and both binary scans clean, both
  zips reproduced identically, and both attestations verified. Kept
  `SHA256SUMS`:
  `d93cbcebcbeb5f4caf24f9bd8e927ddba0c806693991aef405b90dd4ea125097  cuttle-0.5.1-windows-amd64.zip`
  and
  `82547e01b1dd8b03f99a47603b93586d1750d0ad3fbf9ca01f7e6b85122c7dcd  cuttle-0.5.1-windows-arm64.zip`
- Tap: `bump-cuttle-0.5.1` (`f20d545`, only `url` and `sha256`) passed the
  tap push check and was pushed with the user's approval; pull request
  #5 passed `audit` and `test-bot` on `macos-26` and on `macos-15` (rerun
  with the user's approval after the first attempt got no runner in
  15 min); `publish.yml` run 46861900706, dispatched with the user's
  approval, published the release `cuttle-0.5.1` with the `arm64_sequoia`
  and `arm64_tahoe` bottles, whose sums match the formula and whose
  attestations verify; the tap's `main` ends with `e638d78` (`cuttle
  v0.5.1`, the tree of `f20d545`) and `920aa7c` (`cuttle: add 0.5.1
  bottle.`), the branch is gone, and the pull request is closed with a
  comment naming those commits; `install-check.yml` run 46864649268
  passed on `macos-15`, `macos-26`, and `xcode-27` (rerun twice with the
  user's approval after two attempts got no runner in 15 min)
- Machines: with the user's approval both instances took 0.5.1 from the
  bottle, after their files and statistics databases were kept beside
  them as `*.pre-051`; `cuttle check` passed on both, both services
  restarted, the edge's `rdg` rule points at the gateway instance again,
  and a gateway request through the edge's forward reached the gateway
  instance's RD Gateway (`401`). The sandbox instance of the TASK-0059
  candidate is stopped and its directory, with its copy of the gateway
  key, deleted
- Findings: none
- Next action: user — RD3 on 0.5.1 (the second PC and the idle check)
  and RD2; then the outside tester's Part A on the 0.5.1 Windows draft

### TASK-0058 — Publish v0.5.0

- Milestone: M6 (design 0013)
- Status: test
- Iteration: 1/3
- Workers: orchestrator; the user and the outside tester
- Base: `1c05411`, tagged `v0.5.0` and pushed with `main` after the
  pre-push scan showed only the two matches OI-0004 accepts
- Candidate: draft release 465576113 for `v0.5.0` from `windows-release`
  run 46765680875 (build, smoke on both runners, attest, and release
  passed)
- Evidence: the remote scan after the push showed only the two OI-0004
  matches; `windows-test` run 46765677001 passed on both runners;
  `scripts/release-asset-check v0.5.0` passes: both binaries verified at
  the tag with go1.27.4, the text scan and both binary scans clean, both
  zips reproduced identically, and both attestations verified. Kept
  `SHA256SUMS`:
  `c7336597562f50fc0422cfdb5fedffd060e32ea1f55d1de4b54b21cc72006a65  cuttle-0.5.0-windows-amd64.zip`
  and
  `827c7efb2ffe2d1525b78914e3df2712f234921645529d5cdfa698995dea2265  cuttle-0.5.0-windows-arm64.zip`
- Tap: pull request #4 (`bump-cuttle-0.5.0`, `70763f7`) passed the tap
  push check, `audit`, and `test-bot` on `macos-15` (rerun after the
  first attempt got no runner in 15 min) and `macos-26`; `publish.yml`
  run 46772067272 published the release `cuttle-0.5.0` with the
  `arm64_sequoia` and `arm64_tahoe` bottles, whose sums match the formula
  and whose attestations verify; the tap's `main` ends with `2f7c0b0`
  (`cuttle v0.5.0`, the tree of `70763f7`) and `a2d6d69` (`cuttle: add
  0.5.0 bottle.`), the branch is gone, and the pull request is closed
  with a comment naming those commits; `install-check.yml` run
  46772490781 passed on `macos-15`, `macos-26` (rerun after the first
  attempt got no runner in 15 min), and `xcode-27`
- Machines: on 2026-12-02 the gateway and the edge took 0.5.0 from the
  bottle with the user's approval, after their files and statistics
  databases were kept beside them as `*.pre-050`; `cuttle check` passed on
  both existing files, both services restarted, the statistics databases
  moved to schema version 2 with their rows, and a request from the edge
  through its restricted rule reached the gateway (`action=upstream
  outcome=ok`)
- Findings: none
- Next action: user — device checks RD2 and RD3 on the deployment;
  then the outside tester's Part A on the 0.5.0 Windows draft

### TASK-0048 — Publish v0.4.0

- Milestone: none (design 0012)
- Status: blocked (waiting for the outside tester's Part A on the
  0.4.0 draft, 0011 D15)
- Iteration: 1/3
- Workers: orchestrator; the user and the outside tester
- Base: `8c6cfbe`, tagged `v0.4.0` and pushed with `main` after the
  pre-push and remote scans showed only the two matches OI-0004 accepts
- Candidate: draft release 464098858 for `v0.4.0` from `windows-release`
  run 46541985325 (build, smoke on both runners, attest, and release
  passed)
- Evidence: `scripts/release-asset-check v0.4.0` passes: both binaries
  verified at the tag with go1.27.4, the text scan and both binary scans
  clean, both zips reproduced identically, and both attestations
  verified. Kept `SHA256SUMS`:
  `c5a7fac76f77b8263aabe4cb0bd4ef5f2459071a0d903a229211bc9728242163`
  for `cuttle-0.4.0-windows-amd64.zip` and
  `fdd7ca984c18720cc476e14f1c5a2ff3970930300475a75bfe87e97025d9a2e8`
  for `cuttle-0.4.0-windows-arm64.zip`. The `windows-test` run
  46541985224 on `main` failed only `TestWatchProcessWindows` on the
  Arm64 runner (an exited PID could still be opened); `internal/sysx`
  is unchanged since 0.3.0, whose run passed (AY-R1)
- Tap: the bump branch `bump-cuttle-0.4.0` (`cuttle v0.4.0`, url and
  tarball sha256 only) passed the tap push check and opened PR #3;
  audit and test-bot (macOS 15 and 26) passed on `32f7d7f`; `publish.yml`
  run 46547065345 published the release `cuttle-0.4.0` with the
  arm64_tahoe and arm64_sequoia bottles and moved tap main to `3eb8e3e`
  and `036c0cf`; both bottles match the formula's sums and verify
  against the tap's `publish.yml` attestation on GitHub-hosted runners;
  PR #3 is closed with a comment; `install-check.yml` run 46547504538
  passed on all three jobs
- Findings: none
- Machines: both Macs run 0.4.0 from the tap, each with its old file
  kept as `config.toml.pre-040`. The edge's file is unchanged. The
  gateway's egress upstream gained its own list of the office Ethernet
  and Wi-Fi with `bind_private` and `failover_private`, and its PAC-direct
  rule gained `failover_private`; `cuttle check` reports no warning.
  After the restart a request from the edge to a name behind the egress
  proxy left the gateway through the office Ethernet first
  (`interface=<ethernet>`, `outcome=ok`), now that the Ethernet path is
  back
- Next action: user — send both Windows drafts (0.3.0 and 0.4.0), their
  kept `SHA256SUMS`, and the guide at each tag to the outside tester
  for Part A

### TASK-0043 — Publish v0.3.0

- Milestone: M5 (first Windows release, with design 0010's keys)
- Status: blocked (waiting for the outside tester's Part A, 0011 D15)
- Iteration: 1/3
- Workers: orchestrator; the user and the outside tester
- Base: `0c5e7a2`, tagged `v0.3.0` and pushed with `main` after the
  pre-push and remote scans showed only the two matches OI-0004 accepts
- Candidate: draft release 462001108 for `v0.3.0` from `windows-release`
  run 46212931499 (build, smoke on both runners, attest, and release
  passed)
- Evidence: `scripts/release-asset-check v0.3.0` passes: both binaries
  verified at the tag with go1.27.4, the text scan and both binary scans
  find nothing, both zips reproduce byte for byte, and both attestations
  verify. The downloaded `SHA256SUMS` equals the one the check printed.
  Kept `SHA256SUMS`:
  `2d7b570238b775cb63ecf67f218bc2315353552bd4681957709c3d79a7abc8af  cuttle-0.3.0-windows-amd64.zip`
  and
  `d69bc0ead180d46e951d9c4daf1b6333da45c755a32bd26ddef903f1280ba0bf  cuttle-0.3.0-windows-arm64.zip`
- Tap: pull request #2 (`bump-cuttle-0.3.0`, `ad2d392`) passed the tap
  push check, `audit`, and `test-bot` on `macos-15` and `macos-26`;
  `publish.yml` run 46218911632 published the release `cuttle-0.3.0` with
  the `arm64_sequoia` and `arm64_tahoe` bottles, whose attestations
  verify; the tap's `main` ends with `2c24530` (`cuttle v0.3.0`, the
  tree of `ad2d392`) and `74b5af7` (`cuttle: add 0.3.0 bottle.`), the
  branch is gone, and the pull request is closed with a comment naming
  those commits; `install-check.yml` run 46219096677 passed on
  `macos-15`, `macos-26`, and `xcode-27`, pouring the expected bottles
  with attestations verified
- Machines: the gateway and the edge run 0.3.0 from the bottle after
  `cuttle check` passed on their existing files; each then got its new
  file (kept beside it as `config.toml.pre-030`), passed `cuttle check`,
  and was reloaded. The gateway's PAC-direct rule now has
  `resolved_cidrs`, `allow_remote_private`, and `bind_private`, with the
  third-party suffixes in a rule of their own before it (0010 D13); the
  edge's restricted rule has `resolved_cidrs`
- G5 so far: from the edge, a PAC-direct private address that only the
  gateway's default route covers loaded through the chain (302 and 200),
  and the gateway logged `source=remote`, the PAC-direct rule, the rule's
  first interface, and `resolved`; a name outside every list and prefix
  took the edge's own route (`rule=default`). PAC-direct names whose
  addresses no route of the gateway reaches today timed out on both of
  the rule's interfaces, which a bound probe on the gateway confirms. The
  user's check through the browser loaded a name of the network that the
  gateway sends to its egress proxy; the PAC-direct name case waits for a
  name the gateway can reach. Results are in the compatibility matrix
- Findings: none
- Next action: user — send the zip for the tester's machine, the kept
  `SHA256SUMS`, and the guide at the tag to the outside tester for Part A

## Closed

The history was rewritten on 2026-11-25 (TASK-0003) to remove local
information. The `gates:` lines of the 25 commits before the TASK-0002
landing merge `7e791a4`, all except the TASK-0002 branch commits `918cdfd`,
`ca4d3a4`, and `a493a4a`, name pre-rewrite trees. The tree IDs below are the
rewritten ones.

The unpushed history after `a5cee7c` was rebuilt on 2026-11-28
(TASK-0030) so that design 0010 carries only its generalized deployment
description; the TASK-0027 merge became the single commit `2bb768d`, and
the IDs below are the rebuilt ones. The reviewed trees `d25e6fd`
(TASK-0027), `cfa1a32` (TASK-0028), and `ff55892` (TASK-0029) predate the
rebuild, so each landed tree also differs from its reviewed tree in that
description; no gate reads design records.

- TASK-0066 — Settle the TASK-0065 review findings — landed `e5b9181`
  (cherry-picked from `70b573a`), gates: T0 T1 T2 @ `fecfc55`, the
  reviewed tree; the landed tree differs from it only in
  `docs/TASKS.md`; the review approved with three nits, BK-R1–BK-R3 in
  OI-0006, after rerunning T1, `admin-check`, and two mutations and
  probing every migration path; settled BD-R1–BD-R3, BD-R5,
  BJ-R1–BJ-R5, and Q-R4; iteration 1 of 3
- TASK-0065 — Statistics per forward — landed `22bf1c9` (the design,
  from `ddfb933`), `836c260` (the user's approval of the prototype on
  2026-12-15), and `0734f8a` (cherry-picked from `baa3cd4`), gates: T0
  T1 T2 T3 @ `fbd6381`, the reviewed tree; the landed tree differs from
  it only in `docs/TASKS.md`; S14 took 3.15 s for 2,160,000 rows, under
  the 5 s limit; the review approved with two minor findings and three
  nits, BJ-R1–BJ-R5 in OI-0006, after rerunning T1, `admin-check`, and
  the benchmark and probing a cancelled migration, a locked database,
  leftover WAL files, and a race with an older binary; settled BF-R1;
  iteration 1 of 3; the next release carries the statistics downgrade
  note of the `[Unreleased]` changelog
- TASK-0064 — Quick start guides — landed `e031c59` and `f642f65`
  (cherry-picked from `6a7ddd4` and `3d5805f`), gates: none @ `465adf9`,
  the fixed tree; each landed file equals the candidate's; the review
  approved `6a7ddd4` after rerunning the guides in a sandbox, with three
  minor findings and three nits, all fixed in `3d5805f`; iteration 2 of 3
- TASK-0063 — Record RD3's completion and the proxy setup for Windows
  App — landed `bdd042b` and `c6cfdc6` (cherry-picked from `cb4f3e0` and
  `16ed422`), gates: none @ `2eb12b0`, the re-checked tree; each landed
  file equals the candidate's; the review of `cb4f3e0` returned one major
  (W6 recorded in the wrong setup), two minor, and four nits, and the
  re-check found all fixed; settles OI-0006 BI-R4; iteration 2 of 3
- TASK-0062 — Record the deployment check and correct the guides —
  landed `65e721c` and `b192012` (cherry-picked from `d2a2f47` and
  `8111649`), gates: none @ `255db81`, the fixed tree; each landed file
  equals the candidate's; the review approved `d2a2f47` with one medium
  (W6 missing from the rest of RD3 in the roadmap), one minor, and three
  nits, all fixed in `8111649`; the review built v0.5.1 from the tag and
  the guide's `gh attestation verify` passed on both zips; iteration 2
  of 3
- TASK-0061 — Rewrite the README for users — landed `2379573` and
  `475a22a` (cherry-picked from `ef392d6` and `d63e1d5`), gates: none @
  `c916d38`, the fixed tree; the landed README equals the candidate's;
  the review approved `ef392d6` with one medium (a deployment claim
  without a record, which TASK-0062 added in the same landing), three
  minor, and three nits, all fixed in `d63e1d5`; iteration 2 of 3
- TASK-0059 — Keep RD Gateway data packets within the client's buffer —
  landed `4de5138` (cherry-picked from `f95e3b9`), gates: T0 T1 @
  `c1f017e`, the reviewed tree; the landed tree differs from it only in
  `docs/TASKS.md`; the review approved with one nit, the cause stated
  before a device check, which the RD3 rerun on the candidate settled:
  in a sandbox instance at the gateway, one Windows App session moved
  3.1 MB in its first 64 s with no buffer error and no reconnect;
  iteration 1 of 3
- TASK-0057 — v0.5.0 release preparation — landed `500040c` and
  `eec68b9` (cherry-picked from `4a48e07` and `3d56f62`) and `136ed35`
  (the review's four wording findings fixed at landing), gates: T0 T1 @
  `1958570`, run on the landed tree, with `tools/release notes 0.5.0`
  exiting 0 and its links at `v0.5.0`; the review approved `3d56f62`;
  iteration 1 of 3
- TASK-0056 — Windows CI failures after the M6 push — landed `7ede854`
  (cherry-picked from `4a10737`), gates: T0 T1 @ `08a1e27` (the landed
  tree differs in tracking records); the reviewer reran T0 and the two
  tests, and showed the new elapsed bound catching an early give-up;
  iteration 1 of 3; follow-up BH-R1 in OI-0006; the next `windows-test`
  run is the Windows evidence
- TASK-0055 — M6.5 WebSocket transport — landed `421b2cc` and `f753865`
  (cherry-picked from `93904d0` and `cb3c8b2`) and `08637f0` (the guide
  and the compatibility record, docs only), gates: T0 T1 @ `54295e3` for
  the candidate, and T0 T1 T2 @ `077535a` for the landed tree with M6.4
  (go1.27.4, Chrome 158.0.8127.37); the reviewer reran T0, T1, repeated
  race runs, and three mutations; device check RD1 run again against
  `cb3c8b2` showed Windows App taking the WebSocket form; iteration 1 of
  3; the user revised Q3 on 2026-12-02; follow-ups BG-R1–BG-R6 in OI-0006
- TASK-0054 — M6.4 admin pages and the RD Gateway guide — landed
  `2fb62cf` (the prototype, approved by the user on 2026-12-02),
  `292ec7c` and `b49a622` (cherry-picked from `d871f86` and `3937d29`),
  and `9c75fa7` (the review's F1 and F2: the guide brought up to device
  check RD1 and 0013's one-instance example, docs only), gates: T0 T1 T2
  @ `6b0d350` (the landed tree differs in tracking records, the
  compatibility record of RD1, the 0013 status line, and the docs of
  `9c75fa7`); iteration 1 of 3; settled BA-R2, BB-R5, BD-R4, and BE-R1;
  follow-ups BF-R1–BF-R5 in OI-0006; the 0011 D11 change puts the next
  release under the outside tester (0011 D15)
- TASK-0053 — M6.3 `rd-gateway` handoff — landed `ef29770`, `1bb5ba1`,
  `3845658`, and `bf044f4` (cherry-picked from `7edbbab`, `4ca1d99`,
  `bf2b26a`, and `f4b47c5`), gates: T0 T1 T2 @ `3bb17e6` (the landed tree
  differs in tracking records and the 0013 status line); iteration 2 of
  3: the review found the statistics `action` CHECK refusing
  `rd-gateway` (F1) and the Overview failing on it (F2); the
  orchestrator decided a schema step to `user_version` 2, and the
  re-check approved it with probes of a locked database, a cancelled
  migration, and leftover WAL files; settled BB-R1–BB-R4 and BB-R6;
  follow-ups BC-R1 and BD-R1–BD-R5 in OI-0006; the next CHANGELOG
  carries the statistics downgrade note
- TASK-0052 — M6.2 RD Gateway endpoint — landed `ff4a6e2` and `5f62e24`
  (cherry-picked from `b9e1bf8` and `d291a22`) and `5c67116` (the 0013
  status, docs only), gates: T0 T1 @ `1bdbc28` (the landed tree differs
  in tracking records and the status line); the reviewer reran T0, T1,
  repeated race runs, and the seven mutation proofs; iteration 1 of 3;
  settled AZ-R2–AZ-R4 and BA-R1; follow-ups BB-R1–BB-R6 in OI-0006
- TASK-0051 — M6.1 forward — landed `032d49a` and `790292e`
  (cherry-picked from `9ea9cd4` and `4177bad`) and `792dc2f` (the
  review's F2: the 0011 D1 row and the 0013 status, docs only), gates:
  T0 T1 @ `acff53e` (the landed tree differs in tracking records and the
  two record lines); the reviewer reran T0, T1, and mutations of the
  forward and proxy source checks and of the port policy; iteration 1
  of 3; follow-ups BA-R1 and BA-R2 in OI-0006; the next release needs
  the outside tester (0011 D15)
- TASK-0050 — RD Gateway relay: research 0005 and design 0013 — landed
  `588929d` (research 0005 as first written) and `3d1aae1` (design 0013,
  the M6 roadmap section, and the research corrections, squashed),
  gates: none @ `aa6e99f` (the landed tree differs in the 0013 status
  line and index row and in tracking records); iteration 2 of 3; the
  user decided on 2026-12-01: accept any credentials, one DNS name
  through a hosts entry, WebSocket only if a device check needs it, a
  general forward, admin pages after a prototype, the `mstsc` check on
  the user's own Windows PC, and M6 ahead of M3.2 and M3.3; follow-ups
  AZ-R1–AZ-R4 in OI-0006; M6.1 (the forward) follows
- TASK-0049 — Windows `WatchProcess` on an exited process — landed
  `1c0af3a` (cherry-picked from `4906080`) and `5b9f29c` (the review's
  wording finding F1, docs only), gates: T0 T1 @ `c7bf4a2` (the landed
  tree differs only in tracking records and the 0011 D8 sentence), and
  `windows-test` run 46560954482 on `83d8d2c` passed on both runners,
  248 tests each with `TestWatchProcessWindows`, `TestOpenHandleWatch`,
  and `TestWindowsLiterals` run; iteration 1 of 3; settled AY-R1; the
  next release after 0.4.0 needs the outside tester (0011 D15)
- TASK-0047 — v0.4.0 release preparation — landed `65fc335` and
  `6822642` (fast-forward) and `0d219df` (the review's four wording
  findings fixed at landing), gates: T0 T1 @ `1d61820`, run on the
  landed tree, with `tools/release notes 0.4.0` exiting 0 and its 9
  links at `v0.4.0`; the review approved `6822642`; iteration 1 of 3;
  follow-up AX-R1 in OI-0006
- TASK-0046 — Design 0012 stage B: demotion rechecks — landed `7b6db81`
  and `b3db205` (cherry-picked from `6d23041` and `008c0cc`), gates: T0
  T1 @ `7a0108c`, T2 @ `09f90e6`, which the re-check judged still valid
  since no admin code changed (the landed tree differs from `7a0108c`
  only in `docs/TASKS.md`); iteration 2 of 3; the first review's
  findings (a cap warning without the key, overlapping rechecks after
  a reload, doc nits) were fixed in `008c0cc` and re-checked; settled
  AV-R1, AV-R2, and AV-R5; follow-up AW-R1 in OI-0006; the device
  check X1 waits for the user
- TASK-0045 — Design 0012 stage A: `bind_private` on upstreams and
  `failover_private` — landed `c52daf5` (fast-forward), gates: T0 T1 T2
  @ `5fdb0fb` (differs from the landed tree only in `docs/LESSONS.md`);
  the review approved with three records findings: the downgrade note
  and the 0012 status line were fixed in `c9beffc` (docs only), and the
  settled OI-0006 items stay marked in place as earlier tasks did;
  iteration 1 of 3; settled V12, AJ-R4, AL-R1, AL-R3, AV-R3, AV-R4,
  AV-R7, and AV-R8
- TASK-0044 — Interface failover for upstreams on private addresses:
  design 0012 — landed `6689149`, gates: none @ `e806765` (the landed
  tree differs from the reviewed tree `d6927b1` in the status line and
  index row, and in tracking records); iteration 2 of 3; the user chose
  a separate key `failover_private` (Q1), a 5 min recheck cap (Q2), the
  `sudo` device steps at run time (Q3), and documenting partial path
  failures; follow-ups AV-R1–AV-R8 in OI-0006; stages A (TASK-0045)
  and B follow
- TASK-0042 — v0.3.0 release preparation — landed `22837a2` (the
  candidate `3636403` with the review's three README findings fixed at
  landing), gates: T0 @ `c840e56`, run on the landed tree; the reviewed
  tree `56fc82b` passed T0; iteration 1 of 3; follow-up AU-R1 in OI-0006
- TASK-0041 — Refuse an unusable `XDG_RUNTIME_DIR` in the client
  commands — landed `cfd7401` (one commit onto `main` after TASK-0040, with
  the checklist A4 wording), gates: T0 T1 @ `2aea6e8`, run on the landed
  tree; the reviewed tree `7d12b12` passed T0 and T1; iteration 1 of 3;
  follow-ups AT-R1–AT-R5 in OI-0006
- TASK-0040 — M5.6 release tooling — landed `d73456e`, gates: T0 T1 @
  `7f35318` (landed tree differs only in tracking records); iteration 2
  of 3; the H17 dry run passed on 2026-11-29 (`windows-release` run
  46202843327 on `main` at `df9dbc6`: build and smoke passed on both
  runners, smoke with the `S-1-5-11` grant refused and `stats` `enabled`,
  attest and release skipped, no release created), and the rest of H17
  follows at the first tag; follow-up AS-R1 in OI-0006
- TASK-0039 — M5.7 Windows CI — landed `717fb13`, gates: T0 T1 @ `9ec1bea`,
  T0 on the landed tree, which differs only in documentation and tracking
  records; iteration 1 of 3; H18 passed after the push of `main` at
  `df9dbc6` on 2026-11-29 (`windows-test` run 46181141796: 234 passed,
  0 failed, and 129 top-level tests skipped on each runner, every skip
  with its reason); follow-ups AR-R1–AR-R5 in OI-0006
- TASK-0037 — M5.5 Windows guide — landed `5c9de19`, gates: none @ the landed
  tree (docs only; T0 passes on it); iteration 2 of 3; follow-ups
  AP-R1–AP-R2 and AQ-R1–AQ-R3 in OI-0006, AQ before the first Windows
  release
- TASK-0038 — Windows wording in the admin UI and CLI — landed `b9b6eb6`,
  gates: T0 T1 T2 @ `8490503` (landed tree differs only in tracking
  records); iteration 1 of 3; follow-ups AO-R1–AO-R2 in OI-0006
- TASK-0036 — M5.4 interface selection unavailable on Windows, and
  wording — landed `96622e1`, gates: T0 T1 T2 @ `7a14ab1`, T0 on the landed
  tree, which differs only in documentation and tracking records;
  iteration 1 of 3; follow-ups AN-R1–AN-R4 in OI-0006
- TASK-0035 — M5.3 stop request and shutdown — landed `ca93550` (one commit
  onto `main` after TASK-0034), gates: T0 T1 T2 @ `fcbd1c3`, run on the
  landed tree; the reviewed tree `c1e48ac` passed T0 and T1; iteration 1
  of 3; the orchestrator approved that a signal after a stop request
  exits at once; follow-ups AM-R1–AM-R2 in OI-0006
- TASK-0034 — 0010 stage D: `bind_private` — landed `77b1f19` (one commit
  onto `main` after TASK-0033), gates: T0 T1 T2 @ `5d205cf`, run on the
  landed tree; the re-checked tree `f4092b4` passed the same tiers;
  iteration 2 of 3; follow-ups AL-R1–AL-R3 in OI-0006
- TASK-0033 — M5.2 file security and the control socket — landed
  `9a26012` (one commit onto `main` after TASK-0031), gates: T0 T1 T2 @
  `b4c5f54`, run on the landed tree; the reviewed tree `97e0b5f` passed
  T0 and T1; iteration 1 of 3; the Windows-only H5 tests run with M5.7's
  CI; follow-ups AK-R1–AK-R5 in OI-0006
- TASK-0031 — 0010 stage C: `allow_remote_private` — landed `d51ccd1`
  (one commit onto `main` after TASK-0032), gates: T0 T1 T2 @ `cb6d7d5`,
  run on the landed tree; the reviewed tree `7234303` passed the same
  tiers; iteration 1 of 3; follow-ups AJ-R1–AJ-R6 in OI-0006
- TASK-0032 — M5.1 Windows build and seams — landed `a4d6339` (one
  commit onto the rebuilt `main`), gates: T0 T1 @ `6616786`, T0 on the
  landed tree `a92e53e`, which differs only in documentation and tracking
  records landed meanwhile; iteration 1 of 3; the binary scan with the
  real patterns finds nothing in either Windows binary, and a control
  text is found; follow-ups AI-R1–AI-R4 in OI-0006
- TASK-0030 — Generalize the 0010 deployment description and rebuild
  unpushed history — landed: `main` rebuilt from `a5cee7c` to `a0b188a`,
  24 commits, with the design branch commits no longer reachable; gates:
  T0 on the rebuilt TASK-0029 tree `1fc2505`, otherwise none; iteration 2
  of 3; the scan of the rebuilt `main` with the tags shows only the two
  matches OI-0004 accepts

- TASK-0029 — 0010 stage A: `resolved_cidrs` — landed `1224f6c`
  (squashed), gates: T0 T1 T2 @ `ff55892`, T0 on the landed tree
  `1fc2505`, which differs only in documentation landed meanwhile, in
  tracking records, and in the 0010 description; iteration 1 of 3; follow-ups AH-R1–AH-R3 in OI-0006
- TASK-0028 — Windows support: research 0004 and design 0011 — landed
  `1e6a8b7` (squashed), gates: none @ `cfa1a32` (landed tree differs in
  tracking records and the 0010 description); iteration 3 of 3; the user decided GitHub release
  assets, no signing, and an outside Windows tester; on 2026-11-28 the
  user answered 0011 Q1–Q4: test the draft's zips, build the Windows CI
  job, attach no macOS binaries, enable immutable releases; follow-ups
  AG-R1–AG-R4 in OI-0006; M5.1 starts after TASK-0029
- TASK-0027 — PAC-equivalent gateway routing: design 0010 — landed
  `2bb768d`, gates: none @ `d25e6fd` (landed tree differs in tracking
  records and the 0010 description); iteration 3 of 3; the user answered Q1 (build
  stage D) and Q2 (accept, with the D13 split and `ports = [443]`);
  follow-ups AF-R1–AF-R8 in OI-0006
- TASK-0026 — Prebuilt bottles from the tap's CI — landed `25532f7`,
  gates: none @ `fc01320`; tap `main` `855bebe` with the `cuttle-0.2.0`
  release (`arm64_sequoia`, `arm64_tahoe`, attested); `install-check.yml`
  poured them on macOS 15.8.2, 26.7.2, and 27.0.1; the user's service
  runs 0.2.0 reinstalled from the `arm64_tahoe` bottle after `cuttle
  check`; iteration 2 of 3, AE-R1 open in OI-0006
- TASK-0025 — Publish v0.2.0 — landed: `main` and `v0.2.0` (`e61543e`)
  pushed to `neutrospec/cuttle`, tap `bcec56d`, gates: none @ `6d08a01`;
  the pre-push and remote scans show only the two matches OI-0004
  accepts; `brew test` and `brew audit --strict` pass from the tap, and
  the user's service runs 0.2.0 after `cuttle check`
- TASK-0024 — v0.2.0 release preparation — landed `924253d`, gates: T0 T1
  T2 @ `dc09c81` (landed tree differs only in tracking records), with the
  review's three changelog fixes in `30dcabf` (gates: none); iteration 1
  of 3
- TASK-0023 — M4.4 E: dashboard integration and the M4 browser check —
  landed `af413fe`, gates: T0 T1 T2 @ `3ad5d43` (landed tree differs only in
  tracking records); iteration 1 of 3; the implementer and the reviewer
  each ran T0, T1, and `scripts/admin-check` (W1–W26) on `3ad5d43`, which
  holds every M4 stage, so M4 closes on that tree; follow-ups AD-R1–AD-R5
  in OI-0006
- TASK-0021 — M4.2 C: rules and upstreams — landed `d784fcf`, gates: T0 T1 T2 @
  `c38c5d1` (landed tree differs only in tracking records); iteration 2 of
  3; follow-ups AC-R1–AC-R4 in OI-0006
- TASK-0022 — M4.3 D: interfaces, proxy, remote clients, general, account —
  landed `68d788c`, gates: T0 T1 T2 @ `412f9d0` (landed tree differs only in
  tracking records); iteration 1 of 3; follow-ups AB-R1–AB-R10 in OI-0006
- TASK-0020 — M4.1 B1: save pipeline, review, and Advanced restore —
  landed `e99f703`, gates: T0 T1 T2 @ `c5004d2` (landed tree differs only
  in tracking records); iteration 1 of 3; follow-ups AA-R1–AA-R8 in
  OI-0006
- TASK-0019 — M4.1 B2: admin shell, visual system, and script core —
  landed `8cba20a`, gates: T0 T1 T2 @ `afc5a18` (landed tree differs only in
  tracking records); iteration 2 of 3; follow-ups T-R1–T-R3 in OI-0006
- TASK-0018 — M4.1 A: configuration model and canonical writer — landed
  `63e8090`, gates: T0 T1 @ `5f0459f` (landed tree differs only in tracking
  records); iteration 1 of 3; follow-ups Z-R1–Z-R9 in OI-0006
- TASK-0017 — M4 design: full configuration in the web admin — landed
  `0167a58`, gates: none @ `4b8d4a7`; reviewed tree `dc39942` (iteration 3
  of 3); prototype approved by the user; follow-ups Y-R1–Y-R5 binding for
  task B1 in OI-0006
- TASK-0016 — Publish v0.1.0 — landed: `main` and `v0.1.0` (`8b6acea`)
  pushed to `neutrospec/cuttle`, tap `c54ee0c`, gates: none @ `4c76d26`;
  the remote scan shows only the two accepted matches (OI-0004); final P8
  passed and the user's service runs (OI-0003)
- TASK-0015 — M3.1 Homebrew formula and service — landed `d9eeb98`, gates:
  T0 T1 @ `5d9525a`; reviewed tree `82d51e5` (iteration 2 of 3); service
  checks passed with a throwaway tap; final P8 after publication in
  OI-0003; follow-ups X-R1–X-R5 in OI-0006
- TASK-0013 — M2.3 dashboard and M2.4 settings — landed `46b9f43`, gates: T0 T1
  @ `3bf5e4b`; reviewed tree `9825b25` (iteration 1 of 3); A10 headless
  Chrome check passed on the candidate; follow-ups U-R1–U-R5 in OI-0006
- TASK-0014 — M1 client check run — landed `6cec471`, gates: none @
  `66623ad`; every M1 case passes with headless Chrome 158 and curl; the
  LNA observation returns the 0003 D11 decision to the user (OI-0006 V6)
- TASK-0012 — M1 close: mockenv and the client check tooling — landed
  `169df68`, gates: T0 T1 @ `607aa63`; reviewed tree `ae46bcd` (iteration
  1 of 3); follow-ups S-R1–S-R2 in OI-0006; the client check run is
  TASK-0014
- TASK-0010 — M2.1 statistics — landed `3b3a836`, gates: T0 T1 @ `9bfd095`;
  reviewed tree `2d0b06c` (iteration 1 of 3); follow-ups Q-R1–Q-R8 in
  OI-0006
- TASK-0011 — M2.2 admin access — landed `d5f3603`, gates: T0 T1 @ `21c216f`;
  reviewed tree `dc68654` plus the P-R1 test fix (tree `04d8845`),
  iteration 1 of 3; follow-ups P-R2–P-R7 in OI-0006
- TASK-0009 — M1.5 interface selection implementation — landed `3355992`,
  gates: T0 T1 @ `e15583a`; reviewed tree `36a2c83` (iteration 2 of 3);
  follow-ups O-R1 and the cgo gate fix in OI-0006; device check I20 in
  OI-0008
- TASK-0008 — M1.5 interface selection: research and design — landed
  `fcaebe2`, gates: none @ `9216e50`; reviewed tree `4033ed7` (iteration 3
  of 3); landing fixes in `c436cfa`; follow-ups K-R2 and K-R4 in the M1.5
  brief, K-R5 in OI-0008
- TASK-0007 — M1.4 live operation — landed `106ecd7`, gates: T0 T1 @
  `be7aceb`; reviewed tree `b1febdc` (iteration 2 of 3); follow-ups
  M-R1–M-R4 in OI-0006
- TASK-0006 — M1.3 upstreams and chaining — landed `f53073d`, gates: T0 T1 @
  `6739d92`; reviewed tree `ad5772e` (iteration 3 of 3); follow-ups W-R1–W-R2
  in OI-0006
- TASK-0005 — M1.2 exposure controls — landed `3910ad3`, gates: T0 T1 @
  `9a71cff`; reviewed tree `a9c8992` (iteration 3 of 3); follow-ups G1–G2
  in OI-0006
- TASK-0004 — M1.1 direct and block for local clients — landed `a5b9f02`,
  gates: T0 T1 @ `28f3eca`; reviewed tree `f1e6202` (iteration 3 of 3);
  follow-ups Z1–Z4 and R5 in OI-0006
- TASK-0003 — Remove local information from the tree and history — landed
  `ff51d00`, gates: none @ `8fe2aef`; history of `main` rewritten (tip tree
  `59d2a07` unchanged); iteration 3 of 3; follow-ups K1–K4 in OI-0004
- TASK-0002 — Generalize terminology for a public project — landed
  `7e791a4`, gates: none @ `04c249a`; reviewed tree `bb9dc18` (iteration 2
  of 3); follow-ups W1–W3 in OI-0006
- TASK-0001 — Revise goals and design for chaining, admin, packaging, and
  mocks — landed `dc52251`, gates: none @ `c282643` (pre-rewrite
  `13b7b99`); reviewed tree `6042b86` (pre-rewrite `1f62d55`, iteration 3
  of 3); follow-ups in OI-0006
