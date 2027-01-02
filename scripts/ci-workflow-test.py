import contextlib
import io
import json
from pathlib import Path
import re
import importlib.util
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
WORKFLOW = (ROOT / '.github/workflows/checks.yml').read_text()
WARM = (ROOT / '.github/workflows/cache-warm.yml').read_text()
LINUX_ARM = (ROOT / '.github/workflows/linux-arm.yml').read_text()
_spec = importlib.util.spec_from_file_location('ci_gate', ROOT / 'scripts/ci-gate.py')
GATE = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(GATE)
WINDOWS_SUITE = (ROOT / '.github/workflows/windows-suite.yml').read_text()
_suite_spec = importlib.util.spec_from_file_location('ci_windows_suite', ROOT / 'scripts/ci-windows-suite.py')
SUITE = importlib.util.module_from_spec(_suite_spec)
_suite_spec.loader.exec_module(SUITE)
SCOPE = "steps.scope.outputs.scope != 'docs'"

JOB_FLAGS = {
    'bb-plugin': 'run_bb_plugin',
    'windows-acl': 'run_windows_dock',
    'windows-tasks': 'run_windows',
    'windows-runs': 'run_windows',
    'windows-processes': 'run_windows',
    'race': 'run_race',
    'checks': 'run_checks',
    'rollback-release': 'run_checks',
}


def validate_admission_native_selection(text):
    job = re.search(r'^  windows-processes:\n(.*?)(?=^  [a-z][a-z-]*:|\Z)', text, re.M | re.S)
    assert job, 'missing native admission job'
    selected = [s for s in re.split(r'^      - ', job[1], flags=re.M)[1:]
                if './internal/lock/admission' in s]
    assert len(selected) == 1, 'missing or duplicate full admission package step'
    step = selected[0]
    assert re.search(r"^        if: steps.scope.outputs.scope != 'docs'$", step, re.M)
    assert re.search(r'^        run: python scripts/ci-go-test-ran\.py go test -race -v \./internal/lock/admission -count=1$', step, re.M), 'admission requires unfiltered full native execution with failure propagation'
    assert not re.search(r'^        continue-on-error: true', step, re.M), 'admission failure cannot be optional'


TAKEOVER = (
    'TestScenarioIncidentTakeover', 'TestScenarioIncidentNoFallback', 'TestScenarioIncidentWakePolicy',
    'TestScenarioArmedIncidentReplacesBlockedLanes', 'TestScenarioArmedIncidentOldLimitResets',
    'TestScenarioTransferWithMixedChildren',
)
LIFECYCLE = ('TestScenarioFirstLoop', 'TestScenarioSchedulerStops', 'TestScenarioStopLanesNow')
WINDOWS_SCENARIOS = {
    '^(' + '|'.join(LIFECYCLE) + ')$': LIFECYCLE,
    '^(' + '|'.join(TAKEOVER) + ')$': TAKEOVER,
    '^TestFaultStopDamagedControl$': [
        'TestFaultStopDamagedControl/' + case for case in ('empty', 'truncated', 'garbage_Q', 'garbage_Z', 'timestamp')],
    '^TestFaultDamagedRecord$/^control[.]json$/^(empty|truncated|garbage)$': [
        'TestFaultDamagedRecord/control.json/' + case for case in ('empty', 'truncated', 'garbage')],
}


WINDOWS_STUDIO_CLI = (
    'TestStudioCLIHelpDocumentsStudioAndRemote', 'TestStudioCLIRemoteUntouched',
    'TestStudioCLIRefusesClassicAndBadPositional', 'TestStudioCLIDelegatesOfflineList',
    'TestStudioCLIWindowsUnsupported', 'TestStudioCLIClassicGuidance',
)


WINDOWS_STUDIO_PROGRAM = (
    'TestStudioProgramOnWindows', 'TestStudioTerminalServesReadOnlyUntilCancelled',
    'TestStudioTerminalStopsWhenUnused', 'TestStudioTerminalRefusesWhatWindowsLacks',
)


WINDOWS_STUDIO_OPEN_AND_ASK = (
    'TestStudioProgramOpensAndAsksOnWindows',
    'TestStudioTerminalWindowsSeesAnAgentThatHidItsMarker',
    'TestStudioTerminalWindowsFindsTheDefaultHandler',
    'TestStudioAskWindowsProgramAndEnvironment',
    'TestStudioTerminalOpensTheBrowserWithoutShowingTheAddress',
    'TestStudioTerminalStartsNoBrowserAndNoAskForAnAgent',
    'TestStudioTerminalFallsBackToTheAddress',
)


WINDOWS_ASK_TURNS = (
    'TestWhatAProgramStartedEndsWithIt',
    'TestAProgramEndsWhenItsOwnerIsKilled',
    'TestAProgramThatDoesNotStartLeavesNothing',
    'TestAFolderInASharedPlaceIsForItsOwner',
    'TestAProgramOthersCanChangeIsSeen',
    'TestAskNpmProgramAnswersWithEveryRestriction',
    'TestAskNpmProgramIsStoppedWithEverythingItStarted',
    'TestTwoStudiosAnswerOneQuestionAtATime',
    'TestTwoStudiosShareTheDailyCap',
    'TestReadOnlyStudioGetsNoProposal',
)


WINDOWS_SAVED_HOLDS = (
    'TestAStopHoldsTheLoopAndItsCopyButNotARegisteredOneUntilAResume',
    'TestAMovedFolderKeepsItsIdentityAndACopyHasItsOwn',
)


WINDOWS_COMMAND_NAMES = (
    'TestShellAndPackageWrappersAreRefusedWithAnyWindowsExtension', 'TestParseRejectsInvalidManifests',
)
WINDOWS_GUARDED_SLICES = (
    (WINDOWS_STUDIO_OPEN_AND_ASK, './cmd/looptender', 'Windows Studio browser and Ask'),
    (WINDOWS_ASK_TURNS, './internal/proctree ./internal/owneronly ./internal/ask', 'Windows Ask turn'),
    (WINDOWS_SAVED_HOLDS, './cmd/looptender', 'Windows saved hold'),
    (WINDOWS_COMMAND_NAMES, './internal/acpregistry', 'Windows command name'),
)


WINDOWS_CLAIM_AND_CORTEX = (
    'TestAClaimEndsWithItsProcess', 'TestALeftoverHolderFileIsNotBelieved',
    'TestWindowsProcessLiveness', 'TestWindowsUnknownClaimIsBelieved',
    'TestCortexRegistryLockingAndConcurrency', 'TestCortexRegistryOpensWhileBeingReplaced',
    'TestCortexRegistryReaderDoesNotBlockReplacement',
)


WINDOWS_SESSIONPIPE_READER = (
    'TestObserveTierZeroLifecycle', 'TestObserveReplacedFileIsReadAgain', 'TestObserveRotatedFileWithTheSameStart',
    'TestAttentionSurvivesSessionStart', 'TestContinuityBindingEncodingAndReuse',
    'TestWakeIsDeliveredThroughAskAndTheAnswerIsNeverRead',
)
WINDOWS_SESSIONPIPE_READER_STEP = (
    "name: Verify the Sessionpipe reader on its own fixture files on Windows\n"
    "        if: steps.scope.outputs.scope != 'docs'\n"
    "        run: python scripts/ci-go-test-ran.py go test -race -v ./internal/adapter/sessionpipe -count=1\n"
)


def validate_windows_sessionpipe_reader(steps):
    assert steps.count(WINDOWS_SESSIONPIPE_READER_STEP) == 1, 'missing or changed Windows Sessionpipe reader step'


def pass_guard(names):
    return '        env:\n          CI_GO_EXPECT_PASS: |\n' + ''.join(f'            {name}\n' for name in names)


def validate_windows_scenarios(steps):
    for selector, names in WINDOWS_SCENARIOS.items():
        command = f"        run: python scripts/ci-go-test-ran.py go test -v ./internal/scenario -run '{selector}' -count=1 -timeout=8m"
        selected = [step for step in steps if command in step.splitlines()]
        assert len(selected) == 1, f'missing or duplicate Windows scenario selection: {selector}'
        guard = pass_guard(names)
        assert guard + command in selected[0], f'missing Windows scenario guard: {selector}'


def validate_cursor_supervisor_selection(text):
    command = "python scripts/ci-go-test-ran.py go test -race -v ./internal/supervise -run '^TestCursor' -count=1"
    assert command in text, 'native Cursor selection must include cleanup/accounting and Stop recovery'


LINUX_CLOCK_COMMAND = "python3 scripts/ci-go-test-ran.py go test -race -v ./internal/servicebudget -run '^TestLinuxNativeClock' -count=1 -timeout=60s"
LINUX_CLOCK_CONDITION = "runner.os == 'Linux' && steps.scope.outputs.scope != 'docs' && needs.plan.outputs.scope != 'docs' && needs.plan.outputs.scope != 'dockui' && needs.plan.outputs.scope != 'macos-only'"


def validate_linux_clock_qualification(text):
    job = re.search(r'^  checks:\n(.*?)(?=^  [a-z][a-z-]*:|\Z)', text, re.M | re.S)
    assert job, 'missing Other checks job'
    steps = [s for s in re.split(r'^      - ', job[1], flags=re.M)[1:]
             if s.startswith('name: Qualify native Linux service budget clock\n')]
    assert len(steps) == 1, 'missing or duplicate native Linux clock qualification'
    step = steps[0]
    assert '        if: ' + LINUX_CLOCK_CONDITION + '\n' in step, 'native Linux clock scope changed'
    assert '          LOOPTENDER_TEST_LINUX_CLOCK_REQUIRED: "1"\n' in step, 'native Linux positive qualification must be required'
    assert '        run: ' + LINUX_CLOCK_COMMAND + '\n' in step, 'native Linux clock execution must be explicit and uncached'
    assert not re.search(r'^        continue-on-error:', step, re.M), 'native Linux qualification cannot be optional'


GO_CACHE_RESTORE = """        uses: actions/cache/restore@55cc8345863c7cc4c66a329aec7e433d2d1c52a9 # v6.1.0
        with:
          path: |
            ~/.cache/go-build
            ~/AppData/Local/go-build
            ~/go/pkg/mod
          key: go-${{ runner.os }}-1.27.5-${{ hashFiles('go.sum') }}
          restore-keys: |
            go-${{ runner.os }}-1.27.5-${{ hashFiles('go.sum') }}-
            go-${{ runner.os }}-1.27.5-
"""
GO_CACHE_SAVE_KEY = "          key: go-${{ runner.os }}-1.27.5-${{ hashFiles('go.sum') }}-${{ github.run_id }}\n"


def go_pins():
    pins = [('go.mod', version) for version in re.findall(r'^go (\S+)$', (ROOT / 'go.mod').read_text(), re.M)]
    for path in sorted((ROOT / '.github/workflows').glob('*.yml')):
        text = path.read_text()
        pins += [(path.name, version) for version in re.findall(r'^\s+go-version: "?([^"\s]+)"?$', text, re.M)]
        pins += [(path.name, version) for version in re.findall(r'go-\$\{\{ runner\.os \}\}-([0-9.]+)-', text)]
    containerfile = (ROOT / 'packaging/container/Containerfile').read_text()
    return pins + [('Containerfile', version) for version in re.findall(r'golang:([0-9.]+)-', containerfile)]


def validate_go_pins(pins):
    assert {'go.mod', 'checks.yml', 'release.yml', 'Containerfile'} <= {place for place, _ in pins}, 'missing a Go pin'
    assert len({version for _, version in pins}) == 1, f'Go pins differ: {sorted(set(pins))}'


def job_steps(body):
    return re.split(r'^      - ', body, flags=re.M)[1:]


def validate_go_caches(text):
    jobs = re.findall(r'^  ([a-z][a-z-]*):\n(.*?)(?=^  [a-z][a-z-]*:|\Z)',
                      text.split('\njobs:\n', 1)[1], re.M | re.S)
    checks_setup = []
    for name, body in jobs:
        steps = job_steps(body)
        for index, step in enumerate(steps):
            if not step.startswith('uses: actions/setup-go@'):
                continue
            assert re.findall(r'^          cache: (.*)$', step, re.M) == ['false'], f'{name} setup-go must not save its own Go cache'
            restore = steps[index + 1] if index + 1 < len(steps) else ''
            assert restore.startswith('name: Restore the Go caches saved on main\n'), f'{name} must restore the Go caches after setup-go'
            assert restore.endswith(GO_CACHE_RESTORE) or restore.endswith(GO_CACHE_RESTORE + '\n'), f'{name} Go cache restore must match the saved paths and keys'
            setup_if = ''.join(re.findall(r'^        if: .*\n', step, re.M))
            download = steps[index + 2] if index + 2 < len(steps) else ''
            assert download.rstrip('\n') == f'name: Download the Go modules, retrying a broken download\n{setup_if}        shell: bash\n        working-directory: .\n        run: bash scripts/ci-go-mod-download.sh', f'{name} must download the Go modules with retries after restoring the caches'
            if name == 'checks':
                checks_setup.append((step, restore))
        assert not any('uses: actions/cache/save@' in s and 'go-build' in s for s in steps), f'{name} must not save the Go caches'
    assert len(checks_setup) == 1, 'Other checks requires one setup-go step'
    step, restore = checks_setup[0]
    assert step.splitlines()[0] == 'uses: actions/setup-go@b7ad1dad31e06c5925ef5d2fc7ad053ef454303e # v7.0.0', 'Other checks setup-go pin changed'
    assert re.search(r'^          go-version: "1\.27\.5"$', step, re.M), 'Other checks Go version changed'
    assert "        if: steps.scope.outputs.scope != 'docs' || matrix.os == 'ubuntu-24.04'\n" in step, 'Other checks setup condition changed'
    assert "        if: runner.os != 'macOS' && (" in restore, 'Other checks must not restore the Go caches on macOS'


def validate_cache_warm(warm, checks):
    trigger = warm.split('\npermissions:', 1)[0]
    assert 'schedule:' in trigger and 'workflow_dispatch:' in trigger, 'cache warming runs on a schedule and on request'
    assert not re.search(r'^  (push|pull_request|pull_request_target|merge_group|workflow_run|workflow_call|repository_dispatch):', trigger, re.M), 'cache warming must not run on code events'
    assert re.fullmatch(r'\n  schedule:\n    - cron: "[^"]+"\n  workflow_dispatch:\n', trigger.split('\non:', 1)[1]), 'cache warming runs only on a schedule and on request'
    workflow_permissions = warm.split('\npermissions:\n', 1)[1].split('\n\n', 1)[0]
    assert workflow_permissions == '  contents: read', 'cache warming grants only contents: read by default'
    jobs = dict(workflow_jobs(warm))
    writers = [name for name, body in jobs.items() if re.search(r'^      actions: write$', body, re.M)]
    assert writers == ['go'], 'only the Go warming job may write actions'
    go_permissions = re.search(r'^    permissions:\n((?:      .*\n)+)', jobs['go'], re.M)
    assert go_permissions and go_permissions[1] == '      contents: read\n      actions: write\n', 'the Go warming job needs only actions: write'
    steps = job_steps(dict(workflow_jobs(warm))['go'])
    restores = [s for s in steps if s.startswith('name: Restore the Go caches saved on main\n')]
    assert len(restores) == 1 and restores[0].endswith(GO_CACHE_RESTORE), 'cache warming must restore what checks restore'
    restore_at = [i for i, s in enumerate(steps) if s.startswith('name: Restore the Go caches saved on main\n')]
    assert restore_at and steps[restore_at[0] + 1] == 'name: Download the Go modules, retrying a broken download\n        shell: bash\n        working-directory: .\n        run: bash scripts/ci-go-mod-download.sh\n', 'cache warming must download the Go modules with retries right after restoring them'
    saves = [s for s in steps if 'uses: actions/cache/save@' in s]
    assert len(saves) == 1, 'cache warming saves once'
    swift = job_steps(dict(workflow_jobs(warm))['swift'])
    swift_key = re.search(r"^          key: (\$\{\{ runner.os \}\}-swift-.*)$", checks, re.M)
    assert swift_key and any('          key: ' + swift_key[1] + '\n' in s for s in swift if 'id: swift-cache' in s), 'cache warming must build the Swift cache checks restore'
    swift_saves = [s for s in swift if 'uses: actions/cache/save@' in s]
    assert len(swift_saves) == 1 and re.search(r'^        continue-on-error: true$', swift_saves[0], re.M), 'a cache save cannot fail cache warming'
    save = saves[0]
    assert GO_CACHE_SAVE_KEY in save, 'cache warming must save under the key checks restore'
    assert GO_CACHE_RESTORE.split('          key:')[0].split('        with:\n')[1] in save, 'cache warming must save the paths checks restore'
    assert re.search(r'^        continue-on-error: true$', save, re.M), 'a cache save cannot fail cache warming'
    minutes = re.search(r'^        timeout-minutes: (\d+)$', save, re.M)
    assert minutes and int(minutes[1]) <= 10, 'the Go cache save needs its own step limit'
    assert GO_CACHE_RESTORE in checks, 'checks must restore what cache warming saves'
    downloads = jobs['downloads']
    for name, setting in (('npm', r'^          (?:node-version|cache-dependency-path): .*$'),
                          ('previous release', r'^          (?:path: .*/rollback-archive|key: rollback-release-.*)$')):
        wanted = set(re.findall(setting, checks, re.M))
        assert len(wanted) == 2 and wanted == set(re.findall(setting, downloads, re.M)), f'cache warming must save the {name} cache checks restore'
    assert '          cache: npm\n' in downloads and '        run: npm ci --no-audit --no-fund\n' in downloads, 'cache warming must fill the npm cache'
    archive = [s.split('\n', 1)[0] for s in job_steps(downloads)][-4:]
    assert archive == ['name: Read the pinned previous release', 'name: Restore the checked previous release archive',
                       'name: Download the previous release if needed, and check it against the pinned checksum',
                       'name: Save the checked previous release archive'], 'cache warming must check the previous release before saving it'
    assert "        if: steps.archive-cache.outputs.cache-hit != 'true'\n" in downloads, 'cache warming saves the previous release only when it is missing'


def validate_linux_arm(text):
    trigger = text.split('\npermissions:', 1)[0].split('\non:', 1)[1]
    assert re.fullmatch(r'\n  schedule:\n    - cron: "\d+ \d+ \* \* \d"\n  workflow_dispatch:\n', trigger), 'the Linux ARM run is weekly and by hand only'
    assert re.findall(r'^    runs-on: (.*)$', text, re.M) == ['ubuntu-24.04-arm'] * 2, 'the Linux ARM run uses only the free hosted ARM runner'
    assert 'actions/cache' not in text and re.findall(r'^          cache: (.*)$', text, re.M) == ['false'] * 2, 'the Linux ARM run must not use the Go caches of the pull request checks'
    assert 'write' not in re.findall(r'^ +[a-z-]+: (read|write)$', text, re.M), 'the Linux ARM run grants no write permission'
    assert 'continue-on-error' not in text, 'a Linux ARM failure cannot be optional'
    assert '        suite: [command, packages, scenario]\n' in text and '      fail-fast: false\n' in text, 'the Linux ARM run must keep every share of the tests'
    assert text.count('test "$(uname -m)" = aarch64\n') == 2 and 'GOARCH=arm64$' in text, 'the Linux ARM run must prove it is native'
    for command in (
            'cat "$RUNNER_TEMP"/{command,scenario,packages}.txt | sort | diff - <(sort "$RUNNER_TEMP/all.txt")\n',
            'xargs python3 scripts/ci-go-test-ran.py go test -v -count=1 -timeout=30m < "$RUNNER_TEMP/$SUITE.txt" | tee',
            'python3 scripts/smoke-release.py "${{ steps.archives.outputs.binary }}"\n',
            'python3 -B scripts/smoke-memory-package.py "${{ steps.archives.outputs.binary }}" --archives dist\n',
            'python3 -u scripts/smoke-recovery.py "${{ steps.archives.outputs.binary }}" --include-cursor\n'):
        assert text.count(command) == 1, f'the Linux ARM run must keep: {command.strip()}'
    piped = [step for step in job_steps(text) if '| tee' in step]
    assert piped and all('        shell: bash\n' in step for step in piped), 'a piped step needs bash so a failure is not lost'


def validate_windows_suite(text):
    trigger = text.split('\npermissions:', 1)[0].split('\non:', 1)[1]
    cron = re.fullmatch(r'\n  schedule:\n    - cron: "\d+ (\d+) \* \* ([0-6])"\n  workflow_dispatch:\n', trigger)
    assert cron, 'the full Windows run is weekly and by hand only'
    assert cron[2] in '06' or not 15 <= int(cron[1]) < 21, 'the full Windows run avoids 15 to 21 UTC on weekdays'
    assert re.findall(r'^    runs-on: (.*)$', text, re.M) == ['windows-2022'], 'the full Windows run uses only the free hosted runner'
    assert '\npermissions: {}\n' in text and 'write' not in text, 'the full Windows run grants no write permission'
    assert 'continue-on-error' not in text, 'a full Windows failure cannot be optional'
    assert 'actions/cache/save' not in text and 'actions/cache@' not in text, 'the full Windows run saves no cache'
    matrix = re.findall(r'^        suite: \[(.*)\]$', text, re.M)
    assert matrix == [', '.join(SUITE.SUITES)] and not re.search(r'^ +(include|exclude):', text, re.M), 'the full Windows run must have one job for every share'
    assert '      fail-fast: false\n' in text, 'one failed share must not stop the others'
    steps = job_steps(text)
    lf = [i for i, step in enumerate(steps) if 'run: git config --global core.autocrlf false\n' in step]
    checkout = [i for i, step in enumerate(steps) if 'uses: actions/checkout@' in step]
    assert len(lf) == len(checkout) == 1 and lf[0] < checkout[0], 'the full Windows run needs an LF checkout'
    assert not re.search(r'uses: \S+@(?![0-9a-f]{40} # v)', text), 'every action must be pinned to a commit'
    runs = [step for step in steps if 'ci-windows-suite.py' in step]
    assert len(runs) == 1 and re.search(r'^        run: python -u scripts/ci-windows-suite\.py \$\{\{ matrix\.suite \}\}$', runs[0], re.M), 'each job must run its share and pass on a failure'
    assert not re.search(r'^        if:', runs[0], re.M), 'each job must always run its share'


def validate_continue_on_error(text):
    for name, body in workflow_jobs(text):
        for step in job_steps(body):
            if re.search(r'^        continue-on-error:', step, re.M):
                assert 'uses: actions/cache/save@' in step, f'{name}: only a cache save step may continue on error'


SWIFT_SAVE_CONDITION = "runner.os == 'macOS' && github.event_name != 'merge_group' && steps.swift-cache.outcome == 'success' && steps.swift-cache.outputs.cache-hit != 'true'"


def workflow_jobs(text):
    return re.findall(r'^  ([a-z][a-z-]*):\n(.*?)(?=^  [a-z][a-z-]*:|\Z)',
                      text.split('\njobs:\n', 1)[1], re.M | re.S)


def validate_time_limit_notes(text):
    for name, body in workflow_jobs(text):
        notes = re.findall(r'^          LIMIT_MINUTES: "(\d+)"$', body, re.M)
        if not notes:
            continue
        limit = re.findall(r'^    timeout-minutes: (\d+)$', body, re.M)
        assert len(limit) == 1 and notes == limit, f'{name} timeout note must name the job limit'


def validate_swift_cache_save(text):
    assert not re.search(r'uses: actions/cache@', text), 'cache saving must be its own bounded step'
    checks = dict(workflow_jobs(text))['checks']
    steps = re.split(r'^      - ', checks, flags=re.M)[1:]
    restores = [s for s in steps if 'uses: actions/cache/restore@' in s and 'id: swift-cache' in s]
    saves = [s for s in steps if 'uses: actions/cache/save@' in s]
    assert len(restores) == 1 and len(saves) == 1, 'Swift cache requires one restore and one save'
    save = saves[0]
    assert '        if: ' + SWIFT_SAVE_CONDITION + '\n' in save, 'Swift cache save must skip the merge queue and a hit'
    assert re.search(r'^        continue-on-error: true$', save, re.M), 'Swift cache save cannot fail the job'
    minutes = re.search(r'^        timeout-minutes: (\d+)$', save, re.M)
    assert minutes and int(minutes[1]) <= 5, 'Swift cache save needs a short step limit'
    assert re.search(r'^          key: \$\{\{ steps\.swift-cache\.outputs\.cache-primary-key \}\}$', save, re.M), 'Swift cache save must use the restored key'
    assert steps.index(save) > max(i for i, s in enumerate(steps) if 'swift test --package-path integrations/macos' in s), 'Swift cache save must follow the Swift tests'


LATER_TRIES = (('checks', 'checks-second', 'second'), ('checks-second', 'checks-third', 'third'))
PREVIEW = "${{ inputs.base && 'Scope preview - ' || '' }}"
GATE_NAME = '''    name: "${{ inputs.base && 'Scope preview - ' || needs.plan.outputs.light == 'true' && 'Draft light run - ' || '' }}Build and test (${{ matrix.os }})"\n'''
READ_ONLY = '    permissions:\n      contents: read\n      actions: read\n'


def validate_later_tries(text):
    jobs = dict(workflow_jobs(text))
    assert '\n    steps: &other-checks-steps\n' in jobs['checks'], 'later tries must share the steps of the first'
    limit = re.search(r'^    timeout-minutes: \d+$', jobs['checks'], re.M)[0]
    names = {'checks': 'Other checks (macos-26)'}
    for tried, again, word in LATER_TRIES:
        body = jobs[again]
        names[again] = f'Other checks (macos-26, {word} try)'
        assert f'    name: "{PREVIEW}Other checks (${{{{ matrix.os }}}}, {word} try)"\n' in body, f'{again} must say which try it is'
        assert f'    needs: [plan, {tried}]\n' in body, f'{again} must follow {tried}'
        assert f"    if: ${{{{ !cancelled() && needs.{tried}.result == 'abandoned' }}}}\n" in body, f'{again} must run only when GitHub abandoned {tried}'
        assert '        os: [macos-26]\n' in body, f'{again} must use the same image'
        assert limit in body.splitlines(), f'{again} must have the time limit of the first'
        assert re.search(r'^    steps: \*other-checks-steps$', body, re.M), f'{again} must run every step of the first'
        assert READ_ONLY in body and ': write' not in body, f'{again} must only read'
        assert 'continue-on-error' not in body, f'{again} cannot be optional'
    assert GATE.TRIES == names and list(GATE.TRIES) == list(names), 'the gate must know the same tries, in order'
    gate = jobs['go']
    assert READ_ONLY in gate and ': write' not in gate, 'the gate must read the job list and write nothing'
    assert f'          NAME_PREFIX: {PREVIEW}\n' in gate and '          GH_TOKEN: ${{ github.token }}\n' in gate, 'the gate must be able to ask about each try'


def validate(text):
    validate_later_tries(text)
    validate_go_caches(text)
    validate_continue_on_error(text)
    validate_time_limit_notes(text)
    validate_swift_cache_save(text)
    validate_linux_clock_qualification(text)
    validate_admission_native_selection(text)
    validate_cursor_supervisor_selection(text)
    for job in ('windows-acl', 'windows-tasks', 'windows-runs', 'windows-processes'):
        match = re.search(r'^  ' + job + r':\n(.*?)(?=^  [a-z][a-z-]*:|\Z)', text, re.M | re.S)
        assert match, f'missing {job}'
        steps = re.split(r'^      - ', match[1], flags=re.M)[1:]
        if job == 'windows-acl':
            selector = '^(' + '|'.join(WINDOWS_STUDIO_CLI) + ')$'
            command = f"        run: python scripts/ci-go-test-ran.py go test -v ./cmd/looptender -run '{selector}' -count=1"
            selected = [step for step in steps if command in step.splitlines()]
            assert len(selected) == 1, 'missing or duplicate Windows Studio CLI selection'
            assert pass_guard(WINDOWS_STUDIO_CLI) + command in selected[0], 'missing Windows Studio CLI guard'
            selector = '^(' + '|'.join(WINDOWS_STUDIO_PROGRAM) + ')$'
            command = f"        run: python scripts/ci-go-test-ran.py go test -v ./cmd/looptender -run '{selector}' -count=1"
            selected = [step for step in steps if command in step.splitlines()]
            assert len(selected) == 1, 'missing or duplicate Windows Studio program selection'
            assert pass_guard(WINDOWS_STUDIO_PROGRAM) + command in selected[0], 'missing Windows Studio program guard'
            for names, packages, label in WINDOWS_GUARDED_SLICES:
                selector = '^(' + '|'.join(names) + ')$'
                command = f"        run: python scripts/ci-go-test-ran.py go test -v {packages} -run '{selector}' -count=1"
                selected = [step for step in steps if command in step.splitlines()]
                assert len(selected) == 1, f'missing or duplicate {label} selection'
                assert pass_guard(names) + command in selected[0], f'missing {label} guard'
            selector = '^(' + '|'.join(WINDOWS_CLAIM_AND_CORTEX) + ')$'
            command = f"        run: python scripts/ci-go-test-ran.py go test -v ./internal/session ./cmd/looptender -run '{selector}' -count=1"
            selected = [step for step in steps if command in step.splitlines()]
            assert len(selected) == 1, 'missing or duplicate Windows claim and cortex init selection'
            assert pass_guard(WINDOWS_CLAIM_AND_CORTEX) + command in selected[0], 'missing Windows claim and cortex init guard'
        if job == 'windows-runs':
            validate_windows_sessionpipe_reader(steps)
        if job == 'windows-processes':
            validate_windows_scenarios(steps)
        native = [step for step in steps if re.search(r'go (test|vet) ', step)]
        assert native, f'no native steps in {job}'
        for step in native:
            condition = re.search(r'^        if: (.+)$', step, re.M)
            assert condition and condition[1] in (SCOPE, f'always() && ({SCOPE})'), step
    steps = re.split(r'^      - ', text, flags=re.M)[1:]
    for prefix, command in (('name: Run one disjoint partition of the command package, and a share of the other packages, under the race detector\n',
                             r'python3 -u scripts/ci-race.py command \$\{\{ matrix.part \}\}'),):
        race = [s for s in steps if s.startswith(prefix)]
        assert len(race) == 1, f'missing or duplicate native race step: {prefix}'
        assert re.search(r'^        run: ' + command + r'$', race[0], re.M), 'native runner failure must propagate'
        assert f"if: {SCOPE} || matrix.os == 'ubuntu-24.04'" in race[0]
    mac_race = [s for s in steps if s.startswith('name: Run macOS-specific Go packages and OS/service tests under the race detector\n')]
    assert len(mac_race) == 1, 'missing or duplicate macOS targeted race step'
    assert re.search(r'^        run: python3 -u scripts/ci-macos-race\.py$', mac_race[0], re.M)
    gate = re.search(r'^  go:\n(.*?)(?=^  [a-z][a-z-]*:|\Z)', text, re.M | re.S)
    assert gate and 'if: ${{ !cancelled() }}' in gate[1], 'the required name must gate on every job'
    assert 'fail-fast: false' in gate[1], 'a failing gate must not cancel the other'
    assert 'Build and test (${{ matrix.os }})' in gate[1], 'branch protection requires this name'
    assert GATE_NAME in gate[1], 'a light run must report its gates under another name than the required ones'
    assert '      light: ${{ steps.plan.outputs.light }}\n' in text, 'the gate names need the plan to say whether the run is light'
    systems = re.search(r'^        os: \[([^\]]+)\]$', gate[1], re.M)
    assert systems and GATE.GATES == tuple(f'Build and test ({system})' for system in systems[1].split(', ')), 'ci-gate.py GATES must be the names of the gate jobs'
    assert f'    name: {GATE.PLAN}\n' in dict(workflow_jobs(text))['plan'], 'ci-gate.py PLAN must be the name of the plan job'
    assert not re.search(r'^        run: go test -race ./cmd/looptender -run', text, re.M), 'unwrapped go test -race -run is not allowed'
    jobs = set(re.findall(r'^  ([a-z][a-z-]*):\n', text.split('\njobs:\n', 1)[1], re.M)) - {'go'}
    needs = re.search(r'^    needs: \[([a-z, -]+)\]$', gate[1], re.M)
    assert needs and set(n.strip() for n in needs[1].split(',')) == jobs, f'the gate must need exactly {sorted(jobs)}'
    assert re.search(r'^        run: python3 scripts/ci-gate\.py$', gate[1], re.M), 'the gate must use the tested decision script'
    assert 'NEEDS: ${{ toJSON(needs) }}' in gate[1], 'the gate must read every needed job result'
    body = text.split('\njobs:\n', 1)[1]
    for job in sorted(jobs - {'plan'} - {again for _, again, _ in LATER_TRIES}):
        part = re.search(r'^  ' + job + r':\n(.*?)(?=^  [a-z][a-z-]*:|\Z)', body, re.M | re.S)[1]
        flag = JOB_FLAGS[job]
        want_if = f"if: needs.plan.outputs.duplicate != 'true' && needs.plan.outputs.{flag} != 'false'"
        assert re.search(r'^    needs: plan$', part, re.M) and want_if in part, f'{job} must follow the plan ({want_if})'
        in_if = re.search(r"^    if: .*needs\.plan\.outputs\.(run_\w+) != 'false'", part, re.M)
        assert in_if and GATE.JOB_PLAN_FLAGS.get(job) == in_if[1], f'ci-gate.py JOB_PLAN_FLAGS must map {job} to its if flag'
    for job, output in (('race', 'os'), ('checks', 'checks_os')):
        part = re.search(r'^  ' + job + r':\n(.*?)(?=^  [a-z][a-z-]*:|\Z)', body, re.M | re.S)[1]
        assert 'fail-fast: false' in part, f'a failing {job} leg must not cancel the others'
        assert 'os: ${{ fromJSON(needs.plan.outputs.' + output + ') }}' in part, f'{job} must take its operating systems from the plan'
    assert 'types: [opened, synchronize, reopened, ready_for_review]' in text, 'macOS must run when a draft is marked ready'
    for step in steps:
        for line in step.splitlines():
            if re.search(r'\bgo test\b.* -run ', line) and 'go test' in line:
                assert re.search(r'python3? scripts/ci-go-test-ran\.py go test', line), f'pinned go test must go through the wrapper: {line.strip()}'
    checks = re.search(r'^  checks:\n(.*?)(?=^  [a-z][a-z-]*:|\Z)', text, re.M | re.S)[1]
    for name in ('ci-continuity-test.py', 'ci-continuity.py'):
        selected = [s for s in re.split(r'^      - ', checks, flags=re.M)[1:] if name in s]
        assert len(selected) == 1, f'missing or duplicate standalone runner: {name}'
        assert re.search(r"^        if: runner.os == 'Linux'$", selected[0], re.M), 'standalone coverage must run directly on Linux, independent of plugin/scope selection'
        assert re.search(r'^        run: python3 -B scripts/' + re.escape(name) + r'$', selected[0], re.M), 'standalone test failure must propagate'
    for script in ('ci-scope-test.sh', 'check-contributions-test.sh', 'ci-timeout-note-test.sh',
                   'ci-workflow-test.py', 'ci-plan-test.py', 'ci-continuity-test.py', 'ci-continuity.py', 'ci-go-test-ran-test.py',
                   'ci-windows-inventory.py', 'ci-macos-race.py'):
        assert text.index(script) < text.index('run: go vet ./...'), f'{script} must fail before expensive checks'


class WorkflowTests(unittest.TestCase):
    def test_linux_clock_qualification_and_mutations(self):
        validate_linux_clock_qualification(WORKFLOW)
        start = WORKFLOW.index('      - name: Qualify native Linux service budget clock\n')
        end = WORKFLOW.index('      - ', start + 8)
        step = WORKFLOW[start:end]
        for name, changed_step in (
                ('omitted', ''),
                ('cached', step.replace('-count=1 -timeout=60s', '-timeout=60s', 1)),
                ('optional', step.replace('          LOOPTENDER_TEST_LINUX_CLOCK_REQUIRED: "1"', '          LOOPTENDER_TEST_LINUX_CLOCK_REQUIRED: "0"', 1)),
                ('wrong-platform', step.replace('        if: ' + LINUX_CLOCK_CONDITION, "        if: runner.os == 'macOS'", 1))):
            with self.subTest(name=name):
                with self.assertRaises(AssertionError):
                    validate_linux_clock_qualification(WORKFLOW[:start] + changed_step + WORKFLOW[end:])

    def test_go_caches_restore_only_and_mutations(self):
        validate_go_caches(WORKFLOW)
        restore_key = "          key: go-${{ runner.os }}-1.27.5-${{ hashFiles('go.sum') }}\n"
        macos_guard = "        if: runner.os != 'macOS' && (steps.scope.outputs.scope != 'docs' || matrix.os == 'ubuntu-24.04')\n        uses: actions/cache/restore@"
        mutations = (
            ('setup-go-saves', WORKFLOW.replace('          cache: false\n', '          cache: true\n', 1), 'must not save its own Go cache'),
            ('no-download', WORKFLOW.replace('        run: bash scripts/ci-go-mod-download.sh\n', '        run: go mod download\n', 1), 'must download the Go modules with retries'),
            ('no-restore', WORKFLOW.replace('      - name: Restore the Go caches saved on main\n', '      - name: Restore nothing\n', 1), 'must restore the Go caches'),
            ('other-key', WORKFLOW.replace(restore_key, restore_key.replace('go-', 'gomod-'), 1), 'must match the saved paths and keys'),
            ('macos', WORKFLOW[::-1].replace(macos_guard[::-1], "        if: steps.scope.outputs.scope != 'docs' || matrix.os == 'ubuntu-24.04'\n        uses: actions/cache/restore@"[::-1], 1)[::-1], 'must not restore the Go caches on macOS'),
        )
        for name, changed, reason in mutations:
            with self.subTest(mutation=name), self.assertRaisesRegex(AssertionError, reason):
                validate_go_caches(changed)

    def test_every_go_pin_matches_go_mod(self):
        pins = go_pins()
        validate_go_pins(pins)
        self.assertGreaterEqual(len(pins), 13)
        for index, (place, version) in enumerate(pins):
            changed = pins[:index] + [(place, '1.0.0')] + pins[index + 1:]
            with self.subTest(place=place, index=index), self.assertRaisesRegex(AssertionError, 'Go pins differ'):
                validate_go_pins(changed)

    def test_cache_warm_saves_what_checks_restore(self):
        validate_cache_warm(WARM, WORKFLOW)
        save_key = "${{ github.run_id }}"
        for name, changed, reason in (
                ('download-moved', WARM.replace('      - name: Download the Go modules, retrying a broken download\n', '      - name: Download nothing\n', 1), 'download the Go modules with retries right after'),
                ('push', WARM.replace('  workflow_dispatch:\n', '  workflow_dispatch:\n  push:\n', 1), 'must not run on code events'),
                ('pull_request_target', WARM.replace('  workflow_dispatch:\n', '  workflow_dispatch:\n  pull_request_target:\n', 1), 'must not run on code events'),
                ('workflow_run', WARM.replace('  workflow_dispatch:\n', '  workflow_dispatch:\n  workflow_run:\n    workflows: [Checks]\n', 1), 'must not run on code events'),
                ('other-event', WARM.replace('  workflow_dispatch:\n', '  workflow_dispatch:\n  issue_comment:\n', 1), 'only on a schedule and on request'),
                ('workflow-write', WARM.replace('permissions:\n  contents: read\n', 'permissions:\n  contents: read\n  actions: write\n', 1), 'only contents: read by default'),
                ('swift-write', WARM.replace('    runs-on: macos-26\n    permissions:\n      contents: read\n', '    runs-on: macos-26\n    permissions:\n      contents: read\n      actions: write\n', 1), 'only the Go warming job may write actions'),
                ('go-extra', WARM.replace('      actions: write\n', '      actions: write\n      pull-requests: write\n', 1), 'needs only actions: write'),
                ('key', WARM.replace(save_key, '${{ github.sha }}', 1), 'save under the key checks restore'),
                ('fatal', WARM.replace('        continue-on-error: true\n', '', 1), 'cannot fail cache warming'),
                ('npm-node', WARM.replace('node-version: "22"', 'node-version: "24"', 1), 'must save the npm cache checks restore'),
                ('npm-empty', WARM.replace('run: npm ci --no-audit --no-fund', 'run: true', 1), 'must fill the npm cache'),
                ('archive-key', WARM.replace('key: rollback-release-', 'key: previous-release-'), 'must save the previous release cache checks restore'),
                ('archive-unchecked', WARM.replace('      - name: Download the previous release if needed, and check it against the pinned checksum\n', '      - name: Download nothing\n', 1), 'must check the previous release before saving it'),
                ('unbounded', WARM.replace('        timeout-minutes: 10\n', '        timeout-minutes: 30\n', 1), 'its own step limit'),
                ('swift-key', WARM.replace("integrations/macos/Tests/**') }}\n          restore-keys", "integrations/macos/Tests/**', 'go.sum') }}\n          restore-keys", 1), 'build the Swift cache checks restore')):
            with self.subTest(mutation=name), self.assertRaisesRegex(AssertionError, reason):
                validate_cache_warm(changed, WORKFLOW)

    def test_linux_arm_run_and_mutations(self):
        validate_linux_arm(LINUX_ARM)
        validate_time_limit_notes(LINUX_ARM)
        for name, old, new, reason in (
                ('pull-request', '  workflow_dispatch:\n', '  workflow_dispatch:\n  pull_request:\n', 'weekly and by hand'),
                ('daily', '* * 0"', '* * *"', 'weekly and by hand'),
                ('other-runner', 'runs-on: ubuntu-24.04-arm', 'runs-on: ubuntu-24.04', 'free hosted ARM runner'),
                ('shared-cache', 'cache: false', 'cache: true', 'must not use the Go caches'),
                ('write', 'actions: read', 'actions: write', 'no write permission'),
                ('optional', '    timeout-minutes: 45\n', '    timeout-minutes: 45\n    continue-on-error: true\n', 'cannot be optional'),
                ('not-native', 'test "$(uname -m)" = aarch64', 'uname -m', 'prove it is native'),
                ('no-scenarios', 'packages, scenario]', 'packages]', 'every share'),
                ('narrowed', '-timeout=30m <', "-timeout=30m -run '^TestScenarioFirstLoop$' <", 'must keep'),
                ('no-recovery', 'scripts/smoke-recovery.py', 'scripts/smoke-recovery-test.py', 'must keep'),
                ('lost-failure', '        shell: bash\n        env:\n          SUITE', '        env:\n          SUITE', 'needs bash')):
            changed = LINUX_ARM.replace(old, new, 1)
            with self.subTest(mutation=name):
                self.assertNotEqual(changed, LINUX_ARM)
                with self.assertRaisesRegex(AssertionError, reason):
                    validate_linux_arm(changed)

    def test_full_windows_run_and_mutations(self):
        validate_windows_suite(WINDOWS_SUITE)
        validate_time_limit_notes(WINDOWS_SUITE)
        command = 'run: python -u scripts/ci-windows-suite.py ${{ matrix.suite }}\n'
        for name, old, new, reason in (
                ('push', '  workflow_dispatch:\n', '  workflow_dispatch:\n  push:\n', 'weekly and by hand'),
                ('merge-queue', '  workflow_dispatch:\n', '  workflow_dispatch:\n  merge_group:\n', 'weekly and by hand'),
                ('daily', '* * 0"', '* * *"', 'weekly and by hand'),
                ('busy-hours', '23 5 * * 0', '23 15 * * 1', 'avoids 15 to 21 UTC'),
                ('paid-runner', 'runs-on: windows-2022', 'runs-on: windows-2022-8core', 'free hosted runner'),
                ('write', 'actions: read', 'actions: write', 'no write permission'),
                ('optional', '    timeout-minutes: 60\n', '    timeout-minutes: 60\n    continue-on-error: true\n', 'cannot be optional'),
                ('no-scenarios', 'command, scenario, ', 'command, ', 'one job for every share'),
                ('twice', 'supervise, packages]', 'supervise, packages, packages]', 'one job for every share'),
                ('crlf', 'core.autocrlf false', 'core.autocrlf true', 'LF checkout'),
                ('unpinned', '@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1', '@v7', 'pinned to a commit'),
                ('masked', command, command[:-1] + '; exit 0\n', 'pass on a failure'),
                ('conditional', '        ' + command, '        if: false\n        ' + command, 'always run its share')):
            changed = WINDOWS_SUITE.replace(old, new, 1)
            with self.subTest(mutation=name):
                self.assertNotEqual(changed, WINDOWS_SUITE)
                with self.assertRaisesRegex(AssertionError, reason):
                    validate_windows_suite(changed)

    def test_full_windows_run_puts_every_package_in_one_job(self):
        files = [p.relative_to(ROOT).as_posix() for top in ('cmd', 'internal', 'schema')
                 for p in (ROOT / top).rglob('*_test.go')]
        folders = SUITE.test_folders(files)
        self.assertGreater(len(folders), 100)
        packages = sorted(folders | {'internal/brand-new'})
        jobs = [SUITE.share(suite, packages) for suite in SUITE.SUITES]
        self.assertEqual(sorted(package for job in jobs for package in job), packages)
        self.assertIn('internal/brand-new', jobs[SUITE.SUITES.index(SUITE.REST)])
        SUITE.check_listed(packages, files)
        with self.assertRaisesRegex(ValueError, 'leaves out folders with tests.*internal/unlisted'):
            SUITE.check_listed(packages, [*files, 'internal/unlisted/new_test.go'])
        with self.assertRaisesRegex(ValueError, 'job of its own is gone.*internal/scenario'):
            SUITE.share('scenario', [p for p in packages if p != 'internal/scenario'])

    def windows_suite_report(self, events, code=0, packages=('internal/a',)):
        script = f'import sys\nfor line in {[json.dumps(e) for e in events]!r}: print(line)\nsys.exit({code})'
        results = SUITE.Results(packages)
        log = io.StringIO()
        with contextlib.redirect_stdout(log):
            exit_code = SUITE.run([sys.executable, '-c', script], results)
        self.assertEqual(exit_code, code)
        text, failed = SUITE.report('packages', results, exit_code)
        return text, failed, log.getvalue()

    def test_full_windows_run_reports_and_fails(self):
        def event(action, test=None, output=None, package='internal/a'):
            made = {'Action': action, 'Package': SUITE.MODULE + package}
            if test:
                made['Test'] = test
            if output:
                made['Output'] = output
            return made
        passed = [event('run', 'TestGood'), event('pass', 'TestGood')]
        skipped = [event('run', 'TestLater'), event('skip', 'TestLater')]
        text, failed, _ = self.windows_suite_report([*passed, *skipped, event('pass')])
        self.assertFalse(failed)
        self.assertIn('| 1 | 1 | 0 | 1 |', text)
        self.assertNotIn('Failed:', text)

        broken = [*passed, event('run', 'TestBad'), event('run', 'TestBad/case'),
                  event('output', 'TestBad/case', 'wrong answer\n'),
                  event('fail', 'TestBad/case'), event('fail', 'TestBad'), event('fail')]
        for code in (0, 1):
            text, failed, log = self.windows_suite_report(broken, code)
            self.assertTrue(failed)
            self.assertIn('| 1 | 1 | 1 | 0 |', text)
            self.assertIn('internal/a TestBad\ninternal/a TestBad/case\n', text)
            self.assertIn('wrong answer', log)

        for name, events, code, reason in (
                ('nothing-ran', [event('skip')], 0, 'No test ran'),
                ('all-skipped', [*skipped, event('pass')], 0, 'No test ran'),
                ('hung', [*passed, event('run', 'TestHung'), event('fail')], 1, 'TestHung (did not finish)'),
                ('build', [event('fail')], 1, 'internal/a (failed to build, or failed outside a test)'),
                ('after-tests', [*passed, event('fail')], 1, 'internal/a (failed to build, or failed outside a test)'),
                ('lost-package', passed, 0, 'internal/a (no result)'),
                ('exit-code', [*passed, event('pass')], 2, 'exited with code 2')):
            with self.subTest(name=name):
                text, failed, _ = self.windows_suite_report(events, code)
                self.assertTrue(failed)
                self.assertIn(reason, text)

    def test_full_windows_run_has_no_sh_on_its_path(self):
        with tempfile.TemporaryDirectory() as root:
            with_sh, without = Path(root, 'with'), Path(root, 'without')
            with_sh.mkdir()
            without.mkdir()
            (with_sh / 'sh.exe').touch()
            self.assertEqual(SUITE.path_without_sh(f'{with_sh}|{without}|', '|'), f'{SUITE.GIT}|{without}')

    def test_only_cache_saves_continue_on_error(self):
        validate_continue_on_error(WORKFLOW)
        validate_continue_on_error(WARM)
        step = "      - name: Run the takeover scenarios that need no Unix-only hook on Windows\n"
        assert step in WORKFLOW
        with self.assertRaisesRegex(AssertionError, 'only a cache save step may continue on error'):
            validate_continue_on_error(WORKFLOW.replace(step, step + '        continue-on-error: true\n', 1))

    def test_the_windows_sessionpipe_reader_step_runs_the_whole_package(self):
        step = WINDOWS_SESSIONPIPE_READER_STEP
        self.assertNotIn(' -run ', step)
        folder = ROOT / 'internal/adapter/sessionpipe'
        portable = [p for p in folder.glob('*_test.go') if not p.name.endswith('_unix_test.go')]
        sources = '\n'.join(p.read_text(encoding='utf-8') for p in portable)
        for name in WINDOWS_SESSIONPIPE_READER:
            with self.subTest(name=name):
                self.assertIn(f'func {name}(', sources)
        command = step.splitlines()[-1]
        for broken in (
            WORKFLOW.replace(command, command + " -run '^TestObserve'", 1),
            WORKFLOW.replace(command, command.replace('python scripts/ci-go-test-ran.py ', ''), 1),
            WORKFLOW.replace(step, '', 1),
            WORKFLOW.replace(step, step + '        continue-on-error: true\n', 1),
        ):
            with self.assertRaises(AssertionError):
                validate(broken)

    def test_every_windows_scenario_guard_is_required(self):
        self.assertEqual(WORKFLOW.count('CI_GO_EXPECT_PASS:'), len(WINDOWS_SCENARIOS) + 4 + len(WINDOWS_GUARDED_SLICES))
        for names in WINDOWS_SCENARIOS.values():
            guard = pass_guard(names)
            with self.subTest(name=names[0]), self.assertRaisesRegex(AssertionError, 'missing Windows scenario guard'):
                validate(WORKFLOW.replace(guard, '', 1))

    def test_windows_studio_cli_requires_all_passes(self):
        with self.assertRaisesRegex(AssertionError, 'missing or duplicate Windows Studio CLI selection'):
            validate(WORKFLOW.replace('|TestStudioCLIWindowsUnsupported', '', 1))
        with self.assertRaisesRegex(AssertionError, 'missing Windows Studio CLI guard'):
            validate(WORKFLOW.replace(pass_guard(WINDOWS_STUDIO_CLI), '', 1))

    def test_windows_studio_program_requires_all_passes(self):
        with self.assertRaisesRegex(AssertionError, 'missing or duplicate Windows Studio program selection'):
            validate(WORKFLOW.replace('(TestStudioProgramOnWindows|', '(', 1))
        with self.assertRaisesRegex(AssertionError, 'missing Windows Studio program guard'):
            validate(WORKFLOW.replace(pass_guard(WINDOWS_STUDIO_PROGRAM), '', 1))

    def test_windows_guarded_slices_require_all_passes(self):
        for names, _, label in WINDOWS_GUARDED_SLICES:
            with self.subTest(label=label):
                with self.assertRaisesRegex(AssertionError, f'missing or duplicate {label} selection'):
                    validate(WORKFLOW.replace('(' + names[0] + '|', '(', 1))
                with self.assertRaisesRegex(AssertionError, f'missing {label} guard'):
                    validate(WORKFLOW.replace(pass_guard(names), '', 1))

    def test_windows_claim_and_cortex_init_requires_all_passes(self):
        with self.assertRaisesRegex(AssertionError, 'missing or duplicate Windows claim and cortex init selection'):
            validate(WORKFLOW.replace('|TestCortexRegistryLockingAndConcurrency', '', 1))
        with self.assertRaisesRegex(AssertionError, 'missing Windows claim and cortex init guard'):
            validate(WORKFLOW.replace(pass_guard(WINDOWS_CLAIM_AND_CORTEX), '', 1))

    def test_windows_lifecycle_selector_cannot_drop_a_journey(self):
        with self.assertRaisesRegex(AssertionError, 'missing or duplicate Windows scenario selection'):
            validate(WORKFLOW.replace('|TestScenarioStopLanesNow', '', 1))

    def test_cursor_cleanup_selection_negative_control(self):
        validate_cursor_supervisor_selection(WORKFLOW)
        with self.assertRaises(AssertionError):
            validate_cursor_supervisor_selection(WORKFLOW.replace("'^TestCursor'", "'^TestCursorHolds'"))

    def test_admission_full_native_package_cannot_be_omitted_or_narrowed(self):
        command = 'run: python scripts/ci-go-test-ran.py go test -race -v ./internal/lock/admission -count=1'
        replacements = (
            command.replace('./internal/lock/admission', './internal/lock'),
            command.replace(' -count=1', " -run '^TestWindows' -count=1"),
            command.replace(' -count=1', ' -run=TestAdmission -count=1'),
            command.replace(' -count=1', " -skip '^TestAdmissionOwner' -count=1"),
            'run: echo omitted', command + ' || true',
            'continue-on-error: true\n        ' + command,
        )
        for replacement in replacements:
            with self.subTest(replacement=replacement), self.assertRaises(AssertionError):
                validate_admission_native_selection(WORKFLOW.replace(command, replacement, 1))
        guarded = "if: steps.scope.outputs.scope != 'docs'\n        " + command
        with self.assertRaises(AssertionError):
            validate_admission_native_selection(WORKFLOW.replace(guarded, "if: steps.scope.outputs.scope == 'docs'\n        " + command, 1))

    def test_time_limit_notes_and_swift_cache_save_mutations(self):
        validate_time_limit_notes(WORKFLOW)
        validate_swift_cache_save(WORKFLOW)
        guard = '        continue-on-error: true\n        timeout-minutes: 4\n        uses: actions/cache/save@'
        assert guard in WORKFLOW
        for name, changed, check in (
                ('note-drift', WORKFLOW.replace('LIMIT_MINUTES: "30"', 'LIMIT_MINUTES: "20"', 1), validate_time_limit_notes),
                ('combined', WORKFLOW.replace('actions/cache/restore@', 'actions/cache@', 1), validate_swift_cache_save),
                ('queue', WORKFLOW.replace(SWIFT_SAVE_CONDITION, SWIFT_SAVE_CONDITION.replace("!= 'merge_group'", "!= 'push'"), 1), validate_swift_cache_save),
                ('fatal', WORKFLOW.replace(guard, guard.replace('continue-on-error: true', 'continue-on-error: false'), 1), validate_swift_cache_save),
                ('unbounded', WORKFLOW.replace(guard, guard.replace('timeout-minutes: 4', 'timeout-minutes: 20'), 1), validate_swift_cache_save)):
            with self.subTest(mutation=name), self.assertRaises(AssertionError):
                check(changed)

    def test_later_tries_and_mutations(self):
        validate_later_tries(WORKFLOW)
        cut = WORKFLOW.index('\n  checks-second:\n')
        for name, old, new in (
                ('fewer-steps', '    steps: *other-checks-steps', '    steps: []'),
                ('always', "needs.checks.result == 'abandoned'", "needs.checks.result != 'success'"),
                ('failure-retried', "needs.checks.result == 'abandoned'", "needs.checks.result == 'failure'"),
                ('other-image', '        os: [macos-26]', '        os: [ubuntu-24.04]'),
                ('write', '      actions: read', '      actions: write'),
                ('optional', '    timeout-minutes: 50\n', '    timeout-minutes: 50\n    continue-on-error: true\n'),
                ('limit', '    timeout-minutes: 50\n', '    timeout-minutes: 60\n')):
            later = WORKFLOW[cut:]
            self.assertIn(old, later)
            with self.subTest(mutation=name), self.assertRaises(AssertionError):
                validate_later_tries(WORKFLOW[:cut] + later.replace(old, new, 1))

    def test_current_workflow(self):
        validate(WORKFLOW)
        validate_cache_warm(WARM, WORKFLOW)
        validate_continue_on_error(WARM)

    def test_missing_conditional_or_masked_standalone_runner_fails(self):
        for name in ('ci-continuity-test.py', 'ci-continuity.py'):
            command = 'run: python3 -B scripts/' + name
            for replacement in ('run: echo skipped', command + ' || true'):
                with self.subTest(name=name, replacement=replacement), self.assertRaises(AssertionError):
                    validate(WORKFLOW.replace(command, replacement, 1))
            before = "if: runner.os == 'Linux'\n        " + command
            for condition in ("runner.os == 'Windows'", "runner.os == 'Linux' && needs.plan.outputs.run_bb_plugin == 'true'", "runner.os == 'Linux' && steps.scope.outputs.scope != 'docs'"):
                with self.subTest(name=name, condition=condition), self.assertRaises(AssertionError):
                    validate(WORKFLOW.replace(before, 'if: ' + condition + '\n        ' + command, 1))

    def test_unguarded_assignment_rejected(self):
        bad = WORKFLOW.replace('name: Verify explicit assignment lifecycle and coordination records on Windows\n        if: ' + SCOPE,
                               'name: Verify explicit assignment lifecycle and coordination records on Windows')
        with self.assertRaises(AssertionError):
            validate(bad)

    def test_accidentally_skipped_native_coverage_rejected(self):
        with self.assertRaises(AssertionError):
            validate(WORKFLOW.replace("run: go vet ./cmd/looptender\n        if: " + SCOPE, "run: go vet ./cmd/looptender\n        if: steps.scope.outputs.scope == 'docs'", 1))

    def test_missing_or_nonpropagating_native_runner_rejected(self):
        for replacement in ('echo skipped', 'python3 -u scripts/ci-race.py command ${{ matrix.part }} || true', 'go test -race ./cmd/looptender'):
            with self.subTest(replacement=replacement), self.assertRaises(AssertionError):
                validate(WORKFLOW.replace('python3 -u scripts/ci-race.py command ${{ matrix.part }}', replacement))

    def test_a_gate_that_forgets_a_job_or_tolerates_failure_is_rejected(self):
        for old, new in (('run: python3 scripts/ci-gate.py', 'run: true'),
                         ('if: ${{ !cancelled() }}', ''),
                         ('os: [ubuntu-24.04, macos-15]', 'os: [ubuntu-24.04, macos-16]'),
                         ('name: Plan the run', 'name: Plan'),
                         ('fail-fast: false\n      matrix:\n        os: [ubuntu-24.04, macos-15]', 'matrix:\n        os: [ubuntu-24.04, macos-15]')):
            with self.subTest(old=old), self.assertRaises(AssertionError):
                validate(WORKFLOW.replace(old, new, 1))

    def test_a_gate_flag_table_that_forgets_or_mismatches_a_job_is_rejected(self):
        saved = dict(GATE.JOB_PLAN_FLAGS)
        try:
            for mutate in (lambda: GATE.JOB_PLAN_FLAGS.pop('windows-tasks'),
                           lambda: GATE.JOB_PLAN_FLAGS.update({'windows-tasks': 'run_race'})):
                GATE.JOB_PLAN_FLAGS.clear(); GATE.JOB_PLAN_FLAGS.update(saved)
                mutate()
                with self.assertRaises(AssertionError):
                    validate(WORKFLOW)
        finally:
            GATE.JOB_PLAN_FLAGS.clear(); GATE.JOB_PLAN_FLAGS.update(saved)

    def test_a_gate_missing_a_job_is_rejected(self):
        for job in ('bb-plugin', 'windows-acl', 'windows-tasks', 'windows-processes', 'race', 'checks', 'checks-second', 'checks-third'):
            with self.subTest(job=job), self.assertRaises(AssertionError):
                validate(re.sub(r'^(    needs: \[.*)\b' + job + r'\b,? ?(.*\])$', r'\1\2', WORKFLOW, count=1, flags=re.M)
                         .replace(', ]', ']'))

    def test_a_job_that_ignores_the_plan_or_the_ready_trigger_is_rejected(self):
        for old, new in (("    needs: plan\n    if: needs.plan.outputs.duplicate != 'true' && needs.plan.outputs.run_bb_plugin != 'false'", "    if: always()"),
                         ('os: ${{ fromJSON(needs.plan.outputs.os) }}', 'os: [ubuntu-24.04, macos-15]'),
                         ('os: ${{ fromJSON(needs.plan.outputs.checks_os) }}', 'os: ${{ fromJSON(needs.plan.outputs.os) }}'),
                         ('synchronize, reopened, ready_for_review]', 'synchronize, reopened]')):
            with self.subTest(old=old[:40]), self.assertRaises(AssertionError):
                validate(WORKFLOW.replace(old, new, 1))

    def test_a_light_run_that_reports_the_required_names_is_rejected(self):
        for old, new in (("needs.plan.outputs.light == 'true' && 'Draft light run - ' || ", ''),
                         ("needs.plan.outputs.light == 'true'", "needs.plan.outputs.light == 'false'"),
                         ('      light: ${{ steps.plan.outputs.light }}\n', '')):
            with self.subTest(old=old[:40]):
                self.assertEqual(WORKFLOW.count(old), 1)
                with self.assertRaises(AssertionError):
                    validate(WORKFLOW.replace(old, new, 1))

    def test_a_matrix_without_fail_fast_false_is_rejected(self):
        for job in ('race', 'checks'):
            with self.subTest(job=job), self.assertRaises(AssertionError):
                i = WORKFLOW.index(f'\n  {job}:\n')
                j = WORKFLOW.index('      fail-fast: false', i)
                validate(WORKFLOW[:j] + '      fail-fast: true' + WORKFLOW[WORKFLOW.index('\n', j):])

    def test_an_unwrapped_pinned_go_test_is_rejected(self):
        with self.assertRaises(AssertionError):
            validate(WORKFLOW.replace('python scripts/ci-go-test-ran.py go test ./cmd/looptender -run', 'go test ./cmd/looptender -run', 1))

    def test_redundant_static_guard_execution_rejected(self):
        with self.assertRaises(AssertionError):
            validate(WORKFLOW + "\n        run: go test -race ./cmd/looptender -run '^TestDock'\n")


if __name__ == '__main__':
    unittest.main()
