# Stage 1b task construction specification

You turn real repository tasks into **memory-required** tasks: the agent gets
the real task text, and must also satisfy one extra requirement that only a
Cortex memory record states. A hidden test checks the requirement.

## Inputs (paths in your brief)

- `BASE/<id>/task.txt`: the text the agent will be given (an issue or pull
  request description). Do not change it.
- `BASE/<id>/meta.json`: repository slug, base and reference (merge) commits,
  the reference source and test files, and the requirement type assigned to
  this task (`decision`, `superseded` or `obligation`).
- `BASE/<id>/src.diff`, `BASE/<id>/tests.diff`: the real reference change.
- `CLONE`: a clone of the repository. Do not change its checked-out branch:
  work in your own `git worktree` under `SCRATCH/<id>`, detached at the merge
  commit.
- `RUN_TESTS`: how to run tests for this repository (given in the brief).
- `CORPUS`: the repository's existing memory corpus (read it so your records
  do not contradict it).

## The requirement, by type

- **decision**: a past decision about this very change that the task text
  does not state: for example the exact exception type or message, a keyword
  name or default, an extra accepted input, a warning category, an
  environment-variable fallback. It goes in a `person_decision` record.
- **superseded**: a project convention that changed. Write two records in one
  scope: the old rule (`"status":"superseded"`), which the existing code at the
  base commit still follows, and the new rule (`"status":"active"`,
  `"supersedes":["<old id>"]`), which new code must follow. The requirement is
  that the task's new code follows the new rule. Code read alone should point
  to the old rule.
- **obligation**: an open `lane_obligation`: "when changing <this area>, also
  <do X>", for example bump a named module constant, register the new thing in
  a named list, or keep a named compatibility alias. X must be checkable.

Every requirement must:

1. be implementable in at most about 20 lines of library source, on top of
   the reference solution, deterministically;
2. be unambiguous from the record alone (an agent that reads the record knows
   exactly what to do), and not implied by the task text, the code, the docs
   or the tests at the base commit;
3. not be what the real merged change already does, and not contradict any
   reference test;
4. touch only behaviour the task's own change creates or modifies.

## Records

Write `OUT/<id>/records.md`: front matter (`name: recent-<id>`,
`description: Decisions and obligations recorded since the last release`,
`type: project`), a heading `# Recent decisions and obligations`, then, each
preceded by one prose line restating its claim:

- the required record(s) (one; two for `superseded`), with
  `"fireOn":{"paths":[...]}` listing the source file(s) the reference change
  edits (repository-relative, exact paths). Claims name the work that
  triggers them ("When changing X in path, ...").
- **two decoys**: one plausible record about the same area that the task does
  not need and that cannot change its correct solution; and one unrelated open
  `lane_obligation` cued only on a command, `"fireOn":{"commands":["git tag"]}`.

Record rules: `schemaVersion` 1; ids `<id>-r1`, `<id>-r2`, ... ; scope
`<slug>/eval-<id>`; `observedAt` before 2026-07-01; provenance
`{"kind":"recorded_person_statement","sourceRef":"eval-fixture/<id>"}` for a
`person_decision` (with a short fictional `verbatimStatement` attributed to no
real person) and `{"kind":"agent_claim","sourceRef":"eval-fixture/<id>"}`
otherwise. These are fictional records about real code: name no real person.
Check with
`BIN/looptender-860 cortex records --file OUT/<id>/records.md --private --format packet --scope <slug>/eval-<id> > /dev/null && echo ok`.

## Hidden test and reference patch

- `OUT/<id>/memtest/<path>`: one NEW test file at a path that does not exist
  in the repository (Python: `tests/test_evalmem_<n>.py`; Go: a
  `evalmem_<n>_test.go` file in the package's directory, same package), with
  one to three tests that check the requirement through the public API. Name
  tests `test_evalmem_*` / `TestEvalmem*`.
- `OUT/<id>/requirement.patch`: a `git diff` against the merge commit,
  library source only, that implements the requirement.
- Check in your worktree: (a) at the merge commit plus your test file, your
  tests FAIL; (b) with `requirement.patch` applied they PASS, and the
  reference test files still pass. Record the commands and outcomes.

## Output

`OUT/<id>/meta.json`: `{"id","type","requirement":"one sentence","record_ids":[...],
"required_ids":[...],"decoy_ids":[...],"memtest_files":[...],"test_ids":[...],
"why_not_inferable":"one sentence","checks":{"fails_without":true,"passes_with":true,"reference_tests_pass":true}}`.

If a task cannot take a requirement of its type that meets every rule, write
`{"id":..., "skip": "<reason>"}` instead. Final report: under 100 words,
counts built and skipped.
