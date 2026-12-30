# Questions an Antigravity agent asks

Status: accepted 2026-12-30 (coordinator decision #264) and built as described in [a question sent as a form](../antigravity.md#a-question-sent-as-a-form), tested against stand-in agents only. No real `agy` has been seen sending a form.

When an Antigravity agent needs an answer from a person, it asks in its message text and ends the turn normally. Looptender never reads message text, so the turn looks returned and the loop wakes the agent again instead of holding. This is the first of the [remaining permission and platform gates](../antigravity.md#what-blocks-registration) and the open half of roadmap item A2.

ACP has a typed request for this. The [elicitation page](https://agentclientprotocol.com/protocol/v1/elicitation) defines `elicitation/create`, a request from the agent that a client answers with `accept`, `decline` or `cancel`, and a client declares support in `initialize` with `clientCapabilities.elicitation` (`form` and `url` are separate modes; an agent must not request a mode the client did not advertise). Antigravity's [ACP guide](https://antigravity.google/docs/ide/extensions/acp) says: "When the agent asks a question, clients that support ACP elicitation forms show a native form. Other clients show the question in chat." Looptender declares no client capability today, so it is one of the other clients.

## What was checked

| Question | Answer | Source |
| --- | --- | --- |
| Is the request typed and addressed to a session? | Yes: `elicitation/create` carries an `id`, a `mode`, and either `sessionId` (optionally `toolCallId`) or a session-less `requestId`. | ACP elicitation page, read 2026-12-30 |
| What may a client answer? | `accept` (with content), `decline`, or `cancel`, "the user dismissed the interaction without choosing". The agent must not assume success. | same |
| Does `agy` accept a client that declares form support? | Yes. `agy 1.6.5` answered `initialize` and `session/new` as usual when the client sent `clientCapabilities.elicitation: {"form": {}}`. | sandboxed stand-in run, 2026-12-30: scratch home, fictional API key, no non-loopback network, no real login |
| Does `agy` then send `elicitation/create`, and when? | Not known. The guide says it does; no stand-in can make a model ask a question, and a prompt cannot reach a model without the real account. | not checked |
| What does cancelling do to a pending question? | Not stated for elicitation. The guide says cancelling a turn "abandons pending permission requests". | docs |

## Proposal

Treat a question exactly as a permission request is treated today: a structured interruption that holds the loop for a person. Nothing is answered for the person.

1. **Declare form support, Antigravity profile only.** `initialize` sends `clientCapabilities.elicitation: {"form": {}}`. URL mode is not declared. The generic ACP and Grok Build profiles keep declaring nothing.
2. **A question latches the saved hold.** An `elicitation/create` request with an `id`, `mode: "form"` and the turn's own `sessionId`, received while the prompt is in flight, latches `NeedsUser`. The existing [saved interaction hold](../antigravity.md#saved-interaction-hold) is checkpointed before anything is written, `session/cancel` is sent once, and the request is answered with `{"action": "cancel"}`. Looptender never answers `accept` or `decline` and never supplies content.
3. **Only the envelope is read.** The method, `id`, `mode` and `sessionId` decide. `message`, `requestedSchema` and `toolCallId` are not read, stored, logged or used.
4. **Everything else fails closed as `unknown`.** A session-less request (`requestId`), another session, another mode, a request outside the prompt, a duplicate `id`, or more than the existing bound of 64 interruptions in a turn ends the exchange as an unknown failure, as an unsupported client request does today. `elicitation/complete` is a notification and is ignored like any unhandled notification.
5. **The hold and its recovery do not change.** The observation is `DeferredInteraction`, the supervisor saves the awaiting-user hold and adopts the evidence, and a person opens the conversation with `agy --conversation`, answers there, and resumes the loop. Stop and pause still win; a held target is never sent to; nothing hands off.
6. **The record does not say which kind of interruption it was.** `acp-needs-user.json` keeps holding only the turn and session identities. Status keeps `permissionHistory: permission_observed`; its wording changes to "a permission request or a question". A question and a permission request share one bound of 64 a turn and one space of request ids.

## What this does not close

- A model that asks in prose anyway, for example because its rules tell it to, still ends the turn normally. Only a typed request can hold.
- Permission rules that allow or deny without a request are unchanged.
- Unattended recovery is unchanged: the cancelled question's content is not kept, so nothing can answer it later.

## Risk

Declaring a capability changes what `agy` sends. If `agy` sent a form in a shape or at a moment this design does not expect, turns that return today would end as `unknown`: re-prompted under `errors.max_reprompts`, then held for a person, never handed off. That fails closed, and it would show on the first turn, but it cannot be ruled out without one turn on a real account.

## Tests

Fixtures only, with the stand-in ACP agent: the declared capability per profile; a question latching the hold, with the checkpoint before the cancel and the reply; the reply being `cancel` and nothing else; each failing-closed case; a question after a permission request and the reverse; supervisor ticks holding and not re-sending, with a fallback configured that receives nothing. Each new test is shown failing without its change. The conformance suite has no question case yet.

## Decisions

1. **Declared by default** for the Antigravity profile, with no switch. Leaving it off keeps the silent re-wake, and the failure mode of on is an `unknown` turn, which is re-prompted and then held.
2. **Landed fixture-tested.** The docs say no real question has been seen. A live check is one fictional turn on a real Antigravity account and is the owner's to allow.
3. **The saved record does not tell a question from a permission request.** Recording it was wanted only if it needed no state format change. It does: the hold records are read strictly, and a build without the field reports a record carrying one as unavailable ([`TestHistoricalPermissionMalformedRecordsUnavailable`](../../cmd/looptender/historical_permission_test.go)). So it is left out, and status says "a permission request or a question".
4. **Generic ACP and Grok Build over ACP** are left to the ACP track, with this page as the starting point. A later change gave both profiles the same declaration and the same rules, sharing this code; proposal 1's "keep declaring nothing" describes the state before it.
