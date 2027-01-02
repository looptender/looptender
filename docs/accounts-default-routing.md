# Accounts-first default routing and personal usage reserves (design)

Status: **design decided 2026-12-07**; the owner approved all four recommendations below as written. The default account order, per-loop pin and personal reserves are in v0.5.0 ([#907](https://github.com/looptender/looptender/pull/907), [#913](https://github.com/looptender/looptender/pull/913)), fixture-tested only. This page stays as the decision record. Where it lets a person change the default account order or an account's reserve from an ordinary terminal, no command was built for it: both are changed in Studio. `looptender accounts order` changes the order of accounts and leaves the route list as it is, and `looptender timing set --reserve` sets one loop's reserve.

Today a person maintains two separate lists: the [accounts catalog](accounts.md) on the Studio Accounts page (with its own display-only drag order in `display-order.json`) and the [standard route list](routes.md) in `routes.yaml`, plus per-loop `loop.timing.reserve` settings in each loop's configuration. This design makes the Studio Accounts page the single place to set the default account priority order and per-account personal usage reserves, built directly on the existing `routes`, `timing`, and Studio API v2 plumbing.

## How it builds on existing plumbing

No parallel routing engine is introduced. Each part maps onto an existing primitive:

| Concept | Existing primitive | What changes |
| --- | --- | --- |
| Default account priority order | `display-order.json` ([accounts](accounts.md#choose-the-order-accounts-shows)) + `routes.yaml` ([standard route list](routes.md)) + route `account: <id>` binding | Reordering accounts on Studio Accounts projects onto `routes.yaml` order for routes bound to those accounts, behind one reviewed `prepare` / `confirm`. |
| Per-loop opt-out / pin | `loop.routes: standard` (`routes follow-standard`) vs `loop.fallbacks: fallbacks.yaml` (`routes own`) | Surfaced as a clear **Follows default** / **Pinned (own list)** control per loop; no new override layer. |
| Per-account personal usage reserve | `loop.timing.reserve` ([timing](configuration.md#timing)), `internal/timing` reserve rules, and `internal/poolplan`'s `100 - usedPercent >= reservePercent` rule | Stored per catalog account (0–50% slider) and evaluated against structured account/route window readings (`api/v2/snapshot` `accounts.items[].windows[]`). |
| Live-change confirmation | Studio API v2 `prepare` / `confirm` with `X-Keepgoing-Form`, `Info.person`, and `--allow-changes` ([studio-api](studio-api.md#changes)) | Reused for account-order and reserve edits, showing every affected following loop before write. |

## Default account priority order

On the Studio Accounts page (in `--allow-changes` mode, opened by a person), dragging an account card or using its ↑ / ↓ buttons edits the default account priority order.

- **Projection onto `routes.yaml`, within each provider.** Routes in `routes.yaml` that state `account: <catalog-id>` are ordered by their account's position on the Accounts page, among the places that provider's routes already hold: a Claude Code route only trades places with another Claude Code route, a Codex route with another Codex route. Moving every Codex account above every Claude Code account moves no route. Routes sharing the same account keep their relative order. Routes with no `account` binding stay where they are (and are shown as unassigned in the preview). The order between providers changes only in the default route order itself (Studio's Routes page, or `routes move`). Before this change the projection sorted bound routes across providers. A move that changes no route says so: "Moving an account across providers changes no route." Loops always use `routes.yaml` as written. The projection is written only when a person confirms an account order change in Studio. `looptender accounts order` and `routes move` leave the file and the account order out of step, and Studio shows that the order differs.
- **Applies at the next check, never mid-turn.** Because following loops resolve `routes.yaml` on each check ([loaded configuration checks](operations.md#loaded-configuration-checks)), a confirmed reorder takes effect on the next check without interrupting a running turn.
- **No silent route creation.** Accounts in the catalog that have no route in `routes.yaml` remain listed and orderable, but reordering never invents routes, signs in, or adopts unconfigured logins.
- **BB vs headless boundary.** Headless Claude Code and Codex loops can select `CLAUDE_CONFIG_DIR` or `CODEX_HOME` per route (`enter: headless`). BB selects its config directory per project, not per thread ([accounts](accounts.md#several-accounts-of-one-provider)), so reordering accounts cannot move an existing BB thread to another account in place. Cross-account moves for a BB loop still use an opt-in `enter: new_conversation` route (`routes_allow: [new_conversation]`) or an explicit transfer; same-account model/effort changes stay on `enter: same_conversation`.

## Per-loop opt-out and pin

A loop either follows the Accounts default or opts out with its own list, using the existing `routes follow-standard` and `routes own` transitions ([following it and leaving it](routes.md#following-it-and-leaving-it)):

- **Follows default (`loop.routes: standard`).** Resolves routes in the Accounts page priority order on every check.
- **Opted out / pinned (`routes own` -> `fallbacks.yaml`, or no routes).** Immune to Accounts page reorders. The loop keeps its own route list or stays pinned to its first route.
- **No silent enrollment.** Existing loops that already have `fallbacks.yaml` or no routes are never enrolled automatically. Switching a loop in or out goes through the existing per-loop `prepare` / `confirm` preview.

## Per-account personal usage reserve slider

Each account card on the Studio Accounts page adds a **Personal reserve** slider (0–50%, in 5% steps; default `0%`, meaning off).

- **Storage.** Saved in a private `account-reserves.json` file (mode `0600`) beside `accounts.json` and `display-order.json`, with a bounded audit trail (last 20 changes: from, to, caller kind, source, timestamp — matching `timing-reserve-changes.json`). Keeping it out of `accounts.json` preserves compatibility with older builds and avoids churning catalog revisions.
- **Structured readings only.** Evaluated solely from fresh structured window readings (probes and opted-in automatic selected-context usage). Missing, stale, or unreadable readings never trigger a move.
- **Precedence with `loop.timing.reserve`.** For a loop on an account, the effective reserve is `max(account_reserve, loop.timing.reserve)`: a loop can keep a stricter cushion, never weaken the account's floor.
- **Step-off and migration at turn boundaries.** When any reported window on the active account is at or projected into the personal reserve (`100 - usedPercent <= reservePercent` or projected before reset, using the pure rules in `internal/timing` and `internal/poolplan`):
  1. **Same-account step-down first.** If `loop.timing.steps` are configured on that account, step down (`projected_into_reserve` / `into_reserve_since_step_up`) and block `step_up` (`reserve_reached`).
  2. **Pre-limit handoff next.** When already at the floor (or no same-account step applies) and the loop has an eligible next route on another account whose fresh readings show room above *its* reserve, hand off at the turn boundary under the existing handoff rules (exact probe first, redundancy rule, `routes_allow: [new_conversation]` for BB new-conversation routes, caps and spacing intact).
  3. **No eligible route.** Stay or hold per the loop's existing policy; never invent capacity. As noted in [poolplan](poolplan.md), a reserve is a soft threshold against recorded readings, not a guarantee of external personal quota.
- **Return (switch-back).** A loop that stepped off for a personal reserve returns to the higher-priority account only after that account's window resets or fresh readings confirm room above the reserve plus hysteresis (e.g. +5 percentage points) so loops do not flap across a boundary.
- **Caller authority.** Raising a reserve (more conservative) is allowed for a person or the owning session; lowering a reserve is **person-only** (ordinary terminal outside BB, or a person's Studio session), matching `timing set --reserve`.

## Safety, invariants, and migration hazards

This design preserves every rule in `AGENTS.md` and [architecture](architecture.md#rules-that-do-not-bend):

- **Opt-in, capped, spaced, holds on unknown.** Conversation creation remains strictly opt-in (`routes_allow: [new_conversation]`), capped per loop, spaced at least 1 hour apart, with intent recorded before spawn; an unknown outcome counts and holds the loop for a person without retry.
- **Never bypasses provider safeguards.** A refusal, policy block, or account restriction is never a limit or reserve crossing. It never triggers a move to another account and holds for a person.
- **Person-only live changes.** Changing the default account order or lowering any personal reserve requires a person (`Info.person: true` and `--allow-changes` in Studio, or an ordinary terminal outside BB; BB threads are refused with `agent_identity`) through a two-step `prepare` / `confirm` preview. Stop and pause still win over every routing or reserve action on the next check.
- **Avoids the 50-child transfer cap and shared-worktree hazards.**
  - Live `transfer apply` moves a single-primary BB loop by re-parenting direct child lanes (capped at 50 live children per transfer, 5 s per update, 3 min total; [transfer](transfer.md#child-threads-move-with-the-loop)) and refuses loops with `fallbacks` or `routes: standard`. Routine account rotation through `routes: standard` handoff and `timing` steps does not run `transfer apply` and does not re-parent lanes, so a coordinator with >50 live lanes never hits the 50-child transfer ceiling.
  - Consistent with `AGENTS.md`, a reserve step-off or handoff never stops, archives, re-parents, or messages the conversation it leaves (at a usage limit a handoff may first cancel [the retry BB itself queued](operations.md#stale-retry-notices) there), and never touches its checkout or managed worktree. In-flight lanes finish safely without a retired environment removing a shared worktree underneath them.

## Decisions (approved 2026-12-07)

The owner approved all four recommendations as written:

1. **Link Accounts drag order to `routes: standard` via an opt-in switch?**
   - *Decided:* Yes — add a single toggle on Studio Accounts (**Use this order as the default route order**, off until the person confirms it once). Once enabled, reordering on Accounts previews and writes both `display-order.json` and `routes.yaml` together.
2. **Action when an account reaches its personal usage reserve?**
   - *Decided:* Step down on the same account first (if `timing.steps` exist), then pre-limit handoff at the next turn boundary to the next eligible route whose account is above its own reserve (preserving exact probe, `routes_allow: [new_conversation]`, caps, and spacing). Never interrupt mid-turn.
3. **Which windows does the per-account 0–50% reserve slider guard?**
   - *Decided:* All reported windows on that account (both 5-hour and weekly where reported) via one slider per account (5% steps, default `0%` = off), with +5% return hysteresis. Missing or stale readings never trigger a move.
4. **Default for new vs existing loops?**
   - *Decided:* Existing loops stay unchanged (never silently enrolled). New loops default to **Follows default** (`routes: standard`, with `new_conversation` still opt-in), with one-click **Pin / use own list** (`routes own`) on any loop card.
