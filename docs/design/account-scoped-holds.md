# One refused account must not hold every loop of its provider (design)

Status: **accepted on 27 December 2026, partly built ([#1585](https://github.com/looptender/looptender/pull/1585)).** The owner accepted this
page with its recommendations on questions 1 to 7. Question 8, a live capture,
is left for later and is the owner's to start. Steps 1 and 2 of the
[order of work](#order-of-work) are built and fixture-tested only. Of step 3,
a person can show, narrow and clear a hold in Studio or from a terminal, also
fixture-tested only, and one notice covers the loops a hold reaches. Step 4 is
not started. [As built](#as-built) lists what the build settled. The
source references are for `main` at `8fbfe32f7`, before the build.

Owner decision, 25 December 2026: "One account refused by a provider for a
plan reason must not hold every loop of that provider on the device. A real
restriction or policy block still holds."

This page says what happens today, which signals can be told apart, the
proposed rule, and the order of work. It changes none of the binding rules in
[AGENTS.md](../../AGENTS.md): detection stays structured, `unknown` never
triggers failover, and a refusal, a policy block or an account restriction is
never a limit and never causes a move.

## Questions for the owner

Each has a recommendation. "Otherwise" says what the other answer costs.

| # | Question | Recommendation | Otherwise |
| --- | --- | --- | --- |
| 1 | A signal that does not say why the provider refused (a bare HTTP 403, `permission_error`, `permission_denied`, `forbidden`): does it keep holding the whole provider? | **Yes, as today.** It cannot be told apart from a real restriction, so nothing changes for it. | Holding only the account means a real ban that arrives as a bare 403 leaves the person's other accounts of that provider running until each is refused itself. That is the case the provider-wide hold was built for. |
| 2 | May a loop whose current route is on the held account move itself to its other configured routes? | **No.** It holds for a person. A person may move it with **Move to…** in Studio or `retarget`, as today. | An automatic move after a refusal is exactly what AGENTS.md forbids ("never causes a move to another route, model or account"). Allowing it needs a change to that sentence and a new argument for why a plan refusal is not a safeguard. |
| 3 | May a person narrow a provider-wide hold to the one account that was refused, after reading the provider's message? | **Yes**, as one reviewed step that only a person may take. This is what makes the decision work for signals Looptender cannot tell apart. | Without it, a plan refusal that arrives as a bare 403 keeps holding every loop of the provider until the person clears the whole hold, and then the refused account is no longer held at all. |
| 4 | `oauth_org_not_allowed` (an organisation does not allow this sign-in): whole provider or the account? | **Whole provider, until a real answer is captured.** No page read for this design defines it. | Account scope is plausible, since it is about one sign-in. If it turns out to be an enforcement action, other accounts would keep running. |
| 5 | A route that does not state its account (`account` is optional): can it be held by account? | **No.** Looptender cannot name the account, so the hold stays provider-wide. Status says to state the route's account. | Guessing the account from `group` or the account folder ties a hold to a label nobody checked against a sign-in. |
| 6 | Does anything clear an account hold automatically? | **No.** Only a person clears it. No structured signal says "the plan covers this now". | A timer or a probe would send requests to an account the provider refused, with no person asking. |
| 7 | A model the plan does not include (`model_not_found`, `model_not_allowed`, `unsupported_model`, `invalid_model`) is `unknown` today and holds nothing beyond its own loop. Change it? | **Not in this work.** Revisit after a real answer is captured; the right scope would be one route (account and model), not the account. | Classifying these now, with no captured answer, risks holding an account for a mistyped model name. |
| 8 | May the owner's small-plan account be used for one capture of what the provider actually answers? | **Yes, as one turn the owner starts**, with a fictional prompt, keeping only status, codes and field names. | Without a capture, the list of plan signals stays at `billing_error`, and question 3 carries the rest. |

## What happens today

### Which signals become `restricted`

One list decides it: `config.DeclinedCode` in `internal/config/config.go`.

| Structured signal | Class | Where it is read |
| --- | --- | --- |
| HTTP `403` | `restricted` | Claude Code result `api_error_status` (`ClaudeResult.Class`, `internal/adapter/runner/claude.go`); Codex events (`internal/adapter/runner/codex.go`); BB's provider error fields (`firstKnown`, `internal/adapter/bb/bb.go`); a process adapter's status command or mapped exit code (`internal/adapter/process/process.go`) |
| Codes `restricted`, `permission_denied`, `permission_error`, `forbidden` | `restricted` | the same fields, through `adapter.ClassifyCode` (`internal/adapter/adapter.go`) |
| Codes `oauth_org_not_allowed`, `account_on_hold`, `billing_error` | `restricted` | the same |
| `refusal`, `policy`, `cyberPolicy`, `misalignmentPolicyViolation`, Claude Code's `stop_reason: refusal` | `refused` | the same; continued in the same session |
| HTTP `401`, `authentication_failed` and the other sign-in codes | `auth` | the same |
| HTTP `402`, `404`, `model_not_found` and every code not listed | `unknown` | never fails over |

`adapter.Prefer` makes `restricted` win over every other class on one event.
Antigravity and Grok Build (formerly Cursor) report no structured `restricted`
(`internal/adapter/capability/capability.go`), so nothing here applies to them.

### What the hold is and how far it reaches

1. **The loop that saw it.** `decideError` in `internal/decide/decide.go`
   returns `await_user` with `RestrictedReason`. No handoff, no retry. A
   person's `resume` asks for one more try on the same route.
2. **Every loop of that provider on the device.** In the same check,
   `recordProviderRestriction` (`internal/supervise/provider_restrictions.go`)
   writes the route's canonical provider to `provider-restrictions.json` in the
   accounts directory (`accounts.RecordProviderRestriction`,
   `internal/accounts/provider_restrictions.go`). The record is keyed by
   provider only. It keeps the time, the loop's name and the cleaned evidence
   (source, category, code, HTTP status). It does not keep the account.
3. **On their next check**, other loops load that file
   (`loadProviderRestrictions`). `supervise.go` sets `Input.ProviderRestricted`
   when the current route's provider is in it, and `Decide` returns
   `await_user` with `ProviderRestrictedReason` before it looks at the session.
   Routes on that provider are also skipped as fallback candidates, for
   switch-back, for scheduled probes and for a person's move
   (`filterRestrictedSummary`, `routesAbove`, `internal/supervise/personmove.go`).
4. **Cleared only by a person**, per provider, from an ordinary terminal:
   `looptender accounts clear-restriction --provider <provider>`
   (`cmd/looptender/accounts_provider_restriction.go`), then `resume` for each
   held loop.
5. **Shown** as a `provider:` line in `looptender status` and
   `providerRestriction` in `status --json` (`describeProviderRestriction`),
   and as `hold: provider_restricted` in the hold report. Studio's Accounts
   page does not show it.

So the scope is the provider on the device, whatever the signal was. A
`billing_error` on one account and an `account_on_hold` on another are recorded
the same way.

The account router keeps its own, separate record, and that one is already per
subscription: a 403 with an error type takes one subscription out of the
router's order (`restrict`, `internal/router/core/core.go`) until
`router retry --account <label> --lift-restriction`. It holds no loop.

### Reproduced

`TestTOS1RestrictionHoldsAllRoutesOnSameProviderAcrossLoops` in
`internal/supervise/provider_restricted_test.go` is the case: loop A sees
`restricted` with code `account_on_hold`, and loop B, idle on another sign-in
of the same provider, holds with `provider restricted — held for a person`
and sends nothing. Run on 25 December 2026 at `8fbfe32f7`; it passes. The test
passes the same way for any `restricted` code, because the record does not
depend on the code.

Not reproduced: what a provider really answers to an account whose plan does
not include the product. No fixture in the repository holds such an answer,
and no live account was used for this page.

## Which signals can be told apart

The question is whether a structured field says "this account's plan or
billing does not cover this" as against "this person is restricted".

| Signal | What the provider's pages say | Told apart? |
| --- | --- | --- |
| `billing_error` | Anthropic's API errors page: HTTP 402, "There's an issue with your billing or payment information." | **Yes.** It is about one account's billing. |
| `account_on_hold` | Claude Code's errors page gives it an appeal link. | **Yes, as a real restriction.** Stays provider-wide. |
| `oauth_org_not_allowed` | Not defined on the pages read. | No. Stays provider-wide (question 4). |
| Bare HTTP 403, `permission_error`, `permission_denied`, `forbidden` | The API errors page: "Your API key does not have permission to use the specified resource." | **No.** A plan gap and a ban can both arrive this way. Stays provider-wide (question 1). |
| `model_not_found` and the other model codes | Claude Code's SDK reference lists `model_not_found` among its assistant error values. | Not `restricted` today (question 7). |
| A process adapter's own mapping to `restricted` | The person's definition. | No. Stays provider-wide. |

Two cautions about this table:

- The pages were read on 25 December 2026 through a summary; only the two
  quoted sentences and "The free claude.ai plan does not include Claude Code
  access" (Claude Code's setup page) were read word for word. None of it is a
  captured answer.
- With a stand-in endpoint, Claude Code retries a 403 for about four minutes
  and then reports only the status ([API routes](../api-routes.md)). Recent
  versions also pass the body's `error.type` on as `api_error_type`, which
  Looptender does not read. That field may be what tells a plan refusal apart;
  the capture in question 8 would show it.

So today exactly one signal, `billing_error`, is safe to treat as "this
account only". The list is closed and grows only from captured answers, one
reviewed change at a time. Everything not on it keeps today's behaviour.

## The proposed rule

**The class does not change.** Every signal above stays `restricted`. A
restricted turn still holds its loop at once, is never a limit, cannot be
listed in `errors.failover_on`, and never causes a handoff.

**What changes is how far the hold reaches.** A pure function in
`internal/decide` reads the class, the cleaned evidence and whether the route
states its account, and returns one of two scopes:

| Scope | When | What is held |
| --- | --- | --- |
| `account` | The evidence code is on the closed plan-and-billing list (first: `billing_error`), and the route states its `account` | That account, for every loop that uses it |
| `provider` | Everything else that is `restricted` | Every route of that provider on the device, as today |

For an `account` hold:

- **Held:** the loop that saw the refusal (as today), and any loop whose
  current route states the same account. They hold with `await_user` and a new
  reason, "account held: the provider refused it for a plan or billing reason",
  and send nothing.
- **Skipped:** routes that state that account, as fallback candidates, for
  switch-back, for scheduled probes and for a person's move, the same four
  places a restricted provider is skipped today. Nothing moves onto a refused
  account.
- **Keeps running:** loops on other accounts of the same provider, and on
  routes of that provider that state no account.
- **Stop and pause** still win on the next check.

On the fictional device **cedar**, the loop **Orchard · export** runs on the
account **north** and **Orchard · docs** on **south**, both of one provider.
The provider answers a turn on **north** with `billing_error`. Today both loops
hold. Under this rule **Orchard · export** holds, **north** is held, and
**Orchard · docs** carries on.

**A loop on the held account does not move itself** (question 2). Its other
routes may be healthy, but a refusal is not a limit, and AGENTS.md says a
refusal never causes a move to another route, model or account. Skipping a
held account as a target is different: that is declining to move onto it, not
moving because of it. A person who wants the loop elsewhere moves it
themselves, and that move is theirs.

**A person may narrow a provider-wide hold** (question 3). When the signal
could not be told apart, the record now names the account that was refused. A
person who has read the provider's message can replace the provider-wide hold
with a hold on that account alone. It is one reviewed step, refused from an
agent's session, a BB thread or a supervised session (a cooperative check, as
for `clear-restriction`). Looptender reads no message text to offer or decide
it. If the route stated no account, there is nothing to narrow to and the step
is not offered.

### The record

A new private file beside `provider-restrictions.json`, written the same way
(`0600`, under a lock, metadata only): the account's catalog ID, its provider,
when it was first seen, the loop, the cleaned evidence, and whether a signal or
a person set the scope. `provider-restrictions.json` gains nothing, so an
earlier release still reads it. After a rollback the earlier release ignores
the new file: account holds stop holding, and a loop that meets the refusal
again records the provider-wide hold as it does today. An unreadable file
holds every loop, as the provider file does.

## What a person sees and does

- **`looptender status`:** an `account:` line beside today's `provider:` line,
  naming the account by its shown name, since when, and the command that clears
  it. `status --json` gains `accountHold`. A provider-wide hold also names the
  account that was refused, when the route stated one.
- **Studio Accounts:** the account shows "Held: refused for a plan or billing
  reason", since when, the structured code, and how many loops it holds. A
  provider-wide hold is shown on the provider's group, which the page does not
  show today. Both get **Clear…**, and a provider-wide hold with a named
  account gets **Hold only this account…**. Each opens a review that lists the
  loops affected, and each is refused for a session no person opened.
- **Notices:** one notice per hold, not one per loop, saying which loops wait.
- **To clear:** fix the plan or billing with the provider, then clear the hold
  in Studio or with `looptender accounts clear-hold --account <id>`, then
  resume the held loops. `clear-restriction --provider` is unchanged.
- **Automatically:** nothing (question 6).

## Order of work

1. **Record the account (smallest first pull request).** A restriction record
   also keeps the route's stated account, and `status`, `status --json` and the
   hold report show it. No decision changes. Tests: the record round trip, and
   the existing provider-wide tests unchanged. Docs:
   [operations](../operations.md#a-restriction-holds-the-whole-provider),
   [accounts](../accounts.md), [diagnostics](../diagnostics.md).
2. **Scope by signal.** The pure scope function with table tests in
   `internal/decide`: every code in `config.DeclinedCode` against both scopes,
   a route with no stated account, mixed evidence, and `Decide` rows showing
   that an account hold never wakes, re-prompts, hands off or moves and that
   stop and pause win. In `internal/supervise`: a loop on another account of
   the same provider keeps running; a loop on the same account holds; the held
   account is skipped in the four places; a dry run writes nothing; an
   unreadable file holds. Each new test is shown failing first. The new record
   file, `accounts clear-hold`, and the `account:` status line. Docs: the three
   above, [accounts and provider terms](../accounts-and-provider-terms.md),
   [availability](../availability.md), [fleet](../fleet.md),
   [testing](../testing.md) (the records table), the roadmap's TOS1 item, and
   the capability note for `restricted`.
3. **A person narrows or clears in Studio.** The Accounts data, the two
   reviews, the notice. Docs: [Studio API](../studio-api.md), accounts.
4. **Capture and extend.** One real answer from an account whose plan does not
   include the product (question 8), kept as a fixture with its provenance.
   [How it could be captured](refusal-capture.md).
   The closed list grows only if a field tells the case apart; if none does,
   the page says so and question 3 remains the way.

Until step 2 is released the behaviour is today's: clear the provider-wide hold
by hand and resume.

## What this does not change

- No new move, handoff, retry or probe. No account, route or sign-in is
  created, changed or chosen by Looptender.
- No message text is read. The scope comes from the same cleaned evidence
  fields the record already keeps.
- A refusal (`refused`) and a policy block behave as today.
- The account router's own per-subscription restriction is separate and
  unchanged.
- AGENTS.md needs no change under the recommended answers. Answering question
  2 the other way would need one.

## As built

- **Where the refused account is kept.** Released versions refuse
  `provider-restrictions.json` when it holds a field they do not know, and an
  unreadable file holds every loop. So the account of a provider-wide
  restriction is kept in the new file, `account-holds.json`, tied to its
  restriction by the recorded time. The old file is byte-compatible.
- **Mixed signals stay provider-wide.** A turn that carries `billing_error`
  together with HTTP 403, another restriction code or a policy block holds the
  whole provider. The adapters kept only the first code of such a turn; they
  now keep the wider one.
- **An agent defined in configuration stays provider-wide.** Its codes are the
  person's own mapping, like a process adapter's mapped exit code.
- **A cleared hold is not set again by the old refusal.** The loop that was
  refused still shows that turn until the one try after `resume`. That turn
  does not record the hold a second time; a new refusal does.
- **A person's move is refused in both directions** while the current route's
  or the target's account is held, as it is for a restricted provider.
  `retarget` still works.
- **The account is the stated one.** With the account router on, or on a BB
  thread, the refused subscription can differ from it.
- **Narrowing is a terminal command first** (question 3):
  `accounts narrow-restriction --provider`, with `--account` to apply what the
  review showed. A pure function, `decide.NarrowRestriction`, decides whether it
  is offered. It is refused after `account_on_hold`, a policy block, or a second
  refused account, because each says the refusal may be about the person.
- **Studio reviews what it changes.** A review is bound to the exact record it
  showed. If that record changed before the person confirmed, nothing changes
  and Studio asks for a new review. While account switching is off, a held
  account is left out of the page's "next account"; while it is on, "next" stays
  the router's own answer.
- **One notice, only where it can be shared.** The first loop to report a hold
  names the other loops it covers that report to the same place, and each of
  those skips its own report once, within an hour.
  Only the `standard`, `text` and `telegram` formats carry the names, so on every
  other format each loop still reports for itself. Whenever it is not certain
  that the person was told, a loop reports: a duplicate is better than silence.
  [What is shared](../operations.md#one-notice-for-every-loop-a-hold-covers).
- **A restriction remembers wider refusals.** While a restriction stood, a later
  refusal's account and evidence were dropped. The record now keeps that another
  route was refused, and `account_on_hold` replaces less certain evidence.

## Signals by provider

Read on 30 December 2026. Nothing here is a captured refusal.

**Claude Code.**

- One code says "billing": `billing_error`, on BB threads and in the streamed
  assistant error. Claude Code sets it itself, from an HTTP 400 whose own code
  is `invalid_request_error` ([API routes](../api-routes.md)).
- In a headless result, Looptender reads `api_error_status` and not
  `api_error_type`. A result with only a 402 is `unknown` and holds nothing
  beyond its own loop.
- A 403 names no reason. `account_on_hold` is a real restriction.

**Codex.** No field tells a plan refusal apart.

- The source of 0.177.4 (`to_codex_protocol_error` in
  `codex-rs/protocol/src/error.rs`) reports `UsageNotIncluded`, a used-up quota
  and a usage limit as the same code, `usageLimitExceeded`. On a BB thread that
  arrives as a limit, so a Codex account whose plan does not include usage can
  look like one at its limit, and may be handed off as one. Looptender cannot
  see the difference without reading message text.
- `WorkspaceAccessDenied` and `AccessProgramNotEnabled` are reported as a failed
  connection with an HTTP status. A 403 there names no reason.
- `codex exec` prints a failure as a message, which is `unknown`.

**What follows.** No code joins the closed list. For a 403, a person narrows the
hold. A Codex plan refusal needs a code of its own from Codex; until then it
stays what it is. Reading `api_error_type` waits for the capture in question 8:
taking `billing_error` from it would turn an `unknown` error into a restriction,
which holds the whole provider on a route that states no account.
