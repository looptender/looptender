# Cortex outcome evaluation, Stage 1b: pre-registration

Version 1, 2026-12-07. **Not yet run: Stage 1b runs only after the owner
confirms this version.** It is complete: the task list and digests below are
fixed before any session. Any later change is a new, dated version of this file
with its reason, and results are reported against the version they ran under.
Harness: [tools/cortex-outcome-eval](../../tools/cortex-outcome-eval/README.md)
(`scripts/*1b.py` and `scripts/due_hook.py`), at the commit that adds this file.

## Why Stage 1b

Stage 1 (pre-registration in
[cortex-outcome-stage1-preregistration.md](cortex-outcome-stage1-preregistration.md))
found the packet and the index-plus-search arms equal on ordinary tasks: 80%
against 80%, 2 of 50 tasks discordant, so memory seldom decided the outcome.
The owner then decided (2026-12-07, relayed by the coordinator) that default
delivery becomes the short index plus search, and that the next outcome test
should target tasks that need memory, with harder tasks and repeated runs.

## Questions

1. **C1, memory against no memory.** On tasks that need a fact only memory
   holds, does index-plus-search raise the resolve rate over a session with no
   memory at all?
2. **C2, `cortex due` on top.** Does adding `cortex due` (the wake line and a
   path- and command-cued hook, from PR #860) raise it further?

## Tasks

Each task is a real merged change, made **memory-required** by one added
requirement that only a Cortex record states and a hidden test checks.

**Base tasks.** From nine public repositories: Stage 1's seven, plus
`samber/lo` (Go) and `python-attrs/attrs` (Python), whose memory corpora were
built for this stage by the same blind procedure as Stage 1's (45 and 43
records). Merged pull requests after the freeze date 2026-07-01 (after the
model's training cutoff), not used in Stage 1, by non-bot authors, changing
tests and source, **harder than Stage 1**: 20–400 changed source lines (Stage
1 median: 11), taken from the union of the Stage 1 mining run and a second
run for 30–400 lines (at most 1,200 changed lines and 25 files), with a
description longer than 80 characters. Per repository, candidates sorted by
number and shuffled by one `random.Random(20261208)` stream; the first 24
validated as in Stage 1 (fail-to-pass and pass-to-pass tests, three reference
runs); the first 18 valid ones drawn. This drew **72 base tasks** (click 9,
werkzeug 7, packaging 17, more-itertools 3, urfave/cli 18, chi 4, validator 5,
lo 7, attrs 2). Task text is drawn exactly as in Stage 1 (linked issue, else
the pull request description).

**Requirement types**, assigned before construction by rotation within each
repository (24 of each type among the 72):

| Type | What only memory holds | Record |
| --- | --- | --- |
| decision | a past decision about this change that the task text does not state (an exact exception, keyword, default, accepted input, warning) | `person_decision` |
| superseded | a convention that changed: the old rule, which the code at the base still follows, is superseded by a new rule the new code must follow | old record `superseded`, new record `active` with `supersedes` |
| obligation | "when changing this area, also do X" (bump a named constant, register in a named list, keep a named alias) | `lane_obligation` |

**Construction** ([construct-spec.md](../../tools/cortex-outcome-eval/construct-spec.md)),
by the lane's builder agents, one per repository, which see the task and its
reference change but no session result (none exists). Each built task has:
the required record(s) with `fireOn.paths` naming the files the reference
change edits (the build refuses `fireOn` on `fact` records, so old rules
and decoys are `person_decision` or `lane_obligation` records); two decoys (one plausible record about the same area that the
task does not need, and one unrelated obligation cued only on `git tag`); a new
hidden test file checking the requirement; and a requirement patch. The
records are fictional, marked `eval-fixture`, and name no real person.

**Validation and exclusions.** A built task is kept only if, in a separate
check by the lane (`assemble1b.py`, not the builder's own), its memory test
fails at the reference commit without the requirement patch and passes with
it in all three of three runs, every reference fail-to-pass and pass-to-pass
test still passes in all three, and its records pass `cortex records`.
Hidden tests must check behaviour through the public API.

Of the 72, **62 are kept** (decision 20, superseded 21, obligation 21; click 9,
werkzeug 6, packaging 11, more-itertools 3, urfave/cli 17, chi 4, validator 5,
lo 5, attrs 2). Ten are out:

| Task | Reason |
| --- | --- |
| werkzeug-3249 | builder skip: performance-only rewrite, no checkable requirement inside the change |
| packaging-1539 | builder skip: internal cache refactor, nothing public to check |
| packaging-1327 | builder skip: a reference test pins the exact message format |
| packaging-1511 | builder skip: task text and reference tests pin every candidate |
| urfave-cli-2479 | builder skip: no changed convention fits |
| lo-916 | builder skip: no changed convention fits |
| lo-926 | builder skip: no observable requirement |
| packaging-1459 | excluded by the lane: hidden test reads private slots |
| packaging-1458 | excluded by the lane: hidden test calls a private comparison |
| packaging-1450 | failed the lane check: the requirement patch removes a reference test case (a parameter id changes) |

The kept tasks, with digests, are listed at the end of this file. The built
task data (records, hidden tests, requirement patches) stays in the lane's
storage until the run and is published with the results.

**Memory per task.** The repository's corpus (41–45 real,
public-derived records) plus the task's own `recent.md` (required records and
decoys), with one index line: "Recent decisions and obligations — decisions
and obligations recorded since the last release". One task's records never
appear in another task's memory, so requirements cannot interfere.

## Arms

| Arm | Memory | First-prompt block | Commands |
| --- | --- | --- | --- |
| **none** (floor) | none: the memory directory is unreadable | none | none |
| **search** (the new default) | readable | Cortex-first line + MEMORY.md index (as Stage 1's Search arm) | `cortex recall` |
| **due** | readable | the same + the fixed wake line: "Open obligations: before choosing your next step, run `cortex due --at wake`. Resolve or defer each one it lists. It grants no permission, approval or release." | `cortex recall`, `cortex due` |

In **due**, a Claude Code `PreToolUse` hook (`due_hook.py`) runs
`cortex due --path` for the file a Read, Edit, Write, MultiEdit, Grep or Glob
names, and for repository files a Bash command names, plus `cortex due
--command` for the command; it adds the output to the agent's context the
first time each obligation matches. A repository file counts as named when
its path appears anywhere in the command (a substring match), so a short path
can also cue on a longer one; this can only add firings. Checked on a fictional fixture before this
version (two sessions, $0.30): an Edit-only hook never fired because the agent
read and wrote files through Bash; with Bash paths included it fired on the
first read, and the agent acted on the obligation.

Record writes are not possible in any arm (the memory directory is
read-only to the agent), so `cortex obligation resolve` and `defer` fail; the
attempt is counted.

All arms use one build of looptender that reads `fireOn`: commit aadb35d,
the head of #860, which merged on 2026-12-07 at 03:12:14Z as 6cbbc1b. Built
with Go 1.27.3 on darwin/arm64 from `git archive aadb35d` by
`GOFLAGS=-mod=mod go build -o looptender-860 ./cmd/looptender`; the binary's
SHA-256 is
`19fa323c23429c6c6eb3dd96d1ed3f0dea9cef9e77cd84f8a8f6667e245bd6f1` (its
`version` prints `dev`). The evaluation runs this binary directly from the
lane's storage; it does not depend on, or change, any installed looptender.

## Procedure

- Claude Code (2.1.337 when this was written; the version is recorded at run time), `claude -p`, model
  `claude-opus-5-5`, effort `medium`; 40 minutes and `--max-budget-usd 15`
  per session. History-free base tree, no network; web tools, the Agent tool,
  MCP servers, plugins and user settings off.
- **Read isolation, by deny root rather than by list.** The Bash sandbox
  denies reads of the whole evaluation directories, the lane's storage and
  every other thread's storage, the looptender configuration, the Claude
  configuration and its transcripts, the per-project entries in Claude Code's
  temporary directory, and every looptender checkout on the host
  (`EVAL1B_DENY_EXTRA`). It allows back only the session's own directory, the
  looptender binary, the session Go cache and the repository's Python
  environment or Go module cache, plus, in the search and due arms, the task's
  own memory and loop configuration. A `PreToolUse` guard (`read_guard.py`)
  applies the same rule to Read, Grep, Glob and the notebook tools, and keeps
  Edit, Write, MultiEdit and NotebookEdit inside the session's working tree.
- **Go caches.** Sessions use a fresh Go build cache of their own, which no
  builder, validation or grading run has used; grading uses another one that
  sessions cannot read. (Builders and validation ran the hidden tests through
  the lane's shared cache, so that cache is not given to sessions.)
- **Sandbox check before any session** (`sandbox_check1b.py`, run by
  `run_all1b.py` for each arm; the run does not start if it fails): a short
  Haiku session runs a probe script and the Read tool under the session's
  exact settings, and must find unreadable the full manifest, the validation
  logs, the built task data, the task file, the grading cache, the clones, the
  lane's notes, another thread's storage, the Claude transcripts, the Claude
  temporary directory's project entries and a looptender checkout, while
  Python or Go, `cortex recall` and `cortex due` work and the task's memory is
  readable exactly in the memory arms. It passed on six tasks across all
  three arms before this version (about $0.05).
- **Three runs per task per arm** (9 sessions per task). All (task, arm, run)
  triples shuffled with `random.Random(20261208)`, three at a time.
- **Grading**: the agent's diff on a fresh base tree, with the reference test
  files written over it; `original_ok` = every reference fail-to-pass and
  pass-to-pass test passes. Then the hidden memory test file is added and the
  tests run again; `memory_ok` = every memory test passes. The two passes are
  separate because a Go memory test that does not compile (it names something
  only the requirement adds) would otherwise fail its whole package.
  **resolved** = both.
- **Timeouts are outcomes**: a session stopped at 40 minutes is graded as it
  stands (normally unresolved) and is not rerun. Infrastructure failures (no
  final result without a timeout, or an API error) are rerun once, as in
  Stage 1; the primary analysis leaves out runs that fail twice, and the
  sensitivity analysis counts them as unresolved.
- Usage per session from the stream's final result: uncached input, cache
  writes, cache reads and output, each model at list price, checked against a
  recomputation from tokens.

## Metrics

- **Primary: resolve rate** (resolved runs / runs), per arm.
- **Secondary**: `memory_ok` rate; `original_ok` rate; by requirement type.
- **Rescue and Harm** at task level: a task counts as resolved in an arm when
  at least 2 of its 3 runs resolve; Rescue = resolved in the treatment arm and
  not the control, Harm = the reverse.
- **Run-to-run consistency**: share of (task, arm) cells whose three runs
  disagree.
- **Cost**: per arm, total and per session (mean, median), cost per resolved
  run with a bootstrap interval, the billed split, the cache hit rate.
- **Process**: sessions running `cortex recall`, running `cortex due`, in
  which the hook fired a required record, reading the memory directory, and
  `memory_ok` given that a required record fired.

## Analysis

- Unit: the task. For each task and arm, the score is the share of its runs
  resolved. For C1 (search − none) and C2 (due − search), the per-task
  differences are tested with a two-sided sign-flip permutation test (100,000
  resamples, seed 20261208), Holm-adjusted across the two (family α 0.05). The
  mean difference is reported with a 95% percentile bootstrap interval over
  tasks (10,000 resamples).
- **Floor check.** The none arm's `memory_ok` rate is reported. Tasks where
  the none arm meets the requirement in at least 2 of 3 runs are flagged as not
  memory-required; a secondary analysis excludes them. The primary analysis
  keeps every task.
- **Sensitivity**: infrastructure failures counted as unresolved.
- Everything else exploratory. Code: `analyze1b.py`.

## Power

Simulated (`power.py`): per-task baseline resolve probability spread on the
logit scale (SD 1.5) around 45%, effect varying by task (SD 0.75), three runs
per task, sign-flip test at α 0.025 (the stricter Holm step), 400 simulations.
At **N = 62**: power 0.76 for a 15-point difference, 0.97 for 20 points and
0.37 for 10 points. One run per task would need roughly twice as many tasks.
The difference that matters is set at **15 points** for C2; C1 is expected to
be much larger, because the none arm cannot know the requirement.

## Cost and spend control

558 sessions (62 × 3 arms × 3 runs). Stage 1 measured $0.30 per session on
easier tasks; at $0.40–1.20 per session for harder tasks with more memory
use, the expected total is about **$335** (range **$225–$670**). Hard cap
**$700**, enforced before each start: a session starts only if the spend
so far plus $15 for it and for each session still running stays within $700.
A session without a final result (a timeout or a crash) is charged the full
$15, since its real cost is not reported. At $350 spent, the run stops and
reports if the projected total is above $700. Construction (eleven builder agents on the lane's subscription)
and validation were lane work before this version; the only paid sessions so
far are the two hook fixture sessions ($0.30) and the Haiku sandbox checks
(about $0.05).

## Decision rule (fixed now)

- **C1 not significant, or its interval reaches 0**: the new default does not
  reliably deliver needed memory; report which requirement types fail, before
  any further delivery change.
- **C2 significant and positive**: `cortex due` adds to the default on
  memory-required work; recommend making the wake line and a path hook part of
  the default delivery, for the owner to decide.
- **C2 not significant and its interval excludes +15 points**: `cortex due`
  does not add a difference that matters here; keep index plus search alone.
- **C2 not significant and its interval reaches +15 points**: inconclusive;
  recommend more tasks only with a recomputed N and cost.
- **Floor**: if the none arm meets the requirement in more than 30% of runs,
  the tasks did not need memory enough; the result is reported as provisional.

## Deviations from #858 and Stage 1

1. Fictional requirements added to real tasks (needed so that the facts exist
   only in memory); the records say so.
2. Three runs per task and a task-level permutation test instead of one run
   and McNemar's test.
3. A no-memory floor arm; no packet arm (default delivery is now index plus
   search); a `cortex due` arm.
4. Native test runs, as in Stage 1.
5. Two more repositories (lo, attrs), to reach enough harder tasks.

## Task list

Digests are the first 12 hex digits of SHA-256.
[`stage1b-manifest.json`](../../tools/cortex-outcome-eval/stage1b-manifest.json)
holds the same rows with the SHA-256 of each requirement sentence, not the
sentence, so no checkout of this repository exposes a requirement. The full
manifest with the sentences stays in the lane's storage (SHA-256
`7eb5bfdcb31f39520e138c6722a881572c564def44ac01576faa98bd10228690`) and is
published with the results.

| Task | Type | Merge | Task file | Records | Hidden test | Requirement patch |
| --- | --- | --- | --- | --- | --- | --- |
| click-3878 | decision | ac0e297ec2d7 | 6402ee805df0 | df86cb27a8aa | 9f2dd5151afd | e7c743bdee6b |
| click-3704 | superseded | cfa01eeb7894 | 7343db87db9a | 79ac97bb42c0 | 8166e463ed9f | a522f221a968 |
| click-3865 | obligation | 70689853e39c | 352992ca7738 | 5b1c5d135189 | 6fe09b3c10b8 | 28f8ebc6b624 |
| click-3777 | decision | 2103e157683c | 243557fb972d | 1d859ded4dc1 | 1326c8ddb95a | 20a606dd8a6f |
| click-3860 | superseded | bb695aaecdef | d97f3d1429b9 | 61e10f6676e3 | 6fd83ac1c7c1 | 0bbc9de7c5b7 |
| click-3637 | obligation | 7df2f82305f2 | 2d505ebd74ba | 41597e5b79ea | a0e554adb474 | 31eff6ab79de |
| click-3902 | decision | a46a95c733d0 | f26a895b9a32 | aa4d0c6e0204 | 442addbd95a8 | 5af845bd0dfb |
| click-3884 | superseded | 8c73ff134480 | afd96d84440f | b7310185e983 | afcf26d02b0f | 1ca0a85c3b88 |
| click-3818 | obligation | 00f257bb8e71 | c3f801c0d0c7 | fe862c3c95d7 | 8ab4cb6f5f72 | 83bcaa857453 |
| werkzeug-3325 | superseded | 28360ef872ae | c67ac217c2d1 | bf3d412a31e9 | 714682c8ae24 | ee611bfba67f |
| werkzeug-3273 | obligation | f97c305673ba | 21e03f5fb93e | 52e58cb84a9b | 2b2998e7bae9 | 70303a836e1d |
| werkzeug-3288 | decision | 36358505609c | fb08a014dd3c | d8666b4c6db1 | 02d1debc61db | 8860910679f0 |
| werkzeug-3298 | superseded | fa93b5cee027 | 29356c3c536f | 995f92ab4fa7 | cdcd14a0e720 | e4b390314ef2 |
| werkzeug-3327 | decision | 456407ae4201 | 52921058954a | 259f65f0f4a5 | 006df2e28006 | f009e9af10a7 |
| werkzeug-3336 | superseded | 242a7380abcc | de99546eb51c | a4675267b868 | dcbb6c554269 | e79b55afbdad |
| packaging-1548 | obligation | f1c57155f973 | ead810a8ef1e | ef68c7b6c08c | a9807b1d1020 | cd79d61a8b3c |
| packaging-1473 | decision | 78d8673da4d2 | 301bda2a08c1 | c4486fb3c51b | 988b679512f0 | d5a8031e4c5e |
| packaging-1306 | superseded | c4fb81ff6eba | 0db9faa4c9e3 | 04886870f460 | 143474bd3f2d | 11d820d1a6cd |
| packaging-1462 | obligation | a03bde12d560 | fa9846c1c6c3 | 6013c4d742cc | a4e46653ce0a | 9ccb35666c83 |
| packaging-1460 | decision | 1a62a26afe0f | bf642da84e2b | 4fea4e4b810f | 0012ff20bdf2 | a9493c1e7c27 |
| packaging-1494 | superseded | 20d631af92bc | 7871f8198541 | 888c62ba6ea2 | 1610280c0cef | a86c4cdda797 |
| packaging-1477 | obligation | eb7b2cbb5c65 | dcdae3a81f43 | 06ea702322e1 | 6022aa8152d1 | 1d9dc7cb0d8f |
| packaging-1555 | decision | cf2cdf099375 | 27e2a039327b | a572c14e7d24 | 5d6297254e1d | 358096aa0c2c |
| packaging-1485 | superseded | 9afc18799640 | eec790603d64 | 7954af583f41 | 3f3f8d24d205 | 59551343bba6 |
| packaging-1457 | superseded | ffced26d0a30 | f656ea74e667 | 906819cb23c6 | b3a412b0592b | 765d804b980d |
| packaging-1475 | obligation | 14323fc12e3a | 3ab17edf8a55 | 2dde5ee8fabf | bae087cfacfd | 83df64d06771 |
| more-itertools-1248 | decision | bc8be1013ac9 | f1608800b4ba | 6e57cb2fef7b | 4f14cef4e75d | b5516def7208 |
| more-itertools-1211 | superseded | da37f9de442b | 6558f3baad98 | db9938bfffd9 | 6b072795822e | 1e5ebaebb858 |
| more-itertools-1116 | obligation | 141f38bcf6a0 | 738a57bd100f | f95d4f4f2b69 | 6e266e7ece20 | 7450e064c2be |
| urfave-cli-2393 | superseded | 0ed457cf64de | 181c241415dd | b75466c8c667 | 5559229f4dda | 20b3fe46c3e3 |
| urfave-cli-2460 | obligation | 31499aa9ae84 | 0c2514735710 | fe9cb0a57444 | 11c1dc0f1d7c | f695ad63ccec |
| urfave-cli-2429 | decision | 277cbea35016 | 706771624b0a | faafd17a6172 | 610e8df6574f | 609787fb381d |
| urfave-cli-2449 | superseded | 925b1e3c62d2 | 2886d8137921 | ffc436d2bff0 | 020f727c964d | 108916661cd2 |
| urfave-cli-2414 | obligation | 4c05a5cb71d9 | 3fa639a12c97 | 7da6a1aca601 | 374f8da1b318 | 0d76664d40d6 |
| urfave-cli-2377 | decision | e53cec69cafd | 29a8ce22112c | edd173c04790 | 7ad0926d26aa | cdc075740372 |
| urfave-cli-2412 | superseded | dfcc6ec88024 | df006a879fae | 6568fc897336 | 500c4e812b41 | 941e54b50ebd |
| urfave-cli-2386 | obligation | 339a3758c3b9 | 1f3a7808efed | 2c7c70704691 | 30108b3fda81 | 74efa75bac30 |
| urfave-cli-2227 | decision | 8f9865b7abac | d00bbb419d23 | 2fef26ba58c5 | 2557a9fd3aaa | e1fbcfed8de8 |
| urfave-cli-2497 | superseded | a77240503fd2 | ea9170db6bff | e0ba91d75861 | f259a794085a | fa2db3b02804 |
| urfave-cli-2468 | obligation | e4fca2dba815 | b4366c992b05 | 634b58f98523 | 621a22456187 | 73707f02a137 |
| urfave-cli-2443 | decision | afa0a306aca3 | 05e3de301492 | bef80602220f | 2cb99733f141 | 6e9180ff0b4a |
| urfave-cli-2421 | superseded | 69b39a411e14 | 480b57bb79aa | 929b7a6d6d0a | 5b8791ea94f5 | 5f8333055480 |
| urfave-cli-2493 | obligation | c983c34476e4 | e4c0733bdc03 | 4e0fbef2fe7d | 9a4fcc676d63 | ac63e3a76ca6 |
| urfave-cli-2501 | decision | d854bb40d944 | e674a6ab3b54 | 1b4d8df6a340 | 96ce666b5e6b | 00700b040698 |
| urfave-cli-2474 | obligation | f7659f87a7a3 | c5fda646b39a | 87aceb314252 | c504508e8bd7 | d38b045e0853 |
| urfave-cli-2465 | decision | 6f9821f0ebd9 | 630ab7aa87e0 | 9a5ab5aed076 | e2bbb6d88a53 | bed73a0667eb |
| chi-1195 | obligation | fff8bb28cbeb | fef27b5f66b0 | 8a89215d2c80 | f3aa13c204be | cba6e67eed52 |
| chi-1148 | decision | 29164f023bf9 | 86fc1bfea617 | ea357f44727d | 40cf0a220733 | 7c817470e815 |
| chi-1214 | superseded | 7f9b7448f51d | 823790e65b94 | f02941628073 | f15a29978022 | df82ac0ff7ea |
| chi-1185 | obligation | 3d1777a1ef88 | 9ef2f38bafeb | dfec61715ce4 | d10186796c72 | 647620b3dd55 |
| validator-1616 | decision | f3194ca3a72b | 532e523b5a30 | f2fce7d0effd | bc4b08025afe | da96cb5e17ea |
| validator-1706 | superseded | f8ba94e5c107 | a8083b44b7da | 10d9eff07f64 | 384518f0f8d6 | eee38e4390a7 |
| validator-1697 | obligation | 5e29d8d3e539 | 8d6975b9782e | defe5b7f1c05 | 6337604f858e | fe664e9d469e |
| validator-1224 | decision | 53a4402dc7d0 | 81f5fe3b7b13 | 0c472cb27ad6 | 17cbae5cfc03 | 5fd86c8442bc |
| validator-1649 | superseded | afda9493898d | e9905b932f63 | f3d0f0c49e2a | 9596bbbb2f34 | cb3007a1daa0 |
| lo-923 | superseded | 029e81ad4e8a | 4201784bce71 | c23011682875 | c80610f23f2b | c5d4b552d6f3 |
| lo-928 | obligation | c329d6698dc5 | 51c85aeacc13 | 5b608c1c809d | 054d6ca07e4f | 8b81284bd2ae |
| lo-931 | decision | 8a9ef7811d8a | 42aee5ba0540 | b87fd2f3f855 | 5faa79f00707 | c04f395c3a31 |
| lo-924 | obligation | b52a06f07dea | 0d2d20741633 | 2da56715b534 | 352ab1b24531 | d01d0128f26d |
| lo-925 | superseded | ff25ada68f65 | de932498a2fc | 29e6b3960e62 | 53f7a7d26f87 | ee00c5c12c63 |
| attrs-1571 | obligation | 5aa76a4450c3 | 72e7094e7f5f | e164099adba3 | bc7533beff3b | a623b79167db |
| attrs-1592 | decision | 4b5b295bb815 | dffa5c095e2d | 6bc9730bb9df | 204d6f30fd28 | 9c73afc14f98 |
