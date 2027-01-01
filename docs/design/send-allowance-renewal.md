# Renewing the send allowance

Status: built in [#976](https://github.com/looptender/looptender/pull/976), merged 2026-12-10. Fixture-tested only; no live loop was changed.

The coordinator decision of 2026-12-10T12:28Z, "A send cap must not stop a thread the person is actively steering", keeps `loop.limits.max_sends` as a bound on runaway automatic sends, but it is no longer counted for the loop's whole life. Under that decision and the one at 13:55Z:

- the allowance renews on a transfer to a new owner generation and on a person's Resume in Looptender Studio or the panel;
- near the cap, idle wakes that changed nothing are withheld first;
- lifting a send-limit hold needs no YAML edit;
- stop and pause still win, and an unattended runaway loop still holds at the cap.

Renewal by a person's message is designed but turned off. It waits on BB, as explained below.

## A new window, not a reset

Renewal opens a new **window** of `max_sends` automatic attempts. Attempts already made are kept: they move into the window record's `earlier` count, so `status` shows both the attempts in this window and the lifetime count. Nothing deletes or rolls back `sends.json`, because the window is a separate record.

Within one window, `max_sends` means what it always has: the number of automatic sends allowed without a person. Every wake, nudge, re-prompt, handoff, switch-back, lane retry and notice counts, including failed and uncertain attempts. The cap still holds the loop for a person.

## What renews it

A renewal happens only when the current window has at least one attempt in it. Otherwise the same event only resets the starting point.

1. **A transfer to a new owner generation.** This happens when `ownership.generation` in `control.json` is higher than the generation the window was opened under. Two cases do not count:
   - A loop getting its first owner is not a transfer.
   - Looptender's own handoff also raises the generation, because ownership follows the conversation (recorded with `previous.status: supervisor_handoff`). That rise only resets the starting point, so a loop failing over between routes cannot renew its own allowance.

   Any thread that takes the loop over with `enable --take-over` raises the generation and so renews the allowance. That thread may be an agent's. The decision accepts this because a takeover is a deliberate act. Alternating takeovers are visible in the control history: each one is a control change naming its caller and the new owner, and each renewal is a `send_allowance` event with the cause `transfer`.

2. **A person's Resume in Looptender Studio or the panel.** On a loop held because the allowance is spent, the held card's **Resume…** review says so: "Send allowance spent (N of N). Resume renews it: N more automatic sends, with earlier attempts kept in the lifetime count". Confirming clears the hold and opens a new window with the cause `resume`.
   - It uses the person-only guards from #942: a session no person opened gets `403` on both the review and the confirmation, and a panel that a supervised session started refuses resume.
   - `looptender resume`, `looptender client resume` and the Telegram resume do not renew. Raising `loop.limits.max_sends` still works as before.

Once the allowance is spent, the loop holds before observing anything, as before. Only a person's Resume or a configuration change continues it.

## Renewal by a person's message: off, waiting on BB

The 13:55Z decision allows renewal by message only for a message a person typed in BB's own interface (desktop, web or mobile composer), and only if BB records that with a field an agent cannot produce through the CLI or the plugin API. A `bb thread tell` never renews, whoever runs it: a terminal, the loop's own agent telling its own thread, a scheduled tell, a headless lane, or a callback.

BB records no such field, so this path is off. The evidence, gathered 2026-12-10 on bb.app as installed:

- **BB's server writes every message from one code path.** `appendPreparedClientTurnRequestedEvent…` in `server/dist/start-server.js` records `client/turn/requested` with a fixed set of fields: `input`, `execution`, `initiator`, `originPluginId`, `senderThreadId`, `systemMessageKind`, `systemMessageSubject`, `requestMethod`, `source` (`"tell"`; the schema allows only `spawn` or `tell`), `target` and `requestId`.
  - The dispatch has a `trigger` and an origin used only for telemetry, and neither is recorded.
  - `initiator` is `"user"` whenever no sender thread is given and the message is not a retry or a system notice.
- **The CLI omits the sender on a self-tell.** It sets `senderThreadId` from `BB_THREAD_ID` only when that differs from the target (`si()` in `host-daemon/dist/bb-chunks/thread-…js`). An agent telling its own thread is therefore recorded as `initiator: "user"` with no sender, and so is any process with `BB_THREAD_ID` stripped: looptender's wakes, headless lanes, owned schedules and callbacks.
- **Measured.** These were sent to a thread with fictional text and then read from `bb thread log --json`, without the text:
  - A self-tell (`bb thread tell "$BB_THREAD_ID"` with `BB_THREAD_ID` equal to the target) and a tell with no thread identity (`env -u BB_THREAD_ID bb thread tell …`) recorded identical data: `{"direction":"outbound","source":"tell","initiator":"user","senderThreadId":null,"systemMessageKind":"unlabeled","systemMessageSubject":null,"request":{"method":"turn/start","params":{}},"execution":{…,"source":"client/turn/requested"},"target":{"kind":"steer"}}`.
  - Every `initiator: "user"` tell on two coordinator threads where the owner types in the composer has exactly that shape: 37 events on one thread and 17 on the other, with `target.kind` `new-turn` or `steer` as the only difference. That includes the owner's composer messages and looptender's wakes.

  No message was typed in a composer for this test, because that needs a person. The server code and the live threads both show that the composer adds no field.

What would turn it on is an upstream change. Either the CLI records the sender on self-tells and BB marks every process that is not the composer, or BB records a field marking composer-typed messages that the CLI and the plugin API cannot set. Then renewal would count events carrying that mark, read from the typed log fields only. Looptender's own wakes need no exclusion in that design, since they are not composer-typed.

An earlier revision of this pull request counted `tell` events with `initiator: "user"` and no sender, excluding looptender's own wakes by the `messageSequence` that `bb thread tell --json` returns. Review showed that self-tells and headless processes pass that test, so it was removed.

## Near the cap: idle wakes that changed nothing go first

The last `ceil(max_sends / 10)` sends, at least one, are a reserve. While no more than the reserve remains, an ordinary idle wake is withheld if the idle wake before it changed nothing looptender can see. Nothing is sent and nothing is spent, and the check records `idle; the send allowance is nearly spent and no commit or tracked-file change was seen after the previous idle wake (files Git does not track yet are not counted), so this idle wake is withheld to keep the last sends for useful wakes`.

- **What "changed nothing" means.** It is the idle-spacing comparison when `idle_spacing` is on, or the same facts kept in `idle-repeat.json` when it is off. Untracked files are not among them. Messages say "no commit or tracked-file change seen" from v0.7.0; the reason recorded by an earlier build is still recognised. It applies only where turn counts are known, which means BB.
- **What releases it.** Any change makes the next idle wake go: a message on the thread, a lane notice, Git progress or a control change.
- **What it never withholds.** Lane completion and lane error notices, error re-prompts, stall nudges, handoffs, switch-backs and wakes for independent assignments. They spend the reserve, and when it is gone the loop holds as before.

A loop whose idle wakes keep changing nothing stops spending at the reserve instead of running to the cap. It stays quiet: it is not held and does not appear in Needs you (coordinator decision of 13:40Z). `status` says `holding back idle wakes after no commit or tracked-file change was seen (files Git does not track yet are not counted): the last N sends are kept for useful wakes`, and `status --json` sets `sendAllowance.holdingIdleWakes`. Studio's routes API carries `holdingIdleWakes` and `reserve`. The reserve stays at one tenth of `max_sends`, at least one send (same decision).

## What is recorded

`send-window.json` in the state directory is a separate record with `version: 1`. It is written with the same synced replace as `sends.json`.

| field | meaning |
| --- | --- |
| `number` | renewals so far; 0 before the first |
| `cause` | `transfer` or `resume`; empty before the first renewal |
| `openedAt` | when the current window opened |
| `earlier` | attempts counted in earlier windows |
| `generation` | owner generation the window was opened under |

`sends.json` keeps its format. A renewal saves the window record first and then sets `used` in `sends.json` to zero. If the second write fails, the allowance is not renewed. An unreadable window record is left exactly as it is, and nothing renews until it is removed; it does not stop sends.

`status` shows `reserve`, `holdingIdleWakes` and, after the first renewal, a `window` with `number`, `cause`, `openedAt` and `lifetime`. The text form adds `renewed N time(s), last at … by a person's resume` (or `by a transfer to a new owner`), followed by the lifetime count. Studio's routes API shows `renewals`, `renewedBy`, `renewedAt` and `lifetime`. The run history records each renewal as the event `send_allowance` with the action `renew` and the cause as its reason.

### State format

No record covered by the adopt state-format fingerprint changes. `state.Ledger` (`sends.json`) is untouched, and `send-window.json` is outside `adoptSchemaRoots`, as `idle-repeat.json` is. `TestAdoptStateFormatFollowsTheSchemas` passes at format 11, so this needs no state-format bump. An earlier build neither reads nor rewrites `send-window.json`. It counts against `sends.json` as before, and after a renewal it treats `used` as its count.

## Where the code is

- **The decision**, pure and table-tested: `decide.DecideSendWindow`, `decide.SendReserve`, `decide.SendsNearCap`, and the withheld idle wake in `decide.Decide`. They are in `internal/decide/sendwindow.go` and its tests.
- **The record**: `internal/state/sendwindow.go`.
- **The supervisor adapter**: `internal/supervise/sendwindow.go`, which runs after the observation and before the decision.
- **Studio and panel resume**: `renewSpentSendAllowance` in `cmd/looptender/client_resume.go`, reached only from the person-only panel path.
