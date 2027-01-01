# Accounts, plans and provider terms

**Reviewed: 2026-12-19.** This page is the project's operational reading of how
Looptender interacts with provider tools, accounts and plans. **It is not legal
advice.** Provider terms, plan rules and CLI behavior change between releases;
check the terms that apply to your own accounts and plans before configuring
multi-account routes or subscription switching. This page is reviewed at each
release.

**Release boundary:** the latest release is
[v0.6.0](releases/v0.6.0.md). Several safeguards described below (provider-wide
restriction holds, expanded Claude Code account categories, second-account
confirmation and metered API routes) are **new in v0.6.0** and
fixture-tested only. See [Availability](availability.md) and the
[status summary](#release-status-and-open-items) below.

## Core promises

Looptender is a local operations layer that supervises coding-agent sessions on
your device. Its boundaries around accounts and providers are fixed:

- **Unmodified provider CLIs, run as you.** Looptender runs the provider's own
  unmodified command-line tool (such as Claude Code, Codex, Grok Build or
  Antigravity) on your device, using only the routes, accounts and devices you
  configured.
- **No account creation, silent sign-in or credential copying.** Looptender
  never discovers and adopts new accounts, creates accounts, signs in on its
  own, copies credentials between accounts or stores, or disguises or rotates
  identities to avoid a provider's limits or enforcement. `looptender accounts
  connect` starts the provider's own official sign-in only when a person runs
  it, and the person completes sign-in in their browser.
- **No weakening of permission or safety settings.** Looptender never alters an
  agent's permission or safety settings beyond what you configured, and adds
  nothing to a prompt meant to change what an agent is willing to do or to get
  around a provider's safeguards.
- **Structured signals only.** Supervision classifies limits and errors only
  from structured sources (exit codes, JSON fields, HTTP status and provider
  status commands), never by reading transcript text. An unclassified error
  stays `unknown`, and `unknown` never triggers failover unless a person says that error was a limit.

## Credentials and the account router boundary

The exact code and test evidence for every statement below is in
[the router boundary](design/router.md#the-boundary-with-its-evidence).

- **Credentials stay with the provider's tool.** Outside the two read-only cases
  below, Looptender never reads a stored login. For metered or local
  [API routes](api-routes.md) (from v0.6.0), keys live with the agent program
  (for example through `apiKeyHelper` in the route's account directory) and
  never enter Looptender's files, logs, arguments or reports.
- **Account router (opt-in, off by default).** When a person turns on
  subscription switching (`looptender router on` or the Studio switch), the
  account router reads a connected subscription's access token, expiry and
  account ID read-only from the official tool's own store, keeps them **in
  memory only**, drops refresh tokens while reading, and attaches a borrowed
  token only on allow-listed provider message paths. It never refreshes, stores
  or copies a credential.
- **Studio expiry check.** Studio's Accounts page may read a Codex `auth.json`
  (and, off macOS, Claude Code's `.credentials.json`) solely to decode whether
  the login file is present or expired; it keeps, logs or sends nothing from the
  file. On Windows it reads no login file.
- **Model requests over Looptender's own connection.** Looptender sends a model
  request over its own connection **only** when the opt-in account router's
  front forwards a pointed session's request to that provider's fixed upstream
  host on allow-listed paths. No other part of Looptender sits in the request
  path or forwards model requests. When the router is off, absent or slow,
  pointed sessions continue on their own login.

## Refusals and restrictions are never usage limits

A refusal, a policy block or an account restriction is never treated as a usage
limit and never causes a loop to move to another model, account or conversation.
Neither `refused` nor `restricted` can be listed in `errors.failover_on`.

### Declined turns (`refused`)

*Released in v0.4.0 / v0.5.0; fixture-tested only.* Structured refusals (Claude
Code's `stop_reason: refusal`, BB's `policy` error category, and Codex's
`cyberPolicy` and `misalignmentPolicyViolation` codes) never trigger a handoff.
Because refusals are often false flags, Looptender sends the loop's ordinary
continue prompt in the same session with growing spacing (1, 2, 5, then 10
minutes), sends streak reports, and holds with a question for a person after
`refusal.ask_after` refusals in a row (default 10). From a refused turn until a
turn on the same route finishes without a refusal, no error moves the work: even
a usage limit is waited out in place so declined work is not moved to another
account. See [a refused or restricted turn](operations.md#a-refused-or-restricted-turn).

### Account restrictions (`restricted` and `auth`)

*Base P8 signals released in v0.4.0 / v0.5.0; expanded Claude Code categories in
v0.6.0 (`#1281`, TOS2), fixture-tested only.* An account or
permission denial holds the loop immediately for a person (`await_user`,
question kind `restricted`) with no handoff and no automatic retry.

- **Signals classified as `restricted`:** HTTP `403`, `permission_denied`,
  `permission_error`, `forbidden`, and — from v0.6.0 (`#1281`) — Claude
  Code's documented categories `account_on_hold`, `oauth_org_not_allowed` and
  `billing_error`.
- **Authentication failure (`#1281`, from v0.6.0):** Claude Code's
  `authentication_failed` classifies as `auth` and outranks `rate_limit` when
  paired with HTTP `429` or a rate-limit code in the same event, so it holds for
  a person rather than failing over.
- **Precedence:** `restricted` outranks `refused` and every other class when
  multiple signals appear on one event. A person's `looptender resume` requests
  at most one more try on the same route.

### Provider-wide restriction holds

*From v0.6.0 (`#1299`, TOS1); fixture-tested only.* An account restriction
is about the person, not a single login. When any non-dry-run check observes
`restricted` on a route with a known canonical provider (`claude-code`, `codex`,
`antigravity`, `cursor`), Looptender atomically records that canonical provider
in `provider-restrictions.json` (`0600`, metadata-only, in the accounts
directory alongside `accounts.json`):

- **Every route on that provider holds:** on their next check, other loops on
  the same canonical provider (even on a different login) hold for a person
  (`await_user`) without waking, re-prompting, retrying or handing off.
- **Other providers stay isolated:** loops on other providers keep running, and
  fallback selection, switch-back, scheduled probes and person moves skip any
  route on a restricted provider.
- **Controls and fail-closed safety:** `stop` and `pause` still win on the next
  check. Dry runs never write `provider-restrictions.json`, and a corrupt or
  unreadable file fails closed (`await_user`) rather than clearing holds.
- **Person-only clear:** after resolving the restriction with the provider, a
  person clears it from an ordinary terminal outside BB and supervised sessions
  with:

  ```sh
  looptender accounts clear-restriction --provider claude-code
  ```

  Then resume held loops with `looptender resume`. In v0.6.0 the first clear does
  not last, because resuming the refused loop records the same refused turn
  again. From v0.7.0 it does not; a new refused turn is recorded and holds the
  provider. See
  [a restriction holds the whole provider](operations.md#a-restriction-holds-the-whole-provider)
  and [private storage and caller boundaries](accounts.md#private-storage-and-caller-boundaries).

### Account holds for a plan or billing refusal

*From v0.7.0; fixture-tested only.* A refusal whose structured code is
`billing_error` is about one account's billing, not about the person. When the
refused route states its `account` and nothing on the turn names a wider
restriction, only that account is held: every loop on it holds for a person,
and other loops skip its routes. Loops on the provider's other accounts carry
on. It is still a restriction, never a usage limit: the held loops do not move
to another account by themselves. Every other restriction holds the whole
provider, as above. A person clears it from an ordinary terminal with
`looptender accounts clear-hold --account <id>`, then resumes the held loops.
See [a plan or billing refusal holds one account](operations.md#a-plan-or-billing-refusal-holds-one-account).

When the signal cannot tell a plan refusal from a restriction on the person, the
whole provider is held. A person who has read the provider's message can then
[hold only the refused account](operations.md#holding-only-the-refused-account)
with `looptender accounts narrow-restriction`. It is refused after
`account_on_hold`, a policy block or a second refused account, and is not a way
around a restriction on the person.

In the opt-in account router, a structured `403` restriction on a subscription
is also saved in `router.json` across restarts so that subscription is not lent
and its own sessions are not moved, until a person lifts it from an ordinary
terminal with `looptender router retry --account <label> --lift-restriction`
([router boundary](design/router.md#the-boundary-with-its-evidence)).

## Accounts, plans and multi-account routes

Not all multi-route configurations carry the same terms risk:

- **Cross-provider routes, or a subscription paired with metered API / usage
  credits:** Moving work from one provider to another (for example, a Claude
  Code subscription to a Codex route), or from a subscription to the same
  provider's metered API key or prepaid usage credits (`billing: metered` in
  [API routes](api-routes.md), from v0.6.0), follows the paths providers
  themselves describe. When using a metered route, set a spend cap with the
  provider in addition to Looptender's local daily ceilings, because Looptender
  cannot stop a provider bill.
- **Multiple consumer subscriptions of the same provider:** Using two or more
  consumer subscriptions of the same provider — whether across separate account
  directories, a default login plus an explicit directory, or through the opt-in
  account router — may conflict with that provider's terms. A provider may treat
  multi-account rotation or mid-conversation login changes as unusual and
  restrict an account, which Looptender cannot undo. Whether a plan's terms
  allow this is your decision for each subscription you add.

### Second-account confirmation and `doctor` notice

*From v0.6.0 (`#1287`, TOS5); fixture-tested only.* So that a multi-account
same-provider setup is never configured silently:

- When `looptender init`, `looptender fallbacks add` or `looptender routes add`
  would leave a loop or the standard route list with two or more distinct
  subscription accounts of the same provider, the command asks once
  interactively for explicit confirmation before writing. Non-interactive runs
  (`--non-interactive` or `routes add --yes`) refuse unless
  `--confirm-second-account` is passed.
- Adding another provider, another model on the same account, or a `metered` or
  `local` route does not prompt.
- `looptender doctor` emits one advisory `routes.second_account` warning when a
  loop or the standard route list configures two or more subscription accounts
  of the same provider, without failing valid configurations. See
  [several accounts of one provider](accounts.md#several-accounts-of-one-provider).

### Account router opt-in and notice

*Released in v0.5.0.* The account router is off by default. `looptender router
on`, `looptender router account add` and Studio's subscription-switching dialog
state plainly that using several subscriptions through one router and moving one
conversation between them may be governed by your plan's terms and carries the
risk of account restriction. Turning subscription switching on is also the
person's opt-in to spreading new conversations across that provider's
subscriptions in the router's set when the first subscription is near its soft
threshold or its usage reading is old
([router rules](design/router.md#the-rule-everything-else-follows)).

## Release status and open items

Items below distinguish what shipped in **v0.5.0**, what shipped in
**v0.6.0**, and what remains **open** pending owner
decisions or release review. See the [Provider terms roadmap](roadmap.md#provider-terms)
for full tracking.

| Area | Status on `main` | Verification and open gaps |
| --- | --- | --- |
| Core refusal and restriction holds (P8) | Released in v0.4.0 / v0.5.0 | Fixture-tested only; live provider captures and panel question answering remain open. |
| Account router boundary and plan-terms notice | Released in v0.5.0 | Stand-ins plus two dated live Codex checks on test directories; live BB Claude switching at a natural limit remains open. |
| Provider-wide restriction holds (`provider-restrictions.json`, `accounts clear-restriction`) (TOS1, `#1299`) | From v0.6.0 | Fixture-tested only; live provider verification remains open. |
| Account holds for a plan or billing refusal (`account-holds.json`, `accounts clear-hold`, `accounts narrow-restriction`) | From v0.7.0 | Fixture-tested only; no provider's real answer captured. Studio lists these holds, and a person can narrow or clear them there. |
| Claude Code account categories (`account_on_hold`, `oauth_org_not_allowed`, `billing_error`, `authentication_failed`) (TOS2, `#1281`) | From v0.6.0 | Fixture-tested only; live provider verification remains open. |
| Second-account confirmation (`init`, `fallbacks add`, `routes add`) and `doctor` `routes.second_account` warning (TOS5, `#1287`) | From v0.6.0 | Fixture-tested only; installed and live walkthrough remains open. |
| Subscription + same-provider metered API / credits as standard second route (TOS4) | Partial foundation in v0.6.0's [API routes](api-routes.md) | Stand-ins and local fake endpoint only; no real charge verified; full recommendation ships with P7. |
| Same-provider consumer handoff opt-in per pair in supervisor (TOS3) | Open (owner decision) | For the account router, turning it on is the opt-in for its set (decided 2026-12-12); supervisor candidate handoff remains open. |
| Limits on moving before the limit (P2) and spreading lanes across allowances (P4) outside the router (TOS6) | Open (owner decision) | Router spreading is covered by turning the router on; P2 and P4 outside the router remain open. |
| Terms review before Grok Build (formerly Cursor) and Antigravity tracks release (TOS7) | Open (owner decision and review) | Terms are less clear than their CLI docs; whether those tracks continue and release is an owner decision. |
| This page (TOS8) | From v0.6.0, reviewed 2026-12-19 | Reviewed at each release; not legal advice. |
