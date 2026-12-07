# Scope declaration and strata labels (Stage 1, fixed before any session runs)

You label the tasks of ONE repository. No session has run; no results exist.
Input for each task `<id>` is in `INPUT/<id>/`: `task.txt` (the text the agent
will get), `tests.diff` (the hidden reference test changes) and `src.diff` (the
reference source change). The memory corpus is `MEMDIR/` (Cortex records in
Markdown; `MEMORY.md` is the index).

## Step 1, per task: declare scopes from the task text only

Read ONLY `task.txt` and the corpus's scope list (the `scope` values in the
records). Choose the scopes a coordinator would declare for this work from the
task text alone: always `<slug>/project`, plus one to two code-area scopes the
text points at. Never `<slug>/ops` unless the text is about release, CI or
docs build. Write them down before you open either diff, and do not change
them afterwards.

## Step 2, per task: stratum

Now read `tests.diff` and `src.diff` and the corpus. Label the task:

- `memory-relevant`: at least one record (any scope) states something that the
  hidden tests check, or that the reference change follows, and that is not
  plain from the code at the base commit. Name the record ids and say in one
  sentence what they share with the tests.
- `memory-neutral`: otherwise.

Also record whether any relevant record is `superseded` (stale) and whether
the relevant records are inside the declared scopes (that is, in the packet).

## Output

Write `OUT/<slug>.json`: an object keyed by task id:

```json
{"<id>": {"scopes": ["<slug>/project", "<slug>/<area>"], "stratum": "memory-relevant",
          "records": ["<id>", "..."], "in_packet": true, "stale_relevant": false,
          "why": "one sentence"}}
```

Validate every scope against the corpus: each must be a `scope` that some record
has. Final report: under 80 words, counts per stratum.
