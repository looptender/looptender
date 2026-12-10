# Ask Looptender (design)

Status: design decided 2026-12-07. Slice 1 is built and described in
[Ask](../ask.md). The owner took every recommendation; the
[decisions](#decisions) are listed at the end. Decision 9 (providers) was
changed later the same day: see [Providers and the engine
adapter](#providers-and-the-engine-adapter).

Studio's Ask panel says "Not connected yet" because there is nothing behind
it: no part of the core answers a question. It is not an account or login
problem. This page designs that part.

## What Ask is

Ask is a chat docked on every Studio page (Overview · Work · Accounts ·
Memory · Skills, with Ask docked on the right; a full-screen sheet on
phones). It does two things:

- **It explains.** Loops, accounts and routes, lanes and their reports, and
  Cortex memory, from the same reads Studio shows, and every answer names its
  source and when that source was read.
- **It prepares.** A question that asks for a change gets a prepared change,
  never the change itself. The person confirms it through the same confirm
  path that Studio's buttons use. Ask never acts on its own.

Ask is not a coordinator. It does not message, start, steer or read BB
threads or any loop's conversation, and loops never read Ask.

## Who answers

### On the person's own routes, no API keys

Each question runs one headless agent turn through the existing headless
runner (`internal/adapter/runner`), the same machinery that Looptender lanes
and limit probes use. The provider's own CLI runs under a route's account
setting (`CLAUDE_CONFIG_DIR` for Claude Code, the Codex home for Codex), on a
subscription login the person made with the provider's official tool.
Looptender never logs in, never holds an API key, and never copies a
credential.

Ask has its own ordered list of routes, `ask.routes`, chosen from the routes
and accounts the person already configured. The [preferred routes](../glossary.md)
rule applies: a question goes to the first route with room, and Ask returns to
the most preferred route when it has room again. A limit is read only from
structured fields, as everywhere else. A refusal, a policy block or an account
restriction is not a limit: the answer says the provider refused, and Ask does
not try another route. An unknown error is shown as it is and is not retried.

The default model is the provider's smallest one (for Claude Code, Haiku 5.5
at low effort). Most questions are lookups over a few small documents. A
**Ask a larger model** button on an answer reruns that one question on the
next model in the person's list. Ask never escalates by itself.

Until the person picks a route, Ask is off and the panel says so in one line:
"Ask is off · choose a route". It never picks an account for the person.

### Usage, counted and capped

Every turn's structured result is recorded: the route, the provider's
reported tokens and list-price figure, and any rate-limit readings the turn
carries (Claude Code's `rate_limit_event`, already parsed for probes). They
are kept in Ask's own usage file and reported:

- in Accounts, as one more consumer of the account ("Ask · 14 questions
  today");
- in [usage measurement](usage-measurement.md) as consumer kind `ask`;
- as readings that keep the account's windows current, like a probe's.

The list-price figure is a size, not a charge: the subscription is flat. Caps
exist to stop runaway turns, not to save usage:

| Cap | Proposed default | When hit |
| --- | --- | --- |
| Tool calls per question | 8 | the turn ends and the answer says what it could not read |
| Time per question | 120 s | the runner stops the process; "Ask stopped after 2 min" |
| Questions per day per device | 60 | "Ask's daily limit is reached; it resets at 00:00 UTC" |
| Questions at once | 1 | the send button waits; no queue |
| Stand aside for loops | off (see decision 3) | Ask skips a route whose account a loop uses and whose 5-hour window is above the set share |

Follow-up questions carry the conversation's earlier questions and answers
(text only, not tool results), at most the last 6 exchanges. Each turn runs
with `--no-session-persistence` or the provider's equivalent, so the provider
CLI keeps no session file of its own: Ask's transcript store below is the only
record.

### A new kind of conversation

[AGENTS.md](../../AGENTS.md) says Looptender creates a conversation in exactly
three cases. An Ask turn is a fourth: a headless session started by a
person's question. The AGENTS.md amendment lands with slice 1, in the pull
request that builds Ask turns, and adds it on these terms: started only by a question typed in a person's local
Studio session, one at a time per device, capped per day, no tools but Ask's
read-only ones, no session kept by the provider, and an unknown outcome is
shown and never retried. The owner approved this case (decision 1).

## What it can read

The turn gets exactly one tool server, `looptender ask-tools --mcp` (stdio),
passed with a strict MCP configuration so no other server loads. The
provider's built-in tools are turned off: no shell, no file reads, no web.
Which flags achieve that for each CLI (for Claude Code, `--strict-mcp-config`,
`--tools` and an allow list naming only Ask's tools; for Codex, a read-only
sandbox and its MCP setting) is verified with a real run in slice 1, not
assumed. The results, including why Antigravity is held, are in
[Providers and the engine adapter](#providers-and-the-engine-adapter).

Every tool is read-only and returns the JSON that [Studio API v2](../studio-api.md)
already defines, or a new read-only document added to that schema:

| Tool | Returns | Source label |
| --- | --- | --- |
| `snapshot` | `api/v2/snapshot`: summary, needs-you, loops, accounts with windows and burn | `snapshot` |
| `loop` | one loop from the snapshot by key or name | `snapshot` |
| `memory_index` | `api/v2/memory/index` | `MEMORY.md` |
| `cortex_recall` | `api/v2/memory/recall?q=` (ranked as `cortex recall --query`) | `cortex recall` |
| `cortex_due` | `api/v2/memory/due` | `cortex due` |
| `decisions` | `api/v2/memory/decisions` | `decisions` |
| `record` | `api/v2/memory/record/<id>` | `record <id>` |
| `lanes` | new `api/v2/loops/<key>/lanes`: each lane's state and, for Looptender lanes, its handoff outcome and summary as `lanes show` reports them | `lanes show <id>` |

Every result carries `readAt`. The rules of the Studio API hold for every
tool: no paths, transcript text, prompt text, thread IDs or hold notes;
missing evidence is never a zero; lists are capped and say how many were left
out. BB lanes are reported by count and state only, as today, because
Looptender does not read their messages. Ask cannot read BB thread history,
session logs, credentials, configuration files or anything outside these
documents.

### Answers cite what was read

The model returns a structured answer, not free HTML:

```json
{
  "parts": [ { "t": "Two loops are waiting for you: " }, { "loop": "k1" }, { "t": " and " }, { "loop": "k3" } ],
  "cites": [ { "call": "call_1" } ],
  "prepare": null
}
```

The core turns each `cite` into a source chip from the tool call it names,
taken from the turn's own record of calls, not from the model's text:
"snapshot · read 09:00", "record example-route-order · read 09:01". A cite
naming a call that did not happen is dropped. An answer left with no valid
cite is shown with "no source" in place of a chip. Studio renders text and
known references (loop, record, account) only; model output is never inserted
as markup. A record chip links into Memory, a loop chip into its detail.

This is the shape the directions mockups drew: a status answer listing what
needs the person with its source and read time, and a recall answer showing a
decision record with its provenance and what it supersedes.

### Untrusted text

Memory records and lane summaries were written by people and agents, and the
model may be steered by what they say. Ask's tools only read, and every
change goes through the person's confirmation, so a steered answer can
mislead but cannot act. The confirm step shows the core's own review, not the
model's words, for the same reason.

## What it can do

Ask prepares; the person confirms; the core acts. There is one confirm path
for chat and for buttons.

### The prepared change

When a question asks for a change, the answer's `prepare` field names it in
a fixed shape, for example `{"kind": "loop", "action": "pause", "key": "k2"}`
or `{"kind": "start_lane", "loop": "k1", "fields": {...}}`. The core checks
it against an allow list before Studio shows anything. It never comes from
parsing the answer's text. Two forms follow.

**A request card.** For a change to something that exists (pause, stop,
resume, approve a handoff request, move a loop to another account, resolve or
defer a due obligation), the answer shows a card: what was asked, in the
core's words, and one button, **Review**. Review makes Studio's page call the
existing `POST api/v2/loops/<key>/prepare` from the person's own session. The
Ask turn has no session and never sees the form value, so it cannot call
prepare or confirm. The core returns its `Preview` (its own lines, the
control record it reviewed, a two-minute expiry), and the card becomes that
review with **Confirm on this device**. Confirm is the existing
`POST …/confirm`, with every check it already has: a person's session for
resume and the other person-only changes, the reviewed record unchanged, and
an OS presence check (Touch ID or password) where the change involves
authority. Until confirmed, the card says what is true: "not resumed ·
waiting for your confirmation".

**A prefilled form.** "Start a lane to update the docs page" opens the Work
tab's **New** form with the fields Ask could fill (loop, repository, route,
brief text) and nothing submitted. The Work tab is a separate design (see
"Work tab (separate design)"); this page defines only the handoff: Ask passes
the fields as a draft in the page (never through the server as a pending
change), the form validates them like any typed input, and the person starts
the lane with the form's own button and checks. A field Ask could not fill
stays empty; nothing is guessed.

Request cards need a `prepare` in the core for each action. Today the core
has pause, stop and resume. Approving a handoff request, moving a loop to an
account, and resolving or deferring a due obligation get cards only when the
core has a person-confirmed prepare and confirm for them; until then Ask says
where to do it instead of showing a card.

### What Ask never prepares

Changes to authority, holds and grants cannot be started from chat, even as
a card: granting or enrolling authority, lane caps (`lanes enable`), send
allowances, the held-predecessor override, review level, shared rules or the
decisions record, settings files, builds and installs, and Ask's own routes
and caps. Asked for one, Ask explains what it would do and names the page or
command where the person does it, with no button. The allow list is enforced
in the core, not by the model's instructions, and a test proves each refused
kind is dropped.

Further limits: at most one prepared change per answer; no batches ("pause
all" stays a button on Overview); a card expires with its review; a confirm
from Ask is recorded in the control history with origin `studio-ask`, so the
record shows which path started it. A resume prepared by Ask is refused for a
loop whose own conversation asks to clear its hold, as every resume is.

## Privacy

- **Local.** Ask runs in the process that serves Studio (the core daemon). The
  tools, the transcript and the usage record stay on the device. The question
  and the tool results Ask reads go to the provider of the route that answers
  it, as any agent's turn does; that is the only thing that leaves the device.
  Studio says this once, under the input box: "Answers come from <route>.
  Questions and what Ask reads go to <provider>."
- **Person only.** Ask's endpoints answer a person's session only (Info's
  `person: true`). An agent already has the CLI and the `cortex_recall` MCP
  tool and has no reason to spend a person's routes through Studio.
- **No remote.** Ask's endpoints are not served to another device. When
  passkey remote access exists, Ask from a remote device is a separate
  decision, and confirming a card from there needs a passkey assertion like
  any remote confirm.
- **Transcripts, with limits.** Each conversation is one file under the state
  root's `ask/` directory, readable by the user only. It holds the
  questions, the answers, the cite chips (source and read time, not the
  documents read), any prepared change and its outcome, and the route and
  usage of each turn. Tool results are not stored; they can be read again.
  Retention: 30 days or 500 conversations, whichever comes first, removed at
  the next start or daily. Studio has **Clear history** and a **Don't keep
  history** switch. Transcripts are never written to Cortex, never read by a
  loop, and never sent anywhere.

## State and API

Nothing goes into `state.json`. Ask keeps its own versioned files, which older
builds ignore: `ask/config.json` (routes, caps, retention), `ask/usage.json`
and the transcripts. The installed state format does not change.

Studio API v2 grows in schema 2, additively:

| Path | What |
| --- | --- |
| `GET api/v2/` | `Info` gains `ask`: `off`, `no_route`, `ready`, `answering` or `at_limit`, and the route's label |
| `POST api/v2/ask` | a question; person session, form header; returns the conversation and turn ids |
| `GET api/v2/ask/<conversation>/events` | server-sent events for the answer as it arrives |
| `GET api/v2/ask/<conversation>` | the conversation as stored |
| `POST api/v2/ask/<conversation>/stop` | stop the running turn |
| `POST api/v2/ask/clear` | delete all transcripts |
| `GET api/v2/loops/<key>/lanes` | lane states and Looptender lane reports (read-only) |

Choosing Ask's routes and caps is a settings change from a person's local
session, on the Accounts page, not from Ask.

## Failure model

| What happens | What the person sees | What Ask does |
| --- | --- | --- |
| Route at a limit (structured) | answer from the next route, chip names it | prefers the first route again when it has room |
| Every route at a limit | "All Ask routes are at a limit; the first resets at 14:00" | nothing until a reset |
| Provider refusal | "The provider refused this question" | no other route, no retry |
| Unknown error or no result | the error class, "Ask could not answer" | no retry |
| A tool cannot read its source | the answer says which source was unavailable | no zeros, no guesses |
| Cap reached | which cap, and when it resets | stops the turn |

## Slices

**Slice 1: read-only Q&A.** `ask/config.json` and the route list; one
headless turn per question through the provider-neutral engine adapter, with
Claude Code as the first engine that passed the tool-restriction check; the `ask-tools` MCP server with the
tools above; structured answers with checked cites; transcripts with
retention, clear and don't-keep; usage records in Accounts; schema 2 endpoints;
Studio's panel wired with the states above; the AGENTS.md change. Acceptance:
fixture tests with a stand-in agent for routing, caps, cite checking,
retention and refusal; a test that the turn's tool list contains only Ask's
tools; and one real run on a fictional memory store and loops, recorded with
its usage, before the owner tries it.

**Slice 2: prepared changes.** The `prepare` field and the core's allow list;
request cards for pause, stop and resume through the existing confirm path;
the prefilled New form for the Work tab; then cards for handoff approval,
account moves and due obligations as each gets a person-confirmed prepare in
the core. Acceptance: tests that each never-prepared kind is dropped, that a
card's confirm passes the same checks as the button's, and that a stale
review is refused.

**Later, not designed:** Codex and other providers' routes, Ask from a remote
device, more than one memory store.

## Providers and the engine adapter

Later on 2026-12-07 the owner changed decision 9, relayed by the
coordinator: Ask must support every subscription (Antigravity, Codex, Claude
Code, Grok Build) behind one provider-neutral adapter, with Antigravity built
first because Claude usage was running low. Restricting a turn to Ask's
read-only tools is a safety requirement: if a provider cannot do it, its
engine is held and reported rather than built around. The provider's CLI is
only an engine, because a subscription can be used only through the
provider's own tool; Studio shows the model and the account that answer (for
example "Haiku 5.5 · Example A"), never the name of the tool.

The adapter is `ask.Engine`: a route, a model, the prompt and Ask's tool
server go in; an outcome, the answer text, the tool trace and usage come
out. The core records the tool calls itself, so citations never depend on an
engine's own report. A second engine is one more implementation registered
for its provider.

**Antigravity: held.** Probed on 2026-12-07 with `agy` 1.5.25 and
`gemini-4-hydrogen-low` on a fictional workspace with one stand-in MCP
server, in three runs:

1. Deny rules for every action the permission settings name (file read and
   write, URL read, execute and download, commands) and an allow rule for the
   MCP server. The MCP tool worked, file reads and commands were denied, and
   `search_web` still ran: web search, browser, subagent, scheduling and
   messaging tools are not covered by any rule, and every run loads 60
   built-in tools. The run exited 0 with `status: SUCCESS`.
2. The same with strict tool permission. Every tool was refused, including
   the MCP server; the answer was empty and the run still exited 0 with
   `status: SUCCESS`.
3. Strict, allowing the server as `mcp(askprobe)`, `mcp(askprobe/probe_read)`
   and `mcp(askprobe:probe_read)`. The same as run 2.

`agy` has no tool allow-list, and its MCP servers can be added for one run
only through a workspace file. Antigravity is re-checked when `agy` offers a
tool allow-list, or a strict mode that admits a named MCP server and reports
a refused tool as a failure rather than a success.

**Claude Code: built.** `--tools ""` turns off every built-in tool,
`--strict-mcp-config` with `--mcp-config` loads only Ask's server,
`--allowedTools` names only Ask's eight tools, `--permission-mode dontAsk`
refuses anything else, `--setting-sources ""` skips settings that could add
hooks, and `--no-session-persistence` keeps no session. The init event lists
the tools the turn loaded; a turn that loads any tool other than Ask's is
stopped before its answer is used. A real run on 2026-12-07 (Haiku 5.5 at low
effort, two questions over a fictional snapshot and memory) loaded exactly
the eight `mcp__ask__*` tools, answered both with checked citations, and cost
$0.0015 at list price.

**Codex: held.** Earlier live probe runs on 2026-12-07 ended before a model
turn (accounts at their limits, one login needing renewal). Probed offline on
2026-12-09 with `codex-cli 0.173.0` using a clean `CODEX_HOME`, `codex debug
prompt-input`, `codex app-server generate-json-schema`, and `codex exec --json`
against a local loopback Responses API stub. Two hard gaps block an Ask engine:

1. **No built-in tool allow-list.** Even with `--ignore-user-config`,
   `--ignore-rules`, `--ephemeral`, `--skip-git-repo-check`, `-s read-only`,
   `-c approval_policy="never"`, `-c web_search="disabled"` and all toggleable
   features disabled (`shell_tool`, `unified_exec`, `apps`, `plugins`,
   `browser_use`, `computer_use`, `image_generation`, `view_image`,
   `sleep_tool`, `hooks`, `skill_search`, `multi_agent`, `multi_agent_v2`,
   `tool_suggest`, `goals`, `memories`, `code_mode`, `code_mode_host`), `codex
   exec` still sends built-in tools in the model request: `functions` (`exec`
   with nested `apply_patch` and MCP resource tools, `wait`,
   `request_user_input`, plus async variants on `gpt-6.2-*`) and, on
   `gpt-6.2-sol` and `gpt-6.2-astra`, `collaboration` (`followup_task`,
   `interrupt_agent`, `list_agents`, `send_message`, `spawn_agent`,
   `wait_agent`). Disabling `code_mode_host` still leaves those tools in the
   request while emitting a runtime error item. `Config`, `ConfigRequirements`
   and `ThreadStartParams` schemas confirm no built-in tool allow-list or
   disable-all-builtins setting exists.
2. **No structured loaded-tools event.** `codex exec --json` emits only
   `thread.started`, `turn.started`, `item.completed`, `turn.completed` (plus
   `error` and `turn.failed`). Unlike Claude Code's `system/init` event, it
   never reports the turn's loaded tools, so Ask cannot verify at runtime that
   only Ask's MCP tools loaded or stop a turn that loads another tool.

Codex is re-checked when `codex` provides a hard tool allow-list that disables
every built-in tool and emits the loaded tool list in structured output.

**Grok Build:** not yet probed.

## Decisions

Decided 2026-12-07: the owner took every recommendation below ("as you
recommend").

1. **A fourth kind of conversation.** Allow Ask turns as a new case in
   AGENTS.md's conversation rule, on the terms [above](#a-new-kind-of-conversation).
   *Decided: yes.* The AGENTS.md amendment lands with slice 1.
2. **Default model and route.** *Decided:* Ask off until the person picks a
   route; Studio suggests the smallest model (Haiku 5.5) on the account with
   the most weekly room. No automatic escalation; a per-answer "Ask a larger
   model" button.
3. **Stand aside for loops.** Should Ask skip an account that a loop uses when
   its 5-hour window is nearly used? *Decided: off by default*, an adjustable
   share like the usage reserve (owner 2026-12-06: reserve default 0%).
4. **Caps.** *Decided:* 8 tool calls and 120 s per question, 60 questions a
   day, one at a time.
5. **Transcript retention.** *Decided:* 30 days or 500 conversations, with
   clear and don't-keep.
6. **Who may ask.** *Decided:* a person's local session only.
7. **Lane reports.** *Decided:* Ask reads Looptender lanes' handoff outcome
   and summary, shown as written by the lane; BB lanes by count and state
   only.
8. **Which changes get cards.** *Decided:* pause, stop and resume in slice 2,
   then handoff approval, account moves and due obligations as the core gets
   a confirm path for each. Authority, holds and grants never get a card;
   presence (Touch ID) is required where the button path requires it.
9. **Providers.** *Decided:* Claude Code first, Codex second; others later.
   *Changed later on 2026-12-07:* every subscription goes through one
   provider-neutral engine adapter, Antigravity first; Antigravity is held
   at the tool-restriction gate and Claude Code is built first. See
   [Providers and the engine adapter](#providers-and-the-engine-adapter).
