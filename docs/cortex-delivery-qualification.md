# Cortex delivery qualification: Claude Code (CXT3)

Roadmap item CXT3 asks whether Cortex content that looptender delivers reaches
one host's model, and keeps four stages apart. This page records runs on one
host, Claude Code 2.1.337, by two routes: the CLI run directly, and Claude Code
as BB launches it for a loop's lanes ([below](#the-bb-launched-route)). The harness is
[`tools/cortex-delivery-qualification`](../tools/cortex-delivery-qualification/README.md),
and the raw results are
[`results/claude-code-2.1.337.json`](../tools/cortex-delivery-qualification/results/claude-code-2.1.337.json) (CLI) and
[`results/claude-code-bb-2.1.337.json`](../tools/cortex-delivery-qualification/results/claude-code-bb-2.1.337.json) (BB).
Every fixture is fictional and lives in a fresh temporary directory.

| Stage | What counts as evidence here |
| --- | --- |
| Written | The harness wrote the file, and its SHA-256 is unchanged after every run of the case. |
| Discovered | Claude Code's own `InstructionsLoaded` hook named the file. |
| Included | With every built-in tool off, the model repeated a random marker found only in that file. For recall, the host's stream shows the tool result carrying the marker. Without that, the stage is **unknown**: a missing marker does not show the file was left out. |
| Applied | The model's answer to the case question is the value the file gives. |

## Pinned route

- Claude Code 2.1.337, run directly as `claude -p --output-format stream-json`.
  This is the CLI; the BB-launched route a looptender loop uses is qualified
  [separately](#the-bb-launched-route).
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
  `CLAUDE.md` is discovered, included and applied. This qualifies a route; it
  does not make packets the default. Since 2026-12-07 the default is the index
  plus `cortex recall` ([default delivery](cortex-recall.md#default-delivery-the-index-plus-search)). The import must sit on its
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

## The BB-launched route

A looptender loop's lanes are BB threads, and BB starts Claude Code itself,
through the Agent SDK, with its own system prompt additions, plugins and
skills. BB has no option for setting sources, tools or a spend cap, so the
same fixtures were run as BB threads instead:
[`bb_route.py`](../tools/cortex-delivery-qualification/bb_route.py) builds
them, each case ran as one BB thread with the case directory as an unmanaged
environment and the case prompt as its first message, and the script then
scored the hook log and the thread's stored output, log and context snapshot.

### Pinned route

- BB thread, provider `claude-code`, model `claude-opus-5-5`, reasoning level
  `medium`, default permission mode, BB command sandbox on. Claude Code
  2.1.337 (the `version` field of each session's transcript).
- BB sets `CLAUDE_CONFIG_DIR` from the project environment, to a per-account
  configuration directory.
- looptender built from `4a8fbb38` (main after #843, #844).
- Run 2026-12-06 18:33–18:38 UTC. Seven threads, each a single turn,
  left idle.

### How discovery is observed

The fixture's project hooks (`InstructionsLoaded`, `UserPromptSubmit`,
`SessionStart`) ran in every BB session, so BB loads project settings. The
hook log path is written into the hook command, because a BB thread takes no
extra environment. Two cases that only need discovery (`shadowed-excluded` and
`import-depth`) share one fixture, `overrides-imports`, whose hook refuses the
prompt: BB recorded the refusal and zero tokens. The other six ran one model
turn each. Tools cannot be switched off in a BB thread, so the prompt starts
"Do not use any tool"; a case fails if any tool was used.

### Results

All 74 checks passed.

| Case | Discovered (host hook) | Included / applied (BB thread) |
| --- | --- | --- |
| control: no memory file | nothing; no memory file at all, user or project | No marker, answer `null`. Request 33,276 tokens: the BB baseline. |
| normal, placed below the home directory as a BB worktree is | `CLAUDE.md` (session start); `cortex/packet.md` (include, parent `CLAUDE.md`); plus one file from outside the fixture, see below | Both markers repeated; the answer came from the packet. +1,560 tokens over control, 445 of them the outside file. |
| shadowed | The same four files as the CLI run; `app/sub/CLAUDE.md` not loaded | All four markers repeated; answer from `CLAUDE.local.md`, as in the CLI run. +531 tokens. |
| overrides-imports: `claudeMdExcludes` names the parent `CLAUDE.md`; `app/CLAUDE.md` imports `d1.md` → … → `d7.md` | The three `app/` files; the excluded parent not loaded; `d1.md` to `d4.md` loaded, `d5.md` to `d7.md` not | Not run: prompt refused by the hook, zero tokens. |
| oversized: one `CLAUDE.md` of about 160 KB | `CLAUDE.md` (session start) | All three markers repeated. +51,828 tokens; BB's context snapshot counts the file at 51,687. |
| stale | `CLAUDE.md` and `cortex/packet.md` | The old packet's marker and superseded value came back, as in the CLI run. |
| recall: `cortex recall --mcp` from the project's `.mcp.json`, approved by name in `.claude/settings.local.json`; Cortex-first line in the prompt | — | The model called `ToolSearch` to load the deferred tool, then `cortex_recall`; the tool result carried the record's marker and the answer was the recorded value. |

Discovery and the answers matched the CLI run in every case they share.

### What else the BB route loads

Counted from the control thread's context snapshot and hooks; names of content
are not recorded.

| Source | On the BB route |
| --- | --- |
| User memory (`CLAUDE.md` in the configuration directory) | None: the per-account directory BB points `CLAUDE_CONFIG_DIR` at holds none. |
| Ancestor memory | Below the home directory, `~/.claude/CLAUDE.md` loads as a **Project** memory file at session start (445 tokens), because `.claude/CLAUDE.md` in any ancestor directory counts as project memory. A home-directory `AGENTS.md` was present and not loaded, with the fixture's own `CLAUDE.md` in place. A fixture under a temporary directory loaded nothing from outside. |
| Auto memory | No memory file appeared for the fixtures. |
| Skills | 73 skills, 9,550 tokens: 28 from BB's packaged skills, 21 from other plugins, 24 with no plugin namespace. |
| MCP | Two BB tools, deferred (945 tokens). The project's `.mcp.json` server was added when approved in local settings. |
| Built-in tools | 3,451 tokens loaded, 20,041 deferred. |
| System prompt | 4,041 tokens. |
| Messages | About 16,300 tokens before the question; in the first thread 14,979 of them were attachments, which the snapshot does not break down further. |

So on this route a Cortex file competes with about 33,000 tokens of host
context, against 3,202 on the bare CLI. Ancestor files are the real
contamination risk: any `CLAUDE.md` or `.claude/CLAUDE.md` above a worktree
reaches the model next to the delivered packet, and `claudeMdExcludes` keeps
one out on this route too.

### Cost

BB reports tokens, not cost. At list price for Claude Opus 5.5 ($4 input, $8
one-hour cache write, $0.20 cache read, $20 output per million tokens; BB's
sessions use the one-hour cache), the six model threads come to about $1.47:
331,667 input tokens (177,832 cache write, 153,819 cache read, 16 uncached)
and 1,025 output. The oversized case is $0.58 of it, each other case about
$0.16–$0.22, and the discovery thread nothing. On a subscription this is usage,
not a bill. Seven threads, within the standing approval for bounded fictional
batches.

## What stays open

- **Context order.** Neither the hook nor the stream shows where in the request
  each file sits, on either route.
- **Exact request bytes.** Inclusion is inferred from repeated markers, token
  deltas and BB's context snapshot. No request was intercepted, by design.
- **Discovery beyond start.** Nested `CLAUDE.md` files and path-scoped rules
  load when the agent reads files in their tree. With tools off this was not
  exercised.
- **BB route specifics.** Default permission mode only; a managed worktree was
  not used (the home placement stands in for its ancestors). No spend cap can
  be set on a BB thread.
- **Breadth.** One run per case, one model, one effort; no sizes above 160 KB.
  Other hosts (Codex, Grok Build, ACP) are not covered.

Both routes are qualified for the cases above, so CXT3 is checked on the
roadmap. The open items are stages this method cannot observe, not cases left
unrun.
