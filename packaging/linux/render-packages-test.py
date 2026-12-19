#!/usr/bin/env python3
import gzip
import hashlib
import io
import json
import os
from pathlib import Path
import re
import stat
import subprocess
import sys
import tarfile
import tempfile
import unittest

REPO_ROOT = Path(__file__).resolve().parents[2]
SCRIPT = Path(__file__).resolve().parent / "render-packages.py"

EXPECTED_DOCS = {
    "Apache-2.0.txt": REPO_ROOT / "LICENSES" / "Apache-2.0.txt",
    "LICENSE": REPO_ROOT / "LICENSE",
    "LICENSING.md": REPO_ROOT / "LICENSING.md",
    "THIRD_PARTY_NOTICES": REPO_ROOT / "THIRD_PARTY_NOTICES",
}

FORBIDDEN_DEB_SCRIPTS = {
    "preinst",
    "postinst",
    "prerm",
    "postrm",
    "./preinst",
    "./postinst",
    "./prerm",
    "./postrm",
}

FORBIDDEN_RPM_PATTERNS = (
    re.compile(r"^%pre\b", re.MULTILINE),
    re.compile(r"^%post\b", re.MULTILINE),
    re.compile(r"^%preun\b", re.MULTILINE),
    re.compile(r"^%postun\b", re.MULTILINE),
    re.compile(r"^%pretrans\b", re.MULTILINE),
    re.compile(r"^%posttrans\b", re.MULTILINE),
    re.compile(r"\bsystemctl\b"),
    re.compile(r"\bloginctl\b"),
)


def parse_ar(raw):
    if not raw.startswith(b"!<arch>\n"):
        raise AssertionError("missing ar magic header")
    offset = 8
    members = []
    while offset < len(raw):
        if offset + 60 > len(raw):
            raise AssertionError(f"truncated ar header at offset {offset}")
        header = raw[offset : offset + 60]
        if header[58:60] != b"`\n":
            raise AssertionError(f"invalid ar header terminator: {header[58:60]!r}")
        name = header[0:16].decode("ascii").rstrip(" ")
        mtime = int(header[16:28].decode("ascii").strip())
        uid = int(header[28:34].decode("ascii").strip())
        gid = int(header[34:40].decode("ascii").strip())
        mode = header[40:48].decode("ascii").strip()
        size = int(header[48:58].decode("ascii").strip())
        offset += 60
        payload = raw[offset : offset + size]
        if len(payload) != size:
            raise AssertionError(f"truncated ar member {name!r}")
        offset += size
        if size % 2 == 1:
            if offset >= len(raw) or raw[offset : offset + 1] != b"\n":
                raise AssertionError(f"missing ar padding byte after odd member {name!r}")
            offset += 1
        members.append(
            {
                "name": name,
                "mtime": mtime,
                "uid": uid,
                "gid": gid,
                "mode": mode,
                "size": size,
                "data": payload,
            }
        )
    return members


def parse_tar_gz(raw):
    entries = {}
    with gzip.GzipFile(fileobj=io.BytesIO(raw), mode="rb") as gz:
        with tarfile.open(fileobj=gz, mode="r:") as tf:
            for member in tf.getmembers():
                data = None
                if member.isfile():
                    extracted = tf.extractfile(member)
                    data = extracted.read() if extracted is not None else b""
                entries[member.name] = {
                    "type": member.type,
                    "mode": member.mode,
                    "uid": member.uid,
                    "gid": member.gid,
                    "uname": member.uname,
                    "gname": member.gname,
                    "mtime": member.mtime,
                    "data": data,
                }
    return entries


def parse_deb_control(text):
    fields = {}
    current_key = None
    for line in text.splitlines():
        if line.startswith(" "):
            if current_key is None:
                raise AssertionError("continuation line without field")
            fields[current_key] += "\n" + line[1:]
        else:
            key, sep, value = line.partition(":")
            if not sep:
                raise AssertionError(f"malformed control line: {line!r}")
            current_key = key.strip()
            fields[current_key] = value.strip()
    return fields


class RenderPackagesTest(unittest.TestCase):
    def run_cli(self, args, env_overrides=None):
        env = os.environ.copy()
        env.pop("SOURCE_DATE_EPOCH", None)
        if env_overrides:
            env.update(env_overrides)
        return subprocess.run(
            [sys.executable, str(SCRIPT), *args],
            capture_output=True,
            text=True,
            env=env,
            check=False,
        )

    def make_fake_binary(self, directory, content=b"FAKE-LINUX-BINARY-PAYLOAD\n"):
        binary = directory / "looptender"
        binary.write_bytes(content)
        binary.chmod(0o755)
        return binary

    def test_build_deb_and_spec_for_amd64_and_arm64(self):
        cases = (
            ("amd64", "amd64", "x86_64"),
            ("arm64", "arm64", "aarch64"),
        )
        for arch, deb_arch, rpm_arch in cases:
            with self.subTest(arch=arch):
                with tempfile.TemporaryDirectory() as tmp:
                    tmp_path = Path(tmp)
                    fake_bytes = f"fake-binary-{arch}-odd-len!".encode("utf-8")
                    binary = self.make_fake_binary(tmp_path, fake_bytes)
                    out_dir = tmp_path / "out"
                    stage_dir = tmp_path / "stage"

                    proc = self.run_cli(
                        [
                            "--version",
                            "v0.5.0",
                            "--arch",
                            arch,
                            "--binary",
                            str(binary),
                            "--repo-root",
                            str(REPO_ROOT),
                            "--out-dir",
                            str(out_dir),
                            "--deb-stage-dir",
                            str(stage_dir),
                        ]
                    )
                    self.assertEqual(proc.returncode, 0, proc.stderr)
                    summary = json.loads(proc.stdout)

                    deb_path = out_dir / f"looptender_0.5.0_{deb_arch}.deb"
                    spec_path = out_dir / "looptender.spec"
                    self.assertTrue(deb_path.is_file())
                    self.assertTrue(spec_path.is_file())
                    self.assertEqual(summary["deb_path"], str(deb_path))
                    self.assertEqual(summary["spec_path"], str(spec_path))

                    deb_raw = deb_path.read_bytes()
                    self.assertEqual(
                        hashlib.sha256(deb_raw).hexdigest(), summary["deb_sha256"]
                    )
                    members = parse_ar(deb_raw)
                    self.assertEqual(
                        [m["name"] for m in members],
                        ["debian-binary", "control.tar.gz", "data.tar.gz"],
                    )
                    for m in members:
                        self.assertEqual(m["uid"], 0)
                        self.assertEqual(m["gid"], 0)
                        self.assertEqual(m["mtime"], 0)
                        self.assertEqual(m["mode"], "100644")

                    self.assertEqual(members[0]["data"], b"2.0\n")

                    control_entries = parse_tar_gz(members[1]["data"])
                    for forbidden in FORBIDDEN_DEB_SCRIPTS:
                        self.assertNotIn(forbidden, control_entries)
                    self.assertIn("./control", control_entries)
                    self.assertIn("./md5sums", control_entries)

                    control = parse_deb_control(
                        control_entries["./control"]["data"].decode("utf-8")
                    )
                    self.assertEqual(control["Package"], "looptender")
                    self.assertEqual(control["Version"], "0.5.0")
                    self.assertEqual(control["Section"], "utils")
                    self.assertEqual(control["Priority"], "optional")
                    self.assertEqual(control["Architecture"], deb_arch)
                    self.assertTrue(control["Maintainer"])
                    self.assertGreaterEqual(int(control["Installed-Size"]), 1)
                    self.assertTrue(control["Description"])

                    data_entries = parse_tar_gz(members[2]["data"])
                    bin_entry = data_entries["./usr/bin/looptender"]
                    self.assertEqual(bin_entry["mode"], 0o755)
                    self.assertEqual(bin_entry["uid"], 0)
                    self.assertEqual(bin_entry["gid"], 0)
                    self.assertEqual(bin_entry["mtime"], 0)
                    self.assertEqual(bin_entry["data"], fake_bytes)

                    md5_lines = {}
                    for line in control_entries["./md5sums"]["data"].decode("utf-8").splitlines():
                        digest, rel = line.split("  ", 1)
                        md5_lines[rel] = digest
                    self.assertEqual(
                        md5_lines["usr/bin/looptender"],
                        hashlib.md5(fake_bytes).hexdigest(),
                    )

                    for doc_name, source_path in EXPECTED_DOCS.items():
                        entry_name = f"./usr/share/doc/looptender/{doc_name}"
                        self.assertIn(entry_name, data_entries)
                        doc_entry = data_entries[entry_name]
                        expected_bytes = source_path.read_bytes()
                        self.assertEqual(doc_entry["mode"], 0o644)
                        self.assertEqual(doc_entry["uid"], 0)
                        self.assertEqual(doc_entry["gid"], 0)
                        self.assertEqual(doc_entry["mtime"], 0)
                        self.assertEqual(doc_entry["data"], expected_bytes)
                        self.assertEqual(
                            md5_lines[f"usr/share/doc/looptender/{doc_name}"],
                            hashlib.md5(expected_bytes).hexdigest(),
                        )

                    self.assertEqual(
                        (stage_dir / "usr" / "bin" / "looptender").read_bytes(),
                        fake_bytes,
                    )
                    self.assertEqual(
                        stat.S_IMODE((stage_dir / "usr" / "bin" / "looptender").stat().st_mode),
                        0o755,
                    )
                    self.assertTrue((stage_dir / "DEBIAN" / "control").is_file())
                    self.assertTrue((stage_dir / "DEBIAN" / "md5sums").is_file())

                    spec_text = spec_path.read_text(encoding="utf-8")
                    self.assertIn("Name:           looptender\n", spec_text)
                    self.assertIn("Version:        0.5.0\n", spec_text)
                    self.assertIn("Release:        1%{?dist}\n", spec_text)
                    self.assertIn(f"ExclusiveArch:  {rpm_arch}\n", spec_text)
                    self.assertIn("%{_bindir}/looptender", spec_text)
                    for doc_name in EXPECTED_DOCS:
                        self.assertIn(f"%{{_docdir}}/%{{name}}/{doc_name}", spec_text)
                    for pattern in FORBIDDEN_RPM_PATTERNS:
                        self.assertIsNone(
                            pattern.search(spec_text),
                            f"forbidden RPM scriptlet/command matched: {pattern.pattern}",
                        )

    def test_deterministic_reproducibility(self):
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = Path(tmp)
            binary = self.make_fake_binary(tmp_path, b"deterministic-payload-bytes")
            out_a = tmp_path / "run_a"
            out_b = tmp_path / "run_b"
            out_epoch = tmp_path / "run_epoch"

            for out_dir in (out_a, out_b):
                proc = self.run_cli(
                    [
                        "--version",
                        "v0.5.0",
                        "--arch",
                        "amd64",
                        "--binary",
                        str(binary),
                        "--repo-root",
                        str(REPO_ROOT),
                        "--out-dir",
                        str(out_dir),
                    ]
                )
                self.assertEqual(proc.returncode, 0, proc.stderr)

            deb_a = (out_a / "looptender_0.5.0_amd64.deb").read_bytes()
            deb_b = (out_b / "looptender_0.5.0_amd64.deb").read_bytes()
            self.assertEqual(
                hashlib.sha256(deb_a).hexdigest(),
                hashlib.sha256(deb_b).hexdigest(),
            )
            self.assertEqual(deb_a, deb_b)

            proc_epoch = self.run_cli(
                [
                    "--version",
                    "v0.5.0",
                    "--arch",
                    "amd64",
                    "--binary",
                    str(binary),
                    "--repo-root",
                    str(REPO_ROOT),
                    "--out-dir",
                    str(out_epoch),
                ],
                env_overrides={"SOURCE_DATE_EPOCH": "1700000000"},
            )
            self.assertEqual(proc_epoch.returncode, 0, proc_epoch.stderr)
            epoch_members = parse_ar(
                (out_epoch / "looptender_0.5.0_amd64.deb").read_bytes()
            )
            self.assertTrue(all(m["mtime"] == 1700000000 for m in epoch_members))

    def test_prerelease_version_mapping(self):
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = Path(tmp)
            binary = self.make_fake_binary(tmp_path)
            out_dir = tmp_path / "out"

            proc = self.run_cli(
                [
                    "--version",
                    "v0.5.0-rc.1",
                    "--arch",
                    "arm64",
                    "--binary",
                    str(binary),
                    "--repo-root",
                    str(REPO_ROOT),
                    "--out-dir",
                    str(out_dir),
                ]
            )
            self.assertEqual(proc.returncode, 0, proc.stderr)
            summary = json.loads(proc.stdout)
            self.assertEqual(summary["deb_version"], "0.5.0~rc.1")
            self.assertEqual(summary["rpm_version"], "0.5.0")
            self.assertEqual(summary["rpm_release"], "0.1.rc.1")
            self.assertNotIn("-", summary["rpm_version"])

            deb_path = out_dir / "looptender_0.5.0~rc.1_arm64.deb"
            self.assertTrue(deb_path.is_file())
            members = parse_ar(deb_path.read_bytes())
            control_entries = parse_tar_gz(members[1]["data"])
            control = parse_deb_control(
                control_entries["./control"]["data"].decode("utf-8")
            )
            self.assertEqual(control["Version"], "0.5.0~rc.1")

            spec_text = (out_dir / "looptender.spec").read_text(encoding="utf-8")
            self.assertIn("Version:        0.5.0\n", spec_text)
            self.assertIn("Release:        0.1.rc.1%{?dist}\n", spec_text)

    def test_dry_run_writes_nothing(self):
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = Path(tmp)
            binary = self.make_fake_binary(tmp_path)
            out_dir = tmp_path / "never-created"

            proc = self.run_cli(
                [
                    "--version",
                    "v0.5.0",
                    "--arch",
                    "amd64",
                    "--binary",
                    str(binary),
                    "--repo-root",
                    str(REPO_ROOT),
                    "--out-dir",
                    str(out_dir),
                    "--dry-run",
                ]
            )
            self.assertEqual(proc.returncode, 0, proc.stderr)
            summary = json.loads(proc.stdout)
            self.assertTrue(summary["dry_run"])
            self.assertFalse(out_dir.exists())

    def test_refuses_invalid_inputs(self):
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = Path(tmp)
            valid_binary = self.make_fake_binary(tmp_path)
            empty_binary = tmp_path / "empty"
            empty_binary.write_bytes(b"")
            symlink_binary = tmp_path / "symlink"
            symlink_binary.symlink_to(valid_binary)
            out_dir = tmp_path / "out"

            bad_versions = (
                "0.5.0",
                "v0.5",
                "v0.5.0..1",
                "v0.5.0-rc..1",
                "v0.5.0-rc.1.",
                "v0.5.0;rm -rf /",
            )
            for bad_ver in bad_versions:
                with self.subTest(bad_version=bad_ver):
                    proc = self.run_cli(
                        [
                            "--version",
                            bad_ver,
                            "--arch",
                            "amd64",
                            "--binary",
                            str(valid_binary),
                            "--out-dir",
                            str(out_dir),
                        ]
                    )
                    self.assertNotEqual(proc.returncode, 0)

            for bad_arch in ("x86_64", "aarch64", "386", "riscv64"):
                with self.subTest(bad_arch=bad_arch):
                    proc = self.run_cli(
                        [
                            "--version",
                            "v0.5.0",
                            "--arch",
                            bad_arch,
                            "--binary",
                            str(valid_binary),
                            "--out-dir",
                            str(out_dir),
                        ]
                    )
                    self.assertNotEqual(proc.returncode, 0)

            bad_binaries = (
                tmp_path / "does-not-exist",
                empty_binary,
                symlink_binary,
                tmp_path,
            )
            for bad_bin in bad_binaries:
                with self.subTest(bad_binary=str(bad_bin)):
                    proc = self.run_cli(
                        [
                            "--version",
                            "v0.5.0",
                            "--arch",
                            "amd64",
                            "--binary",
                            str(bad_bin),
                            "--out-dir",
                            str(out_dir),
                        ]
                    )
                    self.assertNotEqual(proc.returncode, 0)

            proc_bad_epoch = self.run_cli(
                [
                    "--version",
                    "v0.5.0",
                    "--arch",
                    "amd64",
                    "--binary",
                    str(valid_binary),
                    "--out-dir",
                    str(out_dir),
                ],
                env_overrides={"SOURCE_DATE_EPOCH": "-1"},
            )
            self.assertNotEqual(proc_bad_epoch.returncode, 0)


if __name__ == "__main__":
    unittest.main()
