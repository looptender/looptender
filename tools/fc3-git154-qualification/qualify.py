#!/usr/bin/env python3
"""Offline overlay preparation; explicit --execute is a separately admitted native run."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import subprocess
import sys

BASE = 'e83c8c9c99a3de8461009bc560277a953d6d48f8'
OLD = b'git version 2.50.1 (Apple Git-155)'
NEW = b'git version 2.39.5 (Apple Git-154)'
PREFIX = 'tools/fc3-git154-qualification/'
ADDED_TEST = 'internal/sharedpaths/qualification_helpers_darwin_test.go'
WORKFLOW = '.github/workflows/fc3-git154-qualification.yml'
ROOT = Path(__file__).resolve().parents[2]

def digest(raw):
    return hashlib.sha256(raw).hexdigest()

def write_json(path, value):
    path.write_text(json.dumps(value, indent=2) + '\n')

def git(root, *args):
    return subprocess.check_output(['git', '-C', str(root), *args])

def delivery_workflow(template):
    """Exact activation transform; original manual candidate remains immutable."""
    start = template.index('on:\n')
    end = template.index('permissions:\n')
    template = template[:start] + "on:\n  push:\n    branches: [cb/fc3-git154-hosted-once]\n" + template[end:]
    template = template.replace('# INERT REVIEW CANDIDATE: outside .github/workflows; no event can execute this file.\n# Root must separately admit publication/placement and one exact-revision run.\n', '# One separately admitted disposable hosted job; no retry or clean reuse.\n')
    template = template.replace('    name: FC3 candidate evidence (not ordinary acceptance)\n', "    if: github.event.created == true && github.run_attempt == 1 && github.ref == 'refs/heads/cb/fc3-git154-hosted-once'\n    name: FC3 candidate evidence (not ordinary acceptance)\n")
    template = template.replace('${{ inputs.reviewed_sha }}', '${{ github.sha }}')
    template = template.replace("          assert not subprocess.check_output(['git','status','--porcelain'],text=True)\n", """          assert not subprocess.check_output(['git','status','--porcelain'],text=True)
          assert subprocess.check_output(['git','rev-parse','HEAD^'],text=True).strip()=='82cce9662d0eb209a49e84e05357ecfe28806e88'
          changed=subprocess.check_output(['git','diff','--name-only','HEAD^','HEAD'],text=True).splitlines()
          assert changed==['.github/workflows/fc3-git154-qualification.yml','tools/fc3-git154-qualification/qualify.py','tools/fc3-git154-qualification/test_qualify.py']
          import importlib.util,pathlib
          path=pathlib.Path('tools/fc3-git154-qualification/qualify.py').resolve()
          spec=importlib.util.spec_from_file_location('qualification',path)
          module=importlib.util.module_from_spec(spec);spec.loader.exec_module(module)
          module.verify_source(path.parents[2])
""")
    return template

def verify_source(root):
    subprocess.run(['git', '-C', str(root), 'merge-base', '--is-ancestor', BASE, 'HEAD'], check=True)
    changed = git(root, 'diff', '--name-only', BASE).decode().splitlines()
    if (root / WORKFLOW).exists() and (root / WORKFLOW).read_bytes() != delivery_workflow((root / PREFIX / 'qualification.workflow.yml').read_text()).encode():
        raise ValueError('qualification workflow differs from reviewed candidate')
    if any(not p.startswith(PREFIX) and p not in (ADDED_TEST, WORKFLOW) for p in changed):
        raise ValueError('source outside qualification ownership changed')
    # Include untracked files: no injected Go/compiler inputs outside the owned tool.
    extra = git(root, 'ls-files', '--others', '--exclude-standard').decode().splitlines()
    if any(not p.startswith(PREFIX) and p != ADDED_TEST for p in extra):
        raise ValueError('unreviewed untracked inputs')
    manifest = json.loads((root / PREFIX / 'source.json').read_text())
    for name, h in manifest.items():
        if digest((root / name).read_bytes()) != h:
            raise ValueError('frozen source hash mismatch: ' + name)
    return manifest

def replacements(sources):
    """Exactly two files/three literal occurrences. No acceptance-guard removal."""
    counts = {'internal/sharedpaths/collect_darwin.go': 1,
              'internal/sharedpaths/scratch_ownership_darwin_test.go': 2}
    if set(sources) != set(counts):
        raise ValueError('overlay file inventory')
    out = {}
    for name, raw in sources.items():
        if raw.count(OLD) != counts[name] or NEW in raw:
            raise ValueError('overlay edit inventory')
        out[name] = raw.replace(OLD, NEW)
    return out

def prepare(root, dest):
    manifest = verify_source(root)
    dest.mkdir(mode=0o700, parents=False, exist_ok=False)
    paths = ['internal/sharedpaths/collect_darwin.go', 'internal/sharedpaths/scratch_ownership_darwin_test.go']
    changed = replacements({p: (root / p).read_bytes() for p in paths})
    mapping, receipt = {}, []
    for name, raw in changed.items():
        target = dest / Path(name).name
        target.write_bytes(raw)
        mapping[str(root / name)] = str(target)
        receipt.append({'path': name, 'before': manifest[name], 'after': digest(raw), 'edits': 1 if name == paths[0] else 2})
    write_json(dest / 'overlay.json', {'Replace': mapping})
    write_json(dest / 'preparation.json', {'version': 1, 'base': BASE, 'head': git(root, 'rev-parse', 'HEAD').decode().strip(), 'source': manifest, 'candidate_inputs': {str(p.relative_to(root)): digest(p.read_bytes()) for p in sorted((root / PREFIX).glob('*')) if p.is_file()} | {ADDED_TEST: digest((root / ADDED_TEST).read_bytes())}, 'edits': receipt, 'native_executed': False})
    return dest / 'overlay.json'

GROUPS = [
    ('admission', ['TestSharedPathsExactProtectedProfile', 'TestSharedPathsNativeAdmissionStages']),
    ('index', ['TestSharedPathsScratchOwnership', 'TestSharedPathsScratchNeverDeletesReplacement', 'TestSharedPathsNativeIndexSentinel', 'TestSharedPathsNativeSentinelPublicationControl']),
    ('net', ['TestSharedPathsNativeNetAndOriginalInventory']),
    ('refusals', ['TestSharedPathsNativeRefusals', 'TestSharedPathsConfigPolicy', 'TestSharedPathsIndexBeforeGit', 'TestQualificationHelpers']),
    ('guardian', ['TestGuardianParentNative', 'TestGuardianParentSignalAndCloseRefusal', 'TestGuardianParentCancellation', 'TestGuardianParentResidualChild', 'TestGuardianParentClosingIdentity', 'TestGuardianNativeRefusals', 'TestGuardianNativeMalformedAdmission']),
    ('closing', ['TestSharedPathsCollectorCleanupPrecedence', 'TestSharedPathsScratchCloseErrorLatch', 'TestSharedPathsAcquisitionCloseErrorPrecedence', 'TestSharedPathsGuardianFailedAcquisitionCleanup', 'TestSharedPathsOperationFinalFences', 'TestSharedPathsOperationTokenAndClosingAdmission']),
]
REQUIRED_SUBTESTS = {
    'net': {'TestSharedPathsNativeNetAndOriginalInventory/' + s for s in ['clean', 'committed', 'committed_cancellation', 'staged_cancellation', 'untracked_exclusion', 'tracked_Unicode']},
    'index': {'TestSharedPathsNativeIndexSentinel/' + s for s in ['stat-only', 'committed-cancel', 'staged-cancel', 'changed', 'racy']},
    'refusals': {'TestQualificationHelpers/' + s for s in ['clean', 'process', 'external', 'textconv', 'fsmonitor', 'hooks']},
}

def check_go_events(raw, names, required=(), failure=None, marker=None,
                    package='github.com/looptender/looptender/internal/sharedpaths'):
    if len(raw) > 16 * 1024 * 1024:
        raise ValueError('receipt limit')
    events = [json.loads(line) for line in raw.splitlines() if line]
    starts, ends, failures = {}, {}, set()
    package_ends = []
    assertion_output = []
    for e in events:
        action, name = e.get('Action'), e.get('Test')
        if e.get('Package') != package:
            raise ValueError('package identity mismatch')
        if action == 'output' and name == failure:
            assertion_output.append(e.get('Output', ''))
        if action == 'skip':
            raise ValueError('skip is not qualification')
        if name and action == 'run':
            starts[name] = starts.get(name, 0) + 1
        if name and action in ('pass', 'fail'):
            ends[name] = ends.get(name, 0) + 1
            if action == 'fail': failures.add(name)
        if not name and action in ('pass', 'fail'):
            package_ends.append(action)
        if not name and action == 'fail' and failure is None:
            raise ValueError('package failure')
    if set(n.split('/')[0] for n in starts) != set(names) or starts != ends or any(n != 1 for n in starts.values()):
        raise ValueError('named execution inventory')
    if not set(required).issubset(starts):
        raise ValueError('required cases absent')
    if failure is None:
        if failures or package_ends != ['pass']: raise ValueError('no complete pass')
    elif package_ends != ['fail'] or failure not in failures or marker is None or marker not in ''.join(assertion_output):
        raise ValueError('control missed intended assertion')
    return {'started': sorted(starts), 'failed': sorted(failures),
            'intended_failure': failure, 'other_failures': sorted(failures - {failure})}

# Retained, narrowly scoped omission controls; test emergency cleanup is never edited.
CONTROLS = [
    ('refresh', 'internal/sharedpaths/git_darwin.go', 'diff.autoRefreshIndex=true', 'diff.autoRefreshIndex=false', 'TestSharedPathsNativeIndexSentinel', 'TestSharedPathsNativeIndexSentinel/committed-cancel', 'paths='),
    ('signal', 'internal/sharedpaths/guardian_parent_darwin.go', 'signalOK = signal(-pid, unix.SIGKILL) == nil', 'signalOK = true; _ = signal', 'TestGuardianParentResidualChild', 'TestGuardianParentResidualChild', 'known remaining child not observed exiting before leader reap'),
    ('correlation', 'internal/sharedpaths/guardian_protocol.go', 'if got != b {', 'if false {', 'TestGuardianStatus', 'TestGuardianStatus', 'invalid stream admitted'),
    ('identity', 'internal/sharedpaths/scratch_darwin.go', 'if s.fileIdentity(n) != nil {', 'if false {', 'TestSharedPathsScratchNeverDeletesReplacement', 'TestSharedPathsScratchNeverDeletesReplacement', 'cleanup deleted same-UID replacement'),
    ('deadline', 'internal/sharedpaths/operation.go', 'if b.check() != nil {\n\t\treturn refusal("deadline")\n\t}\n\treturn out', '// qualification omission\n\treturn out', 'TestSharedPathsOperationFinalFences', 'TestSharedPathsOperationFinalFences/serialization20s', 'final fence:'),
]

def run_command(args, log, env, seconds=120, cwd=ROOT):
    # Timeout is unknown settlement: no retry or subsequent group. subprocess timeout
    # only terminates its immediate process; it is not descendant cleanup evidence.
    with log.open('xb') as out:
        result = subprocess.run(args, cwd=cwd, env=env, stdout=out, stderr=subprocess.STDOUT, timeout=seconds)
    if log.stat().st_size > 16 * 1024 * 1024:
        raise ValueError('receipt limit exceeded')
    return result.returncode

def identity(env, dest):
    if platform.system() != 'Darwin' or platform.machine() != 'arm64' or env.get('RUNNER_OS') != 'macOS' or env.get('RUNNER_ARCH') != 'ARM64' or env.get('ImageVersion') != '20261130.0572.1':
        raise ValueError('unreviewed platform/image')
    def read(args):
        r = subprocess.run(args, env=env, capture_output=True, timeout=5, check=True)
        if len(r.stdout) > 4096 or r.stderr: raise ValueError('identity output')
        return r.stdout.decode().strip()
    if read(['/usr/bin/sw_vers', '-productVersion']) != '15.8.2' or read(['/usr/bin/sw_vers', '-buildVersion']) != '24H232':
        raise ValueError('unreviewed OS build')
    clean = dict(env)
    for key in list(clean):
        if key.startswith('GIT_') or key in ('DEVELOPER_DIR', 'SDKROOT'): del clean[key]
    clean.update(PATH='/usr/bin:/bin', LC_ALL='C', GIT_CONFIG_NOSYSTEM='1', GIT_CONFIG_SYSTEM='/dev/null', GIT_CONFIG_GLOBAL='/dev/null')
    def fixed(args):
        r = subprocess.run(args, env=clean, capture_output=True, timeout=5, check=True)
        if len(r.stdout) > 4096 or r.stderr: raise ValueError('fixed identity output')
        return r.stdout.decode().strip()
    if fixed(['/usr/bin/git', '--version']) != NEW.decode(): raise ValueError('unreviewed fixed Git')
    resolved = Path(fixed(['/usr/bin/xcrun', '--find', 'git']))
    if not resolved.is_absolute() or not str(resolved).startswith(('/Applications/Xcode', '/Library/Developer/')): raise ValueError('unreviewed resolved Git location')
    files = []
    for path in [Path('/usr/bin/git'), resolved]:
        s = path.stat()
        files.append({'path': str(path), 'device': s.st_dev, 'inode': s.st_ino, 'size': s.st_size, 'mode': s.st_mode, 'sha256': digest(path.read_bytes())})
    record = {'image': env['ImageVersion'], 'version': NEW.decode(), 'developer': fixed(['/usr/bin/xcode-select', '-p']), 'files': files}
    write_json(dest, record)
    return record

def execute(root, dest, overlay):
    env = dict(os.environ, GOTOOLCHAIN='local', GOPROXY='off', GOSUMDB='off', FC3_QUALIFICATION_FIXTURES='git154')
    opening = identity(env, dest / 'identity-opening.json')
    if subprocess.check_output(['go', 'version'], env=env).decode().strip() != 'go version go1.26.11 darwin/arm64': raise ValueError('unreviewed Go')
    original = dest / 'production-fence.jsonl'
    code = run_command(['go', 'test', '-json', './internal/sharedpaths', '-run', '^TestQualificationProductionFence$', '-count=1', '-timeout=30s'], original, env, 45, root)
    if code: raise ValueError('unmodified production refusal failed')
    check_go_events(original.read_bytes(), ['TestQualificationProductionFence'])
    for label, names in GROUPS:
        log = dest / (label + '.jsonl')
        code = run_command(['go', 'test', '-json', '-race', '-overlay', str(overlay), './internal/sharedpaths', '-run', '^(' + '|'.join(names) + ')$', '-count=1', '-timeout=90s'], log, env, cwd=root)
        if code: raise ValueError('stage failure: ' + label)
        write_json(dest / (label + '-execution.json'), check_go_events(log.read_bytes(), names, REQUIRED_SUBTESTS.get(label, ())))
    for label, path, old, new, name, failed, marker in CONTROLS:
        original = (root / path).read_text()
        if original.count(old) != 1: raise ValueError('control source changed')
        mutated = dest / ('omit-' + label + '.go'); mutated.write_text(original.replace(old, new))
        mapping = json.loads(overlay.read_text()); mapping['Replace'][str(root / path)] = str(mutated)
        control = dest / ('omit-' + label + '.json'); write_json(control, mapping)
        log = dest / ('omit-' + label + '.jsonl')
        code = run_command(['go', 'test', '-json', '-overlay', str(control), './internal/sharedpaths', '-run', '^' + name + '$', '-count=1', '-timeout=30s'], log, env, 45, root)
        if code == 0: raise ValueError('control unexpectedly passed')
        # Explicit expected markers are filled from inspected original assertions.
        check_go_events(log.read_bytes(), [name], failure=failed, marker=marker)
    binary = dest / 'candidate-cli'
    if run_command(['go', 'build', '-overlay', str(overlay), '-o', str(binary), './cmd/looptender'], dest / 'build.log', env, cwd=root): raise ValueError('build failed')
    write_json(dest / 'binary.json', {'sha256': digest(binary.read_bytes()), 'overlay_sha256': digest(overlay.read_bytes()), 'head': git(root, 'rev-parse', 'HEAD').decode().strip(), 'provenance': 'recorded overlay working-tree build; not an unmodified production binary'})
    if run_command(['go', 'version', '-m', str(binary)], dest / 'binary-build-info.txt', env, 10, root): raise ValueError('build metadata unavailable')
    node_env = dict(env, KEEPGOING_TEST_BINARY=str(binary))
    log = dest / 'connected.jsonl'
    if run_command(['node', '--import', 'tsx', '--test', '--test-reporter', str(root / PREFIX / 'reporter.mjs'), 'shared-paths-connected.test.ts'], log, node_env, 120, root / 'integrations/bb-plugin-keepgoing'): raise ValueError('connected failed')
    check_js(log.read_bytes())
    if identity(env, dest / 'identity-closing.json') != opening: raise ValueError('binary identity changed')
    verify_source(root)
    # Other required controls remain explicit, not silently certified by this subset.
    write_json(dest / 'execution.json', {'executed_groups': [x[0] for x in GROUPS], 'candidate_only': True, 'production_admitted': False, 'remaining': ['independent result review', 'helper guard omission controls']})

def check_js(raw):
    rows = [json.loads(x) for x in raw.splitlines() if x]
    passes = [r['name'] for r in rows if r['type'] == 'test:pass' and not r.get('skip')]
    required = ['registered shared paths CLI connects fictional SDK to built command and guardian', 'linked overlap and private map share actual frozen membership', 'anonymous same-worktree output omits supplied identifiers and bindings', 'wrong caller token never dispatches collection or adopts returned token', 'closing roster change withholds real collected result and private map']
    if sorted(passes) != sorted(required) or any(r['type'] == 'test:fail' or r.get('skip') for r in rows): raise ValueError('JS named execution inventory')

def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--execute', action='store_true')
    args = parser.parse_args()
    dest = args.output.resolve()
    if dest.is_relative_to(ROOT): raise ValueError('evidence must be outside checkout')
    overlay = prepare(ROOT, dest)
    if args.execute:
        try: execute(ROOT, dest, overlay)
        except Exception as error:
            write_json(dest / 'STOP.json', {'status': 'not_qualified', 'reason': type(error).__name__, 'message': str(error)[:400], 'settlement': 'not_inferred', 'retry': False})
            raise

if __name__ == '__main__': main()
