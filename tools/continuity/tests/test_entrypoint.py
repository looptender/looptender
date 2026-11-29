"""Standalone source boundary: fictional files, no installed host or control calls."""
from datetime import datetime, timezone
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

from projection_test_support import projection
from test_projection import fixture

TRAP = r'''
import os, runpy, sys
violations = []
def audit(event, args):
    forbidden = event in {'subprocess.Popen', 'os.system', 'os.posix_spawn',
                          'os.remove', 'os.rename', 'os.mkdir', 'os.rmdir',
                          'os.link', 'os.symlink', 'os.chmod', 'os.truncate'}
    forbidden |= event.startswith('socket.')
    if event == 'open':
        forbidden |= bool(args[2] & (os.O_WRONLY | os.O_RDWR | os.O_CREAT | os.O_TRUNC))
    if event == 'import':
        forbidden |= args[0] in {'coordinator', 'coordinator_state', '_continuity'}
    if forbidden:
        violations.append(event)
        raise AssertionError('forbidden inspection operation: ' + event)
sys.addaudithook(audit)
sys.argv = sys.argv[1:]
code = 0
try:
    runpy.run_path(sys.argv[0], run_name='__main__')
except SystemExit as error:
    code = error.code
assert not violations, violations
assert not any(n in sys.modules for n in ('coordinator', 'coordinator_state', '_continuity'))
raise SystemExit(code)
'''


class Entrypoint(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name).resolve()
        self.root.chmod(0o700)
        self.work, self.capture = fixture(self.root)
        self.capture['observedAt'] = datetime.now(timezone.utc).isoformat()
        raw = projection.work.markdown(self.work, 'looptender-work', '# Fictional offline inputs')
        self.capture['workSha256'] = projection.work.sha(raw)
        self.wp = self.save('WORK.md', raw)
        self.cp = self.save('capture.json', self.capture)
        self.entry = projection.HERE / 'inspect_projection.py'

    def save(self, name, value):
        path = self.root / name
        path.write_bytes(value if isinstance(value, bytes) else json.dumps(value).encode())
        path.chmod(0o600)
        return path

    def call(self, *extra):
        return subprocess.run(
            [sys.executable, '-B', '-c', TRAP, str(self.entry),
             '--work', str(self.wp), '--capture', str(self.cp), *map(str, extra)],
            env={'PATH': '/nonexistent', 'PYTHONDONTWRITEBYTECODE': '1'},
            capture_output=True, text=True, timeout=5,
        )

    def test_detached_source_copy_has_no_plugin_dependency_or_writes(self):
        detached = self.root / 'source' / 'continuity'
        shutil.copytree(projection.HERE, detached, ignore=shutil.ignore_patterns('tests', '__pycache__'))
        self.entry = detached / 'inspect_projection.py'
        before = {str(p.relative_to(self.root)): p.read_bytes() for p in self.root.rglob('*') if p.is_file()}
        result = self.call('--trigger', 'handoff')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        receipt = json.loads(result.stdout)
        self.assertEqual(receipt['ready'], ['independent'])
        self.assertEqual(receipt['evidenceClass'], 'supplied_unattested_capture')
        self.assertEqual(before, {str(p.relative_to(self.root)): p.read_bytes() for p in self.root.rglob('*') if p.is_file()})

    def test_same_source_prior_keeps_occurrence_without_delivery(self):
        first = self.call('--trigger', 'handoff')
        self.assertEqual(first.returncode, 0, first.stderr)
        prior = self.save('prior.json', first.stdout.encode())
        result = self.call('--prior', prior, '--trigger', 'context_recovery')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        receipt = json.loads(result.stdout)
        self.assertFalse(any(f['notify'] for f in receipt['findings'].values()))
        self.assertEqual(receipt['digestDelivery'], 'not_attempted')
        self.assertEqual(receipt['autoAction'], 'none')

    def test_rule_drift_refuses_and_preserves_selected_history(self):
        first = self.call()
        self.assertEqual(first.returncode, 0, first.stderr)
        prior = json.loads(first.stdout)
        prior['evidence']['rules']['implementationSha256'] = '0' * 64
        path = self.save('prior.json', prior)
        before = path.read_bytes()
        result = self.call('--prior', path)
        self.assertEqual(result.returncode, 2)
        self.assertEqual(json.loads(result.stdout)['verdict'], 'cannot_assess')
        self.assertEqual(path.read_bytes(), before)

    def test_unknown_capture_is_not_production_readiness(self):
        self.capture.update(binding=None, tasks={}, capacity=None, execution='unknown')
        self.save('capture.json', self.capture)
        result = self.call()
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        receipt = json.loads(result.stdout)
        self.assertFalse(receipt['captureCurrent'])
        self.assertEqual(receipt['ready'], [])
        self.assertIsNone(receipt['avoidableCapacityUpperBound'])
        self.assertFalse(receipt['objectiveComplete'])

    def test_invalid_input_is_redacted_and_unchanged(self):
        self.save('capture.json', b'{"private-example": malformed')
        before = self.cp.read_bytes()
        result = self.call()
        self.assertEqual(result.returncode, 2)
        self.assertEqual(json.loads(result.stdout), {
            'version': 1, 'autoAction': 'none', 'verdict': 'cannot_assess',
            'reason': 'invalid_or_unavailable_input',
        })
        self.assertEqual(result.stderr, '')
        self.assertEqual(self.cp.read_bytes(), before)

    def test_nonregular_input_refuses_without_wait(self):
        self.cp.unlink()
        os.mkfifo(self.cp, 0o600)
        result = self.call()
        self.assertEqual(result.returncode, 2)
        self.assertEqual(json.loads(result.stdout)['verdict'], 'cannot_assess')

    def test_source_imports_canonical_modules(self):
        from continuity.core import project_work, coordinator_coverage, validation
        self.assertIs(projection.work, project_work)
        self.assertIs(projection.work.coverage, coordinator_coverage)
        self.assertIs(projection.digest, validation.digest)
        self.assertIs(projection.Refused, validation.Refused)

    def test_unknown_trigger_is_syntax_error(self):
        result = self.call('--trigger', 'dispatch')
        self.assertEqual(result.returncode, 2)
        self.assertEqual(result.stdout, '')
        self.assertIn('invalid choice', result.stderr)


if __name__ == '__main__':
    unittest.main()
