# How a project lands work

Proposal for [Track delivery through verification](../roadmap.md). This project
had 76 open pull requests on 1 January 2027. A limit helped turn attention to
reviews and fixes. Landing a reviewed stack together saved repeated trips
through the queue. A project where merging deploys may need each change to
land separately. Start with that project's rules.

## Finish before starting more

Today [the safeguard](../pr-backlog.md) counts all open GitHub pull requests
in one repository, including drafts, held and superseded work. Five reaches a
limit of five. It advises the coordinator. It cannot prevent a branch.
Use the count rule from the proposed fix for #1757 (`Cache.Status` in
`internal/prbacklog/backlog.go`). A fresh total alone decides the limit,
even when details fail or are skipped above 500. Old details are historical.
A failed count, changing total, duplicate pull request or conflicting
row count leaves the count unknown.

`internal/supervise/prbacklog.go` consults GitHub through existing read access
only on eligible wakes and suppresses repeated advice. The separate
[free slots notice](../operations.md#free-lane-slots) skips that read.
While some lanes work, `LaneSlotsOnly` in `internal/prompt/prompt.go` can ask
for another. With none working for 30 minutes, `internal/decide/laneline.go`
and `internal/prompt/laneline.go` can add a similar suggestion to an ordinary
wake. Previously both could suggest new work even at the limit.

**First slice implemented (unreleased).** Both messages now account for limits on open work.

The free slots notice uses the same cached status as the backlog notice
even when its text was suppressed. It never refreshes the cache.
A count can change between observations.

| Evidence | What the coordinator sees |
| --- | --- |
| Off or fresh count below, even without details | Existing wording. A free slot grants nothing. |
| Fresh count at or above, even without details | Use spare capacity for authorized review, fixes and integration. Give a reason and the existing authority before starting more branches. |
| Count unknown, stale or for another policy | Inspect the backlog before expanding work. |

The zero-lane line stays independent of backlog data as required by
[the project rules](../../AGENTS.md#engineering). Its fixed reminder says
to open a lane only within any limit the loop has on open work and to finish
existing work first at the limit. The free slots notice and standing lane
guidance also ask for inspection when the count is unknown.
Leave the lane-use fields, spacing, once-per-working-set rule, send limits
and control checks alone. No extra query, wake or lane. A wait for checks
alone need not stop independent authorized work.

**Then offer the limit in guided setup.** `cmd/looptender/init.go` offers
`--lane-slots`. It did not offer `loop.pr_backlog`. In terminal setup
and Studio's New coordinator review, show the optional repository and
`max_open` together, including what counts and when GitHub is read.
Validate with the existing policy in `internal/config/prbacklog.go`. Write
only on the person's choice for that loop. Leave existing settings alone.
Skipping means off for new loops, with no GitHub read for this feature.

**Command line implemented (unreleased).** [Terminal setup](../setup.md#limit-open-pull-requests)
offers the limit when the checkout has a github.com remote, and `init` takes
both values as flags. Studio's review does not offer it yet.

Without GitHub pull requests, show no PR limit. A current assignment record
can count declared unfinished assignments. It misses unassigned work and
several assignments can serve one change. Branches and busy lanes also
cannot tell us how many changes await delivery. Only offer another limit
later if a project can name a complete, dated source and define what closes
one item. Until then the coordinator checks the project's own list.

## Learn the rules once

At setup or its first ordinary turn, the authorized coordinator reads the
trusted base. As with [Cortex import](../cortex-import.md), the existing
agent proposes and a person reviews. Looptender reads no project files or
transcripts and starts no conversation. Share only permitted material with
the provider. Use a local filter over regular files, without following links,
running workflows or scanning the repository.

Spend **16,384 bytes total** of new model input in this order. Stop at the
budget and mark gaps unknown. Reuse guides already loaded by the harness.

1. Through existing read-only access, get only allowed merge methods, whether
   the base requires a merge queue, required approvals and required checks.
   Mark each unavailable fact unknown. Never seek extra access.
2. Check `CODEOWNERS` in the root, `.github/` or `docs/` (up to 2,048 bytes
   each). Use the host's precedence. Ownership suggests reviewers. Confirm
   required approval against the rules, especially if later entries were cut.
3. In those locations take headings first from each `CONTRIBUTING.md`,
   `AGENTS.md`, `CLAUDE.md` and pull request template. Then take up to 2,048
   bytes per section about merging, pull requests, review, release or
   deployment, stopping at the next heading.
4. List workflow names in `.github/workflows/` or equivalents such as
   `.gitlab-ci.yml`. Only for possible base-branch releases or deployments,
   take the trigger block alone (up to 1,024 bytes). Select locally by name
   or trigger, including publish, Pages and documentation. Identify
   and omit tag-only releases. Never send job bodies.

Keep paths, sizes, blob IDs, omissions and host facts with the answer.
On reuse compare the base entries and host rules. Read only added or changed
files, withdraw removed evidence and revisit affected answers. Recheck live
requirements before landing. No source text in wakes or logs.

| Public snapshot | Host | Owners | Headings | Sections | CI names | Triggers | Bytes | ≈ tokens |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Looptender `4259fbc5` | 39 | 0 | 548 | 3,677 | 243 | 0 | 4,507 | 1,127 |
| Requests v2.32.3 | 39 | 0 | 59 | 0 | 76 | 0 | 174 | 44 |
| Material for MkDocs `e75166e5` | 39 | 0 | 75 | 0 | 28 | 140 | 282 | 71 |

With no guides preloaded, I measured Git blobs at each revision. Count UTF-8
bytes of hash headings, matching bodies (including PR as a heading keyword),
workflow basenames with newlines and selected `on` blocks. Historical settings
were unknown (`methods=? queue=? approvals=? checks=?` plus newline). Divide
by four and round up. This excludes prompts and tool overhead.

Looptender’s release trigger is tags only. Requests hides pull request advice
under a general heading. Material's `documentation.yml` triggers on pushes to master.
The Pages deployment itself is in a job. Generic names, external services and
truncation can hide deployments. Silence never proves safety. This shortcut
does not replace required reading for the work.

## One review, up to three questions

Cite the host rule or file and lines. Ask only for missing or
conflicting parts, together. Skip answered questions, including all three
when possible. Keep the optional limit control on the same review.

1. How does a change land, one pull request at a time, a stack from the
   bottom up, a reviewed stack together, or without pull requests? Include
   the merge method (merge commit, squash or rebase) or the direct handoff.
2. Whose approval is needed for this revision?
3. Does merging deploy anything, and if so what release approval is needed?

The person confirms the summary, with a separate unchecked choice for
landing together even if documents allow it. The coordinator records the
confirmed rule by repository in Cortex memory's `PROJECT.md`, with date,
sources and the person's choices. Reuse it in lane briefs and on replacement
as in [Existing projects](studio-new-coordinator.md#existing-projects).
Keep existing memory intact. Without project memory, show the summary for
this task only. Never write it into the checkout.

Project documents win over the summary. Show both sources on disagreement.
Do not guess between conflicting rules or repeat a pending question without
new evidence. Continue independent work. Until resolved, leave landing to a
person and treat deployment as possible. No pull requests does not imply
permission to push directly.

The [working agreement](../working-agreement.md) already records who merges
in `agreement.json` (`cmd/looptender/project_agreement.go`). Both current
presets leave merging to a person. Approval and merge authority are separate.
A summary cannot loosen that agreement, grant permission to push, merge or
deploy, change a hold or override a stop or pause. Looptender never approves,
retargets, queues, merges, edits code or changes access.

## When the top pull request can carry the stack

Only use this option for related changes a person opted to land together.
It is harder to undo one part. Refuse if merging deploys or might deploy,
if separate landings are required, or if the queue or merge method cannot
preserve the reviewed commits. The agent shows the authorized merger a
short evidence table before queueing.

- For each part show its number, current head and base, review and required
  approvals on that head, no open finding or request for changes, and no
  draft. Check the review itself for findings outside threads.
- Show every job in the full suite passed on each open part's current head.
  Link reviews and runs. A shorter draft run cannot qualify. For a lower
  part missing a full run, run it in full or, where authorized, close that
  request with one line naming the top request containing its unchanged
  commits. Keep its review and ancestry evidence. Never close to bypass a failure.
- Show `git merge-base --is-ancestor <part-head> <top-head>` succeeded for
  every other head. Check the combined diff for unrelated changes.
- [Here](../../AGENTS.md#merging) target main with the top and retarget open
  lower requests to main before queueing so they register as merged. Show
  the top is open, mergeable and passed the full suite including required
  checks on its current head against current main.
- Before queueing, check the top against the combined result of the base and
  everything ahead in the queue. Queue nothing containing another queued
  head until that head lands. Recheck after retargeting, any head, base or
  queue change and just before submission. Stop if proof is missing or stale.
- Only an authorized merger queues the top pinned to its checked head,
  using a merge commit here. Never bypass checks. If the queue fails,
  repair and recheck or land bottom up with fresh checks on each new base.

Report each merge with its commit and clearing run. The existing
[`outcome`](../outcomes.md) command in `cmd/looptender/outcome.go` separates
review, reported checks, merge, installation and verification for one change.
It cannot prove full required coverage, stack ancestry or permission.

## Later slices and proof

After guided setup, try the bounded read and confirmation, then the stack
checklist. Use fictional fixtures first. Test both notices at four, five and
six against five, 501 without details, failed counts and repeated wakes.
Change one file and expect one reread. Move a lower head, omit a required
job or switch deployment on and expect refusal each time.

In comparable weeks on a willing project, compare time above the limit,
age of the oldest open change, time from review to verified delivery and
verified changes per week. Record questions, input bytes, queue runs and
reverts. Fewer open requests alone could just mean less delivered.

## Chosen

- Align the notices first.
- Suggest no number in setup.
- Require explicit opt-in per repository to land a stack together.
