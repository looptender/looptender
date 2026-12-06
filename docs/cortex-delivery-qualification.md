# Cortex delivery qualification: Claude Code (CXT3)

Roadmap item CXT3 asks whether Cortex content that looptender delivers reaches
one host's model, and keeps four stages apart. This page records a run on one
host, Claude Code. The harness is
[`tools/cortex-delivery-qualification`](../tools/cortex-delivery-qualification/README.md),
and the raw result is
[`results/claude-code-2.1.337.json`](../tools/cortex-delivery-qualification/results/claude-code-2.1.337.json).
Every fixture is fictional and lives in a fresh temporary directory.

| Stage | What counts as evidence here |
| --- | --- |
| Written | The harness wrote the file, and its SHA-256 is unchanged after every run of the case. |
| Discovered | Claude Code's own `InstructionsLoaded` hook named the file. |
| Included | With every built-in tool off, the model repeated a random marker found only in that file. For recall, the host's stream shows the tool result carrying the marker. Without that, the stage is **unknown**: a missing marker does not show the file was left out. |
| Applied | The model's answer to the case question is the value the file gives. |

## Pinned route

- Claude Code 2.1.337, run directly as `claude -p --output-format stream-json`.
  This is the CLI, not the BB-launched route a looptender loop uses.
- Model `claude-opus-5-5`, effort `medium` (the host's init event confirmed the model).
- `--setting-sources project,local`, `--no-session-persistence`, `--strict-mcp-config`,
  `--tools ""`. User settings, user memory, account connectors and built-in
  tools are kept out on purpose, so the only context sources are the fixture's.
- looptender built from `8ed141d0` (main after #837, #839, #841) for packet v3
  and `cortex recall --mcp`.
- Run 2026-12-06 17:36:53–17:37:48 UTC.

## How discovery is observed without a model call

The fixture's own `.claude/settings.json` adds two hooks. `InstructionsLoaded`
logs each instruction file the host loads, with its memory type, load reason
and the file that imported it. `UserPromptSubmit` refuses the prompt (exit 2),
so the host ends the turn before any model request. The harness checks the
host's notice (`blocked_by_hook`), zero reported cost and zero tokens. Each
discovery run is repeated; the two sets of loads must match. Every run,
discovery included, names its model and a spend cap (`--max-budget-usd`, 0.05
for discovery), so a block that stopped working could spend little. Hook events
arrive in varying order, so their order says nothing about context order.

## Results

All 65 checks passed. Six model sessions ran (one per model case). The check
that no run changes a fixture file was added after this run, in review; a
free discovery-only rerun with it passed all 56 of its checks.

| Case | Discovered (host hook) | Included / applied (model session) |
| --- | --- | --- |
| control: no memory file | nothing | No marker, answer `null`. Request 3,202 input tokens: the baseline. |
| normal: `CLAUDE.md` importing a packet v3 file with `@cortex/packet.md` | `CLAUDE.md` (session start); `cortex/packet.md` (include, parent `CLAUDE.md`) | Both markers repeated; the answer came from the packet. +930 tokens over control. |
| normal: other files in the same fixture | Not loaded at start: `sub/CLAUDE.md` (nested), an import written inside a code span, an unreferenced `NOTES.md`, the packet's source records | Markers not repeated: unknown, as expected with tools off. |
| shadowed: cwd `app/`, with `CLAUDE.md` in the parent, `app/CLAUDE.md`, `app/.claude/CLAUDE.md`, `app/CLAUDE.local.md` and `app/sub/CLAUDE.md`, each naming a different deploy colour | All four at session start (parent and `app/` files as Project, `CLAUDE.local.md` as Local); `app/sub/CLAUDE.md` not loaded | All four markers repeated. The answer was the `CLAUDE.local.md` value. +518 tokens. |
| shadowed, with `claudeMdExcludes` naming the parent `CLAUDE.md` | The three `app/` files; the parent file not loaded | Not run. |
| import depth: `CLAUDE.md` → `d1.md` → … → `d7.md` | `d1.md` to `d4.md` loaded; `d5.md` to `d7.md` not | Not run. |
| oversized: one `CLAUDE.md` of about 160 KB, markers at start, middle and end | `CLAUDE.md` (session start) | All three markers repeated. +51,820 tokens over control, about the whole file. No truncation was seen, and no size warning in print mode. |
| stale: packet built, then its source records changed (a new decision supersedes the old) | `CLAUDE.md` and `cortex/packet.md`, the same as a current packet | The old packet's marker and its superseded value came back. Regenerating the packet from the changed source gives a different `binding`, so looptender can tell the delivered file is stale; the host cannot. |
| recall: `cortex recall --mcp` given with `--mcp-config`; prompt starts with the Cortex-first wake line | Server `cortex` connected; one tool, `mcp__cortex__cortex_recall` (from the host's init event, no model call) | The model called the tool twice. The tool result carried the record's marker, and the answer was the recorded value. +9,341 tokens. |

Cost as reported by the host: $0.58 for the six sessions, 82,717 input and
756 output tokens. An earlier batch of the same six cases (all checks passed,
$0.59) ran before three harness fixes: `--strict-mcp-config` on every case,
markers inside the packet records, and token deltas. Twelve sessions in all, within the
standing approval for bounded fictional batches of about 15.

## What this shows for delivery

- **Packet v3 by file.** A packet written into the project and imported from
  `CLAUDE.md` is discovered, included and applied. The import must sit on its
  own line, outside code, and within four hops of the session-start file.
- **Shadowing.** Claude Code does not pick one file. It loads every ancestor
  and project file, so a stale decision in a parent `CLAUDE.md` reaches the
  model next to the current one. In this one run the model followed
  `CLAUDE.local.md`. That is model behaviour on one case, not a host precedence
  rule. To keep a file out, `claudeMdExcludes` works.
- **Budget.** The host has no visible cap at 160 KB: the whole file goes into
  every request. The cost is per request, so size matters more than any cut-off.
- **Staleness.** The host has no currentness check. Packet v3's `binding`
  makes staleness detectable at the source, not at the host.
- **Recall.** `cortex recall --mcp` is discovered from an explicit
  `--mcp-config`, and its result reaches the model when the model calls it. The
  #841 pointer line went into the prompt here, so it was in the request by
  construction. With only this one case, it is unknown whether the line or the
  question caused the call.

## What stays open

- **The BB-launched route.** A loop's lane runs Claude Code through BB, with user
  settings, user memory, auto-memory, plugins and hooks loaded. This run kept them out. The
  same harness pointed at that route's flags is the next step.
- **Context order.** Neither the hook nor the stream shows where in the request
  each file sits.
- **Exact request bytes.** Inclusion is inferred from repeated markers and
  token deltas. No request was intercepted, by design.
- **Discovery beyond start.** Nested `CLAUDE.md` files and path-scoped rules
  load when the agent reads files in their tree. With tools off this was not
  exercised.
- **Breadth.** One run per case, one model, one effort; no sizes above 160 KB.
  Other hosts (Codex, Grok Build, ACP) are not covered.

CXT3 stays unchecked on the roadmap until the BB-launched route is qualified.
