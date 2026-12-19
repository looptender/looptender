# Windows Scoop and Winget release manifests

This directory contains a zero-dependency Python 3 generator (`render-manifests.py`) that renders checksum-pinned Scoop and Winget manifests from a tagged release's `checksums.txt` produced by [scripts/build-release.sh](../../scripts/build-release.sh).

**Verification boundary:** Offline manifest generation, checksum validation, and output structure are unit-tested only. Native Windows `scoop install`, `winget validate`, and `winget install` execution remain **unverified**.

## Generate manifests

Run from the repository root with a tagged release's `checksums.txt`:

```sh
python3 packaging/windows/render-manifests.py \
  --version v0.4.0 \
  --checksums dist/checksums.txt \
  --out-dir dist/windows-manifests
```

Options:

- `--version vX.Y.Z` — required release tag matching `^v[0-9]+\.[0-9]+\.[0-9]+([-.][A-Za-z0-9.]+)?$` with no `..` or whitespace.
- `--checksums PATH` — required path to `checksums.txt`. The generator refuses missing, duplicate, or malformed entries for `keepgoing_<ver>_windows_amd64.zip` and `keepgoing_<ver>_windows_arm64.zip`.
- `--out-dir DIR` — required output directory.
- `--base-url URL` — optional `https://` base URL override (defaults to `https://github.com/looptender/looptender/releases/download/<version>`).
- `--dry-run` — validates inputs and checksums without writing any files.

The generator makes no network requests and writes no files if any validation check fails.

## Generated files

- `scoop/looptender.json` — Scoop manifest for `64bit` (`amd64`) and `arm64`, pinned with lowercase SHA-256 hashes, `extract_dir` matching `keepgoing_<ver>_windows_<arch>`, and `bin` shims exposing `looptender` and `keepgoing.exe`. Uses Scoop's `Proprietary` license identifier linked to [LICENSING.md](../../LICENSING.md) (Sustainable Use License 1.0, source-available).
- `winget/Looptender.Looptender.yaml` — Winget version manifest (schema `1.6.0`).
- `winget/Looptender.Looptender.installer.yaml` — Winget installer manifest (`InstallerType: zip`, `NestedInstallerType: portable`) for `x64` and `arm64`, pinned with uppercase SHA-256 hashes and `NestedInstallerFiles` pointing to `keepgoing_<ver>_windows_<arch>\keepgoing.exe` with `PortableCommandAlias: looptender`.
- `winget/Looptender.Looptender.locale.en-US.yaml` — Winget defaultLocale manifest naming `Sustainable Use License 1.0` and linking to [LICENSING.md](../../LICENSING.md).

## Offline tests

Run the stdlib unit test suite without network access:

```sh
python3 -m unittest -v packaging/windows/render-manifests-test.py
```
