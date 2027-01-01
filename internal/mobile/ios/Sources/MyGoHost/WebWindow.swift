// Windows showing web pages, in a WKWebView.

import UIKit
import UIKit.UIGestureRecognizerSubclass
import WebKit

final class WebWindow: HostWindow, WKNavigationDelegate, WKUIDelegate, UIGestureRecognizerDelegate {
    let webView: WKWebView
    private let messages = MessageHandler()
    private var observers: [NSKeyValueObservation] = []
    /// The load the app started, which the app is not asked about
    /// (Navigation.Unasked).
    private var appLoad = false
    private var pinchZoom = false
    private let scrollToContainer: Bool
    private var zoomOutPinch: UIPinchGestureRecognizer?
    private var zoomOutActive = false
    private var zoomOutStartPageZoom: CGFloat = 1
    private var zoomOutAnchorScale: CGFloat = 1
    private var zoomOutBeganAtMin = false
    var userAgent = ""

    init(id: Int, _ c: CreateWindowCall) {
        let config = WKWebViewConfiguration()
        config.allowsInlineMediaPlayback = true
        config.websiteDataStore = DataStores.store(c.store) ?? .default() // Host.createWindow checked it
        if c.autoplay { config.mediaTypesRequiringUserActionForPlayback = [] }
        if !c.userAgentSuffix.isEmpty { config.applicationNameForUserAgent = c.userAgentSuffix }
        for s in Set(c.schemes) where !WKWebView.handlesURLScheme(s) {
            config.setURLSchemeHandler(SchemeHandler.shared, forURLScheme: s)
        }
        config.userContentController.add(messages, name: "mygo")
        webView = WKWebView(frame: .zero, configuration: config)
        scrollToContainer = c.scrollToContainer && c.parent != 0
        super.init(id: id)
        messages.window = self
        setScripts(c.scripts, c.scriptFlags)
        webView.frame = bounds
        webView.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        webView.navigationDelegate = self
        webView.uiDelegate = self
        webView.allowsBackForwardNavigationGestures = c.swipeNavigation
        webView.isInspectable = c.inspectable
        if !c.userAgent.isEmpty { webView.customUserAgent = c.userAgent }
        pinchZoom = c.pinchZoom
        if pinchZoom {
            let pinch = UIPinchGestureRecognizer(target: self, action: #selector(handleZoomOutPinch(_:)))
            pinch.cancelsTouchesInView = false
            pinch.delaysTouchesBegan = false
            pinch.delaysTouchesEnded = false
            pinch.delegate = self
            webView.addGestureRecognizer(pinch)
            zoomOutPinch = pinch
        }
        if scrollToContainer {
            webView.scrollView.isScrollEnabled = false
            webView.scrollView.bounces = false
            webView.addGestureRecognizer(ScrollForwardRecognizer(window: self))
            let wheel = UIPanGestureRecognizer(target: self, action: #selector(wheeled(_:)))
            wheel.allowedScrollTypesMask = .all
            wheel.allowedTouchTypes = []
            wheel.maximumNumberOfTouches = 0
            webView.addGestureRecognizer(wheel)
        } else if c.parent != 0 {
            webView.addGestureRecognizer(EdgeBackForwardRecognizer(window: self))
        }
        addSubview(webView)
        observers = [
            webView.observe(\.title) { [weak self] _, _ in self?.reportState() },
            webView.observe(\.url) { [weak self] _, _ in self?.reportState() },
            webView.observe(\.isLoading) { [weak self] _, _ in self?.reportState() },
            webView.observe(\.canGoBack) { [weak self] _, _ in self?.reportState() },
            webView.observe(\.canGoForward) { [weak self] _, _ in self?.reportState() },
        ]
        webView.evaluateJavaScript("navigator.userAgent") { [weak self] v, _ in self?.userAgent = v as? String ?? "" }
    }

    required init?(coder: NSCoder) { fatalError() }

    func setScripts(_ scripts: [String], _ flags: [String]) {
        let ucc = webView.configuration.userContentController
        ucc.removeAllUserScripts()
        for (i, src) in scripts.enumerated() {
            let f = i < flags.count ? flags[i] : ""
            ucc.addUserScript(WKUserScript(source: src, injectionTime: f.contains("e") ? .atDocumentEnd : .atDocumentStart,
                                           forMainFrameOnly: !f.contains("a")))
        }
    }

    func load(_ url: String) {
        guard let u = URL(string: url) else { return }
        appLoad = true
        if u.isFileURL {
            webView.loadFileURL(u, allowingReadAccessTo: u.deletingLastPathComponent())
        } else {
            webView.load(URLRequest(url: u))
        }
    }

    func loadHTML(_ html: String, base: String) {
        appLoad = true
        webView.loadHTMLString(html, baseURL: URL(string: base))
    }

    override func setBackground(_ color: UIColor) {
        super.setBackground(color)
        webView.isOpaque = color.cgColor.alpha >= 1
        webView.backgroundColor = color
        webView.scrollView.backgroundColor = color
        webView.underPageBackgroundColor = color
    }

    override func focus() { webView.becomeFirstResponder() }

    override func close() {
        webView.configuration.userContentController.removeScriptMessageHandler(forName: "mygo")
        webView.stopLoading()
        observers = []
        super.close()
    }

    private func reportState() {
        Go.send(Event.pageState(id: id, url: webView.url?.absoluteString ?? "", title: webView.title ?? "",
                                loading: webView.isLoading, canGoBack: webView.canGoBack, canGoForward: webView.canGoForward))
    }

    // WKNavigationDelegate

    func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction,
                 decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        let url = action.request.url
        let main = action.targetFrame?.isMainFrame ?? true
        let customExternalScheme: Bool = {
            guard let scheme = url?.scheme?.lowercased() else { return false }
            return !WKWebView.handlesURLScheme(scheme)
                && webView.configuration.urlSchemeHandler(forURLScheme: scheme) == nil
                && scheme != "about" && scheme != "blob" && scheme != "data"
        }()
        let kind = action.navigationType
        var unasked = kind == .backForward || kind == .reload
        if main && appLoad && kind == .other && !customExternalScheme {
            appLoad = false
            unasked = true
        }
        let user = kind == .linkActivated || kind == .formSubmitted
        let allow = Go.answer(Event.willNavigate(id: id, url: url?.absoluteString ?? "", mainFrame: main, userInitiated: user,
                                                 unasked: unasked, reload: kind == .reload && main)) { WillNavigateReply(&$0).allow } ?? true
        if !allow {
            decisionHandler(.cancel)
            return
        }
        // Links of schemes no web view loads (mailto:, tel:, other apps')
        // go to the app the system has for them when Go didn't intercept them.
        if let url, customExternalScheme {
            decisionHandler(.cancel)
            UIApplication.shared.open(url)
            return
        }
        decisionHandler(.allow)
    }

    func webView(_ webView: WKWebView, didStartProvisionalNavigation navigation: WKNavigation!) {
        Go.send(Event.navigationStarted(id: id, url: webView.url?.absoluteString ?? ""))
    }

    func webView(_ webView: WKWebView, didCommit navigation: WKNavigation!) {
        appLoad = false
        syncPinchZoomGestureState()
        if scrollToContainer { webView.scrollView.isScrollEnabled = false }
        Go.send(Event.navigationCommitted(id: id, url: webView.url?.absoluteString ?? ""))
    }

    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
        appLoad = false
        Go.send(Event.loadFinished(id: id))
    }

    func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) {
        appLoad = false
        failed(error)
    }

    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
        appLoad = false
        failed(error)
    }

    private func failed(_ error: Error) {
        let e = error as NSError
        if e.domain == NSURLErrorDomain && e.code == NSURLErrorCancelled { return }
        // The URL that failed, as a string or a URL, whichever WebKit gives:
        // the web view's own is the page still shown.
        let url = (e.userInfo[NSURLErrorFailingURLStringErrorKey] as? String)
            ?? (e.userInfo[NSURLErrorFailingURLErrorKey] as? URL)?.absoluteString ?? webView.url?.absoluteString ?? ""
        Go.send(Event.loadFailed(id: id, url: url, code: e.code, description: e.localizedDescription))
    }

    func webViewWebContentProcessDidTerminate(_ webView: WKWebView) {
        Go.send(Event.processGone(id: id, reason: "crashed"))
    }

    // WKUIDelegate

    func webView(_ webView: WKWebView, createWebViewWith config: WKWebViewConfiguration, for action: WKNavigationAction,
                 windowFeatures: WKWindowFeatures) -> WKWebView? {
        let url = action.request.url?.absoluteString ?? ""
        let handled = Go.answer(Event.newWindow(id: id, url: url, userInitiated: action.navigationType == .linkActivated)) {
            NewWindowReply(&$0).handled
        } ?? false
        if !handled, action.navigationType == .linkActivated, let u = action.request.url {
            UIApplication.shared.open(u)
        }
        return nil
    }

    func webViewDidClose(_ webView: WKWebView) { Go.send(Event.closedByPage(id: id)) }

    func webView(_ webView: WKWebView, runJavaScriptAlertPanelWithMessage message: String, initiatedByFrame frame: WKFrameInfo,
                 completionHandler: @escaping () -> Void) {
        let a = UIAlertController(title: nil, message: message, preferredStyle: .alert)
        a.addAction(UIAlertAction(title: NSLocalizedString("OK", comment: ""), style: .default) { _ in completionHandler() })
        Host.shared.present(a)
    }

    func webView(_ webView: WKWebView, runJavaScriptConfirmPanelWithMessage message: String, initiatedByFrame frame: WKFrameInfo,
                 completionHandler: @escaping (Bool) -> Void) {
        let a = UIAlertController(title: nil, message: message, preferredStyle: .alert)
        a.addAction(UIAlertAction(title: NSLocalizedString("Cancel", comment: ""), style: .cancel) { _ in completionHandler(false) })
        a.addAction(UIAlertAction(title: NSLocalizedString("OK", comment: ""), style: .default) { _ in completionHandler(true) })
        Host.shared.present(a)
    }

    func webView(_ webView: WKWebView, runJavaScriptTextInputPanelWithPrompt prompt: String, defaultText: String?,
                 initiatedByFrame frame: WKFrameInfo, completionHandler: @escaping (String?) -> Void) {
        let a = UIAlertController(title: nil, message: prompt, preferredStyle: .alert)
        a.addTextField { $0.text = defaultText }
        a.addAction(UIAlertAction(title: NSLocalizedString("Cancel", comment: ""), style: .cancel) { _ in completionHandler(nil) })
        a.addAction(UIAlertAction(title: NSLocalizedString("OK", comment: ""), style: .default) { _ in
            completionHandler(a.textFields?.first?.text ?? "")
        })
        Host.shared.present(a)
    }

    func webView(_ webView: WKWebView, requestMediaCapturePermissionFor origin: WKSecurityOrigin, initiatedByFrame frame: WKFrameInfo,
                 type: WKMediaCaptureType, decisionHandler: @escaping (WKPermissionDecision) -> Void) {
        var kinds: [String] = []
        switch type {
        case .camera: kinds = ["camera"]
        case .microphone: kinds = ["microphone"]
        default: kinds = ["camera", "microphone"]
        }
        let o = "\(origin.protocol)://\(origin.host)" + (origin.port != 0 ? ":\(origin.port)" : "")
        let allow = Go.answer(Event.permissionRequested(id: id, kinds: kinds, origin: o)) { PermissionRequestedReply(&$0).allow } ?? false
        decisionHandler(allow ? .grant : .deny)
    }

    func setPageZoom(_ factor: Double) {
        let clamped = max(0.25, min(5.0, factor))
        webView.pageZoom = CGFloat(clamped)
        syncPinchZoomGestureState()
    }

    private func syncPinchZoomGestureState() {
        webView.scrollView.pinchGestureRecognizer?.isEnabled = pinchZoom && webView.pageZoom >= 0.999
    }

    func gestureRecognizer(_ g: UIGestureRecognizer, shouldRecognizeSimultaneouslyWith other: UIGestureRecognizer) -> Bool {
        g === zoomOutPinch
    }

    @objc private func handleZoomOutPinch(_ g: UIPinchGestureRecognizer) {
        guard pinchZoom else { return }
        let sv = webView.scrollView
        switch g.state {
        case .began:
            let curPZ = max(0.25, webView.pageZoom)
            zoomOutStartPageZoom = curPZ
            zoomOutAnchorScale = 1.0
            zoomOutBeganAtMin = sv.zoomScale <= sv.minimumZoomScale + 0.02
            zoomOutActive = curPZ < 0.999
            if zoomOutActive {
                sv.pinchGestureRecognizer?.isEnabled = false
            }
        case .changed:
            if !zoomOutActive {
                if zoomOutBeganAtMin && g.scale < 0.97 && sv.zoomScale <= sv.minimumZoomScale + 0.05 {
                    zoomOutActive = true
                    zoomOutStartPageZoom = max(0.25, webView.pageZoom)
                    zoomOutAnchorScale = max(0.01, g.scale)
                    sv.pinchGestureRecognizer?.isEnabled = false
                } else {
                    return
                }
            }
            let rel = g.scale / max(0.01, zoomOutAnchorScale)
            let next = max(0.25, min(1.0, zoomOutStartPageZoom * rel))
            if abs(next - webView.pageZoom) >= 0.004 || next == 0.25 || next == 1.0 {
                webView.pageZoom = next
            }
        case .ended, .cancelled, .failed:
            if zoomOutActive {
                if webView.pageZoom >= 0.98 {
                    webView.pageZoom = 1.0
                }
                zoomOutActive = false
            }
            syncPinchZoomGestureState()
        default:
            break
        }
    }

    @objc private func wheeled(_ g: UIPanGestureRecognizer) {
        holder?.forwardWheel(g)
    }

    fileprivate func message(_ text: String) { Go.send(Event.message(id: id, text: text)) }
}

/// Forwards single-finger vertical drags on a ScrollToContainer web view to
/// its host SurfaceWindow so the surrounding native ui.ScrollView scrolls with
/// native touch inertia and overscroll. Taps, long-press text selection,
/// horizontal drags (code blocks, tables, edge back) and multi-touch pinches
/// still go to WebKit.
private final class ScrollForwardRecognizer: UIGestureRecognizer, UIGestureRecognizerDelegate {
    private weak var webWindow: WebWindow?
    private var forwarding = false
    private var rejected = false
    private var downSent = false
    private var startPoint = CGPoint.zero
    private var startTime: TimeInterval = 0
    private weak var trackingTouch: UITouch?

    init(window: WebWindow) {
        webWindow = window
        super.init(target: nil, action: nil)
        cancelsTouchesInView = true
        delaysTouchesBegan = false
        delaysTouchesEnded = false
        delegate = self
    }

    private func cancelSurface(_ touches: Set<UITouch>, with event: UIEvent?) {
        guard downSent else { return }
        downSent = false
        if !touches.isEmpty { webWindow?.holder?.touchesCancelled(touches, with: event) }
    }

    override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent) {
        super.touchesBegan(touches, with: event)
        guard touches.count == 1, (event.allTouches?.count ?? 1) <= 1, let surface = webWindow?.holder, let t = touches.first else {
            cancelSurface(touches, with: event)
            rejected = true
            state = .failed
            return
        }
        trackingTouch = t
        startPoint = t.location(in: surface)
        startTime = t.timestamp
        forwarding = false
        rejected = false
        downSent = true
        // Deliver down immediately so a touch arrests an active fling; if the
        // gesture turns out to be a tap, horizontal drag or long press, we
        // cancel it on the surface without clicking or flinging.
        surface.touchesBegan(touches, with: event)
    }

    override func touchesMoved(_ touches: Set<UITouch>, with event: UIEvent) {
        super.touchesMoved(touches, with: event)
        if rejected { return }
        guard (event.allTouches?.count ?? 1) <= 1, let surface = webWindow?.holder else {
            cancelSurface(touches, with: event)
            rejected = true
            state = .failed
            return
        }
        guard let t = trackingTouch ?? touches.first else { return }
        if !forwarding {
            // Holding still long enough starts text selection in WebKit.
            if t.timestamp - startTime > 0.35 {
                cancelSurface(touches, with: event)
                rejected = true
                state = .failed
                return
            }
            let cur = t.location(in: surface)
            let dx = cur.x - startPoint.x
            let adx = abs(dx)
            let ady = abs(cur.y - startPoint.y)
            if adx < 5 && ady < 5 { return }
            let rtl = surface.effectiveUserInterfaceLayoutDirection == .rightToLeft
            let isEdgeBack = rtl
                ? (startPoint.x >= surface.bounds.width - 30 && dx < 0 && adx > ady * 1.15)
                : (startPoint.x <= 30 && dx > 0 && adx > ady * 1.15)
            // Leave non-edge horizontal scrolls (code blocks, tables) to WebKit.
            if !isEdgeBack && adx > ady * 1.15 {
                cancelSurface(touches, with: event)
                rejected = true
                state = .failed
                return
            }
            forwarding = true
            state = .began
            surface.touchesMoved(touches, with: event)
            return
        }
        state = .changed
        surface.touchesMoved(touches, with: event)
    }

    override func touchesEnded(_ touches: Set<UITouch>, with event: UIEvent) {
        super.touchesEnded(touches, with: event)
        if forwarding && downSent {
            downSent = false
            webWindow?.holder?.touchesEnded(touches, with: event)
            state = .ended
        } else {
            cancelSurface(touches, with: event)
            state = .failed
        }
    }

    override func touchesCancelled(_ touches: Set<UITouch>, with event: UIEvent) {
        super.touchesCancelled(touches, with: event)
        cancelSurface(touches, with: event)
        state = forwarding ? .cancelled : .failed
    }

    override func reset() {
        super.reset()
        if downSent, let t = trackingTouch {
            cancelSurface([t], with: nil)
        }
        forwarding = false
        rejected = false
        downSent = false
        trackingTouch = nil
    }

    func gestureRecognizer(_ g: UIGestureRecognizer, shouldRecognizeSimultaneouslyWith other: UIGestureRecognizer) -> Bool {
        if other is UIScreenEdgePanGestureRecognizer { return false }
        if other is UILongPressGestureRecognizer, other.state == .began || other.state == .changed { return false }
        return !rejected
    }
}

/// Forwards single-finger horizontal drags starting from the screen's back edge
/// (0..30pt LTR, width-30..width RTL) on a full-page embedded WKWebView to its
/// host SurfaceWindow so MyGo's Router interactive swipe-back works natively.
/// Taps, vertical scrolling, non-edge horizontal scrolling, and WebKit's own
/// back-forward swipe when history is available stay untouched.
private final class EdgeBackForwardRecognizer: UIGestureRecognizer, UIGestureRecognizerDelegate {
    private static let edgeReach: CGFloat = 30
    private weak var webWindow: WebWindow?
    private var forwarding = false
    private var rejected = false
    private var downSent = false
    private var isRTL = false
    private var startPoint = CGPoint.zero
    private weak var trackingTouch: UITouch?

    init(window: WebWindow) {
        webWindow = window
        super.init(target: nil, action: nil)
        cancelsTouchesInView = true
        delaysTouchesBegan = false
        delaysTouchesEnded = false
        delegate = self
    }

    private func cancelSurface(_ touches: Set<UITouch>, with event: UIEvent?) {
        guard downSent else { return }
        downSent = false
        if !touches.isEmpty { webWindow?.holder?.touchesCancelled(touches, with: event) }
    }

    override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent) {
        super.touchesBegan(touches, with: event)
        guard touches.count == 1, (event.allTouches?.count ?? 1) <= 1,
              let ww = webWindow, let surface = ww.holder, let t = touches.first else {
            cancelSurface(touches, with: event)
            rejected = true
            state = .failed
            return
        }
        // Let WebKit's own back-forward swipe win while the page has in-view back history.
        if ww.webView.allowsBackForwardNavigationGestures && ww.webView.canGoBack {
            rejected = true
            state = .failed
            return
        }
        let p = t.location(in: surface)
        let rtl = surface.effectiveUserInterfaceLayoutDirection == .rightToLeft
        let inEdge = rtl ? (p.x >= surface.bounds.width - Self.edgeReach) : (p.x <= Self.edgeReach)
        guard inEdge else {
            rejected = true
            state = .failed
            return
        }
        trackingTouch = t
        startPoint = p
        isRTL = rtl
        forwarding = false
        rejected = false
        downSent = true
        surface.touchesBegan(touches, with: event)
    }

    override func touchesMoved(_ touches: Set<UITouch>, with event: UIEvent) {
        super.touchesMoved(touches, with: event)
        if rejected { return }
        guard (event.allTouches?.count ?? 1) <= 1, let surface = webWindow?.holder else {
            cancelSurface(touches, with: event)
            rejected = true
            state = .failed
            return
        }
        guard let t = trackingTouch ?? touches.first else { return }
        if !forwarding {
            let cur = t.location(in: surface)
            let dx = cur.x - startPoint.x
            let dy = cur.y - startPoint.y
            let adx = abs(dx)
            let ady = abs(dy)
            if adx < 6 && ady < 6 { return }
            let towardBack = isRTL ? (dx < 0) : (dx > 0)
            if !towardBack || adx <= ady * 1.15 {
                cancelSurface(touches, with: event)
                rejected = true
                state = .failed
                return
            }
            forwarding = true
            state = .began
            surface.touchesMoved(touches, with: event)
            return
        }
        state = .changed
        surface.touchesMoved(touches, with: event)
    }

    override func touchesEnded(_ touches: Set<UITouch>, with event: UIEvent) {
        super.touchesEnded(touches, with: event)
        if forwarding && downSent {
            downSent = false
            webWindow?.holder?.touchesEnded(touches, with: event)
            state = .ended
        } else {
            cancelSurface(touches, with: event)
            state = .failed
        }
    }

    override func touchesCancelled(_ touches: Set<UITouch>, with event: UIEvent) {
        super.touchesCancelled(touches, with: event)
        cancelSurface(touches, with: event)
        state = forwarding ? .cancelled : .failed
    }

    override func reset() {
        super.reset()
        if downSent, let t = trackingTouch {
            cancelSurface([t], with: nil)
        }
        forwarding = false
        rejected = false
        downSent = false
        isRTL = false
        trackingTouch = nil
    }

    func gestureRecognizer(_ g: UIGestureRecognizer, shouldBeRequiredToFailBy other: UIGestureRecognizer) -> Bool {
        guard let wv = webWindow?.webView, other !== g else { return false }
        if other is UIScreenEdgePanGestureRecognizer || other is ScrollForwardRecognizer { return false }
        guard other is UIPanGestureRecognizer || other is UISwipeGestureRecognizer else { return false }
        guard let ov = other.view else { return false }
        return ov === wv || ov.isDescendant(of: wv)
    }

    func gestureRecognizer(_ g: UIGestureRecognizer, shouldRecognizeSimultaneouslyWith other: UIGestureRecognizer) -> Bool {
        if other is UIScreenEdgePanGestureRecognizer || other is ScrollForwardRecognizer { return false }
        if other is UILongPressGestureRecognizer, other.state == .began || other.state == .changed { return false }
        if let wv = webWindow?.webView,
           other is UIPanGestureRecognizer || other is UISwipeGestureRecognizer,
           let ov = other.view, ov === wv || ov.isDescendant(of: wv) {
            return false
        }
        return !rejected
    }
}

/// The handler of the bridge's messages, apart from the window, which
/// WebKit's user content controller keeps.
private final class MessageHandler: NSObject, WKScriptMessageHandler {
    weak var window: WebWindow?

    func userContentController(_ ucc: WKUserContentController, didReceive message: WKScriptMessage) {
        guard message.frameInfo.isMainFrame, let text = message.body as? String else { return }
        window?.message(text)
    }
}

/// The handler of the app's schemes: their requests go to Go, which
/// answers them with SchemeRespond, SchemeData and SchemeFinish.
final class SchemeHandler: NSObject, WKURLSchemeHandler {
    static let shared = SchemeHandler()
    private static var tasks: [Int: WKURLSchemeTask] = [:]
    private static var urls: [Int: URL] = [:]
    private static var next = 0

    func webView(_ webView: WKWebView, start task: WKURLSchemeTask) {
        SchemeHandler.next += 1
        let req = SchemeHandler.next
        SchemeHandler.tasks[req] = task
        SchemeHandler.urls[req] = task.request.url
        let window = Host.shared.windows.values.first { ($0 as? WebWindow)?.webView === webView }
        var header: [String] = []
        for (k, v) in task.request.allHTTPHeaderFields ?? [:] { header += [k, v] }
        var body: [UInt8] = []
        var hasBody = false
        if let data = task.request.httpBody {
            body = Array(data)
            hasBody = true
        } else if let stream = task.request.httpBodyStream {
            stream.open()
            var buf = [UInt8](repeating: 0, count: 65536)
            while stream.hasBytesAvailable {
                let n = stream.read(&buf, maxLength: buf.count)
                if n <= 0 { break }
                body += buf[0..<n]
            }
            stream.close()
            hasBody = true
        }
        Go.send(Event.schemeRequest(id: window?.id ?? 0, req: req, method: task.request.httpMethod ?? "GET",
                                    url: task.request.url?.absoluteString ?? "", header: header, body: body, hasBody: hasBody))
    }

    func webView(_ webView: WKWebView, stop task: WKURLSchemeTask) {
        guard let req = SchemeHandler.tasks.first(where: { $0.value === task })?.key else { return }
        SchemeHandler.tasks[req] = nil
        SchemeHandler.urls[req] = nil
        Go.send(Event.schemeCancel(req: req))
    }

    static func respond(_ c: SchemeRespondCall) {
        guard let task = tasks[c.req], let url = urls[c.req] else { return }
        var fields: [String: String] = [:]
        var i = 0
        while i + 1 < c.header.count {
            let k = c.header[i], v = c.header[i + 1]
            fields[k] = fields[k].map { $0 + ", " + v } ?? v
            i += 2
        }
        if let r = HTTPURLResponse(url: url, statusCode: c.status, httpVersion: "HTTP/1.1", headerFields: fields) {
            task.didReceive(r)
        }
    }

    static func data(_ c: SchemeDataCall) { tasks[c.req]?.didReceive(Data(c.data)) }

    static func finish(_ req: Int) {
        tasks.removeValue(forKey: req)?.didFinish()
        urls[req] = nil
    }

    static func fail(_ req: Int, _ message: String) {
        tasks.removeValue(forKey: req)?.didFailWithError(NSError(domain: "mygo", code: 1, userInfo: [NSLocalizedDescriptionKey: message]))
        urls[req] = nil
    }
}
