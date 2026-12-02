# Sessionpipe GUI compatibility issue drafts (not submitted)

These local drafts separate Looptender sender behavior from GUI-owned behavior.
No upstream issue, comment or patch has been posted. BACK, pairing, controls,
hooks, installation and provider calls remain held. Reproductions use isolated
fictional loops and a source-built receiver, never private agent history.

The 2026-12-03 audit used GUI source
[`1a475e871760bed45ca7bb2f84dc757e82cd5219`](https://github.com/spacesheep-dev/sessionpipe-gui/tree/1a475e871760bed45ca7bb2f84dc757e82cd5219)
(version 0.8.16, locked core 0.17.0), separately compared with core source
[`91cd2779dbca2b2c47800a214056db6137fd61a5`](https://github.com/spacesheep-dev/sessionpipe/tree/91cd2779dbca2b2c47800a214056db6137fd61a5)
(version 0.21.0). These are exact source pins, not installed-package or latest
release claims. Private payload/control snapshots and screenshots stay outside
this public checkout.

## Attention closes on an unrelated report extension

Configure a fictional Looptender loop with Sessionpipe bearer reporting to the
isolated receiver and subscribe to `await_user` and `complete`. Run `await-user`,
then `report test` twice in separate CLI processes. Inspect both the receiver's
session detail and the loop's `control.json` after every command.

Before the sender fix, the wire is `session.started` (source `resume`, seq 1),
`attention.needed` (seq 2), another start (seq 3), `looptender.test` (seq 4),
another start (seq 5), test (seq 6), all with the same opaque stream identity.
That is a Looptender defect: a diagnostic report is no proof of a resumed session.
It is not specific to `report test` or an actual process restart; the serializer
prepended a start to every report. It also falsely reopened an ended stream.

The corrected candidate emits a single start (source `startup`, seq 1), attention
(seq 2), then only extensions (seq 4, 6). Actual CLI/GUI fixtures confirmed that
`awaitingUser` stays true and the control bytes are unchanged by the tests, but
GUI state still changes from `needs_you` to `idle`. This remaining failure is not
hidden or fixed by replaying attention, inventing a turn or reading controls into
the reporter.

At the reviewed GUI pin,
[`server/store/readings.ts` lines 43–49 and 712–724](https://github.com/spacesheep-dev/sessionpipe-gui/blob/1a475e871760bed45ca7bb2f84dc757e82cd5219/server/store/readings.ts#L712)
closes attention at the next event outside `NOT_HOOK`. Neither `session.started`
nor custom extensions are excluded. The default switch branch does nothing,
but closure occurs before that branch. Current
[`CONTROL.md` §7, lines 1326–1372](https://github.com/spacesheep-dev/sessionpipe/blob/91cd2779dbca2b2c47800a214056db6137fd61a5/spec/CONTROL.md#L1326)
permits only specified matching tool, turn, subagent or end evidence; nothing
else closes attention. It explicitly identifies next-hook settlement as the
old pre-0.13.5 rule. The GUI reducer therefore needs its own contract review.
Removing Looptender's false starts alone cannot fix extension-driven closure.

The same candidate fixture declared completion, then sent two test reports in
fresh processes: seq 8 `session.ended`, seq 10/12 extensions, with GUI state
remaining `done` and control bytes unchanged by the tests. An extra `await-user`
after completion retained both control flags and the GUI stayed done; that is
not evidence that the completed loop resumed or that fresh attention rendered.
A separate noncompleted fixture sent test extensions first, then `await-user`:
GUI state changed from idle to needs-you and the actual control became
awaiting-user. Initial report tests created no control file, as expected.

## Completion-only streams disappear from the board

In a fresh fictional report stream, run `complete` without provider turns.
The two-event start/end batch receives HTTP 202 and the receiver stores done;
the direct detail page is available, but the board omits it. The reviewed
[`shared/api.ts` `isEmptySession`](https://github.com/spacesheep-dev/sessionpipe-gui/blob/1a475e871760bed45ca7bb2f84dc757e82cd5219/shared/api.ts#L125)
and the list filters classify an ended session without work as empty. This
reproduces the earlier [dated GUI finding](sessionpipe.md#fictional-gui-receiverui-evidence-2026-11-27).

This is a GUI discoverability decision for observer lifecycle declarations.
Looptender has no provider work to report and must not invent turns, transcript,
attendance, machine identity or a stronger detail tier to force board inclusion.
HTTP receipt, stored state, detail visibility and board inclusion remain separate.

## Reporting-only detail suggests pairing to message

Open the reporting-only `looptender` session's detail page with no configured
machine control. The generic control strip suggests pairing the machine to
message this session and disables Send. The disabled control preserves the
boundary; the suggestion is misleading for a reporting-only external harness.
Pairing cannot supply a Looptender hold-answer API.

The reviewed
[`web/src/components/ControlStrip.tsx`](https://github.com/spacesheep-dev/sessionpipe-gui/blob/1a475e871760bed45ca7bb2f84dc757e82cd5219/web/src/components/ControlStrip.tsx#L658)
uses generic unpaired messaging guidance; enabled/canSend guards separately gate
sending. A future GUI capability distinction could explain reporting-only
sessions without promising messaging. This is GUI-owned copy/capability work,
not authorization to add machine metadata, pair a device or implement BACK.

## Evidence limits

The candidate's sender correction and retained-control behavior have native Go
fixture coverage. The audit lane ran actual fictional CLI processes against its
exclusive source-built GUI. Needs-you retention remains failing there as described
above. No physical phone, installed release, live provider, notification-repeat,
WebKit or full upstream conformance acceptance is claimed. Upstream changes need
coordinator review before any external submission.
