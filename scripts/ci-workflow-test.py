"""Regressions for native docs scope, plan-based skipping, and the race runner entry point."""
from pathlib import Path
import re
import importlib.util
import unittest

ROOT = Path(__file__).resolve().parents[1]
WORKFLOW = (ROOT / '.github/workflows/checks.yml').read_text()
_spec = importlib.util.spec_from_file_location('ci_gate', ROOT / 'scripts/ci-gate.py')
GATE = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(GATE)
SCOPE = "steps.scope.outputs.scope != 'docs'"

JOB_FLAGS = {
    'bb-plugin': 'run_bb_plugin',
    'windows-acl': 'run_windows',
    'windows-tasks': 'run_windows',
    'windows-runs': 'run_windows',
    'windows-processes': 'run_windows',
    'race': 'run_race',
    'checks': 'run_checks',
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


def validate_checks_setup_cache(text):
    jobs = re.findall(r'^  ([a-z][a-z-]*):\n(.*?)(?=^  [a-z][a-z-]*:|\Z)',
                      text.split('\njobs:\n', 1)[1], re.M | re.S)
    checks_setup = []
    for name, body in jobs:
        for step in re.split(r'^      - ', body, flags=re.M)[1:]:
            if not step.startswith('uses: actions/setup-go@'):
                continue
            if name == 'checks':
                checks_setup.append(step)
            else:
                assert re.findall(r'^          cache: (.*)$', step, re.M) == ["${{ github.event_name != 'merge_group' }}"], f'{name} setup-go cache must be off in the merge queue'
    assert len(checks_setup) == 1, 'Other checks requires one setup-go step'
    step = checks_setup[0]
    assert step.splitlines()[0] == 'uses: actions/setup-go@b7ad1dad31e06c5925ef5d2fc7ad053ef454303e # v7.0.0', 'Other checks setup-go pin changed'
    assert re.search(r'^          go-version: "1\.26\.11"$', step, re.M), 'Other checks Go version changed'
    assert "        if: steps.scope.outputs.scope != 'docs' || matrix.os == 'ubuntu-24.04'\n" in step, 'Other checks setup condition changed'
    inputs = re.findall(r'^          cache: (.*)$', step, re.M)
    assert len(inputs) == 1, 'Other checks setup-go requires a single OS cache comparison'
    cache = re.fullmatch(r"\$\{\{ runner.os (!=|==) '([^']+)' && github.event_name != 'merge_group' \}\}", inputs[0])
    assert cache, 'Other checks setup-go requires a single OS cache comparison'
    operator, target = cache.groups()
    enabled = {os: os != target if operator == '!=' else os == target for os in ('macOS', 'Linux')}
    assert enabled == {'macOS': False, 'Linux': True}, 'Other checks cache must be macOS=false Ubuntu=true'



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
    restores = [s for s in steps if 'uses: actions/cache/restore@' in s]
    saves = [s for s in steps if 'uses: actions/cache/save@' in s]
    assert len(restores) == 1 and len(saves) == 1, 'Swift cache requires one restore and one save'
    assert re.search(r'^        id: swift-cache$', restores[0], re.M), 'Swift cache restore needs its id'
    save = saves[0]
    assert '        if: ' + SWIFT_SAVE_CONDITION + '\n' in save, 'Swift cache save must skip the merge queue and a hit'
    assert re.search(r'^        continue-on-error: true$', save, re.M), 'Swift cache save cannot fail the job'
    minutes = re.search(r'^        timeout-minutes: (\d+)$', save, re.M)
    assert minutes and int(minutes[1]) <= 5, 'Swift cache save needs a short step limit'
    assert re.search(r'^          key: \$\{\{ steps\.swift-cache\.outputs\.cache-primary-key \}\}$', save, re.M), 'Swift cache save must use the restored key'
    assert steps.index(save) > max(i for i, s in enumerate(steps) if 'swift test --package-path integrations/macos' in s), 'Swift cache save must follow the Swift tests'


def validate(text):
    validate_checks_setup_cache(text)
    validate_time_limit_notes(text)
    validate_swift_cache_save(text)
    validate_linux_clock_qualification(text)
    validate_admission_native_selection(text)
    validate_cursor_supervisor_selection(text)
    for job in ('windows-acl', 'windows-tasks', 'windows-runs', 'windows-processes'):
        match = re.search(r'^  ' + job + r':\n(.*?)(?=^  [a-z][a-z-]*:|\Z)', text, re.M | re.S)
        assert match, f'missing {job}'
        steps = re.split(r'^      - ', match[1], flags=re.M)[1:]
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
    assert not re.search(r'^        run: go test -race ./cmd/looptender -run', text, re.M), 'unwrapped go test -race -run is not allowed'
    jobs = set(re.findall(r'^  ([a-z][a-z-]*):\n', text.split('\njobs:\n', 1)[1], re.M)) - {'go'}
    needs = re.search(r'^    needs: \[([a-z, -]+)\]$', gate[1], re.M)
    assert needs and set(n.strip() for n in needs[1].split(',')) == jobs, f'the gate must need exactly {sorted(jobs)}'
    assert re.search(r'^        run: python3 scripts/ci-gate\.py$', gate[1], re.M), 'the gate must use the tested decision script'
    assert 'NEEDS: ${{ toJSON(needs) }}' in gate[1], 'the gate must read every needed job result'
    body = text.split('\njobs:\n', 1)[1]
    for job in sorted(jobs - {'plan'}):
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

    def test_other_checks_setup_cache_scope_and_mutations(self):
        validate_checks_setup_cache(WORKFLOW)
        cache = "          cache: ${{ runner.os != 'macOS' && github.event_name != 'merge_group' }}\n"
        queue = "          cache: ${{ github.event_name != 'merge_group' }}\n"
        mutations = (
            ('remove', WORKFLOW.replace(cache, '', 1), 'requires a single OS cache comparison'),
            ('invert', WORKFLOW.replace(cache, cache.replace('!=', '==', 1), 1), 'macOS=false Ubuntu=true'),
            ('queue-checks', WORKFLOW.replace(cache, "          cache: ${{ runner.os != 'macOS' }}\n", 1), 'requires a single OS cache comparison'),
            ('queue-other', WORKFLOW.replace(queue, '', 1), 'must be off in the merge queue'),
            ('queue-other-on', WORKFLOW.replace(queue, '          cache: true\n', 1), 'must be off in the merge queue'),
        )
        for name, changed, reason in mutations:
            with self.subTest(mutation=name), self.assertRaisesRegex(AssertionError, reason):
                validate_checks_setup_cache(changed)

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

    def test_current_workflow(self):
        validate(WORKFLOW)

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
        for job in ('bb-plugin', 'windows-acl', 'windows-tasks', 'windows-processes', 'race', 'checks'):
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
