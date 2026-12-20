#!/bin/bash
# Installs Tellulf.app on the kiosk Mac for the logged-in user, no sudo. Everything goes in
# ~/tellulf-kiosk, where File Sharing shows it: the app and its log. It runs as a LaunchAgent,
# so it starts at login and again if it crashes, but stays quit after Cmd-Q. Safe to run again.
#
#   ./install.sh [url]    the page to show; default http://tellulf.halibut-fir.ts.net:3000/
set -euo pipefail

LABEL=io.github.kvasbo.tellulf-kiosk
DIR=$HOME/tellulf-kiosk
AGENTS=$HOME/Library/LaunchAgents
DOMAIN=gui/$(id -u)
URL=${1:-http://tellulf.halibut-fir.ts.net:3000/}

if [ "$(id -u)" = 0 ]; then
	echo "install.sh: run me as yourself, not with sudo" >&2
	exit 1
fi
cd "$(dirname "$0")"

# Stop the running app first, and wait: launchd finishes that in the background.
launchctl bootout "$DOMAIN/$LABEL" 2>/dev/null || true
for _ in 1 2 3 4 5 6 7 8 9 10; do
	launchctl print "$DOMAIN/$LABEL" >/dev/null 2>&1 || break
	sleep 1
done

mkdir -p "$DIR" "$AGENTS"
rm -rf "$DIR/Tellulf.app"
cp -R Tellulf.app "$DIR/"
# Copied over the network it may be marked as downloaded, and Gatekeeper would stop it.
xattr -dr com.apple.quarantine "$DIR/Tellulf.app" 2>/dev/null || true

cat >"$AGENTS/$LABEL.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>$LABEL</string>
	<key>ProgramArguments</key>
	<array>
		<string>$DIR/Tellulf.app/Contents/MacOS/Tellulf</string>
		<string>$URL</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<!-- Again after a crash, not after Cmd-Q. -->
	<key>KeepAlive</key>
	<dict>
		<key>SuccessfulExit</key>
		<false/>
	</dict>
	<key>ThrottleInterval</key>
	<integer>5</integer>
	<key>StandardOutPath</key>
	<string>$DIR/tellulf-kiosk.log</string>
	<key>StandardErrorPath</key>
	<string>$DIR/tellulf-kiosk.log</string>
</dict>
</plist>
EOF

launchctl bootstrap "$DOMAIN" "$AGENTS/$LABEL.plist"

cat <<EOF

Tellulf shows $URL. Now:

  tail -f ~/tellulf-kiosk/tellulf-kiosk.log            to watch it
  launchctl kickstart gui/\$(id -u)/$LABEL   to start it again after Cmd-Q
EOF
