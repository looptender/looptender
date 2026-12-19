#!/usr/bin/env python3
import importlib.util
import json
import re
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

SCRIPT_PATH = Path(__file__).resolve().parent / "render-manifests.py"

AMD64_SHA = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
ARM64_SHA = "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
LINUX_SHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"


def load_module():
    spec = importlib.util.spec_from_file_location("render_manifests", SCRIPT_PATH)
    module = importlib.util.module_from_spec(spec)
    assert spec is not None and spec.loader is not None
    spec.loader.exec_module(module)
    return module


def sample_checksums(version: str = "0.4.0", binary_mode: bool = False) -> str:
    sep = " *" if binary_mode else "  "
    return "\n".join(
        [
            f"{LINUX_SHA}{sep}keepgoing_{version}_linux_amd64.tar.gz",
            f"{AMD64_SHA.upper()}{sep}keepgoing_{version}_windows_amd64.zip",
            f"{ARM64_SHA}{sep}keepgoing_{version}_windows_arm64.zip",
        ]
    ) + "\n"


def run_cli(*args: str) -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        [sys.executable, str(SCRIPT_PATH), *args],
        capture_output=True,
        text=True,
        check=False,
    )


class RenderManifestsTest(unittest.TestCase):
    def test_renders_scoop_and_winget_manifests(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            checksums = root / "checksums.txt"
            out_dir = root / "out"
            checksums.write_text(sample_checksums("0.4.0"), encoding="utf-8")

            res = run_cli(
                "--version",
                "v0.4.0",
                "--checksums",
                str(checksums),
                "--out-dir",
                str(out_dir),
            )
            self.assertEqual(res.returncode, 0, msg=res.stderr)

            scoop_path = out_dir / "scoop" / "looptender.json"
            winget_version_path = out_dir / "winget" / "Looptender.Looptender.yaml"
            winget_installer_path = out_dir / "winget" / "Looptender.Looptender.installer.yaml"
            winget_locale_path = out_dir / "winget" / "Looptender.Looptender.locale.en-US.yaml"

            for path in (
                scoop_path,
                winget_version_path,
                winget_installer_path,
                winget_locale_path,
            ):
                self.assertTrue(path.is_file(), msg=f"missing {path}")

            scoop = json.loads(scoop_path.read_text(encoding="utf-8"))
            self.assertEqual(scoop["version"], "0.4.0")
            self.assertEqual(scoop["homepage"], "https://github.com/looptender/looptender")
            self.assertEqual(
                scoop["license"],
                {
                    "identifier": "Proprietary",
                    "url": "https://github.com/looptender/looptender/blob/main/LICENSING.md",
                },
            )
            self.assertEqual(
                scoop["architecture"]["64bit"],
                {
                    "url": "https://github.com/looptender/looptender/releases/download/v0.4.0/keepgoing_0.4.0_windows_amd64.zip",
                    "hash": AMD64_SHA,
                    "extract_dir": "keepgoing_0.4.0_windows_amd64",
                    "bin": [["keepgoing.exe", "looptender"], "keepgoing.exe"],
                },
            )
            self.assertEqual(
                scoop["architecture"]["arm64"],
                {
                    "url": "https://github.com/looptender/looptender/releases/download/v0.4.0/keepgoing_0.4.0_windows_arm64.zip",
                    "hash": ARM64_SHA,
                    "extract_dir": "keepgoing_0.4.0_windows_arm64",
                    "bin": [["keepgoing.exe", "looptender"], "keepgoing.exe"],
                },
            )

            version_yaml = winget_version_path.read_text(encoding="utf-8")
            self.assertIn("PackageIdentifier: Looptender.Looptender\n", version_yaml)
            self.assertIn("PackageVersion: 0.4.0\n", version_yaml)
            self.assertIn("DefaultLocale: en-US\n", version_yaml)
            self.assertIn("ManifestType: version\n", version_yaml)
            self.assertIn("ManifestVersion: 1.6.0\n", version_yaml)

            installer_yaml = winget_installer_path.read_text(encoding="utf-8")
            self.assertIn("InstallerType: zip\n", installer_yaml)
            self.assertIn("NestedInstallerType: portable\n", installer_yaml)
            self.assertIn("- Architecture: x64\n", installer_yaml)
            self.assertIn(
                "  InstallerUrl: https://github.com/looptender/looptender/releases/download/v0.4.0/keepgoing_0.4.0_windows_amd64.zip\n",
                installer_yaml,
            )
            self.assertIn(f"  InstallerSha256: {AMD64_SHA.upper()}\n", installer_yaml)
            self.assertIn(
                "  - RelativeFilePath: keepgoing_0.4.0_windows_amd64\\keepgoing.exe\n",
                installer_yaml,
            )
            self.assertIn("- Architecture: arm64\n", installer_yaml)
            self.assertIn(
                "  InstallerUrl: https://github.com/looptender/looptender/releases/download/v0.4.0/keepgoing_0.4.0_windows_arm64.zip\n",
                installer_yaml,
            )
            self.assertIn(f"  InstallerSha256: {ARM64_SHA.upper()}\n", installer_yaml)
            self.assertIn(
                "  - RelativeFilePath: keepgoing_0.4.0_windows_arm64\\keepgoing.exe\n",
                installer_yaml,
            )
            self.assertEqual(installer_yaml.count("    PortableCommandAlias: looptender\n"), 2)
            self.assertIn("ManifestType: installer\n", installer_yaml)
            self.assertIn("ManifestVersion: 1.6.0\n", installer_yaml)

            locale_yaml = winget_locale_path.read_text(encoding="utf-8")
            self.assertIn("PackageLocale: en-US\n", locale_yaml)
            self.assertIn("Publisher: Looptender\n", locale_yaml)
            self.assertIn("PackageName: Looptender\n", locale_yaml)
            self.assertIn("License: Sustainable Use License 1.0\n", locale_yaml)
            self.assertIn(
                "LicenseUrl: https://github.com/looptender/looptender/blob/main/LICENSING.md\n",
                locale_yaml,
            )
            self.assertIn("ManifestType: defaultLocale\n", locale_yaml)
            self.assertIn("ManifestVersion: 1.6.0\n", locale_yaml)

            all_text = "\n".join(
                p.read_text(encoding="utf-8")
                for p in (
                    scoop_path,
                    winget_version_path,
                    winget_installer_path,
                    winget_locale_path,
                )
            )
            self.assertIsNone(re.search(r"/(Users|home)/", all_text))
            self.assertIsNone(
                re.search(
                    r"(co-authored-by|generated by|claude|codex|chatgpt|copilot|openai|anthropic)",
                    all_text,
                    re.IGNORECASE,
                )
            )

    def test_accepts_binary_mode_checksum_marker_and_custom_https_base_url(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            checksums = root / "checksums.txt"
            out_dir = root / "out"
            checksums.write_text(
                sample_checksums("1.2.3-rc.1", binary_mode=True), encoding="utf-8"
            )

            res = run_cli(
                "--version",
                "v1.2.3-rc.1",
                "--checksums",
                str(checksums),
                "--out-dir",
                str(out_dir),
                "--base-url",
                "https://releases.example.com/looptender/v1.2.3-rc.1/",
            )
            self.assertEqual(res.returncode, 0, msg=res.stderr)
            scoop = json.loads((out_dir / "scoop" / "looptender.json").read_text(encoding="utf-8"))
            self.assertEqual(
                scoop["architecture"]["64bit"]["url"],
                "https://releases.example.com/looptender/v1.2.3-rc.1/keepgoing_1.2.3-rc.1_windows_amd64.zip",
            )
            self.assertEqual(
                scoop["architecture"]["arm64"]["url"],
                "https://releases.example.com/looptender/v1.2.3-rc.1/keepgoing_1.2.3-rc.1_windows_arm64.zip",
            )

    def test_refuses_missing_amd64_or_arm64_entry(self) -> None:
        for omitted_arch in ("amd64", "arm64"):
            with self.subTest(omitted_arch=omitted_arch):
                with tempfile.TemporaryDirectory() as tmp:
                    root = Path(tmp)
                    checksums = root / "checksums.txt"
                    out_dir = root / "out"
                    kept_arch = "arm64" if omitted_arch == "amd64" else "amd64"
                    checksums.write_text(
                        f"{AMD64_SHA}  keepgoing_0.4.0_windows_{kept_arch}.zip\n",
                        encoding="utf-8",
                    )

                    res = run_cli(
                        "--version",
                        "v0.4.0",
                        "--checksums",
                        str(checksums),
                        "--out-dir",
                        str(out_dir),
                    )
                    self.assertNotEqual(res.returncode, 0)
                    self.assertIn(f"keepgoing_0.4.0_windows_{omitted_arch}.zip", res.stderr)
                    self.assertFalse(out_dir.exists())

    def test_refuses_duplicate_checksum_entry(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            checksums = root / "checksums.txt"
            out_dir = root / "out"
            checksums.write_text(
                "\n".join(
                    [
                        f"{AMD64_SHA}  keepgoing_0.4.0_windows_amd64.zip",
                        f"{AMD64_SHA}  keepgoing_0.4.0_windows_amd64.zip",
                        f"{ARM64_SHA}  keepgoing_0.4.0_windows_arm64.zip",
                    ]
                )
                + "\n",
                encoding="utf-8",
            )

            res = run_cli(
                "--version",
                "v0.4.0",
                "--checksums",
                str(checksums),
                "--out-dir",
                str(out_dir),
            )
            self.assertNotEqual(res.returncode, 0)
            self.assertIn("duplicate", res.stderr)
            self.assertFalse(out_dir.exists())

    def test_refuses_malformed_checksum_entry(self) -> None:
        bad_lines = [
            "not-a-sha  keepgoing_0.4.0_windows_amd64.zip",
            f"{AMD64_SHA} keepgoing_0.4.0_windows_amd64.zip",
            f"{AMD64_SHA}  ../keepgoing_0.4.0_windows_amd64.zip",
            f"{AMD64_SHA}  sub/keepgoing_0.4.0_windows_amd64.zip",
        ]
        for bad_line in bad_lines:
            with self.subTest(bad_line=bad_line):
                with tempfile.TemporaryDirectory() as tmp:
                    root = Path(tmp)
                    checksums = root / "checksums.txt"
                    out_dir = root / "out"
                    checksums.write_text(
                        bad_line + "\n" + f"{ARM64_SHA}  keepgoing_0.4.0_windows_arm64.zip\n",
                        encoding="utf-8",
                    )

                    res = run_cli(
                        "--version",
                        "v0.4.0",
                        "--checksums",
                        str(checksums),
                        "--out-dir",
                        str(out_dir),
                    )
                    self.assertNotEqual(res.returncode, 0)
                    self.assertFalse(out_dir.exists())

    def test_refuses_invalid_version(self) -> None:
        bad_versions = [
            "latest",
            "0.4.0",
            "../v1.0.0",
            "v1.0.0-a..b",
            "v1.0.0 ",
            "v1.0",
        ]
        for bad_version in bad_versions:
            with self.subTest(bad_version=bad_version):
                with tempfile.TemporaryDirectory() as tmp:
                    root = Path(tmp)
                    checksums = root / "checksums.txt"
                    out_dir = root / "out"
                    checksums.write_text(sample_checksums("1.0.0"), encoding="utf-8")

                    res = run_cli(
                        "--version",
                        bad_version,
                        "--checksums",
                        str(checksums),
                        "--out-dir",
                        str(out_dir),
                    )
                    self.assertNotEqual(res.returncode, 0)
                    self.assertIn("--version", res.stderr)
                    self.assertFalse(out_dir.exists())

    def test_refuses_non_https_or_invalid_base_url(self) -> None:
        bad_urls = [
            "http://github.com/looptender/looptender/releases/download/v0.4.0",
            "file:///tmp/releases",
            "ftp://example.com/releases",
            "https://example.com/releases?token=secret",
            "https://user:pass@example.com/releases",
            "https://example.com/with space",
        ]
        for bad_url in bad_urls:
            with self.subTest(bad_url=bad_url):
                with tempfile.TemporaryDirectory() as tmp:
                    root = Path(tmp)
                    checksums = root / "checksums.txt"
                    out_dir = root / "out"
                    checksums.write_text(sample_checksums("0.4.0"), encoding="utf-8")

                    res = run_cli(
                        "--version",
                        "v0.4.0",
                        "--checksums",
                        str(checksums),
                        "--out-dir",
                        str(out_dir),
                        "--base-url",
                        bad_url,
                    )
                    self.assertNotEqual(res.returncode, 0)
                    self.assertIn("--base-url", res.stderr)
                    self.assertFalse(out_dir.exists())

    def test_dry_run_validates_without_writing_files(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            checksums = root / "checksums.txt"
            out_dir = root / "out"
            checksums.write_text(sample_checksums("0.4.0"), encoding="utf-8")

            res = run_cli(
                "--version",
                "v0.4.0",
                "--checksums",
                str(checksums),
                "--out-dir",
                str(out_dir),
                "--dry-run",
            )
            self.assertEqual(res.returncode, 0, msg=res.stderr)
            self.assertFalse(out_dir.exists())

    def test_deterministic_output(self) -> None:
        module = load_module()
        with tempfile.TemporaryDirectory() as tmp:
            checksums = Path(tmp) / "checksums.txt"
            checksums.write_text(sample_checksums("0.4.0"), encoding="utf-8")
            first = module.render_all("v0.4.0", checksums, None)
            second = module.render_all("v0.4.0", checksums, None)
            self.assertEqual(first, second)


if __name__ == "__main__":
    unittest.main()
