<a id="cortex-recall-unreleased"></a>

# Cortex recall

In v0.5.0.

Agents in supervised loops sometimes search conversation history, such as BB
threads, for a decision that is already written in the loop's Cortex memory.
Their wakes only point at Cortex, and nothing said which source comes first.
Two changes address this. Wakes and briefs now say to read Cortex first. A
read-only command returns Cortex content directly.

## Default delivery: the index plus search

The default way an agent gets project memory is the short memory index
(`MEMORY.md` in the memory directory) plus `cortex recall`, run as a command or
called as an MCP tool. The fixed Cortex-first lines in wakes and handoff
briefs, the successor-lane prompt and the dispatched-lane line all say the same
thing: read the index, then search with `cortex recall --query`. None of them
attaches memory content. The Cortex-first paragraph that standing wake policy
version 14 added is unchanged and still says "or run cortex recall"; changing
it needs a new policy version.

A [scope packet](cortex-records.md#scope-packets-unreleased-source) is optional.
Build one with `cortex records --format packet` only when you choose to, for
example to hand a fixed set of records to a successor. Nothing in looptender
attaches a packet by default.

The evidence for this default is one study (owner decision, 2026-12-07). Stage 1
of the [outcome evaluation](design/cortex-obligations-and-outcome-evaluation.md)
ran 50 coding tasks from 7 public repositories, each once per arm, on Claude
Opus 5.5 at medium effort (100 sessions,
[pre-registration](https://github.com/looptender/looptender/pull/859)). One arm
got a scope packet of about 5,000 tokens in its system prompt; the other got
the index (about 200 tokens) and searched with `cortex recall`. Both resolved
40 of 50 tasks (paired difference 0 points, 95% interval -6.8 to +6.8). The
packet arm cost about 21% more per session, almost all of it from a larger
cache write. Only 11 of the tasks needed memory, so the study says little
about tasks that cannot be done without it; a later test targets those.

## `looptender cortex recall`

```sh
looptender cortex recall -c /private/example-loop/looptender.yaml
looptender cortex recall -c /private/example-loop/looptender.yaml --query "release hold"
looptender cortex recall -c /private/example-loop/looptender.yaml --mcp
```

- **Scope.** The command reads only the loop's named
  [project memory directory](project-work.md#project-scoped-memory-directory-and-migration)
  (`memory-dir set`). It resolves that directory each time it runs, refuses one
  that `status` would show as missing or unsupported, and reads `.md` files
  inside it up to four levels deep. It skips hidden entries, symbolic links,
  anything that is not a regular file, and files over 256 KiB. The scan stops
  at 512 files or 8 MiB and records why in `incomplete`. Files are opened with
  the no-follow reader that `cortex records` uses, so the command runs on
  macOS and Linux and refuses elsewhere.
- **Files too large to search.** In both the CLI and MCP result,
  `skippedFiles` still counts all skipped reads. When a regular Markdown file
  exceeds 256 KiB, `oversizedPaths` names up to eight of those files in
  alphabetical order, relative to the memory directory. `oversizedMore` counts
  the rest, including names that did not fit the output budget.
  `oversizedNotice` says “These files exceeded 256 KiB and were not searched,
  so search them directly.” Check those files for decisions even when recall
  returned a match. Increasing `--max-bytes` cannot make recall search them.
  Hidden files, links and other read failures are never named as oversized.
  The new fields are optional and absent when empty. `recallVersion` stays 1.
- **Without a query** it returns a digest. The index `MEMORY.md` comes first,
  then each other scanned file's path with the `name`, `description` and `type` from
  its front matter.
- **With a query** it splits the query into at most 16 terms. It returns the
  files that match any term, ranked by matches in the path and front matter
  and then in the body, with the matching lines.
- **Whole words.** The query and each file are split into words at every
  character that is not a letter or digit, and a term matches a whole word,
  never part of one: "ci" does not match "reconcile", "test" does not match
  "attest", and "pr" does not match "approval". Paths, identifiers and
  hyphenated terms split the same way on both sides, so "check-turn",
  "cortex_recall" and "docs/roadmap.md" still match where they appear. Simple
  English endings count as the same word: a final "s", "es" after s, x, z, ch
  or sh, "ies" and "ied" for "y", "ed" and "ing", including after a doubled
  last letter. So "test" matches "tests", "tested" and "testing", "commit"
  matches "committed", "run" matches "running", "policy" matches "policies"
  and "verify" matches "verified". There is no other stemming and no prefix
  matching: "loop" does not match "looptender". A camelCase identifier is one
  word, so "version" does not match "recallVersion". Text written without
  spaces between words, such as Chinese or Japanese, matches only whole runs.
- **Bounds.** The JSON result is at most `--max-bytes`: the default is 16 KiB,
  and the value must be between 2,048 and 65,536. A record that does not fit
  is counted in `omittedCount`, and up to 64 such paths are listed in
  `omittedPaths`. Paths are relative to the memory directory, and the
  directory's own path is never printed. A failure prints one fixed code, such
  as `{"code":"memory_dir_not_named"}`, and exits 1.
- **Read-only.** The command writes nothing, records no receipt, and is never
  run by a check, a tick or supervision. Supervision still only runs `lstat` on
  the directory. The result is supplied memory text. It is not verified,
  current or complete, and it grants no permission, approval or release.

### As an MCP tool

`--mcp` serves one tool, `cortex_recall`, over the MCP stdio transport
(newline-delimited JSON-RPC 2.0). Any MCP-capable host can start it as a local
server: Claude Code, Codex, Grok Build (formerly Cursor), ACP clients and BB.
The tool's arguments are `query` and `maxBytes`, and it is annotated
`readOnlyHint`. The server answers `initialize`, `ping`, `tools/list` and
`tools/call`. It refuses unknown methods, unknown tools and unknown arguments.
The configuration is fixed when the server starts. Each call resolves the
memory directory again, so a call cannot reach another loop's memory or a
path outside the directory.

Host configuration is the person's choice; looptender registers the server
with no host. A fictional Claude Code example:

```json
{"mcpServers": {"cortex": {"command": "looptender", "args": ["cortex", "recall", "--mcp", "-c", "/private/example-loop/looptender.yaml"]}}}
```

A BB plugin tool, if one is added, would be a thin adapter over this same
command.

## Cortex first in wakes

When a loop names a project memory directory, every full `prompt_goal` wake
carries one fixed line before the goal context. A handoff brief without
`prompt_goal` carries the same line after its pointer lines:

```text
Cortex first: before searching conversation history (BB threads, transcripts, session logs) for context, decisions or history, read the records named here and the index in memoryDir, then search the memory with cortex recall --query and this loop's configuration, or with the cortex_recall MCP tool. It grants no permission, approval or release.
```

Each of these wakes also carries, right after it, a fixed pointer to
[`cortex due`](cortex-obligations.md#the-wake-line), which lists the open
obligations cued at a wake.

Standing wake policy version 14 adds the same ordering as one paragraph.
Recorded, unchanged prompt files follow it at their next permitted wake. Edited,
custom, inline and unrecorded prompts are sent as written, and no saved file is
rewritten.

A message that carries no goal context block has nowhere else to name the
directory, so it carries a line that names it. This applies to every
supervised wake of a loop without `prompt_goal` (whatever its prompt says), and
to the short goal line of `prompt_goal_on_change`. The line goes after the
prompt; the prompt file itself is unchanged, and its recorded hash and policy
version still describe it:

```text
Cortex first: before searching conversation history (BB threads, transcripts, session logs) for context, decisions or history, read this loop's Cortex project memory, starting with the index in <memory directory>, then search the memory with cortex recall --query and this loop's configuration, or with the cortex_recall MCP tool. It grants no permission, approval or release.
```

Two other messages looptender or its helpers write carry Cortex first too:

- **Successor lanes.** The first prompt of a lane created by
  [replacing blocked child lanes](transfer.md#replace-blocked-child-lanes)
  tells it to read the memory directory, starting with its index and then
  searching with `cortex recall --query`, before the earlier lane's thread.
- **Dispatched lanes.** The packaged
  [coordinator workflow](../integrations/bb-plugin-keepgoing/skills/keepgoing/references/coordinator-workflow.md)
  sends each brief file as written and then one fixed line naming
  `<looptender> cortex recall -c <config>` for the index digest, the same
  command with `--query` for search, and the `cortex_recall` MCP tool. The
  grant's hash covers the brief file only.

Each message carries the line once, and none carries it when the loop names no
memory directory (the dispatch helper always does, because recall itself
reports `memory_dir_not_named`). Briefs a person or a coordinator writes by
hand are theirs: [coordinating lanes](coordinating-lanes.md#put-cortex-first-in-every-brief)
gives a line to paste. A `Continue from @thread:` thread that a person starts
outside any loop gets nothing from looptender; the keepgoing skill asks the
agent to read Cortex first.

The wake does not include Cortex content. Supervision never opens memory files
([architecture](architecture.md)), so a digest inside the wake would need a new
read path in supervision. That is a design change, and it is not part of this
change. The wake points at the command instead, and the agent runs it.

## Checking a proposed lesson: `looptender cortex lesson probe`

```sh
looptender cortex lesson probe -c /private/example-loop/looptender.yaml --proposal example-release-tag-wait
looptender cortex lesson probe -c /private/example-loop/looptender.yaml --mcp
```

The first slice of the [lessons design](design/cortex-lessons.md). A lesson
proposal is two files in the memory directory's hidden `.proposals/` folder,
which recall never scans: `NAME.md`, the lesson as it would be accepted, with
exactly one `cortex-record` block of kind `person_decision` or `fact`, and
`NAME.probes.json`, written before the lesson:

```json
{"v": 1, "positive": ["release hold owner", "tag the example release"], "negative": ["rename invoice template header", "fix flaky ci test"], "topK": 3}
```

- The command reads the memory directory with recall's scan, adds the lesson
  as `NAME.md` in memory only, and ranks each probe with recall's own search.
- **Positive probes** (2 to 8): the lesson must rank within `topK` (default 3,
  at most 10). **Negative probes** (2 to 8): it must not rank first for any
  (`negative_probe_matched`), and it must not rank within `topK` for more than
  half of them (`negative_probe_rate`). A lesson stuffed with the probes'
  words ranks first and fails the first rule. A lesson stuffed with other
  work's words can sit just behind each note it borrows from, and it fails
  the second rule. An honest lesson ranked second behind its one close
  neighbour passes.
- **Short terms.** Recall matches whole words (see **Whole words** above),
  so a short word in a negative phrasing hits only that word and its simple endings:
  "ci" no longer matches "reconcile", nor "fix" "fixture". A common short word
  can still match an honest lesson that uses it, so prefer negative phrasings
  made of specific words.
- **Incomplete scan.** If recall's scan stopped early (`incomplete` is set),
  the probe fails with `scan_incomplete`: the notes that would outrank the
  lesson may be among those not read.
- **Writing rules.** One of the claim's first eight terms of four or more
  letters appears in a positive probe (`trigger_not_leading`); claim at most
  200 bytes, description 160, body outside the record block 1,500
  (`bound_exceeded`); no `appliesTo` pattern covering a whole project such as
  `example/*` (`applies_to_too_broad`).
- **Result.** JSON with each probe's rank and the files ranked above it,
  `pass`, `code` (the first failed rule) and `failed` (all of them). Exit 0
  on pass, 1 on a failed rule or a refusal. Refusals are one fixed code:
  recall's memory-directory codes, `invalid_proposal_name`,
  `proposal_unreadable`, `probes_unreadable`, `probes_invalid`,
  `candidate_invalid` (no single valid record), `kind_not_allowed`
  (`control_note`, `coordinator_identity`, `lane_obligation`, `work_artifact`
  or `control_reference` provenance), and `name_in_use` (a memory file of that
  name exists).
- **Read-only.** It writes nothing and records nothing. Proposal files are
  read with the same no-follow reader as records. The MCP tool
  `cortex_lesson_probe` takes `proposal` only.

A pass shows that recall's ranking finds the lesson for the chosen words. It
does not show that an agent searches for it, reads it or follows it.

## What this does not establish

Delivering a line or a tool does not show that an agent used it or read
Cortex before conversation history. That needs observed sessions. The command
records no read receipt; the opt-in [usage log](cortex-usage.md) records recall
calls and index reads through a host hook instead. Measuring the order of reads from session transcripts
is evaluation work outside looptender.
