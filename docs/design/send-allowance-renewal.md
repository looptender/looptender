# Renewing the send allowance

Status: proposed in the pull request that adds it. Fixture-tested only; no live loop was changed.

Coordinator decision "2026-12-10T12:28Z — A send cap must not stop a thread the person is actively steering": `loop.limits.max_sends` stays a bound on runaway automatic sends, but it is no longer lifetime-only. It renews when a person shows they are steering the loop's conversation, and on a transfer to a new owner generation. Near the cap, idle wakes that changed nothing are withheld first. Lifting a send-limit hold needs no YAML edit. Stop and pause still win, an unattended runaway loop still holds at the cap, and no agent can renew the allowance.

## A new window, not a reset

Renewal opens a new **window** of `max_sends` automatic attempts. The attempts already made are not forgotten: they move into the window record's `earlier` count, so `status` shows the attempts in this window and the lifetime count. Nothing deletes or rolls back `sends.json`; the window is a separate record.

`max_sends` keeps its meaning as the number of automatic sends allowed without a person: within one window, every wake, nudge, re-prompt, handoff, switch-back, lane retry and notice still counts, failed and uncertain attempts included, and the cap still holds the loop for a person.

## What renews it

A window renews only when it has something to renew (at least one attempt in the current window). Otherwise the same event moves the baseline and nothing else.

1. **A person's message on the loop's conversation (BB only).** Read from the BB log's typed `client/turn/requested` events, never their text. A request counts as person-shaped when all of these hold on the event's `data`: `source` is `"tell"`, `initiator` is `"user"`, `senderThreadId` is null or absent, `originPluginId` is absent, `retryOfRequestId` is empty, and `systemMessageKind` is `"unlabeled"` or absent. That excludes an agent's `bb thread tell` from its own thread (`initiator: "agent"` with a sender thread), lane outcome notices (`initiator: "system"`), plugin messages, provider retries and the thread's first message (`source: "spawn"`).

   BB's log does not separate a message typed in BB from a `bb thread tell` run outside any thread, and looptender's own wakes are sent that way (it removes `BB_THREAD_ID` before `bb thread tell`). So looptender excludes its own sends **by the exact event**:

   - `bb thread tell --json` returns no request id. For a delivered message it returns `{"ok": true, "delivery": "sent", "messageSequence": N}`, documented by BB as the thread event sequence of the delivered message; BB's server sets it to the `seq` of the `client/turn/requested` event it appends. Looptender records that `N` for each of its own tells (`own`) and never counts the event with that `seq` as a person's.
   - Only when BB gives no sequence does the counting rule apply: a tell answered `delivery: "queued"` (BB returns the queued row, which the later log event does not name), `messageSequence: null`, an unreadable answer, or a send whose outcome is unknown. Such a tell stays in `unmatched`, and that many person-shaped events are discounted. A tell BB refused before recording anything (`not_started`) leaves `unmatched`.

   The allowance renews when the person-shaped events after the window's starting log position (`baseSeq`), less those in `own`, outnumber `unmatched`. Looptender's own wakes can never renew it: each is either matched exactly or offset by the count, and every reservation is counted in `unmatched` before the send is made, so a crash or an unknown outcome only hides a later message (the error is toward holding, never toward sending more).

   A `bb thread tell` the person runs from a terminal outside BB carries no thread identity and counts as the person (coordinator decision on #976: BB cannot tell it apart and it usually is the person). An agent inside a BB thread cannot pass for a person, because BB marks its tell `initiator: "agent"` with its thread.

2. **A transfer to a new owner generation.** When `control.json`'s `ownership.generation` is higher than the generation the window was opened under. A window opened before the loop had an owner does not treat the first owner as a transfer. Looptender's own handoff also raises the generation (ownership follows the conversation, recorded with `previous.status: supervisor_handoff`); that rise moves the baseline and never renews, so a loop failing over between routes cannot renew its own allowance.

3. **A person's Resume in Looptender Studio or the panel.** On a loop held because the allowance is spent, the held card's **Resume…** review says the allowance is spent and that resuming renews it; confirming clears the hold and opens a new window with the cause `resume`. This uses the existing person-only guards from #942: a session no person opened gets `403` on both review and confirmation, and a panel a supervised session started refuses resume. `looptender resume`, `looptender client resume` and the Telegram resume do not renew; raising `loop.limits.max_sends` still works as before.

Once the allowance is spent the loop holds before observing anything, as before, so messages sent after the hold do not lift it: the person resumes it. The renewal by message keeps an actively steered thread from reaching the cap in the first place.

Other adapters have no typed turn counts, so for them only transfer and resume renew.

## Near the cap: idle wakes that changed nothing go first

The last `ceil(max_sends / 10)` sends (at least one) are a reserve. While no more than the reserve remains, an ordinary idle wake whose previous idle wake changed nothing looptender can see is withheld: nothing is sent, nothing is spent, and the check records `idle; the send allowance is nearly spent and the previous idle wake changed nothing looptender can see, so this idle wake is withheld to keep the last sends for useful wakes`. "Changed nothing" is the idle-spacing comparison (with `idle_spacing` on) or the same facts kept in `idle-repeat.json` (with it off), and only where turn counts are known (BB). Any change — a person's message, a lane notice, Git progress, a control change — makes the next idle wake go.

Useful wakes are never withheld by this rule: lane completion and lane error notices, error re-prompts, stall nudges, handoffs, switch-backs and wakes for independent assignments. They spend the reserve, and when it is gone the loop holds as before. A loop whose idle wakes keep changing nothing stops spending at the reserve instead of running to the cap, and stays quiet: it is not held and does not appear in Needs you (coordinator decision on #976). `status` says `holding back idle wakes that changed nothing: the last N sends are kept for useful wakes` (`sendAllowance.holdingIdleWakes` in `status --json`), and Studio's routes API carries `holdingIdleWakes` with the reserve. The reserve stays at one tenth of `max_sends`, at least one send (same decision).

## What is recorded

`send-window.json` in the state directory, its own record with `version: 1`, written with the same synced replace as `sends.json`:

| field | meaning |
| --- | --- |
| `number` | renewals so far; 0 before the first |
| `cause` | `person_message`, `transfer` or `resume`; empty before the first renewal |
| `openedAt` | when the current window opened |
| `earlier` | attempts counted in earlier windows |
| `generation` | owner generation the window was opened under |
| `target` | route the counts belong to |
| `baseSeq` | BB log position when counting started; person-shaped events at or before it are not counted |
| `own` | log sequences of looptender's own tells since then, as BB returned them (at most 64) |
| `unmatched` | looptender's own tells to that route since then with no sequence from BB |
| `seq` | the send record's sequence the window has seen |

`sends.json` keeps its format; a renewal sets its `used` to zero after the window record is saved. Every reservation adds to `unmatched` and updates `seq` before the send record is saved; a delivered tell then moves from `unmatched` to `own` with its sequence. When `own` is full, a tell stays in `unmatched`. If a send was reserved without the window seeing it (`seq` out of step, a write that failed, an earlier build), counting starts again from the current counts without renewing. A route change does the same. An unreadable window record is left exactly as it is and nothing renews until it is removed; sends are not stopped by it.

The BB adapter's log summary (`bb-cursor.json`) gains `personSeqs`, the sequences of the last 64 person-shaped events. A summary saved by an earlier build has none, so nothing renews until a new message arrives; one with more than 64 person-shaped events in a window only undercounts persons.

`status` shows `reserve`, `holdingIdleWakes` and, after the first renewal, a `window` with `number`, `cause`, `openedAt` and `lifetime`; the text form adds `renewed N time(s), last at … by a person's message; M attempts in all`. The run history records each renewal as event `send_allowance`, action `renew`, with the cause as its reason.

### State format

No record the adopt state-format fingerprint covers changes: `state.Ledger` (`sends.json`) is untouched, and `send-window.json` and `bb-cursor.json` are outside `adoptSchemaRoots`, as `idle-repeat.json` is. `TestAdoptStateFormatFollowsTheSchemas` passes at format 11, so this needs no state-format bump. An earlier build neither reads nor rewrites `send-window.json`; it counts against `sends.json` as before and treats `used` after a renewal as its count.

## Where the code is

- Decision, pure and table-tested: `decide.DecideSendWindow`, `decide.SendReserve`, `decide.SendsNearCap`, and the withheld idle wake in `decide.Decide` (`internal/decide/sendwindow.go`, `sendwindow_test.go`).
- Records: `internal/state/sendwindow.go`; `Reserve` updates the window.
- Supervisor adapter: `internal/supervise/sendwindow.go`, after the observation and before the decision.
- BB: `personRequest` in `internal/adapter/bb/cursor.go`; `Send` keeps `messageSequence` and offers it through `adapter.SentSequencer`.
- Studio and panel resume: `renewSpentSendAllowance` in `cmd/looptender/client_resume.go`, offered only from the person-only panel path.
