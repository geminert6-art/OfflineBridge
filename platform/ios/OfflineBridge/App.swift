import UIKit
import WebKit
import UniformTypeIdentifiers
import Network

@main
final class AppDelegate: UIResponder, UIApplicationDelegate {
    func application(_ application: UIApplication, configurationForConnecting session: UISceneSession,
                     options: UIScene.ConnectionOptions) -> UISceneConfiguration {
        let configuration = UISceneConfiguration(name: "OfflineBridge", sessionRole: session.role)
        configuration.delegateClass = SceneDelegate.self
        return configuration
    }
}
final class SceneDelegate: UIResponder, UIWindowSceneDelegate {
    var window: UIWindow?
    private var desk: DeskController?
    private var shield: UIView?
    func scene(_ scene: UIScene, willConnectTo session: UISceneSession, options: UIScene.ConnectionOptions) {
        guard let scene = scene as? UIWindowScene else { return }
        let window = UIWindow(windowScene: scene), desk = DeskController()
        window.rootViewController = desk; self.window = window; self.desk = desk; window.makeKeyAndVisible()
    }
    func sceneDidBecomeActive(_ scene: UIScene) { shield?.removeFromSuperview(); shield = nil; desk?.resume() }
    func sceneWillResignActive(_ scene: UIScene) {
        // Do not put an invitation, file preview or device name in the app switcher.
        guard shield == nil, let window = window else { return }
        let cover = UIView(frame: window.bounds); cover.backgroundColor = .systemBackground
        cover.autoresizingMask = [.flexibleWidth, .flexibleHeight]; cover.isUserInteractionEnabled = false
        window.addSubview(cover); shield = cover
    }
    func sceneDidEnterBackground(_ scene: UIScene) { desk?.suspend() }
    func sceneDidDisconnect(_ scene: UIScene) { desk?.suspend() }
}

private final class WeakFilesHandler: NSObject, WKScriptMessageHandler {
    weak var desk: DeskController?
    func userContentController(_ userContentController: WKUserContentController, didReceive message: WKScriptMessage) {
        desk?.receive(message)
    }
}

final class DeskController: UIViewController, WKNavigationDelegate, WKUIDelegate, UIDocumentPickerDelegate {
    fileprivate let io = DispatchQueue(label: "org.offlinebridge.ios.engine", qos: .userInitiated)
    private var monitor: NWPathMonitor?
    private var generation = 0
    private var isActive = false, wanted = false, starting = false
    private var root: URL?, origin: LocalOrigin?, web: WKWebView?
    private var flag = CancellationFlag()
    private var exportPath: String?
    private weak var picker: UIDocumentPickerViewController?
    private weak var browser: FilesController?
    private var doingFiles = false
    private let canvas = UIView(), intro = UIStackView(), toolbar = UIToolbar()
    private let heading = UILabel(), detail = UILabel(), primary = UIButton(type: .system)
    private var inboxItem: UIBarButtonItem!, workspaceItem: UIBarButtonItem!
    private let messageHandler = WeakFilesHandler()
    private var lastWebError = false, webReady = false
    private let forest = UIColor { t in t.userInterfaceStyle == .dark ? UIColor(red:0.66,green:0.85,blue:0.69,alpha:1) : UIColor(red:0.12,green:0.30,blue:0.24,alpha:1) }

    override func viewDidLoad() {
        super.viewDidLoad()
        view.backgroundColor = UIColor { t in t.userInterfaceStyle == .dark ? UIColor(white:0.08,alpha:1) : UIColor(red:0.97,green:0.97,blue:0.94,alpha:1) }
        view.tintColor = forest; messageHandler.desk = self
        canvas.translatesAutoresizingMaskIntoConstraints = false; toolbar.translatesAutoresizingMaskIntoConstraints = false
        view.addSubview(canvas); view.addSubview(toolbar)
        NSLayoutConstraint.activate([
            canvas.topAnchor.constraint(equalTo:view.safeAreaLayoutGuide.topAnchor),
            canvas.leadingAnchor.constraint(equalTo:view.leadingAnchor), canvas.trailingAnchor.constraint(equalTo:view.trailingAnchor),
            canvas.bottomAnchor.constraint(equalTo:toolbar.topAnchor),
            toolbar.leadingAnchor.constraint(equalTo:view.leadingAnchor), toolbar.trailingAnchor.constraint(equalTo:view.trailingAnchor),
            toolbar.bottomAnchor.constraint(equalTo:view.safeAreaLayoutGuide.bottomAnchor)])
        inboxItem = UIBarButtonItem(title:"Inbox",style:.plain,target:self,action:#selector(showInbox))
        workspaceItem = UIBarButtonItem(title:"Workspace",style:.plain,target:self,action:#selector(showWorkspace))
        inboxItem.accessibilityIdentifier="native.inbox"; workspaceItem.accessibilityIdentifier="native.workspace"
        toolbar.setItems([.flexibleSpace(), inboxItem,.flexibleSpace(), workspaceItem,.flexibleSpace(),
                          UIBarButtonItem(image:UIImage(systemName:"info.circle"),style:.plain,target:self,action:#selector(info)), .flexibleSpace()],animated:false)
        toolbar.items?[5].accessibilityLabel = "About OfflineBridge"
        intro.axis = .vertical; intro.spacing = 16; intro.alignment = .leading; intro.translatesAutoresizingMaskIntoConstraints=false
        let mark = UILabel(); mark.text = "↟  OFFLINEBRIDGE"; mark.textColor = forest; mark.font = .preferredFont(forTextStyle:.caption1); mark.adjustsFontForContentSizeCategory=true
        heading.font = .preferredFont(forTextStyle:.largeTitle); heading.adjustsFontForContentSizeCategory=true; heading.numberOfLines=0
        heading.accessibilityTraits = .header
        heading.accessibilityIdentifier = "desk.status.title"
        detail.font = .preferredFont(forTextStyle:.body); detail.textColor = .secondaryLabel; detail.numberOfLines=0; detail.adjustsFontForContentSizeCategory=true
        primary.configuration = .filled(); primary.configuration?.cornerStyle = .capsule; primary.configuration?.baseBackgroundColor = UIColor(red:0.12,green:0.25,blue:0.20,alpha:1)
        primary.configuration?.contentInsets = NSDirectionalEdgeInsets(top:12,leading:20,bottom:12,trailing:20)
        primary.accessibilityIdentifier="open.desk"; primary.addTarget(self, action:#selector(openTapped), for:.touchUpInside)
        [mark,heading,detail,primary].forEach { intro.addArrangedSubview($0) }
        canvas.addSubview(intro)
        NSLayoutConstraint.activate([intro.centerYAnchor.constraint(equalTo:canvas.centerYAnchor),intro.leadingAnchor.constraint(equalTo:canvas.readableContentGuide.leadingAnchor,constant:12),intro.trailingAnchor.constraint(lessThanOrEqualTo:canvas.readableContentGuide.trailingAnchor,constant:-12)])
        introState("Your transfer desk", "Send files directly on the same Wi-Fi or hotspot. Keep OfflineBridge open on both devices during a transfer.", "Open transfer desk")
        enableFiles(false)
    }
    private func introState(_ title:String,_ body:String,_ action:String?) {
        intro.isHidden=false; heading.text=title; detail.text=body; primary.isHidden=action==nil
        primary.setTitle(action,for:.normal)
    }
    private func enableFiles(_ value:Bool) { inboxItem?.isEnabled=value; workspaceItem?.isEnabled=value }
    @objc private func openTapped() { wanted=true; startIfNeeded() }
    func resume() { isActive=true; if wanted { startIfNeeded() } }
    func suspend() {
        guard isActive || origin != nil || starting else { return }
        isActive=false; generation += 1; flag.cancel(); OBCancelExports(); stopMonitor(); starting=false; root=nil; origin=nil
        destroyWeb(); enableFiles(false)
        if wanted { introState("Transfers paused","The desk reconnects when you return. Interrupted transfers can be retried from Activity.",nil) }
        // Queue ordering guarantees a stop even if protected startup or a
        // user-initiated file import hasn't returned yet. No background mode.
        io.async { _ = OBStopEngine() }
    }
    private func startIfNeeded() {
        guard isActive, wanted, !starting, origin == nil else { return }
        generation += 1; let g=generation; flag = CancellationFlag(); let f=flag
        starting=true; lastWebError=false
        let label = UIDevice.current.userInterfaceIdiom == .pad ? "iPad" : "iPhone"
        introState("Opening your desk","Unlocking your local identity and starting the private transfer engine…",nil)
        // A slower simulator, a locked Keychain, or a stalled engine must
        // not strand the user on an indefinite progress screen. Generation
        // gating makes the deadline inert after suspend/retry/normal startup.
        DispatchQueue.main.asyncAfter(deadline:.now() + 60) { [weak self] in
            guard let self=self, self.generation==g, self.isActive, self.starting else { return }
            self.failedPage(title:"Desk unavailable",
                            detail:"The private engine did not become ready in time. Unlock this device, then try again.",
                            action:"Try again")
        }
        io.async { [weak self] in
            let result:Result<(URL,URL,LocalOrigin),Error> = Result {
                guard !f.isCancelled else { throw DeskError.inactive }
                let dir=try SandboxFiles.stateDirectory()
                guard OBInstallProtector({ SecretBox.seal($0) }, { SecretBox.open($0) }) else { throw DeskError.startup }
                guard let raw=OBStartEngine(dir.path,label), let url=URL(string:raw), let o=LocalOrigin(bootstrap:url) else {
                    _=OBStopEngine(); throw DeskError.startup
                }
                OBRefreshAddresses()
                return (dir,url,o)
            }
            DispatchQueue.main.async {
                guard let self=self, self.generation==g, self.isActive else { return }
                self.starting=false
                switch result {
                case .success(let (dir,url,o)):
                    self.root=dir; self.origin=o; self.startMonitor(); self.openWeb(url)
                case .failure:
                    self.introState("Desk unavailable",DeskError.startup.rawValue,"Try again")
                }
            }
        }
    }
    private func startMonitor() {
        stopMonitor(); let m=NWPathMonitor()
        m.pathUpdateHandler = { _ in OBRefreshAddresses() }; m.start(queue:io); monitor=m
    }
    private func stopMonitor() { monitor?.cancel(); monitor=nil }
    private func destroyWeb() {
        webReady=false
        web?.configuration.userContentController.removeScriptMessageHandler(forName:"offlineBridgeFiles")
        web?.navigationDelegate=nil; web?.uiDelegate=nil; web?.stopLoading(); web?.removeFromSuperview(); web=nil
    }
    private func openWeb(_ bootstrap:URL) {
        destroyWeb()
        introState("Loading transfer desk","Starting the authenticated local workspace…",nil)
        let g=generation
        // The URL timeout does not necessarily bound a WebKit-process stall
        // or a cancelled provisional navigation. Offer a fresh engine/session
        // rather than wait forever or retry a consumed bootstrap URL.
        DispatchQueue.main.asyncAfter(deadline:.now() + 45) { [weak self] in
            guard let self=self, self.generation==g, self.isActive, !self.webReady else { return }
            self.failedPage(title:"Desk disconnected",
                            detail:"The local workspace did not finish loading. Reconnect to open a fresh private session.")
        }
        let cfg=WKWebViewConfiguration(); cfg.websiteDataStore = .nonPersistent()
        cfg.preferences.javaScriptCanOpenWindowsAutomatically=false
        cfg.userContentController.add(messageHandler,name:"offlineBridgeFiles")
        let w=WKWebView(frame:.zero,configuration:cfg); web=w; w.navigationDelegate=self; w.uiDelegate=self
        w.allowsLinkPreview=false; w.allowsBackForwardNavigationGestures=false
        w.accessibilityIdentifier="transfer.desk"; w.translatesAutoresizingMaskIntoConstraints=false
        canvas.insertSubview(w,at:0); NSLayoutConstraint.activate([w.leadingAnchor.constraint(equalTo:canvas.leadingAnchor),w.trailingAnchor.constraint(equalTo:canvas.trailingAnchor),w.topAnchor.constraint(equalTo:canvas.topAnchor),w.bottomAnchor.constraint(equalTo:canvas.bottomAnchor)])
        w.load(URLRequest(url:bootstrap,cachePolicy:.reloadIgnoringLocalCacheData,timeoutInterval:25))
    }
    func webView(_ w:WKWebView, decidePolicyFor a:WKNavigationAction, decisionHandler: @escaping @MainActor @Sendable (WKNavigationActionPolicy) -> Void) {
        guard w === web, isActive, let o=origin, a.targetFrame?.isMainFrame == true, a.request.httpMethod == "GET", o.accepts(a.request.url) else { decisionHandler(.cancel); return }
        decisionHandler(.allow)
    }
    func webView(_ w:WKWebView, decidePolicyFor r:WKNavigationResponse, decisionHandler: @escaping @MainActor @Sendable (WKNavigationResponsePolicy) -> Void) {
        guard w === web, isActive, let o=origin, r.isForMainFrame, o.accepts(r.response.url), r.canShowMIMEType,
              let http=r.response as? HTTPURLResponse, (200..<400).contains(http.statusCode),
              http.mimeType?.lowercased() == "text/html" else {
            decisionHandler(.cancel)
            if w === web && isActive && r.isForMainFrame { failedPage() }
            return
        }
        decisionHandler(.allow)
    }
    func webView(_ w:WKWebView,didFinish n:WKNavigation!) {
        guard w===web, let o=origin, o.acceptsDesk(w.url), !lastWebError else { return }
        webReady=true; intro.isHidden=true; enableFiles(true)
    }
    func webView(_ w:WKWebView,didFailProvisionalNavigation n:WKNavigation!,withError error:Error) {
        guard w===web, (error as NSError).code != NSURLErrorCancelled else { return }; failedPage()
    }
    func webView(_ w:WKWebView,didFail n:WKNavigation!,withError error:Error) {
        guard w===web, (error as NSError).code != NSURLErrorCancelled else { return }; failedPage()
    }
    func webViewWebContentProcessDidTerminate(_ w:WKWebView) { if w===web { failedPage() } }
    func webView(_ w:WKWebView, requestMediaCapturePermissionFor origin:WKSecurityOrigin,
                 initiatedByFrame frame:WKFrameInfo,type:WKMediaCaptureType,
                 decisionHandler: @escaping @MainActor @Sendable (WKPermissionDecision) -> Void) { decisionHandler(.deny) }
    private func failedPage(title:String = "Desk disconnected", detail:String = DeskError.localPage.rawValue,
                            action:String = "Reconnect") {
        guard !lastWebError else { return }; lastWebError=true; starting=false
        generation += 1; flag.cancel(); OBCancelExports(); stopMonitor(); destroyWeb(); origin=nil; root=nil; enableFiles(false)
        io.async { _=OBStopEngine() }
        introState(title,detail,action)
    }
    fileprivate func receive(_ m:WKScriptMessage) {
        guard m.name=="offlineBridgeFiles", let w=web, m.webView===w, isActive, !lastWebError,
              let o=origin, o.acceptsDesk(w.url), m.frameInfo.isMainFrame,
              o.acceptsDesk(m.frameInfo.request.url), m.frameInfo.securityOrigin.protocol=="http",
              m.frameInfo.securityOrigin.host=="127.0.0.1", m.frameInfo.securityOrigin.port==o.port,
              presentedViewController==nil, !doingFiles, let verb=m.body as? String else { return }
        switch verb { case "inbox": showInbox(); case "workspace": showWorkspace(); case "import": chooseImport(); default: break }
    }
    @objc private func info() {
        guard presentedViewController==nil else { return }
        alert("Private by design","Pair by invitation or QR on the same Wi-Fi or hotspot. Transfers run while this app is open. Your Inbox and Workspace stay in this app until you choose to export. No account or cloud relay.")
    }
    @objc private func showInbox() { showFiles(.inbox) }
    @objc private func showWorkspace() { showFiles(.mirror) }
    private func showFiles(_ area:Area) {
        guard let root=root, !doingFiles, isActive, presentedViewController==nil else { return }
        let b=FilesController(area:area,root:root,path:[],desk:self)
        let nav=UINavigationController(rootViewController:b); nav.modalPresentationStyle = .pageSheet
        nav.navigationBar.prefersLargeTitles=true; present(nav,animated:true)
    }
    fileprivate func visibleBrowser(_ controller:FilesController) { browser=controller }
    fileprivate func currentPresenter() -> UIViewController {
        if let nav=presentedViewController as? UINavigationController { return nav.visibleViewController ?? nav }
        return self
    }
    fileprivate func chooseImport() {
        guard !doingFiles, picker==nil, isActive, root != nil else { return }
        let p=UIDocumentPickerViewController(forOpeningContentTypes:[.data],asCopy:false)
        p.allowsMultipleSelection=true; p.delegate=self; picker=p
        currentPresenter().present(p,animated:true)
    }
    fileprivate func export(_ area:Area, relative:String) {
        guard !doingFiles, picker==nil, isActive, root != nil, let owner=browser else { return }
        doingFiles=true
        let f=flag
        browser?.status("Preparing a private export copy…")
        io.async { [weak self] in
            var path:String?, problem:DeskError?
            if f.isCancelled { problem = .inactive }
            else if area == .mirror && !OBLockWorkspace() { problem = .busy }
            else {
                defer { if area == .mirror { OBUnlockWorkspace() } }
                path=OBCopyExport(area.rawValue,relative)
                if path == nil { problem = .export }
            }
            let prepared=path, issue=problem
            DispatchQueue.main.async {
                guard let self=self else { if let p=prepared { _=OBReleaseExport(p) }; return }
                self.doingFiles=false; self.browser?.status(nil)
                if let p=prepared {
                    guard self.isActive, !f.isCancelled, self.picker==nil, self.currentPresenter() === owner,
                          owner.viewIfLoaded?.window != nil else { self.io.async { _=OBReleaseExport(p) }; return }
                    self.exportPath=p
                    let picker=UIDocumentPickerViewController(forExporting:[URL(fileURLWithPath:p)],asCopy:true)
                    picker.delegate=self; self.picker=picker
                    self.currentPresenter().present(picker,animated:true)
                } else if self.isActive, self.currentPresenter() === owner { self.alert("Couldn’t export",(issue ?? .export).rawValue) }
            }
        }
    }
    func documentPickerWasCancelled(_ controller:UIDocumentPickerViewController) { picker=nil; releaseExport() }
    private func releaseExport() {
        if let p=exportPath { io.async { _=OBReleaseExport(p) } }; exportPath=nil
    }
    func documentPicker(_ controller:UIDocumentPickerViewController,didPickDocumentsAt urls:[URL]) {
        picker=nil
        if exportPath != nil { releaseExport(); browser?.status("Copy saved to Files."); return }
        guard !urls.isEmpty, let root=root, !doingFiles, isActive else { return }
        guard urls.count<=64 else { alert("Too many files","Choose up to 64 files per import."); return }
        let f=flag; doingFiles=true; browser?.status("Copying into Workspace…")
        io.async { [weak self] in
            var count=0, problem:DeskError?
            for url in urls {
                do { try SandboxFiles.importFile(url,root:root,flag:f); count+=1 }
                catch { problem=error as? DeskError ?? .fileProvider; break }
            }
            let n=count, issue=problem
            DispatchQueue.main.async {
                guard let self=self else { return }; self.doingFiles=false
                guard self.isActive, !f.isCancelled else { return }; self.browser?.reloadList()
                let result="\(n) of \(urls.count) file\(urls.count == 1 ? "" : "s") copied to Workspace."
                self.alert(issue == nil ? "Import complete" : "Import stopped",result+(issue.map { " "+$0.rawValue } ?? ""))
            }
        }
    }
    fileprivate func alert(_ title:String,_ text:String) {
        let v=currentPresenter()
        guard v.presentedViewController==nil, v.viewIfLoaded?.window != nil else { return }
        let a=UIAlertController(title:title,message:text,preferredStyle:.alert)
        a.addAction(UIAlertAction(title:"OK",style:.default)); v.present(a,animated:true)
    }
}

final class FilesController: UITableViewController {
    private let area:Area, root:URL, path:[String]
    private weak var desk:DeskController?
    private var entries:[Entry]=[], request=0
    private let pretty=ByteCountFormatter()
    init(area:Area,root:URL,path:[String],desk:DeskController) {
        self.area=area; self.root=root; self.path=path; self.desk=desk; super.init(style:.insetGrouped)
    }
    required init?(coder:NSCoder) { fatalError("Programmatic view") }
    override func viewDidLoad() {
        super.viewDidLoad(); title=path.last ?? area.title; view.tintColor = .systemGreen
        tableView.accessibilityIdentifier="files.\(area.rawValue)"
        navigationItem.rightBarButtonItem=UIBarButtonItem(barButtonSystemItem:.done,target:self,action:#selector(done))
        if area == .mirror && path.isEmpty {
            navigationItem.leftBarButtonItem=UIBarButtonItem(title:"Import…",style:.plain,target:self,action:#selector(importTapped))
        }
        refreshControl=UIRefreshControl(); refreshControl?.addTarget(self,action:#selector(refresh),for:.valueChanged)
        pretty.countStyle = .file
    }
    override func viewWillAppear(_ animated:Bool) { super.viewWillAppear(animated); desk?.visibleBrowser(self); reloadList() }
    @objc private func done(){ dismiss(animated:true) }
    @objc private func importTapped(){ desk?.chooseImport() }
    @objc private func refresh(){ reloadList() }
    func status(_ value:String?){ navigationItem.prompt=value }
    func reloadList() {
        request+=1; let id=request, root=root, area=area, path=path
        guard let desk=desk else { return }
        status("Reading private folder…")
        desk.io.async { [weak self] in
            let result=Result { try SandboxFiles.list(root,area:area,components:path) }
            DispatchQueue.main.async {
                guard let self=self, self.request==id else { return }
                self.refreshControl?.endRefreshing()
                switch result {
                case .success(let rows): self.entries=rows; self.status(nil)
                case .failure: self.entries=[]; self.status("Couldn’t read this folder."); self.desk?.alert("Folder unavailable",DeskError.listing.rawValue)
                }
                self.tableView.reloadData()
            }
        }
    }
    override func numberOfSections(in tableView:UITableView)->Int { 1 }
    override func tableView(_ tableView:UITableView,numberOfRowsInSection section:Int)->Int { max(entries.count,1) }
    override func tableView(_ tableView:UITableView,titleForFooterInSection section:Int)->String? { area.note }
    override func tableView(_ tableView:UITableView,cellForRowAt index:IndexPath)->UITableViewCell {
        let c=tableView.dequeueReusableCell(withIdentifier:"entry") ?? UITableViewCell(style:.subtitle,reuseIdentifier:"entry")
        var content=c.defaultContentConfiguration()
        if entries.isEmpty {
            content.text=area == .inbox ? "No received files" : "No workspace files"; content.secondaryText=nil
            content.image=UIImage(systemName:"tray"); c.accessoryType = .none; c.selectionStyle = .none
        } else {
            let entry=entries[index.row]; content.text=entry.name; content.secondaryText=entry.directory ? "Folder" : pretty.string(fromByteCount:entry.bytes)+" · Save to Files…"
            content.image=UIImage(systemName:entry.directory ? "folder" : "doc"); c.accessoryType = entry.directory ? .disclosureIndicator : .none; c.selectionStyle = .default
        }
        c.contentConfiguration=content; return c
    }
    override func tableView(_ t:UITableView,didSelectRowAt i:IndexPath){
        t.deselectRow(at:i,animated:true); guard i.row<entries.count, let d=desk else { return }
        let e=entries[i.row], pieces=path+[e.name]
        if e.directory { navigationController?.pushViewController(FilesController(area:area,root:root,path:pieces,desk:d),animated:true) }
        else { d.export(area,relative:pieces.joined(separator:"/")) }
    }
}
