#!/usr/bin/env python3
"""Source-only memory inspection and lossless structured brief; no semantic writes."""
import argparse
import hashlib
import json
from pathlib import Path
import sys
import time

sys.dont_write_bytecode = True
# Only the explicitly selected source package, never a BB compatibility archive.
sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from continuity import projection
from continuity.core import project_work as work
from continuity.core.validation import Refused, require

DEFAULT_BUDGET = 256 * 1024
MAX_BUDGET = 1024 * 1024
LIMITATIONS = ('supplied_declarations_only', 'no_semantic_completeness_proof',
               'no_runtime_or_authority_change', 'uncaptured_history_unavailable',
               'cooperative_snapshot_not_atomic', 'source_only_manual_inspection')


def encoded(value):
    return json.dumps(value, sort_keys=True, ensure_ascii=True, separators=(',', ':'))


def representation(current, previous):
    """Retain every semantic field, including closed declarations and removed rows."""
    ids = {row['id'] for row in current['items']}
    return {'workHeader': {k: v for k, v in current.items() if k != 'items'},
            'previousHeader': {k: v for k, v in previous.items() if k != 'items'} if previous else None,
            'items': sorted(current['items'], key=lambda r: r['id']),
            'previousRemoved': sorted((r for r in previous['items'] if r['id'] not in ids),
                                      key=lambda r: r['id']) if previous else []}


def verify_representation(value, current, previous):
    # Exact field equality is deliberate: counts/hashes alone miss substitution.
    require(encoded(value) == encoded(representation(current, previous)),
            'representation_incomplete_or_changed')


def inspect_inputs(args):
    require(not args.prior or args.capture, 'prior_requires_capture')
    paths = {'work': (args.work, work.WORK_LIMIT),
             'previous': (args.previous, work.CHECKPOINT_LIMIT),
             'context': (args.context, work.coverage.LIMIT),
             'assignments': (args.assignments, work.coverage.LIMIT),
             'capture': (args.capture, 128 * 1024),
             'prior': (args.prior, projection.RECEIPT_LIMIT)}
    selected = {k: work.read_file(path, limit) for k, (path, limit) in paths.items() if path}
    require(sum(map(len, selected.values())) <= projection.INPUT_LIMIT, 'aggregate_input_bound')
    current, raw, report = work.inspect(args.work, args.context, args.assignments, args.previous)
    expected = getattr(args, 'expect_work_id', None)
    require(expected is None or (work.valid_id(expected) and current['id'] == expected),
            'expected_work_identity')
    require(raw == selected['work'], 'snapshot_changed')
    projected = None
    if args.capture:
        projected = projection.run(args.work, args.capture, 'context_recovery', args.prior,
                                   args.previous, args.context, args.assignments)
        projection.validate_prior(projected, current['id'])
        require(projected['evidence']['canonical'] == report['evidence'], 'snapshot_changed')
    previous = work.parse_checkpoint(selected['previous'])[0] if args.previous else None
    view = representation(current, previous)
    verify_representation(view, current, previous)
    # Checkpoint validator reuses canonical report/work binding checks.
    checkpoint = {'version': 1, 'registerId': current['id'], 'revision': current['revision'],
                  'workSha256': work.sha(raw), 'workMarkdown': raw.decode(), 'report': report}
    work.parse_checkpoint(work.markdown(checkpoint, 'looptender-handoff', '# Validation only'))
    for key, before in selected.items():
        require(before == work.read_file(*paths[key]), 'snapshot_changed')
    pins = work.coverage.pin_sources(current)
    require(work.coverage.digest(sorted((k[0], k[1], v) for k, v in pins.items())) == report['evidence']['pins'],
            'source_changed_during_read')
    return view, report, projected


def render_brief(view, report, projected):
    # No prose summarizer, truncation, status derivation or acceptance inference.
    lines = ['# Memory brief — supplied structured evidence',
             '', 'Source-only manual inspection. No continuation or completion authority.',
             'Representation covers supplied records only; uncaptured work/history is unknown.',
             '', '## Register and source declarations', encoded(view['workHeader']),
             '', '## Previous checkpoint declarations', encoded(view['previousHeader']),
             '', '## Every current item (all fields retained)']
    lines.extend(encoded(row) for row in view['items'])
    lines += ['', '## Items removed since the selected checkpoint (not resolved by removal)']
    lines.extend(encoded(row) for row in view['previousRemoved'])
    lines += ['', '## Canonical findings and unavailable evidence', encoded(report),
              '', '## Supplied runtime projection', encoded(projected),
              '', '## Representation inventory', encoded({
                  'currentIds': [r['id'] for r in view['items']],
                  'previousRemovedIds': [r['id'] for r in view['previousRemoved']],
                  'limitations': list(LIMITATIONS)})]
    return '\n'.join(lines) + '\n'


def verify_brief(content, view, report, projected):
    """Round-trip each displayed record; omissions/substitution refuse the whole brief."""
    sections = {}
    section = None
    for line in content.splitlines():
        if line.startswith('## '):
            require(line not in sections, 'duplicate_brief_section')
            section = line
            sections[section] = []
        elif section and line:
            sections[section].append(json.loads(line))
    expected = {
        '## Register and source declarations': [view['workHeader']],
        '## Previous checkpoint declarations': [view['previousHeader']],
        '## Every current item (all fields retained)': view['items'],
        '## Items removed since the selected checkpoint (not resolved by removal)': view['previousRemoved'],
        '## Canonical findings and unavailable evidence': [report],
        '## Supplied runtime projection': [projected],
        '## Representation inventory': [{'currentIds': [r['id'] for r in view['items']],
            'previousRemovedIds': [r['id'] for r in view['previousRemoved']],
            'limitations': list(LIMITATIONS)}],
    }
    require(encoded(sections) == encoded(expected), 'rendered_brief_incomplete_or_changed')


def produce(args):
    require(sys.version_info >= (3, 9), 'unsupported_python')
    require(sys.platform in {'darwin', 'linux'}, 'unsupported_platform')
    require(type(args.max_bytes) is int and 1 <= args.max_bytes <= MAX_BUDGET, 'output_budget')
    require(args.operation != 'brief' or args.private, 'private_brief_required')
    work.coverage.workflow.OPERATION_END = time.monotonic() + 10
    view, report, projected = inspect_inputs(args)
    if args.operation == 'brief':
        content = render_brief(view, report, projected)
        verify_brief(content, view, report, projected)
        media = 'text/plain'
    else:
        # Private data only with an explicit flag. Omit the projection entirely
        # from the public summary rather than leak owners, paths or item IDs.
        payload = {'version': 1, 'operation': 'inspect', 'autoAction': 'none',
                   'objectiveComplete': False, 'limitations': list(LIMITATIONS),
                   'inspection': report if args.private else work.minimized(report),
                   'projection': projected if args.private else None,
                   'representation': view if args.private else None}
        content, media = encoded(payload) + '\n', 'application/json'
    require(len(content.encode()) <= args.max_bytes, 'output_budget')
    return {'version': 1, 'operation': args.operation, 'completion': 'complete',
            'sourceOnly': True, 'objectiveComplete': False, 'autoAction': 'none',
            'verdict': report['verdict'], 'mediaType': media, 'content': content,
            'contentSha256': hashlib.sha256(content.encode()).hexdigest()}


def main(argv=None):
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('operation', choices=('inspect', 'brief'))
    p.add_argument('--work', required=True)
    p.add_argument('--expect-work-id', default=None)
    for field in ('previous', 'context', 'assignments', 'capture', 'prior'):
        p.add_argument('--' + field)
    p.add_argument('--private', action='store_true')
    p.add_argument('--max-bytes', type=int, default=DEFAULT_BUDGET)
    args = p.parse_args(argv)
    try:
        result = produce(args)
        # The complete envelope is emitted only after every validation/bound.
        print(encoded(result))
        return 0
    except (Refused, OSError, ValueError, TypeError, KeyError, RecursionError):
        print(encoded({'version': 1, 'operation': args.operation, 'completion': 'unavailable',
                       'sourceOnly': True, 'objectiveComplete': False, 'autoAction': 'none',
                       'verdict': 'cannot_assess', 'reason': 'invalid_or_unavailable_input'}))
        return 2


if __name__ == '__main__':
    raise SystemExit(main())
