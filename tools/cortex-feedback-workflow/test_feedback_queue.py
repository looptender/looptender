"""Fictional checks for the feedback queue read at takeover, handoff and correction.

queue_lines is a test-only transcription of the reference's queue table, not a
production reader. The real CLI validates the fictional files; nothing here
runs a comparison, calls a provider or BB, or writes outside a temporary folder.
These checks do not show that an agent follows the reference.
"""
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]
SKILL = ROOT / 'integrations/bb-plugin-keepgoing/skills/keepgoing'
ANCHOR = 'read-the-queue-at-takeover-handoff-and-correction'
WHEN = '2026-01-02T00:00:00Z'
SCOPE = 'example/project'


def record(id, claim, feedback=None, scope=SCOPE, **extra):
    data = {'schemaVersion': 2 if feedback else 1, 'id': id, 'kind': 'fact', 'scope': scope,
            'claim': claim, 'status': 'active', 'observedAt': WHEN,
            'provenance': {'kind': 'agent_claim', 'sourceRef': 'example-ref'}}
    if feedback:
        data['feedback'] = feedback
    data.update(extra)
    return data


def correction(id, claim, words):
    data = record(id, claim, {'stage': 'observation'})
    data['provenance'] = {'kind': 'recorded_person_statement', 'sourceRef': 'example-message',
                          'verbatimStatement': words}
    return data


def proposal(id, observation, sources):
    return record(id, 'Fictional bounded change.', {
        'stage': 'proposal', 'observationId': observation, 'sourceIds': sources,
        'change': 'Example change.', 'acceptance': 'Example predeclared criterion.'})


def evaluation(id, proposal_id, binding, coverage='full', outcome='pass'):
    return record(id, 'Fictional comparison result.', {
        'stage': 'evaluation', 'proposalId': proposal_id, 'proposalBinding': binding,
        'coverage': coverage, 'outcome': outcome, 'baseline': 'before', 'candidate': 'after'},
        verification={'kind': 'test_run', 'ref': 'example-run'})


def disposition(id, evaluation_id, binding, outcome):
    return record(id, 'Fictional reviewer reasoning.', {
        'stage': 'disposition', 'evaluationId': evaluation_id, 'evaluationBinding': binding,
        'outcome': outcome})


# Test-only transcription of the reference's queue table; QueueRoutingTests
# checks it against the table rows in the reference itself.
TABLE = {
    'CLI refusal, missing file or truncated output': 'refused: reconcile',
    'Exit 0, no feedback rows': 'no rows in the named files',
    'Observation `untested`': 'open observation',
    'Observation `inconclusive`': 'reconcile',
    'Proposal `proposed`, no evaluation record bound to it': 'awaiting evaluation',
    'Proposal `proposed` with an evaluation record': 'awaiting review',
    'Proposal `inconclusive`': 'reconcile',
    'Proposal `accepted`': 'accepted, application separate',
    'Proposal `rejected`': 'closed',
}


def queue_lines(named_files, run):
    """Apply TABLE to the real CLI's output; not a production reader."""
    if not named_files:
        return ['no feedback files named']
    code, report = run(named_files)
    if code != 0:
        return [f'{TABLE["CLI refusal, missing file or truncated output"]} '
                f'({report.get("code", "unknown")})']
    rows = report.get('feedback') or []
    if not rows:
        return [TABLE['Exit 0, no feedback rows']]
    evaluated = {r['feedback']['proposalId'] for r in report['records']
                 if (r.get('feedback') or {}).get('stage') == 'evaluation'}
    lines = []
    for row in rows:
        if row['stage'] == 'observation' and row['status'] in ('untested', 'inconclusive'):
            lines.append(f'{row["id"]}: {TABLE["Observation `" + row["status"] + "`"]}')
        elif row['stage'] != 'proposal':
            continue
        elif row['status'] == 'proposed':
            key = ('Proposal `proposed` with an evaluation record' if row['id'] in evaluated
                   else 'Proposal `proposed`, no evaluation record bound to it')
            lines.append(f'{row["id"]}: {TABLE[key]}')
        elif row['status'] in ('inconclusive', 'accepted', 'rejected'):
            lines.append(f'{row["id"]}: {TABLE["Proposal `" + row["status"] + "`"]}')
        else:
            lines.append(f'{row["id"]}: {TABLE["Proposal `inconclusive`"]}')
    return lines


class QueueReadTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory(); self.addCleanup(temp.cleanup)
        self.root = Path(temp.name).resolve()
        cli = Path(os.environ['KEEPGOING_TEST_BINARY'])
        self.assertTrue(cli.is_absolute()); self.cli = str(cli.resolve(strict=True))
        self.calls = 0

    def save(self, name, records):
        path = self.root / name
        path.write_text(''.join('```cortex-record\n' + json.dumps(r, indent=2) + '\n```\n'
                                for r in records))
        path.chmod(0o600)
        return path

    def run_cli(self, files):
        self.calls += 1
        args = [self.cli, 'cortex', 'records']
        for path in files:
            args += ['--file', str(path)]
        result = subprocess.run(args + ['--format', 'feedback', '--private', '--json'],
                                capture_output=True, text=True, timeout=10,
                                env={'PATH': '/usr/bin:/bin', 'HOME': str(self.root)})
        try:
            return result.returncode, json.loads(result.stdout)
        except ValueError:
            return result.returncode, {'code': result.stderr.strip()}

    def binding(self, records, id):
        code, report = self.run_cli([self.save('probe.md', records)])
        self.assertEqual(code, 0, report)
        return next(r['binding'] for r in report['feedback'] if r['id'] == id)

    def test_no_files_named_is_not_an_empty_queue(self):
        self.assertEqual(queue_lines([], self.run_cli), ['no feedback files named'])
        self.assertEqual(self.calls, 0)
        plain = self.save('plain.md', [record('source', 'A plain record.')])
        self.assertEqual(queue_lines([plain], self.run_cli), ['no rows in the named files'])

    def test_refusals_reconcile_instead_of_reading_empty(self):
        missing = self.root / 'missing.md'
        self.assertTrue(queue_lines([missing], self.run_cli)[0].startswith('refused: reconcile'))
        shared = record('shared-rule', 'Rule for every project.', scope='example/shared')
        cross = self.save('cross.md', [shared, correction('obs', 'Relayed by hand.', 'example words'),
                                       proposal('prop', 'obs', ['shared-rule'])])
        self.assertEqual(queue_lines([cross], self.run_cli),
                         ['refused: reconcile (cross_scope_reference)'])

    def test_correction_is_an_open_observation_and_nothing_more(self):
        obs = correction('obs-pointer', 'Task file named an old coordinator.',
                         'why does it still name the old one?')
        path = self.save('feedback.md', [obs])
        self.assertEqual(queue_lines([path], self.run_cli), ['obs-pointer: open observation'])
        self.assertEqual(path.read_text().count('```cortex-record'), 1)

    def test_conflicting_observations_reconcile(self):
        first = correction('obs-a', 'The task file names the old coordinator.', 'example words')
        second = correction('obs-b', 'The task file names the new coordinator.', 'other words')
        first['status'] = 'conflict'; first['conflictsWith'] = ['obs-b']
        path = self.save('feedback.md', [first, second])
        self.assertIn('obs-a: reconcile', queue_lines([path], self.run_cli))

    def test_proposed_is_split_by_evaluation_records(self):
        base = [record('source', 'Example source.'),
                correction('obs', 'Example correction.', 'example words'),
                proposal('prop', 'obs', ['source'])]
        path = self.save('feedback.md', base)
        self.assertEqual(queue_lines([path], self.run_cli),
                         ['prop: awaiting evaluation'])
        ev = evaluation('eval', 'prop', self.binding(base, 'prop'))
        path = self.save('feedback.md', base + [ev])
        _, report = self.run_cli([path])
        self.assertEqual(next(r['status'] for r in report['feedback'] if r['id'] == 'prop'),
                         'proposed')
        self.assertEqual(queue_lines([path], self.run_cli), ['prop: awaiting review'])

    def test_outcomes_map_to_distinct_lines(self):
        base = [record('source', 'Example source.'),
                correction('obs', 'Example correction.', 'example words'),
                proposal('prop', 'obs', ['source'])]
        bind = self.binding(base, 'prop')
        partial = evaluation('eval', 'prop', bind, 'partial', 'inconclusive')
        self.assertEqual(queue_lines([self.save('p.md', base + [partial])], self.run_cli),
                         ['prop: reconcile'])
        passed = evaluation('eval', 'prop', bind)
        ebind = self.binding(base + [passed], 'eval')
        for outcome, line in (('accepted', 'accepted, application separate'),
                              ('rejected', 'closed')):
            path = self.save(f'{outcome}.md', base + [passed, disposition('disp', 'eval', ebind, outcome)])
            self.assertEqual(queue_lines([path], self.run_cli), [f'prop: {line}'])
        drifted = [record('source', 'Example source, edited.')] + base[1:] + [passed]
        self.assertEqual(queue_lines([self.save('drift.md', drifted)], self.run_cli),
                         ['refused: reconcile (stale_feedback_binding)'])


class QueueRoutingTests(unittest.TestCase):
    def test_reference_section_and_routes(self):
        reference = SKILL / 'references/cortex-feedback-workflow.md'
        text = reference.read_text()
        headings = [re.sub(r'[^a-z0-9 -]', '', h.lower()).replace(' ', '-')
                    for h in re.findall(r'^## (.+)$', text, re.M)]
        self.assertIn(ANCHOR, headings)
        section = text.split('## Read the queue', 1)[1].split('\n## ', 1)[0]
        for phrase in ('admits nothing', 'no feedback files named', 'never apply',
                       'recorded_person_statement', 'cross_scope_reference'):
            self.assertIn(phrase, section)
        rows = dict(re.findall(r'^\| (.+?) \| \*\*(.+?)\*\*', section, re.M))
        self.assertEqual(rows, TABLE)
        flat = ' '.join(section.split())
        for sentence in ('append one `observation` record in the same turn',
                         'with their words verbatim',
                         "a loop's task file is live configuration and needs the owner's word",
                         'never create a new feedback file on your own',
                         'When an owner correction, a review finding or your own check shows a memory, continuity or process failure',
                         'whoever found it',
                         '`looptender feedback-records show --private`',
                         'never create a file in its place',
                         'only that exact item the owner\'s existing direction already authorizes'):
            self.assertIn(sentence, flat)
        for source in (SKILL / 'SKILL.md', SKILL / 'references/continuation-handoff.md',
                       SKILL / 'references/memory-reconciliation.md'):
            targets = re.findall(r'\]\(([^)]+)\)', source.read_text())
            hits = [t for t in targets if t.endswith('cortex-feedback-workflow.md#' + ANCHOR)]
            self.assertTrue(hits, source.name)
            for target in hits:
                self.assertEqual((source.parent / target.split('#')[0]).resolve(), reference.resolve())


if __name__ == '__main__':
    unittest.main()
