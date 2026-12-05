"""Finite fictional agent demonstrations, NOT a production writer/prose parser.

Reviewed declares facts a fictional agent manually checked. Exact file assertions
prove only these examples, not that a model selects or follows instructions well.
"""
from dataclasses import dataclass
import hashlib
from pathlib import Path
import tempfile
import unittest


SOURCE = b'2026-01-02 owner: "Keep exports readable offline." Scope: future exports.\n'
TRANSIENT = b'One-off grant: inspect fixture today; no future execution grant.\n'
NOTE = b'# Export decision\n' + SOURCE
INDEX_BEFORE = b'# Memory\nHistorical entries retained.\n'
INDEX_AFTER = INDEX_BEFORE + b'[Export decision](exports.md)\n'
HISTORY = b'# WORK\nPrior completed work retained.\n'


def digest(raw):
    return hashlib.sha256(raw).hexdigest()


@dataclass(frozen=True)
class Reviewed:
    """Explicit fictional manual review, supplied afresh on successor entry."""
    source: bytes
    note_before: object
    index_before: bytes
    owned: bool = True
    complete: bool = True
    conflict: bool = False
    outcome_known: bool = True

    def pending(self):
        before = 'absent' if self.note_before is None else digest(self.note_before)
        return (HISTORY + ('Reconcile export decision; owner coordinator; source=' +
                digest(self.source) + '; note-before=' + before + '; note-after=' +
                digest(NOTE) + '; index-before=' + digest(self.index_before) +
                '; index-after=' + digest(INDEX_AFTER) +
                '; nextAction=reconcile\n').encode())

    def result(self):
        return self.pending() + ('Published exports.md=' + digest(NOTE) +
                ' MEMORY.md=' + digest(INDEX_AFTER) + '; source=' +
                digest(self.source) + '; nextAction=done\n').encode()


def read_optional(path):
    return path.read_bytes() if path.exists() else None


def fictional_resume(root, reviewed, *, omit_index=False, omit_work=False,
                     bypass_source=False):
    """Test-only literal scenario; no persistent format or generic extraction."""
    work = (root / 'WORK.md').read_bytes()
    note = read_optional(root / 'exports.md')
    index = (root / 'MEMORY.md').read_bytes()
    if (not reviewed.owned or not reviewed.complete or reviewed.conflict or
            not reviewed.outcome_known or
            (not bypass_source and (root / 'selected.txt').read_bytes() != reviewed.source) or
            work not in (reviewed.pending(), reviewed.result()) or
            note not in (reviewed.note_before, NOTE) or
            index not in (reviewed.index_before, INDEX_AFTER)):
        return 'reconcile', []
    if work == reviewed.result() and (note != NOTE or index != INDEX_AFTER):
        return 'reconcile', []
    writes = []
    for name, old, new, omit in [
        ('exports.md', note, NOTE, False),
        ('MEMORY.md', index, INDEX_AFTER, omit_index),
        ('WORK.md', work, reviewed.result(), omit_work),
    ]:
        if old != new and not omit:
            (root / name).write_bytes(new)
            writes.append(name)
    return 'published', writes


class MemoryReconciliationTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)

    def seed(self, note_before=None):
        reviewed = Reviewed(SOURCE, note_before, INDEX_BEFORE)
        for name, raw in [('selected.txt', SOURCE), ('operational.txt', TRANSIENT),
                          ('WORK.md', reviewed.pending()), ('MEMORY.md', INDEX_BEFORE)]:
            (self.root / name).write_bytes(raw)
        if note_before is not None:
            (self.root / 'exports.md').write_bytes(note_before)
        return reviewed

    def snapshot(self):
        return {p.name: digest(p.read_bytes()) for p in self.root.iterdir()}

    def assert_complete(self):
        # Independent literal outcome checks, including preserved history/source.
        self.assertEqual((self.root / 'exports.md').read_bytes(), NOTE)
        self.assertEqual((self.root / 'MEMORY.md').read_bytes(), INDEX_AFTER)
        work = (self.root / 'WORK.md').read_bytes()
        self.assertTrue(work.startswith(HISTORY))
        self.assertIn(b'nextAction=reconcile\n', work)
        self.assertIn(b'Published exports.md=' + digest(NOTE).encode(), work)
        self.assertIn(b'MEMORY.md=' + digest(INDEX_AFTER).encode(), work)
        self.assertTrue(work.endswith(b'nextAction=done\n'))
        self.assertEqual((self.root / 'selected.txt').read_bytes(), SOURCE)
        self.assertEqual((self.root / 'operational.txt').read_bytes(), TRANSIENT)
        self.assertNotIn(TRANSIENT, (self.root / 'exports.md').read_bytes())

    def test_simple_standalone_same_turn_no_work_or_index(self):
        # Direct ordinary recording: known discoverable destination, no harness.
        target = self.root / 'DECISIONS.md'
        target.write_bytes(b'# Decisions\nEarlier history.\n')
        target.write_bytes(target.read_bytes() + SOURCE)
        self.assertEqual(target.read_bytes(), b'# Decisions\nEarlier history.\n' + SOURCE)
        self.assertEqual([p.name for p in self.root.iterdir()], ['DECISIONS.md'])
        # Telling the user / semantic selection remain agent obligations, unmeasured.

    def test_indexed_publication_and_fresh_successor_zero_writes(self):
        fictional_resume(self.root, self.seed())
        self.assert_complete()
        before = self.snapshot()
        # No originating object/caches or constructor reseeding. Declaration is
        # fictional manual review, checked against saved WORK/source/target bytes.
        result, writes = fictional_resume(self.root, Reviewed(SOURCE, None, INDEX_BEFORE))
        self.assertEqual((result, writes), ('published', []))
        self.assertEqual(self.snapshot(), before)

    def test_navigation_only_preserves_existing_note(self):
        result, writes = fictional_resume(self.root, self.seed(NOTE))
        self.assertEqual(result, 'published')
        self.assertEqual(writes, ['MEMORY.md', 'WORK.md'])
        self.assert_complete()

    def test_partial_and_missing_completion_recover_only_missing_steps(self):
        self.seed()
        (self.root / 'exports.md').write_bytes(NOTE)
        _, writes = fictional_resume(self.root, Reviewed(SOURCE, None, INDEX_BEFORE))
        self.assertEqual(writes, ['MEMORY.md', 'WORK.md'])
        self.assert_complete()
        # Saved targets with lost WORK completion need evidence reconciliation.
        (self.root / 'WORK.md').write_bytes(Reviewed(SOURCE, None, INDEX_BEFORE).pending())
        _, writes = fictional_resume(self.root, Reviewed(SOURCE, None, INDEX_BEFORE))
        self.assertEqual(writes, ['WORK.md'])
        self.assert_complete()

    def test_unknown_owner_history_conflict_or_outcome_refuses(self):
        self.seed()
        for field in ('owned', 'complete', 'conflict', 'outcome_known'):
            with self.subTest(field=field):
                before = self.snapshot()
                flags = {field: field == 'conflict'}
                self.assertEqual(fictional_resume(self.root, Reviewed(SOURCE, None, INDEX_BEFORE, **flags)),
                                 ('reconcile', []))
                self.assertEqual(self.snapshot(), before)

    def test_changed_selected_source_work_or_destination_refuses(self):
        for name in ('selected.txt', 'WORK.md', 'exports.md', 'MEMORY.md'):
            with self.subTest(name=name):
                for p in self.root.iterdir():
                    p.unlink()
                reviewed = self.seed()
                (self.root / name).write_bytes(b'Unexpected current revision\n')
                before = self.snapshot()
                self.assertEqual(fictional_resume(self.root, reviewed), ('reconcile', []))
                self.assertEqual(self.snapshot(), before)

    def test_unrelated_ledger_growth_requires_review_not_permanent_failure(self):
        reviewed = self.seed()
        # Explicit selection is separate from unrelated ledger content. A real
        # agent must inspect growth; this fixture does not classify it itself.
        (self.root / 'operational.txt').write_bytes(TRANSIENT + b'Another temporary result.\n')
        self.assertEqual(fictional_resume(self.root, reviewed)[0], 'published')
        self.assertTrue((self.root / 'operational.txt').read_bytes().endswith(b'Another temporary result.\n'))

    def test_routine_fix_without_lasting_decision_creates_no_memory(self):
        (self.root / 'example.txt').write_bytes(b'corrected ordinary typo\n')
        self.assertEqual([p.name for p in self.root.iterdir()], ['example.txt'])

    def test_omission_and_guard_controls_fail_intended_assertions(self):
        for mutation in ('omit_index', 'omit_work', 'bypass_source'):
            with self.subTest(mutation=mutation):
                for p in self.root.iterdir():
                    p.unlink()
                reviewed = self.seed()
                if mutation == 'bypass_source':
                    (self.root / 'selected.txt').write_bytes(b'Changed owner decision\n')
                before = self.snapshot()
                fictional_resume(self.root, reviewed, **{mutation: True})
                if mutation == 'bypass_source':
                    with self.assertRaises(AssertionError):
                        self.assertEqual(self.snapshot(), before, 'stale source must not publish')
                else:
                    with self.assertRaises(AssertionError):
                        self.assert_complete()


if __name__ == '__main__':
    unittest.main()
