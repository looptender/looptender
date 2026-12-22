#!/usr/bin/env python3
import json
import os
import subprocess
import sys
import time

READS = 6
PAUSE_SECONDS = 10


def never_started(job):
    return (job.get('status') == 'completed' and job.get('conclusion') == 'cancelled'
            and job.get('steps') == [] and job.get('runner_id') == 0)


def decide(jobs, name, siblings):
    found = [job for job in jobs if job.get('name') == name]
    if len(found) != 1:
        return False, f'{len(found)} jobs are named "{name}", not one'
    if not never_started(found[0]):
        return False, f'"{name}" got a runner or was not cancelled, so its result stands'
    for sibling in siblings:
        legs = [job for job in jobs if job.get('name') == sibling]
        if len(legs) != 1 or legs[0].get('conclusion') != 'success':
            return False, f'"{sibling}" did not succeed, so another try cannot help'
    return True, f'"{name}" was cancelled with no runner and no steps: GitHub had no machine for it, and nothing was tested'


def settled(jobs, names):
    return all(any(job.get('name') == name and job.get('status') == 'completed' for job in jobs) for name in names)


def read_jobs(repo, run, attempt):
    pages = json.loads(subprocess.check_output(
        ['gh', 'api', '--paginate', '--slurp',
         f'repos/{repo}/actions/runs/{run}/attempts/{attempt}/jobs?per_page=100'], text=True))
    return [job for page in pages for job in page['jobs']]


def read_settled_jobs(read, names, pause=time.sleep):
    problem = 'GitHub still lists a job as unfinished'
    for number in range(READS):
        if number:
            pause(PAUSE_SECONDS)
        try:
            jobs = read()
        except (subprocess.CalledProcessError, ValueError, KeyError, TypeError) as error:
            problem = f'GitHub\'s job list could not be read ({type(error).__name__})'
            continue
        if settled(jobs, names):
            return jobs, ''
    return None, problem


def main():
    name = os.environ['JOB_NAME']
    siblings = [line for line in os.environ.get('SIBLING_NAMES', '').splitlines() if line]
    jobs, problem = read_settled_jobs(
        lambda: read_jobs(os.environ['GITHUB_REPOSITORY'], os.environ['GITHUB_RUN_ID'], os.environ['GITHUB_RUN_ATTEMPT']),
        [name, *siblings])
    unstarted, reason = decide(jobs, name, siblings) if jobs is not None else (False, problem)
    with open(os.environ['GITHUB_OUTPUT'], 'a') as stream:
        stream.write(f'unstarted={"true" if unstarted else "false"}\n')
    text = reason + ('. Trying again.' if unstarted else '. Not trying again.')
    print(text)
    with open(os.environ['GITHUB_STEP_SUMMARY'], 'a') as stream:
        stream.write(text + '\n')
    return 0


if __name__ == '__main__':
    sys.exit(main())
