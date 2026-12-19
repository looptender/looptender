#!/usr/bin/env python3
import argparse
import gzip
import hashlib
import io
import json
import math
import os
from pathlib import Path
import re
import stat
import sys
import tarfile
import tempfile

VERSION_RE = re.compile(r"^v([0-9]+\.[0-9]+\.[0-9]+)(?:[-.]([A-Za-z0-9.]+))?$")

ARCH_MAP = {
    "amd64": ("amd64", "x86_64"),
    "arm64": ("arm64", "aarch64"),
}

DOC_SOURCES = (
    ("Apache-2.0.txt", Path("LICENSES") / "Apache-2.0.txt"),
    ("LICENSE", Path("LICENSE")),
    ("LICENSING.md", Path("LICENSING.md")),
    ("THIRD_PARTY_NOTICES", Path("THIRD_PARTY_NOTICES")),
)


def parse_version(raw_version):
    if ".." in raw_version:
        raise ValueError(f"invalid version {raw_version!r}: must not contain '..'")
    match = VERSION_RE.match(raw_version)
    if not match:
        raise ValueError(
            f"invalid version {raw_version!r}: expected vX.Y.Z with optional prerelease"
        )
    base, prerelease = match.group(1), match.group(2)
    if prerelease is not None:
        if prerelease.startswith(".") or prerelease.endswith("."):
            raise ValueError(
                f"invalid version {raw_version!r}: prerelease must not start or end with '.'"
            )
        deb_version = f"{base}~{prerelease}"
        rpm_version = base
        rpm_release = f"0.1.{prerelease}"
    else:
        deb_version = base
        rpm_version = base
        rpm_release = "1"
    return {
        "raw": raw_version,
        "deb_version": deb_version,
        "rpm_version": rpm_version,
        "rpm_release": rpm_release,
    }


def parse_arch(raw_arch):
    if raw_arch not in ARCH_MAP:
        allowed = ", ".join(sorted(ARCH_MAP))
        raise ValueError(f"invalid arch {raw_arch!r}: expected one of {allowed}")
    deb_arch, rpm_arch = ARCH_MAP[raw_arch]
    return {"deb_arch": deb_arch, "rpm_arch": rpm_arch}


def resolve_mtime():
    raw = os.environ.get("SOURCE_DATE_EPOCH", "").strip()
    if not raw:
        return 0
    if not raw.isdigit():
        raise ValueError(f"invalid SOURCE_DATE_EPOCH {raw!r}: expected non-negative integer")
    return int(raw)


def read_regular_nonempty(path, label):
    try:
        st = os.lstat(path)
    except FileNotFoundError as exc:
        raise ValueError(f"{label} not found: {path}") from exc
    if stat.S_ISLNK(st.st_mode):
        raise ValueError(f"{label} must not be a symlink: {path}")
    if not stat.S_ISREG(st.st_mode):
        raise ValueError(f"{label} must be a regular file: {path}")
    if st.st_size <= 0:
        raise ValueError(f"{label} must not be empty: {path}")
    return path.read_bytes()


def load_doc_files(repo_root):
    docs = {}
    for dest_name, rel_path in DOC_SOURCES:
        full_path = repo_root / rel_path
        docs[dest_name] = read_regular_nonempty(full_path, f"license/notice file {rel_path}")
    return docs


def build_tar_gz(entries, mtime):
    buf = io.BytesIO()
    with gzip.GzipFile(filename="", mode="wb", fileobj=buf, compresslevel=9, mtime=mtime) as gz:
        with tarfile.open(fileobj=gz, mode="w", format=tarfile.GNU_FORMAT) as tf:
            for entry in entries:
                info = tarfile.TarInfo(name=entry["name"])
                info.uid = 0
                info.gid = 0
                info.uname = "root"
                info.gname = "root"
                info.mtime = mtime
                info.mode = entry["mode"]
                if entry["type"] == "dir":
                    info.type = tarfile.DIRTYPE
                    info.size = 0
                    tf.addfile(info)
                else:
                    payload = entry["data"]
                    info.type = tarfile.REGTYPE
                    info.size = len(payload)
                    tf.addfile(info, io.BytesIO(payload))
    return buf.getvalue()


def build_ar_archive(members, mtime):
    out = bytearray(b"!<arch>\n")
    for name, payload in members:
        name_bytes = name.encode("ascii")
        if len(name_bytes) > 16:
            raise ValueError(f"ar member name exceeds 16 bytes: {name!r}")
        header = (
            f"{name:<16}"
            f"{mtime:<12d}"
            f"{0:<6d}"
            f"{0:<6d}"
            f"{'100644':<8}"
            f"{len(payload):<10d}"
            "`\n"
        ).encode("ascii")
        if len(header) != 60:
            raise ValueError(f"unexpected ar header length: {len(header)}")
        out.extend(header)
        out.extend(payload)
        if len(payload) % 2 == 1:
            out.extend(b"\n")
    return bytes(out)


def render_deb_control(deb_version, deb_arch, installed_size_kib):
    return (
        "Package: looptender\n"
        f"Version: {deb_version}\n"
        "Section: utils\n"
        "Priority: optional\n"
        f"Architecture: {deb_arch}\n"
        "Maintainer: Connor Burgess <connor@seatbeltlabs.com>\n"
        "Homepage: https://github.com/looptender/looptender\n"
        f"Installed-Size: {installed_size_kib}\n"
        "Description: Supervise coding agent loops across accounts and usage limits\n"
        " looptender supervises coding agent loops across configured routes,\n"
        " accounts, and devices without modifying project repositories or\n"
        " starting background services on package installation.\n"
    ).encode("utf-8")


def render_deb_md5sums(installed_files):
    lines = []
    for rel_path in sorted(installed_files):
        digest = hashlib.md5(installed_files[rel_path]).hexdigest()
        lines.append(f"{digest}  {rel_path}\n")
    return "".join(lines).encode("utf-8")


def build_deb_artifacts(binary_bytes, docs, version_info, arch_info, mtime):
    installed_files = {
        "usr/bin/looptender": binary_bytes,
    }
    for doc_name in sorted(docs):
        installed_files[f"usr/share/doc/looptender/{doc_name}"] = docs[doc_name]

    total_bytes = sum(len(data) for data in installed_files.values())
    installed_size_kib = max(1, math.ceil(total_bytes / 1024))

    control_bytes = render_deb_control(
        version_info["deb_version"],
        arch_info["deb_arch"],
        installed_size_kib,
    )
    md5sums_bytes = render_deb_md5sums(installed_files)

    control_entries = [
        {"name": "./", "type": "dir", "mode": 0o755},
        {"name": "./control", "type": "file", "mode": 0o644, "data": control_bytes},
        {"name": "./md5sums", "type": "file", "mode": 0o644, "data": md5sums_bytes},
    ]
    control_tar_gz = build_tar_gz(control_entries, mtime)

    data_entries = [
        {"name": "./", "type": "dir", "mode": 0o755},
        {"name": "./usr/", "type": "dir", "mode": 0o755},
        {"name": "./usr/bin/", "type": "dir", "mode": 0o755},
        {"name": "./usr/bin/looptender", "type": "file", "mode": 0o755, "data": binary_bytes},
        {"name": "./usr/share/", "type": "dir", "mode": 0o755},
        {"name": "./usr/share/doc/", "type": "dir", "mode": 0o755},
        {"name": "./usr/share/doc/looptender/", "type": "dir", "mode": 0o755},
    ]
    for doc_name in sorted(docs):
        data_entries.append(
            {
                "name": f"./usr/share/doc/looptender/{doc_name}",
                "type": "file",
                "mode": 0o644,
                "data": docs[doc_name],
            }
        )
    data_tar_gz = build_tar_gz(data_entries, mtime)

    deb_bytes = build_ar_archive(
        [
            ("debian-binary", b"2.0\n"),
            ("control.tar.gz", control_tar_gz),
            ("data.tar.gz", data_tar_gz),
        ],
        mtime,
    )
    return {
        "deb_bytes": deb_bytes,
        "control_bytes": control_bytes,
        "md5sums_bytes": md5sums_bytes,
        "installed_files": installed_files,
        "installed_size_kib": installed_size_kib,
    }


def render_rpm_spec(version_info, arch_info):
    return (
        "%global debug_package %{nil}\n"
        "\n"
        "Name:           looptender\n"
        f"Version:        {version_info['rpm_version']}\n"
        f"Release:        {version_info['rpm_release']}%{{?dist}}\n"
        "Summary:        Supervise coding agent loops across accounts and usage limits\n"
        "License:        LicenseRef-Sustainable-Use-1.0\n"
        "URL:            https://github.com/looptender/looptender\n"
        f"ExclusiveArch:  {arch_info['rpm_arch']}\n"
        "\n"
        "Source0:        looptender\n"
        "Source1:        LICENSE\n"
        "Source2:        LICENSING.md\n"
        "Source3:        THIRD_PARTY_NOTICES\n"
        "Source4:        Apache-2.0.txt\n"
        "\n"
        "%description\n"
        "looptender supervises coding agent loops across configured routes, accounts,\n"
        "and devices without modifying project repositories or starting background\n"
        "services on package installation.\n"
        "\n"
        "%install\n"
        "install -d -m 0755 %{buildroot}%{_bindir}\n"
        "install -m 0755 %{SOURCE0} %{buildroot}%{_bindir}/looptender\n"
        "install -d -m 0755 %{buildroot}%{_docdir}/%{name}\n"
        "install -m 0644 %{SOURCE1} %{buildroot}%{_docdir}/%{name}/LICENSE\n"
        "install -m 0644 %{SOURCE2} %{buildroot}%{_docdir}/%{name}/LICENSING.md\n"
        "install -m 0644 %{SOURCE3} %{buildroot}%{_docdir}/%{name}/THIRD_PARTY_NOTICES\n"
        "install -m 0644 %{SOURCE4} %{buildroot}%{_docdir}/%{name}/Apache-2.0.txt\n"
        "\n"
        "%files\n"
        "%attr(0755,root,root) %{_bindir}/looptender\n"
        "%dir %attr(0755,root,root) %{_docdir}/%{name}\n"
        "%license %attr(0644,root,root) %{_docdir}/%{name}/LICENSE\n"
        "%license %attr(0644,root,root) %{_docdir}/%{name}/LICENSING.md\n"
        "%license %attr(0644,root,root) %{_docdir}/%{name}/THIRD_PARTY_NOTICES\n"
        "%license %attr(0644,root,root) %{_docdir}/%{name}/Apache-2.0.txt\n"
    ).encode("utf-8")


def atomic_write(dest_path, payload, mode=0o644):
    dest_path.parent.mkdir(parents=True, exist_ok=True)
    fd, tmp_name = tempfile.mkstemp(prefix=f".{dest_path.name}.", dir=dest_path.parent)
    tmp_path = Path(tmp_name)
    try:
        with os.fdopen(fd, "wb") as handle:
            handle.write(payload)
            handle.flush()
            os.fsync(handle.fileno())
        os.chmod(tmp_path, mode)
        os.replace(tmp_path, dest_path)
    except Exception:
        try:
            tmp_path.unlink()
        except OSError:
            pass
        raise


def write_deb_staging(stage_dir, deb_artifacts):
    atomic_write(stage_dir / "DEBIAN" / "control", deb_artifacts["control_bytes"], 0o644)
    atomic_write(stage_dir / "DEBIAN" / "md5sums", deb_artifacts["md5sums_bytes"], 0o644)
    for rel_path, data in sorted(deb_artifacts["installed_files"].items()):
        mode = 0o755 if rel_path == "usr/bin/looptender" else 0o644
        atomic_write(stage_dir / rel_path, data, mode)


def build_parser():
    parser = argparse.ArgumentParser(
        prog="render-packages.py",
        description="Render deterministic Linux .deb package and RPM .spec file for looptender.",
    )
    parser.add_argument(
        "--version",
        required=True,
        help="Release version tag (vX.Y.Z or vX.Y.Z-prerelease).",
    )
    parser.add_argument(
        "--arch",
        required=True,
        help="Target Linux architecture (amd64 or arm64).",
    )
    parser.add_argument(
        "--binary",
        required=True,
        type=Path,
        help="Path to the compiled Linux looptender binary.",
    )
    parser.add_argument(
        "--repo-root",
        type=Path,
        default=Path(__file__).resolve().parents[2],
        help="Repository root containing LICENSE, LICENSING.md, THIRD_PARTY_NOTICES, and LICENSES/Apache-2.0.txt.",
    )
    parser.add_argument(
        "--out-dir",
        required=True,
        type=Path,
        help="Output directory for the .deb archive and looptender.spec.",
    )
    parser.add_argument(
        "--deb-stage-dir",
        type=Path,
        default=None,
        help="Optional directory to write the unpacked Debian staging tree.",
    )
    parser.add_argument(
        "--dry-run",
        action="store_true",
        help="Validate inputs and render metadata without writing files.",
    )
    return parser


def main(argv=None):
    parser = build_parser()
    args = parser.parse_args(argv)
    try:
        version_info = parse_version(args.version)
        arch_info = parse_arch(args.arch)
        mtime = resolve_mtime()
        binary_bytes = read_regular_nonempty(args.binary, "binary")
        docs = load_doc_files(args.repo_root)
    except ValueError as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 1

    deb_artifacts = build_deb_artifacts(binary_bytes, docs, version_info, arch_info, mtime)
    spec_bytes = render_rpm_spec(version_info, arch_info)

    deb_filename = f"looptender_{version_info['deb_version']}_{arch_info['deb_arch']}.deb"
    deb_path = args.out_dir / deb_filename
    spec_path = args.out_dir / "looptender.spec"

    if not args.dry_run:
        atomic_write(deb_path, deb_artifacts["deb_bytes"], 0o644)
        atomic_write(spec_path, spec_bytes, 0o644)
        if args.deb_stage_dir is not None:
            write_deb_staging(args.deb_stage_dir, deb_artifacts)

    summary = {
        "dry_run": args.dry_run,
        "version": version_info["raw"],
        "deb_version": version_info["deb_version"],
        "deb_arch": arch_info["deb_arch"],
        "deb_path": str(deb_path),
        "deb_sha256": hashlib.sha256(deb_artifacts["deb_bytes"]).hexdigest(),
        "rpm_version": version_info["rpm_version"],
        "rpm_release": version_info["rpm_release"],
        "rpm_arch": arch_info["rpm_arch"],
        "spec_path": str(spec_path),
        "spec_sha256": hashlib.sha256(spec_bytes).hexdigest(),
        "installed_size_kib": deb_artifacts["installed_size_kib"],
        "mtime": mtime,
    }
    print(json.dumps(summary, indent=2, sort_keys=True))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
