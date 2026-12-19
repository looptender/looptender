#!/bin/sh
set -eu

script_dir=$(CDPATH='' cd -- "$(dirname "$0")" && pwd)
installer="$script_dir/install.sh"

tmp_dir=""
server_pid=""

cleanup() {
  if [ -n "$server_pid" ]; then
    kill "$server_pid" 2>/dev/null || true
    wait "$server_pid" 2>/dev/null || true
  fi
  if [ -n "$tmp_dir" ] && [ -d "$tmp_dir" ]; then
    rm -rf "$tmp_dir"
  fi
}
trap cleanup EXIT INT TERM HUP

tmp_dir=$(mktemp -d "${TMPDIR:-/tmp}/looptender-install-test.XXXXXX")
chmod 700 "$tmp_dir"

www_dir="$tmp_dir/www"
mkdir -p "$www_dir"

python3 - "$www_dir" <<'PYEOF'
import hashlib
import io
import os
import sys
import tarfile
from pathlib import Path

www = Path(sys.argv[1])
version = "0.5.0"
pkg = f"keepgoing_{version}_linux_amd64"
archive_name = f"{pkg}.tar.gz"
bin_bytes = b"#!/bin/sh\necho looptender-fixture-v0.5.0\n"

def add_dir(tf, name):
    info = tarfile.TarInfo(name=name)
    info.type = tarfile.DIRTYPE
    info.mode = 0o755
    tf.addfile(info)

def add_file(tf, name, data, mode=0o644):
    info = tarfile.TarInfo(name=name)
    info.size = len(data)
    info.mode = mode
    tf.addfile(info, io.BytesIO(data))

def sha256_file(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()

def make_base_entries(tf):
    add_dir(tf, pkg)
    add_file(tf, f"{pkg}/keepgoing", bin_bytes, mode=0o755)
    add_file(tf, f"{pkg}/LICENSE", b"Apache-2.0\n")
    add_file(tf, f"{pkg}/LICENSING.md", b"Licensing\n")
    add_file(tf, f"{pkg}/THIRD_PARTY_NOTICES", b"Notices\n")
    add_file(tf, f"{pkg}/README.md", b"Readme\n")
    add_dir(tf, f"{pkg}/LICENSES")
    add_file(tf, f"{pkg}/LICENSES/Apache-2.0.txt", b"Apache License 2.0\n")

valid_dir = www / "valid"
valid_dir.mkdir()
valid_tar = valid_dir / archive_name
with tarfile.open(valid_tar, "w:gz") as tf:
    make_base_entries(tf)
(valid_dir / "checksums.txt").write_text(
    f"{sha256_file(valid_tar)}  {archive_name}\n",
    encoding="utf-8",
)

tampered_dir = www / "tampered"
tampered_dir.mkdir()
tampered_tar = tampered_dir / archive_name
tampered_tar.write_bytes(valid_tar.read_bytes())
bad_sha = "0" * 64
(tampered_dir / "checksums.txt").write_text(
    f"{bad_sha}  {archive_name}\n",
    encoding="utf-8",
)

missing_dir = www / "missing-checksum"
missing_dir.mkdir()
(missing_dir / archive_name).write_bytes(valid_tar.read_bytes())
(missing_dir / "checksums.txt").write_text(
    f"{sha256_file(valid_tar)}  keepgoing_{version}_darwin_arm64.tar.gz\n",
    encoding="utf-8",
)

dup_dir = www / "dup-checksum"
dup_dir.mkdir()
dup_tar = dup_dir / archive_name
dup_tar.write_bytes(valid_tar.read_bytes())
dup_sha = sha256_file(dup_tar)
(dup_dir / "checksums.txt").write_text(
    f"{dup_sha}  {archive_name}\n{dup_sha}  {archive_name}\n",
    encoding="utf-8",
)

trav_dir = www / "traversal"
trav_dir.mkdir()
trav_tar = trav_dir / archive_name
with tarfile.open(trav_tar, "w:gz") as tf:
    make_base_entries(tf)
    add_file(tf, "../escape", b"bad\n")
(trav_dir / "checksums.txt").write_text(
    f"{sha256_file(trav_tar)}  {archive_name}\n",
    encoding="utf-8",
)

sym_dir = www / "symlink"
sym_dir.mkdir()
sym_tar = sym_dir / archive_name
with tarfile.open(sym_tar, "w:gz") as tf:
    make_base_entries(tf)
    link = tarfile.TarInfo(name=f"{pkg}/link")
    link.type = tarfile.SYMTYPE
    link.linkname = "/etc/passwd"
    tf.addfile(link)
(sym_dir / "checksums.txt").write_text(
    f"{sha256_file(sym_tar)}  {archive_name}\n",
    encoding="utf-8",
)

extra_dir = www / "unexpected"
extra_dir.mkdir()
extra_tar = extra_dir / archive_name
with tarfile.open(extra_tar, "w:gz") as tf:
    make_base_entries(tf)
    add_file(tf, f"{pkg}/unexpected.txt", b"extra\n")
(extra_dir / "checksums.txt").write_text(
    f"{sha256_file(extra_tar)}  {archive_name}\n",
    encoding="utf-8",
)
PYEOF

port_file="$tmp_dir/port"
python3 - "$www_dir" "$port_file" <<'PYEOF' &
import functools
import http.server
import socketserver
import sys
from pathlib import Path

directory = sys.argv[1]
port_file = Path(sys.argv[2])

class QuietHandler(http.server.SimpleHTTPRequestHandler):
    def log_message(self, format, *args):
        pass

handler = functools.partial(QuietHandler, directory=directory)
with socketserver.TCPServer(("127.0.0.1", 0), handler) as httpd:
    port = httpd.server_address[1]
    port_file.write_text(f"{port}\n", encoding="utf-8")
    httpd.serve_forever()
PYEOF
server_pid=$!

tries=0
while [ ! -s "$port_file" ]; do
  tries=$((tries + 1))
  if [ "$tries" -gt 50 ]; then
    printf 'FAIL: local HTTP server did not start\n' >&2
    exit 1
  fi
  sleep 0.1
done
port=$(cat "$port_file")
base="http://127.0.0.1:$port"

fail() {
  printf 'FAIL: %s\n' "$1" >&2
  exit 1
}

pass() {
  printf 'PASS: %s\n' "$1"
}

help_out=$(sh "$installer" --help)
printf '%s\n' "$help_out" | grep -q -- '--version' || fail "--help missing --version"
pass "--help exits 0 without network or filesystem writes"

dry_dir="$tmp_dir/dry-run-dir"
dry_out=$(sh "$installer" --version v0.5.0 --os linux --arch amd64 --dir "$dry_dir" --dry-run)
[ ! -e "$dry_dir" ] || fail "--dry-run created install directory"
printf '%s\n' "$dry_out" | grep -q "keepgoing_0.5.0_linux_amd64.tar.gz" || fail "--dry-run missing archive URL"
printf '%s\n' "$dry_out" | grep -q "$dry_dir/looptender" || fail "--dry-run missing target path"
pass "--dry-run exits 0 and creates no files or directories"

install_dir="$tmp_dir/install-valid"
sh "$installer" \
  --version v0.5.0 \
  --os linux \
  --arch amd64 \
  --dir "$install_dir" \
  --base-url "$base/valid" \
  --allow-http-loopback >/dev/null
[ -f "$install_dir/looptender" ] || fail "installed binary missing"
[ ! -L "$install_dir/looptender" ] || fail "installed binary must not be a symlink"
[ -x "$install_dir/looptender" ] || fail "installed binary is not executable"
got_out=$("$install_dir/looptender")
[ "$got_out" = "looptender-fixture-v0.5.0" ] || fail "installed binary output mismatch: $got_out"
pass "valid archive installs atomically with verified SHA-256"

verify_dir="$tmp_dir/verify-only-dir"
sh "$installer" \
  --version v0.5.0 \
  --os linux \
  --arch amd64 \
  --dir "$verify_dir" \
  --base-url "$base/valid" \
  --allow-http-loopback \
  --verify-only >/dev/null
[ ! -e "$verify_dir" ] || fail "--verify-only touched --dir"
pass "--verify-only verifies without touching --dir"

tamper_dir="$tmp_dir/install-tampered"
mkdir -p "$tamper_dir"
printf 'existing-binary-sentinel\n' > "$tamper_dir/looptender"
if sh "$installer" \
  --version v0.5.0 \
  --os linux \
  --arch amd64 \
  --dir "$tamper_dir" \
  --base-url "$base/tampered" \
  --allow-http-loopback >/dev/null 2>&1; then
  fail "tampered archive unexpectedly succeeded"
fi
[ "$(cat "$tamper_dir/looptender")" = "existing-binary-sentinel" ] || fail "tampered archive modified existing binary"
pass "tampered archive fails and leaves existing binary untouched"

missing_out_dir="$tmp_dir/install-missing"
if sh "$installer" \
  --version v0.5.0 \
  --os linux \
  --arch amd64 \
  --dir "$missing_out_dir" \
  --base-url "$base/missing-checksum" \
  --allow-http-loopback >/dev/null 2>&1; then
  fail "missing checksum entry unexpectedly succeeded"
fi
[ ! -e "$missing_out_dir" ] || fail "missing checksum entry touched --dir"
pass "missing checksums.txt entry fails and leaves --dir untouched"

dup_out_dir="$tmp_dir/install-dup"
if sh "$installer" \
  --version v0.5.0 \
  --os linux \
  --arch amd64 \
  --dir "$dup_out_dir" \
  --base-url "$base/dup-checksum" \
  --allow-http-loopback >/dev/null 2>&1; then
  fail "duplicate checksum entry unexpectedly succeeded"
fi
[ ! -e "$dup_out_dir" ] || fail "duplicate checksum entry touched --dir"
pass "duplicate checksums.txt entry fails cleanly"

trav_out_dir="$tmp_dir/install-trav"
if sh "$installer" \
  --version v0.5.0 \
  --os linux \
  --arch amd64 \
  --dir "$trav_out_dir" \
  --base-url "$base/traversal" \
  --allow-http-loopback >/dev/null 2>&1; then
  fail "path traversal archive unexpectedly succeeded"
fi
[ ! -e "$trav_out_dir" ] || fail "path traversal archive touched --dir"
pass "archive with ../escape path traversal is rejected before extraction"

sym_out_dir="$tmp_dir/install-sym"
if sh "$installer" \
  --version v0.5.0 \
  --os linux \
  --arch amd64 \
  --dir "$sym_out_dir" \
  --base-url "$base/symlink" \
  --allow-http-loopback >/dev/null 2>&1; then
  fail "symlink archive unexpectedly succeeded"
fi
[ ! -e "$sym_out_dir" ] || fail "symlink archive touched --dir"
pass "archive with symlink entry is rejected before extraction"

extra_out_dir="$tmp_dir/install-extra"
if sh "$installer" \
  --version v0.5.0 \
  --os linux \
  --arch amd64 \
  --dir "$extra_out_dir" \
  --base-url "$base/unexpected" \
  --allow-http-loopback >/dev/null 2>&1; then
  fail "unexpected file archive unexpectedly succeeded"
fi
[ ! -e "$extra_out_dir" ] || fail "unexpected file archive touched --dir"
pass "archive with unexpected extra file is rejected before extraction"

if sh "$installer" \
  --version v0.5.0 \
  --os linux \
  --arch amd64 \
  --dir "$tmp_dir/no-https" \
  --base-url "$base/valid" >/dev/null 2>&1; then
  fail "non-HTTPS base-url without --allow-http-loopback unexpectedly succeeded"
fi
if sh "$installer" \
  --version v0.5.0 \
  --os linux \
  --arch amd64 \
  --dir "$tmp_dir/non-loopback-http" \
  --base-url "http://example.com/releases" \
  --allow-http-loopback >/dev/null 2>&1; then
  fail "non-loopback HTTP base-url unexpectedly succeeded"
fi
pass "non-HTTPS base URLs are refused"

for bad_ver in "../bad" "latest" "0.5.0" "v0.5" "v0.5.0-..bad"; do
  if sh "$installer" --version "$bad_ver" --dry-run >/dev/null 2>&1; then
    fail "invalid version $bad_ver unexpectedly succeeded"
  fi
done
if sh "$installer" --dry-run >/dev/null 2>&1; then
  fail "missing --version unexpectedly succeeded"
fi
pass "invalid and missing --version values are rejected"

printf 'ALL TESTS PASSED\n'
