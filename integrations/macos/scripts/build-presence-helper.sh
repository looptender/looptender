#!/bin/sh
# Builds looptender-presence, the Touch ID or password helper for granting a
# local claim, signs it with the hardened runtime and prints the code
# directory hash (CDHash) that a looptender build must pin to trust it:
#
#   integrations/macos/scripts/build-presence-helper.sh OUT_DIR
#   go build -ldflags "-X main.presenceHelperCDHashes=<printed hash>" -o OUT_DIR/looptender ./cmd/looptender
#
# The helper must sit next to the looptender executable it serves. Signing
# is ad hoc ("-") unless PRESENCE_SIGN_IDENTITY names a Developer ID; the pin
# is the CDHash either way. It never installs, runs or opens anything, and
# never asks for Touch ID. See docs/presence-helper.md.
set -eu
out=${1:?usage: build-presence-helper.sh OUT_DIR}
package=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
mkdir -p "$out"
swift build --package-path "$package" -c release --product looptender-presence >&2
bin=$(swift build --package-path "$package" -c release --product looptender-presence --show-bin-path)/looptender-presence
rm -f "$out/looptender-presence"
cp "$bin" "$out/looptender-presence"
chmod 0755 "$out/looptender-presence"
# --options runtime,kill,hard: the hardened runtime refuses debugger
# attachment and injected libraries, so a same-user process cannot alter the
# running check; kill and hard end the process on any invalid page.
# looptender requires all three on the running helper.
codesign --force --sign "${PRESENCE_SIGN_IDENTITY:--}" --options runtime,kill,hard --timestamp=none "$out/looptender-presence" >&2
codesign --verify --strict "$out/looptender-presence" >&2
codesign --display --verbose=3 "$out/looptender-presence" 2>&1 | sed -n 's/^CDHash=//p'
