# Release verification

Naming update (2026-12-03): **Grok Build (formerly Cursor)** is the current product
name. The `cursor` adapter/CLI identifiers and dated evidence below retain their
original spelling; see the [naming and compatibility boundary](cursor.md).


Release preparation and live compatibility are separate evidence. A successful fixture run does not certify a provider login, paid turn, installed service, or a five-minute onboarding experience.

## v0.6.0 release and package evidence

[v0.6.0](https://github.com/looptender/looptender/releases/tag/v0.6.0) tags `2592a2ef45c7ab38c1e34d792ebc6a6950bb8679`, the merge of [#1587](https://github.com/looptender/looptender/pull/1587), and includes **BB plugin v0.7.0** and **macOS menu app 0.4.0** source. It was published on 2026-12-27 at 16:40:18Z, with six archives, `checksums.txt` and three signing files.

**The tagged commit's checks.** Merge-queue [Checks run 52132218450](https://github.com/looptender/looptender/actions/runs/52132218450) ran on that exact commit, and every job that ran passed:

| Platform | Jobs |
| --- | --- |
| Linux (`ubuntu-24.04`) | Race partitions 0, 1 and 2, Other checks, BB plugin typecheck, Rollback to the previous release (then v0.5.0) |
| macOS (`macos-26`, arm64) | Other checks |
| Windows (`windows-2022`) | The four Windows access diagnostics jobs: storage and controls; tasks and setup; adapters, accounts and runs; processes |

The two `Build and test` jobs only collect these results; both run on Linux, although one is named `macos-15`. The second and third macOS tries were skipped because the first passed.

**The release run.** The tag push started [Release run 52135510452](https://github.com/looptender/looptender/actions/runs/52135510452). Its three jobs succeeded:

- **Build and check** took 22 min 29 s of 50 minutes. The release notes and memory resource checks passed, `go test -timeout 30m ./...` took 14 min 49 s (`cmd/looptender` 713.9 s and `internal/scenario` 438.8 s, of 1,800 s each), `scripts/build-release.sh` built the archives, and the three smoke scripts passed on the Linux amd64 one, without `--include-cursor`.
- **Sign / sign** signed the files and waited until the token had expired.
- **Publish** checked the checksums and the signed release manifest again and created the release.

The published files were then checked on 2026-12-27 (UTC), on macOS 26.4 arm64.

**Downloaded assets.** All ten files were downloaded with `gh release download` into a new empty directory. The six archives matched `checksums.txt` via `shasum -a 256 -c checksums.txt`. `tar -tzvf` and `unzip -Z1` listed exactly the six [required files](#archive-contents-and-packaging-from-v060) in each, and `unzip -tq` reported no errors in either Windows ZIP. The five text files are the same in all six archives. Published archive SHA-256 values:

| Archive | SHA-256 |
| --- | --- |
| `keepgoing_0.6.0_darwin_amd64.tar.gz` | `aa78992557b66d3af26b323e280a87e75eaf78648cd49519e9d830c06322f3ea` |
| `keepgoing_0.6.0_darwin_arm64.tar.gz` | `0d9a699ec5e7475c6457ebb14dd9ca3f619e5a542365ccbffd7c769634f6f1b5` |
| `keepgoing_0.6.0_linux_amd64.tar.gz` | `f973429749a631ad73093fa53f6aeb37e1259e2e30d40b0f557c9730079b9728` |
| `keepgoing_0.6.0_linux_arm64.tar.gz` | `46554a9aabc135339fa8bb23ab4817d0e274ac0bead2c2421ebceadb6874cb26` |
| `keepgoing_0.6.0_windows_amd64.zip` | `f48b4db74669f35c141dd6afbf1b23050137a4fbdaba5dc4aff2930ab0f22bfa` |
| `keepgoing_0.6.0_windows_arm64.zip` | `22b3dabf28b38e8ac18eca8d007cc9ebff382f079b5c8b82fedbc3b233bfffbf` |

**The executables.** `go version -m` shows Go 1.27.5, module version `v0.6.0`, `CGO_ENABLED=0`, `vcs.revision` `2592a2ef` and `vcs.modified=false` in all six. Both macOS executables carry a minimum of macOS 13.0 (`LC_BUILD_VERSION`). The macOS arm64 executable has SHA-256 `b65e3e141d4cb66fbdae4783d41fa3274af86a7f3fc5f2ffe9e64a439f7e7689`. It reported `v0.6.0`, and its `__adopt-build --probe` `{"protocol":1,"stateFormat":12,"version":"v0.6.0","configArg":true}`.

**Signing record.** Traceweave's `verify_repo_signature.py` at `3e5140be`, a commit on that repository's `main`, exited 0 for `checksums.txt` and all six archives, following [the documented steps](release-signing.md#verifying-a-release) with a fresh clone of this repository. It printed `ciIdentity: verified`, `expected: ... met` and `signed commit on main: yes`, and named `release.yml` at `refs/tags/v0.6.0`, the tagged commit and run 52135510452, attempt 1.
- **Issuer keys.** The policy used the key snapshot Traceweave took on 2026-12-07, so the verifier says the key was used after its last observation. GitHub's published key set, read on 2026-12-27, has the same four keys.
- **Controls.** With one byte added to `checksums.txt` it exited 1 (`subject-mismatch`), and with another signer commit expected it exited 1 (`expected: not met`).

**Smoke scripts.** Against the downloaded macOS arm64 executable, one at a time, with the scripts from the tagged commit, stand-in agents and `HOME`, `XDG_*` and `TMPDIR` in an empty scratch directory that held no files afterwards:
- `scripts/smoke-release.py` passed all six setup variants, with zero provider commands;
- `scripts/smoke-memory-package.py --archives` passed all five packaged memory tests and verified all six release targets, with `resourceManifestSHA256` `b57c87d5f1ff09b588b13705f9218254a81171b4361e59a1e3ab2b38d197a952`, the value v0.5.0 had;
- `scripts/smoke-recovery.py --include-cursor` passed all five stand-in journeys (`bb`, `process`, `claude`, `codex`, `cursor`).

**Rollback check in CI.** It now runs the published Linux amd64 v0.6.0 ([what it pins](testing.md#damaged-control-freeze-fixtures-v040)). It [passed at `bf9ac16a`](https://github.com/looptender/looptender/actions/runs/52141246351/job/161231229692). As a control, a throwaway branch ran the same tests against v0.5.0, and [both failed](https://github.com/looptender/looptender/actions/runs/52142512554/job/161234518289): v0.5.0 words its refusal of the frozen control differently, refuses the lanes record and the catalog, and drops the skipped nudges.

**Homebrew.** [Tap PR #11](https://github.com/looptender/homebrew-tap/pull/11) merged on 2026-12-30T01:13:47Z (`5a35d712`). The formula on the tap's `main` names v0.6.0 and needs macOS 13 on macOS, and its four URLs and SHA-256 values match the table above. The pull request's six macOS arm64 package jobs (`fresh`, `alias`, `upgrade`, `upgrade-v03`, `upgrade-v05`, `legacy-upgrade`) passed on head `a0438436` in [run 52268043183](https://github.com/looptender/homebrew-tap/actions/runs/52268043183). They check package receipts and commands only, not an upgrade of saved state. No install from the merged tap was run for this record.

**Installed on one device.** The owner reinstalled the published v0.6.0 on one Mac on 2026-12-30. The installed executable has the SHA-256 of the published macOS arm64 one above. This is an install, not live acceptance: no upgrade of saved state, service or loop was checked for this record.

**Not run.** The upgrade from v0.5.0 and back with these published archives: it last ran on the [rehearsal archives](#v060-release-rehearsal) of `11950078`. The macOS amd64, Linux arm64 and Windows executables; Linux amd64 outside CI. The tagged BB plugin: on 2026-12-30, on one Mac, BB refused the Git install because the plugin was [already installed from a local path](../integrations/bb-plugin-keepgoing/README.md#install). An install from the merged Homebrew tap, Homebrew on Intel macOS and Linux, a service, and any live provider run. The live walkthroughs are tracked in [availability](availability.md) and [the roadmap](roadmap.md).

## v0.6.0 release rehearsal

**Rehearsed on 2026-12-24 (UTC), before the freeze. This is not a release record.** Nothing was tagged, published, signed or installed. The source is `main` at `c54fd6af`, which passed merge-queue [Checks run 51573127531](https://github.com/looptender/looptender/actions/runs/51573127531). The archives carry the version `v0.0.0-rehearsal.c54fd6afa79c`. All loops were fictional, the agents were stand-ins, and every home was a scratch directory. The [plan](releases/v0.6.0-plan.md#6-tag-time-steps) repeats these steps on the final candidate.

**The workflow's test run.** The job [Build and check, as release.yml](https://github.com/looptender/looptender/actions/runs/51587797565/job/159445410617) ran on `ubuntu-24.04` from a throwaway branch. It checked out `c54fd6af` and ran the build job's steps with the limits `release.yml` had at the time and no Go cache. Every step passed.

| Part | Time | Limit | Margin |
| --- | --- | --- | --- |
| Whole job | 27 min 18 s | 35 min | 7 min 42 s |
| `go test -timeout 20m ./...` | 18 min 54 s | none of its own | |
| `cmd/looptender`, the slowest package | 902.4 s | 1,200 s | 297.6 s |
| `internal/scenario` | 530.5 s | 1,200 s | 669.5 s |
| `internal/supervise` | 255.6 s | 1,200 s | 944.4 s |
| `internal/adapter/runner` | 94.5 s | 1,200 s | 1,105.5 s |
| `internal/adapter/conformance` | 85.2 s | 1,200 s | 1,114.8 s |
| `build-release.sh` | 6 min 53 s | none of its own | |

This is one run. The [last v0.5.0 rehearsal](#v050-release-preparation) took 22 min 18 s, with `cmd/looptender` at 625.5 s, and that package varied by about 100 s between runs. The limits in `release.yml` are therefore raised to 30 minutes a package and 50 a job. The rehearsal did not run with the new limits.

**Archives.** `scripts/build-release.sh` with Go 1.27.5 built all six on macOS arm64.
- The memory resource and third-party notice checks passed, all six checksums matched, each archive held exactly the six [required files](#archive-contents-and-packaging-from-v060), and both Windows ZIPs passed their integrity check.
- The macOS arm64 executable has SHA-256 `0d81a882…3ab51`. The macOS and Linux executables built on a Linux runner from the same commit were byte-identical to the local ones.
- Both macOS executables carry a minimum of macOS 13.0 (`LC_BUILD_VERSION`), as the [draft notes](releases/v0.6.0.md#upgrading-from-v050) say.
- On macOS arm64, `smoke-release.py` passed all six setups, `smoke-memory-package.py --archives` passed 5 tests and verified all six targets, and `smoke-recovery.py --include-cursor` passed all five journeys. The scratch homes held no files afterwards. The CI job ran the same three scripts on Linux amd64, without `--include-cursor`, and they passed.

**State format 12, incident journal schema 15.** The format comes from the archive executable's own `__adopt-build --probe`, and the schema from the journals of five loops after that executable had checked them.

**Upgrade from the published v0.5.0 and back, with the archives' executables.** 107 checks passed and none failed on macOS arm64, and the same on Linux amd64 in [CI](https://github.com/looptender/looptender/actions/runs/51587797565/job/159445410257), which built its archive from the same commit. `upgrade-proof.sh` used to build its own executable; it now takes one as a second argument. As a control, giving it v0.5.0 as the new build failed at the refused shutdown and at the adoption, with exit 1.

**Repeated on a later `main`.** `da0cf3be` includes [#1443](https://github.com/looptender/looptender/pull/1443), which updates Tailscale. On macOS arm64 only, the archive build and its checks, the macOS 13.0 minimum, the three smoke scripts and the upgrade proof (107 checks) passed again. The workflow's test run was not repeated there.

**Also tried.** `scripts/changelog-release.sh 0.6.0` moved all 296 fragments of `c54fd6af` into one section, in a scratch clone. The pinned Traceweave commit is reachable.

**Found.** The relative links in the release notes will not work on the release page. On the published v0.5.0 page, the changelog link and the link to v0.4.0's notes return 404. The plan now has a step for it.

The rollback check in CI could also fail on a busy runner. In [one run](https://github.com/looptender/looptender/actions/runs/51603697054/job/159498646403) the load was 8.3 on 4 cores, so v0.5.0 deferred the wake the test expected. The check and the upgrade proof now turn load admission off in their scratch homes. The proof was then repeated on macOS arm64 with a build of the checkout: 107 checks passed.

**Repeated on the release files, 2026-12-25 (UTC).** The source is `bccdb999`, the last v0.6.0 pull request ([#1540](https://github.com/looptender/looptender/pull/1540)) with everything on `main` up to [#1548](https://github.com/looptender/looptender/pull/1548). Its files are the same as after merging `main` at `8a458507`. Only this record and the plan changed after it. The archives carry the version `v0.0.0-rehearsal.bccdb999c6db`. Nothing was tagged, published, signed or installed.

- **The workflow's test run**, with the limits `release.yml` has now: [every step passed](https://github.com/looptender/looptender/actions/runs/51735896685/job/159935371766) in 17 min 59 s of 50 minutes. `go test ./...` took 14 min 45 s, with `cmd/looptender` at 722.2 s and `internal/scenario` at 446.2 s, of 1,800 s each.
- **Archives**, built on macOS arm64 with Go 1.27.5: all six checksums matched, each archive held six files, both Windows ZIPs passed their integrity check, and both macOS executables need macOS 13.0. The macOS arm64 executable has SHA-256 `8ad3fbaa…7dc5e8`. The macOS and Linux executables built on a Linux runner were byte-identical to the local ones.
- **Smoke scripts** on macOS arm64: `smoke-release.py`, `smoke-memory-package.py --archives` and `smoke-recovery.py --include-cursor` passed. The CI job passed the same three on Linux amd64, without `--include-cursor`.
- **Upgrade from the published v0.5.0 and back**, with the archives' executables: 107 checks passed and none failed on macOS arm64, and the same on [Linux amd64](https://github.com/looptender/looptender/actions/runs/51735896685/job/159935372196). State format 12 and incident journal schema 15.
- **One failed try, caused by where it ran.** On macOS, a first proof under `/private/tmp` failed 4 of its 107 checks. All four follow from one refusal: a daemon does not adopt a build when other users can write to a directory of its launch path. From a private folder, the same executable passed all 107. Run the proof from a folder only you can write to.

**Repeated once more, 2026-12-25 (UTC), on `dcadc5d6`.** This is #1540 with everything on `main` up to `9368d2db`. Only this record, the plan and the pull request's description changed after it. The archives carry the version `v0.0.0-rehearsal.dcadc5d6d088`. Nothing was tagged, published, signed or installed.

- **The workflow's test run:** the [second try passed](https://github.com/looptender/looptender/actions/runs/51826387671/job/160233805800) in 22 min 1 s of 50 minutes, with `cmd/looptender` at 878.4 s and `internal/scenario` at 525.0 s. The first try failed in one test, `TestCortexNoteAppendWithoutTheLockLosesAppends`. It is a control that expects two writers without the lock to lose an update, and that time none was lost. The test depends on timing, the change under test does not touch it. [#1569](https://github.com/looptender/looptender/pull/1569) has since made the two writers overlap in every round.
- **Archives:** the job uploaded all six and `checksums.txt` as the artifact `rehearsal-release-files`. The macOS arm64 archive is `keepgoing_0.0.0-rehearsal.dcadc5d6d088_darwin_arm64.tar.gz`, SHA-256 `a492d97c…6c3193`. All six checksums matched, each archive held six files, both Windows ZIPs passed their integrity check, and the macOS arm64 executable needs macOS 13.0.
- **On macOS arm64, with that downloaded executable:** the three smoke scripts passed, and the upgrade from the published v0.5.0 and back passed 107 of 107 checks. State format 12 and incident journal schema 15. A build of the same commit made on the Mac passed the same checks. The two executables differ only in the module version Go records, because the workflow checks out without tags, as `release.yml` does.
- **On Linux amd64:** the three smoke scripts passed in the job, and the [upgrade proof](https://github.com/looptender/looptender/actions/runs/51826387671/job/160224843985) passed 107 of 107.

**Repeated on the last files, 2026-12-26 (UTC), on `11950078`.** This is #1540 with everything on `main` up to `b3c58ddd`. Since `dcadc5d6`, only documentation, changelog entries and one test file changed. Only this record, the plan and the pull request's description changed after it. The archives carry the version `v0.0.0-rehearsal.11950078fe82`. Nothing was tagged, published, signed or installed.

- **The workflow's test run:** [every step passed](https://github.com/looptender/looptender/actions/runs/51894195127/job/160442392724) on the first try, in 23 min 49 s of 50 minutes, with `cmd/looptender` at 920.5 s and `internal/scenario` at 595.9 s, of 1,800 s each.
- **Archives:** the job uploaded all six and `checksums.txt` as the artifact `rehearsal-release-files`. The macOS arm64 archive is `keepgoing_0.0.0-rehearsal.11950078fe82_darwin_arm64.tar.gz`, SHA-256 `f9d95b9f…176cd9`. All six checksums matched, each archive held six files, both Windows ZIPs passed their integrity check, and the macOS arm64 executable needs macOS 13.0.
- **On macOS arm64, with that downloaded executable:** the three smoke scripts passed, and the upgrade from the published v0.5.0 and back passed 107 of 107 checks. State format 12 and incident journal schema 15.
- **On Linux amd64:** the three smoke scripts passed in the job, and the [upgrade proof](https://github.com/looptender/looptender/actions/runs/51894195127/job/160442392497) passed 107 of 107.

**Not run.** Signing and publishing, a tag push, the macOS amd64, Linux arm64 and Windows executables, any install, a service, and every live or person's step.

## v0.5.0 to main: upgrade and rollback

**Fixture-level, run on macOS arm64 and Linux amd64.** Run on 2026-12-24 (UTC) with stand-in `bb`, `claude` and `codex`, fictional loops, and `HOME`, the XDG directories and `TMPDIR` in a scratch directory. This is not a release record: nothing was installed on a real device, tagged or published, and no provider, BB or real configuration directory was used.

**Builds.** Old: the published v0.5.0 archives, checked against the release's `checksums.txt` and against the SHA-256 values pinned in `generate.sh`. The executable reported `v0.5.0` and `__adopt-build --probe` state format 11. New: `go build` of `26e63161`, a commit of this change on `main` at `080b6d95`, state format 12. The Linux run built `79c23b15`, which adds only the throwaway workflow. The incident journal schema is 15 in both.

| Platform | Archive | Result |
| --- | --- | --- |
| macOS arm64, run locally | `keepgoing_0.5.0_darwin_arm64.tar.gz` (`8731ef6b…`) | 107 checks passed, none failed, in two runs |
| Linux amd64, on a GitHub `ubuntu-24.04` runner | `keepgoing_0.5.0_linux_amd64.tar.gz` (`959c1618…`) | 107 checks passed, none failed, twice in one [job](https://github.com/looptender/looptender/actions/runs/51483900909/job/159102918579) |

**How to repeat it.** `internal/scenario/testdata/released/v0.5.0/generate.sh <empty-directory>`, then `upgrade-proof.sh <same-directory>`, which writes `report.txt` there. Repeat both on the release candidate.

**State made by v0.5.0.** Seven loops: the five kinds used [for v0.4.0](#v050-candidate-upgrade-from-v040-and-rollback), a BB loop with a working session that is later given a queued message, and a headless Claude Code loop, paused, with one finished Looptender lane. Also an accounts catalog at schema 3. `lanes enable` is a person's step and is refused from an agent's session, so the script writes that loop's enabled, empty version 1 lanes record itself; v0.5.0 spawned and settled the lane.

**Stop with the build that is running, then install.** v0.5.0's `daemon-shutdown` ended its own daemon, the directories were copied, and the new build was installed. Its daemon started on that state, ran a check, sent nothing, and was shut down by its own command.

**Installing first.** The two builds refuse each other's `daemon-shutdown`, with no edit to the configuration:
- The new build's command exited 1 (`shutdown refused: busy check or changed invocation, sources, controls or owner`) five times running, and the v0.5.0 daemon kept running. The message does not name the cause. With [#1491](https://github.com/looptender/looptender/pull/1491) at `3af5d125` merged in, it is refused the same way, and the message says to use the running build's own command; all 107 checks passed on that merge too, on macOS arm64.
- A daemon started from the install's `current` link then moved to the new build after its next check. From then on the new build's command ends it, and v0.5.0's is refused. **A copy taken after that move is not a way back to v0.5.0**: the new build has already written to the state.
- So stop and copy with v0.5.0 before installing. If the new build is already installed, run the v0.5.0 executable's own `daemon-shutdown` while its daemon has not moved, or end the daemon through the terminal or service that runs it.

**Upgrade of a running daemon.**
- A running v0.5.0 daemon adopted the new build in place, as the same process, and refused to move back.
- `validate`, `status`, `timeline` and `doctor` exited 0 on every loop. Every hold and note, the goal revisions and the completion record were kept, and nothing was sent because of the upgrade.
- The version 1 lanes record and the schema 3 catalog stayed byte for byte as v0.5.0 left them.

**What v0.5.0 does with newer state, without the copy.** On every loop `status`, `validate` and `timeline` exited 0.

| The new build wrote | v0.5.0 then |
| --- | --- |
| A skipped stall nudge in `state.json` (`queueDeferrals`), which its own next check kept | Its check exited 0, dropped the field, and sent a nudge although a message was still queued |
| `lanes.json` at version 2, from the first new Claude Code lane | `lanes list` exited 1. After `resume`, a check exited 0 with `child status unverified` and did not wake the loop. The record was not changed |
| The accounts catalog at schema 4 (a marked default login) | `accounts list` exited 1 with `catalog unavailable`; the file was not changed. After `accounts default-login --clear` on the new build it was at schema 3 and v0.5.0 listed it. The script wrote the mark into the file, because only Studio sets it |
| The accounts catalog at schema 5 (a metered account) | The same refusal. After the account was set back to subscription, v0.5.0 listed the catalog |

**The way back works.** After `daemon-shutdown`, every state directory and the `accounts` directory were restored from the copy. v0.5.0 then read all seven loops with their holds unchanged, listed the lanes and the accounts, sent nothing on a held loop, and its daemon ran checks. The lane loop, resumed as before, was now woken.

**In CI.** Until v0.6.0 was published, [Checks](testing.md#damaged-control-freeze-fixtures-v040) ran the published Linux amd64 v0.5.0 against a frozen control, a version 2 lanes record, both catalog schemas and the skipped-nudge fields on every pull request that runs the checks. It now runs v0.6.0, which reads that state. The control for the v0.5.0 test was a [run on a throwaway branch](https://github.com/looptender/looptender/actions/runs/51474154718/job/159070511102) with this build in place of v0.5.0: it reads the newer state, and the job failed as it must.

**Not tested.** Windows; Linux arm64 and Intel macOS; a daemon run by launchd or systemd; a live loop, provider or BB; lane Git, whose record is version 3; a lane still running at the upgrade; Studio, Cortex, schedules and the router; the release candidate's own archives.

<a id="release-signing-records-from-the-next-release"></a>

## Release signing records from v0.6.0

Releases from v0.6.0 carry a Traceweave signing record ([what it shows and how to verify it](release-signing.md)). Before any release relied on it, trial tags ran `release.yml` on 2026-12-13, with tests, smoke checks and publishing skipped as trial tags do. The second pair ran the workflow as merged, with the release manifest check in Publish.

- **Passing case.** Tag `release-signing-trial-2` at `814fec66`, [Release run 49114331184](https://github.com/looptender/looptender/actions/runs/49114331184): Build and check, Sign / sign and Publish all succeeded, Publish's manifest check listed all seven files as signed, and no release was created. Traceweave's `verify_repo_signature.py` at `3e5140be`, run offline against the record, the seven files, a fresh clone and a policy for these trial tags, printed `ciIdentity: verified` and `expected: ... met`. With `origin/main` as the main ref it exits 1, because the trial commit is not on `main`; with the freshly fetched pull-request branch as the main ref it exits 0.
- **Failing control.** Tag `release-signing-trial-control-2` at `c681dc2f`, the same commit with a wrong `audience-prefix`, [Release run 49114335797](https://github.com/looptender/looptender/actions/runs/49114335797): Sign / sign refused (`audience-prefix must be traceweave-ci-v1:`) and Publish was skipped. The refusal came from the called workflow's input check, before the signer ran; it shows that a failed Sign stops Publish, not a refusal from inside the signer.
- **Manifest check controls.** `scripts/check-release-manifest-test.py` refuses a changed file, an extra unsigned file, a missing file, another tag, a malformed manifest and a directory entry. Against the first trial's real record (`release-signing-trial-1`, [run 49105893795](https://github.com/looptender/looptender/actions/runs/49105893795)) it exits 0, and with `checksums.txt` changed by one byte it exits 1. The verifier exits 1 for that changed file too (`subject-mismatch`), and for another expected signer workflow (`expected: not met`). The first pair of trial tags (`release-signing-trial-1`, `release-signing-trial-control-1`, [run 49105935783](https://github.com/looptender/looptender/actions/runs/49105935783)) ran the workflow before the manifest check was added, with the same results.

- **Last trial before v0.6.0, 2026-12-27.** Tag `release-signing-trial-3` at `88757c6c4`, [Release run 52115645234](https://github.com/looptender/looptender/actions/runs/52115645234): Build and check, Sign / sign and Publish all succeeded, Publish listed the six archives and `checksums.txt` as signed, and no release was created. Its record was not verified separately.
- **First published record.** v0.6.0 carries a record for a `v*` tag on a commit of `main`, and [it was verified](#v060-release-and-package-evidence) from the published files.

<a id="archive-contents-and-packaging-from-the-next-release"></a>

## Archive contents and packaging from v0.6.0

Every release archive is checked for three things:

- **Archive inventory.** Every archive holds exactly: the executable, `README.md`, `LICENSE` (Sustainable Use License 1.0), `LICENSING.md`, `LICENSES/Apache-2.0.txt` and `THIRD_PARTY_NOTICES`. Nothing else.
- **Third-party notices.** `THIRD_PARTY_NOTICES` reproduces the terms of the Go runtime and standard library and of every module linked into the executable. `scripts/build-release.sh` runs `scripts/third-party-notices.sh --check` first and stops when the file does not match the modules of the six release targets, so a module added without its notice cannot be released. Pull-request CI runs the same check. After adding or updating a module, run `scripts/third-party-notices.sh`, read the result and commit it.
- **Homebrew formula.** The tap is a separate repository. Its license field names the Sustainable Use License, and its install check confirms these files are present ([v0.2.0 evidence](#v020-release-and-package-evidence)).

## v0.5.0 release and package evidence

[v0.5.0](https://github.com/looptender/looptender/releases/tag/v0.5.0) tags `294eaddbca7969901c1dc512e758f2125b3523fd`, the merge of #1088 (2026-12-13T01:05:48Z), and includes **BB plugin v0.6.0** and **macOS menu app 0.3.0** source. That commit passed merge-queue [Checks run 49049254234](https://github.com/looptender/looptender/actions/runs/49049254234), every job. The [Build and publish job](https://github.com/looptender/looptender/actions/runs/49051074301/job/150880035216) passed on it (published 2026-12-13T01:46:10Z): embedded memory resource check, `go test -timeout 20m ./...`, `scripts/build-release.sh`, archive verification with the native Linux amd64 package smoke check, and publication. The release has the six archives and `checksums.txt`, and no signing record.

The published files were checked on 2026-12-24 (UTC), eleven days after publication, on macOS 26.4 arm64.

**Downloaded assets.** All six published archives, downloaded with `gh release download` into a new empty directory, matched `checksums.txt` via `shasum -a 256 -c checksums.txt`. `tar -tzvf` and `unzip -Z1` listed exactly the six required files in each (`keepgoing` / `keepgoing.exe`, `README.md`, `LICENSE`, `LICENSING.md`, `LICENSES/Apache-2.0.txt`, `THIRD_PARTY_NOTICES`), with no AppleDouble or stray files, and `unzip -tq` reported no errors in either Windows ZIP. Published archive SHA-256 values:

| Archive | SHA-256 |
| --- | --- |
| `keepgoing_0.5.0_darwin_amd64.tar.gz` | `d633f198b87ab1463c46297f1056f9ccaec63898d6551d92d618b369188d5af7` |
| `keepgoing_0.5.0_darwin_arm64.tar.gz` | `8731ef6ba3db3a1df44db0bbb001731ef3bb208550f63d329f47242c6a5ba881` |
| `keepgoing_0.5.0_linux_amd64.tar.gz` | `959c1618390b23043116f52dcebbe3790ff0e19ba511d422aaac6d3428f3ee5a` |
| `keepgoing_0.5.0_linux_arm64.tar.gz` | `15e8871fbb02369656462738f07e331579a159004a5f66ee37f1506787fef50c` |
| `keepgoing_0.5.0_windows_amd64.zip` | `911dbd401c44e7dbe92309d18be314f92ed6ff2d046598f6ae0a2eab666257cb` |
| `keepgoing_0.5.0_windows_arm64.zip` | `2aae3b8b2b5a37ce9f22dfb952819f6f79e2754fc2bf908f6013ed9bc6e2585b` |

The downloaded macOS arm64 executable has SHA-256 `7233a0c598f7155a788f6e0225938ca1fbf6242342422a864d9eec772e025cbb`. It reported `v0.5.0`, and its `__adopt-build --probe` `{"protocol":1,"stateFormat":11,"version":"v0.5.0","configArg":true}`. `go version -m` shows Go 1.26.11, `CGO_ENABLED=0`, `vcs.revision` `294eaddb` and `vcs.modified=false`. It is not the executable [built locally before the tag](#v050-release-preparation) (`6ea94119…cfd4cbc`); the two were not compared further.

Against the downloaded executable, with the scripts from the `v0.5.0` tag, stand-in agents, and `HOME`, `XDG_*` and `TMPDIR` in an empty scratch directory that held no files afterwards:
- `scripts/smoke-release.py` passed all six setup variants (`bb-prompt`, `bb-goal`, `claude-prompt`, `claude-goal`, `codex-prompt`, `codex-goal`), with zero provider commands;
- `scripts/smoke-recovery.py --include-cursor` passed all five stand-in journeys (`bb`, `process`, `claude`, `codex`, `cursor`);
- `scripts/smoke-memory-package.py --archives` passed all five packaged memory tests and verified all six release targets, with `resourceManifestSHA256` `b57c87d5f1ff09b588b13705f9218254a81171b4361e59a1e3ab2b38d197a952`, the value recorded before the tag.

**Homebrew.** [Tap PR #10](https://github.com/looptender/homebrew-tap/pull/10) merged on 2026-12-23T23:02:01Z. The formula on the tap's `main` names v0.5.0, and its four URLs and SHA-256 values match the table above. The pull request's five macOS arm64 package jobs (`fresh`, `alias`, `upgrade`, `upgrade-v03`, `legacy-upgrade`) passed on head `3c8985b6` in [run 50222451745](https://github.com/looptender/homebrew-tap/actions/runs/50222451745). No install from the merged tap was run for this record.

**Not run / remaining verification.** The tagged BB plugin installation; native execution of the Intel macOS, Linux (outside the release workflow's Linux amd64 smoke step) and Windows archives; Homebrew on Intel macOS and Linux; and the live provider and first-loop walkthroughs tracked in [availability](availability.md) and [the roadmap](roadmap.md).

## v0.5.0 release preparation

The pre-tag record for **v0.5.0**, **BB plugin v0.6.0** and **macOS menu app 0.3.0** (source only). The candidate is `main` at `d27d897aea59b006e466dc8e63bfdfbed535e8d2`, the merge of #1081, which passed merge-queue [Checks run 49007669847](https://github.com/looptender/looptender/actions/runs/49007669847). The tag goes on the merge commit of the tag-preparation pull request, which changes documentation only. Nothing below is a claim about the published release. All runs were on 2026-12-12 (UTC), with fictional loops and stand-in agents; no provider, BB or real configuration directory was used.

**Candidate install.** The candidate was installed on the maintainer's Mac as `v0.5.0-rc.1`: `CGO_ENABLED=0`, Go 1.27.3, `vcs.modified=false`, executable SHA-256 `4f068a24f734d986b97fda33a89af239c9b0550ceb2b6ee5027d4174e7413df0`. Every loop's state directory and the accounts directory were copied first, but while supervision ran, not with it stopped as [operations](operations.md#upgrading-and-rolling-back) asks. The device was already on state format 11, so this was 11 → 11: every running daemon adopted the build in place, every `control.json` and the accounts catalog stayed byte-identical, and `validate` passed on every registered loop.

**Person-only checks, reported by the owner on 2026-12-13** on the installed candidate: Studio opened from the menu app, and a loop paused and resumed in Studio. These are the owner's report, not observed by an agent. They do not say how the menu app was started or what the Overview showed. The other person-only checks in the [plan](releases/v0.5.0-plan.md#24-live-checks-only-a-person-can-do) were not reported.

**State format and incident journal schema.**
- The installed candidate's `__adopt-build --probe` reports `{"protocol":1,"stateFormat":11,"version":"v0.5.0-rc.1","configArg":true}`.
- The archive executable below reports `stateFormat` 11 too.
- The probe does not report the journal schema. A build of `d27d897a` appended records to the v0.4.0 fixtures' incident journals in the upgrade proof below, and each journal is at schema 15 afterwards, as before.

**Upgrade proof on the candidate commit, macOS arm64.** `generate.sh` into an empty directory, from the published v0.4.0 macOS arm64 archive (checksum matched), then `upgrade-proof.sh`, run from a clean worktree at `d27d897a`. `generate.sh` also rewrites the committed fixtures; they were restored before `upgrade-proof.sh` built the new executable, which reports `vcs.modified=false`.
- New build: `go build` of `d27d897a` with the default cgo setting, Go 1.27.3, label `main-d27d897aea59`, SHA-256 `d68da5c3…02aeec`, probe `stateFormat` 11. Old: `v0.4.0`, `97f8af7b…6660b`, probe `stateFormat` 8.
- **67 checks passed, none failed.** The running v0.4.0 daemon recorded `adopted` to the new build and refused to move back to v0.4.0. The rest matched the [first run](#v050-candidate-upgrade-from-v040-and-rollback): holds, notes, goals and completion kept, nothing sent because of the upgrade, the accounts catalog raised to schema 3 and refused by v0.4.0 until restored, and the documented rollback working.

**Upgrade proof on Linux amd64, in CI.** [Release rehearsal run 49019273131](https://github.com/looptender/looptender/actions/runs/49019273131), job [Upgrade proof from the published v0.4.0 Linux amd64 archive](https://github.com/looptender/looptender/actions/runs/49019273131/job/150776748625), on `ubuntu-24.04` with Go 1.26.11.
- **The commit is not the candidate.** It is a throwaway branch, `cb/v050-release-rehearsal`, at `a427f237`. That commit is `d27d897a` plus one workflow file, so the Go source is identical. The branch was never a pull request and was deleted afterwards.
- **What it changes.** The job downloads the published `keepgoing_0.4.0_linux_amd64.tar.gz` and checks it against v0.4.0's `checksums.txt`; its executable's SHA-256 is `ce7c7899…d637`. It runs Linux copies of the two scripts. The changes are the archive name and the two pinned SHA-256 values in `generate.sh`, and the accounts path in `upgrade-proof.sh`: `$HOME/.config` instead of `$HOME/Library/Application Support`.
- **67 checks passed, none failed.** These include: the daemon adopts the installed build; the same process supervises afterwards, running the new build (`lsof`); and it refuses to move back to v0.4.0.
- This is the first native Linux run of the daemon move. It was a CI runner, not an installed service.

**Release archives, built the release's way on macOS.** In a clean worktree at `d27d897a`, `GOTOOLCHAIN=go1.26.11 scripts/build-release.sh v0.5.0`. That is the Go version `release.yml` sets, `CGO_ENABLED=0`, and all six targets. Nothing was uploaded or published.
- **Checks before the build.** `scripts/generate-memory-resources.py --check` and `scripts/third-party-notices.sh --check` passed, both inside the script and when run on their own. This is the plan's notices check, for all six targets.
- **The archives.** `shasum -a 256 -c checksums.txt` reported OK for all six. `tar -tzf` and `unzip -Z1` listed exactly the executable, `README.md`, `LICENSE`, `LICENSING.md`, `LICENSES/Apache-2.0.txt` and `THIRD_PARTY_NOTICES` in each. `unzip -tq` found no errors in either Windows ZIP. Archive checksums change from build to build with file times, so they are not recorded.
- **The native macOS arm64 executable** (SHA-256 `6ea94119…cfd4cbc`) was run with `HOME` and `TMPDIR` in an empty scratch directory, which stayed empty:
  - `version`: `v0.5.0`.
  - `__adopt-build --probe`: `{"protocol":1,"stateFormat":11,"version":"v0.5.0","configArg":true}`.
  - `scripts/smoke-release.py` passed all six setups.
  - `scripts/smoke-memory-package.py --archives dist` passed 5 tests and verified all six targets, with `resourceManifestSHA256` `b57c87d5…a952`.
  - `scripts/smoke-recovery.py` passed `bb`, `process`, `claude` and `codex`.
- **The tag commit builds the same executable.** The tag-preparation pull request changes documentation only. A macOS arm64 executable built the release's way from its branch (`93ae0a10`, before the date is set) is byte-identical to the one above, SHA-256 `6ea94119…cfd4cbc`. The other archive files are unchanged by it; only file times differ.
- **What the cgo-free build leaves out.**
  - **The native process checks behind `legacy-retire`.** `internal/legacyretire/native_darwin.go` is still the only file with `import "C"`. In its place the archive builds `native_other.go`, which answers every native call with `ErrUnavailable`. `CGO_ENABLED=0 go test ./internal/legacyretire` passed on macOS with Go 1.26.11, and that runs the test asserting this.
  - **The presence helper.** This is not a cgo matter: `build-release.sh` sets no `main.presenceHelperCDHashes`. The installed candidate's executable contains the helper's pinned CDHash and the archive's does not, so on macOS the archive's executable answers "this build does not include the presence helper" and cannot ask for a grant. The notes say both.

**The release workflow's limits.** `release.yml` at `d27d897a` gives the job 20 minutes, and `go test ./...` runs with Go's default timeout of 10 minutes per package. Three rehearsals ran the job's steps on `ubuntu-24.04` without publishing, with Go 1.26.11 and no Go cache, as a tag push will have. A tag cannot read a branch's cache, and no workflow saves `setup-go`'s cache on `main`.
- [Run 49019273131](https://github.com/looptender/looptender/actions/runs/49019273131/job/150776748783): passed in 18 min 4 s. `go test ./...` took 11 min 9 s, `cmd/looptender` 528 s, and `build-release.sh` 5 min 43 s.
- [Run 49021916389](https://github.com/looptender/looptender/actions/runs/49021916389/job/150785318322), same source: **failed**. `cmd/looptender` reached 600 s and `go test` stopped it (`panic: test timed out after 10m0s`, while a test 2 s old was running). The package is now longer than the default timeout on some runs.
- [Run 49023287759](https://github.com/looptender/looptender/actions/runs/49023287759/job/150789775100), with #1091's limits (`go test -timeout 20m`, job 35 minutes): passed in 22 min 18 s, with `cmd/looptender` at 625.5 s.
- A tag pushed with `d27d897a`'s `release.yml` can fail this way. #1091 merged as `9934e9a7`, after [merge-queue Checks run 49026916062](https://github.com/looptender/looptender/actions/runs/49026916062), and the tag-preparation pull request carries it. `9934e9a7` differs from `d27d897a` only in `.github/workflows/release.yml`, so the Go source and the archive executable are unchanged.

**CI on the candidate, per platform.** Merge-queue [Checks run 49007669847](https://github.com/looptender/looptender/actions/runs/49007669847) on `d27d897a`; every job passed.
- **Linux amd64:** [Race partition 0](https://github.com/looptender/looptender/actions/runs/49007669847/job/150739036924), [Race partition 1](https://github.com/looptender/looptender/actions/runs/49007669847/job/150739036892) and [Race partition 2](https://github.com/looptender/looptender/actions/runs/49007669847/job/150739036978) run the Go suite under the race detector, including `TestScenarioUpgradeFromV040`. [Other checks (ubuntu-24.04)](https://github.com/looptender/looptender/actions/runs/49007669847/job/150739036919) runs `go vet ./...` and named checks.
- **macOS arm64:** [Other checks (macos-26)](https://github.com/looptender/looptender/actions/runs/49007669847/job/150739036893) runs the platform packages under the race detector and the macOS-only checks.
- **Windows amd64:** the four Windows access diagnostics jobs, [storage and controls](https://github.com/looptender/looptender/actions/runs/49007669847/job/150739036909), [tasks and setup](https://github.com/looptender/looptender/actions/runs/49007669847/job/150739036865), [adapters, accounts and runs](https://github.com/looptender/looptender/actions/runs/49007669847/job/150739036866) and [processes](https://github.com/looptender/looptender/actions/runs/49007669847/job/150739036868), run `go vet ./cmd/looptender` and named Windows tests. They do not run the whole suite, and run no daemon move or rollback.
- **macOS amd64, Linux arm64 and Windows arm64:** no CI job. They were only cross-compiled, by `build-release.sh`. Since 2026-12-24 a [weekly run](testing.md#native-linux-arm-run) tests Linux arm64 natively on `main`; it did not test this release.
- The plan asks for this citation on the merge commit of the tag-preparation pull request. That commit does not exist yet; its merge-queue run is the one to cite.

**Not verified here.**
- The published archives. They are built by the tag's workflow and checked after publication ([record](#v050-release-and-package-evidence)).
- The archives' executables other than macOS arm64 (Linux amd64 is smoke-checked by the rehearsal and by the release workflow).
- A Linux or Windows install, and Windows adoption and rollback.
- The upgrade proof with an archive's executable.
- Every check the [plan](releases/v0.5.0-plan.md#24-live-checks-only-a-person-can-do) leaves to a person.

## v0.5.0 candidate: upgrade from v0.4.0 and rollback

**Fixture-level, one platform run natively.** Run on 2026-12-12 on macOS arm64 against `main` at `c75dfd06` (#1045). This is not a release record: nothing was installed on a real device, tagged or published, and no provider, BB or real configuration directory was used. Stand-in `bb`, `claude` and `codex` from the scenario suite answered every agent command, and `HOME`, the XDG directories and `TMPDIR` pointed into a scratch directory.

**Builds.** Old: the published `keepgoing_0.4.0_darwin_arm64.tar.gz`, downloaded with `gh release download` into a new empty directory outside the checkout. Its SHA-256 `82b07d69…a7` matched the release's `checksums.txt` and the value recorded below, and its executable (`97f8af7b…6660b`) reported `v0.4.0` and `__adopt-build --probe` `{"protocol":1,"stateFormat":8}`. New: `go build` of `c75dfd06`, labelled `main-c75dfd062cd3` (SHA-256 `30cce1f1…`), probe `{"protocol":1,"stateFormat":11}`. The incident journal schema is 15 in both.

**How to repeat it.** `internal/scenario/testdata/released/v0.4.0/generate.sh <empty-dir>` downloads and checks the archive against the pinned archive and executable SHA-256, and has v0.4.0 create the state. `upgrade-proof.sh <same-dir>` does the rest and writes `report.txt`. The committed fixtures from the first script are what `TestScenarioUpgradeFromV040` runs with no network ([testing](testing.md#scenario-suite-t2)). Pull-request CI runs it on Linux, in the Ubuntu race partition whose share of the scenario package holds it. CI's macOS jobs run only the platform packages, so on macOS it was run locally.

**The accounts catalog, added after the first run.** `upgrade-proof.sh` also copies the per-user `accounts` directory with the state directories. After the upgrade, the new build lists the v0.4.0 catalog without changing its schema, then adds a Grok Build account with its own login folder, which raises the catalog to schema 3. Without the restore, v0.4.0's `accounts list` exits 1 with `catalog unavailable` and leaves the file unchanged. After the `accounts` directory is restored, `accounts list` works again. Against `main` at `0a9bae61`, 67 checks passed and none failed. In a run where the add was refused, the catalog stayed at schema 1, and the add, schema and v0.4.0 refusal checks all failed.

**State made by v0.4.0.** Five loops: a BB loop held for a person after one re-prompt, with a BB fallback on another provider, probe health and a goal at revision 2; a paused BB loop; a completed BB loop whose completion names goal revision 1; a BB loop with a working session and no hold; and a headless Claude Code loop stopped by a person, with its turn files. `limits.max_sends` is set on all five. Also an accounts catalog with two entries, five registry entries and the session claims. In all, 6 sends to the stand-ins.

**Upgrade: 62 checks passed, none failed.**
- A v0.4.0 daemon was started for the working loop from an install layout: `bin/looptender` → `current/looptender`, with `current` → `builds/v0.4.0`. Its first check sent one wake. That was before any upgrade: the session had been working since the fixture's clock, 11 days earlier. The daemon was then stopped with `daemon-shutdown`, every state directory was copied, and the daemon was started again, as [upgrading and rolling back](operations.md#upgrading-and-rolling-back) says.
- `current` moved to `builds/main`. After its next check the daemon recorded `adopted` from `v0.4.0` (`97f8af7b…`) to `main-c75dfd062cd3` (`30cce1f1…`). `lsof` showed the same process ID executing `builds/main/looptender`, and the next check ran on the new build.
- On the new build, every loop passed `validate`, `status` and `timeline` with exit 0. `doctor` exited 0 on all five. Its warnings are all explained:
  - `supervisor.version`: the last check used another build label, as it must right after an upgrade.
  - `wake_policy`: prompts written at policy version 9 are sent with this build's version 14. The prompts name the old binary's own path because the fixture ran `init` with it directly; an install's link would name the same program.
  - `heartbeat`: the fixture's checks are 11 days old.
  - `routes.single`: the loops were set up with one route.
  - `agent.primary.login`: unavailable, because the login check is not answered by the stand-in.
- A check on each held loop exited 0. Each `control.json` was byte-identical (all holds and notes kept), the goal kept revisions 1 and 2, the completion still named revision 1, and the journals stayed at schema 15 with their earlier records.
- **Nothing was sent because of the upgrade**: 7 sends before `current` moved, 7 after the adoption, the checks and every command above.
- The new build's first writes added one state-format field (`childHashesKeyed`, in the working loop's `state.json`) and files outside the state format that v0.4.0 ignores (`bb-program.json`, `bb-concurrency.json`, `git-unread.json`, `lanes.key`, `send-window.json`, `build-adoption.json`).
- With `current` moved back to `builds/v0.4.0` under the running new build, the daemon refused it (`the installed build is older than this loop's state format; going back needs the documented stop, restore and start`) and carried on.

**Rollback.**
- **The supported way back: restore the backup.** After `daemon-shutdown`, restoring every state directory from the copy and moving `current` back gave this: v0.4.0's `status` and `timeline` exited 0 on all five; `control.json` matched the backup; a check on each held loop exited 0 and sent nothing; and a v0.4.0 daemon started from `current` ran checks, with 0 sends.
- **What a rollback does not undo.** Anything the new build did after the backup is lost: checks, journal records, and sends made and counted. The state-directory files the new build created outside the state format, listed above, stay in place, unread by v0.4.0. Per-user files are not all like that: see the accounts catalog below. Studio, Cortex, router-set and usage-reserve files were not exercised.
- **v0.4.0 without the backup does not fail closed.** On the directories the new build had written, `status`, `validate`, `timeline`, `tick` and `pause` all exited 0, and its checks sent nothing in this run. Its first check of the working loop dropped `childHashesKeyed` from `state.json`, and it would drop the other fields added since format 8 the same way (listed in [operations](operations.md#upgrading-and-rolling-back)). That loses data quietly rather than refusing. It cannot be changed in a published binary, so the release notes must say it and point to the backup.
- **The one loop v0.4.0 refuses** is one whose `control.json` holds a tagged local claim (a JSON array). Tested with a crafted claim record, not a real enrolled claim: `status`, `tick`, `pause` and `resume` each exited 1 (`control.json could not be read …`, `cannot unmarshal array …`), nothing was sent and the file was left byte for byte.

**The accounts catalog does not roll back by itself.** This was run on 2026-12-12 against a build of `main` at `da168464`, before #1058, with the catalog v0.4.0 had made in the fixture work directory (schema 1, two fictional entries). An extra fictional loop named a catalog account. No real login or catalog was read.
- **Ordinary actions on the new build kept schema 1:** `accounts list`, `accounts check`, `accounts use` and `accounts order`, and `status`, `tick` and `doctor` of the loop that names an account. `check` rewrote the file with its new observation.
- **The Grok Build entry raised it.** `accounts add --provider cursor --selection explicit_directory` (a Grok Build login folder) raised it to schema 3. `accounts remove` of that entry left it at 3: the code keeps a catalog at 3 once it has been loaded at 3. The same entry is written by `accounts connect`, Studio's and the panel's account flows, which all save through the same update (from the code).
- **v0.4.0 on the schema-3 catalog:**
  - `accounts list`, `check`, `order` and `add` exited 1 (`accounts: catalog unavailable`);
  - `init --account` and `fallbacks add --account --dry-run` exited 2 (`the accounts catalog could not be read`);
  - `doctor` on the loop warned `accounts.catalog` ("Supervision is not affected");
  - `validate`, `status`, `tick` and `doctor` of that loop exited 0;
  - the catalog was left byte for byte.
- **From v0.4.0's code, not run:** the panel's Accounts view shows the catalog as unavailable with no cards (`dock.go`), and `router run` with an accounts directory exits 1 (`router: cannot load accounts catalog`).
- **Other files in the accounts directory.** v0.4.0 reads `logins.json`, the account order, the usage readings, `usage-refresh.json` and `usage-polling.json`; between v0.4.0 and `da168464` these have the same schema numbers and the same persisted fields. Four new quota-read reasons (`shell_route`, `partial_reading`, `account_type`, `api_key`) can be produced only by the Grok Build quota reader (`partial_reading`, `account_type`, `api_key`; `shell_route` is accepted but never written), which saves them in `grok-build-subscription-quota.json`, a file v0.4.0 does not read.
- **Not checked:** usage polling run for hours, and router start on the new build.
- **Restoring the copy works.** The catalog copied just before the Grok Build entry was added was put back, and v0.4.0's `accounts list` exited 0 and listed both entries.
- **Consequence:** the backup must include the `accounts` directory, and restoring it is the way back. The [v0.5.0 notes](releases/v0.5.0.md#going-back-to-v040) say so.

**Builds of `main` between v0.4.0 and now, from code.** The field list the state-format test fingerprints was computed with its own walk at v0.4.0 and at each merge that changed the format:

| Commit | PR | Format | Fields |
| --- | --- | --- | --- |
| v0.4.0 | | 8 | 645 |
| `322fe2a0` | #765 | 9 | 655 |
| `5e65a629` | #788 | 10 | 658 |
| `9ce2ec69` | #807 | 10 | 665 |
| `d295d899` | #799 | 10 | 667 |
| `5d54da19` | #805 | 10 | 668 |
| `6bdef557` | #960 | 11 | 670 |
| `4fd07668` | #957 | 11 | 679 |

`main` today has the same 679.

- **Every step only adds fields.** None is removed, renamed or retyped, so today's build reads a state directory from any of those builds. Adopting `main` from such a build therefore carries no more risk than adopting it from v0.4.0.
- **What differs is the reverse case.** Format 10 meant four field sets (merges on 2026-12-06 between 05:20Z and 07:01Z). Format 11 meant two: #960, merged at 2026-12-10T07:44Z, lacked #957's `control.json` fields until 10:33Z. A running daemon adopts a build of the same format number, so installing an earlier build of the same number over a later one is not refused, and that build then drops the fields it lacks at its next write. This is not a v0.5.0 path. Recommended line for the notes: upgrades are claimed from v0.4.0 only; builds of `main` from between the releases are not tested, and installing an older one over a newer one is not refused when they share a format number.

**Not tested.**
- Windows: a daemon there keeps its build by design, and rollback on Windows was not run.
- Linux natively: CI runs the fixture test there, but the daemon script was run on macOS only.
- The fixture test in CI on macOS: it ran there only locally.
- A service-managed daemon (launchd or systemd), and scheduler-run checks.
- A live loop, a real provider or BB.
- Upgrading from any intermediate `main` build: the analysis above is from code only.
- v0.3.0 or earlier straight to v0.5.0.
- A loop under a real enrolled local claim.
- The per-user files outside state directories.
- The candidate's own release archive: this used `go build` with the default cgo setting, while the archives are built with `CGO_ENABLED=0`.

## v0.4.0 release and package evidence

[v0.4.0](https://github.com/looptender/looptender/releases/tag/v0.4.0) tags `99e098fd7b7ce1d4d253c43cc20cb676bf211e8b`, the merge of #693 (2026-12-01T05:24:43Z), and includes **BB plugin v0.5.0** and **macOS menu app 0.2.0** source. The [Build and publish job](https://github.com/looptender/looptender/actions/runs/46590221782) passed on that commit (published 2026-12-01T06:33:42Z): embedded memory resource check, `go test ./...`, six archive builds via `scripts/build-release.sh`, checksum verification, native Linux amd64 package smoke checks (`smoke-release.py`, `smoke-memory-package.py`, `smoke-recovery.py`), and publication.

**Downloaded assets.** All six published archives matched `checksums.txt` via `shasum -a 256 -c checksums.txt`; `tar -ztf` and `unzip -Z1` confirmed each held exactly the six required files (`keepgoing` / `keepgoing.exe`, `README.md`, `LICENSE`, `LICENSING.md`, `LICENSES/Apache-2.0.txt`, `THIRD_PARTY_NOTICES`) with no AppleDouble or stray files, and `unzip -tq` reported zero errors on both Windows ZIPs. Published archive SHA-256 values:

| Archive | SHA-256 |
| --- | --- |
| `keepgoing_0.4.0_darwin_amd64.tar.gz` | `f9d7c89dc5e30fde304a6cb33b94113a04b4e187c3b1ed3f2950c5a5fe614b50` |
| `keepgoing_0.4.0_darwin_arm64.tar.gz` | `82b07d69f8997a01e28211f2f072397a4a636b42c89b95861a859dc11bf7d4a7` |
| `keepgoing_0.4.0_linux_amd64.tar.gz` | `65303161fceda03ba7e32287c538c35e650c334c9bd10f3fdf2f12deb5674bf7` |
| `keepgoing_0.4.0_linux_arm64.tar.gz` | `552b0e7583097d60428cbb67d416c96e7fadd5c914c196744442852b6cfac42e` |
| `keepgoing_0.4.0_windows_amd64.zip` | `d4fd30810444a57da8ef4e23f91a24b540a3bd8839f69a473533cd41a38bbced` |
| `keepgoing_0.4.0_windows_arm64.zip` | `0f14ed78970805a9b44ce6038bb44c3c32675b545f41ae03dc191c63386cbf51` |

The downloaded macOS arm64 executable reported `v0.4.0` (SHA-256 `97f8af7b26d1d44c7dcf97a4751d9e3301e852dbe46d04e5331ce7edb9f6660b`). Against that executable, with `HOME` and `XDG_*` pointed at an isolated empty temporary directory (which remained empty afterwards) and zero provider invocations:
- `scripts/smoke-release.py` passed all six setup variants (`bb-prompt`, `bb-goal`, `claude-prompt`, `claude-goal`, `codex-prompt`, `codex-goal`);
- `scripts/smoke-recovery.py --include-cursor` passed all five stand-in journeys (`bb`, `process`, `claude`, `codex`, `cursor`);
- `scripts/smoke-memory-package.py --archives` passed all five packaged memory tests and verified all six release targets (`darwin_amd64`, `darwin_arm64`, `linux_amd64`, `linux_arm64`, `windows_amd64`, `windows_arm64`) with `resourceManifestSHA256` `eb1bd72da6e3bd4e6f0bbedb418040149fe8c84a7fb031e5a331fe493b4daeea`.

**Homebrew.** A formula update branch in `looptender/homebrew-tap` (`cb/v0.4.0`, updating the v0.4.0 URLs and SHA-256 checksums) is committed locally and pending PR/merge; until it merges, `brew install looptender/tap/looptender` serves v0.3.0.

**Not run / remaining verification.** Tagged BB plugin installation check (`bb plugin install git:https://github.com/looptender/looptender.git@v0.4.0 --plugin keepgoing`) pending owner run; Homebrew tap PR merge and CI macOS package checks pending; native execution of Intel macOS, Linux (outside the release workflow's Linux amd64 smoke step) and Windows archives; Linux and Intel macOS Homebrew installations; and live provider/first-loop walkthroughs tracked in [availability](availability.md) and [the roadmap](roadmap.md). Publication alone does not update installed supervisors or plugins.

## v0.4.0 release preparation

**v0.4.0** collects everything merged since v0.3.0 and prepares **BB plugin v0.5.0** and **macOS menu app 0.2.0** (source only) with the same tag. This is the pre-tag record. The tag goes on the merge commit of the preparation pull request, after a candidate built from that commit has been installed and tried on the maintainer's machine. Nothing below is a claim about the published release; published-asset evidence is added after publication, as for v0.3.0.

**Scope.** First preparation (#676) was branched from `origin/main` at `3e0765fb`. The tag was not pushed, and later fixes were folded in: a second preparation, branched from `origin/main` at `893b5288` (#690, the last change of the release set), adds the later changelog fragments under the same `0.4.0` heading (dated 2026-12-01), the notes for those changes and the upgrade notes for automatic usage reads, and returns the documents that said v0.4.0 was in preparation to reading as released on 1 December 2026. It compiles `changelog.d/` into [CHANGELOG.md](../CHANGELOG.md), sets the plugin, menu and bundled-component versions, writes [the release notes](releases/v0.4.0.md), and changes only the minimum "unreleased" wording needed for a truthful tag (README, install page, availability version guide, roadmap header and one stale line, plugin README pin). The full "unreleased" sweep, about 600 mentions, is a separate documentation change after publication. No roadmap box is checked.

**State format, known before any candidate.** A build from `main` reports build-adoption state format 8 and incident journal schema 15 (v0.3.0: 6 and 14), in source on this commit and in the maintainer's own read-only preflight on 2026-11-30 (`__adopt-build --probe` of a scratch build from the then-tip, #674, before #675; not reproduced here), and no merge on 2026-11-30 changed either value. Loops migrate one way, per loop, on the first write by the new build. The candidate's own probe is a placeholder below.

Preparation checks, run on this branch (head at the time of writing: the commit of this record's parent) on macOS arm64, before any candidate build or tag. They are checks of the branch, not of an installed candidate; a check not listed here was not run:
- **Versions.** `TestBundledComponentVersions` and the other version tests in `cmd/looptender` passed with `bundledPluginVersion` 0.5.0 and `bundledMenuVersion` 0.2.0 equal to the plugin's `package.json` and `integrations/macos/VERSION`. The plugin typecheck passed, and `npm test` ran 668 tests: 663 passed, 5 skipped, none failed.
- **Notices, formatting and resources.** `scripts/third-party-notices.sh --check`, `python3 -B scripts/generate-memory-resources.py --check` and `gofmt -l .` reported nothing to fix.
- **Contribution check.** `scripts/check-contributions.sh` passed on the branch (see the pull request for the command and range).

**Recorded from the preparation PR, final candidate and release runs:**
- Final candidate (candidate 5, `v0.4.0-rc.5`), built locally on the maintainer's Mac from `99e098fd7b7ce1d4d253c43cc20cb676bf211e8b` before tagging: binary SHA-256 `2638d1ba0fbbd4278e874342997920543e1fe5585e8d1155088d0cacf2767672` (`validate` passed on 25 registered loop configurations). A pre-tag rehearsal of `scripts/build-release.sh v0.4.0` from `99e098fd` built all six archives with matching `checksums.txt`, the unpacked macOS arm64 executable reported `v0.4.0`, and `scripts/smoke-release.py` passed. (`scripts/smoke-recovery.py --include-cursor` and `scripts/smoke-memory-package.py` were not recorded on that local pre-tag export; all three ran against the downloaded published macOS arm64 executable recorded above.)
- Candidates built locally on the maintainer's Mac (macOS on Apple silicon), with the commit and the SHA-256 of the `looptender` binary:
  - candidate 1, `4974b9bc`: `4ed2ff5f84526984eb6f9db6e0d91dd848041ff228323eea6b0d32f16a34dac6`
  - candidate 2, `94482d18`: `99f8a788a31ccaeaba415b58ebb2ee5535723b16cd0490204f90cb7603b4fb6d`
  - candidate 3, `b410f05f`: `d11b36f583f4f1cb09f50f2f7c5d3b7a9c322149f15f8d6bf10b5877d3c6317b`
  - candidate 4, `aa662fe1`: `99c2d29646a1768f865bdd3d65e62269f2f8a9652901f86a9182006d724ca74e`
  - candidate 5, `99e098fd`: `2638d1ba0fbbd4278e874342997920543e1fe5585e8d1155088d0cacf2767672`
- What was and was not verified on them is in the [release notes](releases/v0.4.0.md#verified-and-not-verified). Candidates 2 to 4 predate #685 and #690 (candidate 4 has neither), so those two changes were checked by CI and review only.
- PR #693 CI runs on head `4b2f27d252d39a0aa3929988e913edd898d5338e` (base `893b5288b031165dd06a2d7429ac6e306087d02f`): [Checks run 46581098598](https://github.com/looptender/looptender/actions/runs/46581098598) (`Plan the run`, `Other checks (ubuntu-24.04)`, `Build and test (ubuntu-24.04)` and `Build and test (macos-15)` passed; BB plugin typecheck, Windows diagnostics and race partitions were skipped per plan) and [Contribution metadata run 46580826902](https://github.com/looptender/looptender/actions/runs/46580826902) (`Contribution metadata` passed). Release run: [Build and publish run 46590221782](https://github.com/looptender/looptender/actions/runs/46590221782) on tagged commit `99e098fd7b7ce1d4d253c43cc20cb676bf211e8b`.

**Not run (as of this preparation):**
- the full `go test ./...` suite locally (PR CI and the release workflow run it);
- `bb plugin build` bundle generation for plugin v0.5.0 and a live Git plugin install from the `v0.4.0` tag;
- native execution of the Linux, Windows and Intel macOS archives;
- downloaded-asset verification against the published release, and the Homebrew formula update and install check;
- the live walkthroughs tracked in [availability](availability.md) and [the roadmap](roadmap.md).

## v0.3.0 release and package evidence

[v0.3.0](https://github.com/looptender/looptender/releases/tag/v0.3.0) tags `0e76932e4cbc2f39a7e226894f42c0f12dc1700c`, the merge of #562, and includes BB plugin v0.4.0 source. The [Build and publish job](https://github.com/looptender/looptender/actions/runs/45677197987) passed on that commit: Go tests, six archive builds, archive verification, the native Linux amd64 package smoke check, and publication.

**Downloaded assets.** All six published archives matched `checksums.txt`; each held exactly the six required files, both Windows ZIPs passed `unzip -tq`, and the unpacked licence names looptender under Sustainable Use License 1.0. Published archive SHA-256 values:

| Archive | SHA-256 |
| --- | --- |
| `keepgoing_0.3.0_darwin_amd64.tar.gz` | `867b15d2a7628984b2faafbb8850e6f284ab2d6bebf2e5cbc462ad0ad5691d53` |
| `keepgoing_0.3.0_darwin_arm64.tar.gz` | `9755e8a66db19e87b14fa1c4eaed2ae33960cf62da93be888d9fa20bd0574cf4` |
| `keepgoing_0.3.0_linux_amd64.tar.gz` | `8787e5d32431f82679d51e090e5ac9e6b4597e5f61f44a5a0d760e03926eb7da` |
| `keepgoing_0.3.0_linux_arm64.tar.gz` | `5c04f84edf767e8e9cddbc6fd1a26d169df8745d18682ea1fe9570f1286b658b` |
| `keepgoing_0.3.0_windows_amd64.zip` | `a643e689b865b43b040f07707b4eac627f39858e222a0f8f3794c9ee4250827d` |
| `keepgoing_0.3.0_windows_arm64.zip` | `e6ebe9701c791ca886a6bdac8cf49525f84ee8f4cac122db16d6263a5b5e266b` |

The downloaded macOS arm64 executable reported `v0.3.0` (SHA-256 `8ff1d79d4636dbc5d96c3886268d37840d91c9b149f85ba82329059e07f9f2ca`). Against that executable, `scripts/smoke-release.py` passed all six setup variants with zero provider invocations, and `scripts/smoke-recovery.py --include-cursor` passed all five stand-in journeys. These published digests differ from the local candidate digests below.

**Homebrew.** [Tap PR #8](https://github.com/looptender/homebrew-tap/pull/8) merged as `792f0990399d4c7b911bcba84a2560d5c4c98dd8`, updating the formula, package receipt checks and README for v0.3.0. The [macOS package jobs](https://github.com/looptender/homebrew-tap/actions/runs/45679296235) all passed on head `118bb19741d6a0c7058b0c563be9e95a8d70ca91`: fresh, upgrade, alias and legacy-upgrade. The fresh scenario includes `brew test` and `brew audit --strict --online`.

**Remaining verification.** Native Windows, Linux arm64 and Intel macOS archive execution, Linux and Intel macOS Homebrew installation, Git installation and activation of the tagged BB plugin, and live provider/first-loop walkthroughs remain unverified. Native Linux amd64 package smoke execution in the release job and local macOS arm64 stand-in journeys do not close those gates. Publication alone does not update installed supervisors or plugins.

## v0.3.0 release preparation

**v0.3.0** collects everything merged since v0.2.0 (folding the unpublished v0.2.1 preparation into [v0.3.0 release notes](releases/v0.3.0.md) and [CHANGELOG.md](../CHANGELOG.md)) and prepares **BB plugin v0.4.0** from the same tag. This is the historical pre-release candidate record; published evidence is recorded above.

**Scope.** Branched from `origin/main` (`562c98d6`, after #499), preparing documentation, changelog consolidation, BB plugin version `0.4.0`, and candidate packaging checks without modifying `LICENSE` or `LICENSING.md` or checking off unverified roadmap items.

Candidate evidence collected locally on macOS arm64:
- **Notices and formatting.** `scripts/third-party-notices.sh --check`, `gofmt -l .`, and `go vet ./...` all passed.
- **Build.** `scripts/build-release.sh v0.3.0` built all six release archives cleanly.
- **Checksums.** All six matched `checksums.txt` via `shasum -a 256 -c checksums.txt`:
  - `keepgoing_0.3.0_darwin_amd64.tar.gz` (`38938d747d97f3b0b1838da4f8ffad7550587038468b73eb928bcc32fa355ba3`)
  - `keepgoing_0.3.0_darwin_arm64.tar.gz` (`d784284c8305a37f0d549e8845302550968fcefe9f922317338d3656bbdfb06c`)
  - `keepgoing_0.3.0_linux_amd64.tar.gz` (`6513f5c511db335219c9bb96062f2d6ece37473c51f66e1855891a0e009f6e33`)
  - `keepgoing_0.3.0_linux_arm64.tar.gz` (`7a9ac3875de6802f0583925f02161e37939bb574db493ea99383f5d0beafd6a5`)
  - `keepgoing_0.3.0_windows_amd64.zip` (`6a6a0bd001963f5af7e5d7d13f5fbf01c633ba94ce850f70c80ca237081c3a9d`)
  - `keepgoing_0.3.0_windows_arm64.zip` (`e89be97e31c8021611c11358d671408afd77917e41512557f6ec878f0f22be37`)
- **Archive inventory.** `tar -ztf` and `unzip -Z1` confirmed all six archives contain only the executable (`keepgoing` / `keepgoing.exe`), `README.md`, `LICENSE`, `LICENSING.md`, `LICENSES/Apache-2.0.txt`, and `THIRD_PARTY_NOTICES` (no AppleDouble or stray files), and `unzip -tq` reported zero errors in both Windows ZIPs.
- **The macOS executable.** The unpacked macOS arm64 binary reported `v0.3.0` with SHA-256 `aaae4e0a69576e370d4f1e2fbbb4ff407e7af93a7ac3ccb8a451e60b4e7f2b88`.
- **`scripts/smoke-release.py`.** Against that unpacked binary in an isolated temporary `HOME`/`XDG_*`, all six setup variants passed (`bb-prompt`, `bb-goal`, `claude-prompt`, `claude-goal`, `codex-prompt`, `codex-goal`) with zero provider invocations.
- **`scripts/smoke-recovery.py --include-cursor`.** All five journeys passed (`bb`, `process`, `claude`, `codex`, `cursor`), covering failure recovery, alert rejection, held-daemon `SIGKILL`/restart recovery, completion idempotency, send-allowance accounting, and owner preservation.
- **BB plugin (`v0.4.0`).** `npm run typecheck` passed cleanly and `npm test` ran 290 cases (286 passed, 0 failed, 4 skipped where a pre-built optional host CLI fixture or platform precondition was absent).

**Not run:**
- the full `go test ./...` suite in this release-prep run (PR CI and the release workflow run it on Linux, macOS, and Windows);
- `bb plugin build` bundle generation for plugin `v0.4.0` and live Git plugin installation from the `v0.3.0` tag;
- native execution of the Linux, Windows, and Intel macOS archives;
- downloaded-asset verification against published GitHub release artifacts;
- the Homebrew tap formula update and fresh-install check;
- any live provider walkthroughs or unanswered live-acceptance checks tracked in [availability](availability.md) and [the roadmap](roadmap.md).

These are local pre-release artifacts; the release workflow builds and publishes the official archives once the `v0.3.0` tag is pushed after owner sign-off.

## v0.2.0 release and package evidence

[v0.2.0](https://github.com/connorburgess/keepgoing-agents/releases/tag/v0.2.0) tags `d6bcd054de3cfcbe461c0a1542f88339922bf163`, the merge of #226 (the README version guide). It was published on 2026-11-14. Its code is the final candidate's below; since that candidate, only the README and this record have changed. The [six-job PR run](https://github.com/connorburgess/keepgoing-agents/actions/runs/43562312454) passed on #226's head `a3017970577b2b506d523185115e80ed185371d6`: build and tests on Ubuntu and macOS, both Windows access diagnostics jobs, and the BB plugin typecheck. The [contribution metadata check](https://github.com/connorburgess/keepgoing-agents/actions/runs/43562312437) passed too. The tag's [Build and publish job](https://github.com/connorburgess/keepgoing-agents/actions/runs/43563608418) passed: the release-notes check, `go test ./...`, the six archive builds, archive verification with the native Linux amd64 package smoke check, and publication.

**Downloaded assets:**
- All six published archives matched the published `checksums.txt`.
- Each held exactly the six files [required above](#archive-contents-and-packaging-from-v060), and both Windows ZIPs passed integrity checks.
- The downloaded macOS arm64 executable reported `v0.2.0`, with SHA-256 `39a0a039695fbeda0c3d5ce8d5c6accaaa18e6c87449a36995c25548d24cc1d7`. This VCS-stamped executable is the installation reference; the local candidate's digest below differs.
- Its `README.md` carries the v0.2.0 version guide.

Against that executable, run from the tag with the caller's `HOME` and `XDG_*` pointed at an empty directory, which was still empty afterwards:
- `scripts/smoke-release.py` passed all six setup variants;
- `scripts/smoke-recovery.py --include-cursor` passed all five journeys.

No real provider was called.

**Homebrew.** [Homebrew PR #5](https://github.com/connorburgess/homebrew-tap/pull/5) merged as `62f30b9589e18820a99fee0a43960d0108e32470`. It updates the formula to the v0.2.0 URLs and checksums, and changes its licence field to `:cannot_represent`, because Homebrew's SPDX list has no identifier for the Sustainable Use License. It also installs `LICENSING.md`, `THIRD_PARTY_NOTICES` and `LICENSES/`, and its test checks the four licence files and `panel --help`. The four checksums match the published `checksums.txt`. `brew audit --strict --online` passed locally (Homebrew 7.0.12, macOS arm64). Its [Fresh macOS install job](https://github.com/connorburgess/homebrew-tap/actions/runs/43564260085) passed on head `24cc2efb5e1cd1c2603eafb39fb8376d46437620` against base `83afbe550fae1466fe74eff4f4cb39acbe404ba6`. On the macOS arm64 runner it installed the checked-out formula, verified the published checksum, ran `brew test`, and reported `v0.2.0`.

**The BB plugin.** The tag also contains plugin v0.3.0 and its collection; the [pinned Git command](../integrations/bb-plugin-keepgoing/README.md#install) selects it separately. Its bundle checks are the candidate's below.

**Not run:**
- Linux and Intel macOS Homebrew installs;
- native execution of the Windows, Linux arm64 and Intel macOS archives;
- actual Git installation and activation of the plugin;
- any live provider or first-loop walkthrough, including the [live outage check](testing.md#live-check-a-long-time-offline).

Publication did not change any existing supervisor binary, installed plugin, runtime state, scheduler, target or login.

## v0.2.0 release preparation

**v0.2.0** is the first release under the [Sustainable Use License 1.0](../LICENSE). [Version-specific notes](releases/v0.2.0.md) explain why it is 0.2.0 rather than 0.1.6, collect the upgrade and going-back notes, and cover BB plugin v0.3.0. This is the pre-release record; the published release is recorded [above](#v020-release-and-package-evidence).

**Scope.** Main `f0bfbc87` is the last in-scope merge (#218); nothing out of scope (timing U4 and U5, the BB New-thread control #181) is in it. Since the first candidate it adds #217, #220, #221, #216, #223, #224 and #218, and the roadmap repair #219.

Final candidate evidence, from a clean export (`git archive`) of release-notes commit `04bb1df`. Its code is main `f0bfbc87`; it differs only in documentation and the plugin's version (0.3.0), and the plugin is not in the archives.
- **Build.** `scripts/build-release.sh v0.2.0` on macOS arm64 built all six archives; its `scripts/third-party-notices.sh --check` passed first.
- **Checksums.** All six matched `checksums.txt`.
- **Archive inventory.** Each archive holds exactly the executable, `README.md`, `LICENSE`, `LICENSING.md`, `LICENSES/Apache-2.0.txt` and `THIRD_PARTY_NOTICES`, with no AppleDouble or other files, as required [above](#archive-contents-and-packaging-from-v060). Both Windows ZIPs passed integrity checks.
- **The macOS executable.** The unpacked macOS arm64 executable reported `v0.2.0`, with SHA-256 `25282202092e4d02c264f21a7e5f3363f6d6f86e165c3f30224b9918018cfc22`.
- **`scripts/smoke-release.py`.** It now runs in a home of its own (#223). Against that executable, all six setup variants passed (BB, Claude Code and Codex, each prompt-only and goal) with zero provider commands. The caller's `HOME` and `XDG_*` were pointed at an empty directory, which was still empty afterwards.
- **`scripts/smoke-recovery.py --include-cursor`.** All five journeys passed (BB, process, Claude Code, Codex, Cursor), covering failure, alert rejection, held-daemon SIGKILL and restart, explicit recovery, completion, and preserved allowance and owner.
- **The BB plugin.** `npm ci --omit=dev --omit=optional --ignore-scripts`, then `bb plugin build` (BB 0.48.1, SDK 0.6.104), built the server, app and host bundles. All three report plugin **0.3.0**.

**Earlier candidate.** `v0.2.0-rc.1`, from main `eb224083`, passed the same checks (macOS arm64 executable SHA-256 `06aa60abfdf1af591e212087fd6dbae5bc92a7b5ecf4c5db5176a8a059218c92`). That run found the release smoke leaving session claims in the caller's state directory, fixed in #223.

**Not run:**
- the Go test suite on the export (CI runs it on every pull request, and the release workflow before building);
- native execution of the Linux, Windows and Intel macOS archives;
- downloaded-asset verification;
- the Homebrew formula update (with its licence field) and fresh-install check;
- actual Git installation of the plugin;
- any live provider or first-loop walkthrough.

These are local artifacts; the release workflow builds the published ones from the tag.

**After the owner's go-ahead:**
1. Tag the merge of this preparation (its tree is these archives' source, with this record added).
2. Let the release workflow publish.
3. Download and verify the published assets.
4. Update the Homebrew formula, licence field included, and check a fresh install.
5. Check the plugin's Git installation from the tag.

## v0.1.5 release and package evidence

[v0.1.5](https://github.com/connorburgess/keepgoing-agents/releases/tag/v0.1.5) tags checked head `1f2b0cd87ff12b79f9b58627e27ca9da966b299b`, whose tree matches merge `1ff9ab25edd74a8c42e183835fa4e7e70c396dd1`. The [five-job PR run](https://github.com/connorburgess/keepgoing-agents/actions/runs/43131838775) passed on that head against base `bfb9006988792eb81cfbaaad10b6dad289aa63e0`: Ubuntu/macOS build and tests, Windows diagnostics, BB plugin checks and contribution metadata. The [Build and publish job](https://github.com/connorburgess/keepgoing-agents/actions/runs/43132257828) passed on the tagged head, including Go tests, six archive builds/checksums and the unpacked Linux amd64 setup/recovery checks.

All six published archives were downloaded and passed SHA-256 checks, exact executable/README/license inventories and Windows ZIP integrity. The downloaded macOS arm64 executable reported `v0.1.5` and had SHA-256 `bec1d7c435bc0c8b7b33c4d38678a9dd77d7eb79ad13504bd7969ed08b715c62`. The matching six-variant setup script and four stand-in recovery journeys passed against it, including held-daemon SIGKILL/restart, preserved accounting/ownership and no notification replay. No real provider was called.

[Homebrew PR #4](https://github.com/connorburgess/homebrew-tap/pull/4) merged as `83afbe550fae1466fe74eff4f4cb39acbe404ba6`. Its [Fresh macOS install job](https://github.com/connorburgess/homebrew-tap/actions/runs/43132645478) passed on head `61adf531255a36bd5f8ea5b6b368508c4445ce27` against base `5c9087df2238f4b7a0fe2067e89d4763507f7624`. The macOS arm64 runner installed the checked-out formula, verified the published checksum, reported `v0.1.5`, and passed command-help assertions including `--with-goal` and successful goal-help exit status. Linux/Intel macOS Homebrew and native Windows archive installation were not run.

The published tag also contains plugin v0.2.0 and its `.bb/plugins.json` collection. The [pinned Git command](../integrations/bb-plugin-keepgoing/README.md#install) selects it separately; neither CLI archives nor Homebrew installs the plugin. Production-dependency-only builds of the unchanged plugin source passed for server/app/host entries with BB 0.48.1 / SDK 0.6.104. Remote tag contents were inspected, but actual Git installation, activation, installed UI and remote host deployment were not tested. Source publication and bundle checks are not live plugin acceptance.

A clean export of the checked release head separately built all six final-version archives and passed inventory/checksum checks plus both native macOS smoke scripts. That local executable's SHA-256 was `8c4ecbf2818b9c1c35d851bcebc8ffd2f4836d34a4ad9c827f9762c1bb80f0cf`; the downloaded VCS-stamped executable above is the published installation reference. Existing supervisor binaries, installed plugins, runtime state, timers, targets and logins were not changed by publication. Full F1 onboarding, BB pilot, live headless resume/cancellation, separate-account handoff and installed-service lifecycle remain open.

### Background-stop verification follow-up

The first documentation follow-up [run](https://github.com/connorburgess/keepgoing-agents/actions/runs/43133063101), on head `c4dd199fe198483fe5465fb81cd0586353ac40a8` against base `1ff9ab25edd74a8c42e183835fa4e7e70c396dd1`, failed the Windows access-diagnostics job while waiting for the local fixture's stop marker. The other four jobs passed. That test emitted no daemon snapshot, so the cause of that Windows incident remains unconfirmed; release packaging is not proof that every runtime failure is resolved.

[PR #111](https://github.com/connorburgess/keepgoing-agents/pull/111) added bounded synthetic failure snapshots and separated prompt control detection from adapter completion. Repeated local macOS race runs had reproduced the old completion timeout with a responsive daemon already checking, saved stop, and no status-process entry marker; they did not establish a missed control wake. The revised fixture settles pause first, requires stop checking or completion within five seconds, then allows the configured command timeouts for completion. A disposable negative control with one-hour polling still failed the prompt pause-observation assertion.

The [five-job verification run](https://github.com/connorburgess/keepgoing-agents/actions/runs/43134792353) passed on head `56cc05eef5a2e2b00525ea9f4295a53feaed08fc` against base `1ff9ab25edd74a8c42e183835fa4e7e70c396dd1`, including twenty native Windows repetitions. Twenty final local macOS arm64 race repetitions also passed. Merge `ef7f4124fb57b7e98b9318fb11786d93e56d9805` changes only tests, CI and test documentation; it is not a production fix or part of the immutable v0.1.5 tag. Any recurrence now has stage/liveness/state evidence to investigate; no live provider or service acceptance is claimed.

## v0.1.5 paired release preparation

At candidate preparation, CLI v0.1.5 and BB plugin v0.2.0 were source-only. The subsequent publication is recorded above. [Version-specific notes](releases/v0.1.5.md) cover goal-aware setup, automatic-send provenance, generic BB failure diagnostics, repeated-pause safety and goal help. The plugin package and lockfile declare v0.2.0; the repository collection maps `keepgoing` to its package directory. The planned installation pins the CLI's v0.1.5 repository tag and selects `--plugin keepgoing`; no separate plugin tag or npm publication is required. A matching source tag does not install the CLI on the selected host.

The updated binary smoke check exercises both task-only and goal setup for BB, Claude and Codex. It verifies preview/create privacy, one saved task snapshot and goal metadata, then holds, completion, ownership refusal/takeover and preserved goal bytes across independent CLI processes. These checks require the v0.1.5 candidate code; older tagged scripts retain their matching-version behavior. They never invoke a real provider.

Candidate evidence: a clean export of `3f96a6e3a583eecf16c95b2f896cee868702cf65` built all six `v0.1.5-rc.1` archives on macOS arm64. Every checksum and exact archive inventory passed; both Windows ZIPs passed integrity checks. The unpacked macOS arm64 executable reported the RC version and had SHA-256 `ca865959cc87dc124e3b44240c2276e319fee190e7a7de7a57b0e381d70e714b`. Both matching smoke scripts passed: six setup variants with zero provider commands, and four stand-in recovery journeys including held-daemon SIGKILL/restart. All three goal help subcommands returned code 0 with help on stderr. This is local candidate evidence, not downloaded published-asset verification.

The same clean export installed dependencies with `npm ci --omit=dev --omit=optional --ignore-scripts` and built the plugin's server, app and host bundles using BB 0.48.1 / SDK 0.6.104. Every bundle metadata file reports plugin v0.2.0; package and lockfile stayed unchanged. This verifies production-dependency buildability, not BB's Git-source resolver, activation or installed UI. The normal development-dependency suite also passed typechecking and all 39 plugin tests, including the real CLI host boundary with a fake BB executable. No existing plugin, loop, timer, login or runtime state was changed. Linux/Windows/Intel macOS candidate execution, actual Git installation and live first-loop behavior were not run.

Before publication, build all six archives from the final checked revision, verify their inventories/checksums, execute native setup/recovery smoke checks, and build the plugin from a clean production-dependency-only export. Publication/download checks, matching Homebrew verification and actual Git plugin installation remain separate gates. Do not promote the full F1 or BB pilot acceptance from packaging evidence.

## v0.1.4 release and package evidence

[v0.1.4](https://github.com/connorburgess/keepgoing-agents/releases/tag/v0.1.4) tags checked commit `952571eb34544efecb4d88ac7c26bf2f93fdf8b2`, whose tree matches notes merge `152b1e22c3ad802e1643cb1e1252ef9b2db517a8`. The [five-job PR run](https://github.com/connorburgess/keepgoing-agents/actions/runs/43106725612) passed on that head against base `6b89a655f77b51cca1042b05674a0311d80d8659`: contribution metadata, BB plugin typecheck, Windows diagnostics including native runner cancellation fixtures, and Ubuntu/macOS build and tests. The [release run](https://github.com/connorburgess/keepgoing-agents/actions/runs/43107250717) passed its Build and publish job on the tagged commit, including Go tests, six archive builds, checksum verification and both smoke scripts against the unpacked Linux amd64 package.

All six published archives were downloaded and matched the published SHA-256 manifest. Exact inventories contained only the executable, README and license, with no extra files; both Windows ZIPs passed integrity checks. The downloaded macOS arm64 binary reported `v0.1.4` and had SHA-256 `7416fc492bb63797869a2af1b95a18f51e7a9a8e44e27f65d66d351a98db3ebe`. Both setup and recovery scripts passed against it using stand-in providers, local rejected notifications, held-daemon SIGKILL/restart, explicit recovery and completion. No real provider was called.

[Homebrew PR #3](https://github.com/connorburgess/homebrew-tap/pull/3) updated all four platform URLs/checksums and merged as `5c9087df2238f4b7a0fe2067e89d4763507f7624`. Its [Fresh macOS install job](https://github.com/connorburgess/homebrew-tap/actions/runs/43107977742) passed on head `0aac334599ce09d73ed7004e596a5b86e87038f9` against base `24f2e233debf1cee62afb9c00113b6eef6120997`. The macOS 15 arm64 runner installed from the checked-out formula, verified the published checksum, and passed version/setup/send-limit/timeline/goal/client/transfer help checks. No provider or existing supervisor was used.

The [first Homebrew run](https://github.com/connorburgess/homebrew-tap/actions/runs/43107756393) installed the package but failed its help assertion on head `f2aeba3f0ab71aa6b061d09559d89684aeb881ec`. It exposed a CLI help-status inconsistency: v0.1.4 prints `goal show --help` but returns code 2. The formula explicitly asserts that published exit status and help content; other command-help checks expect success. The subsequent goal-help correction is released in v0.1.5 with CLI regression tests; it does not change the historical v0.1.4 artifact or formula contract.

A pre-publication clean export of the same checked head also built all six final-version archives and passed inventory/checksum checks and both unpacked macOS smoke suites. Its macOS executable hash was `9b3d16bf0d32deb966e477259b0e1ea9f33fc77bc6a43693dcf1d115f30a2fb7`; this local export is separate evidence from the published VCS-stamped build. The downloaded artifact hash above is the installation reference.

Publication does not upgrade existing loops. Live BB setup/two-turn/hold/restart/completion, live headless resume/cancellation, separate-account handoff, and installed-service lifecycle remain unverified. Native Windows runner fixtures are not a Windows release installation test; Linux/Intel macOS Homebrew installation also remains unverified. Plugin and menu-preview artifacts are separately distributed. This release does not establish readiness to migrate other BB threads.

## v0.1.4 candidate preparation

This is historical preparation evidence, separate from the final publication and package checks above. The first candidate used baseline `91f42dd70835aa829dca083ea45af252b631f167`. A clean export of that revision was built with `scripts/build-release.sh v0.1.4-rc.1` on macOS arm64. No existing loop, timer, account or installed executable was changed.

All six candidate archives built successfully. Their SHA-256 values matched the generated checksum manifest; exact file inventories contained only the executable, README and license, with no AppleDouble files. Both Windows ZIPs passed integrity checks. The unpacked macOS arm64 binary reported `v0.1.4-rc.1`; its SHA-256 was `8cedaaec5119a01ecbd3d27e62235d9c16b028834729f1ccbcc32021ebb8e823`. The setup and recovery scripts from the same baseline passed against that unpacked binary using fictional local providers and a loopback receiver.

A refreshed `v0.1.4-rc.2` candidate was built from checked head `44c8ed9249bcd37bf46dfed271e4532d1cb6bb65`, whose tree matches merge `a684f68f95e3e0edc1de5ab6bd72ffbacb4f381e`. The [proposed notes](releases/v0.1.4.md) now include the landed current-goal transport, setup snapshot explanation, held-daemon crash checks and build-label fix. All six archives again passed checksum/content/integrity checks. The unpacked macOS arm64 binary reported the RC2 version and had SHA-256 `e2c8f0d87aac04ef0f5ecb5eed8a9b3c6e96080f99276b5062b29a95fcdd4bcf`; both matching smoke scripts passed, now including SIGKILL/restart. A separate local held-loop check confirmed that tick and control journals retain the candidate label with zero provider or report calls.

These are locally generated artifacts, not downloaded published assets. The RC1 recovery script covered orderly restart only; RC2 adds the held-check crash boundary, not crashes during sends or writes. Native execution of the Linux, Windows and Intel macOS candidate archives, a clean Homebrew installation, the corrected cooldown on a new live limit, and full live-provider walkthroughs remain unverified. Plugin and menu-app artifacts are not included in these archives.

Before publication, reconcile the notes and changelog against the selected final commit, including any newly merged work. Rebuild and verify final-version artifacts from that checked revision; an RC-labeled binary is not the final artifact. Require all repository checks on the exact PR head against its current base before merging. Tag publication and downloaded-asset verification, then matching Homebrew publication and fresh-install verification, are separate follow-ups. The final v0.1.4 publication evidence is recorded above. These earlier candidates do not include the owned-stop correction and do not establish migration readiness.

## v0.1.3 reliability release evidence

[v0.1.3](https://github.com/connorburgess/keepgoing-agents/releases/tag/v0.1.3) tags commit `935c0540bcb05fb786be5e3636a22eacbd045e8b`. The [release run](https://github.com/connorburgess/keepgoing-agents/actions/runs/42952101326) passed its Build and publish job on that commit: Go tests, all six archive builds, checksum verification, and both setup/recovery smoke scripts against the unpacked Linux amd64 executable. Publication used the reviewed [version-specific release notes](releases/v0.1.3.md).

All six published assets were downloaded afterward and matched the published SHA-256 values. Exact archive file contents and ZIP integrity also passed; archives contain only the executable, README and license, with no AppleDouble metadata. The downloaded macOS arm64 executable reported `v0.1.3` and passed both setup and recovery smoke scripts. Its binary SHA-256 was `7c961f218d4e738e55c46498ec7ae8ca4c6aaf44f92b5cd21a45568c26cecd02`. Recovery used fictional BB/process/Claude/Codex providers, a rejected loopback alert, held daemon restarts, explicit recovery and completion without replay. No real provider was invoked.

[Homebrew PR #2](https://github.com/connorburgess/homebrew-tap/pull/2) updated all four formula URLs/checksums and merged as `24f2e233debf1cee62afb9c00113b6eef6120997`. Its [Fresh macOS install job](https://github.com/connorburgess/homebrew-tap/actions/runs/42952492310) passed on head `8ce2ceff9a5189ae0a7af13a5d46a985fb22e292` against base `90ffac5ace1414f70689ed4fccec4af23dcceeda`. The macOS 15 arm64 runner installed from the checked-out formula, verified the asset checksum, passed version/setup/send-limit/timeline-help tests, and reported `v0.1.3`. It did not invoke a provider or replace an existing supervisor.

Publication and package installation do not upgrade an existing supervisor. The [existing-loop deployment check](#existing-loop-deployment-check) below covers one scheduler-invoked executable replacement. The live setup/two-turn/hold/restart/completion walkthrough remains a separate, unverified step. Native Windows release installation, Linux/Intel macOS Homebrew installation, live headless compatibility and installed-service lifecycle remain outstanding. Packaging does not satisfy the BB-pilot-readiness gate.

The tag workflow requires a nonempty `docs/releases/<tag>.md` before building and uses it instead of the entire historical changelog. Future tags must prepare their own notes through review. Candidate preparation evidence is recorded in [PR #73](https://github.com/connorburgess/keepgoing-agents/pull/73); it is separate from the published-asset checks above.

## Existing-loop deployment check

A native macOS BB loop was upgraded from an earlier development executable to the verified v0.1.3 archive binary. The existing scheduler invokes one short-lived `tick` process per check; no daemon held its runtime lock. The stored wrapper and the configured target/owner were checked before replacement. Private backups retained the prior executable, configuration and runtime state.

Replacement used a staged executable and atomic rename while holding the existing daemon, tick and control locks. Hash comparisons verified that configuration, task/fallback files, saved controls, ownership and runtime files were unchanged by replacement. The installed binary matched the downloaded release hash and reported `v0.1.3`. The existing schedule and stored wrapper were unchanged; no timer, target, login, handoff or limit setting was edited.

Offline doctor validated the existing configuration without provider calls; unavailable checks remained explicit. A dry-run tick read the live BB structured status and recorded a `v0.1.3` incident with `dryRun: true` and no proposed action. It sent no prompt and ran no probes. The offline timeline read this new evidence and preserved current control flags. The next ordinary scheduled check then recorded `build: v0.1.3`, `dryRun: false`, `outcome: succeeded`, an active BB observation and `action: none`. The scheduler labeled its silent result skipped, while keepgoing’s journal proved that the check ran successfully. Offline doctor subsequently matched the latest recorded build; the timeline distinguished the preview from the ordinary check. Configuration, control flags, ownership and the scheduler definition remained unchanged; scheduler run metadata advanced normally.

This verifies an executable replacement, diagnostic preview and ordinary scheduled active-session check for one existing loop. It does not establish live retry/failure recovery, fresh onboarding, two supervised turns, cancellation, completion/restart, account handoff, daemon/service upgrades or migration readiness. Those walkthroughs remain open under R5. Private operational details and backups remain outside the repository.

## Naturally observed BB rate-limit recovery

An existing macOS BB loop running v0.1.3 encountered a real structured `rate_limit` while automatic failover was disabled. No quota was deliberately exhausted. Keepgoing's own incident journal captured a future reset duration, `failoverEligible: false`, three recovery attempts and a transition into `awaitingUser`. Subsequent scheduled records continued to arrive with the target unobserved because the hold took precedence. The delivery ledger recorded HTTP acceptance of the escalation; receiver receipt remains unverified. These records establish a functioning scheduler and a held loop, not an internet outage.

The investigation found that waiting for a known reset incorrectly depended on failover eligibility. [PR #85](https://github.com/connorburgess/keepgoing-agents/pull/85) separated those decisions: with failover disabled, an unexpired structured rate limit now waits without consuming recovery attempts. Ordinary checks continue observing the target. Unknown resets still use bounded recovery, and explicit holds and loop-wide bounds still win. The [verification run](https://github.com/connorburgess/keepgoing-agents/actions/runs/43085915059) passed all five jobs on head `81f7d840d8f2ea2c31cb517d945a57e937b29389` against base `0a7ba992dcba3cf1e32c6b46670f81bc33676330`: Ubuntu/macOS build and test, Windows access diagnostics, BB plugin typecheck and contribution metadata. Local race tests, vet and build also passed. The merge commit is `bcb929c656da1c087590dbd7390712a48b6d046d`.

After a new user turn exposed an allowed provider status, explicit resume cleared the automatic hold. The existing scheduler's next check recorded an active target and no action; its persisted cursor no longer marked usage blocked. This is observed recovery after explicit intervention. The earlier future reset estimate and the later allowed status do not establish why availability changed or when it first changed.

The exact checked head was built as `v0.1.3-dev.81f7d84` and installed locally with a retained executable backup and atomic replacement. Configuration validation passed before and after installation. Hash comparisons verified unchanged config, fallback definitions, wrapper and controls during replacement; the target, owner and timer were preserved. A subsequent ordinary scheduled check recorded that development build, an idle target, a successful wake and no handoff. This is a local source deployment containing unreleased main-branch work, not a published release or Homebrew update. Private incident records, exact operational timestamps and backup paths remain outside the repository.

Verified live: a naturally occurring structured limit, retry exhaustion and hold, continued scheduled held checks, escalation HTTP acceptance, explicit resume, recovered observation, development-build installation and a subsequent ordinary wake. Still unverified: an actual new cooldown handled by the corrected rule, unattended early availability detection, exact reset-time delivery, account/model handoff, and the complete fresh-setup/two-turn/hold/restart/completion walkthrough. Checks retain the external scheduler's cadence; this fix adds neither account polling nor a reset-time timer. R5 and BB-pilot readiness remain open.

## v0.1.2 maintenance release evidence

[v0.1.2](https://github.com/connorburgess/keepgoing-agents/releases/tag/v0.1.2) tags commit `966620873af35bacef648d5dd57e31150e78f424`. The [release run](https://github.com/connorburgess/keepgoing-agents/actions/runs/42790570495) passed its Build and publish job on that commit: Go tests, six-platform archive build, all checksum comparisons, and the unpacked Linux amd64 smoke check. All six published assets were subsequently downloaded and matched the published checksums; the downloaded macOS arm64 archive passed the same provider-free smoke check locally. No real agent was invoked.

[Homebrew PR #1](https://github.com/connorburgess/homebrew-tap/pull/1) updated all four formula URLs/checksums and merged as `90ffac5ace1414f70689ed4fccec4af23dcceeda`. Its [Fresh macOS install job](https://github.com/connorburgess/homebrew-tap/actions/runs/42791240831) passed on head `7dad7d90d561d86aa7a402ec63e9f64bdf47a7ba` against base `dbb5dcb258ad66c3f37d9652ecb879c7f8d97fc6`. The macOS 15 arm64 runner installed from the checked-out formula, verified its download, ran the version and `init --help` formula tests, and reported `v0.1.2`. This did not exercise a provider, service or existing supervisor.

This verifies release/package parity on those paths. Native Homebrew installation on Linux/Intel macOS, native Windows release installation, live provider sessions, service lifecycle and the full five-minute onboarding acceptance remain outstanding. Building the Windows archives is not a Windows installation test. The BB plugin is distributed separately. This release does not implement loop-wide work budgets, portable goals, or menu-bar visibility.

## Check an actual binary without provider calls

On macOS/Linux with Git and Python 3, run this from a checkout containing the smoke script, passing an absolute path to a native binary built from the same revision:

```sh
python3 scripts/smoke-release.py /path/to/keepgoing
```

For a release archive, first verify its SHA-256 against the release's `checksums.txt`, unpack it into a scratch directory, then pass the unpacked executable. Record the source revision, version output, archive checksum, OS/architecture, command and result. Do not substitute an installed binary of an unknown revision.

The script creates and removes a private temporary Git project and six private loops: prompt-only and goal-aware variants of BB, Claude Code and Codex. It exercises preview without writes, disabled creation, offline doctor, persisted disabled/pause/awaiting-input/completion holds across separate CLI invocations, completion preservation through disable/enable, conflicting ownership refusal, explicit takeover, and explicit resume while disabled. Every provider executable is replaced with a trap; any invocation fails the check. No daemon, service, timer or real account is used. Separate CLI invocations check persisted control state, not a long-running daemon restart or actual provider session resume. The current script requires the v0.1.5 goal-setup code. Earlier tags retain their matching scripts (v0.1.2 introduced the prompt-only smoke check).

CI runs the smoke script against a native built binary on macOS and Linux. Windows native tests remain in the regular suite; this POSIX smoke script is not Windows evidence. See [testing](testing.md) for daemon, recovery, stop precedence and other fixture coverage.

## Check recovery with local stand-ins

On macOS/Linux with Python 3, pass a native binary from the same revision as this script:

```sh
python3 -u scripts/smoke-recovery.py /path/to/keepgoing
# v0.2.0 or newer, which has the Cursor adapter:
python3 -u scripts/smoke-recovery.py /path/to/keepgoing --include-cursor
```

This companion to the setup smoke check requires v0.1.3 or newer; v0.1.2 is expected to fail it. It prints the executable SHA-256, version and platform. CI runs it on native macOS/Linux builds; release publication also gates on the unpacked Linux archive passing. Record the revision alongside that output. A local source build is not evidence that an installed supervisor was upgraded.

Four private temporary loops use synthetic BB events, a local process adapter, and real local Claude/Codex stand-in processes. The check covers active BB retry suppression beyond the nudge allowance, classified connection failure, bounded recovery attempts, a persistent awaiting-user hold, and a loopback webhook rejecting the alert. It restarts actual daemon processes while held, checks that the offline timeline retains the failure and alert warning without side effects, repairs only the stand-in, and requires explicit resume. Headless fixtures explicitly increase their synthetic retry allowance before resume, then reuse their saved fictional session across successful turns; in the releases this record covers, resume itself did not refund spent attempts (since v0.2.0 a resume of a held loop [starts a new error episode](operations.md#what-resume-starts-over)). Completion is sent once despite rejection and remains held across two daemon restarts. Send allowance and owner identity must survive; a conflicting owner is rejected. The BB held case also spans two ordinary check intervals. With `--include-cursor`, a fifth loop uses a local `agent` stand-in: initialization followed by a nonzero exit stays `unknown` despite quota/auth/network words on stderr, recovery never probes or fails over, and every subsequent turn must use the exact saved UUID. Awaiting-user holds span ordinary checks in both crashed and restarted Cursor daemons; completion is then checked across separate crash/restart cycles with unchanged controls, ownership, send allowance and notification counts. Source macOS/Linux CI enables this option; omit it for published v0.1.5 binaries, which do not contain Cursor. The archive release workflow still runs the default four-adapter recovery smoke; verifying a future packaged Cursor adapter requires an explicit `--include-cursor` run against that unpacked artifact as well.

The script supplies a minimal environment and explicit stand-in commands, without inheriting credentials or provider configuration. It creates no service or scheduler and removes its temporary state after stopping its supervisors. Allow about a minute for the default journeys, and additional ordinary check intervals with Cursor enabled. Tick timestamps are synthetic; daemon intervals use wall time. The post-v0.1.3 script also terminates each held daemon with SIGKILL after a recorded held check, confirms its endpoint record remains, then restarts against the same files. Both awaiting-user and completed holds preserve controls/owner, send accounting and notification deduplication; restart replaces the stale endpoint and orderly shutdown removes its replacement. This is crash recovery at that boundary, not a crash during a send, state write or notification, nor a real network outage, provider cancellation, installed-service lifecycle or live session compatibility check. Windows remains outside this script's coverage. Existing Go fixtures separately cover stop/pause precedence and failure cases.

## Live install-to-completion walkthrough

Run each row separately with an explicitly selected build, scratch project, existing login and authorized spend. A blocked provider or platform leaves that row unverified. Never deliberately exhaust quota, create accounts, change logins or repoint an existing loop to make a check pass.

1. Record artifact/tag/checksum, OS, provider/BB CLI versions, start time and whether this is a fresh installation. Use a new private loop directory and a Git scratch project with an initial commit. Keep real prompts, thread/session IDs and account paths in private evidence, outside the repository.
2. Run `init` with the selected binary. For BB select an existing authorized scratch thread; for headless select Claude Code or Codex with its existing account. Use a small fictional task with observable acceptance criteria. Preview, then create with no fallbacks. For a headless agent, set the [permission it needs to edit files](setup.md#let-a-headless-agent-edit-files). Confirm status says disabled and inspect `doctor`; resolve errors and record unavailable checks.
3. Start in the foreground using the printed command. Have the first turn perform only the first part of the task and leave the second part pending. Observe a second supervised turn. For headless runners confirm the saved session ID is reused, and independently inspect the scratch result; a saved ID alone does not prove resume.
4. Pause between turns, check status, and verify no new wake across an ordinary interval. Exercise `await-user` separately, verify its hold and report, then explicitly resume. Record any permission interaction and verify that it is surfaced to the person without an automatic answer.
5. Stop the supervisor process cleanly, then restart the same loop and verify its hold/session metadata persists. Separately request `stop` while an authorized scratch turn is active, and observe cancellation and no subsequent wake. Record platform/provider cancellation limits.
6. Finish the task, independently check its acceptance criteria, and issue `complete --note` with an evidence reference. Confirm the completion hold across two check intervals and a supervisor restart. Status records a declaration; it is not independent proof of task success. On builds with completion reports (v0.1.3 or newer), verify the subscribed event and record HTTP acceptance separately from receiver receipt. Completion delivery is single-attempt and is not replayed after restart.
7. End the scratch supervisor, retain private evidence, and record total setup time, manual corrections and failures. Remove only the scratch resources created for this run. Do not leave another scheduler or unattended loop running.

| Target | Required evidence | Current status |
| --- | --- | --- |
| BB | Two supervised turns, input/stop handling, completion after restart, elapsed onboarding time | Partly: [first setup and first wake, 2026-12-26](#first-supervised-loop-timed-2026-12-26); the loop could not be marked complete. The full walkthrough is outstanding; earlier live adapter/daemon checks are recorded in [integrations](integrations.md) |
| Claude Code | Two turns in one resumed session plus the same holds and completion checks | Partly: [two turns in one resumed session, then completion, 2026-12-26](#first-supervised-loop-timed-2026-12-26). Pause, `await-user`, stop and a supervisor restart were not part of it |
| Codex | Two turns in one resumed session plus the same holds and completion checks | Outstanding; live probes/limit observations do not establish this journey |
| Separate accounts | Authorized handoff/switch-back with verified distinct existing account contexts | Partly: [one live move from Codex to Claude Code](live-account-journey.md#a-live-move-from-codex-to-claude-code-2026-12-25). Switch-back and two accounts of one provider are outstanding; the procedure is [live check: switch accounts at a limit and return](live-account-journey.md), rehearsed with stand-ins only; never exhaust quota to reach a limit |
| Installed services | Native install/remove, login/reboot/sleep/network recovery and soak | Outstanding; requires separate platform lifecycle checks |

Ownership conflicts and takeover are covered by the binary smoke check using fictional owners. BB transfer is implemented in v0.1.4 with separate fixtures, but live transfer remains unverified. Ownership takeover alone does not move a target or establish transfer acceptance.

### First supervised loop, timed: 2026-12-26

**Live, one try each, with help.** One person set up two loops on one Mac with Apple silicon and macOS 26.4, in a separate home folder. The coordinating agent supplied the commands, so this is not evidence of a first setup without help. The build was the rehearsal archive `keepgoing_0.0.0-rehearsal.dcadc5d6d088_darwin_arm64.tar.gz`, SHA-256 `a492d97cc9aa74b1dee0afe26c1d1c0c9201dea9dc73d554d37a4cd4026c3193`. The later rehearsal of [`11950078`](#v060-release-rehearsal) has the same product code. Times count from the start of setup; the target for the first confirmed check was 300 s.

| | Headless Claude Code | Claude Code on a BB thread |
| --- | --- | --- |
| Versions | Claude Code 2.1.354, model `claude-haiku-5-5` | BB 0.52.0, model `claude-haiku-5-5`, permission mode `auto` |
| Setup written | 89 s | Not recorded here: setup was restarted |
| First confirmed check | 168 s | 236 s, with the first wake |
| Supervised turns | 2; the second resumed the first one's session | 2 |
| Task | Finished | The agent finished the task file |
| Marked complete | Yes, at 787 s | **No:** `looptender complete` was refused in both turns |
| After completion | Two later checks by new processes sent nothing | Not reached |

- **Headless: passed.** It also supplies the two turns and resume that the [v0.6.0 plan](releases/v0.6.0-plan.md#2-exit-criteria) asks for (E2a).
- **BB thread: not a pass.** Setup, the first check, the first wake and the agent's work succeeded. Completion did not. The 236 s include a delay from the test kit, whose environment lacked Node for the `bb` command, and a restarted setup. The likely cause of the refusal is a [known limit](setup.md#a-claude-code-bb-thread-may-be-refused).
- **What was hard.** Capital letters in the loop's name were refused, and the long quoted start command was easy to copy wrong.
- **Not covered.** A person without help, a second try, Codex, pause, `await-user`, stop, a supervisor restart, Linux and Windows.

## Publish a matching release

Before tagging, gather the changelog with `scripts/changelog-release.sh <version> <date>` in the release-prep pull request (it moves the `changelog.d/` fragments and the Unreleased entries under the new version heading), then review the selected version’s changelog, `docs/releases/<tag>.md` notes and limitations, run required checks on the chosen commit, build archives with `scripts/build-release.sh <version>`, and smoke-check unpacked native artifacts. Preserve the exact tested commit and archive checksums in release evidence. Cross-compilation alone is not a native run.

After publishing, point the rollback check at the new release: set `.github/rollback-release.env` to its tag, its `linux_amd64` archive name and that archive's SHA-256 from the published `checksums.txt`. In the same change, set `previousReleaseTag` in `cmd/looptender/rollback_release_test.go` to that tag, and check the test's expected exit code and message for each command against the new release's actual output (the job's log shows them); the test fails until the tag matches. The `Rollback to the previous release` job in Checks runs that release against a control file frozen by the current build (`TestPreviousReleaseRefusesFrozenControlAndPausesItSafely`) and against state the current build has written (`TestPreviousReleaseReadsTheStateThisBuildWrites`). The second test pins what the previous release does with that state, so review it for the new release too. A new release reads everything `main` writes at first. When a later build raises a format, that part of the test fails: change it to what the release then does, and document what going back needs.

Publish the accumulated maintenance release separately from claims that the usability milestone is live-verified. Update the Homebrew formula's version, platform URLs and checksums to the actual published assets, then verify a fresh install and its `version` output. Update the README/setup version guidance in step with publication; `go install ...@latest` selects a tagged release, not `main`. Keep archived documentation and examples attached to their matching tag. The BB plugin has its own build/install path and is not installed by the core archive or Homebrew formula.

The guided quick start requires v0.1.2 or newer. Check `keepgoing version` after installation; if a package mirror or tap still provides v0.1.1, use the matching release archive or a [development build](install.md#development-build). Neither publication nor this checklist establishes a live provider walkthrough. The release workflow verifies archive checksums and smoke-checks the unpacked Linux amd64 executable before publishing; native macOS checks also run in ordinary CI.

### T6 evidence for a release

Before tagging, use the [T6 testing guidance](testing.md#t6-coverage-and-mutation-evidence)
to draft a private record for the intended version. This manual checklist adds
no release gate or score threshold.

1. Record the full commit and tree IDs, harness revision, UTC date, OS and
   architecture, Go version, mode and selection. Verify the same clean checkout
   before and after each run, including untracked files. Unchanged status can
   still be dirty. Resolve each report’s abbreviated `git_head`
   to the full chosen commit. Leave ambiguous, dirty, missing, mixed or
   mismatched source evidence unverified.
2. Compare the selection and results with the inventory at that revision,
   including any opt-in targets. At `49a00e85` the harness lists five packages
   and 11 decision mutations. Check each expected package and mutation ID
   exactly once. Flag missing, duplicate or unexpected
   entries even when counts match. Record a status for each package. Give a
   statement percentage only for a successful measurement. Shared package
   coverage cannot establish behavior for each adapter.
3. For each mutation target record the baseline, selected and expected counts,
   kills, survivors, timeouts and apply, build and evidence errors. Check the
   totals against individual results. Report a kill rate only for a verified,
   nonempty set of unique IDs with a passing baseline and exactly one result
   (killed or survived) per ID. Otherwise mark the score unavailable. Label
   any scored subset partial. Exit status alone is insufficient. Distinguish
   failed, unrun and unimplemented work. At `49a00e85`, only the decision
   engine has a mutation campaign.
4. Compare the tag’s peeled commit with the full tested commit. Label results
   tagged only on an exact match. Otherwise keep them candidate-only, even for
   identical trees. Record the gap or remeasure the tagged source when authorized.
5. In a later reviewed release record, transcribe only validated identifiers,
   fixed labels and statuses, dates, counts and percentages from these fields.
   Check them against the originals. Keep invocations, report identities, raw
   JSON, generated Markdown, paths, diagnostics and free text private outside
   the checkout and release assets.

## Embedded memory resources

Before building, run `python3 -B scripts/generate-memory-resources.py --check`.
The release script refuses stale generated resources rather than regenerating.
All six archive targets carry the helper ZIP and digest-bound manifest inside
the executable. Record archive/executable SHA256 and the generated manifest
SHA256 against the exact source head/tree; a version label alone is insufficient.

For a native unpacked macOS/Linux executable, run
`python3 -B scripts/smoke-memory-package.py /absolute/path/to/keepgoing --archives dist`.
The optional `--archives` checks all six archive checksums, notices and the exact
embedded ZIP, manifest and compiled digest in each executable, including Windows.
The fixture copies only the executable, invokes its alias, compares canonical
results and exercises refusal with no BB/provider/package-manager executable.
A Homebrew-shaped alias is a relocation fixture, not an actual package upgrade.
Python 3.9+ remains a prerequisite; the test does not provision it. Windows
cross-compilation/archive creation is distinct from native memory support, which
remains unavailable. Source checks do not update a published release, tap,
installed service or existing loop. Full ordinary setup/upgrade adoption remains
required outside this packaging dependency.
