#!/bin/sh
set -eu

usage() {
  cat <<'EOF'
Usage: install.sh --version vX.Y.Z [options]

Download a tagged Looptender release archive and checksums.txt, verify
the SHA-256 checksum and archive inventory, and install the looptender
binary atomically into a user-chosen directory.

Options:
  --version vX.Y.Z       Required release tag (e.g. v0.5.0)
  --dir DIR              Install directory (default: "$HOME/.local/bin")
  --os linux|darwin      Target OS override (default: detected via uname -s)
  --arch amd64|arm64     Target architecture override (default: detected via uname -m)
  --base-url URL         Release download base URL (must be https:// unless
                         --allow-http-loopback is set)
  --allow-http-loopback  Allow http://127.0.0.1 base URLs for local testing
  --dry-run              Print planned URLs and target path without writing
  --verify-only          Download and verify in a temp dir without touching --dir
  -h, --help             Show this help message
EOF
}

die() {
  printf 'install.sh: %s\n' "$1" >&2
  exit 1
}

die_usage() {
  printf 'install.sh: %s\n' "$1" >&2
  usage >&2
  exit 2
}

require_value() {
  if [ "$2" -lt 2 ]; then
    die_usage "option $1 requires a value"
  fi
}

version=""
install_dir=""
target_os=""
target_arch=""
base_url=""
allow_http_loopback=0
dry_run=0
verify_only=0

while [ "$#" -gt 0 ]; do
  case "$1" in
    --version)
      require_value "$1" "$#"
      version=$2
      shift 2
      ;;
    --version=*)
      version=${1#*=}
      shift
      ;;
    --dir)
      require_value "$1" "$#"
      install_dir=$2
      shift 2
      ;;
    --dir=*)
      install_dir=${1#*=}
      shift
      ;;
    --os)
      require_value "$1" "$#"
      target_os=$2
      shift 2
      ;;
    --os=*)
      target_os=${1#*=}
      shift
      ;;
    --arch)
      require_value "$1" "$#"
      target_arch=$2
      shift 2
      ;;
    --arch=*)
      target_arch=${1#*=}
      shift
      ;;
    --base-url)
      require_value "$1" "$#"
      base_url=$2
      shift 2
      ;;
    --base-url=*)
      base_url=${1#*=}
      shift
      ;;
    --allow-http-loopback)
      allow_http_loopback=1
      shift
      ;;
    --dry-run)
      dry_run=1
      shift
      ;;
    --verify-only)
      verify_only=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    --)
      shift
      break
      ;;
    -*)
      die_usage "unknown option: $1"
      ;;
    *)
      die_usage "unexpected argument: $1"
      ;;
  esac
done

if [ "$#" -gt 0 ]; then
  die_usage "unexpected argument: $1"
fi

if [ -z "$version" ]; then
  die_usage "--version is required (explicit tagged release such as v0.5.0)"
fi

case "$version" in
  *[!A-Za-z0-9._-]*|*..*)
    die "invalid --version: $version (expected vX.Y.Z)"
    ;;
esac

if ! printf '%s\n' "$version" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+([-.][A-Za-z0-9.]+)?$'; then
  die "invalid --version: $version (expected vX.Y.Z)"
fi

if [ -z "$target_os" ]; then
  raw_os=$(uname -s)
  case "$raw_os" in
    Linux) target_os="linux" ;;
    Darwin) target_os="darwin" ;;
    *) die "unsupported OS: $raw_os (supported: linux, darwin)" ;;
  esac
else
  case "$target_os" in
    linux|darwin) ;;
    *) die "unsupported --os: $target_os (supported: linux, darwin)" ;;
  esac
fi

if [ -z "$target_arch" ]; then
  raw_arch=$(uname -m)
  case "$raw_arch" in
    x86_64|amd64) target_arch="amd64" ;;
    arm64|aarch64) target_arch="arm64" ;;
    *) die "unsupported architecture: $raw_arch (supported: amd64, arm64)" ;;
  esac
else
  case "$target_arch" in
    amd64|arm64) ;;
    *) die "unsupported --arch: $target_arch (supported: amd64, arm64)" ;;
  esac
fi

if [ -z "$install_dir" ]; then
  if [ -z "${HOME:-}" ]; then
    die "HOME is not set; pass --dir DIR"
  fi
  install_dir="$HOME/.local/bin"
fi

if [ -z "$base_url" ]; then
  base_url="https://github.com/looptender/looptender/releases/download/$version"
fi
base_url=${base_url%/}

case "$base_url" in
  *[[:space:]]*)
    die "invalid --base-url: whitespace is not allowed"
    ;;
esac

use_loopback_http=0
case "$base_url" in
  https://?*)
    ;;
  http://127.0.0.1|http://127.0.0.1/*|http://127.0.0.1:*)
    if [ "$allow_http_loopback" -ne 1 ]; then
      die "refusing non-HTTPS --base-url without --allow-http-loopback: $base_url"
    fi
    if ! printf '%s\n' "$base_url" | grep -Eq '^http://127\.0\.0\.1(:[0-9]+)?(/.*)?$'; then
      die "invalid loopback --base-url: $base_url"
    fi
    use_loopback_http=1
    ;;
  *)
    die "refusing non-HTTPS --base-url: $base_url"
    ;;
esac

ver=${version#v}
pkg_name="keepgoing_${ver}_${target_os}_${target_arch}"
archive_name="${pkg_name}.tar.gz"
archive_url="${base_url}/${archive_name}"
checksums_url="${base_url}/checksums.txt"
target_bin="${install_dir}/looptender"

if [ "$dry_run" -eq 1 ]; then
  printf 'version: %s\n' "$version"
  printf 'platform: %s/%s\n' "$target_os" "$target_arch"
  printf 'archive_url: %s\n' "$archive_url"
  printf 'checksums_url: %s\n' "$checksums_url"
  printf 'target: %s\n' "$target_bin"
  exit 0
fi

command -v curl >/dev/null 2>&1 || die "curl is required"
command -v tar >/dev/null 2>&1 || die "tar is required"
command -v mktemp >/dev/null 2>&1 || die "mktemp is required"
command -v awk >/dev/null 2>&1 || die "awk is required"

if command -v sha256sum >/dev/null 2>&1; then
  sha_tool="sha256sum"
elif command -v shasum >/dev/null 2>&1; then
  sha_tool="shasum"
else
  die "neither sha256sum nor shasum is installed; cannot verify SHA-256 checksum"
fi

tmp_dir=""
stage_bin=""

cleanup() {
  if [ -n "$stage_bin" ] && [ -e "$stage_bin" ]; then
    rm -f "$stage_bin"
  fi
  if [ -n "$tmp_dir" ] && [ -d "$tmp_dir" ]; then
    rm -rf "$tmp_dir"
  fi
}
trap cleanup EXIT INT TERM HUP

tmp_dir=$(mktemp -d "${TMPDIR:-/tmp}/looptender-install.XXXXXX")
chmod 700 "$tmp_dir"

download_file() {
  url=$1
  dest=$2
  if [ "$use_loopback_http" -eq 1 ]; then
    curl -fsSL --proto '=http' --proto-redir '=http' --connect-timeout 15 --max-time 120 -o "$dest" "$url"
  else
    curl -fsSL --proto '=https' --proto-redir '=https' --tlsv1.2 --connect-timeout 15 --max-time 120 -o "$dest" "$url"
  fi
}

checksums_path="$tmp_dir/checksums.txt"
archive_path="$tmp_dir/$archive_name"

download_file "$checksums_url" "$checksums_path" || die "failed to download $checksums_url"
download_file "$archive_url" "$archive_path" || die "failed to download $archive_url"

expected_sha=$(awk -v target="$archive_name" '
  BEGIN { count = 0; hash = "" }
  {
    sub(/\r$/, "")
    h = substr($0, 1, 64)
    sep1 = substr($0, 65, 1)
    sep2 = substr($0, 66, 1)
    name = substr($0, 67)
    if (length(h) == 64 && h ~ /^[0-9a-fA-F]+$/ && sep1 == " " && (sep2 == " " || sep2 == "*") && name == target) {
      count++
      hash = tolower(h)
    }
  }
  END {
    if (count == 1) {
      print hash
    } else if (count > 1) {
      print "DUPLICATE"
    } else {
      print "MISSING"
    }
  }
' "$checksums_path")

case "$expected_sha" in
  MISSING)
    die "checksums.txt does not contain an entry for $archive_name"
    ;;
  DUPLICATE)
    die "checksums.txt contains duplicate entries for $archive_name"
    ;;
esac

if ! printf '%s\n' "$expected_sha" | grep -Eq '^[0-9a-f]{64}$'; then
  die "invalid SHA-256 digest in checksums.txt for $archive_name"
fi

if [ "$sha_tool" = "sha256sum" ]; then
  actual_sha=$(sha256sum "$archive_path" | awk '{print tolower($1)}')
else
  actual_sha=$(shasum -a 256 "$archive_path" | awk '{print tolower($1)}')
fi

if ! printf '%s\n' "$actual_sha" | grep -Eq '^[0-9a-f]{64}$'; then
  die "failed to compute SHA-256 digest for $archive_name"
fi

if [ "$actual_sha" != "$expected_sha" ]; then
  die "SHA-256 mismatch for $archive_name (expected $expected_sha, got $actual_sha)"
fi

list_path="$tmp_dir/archive-list.txt"
verbose_path="$tmp_dir/archive-verbose.txt"

tar -tzf "$archive_path" > "$list_path" || die "failed to list archive $archive_name"
tar -tvzf "$archive_path" > "$verbose_path" || die "failed to inspect archive $archive_name"

inventory_err=$(awk -v pkg="$pkg_name" '
  FNR == NR {
    vlines[FNR] = $0
    vcount = FNR
    next
  }
  {
    lcount = FNR
    path = $0
    vline = vlines[FNR]
    if (vline == "") {
      print "archive listing line count mismatch"
      failed = 1
      exit 1
    }
    ftype = substr(vline, 1, 1)
    if (ftype != "-" && ftype != "d") {
      print "disallowed archive entry type (" ftype "): " path
      failed = 1
      exit 1
    }
    if (path == "" || substr(path, 1, 1) == "/" || index(path, "..") > 0 || substr(path, 1, 2) == "./" || index(path, "\\") > 0) {
      print "unsafe archive entry path: " path
      failed = 1
      exit 1
    }
    norm = path
    sub(/\/$/, "", norm)
    if (seen[norm]++) {
      print "duplicate archive entry: " norm
      failed = 1
      exit 1
    }
    if (norm == pkg || norm == pkg "/LICENSES") {
      if (ftype != "d") {
        print "expected directory entry: " norm
        failed = 1
        exit 1
      }
      next
    }
    if (norm == pkg "/keepgoing") {
      if (ftype != "-") {
        print "expected regular file for binary: " norm
        failed = 1
        exit 1
      }
      has_bin = 1
      next
    }
    if (norm == pkg "/LICENSE" || norm == pkg "/LICENSING.md" || norm == pkg "/THIRD_PARTY_NOTICES" || norm == pkg "/README.md" || norm == pkg "/LICENSES/Apache-2.0.txt") {
      if (ftype != "-") {
        print "expected regular file entry: " norm
        failed = 1
        exit 1
      }
      next
    }
    print "unexpected archive entry: " path
    failed = 1
    exit 1
  }
  END {
    if (failed) {
      exit 1
    }
    if (vcount == 0 || lcount == 0 || vcount != lcount) {
      print "empty or mismatched archive listing"
      exit 1
    }
    if (!has_bin) {
      print "archive is missing expected binary: " pkg "/keepgoing"
      exit 1
    }
  }
' "$verbose_path" "$list_path") || die "$inventory_err"

if [ -n "$inventory_err" ]; then
  die "$inventory_err"
fi

extract_dir="$tmp_dir/extract"
mkdir -p "$extract_dir"
chmod 700 "$extract_dir"
tar -xzf "$archive_path" -C "$extract_dir" || die "failed to extract $archive_name"

extracted_bin="$extract_dir/$pkg_name/keepgoing"
if [ -L "$extracted_bin" ] || [ ! -f "$extracted_bin" ] || [ ! -s "$extracted_bin" ]; then
  die "extracted binary is missing, empty, or not a regular file"
fi

if [ "$verify_only" -eq 1 ]; then
  printf 'verified %s (%s)\n' "$archive_name" "$expected_sha"
  exit 0
fi

mkdir -p "$install_dir"
stage_bin=$(mktemp "$install_dir/.looptender.install.XXXXXX")
cp "$extracted_bin" "$stage_bin"
chmod 0755 "$stage_bin"
mv -f "$stage_bin" "$target_bin"
stage_bin=""

printf 'installed looptender %s to %s\n' "$version" "$target_bin"
