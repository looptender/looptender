# Keep working at a limit of any kind (design)

Status: **proposal, waiting for the owner's decision.** Nothing on this page is built. Every answer under [Questions for the owner](#questions-for-the-owner) is a recommendation until the owner decides.

Owner direction, 2026-12-31: "It needs to be smarter than this when it hits a limit of any kind we need to build in safeguards for even things we can't predict." The limit may come from any provider that sets arbitrary limits.

**The proposal in short.** A limit is one structured fact: this turn stopped at a limit. Looptender does not need to know which limit. It marks the model and route that failed, tries the next one the person listed, and learns from the answer. Each is tried once, then spaced further and further apart, so nothing is hammered and nothing waits for ever. If no turn succeeds for a while and no known reason explains it, the person is told, whatever the cause.

## What went wrong

A coordinator reached one model's weekly limit. The account still had room for other models. The loop recorded a wait of almost two days.

| Cause | State |
| --- | --- |
| Step-down was off, and nothing said so | open, this page |
| The window's key was read as a model's name | #1716 |
| After changing the model, the failed turn was retried on the old model | #1717 |
| A limit can arrive with no window, no reset and no model: BB passes on a structured rate-limit error (HTTP 429) and no blocked window with it. Step-down needs a reset still ahead, so it does nothing | open, this page |
| No other route was considered, because `errors.failover_on` was empty | open, this page |
| Lanes are never moved | open, this page |
| BB's own queued retry makes a loop in error wait before any limit rule is reached (`o.Queued > 0` comes first in `decideError`) | open, this page |

All but one of these came from needing to know something about the limit, or from a setting nobody was asked about.

## The rule

A **choice** is one model on one route. The person's list gives the order: the models listed for the current route, then the other routes in preferred order.

1. **A turn ends at a structured limit.** The choice it ran on is marked limited. No other choice is, because Looptender does not know how far the limit reaches.
2. **Try the next choice not marked limited.** On the same route this changes the model in the same conversation. On another route it is today's handoff, with today's checks: a confirmed route, and a new conversation only where the person allowed one.
3. **The answer decides.** If the turn succeeds, work goes on there. If it ends at a limit, that choice is marked too and the next is tried.
4. **When every choice is limited,** wait until the earliest is due again, try that one, and tell the person at the start of the wait, unless it is under ten minutes.
5. **Go back up** at a turn boundary once a more preferred choice is due. The loop's next ordinary message is the test. No message is sent only to test.

### Why this needs no window names

Trying a listed model is bounded, can be undone, and is the only reading that is always right. A name, a period or a reset time may only save a try or improve the wording:

| If the provider says | It is used to |
| --- | --- |
| this window covers all models | skip the other models on that account and go straight to the next route |
| this window is one model's | word the message |
| a reset time | choose when the choice is due again |
| nothing | everything above still works |

### When a choice is due again

- **A future reset is given:** at that reset.
- **No reset, a past one, or one more than 35 days ahead:** after 5 minutes, 15 minutes, 45 minutes, 2 hours, then every 6 hours. That is at most seven tries in the first day and four a day after.
- **The limit is back at once after its reset:** the reset was wrong or keeps moving. From then on the choice is due at the later of the reset and the next step of the ladder.
- **A limit that lifts early:** noticed at the next try. When every choice is limited and the earliest reset is over a day away, the most preferred is tried once a day ([question 3](#questions-for-the-owner)).
- **A turn that succeeds** puts that choice back at the start of the ladder.

The short first step is for limits on concurrent or per-minute requests, which clear in minutes.

### Effort on the new model

A move never raises the effort and never picks a model that is not listed, so it cannot reach a dearer one the person did not choose. The effort stays as it was when the new model offers it, and is otherwise the nearest lower one it offers. If it offers none at or below it, the choice is skipped. Going back restores the earlier model and effort together, unless a person changed either.

### What bounds the tries

- One try per choice until it is due again, and one try per check.
- Every try is a send: it counts toward `max_sends`, and the deadline and the no-progress limit still apply.
- The mark is saved before the try, so a crash cannot repeat it.
- A model change is finished only when a turn ran on the new model. If the change went through but the message did not, the next check sends the message again, once.

### What is not a limit

| The turn ended with | What happens |
| --- | --- |
| a structured limit, window known or not | this rule |
| `unknown`, `network`, `overloaded`, `auth` | today's rules. `unknown` never moves anything |
| `refused` or `restricted` | today's rules. Never a move. While a refusal is not cleared, a later limit does not move the work either |
| a new choice's first turn is `unknown`, for example a model name the provider does not accept | re-prompt there as today, then hold for a person. Not a limit, so no further choice is tried |

"A limit whose window is unknown" and "an error whose class is unknown" stay two different things, with a test for each.

### What never changes

- Stop, pause and holds win, before and between tries.
- Only listed models, routes and accounts are used. A metered route is used only as it is today. A choice whose reading says the turn would be paid from usage credits is skipped.
- An account the person did not list is never used, and no account is created or signed in.

## What an adapter must supply

One thing: a structured "this was a limit". For an agent defined in configuration that is one mapped code, status or exit code.

| Optional | Without it |
| --- | --- |
| reset time | the ladder |
| window | wording says "usage limit" |
| model the turn ran on | the model Looptender last set or configured; if neither is known, other models on the route are skipped and the next route is tried |
| a way to set the model on the same conversation | the next route is tried |

An adapter that cannot say "this was a limit" reports `unknown`. Nothing moves, and [the last safeguard](#the-last-safeguard) tells the person. Sessionpipe is in this group today, and Looptender sends nothing there anyway.

A provider added later gets the whole rule by mapping that one fact.

### Model names

Step-down compares models by the first word after `claude`. For other providers that word is the same for every model (`gpt`, `gemini`), so two of them cannot be listed today. The list must compare full model names. The first-word match stays only for turning a window or a usage reading that says `opus` into a listed model.

## Limits known today

What each gives in structured form, and what the rule does. Seen live: on Claude Code in BB, the all-models weekly window, the weekly window that names no model, and the error with no window at all; on headless Codex, a blocked snapshot. The other rows are read from source or fixtures.

| Provider and adapter | Shape | Rule |
| --- | --- | --- |
| Claude Code in BB | 5-hour; weekly for all models | skip this account's other models, next route |
| | weekly for one model (`seven_day_opus`, `seven_day_sonnet`) | next model |
| | weekly, model not named (`seven_day_overage_included`) | next model |
| | a rate-limit error (`category: rate-limit`, HTTP 429) with no blocked window: no window, no reset, no model named | next model, ladder. The limited model is the one the failed turn was requested with. A later `allowed` reading for another window says nothing about this limit |
| | `overage`, reported as credits | next route; never a reason to buy more |
| Claude Code headless | `rejected`, reset per window | next model, from the next turn's arguments |
| Codex in BB | `primary`, `secondary` | skip this account's other models, next route |
| | spend control (`individual-limit`) | next route |
| Codex headless | blocked snapshot from the app server | the same |
| Antigravity | quota per model family, read before a turn; `-32003` | next model, then next route |
| Grok Build | `rate_limited`, no reset seen | next model, ladder |
| Generic ACP | `-32003` with `quota` advertised, reset optional | next model if the agent offers one, then next route |
| Agent defined in configuration | whatever the person mapped | next route |
| Sessionpipe | no error class | `unknown`: nothing moves, last safeguard |
| **A provider nobody has seen** | per model, feature, day, month, request count or concurrency; rolling; no reset; wrong reset | next model, next route, then the ladder |

A per-feature limit is the weak case: another model may fail the same way. It costs one try per choice, then waits on the ladder with the person told.

## Lanes

**BB lanes.** Recommended: the supervisor moves them, if the person allowed it.

- One permission, given with the list: "Also move this loop's lanes at a limit." It covers direct lanes only, on the same account, and only from a listed model to a listed model. A lane on a model outside the list was a deliberate choice and is left alone.
- The lane's model is changed and one fixed message, "Please continue.", is sent. BB runs a retry on the old model, so a retry cannot do this. It would be the first message Looptender sends a lane.
- A lane is moved only if it stopped at a structured limit, has no question open and is still this loop's. Each choice is tried once per lane, five lanes per check, every one a counted send. If the first lane moved to a model stops at a limit there, that model is marked and the others skip it.
- **After the reset the lane stays where it is** until its work ends. A short lane is not worth moving twice, and each move costs the new model a full read of the conversation. The coordinator's next ordinary wake says the earlier model is usable again, for new lanes.
- The coordinator is told of a move on its next ordinary wake: `[keepgoing:lanes-moved count=3 from=… to=… resets=…]`.

**Why not the coordinator.** It may be at the same limit, and each lane costs it a turn. Without the permission, the wake line still says how many lanes are limited and which listed model has room, and the coordinator can move them itself, as it can today.

**Looptender lanes** (`lanes spawn`). A lane at a limit is held today and never started again. Proposed as a later step, under the same permission: continue the same session on the next listed model of the same account. New lanes already avoid a route that is limited.

## The last safeguard

It needs no classification. **No turn has completed normally for 2 hours**, the loop is on, and none of these explains it:

- a person stopped, paused or held it, or it is complete or outside its time window;
- a turn is running and still producing events, or a lane is working;
- the next message is not due yet by the loop's own spacing;
- a wait the person was already told about.

Then the person is told once, and again after a day, on the channel the loop already reports to, and in the menu and Studio. The message is fixed words: what Looptender last saw ("the agent's status could not be read", "a message has been queued since 10:20", "an error Looptender does not recognise"), since when, and the one action that helps. It holds nothing and moves nothing.

It runs in the supervisor, so it cannot report a dead supervisor. The menu's existing notice covers that.

## Before the limit

`bb settings usage --json` gives one model's weekly window beside the all-models one. When the current model is at 95% or more and the next listed model is below it, the loop moves at the next turn boundary instead of after a failed turn. A reading older than an hour is ignored, and a provider with no reading simply reaches the limit and follows the rule above. The same reading lets a limited choice be skipped without a try. A reading alone never marks a choice as usable.

## Defaults

| | Proposed |
| --- | --- |
| New loop, in a terminal or Studio | Setup asks one question: "If this model reaches a limit, which may I use instead?" It suggests the provider's next models in order and the person confirms. Lanes are a tick on the same step |
| New loop, from a script | Off unless `--at-limit` lists models. Setup prints a warning, and `doctor` repeats it |
| A loop that has other routes | A limit may use them unless the person said no. Today an explicit empty `failover_on` turns this off silently; status would say so |
| Existing loop | Nothing is turned on. Studio, the menu and `doctor` offer the same question once |
| Last safeguard | On for every loop. It only tells |
| `model-step` lists | Carried over as they are |

This replaces two rules: a limit without a reset is no longer held after one re-prompt, and a loop with nothing left to use reports at once instead of after `report_wait_after` (6 hours), unless the wait is under ten minutes.

## Sentences that would have to change

Each is the owner's decision. This page changes none of them.

| Where | Today | Needed for |
| --- | --- | --- |
| `AGENTS.md`, third case (`lanes spawn`) | "a lane at a usage limit holds and is never moved to another route, account or provider" | continuing a Looptender lane on another listed model. A route includes its model, so even that is excluded today |
| `docs/architecture.md`, "Rules that do not bend" | "Lanes are acted on in two cases only" | moving a BB lane: a third case, by the person's opt-in |
| `docs/operations.md`, lane recovery | never messages a lane or changes its model | the same |

No change is needed for a loop's own conversation, for the last safeguard or for the early move. The sentences on refusals, `unknown`, structured sources, metered use and new conversations stay as they are.

## Order of work

1. **The last safeguard.** It depends on nothing else here and covers what the rest misses.
2. **The rule** as a pure decision with its record and table tests, including the made-up provider.
3. **BB loops** use it, before the queued-message rule, and full model names replace the first-word match. `model-step` becomes its setting.
4. **Setup, Studio and `doctor`** ask the question.
5. **BB lanes.**
6. **The early move.**
7. **Headless and ACP routes** change model in place, then Looptender lanes.

## Accepted when

- A made-up provider whose codes, windows and periods appear nowhere in the code runs through a generic ACP stand-in and an agent defined in configuration. Its limits are per model, per feature, per day, per month, per request count, per concurrency and rolling; with no reset, a past reset, one that keeps moving, one that lifts early and one that is back at once. For each: work goes on while any choice is usable, and with none usable the tries match the ladder over 30 simulated days.
- A BB fixture for Claude Code: a failed turn with `category: rate-limit` and HTTP 429, no rate-limit update with a blocked window, and later an `allowed` weekly window. The loop moves to the next listed model, and the `allowed` reading does not clear the mark. The made-up provider alone would not catch this one.
- A move keeps the effort or lowers it, never raises it, and a moved lane is not moved back.
- A test fails if a provider's window name is needed anywhere in the rule.
- Failing controls: an unclassified error, a refusal, a policy block and a restriction from the same provider move nothing. A stop or pause between two tries wins.
- An adapter that supplies no limit class moves nothing, and the person is told within the safeguard's time.
- A crash at each point between the mark, the model change and the message causes no second try and no silent wait.
- An unlisted model, an unlisted account and a metered route are never used.
- One real limit on a BB loop with a lane, by the owner's choice of time. Until then the docs say fixtures only.

## Questions for the owner

1. **Turn it on for new loops, by one question in setup?** Recommended: yes, and ask existing loops once.
2. **May the supervisor move BB lanes at a limit, including one fixed message?** Recommended: yes, as a separate tick, on the same account only.
3. **When everything is limited for over a day, try the most preferred once a day?** Recommended: yes. It costs one short turn a day and catches a limit that lifts early.
4. **May a Looptender lane continue on another listed model?** Recommended: yes, same account only, after BB lanes have worked. This changes `AGENTS.md`.
5. **How soon should you hear?** Recommended: after 2 hours without a completed turn, and at once when nothing usable is left, however long the wait, except a wait under ten minutes.
6. **Move before the limit at 95%?** Recommended: yes, for loops that have a list.
