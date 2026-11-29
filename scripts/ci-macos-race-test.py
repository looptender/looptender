"""Unit tests for scripts/ci-macos-race.py coverage and verification."""
import importlib.util
import json
from pathlib import Path
import tempfile
import unittest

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


class MacOSRaceTests(unittest.TestCase):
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

    def test_all_macos_race_packages_are_in_ci_plan(self):
        covered = set(macos_race.PLATFORM_PACKAGES) | set(macos_race.UNIX_TEST_GLOBS)
        for pkg in sorted(covered):
            prefix = pkg.removeprefix('./') + '/'
            self.assertIn(prefix, ci_plan.MACOS_SENSITIVE_INTERNAL)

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


if __name__ == '__main__':
    unittest.main()
