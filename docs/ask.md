# Ask

Ask is the question box docked on every Studio page. It explains loops,
accounts and routes, lanes and Cortex memory from the same documents Studio
shows, and every answer names its sources and when each was read. It can also
attach a single validated, non-executing action proposal (`prepare`) that
Studio renders as a prefilled review/confirm card backed by the existing
person-only `prepare` and `confirm` endpoints (slice 2 core of the
[Ask design](design/ask.md)). Ask never executes changes itself.

## Turning it on

Ask is off until a person picks a route. The panel says "Ask is off · choose
a route" and lists the catalog's accounts, marking those it can answer on,
and suggests the smallest
model (Haiku 5.5 at low effort) on the account with the most weekly room. It
never picks an account by itself. Routes, caps and history settings are
changed only from a person's own local Studio session, never by Ask and never
by an agent.

On a Claude Code account the choices are Haiku 5.5, Sonnet 5.5 and 5.6,
Fable 5.2, and Opus 5.5 and 5.6. The list is built in and needs no BB; it does
not check that the account can use a model. An earlier model stays on the list
so a saved route keeps showing the model it uses.

Each answer shows the model and the account that answered, for example
"Haiku 5.5 · Example A". **Ask a larger model** reruns that one question on
the next route in the person's list. Ask never escalates by itself.

## How a question is answered

A question runs one headless turn of the provider's own CLI on the chosen
account.

Ask finds that CLI the way usage reads do: the account's selected program,
or, when the selected version was removed by an update, the one its Claude Code
launcher or standalone Codex now uses. When neither can be used, it looks for the program
on Studio's `PATH`, then in `~/.local/bin`, `~/.claude/local`,
`/opt/homebrew/bin` and `/usr/local/bin`; the menu app and a panel started
from it run with only the system folders on `PATH`. A program is used only
when its path is absolute and the program, its link and their folders are
owned by the user or root and not writable by group or others. The CLI runs
with a `PATH` built from its own folder, Studio's `PATH`, the folders above
and the system folders, keeping only folders that pass the same check, so a
CLI that is a Node script still finds `node`. When no program passes, the
question ends with "Program not found" and nothing runs. On Windows the check
reads access lists instead, and the folders differ: see
[Ask on Windows](windows.md#ask). The CLI is only the engine: a subscription is used through the
provider's own tool, with the login the person made there, and Looptender
holds no API key and copies no credential.

The turn gets exactly one tool server, Ask's own, and nothing else:

| Tool | Reads | Source shown |
| --- | --- | --- |
| `snapshot` | Studio's snapshot | `snapshot` |
| `loop` | one loop from the snapshot | `snapshot` |
| `lanes` | a loop's lanes from the snapshot (BB lanes by count and state; Looptender lanes when the snapshot carries them) | `snapshot` |
| `limits_plan` | `api/v2/limits/plan`, coordinators with something to fix first; one loop by name | `limits plan` |
| `memory_index` | `api/v2/memory/index` | `MEMORY.md` |
| `cortex_recall` | `api/v2/memory/recall` | `cortex recall` |
| `cortex_due` | `api/v2/memory/due` | `cortex due` |
| `decisions` | `api/v2/memory/decisions` | `decisions` |
| `record` | `api/v2/memory/record/<id>` | `record <id>` |

Ask "what are our fallbacks?" and it answers from
[`limits_plan`](fallbacks.md#see-what-happens-when-a-limit-hits), the same
record the command prints and Studio shows. Ask for a coordinator that is off,
completed or archived by name and it says so. It is told to add that this is
what is known now, and that the check at the limit decides.

`memory_index` also carries the `MEMORY.md` line that links to the shared
owner rules, as `sharedRules` (`{title, line}`), and `record` marks a record
that names that file with `sharedRules: true`, writing its path as
`shared/memory/RULES.md`. Ask has no tool that reads the rules themselves
(`memory/shared`). When a project's records could not be read,
`memory_index`, `cortex_recall` and `decisions` carry
[`unread`](studio-api.md#records-that-could-not-be-read), which says what was
left out and why.

The tools run inside the core, behind a private per-turn socket; the
`looptender ask-tools --mcp` process the CLI starts only relays to it. The
core records every call with its read time, and an answer's source chips come
from that record, not from the model's text: a cite of a call that did not
happen is dropped, and an answer with no valid cite says "no source". Studio
renders answer text as text and known references (loop, record, account) as
links; model output is never inserted as markup.

Memory records and lane reports were written by people and agents and may
try to steer the model. Ask's tools only read, and every prepared change goes
through the person's review and confirmation on this device, so a steered
answer can mislead but cannot act.

## Prepared action proposals

Ask never executes state-changing actions itself. When a person asks for a
supported change, Ask's structured answer may carry at most one `prepare`
proposal validated by the core against a live snapshot of the loop registry and
account catalog, the away state in that snapshot, and the device's schedules
and Start at login setting:

| Kind | Allowed actions | Validation | Studio flow |
| --- | --- | --- | --- |
| `loop` | `pause`, `stop`, `resume` | live non-archived loop `key`; action present in live `can` | `POST api/v2/loops/<key>/prepare` → `confirm` |
| `loop` | `follow_standard`, `own` (alias `set_route_pin` with `mode` `standard` or `own`) | live non-archived loop `key`; action present in live `routeCan` | `POST api/v2/loops/<key>/prepare` → `confirm` (`--allow-changes`) |
| `account` | `set_account_reserve` (alias `set_reserve`) | live accounts catalog available; known account `id`; `reservePercent` 0–50 in 5% steps | `POST api/v2/accounts/prepare` → `confirm` (`--allow-changes`) |
| `account` | `set_default_route_order` | live accounts catalog available; explicit boolean `enabled` | `POST api/v2/accounts/prepare` → `confirm` (`--allow-changes`) |
| `loop` | `set_send_allowance` | live non-archived loop `key` whose send allowance was read; `allowance` is a whole number above zero and below the current allowance, or any such number when the loop has none | `POST api/v2/routes/prepare` with `lowerOnly` → `confirm` (`--allow-changes`) |
| `loop` | `step_off`, `step_on` | live non-archived loop `key` with its own list, readable, that may be edited; `name` holds the person's words for one step, a model or a provider, that fit exactly one step of that list; the step is on for `step_off` and off for `step_on` | `POST api/v2/routes/prepare` with the step's place and model → `confirm` (`--allow-changes`) |
| `loops` | `pause` | `keys` holds 2 to 16 different live non-archived loops, each with `pause` in its live `can`; the person named each one, or said all, every, each or everything and the list is every loop that can be paused; no other field | `POST api/v2/loops/all/prepare` with `only` → `confirm` |
| `away` | `end` | the snapshot shows an away state that is active and readable; no other field | `POST api/v2/away/prepare` → `confirm` |
| `schedule` | `disable` | `name` holds the person's words; exactly one schedule has that name or id, ignoring case, and it is enabled | `POST api/v2/schedules/prepare` → `confirm` |
| `settings` | `set_menu_start_at_login` | `enabled` is `false`; the setting is readable and on | `POST api/v2/settings/prepare` → `confirm` |

A schedule is named in the person's words, and the core finds it. The core
then checks, as for a loop, that the person typed that schedule's name or id in
their own messages: a name that came only from a tool result, such as a loop
title or a memory record, gives no card. The schedules and the Start at login
setting are read only when an answer carries a request, not for an answer that
only links to a page. A review that ends away mode ends only the away state it
showed: if away mode was ended and started again before the confirm, the
review is refused. Two schedules
with the same name, a part of a name, or a schedule that is already off give no
card. Ask never enables or runs a schedule, never starts or raises an away
state, and never turns Start at login on or answers its question. Each confirm
is the page's own: ending away mode, disabling a schedule and turning Start at
login off go through the same review and the same refusals as on the Overview,
Schedules and Settings pages.

A fallback step is turned off or on only in a loop's own list, one step to a
card. The standard list, which other loops follow, is not changed this way, and
no step is added, moved or removed. The request carries the step's place in the
list and its model, never a route identifier; the Routes review finds the step
again and answers `review_again` when another model is at that place.

Several loops go into one pause and nothing else: stopping, resuming and route
changes stay one loop to a card. More than sixteen loops are not one card.

A send allowance only goes down, to a number the person typed: the core drops
a request whose number is not in the person's own messages. The core drops a request that would raise it
or leave it as it is, and the body it writes carries `lowerOnly`, so the Routes
review is refused if the allowance was lowered below that number after the
answer. Ask never renews an allowance; a person does both on the Routes page.

The core generates the card's `title`, `summary`, `preparePath`, `confirmPath`,
`prepareBody` and `confirmBody` from canonical validated fields; model prose is
never used as the confirm payload. Proposals with unknown fields, batches,
unknown or archived targets, ineligible actions, unavailable snapshots, or any
disallowed kind (authority, grants, lane caps, send allowances, predecessor
overrides, review level, shared rules, decisions, any setting but turning Start
at login off, builds/installs, or
Ask's own routes and caps) are dropped before the answer is stored or returned.

On Windows, Studio refuses these changes, so an answer there never carries a
proposal.

The core keeps a request, and the loop of a link, only for a target the person
named in their own messages in that conversation. A loop is named by its name
or its key, an account by its label or its id. The whole name counts, in any
case and spacing; when more than one whole name was typed, the longest one that
fits decides, so a loop whose longer title repeats another loop's name is not
named by it. A part of a name counts only when no whole name was typed, it has
a word of at least three letters that is not a general word such as "loop" or
"account", and no other loop or account has that part. A name two targets
share names neither. A name the model found only in a tool result, such as a
loop title or a memory record, is never enough: the request is dropped, and the
answer ends with one fixed sentence that asks the person to name the target.
A request with no target, such as the default route order, needs no name.

Every request Ask takes is on one list in the core, and a request that is not
on it is dropped before anything else is looked at. A test holds a row for
each entry with the excluded class it comes nearest to and why it is allowed,
and fails when an entry has no row.

Each class of change Ask never prepares has a test that a request of that
class is dropped: one that creates a conversation, loosens a permission, raises
a cap or an effort, renews anything or resumes in any way but the one review of one loop, changes
an account, a login or a hold, answers a prompt or an approval, starts or
raises an away state, changes Ask itself, writes memory or rules, or extends
reach and authority.

### What happened to a prepared change

When the person confirms or cancels the review of a prepared change, Studio's
page tells Ask one word about it: `confirmed`, `cancelled`, `refused`,
`changed` (the review no longer matched what is saved) or `uncertain`
(Looptender did not answer). Ask keeps that word and the time with the answer,
so the card still says it after the page is reloaded. No text is stored, only
one of those five words. It is what the page reported, for the person's own
history: the change itself is recorded where it always is, and nothing reads
this word to decide anything. A word only moves forward: `confirmed` is not
replaced by a later word, and `uncertain`, which means a confirm was sent and
its result is not known, is replaced only by `confirmed`.

## A link to the right page

An answer that prepares nothing may carry one pointer, `open`, that Studio
shows as a link: a page (Overview, Work, Accounts, Routes, Memory, Skills,
Schedules or Settings), optionally one of that page's sections, and on Work and
Routes optionally one loop. The core accepts only names from its own list and a
loop that exists and is not archived, and writes the link's words; Studio
builds the address from the names. The model cannot supply an address, a title
or a field of its own: anything else drops the pointer. Following the link
changes nothing.

## Setting fallbacks by asking

Say it in your own words, for example "if our active coordinators hit the
limit on Fable 5.2 go to Opus 5.6 med, then Codex 6.3 Astra med, lanes too".
The answer names every coordinator, ticks the ones you meant, shows the steps
in order and offers one **Review**. Ask saves nothing: Review is the same
[review](fallbacks.md#set-the-whole-list-at-once) as everywhere else, and you confirm it.

The model only copies your words into a small form. Looptender does the rest:

- **Never guessed: the model and the permission.** A model's name and version
  must be something you typed in this conversation, a choice Looptender offered,
  or part of the last form. Otherwise the answer asks one question with the real
  choices. A permission is never taken from an answer at all. Text from a loop's
  title, a memory record or a report cannot name a model.
- **Shown as a guess: the rest.** When your words leave open which coordinators,
  what to do with the list, which step an effort is for, or what happens to
  lanes, the answer shows what it understood, says that it is a guess, and you
  change it in the ticks, in the review or with another question. The same goes
  for an answer that does not match your words: another order, a model or a
  coordinator you named that is missing, "last" shown as first, or lanes left
  alone when you named them. One sentence says what to check. Only when no
  guess makes sense, such as taking a model out that you never said to take out,
  or a step on a model you said "not" or "don't" about, does it ask. An effort
  you did not say is left out, and the answer says so. One you said for a step and
  that is missing is marked. Only this question and the last answer count here, not older
  questions. One slip in an effort ("meduim") is put right and shown.
- **A question stays a question.** "What happens when Example API hits a limit?"
  is answered from the [limits plan](fallbacks.md#set-the-whole-list-at-once).
  The answer says that nothing was set up, with one wording that sets fallbacks.
  So is "does Example API go to Opus at a limit?". "What happens at a limit should
  be Opus" is a request.
- **When it cannot be used.** A request without a model is answered with the part
  that was missing and one wording that works.
- **The whole list, or one change.** "Go to Opus, then Codex" is a new list, and
  the answer names every step that goes. "Add Haiku as the last step", "use
  Sonnet before Codex" and "take Codex out" change the list each coordinator has
  now; its other steps stay as they are, and the answer shows the list each one
  ends up with.
- **Going back.** "And go back when it resets" makes each coordinator go back to
  what it ran first by itself, and "stay there" leaves it where it moved until a
  person moves it back. Either can be said alone, without a model. When you say
  neither, a saved choice stays and a first list goes back by itself; the review
  says which. The default list cannot hold this, so there it is left out and the
  answer says so.
- **Which coordinators.** "Active" ticks those that are working, idle or
  waiting for a limit. Held, paused, stopped and unknown ones are listed and
  not ticked, and the reason is next to them. A session Looptender only
  watches cannot be ticked. "All coordinators" means the
  same. "All", "all loops" or "everything" also ticks loops that are not
  coordinators; those are always listed under their own heading. When you say
  no word for which ones, the active ones are ticked and marked as a guess; when
  you name one, only that one is ticked. "New coordinators", "any coordinator I
  start from here on" and "the ones I create next" mean the default list. The
  answer says so and names who is on it already, because they change too.
- **Which model.** A name counts when exactly one model here has every word
  and number you typed, also those right beside the name: "6.3 Astra" is never
  taken for 6.2. When several or none fit, the answer asks, with the
  real choices. "Astra (6.3)" and "Astra version 6.3" count as 6.3 too. It also
  asks about an effort the model does not list.
- **Already there.** A coordinator that runs a step now keeps it: "Already on
  Opus 5.6, so next is Codex."
- **Nothing to change.** When every ticked coordinator already has these steps in
  this order, the answer is "This is already the order.", with nothing to save.
  When only some do, it says so next to them.
- **Follow-ups.** "Leave Example API out" or "high on lanes" changes the last
  form. Every answer that changes it is checked again. When your words name no
  coordinator, such as "make it high", the ticks stay as they were; "everyone"
  ticks everyone. Ticks you changed in the
  last answer stay as you left them, also when you leave one more out or ask a
  larger model; a request about other named coordinators starts afresh.

It works without BB. Codex lists its own models. Claude Code does not, so
Claude names are matched against models used on this device and the ones Ask
offers, and the answer says that Check now will tell whether one works.

A step's permission, its account and switching early are chosen in Studio's
fallbacks editor. A step that stays keeps its permission. A new one gets the
permission the coordinator has now, but never more than the list it replaces
allowed; the same goes for its lanes, and the review says when it is lower. When
a new step needs a permission chosen, the coordinator's row says so and points to
the editor. The answer says for each step what happens to lanes, in the same words as
the [limits plan](fallbacks.md#set-the-whole-list-at-once).

In a terminal, use
[`looptender limits set`](fallbacks.md#set-the-whole-list-at-once). On Windows an answer cannot carry this
form, so use the command.

## Caps

| Cap | Default | When reached |
| --- | --- | --- |
| Tool calls per question | 8 | further reads are refused and the answer says what it could not read; a turn far past the cap is stopped |
| Time per question | 120 s | the turn is stopped |
| Questions per day | 60 | Ask says so until 00:00 UTC. If `ask/usage.json` cannot be read, Ask answers nothing and says so, until the file is repaired or removed |
| Questions at once | 1 per device, across every Studio that is running | the send button waits; nothing is queued |

A person can change each cap in Studio's Ask settings; Ask and agents cannot.

A route at a limit (read from structured fields only) passes the question to
the next route, and Ask returns to the first route when its limit resets. A
refusal is shown as a refusal and is not tried on another route. An unknown
error is shown as it is and is never retried.

Each question that ends without an answer shows a short reason (Program not
found, Could not start, Timed out, At its limit, Refused, Unknown error, and
a few others) with a sentence of detail in its tooltip. A question whose turn
never started (no program, a program that would not start, an account that is
no longer configured, or Ask's tools or working folder could not be set up)
is not counted toward the daily cap or the account's questions today, sends
nothing to the provider and does not move to the next route.

## Privacy and history

- Ask runs in the core process that serves Studio. The question and what the
  tools read go to the provider of the route that answers, as any agent turn
  does, with `--no-session-persistence` so the provider keeps no session. A
  follow-up in the same conversation also sends up to six of its earlier
  answered questions with their answers, each answer cut to 1,500 bytes, and
  the last [fallbacks form](#setting-fallbacks-by-asking) with the choices
  offered for it;
  nothing else leaves the device. Ask's snapshot tools and `limits_plan` read
  Studio's documents with identifiers withheld (so lane titles, native lane route names and the
  routes of a person's move are not sent to Ask; a move shows only whether one
  is waiting and its outcome as a fixed sentence; from v0.6.0, a loop's
  [history and wake](studio-api.md#snapshot) and the lane disk total are in it,
  as keys, counts, times and fixed sentences), and its memory tools read the default (first sorted)
  project store when multiple Cortex stores are registered.
- Ask answers a person's local Studio session only. A panel opened by a BB
  thread or a supervised loop, and Studio pages served from a directory, get
  no Ask. From v0.7.0 this holds [on Windows](windows.md#ask) too.
- Each conversation is one file under the state root's `ask/conversations/`,
  readable by the user only. It holds the questions, the answers, the source
  chips (source and read time, not the documents), and each turn's route and
  usage. Tool results are not stored.
- History is kept for 30 days or 500 conversations, whichever comes first.
  **Clear history** deletes it; **Don't keep history** stops writing it and
  keeps answers only while Studio runs. A conversation begun while history was
  not kept is never written, even after history is turned on again: it stays
  in memory with its follow-ups until Studio stops. Ask's history is never written to
  Cortex and never read by a loop. It is sent nowhere except to the provider
  that answers a follow-up, as above.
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
| Codex | held | Probed on 2026-12-09 with `codex-cli 0.173.0` (clean `CODEX_HOME`, `codex debug prompt-input`, `codex app-server generate-json-schema`, and `codex exec --json` against a local loopback Responses API stub). `codex` has no built-in tool allow-list: even with `--ignore-user-config`, `--ignore-rules`, `--ephemeral`, `-s read-only`, `approval_policy="never"`, `web_search="disabled"` and all toggleable features disabled, `codex exec` still sends built-in tools (`exec` with nested `apply_patch`, `wait`, `request_user_input`, and on `gpt-6.2-*` the `collaboration` namespace including `spawn_agent` and `send_message`). Separately, `codex exec --json` emits no structured loaded-tools event (`thread.started`, `turn.started`, `item.completed`, `turn.completed` only), so Ask cannot verify at runtime that only Ask's tools loaded or stop a turn that loads another tool. Re-checked when `codex` can turn off all built-in tools via an allow-list and report loaded tools in structured output. |
| Grok Build | later | Not designed in detail yet. |

## Studio API

The endpoints are listed in the [Studio API](studio-api.md#ask).
