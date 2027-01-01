# How far a Sessionpipe-observed loop can match a BB loop (design)

Status: **accepted 2026-12-30, partly built.** The owner accepted every
recommended answer ([decided](#decided-2026-12-30)).
[Where it stands](#where-it-stands-2027-01-01) lists each stage, and the
[parity table](#1-parity-table) describes `main` on 2027-01-01. The rest is
the proposal as it was put, answering the owner's question of 2026-12-30,
"Why no lanes in sessionpipe etc like bb parity"; where it describes what
Looptender does "today", it means before these stages were built.

## Where it stands (2027-01-01)

| Stage | State | Where |
| --- | --- | --- |
| 1. Say where a wake lands, and notice a copy | On main. A Claude Code session is woken only [while it listens](../sessionpipe.md#a-claude-code-chat-has-to-be-listening) | [#1631](https://github.com/looptender/looptender/pull/1631), [how it works](../sessionpipe.md#a-wake-answered-by-a-copy) |
| 2. Observed children | On main, opt-in | [#1630](https://github.com/looptender/looptender/pull/1630), [how it works](../sessionpipe.md#observed-children) |
| 3. Looptender lanes for an observed Claude Code coordinator, with lane routes and `lanes wait` | On main. Tested with stand-in agents; no real observed session has started a lane | [#1632](https://github.com/looptender/looptender/pull/1632), [how it works](../native-lanes.md#lanes-for-an-observed-coordinator) |
| 4. The finished-lane wake for a `wake_only` loop | Not built. Its condition, a wake delivered to a real session, was [met once](#a-wake-answered-in-the-chat-itself) on 2027-01-01, with `sessionpipe wait` running in the chat. Whether to take it up is not decided | [Decision 5](#decided-2026-12-30) |
| 5. Limits | The tier-1 half is on main, opt-in. No request for tier 0 is recorded as posted upstream; a post needs the owner's approval | [#1634](https://github.com/looptender/looptender/pull/1634), [how it works](../sessionpipe.md#limits-from-a-tier-1-file-opt-in) |
| 6. A nudge during a turn | Not built. Its condition, a wake delivered to a real session, was [met once](#a-wake-answered-in-the-chat-itself) on 2027-01-01, with `sessionpipe wait` running in the chat. Whether to take it up is not decided | [Decision 8](#decided-2026-12-30) |
| 7. Fallback from an observed session to a headless route | Decided 2027-01-01 as a lane the person starts from a ready command; built with its page, not yet on main. The loop itself is not moved | [Carrying on at a limit](observed-session-carry-on.md) |

Turning on wakes from `init`, with a review, is a separate design: accepted,
not built ([#1622](https://github.com/looptender/looptender/pull/1622)).
Since this page was accepted, the real program has delivered a wake to a
[stand-in agent](../testing.md#a-wake-delivered-to-a-stand-in-agent). On 2027-01-01
one wake reached a real Claude Code agent, and a copy of the session answered it,
not the session in the open window
([evidence](../testing.md#sessionpipe-first-wake-to-a-real-agent-2027-01-01)).
Later that day another was
[answered in the open chat itself](#a-wake-answered-in-the-chat-itself), with
`sessionpipe wait` running there. Watching has been seen with a real agent: a
Claude Code chat [inside VS Code](vscode.md#seen-in-vs-code-on-2027-01-01), on
2027-01-01.

## The short answer

A BB loop reads and sends through BB, which hands Looptender typed limits,
child threads, a stop and a way to create a thread. A Sessionpipe-observed
loop reads one tier-0 file and, when a person opts in, sends one kind of
message: a wake to an idle session. Every other difference has one of three
causes:

- **Missing upstream (U).** Sessionpipe does not offer it where Looptender
  reads: limits and error classes are tier 1, and nothing can stop a session
  that runs in a person's own window.
- **Missing in Looptender (L).** Nothing forbids it; it was never built.
  **Lanes were here until stage 3.** No rule said an observed coordinator could
  not have Looptender lanes. They were refused because a lane ran on one of the
  loop's own routes, and an observed loop had no route a lane could run on.
- **Held (H).** A rule in AGENTS.md or an owner decision stops it: the send
  boundary (only an idle wake was approved, 2026-11-24), the hold on answering
  through Sessionpipe ("BACK", #233), and the rule that Looptender never
  extends its own reach.

One finding matters before any of the stages: at Sessionpipe 0.22.1, a wake
sent to an idle Claude Code session that is open in a window, with no
`sessionpipe wait` parked in it, is by upstream's own specification answered
by **a copy of that session**, not by the session
([section 2](#2-what-sessionpipe-0221-offers)). It was read first, and then
[seen once](../testing.md#sessionpipe-first-wake-to-a-real-agent-2027-01-01) on 2027-01-01: the copy answered, and
the session in the window had no new turn. Since stage 1, Looptender sends such
a session nothing until it
[listens](../sessionpipe.md#a-claude-code-chat-has-to-be-listening).

### A wake answered in the chat itself

Seen once, on 2027-01-01, on macOS with VS Code 1.151.1, the Claude Code
extension 2.1.358 and Sessionpipe 0.22.1. With `sessionpipe wait` running in
the background of an open chat, Looptender's idle wake was answered in that
same chat, in 13.5 seconds, with no copy. The words typed in the chat were:

> Run `sessionpipe wait` in the background and keep it running.

Claude started it again by itself afterwards. Without it, a copy answers and
the chat shows nothing; Looptender now sends no wake in that case. Other harnesses, a longer run and whether Claude always
starts it again were not checked.

Labels used for evidence:

- **[code]**: this repository at `origin/main` (`d939cb784`), with the file.
- **[test]**: a test in this repository, by name.
- **[docs]**: a page in this repository.
- **[upstream]**: Sessionpipe's own source and specification at tag v0.22.1
  (`47350be`), read and not run. Paths are in
  [that tree](https://github.com/spacesheep-dev/sessionpipe/tree/47350be6712a9ccfe7624dc81abe1609251d1217).
- **[unknown]**: not verified by any of the above.

## 1. Parity table

Brought up to date on 2027-01-01; "on main" means not yet in a release.

"BB loop" is a loop whose first route is `adapter: bb`. "Observed loop" is a
loop with `adapter: sessionpipe`. Most rows are already kept true by the
machine-checked [adapter matrix](../adapters.md#matrix)
(`internal/adapter/capability/capability.go`); this table adds the reason for
each gap.

| Capability | BB loop | Observed loop today | Gap | Evidence |
| --- | --- | --- | --- | --- |
| Observe state | Idle, working, waiting on a person, error, gone, from BB's typed thread record | The same five states from tier-0 events; silence past `stale_after` is unknown | None | [docs] [adapters](../adapters.md#observe-state), [observed sessions](../sessionpipe.md#observed-sessions). [test] `TestObserveIdle` (bb), `TestObserveTierZeroLifecycle`, `TestObserveWaitingOnPerson`, `TestObserveSilenceIsUnknown` |
| Child work | Each direct child thread and its state | The count of background work a turn's end reports. With `children: observed` (on main), also a count of sessions in the same file that name the observed one | **U** for Claude Code and Codex subagents, which are tier-1 events inside the parent session. Only a count: no child is listed | [docs] [child-work awareness](../adapters.md#child-work-awareness). [test] `TestObserveActiveChildSuppressesParentUntilFinished`. [upstream] `spec/PROTOCOL.md` §3, `spec/ADAPTERS.md`, `TestObservedChildrenCountAsChildWork` |
| Context window | Read | Not read | **U**: no context size at any tier we read | [code] `capability.go`, "sessionpipe reports no context window size" |
| Limits, reset times, error class | Typed rate-limit events with the reset time; a limit wait; classes for refusal and restriction | Off by default: every error is class unknown, with no limit and no reset time. With `limits_file` (on main), the class of an errored turn from a fixed table for Claude Code and Codex, a limit wait, and the reset time when the session's own usage windows were reported | **U** at tier 0. The opt-in file is tier 1, so it also holds tool names, paths and error text, which Looptender does not decode | [docs] [structured error classes](../adapters.md#structured-error-classes), [limits from a tier-1 file](../sessionpipe.md#limits-from-a-tier-1-file-opt-in). [test] `TestObserveStructuredRateLimit`, `TestErrorTurnHasNoClass`, `TestTierOneFileGivesTheClassOfTheErroredTurn`, `TestObservedLimitWaitsAndDeclinedTurnsHold`. [upstream] `proto/sessionpipe/v1/events.proto` (`TurnEnded.error` at tier 1, `LimitsObserved` tier 1) |
| Usage readings | From the provider probe | None recorded. With `limits_file`, windows are read only to tell that one is spent and when it resets | **U** at tier 0, as above | [docs] [usage readings](../fallbacks.md#usage-readings) |
| Idle wake | Yes | Off by default; opt-in `send: wake_only` through `sessionpipe ask`. The real program has delivered one to a stand-in agent, and [one to a real Claude Code agent](../testing.md#sessionpipe-first-wake-to-a-real-agent-2027-01-01), where a copy of the session answered; a second was [answered in the chat itself](#a-wake-answered-in-the-chat-itself) | None once a person opts in (owner 2026-11-24), but a session open in a window with no `sessionpipe wait` is answered by a copy, unnoticed; see [section 2](#2-what-sessionpipe-0221-offers) | [docs] [waking an observed session](../sessionpipe.md#waking-an-observed-session-opt-in). [test] `TestSendStopActivate`, `TestObservedTargetIsNeverWoken`, `TestObservedTargetWakeOnly`, `TestWakeIsDeliveredThroughAskAndTheAnswerIsNeverRead`, `TestRealProgramDeliversAWakeToAStandInAgent` |
| Nudge during a turn | Queued behind the running turn | Never | **H**: the send boundary covers the idle wake only. Upstream can do it (an ask lands at the next Stop) | [test] `TestBusyQueueCountdown`, `TestWakeOnlyWhenOptedInAndNeverQueued`. [code] `internal/adapter/sessionpipe/send.go`. [upstream] `spec/CONTROL.md` §6, mode `turn` |
| Re-prompt after an error; child-error and assignment wakes | Yes, bounded | Never | **H** (send boundary). Without `limits_file` also **U**: with no error class a restricted turn, which must hold at once, cannot be told from a failed one | [test] `TestErrorRepromptsThenAwaitsUser`, `TestObservedWakeIsAnAllowList`. [code] `internal/decide/decide.go` (`observedWake`, `OrdinaryIdleWake`) |
| Stop | `bb thread stop` | A stop ends the checks; the session is not signalled | **U** for a session in a person's window: no command, signed or local, stops it. **H** for a turn Sessionpipe's own service runs: only a signed command from an enrolled device can cancel it | [docs] [what a stop does](../operations.md#what-a-stop-does-to-a-running-turn). [test] `TestStopReachFollowsEachAdapter`, `TestSendAndStopAreUnsupported`. [upstream] `spec/CONTROL.md` §6 `cancel` |
| Permission answers | A person's answer from the phone, through BB's structured interface | Seen as waiting on a person; never answered | **H**: #233, and it needs a device key | [docs] [permission prompts from the phone](../away-mode.md#permission-prompts-from-the-phone), [design](permission-prompts.md). [test] `TestAllowFromThePhoneAnswersThatOnePromptOnce`. [code] `cmd/looptender/away_permission.go` (BB only) |
| A person's reply | Delivered once with the next wake | Refused | **H**: owner 2026-12-13, Sessionpipe delivery off | [docs] [answering a waiting loop](../operations.md#answering-a-waiting-loop), [Studio reply](studio-reply.md). [test] `TestReplyFromATerminalReachesTheBBThreadOnce`, `TestReplyRefusal` |
| Fallbacks and handoff, a person's move | Yes, with an exact probe; one new thread when opted in | Refused by configuration, as first route and as candidate | **L**: limits can now be read with `limits_file`, and a handoff from one is stage 7, which needs its own design page | [docs] [handoff](../fallbacks.md#handoff), [person move](person-move.md). [test] `TestHandoffToFirstCandidatePassingExactProbe`, `TestSessionpipeTargetIsStandaloneAndPromptless`, `TestStudioMoveRefusesAnObservedOnlyRoute`. [code] `internal/config/config.go`, `internal/config/fallbacks.go` |
| Switch-back | Yes | Refused by configuration | As fallbacks | [docs] [switching back](../fallbacks.md#switching-back). [test] `TestSwitchBackAfterThePrimaryResets` |
| BB lanes: observe, retry a failed turn, stop | Yes; Looptender never creates, messages or moves one | No child list; at most the count under "Child work" | **L** / **U**, as "Child work" | [docs] [BB lane awareness](../operations.md#bb-lane-awareness), [lane recovery](../operations.md#lane-recovery). [test] `TestStopWithLanesStopsTheRunningLanesOnce` |
| Looptender lanes: enable, spawn, settle, finished-lane wake | Yes, with `--provider` when the thread names no provider | On main for an observed Claude Code session, on lane routes the person configures. The session reads results with `lanes wait`; a finished lane sends it nothing. Refused for an observed Codex or other session | **L** for other harnesses; the finished-lane wake is stage 4 | [docs] [lanes for an observed coordinator](../native-lanes.md#lanes-for-an-observed-coordinator). [test] `TestNativeLaneEndToEnd`, `TestObservedCoordinatorLanesEndToEnd`, `TestAFinishedLaneSendsNothingToAnObservedSession`. [code] `cmd/looptender/lanes_observed.go` |
| A message to a running lane | Not built for any coordinator | Not built | Not a parity gap | [docs] [not yet](../native-lanes.md#not-yet) |
| Model switch | In place at a handoff; step-down at one model's weekly limit | None | **L**, behind routes; whether upstream can change the model of a session a window holds is [unknown] | [docs] [switch in place](../fallbacks.md#switch-in-place-on-the-same-thread). [test] `TestSwitchInPlace`, `TestModelStepDownAndBack`. [code] `cmd/looptender/model_step.go` |
| Move between devices | Not built for any loop. `transfer` moves supervision between BB threads | `transfer` refuses a loop that is not BB | Not a parity gap for devices; **L** for transfer | [docs] [devices](../devices.md), [transfer](../transfer.md). [code] `cmd/looptender/transfer.go` |
| Open in the provider's app | `open` says to open it in BB | `open` says to open it where it runs | **L** and **U**: the folder and the account folder are not known, and upstream has no command that opens a session ([why](../sessionpipe.md#opening-an-observed-session)) | [docs] [open a session](../open-session.md). [test] `TestUnsupportedSaysSoPlainly` |
| Studio views | Snapshot, history, Work page with lanes | Snapshot and history with `sessionpipeWake`; pause and resume worded as checking controls, and no Stop; the dock and menu say "Observed". Studio's New lane was not tried with lane routes | **L**: whether Studio shows an observed coordinator's lanes as it shows a BB one's is not verified | [docs] [snapshot](../studio-api.md#snapshot). [test] `TestStudioServesASavedSessionpipeWake`, `TestDockSaysAnObservedTargetIsNeverWoken` |
| Messages between loops | Carried in the receiving loop's wake | Rides a wake, so only a `wake_only` loop could receive one; untested | **L** (no test), and it follows the wake | [docs] [messages between loops](../operations.md#messages-between-loops), [design](loop-messages.md) |

## 2. What Sessionpipe 0.22.1 offers

Read from the specification and source at the tag; nothing was run.

**Tiers.** A sink has one tier number and no per-field list
(`proto/sessionpipe/v1/config.proto`). Each field's lowest tier is set in one
file, `proto/sessionpipe/v1/events.proto`.

| Tier 0 carries | Tier 1 adds |
| --- | --- |
| Session and turn events, `turn.ended.reason` (`stop`, `interrupt`, `error`), the `background` count, attention ID and kind, `session.parent_id`, `launched_by`, `delegated_by`, `triggered_by`, and also the title, folder, repository, branch, model, account ID and a `url`, none of which Looptender decodes | `turn.ended.error` (the harness's own class string, not a fixed vocabulary), `limits.observed` (windows with ID, percent used, reset time, length), tool names, changed paths, error text, the attention message, subagent events, and the first 200 characters of what an ask asked (`spec/PRIVACY.md` §1) |

With only tier-0 sinks, `limits.observed` is not produced at all
(`packages/cli/src/run.ts`, `sinkAt(cfg.sinks, 1)`).

**`ask`.** A local command to Sessionpipe's own service; a name of a harness
starts a new session, and `<harness>:<id>` continues one
(`spec/CONTROL.md` §13). Where the message lands depends on the session
(§6, "the first mode that fits"; asks skip the `inbox` mode,
`packages/cli/src/control/daemon.ts`):

| The named session | An ask |
| --- | --- |
| Has a parked `sessionpipe wait`, or was started with `sessionpipe channel` | Goes into the session itself |
| Is mid-turn | Lands at its next Stop |
| No live process holds it | A headless resume, run by the service at `safe` at most, ended at 30 minutes |
| Claude Code, idle, open in a window, no waiter | **A copy** (`--fork-session`): "A `fork` answers from a copy, not from the session the command named". At most 10 copies a day |
| Codex, idle, held by a live process | Refused |

Refusal codes are `ask_off`, `harness`, `folder`, `depth`, `loop`,
`start_limit` and `bad_fields`. None means "at a usage limit", and a failure
carries no code. `--json` prints `{ask_id, session, reply, ms}`, so by the
specification the session that answered is named.

**Signed controls.** `prompt`, `permission.answer`, `cancel`, `start`, `pool`
and others are commands a person's enrolled device signs; a key enters the
trust store "only from that machine's own terminal" (`spec/CONTROL.md` §2,
§3). The local socket has no cancel and no way to answer a permission prompt
(`proto/sessionpipe/v1/local.proto`). `cancel` stops only a turn the service
itself holds or runs: "Never a signal to a pid the daemon did not start"
(§6).

**Triggers and notices (0.22.0).** A rule starts a new session or continues a
named one, on a paired receiver's notice or on a clock. A rule is made only at
the terminal with a typed `yes`, and the commands refuse inside a harness
session; "No command and no notice makes, changes, pauses, resumes or removes a
rule" (§14.1). There is no command that runs a rule on request and no local
way to send a notice. Caps: 1 to 50 runs a day per rule, one run of a rule at
a time, plus the machine's caps on starts (2 at once, 10 an hour).

**`session.parent_id`.** "For a subagent's own events: the parent session's
id" (`spec/PROTOCOL.md` §3). Antigravity subagents and /swarm workers (since
0.19.1) and OpenCode child sessions are sessions of their own that carry it.
Claude Code and Codex subagents are folded into the parent session.

**Pool.** Sessionpipe's own opt-in account pool for Claude Code sends each
request to the first account with room. It is the person's configuration;
Looptender's doctor reads its counts and nothing drives it.

## 3. Lanes

### Could an observed coordinator use Looptender lanes before stage 3?

No; since stage 3, [yes, from a Claude Code session](#where-it-stands-2027-01-01). Before stage 3 every entry point refused, and none of the
refusals was about the coordinator being observed [code]:

| Entry point | Result before stage 3 |
| --- | --- |
| `lanes enable` | The lane provider defaulted to the primary route's, here `sessionpipe`: "lanes on "sessionpipe" are not supported yet; this build runs Claude Code and Codex lanes only" (`cmd/looptender/lanes_native.go`, `nativelane.SupportedProvider`) |
| `lanes enable --provider claude-code` | Passed that check, then found no route: "no route of this loop can run claude-code lanes". Lane routes were `primary` and the enabled fallback candidates (`lanesReviewRoutes`), and configuration refused fallbacks for an observed loop ("a sessionpipe target is observed: it cannot have fallbacks, routes or switch-back", `internal/config/config.go`) |
| `lanes spawn --route primary` | "route adapter "sessionpipe" … is not supported yet; this build runs headless Claude Code and Codex lanes only" (`internal/nativelane/profile.go`, `LaneAgentWith`) |
| `lanes spawn --route NAME` | "route "NAME" is not the primary or an enabled candidate of this loop" |
| A request file in the request folder | Refused, since lanes were not enabled; and the supervisor added that folder only to Codex sessions it started itself (`internal/supervise/nativelanes.go`, `coordinatorRequestFolder`) |
| Studio's New lane | "Lanes are not turned on for this coordinator." |

No test covered an observed loop and lanes together; these were read from the
code and were not run. Two more things would have failed even if a route had
existed:

- **The finished-lane wake never reached an observed coordinator.** Without
  `wake_only` no wake was made. With it, only the ordinary idle wake passed
  (`OrdinaryIdleWake`), and a finished lane made the engine choose the
  separate finished-lane wake first (`internal/decide/decide.go`), which was
  dropped. Read from the code; `TestObservedWakeIsAnAllowList` had no
  finished-lane case. The earlier design's sentence that this wake "works for
  any parent adapter" ([native lanes](native-lanes.md#waking-the-parent))
  did not hold for an observed parent.
- **The coordinator was not recognizable.** `lanes spawn` told the loop's own
  session by a supervisor marker or a BB thread ID. An observed session
  carries neither, so it read as a person's terminal.

### The three options

**(a) Looptender lanes for an observed coordinator.** Looptender starts each
lane as a headless session on a route the person configured, observes it
directly as it does today, and only the coordinator is observed through
Sessionpipe.

- *What changes.* A loop may name lane routes that are not its own routes: a
  short list of headless Claude Code or Codex routes used for lanes and for
  nothing else (never a handoff). `lanes enable` shows them. The loop's own
  session is recognized by comparing the harness's session variable
  (`CLAUDE_CODE_SESSION_ID`, `CODEX_SESSION_ID`) with the configured
  `sessionpipe.session`, a cooperative check.
- *What it creates or sends.* One headless session, one branch and one
  working tree per lane, as today. Nothing goes through Sessionpipe.
- *How the coordinator learns the result.* Three ways, smallest first:
  1. `lanes list` and `lanes show`, which work today.
  2. A new read-only `lanes wait`, one blocking command the coordinator runs
     in the background; when a lane settles it prints the fixed pointer line
     and exits, and the harness wakes its own session. Nothing is sent.
  3. Letting the finished-lane wake through for a loop with `wake_only`. This
     widens the approved send by one kind, and it lands in a copy wherever an
     idle wake would.
- *Which case.* The third, `lanes spawn`. Its sentence names no coordinator
  adapter and does not say the lane's route must be one of the loop's.
- *What a person opts into.* `lanes enable`, with its review, both caps, and
  the lane routes named; for the third way, also `send: wake_only`.
- *Caps.* Unchanged: running lanes, lanes per day, the device load check, the
  spent-window refusal.
- *Unknown outcome.* Unchanged: an unconfirmed start holds that lane, counts
  against both caps and is never retried; a lane at a limit holds.
- *Limits of it.* An observed Codex coordinator runs in Codex's sandbox, which
  cannot write the lanes record, and Looptender cannot add the request folder
  to a session it did not start. The first slice is therefore a Claude Code
  coordinator, or a person's terminal; a Codex coordinator needs the person
  to make the request folder writable in their own Codex configuration.

**(b) Children observed through Sessionpipe.** Looptender reads
`session.parent_id` (and `delegated_by`, for sessions the coordinator started
with `ask`) from the same tier-0 file, and counts sessions that name the
observed session as its children, with the state mapping the parent already
uses.

- *What it creates or sends.* Nothing. It adopts nothing: such a child is
  never woken, stopped, messaged or recorded as a Looptender lane.
- *What it changes.* A working child keeps the parent from reading idle, so a
  `wake_only` loop is not woken while its children work. Children unseen for
  `stale_after` make child work unverified, which also means no wake.
- *Which case.* None.
- *What a person opts into.* One configuration key on the loop. The reader
  decodes two more ID fields and keeps them only as digests; the reader's
  saved state gets a new version, with the rollback consequence every such
  change has.
- *Caps.* A fixed bound on children tracked, as for attention IDs (16).
- *Unknown outcome.* Not applicable to a read; an unreadable or overfull child
  set is "unverified", never "none".
- *Limits of it.* It helps Antigravity and OpenCode coordinators only. Claude
  Code and Codex report their subagents inside the parent session at tier 1,
  so for them the `background` count already read is all there is.

**(c) Lanes started through Sessionpipe's triggers.** Looptender cannot run a
trigger. Rules are made only by a person at the terminal, nothing runs one on
request, and a notice comes only from a paired receiver.

- *What it would take.* Either Looptender becomes a paired receiver that
  sends notices, or it uses `sessionpipe ask <harness> --cwd DIR`, the one
  local command that starts a session.
- *Which case.* A sixth. Pairing also extends Looptender's own reach, which
  AGENTS.md forbids; and a clock rule overlaps owned schedules, the second
  case.
- *What a person would opt into.* A Sessionpipe rule or `ask on`, plus a
  Looptender setting, in two programs.
- *Caps.* Sessionpipe's, not Looptender's: 2 starts at once, 10 an hour, a
  rule's daily cap.
- *Unknown outcome.* Weaker than a lane's. A run that began stays counted
  "whether it then works or fails" (§14.7), and a failed ask has no code.
- *Limits of it.* An ask-started session runs at `safe` at most and ends at
  30 minutes; there is no working tree, handoff document or lane record.

| | (a) Looptender lanes | (b) Observed children | (c) Triggers or ask-starts |
| --- | --- | --- | --- |
| Creates a conversation | Yes, the third case | No | Yes, a new case |
| Sends through Sessionpipe | No (or one wake kind, opted in) | No | Yes |
| AGENTS.md wording | None must change | None | A sixth case and the reach rule |
| Works for Claude Code and Codex coordinators | Claude Code first | Background count only | Limited to `safe`, 30 minutes |
| Records, handoff, caps | Looptender's | None | Sessionpipe's |

**Recommendation:** (b) first, because it only reads; then (a), which is the
real answer to the question and needs no rule changed; not (c).

## 4. Limits, nudges, stop and fallbacks

### Limits

The owner's open question. Both routes are stated; this page decides neither.

| | Tier 0, by asking upstream | Tier 1, with an allowlist |
| --- | --- | --- |
| What it is | Ask Sessionpipe to offer a limit signal at tier 0: a small fixed class on an errored turn and the usage windows as numbers. Upstream already puts bare words at tier 0 (`submitted_by`, `effort`, `triggered_by`) | The person adds a tier-1 file sink. Looptender's reader accepts tier-1 lines and decodes only `limits.observed` (window ID, percent, reset time, length) and `turn.ended.error`, mapped by a fixed table per harness; any other string stays unknown |
| What it sends or creates | In Looptender, nothing. Upstream, one post, which needs the owner's approval for that post | Nothing |
| What ends up on disk | No change | A file with tool names, changed paths, error text, attention messages and the start of each ask's text, for every session on the device. Looptender reads those bytes and decodes none of them |
| What a person opts into | Nothing new | A second sink and a key on the loop; the rule "a line above tier 0 makes the file unreadable" becomes "for a loop that did not opt in" |
| When | Unknown; not ours to schedule. Nothing found upstream plans it | Buildable now |
| Risk | It may be declined or shaped differently | The class is the harness's own string, so each harness needs its table (Claude Code `rate_limit`, Codex `usage_limit_exceeded`), and a refusal must never be mapped to a limit. Codex reports a failed turn only at the person's next prompt. Claude Code's windows need its status line installed |

Either way a limit then gives a limit wait and a reset time, and is the
precondition for fallbacks. Neither creates a conversation or needs a cap. A
value outside the table is `unknown` and triggers nothing, as today.

### Nudge and re-prompt through `ask`

- *What it would send.* A nudge is an ask to a session that is mid-turn; it
  lands at the next Stop, in the session itself. A re-prompt is an ask after
  an errored turn.
- *Which case.* None, when it lands in the session. A copy is a conversation
  Sessionpipe creates because Looptender asked.
- *What a person opts into.* A second value beside `wake_only`. The idle wake
  is the only send the owner approved.
- *Caps.* The loop's send limit and spacing; Sessionpipe allows three asks in
  hand for one session.
- *Unknown outcome.* As for a wake: a failure without a code is unknown, is
  counted, and is not retried at once.
- *Better after error classes.* At tier 0 every errored turn is unknown, so
  the existing rule would apply: bounded re-prompts, then a person. But a
  restriction, which must hold for a person at once, would be re-prompted
  too, because it cannot be told apart. This page proposes a re-prompt only
  once an error class is read.

**The copy.** Today's opt-in wake has the same exposure: sent to an idle
Claude Code window with no waiter, upstream answers from a copy, is to tell
the copy that it is one, and leaves the session untouched. Looptender
discards the command's output, so it cannot tell. Three ways to handle it: read the
answering session's ID from the command's structured result and hold wakes
for that loop when it is not the session named; ask upstream for a way to
refuse instead of copying; or leave it and say so in the docs.

### Stop and cancel

- *What it would send.* A signed `cancel`. It works only for a turn
  Sessionpipe's service holds or runs. A session in a person's window is
  refused for every sender.
- *What it needs.* Looptender enrolled as a device with a signing key in
  Sessionpipe's trust store. That is new reach and a credential, and the
  remote-answer hold (#233) covers it.
- *Which case, caps, unknown outcome.* No conversation is created. It is not
  proposed, so none are designed.
- *What stays true without it.* Stop and pause end the checks at once, and
  with option (a) a lane is Looptender's own process, which Looptender can
  stop without Sessionpipe.

### Fallbacks

- *From an observed session to a headless route.* When the observed session
  reads at a limit, Looptender starts the loop's work on a headless route the
  person configured, and leaves the session alone, as it leaves any
  conversation. It needs limits first, since `unknown` never triggers a
  handoff, and a brief, which an observed loop without `wake_only` does not
  have. Whether the first turn on that route is covered by the handoff case
  as worded is for that stage's own page.
- *To an observed session.* A handoff brief sent through `ask` is a new kind
  of send, and there is no model-free probe of an observed session's account.
  Not proposed.
- *Switch-back.* Needs a send to the observed session when its window resets,
  which is the idle wake.
- *Caps and unknown outcome.* The existing handoff rules: an exact probe in
  the same check, a refusal or restriction never moves a loop, and an unknown
  outcome holds for a person.

## 5. Staged order

Smallest safe step first. Each stage names what the owner would approve.

1. **Say where a wake lands, and notice a copy.** Correct
   [the wake section](../sessionpipe.md#waking-an-observed-session-opt-in),
   which lists the session's inbox and no copy. Then have the wake read the
   answering session's ID and, when it is not the one named, record "answered
   by a copy", hold further wakes for that loop until its next turn event or a
   person's resume, and say so in `status` and doctor. *Approving:* that
   Looptender reads one ID from the ask's structured result (today the output
   is discarded), and the sentence below. The setup review proposed in pull
   request #1622 would say the same before a first wake. *AGENTS.md,
   proposed, after "It
   never creates a conversation otherwise, …":*

   > An opt-in Sessionpipe wake names one session. Sessionpipe may answer it
   > from a copy of that session that Sessionpipe itself makes; Looptender
   > never asks for a copy, records one only from the command's structured
   > result, sends that loop no further wake until the session's next turn or
   > a person resumes it, and never sends to the copy.

2. **Observed children** (option b). *Approving:* decoding `parent_id` and
   `delegated_by` as digests, and children counting as child work. *AGENTS.md:*
   no sentence changes.
3. **Looptender lanes for an observed Claude Code coordinator** (option a),
   with lane routes of their own and `lanes wait`. *Approving:* lane routes
   that are not the loop's routes, shown at `lanes enable`; the session-ID
   check for the loop's own session. *AGENTS.md:* no sentence must change.
   For clarity the third case could read "…for a Looptender lane, on one of
   the loop's routes or a lane route a person configured for that loop: …".
4. **The finished-lane wake for a `wake_only` loop.** *Approving:* one more
   kind of wake to an observed session. *AGENTS.md:* no sentence changes; the
   wake section of the Sessionpipe page does.
5. **Limits**, by whichever route the owner chooses. *Approving, for tier 1
   only:* reading a tier-1 file. *AGENTS.md, proposed, after "…provider
   status commands.":*

   > From a Sessionpipe tier-1 file a person opted in to, Looptender decodes
   > only the usage windows and the error class of a turn; it decodes, keeps
   > and shows no other tier-1 field.

6. **A nudge during a turn.** *Approving:* a second kind of send through
   `ask`. *AGENTS.md:* no sentence changes; the owner's send decision does.
7. **Fallback from an observed session to a headless route**, on its own
   design page, after stage 5.

Not proposed: stop, cancel and permission answers through signed controls;
an observed session as a fallback candidate; lanes through triggers; a
re-prompt before an error class is read.

**Recommendation:** approve stages 1 to 3 now, in that order. They read, or
use a case that exists, and stage 3 is what the question asked for. Stage 5
waits for the owner's choice on limits; stages 4, 6 and 7 wait for a wake
delivered to a real session. That has since
[happened once](#a-wake-answered-in-the-chat-itself), on 2027-01-01.

## 6. Questions for the owner

1. **A wake answered by a copy.** (a) Notice it, hold wakes for that loop and
   tell the person; (b) leave it and document it; (c) refuse `wake_only` for
   a session with no waiter until upstream can refuse instead of copying.
   Recommended: **a**.
2. **The AGENTS.md sentence about the copy** in stage 1, in principle; the
   pull request that edits AGENTS.md shows it again. Recommended: **yes**.
3. **Observed children**: read `parent_id` and `delegated_by` from the tier-0
   file, as digests, read-only? Recommended: **yes**.
4. **Looptender lanes for an observed coordinator**, on lane routes the person
   configures for that loop, Claude Code coordinators first? Recommended:
   **yes**.
5. **How a finished lane reaches an observed coordinator.** (a) `lanes wait`
   only, nothing sent; (b) `lanes wait`, and the finished-lane wake where the
   person turned on `wake_only`. Recommended: **a** now, b after a wake has
   been delivered to a real session.
6. **Lanes through Sessionpipe's triggers or ask-starts** (option c)?
   Recommended: **no**.
7. **Limits.** (a) Ask upstream for tier 0 and wait; (b) read a tier-1 file
   with an allowlist; (c) both, with (b) opt-in per loop until upstream
   offers tier 0; (d) neither for now. This is the lane's recommendation, not
   a decision on this page: **c**, because limits gate fallbacks and the
   upstream answer has no date. The cost of (b) is the tier-1 file on disk.
8. **A nudge during a turn** through `ask`? Recommended: **no** for now; ask
   again once a wake has been delivered to a real session.
9. **Fallback from an observed session to a headless route**, once limits are
   read, on its own design page? Recommended: **yes**.
10. **Stop, cancel and permission answers through Sessionpipe's signed
    controls stay held** (#233)? Recommended: **yes**.

## Not covered and not verified

- Nothing in Sessionpipe was run for this page. Every upstream statement is
  from the specification and source at v0.22.1, and a later release may
  differ.
- One wake has been [answered in a real session itself](#a-wake-answered-in-the-chat-itself),
  and one by a copy ([evidence](../testing.md#sessionpipe-first-wake-to-a-real-agent-2027-01-01)),
  both on 2027-01-01. Each was seen once.
- The lane refusals for an observed loop were read from the code and have no
  test.
- Whether `ask --model` or any upstream command changes the model of a session
  a window holds was not found.
- A copy's events arrive in the tier-0 file under another session id (seen on
  2027-01-01 for Claude Code). Whether a waiter can be relied on over time, or
  in any other harness, was not checked.
- Whether an observed Claude Code session whose shell runs in a sandbox can
  write the lanes record was not checked.
- Windows and Linux differences in Sessionpipe's service were not looked at.

## Decided (2026-12-30)

The owner answered all ten [questions](#6-questions-for-the-owner) on
2026-12-30: "As recommended".

1. **A wake answered by a copy:** a. Looptender notices it, holds wakes for
   that loop and tells the person.
2. **The AGENTS.md sentence about the copy:** yes, in principle. The pull
   request that edits AGENTS.md shows it to the owner again.
3. **Observed children:** yes. `parent_id` and `delegated_by` are read from
   the tier-0 file as digests, read-only.
4. **Looptender lanes for an observed coordinator:** yes, on lane routes the
   person configures for that loop, Claude Code coordinators first.
5. **How a finished lane reaches an observed coordinator:** a. `lanes wait`
   only, and nothing is sent. The finished-lane wake for a `wake_only` loop
   is taken up after a wake has been delivered to a real session.
6. **Lanes through Sessionpipe's triggers or ask-starts:** no.
7. **Limits:** both. Ask upstream for tier 0, and read tier 1 through an
   allowlist as an opt-in per loop until upstream offers tier 0. An upstream
   post still needs the owner's approval for that post, as the
   [limits table](#limits) says.
8. **A nudge during a turn:** no for now. It is asked again once a wake has
   been delivered to a real session.
9. **Fallback from an observed session to a headless route:** yes, once
   limits are read, on its own design page.
10. **Stop, cancel and permission answers through Sessionpipe's signed
    controls:** they stay held (#233).

For the [stages](#5-staged-order) this means stages 1, 2 and 3 and the
tier-1 half of stage 5 may be built; stages 4 and 6 wait as answers 5 and 8
say; stage 7 starts with its own design page. The AGENTS.md sentence proposed
for stage 5 was not one of the questions, so the pull request that edits
AGENTS.md shows it to the owner.
