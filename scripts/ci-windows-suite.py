#!/usr/bin/env python3
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys

MODULE = 'github.com/looptender/looptender/'
ALONE = {
    'command': 'cmd/looptender',
    'scenario': 'internal/scenario',
    'supervise': 'internal/supervise',
}
REST = 'packages'
SUITES = (*ALONE, REST)
GO_TEST = ('go', 'test', '-json', '-count=1', '-p=1', '-timeout=40m')
GIT = r'C:\Program Files\Git\cmd'
MAX_LISTED = 200


def share(suite, packages):
    missing = sorted(set(ALONE.values()) - set(packages))
    if missing:
        raise ValueError(f'a package with a job of its own is gone: {missing}')
    if suite == REST:
        return sorted(set(packages) - set(ALONE.values()))
    return [ALONE[suite]]


def test_folders(files):
    return {Path(name).parent.as_posix() for name in files
            if name.endswith('_test.go') and 'testdata' not in Path(name).parts}


def check_listed(packages, files):
    unlisted = sorted(test_folders(files) - set(packages))
    if unlisted:
        raise ValueError(f'go list leaves out folders with tests: {unlisted}')


def path_without_sh(path, separator=os.pathsep):
    kept = [folder for folder in path.split(separator)
            if folder and not (Path(folder) / 'sh.exe').exists()]
    return separator.join([GIT, *kept])


class Results:
    def __init__(self, packages):
        self.packages = {package: None for package in packages}
        self.tests = {}
        self.output = {}

    def add(self, event):
        package = event.get('Package', '').removeprefix(MODULE)
        name = event.get('Test')
        action = event.get('Action')
        if action in ('output', 'build-output'):
            if name:
                self.output.setdefault((package, name), []).append(event['Output'])
                return ''
            return event['Output']
        if name:
            key = (package, name)
            if action in ('run', 'pass', 'fail', 'skip'):
                self.tests[key] = action
            if action == 'fail':
                return ''.join(self.output.pop(key, []))
            if action in ('pass', 'skip'):
                self.output.pop(key, None)
        elif action in ('pass', 'fail', 'skip'):
            self.packages[package] = action
        return ''

    def count(self, *actions):
        return sum(action in actions for (_, name), action in self.tests.items() if '/' not in name)

    def failures(self):
        found = []
        for (package, name), action in sorted(self.tests.items()):
            if action == 'fail':
                found.append(f'{package} {name}')
            elif action == 'run':
                found.append(f'{package} {name} (did not finish)')
        broken = {package for (package, _), action in self.tests.items() if action in ('fail', 'run')}
        for package, action in sorted(self.packages.items()):
            if action is None:
                found.append(f'{package} (no result)')
            elif action == 'fail' and package not in broken:
                found.append(f'{package} (failed to build, or failed outside a test)')
        return found


def report(suite, results, code):
    failures = results.failures()
    ran = results.count('pass', 'fail', 'run')
    lines = [
        f'### Windows: {suite}',
        '',
        '| Packages | Passed | Failed | Skipped |',
        '| ---: | ---: | ---: | ---: |',
        f"| {len(results.packages)} | {results.count('pass')} | {results.count('fail', 'run')} | {results.count('skip')} |",
        '',
        'The counts are top-level tests.',
    ]
    if failures:
        lines += ['', 'Failed:', '', '```', *failures[:MAX_LISTED]]
        if len(failures) > MAX_LISTED:
            lines.append(f'and {len(failures) - MAX_LISTED} more, in the job log')
        lines.append('```')
    if not ran:
        lines += ['', '**No test ran, so this job fails.**']
    if code and not failures:
        lines += ['', f'**`go test` exited with code {code} and named no failed test.**']
    return '\n'.join(lines) + '\n', bool(code or failures or not ran)


def run(command, results):
    with subprocess.Popen(command, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                          stderr=subprocess.STDOUT, text=True, encoding='utf-8', errors='replace') as process:
        for line in process.stdout:
            try:
                event = json.loads(line)
            except ValueError:
                event = None
            print(results.add(event) if isinstance(event, dict) else line, end='', flush=True)
    for (package, name), lines in results.output.items():
        if results.tests.get((package, name)) == 'run':
            print(f'{package} {name} did not finish:\n' + ''.join(lines), flush=True)
    return process.returncode


def lines_of(*command):
    return subprocess.check_output(command, text=True, encoding='utf-8').splitlines()


def main(argv):
    if len(argv) != 1 or argv[0] not in SUITES:
        sys.exit(f"usage: ci-windows-suite.py {'|'.join(SUITES)}")
    sys.stdout.reconfigure(encoding='utf-8', errors='replace')
    if os.name == 'nt':
        os.environ['PATH'] = path_without_sh(os.environ['PATH'])
        if shutil.which('sh') or not shutil.which('git') or not shutil.which('taskkill'):
            sys.exit('ci-windows-suite: PATH must have git and System32, and no sh')
    listed = [package.removeprefix(MODULE) for package in lines_of('go', 'list', './...')]
    check_listed(listed, lines_of('git', 'ls-files', '*_test.go'))
    packages = share(argv[0], listed)
    print(f'{len(packages)} of {len(listed)} packages in this job:', *packages, sep='\n  ', flush=True)
    results = Results(packages)
    code = run([*GO_TEST, *('./' + package for package in packages)], results)
    text, failed = report(argv[0], results, code)
    print(text)
    if os.environ.get('GITHUB_STEP_SUMMARY'):
        with open(os.environ['GITHUB_STEP_SUMMARY'], 'a', encoding='utf-8') as summary:
            summary.write(text)
    return int(failed)


if __name__ == '__main__':
    sys.exit(main(sys.argv[1:]))
