# Linux `.deb` and `.rpm` packaging

This directory contains a zero-dependency Python 3 standard-library generator ([render-packages.py](./render-packages.py)) and offline test suite ([render-packages-test.py](./render-packages-test.py)) that build:

- A reproducible Debian `.deb` archive (`looptender_<deb-version>_<arch>.deb`) for `amd64` and `arm64` directly in Python (`ar` + `control.tar.gz` + `data.tar.gz`) without requiring `dpkg-deb` at build time.
- A deterministic RPM spec file (`looptender.spec`) for `x86_64` (`--arch amd64`) and `aarch64` (`--arch arm64`).

**Verification boundary:** Offline `.deb` archive structure, byte-for-byte determinism, version/architecture mapping, and `.spec` generation are unit-tested only. Native Debian/Ubuntu `dpkg -i` / `apt` and Fedora/RHEL `rpmbuild` / `dnf` install and uninstall execution remain **unverified**.

## Installed files and safety boundary

Installing either package places only:

- `/usr/bin/looptender` (mode `0755`)
- `/usr/share/doc/looptender/LICENSE` ([LICENSE](../../LICENSE))
- `/usr/share/doc/looptender/LICENSING.md` ([LICENSING.md](../../LICENSING.md))
- `/usr/share/doc/looptender/THIRD_PARTY_NOTICES` ([THIRD_PARTY_NOTICES](../../THIRD_PARTY_NOTICES))
- `/usr/share/doc/looptender/Apache-2.0.txt` ([LICENSES/Apache-2.0.txt](../../LICENSES/Apache-2.0.txt))

The packages include **no** maintainer scripts (`preinst`, `postinst`, `prerm`, `postrm`, `%pre`, `%post`, `%preun`, `%postun`). Installing or upgrading a package never installs or enables systemd units, enables lingering, creates user accounts, modifies shell profiles, or makes network calls. Starting a background service remains a person's explicit step (`looptender service install` or `looptender service print-system-unit`).

## Build `.deb` and `.spec`

First compile a static Linux binary matching the release flags documented in [Testing](../../docs/testing.md#release-builds-without-cgo):

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath \
  -ldflags "-s -w -X main.version=v0.5.0" \
  -o /tmp/looptender-linux-amd64 ./cmd/looptender
```

Then render the `.deb` archive and `looptender.spec`:

```sh
python3 packaging/linux/render-packages.py \
  --version v0.5.0 \
  --arch amd64 \
  --binary /tmp/looptender-linux-amd64 \
  --out-dir /tmp/looptender-pkg-amd64
```

Options:

- `--arch`: `amd64` (Debian `amd64`, RPM `x86_64`) or `arm64` (Debian `arm64`, RPM `aarch64`).
- `--version`: release tag (`vX.Y.Z` or `vX.Y.Z-rc.1`). Prereleases map to Debian `~` versions (for example `0.5.0~rc.1`) and RPM `Version: 0.5.0` with `Release: 0.1.rc.1%{?dist}` so RPM `Version` never contains `-`.
- `--deb-stage-dir DIR`: optional directory to write the unpacked Debian staging tree (`DEBIAN/control`, `DEBIAN/md5sums`, `usr/...`).
- `--dry-run`: validate inputs and print rendered metadata as JSON without writing files.
- `SOURCE_DATE_EPOCH`: optional non-negative Unix timestamp for reproducible archive metadata (defaults to `0`).

## Build `.rpm` from `looptender.spec`

On a Linux host with `rpmbuild` installed, stage the compiled binary and license/notice files in `~/rpmbuild/SOURCES/` alongside the generated `looptender.spec`:

```sh
mkdir -p ~/rpmbuild/SOURCES ~/rpmbuild/SPECS
cp /tmp/looptender-linux-amd64 ~/rpmbuild/SOURCES/looptender
cp LICENSE LICENSING.md THIRD_PARTY_NOTICES LICENSES/Apache-2.0.txt ~/rpmbuild/SOURCES/
cp /tmp/looptender-pkg-amd64/looptender.spec ~/rpmbuild/SPECS/looptender.spec
rpmbuild -bb ~/rpmbuild/SPECS/looptender.spec
```

## Offline validation

Run the stdlib `unittest` suite without `dpkg-deb`, `rpmbuild`, or network access:

```sh
python3 -m unittest -v packaging/linux/render-packages-test.py
```
