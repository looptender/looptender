# Move BB supervision

With v0.1.4, inspect a proposed move between existing BB threads:

```sh
keepgoing transfer preview -c loop.yaml --thread thr_destination
keepgoing transfer preview -c loop.yaml --thread thr_destination --json
```

The preview is read-only. The CLI also provides the explicit apply/recover commands below; the plugin also offers a [Move supervision here](../integrations/bb-plugin-keepgoing/README.md#move-supervision-here) flow for its registered setups. The preview never starts, stops, sends to, changes the model of, creates or re-parents a thread. It does not change configuration, controls, ownership, goals, cursors, allowances, history or schedules, and does not acquire locks or create a runtime directory.

The current scope is one configured BB primary without a fallback configuration. The preview shows the source/destination thread IDs, validated provider and environment metadata, configured provider/model/reasoning/quota-group labels, all current control flags, recorded owner and goal ID/revision/state. Goal titles, task text, control notes, workspace paths, raw CLI output and parser errors are withheld. IDs and configured labels are operational metadata; avoid putting secrets in labels.

## What is checked

Two read-only `bb thread show --json` calls verify each requested identity, explicit non-archived/non-deleted metadata, recognized status, and matching thread/environment IDs. The preview compares project, environment, host and working-directory metadata between the threads, and by default requires their provider IDs to match the configured provider label. Since v0.4.0, explicit CLI moves also support the explicit provider-change plan below. Cross-environment moves, a destination equal to the source, configured fallbacks, standard routes and an active fallback remain outside this scope. Provider aliases are not guessed or rewritten.

The calls use the configured BB executable, discard stderr, bound stdout to 64 KiB and apply a per-query timeout (default five seconds, configurable with `--timeout` up to 30 seconds). These are BB metadata queries, not model requests. They do not inspect transcript text or confirm a provider login. An old or unknown response shape is unavailable rather than compatible.

`thread show` does **not** establish model/reasoning selection, account/subscription identity, shared quota or model access. The preview displays configured labels and explicitly marks that verification unavailable. Matching provider IDs does not establish equivalent accounts. No fallback probe is run.

```sh
keepgoing transfer preview -c loop.yaml --thread thr_destination --offline --json
```

Offline mode reads local metadata only and returns unavailable thread compatibility. It never executes BB or another provider CLI.

### Where each thread works

When both threads were verified, the preview adds `workspace.from` and `workspace.to`. Each compares the working directory BB reports for that thread with the loop's `progress.repositories` and the worktrees registered in them (`git worktree list --porcelain`, read-only, one call per repository within `--timeout`). `ok` means inside one, `warning` means outside all of them, and `unavailable` means no progress repositories are configured, the directory cannot be read on this device, or a repository's worktrees could not be listed. These checks are advisory: they never change `compatibility` or the exit code, and the paths stay withheld. Offline previews skip them. A warning means the thread's work would not be seen by progress detection, for example when a BB environment is a checkout of another repository and the real work happens in a worktree made by hand. The comparison is case-sensitive after resolving symbolic links, so on a case-insensitive disk two spellings of one folder that differ only in letter case give a false warning. The `git worktree list` output is not size-capped; it is bounded by `--timeout`.

### Planning a move across environments or providers

The preview can assess a move that `transfer apply` does not perform yet. Each part of it must be asked for explicitly:

```sh
keepgoing transfer preview -c loop.yaml --thread thr_destination --across-environment
keepgoing transfer preview -c loop.yaml --thread thr_destination --across-environment \
  --provider claude-code --quota-group example-group --model example-model --no-reasoning
```

- `--across-environment` accepts a destination in another BB project, environment or working directory. The `environment` check is then a warning instead of an error. The host must still be the same: moving a loop between devices is not a transfer.
- With `--across-environment`, the destination's working directory must be inside a progress repository or one of its registered worktrees (`workspace` check). Outside all of them is an error, and not being able to tell is unavailable. Either can be overridden only with `--accept-workspace-outside`, which leaves a warning.
- Labels change only by flag: `--provider`, `--quota-group`, `--model` or `--no-model`, `--reasoning` or `--no-reasoning`. Nothing is inferred from BB's provider ID. A provider change is an error unless the quota group, model and reasoning are all given (a value or the `--no-` form), so no label of the old provider is carried over by default. The error names the flags that are missing. To move a BB loop to another provider without typing any of this, use **Move to…** in Looptender Studio ([person move](design/person-move.md#moving-to-another-provider-in-bb)), which offers the choices BB lists and starts the new thread in the source thread's environment. The source thread must match the configured provider and the destination the `--provider` label.
- A provider change is refused while the configuration has a `probe` or `timing` section, because those name the old provider's models or accounts. Fallback configurations stay outside transfer.

The report then has a `plan` with `acrossEnvironment`, `acceptWorkspaceOutside`, a `from`/`to` pair for each label that would change (`from` is left out when the configured label does not have a supported shape, so a malformed value is never printed), and `labelVerification: "unavailable"`. New labels are not verified. `applySupported` is `false` for such a plan, because this CLI cannot apply it yet; with `--across-environment` it stays `false` even when a provider change is also planned, and the text output says apply cannot move a loop to a thread in another environment. A preview without these flags behaves as before.

## Reading the result

The version-1 JSON report always has `outcome: "preview"`. `applySupported` is `true` unless a `plan` is present (this CLI has an apply command for a same-environment move, not a promise that this preview is actionable). Its `compatibility` describes only the metadata checks:

| Value | Meaning | Exit code |
| --- | --- | --- |
| `compatible_metadata` | Checked local/BB metadata fits this limited scope; model/account verification remains unavailable; apply must revalidate | 0 |
| `blocked` | At least one definite mismatch or unsupported configuration | 1 |
| `unavailable` | Required metadata could not be verified, including offline mode | 1 |

Invalid arguments/configuration return usage exit code 2 without a report. Missing control state is disabled; missing tick state selects primary; missing goal metadata is compatible with older loops. Malformed, oversized or non-regular control/state records are unavailable. Control/state reads are capped at 1 MiB each; the existing goal history bounds apply separately. These checks are not filesystem isolation against an operator concurrently changing runtime files.

The command rechecks config/fallback source snapshots after its reads. Changes make the preview unavailable (or leave an already-blocked result blocked). Other reads remain independent: controls, owner, goal, threads and environments may change between observations. This is neither a reservation nor an authorization token. The apply command revalidates under the tick lock and uses the recovery protocol below. An existing pause, stop, awaiting-user or completion hold never authorizes automatic resume.

## Inventory what a move involves

Before moving a loop, or a coordinator and its lanes, list what is there:

```sh
keepgoing transfer inventory -c loop.yaml
keepgoing transfer inventory -c loop.yaml --json
keepgoing transfer inventory -c loop.yaml --base origin/main --timeout 10s
```

The inventory is read-only. It reports:

- The configured BB primary thread: provider, status, project, environment, host and the working directory BB reports for it. It also reports the loop's control flags, recorded owner and whether a transfer is pending.
- The thread's direct child threads (its lanes), found with the same listing the BB adapter uses: `thread list --parent-thread <id> --include-hidden --json`, then `thread show` for each lane, at most 200. The listing may be up to 1 MiB, enough for 200 lanes at about 1.5 KB each; other BB queries keep the 64 KiB limit. Each lane gets the same fields, plus whether it is archived.
- For each configured progress repository, every registered worktree from `git worktree list --porcelain`: path, branch or detached, HEAD, how many tracked files differ from HEAD (untracked files and changes inside submodules are not counted, as in progress detection; a count that a named pipe called `.gitattributes` keeps waiting is stopped after about a second, and the notes name the pipe), whether Git marks it prunable or locked, and how many commits it has that the base does not. A worktree is `merged` only when it has no commits beyond the base and no tracked changes; a fresh worktree at the base with uncommitted work shows `ahead 0`.
- For each thread, whether its working directory is `inside` a worktree (which one), `outside` all of them, or `unavailable`. A worktree that no thread's working directory is inside is `unattributed`. As in the doctor workspace check, a configured repository path counts even when Git cannot list its worktrees.

What it never does:

- It never reads events, interactions, titles or message text. Titles are left out.
- It never matches a worktree to a lane by directory or branch name. Names of hand-made worktrees often carry stale thread IDs, so such a match would be a guess.
- It never fetches, prunes, takes a lock, creates a runtime directory or writes anything. Git runs with optional locks off, so `git status` does not refresh the index on disk.
- It never checks pull requests.

The base is `--base` when given (a local reference such as `origin/main` or a branch), otherwise each repository's recorded `origin/HEAD`. The report shows its commit, whether it is remote-tracking (under `refs/remotes`, which a fetch from or a push to that remote moves) or a local branch, and when it last moved according to its own reflog. A remote-tracking base is only as fresh as the last fetch or push a person made; a local base says nothing about the remote. A base that does not resolve leaves ahead and merged unavailable and is noted.

Unlike preview, the inventory prints absolute paths: it is local operator output for this command only. Do not paste it where paths should not appear. Paths are not written to logs, reports, incidents or state.

The JSON has `schemaVersion: 1`, `outcome: "inventory"`, `readAt`, `complete`, `loop`, `controls`, `owner`, `pendingTransfer`, `target`, `lanesListed`, `lanes`, `repositories` (each with `index`, `path`, `available`, `base` with `ref`, `commit`, `remoteTracking` and `refUpdatedAt`, and `worktrees`) and `notes`. Exit code 0 means every listing and count was complete. 1 means something could not be read or counted (including one worktree's changed files or commits beyond the base), the lane listing was not a bounded list of valid IDs, there were more than 200 lanes or 500 worktrees, or the two-minute overall deadline passed. The report is still printed and says what is missing. 2 means invalid arguments or a loop whose primary is not a BB thread.

## Record a migration review

A separately created successor does not inherit its predecessor's lane discovery or assignments. Use an explicit private review to account for existing work before making further coordination decisions. This command writes only `migration-review.json` in the successor's runtime directory. It never moves a thread, spawns or stops a lane, changes a worktree, sends a message, resumes supervision, or edits tasks, goals or holds. Existing recording, spending and stop gates still apply. The record grants no new authority and is not evidence that migration execution succeeded.

Keep both configurations, runtime directories and the assignment file outside checkouts. Both configurations must describe distinct BB primaries with existing readable controls, no pending transfer, and a recorded primary target. The destination uses the existing ownership rules: an authorized owning BB thread or external terminal can explicitly revise the review. The command does not take over ownership. An explicitly requested inventory and review can describe a retired predecessor without changing its retirement or holds. Publication into a retired successor refuses, leaving the saved review readable through `show`. Preview is descriptive and does not promise publication eligibility. Retirement changing after preview invalidates its digest; preview again before applying.

Put declarations in a private JSON file, for example:

```json
{"assignments":[
  {"id":"website","summary":"Review the current implementation","declaredState":"active","laneThread":"thr_example_website"},
  {"id":"rebrand","summary":"Finish the remaining acceptance review","declaredState":"dormant","laneThread":"thr_example_rebrand"},
  {"id":"open-question","summary":"Clarify the unresolved acceptance criterion","declaredState":"unresolved"}
]}
```

Every observed predecessor **direct** lane needs exactly one explicit row. Descendants are excluded; this command never claims coverage of the entire lane tree. `declaredState` is `active`, `dormant`, `unresolved` or `complete`, explicitly supplied by the caller. It is separate from BB's observed `idle`, `active` and other statuses. An active assignment observed idle is not shown as running or completed. `complete` is a declaration, not verified acceptance. An optional absolute `expectedWorktree` must match the worktree containing that lane's verified BB path; names are never matched heuristically.

```sh
keepgoing transfer reconcile preview -c successor.yaml --source-config predecessor.yaml --file assignments.json --json
# Use the digest returned by this review. Revisions also require its existing ID/revision.
keepgoing transfer reconcile apply -c successor.yaml --source-config predecessor.yaml --file assignments.json --digest <reviewed-digest> --json
keepgoing transfer reconcile show -c successor.yaml
keepgoing transfer reconcile show -c successor.yaml --private
```

To revise, pass `--id <review-id> --revision <current-revision>` to both preview and apply. Existing source/successor identities cannot be rebound. A record copied to another runtime directory is unavailable; status also rejects a different loaded configuration path, even with the same loop/thread. Persisted history is checked for unfinished-ID retention on every load, so a damaged later revision cannot hide earlier unfinished work. Previous unfinished assignment IDs cannot disappear: retain them and explicitly revise their declaration, even when a lane is absent or archived. A retained row can keep its missing lane reference, marked absent from the latest listing; it is never silently treated as finished. An unrelated unobserved lane cannot be added as a new mapping. All earlier declarations and observations remain in the bounded history. Each observation has a refresh timestamp independent of declaration state. `show --private` includes summaries, paths, lane identity/status and history; do not share it publicly. Default show/status expose counts and evidence time without assignment text or paths. Status reads the saved review only, without refreshing BB or Git.

Preview and apply each take two independent typed BB/Git inventories within a two-minute deadline, compare them and bracket them with local configuration/control/state/goal snapshots. Duplicate, malformed, unknown, oversized, incomplete or changed evidence refuses publication. A bare listing reaching 200 lanes is treated as bounded/uncertain, never complete coverage; at most 500 worktrees are accepted. Apply requires the preview digest to match its new reads and rechecks local sources and ownership under both tick locks plus the destination control lock before atomically publishing one private record. Locks are nonwaiting; a healthy worker is not stopped to obtain them. No BB/Git query occurs under those publication locks. Source and successor must have the same verified project and device, but may have different environments and paths.

These are independent reads, not an atomic BB/Git snapshot or a reservation. Changes seen between reads are visible as a refusal; changes after the last external read remain possible, including an ABA change that returns to the same metadata. Even successful recording establishes only the observed checklist at that time. Failure preserves an existing record; a publication error can be ambiguous, so inspect show before retrying. Missing/invalid input or a damaged record is refused, never replaced with a fresh empty checklist. Plan and record symlinks/nonregular files are rejected. Input is capped at 100 KiB, 200 assignments, 64-character IDs and 1,024-byte summaries; records retain at most 32 revisions and 1 MiB. Reaching a limit refuses without discarding history. Recovery requires a private valid backup, not deletion of unfinished work to bypass the bounds.

This slice does not reconcile tasks/goals, resolve a recording hold, dispatch idle work, register/import a successor in BB, extend supervisor discovery to mapped lanes, or settle cross-loop retries/provider return. CLI status and the [panel](dock.md#landing-view-and-evidence-limits) expose minimized historical counts and evidence time. The panel distinguishes missing, unavailable and changed-binding records, never treating unknown work as zero; it adds no permission or migration action. BB plugin projection, installed-panel and live migration acceptance remain open. Updating the source or binary does not update an already-running installed binary. No transcript text or age-based inference determines a declaration, permission or completion.

## Apply explicitly

```sh
keepgoing transfer apply -c loop.yaml --from thr_source --thread thr_destination
```

The expected `--from` rejects stale intent. The current owner or an identity-free terminal may apply the explicit move. A caller running in the destination BB thread needs `--take-over` when another thread owns the loop; an unrelated BB caller is refused. This is cooperative local ownership, not authentication against users who can edit runtime files.

`--via bb-plugin-form` or `--via bb-plugin` (apply and recover, since v0.4.0) records that the move was asked for through the BB plugin, with or without its app form's cooperative marker. The plugin passes it on every move it makes, because BB does not tell it who called. It changes no check. The control history records the two saves as `bb_plugin_form_transfer_begin` and `bb_plugin_form_transfer_finish` (or `bb_plugin_…`), and `timeline` says the move was asked through the BB plugin and was not a verified person. A binary from before reads those operations as `unavailable`, as it does for the panel's.

Apply supports the same single-primary/same-environment scope as the preview. A destination in another project, environment or working directory is refused with a message that names the source thread's environment and project and points to Studio's **Move to…**, which creates the new thread there. Provider changes are refused by default, and apply repeats the BB metadata checks under `tick.lock`. It does not apply or verify a model, reasoning setting or account. Same-provider moves retain existing labels; matching providers do not prove matching subscriptions. Config and runtime state must be outside checkouts and configured progress repositories. Config files must be regular, at most 1 MiB, and use literal YAML without anchors, aliases, merges or multiple documents. For same-provider moves the rewrite changes only `loop.bb.thread` semantically, retaining comments and values while potentially normalizing YAML formatting; the replacement uses owner-only permissions.

The move saves an awaiting-user hold as a fence while it works, clears primary-specific observations/cursor, replaces the configuration, then binds the target and transfers ownership. All pre-existing enabled/disabled, paused, stop, awaiting-user and completion flags and notes survive. What happens to the fence when the move finishes depends on who asked for it:

- **`--take-over`, from the destination thread.** The fence is lifted: the loop keeps the control state it had before the move. A running loop carries on under the destination with no resume; a person's pause or stop, a safety hold, or an earlier await-user stays exactly as it was. The point of a take-over is that a long-running agent does not stop for it.
- **Without `--take-over`** (the current owner or a person at a terminal moving the loop). A loop that was running is left awaiting a person, with the hold's origin recorded as `transfer` for the destination at the new owner generation. The destination thread did not ask for the work, so nothing is sent to it until it or a person resumes; the destination [may clear that hold itself](operations.md#the-owning-thread-can-clear-its-own-hold) with `looptender resume`.
- **The loop was already awaiting a person.** That hold stays as it was, with whatever origin it had; an origin recorded for the previous owner does not pass to the destination.

The pending record carries this choice (`hold`: `release`, `transfer` or `kept`), so `transfer recover` finishes the same way. A record saved by an earlier build has no `hold` and finishes awaiting a person, as before. The owner generation advances even if the destination already owned the loop, so an existing daemon exits rather than silently continuing under a new target. No thread is stopped, prompted or spawned by the transfer itself, and only the source's child threads are re-parented ([below](#child-threads-move-with-the-loop)). An old active turn is not cancelled. An external scheduler is not changed; a daemon that exits must be started explicitly when appropriate.

Goal identity/history, send accounting, no-progress accounting and report/incident history are retained. The reset clears last observed state/check, retry grace, primary limit/reset observations, pending-input reporting and the stop-sent marker, plus `targets/primary/bb-cursor.json`. It retains the Git fingerprint/progress time, send timing and spent nudge/reprompt/handoff counts. Ordinary subsequent checks still use their existing reset rules. Transfer is not a fresh work budget.

After a successful move, inspect status and diagnostics from the destination or terminal. Apply says whether the loop carries on, is still held by an earlier hold, or awaits a resume. A hold the transfer left is one the destination, as the loop's owner, may clear with `looptender resume -c <config>` ([self-resume](operations.md#the-owning-thread-can-clear-its-own-hold)). A hold that was already there before the move stays a person's: a person clicks **Resume…** in Needs you in Looptender Studio, or runs `looptender resume` from an ordinary terminal outside BB ([why](operations.md#the-supervised-session-cannot-clear-its-own-hold)); `enable` is separately needed if the loop was disabled. Do not resume work that still requires a person or was already complete. A hold left by `transfer apply` from an earlier build, before the hold had a recorded origin, is also the destination's to clear, as long as the two transfer saves are still the last control changes in the loop's history, the loop was not awaiting a person before them, and no note, question, brief or error-budget hold was added since.

Apply (and a `recover` that finishes one) ends by listing the takeover steps looptender leaves to the agent or person, as reminders only. `--json` carries them as `remainingSteps`, each with `step`, `text`, an optional `command` with `<config>` and other placeholders to fill in, and `needsPerson` on the one that needs a person's OK:

| `step` | Reminder |
| --- | --- |
| `start_supervisor` | Start the supervisor from the destination thread: `looptender start --background -c <config>`. Starting changes no hold. When the loop is held, the reminder says by what: the hold the transfer left, which this thread may clear with `looptender resume -c <config>`, or another hold, which a person lifts with **Resume…** in Needs you in Looptender Studio. If the old owner's supervisor is still on its way out, start waits briefly for it ([details](operations.md#a-start-right-after-a-transfer)). |
| `rename_thread` | Rename the destination thread to say what the work is ([names](glossary.md#names)). |
| `update_current_record` | Update your project's record of which thread coordinates it so it names the destination thread. |
| `lanes` | Re-parent or replace stalled lanes: apply moves only the source's live direct children, within its cap ([below](#child-threads-move-with-the-loop)), so check for lanes it left or that are blocked, and preview replacements with `looptender transfer replace-children -c <config> --dry-run` first. |
| `retire_predecessor` | Copy what the predecessor still holds, then archive it only with a person's OK. |

Apart from the child move described below, looptender does none of these itself: it does not start a supervisor, rename, archive, message or create a thread here. The list is the same for every apply; it does not check which steps were already done.

<a id="explicit-provider-change-unreleased-source"></a>

## Explicit provider change

After a person has created the successor BB conversation, a loop with one BB primary and no fallback configuration or standard routes can move supervision to it across providers. This is a CLI-only repair path for an existing destination on the same project, environment, host and working directory. It does not create the successor or move lanes, and does not implement cross-IDE continuity.

```sh
keepgoing transfer preview -c loop.yaml --thread thr_example_destination \
  --allow-provider-change --provider codex --quota-group example-codex \
  --model example-codex-model --reasoning medium
keepgoing transfer apply -c loop.yaml --from thr_example_source \
  --thread thr_example_destination --allow-provider-change \
  --provider codex --quota-group example-codex \
  --model example-codex-model --reasoning medium
```

Both commands require all five provider-change flags. `--provider` must name the destination's exact BB provider ID, different from the source configuration; the source's live provider must still match the source configuration. Model/reasoning are operator-supplied labels, not discovered settings. Pass `--model= --reasoning=` deliberately to clear old labels and leave the destination's existing BB choices alone. Nonempty labels record the intended route for later supervision; transfer itself never applies them to BB. `thread show` does not verify these choices or account access.

The rewrite replaces `loop.provider`, `loop.group`, `loop.bb.model` and `loop.bb.reasoning`. It removes `loop.account`, `loop.probe` (including executable, model and environment), and `loop.timing`, even if timing is disabled. Loading the replacement may supply the destination provider's default probe kind; no probe runs. The old account annotation is cleared, never replaced with a guessed identity; this does not change any login or catalog entry. The explicitly supplied quota group is only a label and does not prove an independent allowance. Review destination account/probe/timing choices separately; after a `--take-over` the loop is not held for that review, so pause it first if the review must come before the next check. Old usage readings remain historical records bound to their original provider/probe identity; they do not become readings for the destination.

The ordinary holds, goal/history, send ledger, progress and spent counters survive. In addition to the usual observation reset, provider changes discard old timing/route-repair intent and a provider-specific start refusal. Transfer advances the ownership generation and holds the loop by the same rules as a same-provider move: a `--take-over` keeps the control state the loop had, and a move without it leaves a running loop awaiting resume. It never starts a daemon/service or changes a scheduler. Inspect status afterwards; review the destination account, probe and timing choices before supervision starts. An enabled flag alone does not establish that checks are running.

Provider-change intents use pending-record version 2, recording both providers and destination labels alongside the existing before/after config digests. Recovery uses that recorded plan with `transfer recover --id ...`; it refuses new provider-change flags. Both live providers are checked again even after config replacement. Version-1 same-provider recovery remains supported. All invokers must use a build supporting version 2; older binaries cannot recover these intents. The existing source/ownership/pending fences and filesystem limits still apply.

Explicit provider-change transfer ships in v0.4.0 (fixture-tested; upgrading does not replace an already-installed binary or BB plugin). Plugin registry attachment is a separate [reference-only flow](../integrations/bb-plugin-keepgoing/README.md#attach-an-existing-loop-plugin-v040); installed-plugin attachment/start acceptance, automatic handoff detection, generic adapter/cross-IDE continuity and lane migration remain follow-up work; the plugin's existing transfer interface still refuses provider changes. No live Claude-to-Codex transfer or installed-service acceptance was run.

### Child threads move with the loop

**Offline fixtures with a fake `bb` only.** A coordinator's lanes are child threads of its conversation, and BB wakes a child's parent when the child finishes. Left under the source, they would notify a conversation that no longer supervises anything, and the destination would show no lanes. So once the transfer has finished, apply moves the source thread's direct, non-archived children to the destination with `bb thread update <child> --parent-thread <destination>`. It uses the same mechanism as a [handoff to a created thread](fallbacks.md#child-threads-follow-the-handoff):

- **Only the parent changes.** No child is messaged, retried, stopped or archived, and the move neither needs nor causes a resume: the loop's holds are whatever the transfer left ([above](#apply-explicitly)). A BB thread cannot change provider, so a child on another provider stays on it; after a usage limit there it stays blocked until that limit resets.
- **Bounded and confirmed.** At most 50 live children per transfer (archived ones count toward nothing; the rest are left and counted). When more than 50 live children exist, `error` children are prioritized first, then those running a turn or background work, then those with something queued, ahead of the rest (the most recently active first within each group); if any child left on the predecessor beyond the cap is in one of the first three groups, apply warns explicitly and preview notes those counts. Each update has 5 seconds and all of them at most 3 minutes. Afterwards both threads are listed: a child counts as moved only when it is listed under the destination. One still under the source is tried again later, at most 3 times in all; one archived, deleted or moved elsewhere meanwhile counts as left.
- **Listing size.** Since v0.4.0, the exact read-only direct-child listing has a 1 MiB stdout limit, matching inventory, so metadata-heavy listings above the ordinary 64 KiB diagnostic limit can be read by preview, apply and recover. Show and parent-update responses keep the ordinary limit. Oversized or invalid listings remain unknown: initial discovery moves no children, and failed confirmation never counts unverified moves as complete. The recorded move can be continued by recover or later eligible checks; the 50-child move cap, deadlines and hold rules are unchanged.
- **Tied to the transfer.** The move is recorded in `state.json` (`childMove`) with the transfer's ID, source and destination once the transfer has begun, and runs only after it has finished. It is used only while the loop is bound to that destination with no transfer pending; otherwise it is dropped with a warning and nothing is moved. The destination is pinned by the binding in `control.json`. The source is recorded only in `state.json`: `control.json` cannot carry it, because older builds decode it strictly before a pause and would then refuse to pause the loop.
- **Holds.** A stop or pause saved *before* the transfer does not block the move: a person explicitly ran `transfer apply`, which re-binds the loop despite those holds and keeps them. A control write *after* the transfer finished (a pause, stop, resume or await-user) ends the moves. `transfer recover --id <id>` continues them, and is a no-op once they are done. Once the transfer has finished, only the loop's current owner or a terminal with no BB identity may do that; `--take-over` gives no authority on this path, because it claims no ownership. The loop's own checks also continue the moves once the loop is resumed, if they get past the holds.
- **Opt out.** `--leave-children` on apply leaves the children where they are; the choice is recorded with the transfer, so recover keeps it. If apply stopped before recording a choice, recover uses its own `--leave-children`.
- **Where it shows.** `transfer preview` has a `children` check and `children` in JSON: how many apply would move, how many beyond the limit, and how many of them run on a provider other than the destination's (from `thread show`, all of them within one minute; those unreadable or not read in time are counted as unknown). Apply and recover print and return the counts (`children` in JSON). `status` prints a `child threads:` line, and the "moved" note on status and the panel says how many child threads moved. No child ID or title is printed or returned.
- `transfer supersede` moves nothing.

### Replace blocked child lanes

**Offline fixtures with a fake `bb` only; nothing created live.** A BB thread cannot change provider. After a move to another provider, the moved lanes still run on the old one, and a lane stopped by that provider's usage limit stays blocked until the limit resets, which can be days. `transfer replace-children` replaces such lanes with successor threads on the loop's provider. A person runs it; a supervisor-made handoff to a created thread does it by default ([replace blocked child lanes](fallbacks.md#replace-blocked-child-lanes)), but after a transfer nothing happens until a person runs this.

```sh
keepgoing transfer replace-children -c loop.yaml --dry-run [--show-ids] [--lanes id1,id2]
keepgoing transfer replace-children -c loop.yaml --model example-small-model [--reasoning low] [--permission-mode accept-edits] [--lanes id1,id2]
```

- **Which lanes.** Direct children of the loop's thread that run on a provider other than the loop's, and are verified blocked on a usage limit by the same structured evidence lane recovery uses (status error with a rate-limit class, or a blocked subscription window with a future reset). Pass `--lanes id1,id2` to restrict inspection and replacement to specific direct child thread IDs. Never one waiting for a person, with queued input or with a provider retry on the way, and never one already replaced. `--all-old-provider` widens this to every live child on another provider. Each lane's whole log is read (up to 50,000 events), since the lane's latest turn is at its end. Its summary is kept in `bb-successor-lanes.json` in the loop's state directory, apart from lane recovery's, so a later run or check reads only what the lane logged since: one page for a lane that has not changed. That read starts one event early and must find the event the summary ended on (a keyed hash of its ID, sequence number, type and time); a log that shrank or was renumbered is read again from the start. The file holds keyed hashes, sequence numbers, times and error codes, never a thread ID or message text. A lane's entry is removed once it has a successor or is no longer a child; the whole file is removed when a handoff's pass finishes, when the candidate's `bb.replace_blocked_children` is off, and by `transfer apply`. A dry run, of this command or of a check, writes it too: it creates no thread but keeps what it read. A lane in error whose log could not be read to its end, or whose pending input could not be checked, is counted as not inspected, never silently left out.
- **What is created.** For each, one `bb thread spawn` on the loop's provider, with the model, reasoning and permission mode given (`accept-edits` by default; always passed, and lowered to the lane's own mode when BB reports a more restrictive one). Its parent is the loop's thread, it lives in the old lane's project and environment, and it is titled with the old lane's own title without a provider at its end, then ` · continued <token>` (a lane without a usable title takes the loop's shown name and `lane`; see [successor thread titles](operations.md#bb-successor-thread-titles)). Its first prompt is fixed text ending `Continue from @thread:<old lane>.`; when the loop names a project memory directory, the prompt also tells the successor to read that Cortex memory, starting with its index, before the old lane's thread ([Cortex first](cortex-recall.md#cortex-first-in-wakes)). looptender reads nothing of the old lane or of the memory directory. The old lane is not messaged, stopped, archived or re-parented.
- **Caps.** At most 5 per run, and `loop.limits.max_child_successors` over the loop's life (default 10, at most 50), shared with successors a handoff starts. Unlike those, a person's run is not counted against `max_sends`: the send record is reserved and its interrupted sends recovered only inside a check, and a person is present here. The per-run and lifetime caps bound it.
- **Exactly once.** As for a [handoff to a new conversation](fallbacks.md#hand-off-to-a-new-conversation): the intent, with its unique title, is saved to `state.json` and counted before the spawn. After any failure the title is looked for; exactly one match is the thread. A provable refusal (bb's own invocation-mistake code, and no such title listed) is not counted. Any other unknown outcome stops the run, prints the title and exits 1. Nothing more is created until a later run finds the thread by its title.
- **A stop reaches an unconfirmed one.** If the run stopped between `bb thread spawn` and recording the answer, the next check that carries out a person's `stop` looks the successor up by its title and stops it, with the loop's own BB agent, and settles nothing ([how](fallbacks.md#hand-off-to-a-new-conversation)).
- **A creation that cannot be confirmed** is settled as for a handoff, including clearing one that provably never happened; `--discard-pending-successor` forgets one BB can never settle, for any BB loop, with the same warning: find and stop that thread first.
- **Holds.** Refused while a transfer is pending or the loop is superseded. It runs while the loop is held, as it is after a transfer without `--take-over`, and a control write during the run ends it. It never resumes the loop.
- **Duplicate work (read this).** When the old provider's limit resets, BB or a person may run the old lane again, and then two threads work on the same thing. The successor's first prompt tells it to check the old lane before redoing work. Lane recovery leaves a replaced lane alone (`left alone: replaced`), so looptender never retries it. Stopping or archiving the old lane is the person's decision.
- **Where it shows.** Counts only: the command's output and JSON (`eligible`, `wouldCreate`, `created`, the caps), and a `successor threads:` line in `status` (`childSuccessors` in JSON). Lanes on another provider that are not counted, and lanes that could not be inspected at all, are listed by reason with a count (`Not counted, …` in the output, `notCounted` in JSON): not in error, waiting on a person, queued input, a retry on the way, an error that is not a usage limit (with its class), a limit that has reset, or not inspected and why. No thread ID or title of a lane is printed unless you pass `--show-ids`, which names both the eligible blocked lanes (`Eligible lanes` / `eligibleThreads` in JSON) and the skipped threads under each reason.

## Recover an interrupted move

```sh
keepgoing status -c loop.yaml
keepgoing transfer recover -c loop.yaml --id move_0123456789abcdef0123456789abcdef
```

Before any target/state edits, one atomic control save records `pendingTransfer` (version, generated ID, source/destination and private before/after config digests) and the awaiting-user hold. Apply holds `tick.lock` across the operation, while control writes use short `control.lock` sections. BB metadata queries never hold the control lock. A process exit releases the OS locks but retains the pending record. Resume, enable, startup, goal edits, manual probes, retargeting, ordinary ticks and child polls cannot proceed through this pending fence. Pause, stop, disable, complete and await-user controls remain writable. A stop tick may act only when the current configuration exactly matches the recorded before or after version; it stops the target in that verified version. Corrupt/unverifiable recovery metadata blocks provider work, including stop execution, until repaired.

Recovery is explicit **roll-forward**, not automatic retry or rollback. It requires the exact pending ID, repeats both BB identity checks, accepts only the recorded before/after configuration bytes, repeats the idempotent observation reset and finishes the target/ownership commit. It finishes the hold as apply would have, from the `hold` the pending record carries. A changed config, invalid goal, missing source/destination metadata or unsupported cursor path remains held for repair; the command never guesses a replacement target. Preserve private backups and inspect the reported condition rather than deleting the fence or hand-editing its digests. If the config can no longer load, restore a matching private copy before recovery.

The final control commit removes the pending record and saves `bbTarget`, a persistent binding checked alongside config snapshots. Stale config copies using the same state directory are refused even when their own files have not changed. Future target changes must also use transfer; manually changing `bb.thread` will conflict with the binding. Diagnostic status omits the private config digests. Begin/finish control incident records are best-effort evidence: an incident write failure preserves the already-saved hold or completed move and returns failure. If output says `applied` with a history warning, inspect status; do not retry the old transfer as if no change occurred.

This protocol covers cooperating processes and atomic file replacement, not power-loss durability or adversarial filesystem changes. All invokers must run a version supporting transfer fences; older binaries ignore the new fields, so mixed-version supervision/downgrades are unsupported after adopting transfer. Model/account verification, cross-environment moves and fallback migration remain unfinished. Cross-provider moves require the CLI opt-in above. The BB plugin adds [explicit registry attachment](../integrations/bb-plugin-keepgoing/README.md#attach-an-existing-loop-plugin-v040) for an already-owned single BB primary after a CLI move; this reconciles only its plugin reference and never starts or resumes supervision.

## Verification

Offline command fixtures verify matching and incompatible metadata, missing/corrupt records, ownership/goal display, all holds, unchanged private files, query failures/timeouts, stale config and output privacy. Windows CI runs the preview, apply/recovery and config-edit fixtures; Unix CI additionally runs the process-crash journey and existing setup/recovery smoke gates. A Unix child-process fixture exits immediately after config replacement, then verifies blocked resume, pending stop, recovery, a wake only to the new fictional thread and rejection of a stale config copy. Other fixtures interrupt after hold/state writes and cover write/history failures, ownership conflicts and unchanged allowance/goal files. Inventory fixtures build a temporary repository with a recorded `origin/HEAD`, a lane worktree that is ahead and dirty, a merged one, a detached unattributed one and a stand-in for BB. They cover duplicate and over-limit child listings, malformed listings, unverifiable or deleted threads, an unlistable repository, explicit, missing and unsafe base names, no progress repositories, absent titles and messages, and an unchanged Git directory with no runtime state created, an untracked file that is not counted, a worktree whose changes cannot be counted, a configured path Git cannot list, and (on Unix, through the production runners) a listing over 64 KiB. Workspace fixtures build temporary Git repositories with a linked worktree outside the repository directory and cover inside, outside, a name-prefix sibling, a symlink, a missing directory, an unlistable repository and offline mode, each without changing compatibility or printing a path. Plan fixtures cover a destination in another fictional project and environment inside a linked worktree, outside every repository with and without acceptance, without progress repositories, on another host, provider changes with missing, complete and mismatched labels, a written probe section, label-only changes, exclusive and invalid flags, and unchanged files. No live transfer, model call, account change, timer change or installed-binary upgrade is part of this feature's verification.

Provider-change command fixtures cover mandatory opt-in and explicit labels, source/destination provider mismatches, project/environment/host/path mismatches, label replacement/clearing, preserved holds and budgets, every durable interruption boundary, stale-source rejection and read-only BB queries only. These native fixtures are separate from live acceptance.

## Retire an obsolete loop after a manual move

A saved retirement marker also refuses transfer apply/recovery before BB queries or state/configuration replacement, including damaged metadata with a valid pending provider-change intent. Stop retains its existing separate path.

A transfer keeps one loop and its state directory. Creating a successor thread
with a separate loop does not transfer that state: both loops otherwise remain
independently resumable. After explicitly identifying the successor, retire the
obsolete source loop with:

```sh
keepgoing transfer supersede -c obsolete-loop.yaml \
  --from thr_example_source --successor-thread thr_example_successor
keepgoing status -c obsolete-loop.yaml
```

This is an operator declaration, not automatic migration detection. It supports
a single BB primary without fallbacks, checks the expected source and existing
ownership, and takes the check and control locks. It records `supersededBy` in
one atomic source control update. No BB query or action runs; the successor
reference does not prove that a successor loop exists, is registered, has the
right task or is running. No authority passes to the successor.

The source becomes **Superseded** in status and the panel; the panel omits
Resume. Resume, enable, takeover, startup and same-loop transfer refuse the
marker, including from a terminal. Checks send nothing and make no probes or
ordinary observations. Stop remains available, including `stop --lanes` under
its existing explicit rules. Superseding does not cancel a running agent turn,
stop a daemon, modify a scheduler, or stop, move or recreate healthy lanes.
A check already in progress finishes before the declaration takes its lock.
Request a stop explicitly if work must be cancelled.

Every existing hold, open question, note, goal revision, task, budget and target
binding is retained. No hold is cleared because it is old, and no transcript
is read. A resolved recording question is not authorization to spend, record,
publish or lift an unrelated stop. Before activating the successor, explicitly
review its configured task and current goal, resolve only authorized holds,
inventory predecessor lanes and worktrees, and verify its registration and
scheduler. This command does none of that reconciliation.

There is no resume or unsupersede operation. Repeated declarations refuse rather
than replacing the recorded reference. If the result is uncertain, inspect
status/control before retrying. A diagnostic-history failure after the control
save reports failure with the saved declaration intact. Repair damaged control
records using the existing private-backup procedure with all controllers stopped;
do not delete the marker to resume obsolete work. A mistaken retirement requires
an explicitly reviewed fresh loop or operator recovery, not automatic rollback.

All invokers must run a build that understands supersession. Older binaries
ignore the marker and may overwrite it: mixed-version supervision and downgrades
are unsupported. This source change does not replace installed binaries or the
BB plugin. macOS fixture execution is separate from live provider acceptance,
installed-service lifecycle and native Linux/Windows verification.

Remaining acceptance gaps include atomic reconciliation across separate loops,
explicit task/goal/hold reconciliation, lane assignment mapping, dormant-work
surfacing and successor registration/attachment. Supersession alone does not
complete a migration and establishes no duplicate-execution guarantee before
its source declaration commits.
