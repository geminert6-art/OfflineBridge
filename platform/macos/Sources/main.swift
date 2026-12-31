import AppKit
import WebKit
import Darwin

// Static diagnostics only. No URLs, tokens, file paths, or user content.
private func writeSmokeTrace(_ message: String) {
    let bytes = Array(("Mac smoke: " + message + "\n").utf8)
    bytes.withUnsafeBytes { buffer in
        _ = Darwin.write(STDOUT_FILENO, buffer.baseAddress, buffer.count)
    }
}

final class Desktop: NSObject, NSApplicationDelegate, NSWindowDelegate, WKNavigationDelegate, WKUIDelegate {
    private var window: NSWindow!
    private var web: WKWebView?
    private var host: NSView!
    private var cover: NSView!
    private var picker: NSOpenPanel?
    private var headline: NSTextField!
    private var detail: NSTextField!
    private var retry: NSButton!
    private var starting: EngineProcess?
    private var owner: EngineProcess?
    private var origin: LocalOrigin?
    private var launchURL: URL?
    private var shuttingDown = false
    private let smoke = CommandLine.arguments.dropFirst() == ["--smoke"]
    private var testRoot: URL?
    private var smokeStatus: Int32 = 1
    // Only the synthetic native smoke retains retired test objects to assert
    // replacement, navigation revocation, and owner lifetime across retries.
    private enum SmokeStage { case initial, reattaching, restarting }
    private var smokeStage = SmokeStage.initial
    private var smokeOldView: WKWebView?
    private var smokeOldOwner: EngineProcess?
    private var smokeProcesses: [EngineProcess] = []
    private var smokeProbedView: WKWebView?

    private func trace(_ phase: String) { if smoke { writeSmokeTrace(phase) } }

    func applicationDidFinishLaunching(_ note: Notification) {
        trace("launch delegate entered")
        makeMenus()
        trace("building native window")
        window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 1056, height: 735),
                          styleMask: [.titled, .closable, .miniaturizable, .resizable], backing: .buffered, defer: false)
        window.title = "OfflineBridge"; window.subtitle = "Local transfer desk"
        window.minSize = NSSize(width: 550, height: 450)
        window.delegate = self; window.isReleasedWhenClosed = false
        host = NSView(frame: .zero)
        window.contentView = host
        trace("building native loading cover")
        makeCover()
        trace("showing native window")
        window.center(); if !smoke { window.setFrameAutosaveName("OfflineBridge.Mac.TransferDesk") }
        window.makeKeyAndOrderFront(nil); NSApp.activate(ignoringOtherApps: true)
        trace("native window shown")
        if smoke {
            do {
                let tmp = FileManager.default.temporaryDirectory.resolvingSymlinksInPath()
                    .appendingPathComponent("OfflineBridge-Mac-UI-test-" + UUID().uuidString, isDirectory: true)
                try FileManager.default.createDirectory(at: tmp, withIntermediateDirectories: false,
                                                        attributes: [.posixPermissions: 0o700])
                testRoot = tmp
            } catch { finishSmoke(false); return }
            DispatchQueue.main.asyncAfter(deadline: .now() + 90) { [weak self] in
                self?.finishSmoke(false)
            }
        }
        openDesk()
    }

    private func makeMenus() {
        let bar = NSMenu(); NSApp.mainMenu = bar
        func submenu(_ title: String) -> NSMenu {
            let item = NSMenuItem(); bar.addItem(item)
            let menu = NSMenu(title: title); item.submenu = menu; return menu
        }
        let app = submenu("OfflineBridge")
        app.addItem(withTitle: "About OfflineBridge", action: #selector(NSApplication.orderFrontStandardAboutPanel(_:)), keyEquivalent: "")
        app.addItem(.separator()); app.addItem(withTitle: "Hide OfflineBridge", action: #selector(NSApplication.hide(_:)), keyEquivalent: "h")
        app.addItem(withTitle: "Quit OfflineBridge", action: #selector(NSApplication.terminate(_:)), keyEquivalent: "q")
        let edit = submenu("Edit")
        for (title, action, key) in [("Undo","undo:","z"), ("Redo","redo:","Z"), ("Cut","cut:","x"), ("Copy","copy:","c"), ("Paste","paste:","v"), ("Select All","selectAll:","a")] {
            edit.addItem(withTitle: title, action: NSSelectorFromString(action), keyEquivalent: key)
        }
        let view = submenu("View")
        for (title, action, key) in [("Actual Size", #selector(resetZoom), "0"), ("Zoom In", #selector(zoomIn), "+"), ("Zoom Out", #selector(zoomOut), "-")] {
            view.addItem(withTitle: title, action: action, keyEquivalent: key).target = self
        }
        let win = submenu("Window"); NSApp.windowsMenu = win
        win.addItem(withTitle: "Minimize", action: #selector(NSWindow.performMiniaturize(_:)), keyEquivalent: "m")
        win.addItem(withTitle: "Show Transfer Desk", action: #selector(showWindow), keyEquivalent: "1").target = self
        let help = submenu("Help"); NSApp.helpMenu = help
        help.addItem(withTitle: "OfflineBridge Guide", action: #selector(showHelp), keyEquivalent: "?").target = self
    }
    @objc private func showHelp() {
        let alert = NSAlert(); alert.messageText = "Your local transfer desk"
        alert.informativeText = "Put both devices on the same local network. Open Pair, exchange an invitation, then compare the full fingerprint and approve on both devices.\n\nUse Send to choose files. Incoming transfers need approval. Your initial Inbox is in Downloads; Preferences can open it in Finder or choose another folder. Closing this window leaves transfers running. Quit stops this app’s engine."
        alert.beginSheetModal(for: window)
    }
    @objc private func resetZoom() { web?.pageZoom = 1 }
    @objc private func zoomIn() { if let web { web.pageZoom = min(2.0, web.pageZoom + 0.1) } }
    @objc private func zoomOut() { if let web { web.pageZoom = max(0.6, web.pageZoom - 0.1) } }
    @objc private func showWindow() { window.deminiaturize(nil); window.makeKeyAndOrderFront(nil); NSApp.activate(ignoringOtherApps: true) }
    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows: Bool) -> Bool { showWindow(); return false }
    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { false }

    private func makeCover() {
        cover = NSVisualEffectView(frame: .zero); cover.translatesAutoresizingMaskIntoConstraints = false
        host.addSubview(cover)
        // Decode our bundled icon directly. NSApp.applicationIconImage can
        // synchronously ask IconServices for an icon even during app launch.
        let bundledIcon = Bundle.main.url(forResource: "OfflineBridge", withExtension: "icns")
            .flatMap { NSImage(contentsOf: $0) }
        let icon = NSImageView(image: bundledIcon ?? NSImage(size: NSSize(width: 66, height: 66)))
        icon.translatesAutoresizingMaskIntoConstraints = false
        icon.widthAnchor.constraint(equalToConstant: 72).isActive = true
        icon.heightAnchor.constraint(equalToConstant: 72).isActive = true
        headline = NSTextField(labelWithString: ""); headline.font = .systemFont(ofSize: 24, weight: .semibold)
        detail = NSTextField(wrappingLabelWithString: ""); detail.alignment = .center; detail.textColor = .secondaryLabelColor
        detail.preferredMaxLayoutWidth = 380
        retry = NSButton(title: "Try Again", target: self, action: #selector(openDesk)); retry.bezelStyle = .rounded
        let stack = NSStackView(views: [icon, headline, detail, retry]); stack.orientation = .vertical
        stack.spacing = 12; stack.alignment = .centerX; stack.translatesAutoresizingMaskIntoConstraints = false
        cover.addSubview(stack)
        NSLayoutConstraint.activate([cover.leadingAnchor.constraint(equalTo: host.leadingAnchor),cover.trailingAnchor.constraint(equalTo: host.trailingAnchor),cover.topAnchor.constraint(equalTo: host.topAnchor),cover.bottomAnchor.constraint(equalTo: host.bottomAnchor),stack.centerXAnchor.constraint(equalTo: cover.centerXAnchor),stack.centerYAnchor.constraint(equalTo: cover.centerYAnchor),stack.widthAnchor.constraint(lessThanOrEqualTo: cover.widthAnchor,constant:-64)])
    }
    private func createView() -> WKWebView {
        let configuration = WKWebViewConfiguration()
        configuration.websiteDataStore = .nonPersistent()
        configuration.preferences.javaScriptCanOpenWindowsAutomatically = false
        let view = WKWebView(frame: .zero, configuration: configuration)
        view.translatesAutoresizingMaskIntoConstraints = false
        view.navigationDelegate = self; view.uiDelegate = self
        view.allowsBackForwardNavigationGestures = false
        // The service serves only embedded assets. No native JS bridge or
        // broad file:// read access is exposed to the network-facing engine.
        host.addSubview(view, positioned: .below, relativeTo: cover)
        NSLayoutConstraint.activate([
            view.leadingAnchor.constraint(equalTo: host.leadingAnchor),
            view.trailingAnchor.constraint(equalTo: host.trailingAnchor),
            view.topAnchor.constraint(equalTo: host.topAnchor),
            view.bottomAnchor.constraint(equalTo: host.bottomAnchor)
        ])
        return view
    }

    private func retireDesk() {
        // Invalidate first, so even callbacks already in flight cannot use the
        // old origin or complete a native file picker after a disconnect.
        origin = nil
        launchURL = nil
        let old = web; web = nil
        smokeProbedView = nil
        if let p = picker { picker = nil; p.cancel(nil) }
        if let old {
            old.navigationDelegate = nil; old.uiDelegate = nil
            old.stopLoading()
            // stopLoading alone does not end the active document's JS timers.
            // Replace it with an inert local page before releasing the view.
            old.loadHTMLString("", baseURL: nil)
            old.removeFromSuperview()
        }
    }

    private func activeDesk(_ view: WKWebView) -> Bool {
        guard web === view, origin != nil, owner?.task.isRunning == true, !shuttingDown else { return false }
        return true
    }

    private func status(_ title: String, _ body: String, canRetry: Bool) {
        if canRetry { retireDesk() }
        cover.isHidden = false; headline.stringValue = title; detail.stringValue = body; retry.isHidden = !canRetry
        if canRetry, smoke { trace("local session unavailable"); finishSmoke(false) }
    }
    @objc private func openDesk() {
        guard starting == nil, !shuttingDown else { return }
        retireDesk()
        status("Opening your desk", "Starting a private connection to the service on this Mac…", canRetry: false)
        trace("starting bundled helper handshake")
        do {
            let child = try EngineProcess(testRoot: testRoot)
            starting = child
            child.task.terminationHandler = { [weak self, weak child] process in
                DispatchQueue.main.async {
                    guard let self, let child, self.owner === child else { return }
                    self.owner = nil
                    self.trace("owned helper exited")
                    self.retireDesk()
                    guard !self.shuttingDown else { return }
                    if self.smoke, self.smokeStage == .restarting {
                        guard self.retiredSmokeSession() else { self.finishSmoke(false); return }
                        self.openDesk()
                    } else if process.terminationStatus == 0 && !self.smoke && self.starting == nil {
                        // A normal helper shutdown, including the desk's Quit.
                        self.shuttingDown = true; NSApp.terminate(nil)
                    } else {
                        self.status("The local service stopped", "Your files stay on this Mac. Reopen the desk to reconnect.", canRetry: true)
                    }
                }
            }
            try child.task.run()
            if smoke { smokeProcesses.append(child) }
            trace("bundled helper launched")
            DispatchQueue.global(qos: .userInitiated).async { [weak self] in
                let result = Result { try child.readReady() }
                DispatchQueue.main.async { self?.received(result, from: child) }
            }
            DispatchQueue.main.asyncAfter(deadline: .now()+45) { [weak self, weak child] in
                guard let self, let child, self.starting === child else { return }
                self.starting = nil; child.releaseLease()
                if child.task.isRunning { child.task.terminate() } // only the child we actually spawned
                self.status("The service hasn’t started", "Check that your login keychain is unlocked and that OfflineBridge can use its private Application Support folder. Try again when ready.", canRetry: true)
            }
        } catch {
            starting?.releaseLease(); starting = nil
            status("Couldn’t start OfflineBridge", "Use the complete macOS application bundle, not the executable on its own.", canRetry: true)
        }
    }
    private func received(_ result: Result<Ready,Error>, from child: EngineProcess) {
        guard starting === child, !shuttingDown else { child.releaseLease(); return }; starting = nil
        guard case .success(let ready) = result, ready.pid > 0,
              ready.reopened || (ready.pid == child.task.processIdentifier && child.task.isRunning),
              let (newOrigin, bootstrap) = LocalOrigin.bootstrap(ready.url) else {
            child.releaseLease()
            status("Couldn’t open your desk", "Check your login keychain and allow access to Downloads if macOS asks. OfflineBridge does not replace an unreadable identity or move existing files.", canRetry: true); return
        }
        if ready.reopened {
            child.releaseLease()
            // A saved receipt authenticates the current service, but cannot
            // supervise its lifetime. Only accept the owner this GUI can watch.
            guard let owner, owner.task.isRunning, owner.task.processIdentifier == ready.pid else {
                status("OfflineBridge is already running", "Close its separate command-line process normally, then try again. This window will not stop another owner.", canRetry: true)
                return
            }
        } else { owner = child }
        origin = newOrigin; launchURL = bootstrap
        trace(ready.reopened ? "verified existing owner" : "verified new owner")
        let view = createView(); web = view
        trace("fresh WebKit view created")
        view.load(URLRequest(url: bootstrap, cachePolicy: .reloadIgnoringLocalCacheData))
    }

    func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction, decisionHandler: @escaping @MainActor @Sendable (WKNavigationActionPolicy) -> Void) {
        guard activeDesk(webView), action.targetFrame?.isMainFrame == true, action.request.httpMethod == "GET",
              origin?.allowsDocument(action.request.url, launch: launchURL) == true else {decisionHandler(.cancel);return}
        decisionHandler(.allow)
    }
    func webView(_ webView: WKWebView, decidePolicyFor response: WKNavigationResponse, decisionHandler: @escaping @MainActor @Sendable (WKNavigationResponsePolicy) -> Void) {
        guard activeDesk(webView) else { decisionHandler(.cancel); return }
        let http = response.response as? HTTPURLResponse
        let allowed = response.isForMainFrame && origin?.allowsDocument(response.response.url,launch:launchURL) == true && http?.statusCode == 200 && response.response.mimeType == "text/html"
        decisionHandler(allowed ? .allow : .cancel)
        if !allowed { status("Local desk unavailable", "Retry to request a fresh one-time session from this Mac.", canRetry: true) }
    }
    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
        guard activeDesk(webView), origin?.allowsDocument(webView.url,launch:launchURL) == true else { return }
        launchURL = nil; cover.isHidden = true; window.makeFirstResponder(webView)
        if smoke && smokeProbedView !== webView {
            smokeProbedView = webView
            let stage = smokeStage
            trace("checking authenticated WebKit document")
            // WebKit's Swift concurrency overload uses contentWorld:, while
            // its Result completion overload uses a second in: label.
            let probe = "const r = await fetch('/api/state'); const s = await r.json(); return r.ok && document.title.includes('OfflineBridge') && !!s.self && s.capabilities.platform === 'darwin' && !!document.querySelector('#file-input');"
            webView.callAsyncJavaScript(probe, arguments: [:], in: nil, in: .page, completionHandler: { [weak self, weak webView] result in
                guard let self, let webView, self.activeDesk(webView) else { return }
                let pass: Bool
                switch result {
                case .success(let value): pass = (value as? Bool) == true
                case .failure: pass = false
                }
                // Never stop/replace the web document or terminate the app
                // while WebKit is still unwinding its JS completion callback.
                DispatchQueue.main.async { [weak self, weak webView] in
                    guard let self, let webView, self.activeDesk(webView), self.smokeStage == stage else { return }
                    self.checkedSmokeDesk(webView, pass: pass)
                }
            })
        }
    }
    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) { if activeDesk(webView) { didFail(error) } }
    func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) { if activeDesk(webView) { didFail(error) } }
    private func didFail(_ error: Error) {
        guard (error as NSError).code != NSURLErrorCancelled else { return }
        status("Connection interrupted", "The transfer desk is hosted on your Mac. Try again to reconnect.", canRetry: true)
    }
    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
        guard activeDesk(webView) else { return }
        if smoke, smokeStage == .reattaching {
            retireDesk()
            guard retiredSmokeSession(), owner?.task.isRunning == true else { finishSmoke(false); return }
            openDesk()
            return
        }
        status("The window needs to reload", "The transfer service is separate from this window. Reconnect to review current transfers.", canRetry: true)
    }
    func webView(_ webView: WKWebView, runOpenPanelWith parameters: WKOpenPanelParameters, initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping @MainActor @Sendable ([URL]?) -> Void) {
        guard activeDesk(webView), picker == nil, frame.isMainFrame, let origin, frame.securityOrigin.protocol == "http",
              frame.securityOrigin.host == "127.0.0.1", frame.securityOrigin.port == origin.port,
              origin.allowsDocument(webView.url, launch: launchURL) else { completionHandler(nil); return }
        let panel = NSOpenPanel(); panel.canChooseFiles = !parameters.allowsDirectories; panel.canChooseDirectories = parameters.allowsDirectories
        panel.allowsMultipleSelection = parameters.allowsMultipleSelection; panel.resolvesAliases = false
        picker = panel
        panel.prompt = "Choose"
        panel.beginSheetModal(for: window) { [weak self, weak webView] reply in
            guard let self, let webView, self.picker === panel, self.activeDesk(webView) else {
                completionHandler(nil); return
            }
            self.picker = nil
            completionHandler(reply == .OK ? panel.urls : nil)
        }
    }

    // Mac QR pairing uses the existing invitation / image import flows.
    // Never permit the local web document to activate the camera or microphone.
    func webView(_ webView: WKWebView, requestMediaCapturePermissionFor origin: WKSecurityOrigin, initiatedByFrame frame: WKFrameInfo, type: WKMediaCaptureType, decisionHandler: @escaping @MainActor @Sendable (WKPermissionDecision) -> Void) {
        decisionHandler(.deny)
    }

    private func retiredSmokeSession() -> Bool {
        guard let old = smokeOldView else { return false }
        return web == nil && origin == nil && launchURL == nil && old.navigationDelegate == nil &&
            old.uiDelegate == nil && old.superview == nil && !activeDesk(old)
    }

    private func checkedSmokeDesk(_ view: WKWebView, pass: Bool) {
        guard pass, let owner else { finishSmoke(false); return }
        switch smokeStage {
        case .initial:
            trace("initial authenticated document PASS")
            smokeOldView = view; smokeOldOwner = owner; smokeStage = .reattaching
            // Exercise the actual native recovery callback deterministically;
            // no private WebKit crash API is needed.
            webViewWebContentProcessDidTerminate(view)
        case .reattaching:
            guard let old = smokeOldView, smokeOldOwner === owner, old !== view,
                  old.configuration.websiteDataStore !== view.configuration.websiteDataStore,
                  old.navigationDelegate == nil, old.uiDelegate == nil, !activeDesk(old) else {
                finishSmoke(false); return
            }
            trace("reattach with live owner and fresh store PASS")
            smokeOldView = view; smokeStage = .restarting
            owner.task.terminate() // Only this smoke's own isolated child.
        case .restarting:
            guard let old = smokeOldView, smokeOldOwner !== owner, old !== view,
                  old.configuration.websiteDataStore !== view.configuration.websiteDataStore,
                  old.navigationDelegate == nil, old.uiDelegate == nil, !activeDesk(old) else {
                finishSmoke(false); return
            }
            trace("restart with new owner and fresh store PASS")
            smokeOldView = nil; smokeOldOwner = nil
            finishSmoke(true)
        }
    }
    private func finishSmoke(_ pass: Bool) {
        guard !shuttingDown else { return }
        shuttingDown = true
        // Invalidate via shuttingDown immediately; release the web document
        // and process leases on a fresh main-loop turn, even after a failed
        // WebKit navigation delegate callback.
        DispatchQueue.main.async { [self] in
            trace("retiring test session and releasing helper leases")
            retireDesk()
            starting?.releaseLease(); owner?.releaseLease()
            let children = smokeProcesses
            for child in children { child.releaseLease() }
            let deadline = DispatchTime.now() + 8
            // Do not call Process.waitUntilExit on the AppKit main thread.
            awaitSmokeCleanup(children, pass: pass, deadline: deadline)
        }
    }

    private func awaitSmokeCleanup(_ children: [EngineProcess], pass: Bool, deadline: DispatchTime) {
        if children.allSatisfy({ !$0.task.isRunning }) {
            var clean = true
            if let root = testRoot {
                do { try FileManager.default.removeItem(at: root) }
                catch { clean = false }
                testRoot = nil
            }
            smokeStatus = pass && clean ? 0 : 1
            trace("fixture helper leases released")
        } else if DispatchTime.now() < deadline {
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.05) { [self] in
                awaitSmokeCleanup(children, pass: pass, deadline: deadline)
            }
            return
        } else {
            // Fail rather than certify a fixture that did not shut down.
            // Terminate only the fixture processes we actually own.
            for child in children where child.task.isRunning { child.task.terminate() }
            smokeStatus = 1
            trace("fixture helper cleanup exceeded deadline")
        }
        writeSmokeTrace(smokeStatus == 0
            ? "WKWebView local desk, fresh-session reattach and owner restart: PASS"
            : "WKWebView local desk: FAIL")
        NSApp.terminate(nil)
    }
    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        if smoke && !shuttingDown {
            finishSmoke(false); return .terminateCancel
        }
        if !shuttingDown && owner != nil {
            let alert = NSAlert(); alert.messageText = "Quit OfflineBridge?"; alert.informativeText = "Active transfers and folder checks on this Mac will stop. To leave them running, close only the window."; alert.addButton(withTitle: "Keep Running"); alert.addButton(withTitle: "Quit")
            if alert.runModal() != .alertSecondButtonReturn { return .terminateCancel }
        }
        shuttingDown = true; retireDesk(); starting?.releaseLease(); owner?.releaseLease(); return .terminateNow
    }
    func applicationWillTerminate(_ notification: Notification) {
        starting?.releaseLease(); owner?.releaseLease()
        if smoke { exit(smokeStatus) }
    }
}

if CommandLine.arguments.dropFirst() == ["--self-test"] {
    let t = String(repeating:"a",count:32), good = "http://127.0.0.1:43877/?open="+t
    let bad = [good+"&extra=1", good+"#external", good.replacingOccurrences(of:"127.0.0.1",with:"localhost"),good.replacingOccurrences(of:"43877",with:"043877"),good.replacingOccurrences(of:"http:",with:"file:"),good.replacingOccurrences(of:"127.0.0.1",with:"u@127.0.0.1")]
    guard let (origin, launch) = LocalOrigin.bootstrap(good), bad.allSatisfy({ LocalOrigin.bootstrap($0) == nil }), origin.allowsDocument(launch,launch:launch), !origin.allowsDocument(launch,launch:nil), origin.allowsDocument(URL(string:origin.base+"/#desk"),launch:nil), !origin.allowsDocument(URL(string:origin.base+"/api/state"),launch:nil) else { exit(1) }
    print("Mac local session validation: PASS"); exit(0)
}
let nativeSmoke = CommandLine.arguments.dropFirst() == ["--smoke"]
if nativeSmoke {
    writeSmokeTrace("process entered; independent startup watchdog armed")
    // Monotonic and independent of the AppKit main run loop. If a system GUI
    // or WebKit call deadlocks, do not convert it into a passing/skipped gate.
    // Process exit also closes the fixture helpers' stdin parent leases.
    DispatchQueue.global(qos: .userInitiated).asyncAfter(deadline: .now() + 100) {
        writeSmokeTrace("FAIL: independent startup/runtime deadline exceeded")
        Darwin._exit(1)
    }
}
let app = NSApplication.shared
if nativeSmoke { writeSmokeTrace("NSApplication initialized") }
let desktop = Desktop(); app.delegate = desktop; app.setActivationPolicy(.regular)
if nativeSmoke { writeSmokeTrace("entering AppKit run loop") }
app.run()
if nativeSmoke { exit(1) }
