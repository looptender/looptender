# ACP adoption strategy, Apache-2.0 conformance CLI, and universal ACP Registry client

**Status: proposed — needs owner decision**

Owner decisions required before any implementation, repository creation, or upstream publication begins:

1. **Apache-2.0 split:** approve extracting an independent `acp-unattended-profile` specification and standalone `acp-check` conformance CLI under Apache-2.0 (separate repository, zero dependency on SUL-1.0 Looptender core).
2. **Upstream ACP publication:** approve coordinating and submitting upstream ACP RFD/extension proposals (Tracks A–C below) through the `acp-focused-contributions` coordinator. Nothing is published upstream until the owner gives explicit approval.
3. **Release phasing:** confirm whether Phase 1 (`acp-check`) and Phase 2 (Universal ACP Registry supervisor client under [K4](../roadmap.md#runner-kit-one-contract-for-every-command-line-agent)) target `v0.7.0` / `v0.8.0`, with Phase 3 (optional supervising proxy/sidecar) deferred until after Phase 1–2 and ACP v2 stabilization.

> **Source grounding note:** Statements in this document about Looptender's current ACP runner, conformance suite, capability matrix, roadmap, and licensing are grounded in this repository (`internal/adapter/conformance/`, `internal/adapter/runner/`, `internal/adapter/capability/`, `docs/adapters.md`, `docs/antigravity.md`, `docs/cursor.md`, `docs/roadmap.md`, and `LICENSING.md`). Statements about the external ACP ecosystem (ACP Registry `registry.json`, ACP v1/v2 roadmap, `session/load`, `session/resume`, `session/list`, `usage_update`, Quotas & Limits draft, Discussion #2235, and Discussion #1233) are **external research input to verify against current upstream specifications before implementation**, not audited claims of this repository.

---

## 1. Problem and unoccupied wedge

### What ACP addresses vs. what unattended supervision needs

*External research input to verify before implementation:* The Agent Client Protocol (ACP) standardizes Editor ↔ Agent connectivity over JSON-RPC 2.0 (typically stdio) and session continuity primitives such as `session/new`, `session/load`, `session/resume`, `session/list`, and `usage_update`. That solves the interactive editor integration problem: one editor can speak to many agents without per-agent CLI glue.

Unattended supervision has a different operational surface that interactive editor connectivity does not cover:

| Concern | Interactive editor connectivity (ACP baseline) | Unattended supervision requirement (Looptender wedge) |
| --- | --- | --- |
| **Durable holds across restarts** | Interactive client stays alive while a person answers a permission prompt. | The supervisor process or device may restart while a turn is waiting on a person. Looptender currently checkpoints `acp-prompt-reserved.json`, `acp-needs-user.json`, and `acp-hold-adopted.json` (`internal/adapter/runner/antigravity_acp_hold.go`) so an awaiting-user hold survives restart and never replays a prompt. |
| **Typed error taxonomy** | Today in this repository, [DR7](../roadmap.md#upstream-drift) records that the ACP runner speaks `protocolVersion: 1` and ACP supplies no general limit, quota, or authentication class. | A supervisor needs machine-readable distinction between `transient`, `rate_limit`, `quota`, `auth`, and `policy_refusal` without reading prose. In current source, `antigravity_acp_protocol.go` classifies `stopReason: "refusal"` and `-32003` (only when `initialize` advertised quota), and `grok_acp.go` classifies `-32003` only with advertised quota or vendor-specific `_x.ai/session_notification` (`retry_state.error_type == "rate_limited"`); `-32603` stays `unknown`. |
| **No silent exit-0 on limits or truncated streams** | An interactive user notices a truncated reply or silent failure immediately. | Unattended loops must never mistake a rate-limited exit 0 or a stream without a terminal event for a healthy idle turn ([DR5](../roadmap.md#upstream-drift), `failed-is-not-healthy` in `internal/adapter/conformance/conformance.go`). |
| **Spend and send bounds** | Interactive prompts are human-paced. | Unattended loops require per-episode and loop-wide send caps, metered daily spend limits, idle spacing, and strict precedence of `stop` and `pause` over every other rule. |
| **Metadata-only, zero-transcript auditability** | Editors display full conversation transcripts. | Looptender never reads transcript text to make a supervision decision; routing, holds, and audit logs rely strictly on structured protocol fields, exit codes, and capability declarations. |

### Why this is a durable wedge

Every agent that adopts ACP reduces the per-agent transport boilerplate Looptender has to maintain (the goal of [K4](../roadmap.md#runner-kit-one-contract-for-every-command-line-agent)). At the same time, interactive protocol adoption alone does not make an agent safe to run unattended overnight. Defining a vendor-neutral **Unattended Reliability Profile** plus an executable conformance check lets agent authors verify unattended-safe behavior on their own terms, while keeping Looptender focused on fleet supervision, routing, approvals, and zero-transcript operations.

---

## 2. Clean licensing and architecture split

Looptender is source-available under the [Sustainable Use License 1.0](../../LICENSING.md). As [LICENSING.md](../../LICENSING.md#open-boundary-pledge) states, an agent or tool that makes itself supervisable without incorporating Looptender's implementation does not require a commercial agreement. However, agent vendors and open-source ACP maintainers will not adopt a conformance test suite or protocol profile that lives inside a source-available repository.

The cleanest boundary is a strict two-part split, matching the existing [owner decision item](../roadmap.md#delivery-priorities-after-roadmap-reassessment) in `docs/roadmap.md`:

### Part A — Apache-2.0 (`acp-unattended-profile` + standalone `acp-check` CLI)

- **Repository & license:** Separate public repository (or paired spec + Go module) licensed under **Apache-2.0**, with **zero import or code dependency on SUL-1.0 Looptender core**.
- **Scope:** Observable black-box protocol behavior over ACP JSON-RPC 2.0 only. No supervisor state machine, no routing, no account switching, no Studio UI.
- **Privacy & ecosystem posture:** Diagnostic reports are **private and local by default** (stdout or local JSON file). Compatibility badges are **opt-in and self-published** by agent maintainers who choose to run the suite in their own CI — never a public vendor-shaming leaderboard.
- **Direct mapping from existing repository conformance checks (`internal/adapter/conformance/`):**

| Existing Looptender check (`conformance.go` / `antigravity_test.go`) | Standalone `acp-check` profile test | What it verifies on the wire |
| --- | --- | --- |
| `failed-is-not-healthy` (`ExitNonZero`, `MissingTerminal`, `Crashed`, [DR5](../roadmap.md#upstream-drift)) | `dr5-no-silent-failure` | Non-zero exit after `stopReason: "end_turn"`, abrupt EOF before a terminal response, or a rate-limited failure returning exit 0 with no terminal result is flagged as unhealthy failure, never idle. |
| `exact-resume` + `send-once` | `restart-safe-resume` | After `session/new` returns `sessionId`, terminating the client process and reconnecting with `session/resume` (or `session/load` where declared) continues that exact `sessionId` rather than silently minting a new conversation. |
| `stop-own-work` | `clean-cancel-and-exit` | Sending `session/cancel` during an in-flight `session/prompt` yields a bounded `cancelled` stop reason (or clean process exit) within the cancel timeout without stranding child processes. |
| `hang-is-cut` + `bounded-output` + `never-guess` | `bounded-framing-and-timeout` | Oversized JSON-RPC frames (e.g., >1 MiB, matching `antigravityACPFrameLimit`), non-JSON stdout noise, and hung handshakes/turns fail closed within configured bounds. |
| `structured-errors-only` (`FailedProse`, `FailedStderr`, `FailedUnmapped`) | `structured-error-classification` | Prose on stderr or inside generic JSON-RPC `error.message` (even text mentioning "rate limit" or "429") is never treated as a typed limit; only declared structured error codes / `_meta` fields classify. |
| `waiting-on-person` (`antigravity_acp_hold.go`) | `structured-permission-wait` | When an agent emits `session/request_permission` and the client cancels or defers it, the agent settles cleanly and does not silently treat denial as healthy completion. |
| [P8](../roadmap.md#delivery-priorities-after-roadmap-reassessment) refusal handling (`FailedUnmapped` / `stopReason: "refusal"`) | `refusal-distinct-from-limit` | A `stopReason: "refusal"` or `policy_refusal` error is cleanly distinct from `rate_limit` / `quota`, verifying that a supervisor can enforce P8 (refusals and account restrictions never route around to another route). |
| `declared-matches` + `writes-stay-inside` + [DR8](../roadmap.md#upstream-drift) | `capability-honesty-and-hygiene` | Every capability advertised in `initialize.result.agentCapabilities` (such as `sessionCapabilities.resume` or quota support) matches observed behavior; test runs do not mutate protected directories outside the scratch workspace. |

### Part B — SUL-1.0 (Looptender core)

Everything that constitutes the unattended operations layer stays in `looptender/looptender` under SUL-1.0:

- **Universal ACP Registry supervisor client:** generalizes the existing ACP runner (`internal/adapter/runner/antigravity_runner.go`, `antigravity_acp_protocol.go`, `antigravity_acp_hold.go`, `acp_quota.go`, `grok_acp.go`) into the shared K4 protocol transport with registry-assisted configuration.
- **Studio fleet control plane:** loop/lane inspection, Work view, Accounts, route configuration, and local/remote status views.
- **Preferred routes & metered routing:** cross-provider fallback ordering, switch-back, reserve-aware timing, and metered daily spend caps.
- **Durable human-only approvals & OS presence gates:** `looptender-presence` confirmation, remote passkey step-up, and sealed away-mode policies.
- **Zero-transcript audit logs & signed lane records:** per-device signing keys and structured event timelines.

---

## 3. Sequenced delivery plan

Delivery follows a strict three-phase sequence: **Conformance CLI → ACP Registry Client → Optional Proxy**. Each phase delivers standalone value and gates the next.

### Phase 1: Apache-2.0 ACP Unattended Conformance CLI (`acp-check`)

*Proposed target: parallel track during `v0.7.0`, unlocked by Owner Decisions 1 and 2.*

1. **Executable test matrix:**
   - Ships as a single static Go binary (`acp-check`) with subcommands `acp-check list`, `acp-check run -- <agent-cmd...>`, and `acp-check self-test`.
   - Implements the 8 profile test groups in Section 2, divided into:
     - **Live-safe probe tier (zero model spend where supported):** `initialize` capability inspection, framing/hygiene checks, and invalid-session refusal check.
     - **Staged fault & lifecycle tier (against a stand-in or scratch workspace):** `dr5-no-silent-failure`, `restart-safe-resume`, `clean-cancel-and-exit`, `bounded-framing-and-timeout`, `structured-error-classification`, `structured-permission-wait`, `refusal-distinct-from-limit`, and `capability-honesty-and-hygiene`.
2. **Stand-in fixtures:**
   - Includes a deterministic mock ACP agent binary (mirroring `internal/adapter/conformance/antigravity_test.go` and the fault-injection controls in `internal/adapter/conformance/faults_test.go`) so `acp-check self-test` proves every check catches the exact fault it guards against.
   - Example fictional agent command in docs/tests: `example-agent acp --stdio` running in `/tmp/example-scratch` with fictional accounts like `operator@example.com`.
3. **Output contract:**
   - **Machine-readable JSON (`--json`, `schemaVersion: 1`):** case ID, contract summary, outcome (`pass` | `fail` | `skipped` | `unsupported`), negotiated `protocolVersion`, advertised capability flags, and bounded diagnostic reason. Never emits prompts, transcripts, credentials, environment variables, or personal filesystem paths.
   - **Human summary (default):** concise table of pass/fail/skipped counts with actionable remediation lines per failure.
   - **Exit codes:** `0` all applicable checks passed; `1` one or more checks failed; `2` invocation or configuration error.
4. **CI integration:**
   - Agent maintainers can run `acp-check` in GitHub Actions against their own stand-in or staging build.
   - Looptender's own CI can invoke `acp-check` (zero-spend tier) as part of [DR2](../roadmap.md#upstream-drift) nightly upstream canary checks.
5. **Private-first and opt-in badge policy:**
   - `acp-check` makes no network calls and uploads nothing.
   - An opt-in badge format (`ACP Unattended Profile v1 — self-tested on <agent-version>, <date>`) is documented for maintainers who choose to display it in their own README. Looptender never publishes third-party fail lists.

### Phase 2: Universal ACP Registry Supervisor Client (in Looptender core)

*Proposed target: `v0.7.0` / `v0.8.0` under [K4](../roadmap.md#runner-kit-one-contract-for-every-command-line-agent), [DR7](../roadmap.md#upstream-drift), and [DR8](../roadmap.md#upstream-drift).*

1. **Generalize the existing ACP runner (K4):**
   - Extract the shared ACP worker, checkpointed interaction hold (`antigravity_acp_hold.go`), framing bounds (`antigravity_acp_protocol.go`), and RFC 3339 reset parser (`acp_quota.go`) out of `Antigravity` / `ACPProfileGrok` into a named shared ACP transport runner (`adapter: acp` or profile-backed transport) while keeping existing `antigravity` and `cursor` (`cursor.transport: acp`) configurations and fixtures intact.
2. **Safe consumption of the official ACP Registry manifest (`registry.json`):**
   - *External research input to verify before implementation:* Verify the official ACP Registry schema, signature/checksum guarantees, and release cadence before writing the parser.
   - **Explicit person selection:** `looptender init` or Studio may read a bundled or explicitly refreshed registry snapshot to present known ACP agents as choices, but never auto-enrolls an agent or starts a loop without person confirmation.
   - **Pinned and verified launch commands:** Persist the resolved executable path, arguments, and inspected version/capability fingerprint into the loop's configuration or tested-versions record ([DR1](../roadmap.md#upstream-drift)). Reject shell metacharacters and unverified command templates.
   - **No auto-installing or auto-updating unknown binaries:** Consistent with `AGENTS.md` ("never extends its own reach") and `docs/roadmap.md` ("Pinning, installing or updating provider CLIs" is out of scope), Looptender never runs `npx`, `uvx`, `curl | sh`, or package-manager downloads on the user's behalf. If a selected registry agent is not installed locally, `init` and `doctor` print the agent's documented install instructions and stop.
3. **ACP v1 + v2 capability and version negotiation:**
   - Start with `protocolVersion: 1` (already implemented in `antigravity_acp_protocol.go`) and follow [DR8](../roadmap.md#upstream-drift): check advertised `agentCapabilities` (such as `sessionCapabilities.resume`, `sessionCapabilities.load`, quota/error extensions) rather than hardcoding version heuristics.
   - Add ACP v2 negotiation only after the v2 specification is finalized and verified with stand-in fixtures.
4. **Fail-closed fallback to `unknown`:**
   - When an ACP agent does not advertise structured error classification or quota metadata (the [DR7](../roadmap.md#upstream-drift) baseline), every non-refusal failure maps to `decide.ErrorUnknown` and **never triggers failover**.
   - Refusals (`stopReason: "refusal"` or future structured `policy_refusal`) always obey P8: stay on the current route and hold/escalate to a person, never route around.

### Phase 3: Optional Supervising ACP Proxy / Sidecar (deferred)

*Proposed target: post-`v0.8.0`, deferred until after Phase 1–2 ship and ACP v2 stabilizes. Requires a separate owner decision because `docs/roadmap.md` currently lists any proxy outside the account router as [deliberately out of scope](../roadmap.md#deliberately-out-of-scope).*

If an editor or host environment wants Looptender supervision alongside an interactive ACP session without giving up its native UI, an optional local stdio proxy/sidecar could sit between the host client and the ACP agent. Any future design must satisfy four strict invariants:

1. **Strict frame ordering:** Forward JSON-RPC requests, responses, and `session/update` notifications in exact arrival order; never reorder, coalesce, or drop stream frames.
2. **Transparent bidirectional callbacks:** Forward agent-to-client callbacks (`fs/*`, `terminal/*`, `session/request_permission`) untouched, preserving request IDs and never widening filesystem or sandbox permissions.
3. **Single permission authority (no duplicate prompts):** Either the interactive host owns `session/request_permission` (while the sidecar only observes metadata and records a hold state) or Looptender owns unattended cancellation/hold — never both prompting the user simultaneously or auto-answering behind the host's back.
4. **Additive sidecar, not IDE replacement:** The sidecar observes structured protocol events (metadata only, zero transcript reading) to surface holds, spend bounds, and health in Studio. It does not replace native IDE panels and does not claim [K6](../roadmap.md#runner-kit-one-contract-for-every-command-line-agent) attachment to existing graphical IDE chats that do not speak ACP through the sidecar.

---

## 4. Upstream ACP alignment tracks

These three tracks are designed to be coordinated with the `acp-focused-contributions` coordinator. **All upstream posts, RFDs, and PRs are held until the owner explicitly approves publication.**

*External research input to verify before drafting upstream submissions:* Confirm current status, maintainers, and active schema details of ACP's Quotas & Limits draft, Discussion #2235, and Discussion #1233 before writing any RFD text.

### Track A — Vendor-neutral `_meta` error classification

Complement ACP's Quotas & Limits discussions (external reference to verify: Discussion #2235) with a minimal, optional `_meta` error object on JSON-RPC error responses to `session/prompt`, `session/new`, `session/resume`, and `authenticate`:

```json
{
  "_meta": {
    "unattended": {
      "errorClass": "rate_limit",
      "retryable": true,
      "retryAfterSeconds": 120,
      "resetsAt": "2026-12-19T05:00:00Z"
    }
  }
}
```

- **Closed `errorClass` enum:** `transient` | `rate_limit` | `quota` | `auth` | `policy_refusal`.
- **Direct mapping to Looptender:** Replaces vendor-specific heuristics (such as Grok Build's `_x.ai/session_notification` `retry_state` or Antigravity's out-of-band `/usage` polling for mid-turn errors) with one vendor-neutral structured signal.
- **Fail-closed default:** Unknown or omitted `errorClass` values map to `unknown` and never trigger failover. `policy_refusal` maps to `refused` / `restricted` and never triggers failover (P8).

### Track B — Durable hold requirements for `session/suspend` / `session/await_resumption`

Feed Looptender's unattended hold experience (`internal/adapter/runner/antigravity_acp_hold.go` and [saved interaction hold](../antigravity.md#saved-interaction-hold)) into upstream session suspension discussions (external reference to verify: Discussion #1233):

- **Process-restart persistence:** A suspended session waiting on human approval or input must remain resumable by `sessionId` even if the client process exits and restarts hours later.
- **Opaque hold identity & operator attribution:** Carry an opaque `holdId` (never transcript prose) and record which operator or host resolved it, so a supervisor can distinguish an unanswered hold from an explicit person resume.
- **Approval expiry:** Support an optional `expiresAt` timestamp (RFC 3339) so stale permission requests fail closed rather than executing long after context has changed.
- **Idempotent resume semantics:** Resuming a turn after a hold must never silently replay the original prompt or mint a fresh session if the suspended session is gone.

### Track C — ACP Unattended Reliability Profile

Publish the Apache-2.0 behavioral contract and `acp-check` conformance suite (Section 2 & Phase 1) as an optional companion profile for ACP agents that intend to run unattended in CI, background loops, or scheduled jobs — without imposing unattended requirements on interactive-only editors or agents.

---

## 5. Safety, privacy, and non-goals

1. **Zero transcript reading:** Neither `acp-check` nor Looptender's ACP supervisor client reads prompt text, assistant prose, or tool outputs to classify errors, detect waiting states, or trigger routing. Every supervision decision comes from structured JSON-RPC fields, exit codes, and declared capabilities.
2. **Never extending reach:** Looptender never installs, updates, or executes unapproved binaries from a remote registry without explicit owner action; never creates accounts, signs in automatically, or copies/refreshes provider credentials; and never widens an agent's sandbox or permission mode beyond what the person configured.
3. **P8 refusals and restrictions are never routed around:** A `policy_refusal`, `stopReason: "refusal"`, or account restriction holds or continues strictly on the current route for a person to review. Treating refusals as non-routable is an **auditable compliance feature** for both providers and enterprise operators, not an obstacle to work around.
4. **No multi-account ToS evasion framing:** Routes represent accounts the person already holds and is entitled to use. Neither the conformance profile nor the ACP Registry client promotes account rotation, identity disguise, or provider-limit evasion.
5. **Explicit non-goals:**
   - No public vendor-shaming leaderboard or unsolicited third-party compatibility scores.
   - No scraping of graphical IDE windows or claiming IDE-chat attachment without a documented protocol interface ([K6](../roadmap.md#runner-kit-one-contract-for-every-command-line-agent)).
   - No silent auto-approval of `session/request_permission` requests in `acp-check` or the default ACP supervisor client.
   - No request-path proxy or sidecar in Phase 1 or Phase 2.

---

## 6. Concrete owner decision checklist

Reply yes/no to each item to unlock Phase 1 and set the guardrails for Phase 2–3 and upstream alignment:

1. **Apache-2.0 profile & CLI repo:** Approve creating a separate Apache-2.0 repository for `acp-unattended-profile` and the standalone `acp-check` CLI (zero dependency on SUL-1.0 Looptender core), keeping `LICENSING.md` for Looptender core unchanged?
2. **Private-first / opt-in badge policy:** Confirm that `acp-check` produces local private reports by default with zero telemetry, and that any compatibility badge is strictly opt-in and self-published by agent maintainers?
3. **Phase 1 phasing (`v0.7.0`):** Approve building Phase 1 (`acp-check` + mock stand-in + CI integration) as a parallel track targeting `v0.7.0`?
4. **Phase 2 phasing (`v0.7.0` / `v0.8.0`):** Approve building the Universal ACP Registry supervisor client in Looptender core under [K4](../roadmap.md#runner-kit-one-contract-for-every-command-line-agent) (explicit person selection, no auto-installing binaries, fail-closed `unknown` fallback)?
5. **Phase 3 deferral:** Confirm that the optional supervising ACP proxy/sidecar remains deferred until after Phase 1–2 ship and ACP v2 stabilizes, requiring a separate owner decision before changing the out-of-scope proxy boundary in `docs/roadmap.md`?
6. **Upstream ACP publication (Tracks A–C):** Approve drafting upstream ACP RFD/extension proposals with the `acp-focused-contributions` coordinator (and confirm whether each submission still requires a per-post owner review before publishing)?
