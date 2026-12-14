# API routes

An API route is a headless Claude Code route whose account is a metered key (a
provider's own API, or a gateway) or a local model server, instead of a plan
login. The [design](design/api-routes.md) has the reasons and the owner's
decisions; this page says what is built and how to add one.

Status: the first part of slice 1, unreleased. A route can declare its billing
basis, Looptender checks the declaration against the route's account
directory wherever routes are resolved, and keys are kept out of Looptender's
files and out of the environment a Claude Code session inherits. A loop
cannot yet allow a metered route or set spend ceilings, so no metered route is
used at all: a loop whose own first route is metered is refused at load, and
a metered fallback or standard route is left out of every order. Nothing here
has been verified with a real provider.

## Billing basis

Every route has one, set with `billing:` on the loop, on a fallback candidate,
or on a route in the [standard list](routes.md):

| `billing` | Meaning | Where it applies |
| --- | --- | --- |
| `subscription` (default) | A plan login with usage windows. Every existing route is this. | Every route. |
| `metered` | A provider's API or a gateway, billed per token or from prepaid credit. | A headless Claude Code route with its own account directory. Refused as a loop's first route and left out of every order (`metered_not_allowed`) until a loop can allow it with ceilings. Never checked by a scheduled, timing or switch-back probe. |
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
5. **Run `looptender validate`.** In this version a metered route is left out
   with `metered_not_allowed`, so the route is recorded but not yet used; a
   route that left `billing` out is left out with `billing_mismatch` and the
   host it reads, for example `billing via gateway.example.com: declared
   billing subscription, but the account directory is metered`.
6. **Set a cap with the provider** (a per-key limit or a workspace limit). It is
   the real stop; Looptender's own ceilings come in a later part of this slice.

A local model server is the same with `billing: local` and a loopback
`ANTHROPIC_BASE_URL`, and is used today; `validate` prints
`billing (example-local): local via localhost, matching its account
directory`.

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
  Looptender treats a `400` as `unknown`, which never moves work.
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

The rules a metered route will follow are in the decision engine
(`internal/decide`, `spend.go`) with table tests. Nothing calls them yet: no
configuration sets an allowance, so every metered route is still left out.

- **Allowance.** A loop allows metered routes by id, each with a daily ceiling
  in US dollars, and has its own daily ceiling across all of them. A route not
  listed is `metered_not_allowed`; an allowance without both ceilings (zero,
  negative, infinite or not a number) is `metered_no_ceiling`.
- **Spend per day.** Turns are summed per route and for the loop over one UTC
  day, from each turn's reported cost (Claude Code's `total_cost_usd`, its own
  estimate at list price). The day is the later of the device clock and the
  latest spend record, and records dated in the future are kept, so turning the
  clock back never grants a fresh day. A turn that ends with no reading, or
  with a negative, infinite or invalid one, leaves that route's spend unknown,
  and so does a sum too large to read.
- **Clearing unknown spend.** A person's clearing names the one turn it
  answers, by that turn's record, on the same route. It clears that turn only:
  it never clears a later turn, wherever it falls in time, and the result does
  not depend on the order the records are read in.
- **Before a turn on a metered route.** A device clock that reads earlier than
  the latest spend record holds with `spend_clock_behind`. Unknown spend on the
  route holds with `spend_unknown`. A route or a loop with less than $0.01 left
  under its ceiling holds with `spend_ceiling`, naming the route, the estimated
  amount (rounded up to the cent), the ceiling and the UTC day. Otherwise the
  smaller of the two remainders, rounded down to the cent, is what a turn may
  spend (used for `--max-budget-usd` in the next part). The hold applies to
  every wake, observed-session wakes included, every nudge and every
  re-prompt; stop and pause still win, and a move away from the route is not a
  turn on it.
- **Moving onto a metered route.** The same rules gate the destination of a
  handoff, a quota switch or a switch-back, whether or not the move creates a
  new BB thread: no move onto a metered route the loop does not allow, that is
  at its ceiling, or whose spend is unknown. A held handoff waits for a person;
  a held switch-back leaves the loop on its current route. A person's move from
  Studio uses the same destination check when it is wired in.
- **`spend` class.** A `402` on a metered or local route is `spend`: the loop
  holds for a person and never hands off. `spend` cannot be listed in
  `errors.failover_on`. A `402` on a subscription route keeps its class as read
  today. A refusal or restriction is never `spend`, and `refused`,
  `restricted`, `unknown` and `spend` never move work, even when an allowed
  metered or local route is available.

## What is not built yet

The configuration for `metered.allow` and the ceilings, wiring the rules
above into each check, reading `total_cost_usd` from a Claude Code turn, the
per-turn `--max-budget-usd` from the remaining ceiling, the spend shown in
`status`, `doctor` and Studio, and the on-device check under the loopback
network sandbox. Until then no metered route is used, and none is probed.
Studio shows the `billingLeftOut` and `firstRouteBilling` fields of
`status --json` in a later Studio change.
