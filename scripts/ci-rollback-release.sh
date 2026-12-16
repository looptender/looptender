#!/bin/sh
set -eu
pin=.github/rollback-release.env
. "./$pin"
dir="$RUNNER_TEMP/rollback-archive"
archive="$dir/$ROLLBACK_RELEASE_ARCHIVE"
mkdir -p "$dir"
if [ -f "$archive" ]; then
  echo "Using the cached $ROLLBACK_RELEASE_ARCHIVE."
else
  attempt=1
  until gh release download "$ROLLBACK_RELEASE_TAG" --repo "$GITHUB_REPOSITORY" --pattern "$ROLLBACK_RELEASE_ARCHIVE" --dir "$dir" --clobber; do
    if [ "$attempt" -ge 3 ]; then
      echo "::error::Download failed: $ROLLBACK_RELEASE_ARCHIVE from release $ROLLBACK_RELEASE_TAG could not be downloaded after 3 attempts. This is not a safety result; run the job again."
      exit 1
    fi
    attempt=$((attempt + 1))
    sleep 20
  done
fi
actual=$(sha256sum "$archive" | cut -d' ' -f1)
if [ "$actual" != "$ROLLBACK_RELEASE_SHA256" ]; then
  echo "::error::Checksum mismatch: $ROLLBACK_RELEASE_ARCHIVE has SHA-256 $actual, but $pin pins $ROLLBACK_RELEASE_SHA256. Not retried."
  exit 1
fi
out="$RUNNER_TEMP/rollback-release"
rm -rf "$out"
mkdir -p "$out"
tar -xzf "$archive" -C "$out"
binary="$out/${ROLLBACK_RELEASE_ARCHIVE%.tar.gz}/keepgoing"
chmod 0555 "$binary" "$(dirname "$binary")"
echo "ROLLBACK_RELEASE_BINARY=$binary" >> "$GITHUB_ENV"
echo "ROLLBACK_RELEASE_TAG=$ROLLBACK_RELEASE_TAG" >> "$GITHUB_ENV"
