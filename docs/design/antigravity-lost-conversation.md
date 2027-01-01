# A conversation Antigravity no longer has

Status: design, accepted 2026-12-30. The coordinator, deciding for lanes on the owner's delegation, answered the three questions at the end as recommended. It is built in two pull requests: detection first ([what the adapter does](../antigravity.md#a-conversation-agy-no-longer-has)), then [`session reset`](../operations.md#resetting-an-antigravity-target).

An Antigravity loop continues one saved conversation. When `agy` can no longer open it (deleted with `agy conversations clean`, a moved home folder, a conversation saved by the App or IDE), every turn fails as `unknown`: the loop re-prompts up to `errors.max_reprompts`, then holds with "error persisted after re-prompts". Nothing tells the person the conversation is gone, and the only repair is deleting state files by hand. Headless Claude Code and Codex, and the generic ACP adapter, already hold with the [lost-session reason](../operations.md#starting-a-new-conversation-on-purpose) instead.

## What was checked

Stand-in runs of the installed `agy 1.6.5` on macOS arm64 on 2026-12-30, as `agy acp --stdio`: a scratch home, a fictional `GEMINI_API_KEY` given through ACP `authenticate` by the test client, and `sandbox-exec` denying every non-loopback connection, writes outside the scratch folder, and reads of the device's own Antigravity folder and keychains. No request reached a provider and no real login was used. The [ACP guide](https://antigravity.google/docs/ide/extensions/acp) was read the same day.

| Question | Answer | Source |
| --- | --- | --- |
| What answers `session/resume` for an identity `agy` does not have? | JSON-RPC error `-32603` with a message only. Nothing structured says "not found". | stand-in run |
| What answers `session/load` for the same identity? | `-32002`, which the ACP guide documents as `Session not found`, also "when loading a conversation saved by the Antigravity App or IDE". | stand-in run, docs |
| Does a conversation survive a new process? | Yes. One that was never prompted and one whose prompt was in flight both resumed, and both loaded, from a second process. | stand-in run |
| Does `session/list` show every conversation that can be resumed? | No. It listed the prompted conversation and left out the one never prompted, which still resumed. | stand-in run |
| What does `session/load` do for a conversation that exists? | Replays its history as `session/update` notifications, then answers like `session/resume`. It sends nothing to a model. | stand-in run |

Not checked: a real login, a conversation removed with `agy conversations clean`, one saved by the App or IDE, any other `agy` version, Linux and Windows.

## Options

1. **Confirm a failed resume with `session/load` (recommended).** Only after `session/resume` is answered with a JSON-RPC error, the worker sends one `session/load` for the same identity on the same connection. `-32002` is the lost conversation. Any other answer leaves the turn exactly as it is today.
2. **Ask `session/list`.** Rejected: the list left out a conversation that still resumed, lists are paged, and absence from a list is not a statement that a conversation is gone.
3. **Open every turn with `session/load`.** Rejected: it replays the whole history on every turn, against the gate's pre-prompt bounds, to learn something needed only after a failure.
4. **Treat `-32603` on resume as lost.** Rejected: `-32603` is the general internal error. The same code answers an ordinary failed turn, and only its prose differs, which is never read.

## Decisions

1. **Detection is one extra request, sent only after a failed resume.** It applies to the Antigravity profile, when a saved conversation exists, the resume was answered with an error other than `-32000` (authentication required), and no permission request was seen. The gate requires `agentCapabilities.loadSession: true` or `sessionCapabilities.load` before sending it; without either, nothing is sent and the turn is `unknown` as today.
2. **Only `-32002` answering that `session/load` counts.** The turn is then recorded as lost in `acp-turn-facts.json` (written only for such a turn, so earlier builds read every other record as before) and observed with `SessionLost`, evidence `antigravity_acp` / `not_found_error`. The decision engine already holds at once for a person on `SessionLost`, with no re-prompt and no handoff.
3. **Nothing else changes the outcome.** If the load succeeds, fails with another code, times out, or sends more than the gate's bound of frames, the turn is the same `unknown` failure as today. A conversation that loads after its resume failed is not continued in that turn: no prompt is sent on it. The worker ends the agent as it does after any failed setup.
4. **No prompt, no model request, no new conversation.** `session/load` creates nothing and reaches no model. A lost conversation never falls back to `session/new`; that rule is unchanged.
5. **A person starts the new conversation, with `looptender session reset`.** The hold's reason already names that command, but it refuses an Antigravity target today. The second pull request lets it forget an Antigravity target's saved conversation: refused while a turn is running or unconfirmed, and while an unadopted permission interruption stands; recorded in `runs.jsonl` with who ran it, like other resets. The next turn then opens with `session/new`. Looptender deletes nothing in Antigravity's own store.
6. **Limits stay where they are.** A lost conversation is not a limit, an `auth` failure or a refusal, and never moves a route.

## What stays open after both pull requests

- A resume that fails for a reason other than a missing conversation is still `unknown`.
- Whether `agy conversations clean` leaves a conversation answering `-32002` on load is assumed from the documentation, not seen.
- The generic ACP adapter already reports `SessionLost` from `-32002`, and `session reset` refuses its targets too. That is the ACP track's to decide; this design does not change it.

## Tests

Fixtures only, with the stand-in ACP agent the runner tests already use:

- gate: resume error then load `-32002` is lost; resume error then load success, another code, a timeout, too many frames, or no load capability is `unknown`; `-32000` on resume sends no load; a new conversation never sends load.
- runner and supervisor: the lost turn holds at once with the lost-session reason, sends nothing further, hands off to no fallback, and keeps the saved identity until a person resets it.
- reset: refused during a turn, an unconfirmed turn and an unadopted hold; after it, the next turn sends `session/new` and saves the new identity.

Each new test is shown failing without its change.

## Questions, answered 2026-12-30

1. Is one extra `session/load` after a failed resume acceptable, given that it makes `agy` read the conversation from disk and replay it when it does exist? **Yes.** It follows a failure, sends nothing to a model, and the replay is discarded within the gate's bounds.
2. Should `session reset` for an Antigravity target be part of this work, or wait for a shared rule covering generic ACP and Grok Build targets? **Part of this work**, with exactly the existing reset's rules: who may run it, what it discards, and nothing sent by the reset itself. The same gap for generic ACP targets goes to the ACP track.
3. When the load succeeds after the resume failed, should the turn continue on the loaded conversation? **No.** It stays `unknown`.
