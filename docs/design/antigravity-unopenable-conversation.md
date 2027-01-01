# A saved Antigravity conversation that will not open

Status: accepted 2026-12-30 (coordinator decision #267) and built as described in [a saved conversation that will not open](../antigravity.md#a-saved-conversation-that-will-not-open), tested against stand-in agents only.

[A conversation `agy` no longer has](antigravity-lost-conversation.md) covers one reason a saved conversation fails to resume: it is gone, `session/load` says so with `-32002`, and the loop holds at once. This note covers the other reasons: the conversation is still in `agy`'s store but cannot be opened.

## What `agy 1.6.5` answers

Sandboxed stand-in runs, 2026-12-30, macOS arm64: scratch home, a fictional API key, no non-loopback network, no real login, no prompt sent. One conversation was created with `session/new`; each case then started fresh processes that sent one `session/resume` and, separately, one `session/load` for it.

| Case | `session/resume` | `session/load` |
| --- | --- | --- |
| Unchanged (control) | result | result |
| Another working directory, or one that does not exist | result | result |
| Resumed twice in one process | result, result | result |
| Signed out | `-32000` | `-32000` |
| Conversation file removed, or the whole store folder removed | `-32603` | `-32002` |
| An id that was never a conversation | `-32603` | `-32002` |
| Conversation file replaced with other bytes | `-32603` | `-32603` |
| Conversation file emptied | `-32603` | `-32603` |
| Conversation file cut in half | `-32603` | `-32603` |
| Conversation file not readable by the user | `-32603` | `-32603` |

Every failed `session/resume` of a signed-in client carried the same code and the same sentence, whatever the cause. `session/load` separated two groups by code: `-32002` when the conversation is not there, `-32603` when it is there and cannot be opened. Inside the second group only the message text differs (a damaged file, an empty one, a permission error), and message text is never read.

Not run: a store locked by another running `agy`, a store written by a newer `agy` than the one reading it, a conversation that has had model turns and is then damaged, any of this on a real account, and Linux or Windows.

## What happened before this change

A failed resume is followed by one `session/load`. `-32002` holds as lost. Anything else, including `-32603`, ends the turn as `unknown`: the loop re-prompts under `errors.max_reprompts` with backoff, each attempt failing the same way without reaching the model, then holds for a person with the generic unknown reason. Nothing tells the person that the saved conversation is the problem, or that `session reset` is the way out.

## Proposal

Record it and show it; decide nothing new from it.

1. When the resume fails and the one `session/load` answers a JSON-RPC error other than `-32002` and `-32000`, the gate records one fact, "the saved conversation could not be opened". It takes the turn facts' existing optional slot, written only when true, as sign-in needed and lost conversation do, so earlier builds read every other record unchanged.
2. The class stays `unknown`. The fact appears as evidence on the observation (`antigravity_acp`, `conversation_unopenable`), so `status` and Studio show that code beside the failure. The docs say what it means: the saved conversation could not be opened by resume or load; it may be damaged or temporarily unreadable; open it with `agy --conversation`, or start a new one with `looptender session reset`. No sentence is added to the interface; evidence is shown as its source and code, as for every other failure.
3. Re-prompts stay. A permission error or a lock can pass, a re-prompt of this failure never reaches the model, and `errors.max_reprompts` already bounds it.
4. It never hands off and never starts a new conversation by itself, as today.

A separate hold class was considered and rejected: the code cannot tell a damaged file from one that is unreadable for a minute, so holding at once would hold on failures that pass.

## What stays unknown

- Why the conversation will not open. Only `agy`'s message says, and it is not read.
- Whether `agy` on a real account, another platform or a later version uses the same codes. A later version that answered `-32002` for a damaged store would hold as lost, which also ends at `session reset`.
- A `session/load` that succeeds after a failed resume stays `unknown` with no fact, as decided on #1663.

## Tests

Fixture only: the gate recording the fact for `-32603` and for another code after a failed resume, and not for `-32002`, `-32000`, a result or a missing load capability; the facts file keeping its earlier shape otherwise; the runner showing the evidence with class `unknown`; a supervisor test re-prompting, never handing off with a fallback configured, and holding when re-prompts run out.

## Decisions

1. **Record and show the fact, class unchanged.** Yes.
2. **Keep the re-prompts.** Yes: the code cannot tell a damaged file from one that is unreadable for a minute, and a re-prompt of this failure never reaches the model.
