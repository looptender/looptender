# Bringing a model or subscription: opencode, a model catalog, and GitHub Copilot

Status: research, 2026-12-11. Nothing here is built. This note answers three
questions: how opencode makes it easy to bring a model or a subscription, what
looptender should borrow from it, and whether looptender should add GitHub
Copilot as a route. It ranks proposals and gives a staged plan for Copilot.

Evidence marks:

- **[src]**: opencode's source, `anomalyco/opencode` at commit `b26b3890`
  (2026-12-10), read only. Nothing from it was built, installed or run. Paths
  are relative to that repository; under `packages/core/src` they start after
  it, and Claude Agent paths start after `plugin/provider/claude-agent`.
- **[docs]**: a public web page, cited with its address and the date it shows.
  Every page was read on 2026-12-11.
- **[repo]**: looptender's own source on `main` at `09a50794`.

Anything unmarked is this note's reasoning.

## Summary

- **opencode's catalog is models.dev, bundled and refreshed.** A 10.6 MB
  snapshot ships in the build and is the floor when nothing is cached or
  fetching is off; a running opencode refetches every five minutes with an
  ETag [src]. models.dev and opencode are both MIT [docs].
- **opencode's "connect" is one dialog over five method kinds** (OAuth, key,
  external, command, environment), declared per provider by a plugin [src].
  For most providers opencode itself runs the OAuth or device flow and keeps
  the token in its own database. For Claude Code it does not: the login stays
  Claude Code's own, and opencode only checks it [src].
- **opencode has several accounts for one provider in one place only:** its
  Claude Agent takes a list of `CLAUDE_CONFIG_DIR` folders and, when a
  subscription limit refuses a request before any output, retries on the next
  folder [src]. It has no quota reading for any subscription, no limit
  handling for Copilot, and no fallback between providers [src].
- **What looptender should borrow, ranked:** (1) one Connect entry point in
  Studio, driven by a per-provider mechanism table, where the mechanism is
  always the provider's own sign-in; (2) model lists and context windows read
  from the harness itself, without a model request; (3) a pinned, trimmed,
  vendored models.dev subset for display names, families and context sizes.
  Never borrow opencode's in-process OAuth, its token store, or its run-time
  catalog refresh; each breaks a rule in [AGENTS.md](../../AGENTS.md).
- **GitHub Copilot has what a first route needs, but not yet what a fallback
  needs.** `copilot --acp` speaks ACP (public preview), `-p` runs headless,
  `COPILOT_HOME` moves its configuration, and the login stays in the OS
  keychain [docs]. No limit signal is documented. On Copilot Free the CLI is
  included, but models are "auto" only, the credit allowance is unpublished,
  and a second Free account is against GitHub's terms [docs]. **Not worth
  building on Free alone** beyond a stand-in protocol check
  ([Part 3](#part-3-github-copilot-as-a-looptender-route)). The Copilot
  desktop app is "built on GitHub Copilot CLI" and has no documented
  programmatic surface, so the CLI is what looptender would supervise.
- **No ACP protocol gap was found**; the gaps are in Copilot's ACP server.

## Part 1: how opencode does it

### The model catalog

| Question | Answer |
|---|---|
| Source | `https://models.opencode.ai`, path `/experimental/v2.0/api.json?type=chat,…&include=openai-codex,openai-chatgpt` (`models-dev.ts:842-845`) [src]. `OPENCODE_MODELS_URL` names a mirror; `OPENCODE_MODELS_PATH` a local file; `OPENCODE_DISABLE_MODELS_FETCH` turns fetching off (`packages/cli/src/server-process.ts:118-120`) [src]. |
| Format | JSON keyed by provider ID; each provider has `id`, `name`, `doc`, `env` (the variables its API key can come from) and `models`. A model has `id`, `name`, `family`, `release_date`, `status`, `modalities`, `capabilities` (tools, reasoning with its effort levels, temperature, service tiers), `limit` (`context`, `input`, `output` tokens), `cost`, and `api` entries with a base URL and SDK package (`models-dev.ts:103-133`; `models-dev/snapshot.txt`) [src]. |
| Decoding | "Only the fields opencode reads are decoded. Unknown keys are ignored, and a model that doesn't match is skipped rather than failing the whole catalog" (`models-dev.ts:23-24`) [src]. |
| Offline | A snapshot is committed at `packages/core/src/models-dev/snapshot.txt` (10,648,558 bytes, 335 providers) and refreshed by a maintainer script that refuses a body with fewer than 100 providers (`packages/core/script/update-models-snapshot.ts`, `packages/core/script/models-snapshot.ts:7-17`) [src]. Load order: cache, then bundled snapshot, then fetch (`models-dev.ts:1119-1136`) [src]. |
| Refresh | Every 5 minutes while running, with `If-None-Match`, a 10-second timeout and two retries; a fetch failure is logged and the previous catalog stays (`models-dev.ts:1005`, `1055-1078`, `1146-1198`) [src]. The cache key is versioned and the cache is dropped when opencode's version changes (`models-dev.ts:969-972`, `1041`) [src]. |
| What else it trims | The snapshot script drops fields opencode never reads, such as `description`, `knowledge` and `deprecation_date` (`packages/core/script/models-snapshot.ts:20-29`) [src]. |
| Licence | models.dev: MIT (`anomalyco/models.dev`, GitHub licence field, read 2026-12-11). opencode: MIT, "Copyright (c) 2025 opencode" (`LICENSE`) [src]. |

### The provider runtime

- A provider is a plugin registered in one list (`plugin/provider.ts:39-74`) [src].
  It edits the shared catalog through replayable "catalog transforms": config,
  models.dev and sign-in each install a transform, and the catalog is rebuilt
  when any of them changes (`specs/v2/catalog-config-plugin-lifecycle.md`,
  "B. Selected: Catalog Transforms") [src].
- A provider's record carries its settings (base URL and so on) and a model
  map; the runtime loads an AI SDK package per model and calls it in-process
  (`provider.ts:218-222`, `340-374`) [src]. So opencode is
  itself the agent: it sends inference requests from its own process, with a
  credential it holds.
- Retries are opencode's own: up to ten, honouring a provider's
  `retry-after` up to 15 minutes, with a separate one-hour budget while the
  network is unreachable (`model-retry.ts`) [src]. A
  rate limit becomes a typed `RateLimit` error (`packages/ai/src/schema/errors.ts:48`,
  `session/to-session-error.ts:111`) [src]. There is no
  move to another model or provider on any error.

### How "connect" works

A provider declares one or more sign-in methods
(`packages/plugin/src/effect/integration.ts:11-82`) [src]:

| Kind | What happens | Example |
|---|---|---|
| `oauth` | opencode runs the flow itself, receives the token, stores it, and refreshes it | GitHub Copilot: GitHub device flow with opencode's own OAuth client ID, scope `read:user`; then a call to `api.github.com/copilot_internal/user` to check `chat_enabled` (`plugin/provider/github-copilot.ts:22-165`, `531-545`) [src] |
| `key` | the person pastes an API key, which opencode stores | most API providers |
| `external` | "The login itself belongs to `claude`, and the plugin never sees a token"; opencode only records the choice and checks the login | Claude Agent, `claude auth login` (`plugin/provider/claude-agent/integration.ts:12-27`) [src] |
| `command` | a command the person runs | well-known plugins (`wellknown/plugin.ts:24`) [src] |
| `env` | variable names read from the environment | the `env` list from models.dev |

The dialog is the same for every provider; only the method differs. That is
the friction it removes: one place, one list, and a short form per method.

### Where credentials are stored

In opencode's SQLite database under `$XDG_DATA_HOME/opencode` (default
`~/.local/share/opencode`), table `credential`, with the value as a JSON
column: `{type: "oauth", access, refresh, expires}`, `{type: "key", key}` or
`{type: "external", methodID}` (`credential/sql.ts`,
`packages/schema/src/credential.ts`, `packages/util/src/global-roots.ts`) [src].
An older `auth.json` is imported once (`database/migration/20260805200742_import_legacy_credentials.ts`) [src].
Each provider can hold several credentials with labels, one of them active;
switching is a person's action and publishes `credential.switched`
(`credential.ts:63-76`, `253-260`) [src]. Nothing switches
credentials on a limit.

### How "Claude Agent" drives Claude Code

- It runs the local `claude` binary through `@anthropic-ai/claude-agent-sdk`'s
  `query`, loaded on first use (`plugin/provider/claude-agent/claude/sdk.ts`) [src].
  It refuses Claude Code older than 2.1.248 (`claude/probe.ts:22-31`) [src].
- **A model-free probe.** It starts a session whose prompt never sends a
  message, reads `initializationResult()` for the version, the account and the
  model list, then for each model calls `setModel` and
  `getContextUsage({detail: "summary"})` to read `rawMaxTokens` as the context
  window (`claude/probe.ts:46-110`) [src]. "The input never sends a message, so
  no model call is made and no tokens are used" (`claude/probe.ts:43`) [src].
- **Several accounts.** `configDir` may be a list of folders. "When a
  subscription limit refuses a request before any output, the request retries
  on the next folder. A session starts on the folder that last answered it,
  then the last folder that worked" (`specs/v2/claude-agent-provider.md:106`) [src].
  The code limits a move to a limit (`rate_limit` assistant error, or a
  `rate_limit_event` with status `rejected` and HTTP 429) and refuses to move
  once output has been shown (`claude/accounts.ts:25-66`,
  `language-model/claude-agent-error.ts:22-52`) [src]. An API key or token
  never rotates. Each folder keeps its own transcripts.
- **No plan usage.** "Claude plan usage: `/usage`, the options shown at a
  limit, auto-continue when a limit resets" are listed as not supported
  (`specs/v2/claude-agent-provider.md:177`) [src]. Its open questions include
  "Can we reuse cc credentials for usage endpoints? Also not allowed but
  everyone else does it" (line 189) [src].

### Several accounts, limits, quota, fallback

| Capability | opencode |
|---|---|
| Several accounts of one provider | Stored, one active, switched by a person (every provider). Rotated on a limit: **Claude Agent only**, through `CLAUDE_CONFIG_DIR` folders. |
| Limit detection | Typed `RateLimit` from HTTP status and provider codes; for Claude Agent, the SDK's `rate_limit` error and `rate_limit_event`. |
| Reset time | From `retry-after` (capped at 15 minutes for its own retries) and, for Claude Agent, `resetsAt` on the rate-limit event. |
| Quota reading | **None** for any subscription. `UsageLimits` reads only opencode's own Console workspace budgets (`usage-limits.ts:20-60`) [src]. |
| Fallback to another provider or model | **None.** |
| Copilot quota or premium requests | **None.** The Copilot plugin reads `/models` for the model list and context limits (`github-copilot/models.ts:37-40`, `127`, `170-182`) [src] and never reads a quota. |

opencode is also an ACP agent itself (`opencode acp`, `packages/cli/src/commands/handlers/acp.ts`) [src],
which is how the [K5](../roadmap.md) candidate "OpenCode" could be reached
later; that is outside this note.

## Part 2: what looptender should borrow

### What looptender hardcodes today

Context windows are **not** hardcoded: only a BB thread reports one, as
`modelContextWindow` (`internal/adapter/bb/context.go:39`), and
`loop.context_window` refuses any other adapter (`internal/config/context_window.go:70`) [repo].
Model names and families are hardcoded in these places [repo]:

| Place | What | Used for |
|---|---|---|
| `cmd/looptender/studio_ask.go:29-35` | Ask's three Claude model IDs and its suggested route | Which models Ask offers |
| `cmd/looptender/cortex_audit.go:21` | `claude-haiku-5-5` as the audit default | A default |
| `cmd/looptender/studio_work_new.go:546-623` | Family and tier by substring: `fable` > `opus` > `sonnet` > `haiku`, and a different Claude name it does not recognise also asks; Gemini by code name (`carbon`, `neon`, `argon`, `hydrogen`, `flash`); OpenAI by `gpt-`, `codex`, `mini`, `nano`, `pro` | The "lane uses a stronger model than its parent" confirmation |
| `internal/config/antigravity_model.go:14-29` | Opus refusal; Antigravity quota family by prefix (`gemini-` or `claude-`/`gpt-` = `3p`) | A limit decision (`internal/adapter/runner/antigravity_limits.go:177`, `195`) |
| `cmd/looptender/dock_route_plan.go:353-375` | A second Antigravity family rule, by substring, that also counts `oss` as `3p` | The dock's route plan |
| `internal/state/modelstep.go:39` | `ModelFamily` by token parsing | Model-step bookkeeping |
| `internal/state/routewords.go:9-13` | Provider and model words | Trimming display names |
| `cmd/looptender/dockui/dock.js:6589`, `schema/looptender.schema.json`, `internal/config/agent.go:366` | Example IDs in placeholders and messages | Text only |

The two Antigravity family rules already disagree on some inputs (an ID
containing `gemini` but not starting with it, or containing `oss`), which is
the cost of hardcoding in two places.

### Proposals, ranked

| Rank | Proposal | Cost | Risk | Replaces |
|---|---|---|---|---|
| 1 | **One Connect in Studio**, a per-provider mechanism table underneath | M | Low: no new authority; each mechanism is one that exists or is already documented | The separate Connect Claude and Connect Codex buttons; "not supported" dead ends for Antigravity and Grok Build |
| 2 | **Model list and context window from the harness itself**, read without a model request | S–M per adapter | Low: structured, per account, no third party | The hardcoded Ask list, example placeholders, and the BB-only context reading |
| 3 | **A pinned, trimmed, vendored models.dev subset** for display names, families and context sizes | M | Medium: a third-party file the person did not choose; must stay out of decisions | Substring family and tier rules in Studio; display text |

#### 1. One Connect, the mechanism differing underneath

Today Connect exists for Claude Code and Codex only: looptender makes a private
directory, runs the provider's own sign-in there, checks it, and adds an
`explicit_directory` entry ([accounts](../accounts.md#connect-a-subscription-from-a-terminal)).
Antigravity has no isolated sign-in, and Grok Build accepts only
`externally_managed` ([Grok Build through ACP](grok-build-acp.md#switching-between-two-grok-build-logins)).

Borrow opencode's shape, not its methods: one **Connect a subscription**
dialog listing every provider looptender supports, each row showing which of
these mechanisms it uses:

| Mechanism | What happens | Providers |
|---|---|---|
| Isolated sign-in | As today: new private directory, the provider's own sign-in run there and finished by the person in their browser, structured check, catalog entry | Claude Code, Codex; Grok Build through `GROK_HOME` (stage 2 of its plan); Copilot through its config directory, if a live check confirms it ([Part 3](#part-3-github-copilot-as-a-looptender-route)) |
| Signed in elsewhere | looptender shows the provider's own sign-in step for the person to do in the provider's app, then runs the structured check and adds an `inherited` or `externally_managed` entry | Antigravity; any provider with one login per computer |
| Not available | Says why in one line (platform, unverified build, no structured check) | Anything not admitted |

The table lives in code next to each adapter (method, check command, usage
read, account-directory variable, platforms), and Studio renders it. What does
not change: looptender never receives, stores, copies or refreshes a
credential; it never runs a sign-in a person did not start in Studio or a
terminal; agents and supervised sessions are still refused; there is no
`oauth` or `key` method. opencode's `oauth` and `key` kinds are exactly what
looptender must not do ([what not to borrow](#what-not-to-borrow)).

#### 2. Model lists and context windows from the harness

opencode's Claude Agent reads the model list and each model's context window
from Claude Code itself, with no model request (`claude/probe.ts`) [src]. The
same is available elsewhere: ACP agents return `models.currentModelId` and
`configOptions` on `session/new` ([Grok Build through ACP](grok-build-acp.md#does-grok-have-an-acp-server-mode)),
and Copilot reads its own `/models` with context limits [src]. These are per
account and current, which a catalog is not. looptender's existing probes
(`initialize`, `session/new`, or the SDK's initialization) can record them as
a reading with a time and a source, shown in Studio and used to validate a
route's model before a launch. A context size read this way may feed the
existing proposal display for non-BB adapters, labelled with its source; it
does not start a reset by itself.

#### 3. A vendored models.dev subset

- **What:** a small JSON file in the repository, generated by a reviewed
  script from one models.dev snapshot, holding only the providers looptender
  supports and only `id`, `name`, `family`, `release_date`, `status`,
  `limit.context`, `limit.output` and `capabilities.reasoning.effort`. A
  `source.json` records the upstream commit or fetch time, the digest and the
  MIT notice; `THIRD_PARTY_NOTICES` gains the licence. The full snapshot is
  10.6 MB [src], past the repository's 1 MB contribution limit
  (`scripts/check-contributions.sh`); the subset is a few kilobytes.
- **Update:** by pull request only, like any dependency bump; the diff is
  reviewed. No fetch at run time.
- **Read by:** display (names, families, "1M context"), the Studio lane-tier
  confirmation (as a hint that a person confirms; unknown models still ask),
  and as the third source for a context size, after the harness and the
  person's own setting.
- **Unknown IDs** stay valid: the catalog never rejects a model the person
  typed or the harness reported. A missing entry is not retirement evidence
  ([F5](../roadmap.md)).
- **Must never come from a remote catalog, or from the catalog at all:**
  - limit detection and limit classes (structured provider signals only);
  - the Antigravity quota family and the Opus refusal, which decide where a
    loop may run;
  - routing order, fallback eligibility, switch-back and caps;
  - prices treated as limits (a Max plan's usage is not money);
  - anything fetched at run time without the person's opt-in, and any
    background refresh. An optional "check for a newer catalog" in Studio
    could be offered later as a person's action that shows a diff and changes
    nothing until accepted.

### Also worth borrowing

- **Decode only what is read, skip what does not parse** (`models-dev.ts:23-24`) [src].
  A catalog or harness reading with one odd model must not drop the rest.
- **Probe without a prompt** (`claude/probe.ts:43`) [src], already looptender's
  rule for probes; opencode's context discovery shows it can also yield the
  context window.
- **Stay on the account a session last ran on** (`claude/accounts.ts:34-40`) [src].
  looptender's switch-back already returns to the preferred route; recording
  the account a conversation was created on, and resuming only there, matches
  what opencode found: transcripts live in one folder each.
- **Do not move after output was shown** (`claude/accounts.ts:57-60`) [src].
  looptender switches between turns, so this already holds; keep it as a test.
- **A minimum harness version with the reason in the message** (`claude/probe.ts:22-31`) [src],
  which looptender's inspected-version checks already do.

### What not to borrow

| opencode does | Rule it would break |
|---|---|
| Runs OAuth and device flows in-process with its own client ID, then stores and refreshes the tokens | "never creates accounts, logs in, copies credentials"; the router "never refreshes, stores or copies a credential" ([AGENTS.md](../../AGENTS.md#engineering)) |
| Keeps API keys and tokens as plain JSON in a database | The same; also "Keep secrets out of logs" and runtime state |
| Refetches its catalog every five minutes | Nothing fetched at run time without the person's opt-in; a third party would change behaviour between reviews |
| Rotates accounts inside one request, silently, as a provider setting | Routes are the person's ordered choice, every move is recorded, and stop and pause win on the next check |
| Sets its own entrypoint label because, it says, the SDK's default spends the 5-hour limit faster (`specs/v2/claude-agent-provider.md:81`) [src] | "adds nothing … meant to change" provider behaviour, and never a way around a provider's safeguards or metering; looptender does not tune how a request presents itself |
| Reads `copilot_internal/user` with the stored token to check an entitlement | The router attaches a token only to allow-listed provider paths; an undocumented endpoint is not one |
| Calls models directly, bypassing the provider's own agent | looptender supervises the provider's own tool; it is not a model client |

## Part 3: GitHub Copilot as a looptender route

Every page below was read on 2026-12-11. docs.github.com pages show no
"last updated" date, so the read date is the only date for them. Nothing was
installed, no sign-in was made and no request went to a Copilot service. On
this computer, `copilot` was not on `PATH` and no Copilot app was in
`/Applications` when checked on 2026-12-11, so not even `--version` was run.

### What the documentation says

| Question | Answer |
|---|---|
| Billing unit | Since 1 June 2026, GitHub AI Credits (1 credit = $0.01) replace premium requests; "Fallback experiences will no longer be available" ([changelog, 2026-04-27](https://github.blog/changelog/2026/04/27/github-copilot-is-moving-to-usage-based-billing/)). Allowances reset "at 00:00:00 UTC on the first day of each calendar month"; Pro has 1,500 credits a month ([usage-based billing for individuals](https://docs.github.com/en/copilot/concepts/billing/usage-based-billing-for-individuals)). |
| Headless | `-p/--prompt` "Execute a prompt programmatically. The CLI exits after completion", nonzero "if the run is interrupted or the model returns a completely empty final response", 130 and 143 on signals. `--output-format=json` "outputs JSONL: one JSON object per line"; the record schema for `-p` runs is not documented. `--session-id ID` resumes an exact session; `--no-ask-user`; `--allow-tool`/`--deny-tool`/`--allow-all-tools`; `--model`; `--max-ai-credits` is a soft cap per response ([command reference](https://docs.github.com/en/copilot/reference/copilot-cli-reference/cli-command-reference)). No exit code or JSON field for a limit is documented. |
| ACP | `copilot --acp` (stdio by default, `--port` for TCP), NDJSON; "ACP support in GitHub Copilot CLI is in public preview and subject to change". `session/new` carries the working directory and MCP servers only; effort and tool filters are fixed at server start. Slash commands are sent as prompt text, and "informational commands such as `/usage` or `/context` return their output without invoking the model" ([ACP server](https://docs.github.com/en/copilot/reference/copilot-cli-reference/acp-server)). `session/load`, `session/resume`, model selection and quota over ACP are not mentioned. |
| Sign-in | `copilot login` or `/login`, browser or device code. The OAuth token is kept in the OS keychain "under the service name `copilot-cli`", or with consent in plaintext `~/.copilot/config.json` when no keychain exists. Precedence: `COPILOT_GITHUB_TOKEN`, `GH_TOKEN`, `GITHUB_TOKEN`, then the stored login; "An environment variable silently overrides a stored OAuth token" ([authenticate Copilot CLI](https://docs.github.com/en/copilot/how-tos/copilot-cli/set-up-copilot-cli/authenticate-copilot-cli)). |
| Several accounts | "You can log in with multiple accounts, and the CLI will remember the last-used account"; `/user list` and `/user switch` (same page). `COPILOT_HOME` "replaces the entire `~/.copilot` path", which holds settings, `session-state/` and `session-store.db` ([configuration directory](https://docs.github.com/en/copilot/reference/copilot-cli-reference/cli-config-dir-reference)). Whether a separate `COPILOT_HOME` also separates the keychain login is not said. |
| Limits in structured form | Rate limits are "temporary"; wait and retry ([usage limits](https://docs.github.com/en/copilot/concepts/rate-limits)). No status code, error code or field is documented for either a rate limit or spent credits. When credits are exhausted a person can "Upgrade your plan" or set a budget for additional usage ("What happens if I exceed my included AI credits?", [usage-based billing](https://docs.github.com/en/copilot/concepts/billing/usage-based-billing-for-individuals)). |
| Usage read that costs nothing | `/usage` over ACP, as text, without a model call (ACP page). The Copilot SDK's `account.getQuota` returns `quotaSnapshots` with `entitlementRequests`, `usedRequests`, `remainingPercentage` and `resetDate`; `session.quota.*` are marked experimental ([SDK usage and billing](https://docs.github.com/en/copilot/how-tos/copilot-sdk/features/usage-and-billing)). The SDK runs its own runtime, "separate from the Copilot CLI" ([github/copilot-sdk](https://github.com/github/copilot-sdk), MIT). REST billing usage endpoints exist under `/users/{username}/settings/billing/…` but apply "if the user has purchased their own Copilot plan" ([billing usage](https://docs.github.com/en/rest/billing/usage)). `copilot_internal/user` is not documented. |
| Terms | One person "may maintain no more than one free Account"; "a single login may not be shared by multiple people"; "You may not share API tokens to exceed GitHub's rate limitations" ([Terms of Service](https://docs.github.com/en/site-policy/github-terms/github-terms-of-service), effective 2026-04-27). The Acceptable Use Policies forbid "excessive automated bulk activity" ([acceptable use](https://docs.github.com/en/site-policy/acceptable-use-policies/github-acceptable-use-policies)). Programmatic and CI use is a documented path ([run the CLI programmatically](https://docs.github.com/en/copilot/how-tos/copilot-cli/automate-copilot-cli/run-cli-programmatically)). |
| Licence | Not open source: the "GitHub Copilot CLI License" grants a licence to install and run, no modification ([LICENSE.md](https://github.com/github/copilot-cli/blob/main/LICENSE.md)). macOS, Linux and Windows. |

### Copilot Free

| Question | Answer |
|---|---|
| Command-line agent | Included: "All plans include Copilot CLI and the Copilot app"; the Free column marks Copilot CLI and Agent mode as included ([plans for individuals](https://docs.github.com/en/copilot/concepts/billing/individual-plans)). No Free-specific limit on `-p` or `--acp` is documented. |
| Allowance | "Copilot Free and Copilot Student both have an allowance of AI credits and access to models through auto model selection only. Copilot Free includes 2000 code completions per month" ([usage-based billing](https://docs.github.com/en/copilot/concepts/billing/usage-based-billing-for-individuals)). **The size of Free's credit allowance is not published**; the plans table says only "An allowance of GitHub AI Credits". No chat message count is stated. |
| Models | Auto model selection only (same pages). A route cannot name a model on Free. |
| At the allowance | Not documented for Free: no message, status, code or reset field is described, and whether Free can buy more is not said. The documented reset is the first of the month, 00:00 UTC. |
| Usage read | The REST billing endpoints cover purchased plans only. `/usage` over ACP and the SDK's `account.getQuota` are the candidates; what they report on Free is unknown. |
| Free-specific terms | One free account per person. A second Free account to get more allowance is both against GitHub's terms and against looptender's rule that it never creates or rotates identities to avoid limits. |

**Is a Copilot route worth building on Free alone? No, not beyond a stand-in
check.** A route on Free has one account (a second is not allowed), one
unnamed model (auto only), an allowance of unpublished size, and no documented
signal when it runs out. That is a route looptender can start and stop, but it
cannot be a dependable fallback, and switch-back has nothing to read. The one
cheap step with lasting value is the stand-in protocol check in stage 1 below,
because it reuses the shared ACP runner and answers the open questions for any
later paid plan.

### The GitHub Copilot app and the CLI

The GitHub Copilot app is "a desktop application purpose-built for
agent-driven development": a "My Work" view of agent sessions, each in its own
git worktree, with cloud sessions that can be steered from any Copilot client.
"The app is built on GitHub Copilot CLI" and "is available for all Copilot
plans" ([GitHub Copilot app](https://docs.github.com/en/copilot/concepts/copilot-surfaces/github-copilot-app));
it reached all users, "This includes users on Copilot Free", on 2026-07-07
([changelog](https://github.blog/changelog/2026-07-07-github-copilot-app-available-to-all/)).

Not documented: whether installing the app puts `copilot` on `PATH`, and
whether the app and the CLI share `~/.copilot` and the `copilot-cli` keychain
login. The app's only documented programmatic entry is deep links; it has no
documented headless or ACP surface.

**The CLI is what looptender could supervise**, through `copilot --acp`. The
app is a person's interface, like an IDE chat: looptender cannot start, resume
or stop its sessions through a documented interface. If the app and the CLI
turn out to share sessions (`/chronicle` reads both, per
[agent sessions](https://docs.github.com/en/copilot/how-tos/github-copilot-app/agent-sessions)),
a loop started by looptender might later show up in the app, which is a
display bonus, not a control path.

### The capability row it would get

Proposed for a "GitHub Copilot ACP" column of the [matrix](../adapters.md#matrix),
after stage 2 below. Nothing is built; every cell is a target, and its
evidence would start at `fixture`.

| Behaviour | Copilot ACP, after stage 2 | Condition |
|---|---|---|
| Observe state, stop and owned cancellation | yes | Shared ACP runner |
| First route (primary) | yes | Shared runner profile; primary-only like Antigravity at first |
| Recover a failed turn: exact session resume | partial | `--session-id` is documented for the CLI; over ACP, only if `initialize` advertises `loadSession` or `resume` (unknown) |
| Structured error classes, limit detection | missing | No limit error is documented; needs the stand-in run and one real limit answer |
| Refusals continue, restrictions hold | partial | Any unmapped error is `unknown` and holds |
| Permission prompts | yes | ACP `requestPermission` is documented; the runner's hold applies; never `--allow-all-tools` or `--allow-all` unless the person set them |
| Handoff away from it | missing | Needs the limit class |
| Handoff to it, switch-back | missing | On Free, no named model and no usage reading; not proposed |
| Probes | partial | `initialize` and `session/new` without a prompt; `/usage` is a text answer, not a structured probe |
| Quota readings | missing | `/usage` is text; SDK `account.getQuota` is structured but is a second runtime; decide after stage 1 |
| Context window reading | missing | SDK `session.usage_info` has `tokenLimit`; over ACP, unknown |
| Lanes | missing | Not by this change; portable lanes would reuse the ACP contract |

### Staged plan

| Stage | What | Size | Needs |
|---|---|---|---|
| 0 | This note | XS | — |
| 1 | **Stand-in protocol check**, as for [Grok Build](grok-build-acp.md#how-the-stand-in-runs-were-made): `copilot --acp --stdio` under a loopback-only sandbox with a test `COPILOT_HOME` and no login. Record `initialize` (resume, `loadSession`, any quota capability), the authentication step, `session/new`, a permission request, and what the CLI does when a stand-in answers 429 or 402, if it can be pointed at one (`GH_HOST`/`COPILOT_GH_HOST` are documented for enterprise hosts; whether they move inference is unknown). | S | The owner's word to install the CLI (or to use the one the app installs), on this computer |
| 2 | **Copilot profile on the shared ACP runner**, first route only: launch `copilot --acp --stdio`; refuse to launch when `COPILOT_GITHUB_TOKEN`, `GH_TOKEN` or `GITHUB_TOKEN` is set, because each silently replaces the person's stored login; map only the limit frames stage 1 and a real answer prove, every other error `unknown`; model identity "auto" unless the plan names one. | M | Stage 1; a first turn, an exact resume and a stop on a scratch project with the owner's word |
| 3 | **Usage reading**: choose between `/usage` (text, so display only, never a limit decision) and the SDK's `account.getQuota` (structured, a second runtime). Use the documented monthly reset only as a display hint. | S–M | A paid plan or a reading that means something on Free |
| 4 | **Handoff away and several accounts**: a typed limit moves the loop to the person's next route. A second Copilot account through `COPILOT_HOME` only for an account the person already holds (for example a personal plan and an organisation seat), never a second Free account. | S | A real limit answer; whether `COPILOT_HOME` separates the keychain login |

### What needs a live check with the owner's word

1. Whether the app installs `copilot` on `PATH`, and whether the app and the
   CLI share the login and sessions. The owner can check after installing
   the app; looptender would run only `copilot --version` and `--help`.
2. Installing the CLI for stage 1, if the app does not provide it.
3. A first turn, an exact resume and a stop through ACP on a scratch project,
   signed in by the owner.
4. What a real limit looks like. Not to be provoked by spending the
   allowance on purpose; recorded if it happens in normal use.
5. Whether a second `COPILOT_HOME` keeps a separate login or shares the
   keychain entry.

### ACP protocol gaps

None found. The open points are in Copilot's ACP server (no documented
resume, model selection or quota capability), not in the protocol, which
already has `session/load`, `session/resume`, session configuration options
and the unstable quota extension. So nothing was sent to the ACP contributor
coordinator.
