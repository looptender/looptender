# Supplied-evidence allocation preview

`internal/poolplan.Preview(Input) Result` is an unreleased, unconsumed pure Go package.
It evaluates a finite supplied snapshot and suggests one-slot placements on
configured routes. There is no command, evidence reader, runtime caller,
reservation, account switch or dispatch. It does not change running work or
clear holds. Operational pooling and lane distribution remain planned.

The [pooling contract](design/orchestration-policy.md#account-pools-and-lane-distribution)
and [account identity limits](accounts.md) still apply. Current support is for
supplied structured Codex quota only. No other provider, BB per-thread account
selection, metered billing, credit balance or individual monetary meter is
accepted. A configured model/effort reference is not a capability probe.

## Input contract

The typed API is in [types.go](../internal/poolplan/types.go). It has no JSON
parser or persistent schema. Every semantic reference is an opaque identifier
of 1–128 ASCII letters, digits, underscores or hyphens, never a credential,
account email, path, title or transcript. The caller must supply canonical
identities: syntax validation cannot identify aliases or authenticate references.

| Section | Required supplied facts |
| --- | --- |
| Envelope | Version 1, explicit UTC assessment time, scope/snapshot references and scope, mapping and policy revisions. |
| Policy | Global/project/account/allowance concurrency caps, positive project weights, window reserve percentages, positive maximum ages for quota/occupancy/gates and assembly span. There are no numerical defaults. |
| Accounts and routes | Explicit selection/revision/context/binding epoch; Codex subscription route, configured model/effort references and route state. Each account lists every applicable allowance. V1 applies this entire set to every route on that account; model-specific exemptions are unsupported. |
| Allowance evidence | One selected receipt per canonical allowance, source account and matching binding, exact Codex source, acquisition start/retrieval/expiry, null provider measurement time, complete structured `accounts.QuotaDetails` and every bucket/meter's window identity. Several accounts can explicitly share one allowance. |
| Windows | Bucket/meter, instance reference, exact reported reset/duration, reserve percentage, known/unknown boundary state and exhaustion/reconciliation fence. No reset-rounding tolerance. |
| Occupancy | Matching scope/mapping/policy revisions, bounded assembly start/end and as-of time, explicit completeness, full expected member set including zero-use members, and all active or unreconciled charges. |
| Demands | Unique demand/work/revision, member/project, one additional slot, explicit preferred route order and current gate reference/revision/time/state. |

Every declared resource is validated, including disabled or currently unused
routes. Unknown/conflicting required evidence makes the **whole preview**
unavailable; selecting a smaller input cannot establish that shared occupancy is
complete. Known holds, refusals, deferrals, restrictions, exhausted windows and
caps instead produce determinate non-recommendations. The supplied ready gate
summarizes authority, dependencies, person controls, a safe new-work boundary,
spend/effort and machine-admission checks. It does not perform those checks.
A restriction anywhere in a demand's route list blocks that demand, rather than
routing around the restriction. Other demands can still be assessed.

Quota acquisition start and completion must both meet the caller's maximum age,
be ordered and precede assembly completion. Assembly cannot refresh quota age.
The policy must explicitly accept local recency with provider freshness unknown;
otherwise the result is unavailable. Expired evidence, passed resets and reads
starting before a known boundary are unavailable. A blocked exhaustion fence
stays blocked; reconciliation requires a supplied reference and a known boundary
preceding acquisition. Passing time does not replenish capacity.

Charges retain their original account, allowance set and epoch, including retired
epochs and ambiguous outcomes. They never age out here. Missing resources or a
changed allowance mapping make the preview unavailable until the caller provides
consistent retained inventory; the planner cannot remap charges. V1 also rejects
two account entries claiming the same context, even across binding epochs. It
cannot authenticate a caller's reconciliation or discover omitted charges.

## Ordering and explanations

1. Count existing charges globally and per project/account, and once in every
   applicable shared allowance. Keep over-cap charges; never clamp them away.
2. Require every quota window to have `100 - usedPercent >= reservePercent`.
   Equality is eligible except that 100% used is always exhausted. Percentages
   neither create slots nor estimate turns/tokens. Reserves do not guarantee an
   external balance.
3. Among projects with a feasible demand, choose the smallest current charged
   slots divided by configured weight, using exact integer cross-products. Tie
   by project ID, then demand ID. Choose that demand's first feasible configured
   route. Add one hypothetical slot to every applicable counter and repeat.

Recommendations appear in decision order; outcomes appear in demand-ID order.
Each recommendation includes route preference rank, project charged/weight ratio,
cap counters before/after and reserve comparisons. Outcomes use fixed reasons;
invalid or unavailable inputs return no recommendations/outcomes and echo no
input references. Top-level errors choose the lexically first fixed reason,
with structural invalidity preceding unavailable evidence. Known blockers use
hold/refusal/deferral, restriction, already-charged, global cap, project cap, then
resource cap/reserve/no-eligible-route precedence. This is a finite what-if
schedule, not a throughput or long-term fairness guarantee.

Every result declares `EvidenceBasis=supplied`, `Authentication=not_verified`,
`OccupancyScope=managed_only`, and `ExternalConsumption=not_covered`. Even a
successful preview cannot prove real account identity, immutable observation
history, complete fleet coverage or external quota. Repeated calls can recommend
the same slots: there is no hidden reservation or shared mutable state. Callers
must not mutate supplied slices or pointed-to evidence during evaluation.

## Bounds and verification

Engineering bounds are 64 projects/accounts/allowances, 128 routes, 1,024
members/charges, 256 one-slot demands, 16 windows per allowance and the existing
eight-bucket/two-meter structural limits. Caps and charge slots are at most 1,024;
weights are 1–1,000. Zero caps allow no new work; zero weights are invalid.
Oversized input is rejected, not truncated. Bounded slot sums and weighted
products fit a 32-bit integer. These bounds are not deployment defaults.

Focused offline tests cover shared allowances and configured route order,
weighted ordering, complete versus unknown evidence, stale acquisition, holds
and restrictions, retained charges, reset/reserve boundaries, input bounds,
permutation invariance, input preservation and capacity properties. Run
`go test -race ./internal/poolplan -count=1`. These fixtures cannot certify a
real evidence collector or provider binding. Atomic reservations, immutable
provenance, execution-time checks, adapter binding, lane ownership and live
acceptance remain separate prerequisites. No CLI or installed capability is
claimed by this source package.
