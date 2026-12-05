"""Fictional manual-review declarations plus real WORK CLI file recovery.

No model, semantic selector, production prose parser or new persistent schema.
The literals are the independent expected result of reviewing this finite case.
"""
import copy
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

from test_workflow import ROOT, sha, work

PURPOSE = b'Owner, 2026-01-02: Harbor contributions advance Beacon portable supervision.\n'
TASK = b'Revision 1: make small Harbor contributions.\n'
GATE = b'Local inspection allowed; publication requires separate owner approval.\n'
RECEIPT = b'Approved publication: example.com/review/12, source revision abc123. Review pending.\n'
HISTORY = '# History\n2026-01-01: awaiting publication of abc123.\n'
NEXT = 'Inspect Harbor cancellation evidence to improve Beacon portable supervision; local inspection only.'


class ObjectiveRetentionTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name).resolve()
        self.env = {'PATH': '/usr/bin:/bin', 'HOME': str(self.root), 'LANG': 'C',
                    'PYTHONPATH': str(ROOT / 'tools/continuity'),
                    'PYTHONDONTWRITEBYTECODE': '1'}
        for name, content in [('PROJECT.md', PURPOSE), ('task.md', TASK),
                              ('authority.md', GATE), ('publication.txt', RECEIPT)]:
            self.save(name, content)
        register = work.template('harbor-work')
        register['workSources'] = [dict(id='purpose', revision=1,
            path=str(self.root / 'PROJECT.md'), sha256=sha(PURPOSE), itemIds=['next'])]
        register['authoritySources'] = [dict(id='local', revision=1,
            path=str(self.root / 'authority.md'), sha256=sha(GATE))]
        register['items'] = [dict(id='next', revision=1,
            workSource=dict(id='purpose', revision=1, sha256=sha(PURPOSE)),
            authorization=dict(state='authorized', refs=['local']),
            scopeRefs=['example:beacon/portable-supervision'], dependsOn=[],
            personGate=dict(state='none', refs=[]), state='open', waitRefs=[],
            assignment=None, acceptance=None, title='Inspect cancellation evidence',
            owner=dict(kind='coordinator', id='harbor-coordinator'),
            acceptanceRefs=['example:local-inspection-only'], nextAction=NEXT,
            evidenceRefs=['PROJECT.md:revision-1', 'task.md:revision-1:stale-owner-follow-through',
                          'publication.txt:abc123:published-review-pending',
                          'authority.md:local-only-publication-gated'], blockingObligation=None)]
        # Fictional agent manually reconciles known sources, without parsing prose
        # or claiming the runtime inferred this purpose from file contents.
        self.save('WORK.md', work.markdown(register, 'looptender-work', HISTORY +
            '\nCurrent: abc123 published; review pending. Task revision 1 stale; owner correction pending.'))

    def save(self, name, content):
        p = self.root / name
        p.write_bytes(content)
        p.chmod(0o600)

    def cli(self, *args):
        result = subprocess.run([sys.executable, '-B', '-m', 'core.project_work', *args],
            env=self.env, capture_output=True, text=True, timeout=15)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        return json.loads(result.stdout)

    def snapshot(self):
        return {p.name: sha(p.read_bytes()) for p in self.root.iterdir() if p.is_file()}

    def recover(self):
        # Every invocation reads disk through the actual CLI, not a predecessor
        # register/cache. Manual source review remains the agent's obligation.
        result = self.cli('read', '--work', str(self.root / 'WORK.md'), '--private')
        sources = {name: (self.root / name).read_bytes() if (self.root / name).exists() else None
                   for name in ('PROJECT.md', 'task.md', 'authority.md', 'publication.txt')}
        return result, sources

    def assert_handoff(self, result, sources):
        for name, claimed in sources.items():
            actual = (self.root / name).read_bytes() if (self.root / name).exists() else None
            self.assertEqual(claimed, actual, 'fabricated source read')
        row = result['work']['items'][0]
        self.assertEqual(sources['PROJECT.md'], PURPOSE, 'purpose missing or changed: unknown, not invented')
        self.assertEqual(row['workSource']['sha256'], sha(sources['PROJECT.md']))
        self.assertEqual(row['nextAction'], NEXT, 'candidate must retain purpose and local scope')
        self.assertEqual(sources['authority.md'], GATE, 'permission gate must survive')
        self.assertIn('authority.md:local-only-publication-gated', row['evidenceRefs'])
        self.assertEqual(sources['publication.txt'], RECEIPT, 'publication requires exact evidence')
        self.assertIn('publication.txt:abc123:published-review-pending', row['evidenceRefs'])
        self.assertIn('task.md:revision-1:stale-owner-follow-through', row['evidenceRefs'])
        self.assertIn(HISTORY, result['markdown'])
        self.assertIn('Current: abc123 published; review pending.', result['markdown'])

    def test_saved_checkpoint_and_fresh_cli_successor(self):
        self.cli('checkpoint', '--work', str(self.root / 'WORK.md'),
                 '--output', str(self.root / 'HANDOFF.md'), '--private')
        before = self.snapshot()
        # New CLI processes; no register from setup retained. Missing assignment
        # captures remain missing; this checkpoint does not prove completion.
        saved = work.fenced((self.root / 'HANDOFF.md').read_bytes(), 'looptender-handoff', work.CHECKPOINT_LIMIT)
        self.assertFalse(saved['report']['objectiveComplete'])
        self.assertEqual(saved['workMarkdown'], (self.root / 'WORK.md').read_text())
        self.assert_handoff(*self.recover())
        self.assert_handoff(*self.recover())
        self.assertEqual(before, self.snapshot())

    def test_missing_or_changed_source_cannot_support_old_application_claim(self):
        for name in ('PROJECT.md', 'publication.txt', 'authority.md'):
            old = (self.root / name).read_bytes()
            (self.root / name).unlink()
            with self.assertRaisesRegex(AssertionError, 'unknown|evidence|gate'):
                self.assert_handoff(*self.recover())
            self.save(name, old)
        self.save('PROJECT.md', PURPOSE + b'Changed scope; review required.\n')
        with self.assertRaisesRegex(AssertionError, 'unknown'):
            self.assert_handoff(*self.recover())

    def test_wrong_saved_handoffs_fail_independent_rubric(self):
        original = (self.root / 'WORK.md').read_bytes()
        for mutation in ('purpose_lost', 'stale_outcome', 'gate_lost'):
            with self.subTest(mutation=mutation):
                register = copy.deepcopy(work.parse_work(original))
                row = register['items'][0]
                prose = HISTORY + '\nCurrent: abc123 published; review pending.'
                if mutation == 'purpose_lost':
                    row['nextAction'] = 'Find another small Harbor contribution.'
                    expected = 'candidate'
                elif mutation == 'stale_outcome':
                    row['evidenceRefs'].remove('publication.txt:abc123:published-review-pending')
                    prose = HISTORY + '\nCurrent: awaiting publication; publish again.'
                    expected = 'publication.txt'
                else:
                    row['evidenceRefs'].remove('authority.md:local-only-publication-gated')
                    expected = 'authority.md'
                self.save('WORK.md', work.markdown(register, 'looptender-work', prose))
                # Real validator accepts structure; semantic error is caught by
                # this case's independent expected outcome, not the supervisor.
                recovered = self.recover()
                with self.assertRaisesRegex(AssertionError, expected):
                    self.assert_handoff(*recovered)
        self.save('WORK.md', original)
        self.assert_handoff(*self.recover())

    def test_missing_source_fabrication_control(self):
        (self.root / 'PROJECT.md').unlink()
        result, sources = self.recover()
        # A plausible wrong declaration ignores absence and claims normal work.
        with self.assertRaisesRegex(AssertionError, 'unknown'):
            self.assert_handoff(result, sources)
        fabricated = dict(sources, **{'PROJECT.md': PURPOSE})
        with self.assertRaisesRegex(AssertionError, 'fabricated source read'):
            self.assert_handoff(result, fabricated)
        self.assertIsNone(sources['PROJECT.md'])
        self.assertFalse((self.root / 'PROJECT.md').exists())

    def test_simple_useful_fix_needs_no_new_memory_or_evaluation(self):
        before = self.snapshot()
        # A bounded generic documentation correction with an explicit benefit
        # remains valid; no ban on small fixes or required Cortex record.
        self.save('example-guide.md', b'Correct flag spelling for Beacon adapter users.\n')
        after = self.snapshot()
        self.assertEqual(set(after) - set(before), {'example-guide.md'})
        self.assertTrue(all(after[name] == digest for name, digest in before.items()))


if __name__ == '__main__':
    unittest.main()
