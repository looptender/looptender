---
name: keepgoing
description: Show or control the looptender (formerly keepgoing) loops that supervise BB threads, with bb looptender status, pause and stop; coordinate already-authorized coding work or BB child-lane delegation, or review a named Cortex feedback obligation in the current coordinator. Resume is a person's, except a hold the owning thread may clear itself.
---

# looptender in BB

keepgoing supervises agent loops: it wakes an idle thread, nudges a stalled one, and hands off to a confirmed fallback on a usage limit. This plugin shows its state in each supervised thread's context card and exposes these commands:

```sh
bb looptender status           # every configured loop: control state, target, last state
bb looptender pause <loop>     # stop waking the thread until resumed
bb looptender resume <loop>    # refused: a person resumes from Needs you in Looptender Studio or `keepgoing resume -c <config>` in a terminal
bb looptender stop <loop>      # stop the running turn, then send nothing more
bb looptender complete [--note TEXT]    # ask for this thread's own loop to be marked complete
bb looptender await-user [--note TEXT]  # ask for this thread's own loop to be held for a person
bb looptender free-slots [<loop>]  # free setup slots whose loop directory is gone from its host; deletes nothing
```

Loops listed in the plugin's "Loop configs" setting and UI-created setups and explicitly imported registry references (plugin v0.4.0+) are shown or controlled. UI-created setups retain their host identity; existing configured paths remain server-local.

## When the person says "add Looptender"

When the person asks you, in this thread, to add it to Looptender ("add Looptender", "put this under Looptender"), call the `looptender_add_this_thread` tool once. It is the one step: it sets up a loop for this thread only (named after the project, task = continue the work in this conversation plus any one-line note the person gave, this thread's own provider and model, a send cap of 40 and a 24-hour no-progress timeout), shows it on this thread's card, starts supervision and confirms the daemon answers and control is enabled. If this thread already has a loop it reports it and points the person to Attach on the card; it never attaches one or makes a second one. Report its result in your own words.

- Do not run `looptender init` or `looptender start` yourself for this, and never change this plugin's settings with `bb plugin config`.
- Do not call it unless the person asked in this conversation, and never for another thread (it takes no thread).
- On an incomplete result, do not call it again: tell the person the command it gave. On a refusal, tell the person why.
- If the tool is not available, or it says adding from chat is turned off, tell the person they can use Add to Looptender on the thread's card. Do not try to turn it on.
- Starting may install the loop's user service, as the card's start does.
- It never resumes, renews sends, clears a hold, or changes routes or accounts.

A loop registered for this thread from the CLI (`looptender init` or `start`) shows on the card even when it is not in the plugin's settings. While it supervises, the card offers Attach or says why it cannot, never Add to Looptender; a disabled, stopped or superseded one leaves Add available.

The context banner/card offers "Add to Looptender": enter a task, preview the resolved target/limits, create a disabled private setup, review doctor diagnostics, then explicitly start background supervision. This uses shared keepgoing commands on the thread's recorded host; it never creates or transfers a thread. It requires a keepgoing build with structured init and stdin task support. No separate loop skill is required. The explicit **Record a goal for this task** choice requires a post-v0.1.4 CLI with `init --with-goal`; task-only setup remains available by deselecting it. Previews bind this choice and never silently omit a requested goal. Goal setup saves one private snapshot, records a goal using the loop name as its initial title, and shares current goal references in later prompts. The agent must have permission to read the snapshot; setup does not grant access.

A failed or lost creation response may leave a disabled directory. Inspect the displayed config path on its host instead of automatically retrying creation. A failed start response requires refreshed status before retrying. Other timers are not detected or changed. Task text goes through stdin and is never logged or stored in plugin settings. Existing holds and ownership remain in keepgoing; resume is explicit. Full account/model validation is not implemented. The UI workflow is fixture-tested; live remote-host and install-to-completion verification remain outstanding.

## When the person asks about fallbacks

For "what are our fallbacks?" or "what happens when a limit hits?", run `looptender limits plan` and answer from it: what each coordinator runs, what comes next, and ready or the one fix (`--loop NAME` for everything about one). It only reads. If `looptender` has no such command, say so; do not work the answer out from configuration files.

Change only the fallbacks of the loop this thread owns, when the person asks, with `looptender limits set --loop NAME` for the whole list (`--dry-run` first; `--help` for the steps). A step keeps the permission this thread has now; more is refused. For another coordinator, or the default fallbacks, give the person the command: that change is theirs, in Studio or a terminal. A refusal, a policy block or an account restriction is never a limit.

## Cortex before BB history

For a loop with project memory, run `looptender cortex check -c <config> --startup --private` once when the coordinator starts, takes over or resumes after its conversation was summarized. Skip routine wakes. Keep the report local. Review warnings, then read the handoff and the decisions relevant to the next action. A clean result grants nothing. On an older build without `--startup`, use `cortex check -c <config>` and read the records directly.

When you need a supervised loop's context, decisions or history, read its Cortex first: the shared rules, decisions record, feedback records, work file and project memory directory its wake names, starting with the memory index. `looptender cortex recall -c <config> [--query TEXT]` returns a bounded, read-only digest or matching records from that memory directory as JSON; `--mcp` serves the same as an MCP tool. The index plus this search is the default way to get project memory; a scope packet (`cortex records --format packet`) is optional, for example for a handoff, and is attached only by choice. Only then search `bb thread` history, transcripts or session logs, and treat what they add as supplementing Cortex, not replacing it. This applies equally to a `Continue from @thread:` thread, a successor, a handoff or transfer and a thread outside any loop. Every lane, handoff or successor brief you write carries a Cortex-first line with the memory directory, or the recall command when you do not have the path ([lines to paste](https://github.com/looptender/looptender/blob/main/docs/coordinating-lanes.md#put-cortex-first-in-every-brief)). This grants nothing.

Before a coordinator concludes that work is finished or only person-blocked, reconcile its existing direct children with explicit handoffs and the latest owner direction. Separate idle-but-complete work from idle unfinished obligations, execution errors (including host disconnect), superseded/archived lanes and pending person gates. Do not replay completed work, duplicate provider recovery or treat disappearance as completion. A newer explicit owner direction can supersede an earlier coordinator park instruction for that task; it never clears an actual runtime hold. With assignment lifecycle enabled, use the host CLI’s `assignment inventory` and revision-bound `assignment review`/handoff/acknowledgement flow; missing or partial evidence remains unknown. These are coordinator actions under existing authority, not automatic plugin delegation. See [coordinator reconciliation](https://github.com/looptender/looptender/blob/main/docs/coordinating-lanes.md#reconcile-existing-lanes-before-parking-the-coordinator). For an already-authorized Cortex feedback obligation, follow the [explicit feedback review](references/cortex-feedback-workflow.md) before parking; this adds no evaluation grant.

When you are the agent in a supervised thread and nothing on your task list can move without the person, prefer the loop's own command, `keepgoing await-user -c <config> --note "..."`. It pings the person and holds the loop until they resume it. When a sandbox refuses `looptender complete` or `await-user` in the thread the loop runs in, call the `looptender_ask_for_this_loop` tool if you have it (`request`: `complete` or `await-user`, and a short `note`), or else run `bb looptender complete` or `bb looptender await-user` (plugin v0.8.0 or later, with looptender v0.7.0 or later). Use one of them, once. The tool acts only for this thread and takes no thread or loop name. Either leaves a request, and nothing is recorded until the loop's supervisor decides at its next check: read `bb looptender status` before you rely on it, do not ask again while it is pending or its outcome is unknown, and tell the person if it is refused. If the question no longer stands, this thread, while it owns the loop, may clear that same hold with `looptender resume -c <config>`; it refuses when a person or a safety hold rides on it.

When a wake carries a line starting `[looptender:away`, the person has recorded that they are away (from v0.6.0). `level` says what they handed over, `until` when they expect to be back, and `looptender away status --json` prints the record:

- Quiet: the person is away until the time shown and has handed over no decisions, so do not stop for a question that can wait: queue it for their return with `looptender away ask` and carry on with the work that does not need it.
- Routine: the person is away until the time shown and has handed over the decisions the project's own rules already let the coordinator take, so take those without stopping to ask, record each one with `looptender cortex decision add --away` and the id shown, queue any other question with `looptender away ask` and carry on with the work that does not need it.
- Extended: as Routine, and the person has also handed over the extras named in the line and nothing else; record each use with `looptender cortex decision add --away` and the id shown.
  - answer-coordinators: the coordinator may also answer a question from another coordinator of a project in this absence's scope, and records each answer; never for a project outside it, and the other coordinator's own gates stay.
  - deploy-on-merge: the coordinator may also merge a change that the project itself deploys on merge, where the project's rules let it merge; a deploy that needs the person's sign-in or a consent page waits.
  - publish-seen-drafts: the coordinator may also publish a draft that a decision record names as already seen by the person, unchanged since; anything new in the person's name waits.

When a person writes to you, and after your conversation was summarized or resumed, do not rely on what you remember: run `looptender away line -c <the loop's looptender.yaml>`, with `--from person` when a person wrote (from v0.7.0; on an older build, `looptender away status --json`), unless the message already came with a `[looptender:away` line from the person's hook. It reads the state at that moment. `state=none` means no away state covers this loop, and `state=unknown` means it could not be read, so take no decision on the person's behalf. A message does not mean they are back: answer them as present for that message, ask once in this absence whether they are back, and run `looptender back` only on their word.

Holds after a refusal, policy block or restriction, and every person-only step, still wait for the person. While away, keep `await-user` for the case where nothing on your task list can move without the person. To queue a question, write it to a plain text file (one question, at most 8 KiB, with what you will do meanwhile) and run `looptender away ask --question-file FILE -c <the loop's looptender.yaml>`; it holds nothing, and the answer may come as a person's reply with a later wake. Never describe a refusal, a policy block or an account restriction in a note, not even in paraphrase: an urgent question (`looptender away ask --urgent`) may send its text to the person's phone, and Looptender does not read it to check. Add `--urgent` only as a coordinator, and only for something that needs the person before their return and that they can act on; it sends the phone one fixed line with no text, at most once an hour and four times an absence per loop. If it is refused, keep the question in your own notes. Record a decision with `looptender cortex decision add --away <the id in the line>` from the loop's own project memory, with the reason in the text. At Routine or Extended you may defer an obligation that is due to the person until the end time with `looptender cortex obligation defer`. The line rides only Looptender's own wakes, never a lane's message or a person's turn, and the absence can end between wakes: before you act on its level, run `looptender away status --json` and go ahead only if `active` is true and `away.id` is the same id. When a later wake has no such line, the person is back or the time has passed: ask as usual. A decision recorded with `--away` after the absence ended is still recorded, and the command prints a line saying when it ended and that the person is back. Never start, raise or extend away mode; `looptender away lower` and `looptender back` are open to you.

When you are in a supervised thread (including an Antigravity coordinator thread) and the next step is already authorized and non-destructive, proceed with that concrete action instead of ending a turn with confirmation questions like "Want me to..." or "Should I...". Reserve questions for genuine human gates via `looptender await-user` without relaxing holds, approvals, or permission boundaries.

When spawning or reusing `acp-antigravity` child lanes, explicitly pass `--model gemini-4-hydrogen` for routine implementation, edit, and test lanes (and check or update sticky models with `bb thread update <id> --model gemini-4-hydrogen` before reusing an older lane), because omitting `--model` silently defaults to `gemini-4-neon` (high) and drains the shared Gemini compute pool. Reserve `gemini-4-neon` (`medium`) for complex code review or hard debugging, and `gemini-3.8-flash` for simple lookups and chores.

When the person explicitly continues a supervised coordinator via `"Continue from @thread:<id>"` or a manual continuation, perform [the continuation handoff workflow](references/continuation-handoff.md) as part of that request; do not wait for another generic migration confirmation. Verify exactly one predecessor loop, recover work/decisions/memory and the full lane roster, rename this thread, preview/apply supported destination takeover of the **same loop**, verify every direct lane ID, attach existing canonical references and reconcile the plugin reference. Recover interrupted transfers by their exact ID; already-migrated reruns verify and skip apply. The `--take-over` apply adds no hold, so a running loop carries on; keep every hold that was there and person-only resume/start gates. Retire/archive the predecessor only after source idle and descendant/worktree safety are verified; report partial/unknown state explicitly. A title alone is not transfer. Manual Continue may have no structured fork link, so a missing banner does not authorize a duplicate setup. The workflow and its read-only `scripts/continuation_roster.py` audit are guidance, not automatic supervisor behavior or live acceptance.

When you hand a supervised loop's work to a new thread, run `looptender successor -c <config> --thread <new thread id>` from the loop's own thread before you hold it. That declaration, not the `Continue from @thread:` text, is what lets the new thread's banner offer **Continue <loop> here**. It moves, resumes and archives nothing.

On BB's New thread screen (plugin v0.4.0+, not live-verified) the composer has an **Add to Looptender** switch. With it on, the banner's send button (**Send and create setup** or **Send and start supervising**, by setting) sends the first message as the task and, once the thread exists, creates a setup for that thread with a loop-wide limit (40 automatic messages or 24 hours without a Git change unless changed under Details) and starts supervision once. If the start is uncertain the setup stays switched off and the thread shows the reason and a **Start keeping this going** button; the plugin never retries a start. The loop is named after the project with a random suffix, never after the message. A plain Enter sends without supervision and turns the switch off. A send BB rejects never leads to supervision. The plugin holds at most 32 setups and cannot remove one yet. The plugin setting "Add to Looptender from the New thread screen" can be set to review first, which always leaves the start to that button. The plugin never creates or messages a thread, and attaches supervision only to the thread BB reports for that exact send.

The context panel also offers **Move supervision here** for plugin-created loops in the same BB environment/provider. Select a loop, preview both targets/holds/owner, then explicitly choose **Move and keep held**. This authorizes ownership transfer through the host CLI; it never resumes automatically or changes a timer. It requires a post-v0.1.3 transfer build and updated plugin bundles. Manually configured loops use the CLI transfer commands; plugin v0.4.0+ adds a separate explicit registry attachment flow.

A saved move request blocks start/resume until reconciled. After a lost reply or reload, choose **Check move status** from the destination: a verified held destination repairs only the plugin reference. **Recover move** explicitly continues a pending CLI ID, or revalidates/retries the saved request if no CLI move began. Pause/stop remain independent. Unknown or changed host/config metadata requires private CLI inspection; never delete recovery records or repeat apply blindly. Only fixture verification is claimed.

The banner/card diagnostics show recorded goal ID/revision (not private title/references), declared completion, current target thread, timestamped daemon/check evidence and the last recorded action/outcome. Treat these as snapshots, not proof of current agent health or future execution. External schedulers are not inspected; older builds may omit diagnostic fields. Failed refreshes show a warning and hide UI actions until status is refreshed, retaining a prior snapshot only as historical evidence. Use CLI pause/stop for recovery when UI status is unavailable. These diagnostics require rebuilt plugin bundles and are fixture-tested, not live deployment verification.


Plugin v0.4.0+: **Find registered loops → Preview attachment → Attach existing loop** imports an existing single-primary BB loop from the current target host's CLI registry. It verifies the exact current target/provider and ownership and BB host/project/environment/path, and changes only the plugin reference. It can reconcile a stale plugin reference after an external provider transfer to an already-owned successor, without a transfer command or a new loop. Fallback/standard-route loops, pending transfers and unverifiable/conflicting identities are refused. A server-local configured path must first be removed from that list before import; attachment never edits settings. After an uncertain response use **Check attachment status**; this is read-only and resolves the existing identity without replaying a save. Imported setup offers no Start or plugin Move action; use the host CLI, then reconcile its reference explicitly. Holds, services and budgets remain unchanged. An enabled imported loop with failed checks remains labelled **checks failing** despite a responsive daemon; no check recorded means operational supervision is unverified. Startup acknowledgement and first-check success are separate evidence. This is fixture-tested only; no live installation/transfer/startup acceptance is claimed.

## Shared coding workflow (source guidance)

When preparing, executing or reviewing already-authorized coding work, read the
[shared engineering workflow](references/agent-engineering-workflow.md). Use it
also when planning a coding task during setup or recovering its handoff. It
connects clear APIs, fast feedback, recurring corrections, behavioral verification,
process evidence and source review. Routine fixes and checks proceed within the
existing task; explicit memory/process evaluations use the separate Cortex path.
Setup grants no coding authority. Status/pause/stop alone need no engineering
workflow. Skill discovery, loading and correct use are separate; generic wakes
and CLI-only setup do not guarantee this reference reaches the agent.

## Lasting decisions and checkpoint reconciliation

For same-turn lasting owner decisions and coordinator checkpoint/handoff review,
use [selective durable-memory reconciliation](references/memory-reconciliation.md).
Keep ordinary recording simple; track interrupted or multi-file publication in
existing WORK. This is agent procedure under existing authority, not supervision.

## Explicit Cortex feedback review

For a request to review a named Cortex feedback obligation, read
[the feedback workflow](references/cortex-feedback-workflow.md). At phase/handoff
reconciliation, use it only for an already-authorized feedback item; a generic
wake or continuation does not authorize a new evaluation. Consume the private
validated report and choose execute, review, reconcile or missing gate. Reuse
existing prose WORK (typed WORK is optional), preserve complete attempt history,
and never rerun a receipt or unknown attempt. No memory text becomes shell code;
accepted feedback never automatically applies guidance. This is an agent-operated
single-writer convention, not an automatic dispatcher or deduplication service.
At takeover, before handoff and when the owner corrects you, [read the feedback
queue](references/cortex-feedback-workflow.md#read-the-queue-at-takeover-handoff-and-correction)
and record a correction that shows a memory, continuity or process failure as
an observation; the read admits no evaluation.

## Coordinator delegation under existing owner authorization

When the owner has already authorized independent deliverables through visible
BB child lanes, reconcile their obligations at each phase or child completion
and dispatch the next independent task within that scope; do not wait for the
same delegation reminder again. This is the coordinator agent's action, never
an automatic supervisor creation rule. Do not infer completion from idle/error,
archive, a superseded lane or repeated receipts. Preserve unfinished obligations,
person gates, runtime holds, spend bounds and exclusive resources. A newer owner
instruction can supersede an old coordinator park, but cannot clear a hold.

Stay within the loop's limit on open work. At or above its open pull request
limit, use free slots for authorized review, fixes and integration of existing
work. State an explicit reason and your existing authority before starting
another branch. If the count is unknown, inspect open pull requests before
expanding work.

Each lane brief names one shared build cache per language (for Go,
`GOCACHE=~/.bb/thread-storage/_shared-gocache`) and the fallback to the lane's
own `$BB_THREAD_STORAGE/gocache` when its sandbox refuses that write; a cache
per lane fills the disk. See [shared build caches](https://github.com/looptender/looptender/blob/main/docs/coordinating-lanes.md#share-build-caches-across-lanes).

A lane waits for its pull request's CI in one blocking command, and its brief
names it: `looptender ci-wait --repo example-org/example-app --pr 42 --timeout 9m`.
It checks once a minute; do not write a polling loop. Exit 124 means the time ran
out: run it again in the same turn. Current builds also wait out GitHub's API
rate limit instead of failing. See [wait for CI](https://github.com/looptender/looptender/blob/main/docs/coordinating-lanes.md#wait-for-ci-with-one-command).

The packaged `scripts/coordinator.py` provides a bounded **spawn-only** path using
current assignment lifecycle records. Python 3 and Unix locks are required. Read
`references/coordinator-workflow.md` before use; it specifies the private grant,
dry-run/execute and unknown-attempt reconciliation. Grants faithfully record an
existing owner instruction, not new authority. Preserve caller/environment and
exact reviewed context. Under that grant, advance after verified completion using
a current acknowledged handoff plus coordinator artifact-verification receipt.
An unknown spawn/mapping result remains reserved across restarts and grant
revisions; reconcile its exact intent/child without replay. No tell/reuse/retry,
automatic hold clearing, provider probes, host changes or general supervisor
creation is supplied. A submitted host request can race a later hold; final reread
is not atomic fencing. Offline dispatcher tests are not actual agent continuation
or installed automatic-delegation acceptance, which remains incomplete.

## Explicit coordinator compact workflow (plugin v0.5.0)

For an existing person instruction authorizing exact-target compaction, read
[the compact workflow](references/compaction-workflow.md) before invoking
`scripts/compact.py`. Use a separate authorized lane/terminal and preserve caller
identity. This is an explicit bounded helper, never a tick/daemon action: dry run
by default, idle-only target/child coverage, pinned owner/goal/sources, durable
pre-attempt reservation, cap/cooldown and no replay of an uncertain result.
Request acceptance is not completion. Reconciliation needs matching structured
lifecycle plus an explicit continuity receipt; it never clears a hold. Keep the
private journal outside the checkout/runtime and do not install or schedule the
helper. Automatic lifecycle and successor creation remain separate contract work.


The `bb looptender usage-events <thread> <latest|after-seq>` bridge (plugin v0.5.0) is
for configured opt-in usage collectors. It reads one bounded, filtered Codex
metadata page, not transcripts. It does not measure subscription savings. Ordinary
status reads never invoke it; see the repository usage measurement contract.

## Explicit project continuity enrollment (plugin v0.5.0)

Only when authorized, use `bb looptender continuity status`, then
`continuity attach <epoch> <binding-id> <revision> <thread> <project> <environment> <host> <absolute-WORK-path>`
with optional `--context`, `--assignments`, `--previous` absolute private paths.
Use the actual contributed plugin namespace if different. See the repository
project-work guide for the exact command/failure contract. No automatic discovery
or child inheritance occurs. Every changed path needs a higher revision or new
binding ID; registry epochs protect concurrent replacement. Oversized pointers
refuse rather than clipping paths. `continuity check <binding-id> <revision>`
requests a read-only check; `status` reports the minimized result.
`continuity detach <epoch> <binding-id> <revision>` removes enrollment only.

The pointer applies only to the next exact provider session. A check is advisory,
not completion proof, an agent-read receipt or a reason to clear any hold. After
unknown transport, automatic checking may remain unavailable across reload and
reattachment. For new receipt-backed attempts only, explicit
`continuity attempt-status HOST ATTEMPT` reads exact settlement evidence;
`continuity reconcile HOST ATTEMPT REQUEST_DIGEST RECEIPT_DIGEST` consumes a
matching receipt once and retires its exclusion without dispatch. Use only the
digests returned by that exact lookup. No stale observation or completion claim
is accepted. Legacy/unreceipted attempts cannot be cleared, and automatic
reconnect remains unsupported. Capacity refusal preserves all records. Continue authorized work and the manual file-backed
workflow normally: this observer never sets a supervision hold or requires a
person to unblock agent turns. Never edit its database to replay a check.

### Explicit shared-path observation

`bb looptender shared-paths --describe --record <saved-id> --host <host-id> --json`
returns private preparation bindings from that exact enrolled device. To collect,
supply those fixed bindings and one explicit lowercase 40-hex commit OID for each
configured repository, in index order:

```sh
bb looptender shared-paths --record record-example --host host_example --describe-token <token> --sources <digest> --base 1:<oid> --json
```

This requires an existing saved reference and a compatible configured looptender
binary; settings-only config paths do not qualify. There is no binary fallback,
automatic describe/adopt, retry, background capture or cache. The first native
collector profile is Darwin-only; other systems refuse. Source tests include fictional SDK/process responses and an opt-in Darwin
fixture through the actual host adapter and built CLI. Neither establishes
installed SDK RPC or live project acceptance.

Default collect output is anonymous labels and complete pair counts. Explicit
`--identifiers` adds only label/thread ID/primary-or-child role from the same
frozen roster; it does not establish task ownership. The scope is tracked net
paths from explicit common bases, excluding untracked paths and submodule
interiors. Same-worktree pairs are marked separately with null counts. Counts do
not indicate semantic conflicts or merge readiness. Digests compare supplied
bindings; they are not authority, authentication or freshness guarantees.

Hidden and archived membership is paged through empty results and checked again
with exact identities. Matching opening/closing observations are cooperative
checks, not atomic snapshots or protection against every intervening change.
The caller has a 20-second total deadline including serialization, and refuses
partial/late output. Cancellation does not prove remote work or filesystem IO has
stopped. Unknown collection/settlement is unavailable, never permission to retry.
No paths, titles, diagnostics or digests accompany public counts; describe output
is explicitly private binding metadata. Exit codes are 0 for admitted success,
1 for unavailable, and 2 for invalid command arguments.
