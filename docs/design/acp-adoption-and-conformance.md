# ACP adoption strategy, Apache-2.0 conformance suite, and universal ACP Registry client

**Status: proposed — needs owner decision**

Owner decisions required before any implementation, repository creation, or upstream publication begins:

1. **Apache-2.0 conformance path (`acp-tck` vs. companion repo):** choose whether to (a) contribute an unattended-supervision profile directly to the existing Apache-2.0 `agentclientprotocol/acp-tck`, or (b) create a separate Apache-2.0 supervisor-grade conformance CLI repository layered on top of `acp-tck` (zero dependency on SUL-1.0 Looptender core, never duplicating basic `acp-tck` checks).
2. **Upstream ACP publication:** approve coordinating and submitting upstream ACP RFD/extension proposals (Tracks A, B1, B2, and C below) through the `acp-focused-contributions` coordinator. Nothing is published upstream until the owner gives explicit approval.
3. **Release phasing:** confirm whether Phase 1 (unattended conformance profile / CLI) and Phase 2 (Universal ACP Registry supervisor client under [K4](../roadmap.md#runner-kit-one-contract-for-every-command-line-agent)) target `v0.7.0` / `v0.8.0`, with Phase 3 (optional supervising proxy/sidecar aligned with `docs/rfds/proxy-chains.mdx`) deferred until after Phase 1–2 and ACP v2 stabilization.

> **Source grounding note:** Statements in this document about Looptender's current ACP runner, conformance suite, capability matrix, roadmap, and licensing are grounded in this repository (`internal/adapter/conformance/`, `internal/adapter/runner/`, `internal/adapter/capability/`, `docs/adapters.md`, `docs/antigravity.md`, `docs/cursor.md`, `docs/roadmap.md`, and `LICENSING.md`). Upstream ACP references were checked against `agentclientprotocol/agent-client-protocol` `main` at `0514d64f` on `2026-12-19T02:38Z` (plus `agentclientprotocol/acp-tck` active as of `2026-12-17` and `agentclientprotocol/registry`); open RFDs and v2 drafts remain subject to upstream change and must be re-verified before implementation or submission.

---

## 1. Problem and unoccupied wedge

### What ACP addresses vs. what unattended supervision needs

ACP standardizes Editor ↔ Agent connectivity over JSON-RPC 2.0 (typically stdio), session continuity (`session/new`, `session/load`, `session/resume`, and merged v2 `docs/rfds/v2/session-resume-replay.mdx`), agent discovery (`agentclientprotocol/registry` and merged `docs/rfds/acp-agent-registry.mdx`), and quota/auth surfaces (`docs/rfds/quotas-and-limits.mdx`, `docs/rfds/get-auth-state.mdx`).

Unattended supervision has a distinct operational surface that interactive editor connectivity does not cover on its own:

| Concern | ACP upstream state (as of `0514d64f`, 2026-12-19) | Unattended supervision requirement (Looptender wedge) |
| --- | --- | --- |
| **Durable holds across restarts** | No wire-level durable hold today. When an agent discards a session, `session/resume` fails with **`-32002`**. Open Discussion `#1233` (0 maintainer replies, no RFD PR yet) narrowed to cooperative pause/park (`session/suspend` / `session/await_resumption`) and explicitly excludes persistence across `session/load`, operator identity, and approval expiry. | The supervisor process or device may restart while a turn waits on a person. Looptender checkpoints `acp-prompt-reserved.json`, `acp-needs-user.json`, and `acp-hold-adopted.json` (`internal/adapter/runner/antigravity_acp_hold.go`) so an awaiting-user hold survives restart, never replays a prompt, and **fails closed on `-32002`** rather than falling back silently to `session/new`. |
| **Typed error taxonomy** | Merged RFD **#2316** + **#3069** (`unstable_quota`) + **#3074** (`docs/rfds/quotas-and-limits.mdx`) shipped `quota: {}`, `quota/status`, `quota/status_update`, and **`-32003` (`QuotaExceeded`)** with `QuotaExceededErrorData { poolId, meterId, resetsAt }` (RFC 3339 `resetsAt`), plus **`-32000` (`AuthRequired`)** and `auth/status` (`docs/rfds/get-auth-state.mdx`), already shipping in `claude-agent-acp` (`#1802`/`#1821`) and `codex-acp` (`#865`). General error classification is open in **PR #2755** + **PR #2773** (separate typed JSON-RPC error codes, including a policy-refusal/account-restriction class distinct from quota) and **PR #2756** (v2 persisted `failure` history entries). | A supervisor must distinguish `rate_limit`/`quota` (`-32003`), `auth` (`-32000`), transient errors, and `policy_refusal` / account restriction without reading prose. In current Looptender source, `acp_quota.go` already parses `-32003` + RFC 3339 `resetsAt` and `grok_acp.go` uses `-32000`, while `antigravity_acp_protocol.go` reads `stopReason: "refusal"` and unclassified `-32603` stays `unknown` ([DR7](../roadmap.md#upstream-drift)). |
| **No silent exit-0 on limits or truncated streams** | Basic stdio lifecycle and transport hygiene are covered by `agentclientprotocol/acp-tck`, not unattended silent-failure modes. | Unattended loops must never mistake a rate-limited exit 0 or a stream without a terminal event for a healthy idle turn ([DR5](../roadmap.md#upstream-drift), `failed-is-not-healthy` in `internal/adapter/conformance/conformance.go`). |
| **Spend and send bounds** | Interactive prompts are human-paced. | Unattended loops require per-episode and loop-wide send caps, metered daily spend limits, idle spacing, and strict precedence of `stop` and `pause` over every other rule. |
| **Metadata-only, zero-transcript auditability** | Editors display full conversation transcripts. | Looptender never reads transcript text to make a supervision decision; routing, holds, and audit logs rely strictly on structured protocol fields, exit codes, and capability declarations. |

### Why this is a durable wedge

Every agent that adopts ACP and ships the merged quota/auth surfaces reduces the per-agent transport glue Looptender has to maintain ([K4](../roadmap.md#runner-kit-one-contract-for-every-command-line-agent)). At the same time, interactive protocol adoption alone does not make an agent safe to run unattended overnight. Focusing our Apache-2.0 conformance work strictly on **supervisor-grade unattended reliability** — layered on top of `acp-tck` rather than duplicating it — lets agent authors verify unattended-safe behavior while keeping Looptender focused on fleet supervision, preferred routes, human approvals, and zero-transcript operations.

---

## 2. Clean licensing and architecture split

Looptender is source-available under the [Sustainable Use License 1.0](../../LICENSING.md). As [LICENSING.md](../../LICENSING.md#open-boundary-pledge) states, an agent or tool that makes itself supervisable without incorporating Looptender's implementation does not require a commercial agreement. However, agent vendors and open-source ACP maintainers will not adopt a conformance profile or test suite that lives inside a source-available repository.

The cleanest boundary is a strict two-part split, matching the existing [owner decision item](../roadmap.md#delivery-priorities-after-roadmap-reassessment) in `docs/roadmap.md`:

### Part A — Apache-2.0 (supervisor-grade unattended profile & conformance checks)

- **Relationship to `agentclientprotocol/acp-tck`:** `agentclientprotocol/acp-tck` (Apache-2.0, Python, active as of `2026-12-17`) already tests basic stdio ACP `initialize`, session lifecycle, prompts, cancellation, error handling, and transport hygiene. **We do not duplicate basic `acp-tck`.** Instead, the owner chooses between:
  - **Option 1A (upstream profile in `acp-tck`):** contribute an opt-in unattended-supervision profile directly to `agentclientprotocol/acp-tck` under its existing Apache-2.0 license, or
  - **Option 1B (companion Apache-2.0 CLI):** publish a standalone Apache-2.0 supervisor-grade conformance CLI (separate repository, zero dependency on SUL-1.0 Looptender core) that assumes basic `acp-tck` compliance and tests only the unattended-supervision contract.
- **Privacy & ecosystem posture:** Diagnostic reports are **private and local by default** (stdout or local JSON file). Compatibility badges are **opt-in and self-published** by agent maintainers who choose to run the suite in their own CI — never a public vendor-shaming leaderboard.
- **Direct mapping from existing repository conformance checks (`internal/adapter/conformance/`) to supervisor-grade ACP checks:**

| Existing Looptender check (`conformance.go` / `antigravity_test.go`) | Supervisor-grade ACP check (layered above basic `acp-tck`) | What it verifies on the wire |
| --- | --- | --- |
| `failed-is-not-healthy` (`ExitNonZero`, `MissingTerminal`, `Crashed`, [DR5](../roadmap.md#upstream-drift)) | `dr5-no-silent-failure` | Non-zero exit after `stopReason: "end_turn"`, abrupt EOF before a terminal response, or a rate-limited failure returning exit 0 with no terminal result is flagged as unhealthy failure, never idle. |
| `exact-resume` + `send-once` | `fail-closed-resume-and-config` | After `session/new` and client restart, `session/resume` continues the exact `sessionId` and preserves configured `configOptions` (model/effort) without silent drift; when the session is discarded, the agent returns **`-32002`** and the client fails closed rather than falling back silently to `session/new`. |
| `structured-errors-only` + `acp_quota.go` | `quota-32003-and-auth-32000` | Verifies structured **`-32003` (`QuotaExceeded`)** with RFC 3339 `data.resetsAt` (`QuotaExceededErrorData`), **`-32000` (`AuthRequired`)** + `auth/status`, and that prose on stderr or unclassified **`-32603`** never classifies as a limit. |
| [P8](../roadmap.md#delivery-priorities-after-roadmap-reassessment) refusal handling (`stopReason: "refusal"`) | `policy-refusal-fail-closed` | `stopReason: "refusal"` and future typed policy-refusal / account-restriction error codes (PR `#2755`) stay cleanly distinct from `-32003` quota errors so a supervisor never routes around a refusal or restriction. |
| `waiting-on-person` (`antigravity_acp_hold.go`) | `permission-cancel-and-hold` | When an agent emits `session/request_permission` (`docs/rfds/v2/permission-requests.mdx`) and an unattended client cancels or defers it, the turn settles cleanly without treating denial as healthy completion. |
| `send-once` + restart safety | `idempotency-across-retry` | Exercises idempotency keys (`docs/rfds/v2/idempotency-keys.mdx`) where advertised so retrying an uncertain send never duplicates side effects or prompts. |
| `hang-is-cut` + `bounded-output` + `never-guess` | `bounded-framing-and-timeout` | Oversized JSON-RPC frames (e.g., >1 MiB, matching `antigravityACPFrameLimit`), non-JSON stdout noise, and hung turns fail closed within configured bounds. |
| `declared-matches` + `writes-stay-inside` + [DR8](../roadmap.md#upstream-drift) | `capability-honesty-and-hygiene` | Advertised capabilities (`quota`, `sessionCapabilities.resume`, `auth/status`, idempotency) match observed behavior; runs do not mutate protected directories outside the scratch workspace. |

### Part B — SUL-1.0 (Looptender core)

Everything that constitutes the unattended operations layer stays in `looptender/looptender` under SUL-1.0:

- **Universal ACP Registry supervisor client:** generalizes the existing ACP runner (`internal/adapter/runner/antigravity_runner.go`, `antigravity_acp_protocol.go`, `antigravity_acp_hold.go`, `acp_quota.go`, `grok_acp.go`) into the shared K4 protocol transport backed by `agentclientprotocol/registry`.
- **Studio fleet control plane:** loop/lane inspection, Work view, Accounts, route configuration, and local/remote status views.
- **Preferred routes & metered routing:** cross-provider fallback ordering, switch-back, reserve-aware timing, and metered daily spend caps.
- **Durable human-only approvals & OS presence gates:** `looptender-presence` confirmation, remote passkey step-up, sealed away-mode policies, and Looptender-owned durable hold state (operator identity, approval expiry, create-once checkpoint records).
- **Zero-transcript audit logs & signed lane records:** per-device signing keys and structured event timelines.

---

## 3. Sequenced delivery plan

Delivery follows a strict three-phase sequence: **Supervisor-Grade Conformance → ACP Registry Client → Optional Proxy**. Each phase builds on existing upstream ACP specifications and gates the next.

### Phase 1: Apache-2.0 Supervisor-Grade Unattended Conformance (aligned with `acp-tck`)

*Proposed target: parallel track during `v0.7.0`, unlocked by Owner Decisions 1 and 2.*

1. **Non-duplicating scope relative to `acp-tck`:**
   - Basic stdio ACP `initialize`, session creation, prompt streaming, cancellation, and transport framing remain owned by `agentclientprotocol/acp-tck`.
   - Phase 1 implements only the 8 supervisor-grade checks in Section 2 (`dr5-no-silent-failure`, `fail-closed-resume-and-config`, `quota-32003-and-auth-32000`, `policy-refusal-fail-closed`, `permission-cancel-and-hold`, `idempotency-across-retry`, `bounded-framing-and-timeout`, `capability-honesty-and-hygiene`), either as an upstream profile PR to `acp-tck` (Option 1A) or as a companion Apache-2.0 Go CLI (Option 1B).
2. **Stand-in fixtures:**
   - Includes a deterministic mock ACP agent (mirroring `internal/adapter/conformance/antigravity_test.go` and the fault-injection controls in `internal/adapter/conformance/faults_test.go`) so self-tests prove every check catches the exact unattended fault it guards against (including `-32003` with/without `resetsAt`, `-32002` discarded session, `-32000` auth required, `-32603` unclassified error, `stopReason: "refusal"`, and exit-0 truncated stream).
   - Example fictional agent command in docs/tests: `example-agent acp --stdio` running in `/tmp/example-scratch` with fictional accounts like `operator@example.com`.
3. **Output contract:**
   - **Machine-readable JSON (`--json`, `schemaVersion: 1`):** case ID, contract summary, outcome (`pass` | `fail` | `skipped` | `unsupported`), negotiated `protocolVersion`, advertised capability flags, and bounded diagnostic reason. Never emits prompts, transcripts, credentials, environment variables, or personal filesystem paths.
   - **Human summary (default):** concise table of pass/fail/skipped counts with actionable remediation lines per failure.
   - **Exit codes:** `0` all applicable checks passed; `1` one or more checks failed; `2` invocation or configuration error.
4. **CI integration:**
   - Agent maintainers can run the unattended profile in CI alongside `acp-tck`.
   - Looptender's own CI can invoke the zero-spend probe tier as part of [DR2](../roadmap.md#upstream-drift) nightly upstream canary checks.
5. **Private-first and opt-in badge policy:**
   - Zero network calls and zero telemetry.
   - An opt-in badge format (`ACP Unattended Profile v1 — self-tested on <agent-version>, <date>`) is documented for maintainers who choose to display it in their own README. Looptender never publishes third-party fail lists.

### Phase 2: Universal ACP Registry Supervisor Client (in Looptender core)

*Proposed target: `v0.7.0` / `v0.8.0` under [K4](../roadmap.md#runner-kit-one-contract-for-every-command-line-agent), [DR7](../roadmap.md#upstream-drift), and [DR8](../roadmap.md#upstream-drift).*

1. **Generalize the existing ACP runner (K4):**
   - Extract the shared ACP worker, checkpointed interaction hold (`antigravity_acp_hold.go`), framing bounds (`antigravity_acp_protocol.go`), and `-32003` RFC 3339 `resetsAt` parser (`acp_quota.go`) out of `Antigravity` / `ACPProfileGrok` into a named shared ACP transport runner while preserving existing `antigravity` and `cursor` (`cursor.transport: acp`) configurations and fixtures.
   - Consume merged upstream surfaces directly where advertised: `quota: {}` / `quota/status` / `quota/status_update`, `-32003` (`QuotaExceeded` with `QuotaExceededErrorData { poolId, meterId, resetsAt }`), and `-32000` (`AuthRequired`) + `auth/status` / `auth/status_update`.
2. **Safe consumption of `agentclientprotocol/registry` (`docs/rfds/acp-agent-registry.mdx`):**
   - Consume the Apache-2.0 `agentclientprotocol/registry` manifest schema (`docs/rfds/acp-agent-registry.mdx`) from a bundled or explicitly refreshed local snapshot.
   - **Explicit person selection:** `looptender init` or Studio may present registry entries as choices, but never auto-enrolls an agent or starts a loop without person confirmation.
   - **Pinned and verified launch commands:** Persist the resolved executable path, arguments, and inspected version/capability fingerprint into the loop's configuration or tested-versions record ([DR1](../roadmap.md#upstream-drift)). Reject shell metacharacters and unverified command templates.
   - **No auto-installing or auto-updating unknown binaries:** Consistent with `AGENTS.md` ("never extends its own reach") and `docs/roadmap.md` ("Pinning, installing or updating provider CLIs" is out of scope), Looptender never executes `npx`, `uvx`, `curl | sh`, or package-manager installs from registry entries on the user's behalf. If a selected registry agent is not installed locally, `init` and `doctor` print the agent's documented install instructions and stop.
3. **ACP v1 + v2 capability and version negotiation:**
   - Start with `protocolVersion: 1` (already implemented in `antigravity_acp_protocol.go`) and follow [DR8](../roadmap.md#upstream-drift): check advertised `agentCapabilities` (`quota`, `sessionCapabilities.resume`, `auth/status`, and v2 `session/resume` + `replayFrom` / `idempotency-keys` when available) rather than hardcoding version heuristics.
4. **Fail-closed defaults:**
   - Unclassified **`-32603`** errors and omitted optional error/quota metadata map to `decide.ErrorUnknown` and **never trigger failover** ([DR7](../roadmap.md#upstream-drift)).
   - A discarded session returning **`-32002`** on `session/resume` **fails closed and holds for a person** — never silently minting a fresh conversation via `session/new`.
   - Refusals (`stopReason: "refusal"` or future typed policy-refusal / account-restriction error codes from PR `#2755`) always obey P8: stay on the current route and hold/escalate to a person, never route around.

### Phase 3: Optional Supervising ACP Proxy / Sidecar (deferred)

*Proposed target: post-`v0.8.0`, deferred until after Phase 1–2 ship and ACP v2 stabilizes. Requires a separate owner decision because `docs/roadmap.md` currently lists any proxy outside the account router as [deliberately out of scope](../roadmap.md#deliberately-out-of-scope).*

Upstream ACP already has a merged proxy architecture in **`docs/rfds/proxy-chains.mdx`** (with ecosystem implementations such as `acpr` and `symposium-acp`). Any future optional Looptender supervising sidecar must conform to `docs/rfds/proxy-chains.mdx` and enforce four strict invariants:

1. **Strict frame ordering:** Forward JSON-RPC requests, responses, and `session/update` notifications in exact arrival order; never reorder, coalesce, or drop stream frames.
2. **Transparent bidirectional callbacks:** Forward agent-to-client callbacks (`fs/*`, `terminal/*`, `session/request_permission`) untouched, preserving request IDs and never widening filesystem or sandbox permissions.
3. **Single permission authority (no duplicate prompts):** Either the interactive host owns `session/request_permission` (while the sidecar only observes metadata and records a hold state) or Looptender owns unattended cancellation/hold — never both prompting the user simultaneously or auto-answering behind the host's back.
4. **Additive sidecar, not IDE replacement:** The sidecar observes structured protocol events (metadata only, zero transcript reading) to surface holds, spend bounds, and health in Studio. It does not replace native IDE panels and does not claim [K6](../roadmap.md#runner-kit-one-contract-for-every-command-line-agent) attachment to existing graphical IDE chats that do not speak ACP through the proxy chain.

---

## 4. Upstream ACP alignment tracks

These tracks are coordinated with the `acp-focused-contributions` coordinator. **All upstream posts, RFDs, and PRs are held until the owner explicitly approves publication.**

### Track A — Typed JSON-RPC error codes (aligning with PR `#2755`, `#2773`, and `#2756`)

- **Do NOT propose a custom `_meta` error taxonomy or cite withdrawn Discussion `#2235`** (closed `Withdrawn` on `2026-11-15`; Discussion `#3012` is unupdated and largely superseded on quota by merged RFD `#2316` + `#3069` + `#3074`).
- **Consume what is already merged and shipping:** `-32003` (`QuotaExceeded` with `QuotaExceededErrorData { poolId, meterId, resetsAt }`, RFC 3339 `resetsAt` — not `retryAfterSeconds`) and `-32000` (`AuthRequired`) + `auth/status` / `auth/status_update` (`docs/rfds/get-auth-state.mdx`), already shipping in `claude-agent-acp` (`#1802`/`#1821`) and `codex-acp` (`#865`).
- **Align upstream on open PR `#2755` / `#2773` and `#2756`:** Support maintainers' direction (`benbrandt`) toward **separate typed JSON-RPC error codes** (not `_meta` and not a second `data.kind` discriminator), specifically advocating for a dedicated **policy-refusal / account-restriction** error code cleanly separated from `-32003` quota errors (so supervisors can enforce P8 without reading prose), alongside **PR `#2756`** (v2 persisted `failure` history entries across restarts). Unclassified `-32603` remains `unknown` and never routes around.

### Track B — Split durable-hold alignment (`#1233` pause/park + separate v2 durable-approvals RFD)

Because today's ACP has no wire-level durable hold (`session/resume` returns `-32002` when a session is discarded), Looptender keeps hold durability, operator identity, and approval expiry in its own local state (`internal/adapter/runner/antigravity_acp_hold.go`, [saved interaction hold](../antigravity.md#saved-interaction-hold)). Upstream alignment splits into two distinct tracks:

- **Track B1 — Cooperative pause/park (Discussion `#1233`):** Support `#1233`'s narrowed scope of acknowledged `session/suspend` (`requested -> quiescing -> suspended`) + `session/await_resumption`, delegating restore to merged v2 `docs/rfds/v2/session-resume-replay.mdx` (`session/resume` + `replayFrom`).
- **Track B2 — Separate linked v2 RFD for durable approvals/permissions:** Follow the `#1233` author's recommendation to keep persistence across `session/load`, operator identity, and approval expiry out of `#1233` and propose a separate linked v2 RFD for durable approvals/permissions:
  - Stable permission ID + immutable subject across process exit,
  - Explicit idempotency (building on merged `docs/rfds/v2/idempotency-keys.mdx`),
  - Approval expiry (`expiresAt`, RFC 3339) so stale requests fail closed, and
  - Clean integration with merged `docs/rfds/v2/permission-requests.mdx`, `docs/rfds/session-status.mdx`, and related open issues/PRs (`#3003`, `#2208`, `#2848`, `claude-agent-acp#1867`).

### Track C — Unattended-supervision conformance profile (layered on `acp-tck`)

Contribute or publish the Apache-2.0 supervisor-grade unattended conformance profile (Section 2 & Phase 1) as an optional companion to `agentclientprotocol/acp-tck`, without imposing unattended requirements on interactive-only editors or agents.

---

## 5. Safety, privacy, and non-goals

1. **Zero transcript reading:** Neither the conformance suite nor Looptender's ACP supervisor client reads prompt text, assistant prose, or tool outputs to classify errors, detect waiting states, or trigger routing. Every supervision decision comes from structured JSON-RPC error codes, fields, exit codes, and declared capabilities.
2. **Never extending reach:** Looptender never installs, updates, or executes unapproved binaries from `agentclientprotocol/registry` without explicit owner action; never creates accounts, signs in automatically, or copies/refreshes provider credentials; and never widens an agent's sandbox or permission mode beyond what the person configured.
3. **Fail-closed on `-32002` and `-32603`:** A discarded session (`-32002` on `session/resume`) holds for a person and never silently falls back to `session/new`. Unclassified `-32603` errors remain `unknown` and never trigger failover.
4. **P8 refusals and restrictions are never routed around:** A `stopReason: "refusal"` or typed policy-refusal / account-restriction error holds or continues strictly on the current route for a person to review. Treating refusals as non-routable is an **auditable compliance feature** for both providers and enterprise operators, not an obstacle to work around.
5. **No multi-account ToS evasion framing:** Routes represent accounts the person already holds and is entitled to use. Neither the conformance profile nor the ACP Registry client promotes account rotation, identity disguise, or provider-limit evasion.
6. **Explicit non-goals:**
   - No duplicating basic `agentclientprotocol/acp-tck` tests.
   - No competing custom `_meta` error taxonomy.
   - No public vendor-shaming leaderboard or unsolicited third-party compatibility scores.
   - No scraping of graphical IDE windows or claiming IDE-chat attachment without a documented protocol interface ([K6](../roadmap.md#runner-kit-one-contract-for-every-command-line-agent)).
   - No silent auto-approval of `session/request_permission` requests.
   - No request-path proxy or sidecar in Phase 1 or Phase 2.

---

## 6. Concrete owner decision checklist

Reply yes/no (or choose an option) on each item to unlock Phase 1 and set the guardrails for Phase 2–3 and upstream alignment:

1. **Apache-2.0 conformance path (`acp-tck` vs. companion repo):** Choose **Option 1A** (contribute an unattended-supervision profile upstream to Apache-2.0 `agentclientprotocol/acp-tck`) or **Option 1B** (create a separate Apache-2.0 supervisor-grade conformance CLI repo layered on top of `acp-tck`, zero dependency on SUL-1.0 Looptender core, keeping `LICENSING.md` unchanged)?
2. **Private-first / opt-in badge policy:** Confirm that conformance runs produce local private reports by default with zero telemetry, and that any compatibility badge is strictly opt-in and self-published by agent maintainers?
3. **Phase 1 phasing (`v0.7.0`):** Approve building Phase 1 (supervisor-grade unattended conformance + mock stand-in + CI/DR2 canary integration) as a parallel track targeting `v0.7.0`?
4. **Phase 2 phasing (`v0.7.0` / `v0.8.0`):** Approve building the Universal ACP Registry supervisor client in Looptender core under [K4](../roadmap.md#runner-kit-one-contract-for-every-command-line-agent) consuming `agentclientprotocol/registry`, `-32003` (`QuotaExceeded` + `resetsAt`), and `-32000` + `auth/status` (explicit person selection, no auto-installing binaries, fail-closed on `-32002` and `-32603`)?
5. **Phase 3 deferral:** Confirm that the optional supervising ACP proxy/sidecar (aligned with `docs/rfds/proxy-chains.mdx`) remains deferred until after Phase 1–2 ship and ACP v2 stabilizes, requiring a separate owner decision before changing the out-of-scope proxy boundary in `docs/roadmap.md`?
6. **Upstream ACP publication (Tracks A, B1, B2, C):** Approve coordinating upstream drafts with the `acp-focused-contributions` coordinator (PR `#2755`/`#2756` typed error codes, `#1233` pause/park, separate v2 durable-approvals RFD, and `acp-tck` unattended profile), with per-post owner review before anything is published?
