#!/usr/bin/env python3
import json
import os
import subprocess
import sys
import time

JOB_PLAN_FLAGS = {
    'race': 'run_race',
    'checks': 'run_checks',
    'bb-plugin': 'run_bb_plugin',
    'rollback-release': 'run_checks',
    'windows-acl': 'run_windows_dock',
    'windows-tasks': 'run_windows',
    'windows-runs': 'run_windows',
    'windows-processes': 'run_windows',
}

UBUNTU = 'Other checks (ubuntu-24.04)'
TRIES = {
    'checks': 'Other checks (macos-26)',
    'checks-second': 'Other checks (macos-26, second try)',
    'checks-third': 'Other checks (macos-26, third try)',
}
PLAN = 'Plan the run'
GATES = ('Build and test (ubuntu-24.04)', 'Build and test (macos-15)')
READS = 6
PAUSE_SECONDS = 10


def never_started(jobs, name):
    found = [job for job in jobs if job.get('name') == name]
    return (len(found) == 1 and found[0].get('status') == 'completed' and found[0].get('conclusion') == 'cancelled'
            and found[0].get('steps') == [] and found[0].get('runner_id') == 0)


def succeeded(jobs, name):
    return [job.get('conclusion') for job in jobs if job.get('name') == name] == ['success']


def later_tries(needs, read_jobs, prefix=''):
    results = {name: needs[name].get('result') for name in TRIES if name in needs}
    abandoned = []
    for name, result in results.items():
        if result != 'abandoned':
            break
        abandoned.append(name)
    unused = set(list(results)[len(abandoned) + 1:])
    if not abandoned or len(abandoned) == len(results) or results[list(results)[len(abandoned)]] != 'success':
        return set(), unused, ''
    try:
        jobs = read_jobs([prefix + UBUNTU] + [prefix + TRIES[name] for name in abandoned])
    except (subprocess.CalledProcessError, ValueError, KeyError, TypeError) as error:
        return set(), unused, f"GitHub's job list could not be read ({type(error).__name__}), so the abandoned job is not accepted"
    if not succeeded(jobs, prefix + UBUNTU):
        return set(), unused, f'{UBUNTU} did not succeed'
    for name in abandoned:
        if not never_started(jobs, prefix + TRIES[name]):
            return set(), unused, f'{TRIES[name]} is not shown as cancelled with no runner and no steps'
    return set(abandoned), unused, ''


def read_run_jobs(names, pause=time.sleep):
    return read_jobs(os.environ['GITHUB_REPOSITORY'], os.environ['GITHUB_RUN_ID'], os.environ['GITHUB_RUN_ATTEMPT'], names, pause)


def read_jobs(repo, run, attempt, names, pause=time.sleep):
    path = f'repos/{repo}/actions/runs/{run}/attempts/{attempt}/jobs?per_page=100'
    for number in range(READS):
        if number:
            pause(PAUSE_SECONDS)
        try:
            pages = json.loads(subprocess.check_output(['gh', 'api', '--paginate', '--slurp', path], text=True))
            jobs = [job for page in pages for job in page['jobs']]
        except (subprocess.CalledProcessError, ValueError, KeyError, TypeError):
            if number == READS - 1:
                raise
            continue
        done = {job.get('name') for job in jobs if job.get('status') == 'completed'}
        if done.issuperset(names):
            break
    return jobs


def verdict(needs, read_jobs=read_run_jobs, prefix=''):
    plan = needs.get('plan')
    if not plan or plan.get('result') != 'success':
        return False, ['plan: ' + (plan or {}).get('result', 'missing')]
    outputs = plan.get('outputs', {})
    duplicate = outputs.get('duplicate') == 'true'
    lines, ok = [], True
    replaced, unused, problem = later_tries(needs, read_jobs, prefix)
    for name, need in sorted(needs.items()):
        result = need.get('result')
        flag = JOB_PLAN_FLAGS.get(name, '')
        skip_allowed = name != 'plan' and (duplicate or (flag != '' and outputs.get(flag) == 'false'))
        good = result == 'success' or name in replaced or ((skip_allowed or name in unused) and result == 'skipped')
        ok = ok and good
        note = ' (GitHub had no macOS runner; a later try ran every step and passed)' if name in replaced else ''
        lines.append(f'{name}: {result}{note}' + ('' if good else '  <-- not accepted'))
    if problem:
        lines.append(problem)
    if len(needs) < 2:
        return False, lines + ['the gate waits for no job but the plan']
    return ok, lines


def passed_in_full(jobs):
    tries = {name: key for key, name in TRIES.items()}
    later = tuple(name.rsplit(', ', 1)[1] for name in list(TRIES.values())[1:])
    needs = {}
    for job in jobs:
        name, result = job['name'], job['conclusion']
        if name in GATES or (result == 'skipped' and name.endswith(later)):
            continue
        key = 'plan' if name == PLAN else tries.get(name, name)
        needs[key] = {'result': 'listed twice' if key in needs else 'abandoned' if never_started(jobs, name) else result}
    return all(succeeded(jobs, name) for name in GATES) and verdict(needs, lambda names: jobs)[0]


def main():
    ok, lines = verdict(json.loads(os.environ['NEEDS']), prefix=os.environ.get('NAME_PREFIX', ''))
    text = '\n'.join(lines)
    print(text)
    summary = os.environ.get('GITHUB_STEP_SUMMARY')
    if summary:
        with open(summary, 'a') as stream:
            stream.write('```\n' + text + '\n```\n')
    return 0 if ok else 1


if __name__ == '__main__':
    sys.exit(main())
