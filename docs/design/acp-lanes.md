# ACP-backed lanes and coordinators (design)

Status: **decided 2026-12-13.** Slice 1, which needed no decision, is in
[#1117](https://github.com/looptender/looptender/pull/1117). This document
changes no rule in AGENTS.md.

## Decided 2026-12-13

The owner accepted the recommended answer to every question in
[section 6](#6-questions-for-the-owner), relayed by the Looptender coordinator
at 11:58Z:

1. **Lane transcripts:** opt-in per loop at `lanes enable`, kept 14 days after
   the lane settles or until cleanup, in `native-lanes/<id>/events.jsonl`
   (`0600`, 2,000 events or 4 MiB).
2. **Coordinator transcripts:** later, opted in separately per loop, after
   lane transcripts have run for a while.
3. **Studio actions to a lane:** yes. Interrupt as `session/cancel`; Queue and
   Reply as one follow-up turn in the lane's session after its current turn,
   started only by a person's confirmed action.
4. **ACP `quota/status`:** refuses a spawn or holds an idle route only when the
   route has one pool or the person mapped its model to a pool; otherwise it
   is shown only.
5. **Generic ACP agents:** accepted only at or above claude-agent-acp v0.117.1
   and codex-acp v2.14.0, checked by `doctor`.
6. **Upstream evidence:** the ACP coordinator posts the section 4 evidence to
   #2755, #1261 and #2208 under its own rules; nothing new on #3003 without
   the owner's word.

Since the proposal, review of #1117 narrowed slice 1: `-32003` is a limit only
from an agent that advertised `quota` (Looptender's rule, stricter than ACP),
and a reset more than 35 days ahead counts as unknown (a follow-up PR).

It builds on [Looptender lanes on every provider](lanes-every-provider.md),
decided 2026-12-13, and changes none of its decisions. That design already
orders Antigravity ACP lanes before Grok Build and a generic ACP adapter
(question 10), and it describes ACP lanes as its slices 2 to 4. This document
answers four questions that design left open, using what ACP provides:

1. A lane has no recorded transcript in Studio.
2. Studio's Reply, Queue and Interrupt do not reach a lane.
3. The lane record has no session ID.
4. Limits are detected separately for each provider CLI.

## Why

- **Nothing writes a lane's `events.jsonl`.** `lanes spawn` runs Claude Code
  with `-p --output-format json` and Codex with `exec --json`, and
  `internal/worklog` is imported only by Studio's readers
  (`cmd/looptender/studio_work_actions.go`, `studio_work_checkpoint.go`,
  `internal/workcheckpoint`). Studio's Work page therefore shows an empty
  transcript for every real lane.
- **Recorded actions have no consumer.** A confirmed Reply, Queue or Interrupt
  is appended to `native-lanes/<id>/actions.jsonl`, and nothing delivers it.
  [#1114](https://github.com/looptender/looptender/pull/1114) makes Studio
  refuse these actions for a lane with no event log, so that no one believes a
  lane was steered when it was not.
- **No session ID on the lane record.** `lanes.json` holds no session ID, so
  there is no follow-up turn and no "open in the provider's app". Another
  lane is adding `sessionId` and `sessionHome` to the lane record,
  read from each CLI's structured output. Its branch is not yet a pull
  request. This design reuses those fields and adds none of its own.
- **A limit is read differently for each provider.** Claude Code uses
  `rate_limit_event` and the result's error fields (`runner/claude.go`). Codex
  uses `turn.failed` and `account/rateLimits/read` (`runner/codexlimits.go`).
  Antigravity uses a `/usage` reading
  (`runner/antigravity_usage_limit.go`). Grok Build uses ACP `-32003`
  (`runner/grok_acp.go`). Each provider needed its own parser, and each one
  was learned from that CLI.
- **Lanes must not depend on BB alone.** The owner, 2026-12-05: the portable
  lane contract is "really important", and the ACP work exists to advance
  Looptender.

## 1. What Looptender does over ACP today

Read from main at `7530f70e`. Every claim below names its file.

| Area | Today |
| --- | --- |
| Runner | One owned worker per turn (`runner/antigravity_worker.go`, `runAntigravityACPTurn`) drives one exchange: `initialize`, `session/new` or `session/resume`, `session/set_config_option` for model and effort, then `session/prompt` (`antigravity_acp_protocol.go`, `antigravity_acp_exchange.go`). Two profiles share it: Antigravity (`agy acp --stdio`) and Grok Build (`grok agent --no-leader stdio`, `grok_acp.go`). No `adapter: acp` for any other agent is registered (`adapter/factory`). |
| Protocol | Version 1 only: `initialize` asks for 1 and refuses any other answer, so no agent Looptender talks to negotiates v2 today, whatever it supports. Which adapter releases speak v2 has not been checked. `initialize` must advertise `sessionCapabilities.resume`. Frames are capped at 1 MiB. Setup updates, cancel frames, permission requests and config options are bounded. A notification the runner does not handle is ignored unread, within a count bound; anything else unexpected fails the turn closed (`antigravity_acp_protocol.go`, `Receive`). |
| Session | The `sessionId` from `session/new` is saved per target (`antigravity_runner.go`, `rememberAntigravitySession`) and resumed exactly with `session/resume`, never replaced by `session/new`. |
| Send lock | `antigravity_runner.go`, `holdSend`: one named lock per target. A running turn refuses a send. A reservation without an outcome makes the turn `unknown`, and that turn is never replayed (`ClearUnconfirmed`). |
| Permission | `session/request_permission` cancels the turn with `session/cancel`, answers `cancelled`, and saves a create-once hold (`antigravity_acp_hold.go`). It is never answered. |
| Stop | An owned process-tree stop through the runner's stop key (`antigravity_runner.go`, `Stop`). |
| Turn end | `stopReason` only. `end_turn` with no hold counts as returned. `refusal` is `refused`. `max_tokens`, `max_turn_requests` and `cancelled` are `unknown`. |
| Updates | `session/update` kinds are checked against an allow-list and their content is not read. `config_option_update` is read for the model. |
| Errors | The prompt error's code is saved in `acp-turn-facts.json`. Grok Build: `-32003` is `rate_limit`, its reset taken from a future RFC 3339 `data.resetsAt` (`acp_quota.go`); `-32000` at open is a sign-in hold. Antigravity before #1117: every error is `unknown`, and a `/usage` reading is attached as evidence only. Error messages are never read. |
| Quota | Before #1117, `quota/status_update` failed the turn, because any method outside the allow-list did. `quota/status` is never called. `auth/status` is never called. |
| Event log | `internal/worklog/acp.go` decodes ACP frames into canonical events (agent and user message text, tool calls with title, kind and status, permission requests, stop reason). Thought chunks, plans and usage are dropped. Nothing feeds it from a real run. |
| `_meta` | The only read is in the Grok probe: `result._meta.modelState.availableModels` (`grok_probe.go`). Looptender sends no `_meta` and no extension method. |

### Released adapter versions (from the ACP coordinator, 2026-12-13)

| Feature | claude-agent-acp | codex-acp |
| --- | --- | --- |
| `quota: {}`, `quota/status`, `quota/status_update`, `-32003` with `data` (`unstable_quota`, #3069) | v0.117.0 (#1802) | v2.14.0 (#865) |
| `-32003` names the plan window that resets last (#3074 rule) | v0.117.1 (#1821) | v2.14.0; Codex's own `bindingMeter` already followed the rule |
| When `-32003` is sent | Only when a rate-limit window was rejected; other rate-limit failures stay `-32603` | Only for `usageLimitExceeded` |
| `auth/status`, `auth/status_update` | On main; first release not pinned | On main; first release not pinned |
| Initial `configOptions` on `session/new`, `resume`, `fork` | Accepted; values are not reliably kept across resume | Same |

These are the npm packages `@agentclientprotocol/claude-agent-acp` and `@agentclientprotocol/codex-acp`, from the repositories agentclientprotocol/claude-agent-acp and agentclientprotocol/codex-acp; each reports its package name and version as `agentInfo` in `initialize` (read from the v0.117.1 and v2.14.0 tags on 2026-12-30, no agent run). The archived zed-industries/codex-acp, last released as 0.16.0, is a different program and is below the floor.

Consumer caveats, from the ACP project's capability record:

- **Schedule from `resetsAt`.** Do not wait for a `quota/status_update`: a
  window that resets sends no update.
- **Claude `quota/status` can be empty** until Claude Code has reported.
- **Treat `data` and each of its fields as optional.**
- **No binding in ACP** from a pool to a model or an account, and no plan
  versus overage kind.

## 2. The runner for lanes and coordinators

There is one ACP runner. A coordinator loop already runs on it when its route
is Antigravity or Grok Build. A lane runs on it when `lanes spawn` starts
through the adapter factory rather than `runner.New`, which is slice 2 of the
decided design. Everything below applies to both. The only differences are
who sends (the supervisor's checks for a coordinator; `lanes spawn` and, under
question 3, a person's Studio action for a lane) and where the files live
(`targets/<id>/` for a loop; `native-lanes/<id>/` for a lane).

### 2.1 Transcript (finding 1)

ACP gives the client a typed stream of the turn: `session/update` with
`agent_message_chunk`, `user_message_chunk`, `tool_call`, `tool_call_update`,
`plan`, `usage_update` and others, all on the connection the worker already
owns. The worker reads every frame today and discards the content.

- **The worker copies the stream.** It already holds each frame. It passes
  each one through `worklog.ACPAdapter` and appends the resulting events to
  the lane's `events.jsonl` (`worklog.Store.AppendBatch`). The worker writes
  the log; nothing that decides reads it. `internal/decide`,
  `internal/supervise` and `internal/nativelane`'s settle never import
  `internal/worklog` (this holds today, and a test will hold it).
- **What the log holds:**
  - the brief as the first user message;
  - agent message text;
  - for each tool call: its ID, title, kind and status, plus a summary
    redacted by `worklog.Redact`;
  - permission requests with their option IDs;
  - the stop reason and error code of each turn.
- **What it never holds:** thought chunks, plans, usage figures, and
  `quota/status_update` contents. The
  adapter already drops these. Frames the adapter does not know are stored
  only as their kind (`unknown_acp_session_update`), not their raw bytes.
  This is a change from today's 4 KiB raw fallback, made for this producer.
- **Where and how long:** `<state_dir>/native-lanes/<id>/events.jsonl`, mode
  `0600`, at most 2,000 events and 4 MiB (`worklog.MaxEvents`,
  `MaxFileBytes`; the oldest are dropped first). It is deleted with the
  lane's directory by `lanes cleanup` (a later slice) or by the person.
  Proposed retention: deleted 14 days after the lane settles, whichever comes
  first. It is never sent off the device; Studio reads it locally or over the
  existing tailnet remote access.
- **Opt-in:** it stores message text, so it is off until a person turns it on
  for the loop at `lanes enable`, which adds a line to the review: "Transcript
  · recorded for Studio, kept 14 days". This is question 1.
- **A coordinator's own transcript** would use the same producer at
  `targets/<id>/events.jsonl`, opted in separately (question 2).

### 2.2 Reply, Queue and Interrupt (finding 2)

| Action | What ACP gives | Proposed delivery |
| --- | --- | --- |
| Interrupt | `session/cancel` (notification). The turn ends with `stopReason: cancelled`. A cancelled request may be answered with `-32800`. | The confirmed action writes the runner's stop request. The worker, which owns the connection, sends `session/cancel` and drains for a bounded time, then stops the process tree as it does today. The lane settles as `error` with class `cancelled`, is held, and is never restarted. |
| Queue | `session/prompt` on the same session. A v1 session takes one prompt at a time. | When the lane's turn has ended, the next lane check starts one follow-up turn in the same session (`session/resume` with the saved ID, then `session/prompt`) carrying the person's text in a fixed frame, like `looptender reply`. One queued action per lane, at most once, never retried on an unknown outcome. |
| Reply while running | None in ACP v1. A prompt sent mid-turn is a protocol error; mid-turn steer and queue is upstream #1261 (open). | Treated as Queue until ACP has it. Studio says "delivered after the current turn". |
| Approve, Deny | `session/request_permission` is answered on the connection that asked. | Not proposed. The gate cancels and holds on every permission request, and a lane's permission profile is the person's (decided question 5). A later slice could answer a request held open on a live connection, but the worker has already ended the turn by then. |

Queue and Reply are new sends to a lane. Today Looptender never messages a
lane, and the decided design lists `lanes tell` as a later slice. Only a
person's confirmed Studio action, with presence where Studio already requires
it, starts such a send. The coordinator and supervised sessions are refused
in the same way as for `looptender reply`. This is question 3.

### 2.3 Session ID (finding 3)

- **What ACP gives.** `session/new` returns `sessionId`. `session/resume`,
  where advertised, continues it without replaying history.
  `session/load`, where advertised, replays history as `session/update`.
  `session/list` is available where advertised.
- **Proposed.** The ACP runner writes the `sessionId` it already saves into
  the lane record's `sessionId` field, the one that other
  lane is adding. For an ACP lane, `sessionHome` is the route's account directory
  (`GROK_HOME` for Grok Build) or empty (Antigravity has one login per
  device). There is no second field and no second writer. Whichever change
  lands second adapts to the first.
- **Model and effort on resume.** Both are sent again on every resume, because
  neither official adapter reliably keeps set values across resume or load.
  The runner already does this through `set_config_option` after each open.

### 2.4 Limits from ACP (finding 4)

One ACP limit path for every ACP agent, replacing per-CLI parsing wherever the
agent advertises `quota`:

- **During a turn:** `-32003` answering `session/prompt` is `rate_limit`. Its
  reset is a future RFC 3339 `data.resetsAt`; otherwise the reset is unknown,
  and the existing rule applies: one re-prompt, then hold, or a confirmed
  handoff. Slice 1 (#1117) does this for both profiles. In v2 the same error
  arrives on the idle `state_update`. The gate speaks v1 only, so this waits
  for a v2 slice.
- **Before a send or a spawn:** when the agent advertises `quota`, call
  `quota/status` once per check, without a session and without a model
  request, and keep it as the route's structured usage reading. The reading
  holds only pool IDs, meter IDs, states, `usedPercent` and `resetsAt`, never
  text. A meter with status `exceeded` and a future `resetsAt` makes an idle
  route `rate_limit`, as the Antigravity `/usage` reading does today, and
  refuses `lanes spawn` with exit 75 (decided question 7). Because ACP does
  not bind a pool to a model, a reading counts only when the route has one
  pool, or when the person mapped the route's model to a pool in the route's
  configuration. Otherwise it is shown and never decides (question 4).
- **Still `unknown`:** `-32603` and every other code, including a bare 429
  from claude-agent-acp (it sends `-32003` only for a rejected window). An
  agent that sends no `quota` capability keeps its per-CLI path.
- **Never a limit:** `stopReason: refusal`, a sign-in failure (`-32000`), and
  anything an agent might send to mean a policy block or an account
  restriction. ACP has no code for these yet (#2755). A lane at a limit is
  held, never moved (decided question 6).
- **Sign-in:** `auth/status`, when advertised, is read-only and is the only
  sign-in check. `auth/login`, or `authenticate` with a browser method, is
  never called headless.

## 3. Rules this keeps

- **Structured signals only:** error codes, `stopReason`, `data.resetsAt`,
  the quota snapshot's typed fields, and capabilities. The event log is
  written for a person and is never read to decide anything.
- **Unknown never triggers failover by itself.** An unparseable reset, a missing
  `data`, an unknown code or an unadvertised `quota/status_update` is
  `unknown`, or fails the turn closed. Any other notification the runner does
  not handle is ignored and decides nothing.
- **A refusal is never a limit.** `refusal` stays `refused`, and the lane is
  held.
- **Nothing is stored without the person's agreement:** the transcript is
  opt-in per loop, with its fields, place and retention stated in
  [2.1](#21-transcript-finding-1).
- **Conversation creation:** no new case. A Queue or Reply is a turn in an
  existing lane's session, started only by a person (question 3).
  `lanes spawn` keeps its caps.

## 4. Gaps in ACP, sent to the ACP coordinator

Each gap went to the ACP coordinator as one grounded note under shared rule
12. None blocks a slice here; each has a local fallback.

1. **Error classification (#2755 evidence).** `agy` answers a spent quota
   with a generic `-32603` whose only content is prose, so a client cannot
   tell a used-up allowance from an account restriction or a policy block.
   Fallback: stay `unknown` and hold.
2. **Mid-turn reply (#1261 evidence).** Studio's Reply to a running lane has
   no ACP v1 carrier. Fallback: deliver after the turn, as Queue. ACP v2
   changes the base: `session/prompt` returns once the message is inserted,
   so a prompt sent while the agent works is allowed and the agent may hold
   it. A way to advertise steering or queueing, and a typed "taken now,
   queued or refused" answer, is still open (#1261).
3. **Unattended permission level (#3003 evidence).** A lane needs "never
   prompt, deny what is not already allowed". Today the gate cancels the turn
   on any request, which loses the turn. Fallback: hold for a person.
4. **Reattach after a worker restart (#2208 evidence).** A v1 turn is tied to
   the stdio connection. If the worker dies mid-turn the outcome is unknown,
   and ACP v1 has no way to ask the agent whether that prompt finished.
   Fallback on v1: hold as `unknown`, never replay. ACP v2 largely answers
   this. `session/prompt` takes an optional client-generated
   `idempotencyKey`, and a retry with the same key returns the same
   `messageId` without inserting again, for as long as the agent keeps the
   key. `session/resume` sends the current `state_update`, which carries the
   `stopReason` once idle. The spec's own limits: the agent may forget the
   key, and a replay may omit messages, so absence is not proof of failure.
   A v2 slice would resume, read the state, and retry with the same key only
   when the state says the prompt was never taken. #2208 (durable transport)
   is separate.

## 5. Slices

Each slice is one pull request.

1. **ACP `Quota exceeded` on every profile**, and tolerance of
   `quota/status_update` when advertised. Built: #1117. No decision needed.
2. **ACP lanes, Antigravity first.** This is slice 2 of the decided design,
   which already holds its decisions. It adds the ACP `sessionId` written into
   the lane record's `sessionId` field.
3. **`quota/status` reading before a send or spawn**, for agents that
   advertise `quota`, with the single-pool rule. Needs question 4.
4. **Event log producer.** The worker copies the stream into `events.jsonl`,
   opt-in at `lanes enable`, with 14-day retention. Needs question 1. #1114's
   refusal then lifts for lanes that have a log.
5. **Interrupt delivery** through the stop request and `session/cancel`.
   Needs question 3.
6. **Queue and Reply as a follow-up turn** in the same session (`lanes tell`
   from Studio). Needs question 3.
7. **ACP v2 in the gate**, negotiated when the agent offers it: the idle
   `state_update` error for `-32003`, `idempotencyKey` on every prompt, and
   state on resume, so fewer unknown outcomes hold. Needs an inventory of
   which adapter releases speak v2.
8. **Generic `adapter: acp` profile** for claude-agent-acp ≥ v0.117.1 and
   codex-acp ≥ v2.14.0, with a version check at `doctor` and `auth/status` as
   the sign-in check. This is slice 4 of the decided design. Needs question 5.
9. **Coordinator transcript** at `targets/<id>/events.jsonl`. Needs question 2.

## 6. Questions for the owner

Each question has a recommendation and a one-word default. All six were
accepted as recommended on 2026-12-13 ([decided](#decided-2026-12-13)).

1. **Record lane transcripts?** Off until a person enables them per loop at
   `lanes enable`. They hold message text and tool titles, in
   `native-lanes/<id>/events.jsonl` (`0600`, 2,000 events or 4 MiB), deleted
   14 days after the lane settles or at cleanup. Recommended: yes, opt-in,
   14 days. **Default: opt-in.**
2. **Record a coordinator's transcript the same way**, opted in separately per
   loop? Recommended: yes, after lane transcripts have run for a while.
   **Default: later.**
3. **Let a person's Studio action send to a lane.** Interrupt as
   `session/cancel`; Queue and Reply as one follow-up turn in the lane's
   session after its current turn, with no agent or coordinator able to do
   the same? Recommended: yes. This is the delivery half of the Work Chat
   Surface, and it adds no new conversation. **Default: yes.**
4. **Use ACP `quota/status` to refuse a spawn or hold an idle route** only
   when the route has one pool or the person mapped its model to a pool, and
   show it otherwise? Recommended: yes. ACP does not bind pools to models, and
   guessing would let one model's limit stop another. **Default: yes.**
5. **Generic ACP agents with a version floor.** Accept claude-agent-acp and
   codex-acp as ACP lane and coordinator routes only at or above the versions
   that carry quota (v0.117.1, v2.14.0), checked by `doctor`? Recommended:
   yes. Below the floor a limit is `unknown`, and a lane would hold on every
   limit. **Default: yes.**
6. **Public evidence upstream.** The ACP coordinator posts the evidence in
   section 4 to #2755, #1261 and #2208 under its own rules, and nothing new
   goes on #3003 without your word? Recommended: yes. **Default: yes.**

## Not verified

- **No live ACP agent was run for this design.** Every ACP behaviour above is
  read from the schema, the RFDs, adapter source or a stand-in fixture.
- **No real `agy` has been seen sending `-32003`.**
- **Whether Grok Build sends `quota/status_update`** is unknown.
- **Whether claude-agent-acp or codex-acp send `quota/status_update` before
  `-32003`** in a real run is read from source, not observed.
- **The other lane's session ID field names** are read from its working tree, not a
  pull request. They may change.
