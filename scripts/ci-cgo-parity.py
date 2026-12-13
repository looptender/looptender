#!/usr/bin/env python3
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile

ROOT = Path(os.environ.get('CI_CGO_PARITY_ROOT') or Path(__file__).resolve().parents[1])
PACKAGE = './cmd/looptender'
TARGETS = ('darwin/arm64', 'darwin/amd64')
RUNTIME_CGO = 'runtime/cgo/'
REFUSAL = 'legacy-retire requires the reviewed Darwin native backend; no action taken'

COUNTERPARTS = {
    'github.com/looptender/looptender/internal/legacyretire/native_darwin.go': (
        'github.com/looptender/looptender/internal/legacyretire/native_other.go',
        'legacy-retire refuses with exit 1 before reading any file; Supported is false and every native call is ErrUnavailable',
    ),
    'tailscale.com/control/controlclient/sign_supported.go': (
        'tailscale.com/control/controlclient/sign_unsupported.go',
        'registration requests go unsigned, the default when no MachineCertificateSubject system policy is set',
    ),
    'github.com/tailscale/certstore/certstore.go': (None, 'imported only by sign_supported.go'),
    'github.com/tailscale/certstore/certstore_darwin.go': (None, 'imported only by sign_supported.go'),
}

LIST_FORMAT = '{{$p := .ImportPath}}{{range .GoFiles}}{{$p}}/{{.}}\n{{end}}{{range .CgoFiles}}{{$p}}/{{.}}\n{{end}}'


def compiled_files(target, cgo):
    goos, goarch = target.split('/')
    env = dict(os.environ, GOOS=goos, GOARCH=goarch, CGO_ENABLED=cgo)
    out = subprocess.run(['go', 'list', '-deps', '-f', LIST_FORMAT, PACKAGE],
                         cwd=ROOT, env=env, check=True, capture_output=True, text=True).stdout
    return {line for line in out.splitlines() if line}


def compare(target, without_cgo, with_cgo, table=COUNTERPARTS):
    problems = []
    cgo_only = {f for f in with_cgo - without_cgo if not f.startswith(RUNTIME_CGO)}
    plain_only = without_cgo - with_cgo
    for f in sorted(cgo_only - set(table)):
        problems.append(f'{target}: {f} is compiled only with cgo and has no counterpart or stated behaviour in scripts/ci-cgo-parity.py')
    for f in sorted(set(table) - cgo_only):
        problems.append(f'{target}: {f} is listed in scripts/ci-cgo-parity.py but is no longer compiled only with cgo')
    expected_plain = {pair[0] for pair in table.values() if pair[0]}
    for f in sorted(plain_only - expected_plain):
        problems.append(f'{target}: {f} is compiled only without cgo and is not the stated counterpart of a cgo-only file')
    for f in sorted(expected_plain - plain_only):
        problems.append(f'{target}: stated counterpart {f} is not compiled only without cgo')
    for f, (_, behaviour) in sorted(table.items()):
        if not behaviour.strip():
            problems.append(f'{target}: {f} has no stated behaviour without cgo')
    return problems


def release_builds_without_cgo(script):
    builds = [line for line in script.splitlines() if re.search(r'\bgo build\b', line)]
    if not builds:
        return ['scripts/build-release.sh has no go build line']
    return [f'scripts/build-release.sh builds without CGO_ENABLED=0: {line.strip()}'
            for line in builds if not re.search(r'(^|\s|\()CGO_ENABLED=0\s', line)]


def check():
    problems = release_builds_without_cgo((ROOT / 'scripts/build-release.sh').read_text())
    for target in TARGETS:
        problems += compare(target, compiled_files(target, '0'), compiled_files(target, '1'))
    if problems:
        sys.exit('\n'.join(problems))
    print(f'ci-cgo-parity: {len(COUNTERPARTS)} cgo-only Darwin files have stated release-build behaviour on {", ".join(TARGETS)}.')


def smoke(binary):
    with tempfile.TemporaryDirectory(prefix='cgo-parity-') as home:
        ticket = Path(home) / 'ticket.json'
        selection = Path(home) / 'selection.json'
        env = {'HOME': home, 'PATH': '/usr/bin:/bin', 'XDG_CONFIG_HOME': home}
        for args in (['reconcile', '--ticket', str(ticket)],
                     ['prepare', '--selection', str(selection), '--ticket', str(ticket)],
                     ['execute', '--selection', str(selection), '--ticket', str(ticket)]):
            run = subprocess.run([binary, 'legacy-retire', *args], env=env, capture_output=True, text=True, timeout=60)
            if run.returncode != 1 or run.stderr.strip() != REFUSAL or run.stdout:
                sys.exit(f'legacy-retire {args[0]} without cgo: exit {run.returncode}, stdout {run.stdout!r}, stderr {run.stderr!r}')
            if any(Path(home).iterdir()):
                sys.exit(f'legacy-retire {args[0]} without cgo created {sorted(p.name for p in Path(home).iterdir())}')
    print('ci-cgo-parity: the non-cgo executable refuses legacy-retire and writes nothing.')


def main(argv):
    if argv == ['--check']:
        check()
    elif len(argv) == 2 and argv[0] == '--smoke':
        smoke(argv[1])
    else:
        sys.exit('usage: ci-cgo-parity.py --check | --smoke EXECUTABLE')


if __name__ == '__main__':
    main(sys.argv[1:])
