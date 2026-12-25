# Route-order profiles and an Accounts page that says what it governs (design)

Status: **decided 2026-12-14** ([below](#decided-2026-12-14)). On main: slice
1a, adding routes in Studio (slice 1b, #1163), and loops reading a profile from
the list ([routes](../routes.md#profiles-unreleased)). Still open: the add
review does not show each loop's new at-limit line, no command or Studio
control writes a profile, and a profile cannot be assigned to a project. The
sections after the decision describe the state when they were written.

Owner direction, 2026-12-13: different coordinators should be able to
follow different orders, set in Studio, "becasue soemtimes we dont want them
falling back. to claude code if theyre already on codex", and "like project
level account profles". Line numbers below are for `origin/main` at 993355b1.

## Decided (2026-12-14)

The owner's answer, in reply to the coordinator's recommendation of yes to all
eight [open questions](#open-questions-for-the-owner) as recommended: "#1142 sg!".

The recommendation he answered, in the coordinator's words: "add and order
routes in Studio; Accounts grouped by provider; profiles as named picks from
the default order assigned per loop or per project; a loop never leaves its
profile, it waits or holds; project identified by the Cortex memory pointer;
every profile change person-only and reviewed; switch-back off by default;
compatibility and rollback as written".

So, in order of work:

1. Slice 1a (the switch names its provider, followers count, "At a limit"
   line) shipped before this decision (#1144, looptender-studio #64).
2. Slice 1b (add and order routes in Studio, empty-state wording) and Accounts
   grouped by provider come next. Adding a route is in unreleased source
   (#1163). That review also shows each affected loop's new at-limit line
   ([`loopsAtLimit`](../studio-api.md#routes)).
3. Profiles (slice 2) come after those.

Question 8, switch-back on by default for loops with a profile, is answered
as recommended: no, it stays off.

## The owner's question, answered first

> "if i set to fall back to default order rn with claude code at top with usage
> aavilable [a Codex loop] would move off codex no?"

Take a headless Codex loop whose first route is Codex, switched to
`routes: standard`, with a Claude Code route at the top of the standard list
and usage left on both.

**Answer: (b). It moves to Claude Code only when the Codex route reaches a
limit, never at the next turn boundary because of the list's order.** With the
defaults it also never comes back by itself.

| Question | What the code does | Where |
| --- | --- | --- |
| What are the loop's routes? | Its first route, `primary`, built from the loop's own `keepgoing.yaml`, followed by the standard list resolved for that loop. docs/routes.md line 3 is right. | `internal/config/fallbacks.go:257` (primary), `internal/config/routes.go:540-561` (the list becomes `FallbackSet`), `routes.go:360-376` (resolve in list order) |
| Which route is most preferred? | The loop's own first route (Codex here). The top of the standard list is second. | `internal/supervise/supervise.go:1819-1820` (`routesAbove` starts with `state.Primary`) |
| Does it leave Codex while Codex has room? | No. A handoff is decided only on a classified error in `errors.failover_on` (default `rate_limit`), or before a limit when the route sets `switch_at` or an account has a personal reserve. | `internal/decide/decide.go:722-766`, `internal/config/config.go:588-590`, `internal/decide/quota_switch.go:19-50`, `decide.go:561-566` |
| Where it goes when it does leave | The first healthy route in list order: the Claude Code route at the top. | `internal/health/health.go:170-178`, `supervise.go:1521-1542` |
| "Returns to the most preferred available route" | Switch-back. It only climbs back towards the loop's own first route, only after a handoff, and only when `switch_back.enabled` is set, which is off by default. | `supervise.go:1790-1817` (line 1793), `decide.go:558-559`, `config.go:202-203` |
| A headless loop whose next route is another provider | The route resolves to that tool in the loop's working directory. It gets the route's account directory and the loop's `env`, but not the loop's `extra_args`. After an exact probe passes, that tool is started with a handoff brief. The Codex conversation does not carry over. Nothing checks for a provider change. | `routes.go:413-461`, `supervise.go:1542` |
| The same loop on BB (a Codex thread) | A Claude Code route with `enter: same_conversation` is left out (a conversation has one provider). `headless` is left out too. `new_conversation` is left out unless the loop sets `routes_allow: [new_conversation]`. With it, a limit starts a new Claude Code thread under the caps. | `routes.go:394-408` |

So the real risk is narrower than "it moves off Codex now". **At a Codex
limit, a loop that follows the default order goes to whatever is first in that
order, even when that is another provider.** And unless switch-back is on, it
stays there.

## What exists today

### Three orders that are easy to confuse

| Order | Kept in | What reads it | Crosses providers? |
| --- | --- | --- | --- |
| **Display order** of accounts | `accounts/display-order.json` | the Accounts page and `accounts list` only | n/a: no loop reads it (docs/accounts.md, "Choose the order Accounts shows") |
| **Default route order** (the standard route list) | `routes.yaml`; with the Accounts switch "Use account order as default route order" on (`account-routing.json`, `internal/accounts/routing.go:59-66`), reordering accounts also reorders routes bound to them | every loop with `loop.routes: standard`, at its next check | **yes**: headless loops resolve routes of either tool; BB loops only through `new_conversation` |
| **Router order** (subscription switching) | the accounts catalog's own entry order, filtered to the router's set (`cmd/looptender/router_build_unix.go:354-369`) | the router, per request | **no**: Claude Code subscriptions with each other, and Codex with each other under `/codex` (docs/design/router.md, "Between providers") |

### Per loop

- **First route:** `loop.adapter` and its block (`primary`).
- **Other routes:** one of these three:
  - an own list, `loop.fallbacks: fallbacks.yaml`;
  - the standard list, `loop.routes: standard` (plus `routes_allow`);
  - none.

  They exclude each other (`config.go:964-974`). There are no per-loop
  overrides of the standard list (docs/routes.md, "The file").
- **`loop.model_policy`** (released in v0.5.0) lists the providers, models
  and efforts allowed for the loop and its lanes. It **refuses** changes that
  would bring an outside route in: `routes follow-standard`, `routes on`, and
  standard-list edits that switch on a route for a following loop. It does not
  filter a list it has already accepted, and it never moves a loop
  (docs/configuration.md, `model_policy`).
- **Switch-back** is off unless `switch_back.enabled` is set.

### What Studio lets a person change

- **Accounts page.** Each row has drag and ↑ ↓. That changes display order
  only, or the default route order too when the link switch is on (reviewed
  when linked). Other controls:
  - "Use account order as default route order" (reviewed);
  - "Switch subscriptions at a limit" (Claude Code only, reviewed, may install
    the router service);
  - a personal reserve slider (autosaves);
  - "In use" and "Next" per provider.
- **Routes page.**
  - The standard list: add, move, off, on, remove, each reviewed.
  - A device timing switch.
  - "Per-loop arrangements".
- **Loop page, "Preferred routes".**
  - The mode, shown as "Follows default route order", "Pinned to own route
    list" or "No other routes".
  - "Pin to own list…" (`routes own`) and "Follow default order…".
  - **+ Add route** (headless), **Manage order** (move, off, on, remove).

  All of these are reviewed and person-only (docs/routes.md, "Per-loop panel
  API").

### Adding a route for a subscription, today

The owner asked: "and for routes can we even set custom routes for our subs
yet?" His Routes page shows "0 standard routes · 0 following", the chip
"Not configured" beside "Default route order active", and "No fallbacks" on
every loop. The installed build (584a19f1) and `main` pin the same Studio
module (`looptender-studio v0.0.0-20261213133619-5b3f62bbfaab`) and match in
every file below.

**Studio cannot add a route.**

- The Routes page reads the standard list, but adding to it is missing. Its
  only controls are Refresh, the timing switch, plan preview, send allowance
  and timing reserve (`studio/templates/routes.html`).
- Studio API v2 `routes/prepare` takes `ladder`, `move`, `off`, `on`,
  `remove`, `follow_standard`, `own`, send allowance and timing. There is no
  `add` (docs/studio-api.md, Routes).
- The loop page offers only "Pin to own list…" and "Follow default order…"
  (`studio/view.go:1319-1338`). "Follow default order…" is offered only when a
  standard list with routes exists, and "Pin to own list…" only when the loop
  follows one. With no list, neither appears.
- docs/design/own-interface.md already records "Routes: standard routes …
  per-loop route arrangement — missing".

**The classic panel could**, when this was written. That page is now
[gone on macOS and Linux](../dock.md#if-you-used-the-old-page), and Studio adds
both kinds of route. It had:

- *Routes editor:* add a route to the standard list from an existing Claude
  Code or Codex account (docs/dock.md, "Configure routes in the panel");
- *loop page, + Add route:* add a headless route to that loop's own list
  (docs/routes.md, "Per-loop panel API").

**From a terminal (outside BB):**

- `looptender routes add --id … --provider … --model … --group … --enter … --account <catalog id> [--account-dir DIR]`
  for the standard list, then `routes follow-standard --loop NAME`;
- or `looptender fallbacks add` for one loop's own list.

**What a route can do for a subscription depends on the loop:**

- *Headless Claude Code or Codex loop:* a route with `enter: headless` and
  `account_dir` runs on that subscription.
- *BB thread:* a route cannot choose a subscription. BB picks the
  configuration directory per project, not per thread (docs/accounts.md).
  Conversation routes keep the thread's login. For a BB thread, moving between
  subscriptions of one provider is the router's job ("Switch subscriptions at a
  limit"), not a route's.

**"Linked" with no standard list.** Turning on "Use account order as default
route order" writes only `account-routing.json` (`defaultRouteOrder: true`).
When `routes.yaml` is missing or empty, `planProjectedStandardRoutes` returns
nothing to do (`cmd/looptender/panel_studio_accounts.go:494-503`), so no route
is created, reordered or followed. Later drags still update only routes that
already exist.

**Both labels are true at once.** "Not configured" is the standard list's
state, `missing` (`studio/routes.go:163-165`). "Default route order active"
is that link flag (`studio/assets/studio.js:6216`). Nothing checks one against
the other, so the page says the default order is active while nothing follows
it and there is nothing in it. Slice 1 fixes this wording.

### When a loop on Codex can end up on Claude Code

1. **A headless Codex loop** that follows the standard list, or whose own list
   has a Claude Code route: at a limit (or `switch_at` / reserve), when that
   route is the first healthy one.
2. **A BB Codex loop** that follows the standard list with
   `routes_allow: [new_conversation]` and a Claude Code `new_conversation`
   route in it, or whose own list has a `bb.new_thread` Claude Code candidate:
   at a limit, as a new thread, capped and spaced.
3. **A person's move** in Studio, or `transfer apply --allow-provider-change`:
   only when a person asks.
4. **Never through the router.** Subscription switching stays within one
   provider.
5. **Never for Looptender lanes.** Their provider is the coordinator's, or the
   one a person named at `lanes enable`. A lane at a limit holds and is never
   moved (docs/native-lanes.md). BB child lanes are started by the coordinator
   on its own provider (shared rule 1). Only the successor lanes a
   new-conversation route names (`bb.child_model`) follow that route's
   provider.

The reverse, Claude Code to Codex, works the same way through the same paths.

## The gap, in the owner's terms

He wants to say in Studio, once per coordinator or per project: "this one
stays on Codex accounts: when they are all at a limit it waits, it does not go
to Claude Code".

Per loop, the controls for that **already exist** in Studio. On the loop page,
**Pin to own list…** then **Manage order** and switch off the Claude Code
routes; or never follow the default order. What is missing:

1. **Reuse.** Each pinned loop is a separate copy. A change to the order has
   to be made once per loop, and a new coordinator starts from the default.
2. **Project level.** Nothing assigns an order to a project, so a project's
   next coordinator does not inherit it.
3. **Legibility.** The Accounts page puts one-provider controls above a table
   of every provider. It does not say which loops each control affects, or what
   a loop does at a limit. That is the confusion the owner hit ("then the
   interface is bit confusing no?", "bc it ilsts claude and codex and
   everything else in one area").

Item 3 is fixable now with copy and layout ([slice 1](#slice-1-make-accounts-say-what-it-governs)).
Items 1 and 2 need profiles ([slice 2](#slice-2-named-profiles)).

## Slice 1: make Accounts say what it governs

No new state. It ships before profiles exist.

### Group accounts by provider

One section per provider (Claude Code, Codex, Antigravity, Grok Build), each
with its own table and the same columns as today. A provider with no accounts
is one muted line. Each section header carries only what applies to that
provider:

```
Claude Code · 2 accounts                       Switch at a limit  [on]
  in use Claude A · next Claude B (room 64%)
  ┌──────────┬──────┬──────┬────────┬──────┬───────┬─────────┐
  │ Account  │ 5h   │ week │ Resets │ Loops│ Read  │ Reserve │
  │ Claude A │ 71%  │ 40%  │ 1h 10m │ 3    │ 2m    │ 10%     │
  │ Claude B │ 12%  │ 22%  │ —      │ 0    │ 2m    │ 0%      │
  └──────────┴──────┴──────┴────────┴──────┴───────┴─────────┘

Codex · 2 accounts                     Switch at a limit  CLI only ⓘ
  in use Codex A · next in order Codex B
  …

Antigravity · 1 account                Switch at a limit  n/a ⓘ
Grok Build · none
```

- **"Switch at a limit"** sits on the header of the provider it governs. In
  the other headers it reads "n/a" (no router for that provider), or "CLI only"
  for Codex, where `router on --codex-home` exists but Studio does not offer it
  yet. A tooltip says "moves a session between this provider's accounts only;
  never to another provider". Off, the row says "off · sessions stay on their
  account".
- **In use / next** moves from the block above the table into each provider's
  header, where it already belongs (it is computed per provider today).

### Show the cross-provider order on its own, not as a column

The default route order crosses providers, so it leaves the tables and gets a
strip of its own above the provider sections:

```
Default route order   linked to account order [on]     4 loops follow · 6 don't
  1 Claude A › 2 Claude B › 3 Codex A (new thread) › 4 Codex B
  Edit order…
```

- The strip is the order loops actually use: the `routes.yaml` route ids
  labelled by their bound account, with the route's `enter` as a short tag. It
  is not the account table.
- "4 loops follow · 6 don't" opens a list: each loop with "follows" or
  "own list" / "no other routes". The data is the `followers` and `loops[].list`
  that `routes list --json` already returns.
- **Edit order…** opens the existing reviewed standard-list editor (the same
  `prepare` / `confirm`), showing the order as a single list there.

### Drag-to-reorder and the order column

- The **Order** column (#N with ↑ ↓) and the row drag handle stay, but they
  order rows **within a provider section only**. That is display order,
  autosaved as today, because it changes nothing a loop reads.
- **When the link switch is on**, dragging a row inside a section no longer
  rewrites the cross-provider route order. That coupling was the hidden effect.
  The link instead means that within the strip, the routes bound to one
  provider's accounts keep that section's relative order. Moving a Claude Code
  account above another Claude Code account still reorders their routes,
  through the same review listing the loops it changes. Moving routes **between
  providers** happens only in **Edit order…**.
- The global #N disappears from the tables. A row's place in the default route
  order is shown as a small "route 3" tag beside it, which links to the strip.

### One line per loop: what happens at a limit

On the Accounts page (expanding "Loops" on a row, and in the follower list),
and at the top of the loop page's Preferred routes:

```
At a limit: next Codex B (same provider)
At a limit: next Claude A · new thread (other provider)
At a limit: waits for reset · no other route
At a limit: holds for you · no other route, reset unknown
```

The line is computed from data the core already has: the loop's resolved
routes in order, `skipped`, `current`, health, and whether `failover_on` is
off (in which case it says "waits; handoff off"). It names the provider when
it would change. This is the line that would have answered the owner's
question at a glance.

### What in slice 1 is copy only

| Change | Size | Repository |
| --- | --- | --- |
| Name the provider on the switch row ("Claude Code · switch at a limit") and state what it never does | copy | looptender-studio |
| Followers count beside the link switch | small: count from existing `routes list` data | looptender (expose in Studio API v2 snapshot) + studio |
| "At a limit: …" line | small: new derived field `atLimit` per loop in the snapshot | looptender + studio |
| Group tables by provider, switch in its section, In use / next in headers | layout | looptender-studio |
| Order strip, and drag limited to within a section | layout plus a change to what the link writes | looptender (link projection) + studio |

The first three can ship together as slice 1a, ahead of everything else.

### Add and order routes in Studio (slice 1b)

Studio has no way to add a route, so profiles would have nothing to pick
from. Slice 1b brings the classic panel's two route forms into Studio, on the
core paths that already exist (`routes add` and the per-loop headless `add`).
That takes one new Studio API v2 `routes/prepare` action, `add`, which mirrors
the v1 forms.

```
Routes · Default route order          3 routes · 2 loops follow    + Add route…
  1 Claude A · large · same thread
  2 Claude B · large · headless
  3 Codex A  · codex · new thread
```

- **+ Add route…** asks for:
  - an account (picked from the provider groups);
  - a model;
  - how it is entered ("same thread", "new thread", "headless"; only those
    that fit the account and the loops are offered);
  - a position.

  The review lists every loop it changes and its new at-limit line.
- **The loop page** gets the same **+ Add route…** for its own list (headless
  routes, as in the classic panel), and a short line where none can be added
  ("BB thread: subscriptions switch through the router, not routes").
- **The empty state replaces the two contradictory labels:** "No default
  routes · linked to account order (nothing to order yet) · + Add route…".
  The chip reads "Empty", not "Not configured", when the link switch is on.

Each add is a reviewed, person-only step, with the same refusals as
`routes add`. Nothing is created or signed in. This needs both repositories.

## Slice 2: named profiles

### What a profile is

**A profile is a named, ordered selection of routes from the standard list.**
It is the existing per-loop list made reusable, without copying any route.
Routes are still defined once, in `routes.yaml`. A profile names route ids in
order:

```yaml
version: 1
routes:
  - {id: claude-a, provider: claude-code, …}
  - {id: codex-a-new, provider: codex, enter: new_conversation, …}
  - {id: codex-b, provider: codex, enter: headless, …}
profiles:
  codex-only: [codex-b, codex-a-new]
  claude-first: [claude-a, codex-b]
assign:
  projects:
    example-app: codex-only
```

- The **default route order** is the `routes:` list itself, unchanged. A loop
  with no profile follows it exactly as today.
- A loop chooses a profile with one new key, valid only beside
  `loop.routes: standard`:

  ```yaml
  loop:
    routes: standard
    route_profile: codex-only
  ```

- `primary`, `fallbacks`, candidate, `routes_allow` and every refusal code
  keep their meaning. A profile changes only which standard routes a following
  loop resolves, and in what order. Resolution is the same `resolveRoute` on a
  shorter list, so every existing skip reason still applies.
- Loops with their own `fallbacks.yaml` are not touched. "Pin to own list"
  stays as it is: profiles are the shared form, an own list the one-off form.

### Which order a loop follows

1. `loop.route_profile`, if set.
2. Otherwise its project's profile, from `assign.projects`.
3. Otherwise the default route order.

A loop with an own list, or with no list, ignores all three.

### Projects

Today a project is two things:

- **A Cortex project:** a slug with `repoPath` and `memoryDir` in
  `~/.config/looptender/projects/registry.json`.
- **A loop's pointer to that project's memory:** `state/memory-dir.json`,
  set by `init --memory-dir`. It is bound automatically when the loop's
  repositories match exactly one registered project, and carried on
  `init --succeeds` (docs/project-work.md).

Studio's `project` label is only the base name of
`progress.repositories[0]` (`cmd/looptender/loop_naming.go:44-47`). That is a
display string, not an identity. **Proposal:** a loop belongs to project
`<slug>` when its memory-dir pointer is that project's `memoryDir`. That
binding already exists, is set by a person or by a single unambiguous match,
and is carried to a successor coordinator. So a project's next coordinator
inherits the profile with no extra step. A loop with no pointer has no
project, and follows its own key or the default. The registry is read at
config load and joins the loaded-sources digest. No new project store.

**Lanes.**

- *Looptender lanes* start only on `primary` or an enabled candidate of the
  loop's resolved list on the lane provider. A profile therefore narrows them
  too, and they still never move at a limit.
- *BB child lanes* are started by the coordinator. Looptender does not choose
  their provider; shared rule 1 does (the coordinator's own). A project profile
  adds a `lanes` line to the wake only where `model_policy.lanes` already does;
  no new wake text.
- *Successor lanes* of a new-conversation route follow that route
  (`bb.child_model`), and that route must be in the profile to be used.

### When every route in the profile is unavailable

**The loop never leaves the profile.** It behaves exactly like a loop whose
list has no healthy route:

- it waits for its own reset ("limit resets in …; no confirmed fallback",
  `decide.go:767-768`);
- it holds for a person when the reset is unknown (`decide.go:773-775`);
- a profile whose routes all fail to apply to the loop gives "no other routes",
  shown in the at-limit line and by `validate`.

The default order is never used as a fallback for a profile. A profile naming
an id that has been removed or switched off skips it, with the reason. A
profile that cannot be read makes the loop behave as for an unreadable list
(no handoff, one `degraded` report), never "use the default instead".

### Rules that hold

- A refusal, policy block or account restriction is never a limit, so it
  never moves a loop within a profile either. The `decideError` classes are
  unchanged.
- `unknown` never triggers failover.
- Stop and pause win on the next check. A profile change applies at the next
  check, never mid-turn, as for the standard list.
- Creating, editing, deleting and assigning a profile are a person's
  reviewed steps: Studio `prepare` / `confirm` with `Info.person`, or a
  terminal outside BB. A BB thread, a supervised session (`BB_THREAD_ID`,
  `LOOPTENDER_SUPERVISED_LOOP`, `KEEPGOING_SUPERVISED_LOOP`) or an agent is
  refused with `agent_identity`. This is stricter than an own list, which the
  loop's owning thread may edit, because one profile changes many loops. That
  makes it a cooperative check, as elsewhere.
- `model_policy` refuses assigning a profile that would bring an outside
  route into a loop, exactly as `follow-standard` does today.
- Nothing creates accounts, signs in or copies a credential. A profile names
  only routes that already exist.
- Conversation creation is unchanged: a `new_conversation` route in a profile
  still needs `routes_allow`, caps and spacing.

### Studio

- **Routes page (or an Accounts "Profiles" strip under the default order).**

  ```
  Profiles                                         + New profile…
    codex-only    Codex B › Codex A (new thread)   2 loops · project example-app
    claude-first  Claude A › Codex B               1 loop
  ```

  **New profile…** and **Edit…** open the same chooser: tick routes from the
  default order, drag to order, then name it. Each is a reviewed confirm that
  lists the loops it changes, with their at-limit line before and after.
  **Delete…** is refused while a loop or project uses the profile.
- **Loop page, Preferred routes.** The mode chip gains a fourth label,
  "Follows profile codex-only" (or "codex-only, from project"). Actions:
  "Use profile…" (picker, reviewed), plus "Follow default order…" and "Pin to
  own list…" as today. The at-limit line sits directly under the chip.
- **Project assignment.** Studio has no project page. Assignment goes in the
  Memory switcher's project header, or in the Profiles strip ("assign to
  project…"). Either way it is a reviewed step listing the project's loops.
- **What saves how.** Nothing in a profile autosaves: each changes where
  loops go at a limit. Only display order (within a section) and the reserve
  slider keep autosaving. No left-accent borders. Severity shows as a chip and
  icon. Numbers and short labels; caveats go in tooltips.
- **Repositories.** The tables, strip, profile chooser, loop chip and line are
  in `looptender/looptender-studio`. The fields (`atLimit`, `followers`,
  `profiles`, the profile `prepare` / `confirm` operations) are Studio API v2 in
  this repository.

## State on disk, compatibility, rollback

- **New:**
  - `profiles:` and `assign:` in `routes.yaml`;
  - `loop.route_profile` in `keepgoing.yaml`;
  - a `route_change` op `profile` in `routes-history.jsonl` and the loop
    timeline.

  No new file.
- **v0.5.0 and the build at 584a19f1** read `routes.yaml` strictly. A list
  with `profiles:` is invalid to them, so every following loop would lose its
  other routes (as with `account` before it, docs/routes.md). They refuse a
  `keepgoing.yaml` with `route_profile`. Rule: every supervisor, panel, plugin
  and menu CLI must run a build that knows profiles **before** the first profile
  is written. Studio refuses to create one while `doctor` reports an older
  `supervisor.live_version`.
- **Rollback:**
  1. Remove the profile from each loop's settings (Studio "Follow default
     order…" or `route_profile` deleted).
  2. Delete the profiles (both reviewed).
  3. Downgrade.

  `routes.yaml` without `profiles:` and `assign:` is byte-compatible with
  v0.5.0. Slice 1 writes nothing new, except that the link projection changes
  only which drags rewrite `routes.yaml`. Its rollback is the old Studio.

## Alternatives considered

- **Use `model_policy` as the profile.** It already names providers per loop,
  but it refuses rather than filters, and it is per loop. Filtering by it would
  turn a safety statement into routing.
- **Several standard lists** (`routes.d/codex.yaml`). Every route would be
  defined more than once, with id history and probes duplicated. Profiles
  reference ids instead.
- **Only slice 1.** It removes the confusion, and per-loop pinning already
  does the rest. It does not give project-level reuse, which the owner asked
  for.

## Open questions for the owner

1. **Ship slice 1a first** (switch row names its provider, followers count,
   "At a limit: …" line), before any profile work? *Recommend yes.*
2. **Slice 1b: add and order routes in Studio** (standard list and a loop's
   own list, the classic panel's forms brought over), with the empty-state
   wording fixed? *Recommend yes*, right after 1a. Profiles depend on it.
3. **Group Accounts by provider**, with the cross-provider default order as its
   own strip and drag reordering only within a provider? *Recommend yes.*
4. **A profile is a named, ordered pick from the default route order**, not a
   separate list of routes? *Recommend yes.*
5. **When a profile is exhausted the loop waits or holds, never falls back to
   the default order**? *Recommend yes.*
6. **A loop's project is the Cortex project its memory pointer names**, so a
   successor coordinator inherits the project's profile? *Recommend yes.*
7. **Profiles are person-only**, refused even to the loop's own coordinator
   (stricter than own lists)? *Recommend yes.*
8. **Turn switch-back on by default for loops with a profile**, so a loop that
   moved within the profile returns to its first route after a reset?
   *Recommend no for now*: it adds probes and moves, and the at-limit line
   makes the current behaviour visible first.
