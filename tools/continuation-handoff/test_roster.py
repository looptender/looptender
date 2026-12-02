"""Offline direct-roster fixtures; coverage references are fictional declarations."""
import importlib.util
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().parents[2] / 'integrations/bb-plugin-keepgoing/skills/keepgoing/scripts/continuation_roster.py'
spec = importlib.util.spec_from_file_location('continuation_roster', SCRIPT)
audit = importlib.util.module_from_spec(spec)
spec.loader.exec_module(audit)
SOURCE, DEST = 'thr_example_source', 'thr_example_destination'


def snapshot(parent, *ids):
    return {'parentThreadId': parent, 'coverage': {
        'complete': True, 'includeHidden': True, 'includeArchived': True,
        'expectedCount': len(ids), 'evidenceRef': 'fixture:complete-snapshot'},
        'threads': [{'id': lane, 'parentThreadId': parent} for lane in ids]}


class RosterTest(unittest.TestCase):
    def baseline(self):
        return audit.capture(SOURCE, DEST, snapshot(SOURCE, 'thr_example_live', 'thr_example_archived'), snapshot(DEST, 'thr_example_existing'))

    def test_ordinary_and_already_migrated_noop(self):
        baseline = self.baseline()
        result = audit.verify(baseline, snapshot(SOURCE), snapshot(DEST, 'thr_example_live', 'thr_example_archived', 'thr_example_existing'))
        self.assertEqual(result['outcome'], 'verified')
        self.assertEqual(result['coverageAuthority'], 'untrusted_declarations_not_archival_authority')
        self.assertEqual(audit.verify(baseline, snapshot(SOURCE), snapshot(DEST, 'thr_example_live', 'thr_example_archived', 'thr_example_existing')), result)
        self.assertEqual(len(baseline['sourceLanes']), 2)

    def test_archived_lane_missing_after_migration_fails(self):
        before = snapshot(SOURCE, 'thr_example_live', 'thr_example_archived')
        before['threads'][1]['archivedAt'] = 42
        baseline = audit.capture(SOURCE, DEST, before, snapshot(DEST))
        self.assertEqual(baseline['sourceLanes'], ['thr_example_archived', 'thr_example_live'])
        result = audit.verify(baseline, snapshot(SOURCE), snapshot(DEST, 'thr_example_live'))
        self.assertEqual(result['outcome'], 'incomplete')
        self.assertEqual(result['missingDestinationLanes'], 1)

    def test_deleted_and_cross_provider_lanes_are_not_discarded(self):
        before = snapshot(SOURCE, 'thr_example_a', 'thr_example_b')
        before['threads'][0].update(archivedAt=42, providerId='codex')
        before['threads'][1].update(deletedAt=43, providerId='claude-code')
        baseline = audit.capture(SOURCE, DEST, before, snapshot(DEST))
        after = snapshot(DEST, 'thr_example_a', 'thr_example_b')
        after['threads'][1]['deletedAt'] = 43
        self.assertEqual(audit.verify(baseline, snapshot(SOURCE), after)['outcome'], 'incomplete')
        after['threads'][1]['deletedAt'] = None
        self.assertEqual(audit.verify(baseline, snapshot(SOURCE), after)['outcome'], 'verified')

    def test_unknown_reply_partial_recovery_and_destination_loss(self):
        partial = audit.verify(self.baseline(), snapshot(SOURCE, 'thr_example_archived'), snapshot(DEST, 'thr_example_live', 'thr_example_existing'))
        self.assertEqual(partial['outcome'], 'incomplete')
        self.assertEqual(partial['remainingSourceLanes'], 1)
        self.assertEqual(partial['missingDestinationLanes'], 1)
        self.assertEqual(audit.verify(self.baseline(), snapshot(SOURCE), snapshot(DEST, 'thr_example_live', 'thr_example_archived'))['outcome'], 'incomplete')
        self.assertEqual(audit.verify(self.baseline(), snapshot(SOURCE), snapshot(DEST))['missingDestinationLanes'], 3)

    def test_new_source_lane_blocks_even_when_baseline_moved(self):
        self.assertEqual(audit.verify(self.baseline(), snapshot(SOURCE, 'thr_example_new'), snapshot(DEST, 'thr_example_live', 'thr_example_archived', 'thr_example_existing'))['outcome'], 'incomplete')

    def test_missing_ambiguous_unbound_or_malformed_evidence_refuses(self):
        for rows in [None, {}, [None], [{'id': None}], [{'id': 'thr_example_a'}],
                     [{'id': 'thr_example_a', 'parentThreadId': None}],
                     [{'id': 'thr_example_a', 'parentThreadId': DEST}],
                     snapshot(SOURCE, SOURCE)['threads'], snapshot(SOURCE, 'thr_example_a', 'thr_example_a')['threads']]:
            value = snapshot(SOURCE)
            value['threads'] = rows
            if isinstance(rows, list):
                value['coverage']['expectedCount'] = len(rows)
            with self.subTest(rows=rows), self.assertRaises(ValueError):
                audit.capture(SOURCE, DEST, value, snapshot(DEST))
        with self.assertRaises(ValueError):
            audit.capture(SOURCE, DEST, snapshot(SOURCE, 'thr_example_a'), snapshot(DEST, 'thr_example_a'))
        with self.assertRaises(ValueError):
            audit.capture(SOURCE, SOURCE, snapshot(SOURCE), snapshot(SOURCE))
        for baseline in [None, {}, dict(self.baseline(), schemaVersion=True), dict(self.baseline(), extra=True)]:
            with self.assertRaises(ValueError):
                audit.verify(baseline, snapshot(SOURCE), snapshot(DEST))

    def test_array_length_is_never_completeness_evidence(self):
        for value in [[], None, {}, {'parentThreadId': SOURCE, 'threads': []}]:
            with self.assertRaises(ValueError):
                audit.capture(SOURCE, DEST, value, snapshot(DEST))
        for key, value in [('complete', False), ('includeHidden', False), ('includeArchived', False), ('expectedCount', 1), ('expectedCount', True), ('evidenceRef', '')]:
            bad = snapshot(SOURCE)
            bad['coverage'][key] = value
            with self.subTest(key=key, value=value), self.assertRaises(ValueError):
                audit.capture(SOURCE, DEST, bad, snapshot(DEST))
        # No guessed 200-row CLI cap. This is explicitly declared coverage;
        # the helper's separate byte/row limits protect its own resources only.
        large = snapshot(SOURCE, *(f'thr_example_{i}' for i in range(200)))
        self.assertEqual(len(audit.capture(SOURCE, DEST, large, snapshot(DEST))['sourceLanes']), 200)
        with self.assertRaises(ValueError):
            audit.capture(SOURCE, DEST, snapshot(SOURCE, *(f'thr_example_{i}' for i in range(audit.MAX_LANES + 1))), snapshot(DEST))
        with self.assertRaises(ValueError):
            audit.verify(self.baseline(), snapshot(SOURCE), [])

    def test_conflicting_after_rosters_refuse(self):
        for source, destination in [(snapshot(SOURCE, 'thr_example_live'), snapshot(DEST, 'thr_example_live')), (snapshot(SOURCE), snapshot(DEST, SOURCE)), (snapshot(SOURCE, DEST), snapshot(DEST))]:
            with self.assertRaises(ValueError):
                audit.verify(self.baseline(), source, destination)

    def test_relocated_cli_bounds_privacy_exit_codes_and_no_writes(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            relocated = root / 'packaged skill Café 漢字' / 'continuation_roster.py'
            relocated.parent.mkdir()
            shutil.copyfile(SCRIPT, relocated)
            source, destination, baseline = [root / name for name in ('source.json', 'destination.json', 'baseline.json')]
            source.write_text(json.dumps(snapshot(SOURCE, 'thr_example_live')))
            destination.write_text(json.dumps(snapshot(DEST)))
            def invoke(*args):
                return subprocess.run([sys.executable, '-B', str(relocated), *args], capture_output=True, text=True, timeout=5)
            common = ['--source-list', str(source), '--destination-list', str(destination)]
            before = invoke('capture', '--source', SOURCE, '--destination', DEST, *common)
            self.assertEqual(before.returncode, 0, before.stderr)
            baseline.write_text(before.stdout)
            args = ['verify', '--baseline', str(baseline), *common]
            self.assertEqual(invoke(*args).returncode, 1)
            source.write_text(json.dumps(snapshot(SOURCE)))
            destination.write_text(json.dumps(snapshot(DEST, 'thr_example_live')))
            files_before = {p: p.read_bytes() for p in root.iterdir() if p.is_file()}
            verified = invoke(*args)
            self.assertEqual(verified.returncode, 0, verified.stderr)
            self.assertEqual({p: p.read_bytes() for p in root.iterdir() if p.is_file()}, files_before)
            for data in ['{"id":1,"id":2}', 'x' * (audit.LIMIT + 1), '[{"id":"private-untrusted-text"}]', 'null']:
                source.write_text(data)
                result = invoke(*args)
                self.assertEqual(result.returncode, 1)
                self.assertEqual(json.loads(result.stdout)['outcome'], 'unavailable')
                self.assertNotIn('private-untrusted-text', result.stdout + result.stderr)
                self.assertNotIn(str(root), result.stdout + result.stderr)


if __name__ == '__main__':
    unittest.main()
