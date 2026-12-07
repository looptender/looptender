#!/bin/sh
set -eu
out=${1:?usage: build-presence-helper.sh OUT_DIR}
package=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
mkdir -p "$out"
swift build --package-path "$package" -c release --product looptender-presence >&2
bin=$(swift build --package-path "$package" -c release --product looptender-presence --show-bin-path)/looptender-presence
rm -f "$out/looptender-presence"
cp "$bin" "$out/looptender-presence"
chmod 0755 "$out/looptender-presence"
codesign --force --sign "${PRESENCE_SIGN_IDENTITY:--}" --options runtime,kill,hard --timestamp=none "$out/looptender-presence" >&2
codesign --verify --strict "$out/looptender-presence" >&2
codesign --display --verbose=3 "$out/looptender-presence" 2>&1 | sed -n 's/^CDHash=//p'
