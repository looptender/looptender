"""Behavioral parity across source-only, legacy and isolated packaged inspection."""
import base64
import copy
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch
import zipfile

from fixture_environment import isolated_environment
from test_project_work import register, work

ROOT = Path(__file__).resolve().parents[2]
PLUGIN = ROOT / 'integrations/bb-plugin-keepgoing'
SCRIPTS = PLUGIN / 'skills/keepgoing/scripts'

# Runs before the inspected program imports its helpers. An attempted command,
# network operation or filesystem mutation fails the test, even if caught by
# the helper's ordinary unavailable-input handling.
TRAP_RUNNER = r'''
import os, runpy, sys
violations = []
def audit(event, args):
    forbidden = event in {'subprocess.Popen', 'os.system', 'os.posix_spawn',
                          'os.remove', 'os.rename', 'os.mkdir', 'os.rmdir',
                          'os.link', 'os.symlink', 'os.chmod', 'os.truncate'}
    forbidden |= event.startswith('socket.')
    if event == 'open':
        forbidden |= bool(args[2] & (os.O_WRONLY | os.O_RDWR | os.O_CREAT | os.O_TRUNC))
    if event == 'import':
        forbidden |= args[0] in {'coordinator', 'coordinator_state'}
    if forbidden:
        violations.append(event)
        raise AssertionError('forbidden inspection operation: ' + event)
sys.addaudithook(audit)
entry = sys.argv[1]
sys.argv = sys.argv[1:]
sys.path.insert(0, os.path.dirname(entry))
code = 0
try:
    runpy.run_path(entry, run_name='__main__')
except SystemExit as error:
    code = error.code
assert not violations, violations
assert 'coordinator' not in sys.modules and 'coordinator_state' not in sys.modules
raise SystemExit(code)
'''

# Keep the same operation/import traps active while exercising import caches.
PRELOAD_RUNNER = TRAP_RUNNER.split('entry = sys.argv[1]')[0] + r'''
import importlib
from pathlib import Path
source, skill, work, target, mode = sys.argv[1:]
sys.path.insert(0, source)
if mode == 'path_order':
    # A previously listed archive must still win over an earlier source path.
    sys.path.append(str(Path(skill) / 'continuity-core.zip'))
else:
    preloaded = importlib.import_module(target)
if mode == 'module_path':
    preloaded.__path__ = [str(Path(work).parent)]
elif mode == 'spec_path':
    preloaded.__spec__.submodule_search_locations = [str(Path(work).parent)]
sys.path.insert(0, skill)
import _continuity
before = {key: value for key, value in sys.modules.items()
          if key == 'continuity' or key.startswith('continuity.')}
paths = list(sys.path)
try:
    legacy = importlib.import_module('project_work')
except SystemExit as error:
    after = {key: value for key, value in sys.modules.items()
             if key == 'continuity' or key.startswith('continuity.')}
    assert before.keys() == after.keys()
    assert all(after[key] is value for key, value in before.items())
    assert sys.path == paths
    assert not violations, violations
    raise
assert mode in {'same_archive', 'path_order'}, 'foreign preload was accepted'
assert legacy is _continuity.load('project_work')
assert legacy is importlib.import_module('project_work')
coverage = importlib.import_module('coordinator_coverage')
assert coverage is _continuity.load('coordinator_coverage')
assert legacy.Refused is coverage.Refused
assert all(sys.modules[key] is value for key, value in before.items())
assert legacy.WORK_LIMIT == 256 * 1024
code = legacy.main(['check', '--work', work, '--private'])
assert not violations, violations
assert 'coordinator' not in sys.modules and 'coordinator_state' not in sys.modules
raise SystemExit(code)
'''

# Adapter imports are explicit in this matrix; command/network/write traps
# remain active. Ordinary inspection retains the stricter import trap above.
BOOTSTRAP_RUNNER = TRAP_RUNNER.split('entry = sys.argv[1]')[0].replace(
    "forbidden |= args[0] in {'coordinator', 'coordinator_state'}", 'forbidden |= False').replace(
    'sys.addaudithook(audit)', '') + r'''
import importlib, types
from pathlib import Path
source, skill, work, target, entry, mode = sys.argv[1:]
sys.path.insert(0, source)
if target != 'none':
    importlib.import_module(target)
if mode == 'missing_after_preload':
    (Path(skill) / 'continuity-core.zip').unlink()
elif mode == 'corrupt_after_preload':
    (Path(skill) / 'continuity-core.zip').write_bytes(b'fictional corrupt archive')
sys.addaudithook(audit)
sentinel = types.ModuleType('_fictional_caller_state')
sentinel.value = object()
sys.modules[sentinel.__name__] = sentinel
names = {'_continuity', 'project_work', 'coordinator_coverage', 'coordinator',
         'coordinator_state', 'compact', sentinel.__name__}
def selected():
    return {k: v for k, v in sys.modules.items()
            if k in names or k == 'continuity' or k.startswith('continuity.')}
before = selected()
contents = {k: dict(vars(v)) for k, v in before.items()}
paths = list(sys.path)
try:
    namespace = runpy.run_path(str(Path(skill) / (entry + '.py')), run_name='example_entry')
except SystemExit:
    after = selected()
    assert before.keys() == after.keys()
    assert all(after[k] is v and vars(v) == contents[k] for k, v in before.items())
    assert paths == sys.path
    assert not violations, violations
    raise
assert mode == 'positive', 'foreign compatibility chain was accepted'
canonical = namespace['load']('project_work')
for _ in range(3):
    repeated = runpy.run_path(str(Path(skill) / (entry + '.py')), run_name='example_entry')
    assert repeated['load']('project_work') is canonical
if entry in {'project_work', 'coordinator_coverage'}:
    assert namespace['_impl'].Refused is canonical.Refused
else:
    assert namespace['Refused'] is canonical.Refused
    namespace['require'](True, 'fictional_assertion')
    assert namespace['private_read'](work) == Path(work).read_bytes()
    if entry in {'coordinator', 'compact'}:
        assert namespace['file_hash'](work)[0] == canonical.sha(Path(work).read_bytes())
assert all(sys.modules[k] is v for k, v in before.items())
code = canonical.main(['check', '--work', work, '--private'])
assert not violations, violations
raise SystemExit(code)
'''

COMPATIBILITY_ENTRIES = ('project_work', 'coordinator_coverage', 'coordinator',
                         'coordinator_state', 'compact')


@unittest.skipUnless(sys.platform in {'darwin', 'linux'}, 'Darwin/Linux only')
class ExtractionTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name).resolve()
        self.env = isolated_environment(self.root)
        self.env['PATH'] = '/nonexistent-example-bin'
        self.assertNotIn('BB_THREAD_ID', self.env)
        self.assertNotIn('BB_CLI', self.env)
        self.i, self.c, self.r = register(self.root)
        self.path = self.root / 'WORK.md'
        self.save(self.path, work.markdown(self.i, 'looptender-work', '# Fictional work'))
        # Copy only the source tool: no plugin, BB installation or database.
        self.source = self.root / 'standalone/tools/continuity'
        shutil.copytree(ROOT / 'tools/continuity', self.source,
                        ignore=shutil.ignore_patterns('__pycache__'))
        # Copy the distributed skill scripts, with no repository above them.
        self.skill = self.root / 'isolated-skill/scripts'
        shutil.copytree(SCRIPTS, self.skill, ignore=shutil.ignore_patterns('__pycache__'))
        asset = (PLUGIN / 'continuity-host-inspector-asset.ts').read_text()
        encoded = re.search(r'export const continuityHelperBase64 = ("[^";]+");', asset).group(1)
        self.archive = self.root / 'host-inspector.pyz'
        self.save(self.archive, base64.b64decode(json.loads(encoded)))
        self.entries = [
            (SCRIPTS / 'project_work.py', ['check']),
            (self.source / 'inspect_work.py', []),
            (self.archive, ['check']),
            (self.skill / 'project_work.py', ['check']),
        ]

    def save(self, path, raw):
        path.write_bytes(raw)
        path.chmod(0o600)

    def run_entry(self, entry, prefix, args, trapped=True):
        command = [sys.executable, '-I', '-B']
        if trapped:
            command += ['-c', TRAP_RUNNER]
        return subprocess.run(command + [str(entry), *prefix, *map(str, args)],
                              cwd=self.root, env=self.env, capture_output=True,
                              text=True, timeout=8)

    def parity(self, *args):
        before = {p: p.read_bytes() for p in self.root.rglob('*') if p.is_file()}
        outputs = []
        for entry, prefix in self.entries:
            result = self.run_entry(entry, prefix, ['--work', self.path, *args])
            self.assertEqual(result.stderr, '', result.stderr)
            outputs.append((result.returncode, json.loads(result.stdout)))
        self.assertTrue(all(output == outputs[0] for output in outputs), outputs)
        self.assertEqual({p: p.read_bytes() for p in self.root.rglob('*') if p.is_file()}, before)
        self.assertFalse(outputs[0][1]['objectiveComplete'])
        return outputs[0]

    def captures(self):
        context, assignments = self.root / 'context.json', self.root / 'assignments.json'
        self.save(context, json.dumps(self.c).encode())
        self.save(assignments, json.dumps(self.r).encode())
        return ['--context', context, '--assignments', assignments]

    def test_supplied_captures_holds_drift_and_omissions_keep_exact_parity(self):
        from datetime import datetime, timezone
        self.c['observedAt'] = datetime.now(timezone.utc).isoformat()
        self.r['revisions'][-1]['inventory']['observedAt'] = self.c['observedAt']
        for case in ('current', 'held', 'stale', 'source_drift', 'omitted'):
            with self.subTest(case=case):
                self.c['controls']['paused'] = case == 'held'
                if case == 'stale': self.c['observedAt'] = '2000-01-01T00:00:00Z'
                if case == 'source_drift': (self.root / 'ROADMAP.md').write_text('Changed fictional scope')
                flags = [] if case == 'omitted' else self.captures()
                status, report = self.parity(*flags, '--private')
                self.assertEqual(status, 1)
                self.assertEqual(len(report['items']), 3)
                self.assertEqual(report['verdict'], 'runtime_held' if case == 'held' else 'reconciliation_required')
                codes = {f['class'] for f in report['findings']}
                if case == 'current': self.assertIn('wait_obligation_resolved', codes)
                if case == 'source_drift': self.assertIn('source_drift', codes)
                if case == 'omitted': self.assertIn('coverage_inputs_unavailable', codes)

    def test_minimized_output_and_empty_scope_are_preserved(self):
        status, report = self.parity()
        self.assertEqual(status, 1)
        self.assertEqual(report['itemCount'], 3)
        self.assertNotIn('items', report)
        # Empty scope remains unavailable, even with scopeComplete declared.
        self.i = work.template('example-empty')
        self.i['scopeComplete'] = True
        self.save(self.path, work.markdown(self.i, 'looptender-work', '# Empty declaration'))
        status, report = self.parity('--private')
        self.assertEqual(status, 1)
        self.assertIn('empty_declared_inventory', {f['class'] for f in report['findings']})

    def test_no_findings_keeps_zero_exit_without_claiming_completion(self):
        from datetime import datetime, timezone
        self.i['items'] = self.i['items'][:1]
        self.i['workSources'][0]['itemIds'] = ['implementation']
        self.c['observedAt'] = datetime.now(timezone.utc).isoformat()
        self.r['revisions'][-1]['inventory']['observedAt'] = self.c['observedAt']
        self.c['objectiveAcceptance'] = {
            'goal': self.i['binding']['goal'], 'goalRevision': 1,
            'scopeRevision': 1, 'inventoryDigest': work.digest(work.inventory(self.i)),
            'accepted': True, 'evidenceRefs': ['example:acceptance'],
        }
        self.save(self.path, work.markdown(self.i, 'looptender-work', '# Declared acceptance'))
        status, report = self.parity(*self.captures(), '--private')
        self.assertEqual(status, 0)
        self.assertEqual(report['findings'], [])
        self.assertEqual(report['missingInputs'], [])
        self.assertFalse(report['objectiveComplete'])

    def test_legacy_checkpoint_retains_removed_obligation(self):
        previous = self.root / 'HANDOFF.md'
        self.save(previous, (Path(__file__).parent / 'fixtures/legacy-handoff.md').read_bytes())
        value, raw = work.parse_checkpoint(previous.read_bytes())
        self.save(self.path, raw)
        status, report = self.parity('--previous', previous, '--private')
        self.assertEqual(status, 1)
        self.assertNotIn('unfinished_item_removed', {f['class'] for f in report['findings']})
        value['revision'] += 1
        value['items'] = []
        self.save(self.path, work.markdown(value, 'looptender-work', '# Changed fictional work'))
        _, report = self.parity('--previous', previous, '--private')
        removed = [f for f in report['findings'] if f['class'] == 'unfinished_item_removed']
        self.assertEqual([f['subject'] for f in removed], ['review'])

    def test_exact_work_byte_boundary_and_invalid_inputs(self):
        raw = self.path.read_bytes()
        self.save(self.path, raw + b' ' * (work.WORK_LIMIT - len(raw)))
        status, report = self.parity('--private')
        self.assertEqual(status, 1)
        self.assertEqual(len(report['items']), 3)
        candidates = [self.path.read_bytes() + b' ', b'\xff', b'no machine fence',
                      raw.replace(b'"version": 1', b'"version": 1, "version": 1', 1)]
        for candidate in candidates:
            self.save(self.path, candidate)
            status, report = self.parity('--private')
            self.assertEqual(status, 1)
            self.assertEqual(report['verdict'], 'cannot_assess')
            self.assertNotIn('items', report)

    def test_large_inventory_is_complete_when_runtime_bridge_is_unavailable(self):
        row = copy.deepcopy(self.i['items'][2])
        rows = []
        for n in range(200):
            item = copy.deepcopy(row)
            item.update(id='task-%d' % n, dependsOn=[])
            rows.append(item)
        self.i['items'] = rows
        self.i['workSources'][0]['itemIds'] = [r['id'] for r in rows]
        self.save(self.path, work.markdown(self.i, 'looptender-work', '# Large fictional inventory'))
        _, report = self.parity(*self.captures(), '--private')
        self.assertEqual(len(report['items']), 200)
        self.assertIn('runtime_coverage_capacity_unavailable', {f['class'] for f in report['findings']})

    def test_private_capture_failures_and_missing_checkpoint_refuse(self):
        for flag in ('--context', '--assignments', '--previous'):
            with self.subTest(flag=flag):
                _, report = self.parity(flag, self.root / 'absent')
                self.assertEqual(report['verdict'], 'cannot_assess')
        self.path.chmod(0o644)
        _, report = self.parity()
        self.assertEqual(report['reason'], 'private_regular_file_required')

    def test_checkpoint_byte_boundary_and_nonregular_inputs(self):
        previous = self.root / 'HANDOFF.md'
        raw = (Path(__file__).parent / 'fixtures/legacy-handoff.md').read_bytes()
        _, saved_work = work.parse_checkpoint(raw)
        self.save(self.path, saved_work)
        self.save(previous, raw + b' ' * (work.CHECKPOINT_LIMIT - len(raw)))
        _, report = self.parity('--previous', previous)
        self.assertEqual(report['verdict'], 'reconciliation_required')
        self.save(previous, previous.read_bytes() + b' ')
        _, report = self.parity('--previous', previous)
        self.assertEqual(report['verdict'], 'cannot_assess')
        self.assertEqual(report['reason'], 'input_bound')
        previous.unlink()
        os.mkfifo(previous, 0o600)
        _, report = self.parity('--previous', previous)
        self.assertEqual(report['verdict'], 'cannot_assess')
        previous.unlink()
        previous.symlink_to(self.path)
        _, report = self.parity('--previous', previous)
        self.assertEqual(report['verdict'], 'cannot_assess')

    def test_standalone_cli_rejects_writes_and_runs_without_isolated_mode(self):
        entry = self.source / 'inspect_work.py'
        for flag in ('--output', '--execute', 'checkpoint', 'init'):
            result = self.run_entry(entry, [], ['--work', self.path, flag])
            self.assertEqual(result.returncode, 2)
        result = subprocess.run([sys.executable, '-B', str(entry), '--work', str(self.path)],
                                env=self.env, cwd=self.root, capture_output=True, text=True)
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertEqual(json.loads(result.stdout)['itemCount'], 3)

    def test_missing_corrupt_and_stale_skill_archive_never_fall_back(self):
        archive = self.skill / 'continuity-core.zip'
        original = archive.read_bytes()
        for raw in (None, b'not a zip', original + b' ', bytes([original[0] ^ 1]) + original[1:]):
            if raw == original: continue
            if raw is None: archive.unlink()
            else: self.save(archive, raw)
            for name, prefix in (('project_work.py', ['check']), ('coordinator_coverage.py', [])):
                result = self.run_entry(self.skill / name, prefix, ['--work', self.path])
                self.assertEqual(result.returncode, 1)
                self.assertEqual(json.loads(result.stdout)['reason'], 'continuity_core_unavailable')
                self.assertEqual(result.stderr, '')
        # A checkout entrypoint cannot silently use source if its distribution
        # artifact is bad either: exercise an isolated copy with a tools tree.
        shutil.copytree(ROOT / 'tools/continuity', self.root / 'tools/continuity')
        self.save(archive, b'bad archive')
        result = self.run_entry(self.skill / 'project_work.py', ['check'], ['--work', self.path])
        self.assertEqual(json.loads(result.stdout)['reason'], 'continuity_core_unavailable')

    def test_every_packaged_dependency_and_output_is_drift_checked(self):
        repo = self.root / 'drift-repo'
        plugin = repo / 'integrations/bb-plugin-keepgoing'
        (plugin / 'skills/keepgoing/scripts').mkdir(parents=True)
        names = ['continuity-host-inspector-generate.py', 'continuity-host-inspector-asset.ts',
                 'skills/keepgoing/scripts/_continuity.py', 'skills/keepgoing/scripts/continuity-core.zip']
        for name in names: shutil.copyfile(PLUGIN / name, plugin / name)
        with zipfile.ZipFile(self.archive) as archive:
            dependencies = [n for n in archive.namelist() if n != '__main__.py']
            for name in dependencies:
                path = repo / 'tools' / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_bytes((ROOT / 'tools' / name).read_bytes())
                self.assertEqual(archive.read(name), path.read_bytes())
            self.assertFalse(any('coordinator.py' in n or 'coordinator_state.py' in n for n in archive.namelist()))
        self.assertEqual(self.archive.read_bytes(), (self.skill / 'continuity-core.zip').read_bytes())
        command = [sys.executable, '-I', '-B', str(plugin / names[0]), '--check']
        self.assertEqual(subprocess.run(command, env=self.env, capture_output=True).returncode, 0)
        for path in [repo / 'tools' / n for n in dependencies] + [plugin / n for n in names[1:]]:
            with self.subTest(path=path.name):
                original = path.read_bytes()
                path.write_bytes(original + b'\n# fictional drift\n')
                result = subprocess.run(command, env=self.env, capture_output=True, text=True)
                self.assertEqual(result.returncode, 1)
                self.assertIn('continuity_helper_source_drift', result.stderr)
                self.assertEqual(path.read_bytes(), original + b'\n# fictional drift\n')
                path.write_bytes(original)

    def preload(self, source, target, mode):
        result = subprocess.run(
            [sys.executable, '-I', '-B', '-c', PRELOAD_RUNNER, str(source),
             str(self.skill), str(self.path), target, mode],
            cwd=self.root, env=self.env, capture_output=True, text=True, timeout=8)
        self.assertEqual(result.stderr, '', result.stderr)
        return result.returncode, json.loads(result.stdout)

    def assert_unavailable(self, output):
        self.assertEqual(output, (1, {
            'version': 1, 'verdict': 'cannot_assess', 'objectiveComplete': False,
            'reason': 'continuity_core_unavailable', 'autoAction': 'none',
        }))

    def test_foreign_source_preloads_refuse_without_changing_module_state(self):
        source = self.source / 'core/project_work.py'
        original = source.read_text()
        archive = self.skill / 'continuity-core.zip'
        packaged = archive.read_bytes()
        for drifted in (False, True):
            if drifted:
                changed, count = re.subn(r'^WORK_LIMIT = .*$', 'WORK_LIMIT = 64',
                                        original, flags=re.MULTILINE)
                self.assertEqual(count, 1)
                source.write_text(changed)
            for target in ('continuity', 'continuity.core',
                           'continuity.core.project_work', 'continuity.core.files'):
                with self.subTest(drifted=drifted, target=target):
                    self.assert_unavailable(self.preload(self.source.parent, target, 'foreign'))
        self.assertEqual(archive.read_bytes(), packaged)
        source.write_text(original)
        # The same valid WORK still produces the complete archive report in a
        # fresh process, rather than the drifted source's input_bound result.
        _, report = self.parity('--private')
        self.assertEqual(report['verdict'], 'reconciliation_required')
        self.assertEqual(len(report['items']), 3)

    def test_same_archive_preloads_and_repeated_imports_keep_exact_behavior(self):
        clean = self.run_entry(self.skill / 'project_work.py', ['check'],
                               ['--work', self.path, '--private'])
        expected = clean.returncode, json.loads(clean.stdout)
        self.assertEqual(expected[1]['verdict'], 'reconciliation_required')
        self.assertEqual(len(expected[1]['items']), 3)
        for target in ('continuity', 'continuity.core',
                       'continuity.core.project_work', 'continuity.core.files'):
            with self.subTest(target=target):
                self.assertEqual(self.preload(self.skill / 'continuity-core.zip',
                                             target, 'same_archive'), expected)
        source = self.source / 'core/project_work.py'
        source.write_text(re.sub(r'^WORK_LIMIT = .*$', 'WORK_LIMIT = 64',
                                 source.read_text(), flags=re.MULTILINE))
        self.assertEqual(self.preload(self.source.parent, 'continuity', 'path_order'), expected)

    def test_foreign_archive_and_package_search_paths_refuse(self):
        archive = self.skill / 'continuity-core.zip'
        other = self.root / 'other-core.zip'
        self.save(other, archive.read_bytes())
        for target in ('continuity', 'continuity.core', 'continuity.core.project_work'):
            with self.subTest(target=target):
                self.assert_unavailable(self.preload(other, target, 'foreign'))
        for target in ('continuity', 'continuity.core'):
            for mode in ('module_path', 'spec_path'):
                with self.subTest(target=target, mode=mode):
                    self.assert_unavailable(self.preload(archive, target, mode))

    def bootstrap_entry(self, source, target, entry, mode):
        result = subprocess.run(
            [sys.executable, '-I', '-B', '-c', BOOTSTRAP_RUNNER, str(source),
             str(self.skill), str(self.path), target, entry, mode],
            cwd=self.root, env=self.env, capture_output=True, text=True, timeout=8)
        self.assertEqual(result.stderr, '', result.stderr)
        return result.returncode, json.loads(result.stdout)

    def test_two_directory_bootstrap_and_adapter_caches_refuse(self):
        other = self.root / 'other-skill/scripts'
        shutil.copytree(self.skill, other)
        archive = self.skill / 'continuity-core.zip'
        original = archive.read_bytes()
        for state in ('valid', 'missing', 'corrupt'):
            if state == 'missing': archive.unlink()
            elif state == 'corrupt': archive.write_bytes(b'fictional corrupt archive')
            for entry in COMPATIBILITY_ENTRIES:
                for preload in ('_continuity', *COMPATIBILITY_ENTRIES):
                    with self.subTest(state=state, entry=entry, preload=preload):
                        self.assert_unavailable(self.bootstrap_entry(other, preload, entry, 'negative'))
        archive.write_bytes(original)

    def test_same_directory_bootstrap_adapters_and_path_selection_preserve_behavior(self):
        clean = self.run_entry(self.skill / 'project_work.py', ['check'],
                               ['--work', self.path, '--private'])
        expected = clean.returncode, json.loads(clean.stdout)
        other = self.root / 'other-skill/scripts'
        shutil.copytree(self.skill, other)
        for entry in COMPATIBILITY_ENTRIES:
            for preload in ('_continuity', *COMPATIBILITY_ENTRIES):
                with self.subTest(entry=entry, preload=preload):
                    self.assertEqual(self.bootstrap_entry(self.skill, preload, entry, 'positive'), expected)
            # A foreign directory first on sys.path must not select its adapters
            # or bootstrap when the invoked entrypoint belongs to this skill.
            self.assertEqual(self.bootstrap_entry(other, 'none', entry, 'positive'), expected)

    def test_cached_same_directory_modules_do_not_hide_damaged_packaging(self):
        archive = self.skill / 'continuity-core.zip'
        original = archive.read_bytes()
        for state in ('missing', 'corrupt'):
            if state == 'missing': archive.unlink()
            else: archive.write_bytes(b'fictional corrupt archive')
            # The bootstrap alone loads without reading the ZIP. Each entrypoint
            # must still validate its own ZIP before using any dependent import.
            for entry in COMPATIBILITY_ENTRIES:
                self.assert_unavailable(self.bootstrap_entry(self.skill, '_continuity', entry, 'negative'))
        archive.write_bytes(original)
        for entry in COMPATIBILITY_ENTRIES:
            for mode in ('missing_after_preload', 'corrupt_after_preload'):
                with self.subTest(entry=entry, mode=mode):
                    self.assert_unavailable(self.bootstrap_entry(self.skill, 'compact', entry, mode))
                    archive.write_bytes(original)
        bootstrap = self.skill / '_continuity.py'
        for raw in (None, b'fictional invalid python !'):
            if raw is None: bootstrap.unlink()
            else: bootstrap.write_bytes(raw)
            for entry in COMPATIBILITY_ENTRIES:
                self.assert_unavailable(self.bootstrap_entry(self.skill, 'none', entry, 'negative'))

    def test_distinct_generated_artifact_identities_do_not_mix(self):
        # Create a second independently valid artifact, solely in the fixture.
        repo = self.root / 'different-repo'
        plugin = repo / 'integrations/bb-plugin-keepgoing'
        target = plugin / 'skills/keepgoing/scripts'
        shutil.copytree(self.skill, target)
        shutil.copytree(ROOT / 'tools/continuity', repo / 'tools/continuity')
        generator = plugin / 'continuity-host-inspector-generate.py'
        shutil.copyfile(PLUGIN / generator.name, generator)
        source = repo / 'tools/continuity/core/project_work.py'
        source.write_text(re.sub(r'^WORK_LIMIT = .*$', 'WORK_LIMIT = 64',
                                 source.read_text(), flags=re.MULTILINE))
        subprocess.run([sys.executable, '-I', '-B', str(generator)], env=self.env, check=True)
        self.assertNotEqual((target / 'continuity-core.zip').read_bytes(),
                            (self.skill / 'continuity-core.zip').read_bytes())
        ordinary = self.skill
        for entry in COMPATIBILITY_ENTRIES:
            for preload in ('_continuity', 'project_work'):
                self.assert_unavailable(self.bootstrap_entry(target, preload, entry, 'negative'))
                self.skill = target
                self.assert_unavailable(self.bootstrap_entry(ordinary, preload, entry, 'negative'))
                self.skill = ordinary
        self.skill = target
        for entry in COMPATIBILITY_ENTRIES:
            result = self.bootstrap_entry(target, '_continuity', entry, 'positive')
            self.assertEqual(result[0], 1)
            self.assertEqual(result[1]['reason'], 'input_bound')
        self.skill = ordinary

    def test_bb_adapter_preserves_its_own_file_hash_deadline(self):
        # Importing the optional adapter here is explicit; inspection subprocesses
        # above reject this import. The extracted reader must honor the adapter's
        # operation budget without coupling it to an earlier inspection's budget.
        import coordinator
        source = self.root / 'ROADMAP.md'
        with patch.object(coordinator, 'OPERATION_END', 0):
            with self.assertRaisesRegex(work.Refused, 'operation_budget'):
                coordinator.file_hash(source)
        with patch.object(work.coverage.workflow, 'OPERATION_END', 0):
            hashed, raw = coordinator.file_hash(source, collect=True)
            self.assertEqual(raw, source.read_bytes())
            self.assertEqual(hashed, work.sha(raw))


if __name__ == '__main__':
    unittest.main()
