#!/usr/bin/env python3
"""Ordinary fictional source copies exercise deterministic packaging and refusal."""
import importlib.util
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

spec = importlib.util.spec_from_file_location('generator', Path(__file__).with_name('generate-memory-resources.py'))
g = importlib.util.module_from_spec(spec)
spec.loader.exec_module(g)

class Generator(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        for name in g.NAMES:
            path = self.root / 'tools' / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes((g.ROOT / 'tools' / name).read_bytes())
        (self.root / 'scripts').mkdir()
        (self.root / 'scripts/generate-memory-resources.py').write_bytes(Path(g.__file__).read_bytes())
        dest = self.root / 'internal/memoryresources'
        dest.mkdir(parents=True)
        for n, b in g.generate(self.root).items():
            (dest / n).write_bytes(b)

    def check(self):
        return subprocess.run([sys.executable, '-I', '-B', str(self.root / 'scripts/generate-memory-resources.py'), '--check'], capture_output=True, timeout=10)

    def test_deterministic_and_every_source_bound(self):
        expected = g.generate(self.root)
        self.assertEqual(expected, g.generate(self.root))
        self.assertEqual(self.check().returncode, 0)
        for name in g.NAMES:
            with self.subTest(name=name):
                path = self.root / 'tools' / name
                original = path.read_bytes()
                path.write_bytes(original + b'\n# fictional source revision\n')
                self.assertNotEqual(expected, g.generate(self.root))
                self.assertNotEqual(self.check().returncode, 0)
                path.write_bytes(original)
        self.assertEqual(self.check().returncode, 0)

    def test_every_generated_output_bound(self):
        for name in g.generate(self.root):
            with self.subTest(name=name):
                p = self.root / 'internal/memoryresources' / name
                raw = p.read_bytes()
                p.write_bytes(raw + b'bad')
                self.assertNotEqual(self.check().returncode, 0)
                p.unlink()
                self.assertNotEqual(self.check().returncode, 0)
                p.write_bytes(raw)

    def test_real_git_autocrlf_checkout_preserves_bound_bytes(self):
        # Use the committed artifacts, not freshly generated substitutes. Git's
        # real checkout must preserve their exact binding to canonical sources.
        names = ['tools/' + name for name in g.NAMES]
        for name in ('continuity.zip', 'manifest.json', 'resources_generated.go'):
            name = 'internal/memoryresources/' + name
            (self.root / name).write_bytes((g.ROOT / name).read_bytes())
            names.append(name)
        expected = {name: (self.root / name).read_bytes() for name in names}
        (self.root / '.gitattributes').write_bytes((g.ROOT / '.gitattributes').read_bytes())
        sentinel = 'fictional-checkout.txt'
        (self.root / sentinel).write_bytes(b'fictional checkout\n')
        names += ['.gitattributes', sentinel, 'scripts/generate-memory-resources.py']
        # Ignore caller Git configuration, attributes and templates. This is a
        # new private index with no commit, hook, remote or contributor identity.
        env = {key: value for key, value in os.environ.items() if not key.startswith('GIT_')}
        env.update(GIT_CONFIG_NOSYSTEM='1', GIT_CONFIG_GLOBAL=os.devnull)
        template = self.root / 'empty-template'
        template.mkdir()

        def git(*args):
            result = subprocess.run(['git', '-c', 'core.attributesFile=' + os.devnull,
                                     '-c', 'core.safecrlf=false', *args],
                                    cwd=self.root, env=env, capture_output=True, timeout=15)
            self.assertEqual(result.returncode, 0, result.stderr)

        git('init', '--template=' + str(template))
        git('-c', 'core.autocrlf=false', 'add', '--', *names)
        for name in names:
            (self.root / name).unlink()
        git('-c', 'core.autocrlf=true', 'checkout-index', '--all', '--force')
        self.assertEqual((self.root / sentinel).read_bytes(), b'fictional checkout\r\n')
        for name, raw in expected.items():
            with self.subTest(name=name):
                self.assertEqual((self.root / name).read_bytes(), raw)
        self.assertEqual(self.check().returncode, 0)
        source = self.root / 'tools/continuity/memory.py'
        source.write_bytes(source.read_bytes() + b'\n# fictional content mutation\n')
        result = self.check()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn(b'memory_resource_source_drift', result.stderr)

    def test_new_dependencies_refused(self):
        path = self.root / 'tools/continuity/memory.py'
        raw = path.read_bytes()
        for extra in ('import subprocess\n', 'from . import unknown\n', "__import__('os')\n", 'import importlib\n'):
            with self.subTest(extra=extra):
                path.write_bytes(raw + extra.encode())
                with self.assertRaises(ValueError):
                    g.generate(self.root)
        path.write_bytes(raw)
        (self.root / 'tools/continuity/core/extra.py').write_text('# fictional new dependency\n')
        with self.assertRaises(ValueError):
            g.generate(self.root)

    def test_fingerprint_only_dependency_required(self):
        (self.root / 'tools/continuity/inspect_projection.py').unlink()
        with self.assertRaises(FileNotFoundError):
            g.generate(self.root)

if __name__ == '__main__':
    unittest.main(verbosity=2)
