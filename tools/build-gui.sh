#!/bin/sh
# Builds the Windows program with a window and tray icon: dist/azdaq-sync.exe.
# Pure Go, so it cross-compiles from macOS or Linux. -H=windowsgui hides the console window.
set -eu
cd "$(dirname "$0")/.."
mkdir -p dist
# The exe icon and file details (description, version): a resource object the Go linker
# picks up (see tools/mkwinres). The version comes from the program's own appVersion.
VERSION=$(sed -n 's/^[[:space:]]*appVersion[[:space:]]*=[[:space:]]*"\(.*\)"$/\1/p' cmd/azdaq-sync/config.go)
[ -n "$VERSION" ] || { echo "cannot read appVersion from cmd/azdaq-sync/config.go"; exit 1; }
go run ./tools/mkwinres cmd/azdaq-sync/ui/icon.ico "$VERSION" cmd/azdaq-sync/rsrc_windows_amd64.syso
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -H=windowsgui" -o dist/azdaq-sync.exe ./cmd/azdaq-sync
ls -la dist/azdaq-sync.exe
shasum -a 256 dist/azdaq-sync.exe
