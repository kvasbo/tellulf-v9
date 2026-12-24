// Tellulf's kiosk app: one borderless window over the whole screen, with the page in a
// WKWebView (Safari's engine). Menu bar, Dock and cursor are hidden, and the display stays
// on. The page reloads itself when the server restarts (client.js); this app only covers
// what the page can't: a first load that fails, and a web process that dies.
//
// The address is in the file `url.txt` beside Tellulf.app (~/tellulf-kiosk/url.txt when installed),
// so the app shows the same page from Finder and from launchd. Without the file it shows
// defaultURL, as it does when the file holds no address. A changed address takes effect at
// the next start.
//
// Build with build.sh, install with install.sh. Cmd-Q quits.

import AppKit
import WebKit

let defaultURL = "http://tellulf.halibut-fir.ts.net:3000/"

// As client.js's reloadWhenUp: how long to wait before trying the server again.
let retryDelay: TimeInterval = 30

func log(_ message: String) {
	let line = "\(ISO8601DateFormatter().string(from: Date())) \(message)\n"
	FileHandle.standardError.write(Data(line.utf8))
}

final class Kiosk: NSObject, NSApplicationDelegate, WKNavigationDelegate {
	let url: URL
	var window: NSWindow!
	var webView: WKWebView!
	var activity: NSObjectProtocol?
	var retry: Timer?

	init(url: URL) {
		self.url = url
	}

	func applicationDidFinishLaunching(_ notification: Notification) {
		// Keeps the display from sleeping, and macOS from napping the app.
		activity = ProcessInfo.processInfo.beginActivity(
			options: [.idleDisplaySleepDisabled, .userInitiated], reason: "Tellulf kiosk")

		let menu = NSMenu()
		let appItem = NSMenuItem()
		appItem.submenu = NSMenu()
		appItem.submenu!.addItem(withTitle: "Quit Tellulf", action: #selector(NSApplication.terminate(_:)), keyEquivalent: "q")
		menu.addItem(appItem)
		NSApp.mainMenu = menu

		webView = WKWebView(frame: .zero, configuration: WKWebViewConfiguration())
		webView.navigationDelegate = self
		// Black, not white, until the page has drawn.
		webView.setValue(false, forKey: "drawsBackground")

		window = NSWindow(contentRect: screenFrame(), styleMask: [.borderless], backing: .buffered, defer: false)
		window.backgroundColor = .black
		window.contentView = webView
		window.makeKeyAndOrderFront(nil)

		NSApp.activate()
		NSApp.presentationOptions = [.hideDock, .hideMenuBar]
		NSCursor.hide()

		NotificationCenter.default.addObserver(
			forName: NSApplication.didChangeScreenParametersNotification, object: nil, queue: .main
		) { [weak self] _ in
			guard let self else { return }
			self.window.setFrame(self.screenFrame(), display: true)
		}

		load()
	}

	// The screen with the menu bar: the kiosk has only one.
	func screenFrame() -> NSRect {
		NSScreen.screens.first?.frame ?? NSRect(x: 0, y: 0, width: 1920, height: 1080)
	}

	func load() {
		retry?.invalidate()
		webView.load(URLRequest(url: url))
	}

	func retryLater(_ why: String) {
		log("\(why) (loading \(url) again in \(Int(retryDelay)) s)")
		retry?.invalidate()
		retry = Timer.scheduledTimer(withTimeInterval: retryDelay, repeats: false) { [weak self] _ in
			self?.load()
		}
	}

	func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
		retry?.invalidate()
		log("loaded \(webView.url?.absoluteString ?? "")")
	}

	// The server was away. A page that loaded handles this itself; until then it's up to us.
	func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
		failed(error)
	}

	func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) {
		failed(error)
	}

	func failed(_ error: Error) {
		// A navigation replaced by another one, such as a mode change during a load.
		if (error as NSError).code == NSURLErrorCancelled { return }
		retryLater("load failed: \(error.localizedDescription)")
	}

	// HTTP errors (such as a proxy's 502 while the server restarts) finish like normal pages,
	// with no client.js to recover.
	func webView(
		_ webView: WKWebView,
		decidePolicyFor navigationResponse: WKNavigationResponse,
		decisionHandler: @escaping (WKNavigationResponsePolicy) -> Void
	) {
		if navigationResponse.isForMainFrame,
			let http = navigationResponse.response as? HTTPURLResponse,
			http.statusCode >= 400
		{
			decisionHandler(.cancel)
			retryLater("HTTP \(http.statusCode)")
			return
		}
		decisionHandler(.allow)
	}

	func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
		log("web process ended; loading \(url)")
		load()
	}
}

let urlFile = Bundle.main.bundleURL.deletingLastPathComponent().appendingPathComponent("url.txt")
let written = (try? String(contentsOf: urlFile, encoding: .utf8))?
	.trimmingCharacters(in: .whitespacesAndNewlines)
var url = URL(string: defaultURL)!
if let written, let given = URL(string: written), given.scheme != nil {
	url = given
} else {
	log("no address in \(urlFile.path); showing \(defaultURL)")
}

let app = NSApplication.shared
let kiosk = Kiosk(url: url)
app.delegate = kiosk
app.setActivationPolicy(.regular)
app.run()
