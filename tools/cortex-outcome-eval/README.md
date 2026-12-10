# Cortex outcome evaluation harness (Stages 1 and 1b)

The scripts that run the Stage 1 outcome evaluation pre-registered in
[docs/design/cortex-outcome-stage1-preregistration.md](../../docs/design/cortex-outcome-stage1-preregistration.md).
They are research tooling, not part of looptender: nothing in the supervisor
calls them, and they read no loop state.

Everything works under one private evaluation directory named by
`EVAL_ROOT` (clones, environments, memory corpora, task files, sessions,
results); `EVAL_GOCACHE` names a shared Go build cache. Neither is in this
repository.

| Step | Script | What it does |
| --- | --- | --- |
| 1 | `scripts/mine.py` | Lists merged pull requests after the freeze date that change tests and source (GitHub metadata only). |
| 2 | `scripts/pick.py` | Puts each repository's candidates in the fixed seeded order (`candidates.tsv`). |
| 3 | `scripts/validate.py` | Finds each candidate's fail-to-pass and pass-to-pass tests, with three reference runs. |
| 4 | `scripts/build_tasks.py` | Draws the tasks and writes the task text (linked issue, or pull request description). |
| 5 | [corpus-spec.md](corpus-spec.md), [label-spec.md](label-spec.md) | What the corpus writers and the blind labellers were asked to do. |
| 6 | `scripts/run_session.py` | Runs one sandboxed Claude Code session for a task and arm. |
| 7 | `scripts/grade.py` | Applies the session's patch to a fresh base tree with the hidden tests and records resolve and the billed usage split. |
| 8 | `scripts/run_all.py` | Runs every session in the seeded order under the spend cap and the $300 projection check. |
| 9 | `scripts/analyze.py` | The pre-registered analysis: McNemar exact test, paired interval, Rescue and Harm, bootstrap cost per resolved task. |

Notes that used to sit in the scripts:

- `build_tasks.py` draws, per repository, the first 7 valid candidates in the
  fixed order, and the 50th task from the next valid click candidate.
- `grade.py` reads the billed split from the session's final result event,
  for every model the session used, and recomputes the Opus cost from tokens
  as a check: input $4.00, one-hour cache write $8.00 (the write Claude Code
  uses), five-minute cache write $5.00, cache read $0.20, output $20.00 per
  million tokens.
- `run_all.py` refuses to start a session when spend plus the per-session cap
  ($12) would pass $536, stops starting sessions at $300 when the projection
  (mean cost per finished session x 100 x 1.10) is above $536, reruns an
  infrastructure failure once, and on a restart counts the spend already in
  finished sessions.
- `run_session.py` gives the agent a history-free copy of the base tree, the
  arm's memory block, the task text, and a sandbox with no network and no
  read access to clones, validation data or other sessions.

The memory corpora are derived from public project material and are kept out
of this repository; the pre-registration fixes them by digest.

## Stage 1b

The scripts for Stage 1b, pre-registered in
[docs/design/cortex-outcome-stage1b-preregistration.md](../../docs/design/cortex-outcome-stage1b-preregistration.md),
amended by [version 2](../../docs/design/cortex-outcome-stage1b-preregistration-v2.md), which completes the run after a usage limit stopped it.
They use `EVAL_ROOT` (Stage 1's clones, environments and corpora) and a second
directory, `EVAL1B_ROOT`, for the built tasks, per-task memory and sessions.
`evallib.py` adds samber/lo and python-attrs/attrs as `REPOS_ALL`.

| Step | Script | What it does |
| --- | --- | --- |
| 1 | `scripts/mine1b.py` | Lists merged pull requests with 30–400 changed source lines. |
| 2 | `scripts/base1b.py` | Draws the base tasks per repository in the seeded order, validates them, and assigns requirement types by rotation. |
| 3 | [construct-spec.md](construct-spec.md) | What the builder agents were asked to do to make each task memory-required. |
| 4 | `scripts/assemble1b.py` | Checks each built task independently (memory test fails without the requirement, passes three times with it, reference tests still pass, records accepted), then writes task files, per-task memory and loop configs. |
| 5 | `scripts/run_session1b.py` | Runs one sandboxed session for a task, arm (`none`, `search`, `due`) and run (1–3). Reads are denied by root (evaluation directories, all thread storage, looptender and Claude configuration and transcripts, Claude's temporary project entries, and the checkouts named in `EVAL1B_DENY_EXTRA`), with only the session's own paths allowed back. |
| 5a | `scripts/read_guard.py` | The `PreToolUse` guard that applies the same rule to the Read, Grep and Glob tools and keeps the edit tools inside the working tree. |
| 5b | `scripts/sandbox_check1b.py` | Runs a short Haiku session under a session's exact settings and fails unless every protected path is unreadable and the tools a session needs still work. |
| 6 | `scripts/due_hook.py` | The `due` arm's `PreToolUse` hook: runs `cortex due --path` and `--command` for what a tool call touches and adds each newly matched obligation to the context once. |
| 7 | `scripts/grade1b.py` | Grades a session in two passes (reference tests, then with the hidden memory test) and records usage, tool use and which required records the hook fired. |
| 8 | `scripts/run_all1b.py` | Runs the sandbox check for each arm, then every session in the seeded order, waiting while the load average is above 20. The $700 cap reserves $15 per running session and charges $15 for any session without a final result; there is a projection check at $350 and, with `EVAL1B_CHECK_AFTER`, a separate one after that many valid sessions. Timeouts count as outcomes and are not rerun. A usage limit (`usage_limit_reached`) holds the run: the session moves to `held/`, nothing more starts, and the cell is neither rerun nor counted. |
| 8a | `scripts/test_run_all1b.py` | Checks the hold (including a hold on a rerun), the single rerun of other API errors and both projection checks with stand-in session and grading scripts; it starts no paid session. Run with `python3 test_run_all1b.py`. |
| 9 | `scripts/analyze1b.py`, `scripts/power.py` | The pre-registered analysis (task-level sign-flip tests with Holm adjustment, bootstrap intervals, floor check) and the power simulation. |
| 9a | `scripts/test_analyze1b.py` | Checks that the cost-per-resolved-run interval takes its percentiles from the resamples kept, on a fixture where some resamples have no resolved run. Run with `python3 test_analyze1b.py`. |

[stage1b-manifest.json](stage1b-manifest.json) lists the kept tasks and their
digests, with a SHA-256 of each requirement sentence rather than the sentence. The built task data stays outside this repository
until the run and is published with the results.
