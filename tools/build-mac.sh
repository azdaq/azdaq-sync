#!/bin/sh
# Builds the Mac program as an app: dist/艾斯达克同步.app (menu bar icon, no Dock icon).
# Must run on a Mac (the menu bar icon needs cgo). It is built for this Mac's own processor
# and is not published on the website: Apple only lets downloaded apps open without
# warnings when they are signed with a paid developer certificate and notarized.
# Usage: tools/build-mac.sh [install]   ("install" also copies it to /Applications)
set -eu
cd "$(dirname "$0")/.."
[ "$(uname -s)" = Darwin ] || { echo "this script needs a Mac"; exit 1; }
VERSION=$(sed -n 's/^[[:space:]]*appVersion[[:space:]]*=[[:space:]]*"\(.*\)"$/\1/p' cmd/azdaq-sync/config.go)
[ -n "$VERSION" ] || { echo "cannot read appVersion from cmd/azdaq-sync/config.go"; exit 1; }
APP="dist/艾斯达克同步.app"
rm -rf "$APP" dist/icon.iconset
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources" dist/icon.iconset
CGO_ENABLED=1 go build -trimpath -ldflags="-s -w" -o "$APP/Contents/MacOS/azdaq-sync" ./cmd/azdaq-sync
for s in 16 32 128 256; do
  sips -z $s $s tools/mac/icon.png --out dist/icon.iconset/icon_${s}x${s}.png >/dev/null
  d=$((s * 2))
  sips -z $d $d tools/mac/icon.png --out dist/icon.iconset/icon_${s}x${s}@2x.png >/dev/null
done
iconutil -c icns dist/icon.iconset -o "$APP/Contents/Resources/icon.icns"
rm -rf dist/icon.iconset
cat > "$APP/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>CFBundleName</key><string>艾斯达克同步</string>
  <key>CFBundleDisplayName</key><string>艾斯达克同步</string>
  <key>CFBundleIdentifier</key><string>cn.azdaq.sync</string>
  <key>CFBundleExecutable</key><string>azdaq-sync</string>
  <key>CFBundleIconFile</key><string>icon</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>$VERSION</string>
  <key>CFBundleVersion</key><string>$VERSION</string>
  <key>LSMinimumSystemVersion</key><string>11.0</string>
  <key>LSUIElement</key><true/>
  <key>NSHighResolutionCapable</key><true/>
  <key>NSHumanReadableCopyright</key><string>免费开源 · 非官方工具，与暴雪娱乐、网易无关联</string>
</dict></plist>
PLIST
codesign --force --sign - "$APP" 2>/dev/null || true   # ad-hoc: lets it run on this Mac
echo "built $APP ($VERSION)"
if [ "${1:-}" = install ]; then
  rm -rf "/Applications/艾斯达克同步.app"
  cp -R "$APP" /Applications/
  echo "installed to /Applications/艾斯达克同步.app"
fi
