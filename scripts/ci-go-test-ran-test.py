"""Regressions for ci-go-test-ran.py: a pinned pattern that matches nothing must fail."""
import importlib.util
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).with_name('ci-go-test-ran.py')
spec = importlib.util.spec_from_file_location('ran', SCRIPT)
ran = importlib.util.module_from_spec(spec)
spec.loader.exec_module(ran)


class RanTests(unittest.TestCase):
    def test_result_lines(self):
        self.assertTrue(ran.ran_any(['ok  \texample.com/a\t0.1s\n']))
        self.assertTrue(ran.ran_any(['ok  \texample.com/a\t0.1s [no tests to run]\n', 'ok  \texample.com/b\t0.2s\n']))
        self.assertFalse(ran.ran_any(['ok  \texample.com/a\t0.1s [no tests to run]\n']))
        self.assertFalse(ran.ran_any(['no result lines at all\n']))

    def run_go(self, pattern, expected=None):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            (root / 'go.mod').write_text('module example.com/fixture\n\ngo 1.24\n')
            (root / 'f_test.go').write_text("""
package fixture
import "testing"

func TestKept(t *testing.T) {
    t.Run("nested", func(t *testing.T) {})
}
func TestSkipped(t *testing.T) { t.Skip("unavailable") }
func TestBroken(t *testing.T) { t.Fatal("fixture failure") }
func TestCases(t *testing.T) {
    t.Parallel()
    t.Run("control.json/empty", func(t *testing.T) { t.Parallel() })
    t.Run("control.json/garbage Q", func(t *testing.T) { t.Parallel() })
    t.Run("control.json/skipped", func(t *testing.T) { t.SkipNow() })
}
""")
            env = os.environ.copy()
            if expected is not None:
                env['CI_GO_EXPECT_PASS'] = expected
            return subprocess.run([sys.executable, str(SCRIPT), 'go', 'test', '-v', '-count=1', '-run', pattern, '.'],
                                  cwd=root, env=env, capture_output=True, text=True)

    def test_real_go_pattern_that_matches_nothing_fails(self):
        ok = self.run_go('^(TestKept|TestGone)$')
        self.assertEqual(ok.returncode, 0, ok.stdout + ok.stderr)
        skipped = self.run_go('^TestSkipped$')
        self.assertEqual(skipped.returncode, 0, skipped.stdout + skipped.stderr)
        bad = self.run_go('^(TestRenamed|TestGone)$')
        self.assertEqual(bad.returncode, 1, bad.stdout + bad.stderr)
        self.assertIn('no test ran', bad.stderr)

    def test_named_completions(self):
        empty = 'TestCases/control.json/empty'
        garbage = 'TestCases/control.json/garbage_Q'
        for pattern, expected in [('^TestKept$', 'TestKept'),
                                  ('^TestKept$', 'TestKept/nested'),
                                  ('^TestCases$/^control[.]json$/^(empty|garbage_Q)$', garbage + ' ' + empty)]:
            with self.subTest(pattern=pattern):
                result = self.run_go(pattern, expected)
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                for name in expected.split():
                    self.assertIn('--- PASS: ' + name + ' ', result.stdout)

    def test_partial_skipped_or_extra_completions_fail(self):
        empty = 'TestCases/control.json/empty'
        gone = 'TestCases/control.json/gone'
        skipped = 'TestCases/control.json/skipped'
        for pattern, expected, name in [
                ('^TestKept$', 'TestKept TestGone', 'TestGone'),
                ('^TestSkipped$', 'TestSkipped', 'TestSkipped'),
                ('^TestCases$/^control[.]json$/^empty$', f'{empty} {gone}', gone),
                ('^TestCases$/^control[.]json$/^(empty|skipped)$', f'{empty} {skipped}', skipped),
                ('^TestCases$/^control[.]json$/^(empty|garbage_Q)$', empty, 'TestCases/control.json/garbage_Q')]:
            with self.subTest(pattern=pattern):
                result = self.run_go(pattern, expected)
                self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
                self.assertIn(name, result.stderr)

    def test_go_failure_takes_precedence(self):
        result = self.run_go('^TestBroken$', 'TestGone')
        self.assertEqual(result.returncode, 1)
        self.assertIn('fixture failure', result.stdout)
        self.assertNotIn('TestGone', result.stderr)


if __name__ == '__main__':
    unittest.main()
