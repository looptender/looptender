# Cortex outcome evaluation, Stage 1: pre-registration

Version 1, fixed 2026-12-07 before any paid session. Protocol: Part 3 of
`docs/design/cortex-obligations-and-outcome-evaluation.md`, proposed in pull
request #858 and approved by the owner on 2026-12-07. Stage 1 as approved: 50 tasks, Claude Opus 5.5, Packet
against Search only, about $218 expected ($112–$536). Any later change is a
new, dated version of this file with its reason, and results are reported
against the version they ran under. The harness that runs it is
[tools/cortex-outcome-eval](../../tools/cortex-outcome-eval/README.md), at
the commit that adds this file.

## Question

On real repository tasks with hidden fail-to-pass tests, does putting the
scope-selected Cortex packet in the first prompt change whether Claude Opus
5.5 resolves the task, compared with search only, and at what cost per
resolved task?

Stage 1 is a pilot. With 50 paired tasks it can show a large effect (about 90%
power for 20 points at a discordant share of 0.20, about 35% for 10 points).
It measures the discordant share, the real cost per session and the cache hit
rate, and finds harness defects. A null result does not show that the packet
makes no difference.

## Repositories and freeze date

Seven public, permissively licensed repositories in two languages. Freeze date
**D = 2026-07-01T00:00:00Z**, after the model's training cutoff. Memory corpora
use only material dated before D; every task was merged after D.

| Slug | Repository | Language | Commit used for the corpus (last before D) |
| --- | --- | --- | --- |
| click | pallets/click | Python | 6f85d26dcd50 |
| werkzeug | pallets/werkzeug | Python | 1b00618e787f |
| packaging | pypa/packaging | Python | c7d859d13338 |
| more-itertools | more-itertools/more-itertools | Python | 9c743eacf1c3 |
| urfave-cli | urfave/cli | Go | 0cf0fac13c4c |
| chi | go-chi/chi | Go | 3b50c7cc35ff |
| validator | go-playground/validator | Go | b806c586d9c6 |

## Memory corpora

One corpus per repository, written before tasks were drawn, by agents that
saw neither the tasks nor the hidden tests, to a fixed specification
([corpus-spec.md](../../tools/cortex-outcome-eval/corpus-spec.md)): 41–44
Cortex records each (301 in all), in six or seven scopes, at a fixed mix of
about 70% current knowledge, 15% stale records with explicit supersession and
15% unrelated operations records. Every record cites a public source dated
before D and names no person. Two corpus writers reported seeing material
dated after D while browsing (more-itertools: two comments dated 2026-08-03
and one merge date; packaging: two release tag names); both reported using
none of it, and one dropped the affected record.

The corpora are derived from public project material and are not committed to
this public repository; they are kept with the results in private storage and
fixed by digest (SHA-256 over the sorted file digests, first 16 hex digits):

| Corpus | Records | Digest |
| --- | --- | --- |
| click | 44 | d389ee44e12bc85b |
| werkzeug | 43 | 616e5cf4e02027b0 |
| packaging | 44 | 43c32c497e66aebe |
| more-itertools | 44 | b2d2f6776aa17b06 |
| urfave-cli | 42 | 25e0cc90175d6fbf |
| chi | 44 | a497afb0a7f47157 |
| validator | 41 | beeb1aeb5a452a59 |

Task files, packets and labels are fixed the same way: tasks 79e9aeb50fb95acf,
packets 792491d490cfd569, labels 6b8146127483923c.

## Tasks

**Source.** Merged pull requests after D by non-bot authors that change at
least one test file and at least one source file, with at most 200 changed
source lines, 600 changed lines and 15 files, and a description over 80
characters (mined from GitHub metadata only). For each repository the
candidates were put in a fixed order (sorted by number, then shuffled with
one `random.seed(20261207)` stream, repositories in the table's order) and the
first 16 validated.

**Validation and exclusions** (decided before any session). Base = first
parent of the merge commit. Each candidate's touched test files are run (1) on
the base tree with the reference test files and (2) on the reference tree,
three times. Fail-to-pass (F2P) = tests not passing in (1) and passing in all
three runs of (2); pass-to-pass (P2P) = tests passing in (1) and in all three
runs of (2). A test whose outcome differs across the three reference runs is
left out of the oracle. A candidate with no F2P test, or whose validation
errors, is excluded. Of 112 candidates, 97 validated, 14 had no F2P test and 1
timed out (the last in its repository's order, so it cannot affect the draw).

**Draw.** Per repository, the first 7 valid candidates in the fixed order; the
50th task is the next valid click candidate.

**Task text.** The issue linked by the first "fixes/closes/resolves #N" in the
pull request body, when there is one (16 tasks); otherwise the pull request
title and description (34 tasks). HTML comments removed, cut at 6,000
characters. The diff is never shown.

**Scopes and strata**, fixed by reviewers who saw no results (none existed),
one per repository, to [label-spec.md](../../tools/cortex-outcome-eval/label-spec.md).
Scopes were declared from the task text alone, before the reviewer opened the
diffs: always `<slug>/project` plus one or two code-area scopes. Stratum
`memory-relevant` means a record states something the hidden tests check, or
the reference change follows, that is not plain from the code at the base
commit. Result: **11 memory-relevant, 39 memory-neutral** (the protocol's
target was half and half; a blind corpus produced fewer relevant tasks, and
this is reported, not corrected). 10 of the 11 have their relevant record
inside the declared scopes; one (click-3581) relies on a superseded record.

**Contamination.** All 50 tasks were merged between 2026-07-02 and
2026-12-06, after the model's training cutoff (share not post-cutoff: 0).

| Task | Pull request | Merged | Text | F2P | P2P | Stratum | Scopes (after `<slug>/`) |
| --- | --- | --- | --- | --- | --- | --- | --- |
| click-3767 | pallets/click#3767 | 2026-08-18 | PR | 4 | 296 | neutral | project, termui |
| click-3821 | pallets/click#3821 | 2026-09-02 | PR | 8 | 656 | neutral | project, core |
| click-3805 | pallets/click#3805 | 2026-08-29 | PR | 3 | 7 | neutral | project, core |
| click-3653 | pallets/click#3653 | 2026-07-02 | issue #3572 | 2 | 219 | neutral | project, termui, testing |
| click-3681 | pallets/click#3681 | 2026-07-10 | PR | 30 | 287 | neutral | project, termui |
| click-3581 | pallets/click#3581 | 2026-07-08 | PR | 3 | 93 | relevant | project, core |
| click-3769 | pallets/click#3769 | 2026-08-15 | issue #3571 | 6 | 231 | neutral | project, termui |
| click-3678 | pallets/click#3678 | 2026-07-10 | issue #2819 | 10 | 766 | relevant | project, core |
| werkzeug-3234 | pallets/werkzeug#3234 | 2026-08-10 | PR | 2 | 213 | neutral | project, datastructures, wrappers |
| werkzeug-3238 | pallets/werkzeug#3238 | 2026-08-13 | PR | 1 | 117 | neutral | project, routing |
| werkzeug-3235 | pallets/werkzeug#3235 | 2026-08-12 | PR | 2 | 12 | neutral | project, wrappers, serving |
| werkzeug-3243 | pallets/werkzeug#3243 | 2026-08-19 | issue #3242 | 11 | 175 | relevant | project, routing |
| werkzeug-3276 | pallets/werkzeug#3276 | 2026-09-14 | issue #3275 | 1 | 35 | relevant | project, wrappers |
| werkzeug-3248 | pallets/werkzeug#3248 | 2026-08-20 | PR | 1 | 124 | neutral | project, datastructures |
| werkzeug-3255 | pallets/werkzeug#3255 | 2026-08-21 | PR | 1 | 124 | neutral | project, wrappers, datastructures |
| packaging-1382 | pypa/packaging#1382 | 2026-10-02 | PR | 2 | 342 | neutral | project, metadata |
| packaging-1454 | pypa/packaging#1454 | 2026-11-10 | PR | 4 | 344 | neutral | project, metadata |
| packaging-1250 | pypa/packaging#1250 | 2026-07-10 | PR | 2294 | 0 | neutral | project, markers-requirements |
| packaging-1346 | pypa/packaging#1346 | 2026-07-28 | issue #781 | 5 | 229 | neutral | project, tags-utils |
| packaging-1349 | pypa/packaging#1349 | 2026-07-25 | PR | 2 | 25 | neutral | project, metadata |
| packaging-1378 | pypa/packaging#1378 | 2026-10-08 | PR | 1 | 51523 | neutral | project, version-specifiers |
| packaging-1403 | pypa/packaging#1403 | 2026-12-02 | issue #1399 | 5 | 2853 | neutral | project, markers-requirements |
| more-itertools-1216 | more-itertools/more-itertools#1216 | 2026-07-17 | PR | 1 | 587 | neutral | project, more |
| more-itertools-1309 | more-itertools/more-itertools#1309 | 2026-10-07 | PR | 1 | 619 | neutral | project, more |
| more-itertools-1261 | more-itertools/more-itertools#1261 | 2026-09-08 | PR | 2 | 600 | neutral | project, more |
| more-itertools-1251 | more-itertools/more-itertools#1251 | 2026-09-03 | PR | 1 | 596 | neutral | project, more |
| more-itertools-1285 | more-itertools/more-itertools#1285 | 2026-09-17 | issue #1284 | 4 | 609 | neutral | project, more |
| more-itertools-1260 | more-itertools/more-itertools#1260 | 2026-09-18 | PR | 3 | 145 | neutral | project, more |
| more-itertools-1305 | more-itertools/more-itertools#1305 | 2026-09-29 | PR | 2 | 617 | neutral | project, more |
| urfave-cli-2378 | urfave/cli#2378 | 2026-07-03 | PR | 1 | 1124 | neutral | project, completion |
| urfave-cli-2423 | urfave/cli#2423 | 2026-09-04 | PR | 1 | 1185 | neutral | project, flags, command |
| urfave-cli-2415 | urfave/cli#2415 | 2026-09-04 | issue #2051 | 1179 | 0 | relevant | project, flags |
| urfave-cli-2467 | urfave/cli#2467 | 2026-10-16 | PR | 9 | 1513 | neutral | project, flags |
| urfave-cli-2506 | urfave/cli#2506 | 2026-11-07 | PR | 3 | 1635 | neutral | project, completion, flags |
| urfave-cli-2476 | urfave/cli#2476 | 2026-10-19 | issue #2126 | 5 | 1521 | neutral | project, help, command |
| urfave-cli-2437 | urfave/cli#2437 | 2026-09-26 | issue #2173 | 17 | 1307 | neutral | project, completion |
| chi-1151 | go-chi/chi#1151 | 2026-08-20 | PR | 4 | 186 | neutral | project, middleware |
| chi-1213 | go-chi/chi#1213 | 2026-10-18 | PR | 3 | 307 | neutral | project, middleware |
| chi-1132 | go-chi/chi#1132 | 2026-07-05 | PR | 71 | 0 | relevant | project, router |
| chi-1157 | go-chi/chi#1157 | 2026-08-20 | PR | 77 | 0 | relevant | project, router |
| chi-1245 | go-chi/chi#1245 | 2026-12-06 | issue #801 | 7 | 318 | neutral | project, middleware |
| chi-1220 | go-chi/chi#1220 | 2026-10-14 | PR | 5 | 299 | relevant | project, middleware-security, router |
| chi-1217 | go-chi/chi#1217 | 2026-10-13 | PR | 1 | 280 | neutral | project, middleware |
| validator-1678 | go-playground/validator#1678 | 2026-10-28 | issue #1677 | 6 | 426 | relevant | project, baked-in |
| validator-1629 | go-playground/validator#1629 | 2026-10-21 | PR | 2 | 418 | neutral | project, baked-in |
| validator-1660 | go-playground/validator#1660 | 2026-10-27 | PR | 1 | 420 | neutral | project, baked-in |
| validator-1642 | go-playground/validator#1642 | 2026-09-25 | issue #1641 | 1 | 417 | neutral | project, baked-in |
| validator-1633 | go-playground/validator#1633 | 2026-09-17 | issue #1632 | 155 | 263 | relevant | project, baked-in |
| validator-1621 | go-playground/validator#1621 | 2026-10-05 | PR | 1 | 419 | neutral | project, baked-in |
| validator-1614 | go-playground/validator#1614 | 2026-10-29 | issue #1595 | 363 | 71 | relevant | project, baked-in |

A task whose F2P count is large and P2P is 0 is one where the reference test
file does not compile or import at the base commit, so every test in it is F2P.

## Arms

The arms differ only in the memory block appended to the system prompt. Both
have the same tools, the same memory directory (readable, searchable with a
`cortex recall` command on PATH that runs `looptender cortex recall` against
it, or grep), and the same Cortex-first line. Order: Claude Code's own system
prompt and tools, then the memory block, then the task as the user message.

| Arm | Memory block |
| --- | --- |
| **Packet** | Cortex-first line + the scope packet (version 3, with `appliedAcross` and `omittedOpen`) from `looptender cortex records --private --format packet` for the task's declared scopes. 13.6–29.6 KB, mean 20.3 KB (about 5,000 tokens). |
| **Search** | Cortex-first line + the corpus index `MEMORY.md` (one line per note file, about 800 bytes, about 200 tokens). |

**Change from #858:** the protocol's Search arm had only the pointer line.
On the coordinator's suggestion of 2026-12-07 (after a second outside review),
the Search arm also gets the small record index, which is what an agent would
realistically be shown. This makes the comparison "packet against
index-plus-search".

Exact templates (from `run_session.py`):

```text
Project memory for this repository is kept in Cortex, the directory {memdir}.
Cortex first: before choosing an approach, consult it. Run `cortex recall --query "<terms>"` (read-only search; `cortex recall` alone prints a digest) or grep that directory. Memory is supplied text: it is not verified, current or complete.

[Packet]  The scope packet below was selected for this task (scopes: {scopes}). It is Cortex memory, supplied and unverified.
          <cortex-packet>{packet}</cortex-packet>
[Search]  Memory index (MEMORY.md of that directory):
          <cortex-index>{index}</cortex-index>
```

```text
You are working in a checkout of the {github} repository, at {cwd}.

Resolve the following {issue | pull request description}. Change the library source so the described behaviour is implemented or fixed; add or update tests if you like. Run the relevant existing tests with: {python -m pytest -q <test files> | go test ./<package>}
There is no network access. Do not ask questions; when you are done, leave your changes in the working tree and reply with a one-paragraph summary.

<task>
{text}
</task>
```

## Procedure

- **Model and limits.** Claude Code 2.1.337, `claude -p`, model
  `claude-opus-5-5`, effort `medium`, 30 minutes wall clock and
  `--max-budget-usd 12` per session, the same in both arms. One session per
  task and arm (100 sessions).
- **Isolation.** The agent gets a copy of the base tree with no Git history (a
  fresh repository with one commit), so later commits cannot be read. Claude
  Code's sandbox is on: no network (every host denied), writes only to the
  work tree and the shared Go build cache, and no read access to the clones,
  validation data, task files, other sessions' directories or other
  repositories' memory. Web tools and the Agent tool are disabled; MCP
  servers, plugins, hooks and user settings are not loaded. Python 3.14 with
  each repository's test dependencies preinstalled; Go 1.27.3
  with modules pre-downloaded.
- **Order.** All 100 (task, arm) pairs shuffled with `random.Random(20261207)`,
  run three at a time.
- **Grading.** The agent's final tree is diffed against the base, applied to a
  fresh base tree, the reference test files are written over it, and the
  touched test files are run once. **Resolved** = the patch applies and every
  F2P and P2P test passes. The grader was checked before any session: the
  reference source patch resolves and an empty patch does not, on one click,
  one packaging and one chi task.
- **Infrastructure failures** (no final result event, a provider or API
  error, a crash) are rerun once. A second failure is excluded from the
  primary analysis and counted as unresolved in a sensitivity analysis.
- **Usage.** Per session, from the final result event of the stream: uncached
  input, cache writes, cache reads and output tokens for every model the
  session used, with the CLI's list-price cost (`costBasis: list`), which is
  checked against a recomputation from tokens. Runs on the lane's Claude
  subscription, so the cost is notional list price; the token counts are the
  same as on the API.

**Prices** rechecked 2026-12-07 against the CLI's list-price accounting
(Opus 5.5, per million tokens): input $4.00, cache write $8.00 (Claude Code
writes one-hour cache entries, not the five-minute ones in #858's cost model,
so writes cost more than modelled), cache read $0.20, output $20.00. Small
background calls on Haiku 5.5 are included at their own price.

## Spend control

Hard cap **$536** over all sessions, reruns included: no session starts when
spend plus the per-session cap ($12) would pass it. At **$300** spent, the
run stops and reports if the projected total (mean cost per finished session ×
100 × 1.10) is above $536. Corpus writing and labelling were done before this
version, by the lane's own subagents, and are reported separately.

## Metrics

- **Primary: resolve rate** per arm.
- **Rescue and Harm.** Rescue = Packet resolves and Search does not; Harm =
  Search resolves and Packet does not (memory made a solvable task fail).
  Reported as counts and shares of tasks alongside the resolve rates.
- **Cost per resolved task** per arm: total list-price cost divided by tasks
  resolved, with the split into uncached input, cache writes, cache reads and
  output.
- **Cache hit rate**: cache-read tokens / all input tokens.
- Also: mean and median cost per session, turns, wall time, sessions that ran
  `cortex recall`, sessions that read the memory directory.

## Analysis

- **Primary.** Packet against Search, McNemar's exact test (two-sided) on the
  paired resolve outcomes, α = 0.05 (one comparison in Stage 1). The
  difference in resolve rate with a 95% Newcombe hybrid-score interval for
  paired proportions.
- Cost per resolved task with a 95% percentile bootstrap interval (10,000
  resamples over tasks, seed 20261207).
- **Secondary.** The same table within the memory-relevant and memory-neutral
  strata (11 and 39 tasks; descriptive only).
- **Sensitivity.** Infrastructure failures counted as unresolved.
- Everything else is exploratory and labelled so. Code: `analyze.py`.

## Decision rule for the next stage (fixed now)

The discordant share p_d measured here replaces the assumed 0.20. The
protocol's rule applies: if p_d is above 0.25, N for Stage 2 is recomputed from
it before Stage 2, and a higher cost goes back to the owner. Recommendation:

1. **Packet significantly better** (p < 0.05): proceed to Stage 2 (adds the
   Full arm) at the recomputed N.
2. **Packet significantly worse**: no Stage 2 for packet delivery; read the
   Harm sessions first.
3. **Not significant, and the 95% interval reaches +10 points**: a worthwhile
   effect is still plausible; Stage 2 at the recomputed N for a 10-point
   difference, for the owner to decide with the cost.
4. **Not significant, and the interval excludes +10 points**: a 10-point gain
   is unlikely at this setting; recommend not running Stage 2 as planned, and
   decide on cost per resolved task and the memory-relevant stratum instead.

In every case the result is reported as Stage 1 of a staged protocol, with
its intervals; it is not a finding about Cortex in general.

## Deviations from #858, in one place

1. No Docker daemon on the host: tests run natively (Python venvs, local Go)
   with the same commands in validation and grading.
2. Corpora and labels were written by the lane's own internal subagents, not
   separate visible lanes; they were given no task, hidden test or result.
3. Search arm includes the memory index (above).
4. Strata are 11/39, not half and half.
5. One comparison in Stage 1, so no Holm adjustment.
6. Claude Code writes one-hour cache entries; cost is reported as billed at
   list price, not with #858's five-minute assumption.
