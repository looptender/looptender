#!/usr/bin/env bash
set -u
tries=3
wait=${GO_MOD_DOWNLOAD_WAIT:-5}
log=$(mktemp)
trap 'rm -f "$log"' EXIT
for try in $(seq 1 "$tries"); do
  if go mod download 2>"$log"; then
    echo "go mod download succeeded on try $try of $tries"
    exit 0
  fi
  cat "$log" >&2
  if grep -v '^[[:space:]]' "$log" | grep -qE 'checksum mismatch|^SECURITY ERROR|https?://[^ ]+: (404|410)( |$)|unknown revision|invalid version'; then
    echo "go mod download failed on try $try with a checksum or not-found error; not retrying" >&2
    exit 1
  fi
  if [ "$try" -lt "$tries" ]; then
    echo "go mod download failed on try $try of $tries; trying again in $((wait * try)) s" >&2
    sleep $((wait * try))
  fi
done
echo "go mod download failed after $tries tries: the module download could not finish" >&2
exit 1
