# Ask

Ask is the question box docked on every Studio page. It explains loops,
accounts and routes, lanes and Cortex memory from the same documents Studio
shows, and every answer names its sources and when each was read. This is
slice 1 of the [Ask design](design/ask.md): read-only questions and answers.
It never changes anything, and it shows no action cards yet.

## Turning it on

Ask is off until a person picks a route. The panel says "Ask is off · choose
a route" and offers the accounts it can answer on, suggesting the smallest
model (Haiku 5.5 at low effort) on the account with the most weekly room. It
never picks an account by itself. Routes, caps and history settings are
changed only from a person's own local Studio session, never by Ask and never
by an agent.

Each answer shows the model and the account that answered, for example
"Haiku 5.5 · Example A". **Ask a larger model** reruns that one question on
the next route in the person's list. Ask never escalates by itself.

## How a question is answered

A question runs one headless turn of the provider's own CLI on the chosen
account. The CLI is only the engine: a subscription is used through the
provider's own tool, with the login the person made there, and Looptender
holds no API key and copies no credential.

The turn gets exactly one tool server, Ask's own, and nothing else:

| Tool | Reads | Source shown |
| --- | --- | --- |
| `snapshot` | Studio's snapshot | `snapshot` |
| `loop` | one loop from the snapshot | `snapshot` |
| `lanes` | a loop's lanes from the snapshot (BB lanes by count and state; Looptender lanes when the snapshot carries them) | `snapshot` |
| `memory_index` | `api/v2/memory/index` | `MEMORY.md` |
| `cortex_recall` | `api/v2/memory/recall` | `cortex recall` |
| `cortex_due` | `api/v2/memory/due` | `cortex due` |
| `decisions` | `api/v2/memory/decisions` | `decisions` |
| `record` | `api/v2/memory/record/<id>` | `record <id>` |

The tools run inside the core, behind a private per-turn socket; the
`looptender ask-tools --mcp` process the CLI starts only relays to it. The
core records every call with its read time, and an answer's source chips come
from that record, not from the model's text: a cite of a call that did not
happen is dropped, and an answer with no valid cite says "no source". Studio
renders answer text as text and known references (loop, record, account) as
links; model output is never inserted as markup.

Memory records and lane reports were written by people and agents and may
try to steer the model. Ask can only read, so a steered answer can mislead
but cannot act.

## Caps

| Cap | Default | When reached |
| --- | --- | --- |
| Tool calls per question | 8 | further reads are refused and the answer says what it could not read; a turn far past the cap is stopped |
| Time per question | 120 s | the turn is stopped |
| Questions per day | 60 | Ask says so until 00:00 UTC |
| Questions at once | 1 | the send button waits; nothing is queued |

A person can change each cap in Studio's Ask settings; Ask and agents cannot.

A route at a limit (read from structured fields only) passes the question to
the next route, and Ask returns to the first route when its limit resets. A
refusal is shown as a refusal and is not tried on another route. An unknown
error is shown as it is and is never retried.

## Privacy and history

- Ask runs in the core process that serves Studio. The question and what the
  tools read go to the provider of the route that answers, as any agent turn
  does, with `--no-session-persistence` so the provider keeps no session;
  nothing else leaves the device. Ask's snapshot tools read Studio's snapshot
  with identifiers withheld (so lane titles and native lane route names are
  not sent to Ask), and its memory tools read the default (first sorted)
  project store when multiple Cortex stores are registered.
- Ask answers a person's local Studio session only. A panel opened by a BB
  thread or a supervised loop, and Studio pages served from a directory, get
  no Ask.
- Each conversation is one file under the state root's `ask/conversations/`,
  readable by the user only. It holds the questions, the answers, the source
  chips (source and read time, not the documents), and each turn's route and
  usage. Tool results are not stored.
- History is kept for 30 days or 500 conversations, whichever comes first.
  **Clear history** deletes it; **Don't keep history** stops writing it and
  keeps answers only while Studio runs. Ask's history is never written to
  Cortex, never read by a loop and never sent anywhere.
- Usage is kept in `ask/usage.json` (last 14 days): questions per day and per
  account, tokens, and the provider's list-price figure for the turn. The list
  price is a size, not a charge; the subscription is flat. Accounts shows Ask
  as one more user of an account.

Ask's files (`ask/config.json`, `ask/usage.json`, `ask/conversations/`) are
versioned on their own; nothing goes into `state.json`.

## Providers

Ask runs behind a provider-neutral engine interface (`ask.Engine`): a route,
a model, a prompt and Ask's tool server go in; an outcome, the answer text,
the tool trace and usage come out. Each provider adds one engine. An engine
is accepted only when its CLI can run with Ask's tools alone, with every
built-in tool off, and say so in structured output.

| Provider | State | Why |
| --- | --- | --- |
| Claude Code | available | `--tools ""` turns off every built-in tool, `--strict-mcp-config` loads only Ask's server, `--permission-mode dontAsk` refuses anything not allowed, and the init event lists the loaded tools; a turn that loads any other tool is stopped before it answers. Verified with a real run on 2026-12-07. |
| Antigravity | held | `agy` 1.5.25 has no tool allow-list. Deny rules cover only file reads and writes, URL fetches and commands, so `search_web`, browser, subagent and scheduling tools stay available; strict tool permission also refuses Ask's own server and the run still reports success. Re-checked when `agy` offers a tool allow-list, or a strict mode that admits a named MCP server and reports a refused tool as a failure. |
| Codex | not verified | Its CLI has feature switches for shell, web search, browser, apps and plugins, but every probe run on 2026-12-07 ended before a model turn (accounts at their limits, one login needing renewal). Re-checked after the limits reset. |
| Grok Build | later | Not designed in detail yet. |

## Studio API

The endpoints are listed in the [Studio API](studio-api.md#ask).
