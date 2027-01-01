// The calls Go makes of the host (HostCalls), on the main thread.

import UIKit
import ImageIO
import WebKit
import UserNotifications
import UniformTypeIdentifiers
import Security
import LocalAuthentication
import Network

final class Host: NSObject, HostCalls, UNUserNotificationCenterDelegate, UIDocumentPickerDelegate {
    static let shared = Host()

    let root = RootViewController()
    var window: UIWindow?
    var appearanceStyle: UIUserInterfaceStyle = .unspecified
    var windows: [Int: HostWindow] = [:]
    /// The windows on screen, the one in front last.
    var pickers: [UIDocumentPickerViewController: Int] = [:]
    private final class ActionSheetDismissProxy: NSObject, UIPopoverPresentationControllerDelegate {
        let onDismiss: () -> Void
        init(onDismiss: @escaping () -> Void) { self.onDismiss = onDismiss }
        func presentationControllerDidDismiss(_ presentationController: UIPresentationController) {
            onDismiss()
        }
    }
    private var actionSheetDelegates: [Int: ActionSheetDismissProxy] = [:]
    private struct PasteSnapshot {
        let text: String
        let hasText: Bool
        let png: [UInt8]
    }
    private var pasteSnapshot: PasteSnapshot?

    /// The view controller to present over: the root, or what it presents.
    var presenter: UIViewController {
        // Over the window the user is in, which an iPad may have several of.
        let active = UIApplication.shared.connectedScenes.lazy
            .compactMap { $0 as? UIWindowScene }
            .first { $0.activationState == .foregroundActive }
        var vc: UIViewController = active?.keyWindow?.rootViewController ?? root
        while let p = vc.presentedViewController { vc = p }
        return vc
    }

    /// Whether a presentation is on its way. A picker drawn by another process
    /// is nobody's presentedViewController until that process is ready, which
    /// may take seconds.
    private(set) var presenting = false

    /// Presents over what shows, once what shows stops coming or going (ten
    /// seconds at most): UIKit only logs a presentation it refuses, whose
    /// answer would never come.
    func present(_ vc: UIViewController, tries: Int = 200, then done: (() -> Void)? = nil) {
        let top = presenter
        if (presenting || top.isBeingDismissed || top.isBeingPresented) && tries > 0 {
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.05) { self.present(vc, tries: tries - 1, then: done) }
            return
        }
        presenting = top.viewIfLoaded?.window != nil // or UIKit refuses it
        top.present(vc, animated: true) {
            self.presenting = false
            done?()
        }
    }

    func timeZone() -> TimeZoneReply {
        var r = TimeZoneReply()
        r.id = TimeZone.current.identifier
        return r
    }

    func firstFrame(_ c: FirstFrameCall) {} // iOS's launch screen goes by itself

    func appInfo() -> AppInfoReply {
        var r = AppInfoReply()
        r.background = UIApplication.shared.applicationState == .background // the system started it for a task
        let b = Bundle.main
        r.name = (b.object(forInfoDictionaryKey: "CFBundleDisplayName") ?? b.object(forInfoDictionaryKey: "CFBundleName")) as? String ?? ""
        r.version = b.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? ""
        r.identifier = b.bundleIdentifier ?? ""
        let fm = FileManager.default
        r.filesDir = fm.urls(for: .applicationSupportDirectory, in: .userDomainMask).first?.path ?? ""
        r.cacheDir = fm.urls(for: .cachesDirectory, in: .userDomainMask).first?.path ?? ""
        r.tempDir = NSTemporaryDirectory()
        r.documentsDir = fm.urls(for: .documentDirectory, in: .userDomainMask).first?.path ?? ""
        r.resourcesDir = b.resourcePath ?? ""
        r.languages = Locale.preferredLanguages
        r.regionLocale = Locale.current.identifier
        r.firstWeekday = Calendar.current.firstWeekday - 1
        let j = DateFormatter.dateFormat(fromTemplate: "j", options: 0, locale: .current) ?? ""
        r.hourCycle = j.contains("a") ? 12 : 24
        r.system = UIDevice.current.systemName
        r.systemVersion = UIDevice.current.systemVersion
        r.model = UIDevice.current.model
        // iOS does not say: what the app kept goes if it was force-quit, which
        // the system tells by the scene's session not coming back.
        r.restoring = true
        return r
    }

    func theme() -> ThemeReply {
        var r = ThemeReply()
        let traits = window?.traitCollection ?? root.traitCollection
        r.dark = traits.userInterfaceStyle == .dark
        r.accent = (window?.tintColor ?? .systemBlue).resolvedColor(with: traits).rgba
        r.reduceMotion = UIAccessibility.isReduceMotionEnabled
        r.reduceTransparency = UIAccessibility.isReduceTransparencyEnabled
        r.increaseContrast = UIAccessibility.isDarkerSystemColorsEnabled
        r.textScale = Double(UIFontMetrics.default.scaledValue(for: 17) / 17)
        r.touchscreen = true
        r.mouse = pointerSeen
        return r
    }

    /// Whether a mouse, a trackpad or a pen hovered over native UI since the
    /// app started. UIKit does not say whether one is connected, and
    /// GameController, which knows of mice, would load in every app.
    private var pointerSeen = false

    func sawPointer() {
        if pointerSeen { return }
        pointerSeen = true
        Go.send(Event.themeChanged())
    }

    func setAppearance(_ c: SetAppearanceCall) {
        let style: UIUserInterfaceStyle = c.source == "dark" ? .dark : c.source == "light" ? .light : .unspecified
        appearanceStyle = style
        window?.overrideUserInterfaceStyle = style
        for scene in UIApplication.shared.connectedScenes {
            if let ws = scene as? UIWindowScene {
                for w in ws.windows { w.overrideUserInterfaceStyle = style }
            }
        }
        for w in windows.values {
            if let sw = w as? SurfaceWindow, sw.isFirstResponder {
                sw.reloadInputViews()
            }
        }
    }

    func screen() -> ScreenReply {
        var r = ScreenReply()
        let s = window?.windowScene?.screen ?? UIScreen.main
        r.width = Double(s.bounds.width)
        r.height = Double(s.bounds.height)
        r.scale = Double(s.scale)
        return r
    }

    func log(_ c: LogCall) { NSLog("%@", c.line) }

    // Windows.

    func createWindow(_ c: CreateWindowCall) -> CreateWindowReply {
        var r = CreateWindowReply()
        let w: HostWindow
        if c.surface {
            let s = SurfaceWindow(id: c.id)
            r.layer = Int(bitPattern: Unmanaged.passUnretained(s.drawHost).toOpaque())
            w = s
        } else if !c.viewType.isEmpty {
            guard let v = PluginHost.makeView(c.viewType, id: c.id, args: c.viewArgs) else {
                r.error = "mygo: no view \(c.viewType) in this app"
                return r
            }
            w = PluginViewWindow(id: c.id, view: v)
        } else if DataStores.store(c.store) == nil {
            r.error = "mygo: cannot create window: its session's store is closed"
            return r
        } else {
            w = WebWindow(id: c.id, c)
        }
        if c.hasBackground { w.setBackground(UIColor(rgba: c.background)) }
        w.ownScene = c.ownScene && Scenes.available
        windows[c.id] = w
        if c.parent != 0 { surface(c.parent)?.hold(w) }
        return r
    }

    func placeViews(_ c: PlaceViewsCall) { surface(c.id)?.placeViews(c.places) }
    func placeNativeMenus(_ c: PlaceNativeMenusCall) { surface(c.id)?.placeNativeMenus(c.menus) }
    func placeNativeQuickInputs(_ c: PlaceNativeQuickInputsCall) { surface(c.id)?.placeNativeQuickInputs(c.inputs) }
    func placeNativeTabDocks(_ c: PlaceNativeTabDocksCall) { surface(c.id)?.placeNativeTabDocks(c.docks) }

    func showWindow(_ c: ShowWindowCall) {
        guard let w = windows[c.id] else { return }
        if w.ownScene {
            Scenes.open(w)
            return
        }
        Navigation.shared.show(w)
        w.reportSize()
    }

    func hideWindow(_ c: HideWindowCall) {
        guard let w = windows[c.id] else { return }
        if w.ownScene {
            Scenes.close(w.id)
            return
        }
        Navigation.shared.hide(w)
    }

    func closeWindow(_ c: CloseWindowCall) {
        guard let w = windows.removeValue(forKey: c.id) else { return }
        if let holder = w.holder {
            holder.release(w)
            w.close()
            return
        }
        if w.ownScene { Scenes.close(w.id) }
        Navigation.shared.hide(w)
        Navigation.shared.forget(w)
        w.close()
    }

    func setTitle(_ c: SetTitleCall) { windows[c.id].map { Navigation.shared.controller($0).title = c.title } }
    func createTabs(_ c: CreateTabsCall) { Navigation.shared.createTabs(c.id) }
    func addTab(_ c: AddTabCall) {
        guard let w = windows[c.window] else { return }
        Navigation.shared.addTab(c.id, w, title: c.title, symbol: c.symbol, icon: c.icon)
    }
    func showTabs(_ c: ShowTabsCall) { Navigation.shared.showTabs(c.id) }
    func selectTab(_ c: SelectTabCall) { Navigation.shared.tabs[c.id]?.selectedIndex = c.index }
    func setTabBadge(_ c: SetTabBadgeCall) {
        Navigation.shared.tabs[c.id]?.viewControllers?[safe: c.index]?.tabBarItem.badgeValue = c.badge.isEmpty ? nil : c.badge
    }
    func setTabTitle(_ c: SetTabTitleCall) {
        Navigation.shared.setTabTitle(c.id, index: c.index, title: c.title)
    }
    func closeTabs(_ c: CloseTabsCall) { Navigation.shared.closeTabs(c.id) }
    func pushWindow(_ c: PushWindowCall) {
        guard let p = windows[c.parent], let w = windows[c.child] else { return }
        Navigation.shared.push(w, over: p, title: c.title, animated: c.animated, hideTabs: c.hideTabs)
    }
    func setStack(_ c: SetStackCall) -> SetStackReply {
        if let w = windows[c.id] {
            Navigation.shared.setStack(w, titles: c.titles, keys: c.keys, hideTabs: c.hideTabs, preventPop: c.preventPop)
        }
        return SetStackReply()
    }
    func stackShown(_ c: StackShownCall) { windows[c.id].map { Navigation.shared.stackShown($0) } }
    func setTitleScroll(_ c: SetTitleScrollCall) {
        if let w = windows[c.id] { Navigation.shared.setTitleScroll(w, y: c.y) }
    }
    func popWindow(_ c: PopWindowCall) {
        guard let w = windows[c.id] else { return }
        Navigation.shared.pop(w, animated: c.animated)
    }
    func presentSheet(_ c: PresentSheetCall) {
        guard let p = windows[c.parent], let w = windows[c.child] else { return }
        Navigation.shared.presentSheet(w, over: p, detents: c.detents, noGrabber: c.noGrabber,
                                       noDismiss: c.noDismiss, cornerRadius: c.cornerRadius,
                                       undimmedUpTo: c.undimmedUpTo, animated: c.animated)
    }
    func dismissSheet(_ c: DismissSheetCall) {
        guard let w = windows[c.id] else { return }
        Navigation.shared.dismissSheet(w, animated: c.animated)
    }
    func setSheetDetent(_ c: SetSheetDetentCall) {
        guard let w = windows[c.id] else { return }
        Navigation.shared.setSheetDetent(w, index: c.index, animated: c.animated)
    }

    func setBackground(_ c: SetBackgroundCall) { windows[c.id]?.setBackground(UIColor(rgba: c.color)) }
    func focus(_ c: FocusCall) { windows[c.id]?.focus() }

    // Pages.

    func web(_ id: Int) -> WebWindow? { windows[id] as? WebWindow }

    func loadURL(_ c: LoadURLCall) { web(c.id)?.load(c.url) }
    func loadHTML(_ c: LoadHTMLCall) { web(c.id)?.loadHTML(c.html, base: c.baseURL) }
    func reload(_ c: ReloadCall) {
        if c.ignoreCache { web(c.id)?.webView.reloadFromOrigin() } else { web(c.id)?.webView.reload() }
    }
    func stopLoading(_ c: StopLoadingCall) { web(c.id)?.webView.stopLoading() }
    func goBack(_ c: GoBackCall) { web(c.id)?.webView.goBack() }
    func goForward(_ c: GoForwardCall) { web(c.id)?.webView.goForward() }
    func eval(_ c: EvalCall) { web(c.id)?.webView.evaluateJavaScript(c.js, completionHandler: nil) }

    func callAsync(_ c: CallAsyncCall) {
        guard let w = web(c.id) else {
            Go.send(Event.asyncResult(req: c.req, result: "", error: "mygo: the window is closed"))
            return
        }
        w.webView.callAsyncJavaScript(c.body, arguments: [:], in: nil, in: .page) { result in
            switch result {
            case .success(let v):
                Go.send(Event.asyncResult(req: c.req, result: (v as? String) ?? "", error: ""))
            case .failure(let e):
                // The exception's own message, as "SyntaxError: …", which Eval
                // looks for to run a script of statements as a function body;
                // the description is WebKit's "A JavaScript exception occurred".
                let msg = (e as NSError).userInfo["WKJavaScriptExceptionMessage"] as? String
                Go.send(Event.asyncResult(req: c.req, result: "", error: msg ?? e.localizedDescription))
            }
        }
    }

    func setZoom(_ c: SetZoomCall) { web(c.id)?.webView.pageZoom = CGFloat(c.factor) }
    func setUserAgent(_ c: SetUserAgentCall) { web(c.id)?.webView.customUserAgent = c.userAgent.isEmpty ? nil : c.userAgent }
    func setUserScripts(_ c: SetUserScriptsCall) { web(c.id)?.setScripts(c.scripts, c.scriptFlags) }

    func capturePage(_ c: CapturePageCall) {
        guard let w = web(c.id) else {
            Go.send(Event.captured(req: c.req, png: [], error: "mygo: the window is closed"))
            return
        }
        w.webView.takeSnapshot(with: nil) { image, error in
            if let png = image?.pngData() {
                Go.send(Event.captured(req: c.req, png: Array(png), error: ""))
            } else {
                Go.send(Event.captured(req: c.req, png: [], error: error?.localizedDescription ?? "mygo: no snapshot"))
            }
        }
    }

    func userAgent(_ c: UserAgentCall) -> UserAgentReply {
        var r = UserAgentReply()
        r.userAgent = web(c.id)?.userAgent ?? ""
        return r
    }

    func schemeRespond(_ c: SchemeRespondCall) { SchemeHandler.respond(c) }
    func schemeData(_ c: SchemeDataCall) { SchemeHandler.data(c) }
    func schemeFinish(_ c: SchemeFinishCall) { SchemeHandler.finish(c.req) }
    func schemeFail(_ c: SchemeFailCall) { SchemeHandler.fail(c.req, c.message) }

    // Dialogs.

    func messageBox(_ c: MessageBoxCall) {
        let title = c.title.isEmpty ? c.message : c.title
        var message = c.title.isEmpty ? c.detail : c.message
        if !c.title.isEmpty, !c.detail.isEmpty { message += "\n\n" + c.detail }
        let a = UIAlertController(title: title, message: message.isEmpty ? nil : message, preferredStyle: .alert)
        for (i, label) in c.buttons.enumerated() {
            let style: UIAlertAction.Style = i == c.cancelID && c.buttons.count > 1 ? .cancel : .default
            let action = UIAlertAction(title: label, style: style) { _ in
                Go.send(Event.messageBoxResult(req: c.req, response: i))
            }
            a.addAction(action)
            if i == c.defaultID { a.preferredAction = action }
        }
        present(a)
    }

    func openFiles(_ c: OpenFilesCall) {
        // UTType knows no wildcards.
        let kinds: [String: UTType] = ["image/*": .image, "audio/*": .audio, "video/*": .movie, "text/*": .text, "font/*": .font]
        var types = c.extensions.compactMap { UTType(filenameExtension: $0) }
        types += c.mimeTypes.compactMap { kinds[$0] ?? UTType(mimeType: $0) }
        if c.directories { types = [.folder] } else if types.isEmpty { types = [.item] }
        let p = UIDocumentPickerViewController(forOpeningContentTypes: types, asCopy: !c.directories)
        p.allowsMultipleSelection = c.multiple
        p.delegate = self
        pickers[p] = c.req
        present(p)
    }

    func documentPicker(_ p: UIDocumentPickerViewController, didPickDocumentsAt urls: [URL]) {
        guard let req = pickers.removeValue(forKey: p) else { return }
        for u in urls where !u.isFileURL || u.hasDirectoryPath { _ = u.startAccessingSecurityScopedResource() }
        Go.send(Event.filesResult(req: req, paths: urls.map { $0.path }, error: ""))
    }

    func documentPickerWasCancelled(_ p: UIDocumentPickerViewController) {
        guard let req = pickers.removeValue(forKey: p) else { return }
        Go.send(Event.filesResult(req: req, paths: [], error: ""))
    }

    func shareFile(_ c: ShareFileCall) {
        let vc = UIActivityViewController(activityItems: [URL(fileURLWithPath: c.path)], applicationActivities: nil)
        vc.popoverPresentationController?.sourceView = root.view
        vc.popoverPresentationController?.sourceRect = CGRect(x: root.view.bounds.midX, y: root.view.bounds.midY, width: 0, height: 0)
        present(vc)
    }

    // The system.

    static let imagePasteboardTypes: [String] = [
        UTType.png.identifier,
        UTType.jpeg.identifier,
        "public.heic",
        "public.heif",
        UTType.gif.identifier,
        UTType.webP.identifier,
        "org.webmproject.webp",
        UTType.tiff.identifier,
        UTType.bmp.identifier,
        UTType.image.identifier,
    ]

    /// Combined image + plain-text UTTypes declared on SurfaceWindow's UIPasteConfiguration so
    /// iOS 16+ keyboard predictive paste bar ("拷贝的图片"), UIPasteControl, and item-provider
    /// paste all deliver copied images alongside normal text paste.
    static let pasteTypeIdentifiers: [String] = {
        var seen = Set<String>()
        var out: [String] = []
        func add(_ id: String) {
            if seen.insert(id).inserted { out.append(id) }
        }
        add(UTType.image.identifier)
        for id in imagePasteboardTypes { add(id) }
        for id in UIImage.readableTypeIdentifiersForItemProvider { add(id) }
        for id in NSString.readableTypeIdentifiersForItemProvider { add(id) }
        for t in [UTType.utf8PlainText, .plainText, .text, .url] { add(t.identifier) }
        return out
    }()

    static func isImageTypeIdentifier(_ identifier: String) -> Bool {
        guard let t = UTType(identifier) else { return false }
        return t.conforms(to: .image)
    }

    static func preferredImageTypeIdentifier(in identifiers: [String]) -> String? {
        for preferred in imagePasteboardTypes {
            if identifiers.contains(preferred) { return preferred }
        }
        return identifiers.first(where: isImageTypeIdentifier)
    }

    static func hasImageProvider(_ provider: NSItemProvider) -> Bool {
        provider.hasItemConformingToTypeIdentifier(UTType.image.identifier)
            || provider.registeredTypeIdentifiers.contains(where: isImageTypeIdentifier)
            || provider.canLoadObject(ofClass: UIImage.self)
    }

    static func hasClipboardImage(_ pb: UIPasteboard = .general) -> Bool {
        if pb.hasImages { return true }
        if pb.contains(pasteboardTypes: imagePasteboardTypes) { return true }
        return pb.types.contains(where: isImageTypeIdentifier)
    }

    enum RawClipboardImage {
        case data(Data, String)
        case uiImage(UIImage)
        case fileURL(URL)
    }

    private static func isValidPNG(_ data: Data) -> Bool {
        data.count >= 8 && data.starts(with: [0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A])
    }

    private static func pngDataNormalized(_ img: UIImage) -> Data? {
        if img.imageOrientation == .up {
            return img.pngData()
        }
        let format = UIGraphicsImageRendererFormat()
        format.scale = img.scale
        let renderer = UIGraphicsImageRenderer(size: img.size, format: format)
        let normalized = renderer.image { _ in
            img.draw(in: CGRect(origin: .zero, size: img.size))
        }
        return normalized.pngData()
    }

    private static func decodeToPNG(_ data: Data, typeIdentifier: String) -> Data? {
        guard !data.isEmpty else { return nil }
        if typeIdentifier == UTType.png.identifier && isValidPNG(data) {
            return data
        }
        if isValidPNG(data) {
            return data
        }
        // Fast hardware-assisted ImageIO decode + PNG encode (avoids UIGraphicsImageRenderer main-thread stalls).
        if let src = CGImageSourceCreateWithData(data as CFData, nil),
           let cgImg = CGImageSourceCreateImageAtIndex(src, 0, nil) {
            let props = CGImageSourceCopyPropertiesAtIndex(src, 0, nil) as? [CFString: Any]
            let orient = props?[kCGImagePropertyOrientation] as? UInt32 ?? 1
            if orient == 1 {
                let out = NSMutableData()
                if let dst = CGImageDestinationCreateWithData(out, UTType.png.identifier as CFString, 1, nil) {
                    CGImageDestinationAddImage(dst, cgImg, nil)
                    if CGImageDestinationFinalize(dst), out.length > 0 {
                        return out as Data
                    }
                }
            }
        }
        if let img = UIImage(data: data), let png = pngDataNormalized(img), !png.isEmpty {
            return png
        }
        return nil
    }

    /// Captures the raw clipboard image payload synchronously inside UIKit's authorized paste(_:)
    /// callback without decoding or PNG-transcoding on the main thread.
    static func captureRawClipboardImage(_ pb: UIPasteboard = .general) -> RawClipboardImage? {
        let count = pb.numberOfItems
        if count > 0, let itemTypes = pb.types(forItemSet: IndexSet(integersIn: 0..<count)) {
            for (index, types) in itemTypes.enumerated() {
                guard let imageType = preferredImageTypeIdentifier(in: types) else { continue }
                let set = IndexSet(integer: index)
                if let data = pb.data(forPasteboardType: imageType, inItemSet: set)?.first, !data.isEmpty {
                    return .data(data, imageType)
                }
                if let val = pb.values(forPasteboardType: imageType, inItemSet: set)?.first {
                    if let img = val as? UIImage {
                        return .uiImage(img)
                    }
                    if let data = val as? Data, !data.isEmpty {
                        return .data(data, imageType)
                    }
                }
            }
        }
        if let rawPNG = pb.data(forPasteboardType: UTType.png.identifier), !rawPNG.isEmpty {
            return .data(rawPNG, UTType.png.identifier)
        }
        if pb.hasImages, let img = pb.image {
            return .uiImage(img)
        }
        if let img = pb.images?.first {
            return .uiImage(img)
        }
        for t in imagePasteboardTypes {
            if let data = pb.data(forPasteboardType: t), !data.isEmpty {
                return .data(data, t)
            }
        }
        for item in pb.items {
            for (k, v) in item {
                if let img = v as? UIImage {
                    return .uiImage(img)
                }
                if isImageTypeIdentifier(k), let data = v as? Data, !data.isEmpty {
                    return .data(data, k)
                }
                if let u = v as? URL, u.isFileURL {
                    return .fileURL(u)
                }
            }
        }
        return nil
    }

    static func transcodeRawClipboardImageToPNG(_ raw: RawClipboardImage) -> Data? {
        switch raw {
        case .data(let data, let typeId):
            return decodeToPNG(data, typeIdentifier: typeId)
        case .uiImage(let img):
            return pngDataNormalized(img)
        case .fileURL(let u):
            guard let data = try? Data(contentsOf: u) else { return nil }
            return decodeToPNG(data, typeIdentifier: UTType.image.identifier)
        }
    }

    /// Loads the first image payload from NSItemProviders (iOS keyboard bar / paste(itemProviders:))
    /// as normalized PNG bytes, preferring raw data representations before UIImage fallback.
    static func loadFirstImagePNG(from providers: [NSItemProvider], completion: @escaping (Data?) -> Void) {
        let imageProviders = providers.filter(hasImageProvider)
        func tryAt(_ idx: Int) {
            guard idx < imageProviders.count else {
                DispatchQueue.main.async { completion(nil) }
                return
            }
            let provider = imageProviders[idx]
            let fallbackUIImage = {
                guard provider.canLoadObject(ofClass: UIImage.self) else {
                    tryAt(idx + 1)
                    return
                }
                _ = provider.loadObject(ofClass: UIImage.self) { object, _ in
                    let png = (object as? UIImage).flatMap { pngDataNormalized($0) }
                    if let png, !png.isEmpty {
                        DispatchQueue.main.async { completion(png) }
                    } else {
                        tryAt(idx + 1)
                    }
                }
            }
            if let typeId = preferredImageTypeIdentifier(in: provider.registeredTypeIdentifiers)
                ?? (provider.hasItemConformingToTypeIdentifier(UTType.image.identifier) ? UTType.image.identifier : nil) {
                _ = provider.loadDataRepresentation(forTypeIdentifier: typeId) { data, _ in
                    if let data, let png = decodeToPNG(data, typeIdentifier: typeId) {
                        DispatchQueue.main.async { completion(png) }
                    } else {
                        fallbackUIImage()
                    }
                }
            } else {
                fallbackUIImage()
            }
        }
        tryAt(0)
    }

    static func readClipboardImagePNG(_ pb: UIPasteboard = .general) -> Data? {
        guard let raw = captureRawClipboardImage(pb) else { return nil }
        return transcodeRawClipboardImageToPNG(raw)
    }

    func withPasteSnapshot(text: String, png: [UInt8], _ body: () -> Void) {
        let prev = pasteSnapshot
        pasteSnapshot = PasteSnapshot(text: text, hasText: !text.isEmpty, png: png)
        defer { pasteSnapshot = prev }
        body()
    }

    /// Captures UIPasteboard synchronously inside UIKit's system-authorized paste(_:) callback
    /// (preserving iOS 16+ silent paste without triggering "Allow Paste"), then offloads any
    /// image transcoding or large-buffer copy to a background queue so the UI thread never stalls.
    func capturePasteSnapshotAsync(_ deliver: @escaping () -> Void) {
        let pb = UIPasteboard.general
        var text = ""
        if pb.hasStrings, let s = pb.string, !s.isEmpty {
            text = s
        } else if pb.hasURLs, let u = pb.url?.absoluteString, !u.isEmpty {
            text = u
        }
        let rawImage: RawClipboardImage? = Self.hasClipboardImage(pb) ? Self.captureRawClipboardImage(pb) : nil
        guard let rawImage else {
            withPasteSnapshot(text: text, png: [], deliver)
            return
        }
        // Small already-encoded PNGs (< 1 MiB) deliver inline with zero extra hop.
        if case .data(let d, let typeId) = rawImage,
           typeId == UTType.png.identifier,
           d.count <= 1_048_576,
           Self.isValidPNG(d) {
            withPasteSnapshot(text: text, png: Array(d), deliver)
            return
        }
        // Heavy decode/transcode/copy runs off the main thread so editMenu dismiss & typing stay 120fps.
        DispatchQueue.global(qos: .userInitiated).async { [weak self] in
            let pngBytes: [UInt8]
            if let png = Self.transcodeRawClipboardImageToPNG(rawImage), !png.isEmpty {
                pngBytes = Array(png)
            } else {
                pngBytes = []
            }
            DispatchQueue.main.async {
                guard let self else { return }
                self.withPasteSnapshot(text: text, png: pngBytes, deliver)
            }
        }
    }

    func withPasteSnapshot(_ body: () -> Void) {
        let pb = UIPasteboard.general
        var text = ""
        if pb.hasStrings, let s = pb.string, !s.isEmpty {
            text = s
        } else if pb.hasURLs, let u = pb.url?.absoluteString, !u.isEmpty {
            text = u
        }
        var png: [UInt8] = []
        if Self.hasClipboardImage(pb), let data = Self.readClipboardImagePNG(pb) {
            png = Array(data)
        }
        withPasteSnapshot(text: text, png: png, body)
    }

    func clipboardText() -> ClipboardTextReply {
        var r = ClipboardTextReply()
        if let snap = pasteSnapshot {
            r.text = snap.text
            r.ok = snap.hasText
            return r
        }
        let pb = UIPasteboard.general
        if pb.hasStrings {
            r.text = pb.string ?? ""
            r.ok = !r.text.isEmpty
        } else if pb.hasURLs {
            r.text = pb.url?.absoluteString ?? ""
            r.ok = !r.text.isEmpty
        }
        return r
    }

    func setClipboardText(_ c: SetClipboardTextCall) { UIPasteboard.general.string = c.text }

    func openURL(_ c: OpenURLCall) -> OpenURLReply {
        var r = OpenURLReply()
        guard let u = URL(string: c.url) else { return r }
        UIApplication.shared.open(u)
        r.ok = true
        return r
    }

    func secretQuery(_ service: String, _ account: String) -> [String: Any] {
        [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: service, kSecAttrAccount as String: account]
    }

    /// Reads a secret with ctx, which may ask the user: on another thread
    /// than the UI one, as SecItemCopyMatching waits for them.
    static func secretRead(_ query: [String: Any], _ ctx: LAContext) -> (status: OSStatus, value: [UInt8], found: Bool, error: String, code: Int) {
        var q = query
        q[kSecReturnData as String] = true
        q[kSecMatchLimit as String] = kSecMatchLimitOne
        q[kSecUseAuthenticationContext as String] = ctx
        var out: CFTypeRef?
        let status = SecItemCopyMatching(q as CFDictionary, &out)
        switch status {
        case errSecSuccess:
            return (status, Array((out as? Data) ?? Data()), true, "", 0)
        case errSecItemNotFound:
            // An item whose biometry changed is there, but can't be read.
            var a = query
            a[kSecReturnAttributes as String] = true
            let noUI = LAContext()
            noUI.interactionNotAllowed = true
            a[kSecUseAuthenticationContext as String] = noUI
            if SecItemCopyMatching(a as CFDictionary, nil) == errSecSuccess {
                return (status, [], false, "", 2)
            }
            return (status, [], false, "", 0)
        case errSecUserCanceled:
            return (status, [], false, "", 1)
        default:
            return (status, [], false, "mygo: keychain error \(status)", 0)
        }
    }

    func secretGet(_ c: SecretGetCall) -> SecretGetReply {
        var r = SecretGetReply()
        let q = secretQuery(c.service, c.account)
        // What would ask the user fails here, rather than wait on the UI
        // thread, and is asked on another, answered by SecretResult.
        let noUI = LAContext()
        noUI.interactionNotAllowed = true
        let got = Host.secretRead(q, noUI)
        if got.status == errSecInteractionNotAllowed {
            r.pending = true
            let req = c.req, prompt = c.prompt
            DispatchQueue.global(qos: .userInitiated).async {
                let ctx = LAContext()
                if !prompt.isEmpty { ctx.localizedReason = prompt }
                let got = Host.secretRead(q, ctx)
                Go.send(Event.secretResult(req: req, value: got.value, found: got.found, error: got.error, code: got.code))
            }
            return r
        }
        (r.value, r.found, r.error, r.code) = (got.value, got.found, got.error, got.code)
        return r
    }

    func secretSet(_ c: SecretSetCall) -> SecretSetReply {
        var r = SecretSetReply()
        let q = secretQuery(c.service, c.account)
        if c.presence == 0 {
            let attrs: [String: Any] = [kSecValueData as String: Data(c.value),
                                        kSecAttrAccessible as String: c.thisDeviceOnly ? kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly : kSecAttrAccessibleAfterFirstUnlock]
            // An item with a presence fails to update rather than ask the
            // user, and is replaced: it can't take another accessibility.
            var u = q
            let noUI = LAContext()
            noUI.interactionNotAllowed = true
            u[kSecUseAuthenticationContext as String] = noUI
            var status = SecItemUpdate(u as CFDictionary, attrs as CFDictionary)
            // The same status for any item while the device is locked
            // (before its first unlock): there nothing is replaced.
            if (status == errSecInteractionNotAllowed || status == errSecAuthFailed) && UIApplication.shared.isProtectedDataAvailable {
                status = SecItemDelete(q as CFDictionary)
                if status == errSecSuccess { status = errSecItemNotFound }
            }
            if status == errSecItemNotFound {
                status = SecItemAdd(q.merging(attrs) { $1 } as CFDictionary, nil)
            }
            if status != errSecSuccess { r.error = "mygo: keychain error \(status)" }
            return r
        }
        // What would make the add fail is checked before the item it
        // replaces goes.
        guard UIApplication.shared.isProtectedDataAvailable else {
            r.error = "mygo: keychain: a secret of the user's presence is stored while the device is unlocked"
            return r
        }
        var laErr: NSError?
        guard LAContext().canEvaluatePolicy(c.presence == 2 ? .deviceOwnerAuthenticationWithBiometrics : .deviceOwnerAuthentication, error: &laErr) else {
            r.error = "mygo: keychain: the device can't confirm the user: \(laErr?.localizedDescription ?? "")"
            return r
        }
        var e: Unmanaged<CFError>?
        guard let ac = SecAccessControlCreateWithFlags(nil, kSecAttrAccessibleWhenUnlockedThisDeviceOnly,
                                                       c.presence == 2 ? .biometryCurrentSet : .userPresence, &e) else {
            r.error = "mygo: keychain: \(e?.takeRetainedValue().localizedDescription ?? "cannot create the access control")"
            return r
        }
        let attrs: [String: Any] = [kSecValueData as String: Data(c.value), kSecAttrAccessControl as String: ac]
        // A new item: an update keeps the item's access control, and asks
        // the user to change one that has a presence. Deleting asks no one.
        var status = SecItemDelete(q as CFDictionary)
        if status == errSecSuccess || status == errSecItemNotFound {
            status = SecItemAdd(q.merging(attrs) { $1 } as CFDictionary, nil)
        }
        if status != errSecSuccess { r.error = "mygo: keychain error \(status)" }
        return r
    }

    func secretDelete(_ c: SecretDeleteCall) -> SecretDeleteReply {
        var r = SecretDeleteReply()
        let status = SecItemDelete(secretQuery(c.service, c.account) as CFDictionary)
        if status != errSecSuccess, status != errSecItemNotFound { r.error = "mygo: keychain error \(status)" }
        return r
    }

    func notify(_ c: NotifyCall) {
        let center = UNUserNotificationCenter.current()
        center.requestAuthorization(options: [.alert, .sound, .badge]) { granted, error in
            guard granted else {
                Go.send(Event.notifyDone(req: c.req, error: error?.localizedDescription ?? "mygo: notifications are not allowed"))
                return
            }
            let content = UNMutableNotificationContent()
            content.title = c.title
            content.subtitle = c.subtitle
            content.body = c.body
            if !c.group.isEmpty { content.threadIdentifier = c.group }
            if !c.silent { content.sound = .default }
            if #available(iOS 15.0, *) {
                // The levels of mygo.NotificationLevel: active, passive, time-sensitive.
                switch c.level {
                case 1: content.interruptionLevel = .passive
                case 2: content.interruptionLevel = .timeSensitive
                default: break
                }
            }
            let id = c.notificationID.isEmpty ? UUID().uuidString : c.notificationID
            self.withCategory(of: c) { category in
                if let category { content.categoryIdentifier = category }
                center.add(UNNotificationRequest(identifier: id, content: content, trigger: nil)) { error in
                    Go.send(Event.notifyDone(req: c.req, error: error?.localizedDescription ?? ""))
                }
            }
        }
    }

    // A notification's actions are the actions of its category, which the
    // app registers with the notification center before it adds the
    // notification. MyGo makes a category of each set of actions, named
    // for a hash of them as on macOS, and registers it the first time a
    // notification of the run has the set. setNotificationCategories
    // replaces all of the app's categories, so it is given those
    // registered before, by MyGo, by an earlier run or by a plugin,
    // together with MyGo's.

    /// MyGo's categories of the run, by identifier; categoryQueue's alone,
    /// which is suspended while it registers them.
    private var categories: [String: UNNotificationCategory] = [:]
    private let categoryQueue = DispatchQueue(label: "dev.mygo.notification-categories")

    /// Calls then with the identifier of the category of c's actions once
    /// it is registered, nil without actions, on a queue of its own.
    private func withCategory(of c: NotifyCall, then: @escaping (String?) -> Void) {
        if c.actionIDs.isEmpty {
            then(nil)
            return
        }
        let ident = Host.categoryIdentifier(c)
        categoryQueue.async {
            if self.categories[ident] != nil {
                then(ident)
                return
            }
            let actions = c.actionIDs.indices.map { i in
                UNNotificationAction(identifier: c.actionIDs[i], title: i < c.actionTitles.count ? c.actionTitles[i] : c.actionIDs[i],
                                     options: Host.actionOptions(c, i))
            }
            self.categories[ident] = UNNotificationCategory(identifier: ident, actions: actions, intentIdentifiers: [], options: [])
            let ours = Array(self.categories.values)
            // Nothing else runs on the queue until the center has them:
            // asking for the categories after setting them waits for
            // that, as a notification added before would show without
            // its buttons.
            self.categoryQueue.suspend()
            let center = UNUserNotificationCenter.current()
            center.getNotificationCategories { have in
                var set = have.filter { c in !ours.contains { $0.identifier == c.identifier } }
                set.formUnion(ours)
                center.setNotificationCategories(set)
                center.getNotificationCategories { _ in
                    self.categoryQueue.resume()
                    then(ident)
                }
            }
        }
    }

    /// The UNNotificationActionOptions of c's action i.
    private static func actionOptions(_ c: NotifyCall, _ i: Int) -> UNNotificationActionOptions {
        var opts: UNNotificationActionOptions = []
        if i < c.actionForeground.count, c.actionForeground[i] { opts.insert(.foreground) }
        if i < c.actionDestructive.count, c.actionDestructive[i] { opts.insert(.destructive) }
        return opts
    }

    /// The identifier of the category of c's actions, macOS's for the same
    /// set (internal/darwin's categoryIdentifier): a 64-bit FNV-1a hash of
    /// each action's ID, title and options, in base 36.
    private static func categoryIdentifier(_ c: NotifyCall) -> String {
        var h: UInt64 = 0xcbf2_9ce4_8422_2325
        func add<S: Sequence>(_ bytes: S) where S.Element == UInt8 {
            for b in bytes {
                h ^= UInt64(b)
                h = h &* 0x0000_0100_0000_01b3
            }
        }
        for i in c.actionIDs.indices {
            add(c.actionIDs[i].utf8)
            add([0])
            add((i < c.actionTitles.count ? c.actionTitles[i] : c.actionIDs[i]).utf8)
            add([0, UInt8(truncatingIfNeeded: actionOptions(c, i).rawValue)])
        }
        return "mygo.actions." + String(h, radix: 36)
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent n: UNNotification,
                                withCompletionHandler done: @escaping (UNNotificationPresentationOptions) -> Void) {
        // The app on screen hears of a push here: UIKit's other way needs a
        // background mode and a flag in the push.
        if n.request.trigger is UNPushNotificationTrigger {
            PluginHost.applicationEvent(.pushMessage(n.request.content.userInfo))
        }
        let options: UNNotificationPresentationOptions
        if #available(iOS 15.0, *), n.request.content.interruptionLevel == .passive {
            // A passive notification goes to Notification Center alone, also in the foreground.
            options = [.list]
        } else {
            options = [.banner, .list, .sound]
        }
        guard let decide = PluginHost.presentation else {
            done(options)
            return
        }
        var answered = false
        let finish: (Bool) -> Void = { show in
            DispatchQueue.main.async {
                guard !answered else { return }
                answered = true
                done(show ? options : [])
            }
        }
        decide(n, finish)
        // What isn't answered in time shows, as it would without the plugin.
        DispatchQueue.main.asyncAfter(deadline: .now() + 3) { finish(true) }
    }

    /// Completion handlers of didReceiveNotificationResponse waiting for Go's
    /// NotificationAction listeners to run (main thread only).
    private var nextActionReq = 1
    private var actionDone: [Int: () -> Void] = [:]

    func notificationActionDone(_ c: NotificationActionDoneCall) {
        actionDone.removeValue(forKey: c.req)?()
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse,
                                withCompletionHandler done: @escaping () -> Void) {
        let n = response.notification
        if n.request.trigger is UNPushNotificationTrigger {
            PluginHost.applicationEvent(.pushOpened(n.request.content.userInfo))
        }
        let id = n.request.identifier
        switch response.actionIdentifier {
        case UNNotificationDefaultActionIdentifier:
            Go.send(Event.notificationClicked(notificationID: id))
            done()
        case UNNotificationDismissActionIdentifier:
            done()
        default:
            // One of the notification's actions. The system removes the
            // notification as a rule; make sure. Hold done until Go's
            // listeners ran (and any Power.KeepRunning call reached the UI
            // thread ahead of NotificationActionDone), so iOS does not
            // suspend a background-launched app before they run.
            center.removeDeliveredNotifications(withIdentifiers: [id])
            let deliver = {
                let req = self.nextActionReq
                self.nextActionReq += 1
                self.actionDone[req] = done
                Go.send(Event.notificationAction(req: req, notificationID: id, action: response.actionIdentifier))
                DispatchQueue.main.asyncAfter(deadline: .now() + 25) {
                    self.actionDone.removeValue(forKey: req)?()
                }
            }
            if Thread.isMainThread { deliver() } else { DispatchQueue.main.async(execute: deliver) }
        }
    }

    func removeNotification(_ c: RemoveNotificationCall) {
        let center = UNUserNotificationCenter.current()
        center.removeDeliveredNotifications(withIdentifiers: [c.notificationID])
        center.removePendingNotificationRequests(withIdentifiers: [c.notificationID])
    }

    func removeAllNotifications() {
        UNUserNotificationCenter.current().removeAllDeliveredNotifications()
        UNUserNotificationCenter.current().removeAllPendingNotificationRequests()
    }

    func keepAwake(_ c: KeepAwakeCall) { UIApplication.shared.isIdleTimerDisabled = c.on }

    /// The background task of Power.KeepRunning, while the app holds one.
    private var backgroundTask: UIBackgroundTaskIdentifier = .invalid

    /// keepRunning holds a background task, which gives the app about 30
    /// seconds more once it goes to the background; iOS's expiry ends it
    /// before the app is suspended, as the system requires.
    func keepRunning(_ c: KeepRunningCall) {
        if !c.on {
            endBackgroundTask()
            return
        }
        guard backgroundTask == .invalid else { return }
        backgroundTask = UIApplication.shared.beginBackgroundTask(withName: c.reason.isEmpty ? nil : c.reason) { [weak self] in
            self?.endBackgroundTask()
        }
    }

    private func endBackgroundTask() {
        guard backgroundTask != .invalid else { return }
        UIApplication.shared.endBackgroundTask(backgroundTask)
        backgroundTask = .invalid
    }

    // Network and power.

    private var pathMonitor: NWPathMonitor?
    private var path: NWPath?
    private let pathQueue = DispatchQueue(label: "mygo.network")

    private func monitor() -> NWPathMonitor {
        if let m = pathMonitor { return m }
        let m = NWPathMonitor()
        pathMonitor = m
        let ready = DispatchSemaphore(value: 0)
        var first = true
        m.pathUpdateHandler = { [weak self] p in
            DispatchQueue.main.async { self?.path = p }
            if first {
                first = false
                self?.path = p
                ready.signal()
            } else if self?.watchingNetwork == true {
                Go.send(Event.networkChanged(online: p.status == .satisfied, metered: p.isExpensive || p.isConstrained))
            }
        }
        m.start(queue: pathQueue)
        // Its first answer comes within milliseconds.
        _ = ready.wait(timeout: .now() + 0.5)
        return m
    }

    private var watchingNetwork = false

    func networkStatus() -> NetworkStatusReply {
        _ = monitor()
        var r = NetworkStatusReply()
        if let p = path {
            r.online = p.status == .satisfied
            r.metered = p.isExpensive || p.isConstrained
        }
        return r
    }

    func watchNetwork() {
        watchingNetwork = true
        _ = monitor()
    }

    func battery() -> BatteryReply {
        let d = UIDevice.current
        d.isBatteryMonitoringEnabled = true
        var r = BatteryReply()
        r.level = Double(d.batteryLevel)
        r.charging = d.batteryState == .charging || d.batteryState == .full
        r.lowPower = ProcessInfo.processInfo.isLowPowerModeEnabled
        return r
    }

    // The system's bars and the screen.

    func setSystemBars(_ c: SetSystemBarsCall) {
        root.barStyle = c.style
        root.barsHidden = c.hidden
        root.setNeedsStatusBarAppearanceUpdate()
        root.setNeedsUpdateOfHomeIndicatorAutoHidden()
    }

    func setOrientations(_ c: SetOrientationsCall) {
        var m: UIInterfaceOrientationMask = []
        if c.mask & 1 != 0 { m.insert(.portrait) }
        if c.mask & 2 != 0 { m.insert(.portraitUpsideDown) }
        if c.mask & 4 != 0 { m.insert(.landscapeLeft) }
        if c.mask & 8 != 0 { m.insert(.landscapeRight) }
        root.orientations = m.isEmpty ? .all : m
        root.setNeedsUpdateOfSupportedInterfaceOrientations()
        window?.windowScene?.requestGeometryUpdate(.iOS(interfaceOrientations: root.orientations))
    }

    func share(_ c: ShareCall) {
        var items: [Any] = []
        if !c.text.isEmpty { items.append(c.text) }
        if let u = URL(string: c.url), !c.url.isEmpty { items.append(u) }
        items += c.paths.map { URL(fileURLWithPath: $0) }
        guard !items.isEmpty else {
            Go.send(Event.shareResult(req: c.req, error: "mygo: nothing to share"))
            return
        }
        let vc = UIActivityViewController(activityItems: items, applicationActivities: nil)
        popover(vc, x: c.x, y: c.y)
        present(vc) { Go.send(Event.shareResult(req: c.req, error: "")) }
    }

    /// Where a sheet points on an iPad, which shows it as a popover.
    private func popover(_ vc: UIViewController, x: Double, y: Double) {
        guard let p = vc.popoverPresentationController else { return }
        p.sourceView = root.view
        let at = x == 0 && y == 0 ? CGPoint(x: root.view.bounds.midX, y: root.view.bounds.midY) : CGPoint(x: x, y: y)
        p.sourceRect = CGRect(origin: at, size: .zero)
    }

    func saveFile(_ c: SaveFileCall) {
        // Exporting the copy under the name asked for.
        let dir = NSTemporaryDirectory() + UUID().uuidString
        let named = URL(fileURLWithPath: dir).appendingPathComponent(c.name)
        do {
            try FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
            try FileManager.default.copyItem(at: URL(fileURLWithPath: c.path), to: named)
        } catch {
            Go.send(Event.filesResult(req: c.req, paths: [], error: error.localizedDescription))
            return
        }
        let p = UIDocumentPickerViewController(forExporting: [named], asCopy: true)
        p.delegate = self
        pickers[p] = c.req
        present(p)
    }

    func clipboardImage() -> ClipboardImageReply {
        var r = ClipboardImageReply()
        if let snap = pasteSnapshot {
            r.png = snap.png
            return r
        }
        if Self.hasClipboardImage(.general), let png = Self.readClipboardImagePNG(.general) {
            r.png = Array(png)
        }
        return r
    }

    func setClipboardImage(_ c: SetClipboardImageCall) {
        UIPasteboard.general.image = UIImage(data: Data(c.png))
    }

    /// A menu shown by the app, as a context menu (e.g. Copy / Select All on a
    /// Selectable container). Presents Apple's native UIEditMenuInteraction
    /// Liquid Glass callout anchored at (c.x, c.y), falling back to a native
    /// UIAlertController action sheet only if the surface cannot host it.
    func popupMenu(_ c: PopupMenuCall) {
        let items = Self.decodePopupMenuItems(c.items)
        if !items.contains(where: { $0.id != 0 && $0.enabled }) {
            Go.send(Event.menuPicked(req: c.req, item: 0))
            return
        }
        if let surf = surface(c.id), surf.window != nil {
            let pt = CGPoint(x: c.x, y: c.y)
            if surf.presentPopupMenu(req: c.req, at: pt, items: items, fallback: { [weak self] in
                self?.presentPopupMenuActionSheet(c, items: items)
            }) {
                return
            }
        }
        presentPopupMenuActionSheet(c, items: items)
    }

    private static func decodePopupMenuItems(_ data: [UInt8]) -> [PopupMenuItem] {
        var out: [PopupMenuItem] = []
        data.withUnsafeBytes { buf in
            var r = WireReader(buf)
            while r.at < buf.count {
                let id = r.int(), label = r.string(), enabled = r.bool(), checked = r.bool()
                out.append(PopupMenuItem(id: id, label: label, enabled: enabled, checked: checked))
            }
        }
        return out
    }

    private func presentPopupMenuActionSheet(_ c: PopupMenuCall, items: [PopupMenuItem]) {
        let sheet = UIAlertController(title: nil, message: nil, preferredStyle: .actionSheet)
        sheet.overrideUserInterfaceStyle = appearanceStyle
        var answered = false
        let req = c.req
        let answer: (Int) -> Void = { [weak self] item in
            guard !answered else { return }
            answered = true
            self?.actionSheetDelegates.removeValue(forKey: req)
            Go.send(Event.menuPicked(req: req, item: item))
        }
        for it in items where it.id != 0 {
            let a = UIAlertAction(title: PopupMenuHost.localizedTitle(it.label), style: .default) { _ in
                answer(it.id)
            }
            a.isEnabled = it.enabled
            if it.checked { a.setValue(true, forKey: "checked") }
            sheet.addAction(a)
        }
        sheet.addAction(UIAlertAction(title: NSLocalizedString("Cancel", comment: ""), style: .cancel) { _ in
            answer(0)
        })
        popover(sheet, x: c.x, y: c.y)
        if let pop = sheet.popoverPresentationController {
            let proxy = ActionSheetDismissProxy { answer(0) }
            actionSheetDelegates[req] = proxy
            pop.delegate = proxy
        }
        present(sheet)
    }

    /// Native action sheet / confirmation dialog using UIAlertController (.actionSheet).
    /// When anchored to a NativeMenu button (sourceItem) or explicit source rect, iOS 26+
    /// presents it as a Liquid Glass popover morphing directly from the trigger button.
    func showActionSheet(_ c: ShowActionSheetCall) {
        let title = c.title.isEmpty ? nil : c.title
        let message = c.message.isEmpty ? nil : c.message
        let sheet = UIAlertController(title: title, message: message, preferredStyle: .actionSheet)
        sheet.overrideUserInterfaceStyle = appearanceStyle
        var answered = false
        let req = c.req
        let answer: (Int) -> Void = { [weak self] index in
            guard !answered else { return }
            answered = true
            self?.actionSheetDelegates.removeValue(forKey: req)
            Go.send(Event.actionSheetPicked(req: req, index: index))
        }
        for (i, label) in c.labels.enumerated() {
            let isDestructive = i < c.destructive.count && c.destructive[i]
            let isDisabled = i < c.disabled.count && c.disabled[i]
            let style: UIAlertAction.Style = isDestructive ? .destructive : .default
            let act = UIAlertAction(title: label, style: style) { _ in
                answer(i)
            }
            act.isEnabled = !isDisabled
            sheet.addAction(act)
        }
        let cancelTitle = c.cancel.isEmpty ? NSLocalizedString("Cancel", comment: "") : c.cancel
        sheet.addAction(UIAlertAction(title: cancelTitle, style: .cancel) { _ in
            answer(-1)
        })
        if let pop = sheet.popoverPresentationController {
            let surf = surface(c.id)
            if c.anchorID != 0, let btn = surf?.nativeMenuAnchorView(c.anchorID),
               btn.window != nil, !btn.isHidden, !(btn.superview?.isHidden ?? false) {
                if #available(iOS 16.0, *) {
                    pop.sourceItem = btn
                } else {
                    pop.sourceView = btn
                    pop.sourceRect = btn.bounds
                }
            } else if c.anchorW > 0, c.anchorH > 0, let sv = surf, sv.window != nil {
                pop.sourceView = sv
                pop.sourceRect = CGRect(x: c.anchorX, y: c.anchorY, width: c.anchorW, height: c.anchorH)
            } else if UIDevice.current.userInterfaceIdiom == .pad {
                pop.sourceView = root.view
                pop.sourceRect = CGRect(x: root.view.bounds.midX, y: root.view.bounds.midY, width: 0, height: 0)
                pop.permittedArrowDirections = []
            }
            let proxy = ActionSheetDismissProxy { answer(-1) }
            actionSheetDelegates[req] = proxy
            pop.delegate = proxy
        }
        present(sheet)
    }

    func setBarItems(_ c: SetBarItemsCall) {
        guard let w = windows[c.id] else { return }
        var items: [UIBarButtonItem] = []
        for (i, title) in c.titles.enumerated() {
            let id = c.id
            let action = UIAction(title: title) { _ in Go.send(Event.barItemClicked(id: id, index: i)) }
            var image = c.symbols[i].isEmpty ? nil : UIImage(systemName: c.symbols[i])
            if image == nil, let d = Data(base64Encoded: c.icons[i]), !d.isEmpty {
                image = UIImage(data: d, scale: 3)?.withRenderingMode(.alwaysTemplate)
            }
            let item = UIBarButtonItem(primaryAction: action)
            item.image = image
            item.accessibilityLabel = title
            items.append(item)
        }
        Navigation.shared.controller(w).navigationItem.rightBarButtonItems = items.reversed()
    }

    func pluginCall(_ c: PluginCallCall) { PluginHost.call(c) }

    // Sound, called on the audio's thread.
    func audioOpen(_ c: AudioOpenCall) -> AudioOpenReply { Sound.shared.open(c) }
    func audioWrite(_ c: AudioWriteCall) -> AudioWriteReply { Sound.shared.write(c) }
    func audioClose() -> AudioCloseReply {
        Sound.shared.close()
        return AudioCloseReply()
    }

    private lazy var selectionHaptic = UISelectionFeedbackGenerator()
    private lazy var lightHaptic = UIImpactFeedbackGenerator(style: .light)
    private lazy var mediumHaptic = UIImpactFeedbackGenerator(style: .medium)
    private lazy var heavyHaptic = UIImpactFeedbackGenerator(style: .heavy)
    private lazy var notificationHaptic = UINotificationFeedbackGenerator()

    func haptic(_ c: HapticCall) {
        switch c.kind {
        case "selection":
            selectionHaptic.selectionChanged()
            selectionHaptic.prepare()
        case "light":
            lightHaptic.impactOccurred()
            lightHaptic.prepare()
        case "heavy":
            heavyHaptic.impactOccurred()
            heavyHaptic.prepare()
        case "success":
            notificationHaptic.notificationOccurred(.success)
        case "warning":
            notificationHaptic.notificationOccurred(.warning)
        case "error":
            notificationHaptic.notificationOccurred(.error)
        default:
            mediumHaptic.impactOccurred()
            mediumHaptic.prepare()
        }
    }

    // The icon's badge, which App.SetBadgeCount sets. A push's badge sets the
    // same number, so the app can correct one that a missed push left behind.
    func setAppBadge(_ c: SetAppBadgeCall) {
        let count = max(0, c.count)
        if #available(iOS 16.0, *) {
            UNUserNotificationCenter.current().setBadgeCount(count) { error in
                if let error { NSLog("mygo: badge: %@", error.localizedDescription) }
            }
        } else {
            UIApplication.shared.applicationIconBadgeNumber = count
        }
    }

    // Native UI.

    func surface(_ id: Int) -> SurfaceWindow? { windows[id] as? SurfaceWindow }

    func requestFrame(_ c: RequestFrameCall) { surface(c.id)?.requestFrame() }
    func setFrameRate(_ c: SetFrameRateCall) { surface(c.id)?.setFrameRate(c.fps) }
    func setTextInput(_ c: SetTextInputCall) { surface(c.id)?.setTextInput(c) }
    func setCursor(_ c: SetCursorCall) { surface(c.id)?.setCursor(c.cursor) }
    func accessibilityChanged(_ c: AccessibilityChangedCall) { surface(c.id)?.accessibilityChanged(c) }
    func announce(_ c: AnnounceCall) {
        // VoiceOver reads one of a low priority after what it is reading,
        // and one of a high priority at once, which nothing after it cuts
        // short. One of neither cuts short what it is reading.
        let priority: UIAccessibilityPriority = c.interrupt ? .high : .low
        UIAccessibility.post(notification: .announcement,
                             argument: NSAttributedString(string: c.text, attributes: [.accessibilitySpeechAnnouncementPriority: priority]))
    }
    func showMenu(_ c: ShowMenuCall) { surface(c.id)?.showMenu(c) }
    func hideMenu(_ c: HideMenuCall) { surface(c.id)?.hideMenu() }
    // iOS's back is the swipe from the edge the content handles itself.
    func setBackAvailable(_ c: SetBackAvailableCall) {}
    func showMagnifier(_ c: ShowMagnifierCall) { surface(c.id)?.showMagnifier(c) }
    func hideMagnifier(_ c: HideMagnifierCall) { surface(c.id)?.hideMagnifier() }
    func pictureInPicture(_ c: PictureInPictureCall) { surface(c.id).map { PictureInPicture.shared.set(c, in: $0) } }
    func releasePictureInPicture(_ c: ReleasePictureInPictureCall) -> ReleasePictureInPictureReply {
        PictureInPicture.shared.release(c.player)
        return ReleasePictureInPictureReply()
    }
    func togglePictureInPicture(_ c: TogglePictureInPictureCall) { PictureInPicture.shared.toggle(c.player) }
    func pictureInPictureRestored(_ c: PictureInPictureRestoredCall) { PictureInPicture.shared.restored(c.player) }
    // Go lays out and draws text with Core Text on iOS.
    func textMetrics(_ c: TextMetricsCall) -> TextMetricsReply { TextMetricsReply() }
    func measureText(_ c: MeasureTextCall) -> MeasureTextReply { MeasureTextReply() }
    func textAdvances(_ c: TextAdvancesCall) -> TextAdvancesReply { TextAdvancesReply() }
    func measureTextRun(_ c: MeasureTextRunCall) -> MeasureTextRunReply { MeasureTextRunReply() }
    func drawText(_ c: DrawTextCall) -> DrawTextReply { DrawTextReply() }
    func registerFont(_ c: RegisterFontCall) -> RegisterFontReply { RegisterFontReply() }
}
