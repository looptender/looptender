#!/usr/bin/env python3
"""Exercise a relocated built CLI with fictional files; no installed/live actions."""
import argparse
import copy
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import shutil
import stat
import subprocess
import sys
import tempfile
import tarfile
import zipfile
import unittest

sys.dont_write_bytecode = True
ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / 'tools/coordinator-workflow'))
sys.path.insert(0, str(ROOT / 'tools/continuity/tests'))
from test_projection import fixture, shadow
from fixture_environment import isolated_environment

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('binary', type=Path)
parser.add_argument('--archives', type=Path, help='also verify all six release archives before native smoke')
options, tests = parser.parse_known_args()
BINARY = options.binary.resolve(strict=True)

def verify_archives(directory):
    archive = (ROOT / 'internal/memoryresources/continuity.zip').read_bytes()
    manifest = (ROOT / 'internal/memoryresources/manifest.json').read_bytes()
    identity = hashlib.sha256(manifest).hexdigest().encode()
    checksums = {line.split()[1]: line.split()[0] for line in (directory / 'checksums.txt').read_text().splitlines()}
    seen = set()
    for path in sorted(directory.glob('keepgoing_*')):
        raw = path.read_bytes()
        if hashlib.sha256(raw).hexdigest() != checksums.get(path.name):
            raise RuntimeError('release archive checksum mismatch')
        if path.suffix == '.zip':
            with zipfile.ZipFile(path) as z:
                names = z.namelist()
                binaries = [n for n in names if n.endswith('/keepgoing.exe')]
                if len(binaries) != 1: raise RuntimeError('release binary membership')
                data = z.read(binaries[0])
        else:
            with tarfile.open(path) as t:
                names = t.getnames()
                binaries = [n for n in names if n.endswith('/keepgoing')]
                if len(binaries) != 1: raise RuntimeError('release binary membership')
                data = t.extractfile(binaries[0]).read()
        target = next((osname + '_' + arch for osname in ('darwin', 'linux', 'windows')
                       for arch in ('amd64', 'arm64') if '_' + osname + '_' + arch + '.' in path.name), None)
        if target is None or target in seen: raise RuntimeError('release target membership')
        seen.add(target)
        if archive not in data or manifest not in data or identity not in data:
            raise RuntimeError('release binary lost exact embedded resources: ' + target)
        if not all(any(n.endswith('/' + name) for n in names) for name in ('LICENSE', 'LICENSING.md', 'THIRD_PARTY_NOTICES', 'LICENSES/Apache-2.0.txt')):
            raise RuntimeError('release notices missing')
    if len(seen) != 6: raise RuntimeError('release target missing')
    print(json.dumps({'releaseTargetsVerified': sorted(seen), 'resourceManifestSHA256': identity.decode()}), flush=True)


class PackagedMemory(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.temp = tempfile.TemporaryDirectory(prefix='memory-artifact-')
        cls.root = Path(cls.temp.name).resolve()
        cls.install = cls.root / 'relocated café-项目'
        cls.install.mkdir(mode=0o700)
        cls.binary = cls.install / 'keepgoing'
        shutil.copyfile(BINARY, cls.binary)
        cls.binary.chmod(0o500)
        cls.alias = cls.install / 'looptender'
        cls.alias.symlink_to('keepgoing')
        cls.install.chmod(0o500)
        print(json.dumps({'binarySHA256': hashlib.sha256(cls.binary.read_bytes()).hexdigest(),
                          'platform': sys.platform, 'python': sys.version.split()[0]}), flush=True)

    @classmethod
    def tearDownClass(cls):
        cls.install.chmod(0o700)
        cls.temp.cleanup()

    def setUp(self):
        temp = tempfile.TemporaryDirectory(dir=self.root)
        self.addCleanup(temp.cleanup)
        self.base = Path(temp.name)
        self.env = isolated_environment(self.base)
        self.bin = self.base / 'bin'
        self.bin.mkdir()
        (self.bin / 'python3').symlink_to(Path(sys.executable).resolve())
        self.env['PATH'] = str(self.bin)  # No BB, provider, package manager or git.
        self.cwd = self.base / 'cwd'
        self.cwd.mkdir()
        self.data = self.base / 'evidence'
        self.data.mkdir(mode=0o700)
        self.work, self.capture = fixture(self.data)
        self.wp = self.save('WORK.md', shadow.work.markdown(self.work, 'looptender-work', '# Fictional'))
        self.capture['workSha256'] = shadow.work.sha(self.wp.read_bytes())
        self.capture['observedAt'] = datetime.now(timezone.utc).isoformat()

    def save(self, name, raw):
        p = self.data / name
        p.write_bytes(raw)
        p.chmod(0o600)
        return p

    def call(self, args, source=False, alias=False):
        cmd = [str(self.alias if alias else self.binary), 'memory', *map(str, args)]
        if source:
            cmd += ['--source-root', str(ROOT)]
        result = subprocess.run(cmd, cwd=self.cwd, env=self.env, capture_output=True, timeout=20)
        self.assertEqual(result.stderr, b'')
        self.assertEqual(list(Path(self.env['TMPDIR']).iterdir()), [], 'stage not cleaned')
        return result

    def parity(self, args, success=True):
        before = {p.name: p.read_bytes() for p in self.data.iterdir()}
        expected = self.call(args, source=True)
        actual = self.call(args, alias=True)
        self.assertEqual((actual.returncode, actual.stdout), (expected.returncode, expected.stdout))
        self.assertEqual(actual.returncode == 0, success, actual.stdout)
        self.assertEqual(before, {p.name: p.read_bytes() for p in self.data.iterdir()})
        return actual.stdout

    def test_relocated_default_and_private_parity(self):
        public = json.loads(self.parity(['inspect', '--work', self.wp]))
        self.assertIsNone(public['representation'])
        self.assertNotIn(str(self.data), json.dumps(public))
        private = json.loads(self.parity(['inspect', '--work', self.wp, '--private']))
        self.assertEqual(private['representation']['items'], sorted(self.work['items'], key=lambda r: r['id']))
        brief = self.parity(['brief', '--work', self.wp, '--private'])
        self.assertIn(b'Every current item', brief)
        self.assertFalse(private['objectiveComplete'])

    def test_legacy_checkpoint_removed_fields_and_invalid_bounds(self):
        current, raw, report = shadow.work.inspect(self.wp)
        checkpoint = {'version': 1, 'registerId': current['id'], 'revision': current['revision'],
                      'workSha256': shadow.work.sha(raw), 'workMarkdown': raw.decode(), 'report': report}
        previous = self.save('HANDOFF.md', shadow.work.markdown(checkpoint, 'looptender-handoff', '# Fictional'))
        old = copy.deepcopy(self.work['items'][2])
        self.work['items'].pop(2)
        self.work['revision'] += 1
        self.wp.write_bytes(shadow.work.markdown(self.work, 'looptender-work', '# Fictional changed'))
        result = json.loads(self.parity(['inspect', '--work', self.wp, '--previous', previous, '--private']))
        self.assertEqual(result['representation']['previousRemoved'], [old])
        args = ['brief', '--work', self.wp, '--previous', previous, '--private']
        content = self.parity(args)
        self.assertEqual(self.parity(args + ['--max-bytes', len(content)]), content)
        self.parity(args + ['--max-bytes', len(content)-1], success=False)
        self.parity(['inspect', '--work', self.data / 'absent'], success=False)
        self.wp.write_bytes(b'invalid fictional WORK')
        self.parity(['inspect', '--work', self.wp], success=False)

    def test_projection_fingerprints_and_prior_compatibility(self):
        self.capture['controls']['completed'] = True
        self.capture['tasks']['independent']['outcome'] = 'unknown'
        capture = self.save('capture.json', json.dumps(self.capture).encode())
        args = ['inspect', '--work', self.wp, '--capture', capture, '--private']
        # Observation times differ between processes. Compare the complete rule
        # and evidence fingerprints, then assert the retained semantics directly.
        first = self.call(args)
        second = self.call(args, source=True)
        self.assertEqual((first.returncode, second.returncode), (0, 0))
        a, b = (json.loads(r.stdout)['projection'] for r in (first, second))
        self.assertEqual(a['evidence'], b['evidence'])
        self.assertEqual(a['evidence']['rules'], shadow.RULES)
        for p in (a, b):
            self.assertTrue(p['runtimeHeld'])
            self.assertEqual(p['ready'], [])
            self.assertEqual(p['autoAction'], 'none')
            self.assertTrue(any(f['rule'] == 'unknown_outcome' for f in p['findings'].values()))
        prior = self.save('prior.json', json.dumps(a).encode())
        for source in (False, True):
            r = self.call(args + ['--prior', prior], source=source)
            self.assertEqual(r.returncode, 0, r.stdout)
            p = json.loads(r.stdout)['projection']
            self.assertEqual(p['evidence']['rules'], a['evidence']['rules'])
            self.assertTrue(set(a['findings']) <= set(p['findings']))

    def test_ambient_import_traps_and_explicit_no_fallback(self):
        poison = "raise RuntimeError('fictional ambient import executed')\n"
        for name in ('sitecustomize.py', 'usercustomize.py', 'continuity.py'):
            (self.cwd / name).write_text(poison)
        self.env['PYTHONPATH'] = str(self.cwd)
        self.env['PYTHONHOME'] = str(self.cwd / 'missing-home')
        self.parity(['inspect', '--work', self.wp])
        r = self.call(['inspect', '--work', self.wp, '--source-root', self.cwd])
        self.assertNotEqual(r.returncode, 0)
        self.assertEqual(json.loads(r.stdout)['completion'], 'unavailable')
        self.env['PATH'] = str(self.cwd)
        r = self.call(['inspect', '--work', self.wp])
        self.assertNotEqual(r.returncode, 0)
        self.assertNotIn(str(self.data), r.stdout.decode())

    @staticmethod
    def _has_admitted_ancestors(path):
        resolved = path.resolve()
        if resolved == ROOT or ROOT in resolved.parents:
            return False
        uid = os.geteuid()
        current = resolved
        while True:
            st = os.lstat(current)
            if (not stat.S_ISDIR(st.st_mode) or stat.S_ISLNK(st.st_mode)
                    or st.st_uid not in (0, uid) or (st.st_mode & 0o022) != 0):
                return False
            if current.parent == current:
                return True
            current = current.parent

    def _admitted_temp_dir(self):
        uid = os.geteuid()
        candidates = [
            os.environ.get('RUNNER_TEMP'),
            os.environ.get('TMPDIR'),
            os.environ.get('XDG_RUNTIME_DIR'),
            tempfile.gettempdir(),
            str(BINARY.parent),
            str(ROOT.parent),
            os.environ.get('HOME'),
        ]
        seen = set()
        for raw in candidates:
            if not raw:
                continue
            try:
                candidate = Path(raw).resolve()
            except OSError:
                continue
            if candidate in seen:
                continue
            seen.add(candidate)
            try:
                if not self._has_admitted_ancestors(candidate):
                    continue
                temp = tempfile.TemporaryDirectory(prefix='memory-ref-admitted-', dir=candidate)
            except OSError:
                continue
            resolved = Path(temp.name).resolve()
            if self._has_admitted_ancestors(resolved):
                st = os.lstat(resolved)
                if st.st_uid == uid and (st.st_mode & 0o077) == 0:
                    self.addCleanup(temp.cleanup)
                    return resolved
            temp.cleanup()
        self.fail('no private admitted ancestor chain available outside checkout')

    def test_setup_without_interpreter_retains_references(self):
        self.env['PATH'] = str(self.cwd)
        config = self.data / 'missing.yaml'
        registry = Path(self.env['LOOPTENDER_REGISTRY_DIR'])
        self.assertFalse(config.exists())
        self.assertEqual(list(self.cwd.iterdir()), [])

        admitted = self._admitted_temp_dir()
        admitted_home = admitted / 'home'
        admitted_config = admitted / 'config'
        admitted_home.mkdir(mode=0o700)
        admitted_config.mkdir(mode=0o700)
        self.env['HOME'] = str(admitted_home)
        self.env['USERPROFILE'] = str(admitted_home)
        self.env['XDG_CONFIG_HOME'] = str(admitted_config)

        def snapshot():
            trees = {}
            for label, tree_root in (('base', self.base), ('admitted', admitted)):
                for p in tree_root.rglob('*'):
                    trees[f'{label}:{p.relative_to(tree_root)}'] = (
                        p.lstat().st_mode,
                        os.readlink(p) if p.is_symlink() else p.read_bytes() if p.is_file() else None,
                    )
            return trees

        def opaque(*parts):
            # Identity contract: SHA256 of the compact UTF-8 JSON string array.
            return hashlib.sha256(json.dumps(parts, separators=(',', ':'), ensure_ascii=False).encode()).hexdigest()

        registry_id = 'registry:0:' + hashlib.sha256(str(registry).encode()).hexdigest()
        occurrence_id = 'explicit:0:' + hashlib.sha256(str(config).encode()).hexdigest()
        before = snapshot()
        r = self.call(['setup', '--all', '--preview', '--json', '--config', config])
        self.assertNotEqual(r.returncode, 0)
        v = json.loads(r.stdout)
        self.assertEqual(v['version'], 2)
        self.assertEqual(v['operation'], 'setup_preview')
        self.assertEqual(v['sourceStatus'], 'unavailable')
        inventory = v['inventory']
        self.assertEqual(inventory['sources'], [{
            'ref': opaque(registry_id), 'required': True,
            'status': 'missing_required', 'entries': None,
        }])
        self.assertEqual(inventory['occurrences'], [{
            'ref': opaque('explicit_config', occurrence_id),
            'sourceRef': opaque('explicit_config'), 'status': 'unavailable',
            'reasons': ['alias_equivalence_unassessed', 'configuration_unavailable'],
        }])
        references = v['referenceInventory']
        self.assertEqual(references['status'], 'observed')
        expected = []
        # os.UserConfigDir ignores XDG_CONFIG_HOME on native macOS.
        config_home = (Path(self.env['HOME']) / 'Library' / 'Application Support'
                       if sys.platform == 'darwin' else Path(self.env['XDG_CONFIG_HOME']))
        for i, (name, role) in enumerate((('looptender', 'current_setup_root'),
                                         ('keepgoing', 'legacy_setup_root'))):
            ref = opaque('memory_references_v1', 'root', str(i), 'default:' + name,
                         str(config_home / name / 'loops'))
            expected.append({'ref': ref, 'role': role, 'required': False})
        self.assertEqual(references['selection'], expected)
        self.assertEqual({o['ref'] for o in references['producer']['observations']},
                         {s['ref'] for s in expected})
        for observation in references['producer']['observations']:
            self.assertEqual(observation['status'], 'absent_optional')
            self.assertEqual(observation['entries'], 0)
        self.assertFalse(references['enumerationComplete'])
        self.assertFalse(references['configCoverageComplete'])
        self.assertFalse(references['collectorSelectedSourcesOnly']['enumerationComplete'])
        self.assertTrue(references['producer']['enumerationComplete'])
        self.assertNotIn('private', references)
        self.assertFalse(inventory['enumerationComplete'])
        self.assertFalse(inventory['configCoverageComplete'])
        self.assertEqual(inventory['globalCoverage'], 'unavailable')
        self.assertEqual(inventory['runtimeCoverage'], 'unavailable')
        self.assertEqual(inventory['workMapping'], 'not_assessed')
        self.assertIsNone(v['configuredLoopUniverse'])
        self.assertFalse(v['objectiveComplete'])
        self.assertEqual(v['autoAction'], 'none')
        self.assertNotIn(str(self.base), r.stdout.decode())
        self.assertNotIn(str(admitted), r.stdout.decode())
        self.assertEqual(snapshot(), before, 'setup changed fixture or runtime files')

        # Explicit unsafe-ancestor refusal control: a group/other-writable
        # ancestor (e.g. Linux /tmp 1777) must cause ancestor_unavailable
        # rather than absent_optional.
        unsafe = admitted / 'unsafe-ancestor'
        unsafe.mkdir(mode=0o755)
        self.addCleanup(lambda: unsafe.exists() and os.chmod(unsafe, 0o700))
        os.chmod(unsafe, 0o1777)
        self.assertNotEqual(os.lstat(unsafe).st_mode & 0o022, 0)
        unsafe_home = unsafe / 'home'
        unsafe_config = unsafe / 'config'
        unsafe_home.mkdir(mode=0o700)
        unsafe_config.mkdir(mode=0o700)
        self.env['HOME'] = str(unsafe_home)
        self.env['USERPROFILE'] = str(unsafe_home)
        self.env['XDG_CONFIG_HOME'] = str(unsafe_config)

        before_unsafe = snapshot()
        r_unsafe = self.call(['setup', '--all', '--preview', '--json', '--config', config])
        self.assertNotEqual(r_unsafe.returncode, 0)
        u = json.loads(r_unsafe.stdout)
        unsafe_refs = u['referenceInventory']
        self.assertEqual(unsafe_refs['status'], 'observed')
        unsafe_config_home = (unsafe_home / 'Library' / 'Application Support'
                              if sys.platform == 'darwin' else unsafe_config)
        unsafe_expected = []
        for i, (name, role) in enumerate((('looptender', 'current_setup_root'),
                                         ('keepgoing', 'legacy_setup_root'))):
            ref = opaque('memory_references_v1', 'root', str(i), 'default:' + name,
                         str(unsafe_config_home / name / 'loops'))
            unsafe_expected.append({'ref': ref, 'role': role, 'required': False})
        self.assertEqual(unsafe_refs['selection'], unsafe_expected)
        self.assertEqual({o['ref'] for o in unsafe_refs['producer']['observations']},
                         {s['ref'] for s in unsafe_expected})
        for observation in unsafe_refs['producer']['observations']:
            self.assertEqual(observation['status'], 'unavailable')
            self.assertEqual(observation['reasons'], ['ancestor_unavailable'])
            self.assertIsNone(observation['entries'])
        self.assertFalse(unsafe_refs['producer']['enumerationComplete'])
        self.assertFalse(unsafe_refs['enumerationComplete'])
        self.assertFalse(unsafe_refs['configCoverageComplete'])
        self.assertNotIn(str(self.base), r_unsafe.stdout.decode())
        self.assertNotIn(str(admitted), r_unsafe.stdout.decode())
        self.assertEqual(snapshot(), before_unsafe, 'setup changed fixture or runtime files')

if __name__ == '__main__':
    if sys.platform not in {'darwin', 'linux'}:
        raise SystemExit('memory artifact execution requires macOS or Linux')
    if options.archives:
        verify_archives(options.archives)
    unittest.main(argv=[sys.argv[0], *tests], verbosity=2)
