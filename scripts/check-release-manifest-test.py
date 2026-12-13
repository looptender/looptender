import hashlib
import importlib.util
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

SCRIPT = Path(__file__).with_name("check-release-manifest.py")
spec = importlib.util.spec_from_file_location("manifest", SCRIPT)
manifest = importlib.util.module_from_spec(spec)
spec.loader.exec_module(manifest)

TAG = "v9.9.9"
FILES = {"checksums.txt": b"example checksums\n", "keepgoing_9.9.9_linux_amd64.tar.gz": b"example archive"}


def manifest_bytes(files, tag=TAG):
    out = [f"traceweave-release-manifest-v1\ntag {tag}\ncommit {'a' * 40}\n\n".encode()]
    for name in sorted(files):
        data = files[name]
        out.append(f"{name} {hashlib.sha256(data).hexdigest()} {len(data)}\0{name}\0\0".encode())
    return b"".join(out)


class ReleaseManifestTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.root = Path(self.temp.name)
        self.dist = self.root / "dist"
        self.dist.mkdir()
        for name, data in FILES.items():
            (self.dist / name).write_bytes(data)
        self.manifest = self.root / "release-manifest.txt"
        self.manifest.write_bytes(manifest_bytes(FILES))

    def tearDown(self):
        self.temp.cleanup()

    def run_script(self, tag=TAG):
        return subprocess.run([sys.executable, "-I", str(SCRIPT), str(self.manifest), tag, str(self.dist)],
                              capture_output=True, text=True)

    def test_signed_files_pass(self):
        result = self.run_script()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("signed: checksums.txt", result.stdout)

    def test_changed_file_is_refused(self):
        (self.dist / "checksums.txt").write_bytes(b"example checksumz\n")
        result = self.run_script()
        self.assertEqual(result.returncode, 1)
        self.assertIn("checksums.txt is not the file the manifest signed", result.stderr)

    def test_extra_file_is_refused(self):
        (self.dist / "unsigned.zip").write_bytes(b"x")
        result = self.run_script()
        self.assertEqual(result.returncode, 1)
        self.assertIn("not signed ['unsigned.zip']", result.stderr)

    def test_missing_file_is_refused(self):
        (self.dist / "checksums.txt").unlink()
        self.assertEqual(self.run_script().returncode, 1)

    def test_other_tag_is_refused(self):
        result = self.run_script(tag="v9.9.8")
        self.assertEqual(result.returncode, 1)
        self.assertIn("not tag v9.9.8", result.stderr)

    def test_malformed_manifest_is_refused(self):
        self.manifest.write_bytes(manifest_bytes(FILES)[:-1])
        self.assertEqual(self.run_script().returncode, 1)
        self.manifest.write_bytes(b"something else\n\n")
        self.assertEqual(self.run_script().returncode, 1)

    def test_directory_entry_is_refused(self):
        (self.dist / "nested").mkdir()
        with self.assertRaises(manifest.Refused):
            manifest.check(self.manifest, TAG, self.dist)


if __name__ == "__main__":
    unittest.main()
