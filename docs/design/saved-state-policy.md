# A policy for saved state (design)

Status: **accepted by the owner on 31 December 2026, as recommended on all
eight questions ([decided](#decided-2026-12-31)). Nothing here is built.** The
[roadmap](../roadmap.md#release-gates) asks for this policy as a v0.9.0 gate:
which versions' state is read, for how long, and what a format change does to
a running loop. Source references are for `main` at `65a8292ff`, 30 December
2026.

## In short

- **Today upgrading is well covered.** A new build reads old state, keeps every
  hold and sends nothing because of the upgrade.
- **Going back is not.** An older build started on newer state does not notice.
  It runs, and drops what it does not know. The only way back is a copy a
  person made by hand.
- **One gap matters before v0.7.0.** `main` and v0.6.0 declare the same state
  format, so a running daemon moves back to v0.6.0 by itself, and v0.6.0
  ignores account holds. A loop already waiting for a person keeps waiting,
  but once resumed it sends on the held account
  ([shown with the release](#moving-back-to-v060-with-an-account-held)).
- **Accepted:** each release reads the state of the two minor releases before
  it, a build refuses state newer than it knows, and going back means restoring
  a copy.

## Decisions

The questions as they were put. Each recommendation is now the decision.

| # | Question | Recommendation, accepted | Otherwise |
| --- | --- | --- | --- |
| 1 | Which releases' state must a new release read before 1.0? | **The two minor releases before it.** v0.9.0 reads v0.7 and v0.8. Older state goes through a release in between. This matches the roadmap's "tested from the last two minors". | Only the previous release, as v0.6.0's notes say today: less to test, but anyone who skips a release must install twice. |
| 2 | And from 1.0? | **Every 1.x reads the state of every earlier 1.x, and of v0.8 and v0.9.** A reader is removed only in a new major version. | A rolling window after 1.0 is cheaper to keep, but a loop left alone for a year may not open. |
| 3 | What does going back guarantee? | **To either of those two releases, from a copy that release's own state was in.** Without the copy, nothing is promised. | Promising a return without the copy means no format may ever change what an older build ignores. |
| 4 | What does a build do with state newer than it knows? | **Refuse before it acts:** no send, no move, no write except question 5's, exit 1, and a message naming the build that wrote it. | As today: it runs and drops fields. A lost field can be a hold or a count of sends. |
| 5 | Do `pause` and `stop` still work on newer state? | **Yes.** They change only their own fields and keep every field they do not know. Every other control command refuses. | Refusing them too is simpler, but breaks "stop and pause win" when a person most needs it. |
| 6 | Must v0.7.0 raise the state format, so that no daemon moves back to v0.6.0 by itself? | **Yes, before the v0.7.0 tag.** It is a small change ([order of work](#order-of-work), step 1). | Moving the install's link back to v0.6.0 takes the daemon with it, and a resumed loop then sends on a held account. The release notes would have to say so. |
| 7 | Who makes the copy? | **A command a person runs** that copies the whole [set](#what-the-copy-must-hold) and refuses while a supervisor runs. Restoring stays a documented manual step. For v0.9.0. | Documentation only: nothing to build, but the person must find each loop's files and both per-user directories by hand, and today's list omits some. |
| 8 | Does the promise cover builds made from `main` between releases? | **No, published releases only.** A development build may be left behind by the next one. | Covering them freezes every format the day it merges. |

Questions 3, 4 and 5 belong together. Question 6 comes first, before the
v0.7.0 tag.

### Decided 2026-12-31

The owner said yes to every question as recommended ("do as you recommend is
ok").

| # | Decided |
| --- | --- |
| 1 | Before 1.0, a release reads the state of the two minor releases before it |
| 2 | From 1.0, every 1.x reads every earlier 1.x, v0.8 and v0.9 |
| 3 | Going back is promised to either of those two releases, from a copy only |
| 4 | A build that meets newer state refuses before it acts |
| 5 | `pause` and `stop` still work on newer state, and keep fields they do not know |
| 6 | The state format rises before the v0.7.0 tag |
| 7 | A command a person runs makes the copy, for v0.9.0. Restoring stays a manual step |
| 8 | The promise covers published releases, not builds from `main` between them |

**A later question, asked separately and answered the same day, also yes as
recommended:** the away record may hold an optional list of loops, fixed when
away mode starts.

## The rule

**Reading older state.** A release reads state written by the releases in
questions 1 and 2. It upgrades a record the first time it writes it, whole or
not at all. State older than that is refused before anything is written, and
the message names the release to go through.

**A running loop at a format change.**

1. The daemon finishes its check, then moves to the new build before the next
   one. A turn that is running carries on.
2. Holds, notes, owner, goal, counts of sends and the saved session are kept.
   The change itself sends nothing.
3. If the new build cannot start, the daemon returns to the build it came from,
   once. If that fails too, `status` and `doctor` say no supervisor is running.
4. A daemon never moves to a build that would ignore or drop a protective
   record. Going back is always a person's step.
5. On Windows, and for a daemon whose start path does not change, the loop
   stays on its build until a person restarts it.

**Meeting newer state.** A build that finds state newer than it knows does what
questions 4 and 5 say. It never repairs, resets or renames a newer record.

**Going back.** Stop supervision, restore the copy, install the older release,
start. What happened after the copy is not in it: sends stay sent, and later
holds must be set again. The steps are in
[operations](../operations.md#upgrading-and-rolling-back).

**What each kind of record owes.** Every record belongs to one class, and the
class decides what a build does when it cannot read it:

| Class | Examples | When it cannot be read |
| --- | --- | --- |
| **Protective** | controls, claims, account holds, provider restrictions, sends, spend, approvals, schedules, lanes | Hold or refuse. Never treated as empty, never reset |
| **Working** | `state.json`, progress, turn records | The check fails and says why. Nothing is sent on a guess |
| **Diagnostic** | incident journal, run graph, deliveries | The work carries on, with a warning |
| **Rebuildable** | quota readings, titles, caches | Read again from the source |
| **The person's own** | goals, replies, Cortex, configuration, route list | Left as it is. Never rewritten just because the build is new |

**When a version must rise.** A new field in a protective record, or in any
record an older build rewrites, raises that record's version. Adding a new
protective record raises the state format, because an older build ignores it.

**Not covered:** the providers' own files and sessions, BB's data, Git
repositories, and the BB plugin's own storage (`setups.v1`, `moves.v1`).

## What is true today

### How a build decides

- **One number guards a move between builds.** `adoptStateFormat` (12) in
  `cmd/looptender/adopt_build.go`. A daemon asks the candidate for its number
  and refuses a lower one. Nothing writes the number into the state directory,
  and only this move reads it: `start`, `daemon`, `tick` and the service never
  compare it.
- **A test ties the number to seven records:** `state.json`, `control.json`,
  `incidents.json`, `sends.json`, `health.json`, `deliveries.json` and
  `goal.json`, plus the tagged local owner inside `control.json`. A changed
  field in any of them fails `TestAdoptStateFormatFollowsTheSchemas`. No other
  record is tied to it.
- **Each other record looks after itself.** Three kinds of reader exist:

| Reader | Version raised by a newer build | Field added, same version |
| --- | --- | --- |
| **S**, strict | refused, file unchanged | refused, file unchanged |
| **V**, versioned | refused, file unchanged | read; the field is dropped at the next write |
| **N**, no version | not possible | read; the field is dropped at the next write |

### Releases so far

| | v0.4.0 | v0.5.0 | v0.6.0 | `main` |
| --- | --- | --- | --- | --- |
| State format | 8 | 11 | 12 | 12 |
| Incident journal | 15 | 15 | 15 | 15 |
| Run graph | 3 | 3 | 3 | 3 |
| Lanes record, highest | none | 1 | 3 | 3 |
| Accounts catalog, highest | 2 | 3 | 5 | 5 |
| Lane request, highest | none | none | 1 | 2 |

Since v0.6.0, `main` adds these files, which v0.6.0 does not read:
`account-holds.json`, `lane-idle.json`, `network-seen.json`,
`restriction-recorded.json`, `model-switch.json`, `model-switch-request.json`
and `model-switch-changes.json`.

### What the tests prove

| Direction | Evidence | Not shown |
| --- | --- | --- |
| Old state, new build | `TestScenarioUpgradeFromEachRelease` (v0.1.0 to v0.1.5), `TestScenarioUpgradeFromV040`, `TestScenarioUpgradeFromV050`, `TestScenarioAccountsCatalogFromV050`: committed state that each release's own binary wrote | v0.2.0, v0.3.0 and v0.6.0 have no committed state |
| New state, previous release | The `Rollback to the previous release` job runs the published Linux v0.6.0 against a frozen control, `lanes.json` at version 2, the catalog at 4 and 5, skipped nudges and a version 2 request | One release back only; Linux amd64 only; no account hold, schedule, claim or lanes version 3 |
| `main` and back to v0.6.0, account held | The published macOS arm64 v0.6.0, run by hand once ([below](#moving-back-to-v060-with-an-account-held)) | Not in CI; a hold a real refusal set; a fallback on the held account; a service |
| Newer files, simulated | `TestScenarioFilesFromANewerBuild`: a newer journal and an unknown graph record | Every other record |
| Whole journey and back | v0.5.0 to `main` with published archives and stand-ins, 107 checks on macOS arm64 and Linux amd64 ([record](../release-verification.md#v050-to-main-upgrade-and-rollback)) | A real device, a service, Windows, a lane still running, Studio, Cortex, schedules, the router |

All of this is fixture evidence. No live loop's upgrade and return is on
record.

### Moving back to v0.6.0 with an account held

Run on 30 December 2026 on macOS arm64, in a scratch home, with fictional
loops, a stand-in for `bb` and no service. The new build was `main` at
`65a8292ff`. The old one was the binary from the published
`keepgoing_0.6.0_darwin_arm64.tar.gz`, whose SHA-256 matched the release's
`checksums.txt`. The hold was written by hand in the file's own format; `main`
showed it in `status` and acted on it.

Four loops named the held account, each with its own daemon started from
`main`. For two of them the install's link was then moved to v0.6.0. The other
two stayed on `main` as controls. Then all four were resumed.

| Loop | On `main` | Link moved to v0.6.0 | After `resume` |
| --- | --- | --- | --- |
| Active | Held for a person: "account held" | Daemon adopted v0.6.0; still waiting; 0 sends | **Sent on each of its 3 checks** |
| Paused | Paused | Daemon adopted v0.6.0; still paused; 0 sends | **Sent on each of its 3 checks** |
| Active, control | Held for a person: "account held" | Not moved | Held again; 0 sends |
| Paused, control | Paused | Not moved | Held; 0 sends |

- Both daemons moved by themselves, in the same process, and recorded
  `adopted`.
- The first loop kept waiting because `main` had already written that into
  `control.json`, which v0.6.0 reads. The account hold itself had no effect.
- v0.6.0's `status` did not mention the hold. `account-holds.json` was
  unchanged, byte for byte.

## Gaps

Ordered by what they can cost.

1. **A daemon can move back to v0.6.0 by itself.** Both declare format 12, and
   a daemon accepts an equal number (`TestAdoptionAcceptsThisOrANewerStateFormat`).
   If the install's link is moved back, the daemon follows, provided v0.6.0's
   `validate` accepts the configuration. v0.6.0 does not read
   `account-holds.json`: a loop already waiting for a person keeps waiting,
   but a resumed one sends on the held account
   ([shown with the release](#moving-back-to-v060-with-an-account-held)).
   [Operations](../operations.md#a-running-daemon-moves-to-the-installed-build)
   says going back is never automatic; that is true only when the number
   differs. From source only: v0.6.0 also no longer skips a fallback on a held
   account.
2. **An older build started by hand, by a service or by a scheduler does not
   notice newer state.** It checks, may send, and rewrites `state.json` and
   `control.json` without the fields it does not know.
3. **Protective records outside the seven can lose fields unnoticed.** Claims,
   schedules, metered approvals, archives and replies have V readers. It has
   happened: command schedules added four fields to `schedules.json` at
   version 1, and v0.5.0 [drops them when it saves](../schedules.md#files).
4. **The list of what to copy is incomplete.** Operations names the loop's
   state directory, its configuration and `accounts/`. Schedules, claims on
   sessions, metered approvals, the registry, the router and Cortex are not in
   it.
5. **Undo in the panel looks only at the loop's state directory.** It compares
   `version` and `schemaVersion` there, so it misses a new file without either,
   a field added to an unversioned record, and every per-user file.
6. **The rollback check goes back one release; the roadmap asks for two.** The
   upgrade fixtures stop at v0.5.0.
7. **The incident journal is diagnostic but fails the check.** When it cannot
   be read, the check does its work and still exits 1. The run graph in the
   same state exits 0 with a warning.
8. **One record is overwritten when it cannot be read:**
   `native-lanes/work-launches.json`, Studio's log of started work. It is
   diagnostic only.
9. **The state format cannot rise by hand.** Operations says a new value of an
   existing field needs the rise by hand, but the test refuses two formats with
   the same fingerprint. A rise needs a change to the records it covers.

## Order of work

Each step is its own pull request. None has started.

1. **Before v0.7.0 (question 6).** Add `account-holds.json` to the records the
   format follows, which raises it to 13. Show that a running daemon refuses
   v0.6.0.
2. **A stamp in the state directory (questions 4 and 5).** A small file with
   the state format and the build that wrote it, checked before a build acts.
   v0.6.0 and earlier do not read it, so the protection starts with the first
   release that has it. Per-user files need their own stamp.
3. **Every record in one list.** A test that fails when a saved file has no
   class, or a protective one changes without a version rise.
4. **The copy command (question 7)**, and the full list in operations.
5. **Two releases back in CI.** Add the release before the previous one to the
   rollback job, and committed v0.6.0 state to the upgrade fixtures.
6. **Publish the rule** in operations and the 1.0 promises.

Steps 2 to 6 are for v0.9.0. The live upgrade and return is
[journey 6](../roadmap.md#release-gates) and needs the owner.

## What the copy must hold

With supervision stopped, for every loop: its state directory, configuration,
fallbacks file and prompt. Then both [per-user
directories](../configuration.md#per-user-directories) whole, and the Cortex
root if it was moved elsewhere. Locks, sockets and `daemon-endpoint.json` do
not need restoring. Secrets in the Keychain are not in any copy.

## Inventory

Every file Looptender saves, with the version this build writes (a range is
what it reads) and its reader: **S**, **V** or **N** as
[above](#how-a-build-decides). Read from source. Only the records named under
[tests](#what-the-tests-prove) were run against another release.

### A loop's state directory

**Control and holds**

| File | Version | Reader | Note |
| --- | --- | --- | --- |
| `control.json` | none | N | Follows the state format. A tagged local owner is refused by builds that do not know it. A frozen control is a JSON array that older builds refuse, except `pause` |
| `archive.json`, `claims/session.json`, `wait.json`, `own-question.json` | 1 | V | An unreadable claim holds the loop |
| `move-request.json`, `move-outcome.json`, `person-threads.json` | none | S | |
| `model-switch.json`, `model-switch-request.json`, `model-switch-changes.json` | 1 | S | Since v0.6.0 |
| `continued-from.json`, `succeeded-by.json`, `successor-thread.json` | 1 | V | |
| `decisions-record.json`, `shared-rules-record.json`, `feedback-records.json`, `memory-dir.json`, `review-level.json`, `context-import.json` | 1 | V | |
| `goal.json` | 1 | S | Follows the state format |
| `goal-text.json`, with the text it describes in `goal.md` | 1 | S | Unreleased. Does not follow the state format. A record of another version, or with a field this build does not know, is not read or rewritten: nothing is sent and the loop holds for a person. `goal.md` is plain text with no version; it is sent only while it matches the record's digest and length |
| `assignments.json` | 1 to 4 | S | |
| `migration-review.json` | 1 | S | |
| `replies.json` | 1 | V | |

**Counts and progress**

| File | Version | Reader | Note |
| --- | --- | --- | --- |
| `state.json` | none | N | Follows the state format |
| `sends.json` | 1 | V | Follows the state format. Unreadable: nothing is sent |
| `spend.json` | 1 | S | Unreadable: metered routes hold |
| `progress.json`, `lane-progress.json` | 1 | V | |
| `progress-holds.json` | none | N | Unreadable: read as no intervals |
| `send-window.json`, `turn-episode.json`, `hung-stop.json`, `idle-repeat.json`, `early-checks.json`, `lane-slots.json`, `lane-idle.json` | 1 | V | |
| `agent-unread.json`, `agent-pending.json`, `network-wake.json`, `network-seen.json`, `restriction-recorded.json`, `git-unread.json`, `bb-program.json`, `route-account.json` | 1 | V | |
| `host-episode.json`, `turned-away.json`, `admission.json`, `bb-concurrency.json`, `error-evidence.json`, `git-progress.json` | none | N | |
| `health.json` | none | N | Follows the state format |
| `usage-limit.json`, `usage-watch.json`, `usage-watch-setting.json`, `model-step.json`, `model-step-setting.json`, `model-step-note.json` | none | N | |
| `route-current.yaml` | 1 | S | |

**History and display**

| File | Version | Reader | Note |
| --- | --- | --- | --- |
| `incidents.json` | 1 to 15 | S | Follows the state format. Unreadable: the check exits 1 |
| `graph.json` | 1 to 3 | S | Unreadable: a warning, exit 0 |
| `deliveries.json` | 1 to 2 | S | Follows the state format |
| `runs.jsonl` | none | N | Append only |
| `progress-file.json` | 1 | V | Looptender's record of the progress file it made for a loop started from a goal file, and of the one beside the goal (`beside`: path, device, inode, mark, empty, problem). Unreadable or another version: no progress file is written. Not in a release yet; a build without `beside` drops it when it saves a check, and the file beside the goal is then not written again. `answers`, set only for a goal from the goal folder, holds the first words of the text the progress file answers; a build without it drops it and writes the file without that line |
| `activity-rollup.json`, `usage-ledger.json`, `probe-history.json`, `unrecognized-shapes.json`, `wake-cache.json` | 1 | S | |
| `lane-models.json`, `lane-titles.json`, `thread-title.json`, `display-name.json`, `display-name-previous.json`, `loop-role.json`, `agreement-sent.json`, `check-executable.json` | 1 | S | |
| `build-adoption.json`, `supervisor-start-refused.json`, `person-open.json`, `usage-collection.json`, PR backlog cache | 1 | V | |
| `pr-delivery.json` | 1 | S | |
| `loop-messages.json` | none | N | A problem code |
| `sessionpipe.json` and `sessionpipe-gate.json` | 1 (pending delivery: 2) | S | |

**Service, turns and lanes**

| File | Version | Reader | Note |
| --- | --- | --- | --- |
| `service-launchd.json`, `service-systemd.json` | 1 to 2 | S | 2 only with a restart budget |
| `restart-budget.json` | 1 | S | |
| `client-resume.json` | 1 | V | One-use ticket |
| `client-completion-renewal.json` | 1; grants 2 | S | One-use ticket and its grants |
| `wake-hint.json` | 1 | S | |
| `targets/<id>/run.json`, `session-cost.json`, `acp-*.json` | none | N | The turn's wrapper has its own protocol number (3) |
| `targets/<id>/session-home.json`, `codex-turn-usage.json` | 1 | V | |
| `targets/<id>/bb-cursor.json`, `bb-lanes.json`, `bb-successor-lanes.json` | none | N | |
| `targets/<id>/sessionpipe-read.json` | 2 to 4 | V | |
| `targets/<id>/sessionpipe-ask.json` | none | N | |
| `native-lanes/lanes.json` | 1 to 3 | S | Written at the lowest version its content needs |
| Lane requests | 1; from a BB thread 2 | S | v0.6.0 refuses and removes version 2 |
| `spawn.json`, `record-signing.json`, `record.bundle.json` | 1 | S | |
| `record.json`, `record.local.json` | 1 | V | Written once per lane; the reader does not compare the number |
| Lane work logs (`events.jsonl`, `actions.jsonl`, `checkpoints.jsonl`) | 1 | V | One unknown line makes the file unreadable |
| `native-lanes/work-launches.json` | 1 | V | Overwritten when unreadable ([gap 8](#gaps)) |

### Per-user files

| Area | Files | Version | Reader |
| --- | --- | --- | --- |
| **Registry** | `registry/registry.json` | 1 | S |
| **Routes** | `routes.yaml` | 1 | S |
| | `routes-history.jsonl` | none | N |
| **Session claims** | `sessions/<key>.json` | 1 | V |
| **Accounts** | `accounts.json` | 1 to 5, written at the lowest its content needs | S |
| | `account-holds.json`, `provider-restrictions.json`. Unreadable: every loop holds | 1 | S |
| | `account-logins.json`, `display-order.json`, `account-reserves.json`, `account-routing.json`, `usage-polling.json`, `usage-refresh.json` | 1 | S |
| | Quota readings, one file per provider | 1 to 2 | S |
| **Limits a person set** | `metered-approvals.json`, `effort-ceiling.json`, `timing-switch.json`, `timing-reserve-changes.json`, `claude-versions.json` | 1 | V |
| | `admission.yaml` | none | S |
| **Schedules** | `schedules/schedules.json` | 1 | V |
| **Away mode** | `state.json`, `phone-scope.json` | 1 | V |
| | `progress.json`, `permission-gaps.json`, `forwards-unrecorded.json`, and the `.jsonl` histories, where an unknown line is skipped | none | N |
| **Messages and notices** | `messages/` | 1 | S |
| | `inbox.jsonl`; an unknown line is skipped | 1 | S |
| **Telegram** | `pairing.json`, `notice-faults.json` | 1 | S |
| **Router** | `router.json`, `pointer-state.json`, `pointer-check.json` | none | N |
| | `service-router.json` | 1 | V |
| **Lane record key** | `records-key/device.json` | 1 | S |
| **Goals a source offers** | `goal-offers/goal-offers.json`. Unreleased. Another version, or a field this build does not know: refused and left as it is, and no goal is offered or reviewed | 1 | S |
| **The goal folder** | `goal-files/goal-files.json`: the folder a person turned on, its projects, ready phrase and whether it appends to goal files, and per file what Looptender last saw, whether it started, the length and digest of the content at the start, and the block it appended. Unreleased. Another version, or a field this build does not know: refused and left as it is, nothing is scanned and the source counts as off. The marker file in the goal folder, `.looptender-inbox.json`, has its own version 1 and is read strictly; one this build cannot read refuses the scan | 1 | S |

### Studio and the panel

| Files | Version | Reader |
| --- | --- | --- |
| `panel.json`, `takeover.json`, `notify-settings.json` | 1 | V |
| `menu-login.json`; an unreadable or newer file reads as off and is never overwritten | 1 | V |
| `menu-login-off.json`, a request to turn Start at login off made while `menu-login.json` could not be read; removed at the next saved change | 1 | V |
| `menu-open.json`, the last request to open the menu; an unreadable or newer file is never overwritten and the menu is not opened | 1 | V |
| `clients.json`, `handoff-requests.json`, `build-update.json` | 1 | S |
| Move and model-switch grants | 1 | S |
| `coordinator-launches/launches.json` | 1 | V |
| Ask: `config.json`, conversations, `usage.json` | 1; only a higher number is refused | V |
| Phone access: `remote.json`, `remote-devices.json` | 1 | V |
| `remote-audit.jsonl` | none | N |
| Online status: `cloud.json` | 1 | V |

### Cortex

| Files | Version | Reader |
| --- | --- | --- |
| Projects registry (`registry.json`) | 1 | V |
| `agreement.json`, `project-names.json` | 1 | S |
| Project goal | 2 | S |
| `goal-adoption.json` | 1 | S |
| Feedback and memory records | 1 to 3 | S |
| `cortex-deferrals.v1.jsonl` | 1 | S |
| `cortex-usage.v1.jsonl`; newer lines are counted and left alone | 1 | V |
| `cortex-usage.v1.json`, `writes.jsonl` | 1 | V |
| Import `manifest.json`, `review.json` | 1 | V |
| Memory notes (`MEMORY.md` and the rest) | none | Plain text a person can read |

### Configuration

`looptender.yaml` (or `keepgoing.yaml`) and `fallbacks.yaml` are version 1 with
S readers: an older build refuses a file with a key it does not know, before
doing anything. That is already the behaviour question 4 asks for.
