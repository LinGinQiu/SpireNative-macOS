#!/bin/bash
set -euo pipefail

if [[ $# -ne 3 ]]; then
    echo 'Usage: bash build_app.sh NATIVE_RUNTIME OFFICIAL_MOD_ZIP OUTPUT.app' >&2
    exit 2
fi
src="$(cd -- "$(dirname -- "$0")" && pwd)"
runtime="$(cd -- "$1" && pwd)"
mod_zip="$(cd -- "$(dirname -- "$2")" && pwd)/$(basename -- "$2")"
parent="$(cd -- "$(dirname -- "$3")" && pwd)"
destination="$parent/$(basename -- "$3")"
if [[ "$destination" != *.app || -e "$destination" || -L "$destination" ]]; then
    echo "Choose a new .app path: $destination" >&2
    exit 2
fi
stage="$(mktemp -d "$parent/.spirenative-app.XXXXXX")"
trap 'rm -rf -- "$stage"' EXIT
app="$stage/SpireNative.app"
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"

cp "$src/Info.plist" "$app/Contents/"
cp "$src/README.txt" "$app/Contents/Resources/Launcher-README.txt"
cp "$src/../LICENSE" "$app/Contents/Resources/LICENSE-SpireNative.txt"
cp "$src/../THIRD_PARTY_NOTICES.md" "$app/Contents/Resources/"
ditto "$runtime" "$app/Contents/Resources/Runtime"
/usr/bin/python3 -B "$src/unpack_mod.py" "$mod_zip" "$app/Contents/Resources/Mod"
xcrun swiftc -O -target arm64-apple-macosx13.3 -module-cache-path "$stage/module-cache" \
    "$src/Deployment.swift" "$src/Backend.swift" "$src/Launcher.swift" -o "$app/Contents/MacOS/SpireNative"
plutil -lint "$app/Contents/Info.plist"
codesign --force --sign - --timestamp=none "$app"
codesign --verify --deep --strict "$app"

if [[ -e "$destination" || -L "$destination" ]]; then
    echo "Output path became occupied: $destination" >&2
    exit 2
fi
mv "$app" "$destination"
printf 'Built %s\n' "$destination"
