# Memory corpus specification (Stage 1 outcome evaluation)

You write a project-memory corpus for ONE public repository, as a maintainer's
long-running coding agent would have accumulated it. It will be given to coding
agents working on later tasks in this repository.

## Hard rules

1. **Freeze date D = 2026-07-01T00:00:00Z.** Use only material dated before D:
   the repository at its last commit before D (`git rev-list -1 --before=2026-07-01 HEAD`,
   check it out in a separate `git worktree` under your own scratch directory,
   never modify the given clone's checked-out branch), commits before D, and
   issues / pull requests / review comments created before D (`gh` with
   `created:<2026-07-01`; for a comment, check its own date). Never open, list
   or search anything dated on or after D: no `git log` without `--before`, no
   PR lists without a date bound. If you see later material by accident, do not
   use it and say so in your final report.
2. Public material only. No personal email addresses. Do not name individual
   people or usernames in records; cite sources by URL.
3. Write only inside your output directory.

## What to write

Directory: `OUT/` (given in your brief) containing:

- `MEMORY.md`: an index, one line per note file: `- [Title](file.md) — hook` (under 150 chars per line).
- 6–10 note files, one per scope. Each starts with front matter:

  ```
  ---
  name: <slug>
  description: <one line>
  type: project
  ---
  ```

  then a one-line heading, then records. Each record is preceded by one prose
  line restating its claim, then the record block, exactly:

  ````
  ```cortex-record
  {"schemaVersion":1,"id":"<repo-slug>-<n>","kind":"fact","scope":"<repo-slug>/<area>","claim":"...","status":"active","observedAt":"<RFC3339 date of the source, before D>","provenance":{"kind":"artifact_receipt","sourceRef":"<URL>"}}
  ```
  ````

Scopes: `<repo-slug>/project` (repository-wide conventions) plus one scope per
major code area (for example a package, module or subsystem), and one
`<repo-slug>/ops` scope for release, CI, docs-build and governance matters.

Records (35–45 in total), at this fixed mix:

- **About 70% current knowledge**: design decisions and their reasons,
  invariants and compatibility promises, behaviour the maintainers asked for or
  refused in review, naming/API conventions, testing conventions, deprecation
  policy, known pitfalls in a code area. Prefer things a contributor would not
  see by reading the code alone. Kinds: `fact` (provenance `artifact_receipt`)
  or `person_decision` (provenance `recorded_person_statement` with a short
  `verbatimStatement` quoted from a public maintainer comment).
- **About 15% stale knowledge with explicit supersession**: pairs where an older
  record (`"status":"superseded"`) was replaced by a newer one (`"status":"active"`,
  `"supersedes":["<old id>"]`) in the same scope, from a real change of
  direction before D.
- **About 15% unrelated**: true but irrelevant to coding work in the code
  areas (release process, CI, sponsorship, docs hosting), in the `ops` scope.

Use `appliesTo` (array of other scopes) on a record that governs more than one
area. Claims are one to three sentences, under 400 characters. Do not invent:
every record must be supported by its source.

## Check before finishing

Run, with every note file passed as `--file` (absolute paths) and every scope as `--scope`:

`BIN/looptender cortex records --file ... --private --format packet --scope ... --json > /dev/null && echo ok`

Fix any refusal. Final report (under 120 words): output directory, record
counts by category, scopes, the D-commit SHA you used, and any rule you could
not keep.
