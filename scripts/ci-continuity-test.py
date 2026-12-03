"""Verify execution and refusal, without duplicating continuity product cases."""
import importlib.util
import json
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
        self.assertEqual(len(runner.SUITES), 5)
        self.assertIn(('tools/cortex-continuity-pilot', 'test_*.py'), runner.SUITES)

    def test_unsupported_platform_refuses(self):
        with patch.object(runner.sys, 'platform', 'win32'), patch.object(runner, 'run_suite') as call:
            self.assertNotEqual(runner.main(), 0)
        call.assert_not_called()

    def test_discovery_hook_exit_zero_refuses(self):
        self.assertNotEqual(self.run_fixture('def load_tests(*args):\n    raise SystemExit(0)\n'), 0)

    def test_module_os_exit_zero_refuses(self):
        self.assertNotEqual(self.run_fixture('import os\nos._exit(0)\n'), 0)

    def test_main_propagates_early_exit(self):
        for body in ('def load_tests(*args):\n    raise SystemExit(0)\n',
                     'import os\nos._exit(0)\n'):
            with self.subTest(body=body):
                (self.root / 'test_example.py').write_text(body)
                with patch.object(runner, 'SUITES', [(str(self.root), 'test_example.py')]):
                    self.assertNotEqual(runner.main(), 0)

    def test_partial_skip_with_executed_test_succeeds(self):
        self.assertEqual(self.run_fixture('''import unittest
class Example(unittest.TestCase):
    def test_runs(self): pass
    @unittest.skip('fictional unsupported fixture')
    def test_skips(self): pass
'''), 0)

    def child_with_record(self, raw, exit_code=0):
        # Exercise the actual parent subprocess/record path with fictional output.
        body = 'import pathlib, sys\n'
        if raw is not None:
            body += f'pathlib.Path(sys.argv[3]).write_bytes({raw!r})\n'
        return body + f'sys.exit({exit_code})\n'

    def test_missing_or_invalid_completion_refuses(self):
        valid = {'version': 1, 'testsRun': 2, 'skipped': 1, 'successful': True}
        records = [None, b'', b'{', b'\xff', b'[]', b'null',
                   b' ' * 513, json.dumps(valid).encode() + b'{}',
                   b'{"version":0,"version":1,"testsRun":2,"skipped":1,"successful":true}']
        for field, values in {
                'version': [0, 2, True, '1', None],
                'testsRun': [0, -1, True, '2', 2.0, None],
                'skipped': [-1, 2, 3, False, '1', 1.0, None],
                'successful': [False, 1, 'true', None]}.items():
            records.extend(json.dumps(dict(valid, **{field: value})).encode() for value in values)
            records.append(json.dumps({k: v for k, v in valid.items() if k != field}).encode())
        records.append(json.dumps(dict(valid, extra=True)).encode())
        records.append(json.dumps(valid).encode() + b' ' * 513)
        for raw in records:
            with self.subTest(raw=raw), patch.object(runner, 'CHILD', self.child_with_record(raw)):
                self.assertNotEqual(runner.run_suite(self.root, 'test_*.py'), 0)

    def test_valid_record_requires_successful_exit(self):
        record = b'{"version":1,"testsRun":1,"skipped":0,"successful":true}'
        for exit_code in (0, 1, 7):
            with self.subTest(exit_code=exit_code), patch.object(
                    runner, 'CHILD', self.child_with_record(record, exit_code)):
                self.assertEqual(runner.run_suite(self.root, 'test_*.py') == 0, exit_code == 0)

    def test_main_propagates_invalid_completion(self):
        with patch.object(runner, 'SUITES', [(str(self.root), 'test_*.py')]), patch.object(
                runner, 'CHILD', self.child_with_record(b'{}')):
            self.assertNotEqual(runner.main(), 0)


if __name__ == '__main__':
    unittest.main()
