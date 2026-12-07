#!/bin/sh
set -eu
package=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
menu_version=$(cat "$package/VERSION")
case "$menu_version" in
  *[!0-9.]* | "" | .* | *. | *..*) echo "VERSION must be a plain version such as 0.1.0, not '$menu_version'" >&2; exit 1 ;;
esac
source_revision=unknown
source_modified=false
if source_head=$(git -C "$package" rev-parse --verify HEAD 2>/dev/null); then
  case "$source_head" in
    *[!0-9a-f]* | "") ;;
    *) case ${#source_head} in 40|64) source_revision=$source_head ;; esac ;;
  esac
  if source_status=$(git -C "$package" status --porcelain --untracked-files=normal 2>/dev/null); then
    if [ -n "$source_status" ]; then source_modified=true; fi
  else
    source_revision=unknown
  fi
fi
swift build --package-path "$package" -c release
app="$package/.build/LooptenderMenu.app"
earlier="$package/.build/KeepgoingMenu.app"
rm -rf "$app" "$earlier"
mkdir -p "$app/Contents/MacOS"
cp "$package/.build/release/KeepgoingMenu" "$app/Contents/MacOS/LooptenderMenu"
ln -s LooptenderMenu "$app/Contents/MacOS/KeepgoingMenu"
cat > "$app/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleIdentifier</key>
	<string>local.keepgoing.menu-preview</string>
	<key>CFBundleName</key>
	<string>looptender Menu</string>
	<key>CFBundleExecutable</key>
	<string>LooptenderMenu</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>CFBundleShortVersionString</key>
	<string>$menu_version</string>
	<key>LooptenderSourceRevision</key>
	<string>$source_revision</string>
	<key>LooptenderSourceModified</key>
	<$source_modified/>
	<key>CFBundleVersion</key>
	<string>0</string>
	<key>LSMinimumSystemVersion</key>
	<string>13.0</string>
	<key>LSUIElement</key>
	<true/>
</dict>
</plist>
PLIST
codesign --force --sign - "$app"
codesign --verify --deep --strict "$app"
ln -s LooptenderMenu.app "$earlier"
echo "Built $app"
echo "Open it with: $app/Contents/MacOS/LooptenderMenu --executable /path/to/looptender"
