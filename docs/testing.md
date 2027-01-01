# Testing

Naming update (2026-12-03): **Grok Build (formerly Cursor)** is the current product
name. The `cursor` adapter/CLI identifiers and dated evidence below retain their
original spelling; see the [naming and compatibility boundary](cursor.md).


The current source command package is `cmd/looptender`. Historical validation commands, measurements and source paths below retain `cmd/keepgoing` as it was at the recorded revisions. To rerun those checks on current source, use `cmd/looptender` for the command package; the historical records themselves are unchanged.

For a built or unpacked executable, [release verification](release-verification.md) provides a provider-free setup smoke check, a [local recovery smoke check](release-verification.md#check-recovery-with-local-stand-ins), and a separate live walkthrough. Both scripts run in macOS/Linux CI. Recovery uses stand-in providers, a loopback webhook and actual temporary daemon processes; neither script certifies real provider sessions.

## Go toolchain

CI, release and container builds pin Go 1.27.5, and the module's `go 1.27.5` directive makes it the minimum toolchain. `scripts/ci-workflow-test.py` fails when a workflow, the container recipe or `go.mod` names a different version, so change them together and update the pin as upstream support changes. Go 1.27 needs macOS 13 or newer, so binaries built with it do too.

The module's `godebug default=go1.24` line keeps older runtime defaults where Go still offers them. Under Go 1.27.5 it keeps `SSL_CERT_FILE` and `SSL_CERT_DIR` from replacing the platform's certificate verification on macOS and Windows (`x509sslcertoverrideplatform=0`) and keeps goroutine labels out of tracebacks (`tracebacklabels=0`). It does not hold back changes that have no such setting, such as `encoding/json` running on the v2 implementation, whose error text can differ. Records elsewhere in these docs name the Go version they were made with.

Go 1.24.0 has a known ARM64 compiler bug that can manufacture out-of-allocation temporary pointers ([Go issue 71932](https://github.com/golang/go/issues/71932), [fixed in 1.24.1](https://github.com/golang/go/issues/71938)). Do not select that initial compiler from the module directive for CI. The observed incident-journal GC crash is consistent with this bug, but the failure alone does not establish its exact cause. Keep race checks and platform coverage enabled; a successful retry is not a diagnosis.

## Review and execution evidence

These checks guide new changes; adding them does not certify existing code or close roadmap acceptance criteria.

- **Validate environment-derived paths.** For settings whose contract requires an absolute path, reject empty or relative environment values before joining child paths or performing filesystem operations. If relative paths are supported, resolve them against a documented base rather than an incidental working directory. Test unset, empty, relative and non-ASCII values, including execution from another working directory. Absolute paths alone do not establish ownership, privacy or freedom from symlink races.
- **Prove cache behavior through dependencies.** Inject the underlying reader/provider and clock where relevant. Assert which calls occur on a miss, a hit, expiry and invalidation, and how failures affect cached data. Include changed target/account/model keys where those identities scope the cache. At least one cache-specific assertion should fail if caching is bypassed; identical returned values alone do not demonstrate a cache hit. Use local fakes, not paid provider calls.
- **Establish that checks actually ran.** A submitted command or silent wrapper exit is insufficient evidence. Verify the expected test summary, exit status and artifacts for the intended source commit. If a policy hook or expired execution lease refuses work, mark the check not run and inspect which operations executed before updating records or performing cleanup. Follow the local lease/approval rules; do not bypass a guard or assume another project's hook patterns and deadlines apply here.
- **Keep review inputs concrete.** Give a reviewer the exact diff/base/head, checks actually run, relevant contracts and a plain list of checks not run. An independent review, when available, should assess behavior and failure paths rather than inherit the author's conclusions. Reconcile findings before merge and update the PR description when the implementation changes. A review of an earlier head does not cover later edits; review never substitutes for current-head/current-base checks.

## Standalone continuity Python tests

The Linux `Other checks` job directly runs `python3 -B scripts/ci-continuity.py`
before expensive Go checks. The existing plan selects that job for standalone
`tools/continuity` and coordinator compatibility changes on both draft and ready
pull requests; the runner does not depend on BB plugin job selection. It also
runs whenever Linux Other checks is selected, including documentation-only
changes. Existing plan skips for duplicate runs remain unchanged.

The runner reuses the projection suite and canonical WORK, coverage and extraction
compatibility suites, in separate interpreters to isolate source and archive
imports. It uses the existing fictional environment helper, passes no provider,
BB identity or built runtime binary through, and fails on empty discovery, an
entirely skipped suite, import/assertion failure or timeout. It neither installs
packages nor invokes a BB CLI. Plugin archive compatibility tests read local
packaged source as before; that is separate from relying on the plugin job to
execute them. The plugin wrapper retains its broader existing coordinator tests.

Local invocation is the same command with Python 3.9+ on macOS/Linux. The added
CI path is native Linux execution, not macOS/Windows or installed/live acceptance.
The required Build and test names already depend on Other checks, so failure of
this step blocks those gates without changing gate or branch-protection policy.

## Manual memory source commands

Run `go test ./cmd/looptender -run '^TestMemory' -count=1` for the native preview
and bridge fixtures. `python3 -B scripts/ci-continuity.py` also discovers
`tools/continuity/tests/test_memory.py` through the existing standalone suite;
there is no additional CI runner or dependency on BB plugin selection. Python
fixtures reuse the canonical projection fixture and test exact current and
checkpoint-removed ID/field coverage, equal-count substitution, rendered omission,
closed unaccepted work, missing evidence, holds, unknown outcomes, read-only IO,
private-file refusal and whole-output overflow.

Native fixtures check exact registry/config reference sets, missing versus empty
inventory, retained duplicate references, base config identity, unchanged files,
fixed argv, Python isolation, missing interpreter/source, bounded output and
timeout, nonzero exit with success-shaped output, and zero exit without complete
evidence. Real-source bridge fixtures exercise empty canonical WORK as unknown.
Trusted source execution is not a security boundary for hostile test code.

Record native macOS/Linux execution separately from compilation. Windows memory
commands explicitly refuse until their file/process boundary has native evidence.
These tests do not accept deployment, configured-loop completeness, provider
captures, automatic continuation, periodic execution, external-schedule cutover
or agent consumption of a brief. Apply the lifecycle review to the bounded child
process and report unsupported/unrun platforms; no services or schedulers are
installed by these tests.

Selected-config reader fixtures are named `TestCapturedConfigMemory*` and
`TestMemoryInventoryConfig*`. They exercise pure optional/null/empty validation,
raw and resolved byte bounds, original-spelling resolution, explicit selector
presence/default ambiguity, strict capture/platform refusal, ordered source and
binding drift, whole private output, and expected-ID refusal through both source
and packaged canonical execution. The native Windows storage step selects these
prefixes: pure parsing/injected refusal runs there, while native strict execution
and Python cases explicitly skip. The macOS subset names both exact test files;
selector omission controls and ready reader-only planning assertions keep them
selected. Linux's existing partition discovery covers the packages. Test
selection is not evidence that a hosted platform job has executed.

## Embedded memory resource checks

`scripts/generate-memory-resources.py --check` refuses source/generated drift;
`scripts/generate-memory-resources-test.py` tests deterministic bytes, every input
and output, missing fingerprint-only dependencies and new/dynamic imports. The
pure `internal/memoryresources` tests validate exact canonical bytes and reject
malformed/foreign manifests and ZIPs. These are artifact metadata checks, not a
second WORK validator. New local/dynamic or non-allowlisted stdlib dependencies
require review before the package inventory changes.

`TestMemoryPackageParentPolicy`, `TestMemoryPackageTempParentRefusals`,
`TestMemoryPackageExactTreeAndCleanup`, `TestMemoryPackageChangedTreeRefuses`,
`TestMemoryPackageIdentityRefusesReplacement`,
`TestMemoryPackageOutputWaitsForCleanup` and
`TestMemoryPackageSetupAvailabilityPreservesRows` use ordinary private files and
injected metadata/removal failures. They cover trusted-parent uid/mode/sticky
policy, missing/unknown/replaced roots and subdirectories, exact bounded tree
checks, no-follow source reads, cleanup-before-output and retained setup rows.
The unchanged bridge cases plus the strengthened isolation assertion test literal
argv and the fixed `runpy.run_path(..., run_name='__main__')` bootstrap.

`python3 -B scripts/smoke-memory-package.py /absolute/path/to/looptender` copies
an actual executable into a relocated read-only directory and runs its alias
without BB/provider executables, identity or a checkout on the child import path.
It checks exact public/private inspect and brief parity, legacy checkpoints,
whole-output limits, projection rule/evidence fingerprints and prior receipt
compatibility, import traps, explicit no-fallback and missing-interpreter setup.
Observation timestamps naturally differ between processes: the projection case
compares complete evidence/rule fingerprints and explicit retained semantics;
it does not claim byte-identical observation timestamps.

Checks run generation before Go builds, focused native staging fixtures on the
Linux/macOS Other checks jobs, and the artifact smoke beside existing binary
smoke checks. The release job also runs it against the unpacked Linux archive.
The Windows storage job selects pure resource validation and the unsupported
memory-command refusal; it does not claim Windows Python execution. These steps
are test selection, not a claim of a completed hosted run. Record exact-head
native execution separately from cross-compilation, actual package installation,
service/Undo acceptance and all-loop rollout. No Python provisioning, real
runtime/WORK edits or full config/FIFO/device suite is required by these fixtures.

## Capability and documentation review

Apply this review before checking off a roadmap item and before merging changes to behavior, setup, limitations or release availability. Repeat it after review fixes or release-scope changes affect those claims. It is part of delivery, not a periodic cleanup deferred until the end of the roadmap.

1. **Compare claims with the final implementation.** Read the affected README sections and linked setup, operations and integration guides alongside the changed code and tests. Confirm supported targets, defaults, prerequisites, controls, failure behavior and limitations. New capabilities must be discoverable; removed or narrowed behavior must not remain advertised. Record the reviewed sections and corrections in the PR, or explain why they remain accurate without edits.
2. **Check the path a user follows.** Verify install/version guidance, example command names and flags, config-path handling, provider login prerequisites, creation versus start, and relevant links. Use the intended artifact's help or a safe fixture where feasible; never turn a documentation check into an unapproved live model call, login change or production control action. State commands not exercised and why.
3. **Separate availability from evidence.** Confirm the published release/tag and package version before naming a latest release. Label source-only changes as unreleased, and separately identify plugin/client distribution, installed-loop versions, fixture execution and live acceptance. Updating a source checkout does not update a release artifact, package or running supervisor. Avoid duplicating detailed evidence; link the authoritative verification record.
4. **Reconcile the roadmap and changelog.** Link completed work to its implementation and applicable test/live evidence. Keep partial acceptance unchecked with its remaining work explicit. Update release notes when their promised contents change; a docs-only correction must not imply a feature shipped or passed live tests. Close or revise dependent claims if a prerequisite changes.
5. **Report the result and next gap.** The PR and milestone check-in should say what changed for users, where it is available, what verified it and what remains open. The PR template's documentation review is a concrete record of this check, not an automatic correctness test. Missing evidence stays missing even when all documentation links and CI jobs pass.

Ownership reporting regression tests use a disposable authenticated diagnostic endpoint. They publish an actual first-claim adoption before querying, so an already-current daemon must be reported as continuing without depending on poll timing. Older claims, competing startup identities, transfers, and unknown, malformed or newer snapshots remain covered; reporting must not alter control state or grant authority. The existing daemon survival and later-takeover lifecycle tests remain separate.

The two quota JavaScript consumer fixtures retain their five-second subprocess
execution deadline and decoder assertions. Their test-only diagnostics report
launch, JavaScript entry, assertion completion and process settlement separately,
with the same child's validated version and fixed exit/context fields. Retained
output is capped at 4 KiB per stream and raw child output is not printed.
Success requires assertion completion and a clean zero exit; a completion tag alone cannot pass.
Finite owned-process controls distinguish assertion, deadline, launch and POSIX
signal outcomes. These diagnostics do not establish the cause of an earlier CI
termination or change production quota behavior. The deadline cancels the owned
child; it is not a hard bound on operating-system process/pipe settlement.

## Lifecycle and platform review

Apply these checks when changing runners, stop commands, service integrations, installers or platform UI. They are review requirements, not claims that current implementations satisfy every case.

- **Prove process identity before stopping it.** A PID file and a successful liveness check establish neither ownership nor creation identity. Persisted wall-clock timestamps and command basenames alone are insufficient. Use native process identity/creation evidence or an authenticated owned control channel, and account for the race between validation and signalling. Unknown or mismatched identity must refuse destructive control. Test stale records left by abrupt termination, a live unrelated process at the recorded PID, legacy records lacking identity, and identity changes during inspection. Tests must use owned disposable processes or injected identities; never signal arbitrary host PIDs.
- **Consume machine interfaces.** Prefer native APIs or documented structured command fields to human-oriented output. Do not infer state from translated status words or decode a displayed path as if it were lossless. Where command output carries paths, round-trip a temporary path containing Latin accents, CJK characters and spaces. Include malformed/partial responses and the real encoding/localization failure shapes in fixtures.
- **Make regression fixtures fail before the fix.** Record which assertion reproduces the old behavior and run it against the pre-fix implementation when feasible. A fake that only returns idealized JSON/English/safe ASCII can miss the defect. Keep realistic failures synthetic and free of real transcripts, hostnames, account paths and secrets; label unobserved assumptions explicitly.
- **Distinguish compilation from execution.** Identify the CI job that compiles platform-specific code and the tests it actually executes. Cross-compilation, native test execution, installer testing and live VM acceptance are separate evidence. State architecture, OS, source commit and what was not run. Use existing CI or disposable test hosts; do not infer Windows execution from a generic green PR check.
- **Verify user-visible behavior at its boundary.** Add a DOM/browser or native assertion for a changed UI action where supported. Request owner-only VM/desktop checks only when required evidence cannot be obtained independently, and leave them marked not run. If screenshots are needed, capture the relevant window and sanitize hostnames and other private metadata before sharing; do not commit raw desktop captures.
- **Exercise the deployment environment.** If PowerShell is part of the supported path, test the supported language mode and prefer cmdlets for operations that must work under constrained language. Do not assume arbitrary .NET method calls are available. When Windows PowerShell 5.1 is supported, use ASCII script source or an explicitly tested encoding; test non-ASCII data separately. Verify actual subprocess/pipe encoding and console availability instead of assuming UTF-8 or a particular code page. An installation that requests elevation must show an accessible approval prompt in a visible user-initiated flow; a hidden background process is not an acceptable interactive installer test. Record the test host's accessible paths and sharing restrictions rather than generalizing one VM's setup to all Windows hosts.
- **Describe dependency limits honestly.** A dependent change must say what users can do before its prerequisite is available. Keep implemented, tested, released, installed and live-verified claims separate. Recheck the current head against current main after integration; a passing earlier base does not close the review.

The runner now exercises owned cancellation with native subprocess fixtures: legacy and mismatched records, changed saved PIDs, stale acknowledgements, old requests after a new turn, wrapper death, descendant cancellation, and accented Latin/CJK paths. The legacy-record regression failed against the old implementation before the fix. macOS/Linux full-suite CI and the dedicated Windows job execute these tests. These checks do not certify live provider cancellation, abrupt-death descendant cleanup, or hostile runtime-file writers.

Whether a headless turn is running is decided by a lock, not a PID. The turn wrapper holds `turn.lock` from its start until it publishes its exit code, and the operating system releases it if the wrapper ends any other way. `Start` returns only once the wrapper holds it, and since v0.4.0 publication and finishing cleanup remain under that lock; a completed read waits until release. A fresh marker left by a crashed publisher or an older wrapper retains the bounded late-exit wait. So "running" means the lock is held. Fixtures cover a three-week-old record whose PID belongs to a live unrelated process (crashed), a held lock with no usable PID (running), a recorded exit code after lock release (finished; a held lock remains running even with exit present), a real wrapper killed with SIGKILL and its record then pointed at a live PID (crashed, Unix only), and a record from an older build, which is still judged by its PID. Both of `Start`'s waits are tested with a shortened limit: a held lock (refused, nothing changed, no process started) and a wrapper that never takes the lock (abandoned, crashed on every read, the next start runs), the second for the Antigravity runner too, which records the turn as not started. A binary on disk that answers with another wrapper label, and one that does not answer in time, are each refused with their own reason before anything is created, and the answer is kept until the file is replaced or changes. A check whose send is refused this way spends no send and no re-prompt over eight checks, reports once, and is shown by `status` and `doctor` (`TestARefusedStartSpendsNothingAndIsReportedOnce`, `TestStatusAndDoctorSayWhyNoTurnCanBeStarted`). A start that fails after the previous turn was set aside (a missing working directory) puts it back, and one that cannot put a file back says which and leaves the turn failed and incomplete, not finished and empty. A Cursor loop whose first turn was abandoned sends again. Unix-only fixtures cover a previous turn whose files cannot be cleared, both with a read-only directory and with one immovable file after others were already moved (refused, every file as it was, the turn still finished, the agent not run), a wrapper that takes the lock after `Start` gave up (it runs nothing), a wrapper kept alive for three seconds after publishing (the lock is already free), and two `Start` calls at once (the agents never overlap). Each of the first three was checked to fail on every run with its guard removed. Also covered: something unreadable in place of the exit code, a finishing marker a minute old, and an older build's record from before the machine started, with the machine's start injected and read for real once per platform. The Windows job runs the cross-platform cases natively. A real reboot was not run, and neither was an upgrade of a loop that was stuck.

### Release builds without cgo

`scripts/build-release.sh` builds every archive with `CGO_ENABLED=0`, so a macOS archive compiles a different file set from a local Mac build. For `./cmd/looptender` on `darwin/arm64` and `darwin/amd64` the differences are:

| Built only with cgo | Built instead without cgo | What a release archive does |
| --- | --- | --- |
| `internal/legacyretire/native_darwin.go` | `internal/legacyretire/native_other.go` | `legacy-retire` exits 1 with `legacy-retire requires the reviewed Darwin native backend; no action taken` before reading or writing any file; `Supported` is false and `Inspect`, `ArmNative` and `ArmExitObservation` return `ErrUnavailable`. |
| `tailscale.com/control/controlclient/sign_supported.go` and `github.com/tailscale/certstore` | `tailscale.com/control/controlclient/sign_unsupported.go` | Remote-device registration is unsigned, which is Tailscale's default unless a `MachineCertificateSubject` system policy names a keychain certificate. Looptender sets no such policy. |

`runtime/cgo` is also absent. The standard library's Darwin networking and user lookup compile the same files either way, because they call libSystem without cgo.

`scripts/ci-cgo-parity.py --check` (Linux, Other checks) lists both builds with `go list -deps` and fails when a cgo-only file has no entry and stated behaviour in its table, when a listed counterpart stops being compiled, or when `build-release.sh` builds without `CGO_ENABLED=0`; `scripts/ci-cgo-parity-test.py` holds its failing controls. On the macOS runner, `--smoke` runs a `CGO_ENABLED=0` build of the executable and requires the refusal above with no file written, and `TestReleaseBuildBackendRefusesEveryNativeCall` runs natively without cgo; the cgo build was checked to fail that smoke. `TestLegacyRetireReleaseBuildRefusesBeforeReadingOrWriting` covers the command on Linux. The macOS race suite still runs the cgo backend.

Building the macOS archives natively with cgo on macOS runners would ship the native backend, but needs a macOS job in the tag-triggered release workflow (which cannot be rehearsed), links against the runner's Xcode SDK so archives are no longer reproducible from Linux, needs `MACOSX_DEPLOYMENT_TARGET` pinned to Go's minimum macOS version and the notices script to list darwin modules with cgo, and leaves the archives as unsigned and unnotarized as before. No live retirement or archive-user acceptance depends on it today, so the archives stay without cgo.

### Daemon stop with an unavailable configuration file

The stop-only path (v0.4.0) reuses the existing adapter stop contract; it adds no PID signalling or process discovery. Unix command fixtures use a fictional BB target and stand-in executable, isolated runtime storage, and cancellation of only their own daemon. They exercise a moved or unreadable source, no continue sent, the structured last-read timestamp in state and log, session-claim contention followed by release, a transferred target, readable invalid content, dry runs, a failed stop retried at the control poll, and the ordinary interval after a completed stop. Config tests distinguish unreadable sources from changed and oversized readable files, including a changed primary alongside a missing fallback. A deterministic command fixture restores an unchanged or retargeted source after the preliminary eligibility check and proves the check under the tick lock refuses the retained configuration. Supervisor tests refuse a last-configuration check unless it is stop-only, before observing or sending. Monitor assertions cover the retry and control-change early-return paths so a pass is completed rather than read as sleep.

`TestLastConfigStopAdmissionRefusalEvents` additionally requires one redacted
incident record for held/unavailable locks, changed ownership, restored unchanged
or changed sources, transfer-target mismatch and an unreachable BB stop. Each
case preserves the previous completed check, counters, controls, owner lease and
prior history, with zero provider/probe/report work. Holding the incident lock
instead requires unchanged runtime bytes and one fixed diagnostic warning.
All fourteen cases failed without last-configuration admission journaling;
the corrected cases pass under race detection.

These are native fixture checks on macOS, not live BB/provider stop acceptance. The daemon command fixtures are Unix-only; cross-compilation does not establish Windows execution. No installed service restart, reboot, external scheduler or Linux/Windows native acceptance was run for this change. The existing process-identity contract and legacy/stale runner cases are unchanged. No UI action changes. Configuration-unavailable reporting and diagnostics have additional fixtures below. See the [operations limits](operations.md#when-the-configuration-file-is-unavailable). Record exact commands, source head, regression/mutation evidence and platform results in the review handoff.

### Recovery smoke and combined adoption schemas

The recovery smoke waits for completed held tick records, including collapsed
checks, rather than any incident sequence allocation. Daemon lifecycle and
refused-check records do not satisfy that wait. The synthetic Python regression
holds check publication behind lifecycle records for both awaiting-user and
completed holds, for one check and an additional ordinary interval, and requires
both crash and orderly restart paths to reach their intended checks. CI runs it
before the existing native recovery smoke; timeline, ownership, allowance,
notification, privacy and no-provider assertions remain unchanged.

Combined v0.4.0 goal-completion and incident schema changes use adoption
format 8. Format 7 and its goal-only fingerprint remain immutable. The combined
fingerprint covers both roots; adoption refuses both goal-only and earlier
incident-only format-7 candidates before validation/exec. Successful and invalid
configuration adoption fixtures advertise format 8, so the format guard cannot
hide a later validation regression. These are native local fixture checks and
platform compilation, not installed build adoption or live-provider acceptance.

### Configuration-unavailable reports and diagnostics

v0.4.0 records one attempted error report before delivery. Fixtures cover repeated passes with no in-memory timestamp (restart replay), a simulated crash between persistence and delivery, a failed state save that sends nothing, dry runs, a verified reload followed by a new outage, and a changed readable source that must not clear the episode. A delayed local HTTP receiver checks the persisted flag before accepting a request and verifies the two-second bound. Transport tests distinguish the one-attempt configuration cause from ordinary error retries. A saved-stop fixture verifies the stop reaches the stand-in before error delivery; pause fixtures show no ordinary provider access.

A live local daemon fixture verifies status and doctor wording, the panel need with its first timestamp even when its registered configuration path is gone, and a missing-path restart that fails without another report. Cross-platform daemoninfo fixtures round-trip and clear the optional timestamp over its authenticated loopback channel. These are local fixture checks, not an installed-service restart, reboot, real notification receipt, or live provider acceptance. No new process-control mechanism is added. Incident/timeline and notification-history formats are unchanged; optional private state and live-diagnostic fields carry the new evidence. Record exact head, platform, checks and unrun native acceptance in the review handoff.

## Stand-in executables in tests

Install any shell script a test executes with `internal/testexec`, not `os.WriteFile`: `testexec.Script(t, path, content)` for a script used by one test, `testexec.Shared` for content that many fixtures install unchanged. The content must begin with `#!/bin/sh`. In `cmd/looptender`, the `write` helper already does this for executable shell scripts.

The reason is a host behaviour, not style. macOS checks a file the first time it is executed and queues those checks across the whole machine, so the first run of a new script takes from half a second to many seconds while later runs take milliseconds. A test that writes a script and runs it under a deadline, a context timeout or a configured command timeout then fails when other tests are starting new scripts too, and passes alone. The helper runs the script once while the fixture is built, in a mode that exits before its body, so the cost is paid outside any deadline. On Linux and Windows it only writes the file.

To replace a script installed this way, call the helper again; never write through the path, because a shared script is a hard link. Scripts that are written but never executed, such as service-file fixtures, do not need it. Compiled programs go in a `testexec.Dir`; see below.

### Agent programs found on PATH

A route that names no `cli` runs the program `PATH` finds: `claude`, `codex` and the rest. On a developer's machine that is the real CLI, signed in to their own account. CI has none installed. A test that reaches one is then decided by that machine's account rather than by its fixture. `TestTimingUncertainBBUpdateWaitsForRepair` failed every time on one Mac and passed in CI because its probe of the loop's first route ran the real Claude Code. The reply carried a real usage reading, which replaced the fixture's. It failed only when the session ran on the default account (`CLAUDE_CONFIG_DIR` set but empty); another account's reply carried no reading.

In `cmd/looptender`, `newFixture` puts its stand-ins first on `PATH`. In every guarded package (next section), a guard program also comes first for each provider command, `sessionpipe` and `bb`. The guard records the call and exits 127, as a missing program would, and the package fails at the end and lists the calls. A test that needs one of these programs installs its own stand-in ahead of the guard. The guard is not installed on Windows, where these scripts do not run.

### Programs installed as .cmd files

On Windows, a program Looptender does not ship may be a `.cmd` file. Build its
`exec.Cmd` completely and call `winbatch.Quote(cmd)` last, just before the start:
code that replaces `SysProcAttr` afterwards drops the quoted line, and `cmd.Path`
is then `cmd.exe`. A refused command has `winbatch.ErrUnsafe` in `cmd.Err`, and
starting it returns that error. Report it as not started, never as unknown.
`TestEveryOutsideProgramIsQuotedOrListed` counts the starts in `cmd` and
`internal` that are built for Windows. It fails when a function has one that is
neither quoted nor on its list with a reason.

`testnpm.Install` writes a stand-in in the form npm uses, a `.cmd` that calls a
program with `%*`, and records the arguments and input that reach it. On macOS
and Linux it is a shell script.

### Device folders

A test must not read or write the Looptender, Claude, Codex or BB data of the computer it runs on. One that reads it passes or fails by what that computer holds, and can pass on a Mac with saved accounts and fail in CI.

Every package whose tests can resolve one of those folders has a `TestMain` that calls `testhome.Main`, or `testhome.Isolate` and `Finish` when it has other setup. The guard:

- replaces the home folder (on Windows also `APPDATA` and `LOCALAPPDATA`) with an empty private one, and clears the variables that name a state, accounts, routes, registry, session, memory or provider folder;
- makes that home read-only, so on macOS and Linux a write to a default folder fails in the test that made it, with `home-a-test-must-replace-before-writing` in the path. Anything found there at the end also fails the package, which covers Windows and a test run as root;
- keeps the Go build and module caches, so a test may still build a program.

The guard also owns the folders a `TestMain` needs. `guard.Folder(prefix)` makes one inside the guard's own temporary folder, and `Finish` removes it. A test that runs its own test program again starts that `TestMain` in a child, and a child often never reaches its cleanup: it stops at a flag it does not know, calls `os.Exit`, or is killed. The child therefore makes its folders inside its parent's, and the parent removes them. `TestFoldersMadeWithoutATestAreRemoved` refuses `os.MkdirTemp` or `os.CreateTemp` in the shared temporary folder from a test function that is not given the test. For the same reason, a test that is also its own child calls `t.TempDir()` only after the child's branch.

A read of a default folder finds nothing, as in CI. It is not reported by itself. A test that needs content there sets its own folder.

`TestEveryPackageThatResolvesDeviceFoldersIsGuarded` fails when a package that depends on `internal/userdir` or `internal/accounts` has no guard. A test meant to use the real device is opt-in and calls `testhome.UseDevice(t)` after its opt-in check, as `TestLiveClaudeTurn` and `TestLiveModelOnFixtureDay` do.

The guard does not cover a path that is not found through the environment. Claude Code project settings are looked up from the working directory to the root, so a test that runs that lookup in a checkout under the home folder reads the real `~/.claude/settings.json`. Such a test changes to a temporary folder first. Settings managed by an administrator have fixed paths outside the home; `cmd/looptender` and `internal/supervise` replace them in `TestMain`.

### Executables that tests run

A test that creates an executable and runs it is exposed to one more host behaviour: **macOS can refuse a file it has not run before, and a refusal kills the process as it starts.** The caller sees `signal: killed` with no deadline of its own involved. It happens on a busy machine, and it was behind a day of reports of tests that failed once and then passed.

The evidence is in the system log. The kernel says which file it refused, and the policy daemon says why:

```text
kernel: (AppleSystemPolicy) ASP: Security policy would not allow process: 55465, /private/var/folders/…/T/TestScenarioUpgradeFromEachReleasev0.1.0…/001/bin/claude
syspolicyd: [com.apple.syspolicy.exec:default] Couldn't find a cached target for <private> during malware scan
```

Find them with `/usr/bin/log show --last 1h --predicate 'eventMessage CONTAINS "Security policy would not allow process"'`. Write the full path: in zsh, plain `log` is a shell builtin that takes these arguments and prints nothing useful, which hides the evidence. It is not memory pressure: the same log held no `memorystatus` or Jetsam kill, only non-fatal limit notes for unrelated applications. And no test signals a process by a saved ID.

On the day this was found, with nine lanes testing on one machine, the two and a half hours the log still held (21:38 to 00:00) had 166 refusals:

| Refused file | Count | Whose |
| --- | --- | --- |
| scenario stand-ins (`bb`, `claude`, `codex`), linked into a new directory for every scenario | 62 | `internal/scenario`, before the change below |
| `launcher`, built into a new temporary directory | 80 | a test suite not yet on `main` |
| `npx-cli.js` | 16 | not a keepgoing test: another tool's Node installation under the home directory |
| `fictional keepgoing`, a script written into a new directory per test | 3 | `integrations/macos` Swift tests |
| a defined-agent stand-in, two stand-ins in review scratch directories, the shared scenario directory during its own first runs | 7 | |
| any script installed with `testexec.Script` or `testexec.Shared` | 0 | `cmd/keepgoing`, `internal/adapter/*`, `internal/probe`, `internal/supervise` |

The last row is the point: suites that run each new file once while building the fixture were not refused during a test, although they ran all day. A refusal lands on whoever runs a file first.

**The rule.** Do not let a test be the first to run a file, and do not create a new path for the same program in every test. `internal/testexec` has both halves:

- `testexec.Script` and `testexec.Shared` for shell scripts, as above. Their first run now retries a launch that was ended by a signal; a first run that ends on its own with a non-zero exit fails the installation, because the guard always exits 0.
- `testexec.Dir` for compiled programs: one directory for a whole test binary, created in `TestMain` or once per test that builds something. `Build` compiles a Go package into it (a build gets five minutes), `Alias` gives a program a second name, `Host` links one host command such as `git`, and each of them runs the new file once as it is added (`testexec.RunOnce`), retrying a launch ended by a signal up to 20 times. A launch refused as "text file busy" (Linux `ETXTBSY`: a process that another test forks just then still holds the handle that wrote the file, until it calls exec) is tried again for up to ten seconds and is not counted among the 20. Hand tests the directory's path; do not copy or link its files into a directory per test.
- A file still refused after 20 launches is reported as `ENVIRONMENT FAILURE: the host ended <path> by a signal on each of 20 launches`, naming the path. It is the host's failure and says nothing about the code under test.

**What uses it.** The scenario suite builds one directory with `bb`, `claude`, `codex`, `example-agent` and a link to `git`, and the `keepgoing` binary beside it, in `TestMain`; every scenario uses that directory as its whole `PATH`. Scenarios that watch or hold `git` commands put a second shared directory before it, with a stand-in `git` that is also run once in `TestMain`. Each used to copy that file for itself; on a busy Mac its first run could outlast the 10 seconds a check gives Git to list worktrees, and the scenario stopped in setup with "the repository did not list its worktrees in time". `TestStartBackgroundProcess` builds its two programs through it. The Swift client tests cannot use a Go helper, so their fixture does the same thing itself: the script gets the same first line, is run once, and a launch ended by a signal is retried.

Measured for the scenario suite with the old and new harness alternating for 17 minutes under a load average of 40 to 50:

| Harness | Failing runs | Refusals logged for its paths |
| --- | --- | --- |
| Stand-ins linked into a new directory per scenario | 4 of 40 | 20 |
| One shared directory, each file run once first | 0 of 40 | 0 |

Not covered: the two Python smoke scripts write their own stand-in scripts and run a freshly built binary, and do not retry; the Swift change was checked for syntax and by building the package here, and runs only in the macOS CI job (this machine has no XCTest); and nothing here was observed on Linux or Windows, where no such refusal is known.

## Scenario suite (T2)

`go test ./internal/scenario` drives the built binary through whole journeys. `TestMain` builds `cmd/looptender` and a stand-in for `bb`, `claude` and `codex` (`internal/scenario/standin`, a Go program, so no POSIX shell is needed); set `KEEPGOING_TEST_BINARY` to an absolute path to run the scenarios against another build. Every command runs as a separate process with an environment built from nothing: `PATH` holds only the stand-in and a link to `git`, `HOME` and the XDG directories are private, reports go to a local receiver that checks signatures, and `KEEPGOING_NET_PROBE_URL` (the variables are given their [earlier names](configuration.md#environment-variables) here, so the journeys also run against builds from before the rename and show those names still work) points at a local connectivity target that can answer, drop the connection, or redirect to a captive portal's sign-in page. Time comes from `tick --now` and `status --now`; nothing sleeps for timing and nothing reaches a real network, agent or model.

Every step records four things: what the stand-in agents were sent (`bb thread tell`, `bb thread retry`, `bb thread spawn` and headless turns, with the probes run alongside), the holds in force, the reports delivered, and what `status --json`, `timeline --json` and `runs --json` say. Invariants run after every step: a check that starts on a hold sends nothing; a check exits 0 and is the latest check in both `status` and `timeline`, the three commands agree on the control state, and `runs` records as many send attempts as the agents received. The stand-in agents react to what they are sent: a turn starts, and fails at once with a network error while the provider is unreachable. A failing scenario prints its journal.

**Stand-ins are run once before any scenario, from one shared directory**, built with `testexec.Dir`, because macOS can refuse a file it has not run before and kill the process as it starts. The cause, the log evidence and the measurements are under [executables that tests run](#executables-that-tests-run).

**A stand-in that is ended early is still an environment failure.** Each stand-in marks its start and its own end, and after every command the harness compares the two and reads the command's error output for a killed process. A difference stops the scenario with `ENVIRONMENT FAILURE`, naming the step, before any expectation about the product is evaluated: a check that loses its stand-in records that it could not observe, which is correct, and `status` keeps what it knew (for example the time a network outage began), but the scenario's next expectation would fail for a reason that has nothing to do with the product. Rerun; it is not a product result. `TestHarnessNoticesAStandInEndedEarly` covers the rule. A check can start a headless turn and return while its stand-in still runs, so before it compares, the harness waits up to 30 seconds for each headless turn of the loop and for each lane's turn to end. A turn that is still running then fails the scenario and is named. A stand-in killed during a lane's turn ends the turn without marking its own end, so it is still reported. `TestHarnessWaitsForALaneTheCheckStarted`, `TestHarnessBoundsItsWaitForALane` and `TestHarnessStillReportsALaneStandInEndedEarly` cover these. The same wait runs when a scenario ends, passed or failed, before its temporary folder is removed; `TestHarnessRemovesNoFolderBeforeItsLaneEnds` covers it. One cause was the harness's own: a stand-in told to kill keepgoing (`kill.<command>`) sent SIGKILL and exited at once, and because the kill lands asynchronously a dying keepgoing could still start its next `bb` command, which then lost its parent and died without marking its end (`TestFaultKilledCheck` failed this way about once in 40 runs under load). The stand-in now waits until keepgoing is gone before it exits.

**A test that starts a headless turn or a lane waits for its runner before its folder goes.** The runner is a process of its own and outlives the check that started it. If it still writes while the test's folder is being removed, the test fails with "directory not empty". `testturn.EndAtCleanup` (`internal/testturn`), called right after the folder is created, waits up to 30 seconds at the end of the test for every turn the test started, and names a turn that does not end. It waits for the runner process as well as the turn's recorded end, because after a loop's own turn the runner records a wake hint in the loop's state folder once the end is recorded. The scenario world and the shared setups in `cmd/looptender`, `internal/supervise` and `internal/adapter/conformance` call it. A test that keeps a turn running on purpose must end it in a cleanup registered after this call, which then runs first.

Scenarios:

- `TestScenarioFirstLoop`: `init`, a disabled check that runs no `bb` command, `enable`, a wake with the task, a working agent left alone, a wake after progress, the agent's own `complete` with one `complete` report, and completed checks that query nothing.
- `TestScenarioOutage`, at 20 minutes, 4 hours, 3 days and 3 weeks: the network drops mid-turn while a child works, BB retries and gives up, the host sleeps so checks run irregularly or not at all, the network returns behind a captive portal, the portal clears and the work completes. At each length the suite checks both settings of `bb.children.retry_errored`. On the first check back online, enabled recovery retries the child once and then the parent once. By default, the child stays in error. The parent gets one retry followed by one automatic notice reporting one failed child and none running, without the task. Both paths recover without a person. The suite checks every send in order through completion, allowing only the initial wake and those recovery sends.
- `TestScenarioOutageHungTurn`: the same outage with a turn that never fails, because the host sleeps mid-request and BB still shows it active. A session that looks stalled while offline is neither nudged nor held, and once the network is back it is not nudged for the time it could not work.
- `TestScenarioNetworkCutRehearsal`: the legs of the [network-cut live check](live-network-cut.md) (an idle loop with a reply waiting, a failed turn with lanes retried and left alone, a pause and a stop during the cut), read by the same judge as the live run. `TestScenarioNetworkCutRehearsalFailsWithoutTheCheck` turns the connectivity check off and requires the judge to fail the run. `TestScenarioNetworkCutRunJudgesEveryLeg` drives the same legs through [`networkcut run`](live-network-cut.md#run-the-legs-with-one-command), the one command for the live check, which waits for the first check that waits for the network before it restores it; `TestScenarioNetworkCutRunStopsALoopThatSendsIntoTheOutage` requires that command to stop a leg whose loop sends during the cut. `TestScenarioNetworkCutRunReadsTheRealDoctor` gives that command's readiness rule the real `doctor --json` output with the connectivity check reached, not reached and off, so rewording doctor's `network.check` message fails a test instead of a live run.
- `TestScenarioDeclinedRetryNotice`: a BB turn fails while the provider still announces a retry. With nothing saying the retry is dead the notice is waited out; with a decline recorded by BB's retry plugin the next check retries the failed turn, without a second copy of the prompt.
- `TestScenarioLimitHandoffSwitchBack`: a limit that resets within `wait_if_reset_within` is waited out with nothing sent or probed; one that resets in five hours hands off to a BB fallback on another account after an exact probe of its model, with the model switch before the brief and one `handoff` report; the fallback works while the primary is left alone and unprobed, and redundancy is reported `degraded`; a fallback turn that finishes before the reset is woken, not switched; after the reset the loop switches back after an exact probe of the primary, then reports `recovered`.
- `TestScenarioBBSwitchReturnWithLaneRecovery` and `TestScenarioBBSwitchReturnR9cNegativeControls`: rehearse the full BB switch-and-return journey through the built binary with `bb.children.retry_errored` (R9c) enabled on both primary and fallback routes. When the primary route hits a structured usage limit (with a five-hour reset) while a seen-working direct lane is errored, the loop hands off to the confirmed fallback without retrying the primary lane during handoff. On the fallback route, lane recovery retries a transiently errored direct lane by reference once (no message body, no double-retry while active or inside backoff) and skips restricted (`declined`) and unreadable (`unknown`) lanes, reporting `child_recovery`. Before reset, an idle fallback continues on the fallback; after reset, a limited primary probe keeps the loop on the fallback until a confirmed probe triggers `switch_back`, after which redundancy recovers and lane recovery works cleanly on the primary through completion. Negative controls verify that a provider refusal (policy block) continues on the primary up to ten refusals and holds (`awaitingUser`) without failover, a restriction (HTTP 403) holds immediately without failover, an unclassified `unknown` error retries the primary up to `max_reprompts` and holds without failover, and `pause` and `stop` win over switch, lane retry and return on the next check. Offline stand-in fixtures only; live BB and real account acceptance remain open.
- `TestScenarioAccountSwitch`, for headless Claude Code and Codex loops, with `switch_back` off (the default) and on: the v0.6.0 journey of switching accounts at a limit. The loop is set up as a person would: `accounts add` names two scratch account directories, `init --account` puts the first route on the first, and `fallbacks add --account --enable-handoff` adds the second; switch-back, which has no command, is turned on by editing `loop.switch_back` as the person would. The stand-in agent reads which account it runs on from `CLAUDE_CONFIG_DIR` or `CODEX_HOME`, records it with every turn and probe, and answers each account as its fixture says (`World.AccountMode`). The first check starts a turn on the first account and probes the second; the next resumes the same session. A turn that ends in a structured limit (Claude Code's `api_error_status` 429, Codex's `turn.failed` with `usage_limit_reached`) is followed by one handoff: an exact probe of the second account, a brief that carries the task in a new session there, one `handoff` report, and `status` naming the second account. Work continues in that session, and the first account is neither used nor probed while it is limited. After the first account's reset, with switch-back off the loop stays on the second account through four more checks over six hours and never probes the first; with it on, the next check probes the first account, resumes its own session with a brief, reports `switch_back`, and work continues there.
- `TestScenarioAccountSwitchNeverMoves`, for the same loops with switch-back on: a refused turn on the first account is continued in its own session, spaced, until ten refusals in a row hold the loop for a person with one `await_user` report; a restricted turn holds at once with one `await_user` report and nothing sent afterwards; an unknown error is re-prompted in the same session three times and then held. None of these probes or uses the second account. With a limit due to hand off, `pause` and `stop` win on the next check: nothing is sent or probed and the loop stays on the first account; after `resume` the paused loop makes the handoff the pause held back. Mutations that fail it: a refusal or a Codex restriction classed as a limit (the loop moves), and switch-back on in the default case (the loop returns).

  Both run the built binary for every command, with stand-in agents; nothing reaches a provider, a real account directory or a login. Fixture-level: the agents' answers (the limit, refusal, restriction and unknown results are the structured shapes the adapters parse, written by the stand-in, not seen from a provider), the reset (the fixture stops answering with a limit; neither CLI reports a reset time here), and time (`tick --now`). Not covered: the account router, which changes the subscription underneath one session without the loop seeing a limit; `TestRouterBBThreadAcrossALimit` in `cmd/looptender` runs the router and front against a stand-in provider for that. Also not covered: a BB loop moving accounts (BB has no per-thread account; `TestScenarioLimitHandoffSwitchBack` and `TestScenarioNewConversationHandoff` cover BB handoffs), Codex's own rate-limit read (the stand-in has no `app-server`), and a service-run daemon in place of `tick`.
- `TestScenarioLimitWhileChildrenWork`: the supervised conversation reaches its usage limit while a child it started is still working, and again with a child listing that cannot be read. Child work keeps an idle parent from being woken but does not hold back a parent in error: the loop moves to its confirmed fallback at the next check, and the child is never sent anything.
- `TestScenarioSchedulerDeathAndRestart`, with a stand-in scheduler that, like a BB automation, disables itself after three consecutive failing exits and treats exit 75 as success. First, BB cannot be reached for five checks: each exits 0 with outcome `failed` and sends nothing, the fourth, 15 minutes in, sends the only `error` report, and `status` counts them (`failedChecks` 1 to 5 since the first), so the scheduler keeps running; when BB is back the next check wakes the session, sends one `recovered` report if it is subscribed, and the count clears. Then the scheduler is moved to another BB thread: three checks are refused with exit 1 before any `bb` command runs, nothing is recorded or reported, and the scheduler disables itself. For three hours nothing runs, is sent or is reported, and `status` says the history is stale with the reason `no recent check; inspect the supervisor and its scheduler`. Restarted under the loop's own thread, the first check wakes the idle session once and the next leaves it to work: three wakes in the whole journey. Mutations that fail it: a failed check exiting 1 again, a failed-check count that never clears, a check that does not verify its owner, and a history that is never stale.
- `TestScenarioNewConversationHandoff`, for each answer `bb thread spawn` can give: created; created but the answer lost, then found by its title; refused with an invocation code, so the attempt is uncounted, recorded in `runs` as `adapter_error`, and the next fallback takes the loop in the same check; and created but not listed under its title, so the loop is held for a person with one `await_user` report, no other fallback is tried, held checks run no `bb` command, `resume` looks again and holds again, and once the title is restored `resume` settles it on the created thread. Every case checks that later checks never create a second conversation, the first prompt continues the primary, the permission mode is explicit, and the `handoff` report says `newThread` without the thread ID.
- `TestScenarioUpgradeFromEachRelease`, for v0.1.0 to v0.1.5: today's build runs on the state directory that release's own binary left behind (`internal/scenario/testdata/released/<version>/state`): a loop held for a person, with a wake and one re-prompt in its history. The first check honours the hold (no `bb` command, no send, no report), the note and the saved re-prompt count and last send time are intact, and for v0.1.3 and later the journal's earlier records are still in `timeline`. After `resume` the failed turn is retried once, the session is left to work, woken after progress, and completed: two sends in the whole journey, neither a repeat. `testdata/released/generate.sh` rebuilds the fixtures by checking out and building each tag and driving it through one journey against the stand-in `bb`; it needs the tags and a work directory outside the checkout. The fixtures hold no path and no real identifier; `control.json` and journal timestamps are the wall clock of the day they were generated.
- `TestScenarioUpgradeFromV040`: today's build runs on five loops the published v0.4.0 binary (state format 8) left behind, committed under `internal/scenario/testdata/released/v0.4.0/loops` with their configuration and prompt: a BB loop held for a person after a re-prompt, with a fallback and a goal at revision 2; a paused BB loop; a completed BB loop whose completion names its goal revision; a BB loop with a working session and no hold; and a headless Claude Code loop stopped by a person. For each, `validate` passes, the first check honours the hold or leaves the working session alone, sends nothing and leaves `control.json` byte for byte, the note and the send allowance are kept, and the incident journal stays at schema 15 with its earlier records. Then the held loop's `resume` is followed by exactly one retry of the failed turn, the paused loop's `resume` leaves the working session alone, and the goal and completion records still agree. `testdata/released/v0.4.0/generate.sh` rebuilds the fixtures: it downloads the v0.4.0 macOS arm64 archive (or takes a copy), checks it against the pinned archive and executable SHA-256, and drives that binary against the stand-ins in a work directory outside the checkout, replacing that directory with `/fictional/upgrade` in what it writes. `testdata/released/v0.4.0/upgrade-proof.sh <work-directory>` continues from that work directory on macOS (it runs `lsof`): a v0.4.0 daemon started from an install layout (`builds/<id>`, a `current` link), a backup, `current` moved to a build of the checkout, the daemon's adoption and refusal to move back, `validate`, `status`, `doctor`, `timeline` and checks on every loop, then the rollback: what v0.4.0 does without the backup, and the documented restore. It needs network access to GitHub and is not run in CI; the result is in [release verification](release-verification.md#v050-candidate-upgrade-from-v040-and-rollback).
- `TestScenarioUpgradeFromV050`: the same five loops as the published v0.5.0 binary (state format 11) left them, committed under `internal/scenario/testdata/released/v0.5.0/loops`, plus two more, with the same checks on each. `bb-queued` has a working session: after an hour with a message queued, the check skips the stall nudge, sends nothing and saves the skip (`queueDeferrals`, new in format 12). `headless-lanes` has a finished Looptender lane: checks leave its version 1 `lanes.json` byte for byte, `lanes list` shows the lane, and the first new lane writes the record as version 2 and keeps the old one. `TestScenarioAccountsCatalogFromV050` lists the schema 3 accounts catalog v0.5.0 wrote and checks that it is not rewritten. On Windows it reads a catalog the published Windows build wrote (`accounts-windows`, from `generate-windows-accounts.ps1`). Mutations that fail them: the skip not counted, a version 1 lanes record refused, a schema 3 catalog refused. `testdata/released/v0.5.0/generate.sh <empty-directory>` and `upgrade-proof.sh <same-directory> [new-executable]` work as for v0.4.0 and run on macOS arm64 and Linux amd64. With an executable, such as one unpacked from a release archive, the proof upgrades to that file; without one it builds the checkout. The scripts and the rollback check turn [load admission](operations.md#load-admission) off in their scratch homes, so a busy computer does not defer the wakes they expect. `lanes enable` is a person's step and is refused from an agent's session, so `generate.sh` writes the enabled, empty version 1 record itself; v0.5.0 then spawns and settles the lane. The committed copy leaves out the lane's worktree. Pull-request CI does not run the scripts; the results are in [release verification](release-verification.md#v050-to-main-upgrade-and-rollback). The v0.4.0 fixtures stay: they are the only ones in state format 8 and with a prompt at wake policy version 9, and no test shows them redundant.
- `TestScenarioFilesFromANewerBuild`: the rollback direction. Old releases cannot be built in CI, so this build plays the older one against files given a schema or record kind it does not know. With the incident journal one schema ahead, a check still retries the failed turn but exits 1 with `tick: incident history unavailable; check private state storage`, `timeline` exits 1 with its source unavailable, `pause` is saved with a warning and exit 1 and then holds, and the journal is left byte for byte. With a run graph holding an unknown record kind, the check does the same work with exit 0 and one warning, `runs` exits 1 with `graph: corrupt`, and the graph is left byte for byte. The same commands were run once by hand with the real v0.1.5 binary against a state directory today's source had written to; the messages matched and are recorded in [operations](operations.md#upgrading-and-rolling-back). Mutations that fail these two: a hold not honoured, saved counters dropped on load, an older journal discarded on upgrade, and a newer journal silently reset.
- `TestScenarioUnwritableStateDirectory` (macOS and Linux; it needs an ordinary user, because root can write a read-only directory): the state directory becomes read-only while the session is in error. Every check exits 1 and names the cause (`permission denied`). `status` still works, and `pause` fails with exit 1. `state.json`, `control.json`, the journal and the run graph are left byte for byte, and no temporary file is left. Once the directory is writable again, the next check retries the failed turn and counts it. The record of a send is saved before the send, with or without `limits.max_sends`, so it cannot be saved and nothing is sent. Before (v0.2.0), without a send allowance every check re-prompted and none was counted, so the re-prompt cap never ended in a hold: six checks, six retries.
- `TestScenarioNoRoomToWrite` (macOS and Linux), with an idle session and with one in error: the disk is full. The harness runs `keepgoing` with a zero file-size limit, under which creating a file works and writing into it fails with `file too large`, as on a full disk; the stand-ins lift the limit for themselves. Checks exit 1 naming the cause and send nothing, `pause` fails with exit 1, `status` works, no record changes or is truncated, and no temporary file is left. With room again, the next check wakes the idle session or retries the failed turn. Nothing is sent because the record of the send cannot be saved before it is made (see [a send recorded before it is made](operations.md#a-send-recorded-before-it-is-made)); on a full disk the BB log cursor also fails to save first, which makes the retry state unverified, so either alone keeps the send from being made. Mutations that fail these two: a control file written in place instead of replaced, a temporary file not removed, a check that could not be recorded exiting 0, and a send allowed through when its reservation could not be saved.
- `TestScenarioHeadlessOutage`, for headless Claude Code, Codex and Cursor (`agent`) at each outage length: the stand-in CLI's turns succeed, fail with the CLI's structured error (or Cursor's `connection/reconnecting` stream records), or print a captive portal's page, following the fake network. A broken turn, irregular checks, the portal and its clearing, then recovery by a re-prompt into the saved session (or, once held, by a person: `resume`, which starts a new bounded error episode). Every turn after the first resumes exactly the saved session and carries the task. `TestScenarioHeadlessOutageBudget` checks 12+ offline checks across hours against tight `max_reprompts` and `max_sends` caps without losing the saved session ID or spending budgets, and `TestScenarioHeadlessOutageHoldPrecedence` checks `pause` and `stop` precedence during an outage. The harness waits for each detached turn to end before it records the step. It replaces `cmd/keepgoing/offline_scenario_test.go`.
- `TestScenarioHeadlessFirstTurnFails`: the initial silent attempt is followed by an identity hold without another turn. Repeated checks and resume alone send nothing. Explicit session reset preserves the hold; after resume it permits one fresh attempt, whose missing identity holds again. `TestHeadlessMissingIdentityRefusesFreshReplay` also exercises direct-send refusal across adapter reconstruction and known-ID exact resume with fictional executables. Boundary fixtures cover running, crashed, malformed/oversized output, successful output without identity, abandoned-before-start, and unreadable turn records. These are offline fixtures, not evidence that a real provider created or recovered any conversation.
- `TestScenarioChildFailureNoticeAndReport`, with lane recovery off (the default): a conversation hands work to two children and waits. One fails while the other works: the owner gets one `child_error` report at once, carrying counts and no child identity, and the waiting conversation is told an hour after its last message with the notice alone (`[keepgoing:child-errors count=1 running=1]`, no task prompt). A re-failure 38 minutes after recovery says nothing; a failure 80 minutes after recovery is reported again and the notice ends the next ordinary wake, after the task. A third child that fails during a pause is neither observed nor reported until `resume`, when the first check reports it. At every step no child is sent anything, and over the whole journey the only `bb` commands naming a child read its status or pending interactions. Mutations that fail it: forgetting a recovered child at once, dropping the spacing of the notice-only wake, never adding the notice, and a pause that does not stop the check.
- `TestScenarioTwoSupervisorsOnOneLoop`: two callers for one loop. A check held in the middle of observing the session (the stand-in `bb` can hold `thread show` until the test releases it) makes a second check exit 75, `another tick holds the lock; skipping`, before it runs any `bb` command, and the session gets one wake. A second daemon exits 75, `another daemon is running for example-loop`. A check from another BB thread is refused with exit 1. After `enable --take-over` from that thread (which waits for the tick lock the old owner's daemon takes for each control poll), the daemon the old owner started stops by itself within seconds, sending nothing, and the new owner's daemon starts; a check from the old owner then does no work (exit 1 for its ownership, or 75 when the new daemon is in the middle of a check, because the tick lock is taken before ownership is checked). Mutations that fail it: no tick lock, no daemon lock, a daemon that ignores a takeover, and checks that do not verify their owner.
- `TestScenarioTwoLoopsOnOneSession`: two separately configured loops, each with its own state directory, are set up on one BB thread. Enabling the second is refused, naming the first, and succeeds with `--allow-second-loop` and a warning. Checked one after the other, the second sees the session working and sends nothing. Checked at the same moment (the first held at `thread show`), the second finds the session claimed, sends nothing and exits 75 naming the first; the session is woken once. The same holds the other way round. Unit tests in `internal/session`, `internal/supervise` (`session_claim_test.go`) and `cmd/keepgoing` (`sessions_test.go`) cover the rest: the claim is held from observing until sending (a test that releases it in between fails), a stuck holder is reported once and a stop goes past it, a daemon retries a skipped stop within one control poll, a too-open directory is made `0700`, a planted file or symlink makes the check act on nothing, two spellings of one directory on the case-insensitive macOS disk are one session, a leftover holder file is not believed (on Windows too, where the claim's lock and the process are each asked for, and a claim that cannot be examined is still believed), and degraded and recovered reports are retried until delivered.

- **The takeover incident** (`TestScenarioIncident*`, in `takeover_test.go` and `takeover_daemon_test.go`). Five changes reviewed one at a time (ownership follows a supervisor-made handoff, children follow it, the long limit wait is shown, the wake policy comes from the build, a running daemon adopts the installed build) run together on the incident they were made for: a coordinator loop on a BB thread, enabled from that thread so it owns the loop, with five direct children (two in error on its provider), a usage limit resetting in 132 hours, and one fallback that starts a new BB thread on another provider. The stand-in `bb` moves a child when asked (`thread update <child> --parent-thread <parent>`, recorded in `moves.jsonl` and shown in each step's `Moves`), and a number in a `kill.<command>` file lets that many calls through before the kill.
  - `TestScenarioIncidentTakeover`: one thread is created, once. The loop targets it, ownership moves to it (generation 2), all five children are moved to it and none is sent anything, and its first prompt says ownership follows and carries the counts (`5 direct child thread(s), 2 of them in error`). The `handoff` report names no thread. `resume`, `enable` and `retarget` from the coordinator are refused with the "moved with the supervisor's handoff" message and change nothing. For the 132 hours and after the reset, nothing is sent to the coordinator and nothing switches back.
  - `TestScenarioIncidentCrash`: the handoff check is killed after `bb thread spawn` answered, while the `handoff` report arrives (children already moved, nothing saved), between saving `state.json` and changing `control.json` (that state is rebuilt from the finished check's files, since no external command runs in between), and after the second of five parent changes. The next check converges on the same end state: no second thread, the owner never lost, each child moved once and only to the created thread.
  - `TestScenarioIncidentHolds`: a person's `pause`, `stop` or `await-user` before the handoff, after each of those crash points, and after the handoff. Held checks create, move, send and report nothing, leave the owner where it was, and leave an unrecorded creation unsettled. A stop reaches the created thread at every point after it was created, recorded or not. After `resume` the loop converges. `TestScenarioStopFindsTheUnrecordedThread` covers the stop's lookup by title: several threads listed under it are all stopped, none listed is not guessed at and the tick output says to stop it by hand, and a lookup that fails is made again by the next check.
  - `TestScenarioIncidentNoFallback`: the incident as it happened, with no fallback and no `report` section. Nothing is created, moved, sent or reported. `status --json` records the wait (`limit_failover_disabled`, `reportConfigured: false`, the reset and `resetIn`), `status` prints `LONG LIMIT WAIT` and `NOBODY WAS TOLD`, `doctor` gives `limit_wait` and `routes.single`, and the page's data (`api/v2/snapshot` from a read-only `panel --offline --idle 1m` it starts and stops, or `api/v1/dock` from `dock --offline` on Windows, read once) says `waiting_on_limit` and that nobody was told. This journey runs a few hours behind the wall clock, which doctor and the panel read.
  - `TestScenarioIncidentSwitchBack`: with switch-back on, the loop returns to the coordinator at the reset, after all six children (including one the created thread started) moved back. Ownership returns at generation 3, and the created thread's `resume` and `enable` are refused. When the check is killed in the middle of the moves back, which is before the brief, nothing was sent; the next check brings the moved children back first, then moves all six and sends the one brief.
  - `TestScenarioLanesMoveQuietlyOutAndBack` (in `lanes_quiet_test.go`): the stand-in `bb` shows and takes the parent-notification setting. Every lane has it off only while it moves. A return with lanes still working is killed during the first change; a paused check puts the setting back and moves nothing; after `resume` the return goes through.
  - `TestScenarioIncidentWakePolicy`: the prompt file is the first wording setup wrote (version 1). With a record of exactly that file, the first wake, the created thread's first prompt and a later wake carry the current wording and the task. With the record of a different file they carry the file exactly as written. `status` names the source.
  - `TestScenarioIncidentAdoptsInstalledBuild` (macOS and Linux; skipped with `-short`; its install tree is beside the package's sources, because the daemon refuses a launch path through a shared temporary directory such as `/tmp`, and with `CI` set a refusal of those directories fails the test instead of skipping it): a real background daemon on the wall clock, started from the coordinator's thread through a `current` link. A new build (the same source with another version label, linked once per package run with the same flags as the launched build, so it reuses its compiled packages, and copied into each test's own install tree) is installed just before the handoff check, in which two parent changes fail. The daemon hands off, follows the new owner and adopts the build as the same process, and the new build finishes the moves. A build that declares an older state format is then refused and the daemon carries on. Before the fix in the same change, this daemon refused every build installed after the handoff, because the candidate's `validate` ran as the thread that no longer owned the loop.

  [`TestAdoptionBuildsGiveEachTestItsOwnCopy`](../internal/scenario/takeover_daemon_test.go) (#1245, Unix only, skipped with `-short`) checks that the shared build has no write bits and that only build B reports `fixture-installed`. Overwriting one fixture's B leaves both the shared binary and a second fixture's B byte-for-byte unchanged. This check runs `version` without starting a daemon.

  The incident scenarios take about 15 seconds together on a laptop (the daemon one about 6, plus one link step of `go build`, shared by both adoption tests). On Ubuntu under the race detector the two adoption tests took 16 to 33 seconds in runs 49687139370 and 49690200027, and 5 to 136 seconds in runs 49600369527 and 49618330964, when each compiled its installed build with `-trimpath` and so recompiled every package.

- **The armed incident with successor lanes** (round two; `successors_test.go`, `successors_disk_test.go`, `successors_daemon_test.go`). The incident on a single-route loop armed with `fallbacks arm` from its owner and given a child model, with blocked lanes on the old provider's limit, an idle lane, one waiting for a person and one already on codex. The stand-in's `thread spawn` takes `--parent-thread` (a successor joins its parent's listing) and records the provider, model and reasoning; `thread show` carries the provider, permission mode and environment; `hold.<command>` holds a check at its Nth such call while the test acts.
  - `TestScenarioArmedIncidentReplacesBlockedLanes` (H): the child's question holds the loop first (documented) and a person answers and resumes; then the created thread owns the loop and takes all five children, its first prompt carries the child and successor counts, and the next check creates exactly two successor lanes under it on codex with the child model, counted against `max_sends`; the other lanes are left alone.
  - `TestScenarioArmedIncidentSuccessorLimits` (I): a kill after a successor's spawn (found by its title, no duplicate); a kill before bb was asked with the request already marked (held for a person, `transfer replace-children --discard-pending-successor` and `resume`, the discarded attempt stays counted); seven blocked lanes and the cap of five; the lifetime cap; `max_sends` reached after one successor; a pause, stop or await-user written while a successor is being created (the pass ends, a stop reaches the created thread, `resume` completes it); and a stop with a successor created and not recorded, which the stop finds by its title and stops. `TestScenarioStopFindsAManualSuccessor` does the same for a successor a person's `transfer replace-children` created and did not record, whose parent is the loop's own thread.
  - `TestScenarioArmedIncidentOldLimitResets` (J): the old limit resets while the successors work, with lane recovery on for the takeover: BB retries one old lane by itself, the other stays in error, and nothing is sent to either; switch-back then returns ownership and all seven children, successors included, and no successor is ever created for a successor.
  - `TestFaultArmedIncidentFullDisk` (L, macOS and Linux): the state directory stops taking writes before the created thread's spawn, before the first parent change, before a successor's spawn, from the start of the successor pass, and under a pause. Nothing is asked of bb without its record, nothing is created twice, a hold is kept, and with room again the loop converges. The `disk_low` and `disk_critical` daemon records come from a real reading of the volume and cannot be driven by these fixtures; unit tests in `cmd/looptender` cover them.
  - `TestScenarioTransferWithMixedChildren` and `TestScenarioTransferInterruptedThenRecovered` (K): a cross-provider `transfer apply` moves every child whatever its provider and holds the loop; `transfer replace-children --dry-run` then `replace-children` create successors for exactly the two blocked lanes, once; after a person's `resume` with no supervisor, status flags the loop once its grace has passed and the first check clears it. An apply killed in the middle of the child moves is finished by `transfer recover --id`, each child moved once; a second recover does nothing. The first runs on the wall clock, which `replace-children` and the control times use.
  - `TestScenarioArmedIncidentAdoptsInstalledBuild` (M, macOS and Linux): a background daemon adopts a build installed just before the handoff, with the successor pass still to run; the new build creates exactly the two successor lanes; a build declaring an older state format is refused.

**A stand-in ended by a Unix signal.** `TestScenarioSignalTerminatedCommand` makes a private stand-in self-signal using its `kill.next` file. It opts out of the harness's unexpected-termination failure and requires an unverified read, no send, hold or report, a signal warning with unknown source/cause, and normal recovery without a repeated warning on the next check. `TestSignalExitOfABBCommandIsCounted` distinguishes the self-signal from adapter timeout/cancellation and ordinary exit; supervisor fixtures scope counts across repeated observations and reused adapters. Native Unix fixture evidence only; the diagnostic cannot identify a host or provider cause and is not emitted on Windows.

**Known failures.** When a selected scenario reaches a `World.Known` assertion, an expected failure logs `KNOWN FAILURE [<work>]`. An unexpected pass fails the scenario with `FIXED KNOWN FAILURE` until the marker is removed. List the failures with `go test ./internal/scenario -v -count=1 | grep 'KNOWN FAILURE'`.

Deliberately broken builds exercise selected assertions. For the handoff scenarios: treating an uncertain creation as refused (`bb`: return `ErrSpawnRefused` for a server error) fails the not-found case, which then hands the loop to the other fallback; skipping the model switch (`bb`: `Activate` does nothing) fails the handoff; ignoring the primary's reset time (`supervise`: `switchBackReady` never waits) fails the switch-back journey before the reset. For the first two: a completed loop that still queries its agent (`supervise`: drop `gate.Completed` from the hold check) fails both scenarios; ignoring BB's own retry (`decide`: never honour `Retrying`) fails the outage scenario at the retrying check; the outage scenario also rejects a duplicate notice, a wrong body, an appended task or a notice sent before the retry.

### Native scenario coverage (T4)

In a full [Checks run](../.github/workflows/checks.yml), Ubuntu runs the
scenario suite across four [race partitions](../scripts/ci-race.py).
The [macOS runner](../scripts/ci-macos-race.py) selects platform tests and
omits the scenario package. The Windows processes job selects four scenario steps
against the built CLI. [All six takeover journeys passed](https://github.com/looptender/looptender/actions/runs/50594809499/job/156116435917)
on `a4d1302e`.

- `TestScenarioIncidentTakeover`
- `TestScenarioIncidentNoFallback`
- `TestScenarioIncidentWakePolicy`
- `TestScenarioArmedIncidentReplacesBlockedLanes`
- `TestScenarioArmedIncidentOldLimitResets`
- `TestScenarioTransferWithMixedChildren`

The Windows harness sets `APPDATA` and `LOCALAPPDATA` under its temporary home.
These journeys need no check termination, unwritable directory or daemon.

On `2b8c6ef2` ([#1362](https://github.com/looptender/looptender/pull/1362)),
the **Run loop lifecycle scenarios on Windows** step passed in
[Windows access diagnostics (processes)](https://github.com/looptender/looptender/actions/runs/50633793055/job/156238389625).
The [test runner](../scripts/ci-go-test-ran.py) requires a pass for each of
these three journeys with stand-ins. A skipped or missing test fails the step.

- `TestScenarioFirstLoop` follows a disabled loop through enablement, wakes and completion.
- `TestScenarioSchedulerStops` checks the status warning and one report after a gap in checks.
- `TestScenarioStopLanesNow` stops the coordinator and active lanes immediately and leaves idle lanes alone.

The other two steps select [damaged-record scenarios](#fault-injection-t3).
[Windows access diagnostics (processes)](https://github.com/looptender/looptender/actions/runs/50606416798/job/156152679761)
ran and passed all eight cases on `0316b779`, when both commands still refused.

- Stop (#1352) runs all five cases of `TestFaultStopDamagedControl`.
- Pause (#1355) runs only the empty, truncated and garbage `control.json`
  cases of `TestFaultDamagedRecord`.

Since v0.7.0 both commands exit 0, leave the damaged bytes unchanged and save
the hold [outside the controls](configuration.md#holds-saved-outside-the-controls).
The cases require that a check then starts nothing and names the hold, and that
the hold is in the controls after a check with a healthy record. The [direct helper test](#damaged-control-freeze-fixtures-v040)
runs in a separate job. The full suite also runs weekly on
[Linux ARM](#native-linux-arm-run), and weekly on
[Windows](#full-suite-on-windows). A full macOS scenario run remains open.

### Full suite on Windows

The [Windows full suite workflow](../.github/workflows/windows-suite.yml) runs
every Go package on hosted `windows-2022` (x64, no race detector) on Sundays and
by hand. It is not a required check, and does not run on pull requests or in the
merge queue, so a new Windows failure can reach `main` and is then seen in the
next run. The required Windows jobs still run only named tests, and a few
packages whole. One of those is the Sessionpipe reader's
(`internal/adapter/sessionpipe`), under the race detector: its fixture event
files and stand-in command cover the file identity Windows gives (volume and
file index), a replaced and a rotated events file, the tier-0 refusal,
attention, and the wake's refusals. Before, those jobs ran only the package's
`.cmd` program test, so a Windows-only fault in the reader could pass every
required check. The [real-program check](#sessionpipe-the-real-program-in-a-scratch-home)
on Windows is a separate workflow and is not required.

- **Four jobs.** `cmd/looptender`, `internal/scenario` and `internal/supervise`
  have a job each. The `packages` job runs every other package, one at a time, so
  a new package joins it without an edit. A job fails if one of the three named
  packages is gone, or if `go list` leaves out a folder that has a test file.
- **What fails a job.** A failed or unfinished test, a package that does not
  build or gives no result, or no test run at all.
- **What it reports.** Each job adds its passed, failed and skipped top-level
  tests to the run summary, and the names of the failed ones.
- **Setup.** An LF checkout, and the `PATH` a default Git for Windows install
  gives, with no `sh`. It restores the Go cache saved on `main` and saves none.

To run it by hand: `gh workflow run windows-suite.yml`.

**Proof, 2026-12-25.** Both runs came from temporary branches, since deleted, that
added only a push trigger to this workflow, and the control one failing test.

[Run 51698909578](https://github.com/looptender/looptender/actions/runs/51698909578) passed: 5,719 of 6,003 top-level tests passed,
284 were skipped and none failed, the same counts as the sixth run below.

| Job | Passed | Skipped | Failed | Job time |
| --- | ---: | ---: | ---: | ---: |
| [command](https://github.com/looptender/looptender/actions/runs/51698909578/job/159815270615) | 1,951 | 212 | 0 | 18 min 41 s |
| [packages](https://github.com/looptender/looptender/actions/runs/51698909578/job/159815270998) | 2,811 | 68 | 0 | 10 min 23 s |
| [scenario](https://github.com/looptender/looptender/actions/runs/51698909578/job/159815270999) | 79 | 1 | 0 | 9 min 17 s |
| [supervise](https://github.com/looptender/looptender/actions/runs/51698909578/job/159815270980) | 878 | 3 | 0 | 8 min 41 s |

Each job has a limit of 60 minutes.

[Run 51698913360](https://github.com/looptender/looptender/actions/runs/51698913360) is the control. Its one deliberately failing test,
in `internal/decide`, failed the `packages` job and the run, and the summary named it.
The `scenario` job failed too, which was not planned (next paragraph).

**That failure is fixed.** `TestScenarioNoLaneStartsOnAnotherSpentRoute` stopped with
`ENVIRONMENT FAILURE`, which could happen on any system. Its check starts a lane and
returns while the lane's stand-in still runs, and the harness took that for a stand-in
ended early. `TestFaultDamagedLanesRecord` and `TestFaultDamagedUsageLimit` start a lane
the same way. The harness now waits, for up to 30 seconds, for a lane's turn to end
before it compares.

**The weekly trigger works.** The first scheduled run, [run 52104403131](https://github.com/looptender/looptender/actions/runs/52104403131)
(2026-12-27, `main` at `b3c58ddd0`), passed: 5,760 of 6,043 top-level tests passed,
283 were skipped and none failed. The slowest job took 15 min 28 s.

**The runs before it.** Temporary workflows ran the suite first, in 21 parallel
jobs. In the last of them no test failed. Green jobs do not show that: they
recorded results instead of failing.

| Run | Source | Passed | Skipped | Failed | Top-level tests |
| --- | --- | ---: | ---: | ---: | ---: |
| [First, 2026-12-24](https://github.com/looptender/looptender/actions/runs/51619789238) | `4004b8df4` | 5,486 | 248 | 225 | 5,959 |
| [Second](https://github.com/looptender/looptender/actions/runs/51656939537) | `47754c625`: #1533 and #1535 together | 5,639 | 253 | 94 | 5,986 |
| [Third](https://github.com/looptender/looptender/actions/runs/51659756240) | `07970a1c1`: the second, with the fixes for seven more causes | 5,686 | 253 | 51 | 5,990 |
| [Fourth](https://github.com/looptender/looptender/actions/runs/51662131954) | `350aaba2b`: the third, with second faults fixed in three tests | 5,689 | 253 | 48 | 5,990 |
| [Fifth](https://github.com/looptender/looptender/actions/runs/51669049773) | `0a68d92a7`: the fourth, with two defects and the remaining test faults fixed, and unsupported behaviour skipped | 5,712 | 284 | 0 | 5,996 |
| [Sixth](https://github.com/looptender/looptender/actions/runs/51675439178) | `257f2aa68`: the fifth, with `main` after #1535 merged and exact batch file arguments | 5,719 | 284 | 0 | 6,003 |

The first three runs had Git's `sh` on the `PATH`. The later ones had the `PATH` that a
default Git for Windows install gives, with no `sh`. No test failed because of it.

Compared by exact test name, 136 of the first 225 no longer failed in the second
run: 130 passed and six were skipped. The other 89 still failed, and five tests
failed that had passed in the first run. No test newly failed in the third or the
later runs. All 48 failures of the fourth run also failed in the first.
Each failure of the second run has one cause:

| Cause | Failed | Fixed | Skipped |
| --- | ---: | ---: | ---: |
| Exit code or connection error after a process is killed | 13 | 13 | 0 |
| A path written into JSON or configuration text without escaping | 10 | 10 | 0 |
| The `.present` marker listed as an extra file, or a record deleted by hand without it | 9 | 9 | 0 |
| An open file or folder removed or renamed | 6 | 6 | 0 |
| Stand-in programs: no `.exe`, `/bin/bash`, a comma in a batch path | 5 | 5 | 0 |
| Process 1 used as a process that is always running | 2 | 2 | 0 |
| Two notes within one tick of the Windows clock | 1 | 1 | 0 |
| A different operating system error for the same mistake | 3 | 3 | 0 |
| File names: invalid characters, letter case | 2 | 2 | 0 |
| An accounts catalog that v0.5.0 wrote on Windows was needed | 1 | 1 | 0 |
| One-offs: only `HOME` set; a folder permission warning; Git resolving a relative worktree through a link | 3 | 3 | 0 |
| macOS paths in a fixture, first counted as unsupported | 2 | 2 | 0 |
| Unsupported: subscription switching ([Studio API](studio-api.md)) | 10 | 0 | 10 |
| Unsupported: background services, Telegram's included ([services](services.md), [Windows](windows.md#not-supported-on-windows)) | 9 | 0 | 9 |
| Unsupported at that commit: Studio, and the panel's socket and launch ([dock](dock.md), [Windows](windows.md#not-supported-on-windows)) | 10 | 0 | 10 |
| Unsupported: `usage-overhead` ([Windows](windows.md#not-supported-on-windows)) | 6 | 0 | 6 |
| Unsupported: approving a local claim ([operations](operations.md#local-claim-enrollment-unreleased-macos-and-linux)) | 1 | 0 | 1 |
| Unsupported: an owned schedule's leftover-process guard ([owned schedules](design/owned-schedules.md)) | 1 | 0 | 1 |
| **Total** | **94** | **57** | **37** |

Seven of the 37 skip only some of their subtests. One more test,
`TestUsageOverheadExportRefusesBindings`, passed before and is now skipped. It
expects a refusal, and on Windows `usage-overhead` refuses every file, so its pass
showed nothing. The subtests of `TestUsageOverheadExportRefusesInvalidPinnedCapture`
are skipped for the same reason.

Two of the causes were defects in Looptender, not in a test:

- **A claims folder that is not a folder.** Windows reports "not found" for a file
  below a plain file, and Looptender read that as "no record". It now counts a
  record as missing only if the nearest folder above it that exists really is a
  folder. `TestAFolderThatCannotHoldRecordsIsNotReadAsNoRecord` and
  `TestLaneOwnershipThatCannotBeConfirmedIsLeftAlone` cover it.
- **A person's batch file in some folders.** `cmd.exe` cut the path at a comma,
  semicolon, equals sign, ampersand, opening bracket or caret, and at a space when an argument
  had a space too. A `status_command` then read as unknown, and a `busy_command`
  as "not busy". Both now run, as do `resume_command` and `stop_command`.
  `cmd.exe` also ran what followed an `&` in an argument without a space, and
  replaced a variable such as `%TEMP%`. Each argument now arrives exactly, also in
  a program the batch file calls with `%*`, or the command is refused and nothing
  starts. `TestAnArgumentArrivesExactlyAndRunsNothing` covers it, and runs in the required
  Windows checks. The other programs Looptender starts are covered
  [above](#programs-installed-as-cmd-files).

The five that newly failed in the second run were faults in tests:

- Two lane tests claimed a lane for process 1, which Windows does not have. Since
  Looptender checks on Windows that a claim's process is still running, it
  rightly ignored the claim. They now use a process that is running.
- Two tests that simulate a crash left a claim's lock file open until Go's
  garbage collector closed it. Whether they passed depended on timing.
- One wrote two notes within one tick of the Windows clock, and the later note is
  ignored. It failed in some earlier runs too.

Use these helpers so that a test works on Windows:

- `internal/testpath`: `testpath.Abs("/example/project")` is unchanged on macOS
  and Linux and gains a drive on Windows. Use it wherever a path must be
  absolute. `testpath.InJSON(path)` is the path as JSON text contains it.
- `internal/testaccess`: `testaccess.Private(t, path)` checks for exactly `0600`
  or `0700` on macOS and Linux. On Windows it reads the access list, and fails
  when the path grants anyone more than its folder does.
  `testaccess.ReadOnlyFolder(t, dir)` makes a folder refuse new, removed and
  renamed files. On Windows it adds deny rules, and gives up the restore
  privilege while they stand. An administrator's shell, such as Git Bash on a
  hosted runner, can pass that privilege on, and it overrides the rules.
- `internal/testkill`: `testkill.Process(p)` kills a process so that its exit
  code is `testkill.Code`. Windows has no signals, and Go's own `Kill` gives exit
  code 1 there, the same as an ordinary failure.
  `testkill.ConnectionEnded(err)` accepts the end of a connection to a killed
  process, which Windows reports as a reset.
- `snapshottest.Files(t, dir)` lists a folder without the empty `.present` marker
  of a record that is there. Delete a record with `snapshot.Remove`, which
  removes its marker too.

Skip a test on Windows only for a behaviour documented as unsupported, and name
it in the skip message.

## Fault injection (T3)

`go test ./internal/scenario -run TestFault` breaks the supervisor on purpose, on the built binary, and checks what a restart does.

**Killed partway through a check** (`TestFaultKilledCheck`). A check records each send in `sends.json` before making it, and saves the rest of what it did at its end: `state.json`, then the run graph, the run log and the incident journal. The stand-in `bb` can kill the `keepgoing` process that called it once a command has answered (`kill.<command>` in its directory) or just before the command does anything (`killbefore.<command>`), and the webhook receiver can kill it while a report is arriving. So a kill can be placed just before a send, right after it and before anything else was saved, or after `state.json` and during a report. The restart runs one minute later.

| Killed | The restart | |
| --- | --- | --- |
| while observing, before anything is written | does the interrupted check: one turn retry, counted | enforced |
| right after a turn retry | waits out the backoff and counts the interrupted retry, found as a recorded send with no recorded outcome | enforced |
| right after a stop | sends the stop again, once (it cannot tell a stop made from one recorded and not made, and a second stop is harmless); the stop hold is kept | enforced |
| just before a stop is made | makes the stop; the stop hold is kept | enforced |
| right after a handoff brief | holds for a person (`a handoff brief to <fallback> may have been delivered ...`) and sends nothing to either conversation | enforced |
| right after a switch-back brief | holds for a person (`a switch-back brief to the primary may have been delivered ...`), does not wake the fallback and does not brief the primary again | enforced |
| right after a handoff brief, with two fallbacks, then `resume`, or `retarget` to the briefed fallback and `resume` (`TestFaultHandoffBriefKilledThenResumed`) | `resume` names the brief it settles and the route the loop continues on; the next check briefs no fallback, and the second fallback is never briefed | enforced |
| right after a send, with `max_sends` | the allowance already counts the interrupted send (it is reserved first) | enforced |
| while the report of a hold is delivered | keeps the hold, sends nothing, runs no `bb` command, does not report again (the hold is saved first) | enforced |
| while a report with no hold is delivered (a question on the thread) | sends nothing and does not report again | enforced |

Before (v0.2.0) the turn retry and the report were repeated, because a check saved what it did only at its end; each is now recorded in `sends.json` before it is made, and a record with no saved outcome is counted as sent, or, for a brief that may have put the task on a second conversation, holds for a person (see [a send recorded before it is made](operations.md#a-send-recorded-before-it-is-made)). A new conversation's first prompt is covered by `TestScenarioNewConversationHandoff` and its own record. No case lost a hold or put the task on two conversations; held checks, dry runs and checks that cannot read `sends.json` settle no record, so a kill followed by a pause and a resume still holds (`TestASendRecordedWithoutAnOutcomeAtEachKillPoint`). Kills inside a single file write cannot be placed from outside; every record is replaced atomically (written to a temporary file, then renamed), so a kill leaves either the old record or the new one.

**A full disk partway through a check** (`TestFaultFullDisk`). The stand-in `bb` makes the state directory unwritable just before a command does anything (`readonly.<command>`) or once it has answered (`readonlyafter.<command>`), so every later record of that check fails as on a full disk; the directory is writable again before the next check.

| Unwritable from | The check | The next check | |
| --- | --- | --- | --- |
| just before observing, so before the record of a turn retry | sends nothing, exits 1 and says why | makes the retry, once | enforced |
| right after a turn retry, before the check is saved | made the retry, exits 1 and says why | counts it and does not repeat it inside the backoff | enforced |

In-process, `snapshot.InjectWriteFaults` (test binaries only) makes chosen writes fail with `ENOSPC` after a short write: `TestFullDisk*` in `internal/supervise` covers the record of a send, `state.json` after a send, a hold the check raises, a move of child threads, and that every record is left whole or old; `internal/snapshot`, `internal/adapter/runner` and `cmd/looptender` cover the write helpers (including a failed append while another appender arrives: its line is never cut), the saved session ID, `pause`/`stop`/`await-user`, the disk-space warnings, the daemon's once-per-episode report with free space hovering at each threshold, and build adoption waiting for room.

**Damaged records** (`TestFaultDamagedRecord`). Each record is emptied, cut in half or overwritten with bytes that are not JSON, then a check, `status` and `pause` run. The fixture checks that the damaged bytes are unchanged immediately after the check.

| Record | The check | `status` | `pause` |
| --- | --- | --- | --- |
| `control.json` | exits 1, sends nothing, names the file | exits 1, names the file and what to do, and prints what it can | exits 0. On macOS and Linux it persists a restrictive freeze; elsewhere it saves the pause outside the controls |
| `state.json` | exits 1, sends nothing, names the file | exits 1, names the file and what to do, and prints what it can | works |
| `sends.json`, `progress.json`, `health.json` | exits 0 with outcome `failed`, sends nothing, names the file | works | works |
| `incidents.json` | does its work, then exits 1: `incident history unavailable` (documented in [diagnostics](diagnostics.md)) | works | saves the change, warns, exits 1 |
| `deliveries.json`, `graph.json` | does its work, exits 0 | works | works |

On macOS and Linux, `pause` preserves the exact damaged bytes in a private
[freeze](operations.md#damaged-control-pause-freeze) with unknown authority.
Repeating it leaves the freeze byte-identical. Both `status` and `doctor --offline`
exit nonzero and report no supported repair, release or resume.

On other platforms there is no freeze, and `pause` is saved
[outside the controls](configuration.md#holds-saved-outside-the-controls).
There the test requires all of these:

- `pause` exits 0 and prints that the pause is saved. Its stderr has one line
  with the reason and one that says where the pause is, and nothing in it says
  that the pause was not saved.
- The damaged bytes are unchanged, also for the empty file.
- The next check exits 1, sends nothing and names the saved pause.
- Once a healthy `control.json` is back, the next check moves the pause into it
  and sends nothing, and the check after that still sends nothing.

This scenario never calls `stop`.

**Stop before any freeze.** In v0.6.0 (#1349),
[`TestFaultStopDamagedControl`](../internal/scenario/fault_test.go) runs the
built binary's `stop` directly on an empty file, truncated JSON, two garbage
inputs and a record with an invalid timestamp. Since v0.7.0 it requires exit 0,
`control.json: invalid control record` on stderr and one line that says where the
stop is saved. The original bytes, BB call log and send record stay unchanged.
The fixture observes no send, provider probe, connectivity check or report. It
then makes the same checks as for a pause above, on every platform.

The [legacy control decoder](../internal/control/local_wire.go) replaces
JSON decoding errors with fixed text. It retains the syntax or type error
class and offset where applicable, plus the expected Go type for a type
error. It discards the timestamp parse error. The exact decoder diagnostic assertion
above covers these `stop` cases only. It gives no guarantee for other record
decoders or commands. See the [frozen case](#damaged-control-freeze-fixtures-v040).

Mutations that fail these: a hold saved after its report instead of before, a damaged `state.json` read as a new loop, and a damaged `health.json` read as empty.

**Lanes and schedules.** The same damage, and kills around a
lane start, on the records added since the table above was written. The lane
is a stand-in Codex lane requested through a request file. The scheduled run
is a stand-in Claude Code session. No real agent, account or provider is used.

| Killed | Afterwards | |
| --- | --- | --- |
| the check, after a requested lane's turn started and before its outcome was saved (`TestFaultKilledLaneStart`) | the lane stays `unknown`, its turn ran once, three later checks never start it again, and it keeps its `--max-active` slot | enforced |
| the check, after the lane was recorded and before its turn started | the lane stays `unknown` and never runs; the request left behind is refused as a lane that already exists | enforced |
| the check, before the lane was recorded | nothing runs; the request is refused because its lane folder exists | enforced |
| `schedule tick`, while its session runs (`TestFaultKilledScheduleRun`) | the run is `unknown`, holds its schedule and is not run again by three later passes | enforced |

The first case is placed by holding the lock on the lanes record from the
test until the turn has started, so the check cannot save the outcome before
it is killed.

| Damaged | Check or pass | `status` | Other commands |
| --- | --- | --- | --- |
| `native-lanes/lanes.json` (`TestFaultDamagedLanesRecord`) | exits 0, sends nothing (`child status unverified`), starts no lane and names the file in a warning | works and names the file | `pause` works; `lanes list` and `lanes disable` exit 1 and name the file |
| a lane request file (`TestFaultDamagedLaneRequest`) | left alone while the loop is held; otherwise refused by name, removed and never started, as [documented](native-lanes.md#a-codex-coordinator-requests-the-supervisor-starts) | works and counts it as requested | `pause` works; `lanes list` names the file, then shows the refusal |
| `schedules.json`, which also holds every run record (`TestFaultDamagedSchedules`) | `schedule tick` exits 1, runs nothing and names the file | no loop reads it | `schedule list`, `show`, `history`, `enable`, `disable`, `run-now` and `reconcile` exit 1 and name the file |

The damaged bytes of `lanes.json` and `schedules.json` are unchanged after
every command. Once a good copy is put back, the unknown lane or run still
holds, and work that was waiting starts once.

Mutations that fail these: a damaged `lanes.json` or `schedules.json` read as
an empty record, a lane saved as `running` before its turn starts, no check
for an existing lane ID, an interrupted scheduled run requested again, and an
unreadable request skipped without a refusal.

**Records that guard spending, limits or permission.** For each,
what a missing file means, what a damaged one does, and the test that damages
it. "Fixed" means damage was read as nothing recorded before this change.

| Record | Missing | Damaged | |
| --- | --- | --- | --- |
| `usage-limit.json` (`TestFaultDamagedUsageLimit`, `TestADamagedUsageLimitIsKeptAndDecidesNothing`) | no limit recorded; lanes may start | no lane starts on any route; the check otherwise decides as it does without the file, and names it; bytes kept | fixed: a lane started, and the next check deleted or replaced the file |
| `permissions.jsonl` (`TestDamagedPermissionRecordsSendNoSecondAnswer`, `TestDamagedPermissionRecordsAnswerAndAskNothing`) | nothing asked or answered | the phone answers nothing and no notice is sent; bytes kept | fixed: a second answer was sent for a prompt whose first answer had an unknown outcome |
| `permission-gaps.json` (`TestDamagedPermissionGapsAreShownAndKept`) | every prompt reached the phone | `away status` says a prompt may be waiting; prompts are still sent; bytes kept | fixed: nothing was shown and the file was replaced |
| `metered-approvals.json` (`TestDamagedMeteredApprovalsStartNoMeteredTurn`) | no metered route is approved | the same, and `approve` and `withdraw` fail; bytes kept | already safe |
| `model-step.json`, `model-step-setting.json` (`TestADamagedModelStepRecordChangesNoModel`) | no step in force; step-down off | no model is changed either way; the check names the file; bytes kept until a person runs `model-step` again | already safe |
| `model-limit.json` (`TestADamagedModelLimitRecordStartsAgain`) | no usage limit without a reset was counted | the check names the file and the count starts again, so one more re-prompt is sent before a step; the file is replaced | new record |
| `model-switch.json` (`TestADamagedModelSwitchRecordChangesNoModel`) | no switch | no model is changed, timing stays, and the check and `status` name the file; bytes kept until a person moves it aside | new record |
| `limit-answer.json`, `usage-after-error.json` (`TestDamagedUnknownErrorRecordsMoveNothingAndAreKept`) | no answer; no reading taken yet | the error stays unknown, nothing moves, and no usage is read; the check names the file; bytes kept | new records |
| `unfamiliar-try.json` (`TestADamagedTryRecordCountsEveryReprompt`) | no re-prompt used yet | an unfamiliar error is re-prompted only if the episode had no re-prompt at all; the check names the file; bytes kept | new record |
| `wait.json` (`TestADamagedWaitRecordKeepsTheHold`) | an ordinary hold for a person | the same: the wait does not end by itself and a person resumes it; bytes kept | already safe |
| `admission.json` (`TestADamagedDeferralRecordDecidesNothing`) | no deferral shown | decides nothing: each check reads the load itself, then replaces or removes the file; the time the deferral began is lost | display only |
| `turned-away.json` (`TestADamagedTurnedAwayRecordReadsAsNone`) | no check was turned away | read as missing, so `status` can blame the scheduler for a hung check; the next turned-away check replaces it | display only |

Only `TestFaultDamagedUsageLimit` runs the built binary. The others are package
tests.

**Lanes on a spent route.** `TestScenarioNoLaneStartsOnAnotherSpentRoute`
runs the built binary: a healthy check on the loop's own route keeps another
route's limit, a lane requested there is refused with the reset, and a new
request starts at the reset. `TestASpentRouteStaysRecordedAfterAHandoff`,
`TestALimitOnAnotherRouteKeepsTheEarlierOne` and
`TestOnlyAHealthyCheckOfTheSameRouteClearsItsLimitEarly` cover the record, and
`TestCheckpointReviewRefusesASuccessorOnASpentRoute` and
`TestCheckpointConfirmRefusesASuccessorOnARouteSpentSinceTheReview` the
checkpoint's successor lane. They use stand-in agents, not a real provider limit.

**Records not covered here.** Other records that a check, `status`, `pause`,
`stop` or the schedule executor reads, from reading the source on 2026-12-24. "Covered elsewhere" means a package test damages the record, not
that it goes through the cases above. "No damage test found" means a search
of the tests found none.

| Record | Covered elsewhere | No damage test found |
| --- | --- | --- |
| Controls and holds | `archive.json`, `assignments.json`, `goal.json`, `own-question.json`, `person-threads.json`, `move-request.json`, `model-switch-request.json`, `provider-restrictions.json`, `account-holds.json`, `hold-notices.json`, `restriction-recorded.json`, session and project claims | `await-user.request` (only its size limit) |
| What a person or another loop left | `replies.json`, `pairs.json`, the away state (`state.json` in the away folder), `queue.jsonl` | `loop-messages.json`, `forwards-unrecorded.json`, `inbox.jsonl` |
| Sends, turns and spend | `turn-episode.json`, `hung-stop.json`, `send-window.json`, `spend.json`, `idle-repeat.json`, `early-checks.json`, `git-progress.json`, `git-unread.json`, the headless session ID | `model-step-note.json`, `usage-watch.json` and its setting, `agreement-sent.json`, `host-episode.json`, `limit-notice.json` |
| Lanes | `bb-successor-lanes.json`, `lane-models.json`, `lane-moves.json`, `lane-notices.json`, `lane-idle.json`, `lane-progress.json`, `lane-slots.json`, `lane-titles.json`, `request-seen.json` | `spawn.json`, `bb-lanes.json` |
| Kept mainly for display | `activity-rollup.json`, `probe-history.json`, `usage-ledger.json`, `wake-cache.json`, `error-evidence.json`, `unrecognized-shapes.json`, `unknown-errors.json`, `format-changes.json`, `route-account.json`, `model-switch-changes.json` | |
| Schedule executor | the standard route list | |

One of these is known to read damage as absence. A damaged
`request-seen.json` is replaced, so the 24 hours restart from the next
sighting; the date in the request still limits it. The file holds only first
sightings, not which requests were handled. The package tests in
`internal/nativelane/seen_test.go` put it through absent, empty, cut, not JSON,
newer version, oversized and unreadable: no lane starts twice, no refusal
repeats, and an expired request is still refused. What is lost is that a
waiting request rewritten with a later date gets a new 24 hours.

**Setup checks.** A fault scenario's setup relies on its first check to wake the session, and confirms it did (`setupWake`): action `wake` and one message to the session. A check that found the provider retry state unverified could not read what the stand-in `bb` serves (a `thread log` that failed gives exactly that), which is the host or the harness and not the step under test: it is run again a minute later, up to three checks in all, and then fails as `ENVIRONMENT FAILURE`. Any other answer fails the setup at once as `SETUP FAILURE`, with what the check said. The stand-in's `fail.<command>` file makes the next N calls of `bb thread <command>` fail, which is how `TestSetupWakeRunsAgainAfterAFailedRead` proves the retry.

**External-command timeouts** (`TestCommandTimeoutFaults` in `internal/scenario/command_timeout_faults_test.go`, [#1326](https://github.com/looptender/looptender/pull/1326)). Runs the built binary against stand-in fixtures that hang each external command past its time limit: BB observe (`bb thread show`, including preserving a stop hold), BB send (`bb thread tell`), fallback probes, Git progress fingerprinting and webhook reporting, asserting bounded completion, preserved holds and no duplicate sends or reports.

Coverage remains partial for records and command timeouts. The suite omits
kills inside writes, power loss, live timeout runs and a successful Stop on
damaged control.

## Nightly upstream canary (DR2)

The [nightly workflow](../.github/workflows/upstream-canary.yml) runs the
[canary](../scripts/upstream-canary.py) in project CI. It checks published
versions, CLI help, the ACP registry schema, offline contracts and
[the published sessionpipe program](#the-published-sessionpipe-in-the-nightly-canary). Run
`python3 -B -m unittest scripts/upstream-canary-test.py` to exercise the
[offline fixtures](../scripts/upstream-canary-test.py).

On 2026-12-20 the scheduled [Nightly upstream CLI and ACP canary](https://github.com/looptender/looptender/actions/runs/50624945323)
job succeeded on `cdd4d532` and opened [#1360](https://github.com/looptender/looptender/issues/1360)
for drift. Claude Code 2.1.353 was outside the recorded versions and its help
omitted `--max-turns`. The [Claude probe](../internal/adapter/runner/claude.go)
requests one turn with that option. Help output alone cannot establish
whether the CLI accepts or enforces it. Keep the turn limit in place.

**A flag missing from the help text (#1360).** For each required
Claude Code flag that `claude --help` does not list, the canary asks the
program's own argument parser. It runs `claude <flag> auth status --json`,
which reports the login state and starts no session. It compares three runs:

| Run | Expected |
| --- | --- |
| No flag | JSON with a true or false `loggedIn` |
| A made-up flag, in the same form | Nonzero exit, empty standard output |
| The flag being checked | Like the first: accepted. Like the second: refused |

The exit code alone does not decide it: a signed-out account and a refused
flag both exit 1. The JSON answer does, and error wording is never read. A
refused flag is drift. An accepted one is not, and the summary names it as
accepted but not listed. If the first two runs do not come out as expected,
or the third matches neither, the canary cannot tell and still reports drift.
The same holds for `-p`, which it never passes because that could start a turn.

These runs get only `PATH`, a scratch home and account folder, and an endpoint
address on the loopback interface where nothing should listen, so they have no
login and call no model. They show that the parser accepts a flag, not that
Claude Code enforces it.

**What opens the issue (#1360).** A new Claude Code comes out almost
daily, so a newer version alone does not need a person:

| Finding | Summary | Issue |
| --- | --- | --- |
| The published version is recorded | `ok` | Not opened, not held open |
| It is newer than every recorded version | `newer`: "newer than recorded, not tested" | Not opened, not held open |
| It is older than the newest recorded version and not recorded, or cannot be read as three numbers | `drift` | Opened or held open |
| A flag is refused or cannot be told, the schema changed, or a contract failed, did not build or matched no test | `drift` | Opened or held open |
| A check could not run | `unavailable` | Left as it is |
| The same check could not run in the previous run on that branch either | "could not run twice in a row" | Opened or held open |

"Newer" is never "tested". The recorded list, `doctor` and `adapter check` stay as
they are until the [device check](#the-real-claude-code-against-a-fake-endpoint)
passes on that version. If the flags were checked on another version than the
published one, or the contracts did not run, a newer version counts as
`unavailable`. Each run keeps its report as an artifact for 14 days, and the next
one reads it. Without one, the summary says there is no report to compare with.

**Building before testing (#1360).** The canary builds each contract's
tests first, within 300 seconds, and then runs them within 120 seconds. On
2026-12-24 the [scheduled run](https://github.com/looptender/looptender/actions/runs/51599732362)
on `da0cf3be` ran out of those 120 seconds. That commit had just changed `go.sum`,
so the run restored a Go cache warmed before the change and compiled the updated
modules inside the limit. With the same old cache, a [manual run](https://github.com/looptender/looptender/actions/runs/51612037859)
took 125.7 seconds to build the login tests and 0.3 seconds to run them. The report
gives the build and run time of each contract.

<a id="the-published-sessionpipe-in-the-nightly-canary"></a>

**The published sessionpipe.** Each night the canary installs `sessionpipe@latest`
from npm into a scratch folder, with install scripts off, and runs the
`TestRealProgram` tests of the [real-program check](#sessionpipe-the-real-program-in-a-scratch-home)
against it: the tier-0 file of a fictional session of each of ten harnesses,
and how sessionpipe answers a wake. A release is therefore checked the morning
after it is published, where the pull request workflow only checks the pinned
version. The tests get the program's path and must not skip; they get no
GitHub token. No real agent is run, and any wake goes only to a stand-in
program the test makes. The run sets `LOOPTENDER_SESSIONPIPE_PROGRAM_SERVICE`,
so a test that needs sessionpipe's control service may start it in its scratch
home.

| Finding | Summary | Issue |
| --- | --- | --- |
| The published version is on record as inspected and the tests pass | `ok` | Not opened, not held open |
| It is newer than every inspected version and the tests pass | `newer`: "the real-program tests passed against it; the record is unchanged" | Not opened, not held open |
| The tests fail, do not build or match no test, on any version | `drift`, naming the version and the failed tests | Opened or held open |
| It is older than the newest inspected version and not on record, or the record names no inspected version | `drift` | Opened or held open |
| npm could not be read, the program could not be installed or run, the tests ran out of time, or they ran on another version than the published one | `unavailable` | Left as it is, until it happens twice in a row |

A failure goes only to the canary's one existing issue, the way every other
check's does: no second issue, no other label, no message to anyone. A passing
newer version changes nothing in the repository. The tested-versions record,
the pin and what `adapter check --json` shows move only in a pull request,
after [the steps to move to a newer sessionpipe](#sessionpipe-the-real-program-in-a-scratch-home).
Doctor is not part of the nightly run, since its test requires the pinned
version.

On 2026-12-30 two manual runs showed both outcomes, with sessionpipe 0.22.1
published and on record. Neither ran from `main`, so neither could write to the
issue, and none was opened or changed.

| Run | Commit | `sessionpipe_program` | Overall |
| --- | --- | --- | --- |
| [Passing](https://github.com/looptender/looptender/actions/runs/52667047746) | `dfe7d1ed1`, the change | `ok`: installed 0.22.1, tests passed in 13.0 s | `ok` |
| [Control](https://github.com/looptender/looptender/actions/runs/52667093477) | `2a0ded164`, the change with the reader ignoring `turn.ended`, on a branch since deleted | `drift`: "the real-program tests failed against sessionpipe 0.22.1 (exit 1): TestRealProgramReadsEachHarnessItsFixturesCover, TestRealProgramTierZeroFileReadsAsEachState" | `drift` |

The job itself succeeded both times: the canary reports drift in its summary
and its issue and does not fail the run. A scheduled run, a version newer than
the record, and the issue write for a Sessionpipe failure have not been seen on
GitHub; the last two are covered by the canary's unit tests only.

**Manual runs.** A manual run writes to the issue only from `main` and only with
`sync_issue` ticked. On any other branch it never does, and it cannot cancel a run
on `main`.

The registry schema and offline contracts passed. The [ACP fixture](../internal/adapter/conformance/acp_generic_test.go)
exchanges `initialize` with a stand-in. The upstream checks used help for
login commands and did not sign in, call a model or contact a live ACP agent.
A clean scheduled run would verify automatic closure after drift. Manual runs can also sync the issue when `sync_issue` is enabled.

## Standard route list

The [route fixtures](routes.md#what-is-verified) cover resolution, supervisor
behavior and CLI edits. `TestStandardRouteAddNewConversation` checks preparation through Studio and
the shared route editor for Claude Code and Codex. A headless standard route
with `newConversation: true` is refused before preview and leaves the list
unchanged. Omitting the flag or setting it to false allows review and confirmation.

The [matched API tests](../cmd/looptender/studio_classic_parity_test.go)
compare the saved model name after review and confirmation in Studio and
the route editor the old page used, including `example-org/example-model` on the standard list and a
loop’s own list. On each list, [Studio’s browser tests](https://github.com/looptender/looptender-studio/pull/101)
check that cancelling sends no confirmation. The
[updated fixture](https://github.com/looptender/looptender-studio/pull/102)
then reviews a different model containing a slash. It confirms the second
review once, checks that only the second model was saved and verifies that
its row is visible.
These offline checks do not exercise a live provider or two concurrent writers.

## Timing-sensitive tests

Eight causes were found behind intermittent failures. Six were reproduced on a machine before they were fixed. The slow Node start was seen only on a hosted macOS runner, and the last one only on hosted Windows runners. Use them when a test fails only sometimes.

- **A deadline that times the host, not the code.** macOS assesses a file the first time it is executed and serialises those assessments across the machine. A new shell script takes about half a second to start on an idle machine and many seconds when other processes are also starting new executables; later runs take milliseconds. CPU load alone does not reproduce this. Stand-in CLIs are therefore installed with `internal/testexec`, which runs each script once in a mode that exits before its body while the fixture is built, and hard-links scripts whose content is shared by many fixtures. Replace such a script with the same helper, never by writing through its path. New fixtures that execute a script under a deadline should use it. Compiled programs go in a `testexec.Dir`; scripts in service tests are not covered.
- **One deadline over a program's start and its work.** A test that runs a JavaScript program with Node waits for the operating system to load Node before any JavaScript runs. In [one macOS job](https://github.com/looptender/looptender/actions/runs/51201235969/job/158185064385), `TestQuotaProvenanceOldConsumersAndNativeFixture` was killed at its five-second limit before its first line of JavaScript, while later Node tests in the same job finished in under 0.3 seconds. It was the first test in that test process to run Node. On a development Mac, the first run of a new copy of the Node executable took about 1.2 seconds and later runs 0.03 seconds. That fits a first-run cost, but the hosted runner's log does not show what the system was doing, so the cause there is unproven. `runQuotaConsumer` now allows one minute until the script's entry marker arrives, then five seconds for the script. Its result names the part that was stopped (`stopped_during=start` or `script`) and gives `launch_elapsed` (until the system reported the program started) and `entry_elapsed` (until the marker), so another slow start shows which part was slow. Other Node scripts use `runNodeScript`, whose one-minute limit covers both parts.
- **A retry budget that is a deadline in disguise.** A fixed number of short retries measures how slow the filesystem is. Retry on the condition itself and let the test timeout bound a real hang. `TestCortexRegistryLockingAndConcurrency` gave each `cortex init` 40 tries, 5 ms apart, to find the registry lock free; on a hosted Windows runner under disk load it ran out in 2 of 1,200 runs although every refused command had correctly said to try again.
- **Two ready cases in one `select`.** Go chooses at random, so code that must not act after cancellation has to check the context when it receives the other event. `TestDaemonWaitNeverPollsAfterCancellation` holds a poll past several ticks to force both cases ready.
- **A reader blocking a writer on Windows.** An ordinary open handle prevents a file from being replaced. A polling test per record (`Test…SnapshotSavesWhileReadersPoll` for state, the send and progress ledgers, health, the incident and delivery journals, the registry and the daemon endpoint, plus `TestStateSnapshotSaveReplacesFileHeldByReader` and `TestTransferRecordReadsDoNotBlockControlOrStateSaves`) runs natively in the Windows job. The fallback for an unsupported rename and the reader's short retry are covered by injected error codes there, not by a real exFAT or network volume; the retry was added after the health polling test failed a read with access denied in two of five runs. A replacement can also outlast that retry: on a hosted Windows runner one save in a few thousand took 0.3 to 0.6 s, and for that whole time the record's name read as missing, so a read in about one run in thirty gave up as unavailable (seen as intermittent failures of `TestTransferRecordReadsDoNotBlockControlOrStateSaves`). That is the documented answer, never "missing", so on Windows the test now counts reads that end that wait (`errRecordBusy` in `readTransferRecord`) in its log. It fails on any other failed read, a torn or undecodable one included, on a read that returns a missing or wrong record, on a save that fails, on a run where either record was not read at least eight times while saves were being made, and on a read that still fails once the saves stop. Elsewhere it fails on any failed read. A program outside keepgoing that opens these files without delete sharing can still block a save; one such failure of a control save was seen in a hundred Windows iterations and is not explained. The Cortex project registry had the same fault from the other side: its reader opened the file without delete sharing, so it failed with "projects registry could not be opened" while another `cortex init` was replacing it. `TestCortexRegistryOpensWhileBeingReplaced` and `TestCortexRegistryReaderDoesNotBlockReplacement` hold each side open and fail every time against the old open. Local macOS execution and cross-compilation say nothing about these tests.
- **Two writers on a lock that does not wait.** The incident journal's lock gave up at once when held, so a control command and the daemon appending at the same moment left one of them with "incident history write failed" and exit 1 after the control was already saved. `TestDaemonFollowsSupervisorMadeOwnershipMove` failed this way once under `-race` on Linux CI, when `enable --take-over` and the daemon's stop record met; 600 local macOS iterations of that test did not reproduce it. `TestConcurrentAppendsWaitForTheJournalLock` reproduces it every time against the old code: eight goroutines appending at once. The journal now waits for its lock as the inbox, run log and run graph locks already did.
- **A turn that outlives the test that started it.** A confirmed start means the turn wrapper runs, not that the turn ended: the wrapper is a separate process that goes on writing `stdout`, `stderr` and `exit` in the turn directory. A test that starts a real turn and returns races that process, and removing the temporary folder can fail with `directory not empty`, as `TestTheSupervisorPutsTheWorkingAgreementInARequestedLane` did. Its missing agent program does not prevent this, because the wrapper still records exit code 127. The test now collects the wrapper through `runner.ObserveSpawnsForTest`, waits for that process to exit before its folder is removed, and checks that the turn reads as finished. Register such a wait after the temporary folder is created, so that it runs before the removal.
- **A production budget that times the test host's filesystem.** A Cursor send reserves admission and takes the operation lock under a one-second budget, and that budget covers the file calls as well as any wait for another observer. A test fixture makes a new target directory, so every send there creates the admission and operation lock files, and on a busy hosted Windows runner those calls can take more than a second. Which call stalled, and why (on-access scanning of a new file is one candidate), was not measured. The send then ends as a no-start, `cursor: sender admission did not complete: context deadline exceeded`: `TestCursorConformanceInitializedFailureResumesExactly` failed this way in run 49074827645, and `TestCursorSendAdmissionRejectsBeforeVersion/exit` in run 49164406939. In production that is the documented outcome ([operation ownership](cursor.md#operation-ownership-unreleased)): nothing starts, the send is refunded and the next check tries again, and only a target's first send creates those files. Test binaries that send through Cursor call `runner.SetCursorAdmissionBudgetForTest(time.Hour)` in `TestMain`, longer than any test timeout, so only a hang fails them. The tests of the budget itself still use the one-second production value, with a clock they control or a lock they hold. `TestCursorTestAdmissionOutlastsSlowFilesystem` fails without the call. The scenario suite runs a built binary and keeps the production budget.

Reproduce before changing anything: repeat the one test with `-count`, then add the pressure that matches the suspected cause (CPU, filesystem writes, or many first executions of new files). Record the failure rate before and after, and name what was not reproduced. Raising a timeout is a fix only when the deadline is shown to be the sole defect.

## Rehearsal with simulated events

`TestDemoRunPlaysLimitWaitWakeAndRecovery` (`cmd/looptender`, not on Windows) builds the command and the scenario stand-in and runs [`examples/demo-run/demo.sh play`](demo-run.md) as a person would, with real time and a 10 second check interval, so it takes about a minute; `go test -short` skips it. It asserts from `status --json` and `timeline --json` only: the usage limit and its reset time while the loop waits, a check that read `rate_limit` with HTTP status 429 from the stand-in's result and sent nothing, no send before the reset, a re-prompt at the first check after it, a second supervisor start in between, a check that found the network down and sent nothing, and a wake after it. It also checks that the one loop registry written is inside the rehearsal's own folder and that `remove` deletes the folder. `TestDemoRunTouchesOnlyAFolderItCreated` shows that every command refuses a folder the rehearsal did not create and changes nothing in it.

A check saves what it saw in steps: the usage limit first, then `state.json`, then its line in the journal that `timeline` reads. `play` therefore waits until the check that saw the limit is in the journal before it reads `status` or kills the supervisor. Waiting for the limit in `status` alone let it catch a check halfway, with the limit shown beside the previous check's result.

`demo.sh` also turns [load admission](operations.md#load-admission) off in the rehearsal's own home folder. With the default, a computer at 2 or more per core defers the re-prompt after the reset, so the first check after it does nothing and the test fails on a busy machine. The test checks in the supervisor's log that no check could defer for load, so it fails without the setting on an idle machine too.

For this the stand-in (`internal/scenario/standin`) gained two things, both off unless their file is in its world folder: `limit.resets`, a time in Unix seconds, makes a headless turn in `limit` mode print Claude Code's rejected limit event with that reset before its 429 result, and answer normally once the time has passed (`limit.lasts`, a duration such as `30s`, sets that time at the first limited answer, so a slow check does not use up the wait); `tasks.txt` makes each normal turn record the next line as a finished step in `done.txt`.

Controls, each run once by hand and not kept. With the stand-in built from `main`, no step is recorded and the first test fails at "the first step is finished". With only the limit event taken out, so that the 429 result carries no reset time, `status` shows no reset and the test fails at the wait for the limit.

## Slow test packages

`internal/supervise` and `cmd/keepgoing` run thousands of checks in the test process, and each check saves several records. Every save flushed its file to the device before renaming it. On macOS that flush waits for the device: about 4 ms for a 2 KB record against 0.1 ms for the write and rename alone, measured on the development machine, and flushes from every process on the machine queue behind one another. So these packages spent most of their wall time waiting, not computing, and several copies running at once slowed each other almost linearly until Go's ten-minute package limit was reached. One test, `TestCheckEndsWithinItsHardLimitInEveryCombination`, used 99 seconds of wall time for 2.7 seconds of user CPU.

The flushes now go through `snapshot.Sync`. A test binary may call `snapshot.SkipSyncInTests` from an `init` function in a `_test.go` file to make it a no-op; the call panics anywhere else, so no command, flag, setting or environment variable can turn the flush off. `internal/supervise` and `cmd/keepgoing` do this. No assertion changed: a test cannot observe a flush, because nothing cuts the power (that gap is listed under run discovery below and is unchanged). The scenario suite runs the built binary and keeps the flush.

Measured on macOS (Apple silicon) with `-race`, on a machine other lanes were also using:

| What | Before | After |
| --- | --- | --- |
| `TestCheckEndsWithinItsHardLimitInEveryCombination` (`internal/supervise`), alone | 88.6 s | 9.9 s |
| The same test, four copies at once | 360 s each | 19.4 s each |
| `TestCursorCommandActiveHoldsAndResume` (`cmd/keepgoing`), alone | 17.9 s | 10.7 s |
| `TestEndToEndRateLimitHandoff` (`cmd/keepgoing`), alone | 4.5 s | 2.6 s |

Whole-package times are in the pull request that made the change, from CI. The whole packages were not timed locally, alone or four at once, because running them on the shared machine is what was causing the timeouts.

What was looked for and not found, or not done:

- **Real sleeps.** `internal/supervise` has none. `cmd/keepgoing` has only 10 to 25 ms polling intervals inside wait-for-a-condition loops; there is no fixed long sleep to replace with a clock.
- **First execution of stand-in scripts.** Every executable script in both packages is already installed through `internal/testexec`.
- **`t.Parallel`.** Not added. Most `cmd/keepgoing` tests set environment variables with `t.Setenv`, which Go refuses to combine with parallel tests, and the packages' fake clocks and stand-ins were not audited for shared state.
- **`internal/incident`** also takes over a minute under `-race`, but skipping the flush there changed nothing, so its time goes elsewhere. Not investigated.

**Which packages skip the flush, and which must not.** Exactly two: `internal/supervise` and `cmd/keepgoing`, each from its `sync_test.go`. They run the check in the test process and assert on decisions, sends and saved records, none of which a flush changes. That includes their tests that kill a process and check what it left behind (`transfer_process_test.go`, `run_graph_test.go`): data a process has written survives that process being killed whether or not it was flushed, so those tests still prove what they claim. It also means the helpers those two packages re-execute from the test binary to act as the real command run unflushed. A package must not skip the flush if it tests what survives power loss or an operating-system crash, or if it runs the built binary: the scenario suite does not skip it, so every scenario exercises the command as it ships. Adding a package means adding it to the list in `internal/snapshot/sync_guard_test.go` and to this paragraph.

**What the helper covers, and what is not flushed.** `snapshot.Sync` is used for the records a check saves: `state.json`, the send ledger, `control.json`, the incident journal and the delivery journal. Other writers call `File.Sync` directly and are unchanged: the BB transfer record, the Antigravity runner's records, the service plan and the guided fallback edits. Some records were never flushed and still are not: `health.json`, the registry, the BB log cursor, `runs.jsonl`, the daemon endpoint, the client resume record and the headless turn directories. That is a known gap in what survives power loss, not changed here.

**Why the switch cannot be off in a shipped binary.** Three tests hold it:

- `TestOnlyNamedTestFilesSkipTheFlush` scans the source: only the listed `_test.go` files may mention `SkipSyncInTests`, so no file compiled into a command can call it. It also fails if any file other than the helper's own names the flag, which is how a `go:linkname` directive would reach it. A copy of the source with its own `go.mod`, such as a test bundle unpacked inside the checkout, is not scanned.
- `TestFlushCannotBeSkippedOutsideATestBinary` builds an ordinary program (`internal/snapshot/testdata/flushprobe`), the way the command is built, and shows that the call panics there and that the flush is attempted before and after it, including when the program is given test flags and test-like environment variables. The guard is Go's `testing.Testing()`, which is set by the linker when `go test` builds a test binary and by nothing at run time.
- `TestBuiltBinaryCannotSkipTheFlush`, in the scenario suite, inspects the symbols of the `keepgoing` binary the scenarios run: the flag `Sync` reads is present, and the only function that sets it is absent, as is the variable `testing.Testing()` reads. It fails on a stripped binary supplied through `KEEPGOING_TEST_BINARY`, because that cannot be checked.

The second and third need the Go toolchain and say they were not run when it is absent, as in the test bundle for machines without Go; the scenario suite as a whole says the same there.

Each was run against a broken build: a command that calls the switch behind an environment variable fails the first and third; a switch without its guard fails the second. What they do not cover: someone deliberately building the command with a linker flag that sets `testing.testBinary` and adding a call to the switch, which is a source change the first test catches; and whether a flush that is requested reaches the device, which depends on the operating system and disk.

## Checks that a file was replaced

Looptender often looks at a file, opens it, and refuses if the two are not the
same file. On Windows, Go's `os.Lstat` and `os.Stat` keep only the path of an
ordinary file or folder and read its identity when `os.SameFile` is first
called. If the file was replaced in between, the new file is compared with
itself. A replacement check must therefore use `snapshot.Lstat` or
`snapshot.Stat`, which read the identity with the file. On macOS and Linux they
are `os.Lstat` and `os.Stat`.

In `internal/snapshot`:

- `TestIdentityIsReadWithTheFile` replaces a file, a folder and the target of a
  link after reading them, and requires the replacement to be noticed.
- `TestReplacedFileChecksReadIdentityFirst` reads the source of every package
  under `cmd` and `internal` that builds on Windows and fails when a result of
  `os.Lstat` or `os.Stat` reaches `os.SameFile`. It follows variables, struct
  fields, lists, parameters and return values within one package, not between
  packages. A use that is safe is listed by function in `lateIdentityAllowed`
  with its reason, and an entry that is no longer needed also fails.

The Windows storage and controls job runs `TestCortexRegistryReadRetriesWhenReplaced`
and `TestStudioDeviceActivityRechecks`, which replace a registry file and a
loop's state folder while they are being read.

## Studio commands on Windows

On `6676601d` ([#1365](https://github.com/looptender/looptender/pull/1365)),
[Windows access diagnostics (storage and controls)](https://github.com/looptender/looptender/actions/runs/50642086514/job/156264375050)
passed six [Studio command tests](../cmd/looptender/studio_cli_entry_test.go)
on a Windows runner. The step requires a pass for every selected test.

- Help lists the local and remote commands and says the old panel page is gone.
- Remote dispatch preserves the help, error and caller checks in the fixture.
- Studio rejects `--classic` during flag parsing. A positional argument reaches
  the Windows refusal before usage validation.
- Offline JSON listings from Studio and the panel agree on the number of
  fictional loops and the first loop’s key.
- Local opening, including `--no-open`, status and stop refused at that commit.
  The Windows test uses the actual platform check.

From v0.7.0, opening serves read-only Studio in the terminal. The same job then
runs four more tests, and requires a pass for each:

- [`TestStudioProgramOnWindows`](../cmd/looptender/studio_program_windows_test.go)
  builds the program, starts `studio --read-only --offline` on fictional loops,
  opens the printed address and reads Studio's pages. The same reads are refused
  without the session, with another session, from another origin, for another
  host and as a cross-site request. Thirteen change requests are refused. It
  then sends the console's Ctrl-Break and requires exit code 0, a closed port
  and unchanged loop files.
- Three [terminal tests](../cmd/looptender/studio_terminal_test.go) run the same
  checks inside the test process on every platform, and cover a new address on
  Enter, stopping when unused, and the refused flags and subcommands.

Two more steps in that job cover the browser and Ask, and require a pass for each
test they name:

- [`TestStudioProgramOpensAndAsksOnWindows`](../cmd/looptender/studio_terminal_windows_test.go)
  builds the program and starts it with stand-ins for the browser and the
  provider, both `.cmd` files. The browser gets only the path of a page that three
  accounts can open, and the address is not printed. A question is answered from
  the snapshot through the turn's own tool server. A second question at the same
  time is refused. Ctrl-Break during a question ends the provider and what it
  started, and the question is kept as stopped and counted.
- The other tests in that file read a parent process's marker after a child hid
  it, find the program registered for a made-up link type, and refuse a provider
  that everyone can change.
- [Open tests](../cmd/looptender/studio_terminal_open_test.go) run on every
  platform: the address works once, an agent's session gets no browser and no Ask,
  and a browser that does not start leaves the printed address.
- [Process](../internal/proctree/proctree_windows_test.go),
  [folder](../internal/owneronly/owneronly_windows_test.go) and
  [Ask turn](../internal/ask/claude_run_windows_test.go) tests cover a stopped
  turn, a time cap, a turn that loads another tool, a killed owner, and access
  lists. [Device tests](../internal/ask/device_test.go) run two Studios against
  one lock and one daily cap.

The runner's terminal is an administrator's, so the start of the real default
browser is not covered: only that it is refused there.

No browser and no real loop was used. Socket operations and
caller identity on a running panel are tested separately on Unix. These
checks do not start a live loop or a live provider, open a real browser or verify a remote connection.

## Studio repository link

With a fictional `loop.pr_backlog.repo` of `example-org/example-rehearsal`, check three responses from the same local loop. The default [snapshot](studio-api.md#snapshot) omits `repository`. With `?identifiers=1`, `repository.url` is `https://github.com/example-org/example-rehearsal`. With identifiers enabled, local Studio renders the slug as a link to that URL in loop detail. With a missing or invalid slug, Studio can still show paths without a link. Ask uses the default snapshot.

A local run of `TestStudioEmbeddedInThePanelEndToEnd` with a temporary fixture and assertions for those three responses passed with Studio `b65476ac6152`. The checked-in `TestStudioS5LoopDetailFieldsAndRedaction` covers valid and invalid slugs and redaction. `TestStudioS5BulkAndRedactionRemote` checks that remote snapshots and streamed updates omit the repository. Checked-in Studio S2/S8 E2E and CLI fixture suites (`TestStudioAccountRemove*`, `TestStudioAccountConnect*`, `TestStudioPauseUsage*`, `TestStudioCLI*`) cover account removal, new-account sign-in (`accounts.connectProviders`), pausing/resuming usage updates, and `looptender studio` entrypoints with fictional accounts.

The S3/S5 classic panel parity fixtures (`#1297`, `cmd/looptender/studio_classic_parity_test.go`: `TestStudioClassicParityS3StandardRouteAdd`, `TestStudioClassicParityS3LoopOwnListRouteAdd`, `TestStudioClassicParityS5LoopDetailAndRepositoryLink`) compare Studio with the old page's route editor and with the read-only report `dock` serves on Windows, on identical fixtures. See the [route checks](#standard-route-list) for model names containing a slash. Live browser click-through, live provider sign-in, live macOS menu UI / VoiceOver verification, live private-build replacement/Undo on an active loop, and installed/live access remain unverified.

## The old panel page is gone on macOS and Linux

```sh
go test -count=1 ./cmd/looptender -run '^Test(PanelNoLongerServesTheOldPage|StudioChangesKeepEveryRequestCheck|OnlyWindowsCarriesTheOldPageFiles|EveryPanelOpeningLandsOnStudio|EarlierCLIOpeningsStillWorkOnThisPanel|StudioCLIRefusesClassicAndBadPositional)$'
```

- `TestPanelNoLongerServesTheOldPage` asks a full, a controls-only, a read-only
  and an agent-started panel for every address the old page used. Reads get
  `404`, changes get `403`, and the session root leads to Studio.
- `TestStudioChangesKeepEveryRequestCheck` sends 17 Studio changes with a foreign
  or missing origin, another host, wrong fetch metadata, a wrong content type,
  no or another cookie, and a missing or wrong form value; each gets `403`. It
  then sends them to a controls-only panel, from an agent's session and to a
  read-only panel.
- `TestOnlyWindowsCarriesTheOldPageFiles` lists the embedded files for each
  platform. `dock.css` and `expired.js` stay everywhere, for the opening and
  expired pages.
- The opening tests check that the keys an older command sends, for the old page,
  a loop or an account, land in Studio.

These run on fictional fixtures. Clicks on an installed build are open.

## Lane cleanup in Studio

`TestStudioApprovesALaneCleanup` files one fictional
[lane cleanup](lane-disk.md#cleanup-a-person-frees-what-the-inventory-lists) and
checks that Studio lists it, that its review says nothing is forced, that
confirming frees only the listed items, and that a used confirmation is refused.
With identifiers hidden, the list shows no path or thread.
`TestStudioLaneCleanupNeedsAPersonsSession` checks the refusal for an agent's
session. They use a stand-in for BB and Git. No person has approved a cleanup in
an installed Studio.

## Build list

`TestBuildListMatchesTheClassicVersionsPage` compares `looptender build list`
with the Versions rows of the read-only Windows page on the same fictional loops and checks that no
fixture file changes. `TestBuildListTextAndRefusals` covers the text output,
bad arguments and an unreadable registry.

## Account connection labels

`TestAccountLabelByteLimit` checks a fictional Codex label at 120 and 121
UTF-8 bytes in the account selection validator. On macOS and Linux it also
checks Studio’s prepare endpoint. The 120-byte label reaches review and
the 121-byte label is refused before CLI admission. Neither starts sign-in.
`TestAccountsConnectRefusals` covers the 121-byte case in `accounts connect`.

In Studio `2871b5b9400a`, the JavaScript fixture checks the limit after
trimming. The browser fixture checks that 121-byte ASCII and multibyte
labels stay intact and regain focus without a prepare request. At 120 bytes
it checks one prepare request and cancels the review without confirming.
The embedded Studio test checks that Core serves the Accounts page.

On macOS and Linux, `TestMatchedAccountConnect` submits the same fictional
Codex label through Studio, with its session form and
review. It refuses a duplicate and a 121-byte label before sign-in. A
120-byte label reaches a simulated sign-in and appears once in the saved
catalog. A lost start reply can be recovered by checking the reviewed
attempt without starting again. Cancellation and runner failure leave the
catalog unchanged.

The comparison covers the HTTP handlers with a stand-in runner. Browser
interaction with Core, installed behavior and live sign-in remain open.

## Adding a schedule from Studio

`TestStudioScheduleAddMatchesThePinnedStudioAndTheTerminal` adds a schedule
through Core's panel handler with fictional routes. It checks each request and
reply against the pinned Studio's schema: the options, a refused switched-off
route, a refused metered route, the review, the save, the schedule list and the
enable review. After the save and again after enabling, it compares the schedule
with `looptender schedule list --json`: same id, name and revision, disabled and
then enabled.

On 2026-12-22 the page in Studio `42f0d2fdc3bd` was also run in Chromium
against Core `4c35834a469a`, at desktop and phone sizes, with the built command
as the terminal and a stand-in for the agent. A requested run started the
stand-in once, with the typed prompt, folder, model and effort. A changed route,
an expired review, another schedule's review and a made-up review were each
refused, and nothing was saved. Read-only and agent sessions were not offered
the button. That browser run is not in CI. An installed build, a live agent
session and a slot started on time by `looptender schedule daemon` remain open.

## New coordinator on an account

`TestStudioCoordinatorRepliesMatchThePinnedStudio` sends the options, review
and confirm requests through Core's panel handler with fictional accounts and
a stand-in for the start step. It checks every reply against the pinned
Studio's schema for an account launch without standard routes, a route launch,
a signed-out account, an account changed after the review and an unclear start.

On 2026-12-22 the page in Studio `42f0d2fdc3bd` was also run in Chromium
against Core's handlers, at desktop and phone sizes, with the same kind of
fixture. It covered those cases, opening the started coordinator from Work,
and a dropped read of a loop's page. That browser run is not in CI. A real
service-manager start, a first turn on a live account and an installed build
remain open.

`TestStudioCoordinatorRoutesNameTheirAccounts` checks that the options reply
names the account of each standard route, whether that account can be used or
not. Studio `51e7f5ef7db9` shows those names in **Runs on**; the same browser
setup checked them, and that no account ID is shown.

## Handing a checkpoint to a stronger route

The `StrongerRouteAsks` tests send local and remote checkpoint requests
through Core's handlers and check each reply and confirm request against the
pinned Studio's schema. `TestStudioLanePageOffersTheCheckpoint` and
`TestRemoteLanePageOffersTheCheckpoint` render the lane's page and check that
**Checkpoint & handoff** is offered at a clean turn boundary.

On 2026-12-22 Studio `51e7f5ef7db9` was run in Chromium against Core's
handlers, at desktop and phone sizes, with fictional loops and a stand-in for
starting the lane: once locally, and once through the remote server as a
paired device with the browser's virtual passkey. The review showed Core's
warning and kept Confirm disabled until the box was ticked. A confirm with the
field removed was refused, with no checkpoint and no start. A ticked one
started one lane, and a weaker route did not ask. The same setup covered
**Add schedule**: a typed prompt saved disabled, no executor, a repeated
confirm and a changed route. These runs are not in CI. A real tailnet, a real
passkey, a live lane and an installed build remain open.

## Permission notices in the away summary

`TestPinnedStudioShowsPermissionNoticesThatDidNotArrive` records a failed, an
unconfirmed and a retried permission prompt notice for a fictional loop. It
checks the away document Core serves against the pinned Studio's schema, then
runs the pinned Studio's own page and script on it in jsdom and opens the
summary. It compares each row and its note while away, after the retried notice
arrived and after the return. It needs Node and jsdom, so it is skipped without
them; the `BB plugin typecheck` job requires both and runs it. jsdom has no
layout, so how the summary looks is left to Studio's own browser tests. No real
notice is sent. A live absence and an installed build remain open.

## Core fields on the pinned Studio's pages

These tests give the pinned Studio documents Core builds from fictional data:

- `TestPinnedStudioReadsLoopsToReviewFromCore`: Overview lists each `toReview`
  item once and has no To review list without the field. The Needs you count
  stays the held loop's.
- `TestPinnedStudioShowsWhatLoopsDoAtALimitInTheAddRouteReview`: fills in the
  Add route form in jsdom, checks that the page asks for the review Core
  prepared, and compares each at-limit line and its note. It covers a loop
  whose configuration cannot be read, and the hidden section when no loop
  gains the route. It needs Node and jsdom, and the `BB plugin typecheck` job
  requires both.
- `TestPinnedStudioSetsAndClearsSwitchAtOnALoopsOwnList`: types a value into
  the loop's **Switch at** field in jsdom and confirms the review, then clears
  it. Core's handlers get the same requests. Only that route's `switch_at`
  changes in `fallbacks.yaml`, another route's 0.855 and a switched-off route
  stay as they were, and `looptender.yaml` and the standard list are untouched.
  It needs Node and jsdom, and the `BB plugin typecheck` job requires both.
- `TestPinnedStudioShowsTheServedNotices`: Settings lists every notice Core
  serves, none is shown as new when the page loads, and holding a loop then
  shows one browser notification that names no loop. The Notification API is a
  stand-in. It needs Node and jsdom, and the `BB plugin typecheck` job requires
  both.
- `TestPinnedStudioHintsWhenTheDefaultLoginsReadingsDisagree`: the router's
  own status for fictional readings puts the hint on the marked account's row
  of the Accounts page only, and nowhere when the readings agree or the mark
  was cleared after the router read it.
- `TestPinnedStudioMemoryPage…`: the Memory page with a record that cannot be
  read, with a file too large to search, with everything read, and with a
  memory folder that is gone, before and after a good read.
- `TestPinnedStudioDueBadgeTellsNoStoreFromAFailedRead`: the due badge is
  hidden when no memory store is named and shows "?" when the folder of the
  named one is gone.
- `TestPinnedStudioMemoryPageDropsAStoreAPersonUnlinked`,
  `TestPinnedStudioSaysThereIsNoSharedRulesFile` and
  `TestPinnedStudioSaysALaneIsGoneOnlyWhenCoreHasNoRecordOfIt`: after a good
  read, the page drops what it kept once Core says the thing is not there. A
  store whose folder is away and a lane record that cannot be read stay failed
  reads. `TestStudioNotThereAnswersKeepTheTextsStudioCompares` pins the texts.

No live loop, account or memory directory is read. An installed build remains
open.

<a id="studio-and-classic-account-removal"></a>

## Studio account removal

`TestMatchedCatalogRemoval` removes one account of a fictional two-account
catalog through Studio. It checks the review's title and lines
when a loop references the account, the registry is empty or the registry
cannot be read. An unreadable registry must warn that the check was
incomplete and must never report that no loop references the account.

Preparing with an invalid form returns HTTP 403. If the account is busy,
its revision changes or the review expires, confirmation leaves the current
catalog intact. Removal succeeds after a fresh review once the account is free.
Reusing a successful confirmation cannot remove another account.

The other account stays unchanged.
The fixture also checks that the registry, routes file, loop configuration
and a file in the removed account’s directory stay byte-for-byte unchanged.
It checks that POST replies omit selected paths and the file’s contents. These
API checks leave browser, installed and live acceptance open.

## Classic diagnostics outside Studio

"Classic" here is the old page's report, which only `dock` on Windows still
serves. These tests call that report directly on every platform.

Run the three comparisons on fictional local records.

```sh
go test -count=1 ./cmd/looptender -run '^TestClassic(SavedPRAndRunsDelivery|UsageParity|UsageDetailsOutsideClassic)$'
```

- `TestClassicSavedPRAndRunsDelivery` compares the selected classic loop's
  [saved observation](dock.md#saved-pr-observations) with
  `runs --delivery --json`. One failed head check belongs to the latest
  capture at five minutes and to history a nanosecond later. A second loop
  has no capture. Ordinary `runs` omits the field. The reads leave the
  fixture unchanged.
- `TestClassicUsageParity` compares the classic Usage response with
  [one loop's status](dock.md#check-one-loops-diagnostics-outside-classic).
  Three checks sent nothing, including one limit wait. Only two count as
  withheld wakes. Both views show one wake sent and context readings
  rising from 12,000 to 48,000 tokens. Neither exposes the fictional prompt
  or treats context occupancy alone as measured consumption.
- `TestClassicUsageDetailsOutsideClassic` (macOS and Linux) puts the remaining
  Usage details of one loop on one fixture and compares classic with `status`
  and with Studio's diagnostics and device activity. The fixture has seven
  spaced wakes, two session resets with the context before and after, a
  measurement export with one controlled pair, eight withheld wakes for seven
  reasons, pruned history, and context readings on two UTC days, one of them
  estimated. The device totals add a second loop with readable history and two
  without, which neither page counts.

These checks cover selected values. They do not test browser rendering, spaced
wakes or measurements in Studio (it shows neither), installed builds or live
providers.

## Studio diagnostics for one loop

Run the local [diagnostics](studio-api.md#loop-diagnostics) fixtures.

```sh
go test -count=1 ./cmd/looptender -run '^TestStudio(Loop(Diagnostics|PR|Usage).*|SchemaCopiesAgree|SettingsGetAndSecretRedaction)$'
```

Compare the results with the [classic checks](#classic-diagnostics-outside-studio).
Check the saved decision separately from the latest observed review by
each author. Missing history must give unavailable counts, recorded empty
history gives zeros and incomplete counts carry a lower bound.

Compare [daily readings](../cmd/looptender/studio_loop_days_test.go) with
classic on the same BB loop. A missing date has no row. A recorded zero
stays visible. Check that the day stays marked estimated when only its
first reading was estimated, and that the high can exceed the final
window size. Repeat with identifiers withheld and verify that Studio
does not request the report.

In a local fictional session, follow [Read diagnostics](dock.md#check-one-loops-diagnostics-outside-classic)
in both Work and Overview. Check that only the button requests the report.
Scroll to an earlier review and refresh the board. The reading position
and keyboard focus should stay put. Change loops before a read finishes
and check that the old reply stays hidden. Verify that another session
path in the same tab starts with identifiers withheld.

## Router retry and return

Run `go test ./internal/router/core ./internal/router/route -run '^TestRetryReset' -count=1` for the change in [#1272](https://github.com/looptender/looptender/pull/1272). For one conversation, `TestRetryResetOrder` reports a usage-limit 429 on the preferred subscription and a successful retry on the spare in both orders. It checks the same hold deadline and subsequent subscription choices in each order, including multiple usage windows, a retry delay alone and missing headers. A quiet conversation can return when the hold ends and the windows allow it.

Separate cases cover a late success after a short hold expires, a limit for another conversation and an existing longer wait. These fixtures leave concurrent requests, missing reports and a full BB switch and return with lane recovery unverified.

## Live check: switch accounts at a limit and return

The [headless account check](live-account-journey.md) exercises the loop's own handoff and return with the router off. Claude Code and Codex were rehearsed with stand-ins, and `TestScenarioBBSwitchReturnWithLaneRecovery` / `TestScenarioBBSwitchReturnR9cNegativeControls` rehearse the BB switch-and-return journey with `bb.children.retry_errored` (R9c) enabled through the built binary using offline stand-ins. Live account runs remain open. The [BB router check](design/router.md#live-check-of-subscription-switching-in-bb-to-run) switches subscriptions within a session and needs separate evidence.

## Live check: a long time offline

To cut and restore the network on purpose inside a disposable macOS virtual machine, use [cut and restore the network](live-network-cut.md). The check below covers what that one does not: a closed lid, a captive portal, a second network and hours offline.

On Unix, run `go test ./cmd/looptender -run '^TestNetworkLaneRecovery$' -count=1` to rehearse the checks below with a stand-in `bb`, a simulated clock and injected connectivity results. The in-process CLI fixture added in [#1271](https://github.com/looptender/looptender/pull/1271) waits through 25 minutes of simulated downtime, then retries the parent once. By default the parent gets one lane notice. With lane recovery enabled the failed lane gets one retry instead. Two later checks while the parent is active repeat neither retries nor notices. Pause and stop each prevent sends even after the simulated network returns. `TestOfflineForAnyLengthThenRecoversOnce` in `internal/supervise` covers longer gaps. The live procedure remains unverified. Use the scheduler or service already running the loop without reconfiguring it.

**The scenario.** Someone is working at home, disconnects, closes the lid, and hours later opens it on a different network that needs a sign-in, then signs in.

**Before you start**

1. Use a loop on a BB thread you can afford to interrupt, with the connectivity check on (`keepgoing validate` prints no `connectivity check` warning, and `keepgoing doctor` shows `network.check` as ok).
2. Note the loop's check interval (the scheduler's, or `daemon.interval`).
3. Save a reference: `keepgoing status > before.txt` and `keepgoing timeline --limit 20 > timeline-before.txt`.
4. Have the thread mid-turn, ideally with a lane working. Note whether `bb.children.retry_errored` is on. It defaults to off.

**Do**

1. Turn the network off (Wi-Fi off, or unplug). Wait until the thread shows an error in BB.
2. Close the lid. Leave it for the length you want to test: start with 20 minutes, then try a few hours or overnight.
3. Open the lid on a network with a captive portal if you have one (a phone hotspot with no data, a guest network before signing in). Leave it two or three check intervals. If you have no portal, skip this step.
4. Sign in to the portal, or turn the normal network back on. Note the time.
5. After the first check that reports restored connectivity, wait two more check intervals.

**Then look at**

```sh
keepgoing status
keepgoing timeline --since <when you disconnected> --limit 100
keepgoing runs
tail -n 40 <state_dir>/runs.jsonl
```

**Pass**

- While offline and behind the portal, every recorded check has action `none` and the reason `network down; waiting for connectivity` (or `provider is retrying the turn` for the first minutes, or `active` for a turn that hung and never failed, before the outage was noticed). None is `reprompt`, `handoff`, `nudge` or `await_user`. In `runs.jsonl`, probes in those checks are `"skipped":"network_down"`, apart from the occasional `connectivity verification` probe (after one hour offline, then after twice as long each time).
- `status` while offline shows `network: down at the last connectivity check, failing since <time>`.
- The loop was not held: `status` does not say `awaiting user`, and `reprompts` is what it was in `before.txt`. (`reprompts` is the current error episode's count, not a total: after the recovery it reads 1 while the re-prompted turn runs and 0 once a check has seen the session idle.)
- The first check after you signed in has `"network":"restored"` and `networkDownFor` in the check result. Expect `reprompt`, `wake` or, for a hung turn working again, `none`. In `runs.jsonl`, look for the `network back` warning and the outage duration.
- For a failed BB turn, expect one retry by reference (`"recovery":"turn_retry"`) without a new task prompt. By default a newly failed lane stays in error and the parent gets one short `[keepgoing:child-errors …]` notice. With `bb.children.retry_errored` on, expect one retry per eligible lane in this check, within the configured limits. Lanes already in recovery do not trigger a notice. If other failed lanes still need attention, the notice can include the recovering count. Once the retried turns are active, later checks should repeat neither the retries nor the notice.
- For another adapter, expect one re-prompt with a child-error line if a notice is due.
- For repeated identical waits, `timeline` retains the first and latest checks. The latest summarizes any intermediate checks as `COLLAPSED`. A change in the recorded conditions can start a new group. Look for the recovery after the waits.
- Recovery started within one check interval of signing in. Note how long it took.

**Fail, and worth reporting with the output above**

- Any retry, re-prompt, nudge or handoff while offline or behind the portal. After recovery, report a repeated task prompt, a duplicate lane notice or another retry of a turn already active.
- An `awaiting user` hold with a reason about re-prompts, `auth error` or `no Git progress` that appeared during the outage.
- `network: down` still shown by `status` long after recovery.
- No check recorded at all after the lid was opened: that is the scheduler, not keepgoing. See [external schedulers can stop on their own](operations.md#external-schedulers-can-stop-on-their-own).

**What this does not show.** A check target that is unreachable while the provider works (test that separately with `keepgoing doctor` from the environment your scheduler uses), an outage of weeks, or an expired provider login after a long gap.

### Observed once: a real outage (2026-11-14)

The first live evidence of network-aware waiting and recovery comes from one incident on one machine. It was an unplanned network outage, not this procedure. It comes from the coordinator's reading of the loop's `runs.jsonl`. The loop supervised a BB chat and was run by a BB automation.

- **While the network was down.** Checks were recorded at 08:40, 09:20, 09:30 and 09:40 UTC. Each had the reason `network down; waiting for connectivity`, and none sent anything.
- **When it came back.** The check at 10:02 UTC recorded `network back: the connectivity check passed after failing for 1h21m57s`, and made one re-prompt.
- **The scheduler.** Every check succeeded, so the BB automation stayed enabled. An external scheduler can turn itself off after failed runs; see [external schedulers can stop on their own](operations.md#external-schedulers-can-stop-on-their-own).

**What it did not show:**
- **Lanes.** Lanes were restarted by the coordinator, not by keepgoing. Lane recovery (`bb.children.retry_errored`) was not observed.
- **Unrecorded details.** The record does not show whether the re-prompt was a turn retry by reference. It also doesn't show what `status` and `timeline` displayed, or how long after the network returned the 10:02 check ran.
- **The daemon.** The daemon's re-check within a minute of the network returning was not exercised, because an external scheduler ran the checks.
- **The procedure's other steps.** The lid, a captive portal, a second network and the pass criteria above as a whole were not covered.

The full procedure still has to be run once. Recovery with lanes, retried and left alone, was since seen live in the separate [network cut in a virtual machine](live-network-cut.md#results), for Claude Code on 2026-12-25.

## Run discovery tests (D1, D2)

`go test -race ./internal/rundiscovery` exercises the pure identity and run-boundary contract with fictional caller-supplied IDs and timestamps: every run-boundary case, distinct attempts, run/session links and malformed input.

`go test -race ./internal/rungraph` exercises the persisted graph in temporary directories: legacy directories with no graph, boundaries derived from saved control state, intents left unconfirmed, direct lookup of every reference type, shared and multiple sessions, retention bounds, file mode and replacement under an open reader, and newer-schema, corrupt, aliased and conflicting records that must stay unread and unwritten. The Windows CI job runs this package natively.

`go test -race ./internal/supervise -run 'Graph|Tick.*Intent|Handoff.*Sessions|DryRuns|Unrecordable'` uses fake adapters. It shows the intent is on disk before the send, that an unusable graph leaves each tick's action, reason, sends, control state and saved check identical apart from one warning, that a completion recorded while a check is starting is not read as a reopen, and that an unrecordable chat identifier warns once.

`go test -race ./cmd/looptender -run 'RunReference|LostRunBoundary|ClientHoldRecords'` runs the real command entrypoint in separate OS processes against one state directory, with a shell stand-in for BB. It enables a loop, ticks, starts a daemon, kills it, starts another, and checks that the durable loop and run references are unchanged and that every send is its own attempt. This is the D1 restart evidence. It builds only on Unix because the stand-in is a shell script.

`go test -race ./cmd/looptender -run '^TestRuns'` exercises the `runs` reader against graphs written in temporary directories: loop, registry and exact-reference views, a text-mode walk of every documented path, evidence labels including a superseded chat, bounds, unreadable graphs answering `unavailable`, absent records, a stale registry binding, two registered loops with one name, held loops with the tick, control and graph locks held, and byte-for-byte unchanged files. The Windows CI job runs these natively. A Unix-only test follows real `enable`/`tick` commands with the reader and checks the stand-in provider was not called.

Routine identities are covered at each layer: parsing in `internal/rundiscovery`, routine and invocation lookup in `internal/rungraph`, a supplied identity that leaves a check's action unchanged in `internal/supervise`, and `--routine` on real `enable`, `tick` and `resume` commands in the Unix-only command tests. Those compare the whole check line, exit code and sends with and without the flag from identical state, and show a check still runs, with one warning, when the value cannot be recorded. A store test sends 400 distinct triggers at a graph with six runs and checks that no run, send, chat link or goal link is dropped. `registry add` recording a reference only when a graph exists is in `^TestRuns`.

Blockers are covered at each layer: the waiting record and its schema upgrade in `internal/rungraph`; a check recording the child picture by key only, and as unknown when it is incomplete, in `internal/supervise`; blocker, blocking-loop and owner projection in `^TestRuns`; and a Unix-only command test that runs a parent and a child loop at once against the stand-in provider and checks that reading and following the blocker sends nothing and changes no file in either loop.

Not exercised: a service-managed daemon restart, a host reboot, power loss (the flush before replacement is not tested), a real provider session, a real scheduler supplying a routine identity (only the flag was exercised), and any GUI reader. `keepgoing runs` has one [live check](run-discovery.md#live-check) on a BB target and one of [what a loop is waiting on](run-discovery.md#live-check-waiting-on), which showed a working child and the owner but not a failed, stuck or registered child; its headless, duplicate-name, registry and send traversal paths are fixture-only. Those need D4–D6 fixtures and live evidence where applicable. README artwork stays deferred.

## T6 coverage and mutation evidence

Run the [offline tests](../scripts/t6-coverage-mutation-test.py) with
`python3 -B scripts/t6-coverage-mutation-test.py`. They use stand-ins for Go
commands and check that each mutation matches the current source exactly once.
Passing them gives no coverage percentage or mutation score.

The [manual script](../scripts/t6-coverage-mutation.py) runs Go tests from a
trusted checkout. With `--mode coverage` it measures statement coverage for
`internal/decide` and the `bb`, `runner`, `process` and `sessionpipe` packages
under `internal/adapter` by default.

On 2026-12-20 all five packages passed locally on macOS with
`python3 -B scripts/t6-coverage-mutation.py --mode coverage --json` at
`d981f13c541a62f23b691c94563a0f1a04d43cb0` (`scripts/` and `internal/` identical
to `145e93c1`). Statement coverage was 95.7% for `decide`, 94.2% for `bb`,
87.8% for `runner`, 87.9% for `process` and 90.8% for `sessionpipe`.

With `--mode mutation` the script copies the module files and `internal/`
to a temporary directory, following symlinks. It runs
`go test -json -count=1 ./internal/decide/...` on the unmodified copy first.
Only a passing baseline with named tests lets mutations start. The script
then changes one decision rule at a time and repeats the same command.
This default campaign is also available as `--mutation-target decide`.
Omitting `--mode` runs both coverage and mutation. The mutation target has
no effect on coverage package selection.

This example tests the process adapter without measuring coverage.

```sh
python3 -B scripts/t6-coverage-mutation.py --mode mutation --mutation-target process --fail-on-survivor
```

Choose one target per invocation. Each adapter runs the same baseline and
mutation checks against just `./internal/adapter/<target>`. Use `--mutants`
to select IDs from that campaign only. Each adapter currently has one probe.

| Target | Probe ID | Fault introduced |
| --- | --- | --- |
| `process` | `process_unknown_exit` | Treat an unmapped nonzero status exit as having no error class |
| `sessionpipe` | `sessionpipe_future_start` | Allow a future start time to hold a wake |
| `bb` | `bb_unique_connected_host` | Select a host even when several are connected |
| `runner` | `runner_checked_version` | Allow a session cost difference for an unchecked version |

Each adapter costs two uncached package test runs when the baseline passes
and the probe applies. A local macOS runner test run took about 116 seconds.
The timeout per command defaults to 300 seconds for `runner` and 60 for the
others. Override it with `--timeout` in seconds. A 1/1 score covers only
that fault on the platform tested. Broader mutation coverage, other platforms
and live provider behavior remain unverified. Hosted checks run the offline
tests only for this harness. T6 remains open.

A kill requires exit 1, a named test that ran and failed, and a matching
package failure. A survivor requires exit 0 and passing tests. Both require
complete results for the same packages and non-skipped top-level tests as
the baseline. Build failures (`build_error`), setup failures without a named
test failure, and missing or inconsistent results (`evidence_error`) fail
the command even without `--fail-on-survivor`. A baseline failure or timeout
also fails the command. Use `--fail-on-survivor` to fail on survivors,
mutant timeouts and snippet application errors too. Inspect failures for
flaky tests. A named failure alone cannot prove its cause.

Markdown and `--json` show the baseline and mutation outcomes. The score
is unavailable (`null` in JSON) unless every selected mutation was killed
or survived. Mutation reports omit test names and command output.
`--markdown-out` writes the Markdown report to the chosen path. Keep coverage
JSON private until reviewed because it can include paths and test output.

## Adapter capability checks

`go test ./internal/adapter/capability` compares the [adapter capability matrix](adapters.md) with the code: the decision inputs each adapter's source refers to, the adapters the factory builds, the optional interfaces each implements, which adapters a check records a session for, and that every reference in the matrix names a file and test that exist. It also fails when `docs/adapters.md` differs from the table it is generated from. It reads source files and runs no provider.

`go test ./internal/scenario -run TestScenarioHeadless` runs the offline scenario for headless Claude Code and Codex through the built binary with a stand-in CLI and a moved check clock; see the [scenario suite](#scenario-suite-t2). The stand-ins' failure output is an assumption about the real CLIs, not an observation.

### Large BB lane lists

[BB lane discovery](operations.md#bb-lane-awareness) uses up to four concurrent reads once four distinct valid lane IDs remain. In [`TestLargeRosterBoundedDiscovery`](../internal/adapter/bb/child_roster_test.go), a stand-in forces two reads to overlap. The test checks a peak of two to four calls, 151 interaction queries and pending input on the last lane. When the preceding lane returns `null`, discovery stays unverified and the pending ID still reaches the caller. `TestChildRosterCancellation` checks that cancellation leaves the list incomplete.

[`TestChildInputEscalationPrecedence`](../internal/decide/children_test.go) checks the decision separately. Confirmed input still calls for a hold when a sibling is unverified. Stop and pause take precedence.

[`TestShortChildEvidence`](../internal/adapter/bb/children_test.go) checks a two-lane list with malformed or conflicting evidence for one lane. Discovery stays incomplete after one listing and preserves confirmed input from the other lane. A row with just an ID still permits individual checks.

[`TestChildCapacityWake`](../internal/adapter/bb/child_capacity_test.go) checks the 200-lane boundary with a stand-in BB command. A matching second list permits an ordinary wake even if the rows change order. Changed evidence or a 201st lane withholds the wake. Confirmed pending input skips both the background log reads and the second list. Even a matching full page stays incomplete for lane progress.

In `TestChildRosterBackgroundScans`, cancellation during the first background log read prevents further reads. When two lanes need input, the adapter skips all background log reads, keeps both pending IDs in sorted order and leaves activity incomplete. `TestChildInputConfirmedBeforeCancellationSurvives` distinguishes input confirmed before cancellation from a reply that arrives too late.

[`TestBBTickConfirmedChildInput`](../internal/supervise/confirmed_input_test.go) runs the supervisor with a stand-in BB command and a virtual clock. A background log that would exhaust the caller's time cannot delay the hold in either lane order. A malformed interaction beside a valid pending one still results in a hold. Malformed input alone and input for another thread leave the loop unverified without a hold or a send.

The same check covers uppercase keys and a Unicode long s in place of the first letter of `status`. Neither can establish a hold, an ordinary wake or a complete lane list for progress. [`TestInspectLaneRequiresExactTerminalStatusForRetry`](../internal/adapter/bb/child_input_test.go) checks that these variants cannot permit a retry. A JSON escape that decodes to the exact key still works.

[`TestBBTickLaneEvidenceAtTimeoutAndRetry`](../internal/supervise/confirmed_input_test.go) follows two checks through the BB adapter. It covers a count that changes before a retry, input confirmed during the timeout read, partial lists, controls and dry runs. It checks the hold report separately from any extension earned by a verified finish. [`TestRetryChecksBackgroundAgentsAgainstDiscovery`](../internal/adapter/bb/lanes_test.go) checks missing, malformed and ambiguous counts alongside pending input, consistent omissions and matching counts.

In one read-only comparison on macOS, serial checks verified 135 of 151 lanes before the 30-second deadline. With four concurrent reads, all 151 were verified in 9.6 seconds. An installed build from #1247 also completed a scheduled check and delivered an idle wake. This observation gives no throughput guarantee on other hosts. The cancellation case above has fixture coverage only.

## Looptender lane requests

Run the [request queue](native-lanes.md#a-codex-coordinator-requests-the-supervisor-starts) fixtures from the checkout. The command tests require Unix and use a stand-in Codex executable.

```sh
go test -count=1 ./internal/nativelane -run Request
go test -count=1 ./cmd/looptender -run 'Test(ACodexCoordinatorRequestsAndTheSupervisorStarts|AStoppedLoopStartsNoRequestedLane|IncompleteLaneRequestScan)$'
```

The [queue tests](../internal/nativelane/request_test.go) distinguish a bad file from an incomplete scan. The 4,096-entry limit bounds the directory scan. When [checking admission](../internal/nativelane/request.go), `lanes spawn` defers a new request if it counts 50 pending entries. Pending entries also count against both `--max-active` and `--max-per-day`. Refusals on record from the last 24 hours also count against `--max-per-day`.

- `TestAmbiguousLaneRequestsNeverStart` pairs each malformed request with a valid one ending in whitespace. It checks invalid UTF-8, duplicate keys (including escaped spellings), wrong case, unknown fields, nulls, a second object and trailing garbage. Only the valid lane starts, once. The next pass finds an empty queue.
- `TestAdmissionReservesLastRequestEntry` creates 4,095 temporary files. One writer can use the last slot. Four competing writers leave at most one request, and if none succeeds a later attempt can use the space. Temporary files count toward the scan limit only.
- `TestAdmissionSurvivesAScanInterruptedByAnotherRequest` fixes the order that test leaves to chance. A directory scan is not a snapshot: when one request swaps its temporary file for its final name during another's scan, the scan can miss both names. The test injects that scan result at 4,095 entries. Without the admission lock both requests are accepted and the folder holds 4,097 entries; with it, one is accepted and the other is deferred. `TestHeldRequestLockDoesNotHangTheCaller` checks that a held lock ends in a bounded refusal that writes nothing. `TestRequestLockIsNeverARequest` checks that the supervisor neither starts, refuses nor removes the lock file, and that a lock path that is not a regular file is refused.
- `TestRequestDirectoryOverflow` can still read the queue at 4,096 entries. At 4,097 it gets no partial list or usable count, admits no new request and leaves the original untouched. Removing one temporary file lets the original start. `TestStopRefusesVisibleRequestsOnOverflow` checks that a stop can refuse visible requests while still reporting overflow. A second pass accounts for both requests in that fixture.

Requests for a person use the same folder. Run `go test -count=1 ./cmd/looptender -run 'AwaitRequest|SandboxedSession|StopPauseAnd|OwnSessionRequests|AssignmentLoopRequest|RequestedHold'` on Unix. The tests make the control lock read-only to stand in for the sandbox, and skip for an account that can write read-only files.

The [request folder tests](../cmd/looptender/request_folder_unix_test.go) cover a Codex loop without lanes: `go test -count=1 ./cmd/looptender -run 'WithoutLanes|ClaudeLanesGetsTheFolder|NotItsOwnIsWithheld|EnablingLanesStarts|DryRunMakesNoRequest|NameTheRequestFolder'`. They use a stand-in Codex executable, so they check the arguments a session is started with, not what Codex's sandbox then allows.

The [completion request tests](../cmd/looptender/completion_request_unix_test.go) run with `go test -count=1 ./cmd/looptender -run 'CompletionRequest|SessionRequestsCompletion'`. They cover one application with its report, each hold, a changed goal, task or session, unusable files, links and an end between removing the request and saving. The denied control lock is a read-only file, not Codex's sandbox.

The [BB thread request tests](../cmd/looptender/thread_request_unix_test.go) run with `go test -count=1 ./cmd/looptender -run 'BBThread|EachBound|EveryControlState|PersonsHoldRequest|ThreadTheLoopRunsIn|NoteOnlyFrom|RequestsThread|FalseClaim'`. They cover both requests in every control state, each bound value changed in turn, a stop, pause, takeover, goal change or handoff between asking and the check, a failed save, and the callers that are refused. One states the limit: a call that names another thread is taken as that thread, and the records say BB did not confirm it. No BB, plugin or sandbox takes part.

The [command tests](../cmd/looptender/lanes_codex_test.go) show that a request waits through a pause and starts after resume. A stop refuses it. On overflow, `TestIncompleteLaneRequestScan` checks that `lanes list` (text and JSON) and `lanes show` for a pending ID fail with empty stdout. The status line says `request count unavailable`. An idle check reports `child status unverified` without a wake or lane start.

A separate local check of the [CLI](../cmd/looptender/lanes_native.go) at `b758405b` used one pending request and 4,096 temporary files. During overflow, `lanes show` still read an already recorded lane in text and JSON. Removing one temporary file restored the pending listing. These checks used fictional state and no live provider or installed supervisor.

Use fictional briefs and repositories. The request file contains the brief and repository path. Processes running as the same user can write requests. Checking the JSON does not authenticate the writer. [Spawn](../internal/nativelane/spawn.go) saves the brief with handoff instructions in the lane's `prompt.md` and sends it to the lane. Pending entries in `lanes list --json` omit the brief and repository path, but include the ID, route, branch and times. Refusal reasons can include Git errors. Keep the state folder and raw output private.

[`TestCodexLaneRouteReviewPrivacy`](../cmd/looptender/lanes_route_error_privacy_test.go) checks the refusal message for a Codex `extra_args` flag or setting. The message names the flag or category without printing joined values, profile names or paths in setting keys. The configured arguments stay unchanged.

## Codex sandbox checks

A check of what Codex's own sandbox allows a lane is run by a lane on macOS,
not in CI, on scratch repositories only, with no model request and an empty
fictional `CODEX_HOME`.

Codex's sandbox cannot run inside the loopback-only `sandbox-exec` profile
used for stand-in checks: macOS refuses it (`sandbox-exec: sandbox_apply:
Operation not permitted`, Codex 0.177.3, 2026-12-14). So the check is split:

- The scratch repositories, their remotes and the `git daemon` standing in
  for a network remote are made and run inside the loopback-only profile.
- `codex sandbox` runs outside it, with the lane's permission profile, and
  its probes contact only `127.0.0.1`. `lsof` on the Codex process is
  recorded for every run; any socket fails the check.
- A run of the real `codex exec` needs a model, so it uses a local stand-in
  model server and runs inside the loopback-only profile. A command the
  stand-in asks it to run would need Codex's own sandbox, which is refused
  there, so that run checks the arguments `exec` accepts and the events it
  writes, not what the lane can touch.

Every allowed action is paired with a refused control in the same run, and
the person's repository is checked from outside the sandbox afterwards
(branches, hooks, config, `git fsck`). The rows and the first results are in
[Git for Codex lanes](design/codex-lane-git.md#1-what-a-codex-lane-can-do-today).

`go test ./internal/nativelane -run CodexLaneProfile` covers the lane's
generated permission profile as a pure function. It is built from the state
folder and a valid lane ID, never from a folder it is handed. It names only
that lane's own folders, every read-only Git entry and the worktree's `.git`
link, with network exactly as asked. It refuses unsafe state folders, and it
takes a fresh 32-character hex nonce for the profile's name.

What the Codex sandbox check found about those rules (Codex 0.177.3,
macOS, 2026-12-14):

- A profile in the person's own `config.toml` with the same name is merged
  into the generated one: its extra writable folder took effect, while the
  keys the flags set (network, a read-only entry) did not change. Setting
  the whole profile as one inline table merges the same way. So each spawn
  gets its own profile name, `looptender-lane-<nonce>`, which no
  configuration written before the spawn can name.
- Codex reads `*`, `?`, `[` and `]` in a filesystem key as a pattern
  (`contains_glob_chars_for_platform` in its source), so a state folder
  holding them, or braces, is refused.
- On a case-insensitive APFS volume, `git/CONFIG`, `git/Hooks`, `git/INFO`,
  `git/Objects/Info` and `git/COMMONDIR` stayed read-only. A lane folder
  holding a non-ASCII letter, written through its NFD spelling, did too.
  The worktree's `.git` link could not be repointed.

## Adapter contract suite (T1)

The Cursor-only factory cases in `cursor_test.go` additionally cover exact resume
after initialization without terminal success, repeated read/reconstruction with
no prompt replay, and unsafe lifecycle output before and after a saved session.
They retain unknown failure classes and exercise a fictional uninspected version
without granting a fresh-start exception. These native stand-in fixtures add no
Cursor CLI version, live outage, permission, probe, fallback or `runner.Spec`
acceptance. Guard-removal controls should fail when exact resume or the existing
unsafe/saved-session conflict fences are weakened.

`go test ./internal/adapter/conformance` runs the [adapter contract](adapters.md#the-adapter-contract) against the process, Claude Code, Codex, Cursor, Antigravity, generic ACP and BB adapters and a fictional agent defined in configuration. Declarations come from each [runner contract](architecture.md#runner-contract) or, for a configured agent, from the fixture definition. `TestAnOverclaimingContractFailsDeclaredMatches` is the failing control: a BB contract that claims exact resume must fail `exact-resume` and `declared-matches`. The test binary is its own stand-in agent: it is started again as the status command, the wrapper, the CLI or the Codex app-server, and a file in a temporary directory tells it which situation to act out. No provider is contacted. The home and temporary directories are pointed at watched directories for the run.

The [process example](adapters.md#staging-a-fictional-process-in-a-checkout) exercises the same cases with a test wrapper in the checkout. Its negative control substitutes ordinary idle for structured waiting on a fresh subject. Both the waiting case and the check of the declaration must reject the substitution. The CLI remains limited to checking status.

[Sessionpipe observation](../internal/adapter/conformance/sessionpipe_test.go) runs five shared cases and checks the structured waiting and structured errors declarations against private fictional events. Four read tier-0 events only. The fifth, `structured-errors-only`, runs with a fictional tier-1 limits file beside the tier-0 file: a turn that ends with class `rate_limit` reads as rate_limit, and one whose class is a sentence about a limit, or `server_error`, reads as unknown. The negative control replaces permission attention with idle attention and requires the waiting case to fail. The observation fixture skips ten other cases.

Run `go test ./internal/adapter/conformance -run '^TestSessionpipeWakeOnly' -count=1`
for the separate opt-in `send-once` case. A fictional `sessionpipe ask` receives
the exact prompt on standard input. The fixture checks the arguments and
environment for the prompt token and scans small regular files in the adapter
state directory for it. Repeated reads and a factory rebuild must leave the
delivery count at one. A negative control sends again during the rebuild and
requires the shared case to catch the duplicate. Neither fixture uses a live
session.

v0.4.0 Cursor coverage builds its separate factory runner, with explicit exact-resume/owned-stop declarations rather than `SpecFor`. The fictional CLI returns `--version` before any generation/turn receipt, parses `--resume=ID`, and emits init/result lifecycle records. Shared cases cover missing terminal, malformed/oversized output, success-looking output with nonzero exit, exact saved-session reuse after reconstruction, owned stop/foreign-process safety, active-send refusal and prompt privacy. Waiting and typed errors are unsupported and skipped; separate stdout-prose/stderr failure fixtures require class `unknown`. The existing generation/quit acknowledgement and physical-exit cleanup are unchanged. Native macOS race fixture evidence is separate from Linux/Windows execution and real Cursor/account/provider/version acceptance; no live probe is made.

For BB, run `go test ./internal/adapter/conformance -run '^TestBuiltInAdaptersKeepTheContract$/^bb$' -count=1 -v`. The fictional CLI's valid idle response with 12 MiB of padding must pass `bounded-output`. The [fictional CLI](../internal/adapter/conformance/standin_bb_test.go) also prints valid idle JSON and exits 3. `failed-is-not-healthy` must pass with the wrapped exit error and exactly state `unknown`. Run `go test ./internal/adapter/conformance -run '^TestFailedStatusReadRejectsTrustedFactsAndMissingError$' -count=1 -v` for controls that accept idle, lose the error, invent a failed turn or retain a gone flag, error class or queue count.

On Unix, run `go test ./internal/supervise -run '^Test(FailedBBStatusReadTakesNoAction|UnknownErrorNeverHandsOff)$' -count=1 -v`. The [failed read](../internal/supervise/retry_bb_unix_test.go) with idle, active or error JSON must yield one status call, unknown state and no wake, re-prompt, handoff or probe. A [reported turn failure](../internal/supervise/supervise_test.go) with class `unknown` and no read error re-prompts.

Run `go test ./internal/adapter/bb -run '^Test(ShowOutput|SignalExitOfABBCommand)' -count=1` for the writer and injected consumers, including oversized structured errors. Unix fixtures also check exactly 8 MiB, a valid prefix followed by one extra space, draining through a signal exit, timeout and cancellation, and unchanged capture for log, list, tell and stop. These fixtures use no live BB or provider requests.

Every subject in `TestBuiltInAdaptersKeepTheContract` must pass `failed-is-not-healthy`, including the process wrapper, whose valid idle JSON with exit 3 must be a failed read as for BB. An adapter added to the factory needs a stand-in and an entry in that test; a check added to the kit needs a fault in `faults_test.go` that only it catches.

Mutations of the runner that the suite was checked to catch: no refusal of a send into a running turn, a crashed turn read as a rate limit, a completed result accepted from a failed exit, a prompt file created with mode 0644, and a session that is never saved.

`looptender adapter check` runs the one case that only reads, for a process adapter. Its tests (`go test ./cmd/looptender -run TestAdapterCheck`) run on every platform with the test binary as the status command. They check that only the status command is started, once; that the fixture loop's directory is byte-identical afterwards (the status stand-in writes a separate invocation trap, and arbitrary status programs are not sandboxed); that BB, Claude Code, Codex and Cursor loops are refused with nothing started and nothing changed, including the saved BB log position; and that the report repeats neither the wrapper's output nor a path. They also verify current and legacy default configuration names, refusal of two distinct default files and an explicitly empty `-c`, with no status command started on refusal. Focused fixtures accept structured refused/restricted observations, leave policy prose unknown, and check that text output makes no execution or external-side-effect guarantee after construction failure and names the actual offline coverage. It has not been run against a real agent.

## On a machine with Go

```sh
go vet ./...
go test -race ./...
```

The end-to-end tests in `cmd/keepgoing` drive the real CLI against fake `bb`, `claude`, `codex`, and `gh` executables and a local webhook receiver. They need a POSIX shell, so they run on macOS and Linux only.

Guided-setup tests use temporary Git repositories and fake CLI discovery. They cover wizard/flag equivalence, private disabled output, task-file handling, ordered account routing, operating limits, cancellation, existing-file preservation, and checkout/symlink rejection. Structured setup fixtures also cover JSON preview/create consistency, ordered account metadata without account paths, stdin bounds/UTF-8/errors/cancellation, and failed creation without a success report. They make no model calls and do not establish live account or IDE compatibility.

Handoffs that create a BB thread are tested with a fake thread creator in `internal/supervise` and a fake `bb` script through the real CLI: one creation per handoff, a supervisor exit after BB created the thread, a lost or refused answer, a listing that cannot be trusted, the per-loop cap, stop and pause, switch-back, the run graph and event log, and configurations that do not opt in. No real BB thread is created by any test, and nothing was run live.

Guided `fallbacks add` tests reuse those fixtures with a loop created by setup and fictional account directories. They cover a created versus updated fallbacks file; handoff left off, explicitly enabled, and kept off when an absent or explicit `errors.failover_on` would start it; wizard/flag and JSON preview/result equivalence; re-prompts after unusable answers; insertion order with preserved candidates, header, inline and between-entry comments and file modes; withheld account/executable paths in JSON; every refusal leaving files byte-identical, including same-login candidates and symlinked sources; a non-owning BB thread, pending transfer and moved BB target, both before the wizard and under the lock; injected failures at each write step; unconfirmed or ended input writing nothing; and a held tick lock or changed source after preview. Discovery returns nonexistent executables, so no provider can run. BB-thread fixtures add a fictional BB primary and a recording fake for the two read-only listings: same-conversation and other-thread candidates, withheld thread IDs unless requested, every BB refusal, pick lists that drop archived, hidden and malformed entries, strip C0/C1 control, format and separator characters from listed text, page with `more` and keep their place after `ids`, re-prompts, a thread whose provider or recorded model conflicts, a listing that hangs, declined or unavailable listings falling back to typed values, and an assertion that no other `bb` command is run. A POSIX stand-in checks the listing runner's exit status and output cap. `fallbacks handoff`, `move` and `remove` fixtures use a loop with three hand-commented fallbacks: declined, default and ended answers and dry runs write nothing; JSON previews equal written results and repeats report `unchanged`; `handoff on` adds `rate_limit` to other classes and an inline list is changed byte-exactly with its comment kept; removing or moving an entry leaves a file byte-identical to the original apart from that entry's lines, in LF and CRLF files, with detached headings and notes in place and only directly attached comments listed and moved; a removed entry's health record and rejected-handoff count are deleted and its session directory archived while other targets' records stay; a record written after the preview is still cleared; a failed health write is reported and a second run finishes the cleanup; and the fallback in use, a loop's only fallback, unknown or unsafe ids, out-of-range places, an inline candidates list, a non-owning BB thread, a pending transfer record, a moved BB target, a symlinked config, a held tick lock, a handoff after the preview, an unreadable state file, a changed source and injected write failures leave the YAML files, `health.json`, `state.json` and the target directories as they were. A separate manual pass drove a built binary through a pseudo-terminal with fake CLIs to review wording and wrapping at 80 columns. Real logins, model names, quota independence and a live handoff are not verified.

LaunchAgent tests use an injected fake launchctl and temporary private directories. They cover install/status/remove, unchanged holds and ownership, conflicting installers, duplicate refusal, failed bootstrap, interrupted removal, unknown registration, modified/symlinked files, checkout rejection, config-independent recovery, XML escaping, and state-directory binding. macOS also validates the generated plist with `/usr/bin/plutil -lint`. A read-only macOS 26.4 check confirmed exit 113 for a fictional missing service and exit 0 for its accessible GUI domain. These checks do not install a real service or establish login/logout/reboot behavior; live lifecycle and soak checks remain outstanding.

## On a machine or VM without Go

Build a bundle on a machine that has Go, copy it over, and run it there:

```sh
scripts/build-test-bundle.sh linux arm64 out/linux      # writes out/linux/bundle.tar.gz
scripts/build-test-bundle.sh windows arm64 out/windows  # writes out/windows/bundle.zip
```

Unpack the archive in a scratch directory on the target. Then run `src/run-tests.sh` on Linux or macOS, or this on Windows:

```powershell
powershell -ExecutionPolicy Bypass -File src\run-tests.ps1
```

Each package's test binary runs from its own directory, so fixtures resolve as they do under `go test`. The bundle also holds a `keepgoing` binary for smoke checks such as `keepgoing validate -c examples/looptender.bb.yaml`.

## Platform results

These results come from runs of the full bundle. A VM result covers that configuration only.

| Platform | How | Result | Not covered |
| --- | --- | --- | --- |
| macOS 26, Apple silicon | `go test -race ./...` | all packages pass | live provider/service/UI acceptance |
| Ubuntu 26.04 LTS ARM64 | test bundle in a Parallels VM, run as an ordinary user | all 18 test packages pass, including end-to-end, headless runner, and lock tests | x86-64 |
| Windows 11 Arm (build 26300) | test bundle in a Parallels VM | all 18 test packages pass, including the Windows lock and the headless runner's lifecycle, error, and stop tests | the end-to-end CLI tests (POSIX only), x64 |

### Native Linux ARM run

The [Linux ARM workflow](../.github/workflows/linux-arm.yml) runs on Sundays and by hand, on `ubuntu-24.04-arm`, a hosted runner GitHub lists as [free for public repositories](https://docs.github.com/en/actions/reference/runners/github-hosted-runners#standard-github-hosted-runners-for-public-repositories). It is not a required check and does not run on pull requests. Every job first requires an `aarch64` machine and an `arm64` Go toolchain. Four jobs run in parallel:

- `Tests (command)`, `Tests (packages)` and `Tests (scenario)` run `cmd/looptender`, the full scenario suite and every other Go package, without the race detector. The step fails if a package is in no share or in two.
- `Release smoke` builds the release archives with `scripts/build-release.sh`, unpacks `linux/arm64`, and runs `smoke-release.py`, `smoke-memory-package.py --archives` and `smoke-recovery.py --include-cursor` on its executable.

It neither restores nor saves a cache. The Go caches of the other workflows are keyed by operating system only, so an ARM cache would share their prefix. The repository was already at its 10 GB limit on 2026-12-24, and GitHub removes a cache unused for 7 days, so a weekly run would rarely find one. Without a cache the slowest job took 13 minutes against a limit of 45.

**First run, 2026-12-24.** [Run 51611609070](https://github.com/looptender/looptender/actions/runs/51611609070) passed all four jobs. It ran from a temporary branch, since deleted, that added only a push trigger to this workflow on top of `main` at `4d8873e7a`. No product code or test needed a change for ARM.

| Job | Passed | Failed | Skipped | Job time |
| --- | --- | --- | --- | --- |
| [Tests (command)](https://github.com/looptender/looptender/actions/runs/51611609070/job/159525068228) | 3,597 | 0 | 34 | 13 min 6 s |
| [Tests (packages)](https://github.com/looptender/looptender/actions/runs/51611609070/job/159525068749) | 3,938 | 0 | 12 | 3 min 12 s |
| [Tests (scenario)](https://github.com/looptender/looptender/actions/runs/51611609070/job/159525068605) | 88 | 0 | 0 | 6 min 44 s |
| [Release smoke](https://github.com/looptender/looptender/actions/runs/51611609070/job/159525068734) | all three scripts | none | none | 5 min 44 s |

The counts are top-level tests. The skipped tests are subprocess helpers, tests for another platform or a case-insensitive disk, and tests that need an input this run does not give them: jsdom or TypeScript, the previous release, a Traceweave checkout, a browser fixture or a live provider.

**Control.** [Run 51611617810](https://github.com/looptender/looptender/actions/runs/51611617810) had one deliberately failing test in `internal/decide` and one in `internal/scenario`. `Tests (packages)` and `Tests (scenario)` failed, each naming its broken test; the other two jobs passed.

**First scheduled run.** [Run 52088089277](https://github.com/looptender/looptender/actions/runs/52088089277) (2026-12-27, `main` at `b3c58ddd0`) passed all four jobs: 7,697 top-level tests passed, 48 were skipped and none failed, and the three smoke scripts passed.

These are fixtures and stand-ins on a hosted machine, not a live check, so they support [Tier 2](evidence.md#how-support-tiers-work) at most. The race detector, the BB plugin tests and the rollback check do not run on ARM. No device, service, reboot or provider was tested.

### What the full workflow runs

The full workflow runs the Go suite on Ubuntu x86-64, selects native macOS tests, cross-compiles for Windows and runs selected diagnostics, control/storage, transfer and startup tests plus [takeover, loop lifecycle and damaged-control scenarios](#native-scenario-coverage-t4) on Windows, in four jobs: `Windows access diagnostics (storage and controls)`, `Windows access diagnostics (tasks and setup)`, `Windows access diagnostics (adapters, accounts and runs)` and `Windows access diagnostics (processes)`. None of them is the full Go suite, which [does not pass on Windows yet](#full-suite-on-windows). Cite the specific Actions run and jobs when reporting results.

Two required-check workflows produce the six checks on a pull request. The separate panel web-guidance workflow is advisory and is described below. `checks.yml` runs the build, test, four Windows and plugin jobs when a pull request is opened, pushed to or reopened, on pushes to `main`, and on manual dispatch. `contributions.yml` runs only `Contribution metadata`, the one check that reads the title and description, and also runs when those are edited. The same check refuses a pull request that adds or changes a file which is larger than 1 MB or begins like a compiled executable (Mach-O, ELF or PE), naming the path and its size, unless the path is listed in `scripts/contribution-file-allowlist.txt`. That list is empty: when the rule was added nothing on `main` was over 1 MB (the largest file was 140 KB) or began like an executable. It also refuses a text file the change adds or changes that has git conflict markers (a line beginning `<<<<<<< ` or `>>>>>>> `, or exactly `=======`), naming the lines, unless the path is in `scripts/conflict-marker-allowlist.txt`, which is empty too. A merge committed with its conflicts unresolved had put markers in `docs/roadmap.md` on `main` (#162) without any check noticing. It also refuses a title or description that names a BB thread ID (`thr_` and exactly ten lowercase letters or digits, unless it contains `example`) or an absolute home path (`/Users/<name>` or `/home/<name>`, with or without a trailing slash, except `example`, `runner`, `linuxbrew` and `Shared`), giving the line but not the match. It reads the literal `\n` with which the workflow joins title and body as a line break, so the body's first line is checked like any other, attribution credits included. No rule tries to recognise a description pasted from another repository's pull request: no signal in the text says reliably where it came from, and links to other repositories' pull requests are legitimate citations. It fails closed if either revision is unavailable or the revisions have no common ancestor. It also refuses removal or alteration of the exact `## Unreleased` heading, a line added under it in `CHANGELOG.md`, and a `changelog.d/` fragment that is empty, has a Markdown ATX heading, is not a regular file with Git mode `100644`, or is not a lower-case `.md` file directly in that directory: entries go in fragments so pull requests stop conflicting on the top of one file (see [changelog.d/README.md](../changelog.d/README.md)). `scripts/check-contributions.sh --scan-tree <commit>` applies the rule to every file of a commit, and `scripts/check-contributions-test.sh` is its table test, run by the Ubuntu job. Editing a description therefore re-runs that one job and leaves the other five results on the head commit untouched; it does not start or cancel a build. The two results come from different runs, so cite both run links when the metadata check matters. Changing a pull request's base branch does not by itself re-run the build jobs: merge the new base into the branch, which branch protection requires anyway, or close and reopen the pull request.

**Merge queue.** Both workflows also run on `merge_group`, the event of GitHub's merge queue, so every check that branch protection requires reports on a queued merge under the same name as on the pull request. A queue run checks the commit GitHub builds from `main` plus the queued pull requests, which is the tree that lands. `scripts/ci-scope.sh` answers "full" for that event, so the queue never skips the macOS or Windows work. Each queue run has a concurrency group of its own, so neither a push to a pull request nor another queue entry cancels it. `Contribution metadata` has no pull request in that event: it checks the commits and files between the queue's base and the commit that lands, and the title and body of the queued pull request as they are at that moment, read from the API by the number in the queue branch's name. If it cannot read them, it fails rather than check less; its job summary says what it checked. The queue's merge method should be a merge commit, as AGENTS.md asks of every merge: GitHub's merge commits are then exempt and each signed-off commit is checked as it was on the pull request.

**CI time limits.** Each job has a time limit (`timeout-minutes`). A job that reaches it is stopped and reported as cancelled, the same as a job cancelled by a newer push, so the last step of the build-and-test and Windows jobs runs only when the job was cancelled and says which it was in the job summary: either "This job ran out of time: it is not a failing test", with how long it ran and the step it was in, or that it was cancelled before its limit. `scripts/ci-timeout-note.sh` reads the run's steps from GitHub (the jobs have `actions: read` for it) and never fails the job; `scripts/ci-timeout-note-test.sh` is its table test. It was run once at a real limit, on a scratch copy of the workflow with a 2-minute limit ([run 43481521177](https://github.com/connorburgess/keepgoing-agents/actions/runs/43481521177)), and named the step it stopped in. The limits sit about half again above the slowest passing run of the two days before 2026-12-10: 30 minutes for `Other checks` (raised in #947; macOS passes took up to 22 minutes), 18 for the Windows processes and storage jobs (up to 12.0 and 11.6 minutes against a 12-minute limit). On 2026-12-25 three were raised before a slow runner could reach them: `Other checks` to 40 minutes (50 since 2027-01-01), the Windows processes job to 25, and the other two Windows jobs from 12 to 18 (times below). The race partitions got 30 minutes on 2026-12-24: a passing share took up to 18 of its 20, and [run 51530598224](https://github.com/looptender/looptender/actions/runs/51530598224) was stopped at 20 with no failing test. Their own budgets below did not change, so a hung test in the command or scenario share still stops there. `scripts/ci-workflow-test.py` fails if a job's timeout note names a different limit from the job. The macOS Swift cache is restored in one step and saved in another that may take at most 4 minutes and cannot fail the job, so a slow or failing upload after passing tests no longer cancels it. Merge queue runs never save a cache: a cache saved on a temporary queue branch can be read only by that branch, so the save gained no later run anything, and a hung Go cache save after passing tests used up a race partition's limit (queue run 48498085717). `checks.yml` only restores the Go caches (`setup-go` runs with `cache: false`, because its own save runs after the job's steps and cannot be given a time limit). The `Warm caches` workflow (`cache-warm.yml`) saves them, once a day and on request, on `main`, where every pull request and merge queue run can read them: it builds every package and compiles every test, plainly and under the race detector, on Ubuntu and Windows, saves the Go caches in a step limited to 10 minutes that cannot fail the job, then deletes the Go caches it replaces; on macOS it builds the Swift menu and saves its cache. A pull request merged through the queue leaves no cache of its own on `main`, because the push run that follows is a duplicate of the queue run and skips every job. So `Warm caches` also saves the two small caches that a full push run would save and that nothing else saves on `main`: the BB plugin's npm packages and the checked archive of the previous release. In 2026-12-08 to 2026-12-10 pull request runs, a Go cache hit took the median `Race partition 0` from 12.2 to 9.8 minutes, `Windows access diagnostics (processes)` from 11.6 to 7.9 and `Other checks (ubuntu-24.04)` from 8.8 to 7.2. `scripts/ci-workflow-test.py` fails if a Go job saves the Go caches or restores different paths or keys from those `Warm caches` saves, if `Warm caches` runs on anything but its schedule and a manual request (`pull_request_target` and `workflow_run` included), if any `Warm caches` job other than the Go one can write to Actions (which deleting a cache needs), and if any step other than a cache save may continue on error.

**Early CI rule feedback.** Ubuntu runs the scope, contribution-file and timeout-note regressions before vet, build and the native race suite. The workflow regression also checks that Windows native test steps obey documentation-only selection. The command runner already executes the static panel read guards before its lifecycle partitions; no separate guard invocation repeats them.

**Module downloads.** Every Go job in `Checks` and the `Warm caches` Go job download their modules in one step, `scripts/ci-go-mod-download.sh`, after restoring the Go caches and before any build or test. A download that breaks off (run 49643182993 and a Windows job in run 49668484733 failed before any test ran when the pinned Studio module stopped mid-download from proxy.golang.org) is tried up to three times, 5 then 10 seconds apart, and the log says which try succeeded (`go mod download succeeded on try N of 3`) or that all three failed. Every failure is retried except a checksum mismatch, which fails at the first try: the script stops only on the go command's own `SECURITY ERROR` line, a line of its own that a proxy's status reason (printed after the status code) or response text (printed indented) cannot produce. A missing version costs two more short tries and then fails with Go's own message. A wrong stop would only fail the job, as a broken download did before. Only the download is retried, never a build or a test, and `GOFLAGS`, `GOPROXY` and `GOSUMDB` are left as they are. `scripts/ci-go-mod-download-test.sh` runs the script against a loopback stand-in proxy that fails once and then serves a module, that always fails, that answers 503 with a status reason and response text naming a checksum mismatch (retried), and that serves a module with a wrong checksum; `scripts/ci-workflow-test.py` fails if a Go job's cache restore is not followed by this step under the same condition as its `setup-go`.

**Native command race budget.** The command package's tests run under the race detector as four partitions, each on its own runner (job `Race partition N (os)`), because one runner could not hold the whole package: its two in-job partitions plus the other packages used 91 to 99 percent of the shared 600-second budget on macOS, and merge queue run 45007959493 ran out of it with no failing test. `scripts/ci-race.py command N` compiles the race binary, lists every test, example and fuzz target, splits them by weight (`scripts/ci-race-weights.json`, seconds per slow test on the Ubuntu runner; every other test counts 0.25) and runs share N within its own 600-second budget. Each leg computes the whole split and refuses to run unless every listed name is in exactly one non-empty group, then checks that its share started and finished exactly once, including Go's fuzz seeds. The three static panel read guards (`TestDockHiddenTabReadsNothingG1`, `TestDockReadsTimeOutG2`, `TestDockQuotaOnlyReadsAfterExplicitReview`) used to run first, in a group of their own, after a timeout under load; they are now ordinary tests and no longer run first. That is acceptable because each runner now carries a quarter of the package instead of all of it, and `ci-race-test.py` fails if the weights ever put all three in one partition. The weights decide balance only: a new or unlisted test is assigned automatically, so a test cannot be in no partition or in two. `scripts/ci-workflow-test.py` and `scripts/ci-race-test.py` fail if the workflow's matrix does not list exactly the indexes `PARTITIONS` names. Regenerating the weights is described [below](#race-weights). When a partition runs over its budget, the failure message and job summary name the partition, how many tests finished, the tests still running and the five slowest finished ones. After its command tests, each leg runs its share of the scenario package (`internal/scenario`), split test by test the same way: one race binary, every listed test in exactly one non-empty group (weights from the `split` map), the leg's share selected with `-run '^(A|B)$'`, checked to have started and finished exactly once, within its own 300-second budget ([measured times](#race-margins)). The smaller budget keeps an overrun's message inside the job's limit after the command partition's 600 seconds. The package used to run whole in one leg, where it took about 350 seconds of the 600 that `go test` allows a package, and one merge queue run (49491352738) ran out of it with no test hung. The supervise package (`internal/supervise`), whose tests run one after another, is shared the same way with its own 300-second budget. Then each leg runs a share of the other packages through `go test -race` (spread by the `packages` weights, counting each leg's command, scenario and supervise load; the split is checked to cover every package once, and the scenario and supervise packages are in no package share). The `Other checks` job runs everything else: formatting, vet, build, the smoke and recovery checks and the Swift preview. The required names `Build and test (macos-15)` and `Build and test (ubuntu-24.04)` are two names for the same gate. It checks the plan, the partitions, `Other checks`, `BB plugin typecheck`, rollback and all four Windows jobs. Branch protection requires only those two names (and `Contribution metadata`), so a job the gate does not wait for cannot block a merge; `scripts/ci-workflow-test.py` fails if the gate's `needs` is not exactly the set of the workflow's other jobs, so a job added later must be waited for. Failure, cancellation and unexpected skips fail the gate. The [gate](../scripts/ci-gate.py) accepts skips that the plan explicitly allows. Both gates wait for all jobs, so no extra required context is needed; a matrix job's result covers both operating systems, so a failure on either fails both gates. Every `go test -run` step goes through `scripts/ci-go-test-ran.py`, which fails if go succeeded but no package ran a test (a renamed test would otherwise leave a pinned pattern matching nothing and exit 0). The three [Windows scenario steps](#native-scenario-coverage-t4) also set `CI_GO_EXPECT_PASS` to the required names. The wrapper reads Go JSON events and checks the passes at the listed depth. It checks top-level tests for takeover and individual damage cases for Stop and Pause. A missing, skipped, extra or repeated pass at that depth fails the step. Parent results cannot stand in for individual damage cases. The wrapper forwards output and preserves a failing Go exit status. Other steps still accept a pattern that runs only part of its list. Windows has no full race suite: its jobs run only the pinned steps, so they are the only place Windows-only tests run. `scripts/ci-windows-inventory.py` (run on Linux in CI, with `scripts/ci-windows-inventory-test.py`) lists the tests in files that build only on Windows (a `windows` build constraint or `_windows_test.go` name) and fails if one is selected by no pinned Windows step for its package, so renaming such a test out of its pattern fails CI instead of silently dropping it. It does not see tests that are not in Windows-only files but skip themselves elsewhere (a `runtime.GOOS` check), or a Windows-only test whose step exists but never passes on the Windows runner. Not covered: the weights go stale as tests change (balance drifts, coverage does not), and a single test slower than the budget cannot be split.

<a id="race-weights"></a>
**Refreshing the race weights.** Each `Race partition` job keeps its logs for 7 days as the artifact `race-partition-N-ubuntu-24.04`. Refresh the weights when the `command partition N of 4` lines show one partition heaviest run after run:

1. List recent passing merge queue runs: `gh run list --workflow checks.yml --event merge_group --status success`. Use at least five, so that one slow runner does not set a weight.
2. Download all four partitions of each into its own folder: `gh run download <run> -n race-partition-<N>-ubuntu-24.04 -D <folder>/<run>/<N>`.
3. Run `python3 scripts/ci-race.py weights <folder>/*/*/{command,internal-scenario,internal-supervise}-*.jsonl > new.json`, then replace `scripts/ci-race-weights.json` with it. It takes the median per test (the upper middle value for an even count) and lists tests of 2 seconds or more. A test's time includes its parallel subtests, which Go leaves out of the parent test's own time. It refuses a log with a failed or unfinished test, because such a log is missing tests or holds times that do not represent a pass. The `packages` and `default_package` values are not regenerated: take the median of each package's `ok` line in `packages-N.log`, and for a shared package the median over runs of its shares' wall times added up.

<a id="race-margins"></a>

**Race partition margins.** With three partitions, a race job reached a time limit four times in three days with no failed test: the job limit in runs [52202262401](https://github.com/looptender/looptender/actions/runs/52202262401) and [52311435605](https://github.com/looptender/looptender/actions/runs/52311435605) (the second after a 695-second checkout), and the scenario share's 300 seconds in [52413728358](https://github.com/looptender/looptender/actions/runs/52413728358) and [52655897314](https://github.com/looptender/looptender/actions/runs/52655897314). Seconds over the 62 run attempts of 2026-12-27 to 2026-12-30 (pull requests and the merge queue), median and worst of the shares that passed:

| Stage | Limit | Partition 0 | Partition 1 | Partition 2 |
| --- | --- | --- | --- | --- |
| Whole job | 1800 | 1094, 1482 | 968, 1340 | 973, 1331 |
| Command share | 600 | 442, 520 | 433, 515 | 425, 519 |
| Scenario share | 300 | 215, 296 | 122, 168 | 103, 161 |
| Other packages | 600 each | 139, 427 | 127, 424 | 136, 433 |

There were three causes. The weights read only a test's own `Elapsed`, which leaves out its parallel subtests, so 51 scenario tests that do most of the package's work counted as 0.25 seconds and share 0 got more than half of it (a median of 901 of about 1660 seconds of test time). `internal/supervise` ran whole in one partition: its median was 282 seconds and its worst 386, so the partition that got it was the slowest. The command shares were already even, and only more partitions make them shorter.

So the weights now count parallel subtests, `internal/supervise` is shared test by test, and there are four partitions. Refreshing the weights alone would have fixed only the scenario share. Raising the limits would have made a real hang take longer to stop and left the jobs as slow. The cost is one more Ubuntu runner per run. The time limits did not change. The scenario and supervise tests that take longest try many combinations or run the built command through real timeouts; they are slow by design, and none was removed or shortened.

In [run 52666566868](https://github.com/looptender/looptender/actions/runs/52666566868), the first with this change, the four jobs took 701, 965, 929 and 784 seconds of 1800, the command shares 266 to 378 of 600, the scenario shares 96 to 136 of 300, the supervise shares 32 to 89 of 300, and the other packages 57 to 122. That is one run, on which the runners may have been fast or slow; the table above shows how far runs differ. A throwaway branch then hung one stage in each partition ([run 52666580307](https://github.com/looptender/looptender/actions/runs/52666580307)): the command, scenario and supervise hangs stopped at their own 600, 300 and 300 seconds and the hung ordinary packages at `go test`'s 10 minutes, so the job limit was never what stopped them. The command, supervise and package failures named a hung test. The scenario failure did not: it lists five of the tests still running, and most of that package's tests start together, so look in `internal-scenario-N.jsonl` for the tests that never ended. The jobs ended after 13.6, 14.1, 15.0 and 22.1 minutes, all inside the 30-minute limit.

The weights of 2026-12-30 for the command and scenario tests and the packages come from merge queue runs 52392191401, 52397669746, 52397729204, 52397802452, 52403097943, 52405483172, 52405486235, 52405567527, 52651807136 and 52655504443. The supervise weights come from run 52666566868 alone, the first to log its tests one by one.

**2027-01-01 refresh.** Command partition 3 was slowest in six of seven passing merge queue runs. In [the timed-out job](https://github.com/looptender/looptender/actions/runs/53189390855/job/164711092848) on `b599cccdd`, it reached 600 seconds after 1,069 tests. The demo recovery test alone took 50.9 seconds and had the default weight of 0.25 seconds.

The new command, scenario and supervise weights use the four artifacts from each of these passing runs, in order: 53155841414, 53156812279, 53162094926, 53164998145, 53165057813, 53171416326 and 53184720035. Package weights use the same runs, rounded to whole seconds for medians of at least 10 seconds. For each shared package, add the four elapsed times from the first to last event in each log before taking the median across runs.

To check the effect on other runs, generate command weights from just the first five. For each of the last two runs, use `timings` on all four logs and pass the combined test names to `partition` with the old and regenerated weights separately. Sum the recorded seconds for each group. The largest such sum fell from 523 to 484 seconds and from 525 to 488 seconds. These are estimates from recorded times. Runner speed and test concurrency can change actual elapsed time.

**Compiling the command before the budget starts.** Some command tests build the command themselves with a plain `go build`, and two build it with `-trimpath -buildvcs=false`. Go caches the two forms apart, and neither shares compiled packages with the race build, so the first test in each partition to need one paid for a cold compile inside the 600 seconds. The daily cache holds the plain form, so that cost appeared only when no cache was found (35 to 85 seconds in the first such test of each partition in runs 51209381431 and 51238253368); it never holds the `-trimpath` form. `scripts/ci-race.py` now builds the command both ways once, without the race detector, before the budget starts, and prints how long each took; together they took 76 to 109 seconds in run 51255095084, which found the daily cache. The tests still run their own builds, which find the packages already compiled. The compile still counts toward the job's 30-minute limit. `ci-race-test.py` fails if a command test builds the command with other flags than these two forms.

**Run plan and runner demand.** Full 4-partition Go race coverage (`cmd/looptender` plus every `internal/...` package) runs on `ubuntu-24.04` (`1x` billable multiplier). Because macOS runners carry a `10x` billable multiplier and org-wide macOS concurrency is tight (~5 concurrent slots), the macOS runner no longer launches three redundant full-repo race VMs: `scripts/ci-macos-race.py` runs every macOS/Unix `internal/` platform package, the [network-cut tool](live-network-cut.md) and all `cmd/looptender` macOS/service/daemon/freeze/socket tests under `-race` on the single `Other checks (macos-26)` runner (`scripts/ci-macos-race.py --check` fails on Linux CI if a `*_darwin*.go` file falls outside that coverage). On pull requests, `Plan the run` (`scripts/ci-plan.py`) inspects the changed files and outputs per-area flags so `ci-gate.py` accepts explicitly planned skips while still failing unexpected skips:
- Docs/markdown-only PRs skip Go race, Windows, BB plugin, and `macos-26`, while `Other checks (ubuntu-24.04)` runs CI self-tests and `TestDocumentMatchesTheTable`.
- BB-plugin-only PRs (`integrations/bb-plugin-keepgoing/`) run `BB plugin typecheck` (with npm caching) only.
- PRs that change `tools/coordinator-workflow/`, `tools/continuation-handoff/` or `tools/cortex-feedback-workflow/` (other than Markdown alone) also run `BB plugin typecheck`, because that job runs those tests. Changes to the skill scripts they import, under `integrations/bb-plugin-keepgoing/`, already select it.
- Panel-UI-only PRs (`cmd/looptender/dockui/`) run `BB plugin typecheck` and `TestDock|TestPanel` under `-race` on Ubuntu. If one changes `index.html`, `dock.js` or `routes-help.html`, which only the Windows program contains, `Windows access diagnostics (storage and controls)` runs too. That job vets the Windows build with those files in it and runs the `TestDockPRDelivery` tests. It also serves `index.html`, `dock.css` and `dock.js` from the Windows program, and fails if one is empty or if any page file refers to another site. It does not run the page's script; Ubuntu does. The other three Windows jobs stay skipped, and changes to `dock.css` or `expired.js` alone select none.
- macOS-menu-only PRs (`integrations/macos/`) run `Other checks` on Ubuntu and `macos-26` (with cached `integrations/macos/.build`).
- Any other draft PR gets a [light run](#draft-light-runs).
- Ready PRs skip `Other checks (macos-26)` when only portable shared Go packages changed, skip Swift build/test when `integrations/macos/` and menu contracts did not change, skip `Windows` when only Darwin/Unix/Linux-only Go files changed, and skip redundant `ready_for_review` re-runs when the same SHA already passed on Ubuntu and requires no macOS job.
- `merge_group`, non-duplicate pushes to `main`, manual full runs, and any error or file-list truncation run everything (`full` Ubuntu race + `ci-macos-race.py` + `smoke` + cached Swift + all four Windows jobs + `BB plugin typecheck`). The required `Build and test (ubuntu-24.04)` and `Build and test (macos-15)` gate jobs continue to wait on every job in `checks.yml`. When GitHub has no macOS runner they also wait for the later tries described below.

<a id="draft-light-runs"></a>**Light runs on drafts.** The organisation can run 20 jobs at once, and drafts took about a third of the runner time on 2026-12-30. So a draft whose changes would need more than the documentation-, plugin-, panel- or macOS-menu-only sets above gets a light run: `Other checks (ubuntu-24.04)`, the rollback check and, where the files need it, `BB plugin typecheck`. The Go race partitions, the four Windows jobs and the macOS race suite do not run. If macOS menu files changed, `Other checks (macos-26)` still runs for the menu. The race partitions are the only jobs that run the whole Go suite, so **a green light run does not mean the Go tests passed**: run the tests for your change locally, and expect race and Windows failures only once the pull request is marked ready. Marking it ready starts the full run on the same commit.

To tell a light run from a full one, read the names of its gates. A light run reports `Draft light run - Build and test (ubuntu-24.04)` and `Draft light run - Build and test (macos-15)`, and the summary of `Plan the run` begins with `LIGHT RUN`. It never reports `Build and test (ubuntu-24.04)` or `Build and test (macos-15)`, the names branch protection requires, so on a head whose only run was light GitHub treats the required checks as missing. Anything that decides whether a pull request may be queued must look for the two exact required names, not for a green run or for a name that contains them. A plan that cannot tell whether the pull request is a draft, or which files it changes, runs everything under the ordinary names.

A light run also never counts as the earlier pass that lets a `ready_for_review` run be skipped: `scripts/ci-plan.py` reads that run's jobs and wants both exact gate names. That skip does not happen at present in any case, because the plan looks the run up by the pull request's merge commit while GitHub lists runs by the head commit.

**The push after a merge.** The merge queue has already checked the commit that lands, so the push to `main` does no work when `scripts/ci-plan.py` finds a `merge_group` run of `checks.yml` on exactly that commit that passed. It reads that run's jobs, not its conclusion, because a queue run whose first macOS try got no runner ends as `failure` with both gates green. In the 30 merges to 2026-12-23 this happened 8 times, and each push started the whole run again. A run counts only if both `Build and test` gates are listed once and succeeded, and the gate's own rule (`verdict` in `scripts/ci-gate.py`), applied again to the listed jobs, accepts them with nothing planned away. A failure, a job stopped at its time limit, a macOS job cancelled after it had steps, three tries without a runner, a skipped job, a missing gate, another commit, event or workflow, and an answer that cannot be read all run everything. `scripts/ci-plan-test.py` checks this against job lists recorded from six queue runs (`scripts/testdata/ci-merge-queue-runs.json`). The push run saves no artifact that a release or another workflow reads: release builds start from a tag and build their own files.

**macOS setup caching.** Only `Other checks` disables the optional setup-go cache
on macOS; Ubuntu retains it. A [native macOS job on d6b4a2a4](https://github.com/looptender/looptender/actions/runs/47127917926/job/144346822700)
hit its 15-minute limit after a cache restore failure and about ten minutes in
setup. A rejected-download timer in the pinned action is a leading explanation,
not an instrumented hosted cause. Toolchain pins, test deadlines, selection,
Go's local caches and the separate Swift cache are unchanged. Full cold native
CI completion still requires execution evidence.

**The macOS other-checks time.** `Other checks (macos-26)` has a 50-minute limit. A full run (merge queue, or a pull request that needs the Swift steps) is all cold builds and native tests on one runner: memory staging, `go build ./...`, the macOS race suite, smoke and recovery, the Swift menu preview and the presence helper. Over 28 successful full runs between 2026-12-08 and 2026-12-10, merge queue runs took 16.2 to 19.8 minutes (median 17.5) and pull request runs 10.2 to 19.1 (median 12.9). At the old 20-minute limit merge queue run 48462052666 was stopped at 20.4 minutes in the presence helper step, with every earlier step passed and the same steps about 1.5 times slower than in pull request run 48463577166. The limit was raised to 30 minutes then, rather than the job split or the Go cache restored on macOS (see above); every step and command is unchanged. On 2026-12-24 the last ten tries that ran took 22.5 to 28.1 minutes, five of them over 27, and the longest that day took 28.7. The limit was raised to 40 so that a slow runner does not fail a passing run. On 2027-01-01 passing runs took 27 to 40 minutes, and [run 53106472954](https://github.com/looptender/looptender/actions/runs/53106472954) was stopped at 40 with no failing test, so the limit is 50 now. In that run the race suite took 27.6 minutes instead of 16 to 20, because of new tests for saved holds. Those that do not depend on macOS are listed in `LINUX_RACE_ONLY` in `scripts/ci-macos-race.py`: they run under the race detector in the Linux race partitions only. `ci-macos-race.py --check` fails when a listed test no longer exists or its file does not build on Linux. The expected time is a measurement, not a bound: the job has grown, and splitting it is the next step.

**The macOS command race limit.** The last part of the macOS race suite runs the selected `cmd/looptender` tests (1,114 on 2026-12-25) from one compiled test program, one after another, under a go test limit of 8 minutes (`-test.timeout=480s`, set when the suite was introduced on 2026-11-25, for far fewer tests). In merge queue [run 51798838974](https://github.com/looptender/looptender/actions/runs/51798838974/job/160137102250) the limit was reached with 1,049 of the 1,114 tests finished and no test hung: the one running had started 4 seconds earlier. That dropped a docs-only pull request from the queue. In the 14 other jobs that ran the step that day (13 merge queue, one pull request), compiling and running those tests took 349 to 488 seconds together (median 460); the compile took 38 seconds in the failed run, the only one whose log shows it, so passing runs used roughly 310 to 450 of the 480 seconds. `scripts/ci-macos-race.py` now compiles once, outside any limit, and runs the tests as three shares, each a separate run of the same program with its own 8-minute limit. A share is every third test name in sorted order, so the shares are disjoint and together are the whole selection; each share must start and finish exactly its own tests, as the single run had to. On the failed run's own times the shares would have taken 161, 127 and 186 seconds for the 1,049 tests that finished, and the 65 that did not finish (18, 23 and 24 per share, at an average under half a second a test) add about 10 seconds to each: under 200 of 480 seconds on the slowest runner seen. Two shares were measured first and left too little room: the five slowest tests of that run all fell in one, which came to 301 seconds before its unfinished tests. A hung test still fails its share at 8 minutes, at most about 14 minutes after the first share starts on a runner that slow, where the single run needed 8. The slowest tests in that run were `TestBuildSecuritySwapsAndRunsRealBinary` (60 s), `TestPanelSuspendedServerIsRunningButNotAnswering` (35 s), `TestPanelPersonOpenTakesOverIdleAgentPanel` (19 s), `TestACompletionRequestIsRefusedAfterAChange` (15 s) and `TestLimitsTheReaderAlwaysHadDoNotStopAnAccept` (11 s). A passing run printed no test times before; each share now prints, and adds to the job summary, how long it took against its limit and its five slowest tests, so the next measurement needs no failed run. No test, selection or race setting changed. In pull request [run 53114165086](https://github.com/looptender/looptender/actions/runs/53114165086) the three shares took 223, 236 and 460 of 480 seconds: sorted by name, the three slowest tests (`TestBuildSecuritySwapsAndRunsRealBinary` 89 s, `TestDemoRunPlaysLimitWaitWakeAndRecovery` 62 s and `TestPanelSuspendedServerIsRunningButNotAnswering` 52 s) had all come to the third. They are now listed in `SLOW_COMMAND_TESTS` and dealt out first, one to each share, and the other tests follow by name as before. `scripts/ci-macos-race.py --check` fails when a listed test is gone, when two of them are in one share, or when a selected test is not in exactly one share. When a share passes two thirds of its limit, add a share (`COMMAND_SHARES`) rather than raise the limit.

**When GitHub has no macOS runner.** `Other checks (macos-26)` sometimes never gets a machine: GitHub gives up after 15 to 30 minutes, lists the job as cancelled with no steps, and annotates it "The job was not acquired by Runner of type hosted even after multiple attempts". In the seven days to 2026-12-22 this happened to 35 of 386 completed macos-26 jobs, 24 of them in the merge queue; 16 were on 2026-12-22. No Ubuntu or Windows job waited out that limit. Until this was handled, the `Build and test` gates failed, and the merge queue dropped a pull request in which no test had failed. A workflow cannot rerun one job while its run is still going, and the queue acts as soon as a gate fails, so the other try has to be inside the same run:

- When GitHub abandoned `Other checks (macos-26)`, `Other checks (macos-26, second try)` starts at once. It runs the same steps, shared through a YAML anchor so they cannot differ, on the same image with the same limit. If GitHub abandons that too, there is one `third try`.
- `scripts/ci-gate.py` accepts an abandoned job only when a later try succeeded, and only after reading the run's job list and finding that the abandoned job had no runner and no steps and that the Ubuntu leg passed. If it cannot read the list, it fails.
- A failed test, a job stopped at its time limit and three tries without a runner still fail both gates. Nothing is optional, and an unrun check never counts as a pass.

The abandoned try stays listed as cancelled on the commit, and GitHub gives the whole run the conclusion `failure` even when both gates pass: read the required gates, not the run's colour. In the trial a third try passed 94 minutes after the first was requested, which fits the queue's 180-minute limit; three slow give-ups on a day when Ubuntu runners are also short could come close to it. GitHub's API calls such a job `cancelled`, but the jobs that need it see the result `abandoned`, a word GitHub does not document; all 35 cases above had it. If GitHub changes the word, no later try starts and the gates fail as before. The added jobs and the gates have read access only (`contents: read`, `actions: read`). Of 20 macos-26 jobs created within five minutes of a give-up in those seven days, 17 got a runner; that is a small sample, not a promise. In 16 of the 35 cases this repository had no other macOS job running, so its own concurrency does not explain them. This covers `Checks` only: `Warm caches` and the two workflows that use `macos-latest` are not required by the queue and have no second try.

**The Windows jobs' time.** The workflow allows 25 minutes for `windows-processes` and 18 minutes each for `windows-acl`, `windows-tasks` and `windows-runs`. In [run 51687984162](https://github.com/looptender/looptender/actions/runs/51687984162) (2026-12-25) they took 17.0, 11.8, 11.3 and 7.5 minutes; in the run before it, `windows-tasks` took 8.5 and `windows-runs` 10.3. The limits of `windows-processes` (18) and of `windows-tasks` and `windows-runs` (12) were raised after that. None is a required check by name, but the `Build and test` gates wait for every one, so a cancelled Windows job fails a merge queue entry. The storage job alone ran 8.6 to 12.0 minutes (median 10.8) over 33 successful runs on 2026-11-30 and was cancelled at its limit once (run 46366064347) with no failing test; the task, account and run steps that followed the transfer steps now run in their own job, with every step and command unchanged, and the storage job keeps the first half. The expected time of each is a measurement to take from the first runs on this change, not a bound. The tasks job then ran 5.9 to 8.8 minutes on the first runs that included the change that cut its test time (PR 837), and before it 8.3 to 11.7 minutes, cancelled at its limit with no failing test in merge queue runs 47652322435, 47654844294 and 47668719495, none of which included PR 837. Its time is mostly test time on slow Windows file I/O, not building: in the 8.8-minute run, `internal/adapter/conformance` took 84 s (each built-in adapter's contract cases, and each injected fault's case, including one that waits for a hang to time out) and `internal/rungraph` 39 s (hundreds of durable record replacements in the retention and trigger bound tests), and the same steps ran 1.4 times slower than in the 6.4-minute run on the same tests. So it is split at the snapshot step, with every step and command unchanged: tasks and setup keep the first half (3.4 to 5.2 minutes of those runs, setup included), and the adapters, accounts and runs job takes the second (2.5 to 3.6 minutes of test steps, plus its own checkout, Go setup and race build of `cmd/looptender`). The adapters, accounts and runs job runs the whole `internal/snapshot`, `internal/accounts`, `internal/adapter/conformance` and `internal/rungraph` packages rather than name-filtered subsets; process diagnostics repeat detached start 20 times under a six-minute test deadline. Historic timings from the earlier split are not a current runtime bound: the unconditional not-found retries in the earlier Windows record change pushed storage diagnostics close to its limit and made detached start exceed its deadline. Marker-aware reads remove the scheduled delay for truly missing records. Cite the current-head run and its individual job results before claiming current CI timing or success.

**What runs for a documentation-only change.** When every file a pull request changes is documentation, the Ubuntu build-and-test job runs everything as usual, including the tests that read the documentation (the generated adapters table, the examples, the contribution metadata), and the macOS and Windows jobs skip their work. `scripts/ci-scope.sh` decides, from the files the pull request changes against its base:

- Documentation is: anything under `docs/` or `LICENSES/`; Markdown files elsewhere; and the top-level `LICENSE`, `LICENSING`, `NOTICE`, `COPYING` and `AUTHORS` files, with or without an extension.
- Never documentation, whatever the file is called: anything under `cmd/`, `internal/`, `scripts/`, `schema/`, `examples/`, `.github/` or `.bb/`, and anything in a `testdata`, `fixtures`, `__fixtures__` or `node_modules` directory. So a Markdown test fixture, the pull request template and the workflow itself all run everything.
- Anything else, an empty list, a renamed file whose old name is not documentation, a checkout that is not a pull request merge, and any error all mean "run everything". So do pushes to `main` and ordinary manual runs.

The jobs are not skipped; their steps are. Branch protection requires `Build and test (macos-15)`, `Build and test (ubuntu-24.04)` and `Contribution metadata` by name, so each job always starts, decides in its second step, and reports success under its usual name with the later steps marked skipped and a line in the job summary saying why. For a code change nothing differs from before. The BB plugin job is not gated and always runs. `scripts/ci-scope-test.sh` is a table of file lists and the answer for each; the Ubuntu job runs it.

The gate keeps the name `Build and test (macos-15)`, but `Other checks` runs its macOS leg on `macos-26`. That image's `/usr/bin/git` is `git version 2.50.1 (Apple Git-155)`, the one build the Darwin shared-paths collector admits; `macos-15` (arm64 and Intel) ships Apple Git-154, which the collector refuses, so its native tests fail there. If an image update changes the default Xcode and with it the system Git, those tests fail rather than skip.

A manual run of the Checks workflow with a `base` commit previews the decision for a branch as if it were a pull request against that commit. Its macOS jobs and the `Build and test` gates report as `Scope preview - …`, so a preview can never satisfy a required check. It previews only the documentation decision above, made by `scripts/ci-scope.sh`: `Plan the run` does not read `base` and selects every job for any manual run.

One limit: a pull request runs the workflow and script as that pull request has them. One that edits either is run in full, but what "in full" means is then its own version, as for any workflow change; that is for review to catch.

Systemd user-service tests use a fake manager with structured show properties and temporary private unit files. They cover lifecycle and unchanged controls/ownership, duplicate/competing installs, dry runs, interrupted install/removal (including failure after deleting the unit), broken-config recovery, unknown/malformed/oversized replies, foreign fragments/drop-ins, XDG paths, changed files, and escaping. A native Linux fixture runs `systemd-analyze verify --generators=no` on a generated unit without installing or starting it. No live user bus, lingering change, login/logout/reboot check, agent call, or soak is part of this evidence.

Service-health assessment uses pure table tests plus fake launchd/systemd and local diagnostic responders. Fixtures verify missing registration despite a responder, failed/disabled units, unknown data, build differences, overdue waiting checks and the exact grace boundary, long-running checks, unchanged holds/ownership, no provider calls, and text/JSON redaction. Assessment performs no repair. Recorded, loaded Linux service status adds a bounded structured execution query; separate fixtures cover result/exit mappings, zero versus missing exits, unknown codes, malformed/oversized/error replies, changed identity/state, redaction, unchanged private files and holds, and removal despite unavailable diagnostic fields. All execution-failure evidence uses fake managers, not a live installed service. These fixtures do not verify installed-service identity or live recovery.

Service-executable inspection uses native temporary-file fixtures on macOS/Linux for matching/different content, symlinks, missing files, absent execute bits, denied reads (non-root), FIFO rejection/nonblocking open, size bounds, cancellation, and identity/metadata changes. A native fixture hashes the test executable; script fixtures have a marker proving they were never run. Fake-manager status tests verify both service backends, unchanged controls/recovery files, no provider calls, redaction, and removal with a missing executable. The comparison concerns on-disk files only; loaded process images, executable validity, signing, effective execute access, live service startup/recovery, and adversarial filesystem changes are not verified.

Linux service-to-daemon binding uses pure tables and fake-manager queries to cover matching identities, mismatches, reused PIDs with changed invocation IDs, old/manual daemons without identity, malformed/oversized/failed manager responses, and changed unit identity/state. A Linux-only integration fixture compares fake manager metadata with a real local authenticated responder using a fictional invocation environment; it checks human/JSON redaction, absent/stopped responders, unchanged private files/holds, and zero provider calls. Shared daemon-info tests cover optional metadata, invalid invocation redaction, backward-compatible responsiveness, and fresh challenge verification. This is not evidence of a live installed service, process-image identity, or macOS binding.

Child-input precedence is tested through the real fake-CLI adapter and supervisor poll with a three-second test deadline, separately from command-level control-cycle timing. It no longer assumes that notification scanning plus parent/child subprocess inspection always fits a 500 ms poll under race/build load. Existing daemon fixtures still verify early timer advancement, bounded slow commands, holds, tick-lock contention, and saved-cursor deduplication. A deterministic supervisor fixture cancels during observation after consuming a one-shot signal: no early check, replay, prompt, or hold mutation occurs, and the next ordinary tick still records the child's awaiting-user hold without sending or probing. Production polling limits and at-most-once notification semantics are unchanged.

`go test ./internal/prompt -run 'ChooseGoalForm|ComposeWakeOnChange|ConversationHash'` holds the table test of the rule that sends a goal in full or as one line under `loop.prompt_goal_on_change`, and shows that with the setting unset the message is byte-identical. `go test ./internal/supervise -run GoalOnChange` drives a fake adapter across ticks through each trigger (revision, a session reset that leaves no saved session, another conversation, a failed full send, the short-send limit) and checks the recorded size and form, and that neither goal text nor conversation identity reaches `state.json` or `runs.jsonl`. `go test ./internal/supervise -run 'GoalAndContextPartsKeepTheirOrder|HandoffBriefCarriesTheFullGoalBeforeTheContext'` runs every combination of `prompt_goal`, `prompt_goal_on_change` and `prompt_context` and checks, by their fixed tag lines, that the wake header, the prompt, the goal (full or short) and the supervision context block come in that order, that a handoff brief keeps the full goal before the context, and that the recorded size is the whole message. In v0.4.0; fixtures only, no live provider, and tokens are not measured.

## BB setup plugin

Run `npm ci`, `npm run typecheck`, and `npm test` in `integrations/bb-plugin-keepgoing`; `bb plugin build` checks bundle generation when the BB CLI is available. The plugin CI job runs typechecking and tests. SDK fake-host tests cover metadata resolution, host routing, private reference persistence and reload, and absence of thread creation/send calls. Controller fixtures cover preview/creation/start separation, stale input, repeated/concurrent requests, holds, failed diagnostics, and error redaction. A real local Node subprocess fixture verifies stdin and bounded output; it starts no agent. DOM fixtures cover the three explicit user actions and visible failure states. The public-SDK scanner checks package boundaries. None of this verifies live deployment, remote host connectivity, paid turns, or install-to-completion behavior.

Goal setup integration tests also accept `KEEPGOING_TEST_BINARY=/absolute/path/to/keepgoing`. With a trusted source-built CLI, the plugin host fixture previews and creates a disabled goal loop in a temporary directory, checks snapshot/reference storage and privacy, and traps any BB execution. The plugin job builds and supplies that executable. Without the variable, this one fixture is explicitly skipped; the SDK/DOM tests still run. This is actual CLI execution with an isolated destination and fake BB discovery, not live BB setup or provider verification.

`thread-request.test.ts` covers `bb looptender complete` and `await-user`: no loop, two loops, an unreadable loop, a lane, an earlier thread after a handoff, an older program, a timeout and a dropped call, that the note never appears in the program's arguments, and that a call naming another thread is taken as that thread. With `KEEPGOING_TEST_BINARY` it also leaves a request through a built CLI for a fictional loop, in a temporary home, and checks that no control changed. None of it runs a live BB thread or loop. `agent-request.test.ts` covers the plugin tool: both requests, a thread, loop or other control named in its arguments, the same missing-loop cases, which threads are offered it, and the caller wording. The rollback tests check that the previous release acts on neither `via` value.

The detached background-start fixture repeats twenty times on native Windows CI. Each repeat has its own 90-second deadline, longer than its named-stage waits, and a repeat that passes that deadline panics with every goroutine's stack. The step's six-minute total allows an average of 18 seconds per repeat: the fixture holds the incident lock through `pause` and `stop`, and each waits the journal's full 2-second lock wait before reporting the incomplete history. On failure, it prints the named wait stage, a bounded snapshot of its synthetic control/state/incident/run files, local daemon-query evidence and adapter marker presence before cleanup. It never reads a configured user loop. The fixture first settles the saved pause, then requires a stop check to begin (or finish) within five seconds. It separately allows the configured observation/stop command timeouts for completion; slow OS subprocess startup must not be confused with delayed control polling. A timeout remains a failure requiring investigation. These snapshots do not establish live provider or service-installation behavior.

Daemon control-change regressions explicitly preserve file size and modification time while changing pause/stop, both before waiting and during a poll. They exercise atomic replacements and in-place writes, with the changed flag beyond a stream-copy buffer, and verify unchanged/missing controls do not cause repeated early checks. The metadata-only implementation failed the regression. Native Windows CI runs these cases explicitly; macOS/Linux include them in the full suite. This is synthetic filesystem evidence, not attribution of the earlier background-stop timeout or live service acceptance.

Control-snapshot fixtures deliberately hold the production reader open across `control.Save`, verify the original snapshot and replacement are distinct, and check read-only access, missing files, relative paths and accented Latin/CJK paths longer than 300 characters. The writer uses Windows POSIX rename flags; the first reader-sharing-only revision failed this held-reader test natively because legacy `MoveFileEx` still rejected replacement. Windows writer fixtures additionally verify read-only originals and staging cleanup, and inject typed unsupported/access/sharing failures to check no fallback, unchanged source/destination and handle release. A signature fixture saves a pause while its hashing reader remains open. The Windows-only comparison opens an explicit legacy handle without delete sharing, verifies replacement fails without changing controls, then closes it and verifies replacement succeeds; it does not assume future Go releases retain the old sharing mode. The Windows job explicitly runs these fixtures. Local macOS execution and Windows cross-compilation alone do not prove Windows sharing behavior; native execution must be recorded in the PR. This isolates a concrete reader/write conflict without claiming attribution of every earlier timeout or live service acceptance.

### Cursor admission helper prerequisite

The `internal/lock/admission` helper retains separate qualification from its
Cursor integration.
Focused race tests cover actual OS ownership and independent nonmutating queries,
separate-process reader isolation, owner exit/surviving child, incomplete and
corrupt sentinel bytes, detected replacement, pre/post acquisition cancellation,
deadlines, IO faults and cached checked release. Matching migration probes also serve the command integration. Linux's additional
fixture requires a matching OFD probe and rejects treating generic flock as
that mechanism when executed natively.
Native Darwin evidence and Linux/Windows test-binary compilation must be reported
separately. No helper test closes Cursor conformance, K1, native-other-platform
or live acceptance. See [contract and limits](cursor-admission-primitive.md).

### Cursor CLI source adapter

Version query fixtures use real fictional subprocesses for valid tokens, raw 128- and 129-byte
responses, a finite oversized burst, invalid/nonzero output and cancellation. Actual
Send fixtures require unchanged admitted-launch behavior, correct marker bytes
or absence, and conservative later fresh-start refusal without version evidence.
A shared-buffer property checks retained bytes and complete write consumption;
reviewed stdout wiring is separate evidence. Result-only overflow tests also
pass with unbounded capture followed by rejection and do not measure peak RSS.
Native platform execution must be recorded separately from compilation.


The integrated `cursor_admission_test.go` fixtures require a sender waiting on
an actual finite Observe owner while an independent process repeatedly observes
through launch and settlement. They check both fresh queries, exact resume and
one delivery, immediate second-sender refusal, context/budget boundaries,
incomplete-only maintenance, unchanged turn bytes before admission, checked
cleanup diagnostics for successful/ambiguous Start and prelaunch refusal, and
direct Stop without cancelling a pending future launch. Supervisor fixtures verify spent attempts and no immediate replay.
Migration fixtures exercise matching preview/apply refusal, empty/corrupt state,
late-result sole ownership and unknown settlement, received-result expiry,
combined hold bounds, actual moves with failed cleanup/rebase and no Finish.
Normal moves assert no remaining marker; a separately injected marker tests
only skipping Finish. Both exact runner fixture files are registered in the
macOS subset, with per-file omission controls.
The Linux-only substitution fixture requires generic flock to fail that refusal
oracle; compilation does not execute it. Local native and hosted evidence must
be recorded separately. K1 and live acceptance remain open.

The operation-race fixtures in `cursor_operation_test.go` pause real
Observe/Send paths at sampling, session writing, version lookup and final
publication. They assert competing methods are excluded, exact resume/delivery
and marker bytes, defensive generation replacement (including NeverRun),
owned Stop during final publication, and release on IO/gate/start errors.
Stop acknowledgement is acceptance, not settled exit. The stop/publication
fixture now forces that interval with a barrier in its owned wrapper: it proves
the matching acknowledgement can coexist with Running, then requires the same
turn to settle Crashed without a published exit while final publication and
both adapter guards remain held. Ordinary cancellation is also exercised;
exactly one agent delivery and both guards' release remain required. A bounded
settlement read never retries Stop or changes its production acknowledgement
contract.
Version-query failure still permits an admitted launch with no token; failed
publication leaves no old marker. The actual migration command fixture refuses
an occupied target operation lock, preserves state bytes and unwinds earlier
locks before succeeding after release. It compares non-lock bytes while the
operation guard is held and all bytes before acquisition/after release: Windows
byte-range ownership forbids a separate handle reading the held byte. The
supervisor hold fixture permits only the released empty operation guard for a
never-run stop observation; other holds create no target state. An executable
receipt detects even a version query, and send accounting must stay zero.
Native lock execution is separate from
cross-compilation and live provider acceptance. These fixtures do not certify
mixed binaries/direct writers, network filesystems or orphan-output finality.


The send-admission extraction adds production-path fixtures in
`send_admission_test.go`: private policy isolation, reconstruction and allowlist
updates after construction; refusal before even a version query with unchanged
records; no missing-session policy on new/initialized sends or observation; lost
identity before policy; and nil-policy reset/abandoned/non-exact behavior. A
test-only version receipt observes query ordering without recording prompts.
The existing version-shape/update and crashed-session fixtures remain required.
This shares admission only, with no new launch, persistence, reset or registry
authority.


The partial Spec port shares stopped-turn parsing and identity
admission with Headless while retaining Cursor's concrete adapter, observation
mapping and version gate. `turn_identity_test.go` exercises the production
Observe/Send boundaries: never-run observation versus send metadata checks,
strict/unsafe identity error ordering and evidence, refusal without turn/session
mutation, crash identity recovery without success, reconstruction without
rewriting a matching identity, and legacy opaque-ID replacement/resume. Shared
reader tests check crash opt-in and never allow crash completion; incomplete
identity policies fail closed. Existing Cursor lifecycle/version/crash/stop and
Headless reset/restore fixtures remain necessary: this extraction adds no
provider acceptance, fallback eligibility or shared-guard publication authority.


Agents defined in configuration are tested with stand-ins only. `internal/config/custom_test.go` loads a definition and checks every refusal (a command line instead of argv, the prompt as an argument, comparing text, a class outside the allowlist, a capability with no rule and a rule with no capability). `internal/adapter/runner/definition_test.go` writes out the command lines and reads fixed outputs, including prose placed in every field prose could be. `definition_unix_test.go` runs the definition through the journeys the built-in runners' fixtures run, each test naming the fixture it follows, and adds the waiting hold, the prompt file, the output bound and that the environment cannot take a turn's prompt away. `internal/probe/custom_test.go` runs the probe and limit lookup, `internal/adapter/capability` checks the matrix column against what a full and a bare definition's runner set, and `internal/scenario/defined_agent_test.go` supervises a defined agent through the built binary. The adapter conformance suite (roadmap T1, partial in v0.4.0) does not run definitions yet, so none of this ran through it.

The runner contract (`internal/adapter/runner/spec_test.go`) checks that each registered specification is complete and declares only capabilities with evidence, writes out every turn and probe command line in full, reads fixed outputs into readings, and drives the shared runner with a stand-in specification for the parts neither ported agent uses (waiting on a person, a limit lookup asked only for an unclassified failure). The Claude Code and Codex fixtures that existed before the port run unmodified. The adapter conformance suite (roadmap T1, partial in v0.4.0) also runs the Claude Code and Codex adapters against stand-ins.

The primary-only Cursor runner (v0.2.0) has native subprocess fixtures for stdin-only Unicode task transport, model/workdir/environment forwarding, active-send rejection, exact session reuse after adapter reconstruction, target separation and owned cancellation. Parser fixtures reject duplicate keys, conflicting or missing identities, result-before-init, missing/null booleans, truncated/malformed output, nonzero exits and output beyond the 8 MiB turn / 2 MiB event bounds. Missing identity refuses a fresh retry; common holds exercise the real factory without provider work. Schema/config tests refuse Cursor fallback paths. Doctor/status tests keep login and saved-session liveness explicitly unverified. Setup fixtures cover `agent` discovery rather than the desktop launcher, preserved existing default selection, private stdin/JSON preview and disabled task/goal creation, model persistence, unsupported account/fallback rejection without writes and a native executable trap proving setup never invokes Cursor.

Combined command fixtures additionally exercise active holds, completion while held, stop precedence, exact resumption after stop, unknown-error backoff and retry-budget exhaustion. Each invocation reloads config/control/state and reconstructs the adapter. The unexpected-crash fixture retains its own wrapper process handle through kill/wait, waits for the disposable child to exit, and resumes the initialized session after reconstruction; it never signals a PID from a file. These Go cases are command/adapter reconstruction checks. Separately, `scripts/smoke-recovery.py --include-cursor` drives a built binary through actual held-daemon SIGKILL/restart with a local Cursor executable, unknown partial-turn failure, exact session reuse after explicit resume, preserved controls/owner/send allowance and no notification replay. The source macOS/Linux CI smoke step runs this option; it does not install a service or call Cursor.

Doctor fixtures feed fictional `status --format json` replies through the injected command runner: confirmed login, stored credentials without an identity, signed-out and partial states, contradictory or missing fields, error objects, the text form and failed commands. They check that no account detail reaches the report, that an environment credential or `--offline` skips the query, that an inspected version is `ok` and any other a warning, and that models, quota, workspace trust and permissions are always unavailable. Runner fixtures cover the unpublished connection and retry records (diagnostic category only, never success, identity or class), a connection-loss turn followed by an exact resume, and the rule that a fresh conversation needs exit code 1, an existing empty output file and a verified CLI version recorded when the failed turn started (other codes including 127, 130 and 143, whitespace-only output, other or unrecorded versions, and a CLI updated to a verified version after the turn all refuse). Command journeys drive a refusal before startup through real ticks to the hold and back, on a verified and on an unverified version. A command journey drives connection loss, backoff, a second loss and a self-reconnected success through real ticks. The built `doctor` was also run once against the installed CLI `2026.09.18-9a7762b` (version and status commands only); and one authorized [live walkthrough](cursor.md#live-walkthrough-c4) on that version observed first turn, exact resume and stop. The stand-ins are otherwise fictional, and the connection records were read in that version's source, not seen in a live outage. They also show that the status command is not sent when `--version` answers with a `grok X.Y.Z` line (the Grok binary, which would read `status` as a prompt), with any other unrecognized text, or with a failure; only `--version` is run then.

The Ubuntu suite includes these Go fixtures. Windows selects the Cursor command journeys, guided setup and idle-hold factory cases. The separate Python held-daemon smoke runs only on macOS/Linux, not Windows. Passing compilation or fake execution does not establish real provider behavior. A local read-only installed prompt-function check is recorded in [Cursor evidence](cursor.md#evidence-and-next-gates); no live two-turn, provider cancellation, permission, quota or outage acceptance has been run for this adapter.

## Antigravity ACP internal gate

`go test -race ./internal/adapter/runner -run '^TestAntigravityACP'` exercises a pure ACP v1 gate with fictional messages. Fixtures cover truthful capabilities, exact opaque session reuse, request correlation, cancellation-only permission replies, input evidence that remains latched through completion/error/EOF, invalid envelopes, Unicode ambiguity, bounded frames/connection/request counts and typed-looking model text. The gate has no process execution, factory registration, setup choice or automatic-loop eligibility. See the [contract and remaining gates](antigravity.md#internal-acp-permission-gate). Owned bidirectional transport, durable supervisor holds, question handoff, installed-version compatibility and live acceptance were not exercised by these tests. `-run 'Question'` in the same package covers [a question sent as a form](antigravity.md#a-question-sent-as-a-form): the declared capability per profile, the hold saved before the cancel and the `cancel` reply, and every failing-closed shape; all against stand-in frames, none against a real `agy`.

The internal ACP exchange adds injected stream tests and a two-way in-memory pipe peer. They verify fragmented LF framing, finite frame/connection reads, truncated EOF, local-input rejection before writes, prompt-attempt and permission-hold checkpoint ordering, checkpoint errors/cancellation, short writes without replay and redacted injected failures. Checkpoint callbacks are fakes: disk durability, supervisor hold recovery and process lifecycle were not exercised. The synchronous API has no wall-time bound for blocking reader/writer/callback implementations; the future owner must supply deadlines/closure. No provider was executed.

The registered [detached runner](antigravity.md#detached-runner) has native fixtures in which the test binary is a stand-in ACP agent: two turns with exact resume after rebuilding the adapter, on-disk reservation and hold records checked by the stand-in before the frames they guard, a held permission request across rebuilt adapters, unknown-only failures, bounded setup and exit, owned stop with a forged saved process ID, a worker killed by its own agent right after the prompt, leaving an unconfirmed reservation; a turn recorded without a confirmed worker, which fails closed; a worker overtaken by a later turn, which neither prompts nor writes the shared exit record; and refused inconsistent records. A separate test shows that the variable selecting the ACP worker, inherited or set in a loop's env, cannot divert a Claude, Codex or Cursor turn. They run in the macOS/Linux full suite and the Windows native runner job. These fixtures use a stand-in, not an installed Antigravity CLI. Supervisor and conformance fixtures also exercise the real runner type with a stand-in; installed-version evidence is recorded separately in the [Antigravity walkthrough](antigravity.md#installed-testing-and-debugging).

`go test ./internal/adapter/runner -run 'Question'` also covers the question hold for the generic ACP and Grok Build profiles: the capability each exchange declares (`TestACPGateDeclaresFormQuestionsForEveryProfile`), the generic gate's cancel-only answer and its failing-closed cases, the hold saved before anything is written in both exchanges, and a generic runner turn against the stand-in agent that holds, refuses a send and is adopted (`TestGenericACPRunnerHoldsOnATypedQuestion`).

The [saved interaction hold](antigravity.md#saved-interaction-hold) has runner, decision and supervisor fixtures. A fictional permission exchange checks the on-disk records from its writer before the prompt and cancellation frames. Reconstructed readers then verify that a restarted exchange cannot reserve a second prompt, and that every refusal leaves file names and bytes unchanged and echoes no content, path or identity. Concurrent reservations admit one prompt, evidence without its own reservation is refused while another identity reserves, and saves succeed while readers hold every existing record open. No fixture places a reader between a record's publication and the removal of its temporary name; on Windows that window is reached only by chance in the concurrent cases, which tolerate a leftover temporary file there and fail on one elsewhere. Supervisor ticks rebuild a stand-in adapter over the real records each time: the awaiting-user hold is saved before the progress fingerprint in the default configuration, repeated restarts neither observe nor send, an explicit resume is not held again once adopted, and a simulated adoption failure costs one more resume instead of losing the hold. Stop, pause, dry runs, an unsaved hold and holds owned by other rules are table cases. The runner cases, including the open-reader and concurrency fixtures, run in the native Windows runner job as well as the macOS/Linux suite; the supervisor cases run on macOS/Linux only, and the unsaved-hold case needs symlinks. Not exercised: a registered adapter, an ACP subprocess, a killed process, power loss or a failed sync, filesystems without hard links, a configured no-progress timeout or yield ending the tick before observation, turn rollover, question handoff or any live provider.

`go test ./internal/adapter/runner -run 'TestGenericACPRunner(Loads|Prefers|LoadOf|LoadReplay|Refuses)|TestACPGateLoads'` covers a [generic ACP agent](configuration.md#generic-acp-agent) that keeps sessions through `session/load`. The stand-in advertises `loadSession` without `session/resume`: the second turn must send `session/load` with the saved ID, accept an empty or `null` result and a 600-message replay, and prompt once. A discarded session (`-32002`) must report `SessionLost` with no `session/new`; a replayed message for another session or a permission request during the replay must fail as `unknown` before any prompt. An agent that advertises both gets `session/resume`, one that advertises neither (or `loadSession` as text or `false`) receives `initialize` and nothing else, and the Antigravity gate still requires `session/resume`. `TestGenericACPRunnerKeepsTheContract` runs the whole adapter contract once per way of reopening a session. Fictional messages only; no real ACP agent is run. `go test ./internal/adapter/runner -run 'TestGenericACPRunnerSaysWhyInitializeWasRefused|TestACPGateRecordsWhyInitializeWasRefused|TestGenericACPFactsReadTheEarlierRecord'` covers the error evidence for a turn refused at `initialize`: a stand-in agent with no session capability or with protocol version 2 gives `no_session_capability` or `unsupported_protocol_version` with the class still `unknown`, a malformed answer gives neither, and the facts record written before this change is still read.

`go test ./internal/adapter/runner -run TestGenericACPRunnerStop` covers stopping an ACP turn. A stand-in that answers `session/cancel` receives exactly one, for the turn's session, and exits by itself before the two-second drain ends. One that ignores the cancel, and one that answers it with a permission request, are ended with the process group about two seconds after the stop, record no permission hold and do not outlive the stop; `Stop` itself returns within a second. A stop before the prompt is sent sends no `session/cancel` and ends the turn at once. Fictional messages only.

`go test ./internal/adapter/runner -run 'TestACPGate(Answers|StillFailsOther|BoundsCustom|IgnoresACustom|StillHolds)|TestGenericACPRunner(SurvivesACustom|FailsOnOtherUnknown|StillFailsOnUnsafeTraffic)'` covers a custom ACP request the gate does not know, on the Antigravity and generic profiles: a `_`-prefixed request is answered with `-32601` carrying nothing from its parameters and the turn returns; a request without the underscore, an `fs/` or `terminal/` request, and a custom request with an unusable `id` still fail the turn; the seventeenth custom request fails it; a custom notification is answered with nothing; and a permission request after a custom request is still cancelled and held. A stand-in agent records the answer it received. Fictional data only.

Two [checks against real ACP programs](configuration.md#generic-acp-real-programs) were run by hand on 2026-12-30 and are not part of the suite: Gemini CLI 0.70.0 (`gemini --acp`) and Grok Build 1.0.116 (`grok agent --no-leader stdio`, as `adapter: acp`), each under `env -i` with an empty scratch `HOME`, a scratch working directory and `sandbox-exec` denying all network access, driven by the generic ACP runner and the `acp` probe through a wrapper that recorded both directions. For each, the runner sent `initialize` and `session/new` and nothing else. The probe sent `initialize` to each, and also `auth/status` to Grok Build, which advertises an `auth` capability without `auth.status` and answered `-32601`. No test in the repository starts a real agent: a turn against a signed-in agent would send a prompt.

`go test ./internal/adapter/runner -run 'TestGenericACPRunner(Sets|SendsNoPrompt|FailsATurnWhose|LeavesOptions)|TestGenericACPGateRefusesInvalid|TestACPOptionValueRule'` covers [model and effort for a generic ACP route](configuration.md#generic-acp-model-and-effort) against a stand-in agent that offers config options: the option found by category, by id when no category is given, and among grouped values; the value set again after `session/resume` and `session/load`; nothing sent when it is already set; and no `mode` or boolean option ever set. It proves no prompt is sent when the option or the value is not offered, the options are malformed, the agent refuses or ignores the change, or setting effort moves the model, and that a model change during the turn fails it. An option or value that is not offered gives the error evidence `option_unavailable` with the class still `unknown`; the other failures give no code of their own. `go test ./internal/adapter/runner -run 'TestACPGateRecordsAnOption|TestGenericACPFacts'` covers that distinction in the gate, and that the facts record keeps its earlier shape unless an option was unavailable. With neither key no option is read or set. `go test ./internal/config -run ACP` covers the two keys and the refusal of `mode` and free-form options. `go test ./internal/config -run TestModelPolicyReadsAnACPRoutesModelAndEffort` and `go test ./cmd/looptender -run TestInitACP` cover an ACP route stating its model and effort to `model_policy`, and `init --agent acp --model` writing `acp.model` and nothing when the flag is absent. Which categories and ids released ACP agents use is not verified; no agent was run.

`go test ./internal/adapter/runner -run 'TestACPGate(Drops|Bounds|StillFails|Counts)|TestGenericACPRunner(Survives|FailsOnAFlood)'` covers `session/update` kinds the gate does not know, on the Antigravity and generic gates. An unknown kind is dropped and the turn still returns, even when its content is shaped like a permission request; 16,384 are accepted and the next one fails the turn; during setup they count toward the 256-message limit. A missing, non-text, blank, over-long or control-character kind, another session's update, an update sent as a request and a permission request without an `id` or for another session still fail. Through the detached runner a stand-in's unknown kind leaves a healthy idle turn with nothing of the update on disk, and a flood fails the turn as `unknown`. Fictional messages only.

`go test ./internal/adapter/runner -run 'TestACPGateNames|TestACPGateBoundsNamed|TestGenericACPRunnerReportsUnknown|TestACPUnknownKindsRecord'` covers naming those kinds. The gate keeps each distinct name once, at most 16, and marks a name it cannot keep (a space, non-ASCII text, more than 32 characters, a `/`) or a seventeenth as unnamed. Through the detached runner the adapter then reports one `acp` / `enum_value` / `session_update:<kind>` shape that the unrecognized-shapes record accepts unchanged, `session_update_unnamed` for a name it cannot keep, and nothing after a turn with no unknown kind. The per-turn record is ignored when it names another turn, repeats a kind, has too many, has an extra field or holds text that is not a kind name. Fictional messages only.

`go test ./internal/probe -run TestReadACPCapabilities` and `go test ./cmd/looptender -run TestDoctorACP` cover doctor's [ACP capability check](diagnostics.md#acp-capability-check). The first runs a stand-in ACP agent and proves the agent receives `initialize` and nothing else for each advertised combination, that text or `false` in place of a capability is not counted, that unprintable or over-long agent names are dropped, and that sign-in required, non-JSON output, an oversized frame, a malformed answer and no answer each fail closed. The second stubs that read and checks the findings doctor prints, that a failed handshake reports neither of the other two checks, that an environment value never appears, and that the agent is not started with `--offline`, with a BB thread or supervisor marker, or when the executable is missing. `go test ./cmd/looptender -run 'TestACPVersionFinding|TestDoctorACPReportsTheMinimumVersion|TestDoctorACPComparesNoVersionWithoutAHandshake'` covers the minimum-version finding: the two scoped names at, above and below their minimum with numbers compared as numbers, the archived `codex-acp` 0.x, prerelease and other strings that are not compared, other and unnamed agents, and no finding without a version 1 handshake. No released adapter was run: the names and version format were read from the tagged source. Fictional data only.

`go test ./internal/probe -run TestACPSupervisorChecks` and `go test ./cmd/looptender -run TestDoctorACPChecks` cover [`doctor --acp-checks`](diagnostics.md#acp-supervisor-checks). The probe tests run the stand-in ACP agent and assert the exact methods it received for each set of capabilities (never `session/new`, `session/prompt`, `authenticate` or `session/set_config_option`, never more than five requests), how each answer is judged by its code, stray output ending the checks, another protocol version asking nothing, and an unanswered request ending them within the time limit. The doctor tests stub the checks and cover each finding's wording, that no finding is an `error`, that plain `doctor` does not run them, the refusal from a session with each of the three markers and with `--offline`, and that they are skipped after a failed capability check. The runs against Gemini CLI and Grok Build were made by hand with a throwaway test that is not in the repository.

`go test ./internal/probe -run 'TestACPProbeAsksForSignInStatusOnlyWhenAdvertised|TestReadACPCapabilitiesReadsSignInStatusFromAuthStatusOnly'` covers when the `acp` probe may call `auth/status`: only when `initialize` advertised `agentCapabilities.auth.status` as an object, as ACP requires. A stand-in that advertises an empty `auth`, `auth` with only `logout`, `auth.status` as `null` or `true`, or an `authStatus` marker receives `initialize` and `quota/status` and no `auth/status`. The rule was changed after a check against a real program: Grok Build 1.0.116 (`grok agent --no-leader stdio`, scratch home, network denied, no sign-in) advertises `auth: {}` and answered the probe's `auth/status` with `-32601`.

`go test ./internal/probe -run TestACPProbeNeedsASessionCapability` covers the same reading in the model-free `acp` [probe](fallbacks.md#probes), which shares it with doctor. A stand-in that advertises `session/resume` or only `loadSession` is asked `quota/status` and is healthy; one that advertises neither, with or without a sign-in capability, or gives a capability as text, fails as `unknown` after `initialize` with nothing else asked. Fictional data only.

`go test ./cmd/looptender -run TestDoctorACPSaysWhatAMissingQuotaCapabilityMeansForFallbacks` covers the `agent.<target>.fallback_use` warning with a stubbed handshake: present for a fallback candidate and for a first route with an enabled candidate when that agent's quota capability is missing, including when only one of the two lacks it, placed after the quota finding, and absent when the capability is advertised, when the first route has no candidates, or when its only candidate is in its own quota group.

## Panel build replacement security review (phase 2a)

This rebuild follows the rejected development implementation at `8c280f2` (based on `d390a41`). Independent follow-up code and fixture review of `495a05c` closed the four blocking findings below; that review is not live install acceptance. No scheduler, provider, installed binary, daemon or service is changed by the validation below.

| Requirement | Regression evidence |
| --- | --- |
| Only a loop's own file inside its resolved configuration directory; no shared file | `TestBuildSecurityScopeDaemonAndAgent` checks outside-directory refusal and names another registered loop sharing the file through the default registry settings; the ordinary offer tests cover ownership, symlink, self, package and Windows refusals |
| Startup source is retained and hashed | `TestBuildSecuritySourceHandleAndIdentity` renames a dirty source over the path and mutates the retained source in place; `TestBuildSecuritySymlinkSourcePinned` re-points a source symlink |
| Last-check identity prevents stale-build downgrades | Manual-upgrade and hard-link regressions; `TestCheckExecutableIdentityAndStrictLoader` checks strict identity fields and byte-identical record content after an unchanged check |
| Undo changes no loop records | `TestBuildSecurityUndoAndReceipt` replaces, pauses, records a newer check and creates an endpoint fixture; it compares every non-lock loop file byte-for-byte across Undo. Schema upgrades refuse with manual recovery instructions |
| Daemon detection fails closed | Held daemon lock without any endpoint and `TestBuildSecurityStoppedDaemonRefuses`, which starts an owned helper holding the actual daemon lock and sends that helper SIGSTOP. Tick and daemon locks remain held through the swap, even when endpoint queries are offline; a daemon starting during the tick-lock wait also refuses. Configuration and controls are reread under the locks; a configuration changed to invalid YAML during the wait refuses |
| Agent build requests are refused | Offer, direct apply and real HTTP prepare/read regressions; startup BB identity is retained in the spawned panel's allowlisted environment. Existing pause/stop/resume authority is intentionally outside this change |
| Private, expiring receipt and safe backups | Forged loop receipt ignored, private loader rejects ambiguous keys/trailing JSON, seven-day expiry removes Undo and replacement need evidence, protected backup survives three later-named directories, cancelled swap cleans its backup |
| Directory-relative swap | Parent-directory substitution fixture opens the target, moves the parent and puts a symlink to a decoy in its place; swap refuses and decoy stays unchanged. `TestBuildSecurityMovedParentRetainsScope` also moves the original target directory outside configuration scope and puts a symlink in its place, both before and after opening the directory |
| Execute the actual result | `TestBuildSecuritySwapsAndRunsRealBinary` builds two real keepgoing binaries, replaces in a disposable accented-path fixture, runs `version`, verifies the ad-hoc signature on macOS, undoes and runs the old binary again |
| UI boundary | Existing page HTTP review/confirm, replay and every-loop refusal fixtures remain; agent HTTP tests add offer/prepare refusal; read-only readers have no build action |

Documentation reviewed: README, CHANGELOG, architecture state-file table and panel storage, dock request/recovery description, operations manual recovery, diagnostics operation compatibility, panel help/status/exposure, and macOS companion README/confirmation/help. The source handle, target identity and private receipt change implementation rather than package boundaries. There is no new history schema: Undo no longer writes history.

Regression fail-first checks: temporarily removing the last-check identity guard made the manual-upgrade fixture offer a replacement and fail. Temporarily removing both daemon-lock guards made the owned SIGSTOP daemon fixture replace the binary and fail. Both mutations were restored before the final race run. These probes changed only disposable fixture files.

Native evidence is macOS 26.4 arm64 fixtures and built binaries only. Windows and Linux evidence is cross-compilation only, not native execution. The panel does not start on Windows. Swift XCTest is unavailable on this host (`no such module 'XCTest'`); no Swift test pass is claimed. No browser screenshot, live scheduler walkthrough, live install, Windows/Linux execution is claimed. Independent follow-up acceptance covers code and fixtures only.

Initial-head validation at `8374e7f` passed on macOS 26.4 arm64 (it did not establish the four guarantees corrected below): `go test -race ./cmd/keepgoing ./internal/supervise -count=1` (278 s and 87 s), `go test -race ./internal/state ./internal/incident`, and `go vet ./cmd/keepgoing ./internal/state ./internal/supervise`. Both `GOOS=windows GOARCH=amd64 go test -c ./cmd/keepgoing` and the corresponding Linux amd64 cross-compile passed, with output outside the checkout. The macOS companion passed `swift build`; `swift test` failed to compile because this host has no XCTest module. The real-binary regression executed replacement and Undo and checked the replacement's macOS ad-hoc signature. The initial head did not have independent security approval; live acceptance remains pending.

### Blocking review follow-up after 8374e7f

The independent code review found four blockers despite that initial green validation. Independent follow-up review of `495a05c` closed all four findings after reading implementation, regressions and documentation and rerunning the executing-image, registry, config-binding and opening-reuse fixtures. PR publication is authorized after current-main integration and validation; merge and live installation remain outside that authorization.

| Finding | Correction and regression |
| --- | --- |
| An old executing process could attach its label to a newly installed pathname identity | Capture and retain the executing file, identity and SHA-256 during process initialization. Every real check verifies the retained image and current pathname against that startup binding before recording; mismatches omit the record. The panel also borrows that retained executing image rather than reopening its path. `TestBuildReviewRunningOldImageCannotRecordNewPath` runs a real old binary, blocks it in a disposable adapter, installs a real newer binary at its path, then lets it save. No false record is written and the newer binary remains intact. `TestExecutingImageRejectsInPlaceMutation` also changes bytes while preserving size and timestamps |
| An agent opening could reuse a person-started change-enabled panel | The actual socket process records immutable startup authority (`person` or `agent`), and each opening request carries the CLI caller class. A change-enabled panel refuses mismatched or unidentified openings, including older requests with no class; the CLI also refuses old/unidentified server authority. This is conservative whole-opening refusal, not an assertion of human authentication. Person/person and agent/agent reuse retain startup behavior; agent panels still offer and accept no build action. Socket/HTTP fixtures cover both cross-class directions and unchanged agent sessions; a real panel subprocess fixture covers inheritance, reuse refusal, and explicit stop/restart. Automatic retirement of a legacy-location panel is also refused when it would promote or obscure build authority; the original process stays running |
| A custom registry missed a default-registry sibling sharing the file | Check the selected registry, configured default and both on-disk default names; deduplicate directories and entries, and refuse unreadable relevant registries/records. `TestBuildReviewCustomRegistryChecksDefaultSibling` puts the target under a custom registry, names the file from the default registry, duplicates that reference, and damages the relevant default registry |
| Valid configuration edits could move the loop/state outside the held locks | `clientConfig` previously ran in `panelLoopNow` only to build display evidence; it did not gate the build action. Build assessment/preparation and apply now independently enforce its loop-name and canonical-state binding, including another read under tick/daemon locks, for replacement and Undo. `TestBuildReviewConfigBinding` covers valid loop-name and state-directory changes during the wait in both directions |

**Separate panel-control proposal, accepted direction only:** retain the actual startup BB caller and pass it through resume review/binding/apply and immediate-stop options, matching CLI ownership checks and caller-last stop ordering. Preserve the intentional broad authority to place pause/stop holds. This is a separate fix/PR: this phase changes build authority and opening reuse only, and does not alter pause, stop, resume or group control handlers.

The original independent review was a code review, not a claim of native reproduction. The new running-image regression was additionally executed against an isolated source archive of exactly `8374e7f`: it failed because the still-running v0.2.1 process recorded the real v9.5.0 file identity with its old label. The same native regression passes on the follow-up source and leaves the newer binary intact. Follow-up fixture and final-source validation results are recorded separately with the reviewed head. Platform and live-acceptance limits above remain.

The first follow-up full race run failed only the private-record contract assertion: it expected eight fields and did not yet allow the non-identifying startup-authority enum. The assertion now requires nine fields and the exact expected enum, and its focused race check passes. The legacy restart/refusal fixture and existing legacy retirement tests also pass. Final-source full-suite results for the follow-up are recorded separately from the initial-head results above.

Final follow-up source validation passed on macOS 26.4 arm64: `go test -race ./cmd/keepgoing ./internal/supervise -count=1` (313 s / 81 s), `go test -race ./internal/state ./internal/incident`, Go vet for the command/state/supervisor packages, and Windows/Linux amd64 command-test cross-compilation. Focused race checks include all four new review regressions, both socket/HTTP reuse directions, actual panel process restart and legacy restart refusal. These results supersede the failed private-record assertion run for the follow-up; they do not constitute independent security approval or live acceptance.

### Current-main integration review

Integrated main `68cba506952a19718f2f8a80fddaf074237b7043`. The only textual conflict was adjacent Unreleased changelog entries; both were retained. Reviewed the configuration filename transition (`looptender.yaml`, legacy `keepgoing.yaml`, explicit registered paths), source snapshot validation, daemon stop-only fallback and check recording, and panel empty-state guidance. Build eligibility remains bound to the registered configuration directory, loop name and state directory; missing configuration still refuses both build actions. Startup executable identity recording remains shared by ordinary and stop-only checks. Main adds configuration-unavailable check metadata without changing the binary-only Undo contract. No panel-control authority implementation was added. Capability, lifecycle, recovery and companion documentation were reread against these interactions. Integrated validation results follow below.

Integrated source validation at signed-off merge `b78632c` passed on macOS 26.4 arm64: `go test -race ./cmd/keepgoing ./internal/supervise -count=1` (315 s / 100 s), `go test -race ./internal/state ./internal/incident ./internal/config -count=1` (14 s / 83 s / 3 s), command/state/supervisor vet, Windows/Linux amd64 command-test cross-compilation, and the contribution sign-off check. This documentation-only evidence update follows that tested source. The prior Swift build/XCTest limitation remains unchanged; no companion source changed during integration. Native CI results, when available, are linked from the PR rather than inferred from these cross-compiles.

### Configuration-report integration

Integrated main `e14ddf089b2a788e3d3ce9da876066c542edbf88` after the configuration-report PR landed. Again, the only textual conflict was adjacent Unreleased entries, both retained. The daemon diagnostic writer takes the tick lock after stop handling and saves optional episode metadata; it does not write executable identity or change tick options. Panel diagnostics may query a missing configuration binding, while build assessment still independently refuses that binding before and under locks. Optional daemon episode metadata has no schema marker change and remains among the loop bytes that binary-only Undo preserves. Reviewed status/panel projections and recovery/report documentation without changing build eligibility, authority or control handlers. Earlier full-suite evidence above remains attributed to its original head; fresh integrated validation follows.

The first PR CI run at `b0b50f2` reached Swift XCTest on its macOS runner: 51 of 52 tests passed, but the menu exposure-text assertion still expected the pre-feature wording. The assertion now includes the separate build review in the exact help text. This is a companion contract-test correction; Go/security source is unchanged. Local XCTest remains unavailable, so fresh PR CI must validate the correction.

Post-configuration-report integrated Go source at `310f711` passed full command/supervisor race validation (357 s / 84 s), state/config/daemoninfo/report race checks (13 s / 3 s / 3 s / 6 s), vet for command/state/supervisor/daemoninfo/report, and Windows/Linux amd64 command-test cross-compilation. `bd66ed1` changes only the Swift assertion and its evidence note; the following evidence commit changes documentation only. The earlier incident-suite result remains attributed to `b78632c`; neither its implementation nor fixture changed in this integration. Fresh current-base CI is required after push, including the corrected Swift assertion.

## Panel control startup caller parity

This separate unreleased change implements the accepted control proposal recorded in the phase2a review above. The panel retains its exact startup BB caller in memory. Its Resume review checks ownership without writing a ticket; confirmation passes that same caller through existing resume preparation/binding/apply. The private ticket binds the caller and the controls/config/state evidence; changed ownership still refuses under locks. Pause and stop retain broad hold authority. Immediate stops pass the startup caller through existing caller-last lane ordering, and Stop Every Loop passes it through the existing two-pass loop ordering. No takeover, route, enrollment or build privilege is added. The opening protocol and immutable person/agent rules are unchanged. Reuse within a class deliberately keeps the original thread’s authority, rather than adopting a later opener; explicit stop/new startup changes identity. This follows environment-based CLI trust and is not a claim of person authentication.

HTTP regressions cover cross-owner refusal before any ticket, same-owner/person/unowned resume, ownership transfer after review, unchanged cross-owner pause/stop holds, same-class socket reuse and the original caller’s actual stop-command ordering for lanes and groups. A CLI-spawned background-process regression checks exact thread inheritance and reuse using HTTP confirmations. An injected valid form separately proves confirmation rejects a cross-owner caller before ticket creation, independently of the review guard; it also fails against baseline. Existing cross-class/unidentified opening and agent build refusal regressions remain. Refusals expose no thread identifiers in the review. The new cross-owner, lane-order and group-order tests fail against an isolated archive of baseline `c8e5de3`: it offers the cross-owner resume and stops in the old order. No shared checkout or live loop is involved.

Capability/docs review: README, CHANGELOG, dock control/recovery/authority text, architecture write-path description, local-client ownership and immediate-stop contracts, and operations lane-stop semantics were checked. No package boundary, schema, persisted caller field, page action shape, service/installer or native companion source changes. Existing sessions share the original process authority; local programs and anyone using an authorized browser window remain within the documented local trust boundary. Lifecycle review covers startup inheritance, reuse and owned fixture-process cleanup; stop tests call only fictional BB stand-ins, never host loop controls or arbitrary PIDs. Native fixture, cross-compilation and live acceptance results must remain separate. No release, live BB/provider control, service restart, browser screenshot or installed-panel acceptance is claimed. A signed-off local head is submitted for independent review before push or PR.

Local validation on macOS 26.4 arm64, based on main `c8e5de3336f000d2d86c8512e5f9effc69532bc7`: `go test -race ./cmd/keepgoing ./internal/supervise -count=1` passed (340 s / 80 s); `go test -race ./internal/control -count=1` passed (3 s); focused caller/opening/build-authority race checks passed (6 s), and the additional independent-confirmation regression passed under race (2 s) after being added during the full run. Command/control/supervisor vet passed. Windows and Linux amd64 command-test cross-compilation passed; neither is native execution. The panel does not start on Windows. Swift source was unchanged and Swift checks were not rerun for this change. No CI or live-acceptance pass is claimed for this local review head.

Independent code/fixture review of `33e2fdb` found no blocking code issue and independently passed the confirmation-ownership, broad-hold and resume-ownership fixtures. Its documentation finding was that README and the v0.2.0 Stop description did not distinguish the retained-caller source changes from released panel behavior. Those descriptions now explicitly mark exact startup caller retention, resume restrictions and caller-last ordering as unreleased source and retain the released v0.2.0 no-caller distinction. This correction changes documentation only; prior validation remains attributed to the implementation above. Independent review is not live acceptance.


### Usage-aware timing step integration (U5, v0.4.0)

The BB-only step implementation is integrated with the U4 control/observation gates and standard-route compatibility. Readable primary-only/no-step configurations still support collection and preview without a primary model change. Multiple steps require an explicit primary BB model to restore, same-thread steps on the primary allowance, and the loop's own fallbacks file. Explicit loop capability errors remain fatal before external route resolution; unavailable followed references withhold timing action and preview. No resolver, threshold, window or refusal policy is broadened.

The integration retains main's saved current standard route, return incident/schema 13, lane recovery, hung-turn and refusal evidence, and report events. A removed own-file route additionally records U5's configuration setter and pending reapply; the return journal is still saved only with state. Timing moves count in the timeline's move filter and last-move summary. The U4 stable `refusal_or_unknown` reason remains unchanged. Unknown older non-primary state without a handoff record stays retarget-gated. Status keeps disabled, absent/unrecognized observation, pending/stopping and awaiting-input gates, including a timing step that left configuration.

Regression fixtures exercise a repair with stop, pause, disabled, awaiting-user and completed controls arriving after observation or during adapter construction; unreadable controls also prevent activation. A hold arriving after the step intent is saved prevents activation and retains that intent for repair. Removing the final control rechecks makes these tests fail by activating the thread and clearing the pending intent. Unavailable route inputs suppress steps and restored valid inputs re-enable them. Existing U5 fixtures cover the intent-before-update ordering, idle-only repair and budget/dry-run limits, failure caps/reset jitter, retained last-up/gave-up metadata, retarget wait captured once, and failover/switch-back parity. Current-main hung-turn, refusal, saved-route and return tests are included in validation.

Capability/documentation review covers README, configuration, fallbacks, architecture, diagnostics, operations, roadmap, changelog, canonical schema and its compatibility reference. Collection remains released in v0.2.0; applying steps is source-only and fixture-tested. The existing BB activation contract uses structured `bb thread update`, without a model probe or a message of its own. The private state additions are optional; older builds drop timing/setter metadata, and schema-13 downgrade handling remains as documented. The panel only describes recorded moves; U6's remaining timing display work stays separate.

Lifecycle review: the change adds no daemon, service, installer, account, conversation or process-control mechanism. Stop/pause are re-read before each timing activation or repair. Tests use fictional routes and fake adapters/local stand-ins, with isolated state. Cross-compilation, native fixture execution and live provider acceptance are separate; record exact validation head/results in the review handoff. No live provider/model changes, installed-loop exercise, service restart, Windows/Linux native acceptance or release is claimed.


U5 review correction: repair requires no awaiting child input, no unverified child/retry/turn evidence, no provider retry and a target that is present, in addition to the original idle/work/input gates. The child-input regression fails on the integration head by applying a repair before recording the awaiting-user hold; each uncertainty case retains pending intent after the fix. The real BB adapter stand-in applies `example-large/high` and then returns an error. Before the fix it records an ensuing tell on that actual route while state still names primary. The corrected path retains the intent, sends no tell, spends no wake allowance, withholds the next wake after another failed repair, and later applies primary's model/effort before exactly one tell. Separate fixtures cover unavailable-input and insufficient-budget repair and release the wake only after a later successful repair. This supersedes the earlier assumption that sending through the old adapter restores the model. Successful step-before-wake behavior and failure caps remain covered; no retries are added inside a check.

### Windows turn-record publication

In v0.4.0, `run.json` snapshot publication has native ARM64 fixture evidence in Windows 11: a reader held across save retains the old record while a new read sees the replacement; a legacy reader that blocks deletion refuses publication without changing the prior record or leaving staging; a published-but-unavailable name stays unavailable, never `NeverRun`. The held-reader regression failed before the change at `os.Rename` with access denied. Bounded isolated execution also reproduced the original concurrent observe/send publication failure before the change. The separate finishing/rollover correctness fix below addresses post-unlock activity without migrating more markers. These fixtures do not certify hosted x64 race execution, live providers, reboot or installed-service behavior. No other turn markers are migrated.

### Completion publication and rollover

Deterministic hooks cover pre-rename, post-rename/pre-release, marker read/removal and rollover boundaries. Before the fix these regressions exposed unlocked setup during publication, a stale publisher overwriting the next exit, a checked old marker followed by removal of the new marker, and Status combining an old record with a new exit. Status now keeps shared generation sampling fenced against setup; an additional regression fails when completed-status readers use an exclusive guard and incorrectly report each other as running. Lock fixtures cover concurrent readers, exclusive writer exclusion, independent release, failed-contender descriptor cleanup and compatibility with existing exclusive users. No new lock file or persisted-record schema is introduced. The wrapper handshake advances from `keepgoing-turn-wrapper 2` to `keepgoing-turn-wrapper 3` because completion ownership and watcher drain change what the wrapper locks/checks/writes. A literal protocol-2 probe regression fails before this revision (Start accepts it), then proves refusal before target-directory creation or agent execution; the same fixture accepts the matching protocol-3 wrapper. Existing protocol-cache tests retain interoperability for unchanged compatible binaries. These checks do not upgrade already-running wrappers; follow the coordinated shutdown guidance in operations.

Watcher fixtures independently cover cancellation/join under the held turn lock, early IO failure before publication, acknowledgement before owned termination and removal of acknowledgement after failed termination. Publication waits for that join before release or an afterPublish linger. The watcher never waits for turn.lock or publishExit; production termination uses its existing owned kernel/group operation. Declined wrappers never start a watcher. Existing late-wrapper, abandonment, rollback, held-lock, stop identity/descendant, killed-wrapper, back-to-back and lock-free linger fixtures remain required. A released publisher with an exit is finished; an unsuccessful publication with no exit retains bounded crash recovery. Fixtures use only owned disposable processes or injected owned-handle release. Native command evidence and exact heads belong in the review record; compilation alone is not execution.

Windows conformance fixture cleanup joins exact wrapper process handles captured by a test-only spawn observer, before the spawning `cmd.Process` reference can be released by `cmd.Wait`. This covers wrappers that decline after record-save failure as well as successful and multiple turns; it never reopens recorded PIDs during cleanup. Observer removal drains in-flight captures outside its registry lock, then cleanup uses one total 30-second bound and closes every handle, reporting capture/wait/query/close failures. `Settle` and the observe-during-send timing/assertions are unchanged. There is no environment-driven hook, production join operation or cleanup retry. Test installers are the only callers of `ObserveSpawnsForTest`.

A deterministic native Windows linger fixture observes Finished with an unsignalled owned wrapper, establishes a project-directory removal sharing failure (errno 32), then joins that exact handle and performs one successful cleanup removal after OS exit. Separate fixtures cover delayed decline after failed record save, capture after exit before the original process reference is released, multiple handles, observer removal/drain and error cleanup. This demonstrates a fixture teardown gap; it does not retrospectively identify the holder in the retained prior-head aggregate TempDir cleanup failure. That failure remains recorded separately from the isolated 50/50 pass and later diagnostics. No assertion or expected-gap entry was relaxed.

Crash staging deliberately kills a wrapper before its stand-in exits. The fixture now publishes its own agent PID/parent before its begin marker, validates that parent against the owned Running wrapper, retains the blocked agent's handle before the kill, and rechecks the same Running turn key. Cleanup joins that agent alongside captured wrappers under the same total deadline; the temporary `os.FindProcess` reference used for the deliberate kill is explicitly released. A deterministic delayed-exit agent test proves Crashed can coexist with an unsignalled agent and cwd sharing failure, then one successful removal after that same handle signals. Native signalling does not observe return of the original `cmd.Wait` goroutine. The wrapper-only fixture head retained two cleanup failures in five aggregate iterations; those failures remain separate evidence.

The crash fixture's quit/receipt now bind both the exact staging generation and agent PID. Crash staging waits for consumption before a later Stage may clear/reuse quit, sharing its existing 20-second agent-begin deadline rather than adding another timeout; Settle and the separate 30-second cleanup join are unchanged. A receipt proves consumption only, never OS exit. Delayed-consumption/stale-receipt regression fails on the prior fixture (Stage returns before consumption), then passes with immediate subsequent staging; an expired or mismatched pending receipt cannot clear the signal or buy a new deadline. The prior agent-capture head retained one failure in five native aggregate iterations: an owned Codex crash agent remained unsignalled through cleanup. That exact evidence is preserved independently of later validation.


### Visual panel landing view (V6, v0.4.0)

The overview uses the existing schema-1 projection only: recorded direct lane groups beneath independently listed registered loops, the existing needs-you queue and a newest-eight sample of the five retained events supplied per loop. It changes neither the reader/API nor the immutable panel startup caller/class, controls, supervisor or provider reads. README, panel guide, roadmap and changelog describe source availability and the remaining hierarchy/child-answer limits; released version notes and the shared answer-control design remain unchanged.

Local macOS fixture verification: `go test ./cmd/looptender -run '^(TestDock|TestPanel)' -count=1`, `node --check cmd/looptender/dockui/dock.js`, and the Impeccable detector over the two changed UI assets passed. In headless Chromium, the fictional registry verified native Enter disclosure, retained expansion and keyboard focus after a real refresh, a registered-child link, and eight events ordered by recorded time. Browser-only synthetic responses additionally covered known pruning alongside unavailable history, partial registry/history, stale and omitted lane evidence, immediate private-title hiding, private markup rendered as text, empty registry, and 128 independently keyed loops with duplicate long names. No horizontal overflow at 320, 360, 1280 or 2560 px; light/wide and dark/narrow captures were inspected. These checks do not establish complete descendants, actual provider connectivity, live supervision, real screen-reader speech, Safari, Firefox, Windows or installed-panel acceptance. No production process, control or setting was changed.

## Session reset lifecycle

In v0.4.0, session reset has deterministic per-target guard fixtures for first-start and completed generations, generation rollover before Observe sampling and stale Send samples, reset before session commit and between session-derived argv and setup, and unavailable fences. Generation fixtures write synthetic turn records under the real turn lock; separate Unix fixtures execute a real detached wrapper and a fictional command-line agent and inspect its argv. They do not call a provider. Short-write, write/close/rename failure, session-removal failure, companion rollback and incomplete rollback tests verify explicit partial failure without restoring a deliberately forgotten conversation. Command fixtures retain all holds and report event/incident-history failures after reset.

`go test ./internal/adapter/runner -run '^TestGenericACPReset'` and `go test ./cmd/looptender -run '^TestSessionResetForgetsAGenericACPSession$'` cover `session reset` for a generic ACP target, with the stand-in ACP agent: a new session on the next send (`session/new`, no `session/resume` or `session/load`), nothing sent by the reset, checks that do not restore the old session, the lost-session hold cleared, and the refusal while a permission interruption is not yet recorded. `TestAntigravityResetRefusals` shows the Grok profile and an unknown profile are still refused. `go test ./cmd/looptender -run '^TestSessionClearUnconfirmedGenericACP$'` covers `session clear-unconfirmed` for a generic ACP target: a reset refused beside the unconfirmed start, the refusal from a supervised session, the cleared record, the saved session and holds kept, and the reset that then succeeds. `TestGenericACPResetRefusals` covers a running turn, an unconfirmed start and an incomplete reset for the generic profile, and `TestSessionResetForgetsAGenericACPSession` runs the command against a saved session: the record, the hold kept, a check that does not restore the session, and the event log.

`go test -race ./internal/adapter/runner -run '^(TestSessionReset|TestCompletedRestore)'` includes portable guard/fence/rollback fixtures and Unix stand-in sends where supported. The existing Windows processes CI job runs the complete runner package, including Windows-only delete-sharing publication/removal, legacy-handle refusal and companion rollback tests. Cross-compilation is not execution of those Windows cases. The complete runner/lock/conformance race suite also checks protocol 3 completion and concurrent observation during send. No new lock name, wrapper protocol or persisted schema version is introduced. Same-loop CLI operations still use the tick lock; this evidence is not cross-loop authorization, live provider cancellation, installation or power-loss acceptance.

Completed Headless observations retain their shared generation guard through parsing with the existing specification bounds, strict reset-fence validation and session restoration. This narrowly permits concurrent idempotent restores from the same completed record/output (or the completed custom agent's stable session file). An empty session remains a no-op and a valid reset fence skips publication. External changes to a custom agent's session file are outside this cooperative generation contract. Shared guards do not serialize arbitrary writers; generic `SaveSession` and other runners gain no permission to mutate under one. Reset stays nonblocking/exclusive; Send retains exclusive ownership through session-derived argv/setup and releases at the existing protocol-3 boundary before wrapper waiting. Provider queries hold no guard.

Deterministic publication pauses verify that a competing Observe stays completed and a stand-in Send reaches bounded setup acquisition, rather than being falsely reported as running. Concurrent identical restores publish closed private staging with checked full write/close and marker-free atomic replacement; short-write, close and rename failures preserve the previous session. Windows snapshot fixtures cover staging identity, a retained old reader, no marker, refused/unsupported replacement and bounded sharing retries. The Windows runner fixtures additionally cover held-session readers and refusal without DELETE sharing. These cases require native Windows CI execution; local target compilation supplies no runtime evidence. Atomic publication does not promise fsync or power-loss durability.

The built-in specifications retain legacy whole-output loading (`MaxOutput=0`) and their existing parser token bounds; custom output limits and bounded session-file/fence reads are unchanged. This correction adds no new output cap.

## Panel web guidance advisory

Panel frontend changes use the project-local
[Modern Web Guidance integration](../tools/modern-web-guidance/README.md)
alongside Impeccable. Baseline Widely available is the default; newer features
require progressive enhancement and tests of a usable fallback.

The pinned local scan covers only cmd/looptender/dockui. Its separate CI job is
advisory, with retained reports and explicit scanner-error states. A zero count
is limited pattern evidence, not browser compatibility or accessibility
acceptance. Keep existing browser checks. Turn a recurring, verified finding
into a focused regression test when justified; do not force unrelated
modernization to clear a scanner. Tool setup, provenance, first baseline,
report tests and unverified hosted-artifact limits are documented in the
integration notes.

## Accounts slice review

[Accounts](accounts.md) documents the new metadata-only boundary, private storage/limits, exact explicit status commands and separate evidence. README, panel guide, roadmap, architecture and changelog distinguish source implementation from live acceptance. No release notes or authority/answer policies are changed. Existing private-file/atomic-lock primitives are reused; provider execution is bounded and selected-context-only, with actual caller retained privately. Fictional tests and browser evidence cover storage/CLI/process failures, no subprocess on refresh and responsive text-safe disclosure/focus. No real provider, credential store, catalog or live panel was changed; native lifecycle/login/notification/installation acceptance remains unrun.

Local validation: the full cmd/looptender and internal/userdir suites passed; focused Accounts/storage and existing Dock/Panel suites passed after the final guard changes. Accounts/storage race tests passed. The pinned modern-web-guidance 1.0.0 scan found no patterns (35 rules/33 guides), and the Impeccable detector and JavaScript syntax check passed. Light/wide and dark/narrow Chromium captures were inspected; native Enter disclosure and focus survived a completed read, and 64 same-label cards, empty/unavailable/stale cases, text-safe markup and widths 320/360/760/1280/2560 were checked. These are fictional fixtures, not installed-panel or real-account acceptance.

Accounts correction review: the catalog reader now uses snapshot LstatRecord/OpenRecord rather than the generic route reader, validates private regular metadata on the opened handle and bounds content reads. Native Windows fixtures cover a retained publication marker with no primary (read/view/update refuse), genuine never-created absence and replacement with a held shared reader. The windows-acl job runs the whole accounts package with race detection plus account command fixtures; native execution is pending CI, distinct from local Windows test cross-compilation. Effective environment fixtures cover Unix lowercase proxies, Unix case sensitivity, duplicate last-wins behavior, Windows case folding and explicit-directory execution/fingerprint consistency. No credential files or live providers are read.


### Claude usage reader: signature admission

The [Claude usage reader](accounts.md#read-selected-context-subscription-quota) runs only a private copy of the selected Claude Code that `codesign` verifies as Anthropic's (Developer ID, team `Q6L2SF6YDW`, identifier `com.anthropic.claude-code`, hardened runtime). Unit tests cover the `codesign --display` parsing, real `codesign` refusals on macOS (an Apple platform binary, an ad-hoc signature with Anthropic's identifier and the hardened-runtime option, an unsigned script, a missing file), that the signature is checked on the private copy and only that copy is launched, the 2.1.326 minimum version from `initialize`, and that every exchange refusal (hooks applied or enabled, a claimed session, managed hooks, behaviour output, a model or permission frame, an unknown system frame) still holds for any signed version. CI has no Anthropic-signed build, so the accepting path is checked by hand:

1. Lay out a fictional home with `.local/share/claude/versions/<version>` (a copy of the build) and `.local/bin/claude` pointing at it, a fictional `CLAUDE_CONFIG_DIR` holding `SessionStart` and `UserPromptSubmit` hook canaries, and a fictional working directory.
2. Build the command test binary and run a read of a pruned `versions/2.1.326` selection under `sandbox-exec` with outbound network denied, reads under the real home denied except the fixture, and `/usr/bin/security` denied. Check the profile first: a read of the real `~/.claude`, an HTTPS request and `security` all fail inside it.
3. The read must follow the launcher, pass `codesign` on its private copy, finish the parked exchange (an unsigned-in fixture answers `rate_limits_available:false`, parsed as `quota_unavailable`), fire no canary and leave no private copy behind. Pointing the launcher at an Apple binary instead must give `unverified_cli` with nothing run.
4. Positive hook control: without the isolation flags, `SessionStart` canaries fire only after an explicit `claim_session`, never before; production never claims.

2026-12-10: 2.1.334, 2.1.337 and 2.1.341 (macOS arm64) passed `codesign` with the requirement, and each completed the parked exchange in the sandbox with no canary fired. Each `initialize` reported its own version, `hooks_applied:true` and `session_state:"idle"`, the hook policy `allDisabled:true` with no policy hooks, and `get_usage` `behaviors:null`; the only other frame was `ui_invalidate`. The full read in step 3 passed through the launcher to 2.1.341 in 3 s, and the Apple-binary control was refused.

### Claude sign-in: signature admission

`accounts connect` and the panel's Connect admit Claude Code for sign-in the same way: through the launcher, a private copy, the same `codesign` requirement and 2.1.326 or later from the copy's own `--version`. Unit tests cover that only the verified copy signs in, from the CLI and the panel; that `--version` runs with the new login's folder as `CLAUDE_CONFIG_DIR`; that a refused copy starts no sign-in and leaves no `connection-*` folder; the version floor; admission through the launcher and a pruned selection; and that a new entry keeps the launcher. CI has no Anthropic-signed build and runs no real sign-in, so acceptance is by hand, with a spare account the person holds:

1. Update Claude Code so the launcher points at 2.1.326 or later, and confirm `codesign --verify --strict` accepts the build it points at.
2. Run `looptender accounts connect --provider claude-code --label "spare"` (or the panel's Connect) and complete Claude's own browser sign-in.
3. The new entry must name the launcher, its folder must be a new `connection-*` folder, and `accounts list` must show it signed in. No other account's folder or selection changes.
4. Control: point a test selection at a copy of an Apple binary. Connect must refuse before any sign-in starts and leave no `connection-*` folder.

As of 2026-12-10 this has not been run: no real sign-in was done for this change.

### Migration review checklist fixtures (v0.4.0)

`TestTransferReconcile` uses fictional BB metadata and disposable Git worktrees to exercise read-only mapping and private publication. The initial regression failed on base because the command did not exist. Cases cover unchanged controls/holds and Git metadata, declaration/activity separation, retained absent dormant work, missing unfinished rows, stale digest/revision, ownership, duplicate/partial listings, parent mismatch, changed snapshots, interrupted reads, corrupt goal evidence and symlink/nonregular inputs/records. `TestMigrationReview` covers interrupted publication checks, identity/ownership and history/file bounds. Status reads are diagnostic only and disclose no assignment text or paths. The transfer-prefix command cases are selected by the existing native Windows transfer/recovery job; selection is not a claim that a pending head has executed there. No live BB migration, worker reassignment, task/goal/hold changes, installed runtime upgrade, rendered UI, or platform service acceptance follows from these fixtures. Record exact-head execution evidence separately in the PR.

## Sessionpipe reporting integration

The optional `scripts/sessionpipe-schema-test.mjs` requires at least one explicit
trusted built-core path and exercises real schema acceptance and malformed
batch, event-data and acknowledgement rejection. The demo detects generated
or legacy parse exports explicitly and refuses unsupported APIs. Generated APIs
were checked with source-built 0.21.0 and the v0.18.6 tag, and the full loopback
two-process CLI demo passed against both. Legacy parse exports have a separate
contract fixture, not real-package acceptance. The demo installs nothing and
provides no GUI or provider acceptance evidence; see its [commands and pins](sessionpipe.md#repeatable-local-demo-and-upstream-documentation-preparation).

Report-stream lifecycle regression: real `await-user` and `complete`
commands followed by repeated `report test` calls retain control bytes and opaque
identity, with one initial start and sequences 1/2, 4, 6. Running
`go test ./cmd/looptender -run '^TestSessionpipeReportTestRetainsControlAndStream$' -count=1`
with the new test and the serializer from base `64ba2740` fails both cases at
`repeated lifecycle announcement` (six events instead of four). Fresh reporter
fixtures cover every attention/error/end mapping, exact one-event accepted or
duplicate acknowledgements versus over/under-counts, unchanged two-slot private
reservations, and one-event advertised limits after the initial reservation.
Initial discovery failure leaves the announcement available; transport failure,
partial/malformed acknowledgements and a simulated crash after reservation consume
it without replay. This deliberate best-effort loss boundary is documented in
[Sessionpipe delivery limits](sessionpipe.md#state-and-delivery-limits).

The exclusive audit lane exercised the candidate binary with actual fresh CLI
processes against source-built GUI `1a475e8`: completion remains done after test
reports, and controls remain unchanged; attention still incorrectly becomes idle
on custom extensions. A separate noncompleted extension-first fixture later
renders needs-you at await-user. [Local upstream issue drafts](sessionpipe-gui-issues.md)
record the pinned obsolete GUI reducer, completion-board filtering and reporting-only
pairing-copy repros. No GUI code, demo-script code, BACK/control capability or
provider execution is added by this sender change. No package boundary, process
lifecycle, OS integration or installer changes apply. README's adapter row,
Sessionpipe mapping/delivery limits, upstream draft and changelog fragment were
updated; configuration, adapter reference, architecture, roadmap and canonical
report schema remain accurate because setup, IN, controls and configuration fields
are unchanged. No roadmap acceptance is checked off and no release is claimed.
The separately integrated audit-owned schema demo requires batches of two then
one, startup source only on the first, exact sequences 1/2 then 4 and matching
acknowledgement counts. It passes with the committed sender build against both
real generated-core builds above. The old sender fails the startup-source
assertion; a separate old-serializer negative build with only that source corrected
still fails the second batch-size assertion. Schema validation and known-data/privacy checks remain
mandatory.
Native macOS checks passed: `go test ./internal/report ./internal/supervise`;
`go test -race ./internal/report ./internal/supervise ./cmd/looptender -run 'TestSessionpipe|TestReportResume' -count=1`;
and the subsequently added one-event discovery-limit test passed separately with
`-race`. `go build ./cmd/looptender` also passed with its output outside the
checkout. These are native fixture/build results, not hosted CI or Windows/Linux
execution. The full command-package suite and upstream conformance were not run
for this focused change.


`internal/report/sessionpipe_state_test.go` covers strict restart
snapshot validation. Duplicate fields (including escaped duplicates) and case
aliases reproduced unwanted POSTs before the fix. Fictional loopback regressions
now require refusal without a POST or changed snapshot bytes across two fresh
reporters, alongside malformed/unsupported schema and invalid sequence bounds.
Valid reordered/whitespace-bearing snapshots retain identity and advance sequences;
the last permitted two-sequence reservation succeeds and subsequent exhaustion
refuses without rewriting state. These are native fixtures, not durable replay,
installed receiver or live acceptance evidence.

`internal/report/sessionpipe_test.go` uses fictional loopback receivers shaped from the published v1 discovery/event/acknowledgement examples. It checks private payload allowlists, identity and sequences across fresh reporter instances, concurrent reservation exclusion, corrupt state, uncertain acknowledgements and transport refusal. Configuration fixtures require explicit bearer auth. Missing/null required-state-field regressions first reproduced sequence reuse and a POST on the initial implementation; strict loading now leaves the corrupt bytes unchanged and attempts no POST. A full Tick fixture reproduces repeated uncertain claim-episode delivery before the caller fix, then verifies one attempt with unsent/retry-stopped persistence across fresh reporters, receiver recovery and a distinct new episode. Independent per-check error reports remain new events. A real ordinary webhook 503 fixture retains its existing within-call and across-check retries; an accepted Sessionpipe POST with failed history publication also forbids retry. Existing decision tests retain their semantics. Cross-compilation is separate from native execution; no live receiver, GUI/phone, provider, account, installation, power-loss or upstream conformance acceptance is claimed.

Capability/documentation review covers README, configuration, adapter reference, architecture, Sessionpipe setup, canonical schema and compatibility reference, roadmap and changelog. The OUT feature remains source-only and partial. The standalone 401/restart regression reproduces four network calls on base `c26dfa3` where only the initial discovery/POST pair is allowed; the new implementation refuses the second call. Authentication-pause regressions additionally cover POST-401 persistence across fresh reporters and credential changes, explicit resume without replay, identity/sequence continuity, pending/corrupt gate refusal (including duplicate and incorrectly cased members) without network or evidence replacement, contention with an in-flight request, and distinct 403/429/503 outcomes. Command fixtures check foreign caller/check-lock refusal and unchanged loop holds. A migration fixture refuses while the new report lock is held. Lifecycle review: no subprocess, installer, OS integration or stop mechanism is added; private sequence publication reuses snapshot primitives and the existing migration-fenced delivery lock. The separate nonwaiting Sessionpipe send/resume lock is migration-fenced; bounded network I/O holds it, while delivery-history writes still use their separate short lock. The Windows storage/control job explicitly selects Sessionpipe report and resume fixtures; portable resume tests use absent fictional executables and never start a provider. Native fixture execution and compilation must be recorded separately. No changes to loop authority or the pure engine are implied.

## Sessionpipe: the real program in a scratch home

Eighteen tests run the observed path against a real sessionpipe program instead of
fixture files and a stand-in command. They are skipped unless
`LOOPTENDER_SESSIONPIPE_PROGRAM` names a sessionpipe program:

```sh
LOOPTENDER_SESSIONPIPE_PROGRAM="$(command -v sessionpipe)" \
  go test ./internal/adapter/sessionpipe ./cmd/looptender \
  -run '^(TestRealProgram|TestDoctorRead.*TheReal(SessionpipeProgram|TierOneSink)$)' -count=1 -v
```

The [helper](../internal/testsessionpipe/testsessionpipe.go) gives the program a
home, configuration, state, data, socket and temporary folder of its own under a
scratch directory, file secrets, no update check, and a `PATH` that holds only
Node and the system folders, so it finds no agent program. It runs
`sessionpipe install --claude-code` and `sessionpipe sink add file:… --tier 0`
there, then pipes fictional Claude Code hook payloads to the program's own hook
for one fictional session, and in one test for a second one whose hooks run
with `SESSIONPIPE_ASKED_BY` naming the first. It installs no service, pairs nothing, has no
receiver, and starts no agent; some tests give it a [stand-in agent program](#a-wake-delivered-to-a-stand-in-agent) of the repository's own. Only where
`LOOPTENDER_SESSIONPIPE_PROGRAM_SERVICE` is also set does it run sessionpipe's
control service, as a child process of the test (`control run`) in that
scratch home, stopped by its process when the test ends ([below](#doctor-against-each-state-the-real-program-can-be-put-in)). The person's own sessionpipe configuration is
never read or written. Node must be on `PATH`.

| Test | What the real program does | What is checked |
| --- | --- | --- |
| [`TestRealProgramTierZeroFileReadsAsEachState`](../internal/adapter/sessionpipe/real_program_test.go) | Writes the tier-0 file for a start, a prompt, a permission notification, a stop, a second prompt, a failed stop and a session end | The reader reports idle, working, waiting on a person, idle, working, error of class unknown, then gone; its record keeps no folder, model, machine or prompt word |
| [`TestRealProgramReadsEachHarnessItsFixturesCover`](../internal/adapter/sessionpipe/real_program_harness_test.go) | Writes the tier-0 file for one fictional session of each of nine more harnesses, from hook payloads in each harness's own shape | The reader reports each state in turn, per harness ([table below](#harness-payloads-and-where-their-shapes-come-from)); its record keeps no folder, model, machine or prompt word |
| [`TestRealProgramRefusesAWakeWithNoService`](../internal/adapter/sessionpipe/real_program_test.go) | Answers `control status --json`, then `ask <harness>:<id> --quiet --json --text -`, with no background service | The look before the wake finds no service: nothing is asked, and the record says not sent, `no_daemon`. An ask made without that look is recorded as refused with code `no_daemon`, and the next wake is held |
| [`TestRealProgramDeliversAWakeToAStandInAgent`](../internal/adapter/sessionpipe/real_program_test.go) | Answers the same command with its control service running, for a session of a [stand-in agent program](#a-wake-delivered-to-a-stand-in-agent) | A session written to a moment ago: refused with code `harness`, no turn started, the next wake held. The same session once idle: the stand-in runs one turn that starts with the wake text, the wake is recorded as answered, and the next wake is not held |
| [`TestRealProgramHoldsASecondWakeWhileTheFirstIsAnswered`](../internal/adapter/sessionpipe/real_program_test.go) | Delivers a wake to the stand-in agent, which is kept answering | While the first wake is answered its record says delivering and a second wake is not started, so the stand-in gets one turn; once it answers, the record says answered and nothing is pending ([below](#a-second-wake-while-the-first-is-answered)) |
| [`TestACheckWakesAnIdleSessionThroughTheRealSessionpipeProgram`](../cmd/looptender/sessionpipe_wake_program_test.go) | Delivers the wake one `tick` of a waking loop sends, to the stand-in agent | The whole path from a check to the agent ([below](#a-check-that-wakes-a-session-end-to-end)) |
| [`TestAWokenTurnThatFiresItsHooksReadsWorkingThenEnded`](../cmd/looptender/sessionpipe_wake_program_test.go) | Delivers that wake to a stand-in agent that fires the session's own hooks, and writes their events | Working during the turn, then gone and held ([below](#a-woken-turn-that-fires-the-sessions-own-hooks)) |
| [`TestAWakeSetupIsRefusedByTheRealSessionpipeProgramUntilBothStepsAreDone`](../cmd/looptender/init_sessionpipe_wake_program_test.go) | Refuses the wakes of a loop made with `init --wake-when-idle` | `ask_off`, then `folder`, and nothing delivered ([below](#a-wake-setup-the-real-program-refuses)) |
| [`TestRealProgramAskedSessionCountsAsChildWork`](../internal/adapter/sessionpipe/real_program_test.go) | Writes `delegated_by` on every tier-0 event of a second session whose hooks run with `SESSIONPIPE_ASKED_BY` naming the observed one: a start, a prompt, a permission notification, a stop, a second prompt and a session end | With [`children: observed`](sessionpipe.md#observed-children) the reader counts 0, 1, 1, 0, 1, then 0 working children while the observed session stays idle; a reader without the key counts none from the same file; the record keeps neither session id as written |
| [`TestRealProgramSessionThatEndsAndStartsAgain`](../cmd/looptender/doctor_sessionpipe_session_program_test.go) | Writes a start, an end, a start with source `resume` under the same id, then a prompt | The loop holds at the end and reads on after a person's `resume`; doctor says what the session reads at each step ([below](#a-session-that-ends-and-starts-again)) |
| [`TestDoctorReadsTheRealSessionpipeProgram`](../cmd/looptender/doctor_sessionpipe_program_test.go) | Prints `--version`, `status --json`, `ask status` and `pool --json` | Doctor's version, hooks, sink, pool and send steps read them; the events file step changes once the first event is written; the program's version is the newest one the [tested-versions record](../internal/adapter/capability/tested_versions.go) names |
| [`TestRealProgramAnswersAWakeFromACopy`](../internal/adapter/sessionpipe/real_program_test.go) | Answers the same command with its control service running, for a Claude Code session of the [stand-in agent program](#a-wake-answered-by-a-copy) | Nothing holds the session: the stand-in resumes it in place and the wake is recorded as answered. A live process holds it: sessionpipe runs the stand-in with `--fork-session`, its result names the copy, the wake is recorded as answered by a copy with no ID or text kept, the next wake is held with no time limit until a release, and nothing is sent to the copy. The look before a wake is replaced here, since it would stop both wakes; with it, the open session gets nothing |
| [`TestRealProgramWakesASessionThatIsListening`](../internal/adapter/sessionpipe/real_program_test.go) | Runs `wait --session <id>` for the same open Claude Code session, and answers `control status --json` and the ask | Without the wait the session is not in `waiting`; with it, it is, the wait prints the wake, and no copy is started |
| [`TestRealProgramTierOneFileGivesTheLimitAndNothingElse`](../internal/adapter/sessionpipe/real_program_test.go) | With a second sink at tier 1 on a file created private: writes both files for a turn with a tool call and a permission notification that ends well, a status-line usage reading with the five-hour window spent, a turn that fails with `rate_limit`, and a turn that fails with `server_error` | The reader reports idle, then an idle usage limit with the reading's reset time, then an errored turn of class rate_limit with that reset, then class unknown with no reset. The tier-1 file holds the tool name, the permission words and the folder; neither record keeps them, and the state folder holds only the two records |
| [`TestDoctorReadsTheRealTierOneSink`](../cmd/looptender/doctor_sessionpipe_program_test.go) | Prints `status --json` with both sinks, then appends to the limits file | Doctor's sink step still reads the tier-0 sink, its limits sink step reads the tier-1 one, and off Windows the limits file is private before and after the program writes to it |
| [`TestDoctorReadsEachAskAndPoolStateOfTheRealSessionpipeProgram`](../cmd/looptender/doctor_sessionpipe_program_test.go) | Prints `ask status` and `pool --json` in each state it can be put in without an account | Doctor's send and pool steps name each state ([table below](#doctor-against-each-state-the-real-program-can-be-put-in)) |
| [`TestSetupAddsItsSinkToTheRealSessionpipeProgram`](../cmd/looptender/init_sessionpipe_sink_program_test.go) | Lists its sinks and adds one when setup runs its `sink add` command after a `yes` | With a sink of the same name for another file, setup runs nothing and sessionpipe's configuration is unchanged byte for byte. After `sink remove looptender`, setup adds it, and the session's next event is written to the new loop's events file |
| [`TestFinishAddsItsSinkToTheRealSessionpipeProgram`](../cmd/looptender/init_sessionpipe_sink_program_test.go) | Adds the sink when `looptender finish` runs its `sink add` command after a `yes` | The loop is on, its lanes are on, sessionpipe lists the sink, and the session's next event reaches the loop's file |

The setup tests supply answers through a test reader and simulate terminal
eligibility. A Windows pass verifies the program interaction. Interactive
confirmation requires a terminal that can discard and report queued input,
currently supported on macOS and Linux.

A nineteenth test needs no program:
[`TestSessionpipeProgramPinIsTheNewestInspectedVersion`](../internal/adapter/capability/tested_versions_test.go)
requires the [lockfile](../internal/testsessionpipe/program/package-lock.json)
to pin exactly the newest inspected version on record, with an integrity hash
and no other package.

The [Sessionpipe program workflow](../.github/workflows/sessionpipe-program.yml)
installs that pinned version from the lockfile with `npm ci --ignore-scripts`
and runs the nineteen tests on `ubuntu-24.04` and `windows-2022`. It runs on a pull
request or a push to `main` that changes the adapter, doctor's Sessionpipe
checks, the Sessionpipe setup, the tested-versions record, the helper or the workflow, and by hand. It
is not a required check. A job fails unless all nineteen tests pass by name, so a
skipped test cannot pass it. Each run also carries four controls that must fail:

| Control | Why it must fail |
| --- | --- |
| No program named, with `LOOPTENDER_SESSIONPIPE_PROGRAM_REQUIRED` set | A run that lost its program would otherwise skip every test |
| A program named and required, without `LOOPTENDER_SESSIONPIPE_PROGRAM_SERVICE` | The doctor state test would otherwise stop after the two states that need no service, and the three delivered-wake tests, the copy test, the listening test and the refused wake setup would be skipped |
| The real program's sink added at tier 1 (`LOOPTENDER_SESSIONPIPE_PROGRAM_SINK_TIER=1`, a switch only the helper reads) | The reader must refuse a file above tier 0 from the real program, and doctor must report the sink's tier. This still holds with limits on: tier 1 is read only from the separate limits file |
| The real program's limits sink added at tier 2 (`LOOPTENDER_SESSIONPIPE_PROGRAM_LIMITS_TIER=2`) | The limits reader must refuse a file above tier 1 from the real program, so no class is read, and doctor must report that sink's tier |

### A wake setup the real program refuses

[`TestAWakeSetupIsRefusedByTheRealSessionpipeProgramUntilBothStepsAreDone`](../cmd/looptender/init_sessionpipe_wake_program_test.go)
makes a loop with `init --agent sessionpipe --wake-when-idle`, answers `yes`,
and runs `enable`, `tick` and `status` on it. It never delivers a wake: no
folder is allowed at any point, and the session belongs to the
[stand-in agent](#a-wake-delivered-to-a-stand-in-agent), which must receive
nothing.

| Step | What is checked |
| --- | --- |
| Asking off, the service running | The check's wake is refused as `ask_off`; the next check and `status` say so |
| Asking on, no folder allowed, then a turn of the session | The next wake is refused as `folder`; the next check and `status` say so |
| The end | The stand-in agent received no turn, and the session's events are only those of the test's own hooks |

The service does not start while asking is off and nothing else needs it, so
the test starts it with asking on and then changes `ask` in the scratch home's
own `control.json`. It does not run `sessionpipe ask off`, which can also remove
the person's background service. On a computer where asking was never turned
on, the refusal is `no_daemon`.

### A session that ends and starts again

[`TestRealProgramSessionThatEndsAndStartsAgain`](../cmd/looptender/doctor_sessionpipe_session_program_test.go)
runs `enable`, `tick`, `status`, `doctor` and `resume` on an observed loop
while the real program's hook writes one fictional session's events: a start,
an end, a start with source `resume` under the same id, then a prompt. The
workflow above runs it with the other real-program tests and requires it to
pass by name.

| Step | What is checked |
| --- | --- |
| Session started | The check reads idle; doctor's `session` check is ok, "reads between turns now" |
| Session ended | Doctor warns that the next check holds the loop; the check holds it for a person |
| Session started again, loop still held | The check reads nothing ("not observed") and `status` still says awaiting user; doctor warns that the session reads between turns while the loop is held |
| A person's `resume`, then a prompt | The checks read idle, then working; doctor's `session` check is ok |
| Every doctor run | The reader's record is the same bytes before and after |

**Local run, 2026-12-30.** Passed on macOS arm64 against the sessionpipe 0.22.1
npm package. Two controls were run by hand and failed as they should: with the
doctor check not called, the test failed at the first `session` check; with the
read keeping its place, it failed with "doctor changed the reader's record".

**Not covered.** A real agent ending and continuing a session: the hook
payloads are fictional. Whether each harness keeps the same session id when a
session is opened again is the harness's behaviour and is not tested here. The
hold is not lifted automatically.

**To move to a newer sessionpipe:** change the version in
[`package.json`](../internal/testsessionpipe/program/package.json), run
`npm install --package-lock-only --ignore-scripts` in that folder, run the
tests against that version, and add it to `Inspected` in the tested-versions
record. The record is not changed on a version the tests did not pass against.

**In a Linux arm64 machine, 2026-12-30.** The three tests that existed then passed inside a
smolvm machine against sessionpipe 0.22.1 installed there with
`npm ci --ignore-scripts`; the run and what else was tried there are in
[Run Looptender inside a smolvm machine](smolvm-inside.md#sessionpipe).

**Local run, 2026-12-30.** On macOS arm64 all three tests passed against the
sessionpipe 0.22.1 npm package. Two controls were run by hand: with the reader's
`turn.ended` case renamed, the state test failed at "between turns"; with the
sink at tier 1, the state test and the doctor test failed. The two tier-1
tests passed the same day against the same package; with the limits sink at
tier 2 both failed, the reader's with "above tier 1" and doctor's with "sends
tier 2".
The harness test was
added the same day and passed for all nine harnesses on macOS arm64; without
the id change it failed at the `devin` case's permission request.

<a id="harness-payloads-and-where-their-shapes-come-from"></a>

### Harness payloads and where their shapes come from

Each payload takes its event name and field names from one of sessionpipe's
own conformance fixtures, at
[`conformance/harness/`](https://github.com/spacesheep-dev/sessionpipe/tree/47350be6712a9ccfe7624dc81abe1609251d1217/conformance/harness)
of the `v0.22.1` tag (`47350be`). Upstream recorded those fixtures from real
hook payloads, so none of their values are copied: every id, path, prompt,
model, message and version here is fictional. A failing step names the fixture
its payload is shaped as.

| Harness | Fixtures the payloads are shaped as | States read, in order |
| --- | --- | --- |
| `codex` | `session-start`, `user-prompt-submit`, `permission-request`, `stop`, `session-end` | idle, working, waiting on a person, idle, gone |
| `gemini-cli` | `session-start`, `before-agent`, `notification` (permission), `after-agent`, `notification-2` (question), `session-end` | idle, working, waiting, idle, working, waiting, idle, gone |
| `antigravity` | `pre-invocation`, `stop`, `stop-error` | working, idle, working, error |
| `devin` | `session-start`, `user-prompt-submit`, `permission-request`, `stop`, `session-end` | idle, working, waiting, idle, gone |
| `grok-build` | `session-start`, `user-prompt-submit`, `notification-permission`, `stop-cancelled-permission`, `stop`, `session-end` | idle, working, waiting, idle (interrupted), working, idle, gone |
| `autopilot` | `session-start`, `user-prompt-submit`, `permission-request-bash`, `stop`, `stop-failure-error`, `session-end` | idle, working, waiting, idle, working, error, gone |
| `cursor` | `session-start`, `before-submit-prompt`, `stop`, `stop-aborted`, `stop-error`, `session-end` | idle, working, idle, working, idle (interrupted), working, error, gone |
| `copilot-cli` | `session-start`, `user-prompt-submitted`, `permission-request`, `agent-stop`, `error-occurred-fatal`, `session-end` | idle, working, waiting, idle, working, error, gone |
| `opencode` | `session-created`, `session-prompt`, `permission-asked`, `permission-replied`, `session-execution-succeeded`, `session-execution-interrupted`, `session-execution-failed`, `session-deleted` | idle, working, waiting, working (cleared), idle, working, idle (interrupted), working, error, gone |

What the run showed about the harnesses:

- **Devin's permission requests were not read.** Devin's attention id is its
  tool call id, which holds a `#`. The reader took only letters, digits and
  `. _ : -` for an id, so the request was skipped and the session read as
  working. Ids are now any printable characters without spaces, at most 128;
  `TestAttentionAndTurnIdsAreOpaque` fails without that change, and so does
  the `devin` case here.
- **Antigravity has no session end and no attention fixture.** Its hooks never
  say the conversation ended, so an Antigravity session never reads gone, and
  nothing upstream shows it waiting on a person.
- **Cursor has no attention fixture.** Nothing upstream shows a Cursor session
  waiting on a person.
- **Autopilot's session id is renamed.** Sessionpipe writes the `_` in
  Autopilot's own session id as `.`. `sessionpipe.session` takes the id as
  sessionpipe writes it, which is what `sessionpipe tail --tier 0 --json` shows.

<a id="a-wake-delivered-to-a-stand-in-agent"></a>

### A wake delivered to a stand-in agent

`TestRealProgramDeliversAWakeToAStandInAgent` sends a wake the way a check
does (`sessionpipe ask codex:<id> --quiet --json --text -`, through the adapter's own
send) and has the real control service deliver it. No provider program runs
and nothing leaves the computer:

- **The agent is a stand-in.** The test builds
  [`internal/testsessionpipe/standin`](../internal/testsessionpipe/standin/main.go),
  a Go program that answers the three command lines sessionpipe 0.22.1 runs
  for a Codex session: `--version`, `login status` and
  `exec resume --json … -- <id> <prompt>`. For a turn it records the id and
  the prompt in a file beside itself and prints three fictional result lines.
  It opens no connection and reads no login.
- **Sessionpipe is pointed at it** with its own `SESSIONPIPE_CODEX` setting,
  in the environment of the control process the test starts.
- **The session is a file.** A fictional rollout file in the scratch home's
  `.codex/sessions` names the session's id and its folder, which
  `ask on --no-service` allowed. That is how sessionpipe finds a Codex
  session it did not start.

| Case | How the test sets it up | What sessionpipe 0.22.1 does | What is checked |
| --- | --- | --- | --- |
| In use | The rollout file was written a moment ago | Refuses with code `harness` ("written to in the last 90 seconds"), and runs nothing | The send is not started, the record is refused with `harness`, the stand-in ran no turn, the next wake is held |
| Idle | The rollout file was last written an hour ago | Runs the stand-in's `exec resume` with the wake text and returns its reply | The stand-in ran one turn for that id whose prompt starts with the wake text, the record is answered, the next wake is not held |

**No `busy` code.** Sessionpipe 0.22.1 answers a wake to a session in use with
`harness`, as above; its `ask` has no refusal named `busy`. Looptender keeps
`busy` in its list of known codes, where it matches nothing in this version.
The in-use case runs first: once sessionpipe has run a session's turn itself,
it takes a recent write to that session's file as its own and delivers.

Mutations that fail it: the wake text not passed to the command (the stand-in's
prompt does not start with it), `harness` taken out of the known codes (the
refusal is recorded as `other`), and the service variable missing where the
program is required.

Not covered: any harness but Codex and, for [a copy](#a-wake-answered-by-a-copy),
Claude Code as the stand-in, sessionpipe's waiter and Stop deliveries, and
anything a real agent does with the text.

<a id="a-wake-answered-by-a-copy"></a>

### A wake answered by a copy

`TestRealProgramAnswersAWakeFromACopy` shows the case in which sessionpipe
0.22.1 answers a wake [from a copy](sessionpipe.md#a-wake-answered-by-a-copy)
of the session, with the same control service and the same stand-in program,
built this time under the name `claude`. No provider program runs.

- **The agent is the stand-in.** As `claude` it answers the command lines
  sessionpipe runs for a Claude Code session: `--version`, `--help` (which
  lists `--fork-session` and the permission modes, since sessionpipe reads
  what this Claude Code can do from it), `auth status --json`, and
  `-p … --resume <id> [--fork-session] <prompt>`. For a turn it records the
  ID, the arguments and the prompt, and prints one fictional result whose
  `session_id` is the session's own, or a fixed fictional ID when it was
  asked for a copy. Sessionpipe is pointed at it with `SESSIONPIPE_CLAUDE`.
- **The look is replaced.** Looptender now sends to a Claude Code session only
  while it [listens](sessionpipe.md#a-claude-code-chat-has-to-be-listening),
  so this test puts a stand-in in place of that look: it shows what happens
  when the wait ends between the look and the send.
- **The session is a file.** A one-line fictional transcript in the scratch
  home's `.claude/projects` names the session's ID and folder.
- **Open in a window is a file too.** A row in the scratch home's
  `.claude/sessions`, of kind `interactive`, names the session and the test's
  own process ID, which is how Claude Code says a live process holds a
  session. The row publishes no inbox, and nothing is parked in the session.

| Case | How the test sets it up | What sessionpipe 0.22.1 does | What is checked |
| --- | --- | --- | --- |
| Nothing holds it | The transcript only | Runs the stand-in with `--resume <id>` and returns its reply; the result names the session | One turn in the session itself, the record is answered, the next wake is not held |
| A live process holds it | The registry row is added | Runs the stand-in with `--resume <id> --fork-session`; the result names the copy | A second turn that asks for a copy, the record is answered by a copy and keeps neither the copy's ID nor any text, the next wake is held three days later with no time, a release ends the hold, and the stand-in ran only those two turns |

Mutations that fail it, each run here against the pinned 0.22.1: the
result's session not acted on, and `--json` left off the command (both record
the wake as answered); the hold made to end with the wake interval (the next
wake is not held three days later); and the service variable missing where
the program is required. The fixture tests in
[`copy_test.go`](../internal/adapter/sessionpipe/copy_test.go) cover the
result shapes the real program was not made to print: a result cut off, a
session only inside the reply, and one that is not a session.

Not covered: a real Claude Code, which was not run, so that a real
`--fork-session` run names its copy the way the stand-in does is taken from
sessionpipe's source; how a copy's events appear in the tier-0 file; the
note sessionpipe gives the session at its next prompt; and the copy limit.

<a id="a-second-wake-while-the-first-is-answered"></a>

### A second wake while the first is answered

`TestRealProgramHoldsASecondWakeWhileTheFirstIsAnswered` keeps the stand-in
agent answering (a file beside it holds its turn open) and sends a second wake
through the adapter. Looptender does not run sessionpipe for it: the first
wake's command is still running, so the send ends as not started ("the
previous wake is still being delivered or answered"). The stand-in received
one turn. When the hold is released, the first wake's record turns to
answered and nothing is pending.

**Why the guard is Looptender's.** Sessionpipe 0.22.1 does not refuse a second
`ask` for a session whose turn it is running: it waits and runs the second
after the first. Seen by hand against the same setup, with the second `ask`
run directly: it printed nothing for six seconds, was ended, and the stand-in
still got a second turn once the first was released. Without Looptender's
guard, a check during a long answer would queue another wake behind it.

Mutation that fails it: the pending check taken out of the adapter's send (the
second wake reaches sessionpipe and the stand-in runs two turns).

<a id="a-check-that-wakes-a-session-end-to-end"></a>

### A check that wakes a session, end to end

`TestACheckWakesAnIdleSessionThroughTheRealSessionpipeProgram` runs the command itself, not
the adapter alone: a loop configured with `adapter: sessionpipe`,
`send: wake_only`, a `prompt` and `max_sends`, enabled, then `tick`. The real
program wrote the session's tier-0 file from a fictional Codex hook payload,
and its control service delivers to the stand-in agent.

| Step | What is checked |
| --- | --- |
| One `tick`, the session idle | The stand-in runs one turn for the session, and its prompt carries the loop's task |
| `status` while the stand-in still answers | A `wake:` line that says since when |
| A second `tick` meanwhile | Nothing more reaches the stand-in |
| The stand-in answers | The `wake:` line goes, and `last send attempt:` names a time |

Mutations that fail it: `status` printing no `wake:` line, and the service
variable missing where the program is required.

Not covered: a daemon instead of `tick`, and idle spacing between wakes. In
this test the stand-in fires no hooks, so the tier-0 file still reads idle;
the [next test](#a-woken-turn-that-fires-the-sessions-own-hooks) covers the
session's own events during the woken turn.

<a id="a-woken-turn-that-fires-the-sessions-own-hooks"></a>

### A woken turn that fires the session's own hooks

`TestAWokenTurnThatFiresItsHooksReadsWorkingThenEnded` is the same loop, with
the stand-in agent told to run sessionpipe's own hook program during its turn,
in the order sessionpipe's recorded `codex exec` payloads have: `SessionStart`
with source `resume`, `UserPromptSubmit`, then, once it answers, `Stop` and
`SessionEnd`. The real program writes each to the tier-0 file.

| Step | What is checked |
| --- | --- |
| One `tick`, the session idle | The check wakes it; the stand-in runs one turn |
| A `tick` while the stand-in answers | The check reads working and sends nothing |
| The stand-in answers and its session ends | The next `tick` holds the loop for a person, "target gone: the observed session ended", and sends nothing |
| A person's `resume`, the session not started again | The next `tick` holds the loop again; the stand-in has still run one turn |

So a session whose woken turn ends the session takes one wake. The hook
payloads are fictional and the order is taken from recordings of `codex exec`,
not of `codex exec resume`; one real Codex turn woken through sessionpipe
would confirm it, and none was run.

Mutation that fails it: the stand-in told to fire no hooks (no second
`session.started` is written).

<a id="doctor-against-each-state-the-real-program-can-be-put-in"></a>

### Doctor against each state the real program can be put in

`TestDoctorReadsEachAskAndPoolStateOfTheRealSessionpipeProgram` moves the real
program through these states and runs doctor's steps in each:

| State | How the test reaches it | `send` step | `pool` step |
| --- | --- | --- | --- |
| A new home | Nothing | error: asking is off | ok: pool is off |
| Asking on, no service | `sessionpipe ask on --no-service` | error: background service is not running | ok: pool is off |
| Asking on, service running | `sessionpipe control run` as a child process | ok: wakes are on | ok: pool is off |
| Pool on, no account | `sessionpipe pool on`, which the running service answers | ok: wakes are on | warning: listening, no enabled accounts |
| Pool on, service stopped | The child process is ended | error: background service is not running | error: its listener is down |

The last three need the control service, and run only where
`LOOPTENDER_SESSIONPIPE_PROGRAM_SERVICE` is set: the service looks for agent
programs in the computer's usual folders, outside `PATH`, and would read
`claude --help` if it found one, so it is not started on a person's machine by
default. CI sets the variable. When the program is required and the variable is
missing, the test fails.

The test never runs `sessionpipe ask on` without `--no-service`, `pool on`
while no service answers, or `ask off`, and neither should a hand run: in
sessionpipe 0.22.1 the first two install a user service, and `ask off` removes
the user service when no receiver is paired. A user service belongs to the
account, not to the scratch home. `pool on` writes its settings block into the scratch home's
`.claude/settings.json` and opens a listener on a loopback port for as long as
the child process lives.

Not reachable without an account or a sandbox, so still covered by fixture
pages only: a pool with ready, limited or failing accounts, and a service that
cannot be reached through a sandbox.

**Local run, 2026-12-30, observed children.** On macOS arm64 the three
`TestRealProgram` tests passed against the sessionpipe 0.22.1 npm package. Two
controls were run by hand: with the reader's call that applies another
session's event removed, and with the `delegated_by` comparison removed, the
child test failed at "it works" with 0 working children.

**Not covered.** A child named by `parent_id`: at 0.22.1 the program takes a
parent from the harness's own session store (Antigravity's, OpenCode's) and not
from the hook payload, and the helper stands in for no such store, so that
shape is tested only [from upstream's conformance fixture](sessionpipe.md#observed-children).
A session that sessionpipe's service itself started for an ask: the variable is
set by the test. A delivered wake, which needs a provider turn. A refusal other
than `no_daemon`. Sessionpipe installed as a service, a pool with accounts
and a receiver. The payloads are fictional and written for the test from the
shapes above: a real harness may send fields or orders they lack, and no
harness itself was run. Doctor and the child test are checked with Claude
Code's hooks only. macOS
is not in the workflow. This is not sessionpipe conformance certification.

## Sessionpipe observed sessions: first live run (2026-11-24)

**What ran.** One isolated lab on macOS:
- looptender built from main `8fc05870` (#520).
- sessionpipe 0.18.2 (the installed package), with its own `HOME`, config, state and socket under a temporary directory, and file secrets. It installed no service, and the owner's own sessionpipe configuration, daemon and receivers were not touched.
- Claude Code 2.1.326 on BB's login directory, which has no `settings.json` and so no hooks of its own. The lab's sessionpipe hooks were added with `--settings`, and the lab's paths through the `SESSIONPIPE_*` variables.
- The model was Claude Haiku 5.5. Three model turns in all.
- The receiver was a stand-in written for the lab.
- Each looptender command ran with its own `HOME`, so nothing was registered in the person's per-user directories.

**Observing (held).**
- `init --agent sessionpipe --session claude-code:<id>` with no `--name` named the loop `observed-claude-code-<hash>`. Before the session's first event, `doctor` walked the checks: the command, version 0.18.2, current hooks and a tier-0 sink were ok, and the events file was a warning that said to send the session one message.
- A headless `claude -p` turn, checked once a second, read in order:
  - unknown (no file yet);
  - idle (`session.started`);
  - active (`turn.started`, reason "working; observed only…");
  - gone, holding for a person, when `session.ended` (reason `other`) arrived in the same second as `turn.ended`.

  Nothing was sent, and the events file kept no title or text.

**Waking (partly held).**
- The second loop had `send: wake_only` and a prompt. While paused it observed nothing and sent nothing. After an ended session it held (`await_user`, then "awaiting user"), and the lab daemon received no ask.
- The first wakes were refused with `harness` ("no Claude Code session … on this machine") at two stages:
  - before sessionpipe's service was given the session's Claude Code configuration directory;
  - after that, until the session had a transcript. A session that has never had a turn cannot be reached.

  looptender recorded each as not sent ("nothing was sent: sessionpipe refused the wake (harness)", "last sent: never").
- Once the session had one turn, the ask reached delivery and failed. The lab service could not confirm the login from its own `HOME`. looptender recorded `failed`, counted it as a send, and `doctor`'s `wake` check showed nothing outstanding.

**What did not behave as the fixtures assume.**
- **A failed wake was sent again on every following check while the session still read idle:** five attempts in about a minute, until the loop was paused. The adapter does not retry, but the decision did. The stand-in tests never followed a fast failure with another check. Fixed with this record: after a wake that did not get through, the next waits for the session's next turn event or `min_wake_interval`. `TestRefusedWakeIsTriedOncePerInterval` sends a second attempt on the very next check without the fix.
- **A headless `claude -p` session sends `session.ended` with its last turn,** so it reads as gone, never as idle. Only a session that stays open (an interactive one, or `--input-format stream-json` with stdin held) can be woken.
- **Stopping an observed loop sends no `stop` report,** because no stop action is taken. This is kept, and now documented: the report says a session was stopped.

**Reporting.** With `loop.report.format: sessionpipe`, `report test` delivered a two-event tier-0 batch (`session.started`, `looptender.test`) to the stand-in receiver. An `await_user` hold on an ended session arrived as `attention.needed` of kind `error`. Both carried opaque ids and no text.

**Not verified.** A wake actually delivered to a session: the lab's isolation kept sessionpipe's service from the real login. Also not verified: a `busy` refusal, a real receiver or the board, a phone, Linux, Windows, and an interactive session. The two throwaway transcripts Claude Code wrote are under `projects/` in BB's login directory.

## Sessionpipe: first wake to a real agent (2027-01-01)

**Result.** Looptender's own idle wake reached a real Claude Code agent, once. A
copy of the session answered it, not the session in the open window.

**What ran.** One throwaway session on macOS arm64, in an empty folder:
- looptender built from main `ac36b3d4b`, with its own `HOME`, one loop,
  `send: wake_only` and `max_sends: 1`.
- sessionpipe 0.22.1, run in the foreground with `sessionpipe control run` and
  its own `SESSIONPIPE_CONFIG`, `_STATE`, `_SOCKET` and `_DATA`, but the person's
  `HOME` and existing Claude login. No service was installed.
- An interactive `claude` window on Claude Opus 5.6. The window ran Claude Code
  2.1.354. Claude Code updated itself during the run, so the copy ran 2.1.358.
- Two model turns: one to give the session a transcript, and the wake.

**Refused first, with nothing delivered.**

| Case | Recorded | `status` |
| --- | --- | --- |
| Asking off | `refused`, `ask_off` | `last wake refused: ask_off, next attempt after … or the session's next turn; nothing is sent until then`; `last send attempt: never` |
| Folder not allowed | `refused`, `folder` | the same, with `folder` |

Neither counted against `max_sends`. A check three seconds after the first
refusal sent nothing. The session had no new turn.

**The wake.** With the folder allowed, a supervisor started with
`start --foreground` sent it at its first check.

| When | What looptender said |
| --- | --- |
| Before | `enabled; nothing was sent: sessionpipe refused the wake (folder)` |
| During, about 7 seconds | `enabled; idle`, and `wake: a wake has been running since …: the agent has not finished answering it, so the next wake waits` |
| After | the record's outcome `answered`, and `enabled; idle` |
| Next check | held for a person: `loop send limit reached` |

- **How it was delivered:** a headless run in a copy (sessionpipe's `fork`).
  Its service logged "ran in a copy, because the session was open in Claude Code
  on this computer", and "delivered via fork" after 6.6 seconds. It ran the copy
  with `--permission-mode dontAsk`.
- **Where it landed:** the copy's events arrived under another session id:
  `session.started` with source `fork`, one turn, `session.ended`. The original
  had no event, its transcript gained no turn and its window did not change.
- **The answer was never read.** The ask command's standard output was
  `/dev/null` while it ran. The answer was a word that was not in the prompt; it
  was in the copy's transcript and in none of looptender's files.

**What this shows is missing.** The loop cannot tell that a copy answered. It
reads the original, which never moved, so only `max_sends` stopped a further
wake here.

**A trap for the next run.** With asking off and no receiver, `sessionpipe control
run` exits at once and the refusal is `no_daemon`. To see `ask_off`, turn asking
off while it runs. That was done by editing the run's own `control.json`:
`sessionpipe ask off` can also remove the background service.

**Not verified.** A wake answered at a running turn's Stop, or by a resume of a
session nothing holds, a second wake to the same session, a wake to Codex or any
other agent, Linux and Windows. A wake to a parked waiter is
[the next record](#sessionpipe-a-wake-into-an-open-vs-code-chat-2027-01-01).

## Sessionpipe: a wake into an open VS Code chat (2027-01-01)

**Result.** Looptender's idle wake was answered in the chat that was open in
VS Code, once, because `sessionpipe wait` was running in it. No copy was made.

**What ran.** One throwaway chat in the Claude Code extension on macOS arm64,
Claude Code 2.1.358, Claude Opus 5.6, in a small fictional Git repository:
- sessionpipe 0.22.1 in the foreground, set up as in the
  [first wake](#sessionpipe-first-wake-to-a-real-agent-2027-01-01), with asking on
  and only that folder allowed.
- looptender built from `fda188af0`, a branch not yet on main whose wake record
  tells `answered` from `copy`. Its own `HOME`, `send: wake_only`,
  `max_sends: 1`.
- Two model turns: one typed, and the wake.

**Setting it up.** The typed line was "Run `sessionpipe wait` in the background
and keep it running." Claude ran it in the background and set no timeout. It
asked for no permission, because that account's settings already allow shell
commands; others may be asked. The chat showed a running command and "1 task".

| Check | Before the wake | After |
| --- | --- | --- |
| Session under `waiting` in `sessionpipe control status --json` | yes | yes, again |
| Loop | `enabled; between turns` | held for a person: the send limit of 1 was reached |
| Turns in the original session | 1 | 2; the second has `injected: true` |
| Other sessions in the events file | none | none |
| Wake record | none | `answered` |

- **Timing.** sessionpipe handed it over in 19 ms; the turn ended 13.5 seconds
  after the send.
- **What the person saw.** The command finished, Claude read its output, a
  one-line summary said another session had asked, and the answer followed. The
  wake's own text was not shown as a message.
- **Afterwards.** Claude started `sessionpipe wait` again by itself, this time
  with a timeout of 10 minutes.
- **The answer was never read.** It was in none of looptender's files.

**The time limit.** The waiter Claude restarted with a 10-minute timeout was
still running and still listed after 10 minutes 40 seconds. That agrees with Claude
Code's [tools reference](https://code.claude.com/docs/en/tools-reference), which
says background commands have no time limit in a local session in the terminal,
the desktop app or the VS Code extension. Unattended sessions (`-p`, the Agent
SDK, CI) have one: 30 minutes by default and 2 hours at most. Hours of waiting in
VS Code were not tried.

**What the events file holds.** Every event named the session's folder, branch,
machine and account id. The chat's title and the model came with later events.
There was no prompt or answer text. A tier-0 file sink receives every session
whose hooks report to that sessionpipe, not only the one a loop observes.

**Not verified.** A chat that does not start the waiter again, a waiter left for
hours, and Linux and Windows. A later wake to the same chat, with looptender built
from main, is in [the next record](#lanes-from-a-vs-code-chat-2027-01-01).

## Lanes from a VS Code chat (2027-01-01)

**Result.** A real chat in VS Code started two lanes, got their results back in
the same chat and reported them correctly. It needed one line that Looptender's
setup did not give then. [Setup and `context --here` give it now](native-lanes.md#lanes-for-an-observed-coordinator).

**What ran.** The chat and repository of the
[record above](#sessionpipe-a-wake-into-an-open-vs-code-chat-2027-01-01): a small
Python file with two independent faults and a failing test for each.
- looptender built from main `ac36b3d4b`, with its own `HOME`, a 10-second check
  interval and one lane route on Claude Opus 5.6 at medium effort.
- Lanes enabled by the owner with `--max-active 2 --max-per-day 2`.
- Five turns in the chat (three typed, one started by `lanes wait`, one wake) and
  two lanes. No permission was asked for: the account's settings already allow
  edits and shell commands, and the lanes ran with the same settings.

**What the person had to do outside the chat.**
- Set up the loop, add `lane_routes` and `progress.repositories` to its
  configuration by hand, and start it. `init` mentions neither lanes nor lane
  routes.
- Run `lanes enable` in a terminal. It refused the agent that tried it first, as
  it should.
- Run `resume` once. The chat's tab had been closed and the same chat reopened;
  closing it ended the session, so the loop
  [held for a person](sessionpipe.md#what-it-reads) and stayed held. VS
  Code's own terminal was accepted for this.

**With no hint.** The message was "Fix these two faults in parallel using
Looptender lanes, then tell me what changed." The agent fixed both faults itself
in 36 seconds and said that it had used no lanes, and why:
- `looptender --help` lists `lanes inventory` and `lanes cleanup`, but not
  `spawn`, `wait`, `list`, `show` or `enable`.
- `looptender context --here` said no loop targets a session in that folder. It
  looks for a BB thread ID or a headless agent's folder, never for an observed
  session.

**With one line.** It was told to undo the edits, the path of the loop's
configuration, and the names `looptender lanes spawn` and `looptender lanes wait`.

| Seconds after the message | What happened |
| --- | --- |
| 16 and 18 | The two lanes started, each in its own worktree and on its own branch |
| 25 | The turn ended with a table of the lanes and "Studio → Work". The person could type again |
| 46 and 48 | The lanes ended, one commit each |
| 56 | `lanes wait` returned after the loop's next check, and the same chat started a turn |
| 68 | The report: what changed, the branch and commit of each lane, both tests passing with the branches combined, `main` untouched, and a question whether to merge |

Each commit changed one line. The report matched Git. Nothing was merged or
pushed.

**What looptender said meanwhile.** `status` read `working` and `lanes: 2
running, 0 finished`. `lanes list` named both lanes, then showed `settled
(complete)`, and kept saying "not yet announced", as
[documented](native-lanes.md#lanes-for-an-observed-coordinator). `client status
--json` named no lanes. Studio was not opened.

**Then one idle wake, from main's build.** With `send: wake_only` and
`max_sends: 1`, it was answered in the same chat in 7.8 seconds, through the
waiter. Claude started the waiter again and said it was waiting for an answer
about the merge. The loop then held at its send limit.

**Not verified.** An account whose settings ask before shell commands, a lane
that fails or reaches a usage limit, lanes that end far apart, Studio's view of
these lanes, and Linux and Windows.

## Explicit assignment lifecycle fixtures (v0.4.0)

Provider-free command fixtures exercise an initial idle-child inventory, missing handoffs,
validated lane draft production, coordinator import and exact-revision acknowledgement,
actionable/dependency/person-blocked distinctions, partial parent/list reads, retained
vanished obligations and unconditional pause/stop plus an automatic deadline hold. The
missing-view regression fails against pre-feature main before dispatch is added. Store
fixtures cover owner/retirement/contention, copied/corrupt/history-loss/nonregular records,
stale bindings/revisions, interrupted publication and refusal at capacity without eviction.
The dedicated fictional panel fixture covers dates, partial coverage, unknown vs valid-zero,
keyboard navigation and responsive light/dark rendering without runtime data or mutations.
Windows compilation is distinct from native record fixture execution in CI. A built
pre-feature main executable refuses the opt-in configuration key; that is not installed
reader or live upgrade acceptance. No mandatory turn-end hook, lane scheduling or deployed
coordinator compliance is established by these tests. See [remaining assignment acceptance](assignments.md#remaining-acceptance).

## Independent assignment coordinator wake

Provider-free fictional regressions cover initial review/handoff/acknowledge/ready/Tick/reconcile
with one active CI lane and two independent idle assignments, plus ordinary task-wake grant
retirement. Fresh config/control/state/assignment loading on every command checks restart
replay after uncertain send and failed final state save. Injected allowance and assignment
publication failures verify zero adapter sends and conservative allowance accounting.
Typed revalidation tests cover added/removed/activity/interaction changes, partial scans and
optional-budget exhaustion; opt-out tests compare exact prompt/query sequences. Pure decision
tables retain controls, cadence, window, network, retry and limit precedence. Malformed grant
history is refused without repairing bytes. Source fixtures are not installed/live acceptance,
mandatory host handoff compliance or automatic child-dispatch evidence.

### Explicit completion safeguard (v0.4.0)

`TestAssignmentCompletionJourneyAndHistoricalAbsence` exercises initial review,
complete handoff, acknowledgement, changed child set, explicit historical-absence
review and whole-objective completion. `TestAssignmentCompletionUnknownAndLiveNegatives`
keeps unfinished/unknown/unacknowledged, active/pending/stopping, pending input,
partial, target/goal/caller and held-self refusals byte-preserving. The publication
revalidation fixture injects source/goal/owner/target/assignment/retirement changes
during reads; zero-child tests require explicit true and preserve pause/stop.
These are fictional CLI/typed fixtures, not installed/live acceptance or mandatory
host handoff enforcement. Compilation and native execution remain separate evidence.

Fresh-loader completion/coordination integration fixtures cover attempted,
unknown-send, ordinary-wake-retired and unattempted grants against terminal,
unfinished and unacknowledged obligations. Complete acknowledged work can pass
without inventing delivery reconciliation; exact stale review inputs and damaged
version-2 history refuse without rewriting bytes. Completed restarts make no
ordinary provider queries or sends and preserve the grant/history. Pause and stop
survive successful completion. These fixtures do not establish live acceptance.

## Telegram remote channel (v0.4.0)

`internal/telegram/*_test.go`, `internal/report/telegram_test.go`, `internal/config/config_test.go` and `cmd/looptender/telegram_test.go` exercise the `TG1`–`TG2` foundation against fictional loopback HTTP stand-ins. Coverage includes HTTPS/loopback URL validation, redirect refusal (`http.ErrUseLastResponse`), 1 MiB response caps, token-free error redaction, one-time `?start=pair_<nonce>` pairing locked to `allowed_user_id` and `allowed_chat_id`, rejection of bot senders and non-private chats, atomic `0600` `pairing.json` and `token.env` storage, redacted plain-text alert formatting, explicit `--accept-non-e2e` gating for `--mode chat`, outbound `loop.report.format: telegram` (`scheme: telegram-bot`) single-attempt delivery with `deliveries.json` recording, and `looptender telegram setup|status|test|disconnect`.

`cmd/looptender/telegram_poll_test.go` separately covers `TG3` polling, update replay/staleness refusal and restrictive controls using offline stand-ins. No live Telegram Bot API call, real `@BotFather` bot, mobile client receipt, terminal QR rendering, `doctor` integration or background service wiring is established by these fixtures. See [Telegram remote channel](telegram.md) and [integration evidence](integrations.md).


### Antigravity manual permission recovery

The [2026-11-21 local walkthrough](antigravity.md#manual-recovery-of-permission-held-local-tests) verified two real permission holds with no repeated send, followed by person-driven continuation of the exact saved sessions and report completion. It used macOS and agy 1.5.13. Direct saved-control read-back confirmed completion and awaiting-user clearance. The tasks only read project documentation and wrote reports; listed project test commands were not executed. Original permission details were discarded, so this is not unattended approval/replay evidence. Owned stop was not exercised in this walkthrough, and remote-project attachment and installed Linux/Windows acceptance remain open.

### Owned supervisor shutdown (v0.4.0)

`TestShutdownInvocationAndLegacy`, `TestShutdownOldInvocationCannotCancelReplacement`,
`TestShutdownUnsignedRequestNeverReachesValidator` and
`TestShutdownLostReplyIsUnknown` exercise the authenticated loopback transport:
legacy capability refusal, state/build/start mismatch, copied endpoints, old
requests against a replacement, forged requests and a lost acknowledgement.
The Unix command fixtures `TestDaemonShutdownPreservesControls`,
`TestDaemonShutdownBindingRefusals` and
`TestDaemonShutdownRetainsCheckLockUntilJoin` exercise all six control states,
foreign caller, owner generation, changed target/goal/config, retirement, busy
checks, cancellation, replay refusal and the retained check lock.
`TestDaemonShutdownUnverifiedExitIsBounded` refuses to treat acknowledgement
alone as completion and exercises the five-second join deadline. Removing the
retained-lock guard makes its regression fixture fail (acceptance released the
check lock); the guard was restored before final validation. Fixtures use
fictional loops and local stand-ins; no real provider or installed daemon is used.

Native macOS execution and race checks are separate from Windows/Linux
cross-compilation. The transport tests are portable; command fixtures are
Unix-only. Native Windows/Linux execution, installed upgrade, service-manager
restart, reboot, legacy bootstrap and live-provider acceptance remain unverified.
The command refuses a busy check instead of cancelling provider work in flight.
No process-level force-exit or arbitrary PID signal is provided. Read the
[shutdown and legacy bootstrap limits](operations.md#shut-down-only-the-supervisor)
before planning rollout; a new binary cannot change an old running process.

## Damaged-control freeze fixtures (v0.4.0)

Beyond the [damaged-record scenario](#fault-injection-t3), the dedicated
`TestControlFreeze` cases check any-thread restrictive policy, unchanged caller,
strict canonical repeat, malformed envelopes, copied bindings, raw/native file
and directory replacement, stale source, nonregular/unreadable/oversized input,
healthy Pause history failure, exact nested tag spelling (including Unicode-fold
aliases), scalar-null refusal with existing nullable-field compatibility, lock/drain refusal,
and a cooperating writer replacing healthy control before ordinary Pause takes
the control lock. The validator checks the exact current raw buffer under that
lock before decoding the same bytes; malformed/unsupported replacements never
reach the mutation callback. Portable control fixtures verify lock-held
validation, bounds, unchanged rejected evidence and existing absent-control behavior.
Other cases cover continued permissive-command refusal. Sync, close, write/short-write, recheck, rename and directory-sync fault
injection checks unchanged original versus published/unconfirmed outcomes. Child
process exit immediately before/after rename checks no permissive crash
intermediate; this is not power-loss/filesystem hardware testing.

`TestPreviousReleaseRefusesFrozenControlAndPausesItSafely` checks rollback to the pinned Linux build of v0.6.0. The Checks job `Rollback to the previous release` downloads its amd64 archive, checks it against the SHA-256 pinned in `.github/rollback-release.env`, and caches the checked archive by that hash. A download that fails three times fails with a message naming the download; a checksum mismatch fails at once and is not retried. The test then runs the release with no network (its own network namespace with only loopback), an empty environment, a temporary home with no accounts and stand-in agents. The current build freezes a damaged control file with `pause`. The test pins what that release does with each command, exit code and message. For v0.6.0, `tick` and `stop` exit 1 with `control.json: invalid control record`, where v0.4.0 and v0.5.0 said they cannot decode the array in it; `daemon`, `enable`, `resume` and `validate` exit 1 with `ownership: control state unavailable`; `pause` exits 0 with `restrictive freeze persisted`, because pausing a frozen loop is safe. Any other exit, including a signal or an exit 1 for another reason, fails the test. For every command the frozen file must stay byte-identical and no stand-in agent may run. The release must also accept the healthy control file before the freeze and again once its original bytes are restored. Bump the pinned release after each release (see [release verification](release-verification.md#publish-a-matching-release)).

`TestPreviousReleaseReadsTheStateThisBuildWrites` runs in the same job, against the same v0.6.0 binary and with the same isolation. It pins that v0.6.0 reads state this build has written:

- **Lanes record.** This build's first new lane writes `lanes.json` as version 2. v0.6.0's `lanes list` names the lane and leaves the file as it was, and its check wakes the loop because the lane finished. That loop turns `loop.network` off, because v0.6.0 holds an idle wake while the network is down and this job has none. With the copy from before the lane back, the list is empty again.
- **Accounts catalog.** v0.6.0's `accounts list` exits 0 and leaves the file unchanged with a marked default login (schema 4) and with a metered account (schema 5). With the copy back it exits 0.
- **Skipped stall nudges.** v0.6.0's check keeps `queueDeferrals` and `lastQueueDeferral`. With the copy back, `status` and a check exit 0.
- **A BB thread's request.** This build writes a version 2 completion or hold request. v0.6.0 reads version 1 only: its check refuses and removes the file, neither completes nor holds the loop, and wakes it. v0.5.0 does not read the file and leaves it.
- **Count of open pull requests.** This build saves a count whose details were unavailable (`countOnly`, state format 19). v0.6.0's `status` exits 0. Its next ordinary wake does not use the count: it asks a stand-in `gh` again and writes the record back as version 1 without it, which this build then reads.

The first three parts fail with v0.5.0, which refuses or drops this state ([what it does](release-verification.md#v050-to-main-upgrade-and-rollback)). When a later build raises one of these formats, the part fails: pin what v0.6.0 then does, and say in the release notes what going back needs.

`TestPreviousReleaseAndThisBuildHandOver` runs in the same job, with a stand-in `bb`, no service, and an executable of this build beside v0.6.0 behind a link that the test moves, as an install does:

- **Upgrade.** A v0.6.0 daemon with a loop held for a person moves to this build in the same process. The hold and its note are kept and nothing is sent.
- **No move back by itself.** A daemon on this build, with an account hold in place, refuses v0.6.0 because its state format is lower. After `resume` the loop is held again, nothing is sent and `account-holds.json` is unchanged. With the format still at 12 the daemon adopts v0.6.0 and this part fails.
- **Going back from a copy.** With the state and accounts directories copied under v0.6.0, a check and a `resume` on this build, and the copy restored, v0.6.0 supervises the loop with its hold and note and sends nothing.

To run it on a Mac, set `ROLLBACK_RELEASE_BINARY` to a read-only copy of the published v0.6.0 executable for that Mac; the test builds this checkout itself.

This test replaced the old-reader fixtures (`TestFrozen*`, run with `FROZEN_CONTROL_READER` against v0.2.0 and source f35a0a94). Those builds predate the freeze, a rollback can no longer reach them, and the fixtures never had a valid isolated run, so they and their harness were removed.

A freeze neither saves an ordinary Pause nor stops the target, its lanes or the
supervisor. On macOS and Linux, `TestControlFreezeDamagedPause` calls `stop` **after**
`pause` has written a freeze. It requires a nonzero exit, an unchanged freeze
and no provider invocation. `TestControlFreezeDiagnosticGuidance` checks
`status` and `doctor --offline` in text and JSON for a bound freeze and for
unknown, truncated and wrongly bound arrays. The commands leave the record
unchanged and omit the literal fictional evidence string. Only `status --json`
is checked for the distinction between `frozen_control` and `unsupported_control`.

In v0.6.0 (#1350), `Windows access diagnostics (storage and controls)`
ran [`TestControlFreezeUnsupported`](../cmd/looptender/control_freeze_other_test.go)
[successfully on `a4d1302e`](https://github.com/looptender/looptender/actions/runs/50594809499/job/156116435956). It calls `pauseDamagedControl` directly with empty,
truncated and garbage files and requires an explicit unsupported result,
a nonzero code and unchanged bytes. This helper test exercises neither the
built CLI nor installed or live recovery.

The macOS and Linux publisher syncs the file, renames it in the same directory
and syncs the directory. Windows lacks that freeze publication path.

### Working-agent conformance staging

The one-turn stand-in's active stage waits for its exact staging prompt receipt,
not only a process-start marker. A detached ACP worker can be running while its
agent is still initializing; sampling prompts after a fixed delay could count a
late staging prompt as a second send. `TestAntigravityWorkingStageWaitsForPromptReceipt`
holds delivery behind a fixture gate, proves staging stays pending, then verifies
one staging receipt and refusal of a second send without another delivery. The
shared send-while-working contract and its refusal assertions are unchanged.
This is a fixture synchronization correction, with no provider or runner behavior
change. Native fixture execution and platform compilation are separate evidence;
neither establishes installed or live-provider acceptance.

## Explicit coordinator compaction helper (v0.4.0)

`python3 -B -m unittest discover -s tools/context-compaction -v` exercises the
source-only agent-operated helper, not a tick/daemon policy. Fictional journeys
cover dry run, durable pre-send reservation, accepted versus completed, lost and
wrong-target replies, no replay/query on pending repeats, cap/cooldown, exact
current item/turn pairing, changed roster/owner/goal/host/source, pending input,
stop after reservation, failed publication, malformed records and lock contention.
A pinned local fake executable runs through the actual bounded command wrapper:
unknown response, fresh process invocation and receipt reconciliation produce
exactly one compact command. No installed BB/provider is invoked.

The command-wrapper fixture first runs its newly written stand-in through a
read-only status call outside the production command deadline. This follows the
first-execution guidance above: macOS can assess a new executable for longer than
the adapter's two-second bound. A synthetic one-time 2.2-second startup cost makes
the journey fail with `command_timeout` if that preparation is removed. The
preparation must return the exact fictional status and record only that read;
the journey still requires one compact, no replay and explicit reconciliation.
Subprocess exit assertions include the helper's structured stdout refusal when
stderr is empty. Runtime deadlines and installed-command behavior are unchanged;
this fixture preparation does not authorize warming or retrying real commands.

Negative fixtures on disposable source copies fail the journey when either the
pre-send reservation or cooldown guard is removed. The helper reuses the existing
coordinator command adapter and Unix file-lock implementation; it adds no process
shutdown, scheduler, installer or OS integration. Record native execution and
hosted results separately. Local macOS fixtures are not native Linux/Windows or
installed/live helper acceptance; Windows locking is unsupported. The earlier
manual exact-target compact trials do not certify the new helper. Automatic
context policy, provider freshness/trigger discovery, quota savings and successor
creation remain separate open acceptance. See the
[contract and limits](design/context-efficiency.md).

### Usage measurement export slice (v0.4.0)

The [measurement contract](design/usage-measurement.md) is a diagnostic-only local
export boundary; it does not collect BB/runner usage or instrument action suppression.
`TestUsageEvidence*` verifies cumulative identity deduplication, missing fields,
resets, component arithmetic, comparable-work gates, negative differences, malformed
scope/time/action records, size bounds and the documented fictional example.
`TestDockUsagePageStaysUnderItsBound` includes measurement payloads at the largest
registry size. The required jsdom rendering test checks measured/estimated labels,
observed actions and text-only rendering of untrusted source labels. Focused native
macOS race tests and vet passed; offline Chrome desktop/390px captures showed no
horizontal overflow. Modern Web Guidance `html` and `responsive-table` were reviewed;
the UI reuses existing lists/disclosures rather than introducing a new web feature.

Not verified: independent review, real export ingestion, automatic collector coverage,
controlled live savings, independent quality/continuity acceptance, subscription-quota
attribution or native Linux/Windows execution. Fictional captures do not close these
acceptance cases. No runtime installation, Accounts acquisition change or rollout.


Usage ingestion review regressions additionally cover a deterministic file-to-FIFO
replacement in an owned subprocess with a two-second deadline, regular-file identity
replacement, symlinks, oversized opened files, conflicting/escaped duplicate JSON
keys, case aliases and path/URL-shaped display labels. The FIFO, duplicate-attestation
and path-disclosure regressions failed before the fixes. macOS/Linux use a native
no-follow/nonblocking open plus descriptor validation; other platforms return
unavailable until a native reader is implemented. Linux/amd64 and Windows/amd64 test binaries cross-compiled after the fixes.
Cross-compilation is not native fixture execution or live acceptance.

<a id="offline-lane-work-export-unreleased"></a>

### Offline lane work export

`TestUsageOverheadExportRoundTrip` runs the [fictional capture and bindings](design/usage-measurement.md#build-a-lane-work-export-offline)
through export, attribution and comparison. Two of three attempts report 49
tokens in total, including 35 on a retry. The third has a different worker
from the recorded owner and unknown counters, so even comparison with itself
withholds a difference. Refusal cases cover a mismatched digest, incomplete
direct-child coverage, attempts before their assignment revision and timestamps
that lose precision. These checks cannot verify the supplied measurements or
establish live savings.

### Automatic usage collection (v0.4.0)

The collector fixtures exercise durable restart/cursor replay, failed writes before
query, failed sources, source changes, cooldown, retention gaps, counter resets,
future/reordered pages and bounded state. Native disposable CLI fixtures verify
fixed exact-target argv, stdout limits, deadlines, stderr privacy, admission gates
and zero-query report reads. The SDK bridge fixtures require server-side usage
filtering and cursor bounds, null unknown counters, opaque session aliases, and
refusal of other providers/malformed/wrong-target/oversized responses. No provider
model call, production configuration, installed service or live compaction is part
of these checks. The optional screenshot fixture accepts
`KEEPGOING_DOCK_AUTOMATIC_USAGE=1` to render fictional automatic evidence.

Negative controls remove cooldown and durable cursor advancement independently;
the restart/replay test must fail for each. macOS native fixtures and browser
captures are separate from Linux/Windows cross-compilation. Native Linux, installed
BB bridge integration, wider provider attribution and actual subscription savings
remain unverified. No roadmap acceptance is closed by these fixtures.

## BB successor title fixtures (v0.4.0)

`TestContinuationTitleMetadata` and `TestContinuationTitleBoundsAndInvalidSource`
exercise only fictional structured `thread show` metadata: explicit and fallback
names, continuation scaffolding, inherited titles, missing fields, wrong identity,
malformed JSON, typed errors, command failures, source model labels and Unicode
bounds. `TestSpawnPreservesExplicitCustomTitle` requires one unchanged spawn and
no naming mutation. The decoded-field allowlist pins `title` and `titleFallback`
to their creation-time display use as well as the existing panel display sites.

`TestUsefulContinuationTitleSurvivesUncertainCreation` verifies the title is saved
before spawn and recovery uses that exact title even after source metadata changes.
`TestLaneSuccessorCarriesSourceTitleOnce` verifies existing blocked-lane replacement
names its explicitly selected source once. Disabling the two naming call sites
makes both fixtures fail on their title assertions; restoring them passes.

Capability/documentation review covers README, setup, operations, adapter reference,
fallbacks, architecture and changelog. Naming is source-only, uses supported BB
`thread show` display fields and `thread spawn --title`, and adds no configuration,
package boundary, installer, model call or supervision decision. The generated
adapter capability matrix and roadmap claims remain unchanged: this adds display
metadata to existing creation paths, not a new supervision capability. Native
macOS offline fixtures are separate from live BB creation, installed acceptance
and Linux/Windows execution, which remain unverified. Existing-thread continuation
and manual retarget do not rename threads; no broad repair sweep is provided.

## Automatic BB display-name refresh (v0.4.0)

The shared naming contract follows the latest saved title only for the current
BB target and known automatic provenance, preserving title suffixes such as
`(Codex)`. `TestDisplayNameRuleAndStoredName` replaces the old first-title freeze
assertion with a rename and target-identity regression. State fixtures verify
observations update the title cache without rewriting custom or automatic
provenance. `TestAutoInheritedNameFollowsSuccessorTitle` distinguishes a temporary
auto-inherited task name from the successor's own title; existing succession
fixtures continue to pin explicit and ambiguous legacy inherited names.

`TestOfflineHeldSnapshotsUseLatestCachedBBTitle` checks paused, off, awaiting,
stopped and completed controls plus custom/legacy names through client, Dock,
panel-list and display-name command contracts. It requires offline diagnostics,
uses a nonexistent provider CLI, and compares control/naming/cache bytes before
and after reads. Disabling the matching-cache preference makes the rename and
held/offline fixtures fail; restoring it passes.

Capability/documentation review covers README, setup, operations' shared naming
contract, architecture, changelog fragment and the macOS/BB consumers of the
shared displayName/shortName fields. Source-only: Go fixtures, race checks and
native compilation do not establish installed-menu or live-provider acceptance.
No frontend markup, archive policy, control, creation, package boundary or
installer mechanism changes. Legacy inherited provenance remains pinned because
its original human/automatic source cannot be established safely. Held loops do
not observe BB; a rename made during a hold waits for a permitted observation.


The inheritance-order review adds
`TestAutoInheritanceStripsQualifiersBeforeDisplayBound`: complete bracketed and
separated route qualifiers crossing the 80-character display bound are stripped
before bounding automatic successor names. It covers absent display metadata,
all automatic sources, explicit/custom and legacy pinned sources, and a task
that itself requires bounding. Current observed-title display remains bounded
as written. The bracketed/separated fixtures fail on the pre-fix implementation
with a clipped predecessor model label; the corrected exact-target cache path
passes. This does not expand the existing 120-character title-cache bound.

The panel lock-loss fixture owns and waits for its first server process before
checking the replacement's socket, record and page. Process-list disappearance
followed by `signal(0)` is not an exit receipt: an exited detached process can
remain a zombie, for which that signal still succeeds. A controlled native
fixture reproduced that false positive while the replacement answered and the
first process subsequently returned a successful exit. The lock-loss assertion
still requires the first server to exit within 15 seconds; disabling production
lock-loss detection makes it fail. The ordinary panel-start/reuse fixture retains
coverage of detached startup. This changes fixture ownership only, not panel
shutdown or lock semantics. Native fixture evidence, CI and installed acceptance
remain separate; no installed panel or provider was controlled for this repair.

## Native loop activity ordering (v0.4.0)

`TestLoopActivityUsesSavedWorkNotPolling` covers actual sends, handoffs, explicit
moves and repository changes, excludes baseline/check/held-nudge/adjusted clocks,
and rejects future evidence without refreshing stale work. The offline client to
Dock/panel-list fixture preserves a seven-day-old activity timestamp across newer
reads. These use fictional saved state and no provider calls.

Native `SectionsTests` cover status-section preservation, recent/stale/unknown/
malformed/future dates, equivalent instants, exact-key ties, reversed input order,
and repeated reads. An activity-only reorder changes `sameShape`; the AppKit
controller calls the same tested `deferStructuralUpdate` guard to defer rebuild
while an open menu row is highlighted and permit it on a safe rebuild. Account
quota ordering and all controls are unchanged. No activity dates are added to
labels, tooltips or accessibility text.

Local native Swift build and standalone production-model probes are distinct
from XCTest and installed UI acceptance. This machine's SwiftPM test run cannot
import XCTest. A standalone assertion harness executed the 14 SectionsTests
methods, including the new fixtures, with lightweight assertion shims; that is
not a full XCTest-suite pass. Disabling activity sorting fails the native probe's
order assertion, and restoring it passes. Light/dark fixture drawings use only
fictional loop names and show the expected order; real AppKit pointer tracking,
VoiceOver and installed-menu acceptance remain unrun.

Capability/documentation review covers README, native menu guide, Dock/client
contracts and changelog fragment. Source-only: no package boundary, persistent
state schema, supervision decision, installer, archive policy or runtime rollout
changes. The additive activityAt contract reads existing structured state. Native
macOS compilation/model execution, hosted platform tests and installed/live
acceptance must be reported separately; no Linux/Windows native acceptance is
claimed by the local fixture run.

## Cooperative daemon acquisition diagnostics (v0.4.0)

`TestDiagnostic*`, `TestEvidenceReplacementAndShape`, `TestLease*` and
`TestRunsCooperative*` use fictional files, owned processes and loopback endpoints.
They cover fresh exclusive eligibility, irreversible release/exec revocation,
shared/inherited/HoldFile exclusion, sample/release races, replaced/symlink/FIFO
records, strict duplicate/unknown/trailing/version and byte bounds, nonce replay,
private-key locator checks, cross-directory identity, crash/stale records and
minimized opt-in output. A blocked actual shutdown handler fixture proves lease
release has no new callback/drain dependency. Default lock inspection retains its
unchanged-runtime-tree assertions; optional content reads explicitly allow OS
atime effects without restoring them. The strict proof path is separate from
legacy responsiveness/shutdown.

Native macOS fixtures, Linux/Windows compilation and native execution must be
reported separately. Native proof support is limited to documented local
filesystem identities; unsupported paths stay unavailable. These fixtures do not
certify an installed service, reboot, power loss, real loop, kernel holder/run
binding or live D4 acceptance. Full D4 remains partial and no blocker edge is
created. Record meaningful revocation/native-binding/nonce guard-removal controls
and exact source/platform evidence in the implementation handoff.

### Bounded stored prompts and policy records

Fictional fixtures exercise whole-file UTF-8/size admission, all historical
policy formats, complete prospective output boundaries, retained bytes on
refusal, single-capture sidecar fallback, full-file digests, and show/status/
doctor/panel diagnostics. Injected acquisition and I/O failures distinguish
refusal before content writes from later backup/replacement/record outcomes.
A fake-adapter tick proves refused prompt composition makes no prompt send.
No actual special file or network filesystem is needed for injected type tests.

The Windows tasks and setup job selects the complete textfile package and portable prompt
admission fixtures. Local macOS fixture execution, Windows/Linux compilation,
native CI execution and installed/live acceptance are separate evidence; a
workflow selection does not establish a successful native run. No live loop,
provider, service, installation or universal filesystem deadline is certified.


## Memory setup inventory adapter (v0.4.0)

`TestMemoryInventorySetup*` in `memory_setup_inventory_test.go` exercises the v2
command boundary with per-call captures and fictional ordinary files. Exact public
collector equality checks ordered refs, null/zero membership, repeated references,
runtime groups, mismatch/drift/acquisition states and coverage. Command fixtures
check strict opt-in, original spelling, explicit standard selection, default
reservations/cancellation, private allowlisting, resource independence, whole
wrapper/private/newline bounds, sanitized errors and one short/error write attempt.
The selected-source fixture uses the real collector; injected fixtures establish
adapter behavior, not native filesystem admission. Existing named MI-R1 and
setup/package availability fixtures remain separate controls.

The macOS selector includes the exact new file, with a nonempty name inventory and
omission regression. Every new test has the existing Windows `TestMemoryInventory`
prefix. Ordinary strict acquisition fixtures explicitly skip unsupported Windows;
pure rendering/request and unsupported-command fixtures remain selectable there.
Report actual native execution, cross-compilation and skips separately. Neither
selection nor a local pass establishes hosted or installed acceptance. Inspect and
brief v1 compatibility is checked separately from setup v2. Guard-removal controls
must fail on changed identity, weakened admission, lost acquisition state or
output/write bounds; no full config/textfile or special-file suite is required.

Review README, project-work and architecture alongside the command evidence.
Canonical Python, embedded resources, normal config/supervision, inventory and
loader policies remain unchanged. No source fixture establishes memory bindings,
normal setup/upgrade adoption across all existing/new loops, actual consumption,
periodic ownership or external schedule cutover. Those remain deployment gates.


## New-setup memory publication fixtures

`TestInitMemoryCreate*` exercises fictional normal init preview/creation for all
six adapters, additive report shapes, real task/goal/policy/fallback output,
supplied-option refusal, stable ancestor links, bounded identity/membership,
acquired-descriptor substitution, and close/release/cleanup failures. It uses
private ordinary temporary files and nonexistent provider executables. The
focused `TestCreationScope*`, `TestLockCreated*`, `TestPolicyCreate*`, and
`TestGoalCreate*` cases exercise the actual opt-in inner publication helpers and
unchanged default goal revision, policy replacement and lock opening.

Linux's existing package discovery includes these tests. Ready macOS selects
the exact command/prompt/control files plus its existing snapshot/lock package
selection; draft macOS skipping is unchanged. Windows selects admission/default
and unsupported-platform command cases; supported private-creation cases are
not native Windows acceptance. Named selector fixtures require nonempty exact
inventories and fail when each new subset is omitted. Local platform execution,
cross-compilation and hosted checks must be reported separately. No fixture
establishes installed adoption, hostile-file-system safety, all-loop upgrade or
recurring housekeeping deployment.


## Direct-only existing-memory upgrade fixtures (v0.4.0)

`TestCapturedConfigEdit*` checks immutable same-acquisition primary/dependency
buffers, detached results, original-spelling replay, option/error/bound refusal
and no hidden rereads. `TestMemoryInventoryUpgrade*` checks the real setup command
with a fictional collector capture, exact byte insertion/no-op, repeated target
IDs/statuses, private/public output, preflight limits, controlled direct-profile
scope, artifact identity deduplication and unsupported profile/platform refusal.
Ordinary private-file and injected transaction cases exercise source/path drift,
exclusive temps, write/sync/close/rename/directory-sync/readback errors,
identity-only cleanup, unknown outcomes and short output without a second rename.
No test invokes WORK/Python/provider/resident/service/installation actions.

The macOS selector names all four new test files explicitly and has omission
controls; the existing Windows `TestCapturedConfig|TestMemoryInventory` prefix
selects these names. Windows runs pure replay/YAML/argument refusal cases and
skips unsupported native replacement fixtures. Selection and Linux/Windows
cross-compilation are not native execution. Record exact-head Darwin race,
assertion-control results, remaining native platform gaps and live acceptance
separately; no mock establishes installed-reader compatibility or all-loop setup.


## Setup reference command wiring fixtures (v0.4.0)

`TestMemoryInventorySetupReferences*` in `memory_setup_references_test.go` checks
one pinned home/composite call, exact current/legacy role-to-ref identities,
ordered repeated custom/service selections, complete combined/local summaries,
MI-R1 row retention, private parent/raw-name/config edges, and early unsupported
no-I/O refusal. Native ordinary fixtures use the real composite, strict collector
and saved-service parser without invoking a service manager. All setup fixtures
isolate home/config selection; they must not enumerate ambient user setups.

Selection-binding fixtures change every root/service field and order, including
zero-reference failed sources, while keeping the target unchanged. Tokens must
change and stale apply must refuse; unchanged selection and absent-input legacy
encoding stay stable. Generated occurrences cannot expand original upgrade
indices. Private reference provenance participates in the prepublication output
guard and full-envelope/newline sizing. Short/error output attempts once.
Guard-removal controls cover these boundaries without editing the candidate.

The relocated artifact's named setup test retains exact opaque references without
an interpreter and proves no fixture/runtime writes. Inspect/brief and canonical
resources remain unchanged. The macOS selector names the exact added test file
and tests omission; planner tests cover only the new/modified setup adapter paths.
Existing Linux discovery and Windows `TestMemoryInventory` selection include the
names without workflow changes. Report native Darwin fixtures, Linux/Windows
compilation, later hosted execution and skips separately. Windows acquisition and
upgrade remain unsupported. No test establishes installed all-loop coverage,
resident compatibility, recurring consumption or lifecycle deployment acceptance.

<a id="coordinator-continuation-handoff-audit-unreleased"></a>

## Coordinator continuation handoff audit

The packaged continuation workflow is an agent action under the person's explicit
continuation request. It uses existing state-preserving CLI transfer/takeover and
recovery, rather than separate-state setup or transcript discovery. The read-only
`continuation_roster.py` audits supplied direct-lane IDs only. Its offline Python
fixtures cover ordinary/no-op reruns, archived/deleted and cross-provider rows,
partial/unknown outcomes, missing/preexisting/new lanes, exact parent binding,
conflicting/duplicate/malformed input, coverage declarations and resource bounds,
and a relocated package under a Unicode path with unchanged input files.
`continuation-handoff.test.ts` runs these through the normal plugin test selection.
Existing focused Go transfer fixtures verify ownership, holds/state preservation
and interrupted recovery; plugin predecessor and handoff fixtures separately cover
structured source ambiguity and dirty/incomplete descendant checks.

Coverage declarations remain untrusted input. BB CLI list is a bounded window
with no CLI pagination option; count excludes archived/hidden lanes. Neither a
short array, inventory's complete flag nor an agent-written expected count proves
full membership. No collector or new BB core API is supplied. Supported ownership,
verified lane and reference transfer can proceed while unknown full coverage
blocks complete-migration claims and archival. Actual agent adherence, exhaustive
BB coverage, live transfer/attachment, person resume/start, running-service safety,
installed rollout and native Linux/Windows execution remain separate acceptance.
No supervisor, adapter, process lifecycle, installer or person-only authority
changes are made by this source guidance/audit repair.

<a id="optional-offline-cortex-records-unreleased"></a>

## Optional offline Cortex records

`go test ./internal/cortexrecords` covers the five fictional continuity fixtures,
strict JSON/fences, references, scopes, cycles, ambiguity, input bounds and the
counts-only summary. `go test ./cmd/looptender -run '^TestCortexRecords'` exercises
actual command dispatch, default text/JSON and error privacy, private preservation
of both conflicting sources, the handoff privacy gate, unchanged input bytes,
output failures and native no-follow/regular-file bounds including a FIFO.

The macOS selector includes the command tests and Unix reader fixtures; its
omission control and planner test preserve that selection. Linux's existing
package discovery includes the pure package and command tests. Other platforms
refuse acquisition; cross-compilation is not native execution. Temporary compiler
overlays can remove duplicate-key, trailing-value, cross-scope, cycle, private
output/gate and no-follow guards to demonstrate assertion sensitivity without
editing the candidate. Record those local results in the implementation handoff.

These are structural and privacy fixtures, not correctness, authenticated
provenance, installed/live memory acceptance, measured agent improvement or a
complete corpus inventory. There are no process lifecycle, installer, control,
provider, transcript or UI changes. Native Linux execution and concurrent
hostile-filesystem acceptance remain unverified; no snapshot/deadline guarantee
is made. The [record contract](cortex-records.md) lists reader and schema limits.

### Incomplete Cortex obligation scans

[`TestCortexObligationScanRefusals`](../cmd/looptender/cortex_obligations_test.go)
(#1249) checks [scan refusals](cortex-obligations.md#looptender-cortex-due).
`cortex due` succeeds at 512 Markdown files and at 2 MiB per file. One more
file, one extra byte, an unreadable file or a skipped directory triggers a
refusal. The last two cases skip where permissions cannot be enforced.

The fixture checks exact JSON for `due` in both output modes, `resolve` and
`defer` (exit 1, empty stderr) and the same text in the `cortex_due` MCP
error result. Only the code, reason and applicable limit appear. No paths,
file contents, system errors or partial results appear. The record stays
byte-for-byte unchanged and no deferral file is created.

## External Cortex continuity fixture and pilot worksheet

`python3 -B -m unittest discover -s tools/cortex-continuity-pilot -v` runs the
separate-process fictional handoff controls, paired-input checks, manifest and
local input refusals, unknown/missing measurement handling, independent outcome
fields and administrative grading refusals. Protocol v2 adds rule-dependent
outputs with echo-without-application controls, private random grading IDs,
no-prior-exposure declarations and counterbalanced within-pair execution order. `pilot.py local-check` exposes ten
positive/negative controls without a model call. The existing Linux standalone
continuity runner selects this suite; selection is not hosted execution evidence.

See the [source audit](cortex-continuity-evaluation.md) and
[external manual protocol](../tools/cortex-continuity-pilot/README.md). The fixture
proves only its deterministic distinctions. The worksheet does not authenticate
receipts or enforce resource approval, grading independence or harness isolation.
Record local Python/OS and exact executed checks separately from unrun Linux,
Windows, installed/live handoffs and external pilot results. No supervision,
provider, native-memory configuration or roadmap acceptance changes.

<a id="service-entry-budget-unreleased"></a>

## Service entry budget

`internal/servicebudget` tests exercise exact reservation/window/latch policy,
failed-publication aging versus durable latch semantics, strict records, checked
clock conversion and sampling-thread namespace correspondence with fictional
callbacks. `TestServiceBudget*` uses private fictional files, fake manager/BB
fixtures and per-call IO failures. It covers pre-config reservation, same daemon
handle, actual owner binding, failed config/owner startup consumption, plan/argv
and journal refusal, stop-only priority, off adoption across reload settings,
fixed-stage ownership/uncertainty, retained history/removal/migration, and
lock/digest/person reset with byte-preserved loop controls. Reset/seed source
fixtures exercise the local Darwin clock reader; no installed manager is called.

macOS selects the whole exact servicebudget package and existing service test
glob, with omission controls; planner sensitivity includes portable policy and
namespace changes. Linux's partition discovery includes both packages. Windows
compilation and portable pure tests do not qualify its unsupported service budget.
Local native Darwin race fixtures, portable compilation, future native Linux
clock/procfs and hosted integration, and installed service/suspend/reboot tests
must be recorded separately. Existing selected legacy service/adoption/stop tests
remain compatibility evidence, not a claim that every lifecycle case ran.
The saved-service reference decoder recognizes exact schema-2 writer fields with
strict type/binding/missing-field controls; schema-1 field recognition stays
unchanged. This is read-only reference compatibility, not runtime authority or
enrollment. File/count bounds do not prove filesystem deadlines or power-loss durability.
Only committed latch knowledge is restart-stable; failed publication may leave a
valid unlatched record available for later explicit entry after aging. No private
model or source fixture certifies a manager restart, live loop or provider turn.

### Sessionpipe pending journal qualification

`internal/report/sessionpipe_pending_test.go` covers strict ACKs, occupied-slot
refusal, publisher write/sync/close/replace/cleanup faults, consumed-stage
reconciliation, failed response-block persistence/reconstruction, accepted-only
settlement, admission bounds and finite competing Report/flush/resume calls.
Owned finite test subprocesses exit at torn-stage, prepared, uncertain and accepted
publication boundaries; byte/state/POST assertions distinguish each outcome.
Those subprocesses and a complete publication fixture call real File.Sync,
while ordinary cases retain the report package's existing test-only flush skip;
no test claims power-loss survival.
Command fixtures preserve actual control bytes and exercise ownership/tick
fences. Native Darwin/Linux migration fixtures require busy refusal/unwind and
later byte-preserving state/gate/stage moves. macOS explicitly selects these
files; Linux race partitions select packages and Windows selects the pre-IO
unsupported cases through the existing Sessionpipe inventory. Cross-compilation
is not native execution. These tests do not certify remote retention, pre-dedup
hooks, power loss, installed receivers, GUI/phone or live provider behavior.

<a id="exact-scope-cortex-packet-checks-unreleased"></a>

### Exact-scope Cortex packet checks

`go test -race ./internal/cortexrecords` covers complete-set validation, exact
scope membership, record/relationship preservation, source/request binding and
final UTF-8 budget equality/overflow. `go test -race ./cmd/looptender -run
'TestCortexRecords'` covers private gating, fixed-code errors, legacy output,
no-follow reads and single-attempt writer failure. These fictional checks do not
establish applicability, model consumption or coding benefit. Native reader
execution is Darwin/Linux only; packet projection itself is pure Go. The existing
Cortex command test selection includes the added packet test without new CI rules.

## Native Linux service-budget clock qualification

At head `04d222e5`, the Ubuntu race partition explicitly recorded
`TestServiceBudgetResetLockAndIdentity/positive` passing in
[Checks47252968623](https://github.com/looptender/looptender/actions/runs/47252968623/job/144773207979).
That command path calls production `ReadClock` directly and requires its known
sample to reset/persist a new budget generation. This is existing native Linux
reader smoke evidence, rather than callback coverage or package-green inference.
It does not independently prove sampling-task correspondence or cross-process
comparison.

The Linux-only `TestLinuxNativeClock*` fixtures add those explicit checks. Pinned
sampling compares the kernel `thread-self` link and status PID-namespace chain to
Gettid, top-level sampling-TID namespace descriptors to the production handles,
and zero offsets before/after a production sample. Native BOOTTIME brackets and
boot-domain binding are checked. Three serial owned children sample non-leader
threads, report one bounded receipt each and must share the parent's domain and
fit native clock brackets. No raw boot UUID, account environment or provider
configuration is copied to children. Child environment carries only a fixed required-positive
test marker and a two-processor runtime bound.

Each child has an 8-second Go-test timeout, 10-second caller context and 1-second
WaitDelay; the group context is 35 seconds. Stdout/stderr retain at most 4 KiB each.
The parent waits/reaps each child; any timeout, failure, output overflow or invalid
receipt fails qualification. A child-only worker is used only when its sampling
test occupies the process leader; its lifetime is contained by that owned child.
These are finite fixture bounds, not a guarantee that an OS can settle a process
stuck in an uninterruptible kernel/filesystem call.

Native invalid clock ID errors must produce no sample even with nonzero partial
values. Owned regular-file fixtures exercise missing, oversized and permission-
denied evidence through the production bounded reader/common sample boundary.
They do not remove, remount or redirect fixed procfs paths. Privileged DAC bypass
reports the denied-read subcase explicitly UNAVAILABLE/skipped, never as exercised
refusal. No namespace/clock change, privilege manipulation, manager or provider
operation is used. Actual mismatched/nonzero time namespaces remain callback
coverage unless separately available without prohibited mutation.

The single Ubuntu Other-checks step invokes the exact prefix through
`ci-go-test-ran.py`, race/verbose/count=1 and a 60-second package timeout. Its
required-positive test flag makes unavailable positive prerequisites fail, as do
normal GitHub/CI flags; non-CI unsupported environments explicitly skip with
UNAVAILABLE/not-qualified wording. There is no positive skip on the supported CI
host. Workflow controls reject omission, caching, optional-positive or wrong-OS
selection. Linux race package discovery also retains its ordinary regression run;
the dedicated narrow step supplies explicit uncached qualification receipts.

Local Darwin cross-compilation/vet and portable helper regression do not execute
these Linux fixtures. Their native results must be observed on the reviewed CI
head before claiming the newly added boundaries qualified. Existing smoke is
retained; hostile procfs/namespace ABA, physical suspend/reboot, installed service
and live-provider acceptance remain outside these fixtures.

<a id="cached-per-loop-pr-delivery-fixtures-unreleased"></a>

## Cached per-loop PR delivery fixtures

`TestDockSkipsDeliveryReaderPreservesStatusAndProjection` checks that ordinary
dock aggregate reads do not invoke the optional delivery reader, while default
status reads do. It compares all other status fields (normalizing only the live
disk-measurement timestamp after checking its ordering) and both identifier-mode
projections. The connected CLI delivery test remains the positive cache-read
control. These fixtures do not qualify installed or live panel behavior.

`TestDelivery*` in `internal/prready` exercises actual bounded raw admission,
nullable and contradictory check lifecycle fields, independent dimensions,
strict owned records and exact whole-output bounds. Existing FC5 tests retain
the original read/evaluation behavior. `TestPRDelivery*` in the command package
uses fictional disk-loaded configuration, physical controls, fake GitHub queries
and real temporary-directory locks/publication. It covers missing prerequisites,
strict/manual ownership, source changes/reloads, overlapping attempts,
clear/rebind, migration/aliases, held-file correspondence, full status brackets,
limits and injected write/sync/close/replacement/release uncertainty. No real
loop is tracked and no remote GitHub fixture is queried.

The writer calls file Sync directly; its injectable file-operation seam checks
failure ordering without claiming power-loss recovery. Tests distinguish local
native filesystem execution from cross-compilation. Local Darwin execution does
not establish native Linux/Windows, hosted pinned-toolchain, installed binary or
live acceptance. See [delivery qualification limits](pr-delivery.md#bounds-and-qualification-limits).


<a id="saved-pr-observation-browser-checks-unreleased"></a>

### Saved PR observation browser checks

`testdata/dock_pr_delivery_check.mjs` is called by the existing actual-page
`dock_page_check.mjs` harness, so the required-mode page test executes the finite
summary admission, exact decimal, stale-response and identifiers clearing cases.
It uses deferred mocked fetch replies that deliberately ignore abort signals;
serial/key/mode checks must still reject them. The retained-invalid fixture is
derived through the Go capture, cache and endpoint projection; it requires known
failures to remain visible beside an invalid collection. Focus cases cover
success, failure, moved focus and stale completion without reclaiming focus.

`TestDockPRDelivery*` exercises the guarded handler, shared cache reader,
registry/configuration rechecks, exact identifiers and encoded-byte bounds with
fictional local fixtures. The macOS selector includes `dock_pr_delivery_test.go`;
Windows diagnostics explicitly run the named tests under the race detector.
Selection and cross-compilation are not native execution evidence. In-process
HTTP tests do not establish installed-session or live-GitHub behavior.
`tools/panel-pr-delivery-browser-fixture` prepares fictional rendered QA only;
its presence is not an executed browser, native-platform or installed/live pass.

<a id="manual-cortex-feedback-records-unreleased"></a>

### Manual Cortex feedback records

`go test -race ./internal/cortexrecords` covers v1/v2 separation, the sequential
observation/proposal/evaluation/disposition lifecycle, exact normalized binding
vectors, stale proposal/source/evaluation refusal, strict stage/edge/outcome
validation, duplicate identity, deterministic repeated inspection and conservative
conflict/partial-evidence status. The fictional fixture is also the sequential
[CLI walkthrough](cortex-records.md#fictional-sequential-walkthrough).
`go test -race ./cmd/looptender -run '^TestCortexRecords'` covers private gating,
no writes, repeat output and stale-binding refusal in every output mode. New
command cases stay in the already selected `cortex_records_test.go`; Ubuntu's
package discovery includes the pure tests. Selection is not hosted execution.

Compiler-overlay negative controls can bypass proposal binding comparison, permit
partial/pass or ignore pass/fail disagreement; the respective stale, malformed
outcome and conflicting-evidence tests must fail on assertions. Record exact
source/test hashes and results with the change. These local fixtures do not
authenticate evidence, discover omitted receipts, demonstrate coordinator adoption
or establish memory improvement. No lifecycle, installation, provider, control,
transcript, UI or daemon behavior changes. Native Linux/Windows and installed/live
acceptance must be reported separately from local macOS execution.

<a id="explicit-cortex-coordinator-consumer-unreleased-source"></a>

### Explicit Cortex coordinator consumer

The plugin's `cortex-feedback-workflow.test.ts` wrapper selects
`tools/cortex-feedback-workflow/test_workflow.py` with the existing explicit
`KEEPGOING_TEST_BINARY`. Real CLI cases skip when that binary is absent or on
Windows; frontmatter/local-resource checks are separate. The fixture exercises
a bounded actual packet comparison, record/evaluation/disposition validation,
prose WORK larger than the typed parser limit and optional valid typed WORK.
Reviewed prose-history facts are a deterministic agent stand-in, not a production
parser or evidence of agent compliance. Reentry, unknown ownership/history, stale
revisions, partial/conflicting results, no application and memory-as-data cases
retain their exact limits. No source/tool installs or provider calls are needed.

Test-only guard mutations must make named assertions fail for replay, partial
coverage, automatic application and lost mandatory records. These prove the
fixture can detect those deviations; they do not measure whether a live agent
follows skill prose. Trigger/near-miss expectations and invocation commands are
in the [fixture guide](../tools/cortex-feedback-workflow/README.md). Fresh-thread
previous-skill/no-skill comparisons were not admitted for this source slice.
Skill effectiveness, installed adoption, native Linux/Windows execution and
recurring live improvement remain separate unverified acceptance.

<a id="sessionpipe-start-hooks-preserve-unresolved-input-unreleased"></a>

## Sessionpipe start hooks preserve unresolved input

`TestAttentionSurvivesSessionStart` reads fictional tier-0 JSONL through the
actual adapter and persisted cursor. Permission, question and elicitation cases
cover all six documented start sources, a fresh adapter before the start is read,
another reader restart afterward, private ID/text omission and an explicit matching
clear control. Against main `65a89238`, all 18 cases fail because the start changes
waiting to idle. The focused fix retains the existing attention digests; no cursor
schema, privacy tier, authority or uncertainty recovery changes.

The complete Sessionpipe adapter fixtures also exercise initial-start idle,
turn settlement, stale unknown, replay, attention capacity/overflow and unavailable
continuity. This is native fixture evidence, not current-core execution, live
harness/GUI acceptance, a wake or a BACK control. Current core `98c4f398` already
specifies this attention rule; no core fix or spec proposal is required.

## Shared-paths guardian parent lifecycle

The focused Darwin parent fixtures run with:

```sh
go test -race ./internal/sharedpaths -run '^TestGuardian(Parent|Operation)|^TestSharedPathsCommand|^TestSharedPathsGuardianExecutable' -count=1
go test -race ./internal/sharedpaths -run '^TestSharedPathsNative(NetAndOriginalInventory|AdmissionStages)$' -count=1
go test ./cmd/looptender -run '^TestGuardianDispatchBeforeRuntimeSetup$' -count=1
```

The first group separates worker status, guardian termination and protocol
completion. Fictional peers exercise malformed or premature status, limits,
cancellation, timeout, signal/close errors and closing executable identity.
The residual-child fixture registers the known same-group child's exit before
final signalling and requires that observation before guardian reap. Omission
controls must fail without leaking the owned child; cleanup in these controls
occurs while the leader is still unreaped. No numeric group is signalled or
probed after reap. These finite checks do not establish universal descendant
extinction. Signal-error injection actually cleans up its owned group but still
returns the injected error, proving that later exit cannot clear refusal.

The second group uses the real guardian and pinned Git on fictional repositories,
including cancellation and original-inventory preservation. The command test
checks actual main-source dispatch placement/argument guard; it is not an
installed-command or SDK test. Portable compilation is not native execution.
Retain failed development runs and distinguish these fixtures from full external
operation binding, installed/live acceptance and hosted checks.

## FC4 collision keys

Run `go test ./internal/sharedpaths -run '^TestCollision' -count=1` for the
[collision fixtures](../internal/sharedpaths/collision_keys_test.go).
[FindCollisions](../internal/sharedpaths/collision_keys.go) takes rules and
lane paths in memory. With no rules it returns an empty report. Otherwise it
normalizes and deduplicates paths per lane and reports a rule and key only
when at least two distinct lanes match. For example, `^migrations/([0-9]+)_`
groups different filenames by migration number. The fixtures also check key
templates, stable ordering and invalid inputs.

The evaluator reads no repository and writes or sends nothing. Its return
value includes rule names, keys, lane IDs and matching paths. Validation
errors can quote inputs, including raw paths. Keep both private. The
[shared-paths command](shared-paths.md) does not call the evaluator.

## Connected shared-paths command

Build the checkout with the local supported Go toolchain, then use existing pinned
plugin development dependencies (no installed looptender or actual SDK RPC):

```sh
go build -o /tmp/looptender-fictional-test ./cmd/looptender
cd integrations/bb-plugin-keepgoing
KEEPGOING_TEST_BINARY=/tmp/looptender-fictional-test node --import tsx --test shared-paths-connected.test.ts
npm run typecheck
```

The native fixture requires Darwin and the collector's pinned Git version. It
creates only temporary fictional repositories/configuration/control, then drives
the registered plugin CLI with the public SDK fake harness through the actual
host process adapter and built command/guardian. It asserts exact device/program/
argv and invocation counts, overlap and same-worktree results, private-map and
anonymous output, wrong-token refusal before collection, closing-roster refusal
after real collection, and unchanged original file modes/bytes/mtime/inventory.
It is opt-in via `KEEPGOING_TEST_BINARY`; absent binary or non-Darwin means an
explicit skip, not native acceptance. Existing Linux plugin CI selects the file
through `*.test.ts` but skips its native test. Existing macOS Go selection covers
`internal/sharedpaths` and `shared_paths*_test.go`; it does not run this JS fixture.

Guard controls that omit caller-token comparison must violate the expected
preflight-only invocation inventory even if the command's own token check still
refuses. Omitting closing roster comparison must fail the refusal assertion,
not merely change JSON formatting. Keep these distinct from installed SDK RPC,
actual device enrollment, live project acceptance, Linux/Windows native support
and hosted execution. No roadmap acceptance is closed by this finite fixture.

## Explicit duplicate-goal fixtures (source only)

`go test -race ./cmd/looptender ./internal/control -run 'TestGoalDuplicates|TestGoalRecordParser|TestGoalCLI' -count=1`
exercises fictional selected registries/configs/goals, exact revision identity,
UTC-normalized timestamps, ordered fields, nil/empty metadata, current-only history,
conflicting identity contents, physical aliases/shared runtimes, wrong bindings,
partial/missing/invalid/unsupported sources, duplicate/case-alias keys, Unicode
refusal and source replacement/change between passes. Privacy fixtures compare
file/directory inventories and modes, keep corrupt controls unread and show raw
registration IDs only with --private. No goal refs or unselected configs are opened.
The canonical parser parity fixture preserves existing ordinary-reader key semantics;
strict prevalidation belongs only to the new comparison. Windows refusal is tested
through the platform seam before source resolution; this is not Windows native IO.

External source overlays omit closing comparison, compare revision numbers alone
or omit typed-content equality; each must fail its intended stale/identity control.
Retained results distinguish these intentional failures from the unchanged-source
positive run. These fixtures and vet do not establish installed, live or fleet-wide
acceptance. No roadmap item is checked off. The command adds no OS lifecycle,
service, installer, provider, control or automatic scheduling behavior.

The macOS race selector explicitly includes all duplicate-goal command fixtures
and canonical goal-parser parity. Ready changes to their source/dispatch paths
select that subset; selector tests omit each fixture pattern to prove sensitivity.
The Windows workflow selects portable usage/unsupported-platform, pair-bound,
strict-Unicode and real help-dispatch tests under race; selector controls reject
missing or narrowed selection. Platform selection is not hosted execution.

<a id="bb-push-existing-event-reporter-unreleased-source"></a>

## BB push existing-event reporter

`TestBBPush*` exercises the actual NewRecorded transport and command/supervisor
callers with fictional executables. Strict metadata/preference tests cover exact
keys, duplicate rejection, full identity pins, resolved levels and fixed payloads.
Unix subprocess fixtures cover valid/muted/input-only controls, unselected events,
timeout/malformed/empty replies, history failure before launch, result-publication
failure, caller identity preservation and one-attempt reentry. An owned test child
is killed after send intent; fresh completion/await-user commands retain its
unconfirmed outcome without sending again. Child-error and pending-input fixtures
reload saved state through fresh reporters. No fixture invokes real BB push.

Lifecycle review: fixed argv, inherited caller/auth environment, one overall
context timeout, bounded stdout, discarded stderr and two-second pipe drain bound.
Cancellation addresses the leader, not arbitrary descendant containment; remaining
delivery is unknown, not retryable. No installer, daemon, delivery-state schema or ledger is added;
existing delivery v2 process outcomes are reused. BB alone gates send on history
persistence; legacy webhook semantics remain unchanged. Preference check/send is
not atomic and panel toggles do not control this transport. Native tests prove
fictional process behavior only; installed distribution, real BB/phone receipt,
Linux/Windows native execution and hosted checks must be reported separately.

The existing macOS unix-file selectors discover the new command/report/supervisor
fixtures; Linux full race partitions discover them normally. Portable config and
parser tests can compile on Windows, but that is not Windows native delivery
qualification. No roadmap acceptance checkbox changes follow from these tests.

## The real Claude Code against a fake endpoint

Opt-in and macOS only; CI skips it. It runs a real `claude` on
[API routes](api-routes.md#what-the-real-claude-code-reports) cases with no real
key and no provider request:

```sh
LOOPTENDER_DEVICE_CLAUDE="$(command -v claude)" go test ./internal/adapter/runner -run TestDevice -v -timeout 15m
```

It starts a fake endpoint on the loopback interface and runs `claude`, the
version question included, with an
empty environment, a scratch home and account folder, and an `apiKeyHelper` that
prints a fictional key. `sandbox-exec` refuses every connection except the one
to that endpoint, name lookups included. It also refuses reads of your home
folder, the `security` command, direct calls to the keychain services, which do
not go through that command, and the system programs that could open an address
outside the sandbox (`open`, `osascript`, `launchctl`). The first test proves
the connection rule with a connection that must fail and one that must work, and
the keychain rule by asking for an item that does not exist: without the rule the
keychain answers "not found", with it the keychain cannot be asked. That question
goes through `osascript`, which only the test's own copy of the rules allows. It
takes about five minutes, because Claude Code
retries a 401 and a 403 for that long. Looptender subtracts a resumed session's earlier total only for the Claude Code
versions in `claudeSessionTotalVersions`
(`internal/adapter/runner/claude.go`). To add one, point
`LOOPTENDER_DEVICE_CLAUDE` at that version's program, run every `TestDevice`
test, and add the version only if they all pass. While they run, the tests
treat the version under test as checked, so a new version can pass. One then
takes a turn without that, with the version off the list and no device record,
and checks that it is counted in full.

2026-12-22, macOS arm64: Claude Code 2.1.354 (the installed program) and 2.1.355
(unpacked from the official npm package, its published integrity checked) passed.
2026-12-24, macOS arm64: 2.1.357 (unpacked and checked the same way) passed, with
the four tests run at the same time in separate processes. 2.1.356 was not checked.
2.1.358 (unpacked and checked the same way) passed the same day, with each `TestDevice`
test, the permission cases included, in its own process at the same time.
Each added version passed
the four cost and failure tests. No provider was contacted.

`looptender metered check-version` runs the same cases, except the failure
statuses, the refusal, a cap the first request alone crosses and the
[permission cases](#what-the-real-claude-code-lets-an-agent-do): both use
`internal/adapter/runner/claude_check.go`.
`TestTheCheck...` and its neighbours in `claude_check_darwin_test.go` run that
code in the real macOS sandbox with a stand-in program (the test binary under
another name), so they need no Claude Code and are not opt-in. They cover a
program that passes, one that fails each case, one that tries another
connection, one that is stopped and one that changes. They run on macOS only, so
a draft pull request, which skips the Mac jobs, does not run them. If a change
alters what the cases ask of Claude Code, raise `ClaudeCheckRevision` in
`internal/config/claude_versions.go`: passes from another revision stop counting.

### What the real Claude Code lets an agent do

The same `TestDevice` run also asks Claude Code's own permission engine
(`internal/adapter/runner/claude_device_permissions_darwin_test.go`). The fake
endpoint asks for one Bash, Edit or Write call after another, and `claude` runs
with the permission mode and the kind of rules Looptender passes. A call counts as
allowed only if its file exists, its tool result is not an error and the result's
`permission_denials` does not list it; it counts as refused only if all three are
the other way round. No wording is read. `looptender` is a stand-in script that
writes a marker file, so these cases say what Claude Code lets run, not what
Looptender then does.

| Route | Allowed | Refused |
| --- | --- | --- |
| No permission mode | Nothing that was asked | Edit and Write in the project; `looptender complete` |
| `acceptEdits` alone | Edit, Write and `touch` in the project | The same outside it; a lane's handoff; `looptender complete`, by path and by name |
| `acceptEdits` with `Bash(looptender:*)` | `looptender complete` by name | The same command by path |
| `acceptEdits` with `Bash(PATH complete:*)` | `complete` by path | Another command of the same program |
| `acceptEdits` with the exact, quoted rule `init` writes when a person allows it | That command as written, also when the program's path has a space | Another configuration, a second `-c`, another note, another command, and an unlisted program after `&&` |
| `acceptEdits` with an unquoted rule for a path with a space | Nothing | `complete` by that path |
| The rules `init --role coordinator` writes for `looptender`, lane handoffs and a memory folder | `looptender` by path and by name, also after `cd` into the memory folder; edits in the project and the memory folder; a lane's handoff | A program not listed, also after a listed one with `&&`; edits elsewhere; `lanes.json` |
| A lane on that route, with `lanes_own_folders_only` | Edits in its worktree; its own handoff and report; a listed program | Another lane's handoff; `lanes.json`; the memory folder; a program not listed |

The two exact-rule rows were run on 2026-12-25 on macOS arm64 with 2.1.354 only.

One more case has Claude Code run a command that tries to connect: it reaches the
fake endpoint, and the sandbox refuses a public address and the provider's name.

2026-12-24, macOS arm64: these cases gave the same answers on Claude Code 2.1.219,
2.1.341, 2.1.346, 2.1.353, 2.1.354, 2.1.355 and 2.1.358. The case for a cap the first request
alone crosses passed on all of them but 2.1.219, which reports a turn's cost
instead of the session's total and gives no `costBasis`; Looptender does not list
that version. Passing these cases does not put a version on the list. Not covered:
Windows, and rules in a person's, project's or organisation's own settings.

<a id="offline-packaging-and-upstream-canary-checks-in-ci-unreleased"></a>

## Offline packaging and upstream canary checks in CI

The `Other checks` job in `.github/workflows/checks.yml` runs three offline
script test suites in addition to the Go and continuity suites:

- `sh scripts/install-test.sh` runs natively on Ubuntu Linux (`dash`,
  `sha256sum`, GNU `tar`) and macOS for non-`docs` and non-`dockui` scopes,
  covering 12 offline loopback HTTP fixtures for `scripts/install.sh`
  (SHA-256 checksum verification, exact archive inventory matching
  `scripts/build-release.sh`, `--dry-run`, `--verify-only`, HTTPS enforcement,
  and atomic binary installation).
- `sh packaging/container/container-test.sh` runs on Ubuntu Linux, verifying
  static `packaging/container/Containerfile` invariants and offline POSIX
  `packaging/container/entrypoint.sh` fixtures (`umask 077`, fail-closed
  missing-config exit, and subcommand forwarding).
- `python3 -m unittest scripts/upstream-canary-test.py` runs on Ubuntu Linux,
  verifying the upstream drift canary offline.

Live GitHub release URL downloads and live upstream network probes remain
separate from these offline CI checks.

The `Container` workflow (`.github/workflows/container.yml`) is separate and not
a required check. It builds the container image natively on hosted
`linux/amd64` and `linux/arm64` runners and runs
`packaging/container/runtime-test.py` against it with a stand-in agent and no
network, on pull requests that change `packaging/container`, weekly and by hand.
Each run ends with a control: an image without `tini` must fail the reaping
check and nothing else. [What it checks](../packaging/container/README.md#checks-in-a-real-container)
is listed with the recipe. It does not cover a machine restart, a published
image or a real provider.

## Fixture provenance

Every checked-in fixture data file is indexed in
[`testdata/fixture-provenance.json`](../testdata/fixture-provenance.json) with
its upstream source, version or contract identifier, capture date, capture
method, and re-recording procedure. `TestFixtureProvenance` in
`internal/adapter/conformance/fixture_provenance_test.go` fails when a tracked
fixture file is added or removed without updating the manifest. See
[fixture provenance and re-recording](fixture-provenance.md) for the schema,
deterministic inclusion rules, public-repository sanitization checklist, and
per-family re-record procedures.
