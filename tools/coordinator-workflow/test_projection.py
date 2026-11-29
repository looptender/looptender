"""Keep the standalone projection regressions in the existing Python CI suite."""
from pathlib import Path
import subprocess
import sys
import unittest


class ProjectionSuite(unittest.TestCase):
    def test_standalone_projection(self):
        tests = Path(__file__).resolve().parents[1] / 'continuity/tests'
        result = subprocess.run(
            [sys.executable, '-B', '-m', 'unittest', 'discover', '-s', str(tests), '-v'],
            capture_output=True, text=True, timeout=90,
        )
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
