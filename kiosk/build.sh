#!/bin/bash
# Builds Tellulf.app for the kiosk (Apple silicon, macOS 14 or later) into kiosk/dist, with
# install.sh beside it. Needs the Xcode command line tools; the kiosk doesn't. Copy dist to
# the kiosk (File Sharing works) and run install.sh there.
set -euo pipefail
cd "$(dirname "$0")"

rm -rf dist
mkdir -p dist/Tellulf.app/Contents/MacOS
swiftc -O -target arm64-apple-macos14 -o dist/Tellulf.app/Contents/MacOS/Tellulf Tellulf.swift
cp Info.plist dist/Tellulf.app/Contents/
codesign --force --sign - dist/Tellulf.app
cp install.sh dist/
echo "Built kiosk/dist/Tellulf.app"
