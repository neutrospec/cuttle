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

The outside tester's Part A (M5) and the `mstsc` check RD2 (M6) are
tracked in the [roadmap](ROADMAP.md).

### TASK-0072 — Publish v0.7.0

- Milestone: none (TASK-0071, issue #2)
- Status: test
- Iteration: 1/3
- Workers: orchestrator
- Base: `4d360d5` (`Close TASK-0071`), with the reviewed `[Unreleased]`
  entry stamped `0.7.0`
- Candidate: `1b36a2c`, tree `bc35018`, tagged `v0.7.0` (annotated,
  `cuttle 0.7.0`)
- Evidence: `go run ./tools/release notes 0.7.0` exits 0;
  `sh scripts/gate t0` passes on tree `bc35018`, with the Windows
  cross-checks; the pre-push scan shows only the two matches OI-0004
  accepts
- Pushed: `main` (`1b36a2c`) and `v0.7.0`; the remote scan shows the
  same two matches and nothing else; `windows-test` run 51196578097
  and `windows-release` run 51196577312 passed
- Assets: `scripts/release-asset-check v0.7.0` passes on draft release
  493718176 with go1.27.5; both zips reproduced identically and both
  attestations verified; the draft was then published as Latest, and
  the published check passes with the kept `SHA256SUMS`:
  `378f1fb18b8e7eed9403a43acabd6c648aba88b02abf8d63f89ba1ca79e6368f  cuttle-0.7.0-windows-amd64.zip`
  and
  `083d04fba546aa0dae5dbede470439eb70e1827b4c156d523d9dbeac9b382252  cuttle-0.7.0-windows-arm64.zip`
- Tap: `bump-cuttle-0.7.0` (`07c9208`, only `url` and `sha256`, the
  bottle block dropped) passed the tap push check and is pull request
  #7; `test-bot` passed on `macos-26`; on `macos-15` GitHub had no
  runner in three attempts, each cancelled after 15 minutes. The user
  then ended macOS 15 support (TASK-0073), and the branch was
  rebased on the tap's new `main` as `9459a0f`, with the same formula
- Findings: none
- Approval: on 2026-12-23 the user approved the whole release at once:
  the push of `main` and `v0.7.0`, the tap branch and pull request,
  `publish.yml` and `install-check.yml`, closing the pull request, the
  publication of the Windows draft after its asset check, and the
  upgrade of both machines; a failed check stops the release
- Next action: orchestrator — dispatch `publish.yml` once `test-bot`
  passes on `9459a0f`

### TASK-0073 — End macOS 15 support

- Milestone: none
- Status: review
- Iteration: 1/3
- Workers: orchestrator; reviewer
- Base: `4248497`, and the tap's `411dfe8`
- Candidate: the tap's `b2ad2cd`, pushed to its `main` with the user's
  approval after the tap push check, and the commit that adds this
  entry
- Evidence: docs and tap CI only, `gates: none`; the new `test-bot` run
  51206331626 has the `macos-26` job alone
- Findings: none yet
- Context: on 2026-12-23 the user asked whether macOS 15 support was
  worth it while its runner held up 0.7.0, chose to drop the bottle, and
  then to end the support of macOS 15 for good; the formula does not
  refuse it, but no release is tested there. The first review was
  cancelled for the wider decision
- Next action: reviewer — check the tap change and the documents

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

- TASK-0071 — Forwards page traffic over a chosen window — landed
  `efaaba0` (the design, cherry-picked from `2f196ca`), `c2b9cc1` (the
  user's approval of the prototype), and `ebfd3fe` (cherry-picked from
  `0c831cc`), gates: T0 T1 T2 @ `d48a4dd`, the reviewed tree; the landed
  tree differs from it only in `docs/TASKS.md`; for issue #2, which
  stays open until a release has it; the review approved after rerunning
  the three tiers, 17 mutations, and 90 page comparisons with the base,
  with the nit BP-R1 (OI-0006); iteration 1 of 3
- TASK-0070 — Windows releases published before the outside tester's
  check — landed `6e64ee3` (cherry-picked from `4ab69aa`), gates: none @
  `c5ce38a`, the reviewed tree; the landed tree differs from it only in
  `docs/TASKS.md`; the review approved with nits BO-R1, BO-R3, and BO-R4
  (OI-0006) and BO-R2, the old step numbers in the settled AG-R3 and
  AQ-R3, which stay as dated history; iteration 1 of 3
- TASK-0067 — Publish v0.6.0 — landed: `main` (`f3ac665`) and `v0.6.0`
  (`b51f88b`), tap `f22ba64` and `411dfe8`, gates: none @ `d6b89f7`; Windows
  draft release 482655011 published on 2026-12-15 with the user's approval,
  without the outside tester's Part A (the user's decision; TASK-0070
  records it); `scripts/release-asset-check --published` then passed with
  the kept `SHA256SUMS`: immutable, both zips reproduced identically, both
  attestations verified
- TASK-0060 — Publish v0.5.1 — landed: `main` (`1b00b91`) and `v0.5.1`
  (`b193e3d`), tap from `bump-cuttle-0.5.1`, gates: none @ `0b3c094`;
  Windows draft release 466109019 published on 2026-12-15 with the user's
  approval, without the outside tester's Part A (the user's decision;
  TASK-0070 records it); `scripts/release-asset-check --published` then
  passed with the kept `SHA256SUMS`: immutable, both zips reproduced
  identically, both attestations verified; RD2 stays open under M6 (ROADMAP)
- TASK-0058 — Publish v0.5.0 — landed: `main` and `v0.5.0` (`1c05411`), tap
  from pull request #4, gates: none @ `1f8c584`; Windows draft release
  465576113 published on 2026-12-15 with the user's approval, without the
  outside tester's Part A (the user's decision; TASK-0070 records it);
  `scripts/release-asset-check --published` then passed with the kept
  `SHA256SUMS`: immutable, both zips reproduced identically, both
  attestations verified
- TASK-0048 — Publish v0.4.0 — landed: `main` and `v0.4.0` (`8c6cfbe`), tap
  from `bump-cuttle-0.4.0`, gates: none @ `a191045`; Windows draft release
  464098858 published on 2026-12-15 with the user's approval, without the
  outside tester's Part A (the user's decision; TASK-0070 records it);
  `scripts/release-asset-check --published` then passed with the kept
  `SHA256SUMS`: immutable, both zips reproduced identically, both
  attestations verified
- TASK-0043 — Publish v0.3.0 — landed: `main` and `v0.3.0` (`0c5e7a2`), tap
  from pull request #2, gates: none @ `1989959`; Windows draft release
  462001108 published on 2026-12-15 with the user's approval, without the
  outside tester's Part A (the user's decision; TASK-0070 records it);
  `scripts/release-asset-check --published` then passed with the kept
  `SHA256SUMS`: immutable, both zips reproduced identically, both
  attestations verified; Part A, which closes M5, now runs on a published
  release (0011 D15)
- TASK-0069 — Release toolchain that survives a local Go update —
  landed `26735ba` (cherry-picked from `d8d5445`) and `8cc8b83` (the
  review's BN-R2 and BN-R3, docs only), gates: T0 T1 @ `a3e251c`, run
  on the landed tree, which also holds TASK-0068; the review approved
  `d8d5445` (tree `f8af689`) after rerunning T0, T1, and three
  mutations, reproducing the v0.6.0 zips with a fetched go1.27.4, and
  probing tampered toolchains, `file://` proxies, `GONOSUMDB`, and a
  `goX.Y.Z` on `PATH`; after landing, `sh scripts/release-asset-check
  v0.6.0` with the local go1.27.5 fetched go1.27.4 and passed, both
  zips identical; `pinnedGo` is go1.27.5; the LESSONS entry on a newer
  local Go is removed as obsolete; follow-ups BN-R1 and BN-R4 in
  OI-0006; iteration 1 of 3
- TASK-0068 — Remote scan with outside pull requests — landed `c7d7493`
  and `d2c14dc` (cherry-picked from `362b2df` and `2b4b906`), gates: T0
  T1 @ `4fe8ccf`, the re-checked tree; the landed tree differs from it
  only in `docs/TASKS.md` and `docs/OPEN_ISSUES.md`; iteration 2 of 3:
  the review returned iteration 1 for BL-R1 (pull-only identities in
  no check) and BL-R2, and the re-check approved the fixes after
  probing tags, nested tags, mailmaps, encodings, and peeled refs and
  rerunning T1 and the mutations; OI-0004 rule 5 amended at landing
  (BM-R2); settled X-R4; follow-ups BM-R1 and BL-R3 in OI-0009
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
