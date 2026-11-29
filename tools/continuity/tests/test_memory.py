"""Fictional source-only memory inspection; no runtime or provider acceptance."""
import argparse
import copy
from datetime import datetime, timezone
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

from projection_test_support import projection
from continuity import memory
from test_projection import fixture
from test_entrypoint import TRAP


class Memory(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name).resolve()
        self.root.chmod(0o700)
        self.work, self.capture = fixture(self.root)
        self.capture['observedAt'] = datetime.now(timezone.utc).isoformat()
        self.wp = self.save('WORK.md', projection.work.markdown(self.work, 'looptender-work', '# Fictional'))
        self.capture['workSha256'] = projection.work.sha(self.wp.read_bytes())
        self.cp = self.save('capture.json', json.dumps(self.capture).encode())
        self.args = argparse.Namespace(operation='brief', work=str(self.wp), capture=None,
            previous=None, context=None, assignments=None, prior=None, private=True,
            max_bytes=memory.DEFAULT_BUDGET)

    def save(self, name, raw):
        path = self.root / name
        path.write_bytes(raw)
        path.chmod(0o600)
        return path

    def call(self, *args):
        return subprocess.run([sys.executable, '-I', '-B', '-c', TRAP,
            str(projection.HERE / 'memory.py'), *map(str, args)],
            env={'PATH': '/nonexistent'}, capture_output=True, text=True, timeout=10)

    def checkpoint(self):
        current, raw, report = projection.work.inspect(self.wp)
        value = {'version': 1, 'registerId': current['id'], 'revision': current['revision'],
                 'workSha256': projection.work.sha(raw), 'workMarkdown': raw.decode(), 'report': report}
        return self.save('HANDOFF.md', projection.work.markdown(value, 'looptender-handoff', '# Fictional checkpoint'))

    def test_expected_work_id_absent_valid_empty_and_mismatch(self):
        compatible = memory.produce(self.args)
        self.args.expect_work_id = self.work['id']
        self.assertEqual(compatible, memory.produce(self.args))
        for expected in ('', 'different_register', 'bad.id', 12):
            with self.subTest(expected=expected):
                self.args.expect_work_id = expected
                with self.assertRaisesRegex(memory.Refused, 'expected_work_identity'):
                    memory.produce(self.args)
        for expected in ('', 'different_register'):
            result = self.call('inspect', '--work', self.wp, '--expect-work-id', expected)
            self.assertEqual(result.returncode, 2)
            self.assertNotIn(str(self.wp), result.stdout + result.stderr)
            self.assertNotIn(self.work['id'], result.stdout + result.stderr)
            self.assertEqual(json.loads(result.stdout)['completion'], 'unavailable')

    def test_expected_work_id_checks_canonical_current_acquisition(self):
        self.args.expect_work_id = self.work['id']
        inspect = memory.work.inspect
        def changed(*args, **kwargs):
            current, raw, report = inspect(*args, **kwargs)
            current = copy.deepcopy(current)
            current['id'] = 'replaced_register'
            return current, raw, report
        # Same returned raw bytes: only the current canonical identity differs.
        # Identity must refuse here, before downstream consistency validation.
        with patch.object(memory.work, 'inspect', side_effect=changed):
            with self.assertRaisesRegex(memory.Refused, 'expected_work_identity'):
                memory.inspect_inputs(self.args)

    def test_complete_brief_exact_fields_and_deterministic(self):
        view, report, cap = memory.inspect_inputs(self.args)
        memory.verify_representation(view, self.work, None)
        result = memory.produce(self.args)
        memory.verify_brief(result['content'], view, report, cap)
        self.assertEqual(result, memory.produce(self.args))
        self.assertEqual(view['items'], sorted(self.work['items'], key=lambda r: r['id']))
        self.assertEqual(view['workHeader'], {k: v for k, v in self.work.items() if k != 'items'})
        self.assertFalse(result['objectiveComplete'])

    def test_removed_checkpoint_obligation_and_prior_source_retained(self):
        self.args.previous = str(self.checkpoint())
        old = copy.deepcopy(self.work)
        self.work['items'] = [r for r in self.work['items'] if r['id'] != 'independent']
        self.work['revision'] += 1
        self.wp.write_bytes(projection.work.markdown(self.work, 'looptender-work', '# Fictional'))
        view, report, cap = memory.inspect_inputs(self.args)
        self.assertEqual(view['previousRemoved'], [old['items'][2]])
        self.assertEqual(view['previousHeader'], {k: v for k, v in old.items() if k != 'items'})
        self.assertIn('unfinished_item_removed', {f['class'] for f in report['findings']})
        memory.verify_brief(memory.produce(self.args)['content'], view, report, cap)

    def test_representation_omission_substitution_and_critical_fields(self):
        expected = memory.representation(self.work, None)
        for mutate in ('omit', 'substitute', 'revision', 'authority', 'acceptance', 'owner'):
            with self.subTest(mutate=mutate):
                view = copy.deepcopy(expected)
                if mutate == 'omit': view['items'].pop()
                elif mutate == 'substitute': view['items'][-1] = view['items'][0]
                elif mutate == 'revision': view['items'][0]['revision'] += 1
                elif mutate == 'authority': view['items'][0]['authorization']['state'] = 'unknown'
                elif mutate == 'acceptance': view['items'][0]['acceptanceRefs'] = []
                else: view['items'][0]['owner'] = None
                with self.assertRaises(memory.Refused): memory.verify_representation(view, self.work, None)
        memory.verify_representation(expected, self.work, None)

    def test_rendered_omission_and_same_count_substitution_refuse(self):
        view, report, cap = memory.inspect_inputs(self.args)
        good = memory.render_brief(view, report, cap)
        a, b = map(memory.encoded, view['items'][:2])
        for bad in (good.replace(a + '\n', ''), good.replace(a + '\n', b + '\n')):
            with self.assertRaises(memory.Refused): memory.verify_brief(bad, view, report, cap)
        with patch.object(memory, 'render_brief', return_value=good.replace(a + '\n', b + '\n')):
            with self.assertRaises(memory.Refused): memory.produce(self.args)

    def test_escape_preserves_fields(self):
        self.work['items'][0]['title'] = 'Example "quote" \\n## fake heading ` fence'
        self.wp.write_bytes(projection.work.markdown(self.work, 'looptender-work', '# Fictional'))
        view, report, cap = memory.inspect_inputs(self.args)
        memory.verify_brief(memory.produce(self.args)['content'], view, report, cap)

    def test_capture_reuses_projection_and_preserves_holds(self):
        self.args.capture = str(self.cp)
        view, report, cap = memory.inspect_inputs(self.args)
        self.assertEqual(cap['ready'], ['independent'])
        self.assertEqual({r['id']: r['disposition'] for r in cap['items']}['author'], 'active')
        self.assertEqual({r['id']: r['disposition'] for r in cap['items']}['review'], 'dependency_waiting')
        for key in ('M3', 'BatchB', 'baseline', 'billing'):
            self.assertEqual({r['id']: r['disposition'] for r in cap['items']}[key], 'person_gated')
        self.assertEqual(cap['evidenceClass'], 'supplied_unattested_capture')
        self.assertEqual(cap['autoAction'], 'none')
        self.assertIn('"supplied_unattested_capture"', memory.produce(self.args)['content'])

    def test_missing_capture_and_version_change_not_readiness(self):
        self.args.operation = 'inspect'
        first = json.loads(memory.produce(self.args)['content'])
        self.assertIsNone(first['projection'])
        self.work['revision'] += 1
        self.wp.write_bytes(projection.work.markdown(self.work, 'looptender-work', '# Fictional'))
        second = json.loads(memory.produce(self.args)['content'])
        self.assertIsNone(second['projection'])
        self.assertEqual({f['class'] for f in first['inspection']['findings']},
                         {f['class'] for f in second['inspection']['findings']})

    def test_unknown_outcome_and_completed_hold_stay_distinct(self):
        self.capture['tasks']['independent']['outcome'] = 'unknown'
        self.capture['controls']['completed'] = True
        self.cp.write_text(json.dumps(self.capture))
        self.args.capture = str(self.cp)
        _, _, cap = memory.inspect_inputs(self.args)
        self.assertTrue(cap['runtimeHeld'])
        self.assertEqual(cap['ready'], [])
        self.assertTrue(any(f['rule'] == 'unknown_outcome' for f in cap['findings'].values()))
        self.assertEqual(cap['autoAction'], 'none')

    def test_closed_unaccepted_and_empty_not_complete(self):
        self.work['items'][2]['state'] = 'closed'
        self.wp.write_bytes(projection.work.markdown(self.work, 'looptender-work', '# Fictional'))
        view, report, _ = memory.inspect_inputs(self.args)
        self.assertIn('item_acceptance_unavailable', {f['class'] for f in report['findings']})
        self.assertEqual(next(r for r in view['items'] if r['id']=='independent'), self.work['items'][2])
        self.work['items'] = []
        self.wp.write_bytes(projection.work.markdown(self.work, 'looptender-work', '# Fictional'))
        self.assertFalse(memory.produce(self.args)['objectiveComplete'])

    def test_default_inspect_minimizes_private_rows(self):
        self.args.operation = 'inspect'; self.args.private = False
        payload = json.loads(memory.produce(self.args)['content'])
        self.assertIsNone(payload['representation']); self.assertIsNone(payload['projection'])
        self.assertNotIn('items', payload['inspection'])
        self.assertNotIn(str(self.root), json.dumps(payload))

    def test_read_only_detached_path_and_no_bb_dependency(self):
        before = {p.name: p.read_bytes() for p in self.root.iterdir()}
        result = self.call('brief', '--work', self.wp, '--private')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual(json.loads(result.stdout)['completion'], 'complete')
        self.assertEqual(before, {p.name: p.read_bytes() for p in self.root.iterdir()})

    def test_overflow_and_missing_input_emit_only_unavailable(self):
        for args in (('brief','--work',self.wp,'--private','--max-bytes','20'),
                     ('inspect','--work',self.root/'missing'),
                     ('brief','--work',self.wp),
                     ('inspect','--work',self.wp,'--prior',self.cp)):
            with self.subTest(args=args):
                result = self.call(*args)
                self.assertEqual(result.returncode, 2, result.stdout + result.stderr)
                report = json.loads(result.stdout)
                self.assertEqual(report['completion'], 'unavailable')
                self.assertNotIn('content', report)
                self.assertNotIn(str(self.root), result.stdout)

    def test_input_modes_symlinks_and_source_changes_refuse(self):
        self.wp.chmod(0o644)
        with self.assertRaises(memory.Refused): memory.produce(self.args)
        self.wp.chmod(0o600)
        real = self.wp.rename(self.root/'real')
        self.wp.symlink_to(real)
        with self.assertRaises((memory.Refused, OSError)): memory.produce(self.args)

    def test_prior_without_capture_and_unsupported_platform(self):
        self.args.prior = str(self.cp)
        with self.assertRaises(memory.Refused): memory.produce(self.args)
        self.args.prior = None
        with patch.object(sys, 'platform', 'win32'):
            with self.assertRaises(memory.Refused): memory.produce(self.args)


if __name__ == '__main__':
    unittest.main()
