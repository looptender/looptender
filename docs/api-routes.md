# API routes

An API route is a headless Claude Code route whose account is a metered key (a
provider's own API, or a gateway) or a local model server, instead of a plan
login. The [design](design/api-routes.md) has the reasons and the owner's
decisions; this page says what is built and how to add one.

Status: slice 1 in progress, in v0.6.0. A route can declare its billing
basis, Looptender checks the declaration against the route's account
directory wherever routes are resolved, and keys are kept out of Looptender's
files and out of the environment a Claude Code session inherits. A loop can
allow a metered route with daily spend ceilings, and uses it once a person has
approved it ([below](#allow-a-metered-route)). All of it is tested with
stand-ins only: nothing here has been verified with a real provider or a real
charge.

## Billing basis

Every route has one, set with `billing:` on the loop, on a fallback candidate,
or on a route in the [standard list](routes.md):

| `billing` | Meaning | Where it applies |
| --- | --- | --- |
| `subscription` (default) | A plan login with usage windows. Every existing route is this. | Every route. |
| `metered` | A provider's API or a gateway, billed per token or from prepaid credit. | A headless Claude Code route with its own account directory. Used only by a loop that [allows it with ceilings](#allow-a-metered-route) and that a person approved; otherwise refused as a loop's first route and left out of every order (`metered_not_allowed`). Never checked by a scheduled, timing or switch-back probe. |
| `local` | A model server on this machine, reached at a loopback address. | A headless Claude Code route with its own account directory. |

The default Claude Code login is never an API route: `metered` and `local` need
the route's own account directory (`claude.env.CLAUDE_CONFIG_DIR`, or
`account_dir` in the standard list).

## The key

The key never enters a Looptender file, log, argument, report or state. It
lives with the agent program, in the route's account directory:

- **A keychain helper (recommended).** The account directory's `settings.json`
  sets `apiKeyHelper` to a command you wrote that prints the key, for example
  `security find-generic-password -s example-gateway -w` on macOS. Claude Code
  runs it; Looptender never does.
- **The account directory's own settings.** `settings.json` can set
  `ANTHROPIC_AUTH_TOKEN` or `ANTHROPIC_API_KEY` in its `env` block. That keeps
  the key in a file on disk, outside Looptender; prefer the helper.

A key in the environment Looptender runs in is not used. A Claude Code session
Looptender starts does not inherit `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`
or the other variables that move billing ([configuration](configuration.md#claude)),
whatever the route's basis: a loop's turns, its lanes' turns, every check
(probe) of a Claude Code route, an owned schedule's Claude Code session and a
Studio Ask turn. `ANTHROPIC_BASE_URL` is passed on.

Looptender's own files never hold a key. Every `env` map in them (a loop's
agent, a defined agent, a probe, a fallback candidate, a route; lanes take
theirs from the loop, and owned schedules have none) refuses a key-shaped
name at load and in `validate`, naming the variable, never its value:
`ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `OPENAI_API_KEY`,
`CODEX_API_KEY`, `XAI_API_KEY`, `OPENROUTER_API_KEY`,
`CLAUDE_CODE_OAUTH_TOKEN`, `CURSOR_AUTH_TOKEN`, `AWS_SECRET_ACCESS_KEY`,
`AWS_SESSION_TOKEN`, `AWS_BEARER_TOKEN_BEDROCK`, and any name ending in
`_API_KEY`. Names are compared in upper case with surrounding spaces removed.
Any other name ending in `_TOKEN`, `_KEY` or `_SECRET` is not refused, because
such names are also used for things that are not credentials; `validate` and
`doctor` warn about it by name.

## In the accounts catalog

An account directory used as an API route can be recorded in the
[accounts catalog](accounts.md#select-an-existing-context) with its basis and
key source (`--billing metered --key-source keychain_helper`, or
`tool_store`). A route that names it with `account:` must declare the same
`billing`. The catalog records where the key is, never the key.

## How the account directory is read

Looptender reads the account directory's `settings.json` (a regular file, at
most 1 MiB) by names only: whether `apiKeyHelper` is set, which billing key
variables its `env` block sets (never their values), and `ANTHROPIC_BASE_URL`,
of which only the host is used (lower case, a trailing dot removed). For a
loopback base URL with no key or helper it also reads the account router's own
state (the record `router status` reads: `pointer-state.json` in the router's
private directory, which must be a regular file owned by you, readable only by
you and not a symbolic link) to see whether that address is the front the
router wrote into this `settings.json`. The
`_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL` marker the router also writes does
not count on its own. The route's own
`env` may set `ANTHROPIC_BASE_URL` instead; set in both places to different
values, it is refused.

| The account directory sets | It reads as |
| --- | --- |
| The loopback base URL the [account router](design/router.md) recorded as its front for this `settings.json`, with no key or helper | `subscription` |
| Any other base URL whose host is a loopback address, including the router's front when its state cannot be read (the reason says so) (`localhost`, `*.localhost`, `127.0.0.0/8`, `::1`) | `local` |
| A key or helper, and a base URL on any other host | `metered` |
| A key or helper, and no base URL (the provider's own API) | `metered` |
| A base URL and no key or helper | `subscription`: the signed-in login is sent to that endpoint |
| None of these, or no `settings.json` | `subscription` |

A declaration may always be stricter than what the directory reads as, never
looser. `metered` may be declared on any directory: a paid proxy on a
loopback address, or a Console login that the table reads as `subscription`.
`local` may be declared only where the directory reads as `local`, and
`subscription` only where it reads as `subscription`. So a key with a
non-loopback host is never `local` or `subscription`, and an endpoint on
another machine is never `local`: a server you host elsewhere is `metered`
if it bills (an hourly GPU does), and declared so. There is no list of
providers in Looptender: any host works, and a new API or gateway needs no
Looptender release.

Where it is checked: a fallback or standard route that disagrees is left out
of the loop's order with the reason `billing_mismatch` when the daemon or a
check loads the configuration, and `status` (`billingLeftOut` in JSON),
`doctor` and `validate` name it; `routes add` (from the command line or
Studio) and `fallbacks add` refuse it. A loop's own first route that
disagrees is not changed at load, so a loop that runs today keeps running:
`validate` fails, `doctor` warns, and `status` shows a `first route billing:`
line, with the same reason as `firstRouteBilling` in `status --json` and in
Studio's loop view. If the first route's directory reads as `metered`,
Looptender never probes it and work never switches back to it, whatever it
declares.

What it cannot see: a Console login stored by Claude Code itself (in the
macOS Keychain or `.credentials.json`), settings in a project folder
(`.claude/settings.json`) and managed settings are not read, so such a login
reads as `subscription`. Declare `metered` for it; the declaration counts.
When `settings.json` cannot be read (a permission error, invalid JSON, more
than 1 MiB, or not a regular file), a `subscription` route is kept and used
as before, with a warning in `validate` and `doctor`; a declared `metered` or
`local` route fails `validate`.

A Claude Code route that names no account directory uses the default login.
Loops and `validate` do not read its settings, and the route is used as
declared. `doctor` warns when they show a paid login
([diagnostics](diagnostics.md#the-default-claude-code-login)).

`doctor` also reads `permissions` in the same `settings.json`, to say whether a
headless route may [edit files](diagnostics.md#permission-to-edit-files)
and run looptender's commands (from v0.6.0). It prints no rule from the file and
nothing else uses it.

## Add an API route

1. **Make an account directory for it**, for example
   `/private/example/accounts/example-gateway`. Never use your default Claude
   Code login.
2. **Put the key where the agent program reads it**: store it in your keychain
   and write the helper command (above). Looptender never sees it.
3. **Write `settings.json` in that directory** with the endpoint the provider
   documents:

   ```json
   {
     "apiKeyHelper": "security find-generic-password -s example-gateway -w",
     "env": {
       "ANTHROPIC_BASE_URL": "https://gateway.example.com/api",
       "ANTHROPIC_API_KEY": ""
     }
   }
   ```

4. **Add the route** with its basis:

   ```yaml
   - id: example-gateway
     provider: claude-code
     model: example-model
     group: example-gateway
     enter: headless
     billing: metered
     account_dir: /private/example/accounts/example-gateway
   ```

   or `looptender routes add --id example-gateway --provider claude-code
   --model example-model --group example-gateway --enter headless
   --billing metered --account-dir /private/example/accounts/example-gateway`.
5. **Run `looptender validate`.** A route that left `billing` out is left out
   with `billing_mismatch` and the host it reads, for example `billing via
   gateway.example.com: declared billing subscription, but the account
   directory is metered`. A metered route no loop allows is left out with
   `metered_not_allowed`.
6. **[Set a hard spend cap with the provider](#set-a-provider-side-spend-cap)**
   (a per-key limit or a workspace limit). It is the real stop; Looptender's
   own ceilings are local estimates.
7. **Allow it in the loop**, as below.

A local model server is the same with `billing: local` and a loopback
`ANTHROPIC_BASE_URL`, and is used today; `validate` prints
`billing (example-local): local via localhost, matching its account
directory`.

## Set a provider-side spend cap

Set a hard spend cap directly with every metered provider (for example, a
per-key limit, a workspace budget cap, or a prepaid credit balance without
auto-recharge) before running a loop on a metered route.

Looptender's `loop.metered` daily ceilings and per-turn `--max-budget-usd`
flags are local estimates and **cannot stop a provider bill**:

- **Mid-turn spend:** Looptender checks ceilings before a turn starts and
  records reported spend after it ends. A single turn can cross
  `--max-budget-usd` before the CLI stops, and Looptender cannot cancel an
  in-flight bill at the provider.
- **Other loops, devices and tools:** ceilings are per loop on one device.
  Another loop, another device, or another tool sharing the same API key or
  billing account spends outside this loop's count.
- **Unpriced models and gateways:** when a gateway or custom model reports a
  guessed price or partial usage, the provider's invoice can exceed the local
  estimate.
- **Manual probes and local files:** `looptender fallbacks check --id` runs
  outside the daily ceilings, and an agent with write access to your files
  could alter local state. A cap enforced by the provider cannot be bypassed
  from the device.

### `doctor` advisory warning (`routes.metered_provider_cap`)

*From v0.6.0; fixture-tested only.* Whenever a loop configures one or
more `billing: metered` routes — on its primary route, in its fallback
candidates, or in the standard route list when `loop.routes: standard` is used
— `looptender doctor` emits one advisory check:

- **Check ID:** `routes.metered_provider_cap`
- **Status:** `warning` (never `error`, so valid metered configurations still
  exit `0`)
- **Content:** names only the count and route IDs of the configured metered
  routes (never API keys, environment variables or account directory paths) and
  reminds you to set a hard spend cap directly with each metered provider.
- **Zero noise without metered routes:** loops configured only with
  `subscription` or `local` routes do not emit `routes.metered_provider_cap`.

## Allow a metered route

A loop uses a metered route only when its own configuration allows it and a
person has approved that:

```yaml
loop:
  metered:
    daily_ceiling_usd: 10        # across all of this loop's metered routes
    allow:
      - route: example-gateway   # a route ID, or primary for the first route
        daily_ceiling_usd: 5
```

Both ceilings are required; there is no default. Then, from an ordinary
terminal:

```sh
looptender metered approve --dry-run   # what it would approve
looptender metered approve
looptender metered show                # today's estimated spend and any hold
```

- **Approval.** `metered approve` records the routes, their ceilings and their
  account directories for this loop in `metered-approvals.json` in your user
  configuration directory. Until then the loop's checks leave a metered
  fallback out, and a loop already on a metered route holds with
  `metered_not_approved`. Adding a route, raising a ceiling or changing the
  account directory needs a new approval; lowering a ceiling or removing a
  route does not, because the lower of the configured and approved amounts
  applies. `looptender metered withdraw` takes it back, from any session, and
  an approval that was being made at that moment is refused.
- **When the approvals cannot be read.** A damaged `metered-approvals.json`
  approves nothing: a loop on a metered route holds, a metered fallback is left
  out, and `approve` and `withdraw` fail and leave the file as it was. It holds
  the approvals of every loop on the device. Restore it from a copy, or move it
  away and approve each loop again, then resume a held loop.
- **What the approval does not cover.** It names the route ID, the ceilings and
  the account directory's path. It does not cover the route's model, or the
  endpoint and key helper in that directory's `settings.json`: changing those
  needs no new approval, so a dearer model or another provider spends under the
  same one. The ceilings still apply.
- **Who may approve.** `approve` and `clear` are refused from a BB thread, a
  supervised session, or a terminal below one. That is a cooperative check: an
  agent that can write your files could write the approval or the spend record
  itself. The provider's own cap is the stop an agent cannot change.
- **The cap on each turn.** Every turn on a metered route starts with
  `--max-budget-usd` set to what is left under the two ceilings, or to the
  loop's own `claude.max_budget_usd` if that is lower. A metered route whose
  `extra_args` carries `--max-budget-usd` is refused (`metered_own_budget`),
  because it would replace that cap. Claude Code documents that a turn can end
  slightly above the cap. A turn that reaches its cap never moves the loop; see
  [what happens then](operations.md#a-turn-stopped-by-its-spending-cap).
- **The record.** Looptender writes the turn to `spend.json` in the loop's
  state directory before it starts, and its estimated cost (`total_cost_usd`)
  after it ends. A turn that was started and cannot be read afterwards, for
  example after a crash, counts as unknown spend. The latest 5,000
  records are kept, and older ones for 14 days; one with unknown spend stays
  until it is cleared. A file that cannot be read holds the loop. Deleting the
  file makes the day's spend read as zero.
- **One turn's own cost.** Claude Code reports a resumed session's running
  total, not the last turn's cost, so Looptender records the difference from
  the total it saw before. That total is kept on disk beside the turn
  (`session-cost.json`), so a restart does not lose it. Looptender subtracts
  only for a Claude Code version the [device
  check](testing.md#the-real-claude-code-against-a-fake-endpoint) has passed on
  (2.1.337, 2.1.341, 2.1.346, 2.1.354, 2.1.355, 2.1.357 and 2.1.358), and only when the session is the same, the
  total did not go down and the token counts also add up as a running total.
  Otherwise it counts the whole amount reported, so a doubt counts too much
  rather than too little. After a turn with no cost, the next one's difference
  includes it. The first metered turn of a session that already has turns, or
  that an earlier Looptender ran, counts the whole total once. The loop's
  [usage ledger](operations.md#ledger-turn-cost) takes the same difference on
  every route, without the version list.
- **Another Claude Code version.** Looptender asks for the version
  (`claude --version`) before each metered turn that resumes a session. On a
  version not in that list, or one that cannot be read, every such turn counts
  the session's whole total again, marked "counted in full, version not
  checked", so the loop reaches its ceiling early and holds. Claude Code
  updates itself often, so expect this until the new version is checked: a
  Looptender release adds versions, and on macOS you can [check the installed
  one yourself](#check-the-installed-claude-code-yourself). Each turn's record says how its cost was
  taken (`costCounted`).
- **A guessed price.** Claude Code reports an amount even for a model it has no
  price for, such as a gateway's or a local model, and marks it as a guess.
  Looptender counts the amount against the ceilings, keeps the mark in
  `spend.json` (`priceBasis`) and says so wherever the spend is shown. An
  amount whose basis Claude Code does not report is marked "no price basis
  reported", never shown as a plain estimate. A guess
  that comes to $0.00 is marked as well. A stopped turn's cost arrives
  with the next turn's, and the two keep the mark if either was not priced from
  the list. The
  real bill can be higher, and the cap on each turn uses the same guess, so **on
  such a route the provider's own cap is the only real stop**. A setting per
  route that treats a guessed price as unknown spend, so the loop holds after
  each such turn, is a possible later addition; the mark in the record is what
  it would need.
- **No usage reported.** When a turn ends and the endpoint reported no tokens
  for it, Claude Code says $0.00. Looptender does not believe that: it records
  unknown spend and holds the loop, and the reason says "the endpoint reported
  no usage for this turn". **Looptender cannot cap a gateway that never reports
  usage**, so a loop there holds after every turn. A setting per route for a
  person who accepts such a gateway with only the provider's own cap is a
  possible later addition. **An error does not change that**: when a turn
  did work, reported no tokens and then ended in an error, such as a 429 or its
  turn limit, money was spent and the amount is unknown. The reason then says
  "the turn ended in an error after doing work, and the endpoint reported no
  usage for it". So a rate limit on a metered route can hold its metered routes
  for a person, not only until the limit resets. A request the provider
  rejected before any work, for example with a 402, counts as $0.00.
- **The first request alone crosses the turn's cap.** Claude Code then ends the
  turn with `error_max_budget_usd` and leaves the turn's own token counts
  (`usage`) at zero, but the session's cost and token counts (`total_cost_usd`
  and `modelUsage`) include the request. Looptender counts that cost by the same
  rules as any other turn's: all of it in a new session, the difference in a
  resumed one, and the whole total when the session's cost or tokens did not
  grow. The endpoint did report usage, so this is not unknown spend. If the
  session has no token counts either, the turn stays unknown and holds.
- **Usage reported for only part of a turn.** If an endpoint reports usage for
  some of a turn's requests and not for others, only the reported part counts,
  and nothing marks it: Looptender sees the turn's sum, not its requests. **The
  provider's own cap is the stop there.**
- **Unknown spend.** A turn with no spend reading holds the loop with
  `spend_unknown`: no turn starts on any of its metered routes, not only the
  one that turn ran on, and the hold does not end with the day. Check what the
  turn cost with the provider, then run `looptender metered show` for the
  turn's ID, `looptender metered clear --turn ID`, and resume the loop. A
  cleared turn counts as $0.00, so lower the ceiling first if it was
  expensive. `clear` refuses a turn that is still running; for one that has
  ended in the meantime it reads the cost first.
- **`spend_clock_behind`.** A spend record is dated ahead of the device's
  clock. There is no tolerance, so a correction of a few seconds can cause it.
  Check the clock first. If it was wrong and is now right, `metered show`
  lists the turns dated ahead, and `metered clear --turn ID` moves one to now:
  its cost then counts today, and earlier records are kept. Do not do that
  while the clock is behind, because the cost would count on the wrong day.
- **Out of money.** An HTTP 402 holds the loop and never moves it. After a
  person adds credit and resumes, the loop tries again once, and holds again if
  the provider still reports 402.
- **Out of credit, reported as HTTP 400.** An Anthropic account without credit
  can be answered with a 400 whose `error.type` is `invalid_request_error`, the
  same as any malformed request. Only the message's wording differs, and
  Looptender never decides from wording. So it shows as an `unknown` error: the
  loop re-prompts up to `errors.max_reprompts` times (3 by default), then holds
  for a person with "error persisted after re-prompts". It never moves to
  another route. If a metered route holds this way, check the credit with the
  provider, add some, then resume.
- **A held move.** When the only available routes are metered and held, the
  loop waits for a person instead of moving, even if the limit it met resets
  first.
- **No probes, no return.** A metered route is never probed, not even just
  before a move to it: it counts as available until a turn on it fails, and
  then is passed over for the probe `ttl`. Switch-back never moves a loop to a
  metered route; a person moves it there.
- **A manual check.** `looptender fallbacks check` leaves metered routes out.
  With `--id` a person may check one; that turn spends money, has no cap from
  Looptender and is not counted against the ceilings.
- **Lanes.** A lane is refused on a metered route, because its spend would not
  count against the loop's ceilings.

### Check the installed Claude Code yourself

From v0.6.0, macOS only: the check depends on the macOS sandbox. On Linux and
Windows the command refuses, and unlisted versions keep counting in full.

```sh
looptender metered check-version                    # run the check, then ask to record a pass
looptender metered check-version --list             # the release's versions and this device's
looptender metered check-version --remove 2.1.350   # forget a pass recorded on this device
```

It checks the `claude` on your terminal's `PATH` against a fake endpoint on
this device, with a fictional key and scratch home, account and state folders.
The sandbox refuses every other connection, and that refusal is tested before
Claude Code starts. No provider is reached and nothing is spent. The scratch
folders, with the sessions in them, are deleted before you are asked anything.
If the command is killed outright (`SIGKILL`), a `looptender-claude-check-`
folder can stay in your temporary folder; it holds nothing of yours.

- **A pass** is recorded only when you confirm. From then on, resumed turns on
  that exact program (its version and SHA-256) count only their own cost on this
  device, marked "counted by this device's own version check"; one on a version
  the release lists is not marked. A device's check runs fewer cases than a
  release's. If it is wrong, turns can count too little and a loop can spend past
  its ceiling, up to the provider's own cap.
- **A failure** is recorded without asking. That program then counts in full on
  this device, even if a release lists its version, marked "counted in full,
  version failed the check on this device". Only a later check that passes
  clears it; `--remove` does not. `metered show` and `--list` keep naming it.
  `doctor` names it only [while the program may still be here](#when-doctor-stops-naming-a-failure).
- **A check that cannot finish** changes nothing. That includes a turn that
  never asks the fake endpoint, or that ends in an error the endpoint did not
  send: the sandbox may have caused it, so it says nothing about the version. Neither does one whose program
  is a script or a launcher, or changed while it was being checked.
- **The record** is `claude-versions.json` in your user configuration directory:
  version, SHA-256, date, Looptender version, the check's revision, the result
  and the case that failed. It has no key, path or output, and Looptender never
  copies it to another device. If it cannot be read, every version counts in
  full, and `metered show` and `doctor` name the file. Removing the file also
  removes any failure in it, so check again afterwards. No file is the normal
  case.
- **Who may run it.** Running and removing are refused from a BB thread, a
  supervised session or a terminal below one; `--list` is not. That is a
  cooperative check: an agent that can write your files could write the record.
- **What stays open.** Claude Code can update itself between Looptender's look
  at the program and the turn's start.

#### When doctor stops naming a failure

From v0.6.0. A failure stays in the record after its program is uninstalled or
updated. For a loop with a metered route, `doctor` looks for the Claude Code
programs that this loop, every registered loop, their routes (disabled ones
too) and the listed accounts use, and for the `claude` on its own `PATH`. It
compares their SHA-256 with the failures:

- **One matches:** `doctor` warns, as before.
- **All were read and none matches:** `doctor` leaves the warning out. The
  record is unchanged, so the warning returns if that program does.
- **Any could not be read, or a search could not finish:** `doctor` warns and
  says it could not be checked. That covers a program a loop or an account
  names that is missing, a script (its hash would not identify what it runs), a
  `PATH` folder that cannot be searched, and a loop's configuration, the
  registry, the account list or a service record that cannot be read.

This changes only what `doctor` lists, not how a turn is counted or whether
one may start. What it can miss:

- **A failed copy that is installed but not used** by any of these, and not
  first on `PATH`. `metered show` and `--list` still name it.
- **Another `PATH`.** When a loop names its program without a folder, `doctor`
  uses the route's own `PATH`, then the one in the loop's service record, then
  its own. A supervisor started by hand from a terminal with another `PATH` can
  use a program `doctor` did not look at.

### Where the spend is shown

- **`status`** has a `billing:` line with each route's basis when any route is
  metered or local, and a `metered:` line with the UTC day's estimated spend
  against the loop's ceiling. Under it, one line per metered route has its own
  spend and ceiling, why no turn starts if one is held, and the turns a person
  has to answer. `looptender metered show` has the same lines.
- **`status --json` and each loop in the [Studio API](studio-api.md)** have the
  same as `routeBilling` (every route, subscription ones included) and
  `metered`.
- **What is not known is never shown as an amount.** If the spend record cannot
  be read, the text says so, and the JSON sets `spendUnreadable` and has no
  `estimatedSpentUsd` at all. While a turn's cost is unknown, still running or
  cleared without its cost, the amount reads "at least", with the number of
  such turns beside it (`turnsUnknown`, `turnsRunning`, `turnsCleared`).
- **What is uncertain is marked**, on the day's amounts, in the reason of a
  `spend_ceiling` hold, on a single turn's line and in what `metered clear`
  says: "priced by guess (may be under the real bill)" (`turnsPriceGuessed`),
  "with no price basis reported" (`turnsPriceNotReported`), "counted in full,
  version not checked" (`turnsVersionNotChecked`) and "counted in full, running
  total not confirmed" (`turnsTotalNotConfirmed`). "Counted in full, version
  failed the check on this device" is in the JSON count of
  `turnsVersionNotChecked`, and "counted by this device's own version check" is
  only in the text for now; a turn listed on its own has them as `costCounted`
  `full_version_failed_on_device` and `difference_checked_on_device`. The first two make the amount
  read "at least", unless a turn was counted in full, because the amount may
  then also be too high. A turn listed on its own has the same as `priceBasis`
  and `costCounted`.
- **Every turn ID shown is one `metered clear` takes.** A running turn has none
  yet, and neither has an ended turn that the next check has still to record. A
  turn lost earlier on the same route keeps its ID and its hold while another
  turn runs, and can be cleared meanwhile.
- **In a loop's detail in Studio (from v0.6.0),** a **Billing** list shows each
  route's basis and, for a metered route, the day's estimated spend against its
  limit and why it is held. A loop with subscription routes only has no list,
  and Studio says "Unknown" when the basis was not sent.
- **Names in the Studio API.** It leaves out route names, hosts and the full reason
  unless identifiers are on; each entry then has its place in the order
  (`position`, 0 for the first route) and the reason's code (`holdCode`, or the code alone in
  `billingLeftOut` and `firstRouteBilling`). A loop held over spend or a missing
  approval says so in Studio, with what to do.
- **`doctor`** emits one advisory `routes.metered_provider_cap` warning
  whenever a loop configures one or more metered routes (primary, fallbacks, or
  standard routes when `loop.routes: standard` is used), reports each metered
  route, warns when one is held, and repeats that the provider's own cap is the
  real stop. A route is never `ok` while a turn's cost is unknown.

All of them only read. A turn that has ended is counted from its own output,
even before the next check records it. The amounts are estimates.

The ceilings are per loop. Two loops allowed the same key can each spend their
own ceiling; there is no device-wide budget yet. An older Looptender refuses a
configuration that has `loop.metered`, so remove it, and move the loop off a
metered route, before going back to one.

## Endpoints providers document for Claude Code

What each provider's own documentation says, with how far Looptender has
checked it. "Fixture-tested" means the basis `validate` derives for a URL of
that shape is tested with fictional hosts; it says nothing about the
provider's service. No row is verified live.

| Provider | `ANTHROPIC_BASE_URL` documented | Key documented in | Basis | Documented by the provider | Fixture-tested | Verified live | Source |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Anthropic API | none (the default) | `ANTHROPIC_API_KEY`, or `apiKeyHelper` | `metered` | yes, read 2026-12-14 | yes | none yet | [authentication](https://code.claude.com/docs/en/authentication) |
| OpenRouter | `https://openrouter.ai/api` | `ANTHROPIC_AUTH_TOKEN`, with `ANTHROPIC_API_KEY=""`; or `apiKeyHelper` without `ANTHROPIC_AUTH_TOKEN` | `metered` | yes, read 2026-12-14 | yes | none yet | [OpenRouter: Claude Code](https://openrouter.ai/docs/guides/guides/claude-code-integration) |
| DeepSeek | `https://api.deepseek.com/anthropic` | `ANTHROPIC_AUTH_TOKEN` on its Claude Code page; its API guide accepts either header and names `ANTHROPIC_API_KEY` only in its SDK example | `metered` | yes, read 2026-12-14 | yes | none yet | [DeepSeek: Claude Code](https://api-docs.deepseek.com/quick_start/agent_integrations/claude_code/), [Anthropic API guide](https://api-docs.deepseek.com/guides/anthropic_api) |
| Ollama | `http://localhost:11434` | `ANTHROPIC_AUTH_TOKEN=ollama`, `ANTHROPIC_API_KEY=""` | `local` | yes, read 2026-12-14 | yes | none yet | [Ollama: Claude Code](https://docs.ollama.com/integrations/claude-code) |
| LM Studio | `http://localhost:1234` | its Claude Code page sets `ANTHROPIC_AUTH_TOKEN=lmstudio`; a real token only when Require Authentication is on | `local` | yes, read 2026-12-14 | yes | none yet | [LM Studio: Claude Code](https://lmstudio.ai/docs/integrations/claude-code), [Anthropic compatibility](https://lmstudio.ai/docs/developer/anthropic-compat) |
| vLLM | `http://localhost:8000` in its example | `ANTHROPIC_AUTH_TOKEN` is required and may be any value; `ANTHROPIC_API_KEY` any value | `local` on loopback, otherwise `metered` | yes, read 2026-12-14 | yes | none yet | [vLLM: Claude Code](https://docs.vllm.ai/en/latest/serving/integrations/claude_code/) |

Notes from the same pages, not checked by Looptender:

- OpenRouter warns that Claude Code through it "is only guaranteed to work with
  the Anthropic first-party provider".
- DeepSeek maps model names that start with `claude` to its own models
  (`claude-opus…` to `deepseek-v4-pro`, others to `deepseek-flash`), returns
  `400` for a model name that does not start with `claude`, ignores several
  request fields, and documents `402` for an exhausted balance on its
  [error codes](https://api-docs.deepseek.com/quick_start/error_codes) page.
  Looptender treats a `400` as `unknown`, which never moves work by itself.
- Ollama also documents its cloud at `https://ollama.com` with
  `ANTHROPIC_AUTH_TOKEN="$OLLAMA_API_KEY"`; that host is not loopback, so a
  route using it is `metered`.
- Claude Code ranks `ANTHROPIC_AUTH_TOKEN`, then `ANTHROPIC_API_KEY`, above
  `apiKeyHelper` ([authentication](https://code.claude.com/docs/en/authentication)),
  which is why the example sets `ANTHROPIC_API_KEY` to empty and why
  Looptender removes both from the inherited environment.
- Whether `apiKeyHelper` reaches a gateway the way its documented variable
  does is not verified for any row; OpenRouter documents it, the others do
  not.
- Cloudflare AI Gateway has an Anthropic endpoint but documents no Claude Code
  setting for its gateway header; it is not listed.

## Spend rules in the decision engine

The rules every check applies to a metered route are in the decision engine
(`internal/decide`, `spend.go`) with table tests.

- **Allowance.** A loop allows metered routes by id, each with a daily ceiling
  in US dollars, and has its own daily ceiling across all of them. A route not
  listed is `metered_not_allowed`; an allowance without both ceilings (zero,
  negative, infinite or not a number) is `metered_no_ceiling`.
- **Spend per day.** Turns are summed per route and for the loop over one UTC
  day, from each turn's reported cost (Claude Code's `total_cost_usd`, its own
  estimate at list price). The day is the later of the device clock and the
  latest spend record, and records dated in the future are kept, so turning the
  clock back never grants a fresh day. A turn that ends with no reading, or
  with a negative, infinite or invalid one, leaves that route's spend unknown
  until a person clears it, whatever the day, and a sum too large to read does
  so for that day.
- **Clearing unknown spend.** A person's clearing names the one turn it
  answers, by that turn's record, on the same route. It clears that turn only:
  it never clears a later turn, wherever it falls in time, and the result does
  not depend on the order the records are read in.
- **Before a turn on a metered route.** A device clock that reads earlier than
  the latest spend record holds with `spend_clock_behind`. Unknown spend on
  any metered route of the loop holds with `spend_unknown`, because the loop's
  ceiling covers them all. A route or a loop with less than $0.01 left
  under its ceiling holds with `spend_ceiling`, naming the route, the estimated
  amount (rounded up to the cent), the ceiling and the UTC day. Otherwise the
  smaller of the two remainders, rounded down to the cent, is what a turn may
  spend (`--max-budget-usd`). The hold applies to
  every wake, observed-session wakes included, every nudge and every
  re-prompt; stop and pause still win, and a move away from the route is not a
  turn on it.
- **Moving onto a metered route.** The same rules gate the destination of a
  handoff, a quota switch or a switch-back, whether or not the move creates a
  new BB thread: no move onto a metered route the loop does not allow, that is
  at its ceiling, or whose spend is unknown. A held handoff waits for a person;
  a held switch-back leaves the loop on its current route.
- **`spend` class.** A `402` on a metered or local route is `spend`: the loop
  holds for a person and never hands off. `spend` cannot be listed in
  `errors.failover_on`. A `402` on a subscription route keeps its class as read
  today. A refusal or restriction is never `spend`, and `refused`,
  `restricted`, `unknown` and `spend` never move work, even when an allowed
  metered or local route is available.

## What is not built yet

A device-wide budget, and prices a person enters for a model Claude Code has
none for. `billingLeftOut` and `firstRouteBilling` are in `status --json` and the
panel's own report, not in the Studio API yet.

## What the real Claude Code reports

Checked on macOS with Claude Code 2.1.337, 2.1.341, 2.1.346, 2.1.354, 2.1.355,
2.1.357 and 2.1.358 against a local fake endpoint and a
fictional key, under a sandbox that refuses every connection but the one to
that endpoint. No provider was reached and nothing was spent, so each row is
still to be confirmed by a paid run. How to repeat it is in
[testing](testing.md#the-real-claude-code-against-a-fake-endpoint).

| Case | What Claude Code does |
| --- | --- |
| Three equal turns in one resumed session | `total_cost_usd` reads 0.21, 0.42, 0.63: the session's running total |
| The turn after one on a model without a known price | The earlier model is still listed, without a `costBasis` |
| An endpoint that reports no tokens | Reports a cost of 0 for an unpriced model, with `costBasis` `unknown` |
| `--max-budget-usd` on a resumed session | Applies to the turn alone. It stops after the request that crosses it (0.42 spent on a cap of 0.30), with `error_max_budget_usd` |
| `--max-budget-usd` crossed by the turn's first request | Ends with `error_max_budget_usd` and `usage` all zero; `total_cost_usd` and `modelUsage` include the request (`TestDeviceTheFirstRequestAloneCrossesTheCap`, passed on 2.1.341, 2.1.346, 2.1.353, 2.1.354 and 2.1.355, 2026-12-24) |
| A model without a known price, through a gateway or a local endpoint | Reports an amount, with `costBasis` `unknown` for that model |
| HTTP 402 | Stops at once; `api_error_status` 402, cost 0 |
| HTTP 400 for an account without credit | `api_error_status` 400, `api_error_type` `invalid_request_error`, cost 0: the same as any other 400 except for the text (2.1.341, 2.1.346 and 2.1.354 only, 2026-12-24, run by hand: not a `TestDevice` case) |
| HTTP 401 or 403 | Retries for about four minutes, even when told not to, then reports the status |
| HTTP 429 or 529 | Retries for about three minutes, or not at all when the endpoint sends `x-should-retry: false`, then reports the status |
| A refusal | Tries once more, then reports `stop_reason` `refusal`; both tries cost |

2.1.341, 2.1.346 and 2.1.354 pass the body's `error.type` on as `api_error_type`, which
Looptender does not read. With `--output-format stream-json`, which Looptender's
turns do not use, Claude Code also labels the 400 for no credit `billing_error`;
the endpoint sent no such code, so that is Claude Code's own reading of the
message. Claude Code also tried to send its own
telemetry to `api.anthropic.com` although the endpoint was another host; the
sandbox refused it. Its settings decide that, not Looptender.
