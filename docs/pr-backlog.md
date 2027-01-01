# PR backlog safeguard

A coordinator can keep starting branches while reviews, fixes and integration wait. An optional WIP policy puts structured GitHub evidence into an ordinary wake, so the coordinator does not have to remember to ask for it. It does not enforce branch creation: looptender has no branch-creation hook, never edits or merges repositories and grants no permission.

## Opt in

The existing `gh` CLI must already have read access to the configured repository on **github.com**. This feature neither logs in nor requests additional scopes. With no `pr_backlog` block there are no GitHub reads, cache updates or prompt changes.

```yaml
loop:
  # Other required loop settings omitted.
  pr_backlog:
    repo: example/project
    max_open: 5
    refresh_interval: 15m
    max_age: 1h
    # Optional exact repository labels, declared by your workflow:
    held_label: workflow-held
    superseded_label: workflow-superseded
```

For a new loop, `looptender init` can write `repo` and `max_open`: it offers the limit on a terminal when the checkout has a remote on github.com, and takes `--pr-backlog-repo` with `--pr-backlog-max-open` (unreleased; see [setup](setup.md#limit-open-pull-requests)). It suggests no number. Setup never changes an existing configuration; add the block there by hand.

`repo` and `max_open` are required. The threshold is inclusive: **five open PRs reaches a threshold of five**. All open PRs count, including drafts and those labelled held or superseded. This avoids hiding unfinished work by changing its label. `max_open` accepts 1–5000; the threshold uses GitHub’s total count even when there are more than 500 open PRs. `refresh_interval` defaults to 15 minutes and accepts 5 minutes–24 hours. `max_age` defaults to one hour and must be at least the refresh interval and at most 24 hours. Labels are optional, distinct, exact, case-sensitive strings of at most 100 bytes. Absent label configuration is reported explicitly, so zero matches never establishes that there is no held or superseded work. They declare workflow status only; a label is not an approval, runtime hold, verified supersession or permission.

## What an ordinary wake consults

Only an already-selected ordinary wake can refresh the cache. Active/idle timing, send allowances, operating windows, lane waiting and all existing gates continue to decide whether there is a wake. There are no extra wakes, reports, background polling or tasks. Notice-only lane-error messages, nudges, re-prompts, turn retries and handoff/return briefs do not consult it. Dry runs and held, disabled, completed, stopped or superseded loops make no backlog query.

When a refresh is due, Looptender first asks GitHub for the repository name and the total number of open PRs. Zero completes the inventory. For 1–500 open PRs it then reads up to 20 sequential pages of 25 PRs each. Above 500 it skips the details and records `inventory_capped`. All requests share one five-second deadline with a two-MiB stdout cap per request. Process cleanup is bounded by one additional second. There are no query retries. Optional work uses only the check's remaining optional budget, preserving send/report reserves. It also reserves that cleanup second. With less than two seconds available it records `budget_unavailable`. The effective control gate is checked again after consultation; a newly saved stop, pause, hold, disable or retirement suppresses that ordinary wake. This does not cancel an already-sent message.

Success and failure attempts are both spaced by `refresh_interval`, measured at eligible wakes. The private `state.json` cache retains only policy binding, attempt/observation time, bounded aggregates and notice bookkeeping. It retains no PR title, body, review text, branch name, label text, raw output or credentials. Cache version 2 reads version 1 records and keeps the last complete aggregate in `good` at `goodAt`. A build that reads only version 1 treats a version 2 record as unusable: it asks GitHub again at the next eligible wake and writes version 1. The count alone (`countOnly`) raises the state format to 19, so a running daemon does not move back to such a build by itself; going back needs the documented [stop, restore and start](operations.md#upgrading-and-rolling-back).

A fresh count alone decides the threshold. If a page fails, has missing fields or incomplete labels, or runs out of time, the notice gives the count and says details are unavailable. No partial totals or rows are shown. Any earlier aggregate is historical. If the count request fails, the count changes between requests, a PR repeats or the row total contradicts the count, the result is `unknown`. A future, expired, malformed or differently bound record cannot establish a below-threshold result. Individual reads are not an atomic snapshot; changes that preserve counts can escape detection.

## Notice and evidence

At or above the threshold the fixed notice asks the coordinator to **finish reviews, fixes and integration of authorized existing work before starting more branches**. If it exceeds the policy, it must state an explicit reason and its existing authority. This is an instruction in the configured workflow, not a mechanically enforced branch prohibition or a verified exception. Below-threshold evidence grants no permission. Unknown/stale evidence asks the coordinator to inspect the backlog before expanding work.

With complete details the notice includes the observation date, count, oldest creation date, aggregate additions/deletions/files, draft count, declared held/superseded counts, structured blockers, unknown review/merge states and observed branch-dependency count. Categories overlap; file counts are summed PR file counts, not distinct files. Blockers reflect observed drafts, review requirements/changes requested, and GitHub `BLOCKED`, `DIRTY`, `BEHIND` or `UNSTABLE` merge states. Other states are not a readiness claim. A clean merge state is not proof of exact-head/current-base checks, resolved reviews, merge permission or merge-queue acceptance.

An observed branch dependency means another open PR from the same repository has a head branch matching this PR's base branch. Fork branches do not establish that match; multiple matches remain multiple candidates. This is not a full dependency graph: body references and unstated dependencies are not read, and cycles do not establish an integration order.

The notice is appended once per known conversation/target and semantic evidence change. A notice delivered on a conversation's first send, before the adapter could name the conversation, belongs to that conversation once it is named and is not repeated on its second send. Observation timestamps and age drift alone do not repeat it. A fresh failure/unknown transition is distinct from a prior below-threshold notice. At most three returned-send attempts carry an unchanged notice; later ordinary wakes continue without it. A changed status or known conversation resets that allowance. An adapter return is not proof the coordinator acted; a crash before the state save can repeat a notice. No suppression record changes wake cadence or grants permission. Unknown conversation changes cannot be discovered from transcript text.

## Lane notices (unreleased)

The [free lane slots notice](operations.md#free-lane-slots) checks the saved count against the current settings and `max_age`. It makes no GitHub request and leaves the cache and ordinary wake notice record alone. A fresh count below the limit leaves the wording unchanged. At or above the limit, use free slots for authorized review, fixes and integration of existing work. State an explicit reason and your existing authority before starting another branch. A fresh count suffices even without details. If the count is missing, expired, from a failed count request or for other settings, inspect open pull requests before expanding work. A change in the count alone never triggers a notice.

The [no-lanes line](operations.md#no-lanes-running) always gives the same reminder to stay within any limit on open work and finish existing work first at the limit. It reads only lane states.

## Inspect explicitly

```sh
looptender pr-backlog --repo example/project --max-open 5
looptender pr-backlog --repo example/project --max-open 5 --json
```

Optional `--held-label` and `--superseded-label` use the same exact-label convention. The command needs no loop configuration, writes no loop records and makes only the fixed read-only GitHub requests. With complete details it prints PR numbers, creation/update dates, size, draft/declared states, recognized merge/review states and observed branch dependency numbers, plus the aggregate notice. Titles, branch names, labels and raw errors are withheld. Exit 0 means an observed count below threshold, even when details are unavailable; exit 1 means threshold reached or evidence unavailable; exit 2 means invalid arguments. These exits gate only this command, not arbitrary shell commands or branches. There is no override or GitHub write operation.

The `status` command shows which read failed. In `status --json`, look under `state.prBacklog`. A deadline expiry records `timeout`, while a command failure records `query_failed`. If the count itself times out, `countOnly` is absent and the count is unknown. If only the details time out, these fields show the result in `pr-backlog --json` (excerpt). The cache also records `countOnly` and `failure` for that attempt.

```json
{
  "complete": false,
  "countOnly": 300,
  "failure": "timeout",
  "rows": []
}
```

Use `summary.open` for a complete result. An empty list of rows in an incomplete result says nothing about the number of PRs.

GitHub's structured fields and merge-state meanings are documented in the [GraphQL pull request reference](https://docs.github.com/en/graphql/reference/pulls); the transport uses [gh api](https://cli.github.com/manual/gh_api).

## What is verified

Fictional tests cover a slow count, a slow detail page, a later page failure, bounded acquisition, zero versus unavailable/capped inventories, count/page changes, required fields, private projection, policy binding, freshness/failure retention, threshold boundaries, fork dependency exclusion, command exits, send suppression and failed-send caps. Supervisor fixtures cover ordinary-wake attachment, cached/failure/repair transitions, optional budget and controls saved during the read. These tests use injected structured reads and stand-in subprocesses, not live GitHub, BB or provider calls.

This shipped in v0.4.0; upgrading does not activate existing loops or automatically replace already-running binaries. Native platform execution, live GitHub credentials/rate limiting, a deployed coordinator following the notice and actual branch-creation prevention are separate acceptance; compilation or documentation does not establish them. Pending approval must also leave independent authorized work moving; see the separate [coordination acceptance scenario](coordinating-lanes.md#approval-dependent-work).
