#!/usr/bin/env python3
import json
import os
import re
import subprocess
import sys


def ran_any(lines):
    results = [l for l in lines if re.match(r'(ok|FAIL)\s+\S+\s', l)]
    return any('[no tests to run]' not in l for l in results)


def main(argv):
    if argv[:2] != ['go', 'test'] or len(argv) < 3:
        sys.exit('usage: ci-go-test-ran.py go test [flags] [packages]')
    expected = os.environ.get('CI_GO_EXPECT_PASS', '').split()
    if expected:
        depth = expected[0].count('/')
        argv = ['go', 'test', '-json', *argv[2:]]
    process = subprocess.Popen(argv, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                               text=True, errors='replace')
    lines = []
    passed = []
    for line in process.stdout:
        if expected:
            try:
                event = json.loads(line)
            except json.JSONDecodeError:
                event = {'Output': line}
            name = event.get('Test')
            if event.get('Action') == 'pass' and name and name.count('/') == depth:
                passed.append(name)
            line = event.get('Output', '')
        sys.stdout.write(line)
        sys.stdout.flush()
        if not expected:
            lines.append(line)
    code = process.wait()
    if code:
        return code
    if expected:
        if sorted(passed) != sorted(expected):
            print(f'ci-go-test-ran: expected passes {sorted(expected)}, got {sorted(passed)}', file=sys.stderr)
            return 1
        return 0
    if not ran_any(lines):
        print('ci-go-test-ran: go test succeeded but no test ran: the -run pattern '
              'matches nothing (was a test renamed?)', file=sys.stderr)
        return 1
    return 0


if __name__ == '__main__':
    sys.exit(main(sys.argv[1:]))
