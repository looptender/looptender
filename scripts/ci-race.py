#!/usr/bin/env python3
"""Run the native race suite, with two disjoint command partitions per runner."""
import collections
import datetime
import json
import os
from pathlib import Path
import re
import signal
import subprocess
import sys
import tempfile
import time

MODULE = 'github.com/looptender/looptender/'
COMMAND = MODULE + 'cmd/looptender'
SPLIT = (MODULE + 'internal/scenario', MODULE + 'internal/supervise')
PARTITIONS = 5
BUDGET = 600
SPLIT_BUDGET = 300
COMMAND_BUILDS = ((), ('-trimpath', '-buildvcs=false'))
WEIGHTS_FILE = Path(__file__).with_name('ci-race-weights.json')


def inventory(output):
    names = []
    for name in output.splitlines():
        if re.fullmatch(r'(Test|Example|Fuzz)\w*', name):
            names.append(name)
        elif not re.fullmatch(r'Benchmark\w+', name):
            raise ValueError(f'unexpected test inventory line: {name!r}')
    if not names or len(names) != len(set(names)):
        raise ValueError('empty or duplicate test inventory')
    return names


def validate_partition(names, groups):
    if collections.Counter(names) != collections.Counter(n for g in groups for n in g):
        raise ValueError('partition omits or duplicates inventory entries')
    if any(not g for g in groups):
        raise ValueError('empty partition')


def load_weights(path=WEIGHTS_FILE):
    data = json.loads(Path(path).read_text())
    return data['default'], data['tests']


def load_split_weights(package, path=WEIGHTS_FILE):
    data = json.loads(Path(path).read_text())
    return data['default'], data['split'].get(package.removeprefix(MODULE), {})


def partition(names, count=PARTITIONS, weights=None):
    """Split names into count groups, balanced by weight, deterministically.

    Weights only decide balance. Every name lands in exactly one group, and
    validate_partition proves it before anything runs.
    """
    default, known = weights if weights is not None else load_weights()
    groups = [[] for _ in range(count)]
    loads = [0.0] * count
    for name in sorted(names, key=lambda n: (-known.get(n, default), n)):
        lightest = min(range(count), key=lambda i: (loads[i], i))
        groups[lightest].append(name)
        loads[lightest] += known.get(name, default)
    groups = [sorted(g) for g in groups]
    validate_partition(names, groups)
    return groups


def package_groups(packages, command_loads, count=PARTITIONS, weights=None):
    """Spread the packages other than the command package over the legs.

    Each goes to the leg with the least work so far, counting its command
    share. Every package lands in exactly one group.
    """
    if weights is None:
        data = json.loads(WEIGHTS_FILE.read_text())
        weights = (data['default_package'], data['packages'])
    default, known = weights
    groups = [[] for _ in range(count)]
    loads = list(command_loads)
    for name in sorted(packages, key=lambda p: (-known.get(p.removeprefix(MODULE), default), p)):
        lightest = min(range(count), key=lambda i: (loads[i], i))
        groups[lightest].append(name)
        loads[lightest] += known.get(name.removeprefix(MODULE), default)
    if sorted(p for g in groups for p in g) != sorted(packages):
        raise ValueError('package split omits or duplicates a package')
    return groups


def read_events(path):
    events = []
    with open(path) as stream:
        for line in stream:
            try:
                events.append(json.loads(line))
            except ValueError:
                pass
    return events


def seconds_between(start, end):
    def parse(text):
        text = re.sub(r'(\.\d{6})\d*', r'\1', text.replace('Z', '+00:00'))
        return datetime.datetime.fromisoformat(text)
    return (parse(end) - parse(start)).total_seconds()


def timings(path, now=None):
    """Finished top-level tests with their seconds, and those still running.

    A running test has been going since its "run" event, up to now (the time of
    the last event in the log when no clock is given, for a finished log). Go
    leaves the time of parallel subtests out of their parent's, so a finished
    test counts its own seconds plus those of every parallel subtest below it.
    """
    finished, running, last = {}, {}, None
    parallel, below = set(), collections.Counter()
    for event in read_events(path):
        last = event.get('Time', last)
        name = event.get('Test', '')
        if not name:
            continue
        if '/' in name:
            if event['Action'] == 'pause':
                parallel.add(name)
            elif event['Action'] in ('pass', 'fail', 'skip') and name in parallel:
                below[name.split('/')[0]] += event.get('Elapsed', 0.0)
            continue
        if event['Action'] == 'run':
            running[name] = event.get('Time')
        elif event['Action'] in ('pass', 'fail', 'skip'):
            running.pop(name, None)
            finished[name] = event.get('Elapsed', 0.0) + below[name]
    end = now or last
    open_for = {n: seconds_between(t, end) for n, t in running.items() if t and end}
    return finished, open_for


def describe(path, index, count, budget, elapsed, now=None, label='command'):
    finished, open_for = timings(path, now)
    slowest = sorted(finished.items(), key=lambda kv: -kv[1])[:5]
    text = (f'{label} partition {index + 1} of {count}: {elapsed:.0f}s of its {budget}s budget '
            f'({100 * elapsed / budget:.0f}%); {len(finished)} tests finished')
    if open_for:
        text += '; still running: ' + ', '.join(
            f'{n} ({s:.0f}s so far)' for n, s in sorted(open_for.items(), key=lambda kv: -kv[1])[:5])
    if slowest:
        text += '; slowest finished: ' + ', '.join(f'{n} {s:.1f}s' for n, s in slowest)
    return text


def expression(names):
    return '^(' + '|'.join(re.escape(n) for n in names) + ')$'


def verify_execution(path, names):
    started, ended = [], []
    with open(path) as stream:
        for line in stream:
            event = json.loads(line)
            name = event.get('Test', '')
            if not name or '/' in name:
                continue
            if event['Action'] == 'run':
                started.append(name)
            if event['Action'] in ('pass', 'skip', 'fail'):
                ended.append(name)
    expected = collections.Counter(names)
    if collections.Counter(started) != expected or collections.Counter(ended) != expected:
        raise ValueError(f'{path}: executed tests differ from selected inventory')


class Job:
    def __init__(self, argv, cwd, log, names=None):
        self.log, self.names = log, names
        self.started = time.monotonic()
        self.stopped = False
        self.output = open(log, 'w')
        try:
            self.process = subprocess.Popen(argv, cwd=cwd, stdout=self.output,
                                            stderr=subprocess.STDOUT, start_new_session=True)
        except BaseException:
            self.output.close()
            raise

    def finish(self):
        code = self.process.wait()
        self.output.close()
        seconds = round(time.monotonic() - self.started, 2)
        print(f'{self.log.name}: {seconds}s, exit {code}', flush=True)
        if code:
            raise RuntimeError(f'{self.log.name} failed ({code})')
        if self.names is not None:
            verify_execution(self.log, self.names)

    def stop(self, grace=5):
        if self.stopped:
            return
        def group_alive():
            self.process.poll()
            try:
                os.killpg(self.process.pid, 0)
                return True
            except ProcessLookupError:
                return False

        old_mask = signal.pthread_sigmask(signal.SIG_BLOCK, {signal.SIGINT, signal.SIGTERM})
        try:
            if group_alive():
                try:
                    os.killpg(self.process.pid, signal.SIGTERM)
                except ProcessLookupError:
                    pass
                until = time.monotonic() + grace
                while group_alive() and time.monotonic() < until:
                    self.process.poll()
                    time.sleep(0.02)
                if group_alive():
                    try:
                        os.killpg(self.process.pid, signal.SIGKILL)
                    except ProcessLookupError:
                        pass
            self.process.wait()
            self.stopped = True
        finally:
            self.output.close()
            signal.pthread_sigmask(signal.SIG_SETMASK, old_mask)


def wait_jobs(jobs, deadline, overrun=None):
    pending = list(jobs)
    errors = []
    while pending:
        for job in pending[:]:
            if job.process.poll() is not None:
                pending.remove(job)
                try:
                    job.finish()
                except Exception as error:
                    errors.append(str(error))
                finally:
                    job.stop()
        if any(j.names is not None for j in pending) and time.monotonic() >= deadline:
            raise TimeoutError(overrun() if overrun else 'command partition exhausted its budget')
        if pending:
            time.sleep(0.1)
    if errors:
        raise RuntimeError('; '.join(errors))


def cleanup_jobs(jobs):
    previous = {sig: signal.signal(sig, signal.SIG_IGN)
                for sig in (signal.SIGINT, signal.SIGTERM)}
    errors = []
    try:
        for job in jobs:
            try:
                job.stop()
            except Exception as error:
                errors.append(f'{job.log.name}: {error}')
        for job in jobs:
            try:
                print(f'::group::{job.log.name}', flush=True)
                print(job.log.read_text(), flush=True)
                print('::endgroup::', flush=True)
            except Exception as error:
                errors.append(f'{job.log.name} log: {error}')
    finally:
        for sig, handler in previous.items():
            signal.signal(sig, handler)
    if errors:
        raise RuntimeError('; '.join(errors))


def utc_now():
    return datetime.datetime.now(datetime.timezone.utc).strftime('%Y-%m-%dT%H:%M:%S.%fZ')


def summary(text):
    print(text, flush=True)
    path = os.environ.get('GITHUB_STEP_SUMMARY')
    if path:
        with open(path, 'a') as stream:
            stream.write(text + '\n\n')


def output_dir():
    output = Path(os.environ.get('RUNNER_TEMP', tempfile.gettempdir())) / 'ci-race'
    output.mkdir(exist_ok=True)
    return output


def run_guarded(jobs, wait):
    def interrupted(signum, frame):
        raise InterruptedError(f'received signal {signum}')

    previous = {sig: signal.signal(sig, interrupted) for sig in (signal.SIGINT, signal.SIGTERM)}
    try:
        wait()
    finally:
        try:
            cleanup_jobs(jobs)
        finally:
            for sig, handler in previous.items():
                signal.signal(sig, handler)


def warm_command_builds(root, build):
    for flags in COMMAND_BUILDS:
        started = time.monotonic()
        argv = ['go', 'build', *flags]
        subprocess.run([*argv, '-o', str(Path(build) / 'warm-command'), './cmd/looptender'],
                       cwd=root, check=True)
        print(f'Compiled the command before the budget starts, with {" ".join(argv)}: '
              f'{time.monotonic() - started:.0f}s.', flush=True)


def run_command_partition(index):
    if not 0 <= index < PARTITIONS:
        raise ValueError(f'partition {index} is outside 0..{PARTITIONS - 1}')
    root = Path(__file__).resolve().parents[1]
    output = output_dir()
    with tempfile.TemporaryDirectory(prefix='ci-race-build-') as build:
        binary = str(Path(build) / 'command.test')
        subprocess.run(['go', 'test', '-race', '-c', '-o', binary, './cmd/looptender'],
                       cwd=root, check=True)
        listing = subprocess.check_output([binary, '-test.list=.'],
                                          cwd=root / 'cmd/looptender', text=True)
        names = inventory(listing)
        groups = partition(names)
        warm_command_builds(root, build)
        (output / f'inventory-{index}.json').write_text(json.dumps(groups, indent=2) + '\n')
        mine = groups[index]
        log = output / f'command-{index}.jsonl'
        started = time.monotonic()
        deadline = started + BUDGET
        argv = ['go', 'tool', 'test2json', '-t', '-p', COMMAND, binary,
                '-test.v=test2json', '-test.count=1', f'-test.timeout={BUDGET + 30}s',
                '-test.run=' + expression(mine)]
        jobs = [Job(argv, root / 'cmd/looptender', log, mine)]

        def overrun():
            return describe(log, index, PARTITIONS, BUDGET, time.monotonic() - started, utc_now())

        try:
            run_guarded(jobs, lambda: wait_jobs(jobs, deadline, overrun))
        except TimeoutError as error:
            summary(f'**Over budget: {error}**')
            raise
        except Exception:
            if log.exists():
                summary(f'**Failed: {describe(log, index, PARTITIONS, BUDGET, time.monotonic() - started, utc_now())}**')
            raise
        text = describe(log, index, PARTITIONS, BUDGET, time.monotonic() - started)
        summary(f'Command partition ran {len(mine)} of {len(names)} tests: {text}')
        print('Native race inventory for this partition executed exactly once.', flush=True)
        default, known = load_weights()
        loads = [sum(known.get(n, default) for n in g) for g in groups]
        for package in SPLIT:
            shares = run_split_partition(root, output, index, package, build)
            for leg, share in enumerate(shares):
                loads[leg] += share
        run_packages(root, output, index, loads)


def run_split_partition(root, output, index, package, build):
    relative = package.removeprefix(MODULE)
    tag = relative.replace('/', '-')
    binary = str(Path(build) / f'{tag}.test')
    subprocess.run(['go', 'test', '-race', '-c', '-o', binary, './' + relative],
                   cwd=root, check=True)
    listing = subprocess.check_output([binary, '-test.list=.'], cwd=root / relative, text=True)
    names = inventory(listing)
    weights = load_split_weights(package)
    groups = partition(names, weights=weights)
    (output / f'inventory-{tag}-{index}.json').write_text(json.dumps(groups, indent=2) + '\n')
    mine = groups[index]
    log = output / f'{tag}-{index}.jsonl'
    budget = SPLIT_BUDGET
    started = time.monotonic()
    deadline = started + budget
    argv = ['go', 'tool', 'test2json', '-t', '-p', package, binary,
            '-test.v=test2json', '-test.count=1', f'-test.timeout={budget + 30}s',
            '-test.run=' + expression(mine)]
    jobs = [Job(argv, root / relative, log, mine)]

    def report(now=None):
        return describe(log, index, PARTITIONS, budget, time.monotonic() - started, now, relative)

    try:
        run_guarded(jobs, lambda: wait_jobs(jobs, deadline, lambda: report(utc_now())))
    except TimeoutError as error:
        summary(f'**Over budget: {error}**')
        raise
    except Exception:
        if log.exists():
            summary(f'**Failed: {report(utc_now())}**')
        raise
    summary(f'{relative} partition ran {len(mine)} of {len(names)} tests: {report()}')
    print(f'Race inventory of {relative} for this partition executed exactly once.', flush=True)
    default, known = weights
    total = sum(known.get(n, default) for n in names)
    package_weight = json.loads(WEIGHTS_FILE.read_text())['packages'].get(relative, 0)
    return [package_weight * sum(known.get(n, default) for n in g) / total for g in groups]


def run_packages(root, output, index, loads):
    packages = subprocess.check_output(['go', 'list', './...'], cwd=root, text=True).splitlines()
    if packages.count(COMMAND) != 1:
        raise ValueError('command package missing or duplicated')
    for package in SPLIT:
        if packages.count(package) != 1:
            raise ValueError(f'{package} missing or duplicated')
    mine = package_groups([p for p in packages if p != COMMAND and p not in SPLIT], loads)[index]
    if not mine:
        return
    started = time.monotonic()
    jobs = [Job(['go', 'test', '-race', *mine], root, output / f'packages-{index}.log')]
    run_guarded(jobs, lambda: wait_jobs(jobs, float('inf')))
    summary(f'Packages in this leg: {", ".join(p.removeprefix(MODULE) for p in mine)}; '
            f'{time.monotonic() - started:.0f}s.')


def weights(paths):
    tags = {p.removeprefix(MODULE).replace('/', '-'): p.removeprefix(MODULE) for p in SPLIT}
    seen = collections.defaultdict(lambda: collections.defaultdict(list))
    for path in paths:
        stem = Path(path).name.rsplit('-', 1)[0]
        if stem != 'command' and stem not in tags:
            raise ValueError(f'{path}: not a command-N.jsonl or split partition log')
        failed = sorted({e['Test'] for e in read_events(path) if e.get('Action') == 'fail' and e.get('Test')})
        finished, running = timings(path)
        if failed or running or not finished:
            raise ValueError(f'{path}: not a complete passing log (failed: {failed}, unfinished: {sorted(running)})')
        for name, seconds in finished.items():
            seen[stem][name].append(seconds)

    def heavy(found):
        medians = {n: round(sorted(v)[len(v) // 2], 1) for n, v in found.items()}
        return dict(sorted((n, m) for n, m in medians.items() if m >= 2))

    data = json.loads(WEIGHTS_FILE.read_text())
    if 'command' in seen:
        data['tests'] = heavy(seen['command'])
    for tag, relative in tags.items():
        if tag in seen:
            data['split'][relative] = heavy(seen[tag])
    print(json.dumps(data, indent=1))


def main(argv):
    if argv[:1] == ['command'] and len(argv) == 2:
        run_command_partition(int(argv[1]))
    elif argv[:1] == ['weights'] and len(argv) > 1:
        weights(argv[1:])
    else:
        sys.exit('usage: ci-race.py command <partition> | weights <command-N.jsonl | internal-scenario-N.jsonl>...')


if __name__ == '__main__':
    main(sys.argv[1:])
