"""Regressions for ci-windows-inventory.py: a Windows-only test outside every pinned pattern must fail."""
import importlib.util
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).with_name('ci-windows-inventory.py')
spec = importlib.util.spec_from_file_location('inv', SCRIPT)
inv = importlib.util.module_from_spec(spec)
spec.loader.exec_module(inv)


def validate_task_file_selection(workflow):
    commands = inv.steps(workflow)
    # Selecting only Windows-named tests misses the shared descriptor/read/
    # close and regular-file replacement fixtures. Run the whole package.
    assert any('./internal/textfile' in packages and pattern is None
               for packages, pattern in commands), 'textfile must run as a whole package'
    path = inv.ROOT / 'cmd/looptender/init_task_file_test.go'
    names = inv.TEST_FUNC.findall(path.read_text())
    assert names, 'task-file admission fixture inventory is empty'
    preservation = 'TestInitPreservesTaskBytesThroughCreation'
    assert preservation in inv.TEST_FUNC.findall(
        (inv.ROOT / 'cmd/looptender/init_task_preservation_test.go').read_text())
    tests = [('./cmd/looptender', name, 'task-file fixtures')
             for name in names + [preservation]]
    assert not inv.uncovered(tests, commands), 'task-file admission/preservation tests unselected'


def validate_memory_dependency_selection(workflow):
    commands = inv.steps(workflow)
    for package, source in [('internal/config', 'load_captured_test.go'),
                            ('cmd/looptender', 'memory_inventory_test.go')]:
        names = inv.TEST_FUNC.findall((inv.ROOT / package / source).read_text())
        assert names, f'{source} fixture inventory is empty'
        tests = [('./' + package, name, source) for name in names]
        assert not inv.uncovered(tests, commands), f'{source} tests unselected'


def validate_telegram_refresh_selection(workflow):
    commands = inv.steps(workflow)
    tests = []
    for package, source in [('internal/telegram', 'status_refresh_test.go'),
                            ('cmd/looptender', 'telegram_refresh_test.go')]:
        names = inv.TEST_FUNC.findall((inv.ROOT / package / source).read_text())
        assert names and all(name.startswith('TestTelegramRefresh') for name in names)
        tests.extend(('./' + package, name, source) for name in names)
    assert not inv.uncovered(tests, commands), 'Telegram Refresh fixture selection missing'
    assert "ci-go-test-ran.py go test -race -v ./internal/telegram ./cmd/looptender -run '^TestTelegramRefresh'" in workflow


class InventoryTests(unittest.TestCase):
    def test_goal_duplicates_portable_selection_and_omissions(self):
        workflow = inv.WORKFLOW.read_text()
        names = ('TestGoalDuplicatesUsageAndUnsupported', 'TestGoalDuplicatesPairBound',
                 'TestGoalDuplicatesStrictUnicode', 'TestGoalDuplicatesHelpRoutes')
        actual = inv.TEST_FUNC.findall((inv.ROOT / 'cmd/looptender/goal_duplicates_test.go').read_text())
        self.assertTrue(set(names) <= set(actual))
        tests = [('./cmd/looptender', name, 'goal comparison portable fixtures') for name in names]
        self.assertFalse(inv.uncovered(tests, inv.steps(workflow)))
        pattern = '^TestGoalDuplicates(UsageAndUnsupported|PairBound|StrictUnicode|HelpRoutes)$'
        for replacement in ('^TestMissingDuplicates$', '^TestGoalDuplicatesPairBound$'):
            with self.subTest(replacement=replacement):
                changed = workflow.replace(pattern, replacement)
                self.assertNotEqual(changed, workflow)
                self.assertTrue(inv.uncovered(tests, inv.steps(changed)))

    def test_telegram_refresh_selection_and_omission_controls(self):
        workflow = inv.WORKFLOW.read_text()
        validate_telegram_refresh_selection(workflow)
        for replacement in ("'^TestMissingRefresh'", "'^TestTelegramRefreshSameCardAndAdmission$'"):
            with self.subTest(replacement=replacement), self.assertRaises(AssertionError):
                validate_telegram_refresh_selection(workflow.replace("'^TestTelegramRefresh'", replacement))
        for package in ('./internal/telegram', './cmd/looptender'):
            with self.subTest(package=package), self.assertRaises(AssertionError):
                validate_telegram_refresh_selection(workflow.replace(
                    'go test -race -v ./internal/telegram ./cmd/looptender -run',
                    'go test -race -v ' + ('./cmd/looptender' if package == './internal/telegram' else './internal/telegram') + ' -run'))

    def test_build_constraints_and_file_suffixes(self):
        only = lambda name, text: inv.windows_only(Path(name), text)
        self.assertTrue(only('a_windows_test.go', 'package p\n'))
        self.assertTrue(only('a_test.go', '//go:build windows\n\npackage p\n'))
        self.assertTrue(only('a_test.go', '//go:build windows && !race\n\npackage p\n'))
        self.assertFalse(only('a_test.go', 'package p\n'))
        self.assertFalse(only('a_unix_test.go', '//go:build !windows\n\npackage p\n'))
        self.assertFalse(only('a_test.go', '//go:build windows || linux\n\npackage p\n'))
        self.assertFalse(only('a_linux_test.go', 'package p\n'))
        self.assertFalse(only('a_test.go', '// //go:build windows\npackage p\n'))

    def test_selection_by_package_and_pattern(self):
        tests = [('./pkg/a', 'TestWindowsOne', 'f'), ('./pkg/a', 'TestRenamed', 'f'), ('./pkg/b', 'TestWindowsTwo', 'f')]
        commands = [(['./pkg/a', './pkg/c'], '^TestWindows'), (['./pkg/b'], None)]
        self.assertEqual([t[1] for t in inv.uncovered(tests, commands)], ['TestRenamed'])
        # A pattern listed for another package does not cover this one.
        self.assertEqual(len(inv.uncovered([('./pkg/a', 'TestWindowsOne', 'f')], [(['./pkg/b'], '^TestWindows')])), 1)

    def test_real_workflow_parses_and_covers_the_real_tests(self):
        commands = inv.steps(inv.WORKFLOW.read_text())
        self.assertGreater(len(commands), 20)
        self.assertTrue(any(p == '^TestClient' for _, p in commands))
        tests = inv.inventory()
        self.assertGreater(len(tests), 20)
        self.assertEqual(inv.uncovered(tests, commands), [])

    def test_task_files_include_shared_reader_and_storage_fixtures(self):
        validate_task_file_selection(inv.WORKFLOW.read_text())

    def test_task_file_selection_cannot_shrink_to_native_names_only(self):
        workflow = inv.WORKFLOW.read_text()
        for replacement in ('./internal/textfile -run \'^TestWindows\' -count=1',
                            './internal/other -count=1'):
            with self.subTest(replacement=replacement), self.assertRaises(AssertionError):
                validate_task_file_selection(workflow.replace(
                    './internal/textfile -count=1', replacement))

    def test_task_file_storage_fixture_cannot_be_omitted(self):
        workflow = inv.WORKFLOW.read_text()
        with self.assertRaises(AssertionError):
            validate_task_file_selection(workflow.replace(
                '|TestInitPreservesTaskBytesThroughCreation', ''))

    def test_prompt_admission_selection(self):
        workflow = inv.WORKFLOW.read_text()
        tests = []
        for package, source in [('internal/config', 'prompt_file_test.go'),
                                ('internal/prompt', 'file_admission_test.go'),
                                ('internal/supervise', 'prompt_admission_test.go'),
                                ('cmd/looptender', 'prompt_admission_test.go')]:
            tests += [('./' + package, name, source) for name in
                      inv.TEST_FUNC.findall((inv.ROOT / package / source).read_text())]
        self.assertTrue(tests)
        self.assertEqual(inv.uncovered(tests, inv.steps(workflow)), [])
        removed = workflow.replace("-run '^TestPrompt'", "-run '^TestWindows'")
        self.assertTrue(inv.uncovered(tests, inv.steps(removed)))

    def test_memory_dependency_selection(self):
        validate_memory_dependency_selection(inv.WORKFLOW.read_text())

    def test_memory_dependency_selection_requires_each_package_and_pattern(self):
        workflow = inv.WORKFLOW.read_text()
        command = "./internal/config ./cmd/looptender -run '^(TestCapturedConfig|TestMemoryInventory)'"
        self.assertIn(command, workflow)
        for replacement in (
                "./cmd/looptender -run '^(TestCapturedConfig|TestMemoryInventory)'",
                "./internal/config -run '^(TestCapturedConfig|TestMemoryInventory)'",
                "./internal/config ./cmd/looptender -run '^TestMemoryInventory'",
                "./internal/config ./cmd/looptender -run '^TestCapturedConfig'"):
            with self.subTest(replacement=replacement), self.assertRaises(AssertionError):
                validate_memory_dependency_selection(workflow.replace(command, replacement))

    def test_script_exits_nonzero_and_names_the_test_when_one_is_unselected(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            (root / '.github/workflows').mkdir(parents=True)
            (root / 'pkg').mkdir()
            (root / 'pkg/w_windows_test.go').write_text('package pkg\nimport "testing"\nfunc TestKept(t *testing.T) {}\nfunc TestRenamedAway(t *testing.T) {}\n')
            workflow = ('jobs:\n  windows-acl:\n    steps:\n      - run: go test ./pkg -run \'^TestKept$\' -count=1\n'
                        '  windows-tasks:\n    steps:\n      - run: go test ./third -count=1\n'
                        '  windows-runs:\n    steps:\n      - run: go test ./fourth -count=1\n'
                        '  windows-processes:\n    steps:\n      - run: go test ./other -count=1\n')
            (root / '.github/workflows/checks.yml').write_text(workflow)
            result = subprocess.run([sys.executable, str(SCRIPT)], capture_output=True, text=True,
                                    env={**os.environ, 'CI_WINDOWS_INVENTORY_ROOT': str(root)})
            self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
            self.assertIn('TestRenamedAway', result.stderr)
            self.assertNotIn('TestKept ', result.stderr)


if __name__ == '__main__':
    unittest.main()
