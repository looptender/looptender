# Studio Work tab: thin native chat and diff surface (design)

Status: **decided on 2026-12-08**. The owner approved all five decisions below
as recommended, with Decision 3 updated so Slice 1 starts with **ACP
(`agy acp`) first** alongside Claude Code and `raw.fallback`, followed by Codex
and Grok Build. Nothing here is built yet. This document amends the
link-out-only transcript rule in [Looptender Studio](own-interface.md) and
[Studio Work tab](work.md) to add a thin, supervision-focused chat and diff
surface inside the **Work** tab, while keeping authoring out of Studio and
preserving every supervision invariant in [Architecture](../architecture.md).

## 1. Product boundary

**Sharpest rule: own supervision, never own authoring.**

Looptender Studio's Work tab should let a person monitor, steer, approve,
review, and hand off running loops and lanes—especially from a phone over
Tailscale—without turning Studio into an IDE.

| Owns (supervision) | Never owns (authoring) |
| --- | --- |
| Streaming transcript: assistant text, user messages, and collapsed 1-line tool-call summaries (expandable on demand) | File editor or inline code editing |
| Reply / steer box with **interrupt** (stop current turn) and **queue next message** | Language server (LSP), code navigation, or diagnostics |
| Approve / deny prompts for tool permissions and agent questions | Terminal emulator or interactive worktree shell |
| Read-only unified diff per lane, changed file list, and branch / PR / CI status with deep link to GitHub | Git staging, committing, rebasing, or merging |
| Lane header: provider, account, model, quota / reserve burn, and explicit **Checkpoint & continue on X** action | Free-form model/provider picker outside configured routes |

**Escape hatch:** every loop and lane detail view keeps an explicit **Open in
native IDE / CLI** action (for example, opening the harness session or the
lane's worktree path locally) whenever the person wants to author or debug
directly.

## 2. Architecture and invariants

### Canonical provider-neutral event log

Studio does not bind its UI to any single harness's wire format. Instead, the
core maintains a **canonical, provider-neutral event log** per lane or
supervised session, populated by isolated per-provider adapters:

- **Providers:** Claude Code, Codex, ACP / Antigravity, and Grok Build.
- **Canonical event types (minimal set):** `turn.started`, `turn.ended`,
  `message.user`, `message.assistant.delta` / `message.assistant`,
  `tool.call` (with 1-line structured summary and optional collapsed payload),
  `tool.result`, `permission.requested` (with risk class and action digest),
  `permission.resolved`, `question.requested`, `question.resolved`, and
  `raw.fallback`.
- **Degraded raw-view fallback:** when an adapter encounters an unrecognised
  event shape, a version bump, or incomplete schema fields, it emits a bounded
  `raw.fallback` event rather than dropping data or crashing the stream. Studio
  renders it in a clearly marked collapsed raw drawer so the person is never
  blinded during CLI or protocol drift.
- **Per-provider contract tests:** each provider adapter carries deterministic
  fixture-based contract tests alongside `internal/adapter/conformance` to
  catch CLI JSONL or ACP schema drift before release.
- **Provider terms and auth boundaries:** adapters use only the routes,
  accounts, and credentials the person already configured. Looptender never
  copies credentials, rotates identities, or alters permission/safety flags
  beyond the configured route.

### Strict separation from supervision (`AGENTS.md` invariant)

Adding a canonical event log for Studio does not relax Looptender's core
supervision boundary:

- **`internal/decide` and checks stay blind to transcript text.** Automatic
  supervision, error classification, holds, and route decisions continue to
  read only structured signals (exit codes, HTTP status, typed provider
  status/error fields, Git progress metadata). The canonical event log is never
  imported by `internal/decide` or `internal/supervise` ticks.
- **Two consumers only:** (1) the person's Studio UI (streaming/on-request
  read, never bundled into `api/v2/snapshot`), and (2) an explicit,
  person-confirmed checkpoint/handoff in Slice 3.
- **Safeguards and precedence unchanged:** a refusal, policy block, or account
  restriction never triggers failover or route switching; it holds for a
  person. Stop and pause continue to win over every other rule on the next
  check.
- **No repository writes:** Slice 2 reads the lane's worktree and branch via
  read-only Git inspection; Looptender never edits, commits, pushes, or merges
  repositories (outside the existing `lanes spawn` worktree creation).

### Remote security (Tailscale + passkey)

Remote access extends [Studio remote access](remote.md) without weakening any
guarantee:

- **Transport and session isolation:** served only over the existing remote
  listener (embedded Tailscale transport or `tailscale serve` fallback, never
  public / Funnel) with the `__Host-lt_remote` passkey session cookie,
  allow-listed tailnet logins, and existing rate limits.
- **Step-up passkey confirmation:** every remote approval carries a fresh
  WebAuthn user-verified passkey assertion bound to the specific
  `permission.requested` or `question.requested` digest, loop/lane ID, and
  session. Destructive or elevated approvals (for example, shell execution,
  writes outside the worktree, network/external side effects, or checkpoint &
  handoff) are explicitly badged as elevated-risk and always require fresh
  step-up passkey confirmation.
- **No remote approval bypass:** there is no "approve all", "trust session", or
  remote permission-mode escalation. Restricting actions (deny, interrupt,
  pause, stop) require only the active remote session, matching `remote.md`.
- **Audit without prose:** every remote approval, denial, interrupt, reply, and
  handoff appends one metadata line to `remote-audit.jsonl` (UTC time, paired
  device name, credential hash, tailnet login, loop/lane ID, action, outcome),
  never recording transcript text, prompt bodies, or secrets.

### ACP gap-feedback hook

ACP / Antigravity is an evolving protocol. When building or maintaining ACP
adapters for this surface, any concrete protocol or schema gap—such as missing
structured tool-call summaries, missing permission risk metadata, unclear
interrupt/queue semantics, or absent turn-boundary markers—must be routed to
the ACP contributor coordinator (`acp/memory/OPERATIONS.md`, Current block) as
a concrete gap report rather than papered over with fragile prose heuristics in
Looptender. While a gap is open, the adapter degrades cleanly to `raw.fallback`
or disables the affected capability in its contract.

## 3. Three-slice build order

Each slice is a standalone set of reviewed core + Studio pull requests. Later
slices depend on earlier ones; each slice is usable on its own.

### Slice 1 — Read & Approve (remote-first)

Goal: let a person read a live lane/loop and unblock it from their phone over
Tailscale.

- **Core:** canonical event log schema and bounded mode-`0600` per-lane
  storage (separate from `state.json`); isolated adapters for **ACP
  (`agy acp`) first** (with the ACP gap-feedback hook) alongside Claude Code
  and degraded `raw.fallback`, followed by Codex and Grok Build; per-provider
  contract tests in CI; Studio API v2 streaming/read endpoints for the event log
  plus `prepare` / `confirm` endpoints for approve, deny, interrupt, and
  queue-next-message (with passkey step-up on the remote listener).
- **Studio:** Work detail gains a **Transcript** panel with streaming assistant
  and user messages, collapsed 1-line tool summaries (expandable), inline
  approve/deny cards (elevated-risk badge + **Confirm with passkey** remotely),
  and a single-line reply/steer box with **Interrupt** and **Queue** controls.
  Phone layout tested at 390 px and 320 px over Tailscale + passkey.

### Slice 2 — Diff & PR

Goal: let a person verify what a lane changed before approving, replying, or
handing off.

- **Core:** read-only per-lane unified diff and changed file list from the
  lane's worktree/branch (size-bounded, never mutating Git state); structured
  branch, PR, and CI check status (opt-in per repository, reusing existing
  GitHub structured-API patterns); lane header projection combining provider,
  account, model, and structured quota/reserve burn (showing a dash, never
  guessing, when a harness reports no usage).
- **Studio:** Work detail gains the **Lane header** (provider, account, model,
  quota/reserve burn, **Open in native IDE / CLI** escape hatch) and a
  read-only **Diff & PR** view (file list, unified diff viewer, PR/CI badge,
  and deep link to GitHub).

### Slice 3 — Turn-Boundary Checkpoint & Handoff

Goal: let a person move work cleanly to another configured route when an
account's reserve runs low or a provider stalls, without mid-turn corruption.

- **Core:** explicit **Checkpoint & continue on X** action, permitted **only at
  a clean turn boundary** (refused mid-turn; if a turn is running, the person
  must wait or explicitly interrupt first). Builds a bounded handoff packet
  from the canonical event log summary, Cortex memory pointers (written by
  Looptender from config without reading memory prose for decisions), and the
  current diff summary.
- **Trigger order:** manual person-initiated trigger first. Later, an opt-in
  reserve-burn threshold may surface a **Suggest checkpoint** banner in the
  lane header, which still requires explicit person confirmation (and fresh
  passkey step-up remotely) before creating or starting anything.
- **Conversation-creation invariants:** follows existing caps, spacing (where
  applicable), opt-in route boundaries, and hold-on-unknown-outcome rules;
  never creates accounts, never retries an unknown start, and never triggers on
  refusals or policy blocks.

## 4. Owner decisions

Decided on 2026-12-08: owner approved all five decisions as recommended, with
Decision 3 updated to start with ACP (`agy acp`) first alongside Claude Code
and `raw.fallback`.

1. **Amend the Studio no-transcript boundary.**
   - **Decided (a):** Amend `docs/design/own-interface.md` and
     `docs/design/work.md` to allow this thin supervision chat + diff surface
     in the Work tab, keeping the hard ban on authoring tools (editor, LSP,
     terminal) and keeping `internal/decide` strictly blind to transcript text.
   - *(Alternative not chosen: (b) keep Studio link-out-only for transcripts
     and limit Work to structured state and `report.md`.)*
2. **Remote passkey step-up scope.**
   - **Decided (a):** Match `docs/design/remote.md` — restricting actions
     (deny, interrupt, pause, stop) need only the active remote passkey
     session; every remote approval (with elevated-risk badging for
     destructive/elevated tool prompts), reply/steer message, and
     checkpoint/handoff requires a fresh passkey check, with no session-wide
     "approve all" bypass.
   - *(Alternative not chosen: (b) require a fresh passkey check only for
     destructive/elevated approvals and checkpoint/handoff.)*
3. **Slice 1 adapter rollout order.**
   - **Decided (updated from recommendation):** Ship the canonical event log,
     degraded `raw.fallback`, and **ACP (`agy acp`) first** (routing concrete
     protocol or schema gaps to `acp/memory/OPERATIONS.md`) alongside Claude
     Code in Slice 1, followed by Codex and Grok Build in follow-up Slice 1
     PRs.
   - *(Alternative not chosen: (b) block Slice 1 release until all four
     adapters pass contract tests.)*
4. **Canonical event log persistence and privacy.**
   - **Decided (a):** Persist the canonical event log in a separate,
     versioned, mode-`0600`, size-bounded per-lane file outside `state.json`,
     redacted of known secret patterns, excluded from `api/v2/snapshot` and
     diagnostic bundles, and never read by `internal/decide`.
   - *(Alternative not chosen: (b) stream directly from provider logs on
     demand without persisting a canonical log.)*
5. **Slice 3 checkpoint & handoff confirmation model.**
   - **Decided (a):** Manual person-triggered checkpoint at a clean turn
     boundary first, followed by an opt-in reserve-burn banner that suggests a
     checkpoint but always requires explicit person confirmation (and passkey
     step-up remotely).
   - *(Alternative not chosen: (b) allow automatic reserve-triggered checkpoint
     & handoff at a turn boundary without per-action confirmation once opted
     in.)*

## 5. Acceptance criteria (for subsequent implementation PRs)

- **Boundary:** Studio Work ships no file editor, LSP integration, or terminal
  emulator, and keeps an **Open in native IDE / CLI** action.
- **Isolation:** `internal/decide` and supervision ticks have zero imports or
  reads of the canonical event log; a table/architecture test enforces this.
- **Contracts:** each shipped provider adapter passes fixture contract tests
  covering normal turns, collapsed tool summaries, permission prompts, and
  unknown-event `raw.fallback` degradation.
- **Remote security:** fixture tests verify that remote approvals, replies, and
  handoffs refuse missing/replayed/wrong-digest passkey assertions, that no
  bypass exists, and that `remote-audit.jsonl` records metadata with no prose
  or secrets.
- **Mobile & live acceptance:** Studio browser tests pass at 390 px and 320 px
  (light and dark); live acceptance on a real phone over a real tailnet against
  a fictional loop stays explicitly marked open until run by a person.
