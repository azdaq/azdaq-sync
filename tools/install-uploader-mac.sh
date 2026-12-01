#!/bin/sh
# Installs azdaq-import as a macOS background service that starts at login and uploads
# auction scans to AZDAQ whenever the game saves (/reload or logout).
#
#   AZDAQ_UPLOAD_TOKEN=<token> ./tools/install-uploader-mac.sh        install or update
#   ./tools/install-uploader-mac.sh uninstall                          remove
#
# Logs: ~/Library/Logs/azdaq-import.log
set -eu

LABEL=cn.azdaq.import
BIN="$HOME/.local/bin/azdaq-import"
PLIST="$HOME/Library/LaunchAgents/$LABEL.plist"
LOG="$HOME/Library/Logs/azdaq-import.log"
DOMAIN="gui/$(id -u)"

if [ "${1:-}" = "uninstall" ]; then
  launchctl bootout "$DOMAIN/$LABEL" 2>/dev/null || true
  rm -f "$PLIST" "$BIN"
  echo "removed (log kept at $LOG)"
  exit 0
fi

: "${AZDAQ_UPLOAD_TOKEN:?set AZDAQ_UPLOAD_TOKEN first}"
SERVER="${AZDAQ_SERVER:-https://dev.azdaq.cn}"
case "$AZDAQ_UPLOAD_TOKEN" in *[!0-9a-fA-F]*) echo "the token should be hex characters only"; exit 1;; esac

cd "$(dirname "$0")/.."
mkdir -p "$(dirname "$BIN")" "$(dirname "$PLIST")" "$(dirname "$LOG")"
go build -trimpath -o "$BIN" ./cmd/azdaq-import

# The plist holds the token, so only this user may read it.
umask 077
cat > "$PLIST" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>$LABEL</string>
  <key>ProgramArguments</key>
  <array>
    <string>$BIN</string>
    <string>-watch</string>
    <string>-server</string><string>$SERVER</string>
  </array>
  <key>EnvironmentVariables</key>
  <dict><key>AZDAQ_UPLOAD_TOKEN</key><string>$AZDAQ_UPLOAD_TOKEN</string></dict>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>
  <key>ThrottleInterval</key><integer>60</integer>
  <key>ProcessType</key><string>Background</string>
  <key>StandardOutPath</key><string>$LOG</string>
  <key>StandardErrorPath</key><string>$LOG</string>
</dict>
</plist>
EOF

launchctl bootout "$DOMAIN/$LABEL" 2>/dev/null || true
# bootout returns before the old job is gone; bootstrap then fails with "5: Input/output error".
i=0
while launchctl print "$DOMAIN/$LABEL" >/dev/null 2>&1 && [ $i -lt 20 ]; do sleep 0.5; i=$((i+1)); done
launchctl bootstrap "$DOMAIN" "$PLIST"
echo "installed: uploads to $SERVER after every game save"
echo "log: tail -f $LOG"
