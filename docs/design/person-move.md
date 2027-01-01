# Moving a loop to a route a person chooses

Status: decided by the owner on 2026-12-12 and merged with this change. Fixture-tested only; no live loop was changed. A move on a live loop is the owner's to try.

The review can only see what the panel can read without probing: stop, pause and holds, the route list, the current route, a declined-route hold, an unsettled conversation creation and the new-thread cap and spacing. The provider's state, a refusal streak, what the check itself decides, the network and the host's admission limit are checked only by the next check, which drops the request with the reason if any of them refuses. The target's health record is not consulted by the review or the check; only the handoff's exact probe of the target is.

A person can pick one of a loop's configured routes in Looptender Studio and ask the loop to move there. On the loop's next check, looptender briefs that route and makes it current, using the same handoff it uses at a limit. No limit has to be reached first. On Antigravity and Grok Build (formerly Cursor), where looptender cannot read a limit, this is the manual handoff BB threads already get from BB's own interface.

The request, the decision and the Studio API came first ([#1011](https://github.com/looptender/looptender/pull/1011)); the **Move to…** control in Studio's loop detail and the snapshot fields below followed ([#1033](https://github.com/looptender/looptender/pull/1033)).

## What it may move to

A loop whose current route is observed only is not offered a move: the review refuses with "this loop's route is observed only; looptender does not send on it, so a move is not offered yet", and a check drops a request for such a loop as `observed_only`. Observed only is the code's own definition (`config.ObservedOnly`): a route looptender watches and never sends on, today a `sessionpipe` target. This was decided on 2026-12-12: refuse them for now, and revisit the rule after a live move on an ordinary loop. Antigravity and Grok Build are not observed only: looptender already sends on them, so a move there adds no new kind of send.

The target is a fallback candidate already in the loop's route list: its own `fallbacks.yaml`, or the resolved list when the loop follows `routes: standard`. It must not be disabled and must not be the current route. Nothing is configured by the move: no route, account, candidate, opt-in or limit is added or changed.

The first route (`primary`) is not a move target in this change. Returning to it is what switch-back already does.

## Who may ask

Only a person, in a local Studio session:

- The review and the confirmation are refused for any session no person opened, including agents, BB threads and supervised sessions, with the same check and wording as the route-mode change (`studioAccountWho(session).Caller` must be `person`).
- A remote session is refused: `move` is not a remote action, so the remote server answers "not available from a remote device".
- There is no CLI command in this change.

## The flow

1. **Review.** `POST /api/v2/loops/<key>/prepare` with `{"action":"move","route":"<candidate id>"}`. Looptender checks the conditions it can see now (below) and returns a review that states exactly what will happen.
2. **Confirm.** `POST …/confirm` with the review's form value, before it expires. The loop's registration must be unchanged since the review, the current route, the target's mode (new thread, in place, own session), the number of BB threads the loop has started and the move already waiting, if any, must be the same, and the conditions are checked again. Looptender then writes the move request to `move-request.json` in the loop's state directory, under the control lock:

   ```json
   {"id": "…", "route": "example-fallback", "from": "primary", "requestedAt": "…"}
   ```

   The file is written with mode `0600`. Writing the request changes nothing else. A request already waiting is replaced only by a new confirmed review, and that review says so ("Replaces the move to … already waiting").
3. **Next check.** The check reads the request, removes the file before anything is attempted, and decides with a pure function, `decide.PersonMove`. A request is acted on at most once, whatever the outcome. A file that is not a regular file, is readable or writable by group or others, is not owned by the user running the check, or does not parse is removed and reported as `refused`; nothing moves.
4. **Move.** If allowed, the check runs the existing handoff with that one candidate and the reason `person_move`. Brief, exact probe, session claim, switch in place or activation, conversation creation and the unknown-outcome hold are the existing code, unchanged.
5. **Record.** Every request taken is reported once, as a `person_move` event with the route, the route it was reviewed from, the request id and one outcome; the check result's reason says the same:
   - `moved`: the handoff made the route current.
   - `not_moved`: the handoff could not take over; the reason gives its notes.
   - `held`: the handoff holds the loop for a person, for example after a conversation creation whose outcome is unknown.
   - `failed`: the handoff returned an error.
   - `refused`: the request was dropped before any handoff, with the verdict's reason, or because the check stopped before it could decide (its state, its session claim or its window could not be read, or it ended early). No exit after the request is taken drops it silently.

   The check also writes that outcome to `move-outcome.json` beside the request, privately (`0600`), replacing the last one: the outcome, a fixed reason code (the verdict, or `moved`, `moved_new_thread`, `not_moved`, `held`, `failed`, `gate_changed`, `check_stopped`, `unreadable`), the route, the route it was reviewed from and the time. It never holds the check's free text (a decision's reason or an error), which stays in the loop's own report and log. It is a separate file, so `state.json` keeps its format. Studio reads it; nothing decides from it. A file with any other field, a reason that is not a code, a route outside the route-id characters or a time in the future is not read.

## The decision

`decide.PersonMove` is a pure function with table tests. It takes the request, the control gate, the observation and the facts below, and returns one verdict. The first matching row wins.

| Condition | Verdict | Effect |
| --- | --- | --- |
| Stop requested | `stopped` | Request dropped; stop runs as usual |
| Paused, disabled, completed or holding for a person | `held` | Request dropped; nothing sent |
| No person's Studio session issued the request (no matching grant; see [who wrote the request file](#who-wrote-the-request-file)) | `not_issued` | Request dropped and reported |
| Request older than 30 minutes, or past the expiry Studio set when it issued it | `expired` | Request dropped |
| The loop's current route is observed only (looptender never sends on it) | `observed_only` | Request dropped |
| Route not configured, or disabled | `unknown_route` | Request dropped |
| Route is the current route | `already_there` | Request dropped |
| The current route is not the one the move was reviewed from (a limit handoff or switch-back ran in between) | `moved_away` | Request dropped |
| The current route is refused, restricted or held for either | `declined` | Request dropped; the existing hold applies |
| This check's own decision is anything but waiting, wake or nudge (a hold for a person, an auth error, a gone conversation, an unknown error, a re-prompt, a handoff or switch-back) | `check_held` | Request dropped with that decision's reason; the decision runs as usual |
| A person resumed after a brief that may have been delivered (`skipHandoffOnce`) | `skip_once` | Request dropped; no route is briefed on this check |
| A conversation creation with an unknown outcome is on record | `new_thread_pending` | Request dropped; the existing hold applies |
| Opted-in candidate and the count of threads started by a person's move cannot be read | `person_count_unreadable` | Request dropped; status says so until a person renews the count |
| Opted-in candidate and the loop's own cap on threads started by a person's move is used | `new_thread_cap` | Request dropped; a person renews the count in Studio |
| Opted-in candidate within an hour of the last creation | `new_thread_spacing` | Request dropped |
| Network down (probed on every check where a move is waiting) | `network_down` | Request dropped |
| The host's admission limit defers provider work | `admission` | Request dropped |
| Otherwise | `allowed` | Handoff to that one route |

Stop and pause win because they are checked first. A move is acted on only when the check's own decision is to wait, wake or nudge, so it never overrides a hold or turns an unknown error into a handoff. It is decided before the host-session and admission gates, which still apply to the handoff it starts. If the check's final action is not the handoff (a gate turned it into something else), the request is dropped with that reason. A check that stops early for stop, pause, disabled, completion or a hold also drops a waiting request, so a resumed loop never acts on a move asked for before the pause.

`declined` means `obs.State` is `error` with the class `refused` or `restricted`, a refusal streak is counting, or looptender is holding the loop on a declined target. A move is never a way around a provider's safeguards.

## The rules it keeps

Every existing handoff rule is unchanged:

- **Conversation creation.** A conversation is created only for a candidate that opted in with `bb.new_thread`. It keeps the one-hour spacing, shared with automatic creations and recorded in the same state. Since the owner's decision of 2026-12-12 it does **not** count toward `loop.limits.max_new_threads`, which stays the cap on threads the loop starts by itself. It counts toward a per-loop cap of its own, `loop.limits.max_person_threads` (default 3, at most 10). Its creations are counted in `person-threads.json` in the state directory (`created`, `lastAt`, `renewals`, `renewedAt`), apart from `state.json`, and `status` and Studio show them. Only a person renews the count, with **Renew person moves…** in their own local Studio session (`renew_person_moves`), which sets it back to 0. A count file that cannot be read fails closed: every move that would start a thread is refused, `status` says so, and renewing replaces it. The decision uses `decide.PersonNewThreadGate`, which applies that cap, the shared spacing and the fail-closed read. Each creation also needs its own confirmed review and a grant Studio issued for it; one request waits at a time and is acted on at most once within 30 minutes.
- **Unknown outcome.** An attempt whose outcome is unknown holds the loop for a person and is never retried, through the existing `newThreadIntent` record. The request is already gone, so nothing retries it.
- **Candidates without the opt-in.** They move only where the existing handoff can do so without creating anything: a switch in place, or the candidate's own configured session. If the handoff cannot, nothing moves, and the result says why from the handoff's notes, for example "the thread is mid-turn" or "its probe failed".
- **The conversation left behind.** Looptender never stops, archives, re-parents or messages it. At a usage limit it may first cancel [the retry BB itself queued](../operations.md#stale-retry-notices) there.
- **Sends.** The brief is an automatic send. It needs and spends the send allowance like any handoff brief.

## After the move

The move is not a pin. The routing rule still holds: work does not stop while any route can take it, and a loop returns to the most preferred available route. Switch-back runs under the loop's existing `switch_back` policy (`min_after`, `min_on_route`, probes per day), counted from the move. A later limit on the new route hands off as usual. To keep a loop on a route, a person changes the route list, as before.

## What the review says

The review names the loop by its Studio title and states:

- the route it moves to, and the route it leaves;
- whether a new BB thread is started ("Starts a new BB thread in the same BB project and environment, at least an hour after the last one", with how many of its own cap of threads started by a person's move are used) or the same conversation continues on the new route ("Switches this thread in place" or "Briefs the route's own session");
- that the conversation it leaves is not stopped, archived or messaged;
- that it happens on the next check, at most once, and is dropped if stop, pause or a hold comes first;
- that switch-back rules are unchanged.

A review the conditions already refuse is a refusal with the reason, not a review.

## AGENTS.md

A person's move to an opted-in candidate is a handoff to a fallback candidate that opted in with `bb.new_thread`, so it falls under the first case in which looptender creates a conversation. On the owner's word (2026-12-12), AGENTS.md now says so: "whether a limit started it or a person moved the loop from Studio".

## Who wrote the request file

The check reads `move-request.json` only if it is a private regular file owned by the user running the check, and acts on it only if Studio issued it:

- **Issued.** On confirm, a person's local Studio session (core's panel process, never an agent, BB thread, supervised session or remote device) writes a grant before the request: `panel/move-grants/<hash of the state directory>.json` in looptender's user state directory, outside every loop's state directory. The directory is `0700`, the grant `0600`. It holds the request's id, the state directory, the route, the route it was reviewed from, the time it was issued, an expiry 30 minutes later set by core, and the issuer `studio_person_local`.
- **Claimed once.** The check takes the request, then claims the grant under the loop's control lock: every field must match and the grant must be unexpired. A matching grant is deleted when claimed, so it is used once. No grant, another loop's grant, a grant for another request, or a grant directory that is shared or owned by someone else gives `not_issued`: the request is dropped, `move-outcome.json` records `not_issued`, and the loop's report says a request no person's Studio session issued was found. An expired grant gives `expired`.
- **Withdrawn.** If Studio's own route write fails after it issued the move, it withdraws both the request and the grant.

What a process running as the same user can still do: it can write both a request and a matching grant, because both are files that user owns; the grant is not signed with anything that user cannot read. Such a forgery would still be bounded by the person-move cap (default 3 threads, at most 10, until a person renews it), the one-hour spacing shared with automatic creations, the hold on an unknown outcome, stop, pause and every other row above. A same-user process can also edit `person-threads.json` or the loop's configuration, as it can edit any of looptender's files; keeping a supervised agent from doing that needs a separate user or a store that needs the person's presence, like the enrollment grants, which this change does not build. What it closes is the plain case: a well-formed `move-request.json` written on its own, by an agent or a script, never starts a thread or moves the loop.

## In Studio

Each loop in the Studio snapshot carries:

- `moveTo`: the routes a move would be allowed to now, each with its `mode` (`new_thread`, `in_place` or `own_session`). Core runs the review's own check for each enabled route other than the current one, with the loop's controls and state, and lists only those it would allow. So a stopped, paused, held or completed loop, a declined route, a creation with an unknown outcome on record, and a route at the new-thread cap or within the hour are not offered. There are none for an ignored or inactive loop (one no check has read recently, so a request would expire first). The review still checks everything the snapshot cannot see.
- `moveWaiting`: a confirmed request the next check has not taken yet, with `drop` when that check will not act on it: `expired` (older than 30 minutes, or dated in the future), `stopped`, `held` (paused, off, completed or holding for a person) or `inactive` (no check is reading the loop).
- `moveOutcome`: the last recorded outcome for a day after it happened, as a fixed sentence chosen by its reason code.

Route ids can name accounts, so they are sent only with identifiers: with identifiers withheld (remote devices, and Ask's snapshot tools, which go to Ask's provider) there is no `moveTo`, and `moveWaiting` and `moveOutcome` carry no `route` or `from`. The sentences never contain a route, thread id, path or error text.

Loop detail shows these under **Route**. **Move to…** lists the routes; picking one opens the same review as every other loop change, with the lines core wrote. A refusal is shown with its reason. The page changes nothing on its own: the waiting request and the outcome appear only when the snapshot carries them.

## Moving to another provider in BB

Owner, 2026-12-12, on today's provider move by a typed `Continue from @thread:…` message: "will users really type this??". The decided design is [moving a coordinator to another harness or provider](https://github.com/looptender/looptender/pull/1053); this is its first slice.

For a loop whose first route is a BB thread, Studio's **Move to…** also offers another provider. Two actions on the same `prepare`/`confirm` endpoint:

- `{"action": "move_to_options"}` (prepare only) lists the loop's current provider, model and effort and, for Claude Code and Codex, the models and efforts BB offers (`bb provider models <provider> --json`, a BB metadata read, no provider request). Nothing is written.
- `{"action": "move_to", "provider", "model", "reasoning", "permissionMode"}` reviews a move to a new BB thread on that provider. The model and effort must be ones BB lists. When the loop already has an enabled `bb.new_thread` route with the same provider, model, effort and permission mode, the review uses it. Otherwise the review shows the route it would add, exactly as `fallbacks add --agent bb --new-thread` would write it, with a quota group derived from the model, scheduled probes off for a new list and automatic handoff unchanged. Confirm runs the move's own check again with the planned route under the check lock, and writes nothing if it now refuses, so a refused move never leaves a route behind. If it still allows the move, confirm issues the move (grant and request), then writes the route (the reviewed-add digest must still match); if the route write fails, it withdraws the move. Nothing is retried.

The next check runs the ordinary person move. The new thread is started in the project and environment of the thread it continues (read with `bb thread show`), so it cannot land in another environment, which `transfer apply` cannot take over. Its first message is the handoff brief with `Continue from @thread:<old>.` and the ownership paragraph; nobody types anything. Ownership follows to the new thread and the old thread's lanes are re-parented to it, as for any handoff to a created thread. Refused for agents, BB threads, supervised sessions and remote devices, for a loop whose first route is not a BB thread or that follows the standard route list, for a loop that is currently on a route that is not a BB thread (the new thread would have nothing to continue; Studio does not offer the control then), and for the provider the loop is already on.

Known and shown in the review, not changed by this slice: the new thread's permission mode is `accept-edits`, the default for `bb.new_thread`, not read from the source thread; and an added route is an ordinary `bb.new_thread` candidate, so if the loop already hands off on its own, a later limit may hand off to it too, within `max_new_threads`.

## Not in this change
- A CLI command.
- A headless destination (slice 2 of the design in #1053).
- Moving to the first route.
- Moving a loop whose current route is observed only.
- A grant that a process running as the same user cannot forge (above).
