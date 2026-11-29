#!/usr/bin/env python3
"""Run existing standalone continuity suites without a BB or package-manager runner."""
from pathlib import Path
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
    ('tools/coordinator-workflow', 'test_project_work.py'),
    ('tools/coordinator-workflow', 'test_coverage.py'),
    ('tools/coordinator-workflow', 'test_extraction.py'),
)
CHILD = r'''
import sys, unittest
suite = unittest.defaultTestLoader.discover(sys.argv[1], pattern=sys.argv[2])
if suite.countTestCases() == 0:
    sys.exit('continuity tests: empty discovery')
result = unittest.TextTestRunner(verbosity=2).run(suite)
if result.testsRun == len(result.skipped):
    sys.exit('continuity tests: every test skipped')
sys.exit(0 if result.wasSuccessful() else 1)
'''


def run_suite(start, pattern):
    print(f'Continuity suite: {start.name}/{pattern}', flush=True)
    with tempfile.TemporaryDirectory(prefix='continuity-ci-') as temp:
        env = isolated_environment(Path(temp).resolve())
        try:
            result = subprocess.run(
                [sys.executable, '-I', '-B', '-c', CHILD, str(start), pattern],
                cwd=ROOT, env=env, timeout=120,
            )
        except (OSError, subprocess.TimeoutExpired):
            print('continuity tests: interpreter unavailable or suite timed out', file=sys.stderr)
            return 1
    return result.returncode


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
