# Grok Build through ACP

Status: research, 2026-12-11. Nothing here is built. This note answers whether
Grok Build (formerly Cursor; its identifiers in looptender stay `cursor`) can be
driven through ACP the way Antigravity is, so that one ACP runner serves both;
what that path gives that the headless path does not; and how a loop can switch
between two Grok Build subscriptions. It recommends a plan.

Evidence marks:

- **[docs]**: the user guide installed with the CLI (`grok` 1.0.106: agent mode,
  headless mode, sessions, authentication, custom models, configuration
  reference).
- **[help]**: the CLI's own `--help` text.
- **[observed]**: stand-in runs on macOS arm64, described in
  [How the stand-in runs were made](#how-the-stand-in-runs-were-made). Every run
  used a test `GROK_HOME`, a made-up login and a loopback-only sandbox. No
  request reached a provider and nothing was signed in.

Anything unmarked is this note's reasoning.

## Summary

- **Yes, Grok Build has an ACP server.** `grok agent stdio` speaks ACP v1 over
  stdio [docs][help][observed]. `initialize` advertises `loadSession`, and
  `sessionCapabilities` with `resume`, `list` and `close` [observed].
  Antigravity's runner requires that exact-resume capability, and Grok Build
  has it.
- **ACP carries a structured limit signal that the headless path lacks.** With
  the stand-in answering 429, the ACP prompt request failed with JSON-RPC error
  `-32003` `"Rate limited"`. Grok's extension notifications reported
  `stop_reason: "rate_limit"` and `retry_state` with
  `error_type: "rate_limited"` [observed]. With Grok's own retries cut to one,
  a 503, 529, 500 and 403 each ended in `-32603 "Internal error"` carrying
  `http_status`, with stop reason `error` [observed]. So through ACP only a 429
  is a rate limit, which is narrower than Grok's `StopFailure` hook class, where
  503 and 529 also count as `rate_limit` [docs]. Headless mode, at the same
  429, wrote only an error message and exited 1, with no class [observed].
- **The current Antigravity gate cannot drive Grok Build unchanged.** It fails
  closed at three points: Grok asks for an `authenticate` call before
  `session/new` (seen with the made-up external login); it sends `_x.ai/*`
  notifications throughout; and the gate treats any error answer to the prompt
  as malformed. The fix is a small protocol profile on the shared runner, not a
  second runner.
- **The existing `cursor` adapter is now pointed at a different program.** On
  the machine inspected, `agent` on `PATH` resolves to the Grok binary
  (`agent --version` prints `grok 1.0.106 …`), not to the Cursor CLI
  `2026.09.18-9a7762b` the adapter was inspected against [observed]. That build
  rejects `agent status --format json` with a usage error (exit 2) [observed],
  so `doctor`'s login check cannot pass, and the version is not an inspected one.
- **Switching at launch between two logins works through `GROK_HOME`, but not
  inside a conversation.** Each login lives in its own home [docs]. A session
  created under one home cannot be listed, resumed or loaded under another
  [observed]. So a switch at launch starts a fresh session.
- **G1 from the [router design](router.md#grok-build) holds for an external-auth
  login.** With `--cli-chat-proxy-base-url` set to a loopback address, the
  session sent its bearer token and its inference (`POST /responses`) there,
  over plain HTTP/1.1 [observed]. Whether a grok.com browser or device-code
  login behaves the same is still open.
- **Recommendation:** drive Grok Build through the shared ACP runner, and switch
  subscriptions at launch through `GROK_HOME` account directories. Keep the
  router profile (switching inside a conversation) as a later, gated stage.
  [Plan](#recommended-plan) below.

## Does `grok` have an ACP server mode?

| Question | Answer |
|---|---|
| Entry point | `grok agent [OPTIONS] stdio`; also `serve` (WebSocket, `127.0.0.1:2419` by default, secret token), `headless` (relay) and `leader` [help]. The docs also show `grok … acp` [docs], but `acp` is not in the help's command list [help]. Use `agent stdio`. |
| Agent options | `--model`, `--reasoning-effort`, `--always-approve`, `--agent-profile`, `--plugin-dir`, `--leader`/`--no-leader`, `--cli-chat-proxy-base-url`, `--xai-api-base-url`, `--debug-file` [help]. |
| Background service | `--no-leader` "Start[s] a new agent even when config enables leader mode" [help]. All stand-in runs used it, and their logs name the in-process `shell` route, not Grok's background service [observed]. |
| `initialize` | `protocolVersion: 1`; `agentCapabilities.loadSession: true`; `promptCapabilities` (image, embedded context); `mcpCapabilities` (http, sse); `sessionCapabilities: {list, resume, close}`; `authMethods` (one entry, id `grok.com`, in the stand-in setup); `_meta` with the agent version, the model list with `currentModelId`, and `x.ai/*` capability flags [observed]. |
| Authentication | With an external token command, `session/new` before `authenticate` failed: `-32000 "Authentication required"`, data `"no auth method id provided"`. After `authenticate {methodId: "grok.com"}`, the result's `_meta` carried `auth_mode`, `email`, `subscription_tier`, `team_id` and similar fields (all null or `External` for the made-up login) [observed]. Whether a stored grok.com login also needs `authenticate`, and whether `authenticate` without a stored login opens a browser, is **not known**. |
| Session setup | `session/new` and `session/load` return `configOptions` for `model` and `reasoning_effort`, changed with `session/set_config_option` [docs]. `session/new` returned `sessionId` and `models.currentModelId` [observed]. |
| Resume | `session/resume` of a saved ID in the same `GROK_HOME` succeeded and returned the session's models [observed]. `session/list` listed it with its `cwd` [observed]. |
| Streaming | Standard `session/update` with `agent_message_chunk`, `agent_thought_chunk`, `tool_call`, `tool_call_update`, `plan` [docs]. Only `session_info_update` arrived in the stand-in runs, because no model answered [observed]. |
| Extension traffic | Notifications without an id, under `_x.ai/`: `session/setup`, `session_notification`, `session/prompt_complete`, `mcp/*`, `models/update`, `settings/update`, `queue/changed`, `sessions/changed`, `announcements/update` [observed]. No `_x.ai/` request (one carrying an id) arrived [observed]. |
| Permission requests | "Permission prompts when the session is not always-approve"; an ACP session with no mode set "starts in ask mode" [docs]. `session/request_permission` was **not observed**: no tool call ran without a model. Its shape is unverified. |
| Always-approve | `--always-approve`, or `_meta.yoloMode: true` on `session/new`, `session/load` or `session/resume` [docs]. looptender would set neither. |

### `stopReason` values and errors at a limit

| Case | What came back |
|---|---|
| Normal turn | `end_turn` [docs]. Headless JSON also documents `max_tokens`, `hook_blocked` and `hook_stopped`, and says "New stop reasons may be added; treat one you do not recognize as not a success" [docs]. |
| 429 from the inference endpoint, JSON body | The prompt request got JSON-RPC error `{"code": -32003, "message": "Rate limited", "data": "API error (status 429 Too Many Requests): …"}`. Before it: `_x.ai/session_notification` `retry_state` (`type: "retrying"`, `error_type: "rate_limited"`, `max_retries: 15`), then `type: "exhausted"`, `is_rate_limited: true`; then `turn_completed` with `stop_reason: "rate_limit"` and the same error; then `_x.ai/session/prompt_complete` with `stopReason: "rate_limit"` [observed]. |
| 429, empty body | The same code, message and stop reason, so the class follows the HTTP status, not the body text [observed]. |
| 503 | `retry_state` with `error_type: "api"` and `max_retries: 50`; no `rate_limited` flag [observed]. With the default retries the run outlasted the client, so a second run set `[models] max_retries = 1`. |
| 503, 529, 500, 403 with one retry | Each: `retry_state` `type: "failed"`, `error_type: "api"`; `turn_completed` `stop_reason: "error"`; the prompt request got `{"code": -32603, "message": "Internal error", "data": {"message": "API error (status N …)", "http_status": N}}` [observed]. Never `-32003`. |
| Retry time | Grok retries on its own before it reports. A 429 carrying `retry-after: 3600` was reported after about 124 seconds; one without `retry-after` after about 2 seconds [observed]. The reset time does not appear in any field [observed]. |
| Grok's `StopFailure` hook | Classes `rate_limit`, `authentication_failed`, `invalid_request`, `server_error`, `max_output_tokens`, `unknown`; "Capacity errors (503/529) classify as `rate_limit`" [docs]. The ACP error code does not follow that class [observed]. |
| Headless `--output-format json` at the same 429 | `{"type":"error","message":"rate_limit_error: stand-in limit","cwd":…}` and exit 1 [observed]. The message is the stand-in's own body text. |
| Headless `stream-json` at the same 429 | A `retry` line (`subtype: "starting"`), no `result` line, error text on stderr, exit 1 [observed]. |

**What is still unknown:** what the real provider sends when a SuperGrok or
Grok Build plan window runs out. It could be a 429 like the stand-in's, or
another status, and a 429 may also mean a short burst limit rather than a
spent window. The `-32003` mapping is real; what a real 429 means is not. Until
one real limit answer has been seen, the class is "rate limited, reset
unknown", not "window spent until T".

**ACP quota extension.** ACP's unstable quota extension (`unstable_quota`),
now in the Claude Code and Codex ACP adapters, fails a limit-stopped turn
with the same `-32003`, carrying `data: {poolId, meterId, resetsAt}`. Grok
Build does not use it in the recorded runs: its `initialize` advertises no
`quota` capability (only `loadSession`, `promptCapabilities`,
`mcpCapabilities`, `sessionCapabilities` with `list`, `resume` and `close`,
and `auth`) [observed], and every `-32003` it sent had a plain string as
`data` ("API error (status 429 Too Many Requests): …") [observed]. The runner
still reads `data.resetsAt` strictly: an object whose `resetsAt` is an RFC
3339 time in the future becomes a limit with that reset, which the ordinary
limit-wait rules then use. Anything else (a string, a number, a past or
malformed time, no `resetsAt`) keeps the reset unknown. That reader is
profile-neutral (`internal/adapter/runner/acp_quota.go`), so any ACP agent on
the shared runner can use it. A later `quota/status` reader belongs there too,
asked only when `initialize` advertises `quota`, and never as a model request.

## What the `cursor` adapter lacks, and what ACP would close

The adapter runs `agent -p --output-format stream-json [--model M] [--resume=ID]`
([Grok Build CLI supervision](../cursor.md)). The [table](../cursor.md#why-cursor-is-not-a-fallback-candidate)
of what keeps it from being a fallback, set against the ACP path:

| Gap in the headless adapter | Through ACP | Closed? |
|---|---|---|
| No failure classes: every failure is `unknown` | JSON-RPC `-32003` and `stop_reason: "rate_limit"` for a 429 only; 403, 500, 503 and 529 are `-32603` with `http_status` [observed] | **Mostly**: structured, but what a real limit looks like is unverified |
| No structured model identity (the stream names a display name) | `models.currentModelId` on `session/new`/`session/resume`, and `configOptions` [observed][docs]. The headless `init` record now also carries an ID (`"model":"grok-4.6"`) [observed] | **Yes** |
| No account bound to a turn | One process per `GROK_HOME`; `authenticate` returns `auth_mode`, `email` and `subscription_tier` [observed, null values for the made-up login] | **Partly**: per launch, not per turn; real values unverified |
| No check without a model request | `initialize`, `authenticate` and `session/new` made no inference request; the stand-in saw `GET /user`, `/models` and `/settings` only [observed] | **Yes**, for login and model availability; not for remaining quota |
| No permission bridge: approvals are refused silently | Permission requests reach the client [docs]; the runner's hold already cancels and holds for a person | **Yes**, once the request shape is observed |
| Limit reset time | Not in the error [observed]; `grok usage --json` "needs Grok's background service" [help] | **No** |
| Lanes | Neither path. ACP is what [portable lanes](native-lanes.md) are being validated on, so a Grok lane would reuse that contract | Not by this change |
| Handoff and fallbacks | Need the limit class (above) and a second login (below) | **Enabled, not built** |

Grok also merges MCP servers and hooks found in the person's other tool
settings into an ACP session, even when the client passes `mcpServers: []`
[observed]: the stand-in session tried to start servers it found in local
configuration, and ran a session-start hook. That is Grok's own configuration
at work, not something looptender adds. It means a Grok loop's tools are the
person's, as they would be in the TUI.

## Switching between two Grok Build logins

### At launch, through `GROK_HOME`

- `GROK_HOME` (default `~/.grok`) holds "config, auth, sessions, skills,
  plugins, and logs" [docs]. The login is `auth.json` in that home [docs].
- Connecting a second login: the person runs `GROK_HOME=<new folder> grok login`
  (or `--device-auth`) themselves [help][docs], then adds a catalog entry:
  `accounts add --provider cursor --selection explicit_directory --account-dir <folder>`.
  Today the catalog takes only `externally_managed` for Grok Build
  ([accounts](../accounts.md)), so accepting `explicit_directory` is a small
  change.
- **A session does not follow a login across homes.** The same session ID that
  resumed in its own home was absent from `session/list` in a second home, and
  `session/resume` and `session/load` there failed with
  `-32603 "Path not found."`, `code: "FS_NOT_FOUND"` [observed]. Sessions are
  stored under the home [docs]. Copying a session folder between homes is not
  documented, and it would be a transfer of conversation state, so it is not
  proposed.
- So a switch at launch means a fresh session on the other login, which the
  loop's task prompt continues: the same shape as a handoff to a fallback today.
  It needs no endpoint, no token read and no provider cooperation.

### Inside a conversation, through the router (G1)

The [router design](router.md#grok-build) asked for a stand-in check of G1: does
any setting send subscription inference, with its login, to a local address?

| Setting | Result |
|---|---|
| `--cli-chat-proxy-base-url http://127.0.0.1:P` on `grok agent` [help], or `[endpoints] cli_chat_proxy_base_url` in `config.toml` [docs] (used for the headless runs, where the flag is not accepted) | **Holds for an external-auth login.** Everything the session needed went there with `Authorization: Bearer <the made-up token>`: `GET /user`, `/models`, `/settings`, `/bundle/archive`, `/subagents/bundle`, and inference as `POST /responses` [observed]. Client headers included `x-xai-token-auth: xai-grok-cli` and `x-grok-client-version` [observed]. |
| `--xai-api-base-url` (a second stand-in port) | Received nothing in the same run [observed]. |
| Transport | HTTP/1.1 over plain TCP to an `http://` base URL: no TLS, no HTTP/2 preface, no `Upgrade` [observed]. HTTP/2 against an `https://` front was not tried. |
| A grok.com browser or device-code login | **Not tested.** The made-up login came from `auth_provider_command` (`auth_mode: "External"`), the documented way to supply a token without signing in [docs]. A grok.com login may take another route: the docs name a "SuperGrok route" with its own short-lived xAI token file [docs]. |

The router path would keep the conversation and swap the login per request, but
it still needs G1 on a real grok.com login, then G3 (reading `auth.json` without
refreshing it), G4 (naming the account and conversation in the request), G5
(a real limit answer) and a provider check like X4 for Codex. That is many more
open points than switching at launch.

## Recommended plan

The path with the fewest caveats is **ACP for the turn, `GROK_HOME` for the
account.** Every step uses documented features, needs no credential read, and
each open point fails closed.

| Stage | What | Size |
|---|---|---|
| 0 | Record the binary change in [cursor.md](../cursor.md): `agent` can now be the Grok binary, which the inspected contract does not cover. `doctor` already reports the version as not inspected. | XS, docs, in this PR |
| 1 | **Grok Build ACP profile on the shared runner.** Reuse the detached runner, checkpoint, saved interaction hold and stop. Add a per-agent protocol profile to the gate instead of a copy: (a) launch `grok agent --no-leader stdio`, never `--always-approve`; (b) an optional `authenticate` step with the advertised method id, gated (below); (c) ignore `_x.ai/*` notifications that carry no id, within a frame count bound, and fail closed on any `_x.ai/*` request; (d) map a prompt error `-32003` to a typed `rate_limited` observation with an unknown reset, and every other error to `unknown`; (e) take model identity from `currentModelId`. Fixtures replay the observed frames; conformance declares structured errors `yes` for this adapter. Keep `adapter: cursor` and its configuration keys; choose ACP with a launch setting. | M (gate profile and mapping S, fixtures and conformance M) |
| 2 | **Switching at launch.** Accept `explicit_directory` for `cursor` in the catalog, launch with that entry's `GROK_HOME`, and let a `rate_limited` observation move the loop to the next route in the person's order, starting a fresh session there. Lift "Grok Build is rejected as a fallback" for ACP launches only, with a probe made of `initialize`, `authenticate` and `session/new` (no model request). | S–M |
| 3 | **Usage reading.** `grok usage --json` for a reset time and windows. On 1.0.106 it refuses on the shell route and reads only through Grok's background service ([the check](../cursor.md#grok-usage-on-1-0-106)), so it waits for a Grok release or the person's opt-in to that service. | S, after one reading |
| 4 | **Router profile** (switching inside a conversation): only after G1 on a real grok.com login and G3 to G5 hold. | L, gated |

Rename `Antigravity*` gate types to neutral ACP names only as a separate
mechanical change, if at all.

### What stays unknown without a usage reading

- When a limited subscription resets: the error has no reset field [observed].
  A loop on a limited route can only be marked limited until a later probe or
  turn succeeds.
- Whether a real 429 is a spent window or a short burst limit.
- How much of a window is left before the limit: no warning before it is hit.

### What a person must opt in to

- Each additional login: the person creates the folder and signs in there with
  the official tool. looptender never runs `grok login`.
- The `authenticate` call, until it is shown that, with a stored login, it does
  not start a sign-in. Until then the adapter stops with a hold before
  `authenticate` if the home has no stored login, and never calls `grok login`.
- Grok's background service, if usage readings are wanted (stage 3; see [the usage check](../cursor.md#grok-usage-on-1-0-106)).
- Fallback order and caps, as for every provider. A refusal, policy block or
  account restriction is not `-32003` and never moves the loop.
- Permission mode stays the person's Grok configuration; looptender never sets
  `--always-approve` or `yoloMode`.

### Gates before stage 1 ships

Update, 2027-01-01: looptender never sends `authenticate`, so gate 3 no longer
applies, and the [live check](../cursor.md#grok-live-check-1-0-116) met gate 1
and gate 2 except for a stop.

1. A real `session/request_permission` frame, observed in a scratch project.
2. A first turn, an exact resume and a stop, on a real login (the owner's word,
   as for the [C4 walkthrough](../cursor.md#live-walkthrough-c4)).
3. Whether `authenticate` is needed, and safe, with a stored grok.com login.

## How the stand-in runs were made

- The CLI ran under `sandbox-exec` with outbound network denied except
  `localhost` and unix sockets. Attempts to reach the provider failed with
  `Operation not permitted` in Grok's own log, so the sandbox held.
- A fresh `GROK_HOME` per run; `env -i` with only `HOME` and `PATH`.
- The made-up login was an `auth_provider_command` script that printed a
  fictional token. No `auth.json` was read or written by hand.
- A raw TCP stand-in on `127.0.0.1` recorded each request's line, its header
  names and whether the bearer equalled the fictional token (never the value),
  and answered 429 (with and without a JSON body), 403, 500, 503 or 529.
- A small ACP client sent `initialize`, `authenticate`, `session/new`,
  `session/prompt`, `session/list`, `session/resume` and `session/load`, and
  answered any permission request with `cancelled`.
- Not done: any request to a provider, any sign-in, starting Grok's background
  service, and any run against a real login.
