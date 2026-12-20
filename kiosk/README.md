# Tellulf kiosk

A small macOS app that shows Tellulf full screen on the kiosk Mac, in place of Chrome. It is one
borderless window over the whole screen with the page in a WKWebView (Safari's engine), with
the menu bar, the Dock and the cursor hidden and the display kept on.

The page reloads itself when the server restarts (`client.js`). The app covers what the page
can't: a first load that fails (it tries again every 30 seconds, as `reloadWhenUp` does) and a
web process that dies (it loads the page again). It logs loads and failures.

## Build

On a Mac with the Xcode command line tools:

```bash
kiosk/build.sh
```

This makes `kiosk/dist` with `Tellulf.app` (Apple silicon, macOS 14 or later) and `install.sh`.

## Install

Copy `kiosk/dist` to the kiosk (File Sharing works), then run there, as the kiosk user:

```bash
./install.sh
```

or `./install.sh http://…/` for another address than the app's default (`defaultURL` in
`Tellulf.swift`). Everything goes in `~/tellulf-kiosk`: the app, `tellulf-kiosk.log`, and `url.txt`
with the address if you gave one. The app reads `url.txt` beside itself at every start, from Finder
too; edit it (over File Sharing works) and restart the app to show another page. Without the
file, or with no address in it, it shows `defaultURL`. It runs as the LaunchAgent `io.github.kvasbo.tellulf-kiosk`, so it
starts at login and again if it crashes. Cmd-Q quits it, and it stays quit until the next login
or `launchctl kickstart gui/$(id -u)/io.github.kvasbo.tellulf-kiosk`. Running `install.sh`
again replaces the app and restarts it.

Remove Chrome from the kiosk user's Login Items, or both will start.

The first start may ask for access to the local network; allow it. A new build has a new
signature, so macOS may ask again after an update.

## Remove it

```bash
launchctl bootout gui/$(id -u)/io.github.kvasbo.tellulf-kiosk; rm ~/Library/LaunchAgents/io.github.kvasbo.tellulf-kiosk.plist; rm -rf ~/tellulf-kiosk
```
