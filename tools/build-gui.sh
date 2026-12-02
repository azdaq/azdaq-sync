#!/bin/sh
# Builds the Windows program with a window and tray icon: dist/azdaq-sync.exe.
# Pure Go, so it cross-compiles from macOS or Linux. -H=windowsgui hides the console window.
set -eu
cd "$(dirname "$0")/.."
mkdir -p dist
# The exe icon: a resource object the Go linker picks up (see tools/mkwinres).
go run ./tools/mkwinres cmd/azdaq-sync/ui/icon.ico cmd/azdaq-sync/rsrc_windows_amd64.syso
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -H=windowsgui" -o dist/azdaq-sync.exe ./cmd/azdaq-sync
ls -la dist/azdaq-sync.exe
shasum -a 256 dist/azdaq-sync.exe
