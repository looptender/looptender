#!/usr/bin/env python3
"""Run existing standalone continuity suites without a BB or package-manager runner."""
from pathlib import Path
import json
import subprocess
import sys
import tempfile

sys.dont_write_bytecode = True
ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / 'tools/coordinator-workflow'))
from fixture_environment import isolated_environment

# Separate interpreters keep the source package and archive compatibility imports
# isolated. Reuse the original tests, including the extraction/source parity cases.
SUITES = (
    ('tools/continuity/tests', 'test_*.py'),
    ('tools/cortex-continuity-pilot', 'test_*.py'),
    ('tools/coordinator-workflow', 'test_project_work.py'),
    ('tools/coordinator-workflow', 'test_coverage.py'),
    ('tools/coordinator-workflow', 'test_extraction.py'),
)
CHILD = r'''
import json, sys, unittest
suite = unittest.defaultTestLoader.discover(sys.argv[1], pattern=sys.argv[2])
if suite.countTestCases() == 0:
    sys.exit('continuity tests: empty discovery')
result = unittest.TextTestRunner(verbosity=2).run(suite)
if result.testsRun == len(result.skipped):
    sys.exit('continuity tests: every test skipped')
if not result.wasSuccessful():
    sys.exit(1)
# A zero exit during discovery/run must not be mistaken for completion.
with open(sys.argv[3], 'x', encoding='utf-8') as completed:
    json.dump({'version': 1, 'testsRun': result.testsRun,
               'skipped': len(result.skipped), 'successful': True}, completed)
'''


def completed_successfully(path):
    def unique_fields(pairs):
        value = dict(pairs)
        if len(value) != len(pairs):
            raise ValueError('duplicate completion field')
        return value

    try:
        with path.open('rb') as completed:
            raw = completed.read(513)
        if len(raw) > 512:
            return False
        value = json.loads(raw, object_pairs_hook=unique_fields)
        return (isinstance(value, dict)
                and set(value) == {'version', 'testsRun', 'skipped', 'successful'}
                and type(value['version']) is int and value['version'] == 1
                and type(value['testsRun']) is int and value['testsRun'] > 0
                and type(value['skipped']) is int and 0 <= value['skipped'] < value['testsRun']
                and value['successful'] is True)
    except (OSError, ValueError, UnicodeError):
        return False


def run_suite(start, pattern):
    print(f'Continuity suite: {start.name}/{pattern}', flush=True)
    with tempfile.TemporaryDirectory(prefix='continuity-ci-') as temp:
        env = isolated_environment(Path(temp).resolve())
        completion = Path(temp) / 'completed.json'
        try:
            result = subprocess.run(
                [sys.executable, '-I', '-B', '-c', CHILD, str(start), pattern, str(completion)],
                cwd=ROOT, env=env, timeout=120,
            )
        except (OSError, subprocess.TimeoutExpired):
            print('continuity tests: interpreter unavailable or suite timed out', file=sys.stderr)
            return 1
        if result.returncode != 0:
            return result.returncode
        if not completed_successfully(completion):
            print('continuity tests: missing or invalid completion evidence', file=sys.stderr)
            return 1
    return 0


def main():
    if sys.platform not in {'linux', 'darwin'}:
        print('continuity tests require Linux or macOS', file=sys.stderr)
        return 1
    for relative, pattern in SUITES:
        if run_suite(ROOT / relative, pattern) != 0:
            return 1
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
