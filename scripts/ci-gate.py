#!/usr/bin/env python3
"""The decision behind the required "Build and test" names.

Reads the `needs` context as JSON (env NEEDS) and exits 0 only if the run is
good: the plan job succeeded and every other job succeeded (or was explicitly
skipped by the plan). Any other result fails, and so does an unexpected skip: a
job the gate cannot see succeed must not let a merge through. A macOS job that
GitHub never gave a runner is replaced only by a later try that succeeded.
"""
import json
import os
import sys

JOB_PLAN_FLAGS = {
    'race': 'run_race',
    'checks': 'run_checks',
    'bb-plugin': 'run_bb_plugin',
    'rollback-release': 'run_checks',
    'windows-acl': 'run_windows',
    'windows-tasks': 'run_windows',
    'windows-runs': 'run_windows',
    'windows-processes': 'run_windows',
}

SECOND_TRIES = (
    ('checks', 'macos-unstarted', 'checks-second'),
    ('checks-second', 'macos-unstarted-second', 'checks-third'),
)
NEVER_STARTED_RESULTS = ('abandoned', 'cancelled')


def never_started(needs):
    excused, unused = set(), set()
    last = 'checks'
    for tried, look, again in SECOND_TRIES:
        looked = needs.get(look, {})
        if (last == tried and needs.get(tried, {}).get('result') in NEVER_STARTED_RESULTS
                and looked.get('result') == 'success' and looked.get('outputs', {}).get('unstarted') == 'true'):
            excused.add(tried)
            last = again
        elif looked.get('result') == 'skipped':
            unused.update((look, again))
        else:
            unused.add(again)
    return (excused if needs.get(last, {}).get('result') == 'success' else set()), unused


def verdict(needs):
    plan = needs.get('plan')
    if not plan or plan.get('result') != 'success':
        return False, ['plan: ' + (plan or {}).get('result', 'missing')]
    outputs = plan.get('outputs', {})
    duplicate = outputs.get('duplicate') == 'true'
    lines, ok = [], True
    excused, unused = never_started(needs)
    for name, need in sorted(needs.items()):
        result = need.get('result')
        flag = JOB_PLAN_FLAGS.get(name, '')
        skip_allowed = name != 'plan' and (duplicate or (flag != '' and outputs.get(flag) == 'false'))
        good = result == 'success' or ((skip_allowed or name in unused) and result == 'skipped')
        if name in excused:
            good = True
            result += ' (GitHub had no macOS runner; a later try ran it and passed)'
        ok = ok and good
        lines.append(f'{name}: {result}' + ('' if good else '  <-- not accepted'))
    if len(needs) < 2:
        return False, lines + ['the gate waits for no job but the plan']
    return ok, lines


def main():
    ok, lines = verdict(json.loads(os.environ['NEEDS']))
    text = '\n'.join(lines)
    print(text)
    summary = os.environ.get('GITHUB_STEP_SUMMARY')
    if summary:
        with open(summary, 'a') as stream:
            stream.write('```\n' + text + '\n```\n')
    return 0 if ok else 1


if __name__ == '__main__':
    sys.exit(main())
