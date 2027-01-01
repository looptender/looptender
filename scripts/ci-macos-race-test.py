"""Unit tests for scripts/ci-macos-race.py coverage and verification."""
import importlib.util
import contextlib
import fnmatch
import io
import json
from pathlib import Path
import re
import tempfile
import types
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('ci_macos_race', Path(__file__).with_name('ci-macos-race.py'))
macos_race = importlib.util.module_from_spec(spec)
spec.loader.exec_module(macos_race)

plan_spec = importlib.util.spec_from_file_location('ci_plan', Path(__file__).with_name('ci-plan.py'))
ci_plan = importlib.util.module_from_spec(plan_spec)
plan_spec.loader.exec_module(ci_plan)


def validate_memory_dependency_selection(config_globs, cmd_globs):
    for source, globs in (
            ('internal/config/load_captured_test.go', config_globs),
            ('cmd/looptender/memory_inventory_test.go', cmd_globs)):
        names = macos_race.TEST_FUNC.findall((macos_race.ROOT / source).read_text())
        assert names, f'{source} fixture inventory is empty'
        selected = set(macos_race.collect_tests(macos_race.ROOT, globs))
        assert set(names) <= selected, f'{source} tests unselected'


def validate_strict_admission_selection(subsets, cmd_globs):
    for source, package in (
            ('internal/textfile/read_private_test.go', './internal/textfile'),
            ('internal/config/load_captured_private_test.go', './internal/config'),
            ('cmd/looptender/memory_inventory_admission_test.go', './cmd/looptender')):
        names = set(macos_race.TEST_FUNC.findall((macos_race.ROOT / source).read_text()))
        assert names, f'{source} fixture inventory is empty'
        patterns = cmd_globs if package == './cmd/looptender' else subsets.get(package, ())
        selected = set(macos_race.collect_tests(macos_race.ROOT, patterns))
        assert names <= selected, f'{source} tests unselected: {sorted(names - selected)}'


class MacOSRaceTests(unittest.TestCase):
    def test_shared_paths_native_package_and_portable_command_selection(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            package = root / 'internal/sharedpaths'
            command = root / 'cmd/looptender'
            package.mkdir(parents=True)
            command.mkdir(parents=True)
            (package / 'acquire_darwin.go').write_text('package sharedpaths\n')
            (command / 'shared_paths_test.go').write_text(
                'package main\nfunc TestSharedPathsBinding(t *testing.T) {}\n')
            (command / 'shared_paths_darwin_test.go').write_text(
                'package main\nfunc TestSharedPathsNative(t *testing.T) {}\n')
            expected = {'TestSharedPathsBinding', 'TestSharedPathsNative'}
            self.assertEqual(set(macos_race.collect_tests(root, macos_race.CMD_TEST_GLOBS)), expected)
            self.assertEqual(macos_race.verify_coverage(root), 2)
            without_package = tuple(p for p in macos_race.PLATFORM_PACKAGES
                                    if p != './internal/sharedpaths')
            with patch.object(macos_race, 'PLATFORM_PACKAGES', without_package):
                with self.assertRaisesRegex(ValueError, 'internal/sharedpaths/acquire_darwin.go'):
                    macos_race.verify_coverage(root)
            without_command = tuple(p for p in macos_race.CMD_TEST_GLOBS
                                    if p != 'cmd/looptender/shared_paths*_test.go')
            omitted = set(macos_race.collect_tests(root, without_command))
            self.assertEqual(omitted, {'TestSharedPathsNative'})
            self.assertNotEqual(omitted, expected)

    def test_shared_paths_real_command_tests_are_collected(self):
        source = 'cmd/looptender/shared_paths_test.go'
        names = set(macos_race.TEST_FUNC.findall((macos_race.ROOT / source).read_text()))
        self.assertTrue(names, f'{source} has no tests')
        self.assertLessEqual(names, set(macos_race.collect_tests(macos_race.ROOT, macos_race.CMD_TEST_GLOBS)))
        without = tuple(p for p in macos_race.CMD_TEST_GLOBS
                        if p != 'cmd/looptender/shared_paths*_test.go')
        self.assertFalse(names & set(macos_race.collect_tests(macos_race.ROOT, without)))

    def test_goal_duplicates_selection_and_omission(self):
        for source, patterns in (
                ('cmd/looptender/goal_duplicates_test.go', macos_race.CMD_TEST_GLOBS),
                ('internal/control/goal_record_parse_test.go', macos_race.UNIX_TEST_GLOBS['./internal/control'])):
            with self.subTest(source=source):
                names = set(macos_race.TEST_FUNC.findall((macos_race.ROOT / source).read_text()))
                self.assertTrue(names)
                self.assertLessEqual(names, set(macos_race.collect_tests(macos_race.ROOT, patterns)))
                omitted = tuple(p for p in patterns if not fnmatch.fnmatch(source, p))
                self.assertFalse(names <= set(macos_race.collect_tests(macos_race.ROOT, omitted)))
                self.assertTrue(ci_plan.needs_macos_race([source]))

    def test_sessionpipe_pending_selection_and_omission(self):
        for source, patterns in (
                ('internal/report/sessionpipe_pending_test.go', macos_race.UNIX_TEST_GLOBS['./internal/report']),
                ('cmd/looptender/sessionpipe_pending_test.go', macos_race.CMD_TEST_GLOBS),
                ('cmd/looptender/migrate_sessionpipe_pending_unix_test.go', macos_race.CMD_TEST_GLOBS)):
            with self.subTest(source=source):
                names = set(macos_race.TEST_FUNC.findall((macos_race.ROOT / source).read_text()))
                self.assertTrue(names)
                self.assertLessEqual(names, set(macos_race.collect_tests(macos_race.ROOT, patterns)))
                omitted = tuple(p for p in patterns if not fnmatch.fnmatch(source, p))
                self.assertFalse(names <= set(macos_race.collect_tests(macos_race.ROOT, omitted)))
                self.assertTrue(ci_plan.needs_macos_race([source]))

    def test_quota_consumer_diagnostic_selection_and_omission(self):
        for source in ('cmd/looptender/accounts_quota_provenance_test.go',
                       'cmd/looptender/panel_quota_consumer_test.go',
                       'cmd/looptender/quota_consumer_diagnostics_controls_test.go'):
            with self.subTest(source=source):
                names = set(macos_race.TEST_FUNC.findall((macos_race.ROOT / source).read_text()))
                self.assertTrue(names)
                self.assertLessEqual(names, set(macos_race.collect_tests(macos_race.ROOT, macos_race.CMD_TEST_GLOBS)))
                omitted = tuple(p for p in macos_race.CMD_TEST_GLOBS if not fnmatch.fnmatch(source, p))
                self.assertFalse(names <= set(macos_race.collect_tests(macos_race.ROOT, omitted)))
                self.assertTrue(ci_plan.needs_macos_race([source]))
        self.assertTrue(ci_plan.needs_macos_race(['cmd/looptender/quota_consumer_diagnostics_test.go']))

    def test_cursor_integration_selection_and_omission(self):
        for source, patterns in (
                ('internal/adapter/runner/cursor_version_capture_test.go', macos_race.UNIX_TEST_GLOBS['./internal/adapter/runner']),
                ('internal/adapter/runner/cursor_admission_test.go', macos_race.UNIX_TEST_GLOBS['./internal/adapter/runner']),
                ('internal/adapter/runner/cursor_operation_test.go', macos_race.UNIX_TEST_GLOBS['./internal/adapter/runner']),
                ('cmd/looptender/migrate_admission_test.go', macos_race.CMD_TEST_GLOBS),
                ('cmd/looptender/migrate_admission_unix_test.go', macos_race.CMD_TEST_GLOBS),
                ('internal/supervise/cursor_cleanup_test.go', macos_race.UNIX_TEST_GLOBS['./internal/supervise']),
                ('internal/supervise/cursor_test.go', macos_race.UNIX_TEST_GLOBS['./internal/supervise'])):
            with self.subTest(source=source):
                names = set(macos_race.TEST_FUNC.findall((macos_race.ROOT / source).read_text()))
                self.assertTrue(names)
                self.assertLessEqual(names, set(macos_race.collect_tests(macos_race.ROOT, patterns)))
                omitted = tuple(p for p in patterns if not fnmatch.fnmatch(source, p))
                self.assertFalse(names <= set(macos_race.collect_tests(macos_race.ROOT, omitted)))
                self.assertTrue(ci_plan.needs_macos_race([source]))

    def test_tests_left_to_linux_are_not_selected_on_macos(self):
        macos_race.verify_linux_race_only()
        elsewhere = {name for names in macos_race.LINUX_RACE_ONLY.values() for name in names}
        selected = set(macos_race.command_tests())
        self.assertTrue(elsewhere)
        self.assertFalse(elsewhere & selected)
        self.assertEqual(elsewhere | selected, set(macos_race.collect_tests(macos_race.ROOT, macos_race.CMD_TEST_GLOBS)))

    def test_a_test_left_to_linux_must_exist_and_build_there(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            folder = root / 'cmd/looptender'
            folder.mkdir(parents=True)
            for name, tag in (('example_unix_test.go', 'darwin || linux'), ('example_darwin_test.go', 'darwin')):
                (folder / name).write_text(f'//go:build {tag}\n\npackage main\n\nfunc TestExample(t *testing.T) {{}}\n')
            (folder / 'plain_test.go').write_text('package main\n\nfunc TestPlain(t *testing.T) {}\n')
            unix = 'cmd/looptender/example_unix_test.go'
            macos_race.verify_linux_race_only(root, {unix: ('TestExample',)})
            self.assertEqual(macos_race.command_tests(root, {unix: ('TestExample',)}), [])
            for source, name, reason in ((unix, 'TestGone', 'has no test named TestGone'),
                                         ('cmd/looptender/gone_unix_test.go', 'TestExample', 'has no test named TestExample'),
                                         ('cmd/looptender/example_darwin_test.go', 'TestExample', 'does not build on Linux'),
                                         ('cmd/looptender/plain_test.go', 'TestPlain', 'would not run on macOS anyway')):
                with self.subTest(source=source, name=name), self.assertRaisesRegex(ValueError, reason):
                    macos_race.verify_linux_race_only(root, {source: (name,)})

    def test_service_budget_package_and_omission(self):
        package = './internal/servicebudget'
        self.assertEqual(macos_race.PLATFORM_PACKAGES.count(package), 1)
        self.assertGreater(macos_race.verify_coverage(), 0)
        without = tuple(p for p in macos_race.PLATFORM_PACKAGES if p != package)
        with patch.object(macos_race, 'PLATFORM_PACKAGES', without):
            with self.assertRaises(ValueError) as failure:
                macos_race.verify_coverage()
        self.assertIn('internal/servicebudget/clock_darwin.go', str(failure.exception))
        for source in ('clock.go', 'policy.go', 'namespace_guard.go', 'clock_linux.go'):
            self.assertTrue(ci_plan.needs_macos_race(['internal/servicebudget/' + source]))
        source = 'cmd/looptender/service_budget_test.go'
        names = set(macos_race.TEST_FUNC.findall((macos_race.ROOT / source).read_text()))
        self.assertTrue(names)
        self.assertLessEqual(names, set(macos_race.collect_tests(macos_race.ROOT, macos_race.CMD_TEST_GLOBS)))
        omitted = tuple(p for p in macos_race.CMD_TEST_GLOBS if not fnmatch.fnmatch(source, p))
        self.assertFalse(names <= set(macos_race.collect_tests(macos_race.ROOT, omitted)))

    def test_admission_exact_package_and_omission(self):
        package = './internal/lock/admission'
        self.assertEqual(macos_race.PLATFORM_PACKAGES.count(package), 1)
        self.assertGreater(macos_race.verify_coverage(), 0)
        without = tuple(p for p in macos_race.PLATFORM_PACKAGES if p != package)
        with patch.object(macos_race, 'PLATFORM_PACKAGES', without):
            with self.assertRaises(ValueError) as failure:
                macos_race.verify_coverage()
        for source in ('backend_darwin.go', 'backend_unix.go'):
            self.assertIn('internal/lock/admission/' + source, str(failure.exception))
        for source in ('admission.go', 'admission_test.go', 'process_test.go',
                       'backend_darwin.go', 'backend_unix.go'):
            self.assertTrue(ci_plan.needs_macos_race(['internal/lock/admission/' + source]))

    def test_cortex_skills_selection_and_omission(self):
        source = 'cmd/looptender/cortex_skills_test.go'
        names = set(macos_race.TEST_FUNC.findall((macos_race.ROOT / source).read_text()))
        self.assertTrue(names)
        selected = set(macos_race.collect_tests(macos_race.ROOT, macos_race.CMD_TEST_GLOBS))
        self.assertTrue(names <= selected)
        omitted = tuple(p for p in macos_race.CMD_TEST_GLOBS if p != source)
        self.assertFalse(names <= set(macos_race.collect_tests(macos_race.ROOT, omitted)))
        for suffix in ('.go', '_test.go', '_read_unix.go', '_read_unix_test.go'):
            self.assertTrue(ci_plan.needs_macos_race(['cmd/looptender/cortex_skills' + suffix]))

    def test_cortex_records_selection_and_omission(self):
        source = 'cmd/looptender/cortex_records_test.go'
        names = set(macos_race.TEST_FUNC.findall((macos_race.ROOT / source).read_text()))
        self.assertTrue(names)
        self.assertLessEqual(names, set(macos_race.collect_tests(macos_race.ROOT, macos_race.CMD_TEST_GLOBS)))
        omitted = tuple(p for p in macos_race.CMD_TEST_GLOBS if p != source)
        self.assertFalse(names & set(macos_race.collect_tests(macos_race.ROOT, omitted)))
        for suffix in ('.go', '_test.go', '_read_unix.go', '_read_unix_test.go'):
            self.assertTrue(ci_plan.needs_macos_race(['cmd/looptender/cortex_records' + suffix]))


    def test_memory_upgrade_exact_selection_and_omission(self):
        for source, patterns, prefix in (
                ('internal/config/edit_capture_test.go', macos_race.UNIX_TEST_GLOBS['./internal/config'], 'TestCapturedConfigEdit'),
                ('cmd/looptender/memory_upgrade_test.go', macos_race.CMD_TEST_GLOBS, 'TestMemoryInventoryUpgrade'),
                ('cmd/looptender/memory_upgrade_file_test.go', macos_race.CMD_TEST_GLOBS, 'TestMemoryInventoryUpgrade'),
                ('cmd/looptender/memory_upgrade_scope_test.go', macos_race.CMD_TEST_GLOBS, 'TestMemoryInventoryUpgrade')):
            names = set(macos_race.TEST_FUNC.findall((macos_race.ROOT / source).read_text()))
            self.assertTrue(names)
            self.assertTrue(all(name.startswith(prefix) for name in names))
            self.assertLessEqual(names, set(macos_race.collect_tests(macos_race.ROOT, patterns)))
            omitted = tuple(p for p in patterns if p != source)
            self.assertFalse(names & set(macos_race.collect_tests(macos_race.ROOT, omitted)))
        workflow = (macos_race.ROOT / '.github/workflows/checks.yml').read_text()
        self.assertIn('^(TestCapturedConfig|TestMemoryInventory)', workflow)
        self.assertTrue(ci_plan.needs_macos_race(['cmd/looptender/memory_upgrade_file_unix.go']))

    def test_memory_setup_references_exact_selection_and_omission(self):
        source = 'cmd/looptender/memory_setup_references_test.go'
        names = macos_race.TEST_FUNC.findall((macos_race.ROOT / source).read_text())
        self.assertTrue(names)
        self.assertEqual(len(names), len(set(names)))
        self.assertTrue(all(n.startswith('TestMemoryInventorySetupReferences') for n in names))
        selected = macos_race.collect_tests(macos_race.ROOT, macos_race.CMD_TEST_GLOBS)
        self.assertLessEqual(set(names), set(selected))
        omitted = tuple(p for p in macos_race.CMD_TEST_GLOBS if p != source)
        self.assertFalse(set(names) & set(macos_race.collect_tests(macos_race.ROOT, omitted)))
        workflow = (macos_race.ROOT / '.github/workflows/checks.yml').read_text()
        self.assertIn('^(TestCapturedConfig|TestMemoryInventory)', workflow)
        for suffix in ('.go', '_test.go'):
            self.assertTrue(ci_plan.needs_macos_race(['cmd/looptender/memory_setup_references' + suffix]))

    def test_memory_reference_selection_and_omission(self):
        for source in ('cmd/looptender/memory_references_test.go',
                       'cmd/looptender/memory_references_directory_test.go',
                       'cmd/looptender/memory_references_service_test.go'):
            names = set(macos_race.TEST_FUNC.findall((macos_race.ROOT / source).read_text()))
            self.assertTrue(names)
            self.assertTrue(all(n.startswith('TestMemoryInventoryReferences') for n in names))
            self.assertLessEqual(names, set(macos_race.collect_tests(macos_race.ROOT, macos_race.CMD_TEST_GLOBS)))
            omitted = tuple(p for p in macos_race.CMD_TEST_GLOBS if p != source)
            self.assertFalse(names & set(macos_race.collect_tests(macos_race.ROOT, omitted)))
        workflow = (macos_race.ROOT / '.github/workflows/checks.yml').read_text()
        self.assertIn('^(TestCapturedConfig|TestMemoryInventory)', workflow)

    def test_memory_init_exact_selection_and_omission(self):
        for source, patterns in (
                ('internal/prompt/policy_create_test.go', macos_race.UNIX_TEST_GLOBS['./internal/prompt']),
                ('internal/control/goal_create_test.go', macos_race.UNIX_TEST_GLOBS['./internal/control']),
                ('cmd/looptender/init_memory_create_test.go', macos_race.CMD_TEST_GLOBS)):
            names = set(macos_race.TEST_FUNC.findall((macos_race.ROOT / source).read_text()))
            self.assertTrue(names)
            self.assertLessEqual(names, set(macos_race.collect_tests(macos_race.ROOT, patterns)))
            omitted = tuple(p for p in patterns if p != source)
            self.assertFalse(names & set(macos_race.collect_tests(macos_race.ROOT, omitted)))
        for package, source in (('./internal/lock', 'internal/lock/create_scope_test.go'),
                                ('./internal/snapshot', 'internal/snapshot/create_scope_test.go')):
            self.assertIn(package, macos_race.PLATFORM_PACKAGES)
            self.assertTrue(macos_race.TEST_FUNC.findall((macos_race.ROOT / source).read_text()))
        workflow = (macos_race.ROOT / '.github/workflows/checks.yml').read_text()
        self.assertIn('TestInitMemoryCreate(Admission|DefaultMissingReport|PlatformRefusal)$', workflow)

    def test_memory_config_reader_selection_and_omission_control(self):
        for source, patterns, prefix in (
                ('internal/config/memory_test.go', macos_race.UNIX_TEST_GLOBS['./internal/config'], 'TestCapturedConfigMemory'),
                ('cmd/looptender/memory_config_test.go', macos_race.CMD_TEST_GLOBS, 'TestMemoryInventoryConfig')):
            names = set(macos_race.TEST_FUNC.findall((macos_race.ROOT / source).read_text()))
            self.assertTrue(names)
            self.assertTrue(all(n.startswith(prefix) for n in names))
            selected = set(macos_race.collect_tests(macos_race.ROOT, patterns))
            self.assertLessEqual(names, selected)
            omitted = tuple(p for p in patterns if p != source)
            self.assertFalse(names & set(macos_race.collect_tests(macos_race.ROOT, omitted)))
        workflow = (macos_race.ROOT / '.github/workflows/checks.yml').read_text()
        self.assertIn('^(TestCapturedConfig|TestMemoryInventory)', workflow)
        for source in ('cmd/looptender/memory_config.go', 'internal/config/memory.go'):
            self.assertTrue(ci_plan.needs_macos_race([source]))

    def test_memory_setup_selection_and_omission_control(self):
        source = 'cmd/looptender/memory_setup_inventory_test.go'
        names = set(macos_race.TEST_FUNC.findall((macos_race.ROOT / source).read_text()))
        self.assertTrue(names, 'setup fixture inventory is empty')
        self.assertTrue(all(name.startswith('TestMemoryInventorySetup') for name in names))
        self.assertIn(source, macos_race.CMD_TEST_GLOBS)
        self.assertLessEqual(names, set(macos_race.collect_tests(
            macos_race.ROOT, macos_race.CMD_TEST_GLOBS)))
        omitted = tuple(p for p in macos_race.CMD_TEST_GLOBS if p != source)
        self.assertFalse(names & set(macos_race.collect_tests(macos_race.ROOT, omitted)))
        workflow = (macos_race.ROOT / '.github/workflows/checks.yml').read_text()
        self.assertIn('^(TestCapturedConfig|TestMemoryInventory)', workflow)


    def test_telegram_refresh_selection_and_omission_control(self):
        source = 'cmd/looptender/telegram_refresh_test.go'
        names = set(macos_race.TEST_FUNC.findall((macos_race.ROOT / source).read_text()))
        self.assertTrue(names)
        self.assertTrue(all(name.startswith('TestTelegramRefresh') for name in names))
        self.assertLessEqual(names, set(macos_race.collect_tests(
            macos_race.ROOT, macos_race.CMD_TEST_GLOBS)))
        omitted = tuple(p for p in macos_race.CMD_TEST_GLOBS if p != source)
        self.assertFalse(names <= set(macos_race.collect_tests(macos_race.ROOT, omitted)))
        self.assertIn('./internal/telegram', macos_race.PLATFORM_PACKAGES)
        self.assertTrue(ci_plan.needs_macos_race(['internal/telegram/status_refresh.go']))

    def test_current_tree_is_covered(self):
        count = macos_race.verify_coverage()
        self.assertGreater(count, 100)

    def test_memory_dependency_selection(self):
        validate_memory_dependency_selection(
            macos_race.UNIX_TEST_GLOBS['./internal/config'], macos_race.CMD_TEST_GLOBS)

    def test_memory_dependency_selection_requires_each_source(self):
        config_globs = macos_race.UNIX_TEST_GLOBS['./internal/config']
        cmd_globs = macos_race.CMD_TEST_GLOBS
        for source, patterns in (
                ('internal/config/load_captured_test.go', config_globs),
                ('cmd/looptender/memory_inventory_test.go', cmd_globs)):
            self.assertIn(source, patterns)
            omitted = tuple(p for p in patterns if p != source)
            with self.subTest(source=source), self.assertRaises(AssertionError):
                validate_memory_dependency_selection(
                    omitted if patterns is config_globs else config_globs,
                    omitted if patterns is cmd_globs else cmd_globs)

    def test_strict_admission_selection(self):
        validate_strict_admission_selection(macos_race.UNIX_TEST_GLOBS, macos_race.CMD_TEST_GLOBS)
        for package in ('./internal/textfile', './internal/config'):
            self.assertNotIn(package, macos_race.PLATFORM_PACKAGES)

    def test_strict_textfile_ready_path_selects_macos(self):
        for source in ('internal/textfile/read.go', 'internal/textfile/read_private_test.go'):
            with self.subTest(source=source):
                planned = ci_plan.plan('pull_request', 'false', lambda: None, lambda: [source])
                self.assertEqual((planned[0], planned[1], planned[3]),
                                 (ci_plan.UBUNTU_ONLY, False, ci_plan.FULL))
                self.assertTrue(planned[4]['run_macos_race'])
                self.assertTrue(planned[4]['run_race'])
                self.assertTrue(planned[4]['run_windows'])

    def test_strict_admission_selection_requires_each_source(self):
        for source, package in (
                ('internal/textfile/read_private_test.go', './internal/textfile'),
                ('internal/config/load_captured_private_test.go', './internal/config'),
                ('cmd/looptender/memory_inventory_admission_test.go', './cmd/looptender')):
            subsets = dict(macos_race.UNIX_TEST_GLOBS)
            cmd_globs = macos_race.CMD_TEST_GLOBS
            patterns = cmd_globs if package == './cmd/looptender' else subsets[package]
            self.assertIn(source, patterns)
            omitted = tuple(p for p in patterns if p != source)
            if package == './cmd/looptender':
                cmd_globs = omitted
            else:
                subsets[package] = omitted
            with self.subTest(source=source), self.assertRaises(AssertionError) as caught:
                validate_strict_admission_selection(subsets, cmd_globs)
            self.assertIn(source, str(caught.exception))

    def test_all_macos_race_packages_are_in_ci_plan(self):
        covered = set(macos_race.PLATFORM_PACKAGES) | set(macos_race.UNIX_TEST_GLOBS)
        for pkg in sorted(covered):
            prefix = pkg.removeprefix('./') + '/'
            if not prefix.startswith(ci_plan.MACOS_SENSITIVE_INTERNAL):
                self.assertNotIn(pkg, macos_race.PLATFORM_PACKAGES)
                patterns = macos_race.UNIX_TEST_GLOBS[pkg]
                self.assertTrue(patterns)
                for source in patterns:
                    self.assertIn(source, ci_plan.MACOS_SENSITIVE_FILES)
                    self.assertTrue(ci_plan.needs_macos_checks([source]))
                    self.assertTrue(ci_plan.needs_macos_race([source]))

    def test_collect_tests_excludes_non_darwin_build_tags_and_suffixes(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            cmd = root / 'cmd/looptender'
            cmd.mkdir(parents=True)
            (cmd / 'service_darwin_test.go').write_text('package main\nfunc TestDarwinOnly(t *testing.T) {}\n')
            (cmd / 'service_binding_linux_test.go').write_text('//go:build linux\n\npackage main\nfunc TestLinuxTagged(t *testing.T) {}\n')
            (cmd / 'service_linux_test.go').write_text('package main\nfunc TestLinuxSuffix(t *testing.T) {}\n')
            (cmd / 'service_windows_test.go').write_text('package main\nfunc TestWindowsSuffix(t *testing.T) {}\n')
            (cmd / 'control_freeze_other_test.go').write_text('//go:build !darwin && !linux\n\npackage main\nfunc TestNotDarwinOrLinux(t *testing.T) {}\n')
            (cmd / 'control_freeze_test.go').write_text('//go:build darwin || linux\n\npackage main\nfunc TestDarwinOrLinux(t *testing.T) {}\n')
            (cmd / 'service_cgo_test.go').write_text('//go:build darwin && cgo\n\npackage main\nfunc TestDarwinCgo(t *testing.T) {}\n')
            (cmd / 'service_nocgo_test.go').write_text('//go:build linux || (darwin && !cgo)\n\npackage main\nfunc TestDarwinNoCgo(t *testing.T) {}\n')
            (cmd / 'service_test.go').write_text('package main\nfunc TestPortableService(t *testing.T) {}\n')
            got = macos_race.collect_tests(root, macos_race.CMD_TEST_GLOBS)
            self.assertEqual(got, ['TestDarwinCgo', 'TestDarwinOnly', 'TestDarwinOrLinux', 'TestPortableService'])

    def test_uncovered_darwin_file_or_guard_fails(self):
        samples = [
            ('internal/newpkg/feature_darwin.go', 'package newpkg\n'),
            ('internal/newpkg/feature.go', '//go:build darwin || linux\n\npackage newpkg\n'),
            ('internal/newpkg/guard.go', 'package newpkg\nimport "runtime"\nfunc f() bool { return runtime.GOOS != "darwin" }\n'),
        ]
        for rel, body in samples:
            with self.subTest(rel=rel), tempfile.TemporaryDirectory() as tmp:
                root = Path(tmp)
                (root / 'cmd/looptender').mkdir(parents=True)
                (root / 'cmd/looptender/service_darwin_test.go').write_text('package main\nfunc TestFoo(t *testing.T) {}\n')
                target = root / rel
                target.parent.mkdir(parents=True)
                target.write_text(body)
                with self.assertRaisesRegex(ValueError, 'internal/newpkg'):
                    macos_race.verify_coverage(root)

    def test_uncovered_cmd_darwin_guard_test_fails(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / 'cmd/looptender').mkdir(parents=True)
            (root / 'cmd/looptender/service_darwin_test.go').write_text('package main\nfunc TestFoo(t *testing.T) {}\n')
            (root / 'cmd/looptender/extra_guard_test.go').write_text(
                'package main\nimport ("runtime"; "testing")\nfunc TestExtra(t *testing.T) { if runtime.GOOS != "darwin" { t.Skip() } }\n')
            with self.assertRaisesRegex(ValueError, 'extra_guard_test.go'):
                macos_race.verify_coverage(root)

    def test_test2json_verification_requires_exact_start_and_finish(self):
        with tempfile.TemporaryDirectory() as tmp:
            log = Path(tmp) / 'out.jsonl'
            good = [
                {'Action': 'run', 'Test': 'TestOne'},
                {'Action': 'pass', 'Test': 'TestOne'},
                {'Action': 'run', 'Test': 'TestTwo'},
                {'Action': 'skip', 'Test': 'TestTwo'},
            ]
            log.write_text(''.join(json.dumps(e) + '\n' for e in good))
            macos_race.verify_test2json_execution(log, ['TestOne', 'TestTwo'])
            log.write_text(''.join(json.dumps(e) + '\n' for e in good[:2]))
            with self.assertRaises(ValueError):
                macos_race.verify_test2json_execution(log, ['TestOne', 'TestTwo'])

    def test_command_tests_split_into_disjoint_balanced_shares(self):
        names = macos_race.collect_tests(macos_race.ROOT, macos_race.CMD_TEST_GLOBS)
        shares = macos_race.split_command_tests(names)
        self.assertEqual(len(shares), 3)
        self.assertEqual(sorted(sum(shares, [])), sorted(names))
        self.assertEqual(sum(len(share) for share in shares), len(set(names)))
        self.assertLessEqual(max(map(len, shares)) - min(map(len, shares)), 1)
        self.assertEqual(shares, macos_race.split_command_tests(list(reversed(names))))
        self.assertEqual(macos_race.split_command_tests(['TestB', 'TestD', 'TestA', 'TestC']), [['TestA', 'TestD'], ['TestB'], ['TestC']])

    def test_the_known_slow_tests_exist_and_run_in_different_shares(self):
        names = macos_race.command_tests()
        shares = macos_race.split_command_tests(names)
        macos_race.verify_command_shares(names, shares)
        macos_race.verify_slow_command_tests(names, shares)
        slow = macos_race.SLOW_COMMAND_TESTS
        self.assertEqual(len(set(slow)), len(slow))
        self.assertLessEqual(set(slow), set(names))
        where = [index for name in slow for index, share in enumerate(shares) if name in share]
        self.assertEqual(len(where), len(slow))
        self.assertEqual(len(set(where)), len(slow))
        self.assertLessEqual(max(map(len, shares)) - min(map(len, shares)), 1)

    def test_slow_tests_are_dealt_out_first_and_the_rest_by_name(self):
        names = ['TestE', 'TestA', 'TestB', 'TestC', 'TestD', 'TestF']
        shares = macos_race.split_command_tests(names, slow=('TestA', 'TestD', 'TestGone'))
        self.assertEqual(shares, [['TestA', 'TestC'], ['TestD', 'TestE'], ['TestB', 'TestF']])

    def test_shares_that_do_not_hold_each_test_once_are_refused(self):
        names = ['TestA', 'TestB']
        macos_race.verify_command_shares(names, [['TestA'], ['TestB']])
        for shares, wrong in (([['TestA'], []], 'TestB'), ([['TestA', 'TestB'], ['TestA']], 'TestA'), ([['TestA', 'TestB'], ['TestC']], 'TestC')):
            with self.subTest(shares=shares), self.assertRaisesRegex(ValueError, 'exactly one.*' + wrong):
                macos_race.verify_command_shares(names, shares)

    def test_slow_tests_that_are_gone_or_share_a_share_are_refused(self):
        with self.assertRaisesRegex(ValueError, 'named TestGone'):
            macos_race.verify_slow_command_tests(['TestA'], [['TestA']], slow=('TestA', 'TestGone'))
        with self.assertRaisesRegex(ValueError, 'in one share'):
            macos_race.verify_slow_command_tests(['TestA', 'TestB'], [['TestA', 'TestB'], []], slow=('TestA', 'TestB'))

    def run_shares(self, names, behave):
        calls = []

        def fake_run(argv, cwd, stdout, stderr):
            selected = re.fullmatch(r'-test\.run=\^\((.*)\)\$', argv[-1])[1].split('|')
            calls.append((argv, selected))
            return types.SimpleNamespace(returncode=behave(len(calls), selected, stdout))

        with tempfile.TemporaryDirectory() as tmp, contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
            lines = macos_race.run_command_shares(Path(tmp), 'command.test', Path(tmp), names, run=fake_run)
        return calls, lines

    @staticmethod
    def finish(names, stdout, elapsed=1.5):
        for name in names:
            stdout.write(json.dumps({'Action': 'run', 'Test': name}) + '\n')
            stdout.write(json.dumps({'Action': 'pass', 'Test': name, 'Elapsed': elapsed}) + '\n')
        stdout.flush()

    def test_each_command_share_runs_once_under_its_own_limit(self):
        names = ['TestFive', 'TestFour', 'TestOne', 'TestSix', 'TestThree', 'TestTwo']

        def behave(call, selected, stdout):
            self.finish(selected, stdout)
            return 0

        calls, lines = self.run_shares(names, behave)
        self.assertEqual([selected for _, selected in calls], [['TestFive', 'TestSix'], ['TestFour', 'TestThree'], ['TestOne', 'TestTwo']])
        for argv, _ in calls:
            self.assertIn('-test.timeout=480s', argv)
            self.assertEqual(sum(a.startswith('-test.timeout') for a in argv), 1)
        self.assertEqual(len(lines), 3)
        self.assertIn('share 3 of 3: 2 tests', lines[2])
        self.assertIn('of its 480s limit', lines[2])
        self.assertIn('slowest: TestOne 2s, TestTwo 2s', lines[2])

    def test_a_failing_or_timed_out_command_share_fails_the_suite(self):
        def behave(call, selected, stdout):
            self.finish(selected[:1] if call == 2 else selected, stdout)
            return 1 if call == 2 else 0

        with self.assertRaisesRegex(RuntimeError, 'share 2 of 3'):
            self.run_shares(['TestFive', 'TestFour', 'TestOne', 'TestSix', 'TestThree', 'TestTwo'], behave)

    def test_a_command_share_that_skips_a_selected_test_fails_the_suite(self):
        def behave(call, selected, stdout):
            self.finish(selected[:1], stdout)
            return 0

        with self.assertRaises(ValueError):
            self.run_shares(['TestFive', 'TestFour', 'TestOne', 'TestSix', 'TestThree', 'TestTwo'], behave)

    def test_an_empty_command_share_fails_the_suite(self):
        with self.assertRaisesRegex(ValueError, 'has no tests'):
            self.run_shares(['TestOne'], lambda call, selected, stdout: 0)

    def test_slowest_tests_are_listed_longest_first_without_subtests(self):
        with tempfile.TemporaryDirectory() as tmp:
            log = Path(tmp) / 'out.jsonl'
            events = [
                {'Action': 'pass', 'Test': 'TestQuick', 'Elapsed': 0.2},
                {'Action': 'pass', 'Test': 'TestSlow', 'Elapsed': 61.0},
                {'Action': 'pass', 'Test': 'TestSlow/part', 'Elapsed': 60.0},
                {'Action': 'skip', 'Test': 'TestMiddle', 'Elapsed': 4.0},
            ]
            log.write_text('not json\n' + ''.join(json.dumps(e) + '\n' for e in events))
            self.assertEqual(macos_race.slowest_tests(log, 2), [('TestSlow', 61.0), ('TestMiddle', 4.0)])


if __name__ == '__main__':
    unittest.main()
