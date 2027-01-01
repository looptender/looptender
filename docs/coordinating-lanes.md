# Coordinating lanes

A convention for a [coordinator](glossary.md): a conversation that hands out lane work and reviews it, and is the parent of those lanes. It is written for agents and the people who set them up. The usual shape is one coordinator per project: the session the person talks to, which hands work to lanes and is kept going by a loop while the person is away. Coordinators of different projects are peers and send each other requests, which can be declined and never carry approval.

**looptender enforces none of this.** It does not read a ledger, check a report's length, record approvals, choose a lane's starting route for the coordinator or limit nesting. Each rule below is something a coordinator does by itself. What looptender does for lanes today is listed [at the end](#what-looptender-does-for-lanes-today).

For authorized coding work, use the [shared engineering workflow](../integrations/bb-plugin-keepgoing/skills/keepgoing/references/agent-engineering-workflow.md)
through preparation, execution, verification, review and confirmed lessons. The
packaged BB skill routes coordinators and coding handoffs to the same reference;
repository instructions alone do not distribute it to every supervised agent.
This procedure preserves existing authority and all required source/check gates.

## Create a lane when its work is assigned

Do not start a lane ahead of the work. Creating a conversation runs a turn, and every later wake of that conversation reads its whole history again, so a lane created early costs a turn now and context later, even if it never does anything.

Until a lane's work is assigned, keep it as a row in a ledger file the coordinator owns:

| Lane | Handoff file | Worktree or base |
| --- | --- | --- |
| `example-app · docs page` | `briefs/docs-page.md` | new worktree from `origin/main` |
| `example-app · usage reading` | `briefs/usage-reading.md` | after `docs page` merges |

A row waits only for a reason: its dependencies, the configured limits, or one of the [reasons to hold back](#use-lanes-to-advance-independent-work). Create the conversation when the row is assigned, and point it at its handoff file. Keep the ledger outside the repositories the lanes work in: it is the coordinator's record, and it is what lets another conversation take over coordination.

## Reconcile existing lanes before parking the coordinator

Execution status is not an assignment outcome. Reconcile existing **direct** children against their explicit handoffs and the latest owner direction before declaring the objective finished or all work person-blocked. Do not wake every old lane merely because it is idle.

| Evidence | Coordinator’s next step |
| --- | --- |
| Idle, with an explicitly complete handoff | Verify the result and acknowledge the exact revision; do not replay finished work. Completion of one assignment does not complete the objective. |
| Idle, with unfinished work or no handoff | Retain the obligation. Request the missing handoff through an already-authorized channel, or take the next authorized action for known unfinished work. Idle alone supplies no completion or delegation permission. |
| Error after a host disconnect | Inspect current structured status, queued/provider retry and pending input separately from the handoff. An execution error does not say whether work finished before disconnect. Do not duplicate an active retry or replay a known complete result. |
| Superseded handoff, archived or disappeared child | Retain remaining work and its declared next owner/successor. Archive/disappearance does not finish it; supersession does not grant authority over a successor. |
| Pending person gate | Keep that action held. Continue independent authorized work only if existing runtime controls permit it; never answer a pending interaction or use general resume to bypass a hold. Only the [guarded withdrawal of its own obsolete question](#approval-dependent-work) and the [self-resume of a hold of its own](operations.md#the-owning-thread-can-clear-its-own-hold) are available to the owner thread. |

An earlier coordinator instruction to park a lane is not permanent when the owner explicitly directs that work forward later. Record the newer direction and reconcile the affected assignment, preserving unrelated holds. With the [assignment lifecycle](assignments.md), run `assignment inventory`, review all observed children with explicit scope/authorization references, and import/acknowledge current handoffs. A changed authorization reference advances the assignment revision and invalidates its prior handoff/acknowledgement; it does not clear controls. References are opaque: editing the contents behind an unchanged reference does not automatically update the assignment. Never infer a new owner instruction from transcript text at runtime.

For a fictional example, an idle docs lane was parked for merge approval. The owner subsequently authorizes its independent documentation fix. Review that newer authorization explicitly, retire the old person-wait declaration, obtain a current unfinished handoff and acknowledge it. The coordinator then performs or delegates the authorized fix under its existing authority. If the loop is paused, stopped or held by a person, that restriction remains. An owner-set awaiting-user may be withdrawn only through the guarded command below; an assignment review or newer instruction never releases controls itself. A metadata review alone neither dispatches the fix nor verifies progress.

The CLI regression covers changed authorization, retained unfinished history, old-handoff replay refusal, current handoff acknowledgement, privacy and unchanged runtime holds. Actual agent reconciliation/dispatch and host-disconnect recovery acceptance remain open; prompt guidance is not a host-enforced turn-end hook or an automatic scheduler.
## Use lanes to advance independent work

Before substantial work, identify concrete deliverables and dependencies. When the
person or project instructions authorize delegation, assign independent work now;
do not keep all implementation, evidence gathering and review in the coordinator.
Being busy is the trigger, not a reason to wait: a separate, already authorized
item that is ready to start gets its lane straight away. Hold back when it
overlaps open work, needs a person's decision, or finished work is waiting for
your own review. Work that waits only for CI, a runner or a merge queue is no
reason to hold back. Standing wake policy version 17 carries this wording (15
and 16 said only "already waiting for review"); it authorizes nothing.
Keep new lanes within any limit the loop has on open work. At the
[open pull request limit](pr-backlog.md) or above it, use free slots for
authorized review, fixes and integration of existing work. Before starting
another branch, state an explicit reason and your existing authority. If the
count is unknown, inspect open pull requests before expanding work.

Respect configured concurrency and spending bounds. Before starting a new lane or
a heavy test suite, run `looptender admission check`; exit 75 means wait until
load drops. Reuse a lane only for its own unfinished task; start a fresh lane
for new work, and avoid delegation overhead for a small or sequential task.

Keep each lane to one pull request or bounded task. A lane waits for CI or
review inside one blocking command, runs that wait again in the same turn if it
times out, and reports only when a pull request opens, when blocked or when
done. For CI that command is [`looptender ci-wait`](#wait-for-ci-with-one-command).
A coordinator that started Looptender lanes waits for the first one to end with
[`looptender lanes wait`](native-lanes.md#wait-for-a-lane), run in the
background: it is read-only and prints one pointer line per ended lane.
A coordinator never polls lanes or CI and takes no turn only to check
status. It does not hand coordination off because of context size where the
provider compacts a long conversation automatically: the same conversation and
loop carry on. It hands off only for a usage limit, a provider change or a
person's request, through the existing handoff controls. Standing wake policy
version 11 carried these habits in one short paragraph, together with a clause
to tie the next step to an evidenced gap in the current goal; version 13
replaces its earlier advice to hand off at about 350–400k tokens of context with
this rule, and version 16 adds running a timed-out wait again. A loop following
policy updates receives it at its next permitted wake. The habits grant nothing
and do not change when a wake is sent. The [context window
readings](operations.md#context-window-reading) in `status` stay diagnostic, and
a [context handoff proposal](operations.md#context-handoff-proposal) appears
only when a person configures one.

In BB, a request for child lanes means visible child conversations parented to the
coordinator. Internal subagents and named research topics are not equivalent to
that visible roster. Record the actual child ID, assignment and result pointer.
Give each lane a bounded scope, expected output, verification and separate file or
worktree ownership. Keep a shared signed-in browser or another exclusive resource
with one owner; other lanes can independently review exported evidence.

While a lane or CI is running, advance another authorized deliverable. When all
remaining work depends on a pending result, wait for that result rather than
repeatedly querying it. Review new evidence once; repeat a check only when changed
source, a failed check or an unresolved concern warrants it. Required checks on a
changed merge head or base still apply. An idle lane with an unfinished assignment
needs reconciliation, not an automatic completion claim.

New setup prompts contain this guidance. Recorded, unchanged prompt files follow
the running build’s current wording at a permitted wake without rewriting the
saved file. Edited, unrecorded, custom and inline prompts are sent as written;
a person can review `looptender prompt-policy apply -c CONFIG` to update a
generated file, preserving its task and existing authority. Updating a binary or prompt
never releases controls or wakes a held loop. Guidance does not make looptender
create conversations, dispatch work, grant permission or infer completion from
transcripts.

Acceptance remains open: observe a coordinator assign two authorized independent
deliverables to visible child lanes, advance a third while they run, reconcile a
completed lane once, and preserve a later person-only gate. Include a dependent
single-task control where no extra lane is created. Record output and elapsed
progress; a changed prompt alone does not establish faster completion.

## Wait for CI with one command

A lane waits for its pull request's workflow runs with `looptender ci-wait`, and
the coordinator writes that command into the brief:

```sh
looptender ci-wait --repo example-org/example-app --pr 42 --timeout 9m
```

- It checks once a minute. Lanes on one GitHub login share its hourly API limit,
  so do not shorten `--interval` or write a polling loop. At that limit it waits
  until the time GitHub states and says so; it does not report a failed check
  (from v0.6.0; an older build checks every 30 seconds and exits 1 at the limit).
- Set `--timeout` below the longest command the lane's agent may run. Exit 124 is
  the timed-out wait [described above](#use-lanes-to-advance-independent-work).
- Exit 0 means every run passed, was skipped or was neutral. Exit 1 with a result
  line means a run failed; exit 1 with only an error means GitHub could not be
  read, which says nothing about the checks. Exit 3 means no run appeared.
- It pins the head commit when it starts, so start it again after a push. It
  follows GitHub Actions runs only, not other services' checks or commit
  statuses, and does not show that a pull request is
  [ready to merge](pr-ready.md).

Every option and the rate-limit rule are in [operations](operations.md#ci-wait).

## Share build caches across lanes

Every lane that builds code fills a build cache, and a cache kept per lane is
paid for again by each lane. Many lanes each holding their own Go build cache
can fill a disk. Point every lane at one shared cache per language instead, and
put that rule in each lane's brief:

| Language | Shared location | Variable |
| --- | --- | --- |
| Go build cache | `~/.bb/thread-storage/_shared-gocache` | `GOCACHE` |
| Go module cache | the user default (`go env GOMODCACHE`), already shared | `GOMODCACHE`, left unset |
| npm | `~/.bb/thread-storage/_shared-npm-cache` | `npm_config_cache` |
| pip | `~/.bb/thread-storage/_shared-pip-cache` | `PIP_CACHE_DIR` |

Go, npm and pip lock their caches for concurrent use, so lanes can share them.
A Cargo `target` directory or another per-checkout build output is not a cache
to share; it stays with its worktree and goes when the worktree goes.

A lane must be able to write the shared directory. On 2026-12-06 a Claude Code
lane in BB, under its default command sandbox, could write anywhere below
`~/.bb/thread-storage`, including the shared Go cache; a build there succeeded. The same sandbox
refused writes to the user's default Go build cache and module cache outside
that directory: modules already downloaded were read, but a build that needs a
new module cannot download it from inside the sandbox.
Other hosts and sandboxes may allow only the lane's own thread storage. When a
write to the shared location is refused, the lane falls back to a cache in its
own storage, `$BB_THREAD_STORAGE/gocache` for Go (`npm-cache`, `pip-cache` for
the others), and says so in its report. Keep to these fallback names, so a
person can tell a lane's caches from its notes and other files.

A line a coordinator can paste into a brief:

```text
Go: GOCACHE=~/.bb/thread-storage/_shared-gocache for every go command; if the sandbox refuses writes there, use $BB_THREAD_STORAGE/gocache and say so in your report.
```

## Put Cortex first in every brief

For a loop with project memory, run `looptender cortex check -c <config> --startup --private` once when the coordinator starts, takes over or resumes after its conversation was summarized. Skip routine wakes. Keep the report local. Review warnings, then read the handoff and the decisions relevant to the next action. A clean result grants nothing. On an older build without `--startup`, use `cortex check -c <config>` and read the records directly.

An agent reads what its first message points at. Given only a thread to
continue, it reads that thread's history, and a decision recorded since in
Cortex is missed. Every brief a coordinator writes (a lane brief, a handoff or
transfer brief, a successor's first message, a short wake written by hand)
names the project's Cortex memory and asks for it first. Paste one of these,
with the real path or configuration:

```text
Cortex first: before searching BB threads, transcripts or session logs for context, decisions or history, read the project's Cortex memory, starting with /private/example/memory/MEMORY.md, its decisions record and the shared rules, then search it with `looptender cortex recall --query TEXT` or the cortex_recall MCP tool. Thread history supplements Cortex; it does not replace it.
Cortex first: before searching conversation history, run `looptender cortex recall -c /private/example/looptender.yaml` (read-only) for the memory index, then the same command with `--query TEXT`, or the cortex_recall MCP tool, and read the records it names.
```

Use the first when you know the memory directory, the second when the lane
works for a loop that names one but you do not have the path. The index plus
search is the [default delivery](cortex-recall.md#default-delivery-the-index-plus-search);
attach a scope packet only when you choose to, for example in a handoff, and
say in the brief that it is attached. Messages that
looptender writes itself carry an equivalent line: see
[Cortex first in wakes](cortex-recall.md#cortex-first-in-wakes).

## Keep the docs current

Regular documentation upkeep is optional, and each project decides. Standing wake policy versions 12 to 15 asked every coordinator for it; version 16 does not. To have it in your project, paste this into the loop's task file before setup, or into the project's `AGENTS.md`:

```text
Documentation upkeep is standing coordinator work. Where authorized, after every few merged pull requests, have one docs lane refresh the roadmap and capability records against merged work, recheck privacy and data-handling statements against the source, and retire stale or duplicate docs through a reviewed pull request; version control keeps their history. A docs edit does not close unverified acceptance. This grants nothing.
```

Setup copies the task file once, so for a loop that already exists use `AGENTS.md`: editing the loop's saved `prompt.md` stops it following policy updates until you run [`prompt-policy apply`](setup.md#standing-wake-policy). An upkeep pass covers:

- **Roadmap and capability records.** Tick or reword items against what is actually merged, keeping source, tests, installed builds and live behaviour apart. A docs edit does not close an unverified acceptance criterion.
- **Privacy and data-handling statements.** Recheck what the docs say is read, stored, sent or kept private against the current source and correct the docs. If the source is what is wrong, report it as separate work rather than changing it in the docs pass.
- **Stale and duplicate pages.** Retire them by removing them in a reviewed pull request that lists each file and the reason. Version control keeps their history, so an outdated page is not kept around for reference. Release notes, the changelog and decision records are history, not stale pages.

The pass is one ordinary pull request with the usual review and merge rules. It does not touch memory, decision records or other runtime state outside the repository, and it does not start a hosted docs site. looptender does not count merged pull requests, schedule the pass or check that it happened; this is a convention the coordinator keeps.

## Approvals, checks and processes

Standing wake policy version 16 carries three rules for every following loop. They grant nothing, and looptender does not check that an agent keeps them.

- **An approval is explicit.** Where an action needs approval, a request to look at it or to be told first is not the approval. Wait for a yes that names the change and its revision. Work that is already authorized needs no new question.
- **Check results are read, not remembered.** Read each check result on the exact current revision, and take the revision from the repository.
- **Stop only your own processes.** Stop a process you started by its recorded process or task ID, never by name or pattern, which can match a person's work or another lane's. Looptender adds this rule to every Looptender lane's brief too, because lanes do not receive the wake policy.

## Report by pointer

A lane reports with a path and a few lines: the pull request or file, the commit, what was checked, and what is open. Anything longer goes in a file whose path the report names. Do not restate a brief or a diff in a report; the coordinator reads the file if it needs the detail, and every restatement is read again on every later turn of the coordinator.

## Review level

A loop's [review level](review-level.md) (`light`, `standard` or `thorough`) says which Low and nit findings a review lane blocks on. Read it from the wake's `Review level:` line, or from `looptender review-level show`; a loop with neither is at `standard`. Put the matching line in every review or merge brief:

```text
light:    List Low and nit findings in the PR for follow-up; do not block on them.
standard: Block on Low findings until each is fixed or answered with a reason; list nits for follow-up.
thorough: Block on every Low and nit finding until it is fixed.
Always:   Independent review, green checks on the current head and base, and every security, privacy or above-Low finding block.
```

The last line goes in at every level. Only Low and nit findings move between blocking and listed for follow-up; a level never skips the independent review or the green-checks rule, never lets a security or privacy finding through, and approves nothing. A finding listed for follow-up is still named in the reply, in its own words, with what happens to it. Lowering the level is a person's action from their own terminal; a coordinator or lane never lowers it, and may raise it when a change warrants more care.

## A decisions record the loop names

Keep a person's standing decisions in one file per line of work. The person owns it, and it sits outside every repository. Record the person's words verbatim, with the date, where they were said and what they cover, and say in the conversation that you recorded them. A ledger in one conversation's storage reaches a new coordinator only when that coordinator is pointed at it. A configured named record can be delivered as a pointer; delivery does not prove that a later agent read it.

Name the file with `looptender decisions set`. The loop then points every full `prompt_goal` wake at it, and `status` shows whether it is there and when it last changed, without ever opening it. See [decisions record](decisions-record.md).

Rules the person keeps for every project belong in one file of their own, outside every repository. Name it with `looptender shared-rules set`; every full `prompt_goal` wake then points at it and asks the agent to read it in full before choosing work. It grants nothing. See [shared rules record](shared-rules-record.md).

When the loop's project has a confirmed working agreement, every full wake and handoff brief carries it. Copy it verbatim into each lane brief you write; Looptender adds it itself to a lane it starts. When it changes, the next wake says so: pass the new copy to running lanes. See [working agreement](working-agreement.md#how-it-reaches-the-coordinator-and-its-lanes).

When a loop names a project memory directory, every full `prompt_goal` wake and handoff brief also carries a fixed [Cortex-first](cortex-recall.md#cortex-first-in-wakes) line: read Cortex before searching conversation history, or run the read-only `cortex recall`. Standing wake policy version 14 says the same.

Memory, continuity and process failures go in one Cortex feedback records file per line of work. Name it with `looptender feedback-records set`; every full `prompt_goal` wake and handoff brief then points at it and asks the agent to read its queue at takeover and before handoff, and to append one observation in the same turn when an owner correction, a review finding or its own check shows such a failure. See [feedback records file](feedback-records.md).

## Record approvals verbatim, with their source

When a person approves something, copy their exact words into the ledger with where they said it (the conversation and message, or the pull request comment). A pull request comment counts only when an agent cannot post from the same account; see [taking the approval](decision-prs.md#taking-the-approval). Then:

- A request is not an approval. "Could you look at merging this?" asks for a look.
- Nothing transfers by implication. Approval to merge one pull request does not approve the next, approval given to one lane does not pass to another, and an approval does not survive a change of coordinator unless the ledger or the durable record records it.
- A lane acts on an approval only when the coordinator hands it the recorded words and their source.

## Keep standing decisions in the durable record

A ledger in one conversation's storage is a working record. A new coordinator gets it only when pointed at it, and another provider or a session without access to that storage does not get it at all. Provider memory exists for some agents and not others. Use the configured durable record across sessions; its pointer being available does not establish discovery or an actual read. When a person makes a decision that matters beyond the current conversation, such as a scope, a priority, a boundary or an answer to a design question:

- **Record it in the same turn, in the project's durable record**: the file or document the person or the project's instructions name for this, for example `notes/decisions.md` in a private folder the person owns. Record the person's words verbatim, the date, where they said it and what the decision covers. Then say in the conversation that it is recorded and where.
- **If no durable record is named, tell the person** and keep the decision in the ledger until they name one. Do not choose a place they did not configure.
- **Before handing coordination to another conversation**, check that every standing decision in the ledger is also in the durable record. The incoming coordinator reads the durable record first.

For the simple same-turn path and bounded recovery of partial note/navigation
publication, follow [selective memory reconciliation](../integrations/bb-plugin-keepgoing/skills/keepgoing/references/memory-reconciliation.md).
A discoverable standalone record needs no index edit; indexed stores follow their
existing convention. Track complex reconciliation in existing WORK, not a new ledger.

A wake is not a decision, and neither is the task text it carries. An approval of one pull request or one action is not a standing decision; it stays in the ledger. Recording a decision grants nothing. An approval still follows [record approvals verbatim](#record-approvals-verbatim-with-their-source), and a hold still needs a person. Standing wake policy version 9 carries this rule as one short line. A loop following policy updates receives it at its next permitted wake, and a new setup writes it. looptender does not read, write or check the durable record.

## Choose each lane's model and effort when starting it

Decide the model and the effort level as part of creating the lane, from the work in its handoff file, and record the choice in the ledger row. Choose the starting route explicitly. A later [move at a usage limit](#what-looptender-does-for-lanes-today) depends on the steps enabled for that loop. Since v0.4.0: for a BB loop that opts in with `bb.children.record_models`, `status` counts the direct lanes by the provider, model and effort each was [started with](operations.md#what-lanes-were-started-with), so a person can see whether this convention is being followed; nothing acts on it.

`lanes spawn` refuses a Looptender lane whose route is outside the loop's [`model_policy.lanes`](configuration.md#model_policy) or above the [effort ceiling](native-lanes.md#spawn) (after v0.6.0). A BB lane is not checked.

How to choose, also a convention that looptender does not enforce:

- The coordinator runs on the strongest model among itself and its lanes, and chooses each lane's model by the task.
- A lane's model is never stronger than its coordinator's.
- Match the model to the work. Code and design-heavy work gets the strongest lane model. Docs, wording, mechanical edits and simple reviews get a mid model. Lookups and status checks get the smallest. Reviews of code changes stay on the strongest lane model or with the coordinator.
- The coordinator steps in when a lane is stuck, has been wrong twice, or the task has turned out harder than its model. It does the work itself or re-runs the lane one level up, rather than letting it grind.

### Antigravity and Gemini 4 model tiers

As of November 2026, when running coordinators and lanes on Antigravity or the Gemini 4 API (also a convention looptender does not enforce; check live limits in the provider's console or status because plans and pricing change):

- **Multi-file feature PRs & refactors (daily driver):**
  - **In Antigravity (Pro/Ultra):** Use **Orchestrator (Neon)** — it plans with `gemini-4-neon` and delegates file edits and test loops to the cheaper `gemini-4-hydrogen`, stretching the 5-hour/weekly compute pool while keeping frontier accuracy.
  - **Over the API:** Plan and review with `gemini-4-neon` (`medium` or `high`), then hand execution to `gemini-4-hydrogen` (`high` or `medium`) via `previous_interaction_id`.
  - **Do not push `gemini-4-hydrogen` to `xhigh`:** `gemini-4-neon` `medium` scores higher, runs nearly 2× faster, and costs less per task than `gemini-4-hydrogen` `xhigh`. Keep Hydrogen at `medium` or `high` for routine edits and test fixes.
- **Hard debugging / system design (escalation):** Use `gemini-4-carbon` or `gemini-4-neon` at `high` / `xhigh` (Neon `high`/`xhigh` matches Carbon `high` on benchmarks in less than half the time).
- **High-volume PR chores (summaries, release notes, lint/triage, lookups):** `gemini-3.5-flash-lite` (or `gemini-3.8-flash` where available).
- **`gemini-4-argon`:** Superseded by Neon for general coding and PR work; reserve for tasks that specifically need its lower hallucination rate.

Quota-saving habits for Antigravity loops and lanes:

- Google AI Pro and Ultra meter Antigravity from a shared compute pool across Gemini models (5-hour refresh up to a weekly cap; partner Claude and GPT models draw from a separate pool). Heavier models, higher thinking levels (`xhigh` > `high` > `medium` > `low`), and long conversation histories drain the pool fastest.
- Start a fresh thread/lane per PR or ticket rather than re-sending huge chat contexts across unrelated work.
- Explicitly set `thinking_level` in API calls so model swaps do not silently spike output tokens (`gemini-4-neon` and `gemini-4-hydrogen` default to `high` when unset, whereas `gemini-4-carbon` and `gemini-4-argon` default to `medium`).
- Avoid the free Gemini API tier for private or work repositories (free-tier content may be used to improve provider products, and free projects have tight per-project rate caps).

## Keep nesting shallow

Prefer two levels: a coordinator and its lanes. A lane coordinates lanes of its own only when the work needs it, and then it follows this page as their coordinator.

Each level costs a full turn at that level's context. A result from a lane's own lane reaches a person only after its parent lane runs a turn to relay it and the coordinator runs another to read it, and each of those turns reads that conversation's whole history. A relay is never cheaper than the conversation relaying it, and detail is lost at each one.

## Where the text lives

The full rules live on this page. A coordinator's wake prompt carries at most three short lines, because the wake prompt is sent again on every wake:

```text
Start a lane only when its work is assigned; until then it is a ledger row.
Lanes report by pointer: a path and at most five lines.
Act only on approvals recorded verbatim with their source; a request is not an approval.
```

Point the coordinator at this page, or a copy of it, from its handoff file rather than pasting the rules into the prompt.

## What looptender does for lanes today

looptender supervises the loop's own conversation. For a BB loop it also knows the loop's direct lanes by count and state. The rules are in [architecture](architecture.md#rules-that-do-not-bend) and the [glossary](glossary.md); in short:

- **Does:** count lanes and their states; let a working lane keep the loop from looking idle, and allow an ordinary parent wake when no child is active, without inferring completion; escalate a lane's pending question to a person; report lanes in error; retry a failed lane's turn when the loop opts in with `bb.children.retry_errored` ([lane recovery](operations.md#lane-recovery)); stop lanes when a person asks with `stop --lanes`; cancel [the retry BB itself queued](fallbacks.md#replace-blocked-child-lanes) on a lane stopped at a usage limit just before replacing it after a handoff, or before moving it to another model (unreleased); with [`bb.lanes: same`](fallbacks.md#move-lanes-at-a-limit-too) on a step of the list, change a lane that stopped at a usage limit to that step's model in its own conversation and tell it to continue, and put it back on its earlier model once that limit has passed (unreleased); say in a handoff brief how many lanes were working; with the opt-in `progress.lanes`, let a lane starting or finishing a turn extend the no-progress timeout a bounded number of times without Git progress ([lane progress](design/lane-progress.md)); with the opt-in `progress.lane_slots`, tell an idle coordinator once per change in its working lanes that slots are free ([free lane slots](operations.md#free-lane-slots)), and say in an ordinary wake how long no lane has been working ([no lanes running](operations.md#no-lanes-running)); and, since v0.4.0 with `bb.children.record_models`, count the direct lanes in `status` by the provider, model and effort each was started with. See [BB child awareness](operations.md#bb-child-awareness).
- **During a handoff to a new BB thread**, Looptender [tries to move up to 50 direct lanes](fallbacks.md#child-threads-follow-the-handoff) unless the candidate turns that off. Check both coordinators for lanes still working before assigning the work again. Changing a lane's parent leaves its provider unchanged. A [successor for a lane blocked by a usage limit](fallbacks.md#replace-blocked-child-lanes) is a separate thread.
- **Limits.** Looptender does not read a lane's message text, maintain the coordinator's assignment ledger, check approvals, limit nesting or set report sizes. Model and effort changes stay within the steps a person turned on.

Looptender lanes are separate: when a person enables them for a loop, the loop's own session or a person can start one with `lanes spawn`, in its own worktree on a configured route. At the lane's own usage limit, a check may [resume the lane](native-lanes.md#moving-at-a-usage-limit) on another model of the same agent and login or, with a person's [provider change rule](native-lanes.md#reviewing-a-provider-change), start a fresh session on the other provider. Both options are unreleased and off by default. The new session gets the original task and access to the same worktree and handoff folder. Looptender sends no transcript. Check its state before assigning the work again. A check records how it finished and wakes the coordinator once. See [Looptender lanes](native-lanes.md).

The opt-in record below adds explicit assignment evidence and an explicit awaiting-user precondition; it does not add automatic scheduling or approval authority. Remaining planned coordinator support is listed in the [roadmap](roadmap.md#coordinating-lanes-planned).

## Explicit assignment lifecycle

For an opted-in BB coordinator, use the [assignment lifecycle commands](assignments.md)
for an initial direct-child review and subsequent lane handoff imports and acknowledgements.
Keep BB execution separate from outcome and declared availability. Missing or unacknowledged
handoffs require reconciliation, even for an idle lane. A pending merge approval holds that
action; continue independent authorized review/fix work and repeat the question only with
material new information. Automatic scheduling and mandatory end-of-turn handoffs remain
unverified host/runtime acceptance; the explicit awaiting-user guard does not supply them.

## Finish work before expanding the backlog

The opt-in [PR backlog safeguard](pr-backlog.md) consults structured GitHub evidence during an ordinary wake. Configure an explicit repository and WIP threshold; counts include held work and drafts. At the threshold, finish authorized reviews, fixes and integration before opening more branches. If more work is necessary, record the explicit reason and the authority already granted. A threshold notice is not permission to merge, combine PRs, dismiss reviews or change a hold. Unknown evidence is not an empty backlog. This feature supplies evidence and a fixed reminder; these coordination decisions remain the coordinator's.

## While the person is away

The [away line](operations.md#when-the-person-is-away) rides only Looptender's own wakes, never a lane's message, and an absence can end between wakes. Before acting on its level, run `looptender away status --json` and go ahead only if `active` is true and `away.id` is the same id; otherwise ask the person as usual.

Never describe a refusal, a policy block or an account restriction in a note, not even in paraphrase: an urgent question (`looptender away ask --urgent`) may send its text to the person's phone, and Looptender does not read it to check.

A coordinator marks a question urgent only when it needs the person before their return and they can act on it; progress, completions and anything for information go in the digest. A lane never sends one: it asks its coordinator, which decides.

## Approval-dependent work

Hold the action that needs approval and continue independent authorized tasks under existing controls. Before whole-loop `await-user`, inventory remaining objective obligations, including coordinator-owned and undelegated work, their current source/revisions, acceptance evidence, dependencies and person gates. Assignment rows cover declared lanes, not the entire backlog. Missing, partial or stale obligation evidence requires reconciliation; it cannot prove that all work needs a person. Where explicit current captures exist, use the [read-only coverage command](../integrations/bb-plugin-keepgoing/skills/keepgoing/references/coordinator-coverage.md) at the phase/wait boundary; it neither authenticates authority nor enforces a host turn-end hook. Keep known independent work visible beside unrelated unknown coverage.

Repeat an approval question only when material new information arrives or the decision changes. Enter awaiting-user only when all remaining authorized work requires a person. A recorded pending approval is neither an approval nor a reason to abandon unrelated work. Use each obligation’s actual repositories and artifact revisions: unchanged root Git history cannot establish whether a child’s deployment or documentation work is accepted. A child handoff is stage evidence, not whole-objective acceptance.

When work is already authorized and non-destructive under existing controls, proceed directly with the next concrete action instead of ending a turn with filler confirmation questions such as "Want me to..." or "Should I..." (including in Antigravity coordinator threads). Reserve questions for genuine human gates through `looptender await-user`, keeping holds, approvals, and permission boundaries intact.

For example, fictional PR42 awaits the owner's merge approval, while PR43 has an already-authorized independent review and PR44 has an already-authorized test fix. Keep PR42's merge held, perform the PR43 review and PR44 fix, then report their evidence. Do not repeatedly ask to merge PR42 without new information. Ask a person when only approval-dependent work remains. A runtime hold already in place still wins, subject only to the existing narrow owner-question withdrawal below and the owner's [self-resume of a hold of its own](operations.md#the-owning-thread-can-clear-its-own-hold); general resume is not available to the supervised session.

When the action that needs a person is a change with a diff, carry it as a draft pull request with the `needs-decision` label and the person as assignee, and keep going: see [decisions as pull requests](decision-prs.md). Anything private, and a question with no diff, stays with `await-user`.

If the owner thread set a whole-loop `await-user` question that is now obsolete, it may run:

```sh
looptender await-user --withdraw -c /private/example-loop/looptender.yaml --note 'The question is obsolete; independent authorized review remains'
```

The [withdrawal guard](operations.md#withdrawing-the-sessions-own-question) requires the same owner/generation, exact unchanged control record, matching last control-history evidence and an unarchived loop. The command restores the record from before that question, including any underlying person, pause, stop, disabled or completion restriction and retained history. Withdrawal is not approval of the original action or a general resume. If it refuses, or restores another hold, leave that restriction intact and report the precise remaining person-owned action. Do not unset caller identity or edit runtime records. Chat replies, deployment receipts and new instructions never automatically answer a pending interaction or release a hold.

A completed lane, an idle coordinator and a completed supervision loop are different states. App relaunch, a bounded child result or roadmap continuation does not withdraw completion. Since v0.4.0, Darwin/Linux binaries provide [completion-only renewal](operations.md#completion-only-renewal), an external person-operated command that preserves historical evidence and refuses conflicting holds. An installed v0.3.0 binary does not provide it. Ordinary resume, including native Dock/menu Resume, has broader effects: it clears multiple holds and retained question/note state. [Completion-only delegation](operations.md#completion-only-delegation) requires a genuine external person to issue a bounded grant to a named non-target BB caller. Existing valid BB owners distinct from the target can still use direct renewal; only the named nonowner exception requires a grant. Retained chat approval never creates that record, and the supervised target cannot issue or use it. Current installed support and any real recovery remain separate; existing generic ownership and self-resume guards are unchanged. This guidance never restores history by editing runtime files.

This is a separate coordination acceptance case. Observed coordinator stalling is not proof of a looptender runtime defect. The backlog safeguard does not inspect assignments or approval text, decide which work is independent, set awaiting-user based on this scenario, infer permission from transcripts, or bypass self-resume restrictions. Automatic child dispatch/approval and host handoff compliance remain open. The separate [explicit independent-work coordinator wake](assignments.md#opt-in-coordinator-wake-for-independent-work) uses typed readiness, existing gates and durable attempt consumption; the assignment record alone does not supply those capabilities.

### Completing the whole objective

When a phase finishes, verify its result and reassess the remaining objective
before deciding what to do next. If an independent authorized step can proceed,
take one concrete next action; repeated terminal receipts are not new progress.
For example, a fictional implementation phase has verified results and all its
lanes are idle. An offline integration review is authorized, while a later live
release needs a person. Continue the review and keep the release held. Missing
authorization or a runtime hold still prevents the affected action; idle lanes
alone establish neither completion nor permission.

New `init` prompts include this guidance. Existing saved prompts are not rewritten.
This is a coordinator instruction, not automatic dispatch or a runtime guarantee.
The phase-settlement acceptance case remains open until observed coordinator
behavior verifies continuation, duplicate-receipt handling and preserved holds.

Establish the goal's objective/acceptance/scope references before assigning lanes;
record each lane's explicit scope and reconcile its handoff. A finished milestone,
an idle roster or a worker disappearing is not a declaration that the whole
objective is done. Use the separate opt-in [completion review](assignments.md#whole-objective-completion-review)
to require complete acknowledged obligations, fresh direct-child coverage and an
explicit whole-objective attestation bound to the current goal/review. For a
zero-child objective the attestation remains required; child inventory cannot
verify acceptance. This safeguard does not schedule independent work, manufacture
approval, enforce host turn-end handoffs or resume a held coordinator.

## Bounded coordinator-owned dispatch

For an existing owner instruction authorizing new visible child lanes, the
packaged keepgoing skill supplies a
[spawn-only coordinator workflow](../integrations/bb-plugin-keepgoing/skills/keepgoing/references/coordinator-workflow.md).
Its private grant records scope and local bounds; an agent-written declaration
is not person authentication. Current controls, owner/goal/source bindings,
complete assignment inventory and typed BB metadata must agree. Unknown requests
retain task/resource/attempt/slot reservations across restarts and grant updates.
Verified current artifact settlement can dispatch the next independent task;
repeated receipts do not replace progress. Error/archive/supersession keeps the
old obligation visible, and independent new work can proceed when permitted.

The helper is invoked by the coordinator agent, never a tick or daemon. It does
not reuse/tell/retry children, clear holds or guarantee global concurrency/spend.
A hold arriving after host submission can race creation; the helper preserves
that uncertainty rather than claiming rollback. Python 3/Unix locking and private
local state are prerequisites. Offline behavioral execution remains separate from
actual agent continuation and installed acceptance. Those acceptance criteria,
including broader automatic delegation, remain open.

## Conserve context at a safe boundary

Use the [context efficiency policy](design/context-efficiency.md) when a person
requests compaction or a successor. Preserve dated goal/tasks/ownership, approvals,
holds and pending lane obligations before an exact-target structured compact.
Verify matching completion and subsequent continuity; request acceptance and a
smaller context alone do not prove completion or subscription savings. Prefer
one result pointer after verification to repeated status relays. Automatic compact
policy and expanded successor creation still need dedicated contract review.

When an agent starts a continuation thread via `"Continue from @thread:<id>"`
(or a manual continuation), read the project's Cortex memory first
([Cortex first](#put-cortex-first-in-every-brief)), then the predecessor's title
and handoff, and immediately rename the new BB thread with
`bb thread update "$BB_THREAD_ID" --title "<project> · <goal> (<provider>)"`
(see [names](glossary.md#names)). Keeping the title specific to the work prevents
BB and looptender display names from staying on `"Continue from ..."` or generic
placeholder titles.

For an explicit person continuation of an existing supervised coordinator, the
incoming agent also performs the packaged [continuation handoff workflow](../integrations/bb-plugin-keepgoing/skills/keepgoing/references/continuation-handoff.md):
verify exactly one predecessor, recover canonical work and lanes, preview/apply
state-preserving transfer to the current thread with destination takeover, verify
lane IDs, reconcile references and retire only when idle and safe. No second
generic migration confirmation is needed. Transfer remains held for person
resume/start. This agent workflow does not add transcript discovery
to the supervisor or plugin, and is distinct from the separate-state
`init --succeeds` form described below. Installed/live acceptance is unverified.

What each side of a handoff does, also when the new thread is in another BB
project on the same host (the declaration is described just below). A new
thread on another host is not covered: the plugin finds and continues only
loops registered on the new thread's own host.

- **The outgoing coordinator** runs, from its own thread, as its last two
  steps: `looptender successor -c <its config> --thread <new thread id>`, then
  `looptender await-user -c <its config> --note "handed to the new thread"`.
  The await-user holds the loop by its own hand, which is the only hold a
  succession may take over.
- **The person** then sees, on the new thread, **looptender: continue <loop>
  here** in place of **Add to Looptender**. One click opens the reviewed
  **Continue existing** form, which shows the repositories the new loop will
  track. **Create setup** creates and starts the new loop, and the earlier loop
  is archived at its first completed check. Nothing else is needed from a
  terminal.
- **If the earlier loop still supervises or holds otherwise**, the form says
  so and names the one step that makes Create available. A person may always
  continue it from an ordinary terminal with `--accept-predecessor-hold`.
- **Without the declaration**, the person picks the loop in **Continue
  existing** themselves, and the same rules apply.

When you hand a supervised loop's work to a new thread, declare it from the
loop's own (owner) thread, then hold the loop with `await-user` from that
same thread:
`looptender successor -c <config> --thread <new thread id>`. The handoff's
`Continue from @thread:` reference is prompt text that looptender never reads;
the declaration is what lets the BB plugin offer **Continue <loop> here** on
the new thread. It moves, resumes and archives nothing
([details](operations.md#declaring-where-the-work-went)).

Hold your own loop with `await-user` from your own thread when you hand off,
not with `pause`, before or after the new loop is set up: that await-user is
the one hold a succession may archive, because your thread could take it
back, and a pause is refused. Do not hand off to escape a hold. A loop held for a refused or restricted turn,
an unexplained error or an unknown outcome, at its deadline, send limit or
no-progress timeout, or by any hold its own thread could not clear (a pause,
a stop, a person's await-user, a pending interaction), cannot be continued by
a new loop: `init --succeeds` and the plugin's Continue forms refuse it, and so does a
fresh `init` on a thread the held loop declared as its successor.
Only a person may override: `--accept-predecessor-hold` is accepted only from an ordinary terminal outside BB, with no BB thread identity and no loop supervisor marker, and every BB thread is refused. A coordinator or a lane never passes it. Await-user with the reason
and let a person resolve it on the existing loop
([details](operations.md#a-held-predecessor-that-needs-a-person-first)).

To reach another project's coordinator, resolve the current one first:
`looptender registry current --project <project dir>` (or `--loop <name>`,
`--json`). It follows succession and successor declarations to the end of the
chain and names the current loop and its thread. When the outcome is not
`current` (ambiguous, pending, broken, a cycle, or archived), it says so and
does not guess; ask the person. Do not reuse a thread id from an old log. A
retired coordinator's thread may still accept a message without acting on it,
and looptender never replies or forwards from it
([details](operations.md#which-loop-carries-the-work-now)).

**Retired coordinators and project sections.** After a handoff, the
retired coordinator's BB thread is archived, by a person or by the incoming
coordinator as a convention it follows itself: `bb thread archive <old thread
id>`, for example `bb thread archive thr_retired_example`. Check before
archiving. Archiving also archives the thread's children, hidden forks and
lifecycle dependents. An environment is retired once no live thread uses it;
a managed worktree is then removed from disk once its provider's grace window
passes, and uncommitted changes in it cannot be recovered. A project checkout
is never removed. Make sure every lane's work is committed or pushed first. Live
supervised coordinators sit in a BB thread section named after their project,
such as "Example Notes", and their lanes nest under them in the sidebar. The BB
plugin puts a thread set up through it into its project's section by default,
or into one "Looptender" section if a person chose that in its settings. For a
thread set up another way, create the section once with
`bb thread section create "Example Notes"`, and move a coordinator into it with
`bb thread update thr_coordinator_example --section <section id>`, taking
the id from `bb thread section list`. looptender itself does none of this for
the conversation it leaves: it never modifies, messages, archives or moves
that thread, except that a handoff at a usage limit may first cancel
[the retry BB itself queued](operations.md#stale-retry-notices) there. Archiving stays a person's action, or a coordinator's by
convention.

## Callbacks that outlive a handoff

A long job that reports back when it finishes (a CI wait, a benchmark, a
scheduled check) must not carry a thread ID it read when it started. A move to
another route, a transfer or a succession puts the loop on a new thread, and a
callback written as `bb thread send thr_old_example …` then reaches a thread
that no longer acts on it. On 2026-12-10 a lane's completion callback was
stranded this way by a provider switch.

Address the loop, and resolve its thread when the callback fires:

```sh
to=$(looptender registry current --loop 'example-app · release prep' --thread) &&
  bb thread tell "$to" 'The benchmark finished; results are in the run storage.'
```

`--thread` prints the current thread's ID only when exactly one registered
loop carries the work, it runs on one BB thread, and the answer lists no
problem. A loop with a pending transfer, or bound to a BB thread its
configuration does not name, is not settled; neither is an answer in which
another registered loop could not be read. In each of these cases it prints nothing,
writes why to stderr and exits 1, so the `&&` stops the message instead of
sending it to a guessed thread. A callback that cannot resolve a thread keeps
its result in a file for a person or the coordinator to find; it never falls
back to the old ID.

The options considered:

1. **Resolve at fire time from the registry (chosen).** `registry current`
   already follows handoffs, transfers, successions and successor
   declarations, and refuses to guess. `--thread` makes it usable in one line.
   It only reads; looptender still sends nothing.
2. **Resolve from one loop's status** (`status -c CONFIG --json`,
   `control.bbTarget`). This tracks moves within the loop, but it misses a
   succession to a new loop, needs the configuration path, and needs a JSON
   parser in the callback.
3. **Looptender delivers the callback** (for example a `notify --loop`
   command that messages the current owner). This is not built: looptender
   never messages a conversation, and adding a sender is outside the
   [engineering rules](../AGENTS.md#engineering).

A lane that reports to its coordinator should address the coordinator's loop
by name in the same way, not the parent thread ID it was started with.
