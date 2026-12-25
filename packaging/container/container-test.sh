#!/bin/sh
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
entrypoint="$script_dir/entrypoint.sh"
containerfile="$script_dir/Containerfile"

fail() {
    printf 'FAIL: %s\n' "$1" >&2
    exit 1
}

assert_contains() {
    file="$1"
    pattern="$2"
    label="$3"
    if ! grep -Fq -- "$pattern" "$file"; then
        fail "$label (missing: $pattern)"
    fi
}

assert_not_matches() {
    file="$1"
    pattern="$2"
    label="$3"
    if grep -Eiq -- "$pattern" "$file"; then
        fail "$label (matched forbidden pattern: $pattern)"
    fi
}

sh -n "$entrypoint"

tmpdir=$(mktemp -d)
trap 'rm -rf "$tmpdir"' EXIT

stub="$tmpdir/looptender-stub"
record="$tmpdir/invoked.txt"
cat >"$stub" <<'EOF'
#!/bin/sh
set -eu
{
    printf 'UMASK=%s\n' "$(umask)"
    for arg in "$@"; do
        printf 'ARG=%s\n' "$arg"
    done
} >"$STUB_RECORD"
EOF
chmod 0755 "$stub"

missing_cfg="$tmpdir/does-not-exist.yaml"
stderr_file="$tmpdir/stderr.txt"
rm -f "$record"
if LOOPTENDER_BIN="$stub" LOOPTENDER_CONFIG="$missing_cfg" STUB_RECORD="$record" sh "$entrypoint" 2>"$stderr_file"; then
    fail "missing config should exit nonzero"
fi
if [ -e "$record" ]; then
    fail "missing config must not invoke looptender"
fi
assert_contains "$stderr_file" "configuration file missing or unreadable" "missing config error message"

dir_cfg="$tmpdir/config-dir"
mkdir -p "$dir_cfg"
rm -f "$record"
if LOOPTENDER_BIN="$stub" LOOPTENDER_CONFIG="$dir_cfg" STUB_RECORD="$record" sh "$entrypoint" 2>"$stderr_file"; then
    fail "directory as config path should exit nonzero"
fi
if [ -e "$record" ]; then
    fail "directory as config path must not invoke looptender"
fi

valid_cfg="$tmpdir/looptender.yaml"
printf 'version: 1\n' >"$valid_cfg"
chmod 0600 "$valid_cfg"
rm -f "$record"
LOOPTENDER_BIN="$stub" LOOPTENDER_CONFIG="$valid_cfg" STUB_RECORD="$record" sh "$entrypoint"
if [ ! -f "$record" ]; then
    fail "valid config did not invoke looptender"
fi
expected_daemon=$(printf 'UMASK=0077\nARG=daemon\nARG=-c\nARG=%s\n' "$valid_cfg")
actual_daemon=$(cat "$record")
if [ "$actual_daemon" != "$expected_daemon" ]; then
    fail "daemon invocation mismatch: got [$actual_daemon], expected [$expected_daemon]"
fi

rm -f "$record"
LOOPTENDER_BIN="$stub" LOOPTENDER_CONFIG="$missing_cfg" STUB_RECORD="$record" sh "$entrypoint" version
expected_version=$(printf 'UMASK=0077\nARG=version\n')
actual_version=$(cat "$record")
if [ "$actual_version" != "$expected_version" ]; then
    fail "version subcommand mismatch: got [$actual_version], expected [$expected_version]"
fi

rm -f "$record"
LOOPTENDER_BIN="$stub" LOOPTENDER_CONFIG="$missing_cfg" STUB_RECORD="$record" sh "$entrypoint" doctor --offline
expected_doctor=$(printf 'UMASK=0077\nARG=doctor\nARG=--offline\n')
actual_doctor=$(cat "$record")
if [ "$actual_doctor" != "$expected_doctor" ]; then
    fail "doctor subcommand mismatch: got [$actual_doctor], expected [$expected_doctor]"
fi

assert_contains "$containerfile" '--platform=$BUILDPLATFORM golang:1.27.5-' "Containerfile builder stage Go pin"
unpinned=$(grep '^FROM ' "$containerfile" | grep -Ev '@sha256:[0-9a-f]{64}( |$)' || true)
if [ -n "$unpinned" ]; then
    fail "Containerfile base image without a digest: $unpinned"
fi
assert_contains "$containerfile" 'ARG TARGETOS' "Containerfile TARGETOS arg"
assert_contains "$containerfile" 'ARG TARGETARCH' "Containerfile TARGETARCH arg"
assert_contains "$containerfile" 'CGO_ENABLED=0' "Containerfile static build without cgo"
assert_contains "$containerfile" '-trimpath' "Containerfile trimpath build flag"
assert_contains "$containerfile" '-ldflags' "Containerfile ldflags build flag"
assert_contains "$containerfile" 'tini' "Containerfile tini installation"
assert_contains "$containerfile" 'ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/looptender-entrypoint"]' "Containerfile tini entrypoint"
assert_contains "$containerfile" 'USER 10001:10001' "Containerfile non-root user"
assert_contains "$containerfile" 'HOME=/var/lib/looptender' "Containerfile HOME env"
assert_contains "$containerfile" '/var/lib/looptender/config' "Containerfile config mount point"
assert_contains "$containerfile" '/var/lib/looptender/state' "Containerfile state mount point"
assert_contains "$containerfile" '/var/lib/looptender/work' "Containerfile work mount point"
assert_contains "$containerfile" '0700' "Containerfile private directory mode"

assert_not_matches "$containerfile" '^[[:space:]]*EXPOSE([[:space:]]|$)' "Containerfile must not expose inbound ports"
assert_not_matches "$containerfile" '\.env|\.ssh|id_rsa|ANTHROPIC_API_KEY|OPENAI_API_KEY|CODEX_API_KEY|/Users/|/home/' "Containerfile must not include secrets or personal paths"

printf 'PASS: container recipe and entrypoint offline checks\n'
