# API routes: provider APIs, gateways and local endpoints

Status: decided 2026-12-13; slice 1 in progress, in v0.6.0. Target: v0.6.0
for the first slice. Built so far: the billing basis on routes, the key
hygiene and the comparison with the account directory ([API
routes](../api-routes.md)). Choices made while building it: the inherited key
variables are removed from every Claude Code session Looptender starts, not
only a subscription route's, because slice 1 takes no key from the
environment (question 4); a metered route is used only by a loop whose
configuration allows it with ceilings and that a person approved with
`looptender metered approve`, because safeguard 4 keeps that step a person's;
no metered route is probed, and switch-back never returns to one; a lane is
refused on one; each turn is recorded before it starts, so a lost one reads as
unknown spend; and a route whose declaration is looser than its account
directory is left out with `billing_mismatch` where routes are resolved, not
only reported by `validate`. The owner added on 2026-12-14 that adding a new API
or gateway must need configuration only: there is no provider list in
Looptender, and any host is classified by the rules in "The first slice".

## Decided 2026-12-13

The owner accepted every recommended answer in the
[questions](#questions-for-the-owner) ("as recommended"):

1. **Ceiling or out of credit:** hold; revisit after a live trial.
2. **Default ceiling:** none. A metered route is allowed only with ceilings
   the person types.
3. **A metered turn with no spend reading:** hold.
4. **Where a key lives:** the agent program's own store or a keychain helper
   in slice 1; a person-set environment variable later, by name only.
5. **Looptender reads a gateway's balance itself:** no.
6. **Local endpoint health check:** yes, loopback only, as worded in slice 3.
   It is built with slice 3, not slice 1, and its AGENTS.md sentence is shown
   in the pull request that edits AGENTS.md.
7. **A local route needs a per-loop allowance:** no; being in the loop's
   order is the choice, and the move is shown.
8. **Device-wide daily budget:** required once any loop allows a metered
   route, with the number the person's.
9. **First gateway:** OpenRouter.
10. **Release:** v0.6.0 for slice 1.
11. **The inherited key gap:** a `doctor` warning now, in its own pull
    request ([#1087](https://github.com/looptender/looptender/pull/1087)),
    and removal once routes declare their basis in slice 1. Since
    [#1089](https://github.com/looptender/looptender/issues/1089) the warning
    reflects the names the running daemon recorded at start; there is no
    acknowledge flag.
12. **Live trials:** yes, the metered and the local trial, one at a time,
    once slice 1 is merged. Each is the owner's own step to start.

Next: the first slice, Claude Code headless routes.

The owner, 2026-12-12: "for 0.6 or something we have to start supporting apis
as well", then "ppl are use openrouter things like this", "paid api fallbacks
to diff ones or handling multiple routers eg cloudflare etc bc some accts might
block subs eventually", and "and open source models etc". This note says what
an API route is, which agent programs can use one today, where the key lives,
what the limit is, which safeguards hold, and what to build first. It changes
no rule in AGENTS.md; the one slice that would is marked.

Words follow the [glossary](../glossary.md). Examples use the fictional loop
`example-app · release prep`, the fictional accounts `example-gateway`,
`example-anthropic-key` and `example-local`, and paths under
`/private/example/`.

## What an API route is

A **route** is a model on an account at an effort level. An **API route** is a
route whose account is one of:

- **a metered key**: a provider's own API (Anthropic, OpenAI, xAI, Google) or a
  gateway (OpenRouter, Cloudflare AI Gateway and similar) that bills per token
  or draws down prepaid credit;
- **a local endpoint**: a model server on the person's own machine (Ollama,
  vLLM, LM Studio, llama.cpp) that costs nothing per token and is limited by
  the machine.

A subscription route is everything else: a plan login with usage windows.

Every route gets a **billing basis**: `subscription`, `metered` or `local`
(roadmap B6). It is what the safeguards below read. Today a loop cannot tell a
subscription route from a metered one; the accounts catalog can hold an
API-key entry as a label only ([accounts](../accounts.md#add-an-account-a-subscription-or-a-model)).

Looptender still supervises an agent program. An endpoint is not an agent: a
model server answers requests, and something must still run the agent loop
against it. So an API route is always "this agent program, pointed at this
endpoint, with this key", and Looptender runs the agent program as it does
today.

### Which agent programs can use one

Read on 2026-12-13 from each project's own documentation. "Not verified"
means the page did not load or did not say.

| Agent program | Provider API key | Gateway | Local endpoint | Source |
| --- | --- | --- | --- | --- |
| **Claude Code** | `ANTHROPIC_API_KEY` (sent as `X-Api-Key`), `ANTHROPIC_AUTH_TOKEN` (sent as a bearer token), or `apiKeyHelper`, a setting that runs a command printing the key. Order: cloud-provider variables, then `ANTHROPIC_AUTH_TOKEN`, `ANTHROPIC_API_KEY`, `apiKeyHelper`, `CLAUDE_CODE_OAUTH_TOKEN`, and the subscription login last. In print mode "the key is always used when present". | `ANTHROPIC_BASE_URL` "is the variable that points Claude Code at the gateway"; the gateway must expose a supported API format. With a gateway credential set, "the subscription's usage limits don't apply". OpenRouter documents `ANTHROPIC_BASE_URL=https://openrouter.ai/api` with its key in `ANTHROPIC_AUTH_TOKEN` and `ANTHROPIC_API_KEY=""`, and warns it "is only guaranteed to work with the Anthropic first-party provider". DeepSeek documents `ANTHROPIC_BASE_URL=https://api.deepseek.com/anthropic` with its key in `ANTHROPIC_AUTH_TOKEN` (read 2026-12-14; documented by the provider, not verified by us). Cloudflare AI Gateway has an Anthropic endpoint (`…/{gateway}/anthropic/v1/messages`), but neither project documents Claude Code with it, and Cloudflare's gateway header (`cf-aig-authorization`) has no documented Claude Code setting: not verified. | Ollama (`ANTHROPIC_BASE_URL=http://localhost:11434`, `ANTHROPIC_AUTH_TOKEN=ollama`, `ANTHROPIC_API_KEY=""`), LM Studio (`http://localhost:1234`) and vLLM (`/v1/messages`) document an Anthropic-compatible endpoint. | [authentication](https://code.claude.com/docs/en/authentication), [LLM gateway](https://code.claude.com/docs/en/llm-gateway), [OpenRouter: Claude Code](https://openrouter.ai/docs/guides/guides/claude-code-integration), [DeepSeek: Claude Code](https://api-docs.deepseek.com/quick_start/agent_integrations/claude_code/), [Cloudflare: Anthropic](https://developers.cloudflare.com/ai-gateway/usage/providers/anthropic/), [Ollama: Claude Code](https://docs.ollama.com/integrations/claude-code), [LM Studio](https://lmstudio.ai/docs/developer/anthropic-compat), [vLLM](https://docs.vllm.ai/en/latest/serving/online_serving/openai_compatible_server/) |
| **Codex** | `codex login --with-api-key` in that `CODEX_HOME`, stored where `cli_auth_credentials_store` says (`file`, `keyring`, `auto`, `ephemeral`). Whether `OPENAI_API_KEY` or `CODEX_API_KEY` is read without a login is not documented on the page read; Looptender's own binding treats both as login inputs ([accounts](../accounts.md#following-the-claude-code-launcher)). | A `[model_providers.<id>]` entry in `config.toml`: `base_url`, `env_key` (the name of the variable holding the key), `wire_api` (only `responses`), `http_headers`, `env_http_headers`, selected by `model_provider`. A gateway must therefore speak the Responses API. No OpenRouter or Cloudflare example is documented; whether either serves `POST /responses` to Codex is not verified. Whether Codex can run a command for the key, as Claude Code's `apiKeyHelper` does, is not documented on the pages read. | `--oss` with `oss_provider = "ollama"` or `"lmstudio"`, or a provider entry with `base_url = "http://localhost:11434/v1/"`. LM Studio and vLLM serve `/v1/responses`. | [config reference](https://learn.chatgpt.com/docs/config-file/config-reference), [advanced config](https://learn.chatgpt.com/docs/config-file/config-advanced), [auth](https://learn.chatgpt.com/docs/auth), [Ollama: Codex](https://docs.ollama.com/integrations/codex), [LM Studio](https://lmstudio.ai/docs/developer/openai-compat) |
| **Grok Build** (formerly Cursor) | `XAI_API_KEY`, billed apart from the subscription; `GROK_XAI_API_BASE_URL` is "for API-key auth". | A `base_url` under `[model.<id>]` is a "Provider endpoint". Gateways not verified. | Not verified. | [router: Grok Build](router.md#grok-build), read there from xAI's docs |
| **ACP agents** in general | Each agent's own. Antigravity is subscription-only here. Gemini CLI is listed for paid API keys only (roadmap K5, DR9); its authentication page did not load on 2026-12-13: not verified. | Not verified per agent. | OpenCode documents OpenAI-compatible providers (`settings.baseURL`, a key from a named variable), OpenRouter and Ollama; whether OpenCode speaks ACP is not stated on its providers page. Goose's providers page did not load: not verified. | [OpenCode providers](https://opencode.ai/docs/providers/) |
| **Agent defined in configuration** | Whatever the definition's program reads. Looptender's [defined agents](../adapters.md) classify errors only from the codes the definition maps. | Same. | Same. | [adapters](../adapters.md) |

"Anything OpenAI-compatible" is therefore not a route by itself. It becomes one
through an agent program that can be pointed at it: Codex if it serves the
Responses API, Claude Code if it serves the Anthropic Messages API, or an agent
whose configuration takes an OpenAI-compatible base URL.

**BB thread routes cannot be API routes.** BB selects the config directory per
project and has no per-thread account ([routes](../routes.md)). API routes are
headless routes (`enter: headless`) with their own account directory.

### Looptender is not a model client

No slice needs Looptender to send a model request. Two later options would
have it open a connection of its own, and each is argued separately:

- a **local health check** (slice 3): one `GET` to a loopback address, never a
  model request and never with a key. It needs one sentence in AGENTS.md,
  below.
- a **gateway balance read** (not proposed): OpenRouter's `GET /api/v1/key`
  returns `limit_remaining` and spend, but Looptender would have to hold the key
  and call a provider's usage endpoint over its own connection, which the
  roadmap lists as [out of scope](../roadmap.md#deliberately-out-of-scope).
  Question 5 asks the owner to keep it out.

## The key

**Never in Looptender's files, logs, arguments or reports.** Not in
`keepgoing.yaml`, `routes.yaml`, `fallbacks.yaml`, the accounts catalog, state,
the timeline, `status`, `doctor`, a report, Studio or a command line Looptender
builds. Looptender never reads, prints, copies, stores, creates or rotates a
key.

**Where it lives.** In one of three places, chosen by the person when they set
up the account directory, outside Looptender:

1. **The agent program's own store.** `codex login --with-api-key` into a
   `CODEX_HOME` with `cli_auth_credentials_store = "keyring"`. Codex keeps it;
   Looptender points the route at the home, as it does for a subscription.
2. **The OS keychain, read by the agent program.** For Claude Code, the
   account directory's `settings.json` sets `apiKeyHelper` to a command the
   person wrote, for example `security find-generic-password -s
   example-gateway -w` on macOS. Claude Code runs it; Looptender never does.
   The command names the item; the item holds the key.
3. **An environment the person set.** A variable in the environment the
   supervisor was started in. Weakest of the three: a daemon started by
   launchd or systemd does not see a shell's variables, and putting the key in
   a service file puts it on disk. Supported only for a route whose account
   says so (question 4).

**How a route names it without holding it.** The route names an account
(`account:`, the catalog ID, and `account_dir:`); the account entry records
the billing basis and the **key source kind** (`tool_store`, `keychain_helper`
or `environment`) and, for `environment`, the variable's name. The name is not
secret; the value never enters Looptender. `doctor` may say "the account
directory sets `apiKeyHelper`" or "`EXAMPLE_GATEWAY_KEY` is named"; it never
runs the helper and never reads the variable's value.

**A gap found while writing this.** A headless Claude Code turn inherits
Looptender's whole environment minus supervisor-session variables
(`wrapperCommand` in `internal/adapter/runner/turn.go`,
`WithoutSupervisorSession` in `internal/envvar/envvar.go`). If the person's
environment has `ANTHROPIC_API_KEY` or `ANTHROPIC_AUTH_TOKEN`, a route they
think of as a subscription bills that key instead: in print mode "the key is
always used when present". Only the Cortex turn audit removes those variables
today (`internal/turnaudit/claudecli.go`). The same holds for `OPENAI_API_KEY`
or `CODEX_API_KEY` on a Codex route if Codex reads them without a login (not
verified). Slice 1 closes it for routes declared `subscription`; question 11
asks whether `doctor` should warn about it now.

Two more rules close the remaining ways in:

- `validate` refuses a key-shaped variable in a route's or loop's `env`
  (`ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `OPENAI_API_KEY`,
  `CODEX_API_KEY`, `XAI_API_KEY`, `OPENROUTER_API_KEY` and any name ending in
  `_API_KEY`), because that `env` is a Looptender file. It names the variable,
  never the value.
- An API route always has its own account directory. The default Claude Code
  login is never an API route, so the [account router's](router.md) pointer in
  `~/.claude/settings.json` and an API route's `ANTHROPIC_BASE_URL` never meet;
  the router already refuses a login that `apiKeyHelper` or a token variable
  can choose.

## The limit: money and machines, not windows

A subscription route's limit is a usage window with a reset. A metered route's
limit is money: a spend ceiling the person sets in Looptender, and the
provider-side cap or credit balance the person sets with the provider. A local
route's limit is the machine: it is up or not, and busy or not.

### Structured signals, per source

What each source documents, read 2026-12-13. What reaches Looptender is
narrower: it sees only what the agent program reports (next table).

| Source | Out of credit or over a spend cap | Rate limited | Refused or restricted | Usage in the answer | Balance |
| --- | --- | --- | --- | --- | --- |
| Anthropic API | `402 billing_error`; a tier's monthly cap is `429` with `error_code` `enforced_spend_limit_reached` and no `retry-after`, until 00:00 UTC on the 1st; a spend limit the person set is `400 invalid_request_error` ([errors](https://platform.claude.com/docs/en/api/errors), [rate limits](https://platform.claude.com/docs/en/api/rate-limits)) | `429 rate_limit_error`, `retry-after`, `anthropic-ratelimit-*` headers | `403 permission_error`; a declined turn is `stop_reason: refusal` | `usage` tokens | none documented that a key may read |
| OpenAI API | `429` with `error.code` `credit_balance_exhausted`, `organization_spend_limit_exceeded`, `project_spend_limit_exceeded`, `api_key_spend_limit_exceeded` or `organization_usage_limit_exceeded` ([error codes](https://developers.openai.com/api/docs/guides/error-codes)) | `429` `rate_limit_exceeded` or `slow_down`; `503 server_is_overloaded` | `403`, with codes such as `misalignment_policy_violation` | `usage` tokens | not read |
| OpenRouter | `402` "insufficient credits", `error.metadata.error_type` `payment_required`, `metadata.limit_source` (`openrouter_key_limit` for a per-key cap) ([errors](https://openrouter.ai/docs/api-reference/errors), [limits](https://openrouter.ai/docs/api-reference/limits)) | `429`, `Retry-After`; `502` model down; `503` no provider meets the routing | `403` "guardrail block, or moderation flag" | `usage.cost` in credits ([usage accounting](https://openrouter.ai/docs/use-cases/usage-accounting)) | `GET /api/v1/key` (`limit_remaining`, `usage_daily`), `GET /api/v1/credits` (management key) |
| Cloudflare AI Gateway | no spend cap documented | `429` from the gateway's own request-count limit ([rate limiting](https://developers.cloudflare.com/ai-gateway/features/rate-limiting/)) | not verified | not verified | not documented |
| Local endpoint | none: no spend | connection refused, or busy; llama.cpp answers `GET /health` 503 while loading ([command center](../command-center.md#edge-devices-and-local-models)); vLLM `GET /health` | none from the server | tokens, where the agent reports them | not applicable |

Two traps sit in that table. Errors during an OpenRouter stream can arrive as
HTTP 200 with an `error` object, and a 429 means three different things: a
seconds-long rate limit, a monthly spend cap (Anthropic) or an exhausted credit
balance (OpenAI). Telling them apart needs the body's code.

### What reaches Looptender

| Agent program | What a failed turn reports today | Spend reading per turn |
| --- | --- | --- |
| Claude Code headless | `api_error_status` (the HTTP status), `terminal_reason`, `subtype`, `stop_reason` ([adapters](../adapters.md#structured-error-classes)). Whether the body's `error.type` or `error_code` is passed through is not verified. | `total_cost_usd`, Claude Code's own estimate at Anthropic list price ("can differ from your bill"). Through a gateway serving another vendor's model, or a local model, what it reports is not verified. |
| Codex headless | Codes and HTTP status on events and the app-server snapshot. For a custom provider, not verified. | Token counts on `turn.completed`, already recorded as `turnUsage` ([operations](../operations.md#turn-usage-reading)); no money. |
| Others | Per adapter, as [adapters](../adapters.md) records. | None verified. |

So the classification, on a route whose basis is `metered` or `local`:

- **402** becomes a new class, `spend`: the route is out of money. It holds the
  loop (question 1). It is never `rate_limit`.
- **429** stays `rate_limit` with no reset unless a reset is reported. Leaving a
  metered route on it is harmless; the safeguards govern only moving onto one.
  An Anthropic monthly cap (`enforced_spend_limit_reached`) becomes `spend` only
  if the agent program passes the code through, which slice 1 checks against
  the stand-in.
- **403**, a policy code, OpenRouter's moderation `403`, or `stop_reason:
  refusal` keep the classes `restricted` and `refused`, which never move work
  ([P8](../roadmap.md#preferred-routes-planned)).
- A **400** (an Anthropic spend limit the person set), a 200 carrying an error,
  a 5xx and anything else is `unknown`. **`unknown` never causes a move by itself**, on
  any route.
- On a `local` route, a refused connection is `network`, handled by the
  existing connectivity gate, which waits and spends nothing.

## Safeguards

These hold on every slice. Each is a rule the decision engine enforces as a
pure function with table tests.

1. **No move onto a metered route unless the person allowed it for that loop.**
   A loop lists the metered routes it may use (`metered.allow`, by route id). A
   route not listed is left out of the loop's order with the reason
   `metered_not_allowed`. A loop that follows the standard list gets no
   metered route from it unless the loop itself allows that route.
2. **A spend ceiling per route and per day, which holds the loop when reached.**
   An allowed metered route must have a ceiling per day, and the loop a ceiling
   per day across all its metered routes; `validate` refuses an allowance
   without them. Before a turn on a metered route the remaining amount is
   checked; at or above either ceiling the loop holds with `spend_ceiling`,
   one report, and the amount and route named. The day is the UTC day, as
   `turnUsage` sums are. Where the agent program has an in-turn cap, the turn
   gets the smaller remaining amount (Claude Code `--max-budget-usd`, roadmap
   B3; "spend can pass the cap"). Codex has none, so a Codex turn can overrun
   and the ceiling is checked at its end. The provider-side cap is the real
   stop; `doctor` tells the person to set one (B9).
3. **Spend that cannot be read holds.** A finished turn on a metered route with
   no spend reading leaves the route's spend unknown, and the loop holds before
   the next turn on it (question 3). An estimate is labelled an estimate
   everywhere it is shown.
4. **Only a person raises.** Allowing a metered route, raising a ceiling or
   clearing a `spend_ceiling` hold is a person's step, judged as the
   [effort ceiling](../roadmap.md#preferred-routes-planned) (U8) judges a raise.
   An agent may remove an allowance or lower a ceiling. A loop's own agent never
   allows itself money.
5. **A refusal, a policy block or an account restriction is never a limit**,
   on a subscription or anywhere else. It never causes a move to an API route,
   metered or local, even when that route is allowed and the loop has nowhere
   else to go. A restriction holds for a person; a refusal continues in the
   same session as today. A move from a declined turn to a local open-weight
   model would be the plainest way around a provider's safeguards, so the table
   tests name it.
6. **The hedge is configuration, not an escape.** The owner's case, a provider
   that stops allowing subscription use, is met by the person putting an API
   route into the order in advance, or moving a loop to one themselves with
   `retarget` after a hold. A restriction signal never selects an API route,
   and no rule reads "subscription blocked, so use the key".
7. **No identity rotation.** Looptender never creates, requests, rotates or
   disguises a key or an account. Routes use keys the person holds and is
   entitled to use. Two keys of one provider account in one order, used to get
   around that account's rate limit, are not supported; two keys of one
   provider get the same confirmation a second subscription does (TOS5). The
   account router keeps refusing key-minting and billing paths.
8. **No probes that spend.** A metered route is never probed on a schedule or
   by switch-back; it is taken to be available until a structured failure says
   otherwise. A manual `fallbacks check` on one says that it spends.
9. **Local endpoints have no spend and are limited by the machine.** A `local`
   route needs no ceiling. Its address must be loopback; a self-hosted endpoint
   on another machine is declared `metered` or `local` by the person, who knows
   whether it bills (an hourly GPU does). Its limit is one turn at a time per
   endpoint unless the person says more, the device's load gate, and
   reachability ([P5](../roadmap.md#preferred-routes-planned)). Moving to a
   local route is moving to a different model and is shown as such, as every
   move to a weaker route is.
10. **Stop and pause win**, before any of the above, on the next check.

## The first slice

**Claude Code headless routes, metered and local, with the key hygiene,
opt-in, ceilings and hold.** Claude Code first because it documents the key,
the helper, the gateway variable, an in-turn cap and a per-turn cost estimate,
and because OpenRouter, Ollama, LM Studio and vLLM document it.

What it adds:

1. `billing: subscription | metered | local` on accounts catalog entries and
   routes, defaulting to `subscription` for every existing entry, and the key
   source kind on the account. `validate` cross-checks a Claude Code account
   directory's `settings.json` by the names it sets (`apiKeyHelper`,
   `ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN` and `ANTHROPIC_BASE_URL` in its
   `env` block) and the base URL's host: a key or helper with a non-loopback
   host is `metered`, a loopback base URL is `local`, and a declaration that
   is looser than the directory is refused. A declaration may be stricter:
   `metered` may be declared on a loopback base URL (a paid proxy) or on a
   directory that reads as `subscription` (a Console login stored where
   Looptender does not read); a key with a non-loopback host may never be
   declared `local` or `subscription` (decided under the owner's delegation,
   2026-12-14). A loopback base URL with no key that the account router
   recorded as its front for that settings file reads as `subscription`; if
   the router's state cannot be read it reads as `local`, with a reason that
   says so. It reads names and the base URL, never a key value.
2. The key hygiene above: key-shaped variables refused in Looptender's `env`,
   and removed from the inherited environment of a turn on a `subscription`
   route.
3. In the pure decision engine: `metered.allow`, the two ceilings, the
   `spend_ceiling` hold, the unknown-spend hold, the `spend` class for 402, and
   the refusal and restriction rules, all as table tests. Spend is summed per
   route and per loop per UTC day from `total_cost_usd`, extending
   `turnUsage` to Claude Code (B1's first step).
4. `--max-budget-usd` set per turn to the smaller remaining ceiling.
5. No scheduled or switch-back probe of a metered route.
6. `status`, `doctor` and Studio show each route's basis and, for metered
   routes, the day's estimated spend against its ceilings.

How it is tested, with no real key and no provider request:

- **Offline, in CI:** decision tables; config and CLI fixtures; the runner
  against a stand-in `claude` that prints fictional result JSON with
  `api_error_status` 402, 429, 403, `stop_reason: refusal`, a success with
  `total_cost_usd`, and one with none. A fictional key value is planted in the
  environment and the helper, and every file under the state directory, the
  timeline, reports, `status --json` and `doctor` output are searched for it.
- **On a device, under the loopback sandbox:** the real `claude` CLI, run under
  `sandbox-exec` with all non-loopback network denied (the rule in the project
  memory after Codex reached the network past a proxy variable), pointed with
  `ANTHROPIC_BASE_URL` at a local fake Anthropic-compatible endpoint that
  serves fixed answers, with an `apiKeyHelper` that prints a fictional key.
  This checks what the CLI really reports for each status, whether it passes
  `error_code` through, what `total_cost_usd` says for a model name it does not
  price, and that `--max-budget-usd` stops it. The client's debug log confirms
  no connection other than loopback. The same run with the fake endpoint
  playing a local model checks the `local` path.

What it does not do: Codex, other agents, gateways' own pricing, balances,
health checks, BB thread routes or the device-wide budget.

### What a live trial needs from the owner

- **A metered trial:** a key they create themselves, with a provider-side cap
  set at the provider (an OpenRouter per-key limit, or an Anthropic workspace
  limit), stored in their keychain; a new Claude Code account directory they
  set up with the helper; the ceilings in their own words; the loop to run it
  on (the TalkQTE trial vehicle, off BB, one adapter trial at a time); and
  their word to start it. Looptender never sees the key and never adds credit.
- **A local trial:** a model server they install and start (Ollama or LM
  Studio), a model they choose, and a time when the machine's load allows it.
  No spend; still their word to start.

## Slices after it

2. **Codex metered and local routes.** A `CODEX_HOME` with a key in its own
   store or a provider entry; spend from `turn.completed` tokens times prices
   per million the person enters for that route (labelled an estimate; it is
   not converting usage percentages to dollars, which stays out of scope), or a
   ceiling in tokens. Needs the stand-in check of what `codex exec` reports for
   a custom provider's 402 and 429.
3. **Local endpoint readiness.** One `GET` to the route's loopback health or
   model-list address before a turn (Ollama `/v1/models`, vLLM `/health`,
   llama.cpp `/health`), never with a key, never a model request, never off
   loopback. Feeds P5. This is the slice that changes AGENTS.md; the sentence
   would be: "Looptender may send one `GET` to a local model endpoint's
   loopback health or model-list address to learn whether a local route is
   ready; it never sends a model request, a key, or a request to any other
   address."
4. **Gateways as route sources.** Several gateways and provider APIs in one
   order, each with its own ceilings; OpenRouter first (documented with Claude
   Code), then Codex-compatible gateways, then Cloudflare AI Gateway once an
   agent program documents its authentication header.
5. **Device-wide daily budget** (B4) across every loop's metered routes, with
   P9's stop-all, and the **overage guard** (B7) for a subscription that starts
   drawing on credits.
6. **ACP and defined agents** on API routes, per agent, once each documents
   its key and endpoint settings and a stand-in check shows its error codes.
7. **Studio**: the billing basis, ceilings, the day's spend and the hold, with
   allowing and raising as reviewed, person-only steps.

## Checking a Claude Code version on your own device

Decided 2026-12-15 (questions 13 and 14 below). The command, the device record,
how turns count by it, and what `metered show` and `doctor` say are built and
From v0.6.0 ([how to use it](../api-routes.md#check-the-installed-claude-code-yourself)).
They are tested with a stand-in program, and the shared cases have passed on
Claude Code 2.1.354; nobody has run the command itself on a real one yet. Not built: counts of their own in the JSON output and
Studio (`turnsVersionNotChecked` includes a failure there), a hold's text that
names the command, and a check on Linux or Windows.

Looptender subtracts a resumed session's earlier total only on Claude Code
versions its release lists. After Claude Code updates itself, a resumed metered
session therefore counts too much, and its loop holds early. A person could
check the installed version instead of waiting for a release:

```sh
looptender metered check-version            # run the check, then ask to record it
looptender metered check-version --list     # the release's versions and this device's
looptender metered check-version --remove 2.1.350   # forget a pass recorded here
```

- **What runs.** The loopback device check, built into the program: the
  installed `claude`, an empty environment, a scratch home and account folder,
  a fictional key and a fake endpoint on this device, in a sandbox that refuses
  every other connection. The sandbox's own refusal is tested first; if that
  fails, the check stops before starting Claude Code and records nothing. It
  costs nothing and reaches no provider. The scratch folders, with the sessions
  in them, are deleted when the check ends.
- **Fewer cases than a release listing.** These run: the sandbox's own refusal,
  three turns in one resumed session, the cap, and the whole unpriced-model
  test, which includes an endpoint that reports no tokens, a 429 after answered
  requests and a change of model. The failure cases (401, 402, 403, 429, 529
  and a refusal) do not, although a release needs them too: they take over four
  minutes and do not decide the subtraction. So a device record is weaker
  evidence than a release's list.
- **Which program.** Links are resolved first, and a `claude` that is a script
  or launcher is refused, because its hash would not identify the program
  behind it. The version and SHA-256 are taken before the first case, that same
  file runs throughout, and both are taken again just before saving. If either
  differs, nothing is recorded.
- **What it records.** The version, the date, the SHA-256, the Looptender
  version, the check's revision, whether it passed and, if not, which case
  failed, in `claude-versions.json` in the user configuration directory. Never
  a key, a path or any output. A pass is recorded only after every case passes
  and the person confirms; a failure is recorded without asking, because it can
  only make more count.
- **A failed check** says which case failed and records the failure for that
  version and SHA-256, replacing an earlier pass. That program then counts in
  full on this device, **even if the release lists its version**, until a later
  check passes; `--remove` does not clear a failure. A check that could not
  finish changes nothing.
- **What counts as checked.** Unless a failure is recorded for that program:
  the release's list, or a pass on this device whose version and SHA-256 both
  match the program the turn will start. A pass from any check revision but the
  current one does not count, so an older Looptender does not trust a newer
  record. No file is the normal case and adds nothing.
- **An unreadable record file** could hide a failure, so every version counts
  in full until the file is repaired or removed, and `metered show` and
  `doctor` name the file as the cause. Removing it also removes any failure in
  it, so run the check again afterwards; they say that too.
- **What stays open.** As today, Claude Code can update itself between the
  question and the turn's start. That gap applies to the SHA-256 as well as the
  version.
- **What an agent may not do.** An agent never marks a version as checked for
  itself. Running the check, recording and removing are refused from a BB
  thread, a supervised session or a terminal below one. No check, daemon or
  lane starts it, and a hold's text may name the command but never run it. An
  agent may read the list. This is a cooperative check, like `metered approve`:
  an agent that can write your files could write the record. The provider's own
  cap remains the real stop.
- **Where it shows.** A turn counted by a device record says so in `metered
  show`, apart from one counted by the release's list. A failure shows in
  `--list`, `metered show` and `doctor`, with the version, the date and the case
  that failed (`doctor` leaves it out once [the program is no longer
  found](../api-routes.md#when-doctor-stops-naming-a-failure)), and a turn counted in full because of it says "counted in full,
  version failed the check on this device".
- **Devices.** Looptender never copies a record to another device. **macOS only
  at first**, because the check depends on its sandbox; on Linux and Windows
  the command refuses, and unlisted versions keep counting in full.

## Questions for the owner

Each has a recommendation and a one-word default that holds until answered.

1. **When a metered route reaches a ceiling or is out of credit, hold or move on?**
   Moving on to the next allowed route keeps work going but spends on two
   routes in one day. Recommend hold; revisit after a live trial. Default:
   **hold**.
2. **Is there a default ceiling?** Recommend none: a metered route cannot be
   allowed without ceilings the person types. Default: **none**.
3. **Should a metered turn with no spend reading hold the loop?** Recommend
   yes: an unknown amount of money is treated like an unknown error. Default:
   **hold**.
4. **Where may a key live?** Recommend the agent program's own store and a
   keychain helper only in slice 1; a person-set environment variable later, by
   name only, for programs with no helper. Default: **store**.
5. **May Looptender ever read a gateway's balance itself** (OpenRouter
   `GET /api/v1/key`)? It would hold a key and open a connection to a provider
   of its own, both against today's rules. Recommend no. Default: **no**.
6. **Local endpoint health check** (slice 3, the one AGENTS.md change)?
   Recommend yes, loopback only, as worded above. Default: **later**.
7. **Does a local route need the same per-loop allowance as a metered one?**
   It costs nothing but is a different, usually weaker, model. Recommend no
   allowance; being in the loop's order is the choice, and the move is shown.
   Default: **listed**.
8. **Device-wide daily budget (B4):** required once any loop allows a metered
   route? Recommend required, with the number the person's. Default:
   **required**.
9. **Which gateway first?** Recommend OpenRouter, because it documents Claude
   Code; Cloudflare AI Gateway waits for a documented agent setting. Default:
   **openrouter**.
10. **Release:** v0.6.0 for slice 1, as the owner said "for 0.6 or something".
    Default: **0.6**.
11. **The inherited key gap.** A subscription route's turn can bill an
    `ANTHROPIC_API_KEY` in Looptender's environment today. Removing the
    variable outright would break a person who runs a loop on a key that way
    on purpose. Recommend a `doctor` warning now, in its own small PR, and
    removal once routes declare their basis (slice 1). Default: **warn**.
12. **Live trials:** authorize the metered and local trials above when slice 1
    is merged? Recommend yes, one at a time, each started by the owner.
    Default: **later**.
13. **May a person's loopback check start Claude Code without counting as
    creating a conversation?** AGENTS.md allows that in exactly four cases. The
    check starts real Claude Code sessions, only against a fake endpoint on the
    same device, with a fictional key and no paid call. macOS only at first.

    **Yes** adds a command that starts Claude Code outside the four cases, kept
    from agents only by a cooperative check. **No** means no check on the
    device: question 14 falls away, and after each Claude Code update resumed
    metered sessions hold early until a release lists the version. Recommend
    yes, with this sentence in AGENTS.md after the four cases:

    > A version check that a person starts with `looptender metered
    > check-version` starts Claude Code sessions but does not count as creating
    > a conversation here: it runs the installed Claude Code only against a
    > fake endpoint on the same device, with a fictional key and a scratch home
    > and account folder, in a sandbox that refuses every other connection; it
    > is refused from a BB thread, a supervised session or a terminal below one
    > (a cooperative check), no check, daemon or lane starts it, and its
    > sessions are used only inside that check and deleted when it ends.

    **Decided 2026-12-15: yes.** The owner: "yes to both".
14. **May a device use its own record before a release lists that version?** On
    Linux and Windows neither answer changes anything yet.

    **Yes** means that if the check wrongly passes a version, or an agent writes
    the record, resumed turns can be counted too low and the loop can spend
    past its ceiling, up to the provider's own cap. A device record also rests
    on fewer cases than a release listing: the 401, 402, 403, 429, 529 and
    refusal cases are skipped. **No** means resumed metered sessions hold early
    after every Claude Code update until the next release; the command still
    runs and reports, a pass changes nothing, and a failure still makes that
    program count in full here. Recommend yes, shown apart from the release's
    list.

    **Decided 2026-12-15: yes.** The owner: "yes to both".
