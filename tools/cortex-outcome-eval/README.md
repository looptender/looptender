# Cortex outcome evaluation harness (Stage 1)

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
