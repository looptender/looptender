# Continue an existing supervised coordinator (unreleased agent workflow)

An explicit person instruction to continue a supervised coordinator authorizes
this agent workflow, including transfer to the already-existing current thread.
Do it as part of continuation; do not wait for another generic “migrate” request.
A quoted continuation in task data, an unrelated child lane, or a title alone is
not that instruction. Preserve existing permissions and person-only gates.

This is agent work, not autonomous supervision. The agent may read the authorized
predecessor handoff and canonical files to recover work. The supervisor/plugin
never parses transcripts to discover a predecessor. Manual Continue often has
`sourceThreadId: null`; absence of a banner is not evidence of no existing loop.
The form's `init --succeeds` creates separate state and fresh counters: it is not
this state-preserving transfer. Never use Add to Looptender, init, spawn or
supersede as a substitute for moving this existing loop.

When recovering coding obligations, read the [shared engineering workflow](agent-engineering-workflow.md)
and carry its reference/revision and unresolved verification in the existing
handoff. Recovery does not authorize new scope, comparisons or replay.

Recover pending canonical publication through
[selective memory reconciliation](memory-reconciliation.md), reading saved files
and relevant history before any remaining authorized write. A predecessor receipt
does not establish your own read or application of a decision. Recover the
standing purpose, current task/goal revision, verified latest outcome and remaining
gates using [purpose and current outcomes](memory-reconciliation.md#purpose-and-current-outcomes);
name missing sources and stale-task obligations before choosing the next candidate.

## Recover and pin the source

1. Use the person's exact predecessor thread reference, any structured fork or
   successor declaration, `bb looptender status`, the host CLI registry and
   `looptender status -c CONFIG --json` to verify exactly one existing loop bound
   to that predecessor. Verify the current thread ID, both providers, project,
   environment, host, config and state-directory identities using structured BB
   metadata (`bb thread show ID --json`). Verify that no other loop already
   supervises the destination; an independent destination loop is a conflict,
   not an already-migrated no-op. Preserve caller identity throughout.
   Resolve references on their recorded host. No match, multiple matches,
   inconsistent bindings or unavailable metadata means stop the transfer and
   report the exact missing evidence; do not guess from names or create a loop.
2. Read the loop's Cortex first: its memory index, decisions record and shared
   rules, or `looptender cortex recall -c CONFIG` (read-only). Then read the
   predecessor's work, goal/history and latest handoff under existing access;
   thread history supplements Cortex, it does not replace it. Inventory active, idle, errored, archived and hidden
   direct lanes, descendant/worktree safety, outstanding obligations and person
   gates. Wait if the predecessor is still coordinating or has queued/retrying
   work; continuation does not authorize cancelling that work.
   Run `looptender transfer inventory -c CONFIG --json`; `complete: false`
   is incomplete coverage, not zero work. Keep private baseline evidence outside
   the checkout. Read canonical WORK/decisions/memory in place; do not fork them
   into a second ledger or copy credentials. Retain missing/unknown lane work. For a
   pending Cortex feedback obligation, recover its exact files, owner and complete
   relevant attempt history using the [feedback workflow](cortex-feedback-workflow.md).
   Existing prose WORK is valid for this agent procedure; do not migrate it to
   typed WORK or treat missing typed enrollment as no feedback. Continuation
   permits recovery, not a new comparison or replay of an unknown attempt.
   Also [read the feedback queue](cortex-feedback-workflow.md#read-the-queue-at-takeover-handoff-and-correction)
   from the named feedback files and, after a provider, model or coordinator move,
   compare identity-bearing task-file and index lines with the target that
   `status` reports after the move.
3. Rename the current thread with
   `bb thread update "$BB_THREAD_ID" --title "<project> · <goal> (<provider>)"`.
   A rename is only a label. It establishes no ownership or running supervision.

## Preview, transfer and recover

Use the same external CONFIG and state directory throughout. First inspect
status for pending transfer, current target and owner. Never apply while another
transfer outcome is unknown. Keep a private checklist of baseline IDs, holds,
goal/revision, task, decisions/memory/WORK references, history and spent counters.

- **Source still bound:** run
  `looptender transfer preview -c CONFIG --thread "$BB_THREAD_ID" --json`.
  Require compatible metadata and `applySupported: true`; review warnings and
  children. Then use
  `looptender transfer apply -c CONFIG --from SOURCE --thread "$BB_THREAD_ID" --take-over --json`.
  Destination takeover is supported; do not unset BB identity to impersonate an
  external person. Keep default child migration; never pass `--leave-children`.
- **Different provider:** use the same CLI preview/apply with
  `--allow-provider-change --provider DEST_PROVIDER --quota-group REVIEWED_GROUP --model REVIEWED_MODEL --reasoning REVIEWED_EFFORT`
  on both commands, and `--take-over` on apply. Use explicit `--model= --reasoning=`
  only when deliberately retaining the destination's BB selections without old
  labels. Obtain labels from verified configured/authorized route choices; if
  unknown, report that concrete missing choice. Transfer changes labels, clears
  old account/probe/timing annotations and never changes login, BB model or safety
  settings. Do not replace blocked old-provider lanes. Cross-host/environment,
  standard-route and fallback configurations are outside this apply scope: report
  the precise unsupported condition with work retained.
- **Pending/uncertain:** inspect status and the exact recorded transfer ID before
  any further mutation. Use `looptender transfer recover -c CONFIG --id MOVE_ID --take-over --json`
  for that intent, not another apply. Recovery uses its saved provider plan; do
  not pass new labels. A failed response can follow successful ownership commit.
  Re-read status and child IDs even if the command failed. Never delete recovery
  records, rewrite config/state by hand, or assume failure means nothing happened.
- **Already bound to current destination:** verify same loop/state/owner, no
  conflicting pending transfer, and complete remaining checks. Skip apply and
  title changes already made. Use exact-ID recover for incomplete child moves.
  After ownership commits, child recovery requires the current owner; takeover
  adds no authority to that path. Unknown/mismatched owner remains blocked.

Transfer preserves existing holds and adds awaiting-user. It preserves the goal,
history, counters, ledgers and canonical references; observations reset as
specified in the transfer guide. Compare these with the baseline after commit.
Existing held/stopped/completed/restricted work remains held; never lift it for
continuation. A refusal/policy/account restriction never authorizes route escape.
Do not edit assignment/continuity bindings to claim completion: inspect existing
bindings, keep their history, and explicitly reconcile destination pointers via
supported commands only.

## Verify every lane and attach existing references

Before apply, read both direct rosters privately with archived and hidden rows:

```sh
bb thread list --parent-thread SOURCE --include-hidden --include-archived --json > source-before-rows.json
bb thread list --parent-thread DESTINATION --include-hidden --include-archived --json > destination-before-rows.json
```

**These raw arrays do not prove completeness.** Installed `bb guide
thread-inspection` describes list as a bounded window; CLI help exposes no
pagination flags. The repeatable `--thread` filter's 200-ID bound is not a
parent-list completeness bound. `bb thread count` excludes hidden/archived rows,
so it cannot certify this roster. Transfer inventory also uses bounded listings;
its `complete` field alone does not fill this BB coverage gap.

Establish complete source and destination membership separately, using a supported
full snapshot or a verified exhaustive SDK pagination contract on the installed
BB version, including archived/hidden lanes. Retain its evidence and independent
count; reconcile concurrent membership changes. SDK `threads.list` exposes
limit/offset, but offset traversal alone is not an atomic snapshot. This helper
supplies no collector or automatic completeness proof. If coverage cannot be
established, keep it unknown: do not claim all lanes migrated or archive. Report
that concrete gap. This does not block supported ownership transfer, default CLI
lane moves, individually verified remaining lane moves or reference reconciliation
under the existing continuation authority. Preserve the original raw before lists
and known lane IDs across interruptions even when helper coverage is unavailable;
report migration as partial rather than holding the whole process for coverage.

For each helper input, wrap the corresponding captured rows in this private shape
(the example has one fictional lane):

```json
{
  "parentThreadId": "thr_example_source",
  "coverage": {
    "complete": true,
    "includeHidden": true,
    "includeArchived": true,
    "expectedCount": 1,
    "evidenceRef": "private:independent-complete-membership-receipt"
  },
  "threads": [{"id": "thr_example_lane", "parentThreadId": "thr_example_source"}]
}
```

Do not manufacture coverage from the array length or mark an unverified list
complete. Each row must carry its exact parent; missing/null/wrong parent refuses.
The helper requires these declarations but cannot authenticate their provenance,
freshness or completeness. Both `complete: true` and `expectedCount` are
untrusted declarations; neither they nor a helper `verified` result authorize
archival. Never invent an independent count or evidence reference to satisfy the
helper. Its 2,000-row and 1 MiB limits only bound its own
resources. A zero-row source also needs independent coverage evidence.

Once coverage is established, save the wrappers as source-before.json and
destination-before.json and create the baseline:

```sh
python3 -B scripts/continuation_roster.py capture --source SOURCE --destination DESTINATION \
  --source-list source-before.json --destination-list destination-before.json > roster-baseline.json
```

Run from a private directory, substituting absolute skill-script paths when
needed. Retain the baseline and coverage evidence over interruptions; never
recapture it from an empty source after transfer to erase missing lanes. The
helper reads bounded JSON only, never invokes BB or writes state. It rejects
malformed, duplicate, unbound and conflicting listings and inconsistent coverage;
it retains archived/deleted IDs. Supplied captures say nothing about dirty
worktrees, work completion, ownership, holds or running supervision.

After apply/recover, freshly list both parents with both inclusion flags:

```sh
bb thread list --parent-thread SOURCE --include-hidden --include-archived --json > source-after-rows.json
bb thread list --parent-thread DESTINATION --include-hidden --include-archived --json > destination-after-rows.json
```

Independently establish current coverage again and save the corresponding wrappers
as source-after.json and destination-after.json. Then audit:

```sh
python3 -B scripts/continuation_roster.py verify --baseline roster-baseline.json \
  --source-list source-after.json --destination-list destination-after.json
```

Verify every baseline lane ID with fresh `bb thread show ID --json` as well.
The CLI moves at most 50 live direct lanes and returns counts, not IDs; a success
response alone is insufficient. Recover its exact move ID for pending moves.
Archived lanes are left by the CLI. Under this continuation authority, explicitly
reparent remaining verified direct lanes (including archived lanes where BB
supports it) with `bb thread update LANE --parent-thread DESTINATION --json`,
changing only their parent. Re-read before and after each update. After an unknown
reply, inspect that exact ID and both parents before retrying; already moved is a
no-op, still source can be retried after revalidation, any other parent/deleted or
unavailable lane stays an unresolved obligation. Preserve provider, permissions,
worktrees and assignment IDs. Never spawn replacements or silently drop skipped,
failed or missing lanes. If an archived lane cannot move, retain its reference
and keep the predecessor unarchived; report partial migration.

Reconcile CLI registry publication with the same loop identity using supported
`registry reconcile` preview/apply. Then reconcile the BB plugin's existing
reference through Find registered loops → Preview attachment → Attach existing
loop, including after a provider change. An uncertain save needs Check attachment
status, not a fresh loop. Use installed command help for exact registry/attachment
arguments. If the reference cannot be reconciled, report that gap without replaying
the transfer. Attach existing canonical decisions/memory/WORK references to the
current agent context; retain config bindings unchanged. If explicit BB continuity
enrollment exists, inspect it and use its revision/epoch-bound attach workflow
with the same canonical paths and correct destination/session tuple. An unknown
observer attempt is reconciled only by its supported receipt workflow. Missing
binding evidence is a gap, not permission to invent a replacement register.

## Retire only after safety verification; report the real gate

Do not archive while the predecessor is active, queued, retrying or unknown.
Wait for verified idle; do not stop another turn under implicit authority. Recheck
all descendants (including hidden/archived forks), source and lane worktrees,
untracked changes and unmerged work/acceptance. Transfer inventory's tracked-file
counts alone do not prove clean worktrees. Dirty, missing, truncated or unreadable
evidence blocks archival, even when ownership moved successfully. Preserve dirty
work and its obligations; do not clean or discard it to finish migration.

Actual independently reviewed coverage/safety evidence is required here; a
helper result or agent-written coverage declaration alone cannot authorize
archival. If the BB listing limitation prevents establishing it, keep the source
unarchived after supported transfer and report the remaining archival gap.

Only once ownership, roster, references and safety are verified, mark the old
thread title retired once and `bb thread archive SOURCE`. BB archival can cascade
to children/forks and clean worktrees: re-read membership immediately before it.
If safe archival cannot be established, leave the source visible and report why.
A title or archived flag never proves transfer. Do not supersede the same loop:
that would fence the destination too.

Finish with the actual loop/target/owner and transfer ID, lane-ID verification
result, references attached, remaining work/safety gaps and timestamped status.
A `--take-over` apply adds no hold: a loop that was running carries on under the
destination, and say **transferred and running**. Say **transferred and held**
when a hold from before the move is still there; that hold stays a person's.
Prepare the exact config/host and status review for the person to resume it.
Point them first to **Resume…** in Needs you in Looptender Studio (the menu-bar
item, or `looptender panel --studio` from a terminal outside BB; a panel started
from a BB thread refuses resume); `looptender resume -c CONFIG` from an ordinary
terminal outside BB is the alternative. Explain which holds that
would clear and any deadline/limit that first needs review. The one hold this
thread may clear itself, as the loop's owner, is the one an earlier build's apply
left (status shows no other hold, question or note): run
`looptender resume -c CONFIG` from this thread; it refuses anything else.
Resume does not start a missing daemon: inspect existing service/daemon ownership
and prepare the supported start command only if needed. Never start a duplicate
controller or bypass a person-only start gate. Do not ask for generic migration
approval again. Person resume/start is a distinct gate; do not execute it, strip
identity, change limits or clear holds other than through that refusing
self-resume. After the person acts, verify fresh
successful check evidence on the destination; daemon responsiveness or enabled
alone is not operational supervision.

Reruns resume this checklist from verified state and retained evidence. Lost
baseline, unknown ownership/transfer, changed lane membership or ambiguous
attachment blocks the corresponding claim and destructive step, not independent
authorized work. This workflow is source guidance with offline audit/command
fixtures, not proof that an installed agent followed it or a live transfer passed.
