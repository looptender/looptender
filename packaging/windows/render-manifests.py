#!/usr/bin/env python3
import argparse
import json
import os
import re
import sys
from pathlib import Path
from urllib.parse import urlsplit

VERSION_RE = re.compile(r"^v[0-9]+\.[0-9]+\.[0-9]+([-.][A-Za-z0-9.]+)?$")
CHECKSUM_LINE_RE = re.compile(r"^([0-9a-fA-F]{64}) ([ *])([^\s/\\]+)$")
SAFE_PLAIN_YAML_RE = re.compile(r"^[A-Za-z0-9._/\\:-]+$")
YAML_RESERVED_WORDS = frozenset(
    {
        "y",
        "yes",
        "n",
        "no",
        "true",
        "false",
        "on",
        "off",
        "null",
        "~",
    }
)

DEFAULT_RELEASE_BASE = "https://github.com/looptender/looptender/releases/download"
HOMEPAGE_URL = "https://github.com/looptender/looptender"
LICENSE_URL = "https://github.com/looptender/looptender/blob/main/LICENSING.md"
SHORT_DESCRIPTION = "Supervisor for unattended coding agent loops"
WINGET_SCHEMA_VERSION = "1.6.0"
WINGET_PACKAGE_ID = "Looptender.Looptender"


class ManifestError(ValueError):
    pass


def validate_version(version: str) -> str:
    if not VERSION_RE.fullmatch(version) or ".." in version:
        raise ManifestError(
            f"invalid --version {version!r}: expected vX.Y.Z with optional prerelease and no '..'"
        )
    return version[1:]


def validate_base_url(base_url: str) -> str:
    if any(ch.isspace() for ch in base_url):
        raise ManifestError(f"invalid --base-url {base_url!r}: whitespace is not allowed")
    parsed = urlsplit(base_url)
    if parsed.scheme != "https":
        raise ManifestError(f"invalid --base-url {base_url!r}: scheme must be https")
    if not parsed.netloc:
        raise ManifestError(f"invalid --base-url {base_url!r}: host is required")
    if parsed.username is not None or parsed.password is not None:
        raise ManifestError(f"invalid --base-url {base_url!r}: credentials are not allowed")
    if parsed.query or parsed.fragment:
        raise ManifestError(
            f"invalid --base-url {base_url!r}: query parameters and fragments are not allowed"
        )
    return base_url.rstrip("/")


def parse_checksums(checksums_path: Path) -> dict[str, str]:
    if not checksums_path.is_file():
        raise ManifestError(f"checksums file not found: {checksums_path}")
    try:
        text = checksums_path.read_text(encoding="utf-8")
    except (OSError, UnicodeDecodeError) as exc:
        raise ManifestError(f"unable to read checksums file {checksums_path}: {exc}") from exc
    checksums: dict[str, str] = {}
    for line_no, raw_line in enumerate(text.splitlines(), start=1):
        line = raw_line.rstrip("\r")
        if not line:
            continue
        match = CHECKSUM_LINE_RE.fullmatch(line)
        if not match:
            raise ManifestError(
                f"malformed checksums entry at {checksums_path}:{line_no}: {line!r}"
            )
        digest, _, filename = match.groups()
        if ".." in filename:
            raise ManifestError(
                f"invalid filename in checksums at {checksums_path}:{line_no}: {filename!r}"
            )
        if filename in checksums:
            raise ManifestError(
                f"duplicate checksums entry for {filename!r} at {checksums_path}:{line_no}"
            )
        checksums[filename] = digest.lower()
    return checksums


def yaml_scalar(value: str) -> str:
    if (
        value
        and SAFE_PLAIN_YAML_RE.fullmatch(value)
        and value.lower() not in YAML_RESERVED_WORDS
        and not value.startswith(("-", ":", "."))
        and not value.endswith(":")
        and ": " not in value
    ):
        return value
    escaped = value.replace("'", "''")
    return f"'{escaped}'"


def render_scoop_manifest(
    plain_version: str,
    base_url: str,
    amd64_archive: str,
    amd64_sha256: str,
    arm64_archive: str,
    arm64_sha256: str,
) -> str:
    amd64_dir = amd64_archive.removesuffix(".zip")
    arm64_dir = arm64_archive.removesuffix(".zip")
    bin_entries = [["keepgoing.exe", "looptender"], "keepgoing.exe"]
    manifest = {
        "version": plain_version,
        "description": SHORT_DESCRIPTION,
        "homepage": HOMEPAGE_URL,
        "license": {
            "identifier": "Proprietary",
            "url": LICENSE_URL,
        },
        "architecture": {
            "64bit": {
                "url": f"{base_url}/{amd64_archive}",
                "hash": amd64_sha256.lower(),
                "extract_dir": amd64_dir,
                "bin": bin_entries,
            },
            "arm64": {
                "url": f"{base_url}/{arm64_archive}",
                "hash": arm64_sha256.lower(),
                "extract_dir": arm64_dir,
                "bin": bin_entries,
            },
        },
        "notes": "Generated statically from release checksums.txt by packaging/windows/render-manifests.py.",
    }
    return json.dumps(manifest, indent=2) + "\n"


def render_winget_version_manifest(plain_version: str) -> str:
    lines = [
        f"# yaml-language-server: $schema=https://aka.ms/winget-manifest.version.{WINGET_SCHEMA_VERSION}.schema.json",
        f"PackageIdentifier: {yaml_scalar(WINGET_PACKAGE_ID)}",
        f"PackageVersion: {yaml_scalar(plain_version)}",
        "DefaultLocale: en-US",
        "ManifestType: version",
        f"ManifestVersion: {WINGET_SCHEMA_VERSION}",
    ]
    return "\n".join(lines) + "\n"


def render_winget_installer_manifest(
    plain_version: str,
    base_url: str,
    amd64_archive: str,
    amd64_sha256: str,
    arm64_archive: str,
    arm64_sha256: str,
) -> str:
    amd64_rel = f"{amd64_archive.removesuffix('.zip')}\\keepgoing.exe"
    arm64_rel = f"{arm64_archive.removesuffix('.zip')}\\keepgoing.exe"
    lines = [
        f"# yaml-language-server: $schema=https://aka.ms/winget-manifest.installer.{WINGET_SCHEMA_VERSION}.schema.json",
        f"PackageIdentifier: {yaml_scalar(WINGET_PACKAGE_ID)}",
        f"PackageVersion: {yaml_scalar(plain_version)}",
        "InstallerType: zip",
        "NestedInstallerType: portable",
        "Installers:",
        "- Architecture: x64",
        f"  InstallerUrl: {yaml_scalar(f'{base_url}/{amd64_archive}')}",
        f"  InstallerSha256: {amd64_sha256.upper()}",
        "  NestedInstallerFiles:",
        f"  - RelativeFilePath: {yaml_scalar(amd64_rel)}",
        "    PortableCommandAlias: looptender",
        "- Architecture: arm64",
        f"  InstallerUrl: {yaml_scalar(f'{base_url}/{arm64_archive}')}",
        f"  InstallerSha256: {arm64_sha256.upper()}",
        "  NestedInstallerFiles:",
        f"  - RelativeFilePath: {yaml_scalar(arm64_rel)}",
        "    PortableCommandAlias: looptender",
        "ManifestType: installer",
        f"ManifestVersion: {WINGET_SCHEMA_VERSION}",
    ]
    return "\n".join(lines) + "\n"


def render_winget_locale_manifest(plain_version: str) -> str:
    lines = [
        f"# yaml-language-server: $schema=https://aka.ms/winget-manifest.defaultLocale.{WINGET_SCHEMA_VERSION}.schema.json",
        f"PackageIdentifier: {yaml_scalar(WINGET_PACKAGE_ID)}",
        f"PackageVersion: {yaml_scalar(plain_version)}",
        "PackageLocale: en-US",
        "Publisher: Looptender",
        f"PublisherUrl: {yaml_scalar(HOMEPAGE_URL)}",
        "PackageName: Looptender",
        f"PackageUrl: {yaml_scalar(HOMEPAGE_URL)}",
        "License: Sustainable Use License 1.0",
        f"LicenseUrl: {yaml_scalar(LICENSE_URL)}",
        f"ShortDescription: {SHORT_DESCRIPTION}",
        "ManifestType: defaultLocale",
        f"ManifestVersion: {WINGET_SCHEMA_VERSION}",
    ]
    return "\n".join(lines) + "\n"


def render_all(version: str, checksums_path: Path, base_url: str | None) -> dict[Path, str]:
    plain_version = validate_version(version)
    resolved_base_url = validate_base_url(
        base_url if base_url is not None else f"{DEFAULT_RELEASE_BASE}/{version}"
    )
    checksums = parse_checksums(checksums_path)

    amd64_archive = f"keepgoing_{plain_version}_windows_amd64.zip"
    arm64_archive = f"keepgoing_{plain_version}_windows_arm64.zip"

    missing = [name for name in (amd64_archive, arm64_archive) if name not in checksums]
    if missing:
        raise ManifestError(
            f"missing required Windows archive checksum(s) in {checksums_path}: {', '.join(missing)}"
        )

    amd64_sha256 = checksums[amd64_archive]
    arm64_sha256 = checksums[arm64_archive]

    return {
        Path("scoop") / "looptender.json": render_scoop_manifest(
            plain_version,
            resolved_base_url,
            amd64_archive,
            amd64_sha256,
            arm64_archive,
            arm64_sha256,
        ),
        Path("winget") / f"{WINGET_PACKAGE_ID}.yaml": render_winget_version_manifest(
            plain_version
        ),
        Path("winget") / f"{WINGET_PACKAGE_ID}.installer.yaml": render_winget_installer_manifest(
            plain_version,
            resolved_base_url,
            amd64_archive,
            amd64_sha256,
            arm64_archive,
            arm64_sha256,
        ),
        Path("winget") / f"{WINGET_PACKAGE_ID}.locale.en-US.yaml": render_winget_locale_manifest(
            plain_version
        ),
    }


def write_outputs(out_dir: Path, rendered: dict[Path, str]) -> list[Path]:
    written: list[Path] = []
    for rel_path, content in rendered.items():
        target = out_dir / rel_path
        target.parent.mkdir(parents=True, exist_ok=True)
        tmp_path = target.with_name(f".{target.name}.tmp.{os.getpid()}")
        tmp_path.write_text(content, encoding="utf-8", newline="\n")
        tmp_path.replace(target)
        written.append(target)
    return written


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        description="Render Scoop and Winget manifests from a release checksums.txt file."
    )
    parser.add_argument(
        "--version",
        required=True,
        help="Release tag version, for example v0.4.0.",
    )
    parser.add_argument(
        "--checksums",
        required=True,
        type=Path,
        help="Path to the release checksums.txt file.",
    )
    parser.add_argument(
        "--out-dir",
        required=True,
        type=Path,
        help="Output directory for scoop/ and winget/ manifests.",
    )
    parser.add_argument(
        "--base-url",
        default=None,
        help="Optional HTTPS base URL override for release archives.",
    )
    parser.add_argument(
        "--dry-run",
        action="store_true",
        help="Validate inputs and checksums without writing any files.",
    )
    return parser


def main(argv: list[str] | None = None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    try:
        rendered = render_all(args.version, args.checksums, args.base_url)
    except ManifestError as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 1

    if args.dry_run:
        return 0

    write_outputs(args.out_dir, rendered)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
