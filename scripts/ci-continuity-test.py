"""Verify execution and refusal, without duplicating continuity product cases."""
import importlib.util
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('ci_continuity', Path(__file__).with_name('ci-continuity.py'))
runner = importlib.util.module_from_spec(spec)
spec.loader.exec_module(runner)


class RunnerTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name).resolve()

    def run_fixture(self, text, pattern='test_example.py'):
        (self.root / 'test_example.py').write_text(text)
        return runner.run_suite(self.root, pattern)

    def test_executes_fixture_in_isolated_environment(self):
        code = '''import os, pathlib, unittest
class Example(unittest.TestCase):
    def test_runs(self):
        assert not any(k in os.environ for k in ('BB_CLI', 'BB_THREAD_ID', 'OPENAI_API_KEY', 'PYTHONPATH', 'KEEPGOING_TEST_BINARY'))
        assert 'fictional-poison' not in str(dict(os.environ))
        pathlib.Path(__file__).with_name('executed.txt').write_text('executed')
'''
        with patch.dict('os.environ', {k: 'fictional-poison' for k in
                        ('BB_CLI', 'BB_THREAD_ID', 'OPENAI_API_KEY', 'PYTHONPATH', 'KEEPGOING_TEST_BINARY')}):
            self.assertEqual(self.run_fixture(code), 0)
        self.assertEqual((self.root / 'executed.txt').read_text(), 'executed')

    def test_assertion_failure_propagates(self):
        self.assertNotEqual(self.run_fixture('''import unittest
class Example(unittest.TestCase):
    def test_fail(self): self.fail('fictional failure')
'''), 0)

    def test_import_failure_propagates(self):
        self.assertNotEqual(self.run_fixture('raise RuntimeError("fictional import failure")\n'), 0)

    def test_missing_pattern_fails(self):
        self.assertNotEqual(self.run_fixture('import unittest\n', 'test_absent.py'), 0)

    def test_entirely_skipped_suite_fails(self):
        self.assertNotEqual(self.run_fixture('''import unittest
@unittest.skip('fictional unsupported fixture')
class Example(unittest.TestCase):
    def test_skipped(self): pass
'''), 0)

    def test_timeout_fails(self):
        with patch.object(runner.subprocess, 'run', side_effect=subprocess.TimeoutExpired('fictional', 120)):
            self.assertNotEqual(runner.run_suite(self.root, 'test_*.py'), 0)

    def test_interpreter_failure_fails(self):
        with patch.object(runner.subprocess, 'run', side_effect=OSError('fictional unavailable interpreter')):
            self.assertNotEqual(runner.run_suite(self.root, 'test_*.py'), 0)

    def test_main_stops_after_first_failure(self):
        with patch.object(runner, 'run_suite', return_value=1) as call:
            self.assertNotEqual(runner.main(), 0)
        self.assertEqual(call.call_count, 1)

    def test_main_executes_every_existing_suite(self):
        with patch.object(runner, 'run_suite', return_value=0) as call:
            self.assertEqual(runner.main(), 0)
        self.assertEqual(call.call_args_list, [unittest.mock.call(runner.ROOT / path, pattern)
                                            for path, pattern in runner.SUITES])
        self.assertEqual(len(runner.SUITES), 4)

    def test_unsupported_platform_refuses(self):
        with patch.object(runner.sys, 'platform', 'win32'), patch.object(runner, 'run_suite') as call:
            self.assertNotEqual(runner.main(), 0)
        call.assert_not_called()


if __name__ == '__main__':
    unittest.main()
