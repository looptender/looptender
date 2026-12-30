# Model and effort policy

Status: decided on 2026-12-06. The owner took option (a) for each of D1–D6
(relayed by the project coordinator), so the shape below is the plan. Slice 1 (configuration, `validate`, `status`, `doctor`), slice 2
(checks at `init`, transfer, `replace-children`, `fallbacks add`/`arm`, and route list changes that switch a route on; the wizard question and the carry-over through `init --succeeds`) and slice 3 (the wake pointer) are implemented,
in v0.5.0 and fixture-tested only: see [`model_policy`](../configuration.md#model_policy).
It answers the [roadmap item](../roadmap.md#high-priority-conserve-subscription-usage)
"Make model/effort policy explicit and user-selected, with recorded scope and
revisions". Each implementation slice lands as its own pull request with
fictional fixtures and failing controls.

## Where the policy lives today

- **In prose.** [Choosing each lane's model and effort](../coordinating-lanes.md#choose-each-lanes-model-and-effort-when-starting-it)
  is a convention: the coordinator runs on the strongest model of its set, a
  lane is never stronger than its coordinator, and the work decides the tier.
  Briefs and a person's own rules files repeat it. looptender enforced none of it
  when this was written; `lanes spawn` now
  [checks the `lanes` entries](../native-lanes.md#spawn).
- **In routes, for the loop's own conversation.** The first route and the
  [preferred routes](../routes.md) each name a model and effort. A person
  writes them; looptender moves between them only by the existing rules
  (handoff on a classified limit, switch-back, `retarget`, and opt-in
  [timing steps](../configuration.md#timing), whose order is the person's:
  "looptender never ranks models or effort levels").
- **At points that start or relabel a conversation.** `init --model`,
  `transfer apply --model --reasoning`, `transfer replace-children --model`,
  `fallbacks arm --model`, `routes add --model --effort` and
  `bb.child_model`/`bb.child_reasoning` for successors. Each takes the value
  it is given; none checks it against anything.
- **As visibility for lanes.** With `bb.children.record_models` (v0.4.0),
  `status` counts direct lanes by the provider, model and effort each was
  [started with](../operations.md#what-lanes-were-started-with). Nothing
  compares that count with an intended policy.

The gap: the person's choice exists only where an agent happens to read it,
so status and doctor cannot say whether a loop is inside it, and nothing at
the change points above can notice a choice outside it.

## Shape

A per-loop section in the loop's configuration, written by the person:

```yaml
loop:
  name: example-release
  model_policy:
    label: example-policy-2030-01   # the person's own revision label, optional
    loop:                           # the loop's own conversation, on any route
      - {provider: example-provider, model: example-model-large, effort: [high, xhigh]}
    lanes:                          # conversations started under the loop
      - {provider: example-provider, model: example-model-large, effort: [medium, high]}
      - {provider: example-provider, model: example-model-small, effort: [low, medium]}
```

- **Two roles.** `loop` covers the loop's own conversation on whichever route
  it is on. `lanes` covers conversations started under it: direct lanes, and
  the ones looptender itself starts (successors from `bb.child_model`,
  `replace-children`). An omitted role is unconstrained, as today.
- **Allow-lists, not a ranking.** Each entry is a provider and model with the
  efforts allowed for it; an omitted `effort` allows every effort. looptender
  still never ranks models: "a lane is never stronger than its coordinator"
  is expressed by what the person lists, not computed.
- **Scope is the loop.** Each loop names its own policy; several loops may
  carry the same text. A shared per-user default (in the way the standard
  route list is shared) is a later, separate step.
- **Revision.** The section's revision is a digest of its normalized content
  (entries sorted by provider and model, efforts sorted, an empty effort list
  read as none, the label included),
  shown with the person's `label`. It is computed when read and stored nowhere.

## What reads it

| Point | Behavior |
| --- | --- |
| `validate` | Checks the section's form only. A build from before the key refuses a configuration that sets it, as with every new key. |
| `status`, `status --json` | One line and a `modelPolicy` object: label, digest, and whether the current route and each configured route fall inside `loop`. With `record_models`, lanes on record outside `lanes` are counted, by model, without IDs. Historical; no provider call. |
| `doctor` | A warning per configured route, timing step, successor model or standard-list route the loop follows that is outside `loop` or `lanes`. A warning, never a stop. |
| `init` / wizard | Accepts the section (flag or question). A `--model` or new-thread model outside it is refused before anything is written. |
| `transfer apply`, `transfer replace-children`, `fallbacks add/arm`, `routes add` for a loop's own list | The preview says whether the resulting model and effort are inside the policy; outside it, the change is refused (see D3). |
| Wake (with `prompt_goal`) | Optional pointer: the goal context carries the policy's `lanes` entries and one fixed line asking the coordinator to start lanes inside them (see D4). A loop with no policy sends the same bytes as today. |

## Invariants

- **Nothing changes a running conversation's model because of the policy.**
  Adding or editing the section never moves the loop, retargets it, updates a
  thread or touches a lane. A loop already on a route outside the policy stays
  there; status and doctor say so, and a person retargets or edits.
- **No silent downgrade.** The policy bounds what may be chosen; it never
  selects a cheaper model to meet a usage target, and it adds no move that the
  routing rules do not already make.
- **Unchanged safety rules.** A refusal or policy block from a provider is
  still not a limit and still never causes a move. A policy cannot widen a
  route list, an account or a permission.
- **Configured is not observed.** Policy checks compare configured labels and
  BB-reported lane start values. They do not prove which model served a turn.
- **No new state.** The section is configuration; no runtime file changes
  format. A recorded revision history would be state and is deferred (D5).

## Decisions

The owner took option (a) for each, on 2026-12-06. The alternatives are kept
for the record.

1. **D1 Storage.** (a) Per-loop configuration section, as above — chosen:
   no state-format change, reviewable, already how routes are chosen.
   (b) A runtime record set by `looptender model-policy set`, like the
   decisions record — a state-format change that would join the held one-way
   bundle. (c) A person-owned file the loop names and looptender parses —
   looptender does not parse named records today.
2. **D2 Shape.** (a) Per-role allow-lists of provider, model and efforts —
   chosen. (b) A tier mapping by kind of work (code, docs, lookups) —
   looptender cannot observe the kind of work, so this would stay prompt text.
   (c) A person-supplied ranking enabling "never above the coordinator" checks
   — possible later on top of (a).
3. **D3 At change points.** (a) Refuse a person- or agent-initiated change that
   would put the loop or a started lane outside the policy; the person edits
   the policy first — chosen. (b) Warn and proceed. In both, a running
   loop is never moved because of the policy.
4. **D4 Telling the coordinator.** (a) The optional wake pointer above —
   chosen, because looptender does not start ordinary lanes, so the
   `lanes` role only reaches them through the coordinator. (b) No prompt
   change; status and doctor only.
5. **D5 Revisions.** (a) Computed digest plus the person's label now; a
   recorded history (who changed it, when) only inside a later state-format
   bundle — chosen. (b) Record history now, which joins the held bundle.
6. **D6 Shared default.** (a) Per-loop only for now — chosen. (b) A
   per-user default that loops follow, like the standard route list.

## Slices

1. Configuration section, `validate`, `status` and `doctor` (report only).
2. Checks at `init`, transfer, `replace-children`, fallbacks and routes changes.
3. Wake pointer (D4), with a byte-for-byte test that a loop without a
   policy sends the same wake.

Each slice is fixture-tested with fictional loops, including a control where a
loop already outside its policy is reported and not moved. Live acceptance and
any claim about quality or usage stay open; the roadmap's requirement to
evaluate an authorized policy against the same quality and throughput criteria
is unchanged.
