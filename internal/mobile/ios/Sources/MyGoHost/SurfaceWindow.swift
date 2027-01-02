// Windows showing native UI. Go's Metal renderer draws into a CAMetalLayer
// it adds to the view's layer; the view gives Go the display's refreshes,
// the fingers, the keyboard (UITextInput, with the marked text of input
// methods) and the questions of VoiceOver.

import UIKit
import QuartzCore
import UniformTypeIdentifiers

final class SurfaceWindow: HostWindow, UITextInput, UIPointerInteractionDelegate, UIScribbleInteractionDelegate, UIGestureRecognizerDelegate, UIEditMenuInteractionDelegate {
    private var link: CADisplayLink?
    private var frameWanted = false
    private var rateLowered = false
    private var idleTicks = 0
    private var sheetScroll: UIPanGestureRecognizer?
    private var fingers: [ObjectIdentifier: Int] = [:]
    private var nextFinger = 1

    // The input being edited, as Go last told it: the text around the
    // selection, from base, and offsets in UTF-16 units of the document,
    // which is what UITextInput's NSRanges count in.
    private var text: [UInt16] = []
    private var base = 0, length = 0
    private var selStart = 0, selEnd = 0
    private var markStart = -1, markEnd = -1
    private var caret = CGRect.zero
    private var editing = false
    private var hasDocument = false
    private var shows = 0
    private var serial = 0

    // The input's traits, which the keyboard reads as it shows.
    var keyboardType: UIKeyboardType = .default
    var returnKeyType: UIReturnKeyType = .default
    var autocapitalizationType: UITextAutocapitalizationType = .sentences
    var autocorrectionType: UITextAutocorrectionType = .default
    var spellCheckingType: UITextSpellCheckingType = .default
    var isSecureTextEntry = false
    var textContentType: UITextContentType! = nil

    private var elements: [AccessElement]?
    /// The element with Go's keyboard focus, 0 for none.
    private var accessFocus = 0
    /// Whether VoiceOver scrolled, and the elements are yet to move.
    private var accessScrolled = false

    /// What Go's renderer adds its layer to, from its thread. The view's own
    /// layer is UIKit's, which allows changes on the main thread alone.
    let drawHost = CALayer()

    override func layoutSubviews() {
        super.layoutSubviews()
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        drawHost.frame = bounds
        CATransaction.commit()
    }

    override init(id: Int) {
        super.init(id: id)
        layer.addSublayer(drawHost)
        drawHost.frame = bounds
        isMultipleTouchEnabled = true
        backgroundColor = .systemBackground
        let l = CADisplayLink(target: self, selector: #selector(tick(_:)))
        l.preferredFrameRateRange = SurfaceWindow.displayRate
        l.isPaused = true
        l.add(to: .main, forMode: .common)
        link = l
        // A mouse's or a trackpad's pointer, on an iPad: it hovers, it scrolls
        // with the wheel and two fingers, and it takes the content's shape.
        let hover = UIHoverGestureRecognizer(target: self, action: #selector(hovered(_:)))
        addGestureRecognizer(hover)
        let wheel = UIPanGestureRecognizer(target: self, action: #selector(wheeled(_:)))
        wheel.allowedScrollTypesMask = .all
        wheel.allowedTouchTypes = []
        wheel.maximumNumberOfTouches = 0
        addGestureRecognizer(wheel)
        addInteraction(UIPointerInteraction(delegate: self))
        // The window takes text (UITextInput), which iPadOS's Scribble writes
        // into: an Apple Pencil would write there, not press the content.
        addInteraction(UIScribbleInteraction(delegate: self))
        // Advertise image + plain-text paste acceptance so iOS 16+ keyboard predictive paste bar
        // ("拷贝的图片") and UIPasteConfigurationSupporting deliver copied images directly.
        pasteConfiguration = UIPasteConfiguration(acceptableTypeIdentifiers: Host.pasteTypeIdentifiers)
        // Coordinates vertical scrolls inside a native sheet with UIKit's
        // sheet pan gesture: fails when the content does not take the drag
        // so the sheet moves natively, and holds off the sheet when a
        // ScrollView or vertical draggable inside native UI takes it.
        let sp = UIPanGestureRecognizer(target: self, action: #selector(sheetScrolled(_:)))
        sp.cancelsTouchesInView = false
        sp.delaysTouchesBegan = false
        sp.delaysTouchesEnded = false
        sp.delegate = self
        addGestureRecognizer(sp)
        sheetScroll = sp
    }

    @objc private func sheetScrolled(_ g: UIPanGestureRecognizer) {}

    override func gestureRecognizerShouldBegin(_ g: UIGestureRecognizer) -> Bool {
        guard g === sheetScroll, let pan = g as? UIPanGestureRecognizer else {
            return super.gestureRecognizerShouldBegin(g)
        }
        guard let atLargest = Navigation.shared.sheetAtLargest(for: self) else { return false }
        let v = pan.velocity(in: self)
        if abs(v.x) > abs(v.y) { return true }
        // Dragging up while not at the tallest detent expands the sheet first.
        if v.y < 0 && !atLargest { return false }
        let p = pan.location(in: self)
        return Go.answer(Event.scrollsAt(id: id, x: Double(p.x), y: Double(p.y), dy: Double(v.y))) {
            ScrollsAtReply(&$0).taken
        } ?? false
    }

    func gestureRecognizer(_ g: UIGestureRecognizer, shouldBeRequiredToFailBy other: UIGestureRecognizer) -> Bool {
        guard g === sheetScroll else { return false }
        if other is UIScreenEdgePanGestureRecognizer { return false }
        guard let ov = other.view, ov !== self, !ov.isDescendant(of: self) else { return false }
        return Navigation.shared.sheetAtLargest(for: self) != nil
    }

    // Scribble writes only while native UI edits text: elsewhere the pen
    // presses and draws as a pointer.
    func scribbleInteraction(_ interaction: UIScribbleInteraction, shouldBeginAt location: CGPoint) -> Bool {
        editing
    }

    @objc private func hovered(_ g: UIHoverGestureRecognizer) {
        Host.shared.sawPointer()
        let p = g.location(in: self)
        let phase: String
        switch g.state {
        case .ended, .cancelled, .failed: phase = "cancel"
        default: phase = "move"
        }
        Go.send(Event.touch(id: id, pointer: 0, phase: phase, kind: "mouse", x: Double(p.x), y: Double(p.y), pressure: 0, buttons: 0, time: CACurrentMediaTime(), tiltX: 0, tiltY: 0, twist: 0, mods: mods(g.modifierFlags)))
    }

    private var wheelLast = CGPoint.zero

    @objc private func wheeled(_ g: UIPanGestureRecognizer) {
        forwardWheel(g)
    }

    /// Forwards a wheel or trackpad pan gesture (from this view or an embedded
    /// ScrollToContainer web view) to native UI as a scroll event.
    func forwardWheel(_ g: UIPanGestureRecognizer) {
        if g.state == .began { wheelLast = .zero }
        let t = g.translation(in: self)
        let p = g.location(in: self)
        // Against the fingers, as what it moves is the view down the content.
        Go.send(Event.scroll(id: id, x: Double(p.x), y: Double(p.y), dx: Double(wheelLast.x - t.x), dy: Double(wheelLast.y - t.y), precise: true, phase: "", mods: mods(g.modifierFlags)))
        wheelLast = t
    }

    private var pointerShape = "default"

    func setCursor(_ name: String) {
        pointerShape = name
        for i in interactions { (i as? UIPointerInteraction)?.invalidate() }
    }

    func pointerInteraction(_ i: UIPointerInteraction, styleFor region: UIPointerRegion) -> UIPointerStyle? {
        switch pointerShape {
        case "text": return UIPointerStyle(shape: .verticalBeam(length: 20))
        case "none": return .hidden()
        case "pointer": return UIPointerStyle(shape: .roundedRect(CGRect(x: -12, y: -12, width: 24, height: 24), radius: 12))
        default: return .system()
        }
    }

    func pointerInteraction(_ i: UIPointerInteraction, regionFor r: UIPointerRegionRequest, defaultRegion: UIPointerRegion) -> UIPointerRegion? {
        // Asked again as it moves: the content changes under it.
        UIPointerRegion(rect: CGRect(x: r.location.x - 1, y: r.location.y - 1, width: 2, height: 2))
    }

    required init?(coder: NSCoder) { fatalError() }

    override func didMoveToWindow() {
        super.didMoveToWindow()
        guard let w = window else { return }
        let hz = Double(w.screen.maximumFramesPerSecond)
        Go.send(Event.surfaceChanged(id: id, handle: Int(bitPattern: Unmanaged.passUnretained(drawHost).toOpaque()),
                                     width: Double(bounds.width), height: Double(bounds.height),
                                     scale: Double(w.screen.scale), refresh: hz))
    }

    override func close() {
        link?.invalidate()
        link = nil
        if isFirstResponder { resignFirstResponder() }
        super.close()
    }

    func requestFrame() {
        frameWanted = true
        idleTicks = 0
        link?.isPaused = false
    }

    /// The link's rate while the content asks for a frame each refresh.
    private static let displayRate = CAFrameRateRange(minimum: 80, maximum: 120, preferred: 120)

    /// Has the link tick fps times a second while frames follow each other,
    /// or at the display's rate for 0: a ProMotion display then refreshes as
    /// often, and a drawing asking for fewer frames wakes the app no more.
    func setFrameRate(_ fps: Double) {
        rateLowered = fps > 0
        let f = Float(fps)
        link?.preferredFrameRateRange = fps > 0 ? CAFrameRateRange(minimum: f, maximum: f, preferred: f) : SurfaceWindow.displayRate
    }

    /// Immediately restores ProMotion display rate on the UIKit main thread when
    /// a finger touches or moves so touch-driven scrolling never stalls waiting
    /// for Go's async SetFrameRate(0) round-trip after a low-FPS loader tick.
    private func restoreDisplayRateForTouch() {
        if rateLowered {
            rateLowered = false
            link?.preferredFrameRateRange = SurfaceWindow.displayRate
        }
    }

    @objc private func tick(_ l: CADisplayLink) {
        Host.shared.root.stepKeyboard(at: l.targetTimestamp)
        // Keep the link unpaused across consecutive frames so ProMotion stays
        // locked at 120 Hz while scrolling, dragging, or animating; pause on
        // the first idle tick once no finger is touching, or after a brief
        // grace period if a finger rests motionless on screen.
        if !frameWanted {
            if !fingers.isEmpty && idleTicks < 6 {
                idleTicks += 1
                return
            }
            idleTicks = 0
            l.isPaused = true
            return
        }
        idleTicks = 0
        frameWanted = false
        Go.send(Event.frame(id: id, time: l.targetTimestamp))
        if Host.shared.root.isKeyboardAnimating { frameWanted = true }
    }

    // The views it holds, as web views: under its layer, whose frames are
    // transparent where the content shows them, each in a view that clips it.

    private final class Held {
        let window: HostWindow
        let clip = UIView()
        var box = CGRect.zero
        var covers: [CGRect] = []
        init(_ w: HostWindow) { window = w }

        func takes(_ p: CGPoint) -> Bool {
            !clip.isHidden && box.contains(p) && !covers.contains { $0.contains(p) }
        }
    }

    private var held: [Held] = []
    /// What holds them, below the layer Go's renderer adds to this view's.
    private lazy var underlay: UIView = {
        let v = UIView(frame: bounds)
        v.isOpaque = false
        v.backgroundColor = .clear
        v.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        v.layer.zPosition = -1
        insertSubview(v, at: 0)
        return v
    }()

    /// Native pull-down UIButton + UIMenu anchors placed above Go's Metal layer.
    private lazy var menuOverlay: NativeMenuOverlayView = {
        let v = NativeMenuOverlayView(frame: bounds)
        v.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        v.layer.zPosition = 10
        addSubview(v)
        return v
    }()

    /// Native iOS 26 Liquid Glass expandable quick-input buttons placed above Go's Metal layer.
    private lazy var quickInputOverlay: NativeQuickInputOverlayView = {
        let v = NativeQuickInputOverlayView(frame: bounds)
        v.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        v.layer.zPosition = 12
        addSubview(v)
        return v
    }()

    /// Native iOS 26 Liquid Glass floating tab bar docks placed above Go's Metal layer.
    private lazy var tabDockOverlay: NativeTabDockOverlayView = {
        let v = NativeTabDockOverlayView(frame: bounds)
        v.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        v.layer.zPosition = 11
        addSubview(v)
        return v
    }()

    func placeNativeMenus(_ data: [UInt8]) {
        menuOverlay.apply(data, windowID: id)
    }

    func nativeMenuAnchorView(_ anchorID: Int) -> UIView? {
        menuOverlay.anchorView(for: anchorID)
    }

    func placeNativeQuickInputs(_ data: [UInt8]) {
        quickInputOverlay.apply(data, windowID: id)
    }

    func placeNativeTabDocks(_ data: [UInt8]) {
        tabDockOverlay.apply(data, windowID: id)
    }

    func hold(_ w: HostWindow) {
        w.holder = self
        w.autoresizingMask = []
        let h = Held(w)
        h.clip.isOpaque = false
        h.clip.backgroundColor = .clear
        h.clip.clipsToBounds = true
        h.clip.isHidden = true
        h.clip.addSubview(w)
        underlay.addSubview(h.clip)
        held.append(h)
    }

    func release(_ w: HostWindow) {
        guard let i = held.firstIndex(where: { $0.window === w }) else { return }
        held[i].clip.removeFromSuperview()
        held.remove(at: i)
    }

    func placeViews(_ places: [UInt8]) {
        var shown: [Held] = []
        places.withUnsafeBytes { buf in
            var r = WireReader(buf)
            while r.at < buf.count {
                let id = r.int()
                let frame = CGRect(x: r.float(), y: r.float(), width: r.float(), height: r.float())
                let clip = CGRect(x: r.float(), y: r.float(), width: r.float(), height: r.float())
                var covers: [CGRect] = []
                for _ in 0..<r.int() { covers.append(CGRect(x: r.float(), y: r.float(), width: r.float(), height: r.float())) }
                guard let h = held.first(where: { $0.window.id == id }) else { continue }
                h.clip.frame = clip
                h.window.frame = frame.offsetBy(dx: -clip.minX, dy: -clip.minY)
                h.window.reportSize()
                h.box = clip
                h.covers = covers
                h.clip.isHidden = false
                underlay.bringSubviewToFront(h.clip)
                shown.append(h)
            }
        }
        for h in held where !shown.contains(where: { $0 === h }) { h.clip.isHidden = true }
    }

    private var pressedAt: TimeInterval = -1

    // A finger on a view it holds goes to the view, which the content hears
    // of, as it closes what a press outside closes.
    override func hitTest(_ p: CGPoint, with e: UIEvent?) -> UIView? {
        guard self.point(inside: p, with: e) else { return nil }
        if let hit = quickInputOverlay.hitTest(convert(p, to: quickInputOverlay), with: e) {
            return hit
        }
        if let hit = tabDockOverlay.hitTest(convert(p, to: tabDockOverlay), with: e) {
            return hit
        }
        if let hit = menuOverlay.hitTest(convert(p, to: menuOverlay), with: e) {
            if let t = e?.timestamp, t != pressedAt {
                pressedAt = t
                Go.send(Event.viewPressed(id: id, x: Double(p.x), y: Double(p.y)))
            }
            return hit
        }
        for h in held.reversed() where h.takes(p) {
            if let t = e?.timestamp, t != pressedAt {
                pressedAt = t
                Go.send(Event.viewPressed(id: id, x: Double(p.x), y: Double(p.y)))
            }
            return h.window.hitTest(convert(p, to: h.window), with: e) ?? h.window
        }
        return self
    }

    // Fingers.

    /// mods is the modifier keys held, as Go's platform.Modifiers.
    private func mods(_ f: UIKeyModifierFlags) -> Int {
        (f.contains(.shift) ? 1 : 0) | (f.contains(.control) ? 2 : 0) | (f.contains(.alternate) ? 4 : 0) | (f.contains(.command) ? 8 : 0)
    }

    private func sendOne(_ touch: UITouch, sample: UITouch, _ phase: String, with e: UIEvent?) {
        let key = ObjectIdentifier(touch)
        var n = fingers[key]
        if n == nil {
            n = nextFinger
            nextFinger += 1
            fingers[key] = n
        }
        let p = sample.location(in: self)
        let kind: String
        switch sample.type {
        case .pencil: kind = "pen"
        case .indirectPointer: kind = "mouse"
        default: kind = "touch"
        }
        // UITouch's force is up to maximumPossibleForce, the pressure 0 to 1.
        let pressure = sample.maximumPossibleForce > 0 ? Double(sample.force / sample.maximumPossibleForce) : 0
        let angles = penAngles(sample)
        Go.send(Event.touch(id: id, pointer: n!, phase: phase, kind: kind, x: Double(p.x), y: Double(p.y),
                            pressure: pressure, buttons: max(e?.buttonMask.rawValue ?? 0, 1), time: sample.timestamp,
                            tiltX: angles.tiltX, tiltY: angles.tiltY, twist: angles.twist, mods: mods(e?.modifierFlags ?? [])))
        if phase == "up" || phase == "cancel" { fingers[key] = nil }
    }

    // Converts UIKit's altitude and azimuth to the tilt angles of Pointer
    // Events, and an Apple Pencil Pro's roll to their twist.
    private func penAngles(_ sample: UITouch) -> (tiltX: Int, tiltY: Int, twist: Int) {
        guard sample.type == .pencil else { return (0, 0, 0) }
        let altitude = tan(sample.altitudeAngle)
        let azimuth = sample.azimuthAngle(in: self)
        let tiltX = Int((atan2(cos(azimuth), altitude) * 180 / .pi).rounded())
        let tiltY = Int((atan2(sin(azimuth), altitude) * 180 / .pi).rounded())
        var twist = 0
        if #available(iOS 17.5, *) {
            twist = Int((sample.rollAngle * 180 / .pi).rounded()) % 360
            if twist < 0 { twist += 360 }
        }
        return (tiltX, tiltY, twist)
    }

    private func send(_ touches: Set<UITouch>, _ phase: String, with e: UIEvent?) {
        for t in touches {
            sendOne(t, sample: t, phase, with: e)
        }
    }

    override func touchesBegan(_ t: Set<UITouch>, with e: UIEvent?) {
        // A finger whose end UIKit never told of, as the view left the window
        // under it, would turn every later one into a pinch.
        if let all = e?.allTouches {
            let live = Set(all.map { ObjectIdentifier($0) })
            for (key, n) in fingers where !live.contains(key) {
                Go.send(Event.touch(id: id, pointer: n, phase: "cancel", kind: "touch", x: 0, y: 0, pressure: 0, buttons: 0, time: CACurrentMediaTime(), tiltX: 0, tiltY: 0, twist: 0, mods: mods(e?.modifierFlags ?? [])))
                fingers[key] = nil
            }
        }
        // A finger landing anywhere puts the edit menu away, as UIKit's text
        // views do; one on the menu reaches the menu, not this view.
        hideEditMenu()
        restoreDisplayRateForTouch()
        send(t, "down", with: e)
        requestFrame()
    }
    override func touchesMoved(_ t: Set<UITouch>, with e: UIEvent?) {
        restoreDisplayRateForTouch()
        // During multi-touch (pinch-to-zoom), sending all coalesced samples of
        // one finger before the other causes alternating midpoint/distance
        // jitter; send the latest position per active touch instead, keeping
        // high-rate coalesced samples for single-finger dragging/drawing.
        if fingers.count > 1 || t.count > 1 {
            for touch in t {
                sendOne(touch, sample: touch, "move", with: e)
            }
        } else {
            for touch in t {
                if let coalesced = e?.coalescedTouches(for: touch), coalesced.count > 1 {
                    for sample in coalesced {
                        sendOne(touch, sample: sample, "move", with: e)
                    }
                } else {
                    sendOne(touch, sample: touch, "move", with: e)
                }
            }
        }
        // Arm this refresh on the main thread so CADisplayLink.tick queues
        // Event.frame behind these touches in the same VSync instead of
        // waiting for Go's async RequestFrame round-trip.
        requestFrame()
    }
    override func touchesEnded(_ t: Set<UITouch>, with e: UIEvent?) {
        restoreDisplayRateForTouch()
        send(t, "up", with: e)
        requestFrame()
    }
    override func touchesCancelled(_ t: Set<UITouch>, with e: UIEvent?) {
        send(t, "cancel", with: e)
        requestFrame()
    }

    // A hardware keyboard's keys.

    private static let keyNames: [UIKeyboardHIDUsage: String] = [
        .keyboardReturnOrEnter: "Enter", .keypadEnter: "Enter", .keyboardEscape: "Escape", .keyboardDeleteOrBackspace: "Backspace",
        .keyboardTab: "Tab", .keyboardSpacebar: "Space", .keyboardDeleteForward: "Delete", .keyboardHome: "Home",
        .keyboardEnd: "End", .keyboardPageUp: "PageUp", .keyboardPageDown: "PageDown", .keyboardLeftArrow: "ArrowLeft",
        .keyboardRightArrow: "ArrowRight", .keyboardUpArrow: "ArrowUp", .keyboardDownArrow: "ArrowDown",
    ]

    /// Set while the keys the content left go on up the responders, by way
    /// of the window's view controller, which has seen them (ScreenController).
    private(set) var passing = false

    /// keys sends keys to the content, and returns those it left.
    func keys(_ presses: Set<UIPress>, with e: UIPressesEvent?, down: Bool) -> Set<UIPress> {
        var rest = Set<UIPress>()
        for p in presses {
            guard let k = p.key else { rest.insert(p); continue }
            let f = k.keyCode.rawValue - UIKeyboardHIDUsage.keyboardF1.rawValue
            let named = (0..<12).contains(f) ? "F\(f + 1)" : SurfaceWindow.keyNames[k.keyCode]
            let plain = k.modifierFlags.isDisjoint(with: [.command, .control])
            // A key typed while an input method composes is the input
            // method's, as Enter choosing a candidate or Escape giving the
            // composition up, as on macOS.
            if editing && plain && markStart >= 0 { rest.insert(p); continue }
            // While text input is on, a key typing text is the text
            // system's too, whatever Go makes of it: UIKit types it with
            // insertText(_:), or an input method's setMarkedText, only once
            // the press reaches super, as macOS's input methods see every
            // key (interpretKeyEvents:). Go takes a printable key as typing
            // text that comes as text, and answers it handled.
            let typing = editing && plain && (named == nil || k.keyCode == .keyboardSpacebar)
            let name = named ?? k.charactersIgnoringModifiers
            // The event's: a modifier's own still has it held as it goes up.
            let handled = Go.answer(Event.key(id: id, down: down, key: name, text: k.characters, mods: mods(e?.modifierFlags ?? k.modifierFlags), repeated: false, code: k.keyCode.rawValue)) {
                KeyReply(&$0).handled
            } ?? false
            if typing || !handled { rest.insert(p) }
        }
        return rest
    }

    override func pressesBegan(_ presses: Set<UIPress>, with e: UIPressesEvent?) {
        let rest = keys(presses, with: e, down: true)
        guard !rest.isEmpty else { return }
        passing = true
        super.pressesBegan(rest, with: e)
        passing = false
    }

    override func pressesEnded(_ presses: Set<UIPress>, with e: UIPressesEvent?) {
        let rest = keys(presses, with: e, down: false)
        guard !rest.isEmpty else { return }
        passing = true
        super.pressesEnded(rest, with: e)
        passing = false
    }

    // The keyboard.

    override var canBecomeFirstResponder: Bool { true }

    /// No keyboard while nothing is edited: the view is the first responder
    /// then only to show the edit menu of selected text (showMenu), which
    /// would otherwise bring up a keyboard Go never asked for, and never closes.
    private lazy var noKeyboard = UIView(frame: .zero)
    override var inputView: UIView? { editing ? nil : noKeyboard }

    func setTextInput(_ c: SetTextInputCall) {
        let wasEditing = editing
        editing = c.active
        let another = c.serial != serial
        serial = c.serial
        hasDocument = c.document
        caret = CGRect(x: c.x, y: c.y, width: max(c.width, 2), height: max(c.height, 1))
        let traitsChanged = setTraits(c)
        let selChanged = c.selStart != selStart || c.selEnd != selEnd
        let textChanged = c.base != base || c.length != length || Array(c.text.utf16) != text || c.markStart != markStart
        if textChanged { inputDelegate?.textWillChange(self) }
        if selChanged { inputDelegate?.selectionWillChange(self) }
        apply(text: c.text, base: c.base, length: c.length, selStart: c.selStart, selEnd: c.selEnd, markStart: c.markStart, markEnd: c.markEnd)
        if selChanged { inputDelegate?.selectionDidChange(self) }
        if textChanged { inputDelegate?.textDidChange(self) }
        if editing {
            selectionProxy?.dismissMenu()
        }
        if editing && !isFirstResponder {
            becomeFirstResponder()
        } else if !editing && wasEditing && isFirstResponder {
            resignFirstResponder()
        } else if editing && (c.show != shows || traitsChanged || another || !wasEditing) {
            // Already the first responder, becomeFirstResponder does nothing:
            // from the edit menu's, without a keyboard, to one, or a tap
            // asking for the keyboard again, the input views are reloaded.
            reloadInputViews()
        }
        shows = c.show
    }

    private func setTraits(_ c: SetTextInputCall) -> Bool {
        let kb: UIKeyboardType
        switch c.keyboard {
        case "email": kb = .emailAddress
        case "number": kb = .numberPad
        case "decimal": kb = .decimalPad
        case "phone": kb = .phonePad
        case "url": kb = .URL
        case "search": kb = .webSearch
        case "ascii": kb = .asciiCapable
        default: kb = .default
        }
        let ret: UIReturnKeyType
        switch c.returnKey {
        case "done": ret = .done
        case "go": ret = .go
        case "next": ret = .next
        case "search": ret = .search
        case "send": ret = .send
        default: ret = .default
        }
        let caps: UITextAutocapitalizationType
        switch c.capitalize {
        case "none": caps = .none
        case "words": caps = .words
        case "characters": caps = .allCharacters
        case "sentences": caps = .sentences
        default: caps = (kb == .default || kb == .webSearch) && !c.secure ? .sentences : .none
        }
        let correct: UITextAutocorrectionType = c.autocorrect == "off" || c.secure ? .no : c.autocorrect == "on" ? .yes : .default
        let content: UITextContentType?
        switch c.autofill {
        case "username": content = .username
        case "password": content = .password
        case "newPassword": content = .newPassword
        case "oneTimeCode": content = .oneTimeCode
        case "email": content = .emailAddress
        case "name": content = .name
        case "phone": content = .telephoneNumber
        case "address": content = .fullStreetAddress
        case "postalCode": content = .postalCode
        case "creditCard": content = .creditCardNumber
        default: content = nil
        }
        let changed = kb != keyboardType || ret != returnKeyType || caps != autocapitalizationType || correct != autocorrectionType ||
            c.secure != isSecureTextEntry || content != textContentType
        keyboardType = kb
        returnKeyType = ret
        autocapitalizationType = caps
        autocorrectionType = correct
        spellCheckingType = correct == .no ? .no : .default
        isSecureTextEntry = c.secure
        textContentType = content
        return changed
    }

    private func apply(text t: String, base b: Int, length l: Int, selStart s: Int, selEnd e: Int, markStart ms: Int, markEnd me: Int) {
        text = Array(t.utf16)
        base = b
        length = l
        selStart = s
        selEnd = e
        markStart = ms
        markEnd = me
    }

    /// Sends an edit and takes the state after it, which the keyboard goes
    /// on to read at once.
    private func edit(_ msg: [UInt8]) {
        guard let st = Go.answer(msg, { TextStateReply(&$0) }) else { return }
        apply(text: st.text, base: st.base, length: st.length, selStart: st.selStart, selEnd: st.selEnd, markStart: st.markStart, markEnd: st.markEnd)
        caret = CGRect(x: st.x, y: st.y, width: max(st.width, 2), height: max(st.height, 1))
    }

    override func resignFirstResponder() -> Bool {
        let r = super.resignFirstResponder()
        if editing { Go.send(Event.textInputEnded(id: id)) }
        return r
    }

    var hasText: Bool { length > 0 }
    var isEditable: Bool { editing }

    func insertText(_ s: String) { hideEditMenu(); edit(Event.textReplace(id: id, hasRange: false, start: 0, end: 0, text: s)) }

    func deleteBackward() {
        hideEditMenu()
        if markStart >= 0 {
            edit(Event.textMark(id: id, hasRange: false, start: 0, end: 0, text: "", selStart: 0, selEnd: 0))
            return
        }
        edit(Event.textCommand(id: id, command: "deleteBackward"))
    }

    // UITextInput: the document, by UTF-16 offsets.

    private func pos(_ i: Int) -> Position { Position(max(0, min(i, length))) }

    var selectedTextRange: UITextRange? {
        get { Range(pos(selStart), pos(selEnd)) }
        set {
            guard let r = newValue as? Range, r.lo.i != selStart || r.hi.i != selEnd else { return }
            if floatingCursorActive && r.lo.i != r.hi.i {
                floatingCursorSelecting = true
            }
            hideEditMenu()
            edit(Event.textSelect(id: id, start: r.lo.i, end: r.hi.i))
            requestFrame()
        }
    }

    // Spacebar trackpad floating cursor (iOS keyboard cursor drag).
    private var floatingCursorActive = false
    private var floatingCursorSelecting = false
    private var floatingCursorOrigin = CGPoint.zero
    private var floatingCursorStart = CGPoint.zero

    func beginFloatingCursor(at point: CGPoint) {
        guard editing else { return }
        hideEditMenu()
        let cur = rect(selEnd, selEnd)
        floatingCursorActive = true
        floatingCursorSelecting = selStart != selEnd
        floatingCursorOrigin = point
        floatingCursorStart = CGPoint(x: cur.midX, y: cur.midY)
    }

    func updateFloatingCursor(at point: CGPoint) {
        guard editing, floatingCursorActive, !floatingCursorSelecting else { return }
        let target = CGPoint(
            x: floatingCursorStart.x + (point.x - floatingCursorOrigin.x),
            y: floatingCursorStart.y + (point.y - floatingCursorOrigin.y)
        )
        guard let p = closestPosition(to: target) as? Position else { return }
        if p.i != selStart || p.i != selEnd {
            edit(Event.textSelect(id: id, start: p.i, end: p.i))
            requestFrame()
        }
    }

    func endFloatingCursor() {
        guard floatingCursorActive else { return }
        floatingCursorActive = false
        floatingCursorSelecting = false
        requestFrame()
    }

    var markedTextRange: UITextRange? { markStart < 0 ? nil : Range(pos(markStart), pos(markEnd)) }

    var markedTextStyle: [NSAttributedString.Key: Any]?

    func setMarkedText(_ s: String?, selectedRange: NSRange) {
        hideEditMenu()
        let m = s ?? ""
        edit(Event.textMark(id: id, hasRange: false, start: 0, end: 0, text: m, selStart: selectedRange.location,
                            selEnd: selectedRange.location + selectedRange.length))
    }

    func unmarkText() { edit(Event.textUnmark(id: id)) }

    var beginningOfDocument: UITextPosition { pos(0) }
    var endOfDocument: UITextPosition { pos(length) }

    func text(in range: UITextRange) -> String? {
        guard let r = range as? Range else { return nil }
        let lo = r.lo.i - base, hi = r.hi.i - base
        if lo >= 0 && hi <= text.count {
            return String(decoding: text[lo..<hi], as: UTF16.self)
        }
        return Go.answer(Event.textRange(id: id, start: r.lo.i, end: r.hi.i)) { TextRangeReply(&$0).text }
    }

    func replace(_ range: UITextRange, withText s: String) {
        hideEditMenu()
        guard let r = range as? Range else { return }
        edit(Event.textReplace(id: id, hasRange: true, start: r.lo.i, end: r.hi.i, text: s))
    }

    func textRange(from: UITextPosition, to: UITextPosition) -> UITextRange? {
        guard let a = from as? Position, let b = to as? Position else { return nil }
        return Range(a, b)
    }

    func position(from p: UITextPosition, offset: Int) -> UITextPosition? {
        guard let p = p as? Position else { return nil }
        let i = p.i + offset
        return i < 0 || i > length ? nil : pos(i)
    }

    func position(from p: UITextPosition, in direction: UITextLayoutDirection, offset: Int) -> UITextPosition? {
        guard let p = p as? Position else { return nil }
        switch direction {
        case .left: return position(from: p, offset: -offset)
        case .right: return position(from: p, offset: offset)
        default:
            // A line up or down from the caret's place.
            let r = rect(p.i, p.i)
            let step = max(r.height, 1) * CGFloat(offset) * (direction == .up ? -1 : 1)
            return closestPosition(to: CGPoint(x: r.midX, y: r.midY + step))
        }
    }

    func compare(_ a: UITextPosition, to b: UITextPosition) -> ComparisonResult {
        let x = (a as? Position)?.i ?? 0, y = (b as? Position)?.i ?? 0
        return x < y ? .orderedAscending : x > y ? .orderedDescending : .orderedSame
    }

    func offset(from: UITextPosition, to: UITextPosition) -> Int {
        ((to as? Position)?.i ?? 0) - ((from as? Position)?.i ?? 0)
    }

    weak var inputDelegate: UITextInputDelegate?
    lazy var tokenizer: UITextInputTokenizer = UITextInputStringTokenizer(textInput: self)

    func position(within range: UITextRange, farthestIn direction: UITextLayoutDirection) -> UITextPosition? {
        guard let r = range as? Range else { return nil }
        return direction == .left || direction == .up ? r.lo : r.hi
    }

    func characterRange(byExtending p: UITextPosition, in direction: UITextLayoutDirection) -> UITextRange? {
        guard let p = p as? Position else { return nil }
        return direction == .left || direction == .up ? Range(pos(0), p) : Range(p, pos(length))
    }

    func baseWritingDirection(for p: UITextPosition, in d: UITextStorageDirection) -> NSWritingDirection { .natural }
    func setBaseWritingDirection(_ d: NSWritingDirection, for r: UITextRange) {}

    /// Where the range's first line is, the caret if Go does not tell.
    private func rect(_ start: Int, _ end: Int) -> CGRect {
        guard hasDocument, let b = Go.answer(Event.textBounds(id: id, start: start, end: end), { TextBoundsReply(&$0) }), b.ok else { return caret }
        return CGRect(x: b.x, y: b.y, width: b.width, height: max(b.height, 1))
    }

    func firstRect(for range: UITextRange) -> CGRect {
        guard let r = range as? Range else { return caret }
        return rect(r.lo.i, r.hi.i)
    }

    func caretRect(for p: UITextPosition) -> CGRect {
        guard let p = p as? Position else { return caret }
        var r = rect(p.i, p.i)
        r.size.width = max(r.width, 2)
        return r
    }

    func selectionRects(for range: UITextRange) -> [UITextSelectionRect] {
        guard let r = range as? Range else { return [] }
        var out: [SelectionRect] = []
        var at = r.lo.i
        while at < r.hi.i || out.isEmpty {
            guard hasDocument, let b = Go.answer(Event.textBounds(id: id, start: at, end: r.hi.i), { TextBoundsReply(&$0) }), b.ok else { break }
            out.append(SelectionRect(CGRect(x: b.x, y: b.y, width: b.width, height: b.height)))
            if b.end <= at { break }
            at = b.end
        }
        out.first?.starts = true
        out.last?.ends = true
        return out
    }

    func closestPosition(to point: CGPoint) -> UITextPosition? {
        guard hasDocument, let r = Go.answer(Event.textIndexAt(id: id, x: Double(point.x), y: Double(point.y)), { TextIndexAtReply(&$0) }), r.ok else { return pos(selEnd) }
        return pos(r.index)
    }

    func closestPosition(to point: CGPoint, within range: UITextRange) -> UITextPosition? {
        guard let r = range as? Range, let p = closestPosition(to: point) as? Position else { return nil }
        return pos(max(r.lo.i, min(p.i, r.hi.i)))
    }

    func characterRange(at point: CGPoint) -> UITextRange? {
        guard let p = closestPosition(to: point) as? Position else { return nil }
        return Range(p, pos(p.i + 1))
    }

    // VoiceOver.

    /// VoiceOver loses its place as its element goes, and starts over as the
    /// layout changes: the elements stay, told anew what they say, and the
    /// layout is said to change only as they come, go or move. It goes to
    /// the one with the focus as the focus moves there.
    func accessibilityChanged(_ c: AccessibilityChangedCall) {
        let moved = c.focus != accessFocus
        accessFocus = c.focus
        if elements != nil || moved && c.focus != 0 { readElements() }
        guard c.layout else { return }
        if accessScrolled {
            accessScrolled = false
            UIAccessibility.post(notification: .pageScrolled, argument: nil)
            return
        }
        let target = moved && c.focus != 0 ? elements?.first { $0.node == c.focus } : nil
        // Told of a new layout as a row scrolls into view under it, VoiceOver
        // leaves the row for the list around it: while its element stays it
        // is told nothing, and finds what came as it goes on.
        if target == nil, let on = UIAccessibility.focusedElement(using: .notificationVoiceOver) as? AccessElement,
           elements?.contains(where: { $0 === on }) == true {
            return
        }
        UIAccessibility.post(notification: .layoutChanged, argument: target)
    }

    private func readElements() {
        guard let nodes = Go.answer(Event.accessibilityTree(id: id), { AccessibilityTreeReply(&$0).nodes }) else { return }
        elements = AccessElement.decode(nodes, in: self, keeping: elements ?? [])
    }

    override var isAccessibilityElement: Bool {
        get { false }
        set {}
    }

    override var accessibilityElements: [Any]? {
        get {
            if elements == nil { readElements() }
            return elements ?? []
        }
        set {}
    }

    // VoiceOver's two-finger scrub goes back, as Android's back does.
    override func accessibilityPerformEscape() -> Bool {
        Go.answer(Event.backPressed(id: id)) { BackPressedReply(&$0).handled } ?? false
    }

    func accessAction(_ node: Int, _ action: String) -> Bool {
        Go.answer(Event.accessibilityAction(id: id, node: node, action: action)) { AccessibilityActionReply(&$0).handled } ?? false
    }

    /// Scrolls what is around node by a page, for a swipe of three fingers.
    func accessScroll(_ node: Int, _ direction: UIAccessibilityScrollDirection) -> Bool {
        let action: String
        switch direction {
        // Up and down say where the page goes, left and right where the
        // fingers do.
        case .up: action = "scrollUp"
        case .down: action = "scrollDown"
        case .left: action = "scrollRight"
        case .right: action = "scrollLeft"
        default: return false
        }
        guard accessAction(node, action) else { return false }
        accessScrolled = true
        return true
    }

    // The system's edit menu: UIEditMenuInteraction asks this view, the first
    // responder, what it can do, and calls it. For read-only selected text, we
    // present through an invisible non-editable UITextView proxy so UIKit
    // natively provides Copy, Look Up, Translate, Search Web, Learn..., and
    // Share... alongside custom SelectionActions without opening the keyboard.

    private var menuActions: [String] = []
    private var menuTargetRect: CGRect = .zero
    private var menuVisible = false
    private var selectionProxy: SelectionMenuProxyView?
    private lazy var popupMenuHost = PopupMenuHost(hostView: self)
    private lazy var editMenu: UIEditMenuInteraction = {
        let i = UIEditMenuInteraction(delegate: self)
        addInteraction(i)
        return i
    }()

    /// Whether the edit menu shows, which nothing but this view puts away.
    private var menuShown = false

    private func parseCustomMenuActions(_ rawActions: [String]) -> [(id: String, title: String)] {
        rawActions.compactMap { raw in
            guard raw.hasPrefix("custom:") else { return nil }
            let rest = String(raw.dropFirst("custom:".count))
            guard let sep = rest.firstIndex(of: ":") else { return nil }
            let actID = String(rest[..<sep])
            let title = String(rest[rest.index(after: sep)...])
            guard !actID.isEmpty, !title.isEmpty else { return nil }
            return (id: actID, title: title)
        }
    }

    private func ensureSelectionProxy() -> SelectionMenuProxyView {
        if let p = selectionProxy { return p }
        let p = SelectionMenuProxyView(frame: .zero)
        p.onCommand = { [weak self] cmd in
            guard let self else { return }
            self.edit(Event.textCommand(id: self.id, command: cmd))
        }
        addSubview(p)
        selectionProxy = p
        return p
    }

    func editMenuInteraction(
        _ interaction: UIEditMenuInteraction,
        menuFor configuration: UIEditMenuConfiguration,
        suggestedActions: [UIMenuElement]
    ) -> UIMenu? {
        let custom = parseCustomMenuActions(menuActions).map { act in
            UIAction(title: act.title) { [weak self] _ in
                guard let self else { return }
                self.edit(Event.textCommand(id: self.id, command: "custom:\(act.id)"))
            }
        }
        guard !custom.isEmpty else { return nil }
        var children = suggestedActions
        let customGroup = UIMenu(options: .displayInline, children: custom)
        children.insert(customGroup, at: 0)
        return UIMenu(children: children)
    }

    func presentPopupMenu(req: Int, at point: CGPoint, items: [PopupMenuItem], fallback: @escaping () -> Void) -> Bool {
        popupMenuHost.present(req: req, at: point, items: items, fallback: fallback)
    }

    func hideEditMenu() {
        selectionProxy?.dismissMenu()
        if menuShown || menuVisible {
            menuShown = false
            menuVisible = false
            menuActions = []
            menuTargetRect = .zero
            editMenu.dismissMenu()
        }
    }

    func editMenuInteraction(
        _ interaction: UIEditMenuInteraction,
        targetRectFor configuration: UIEditMenuConfiguration
    ) -> CGRect {
        if menuTargetRect != .zero {
            return menuTargetRect
        }
        return caret
    }

    func editMenuInteraction(
        _ interaction: UIEditMenuInteraction,
        willPresentMenuFor configuration: UIEditMenuConfiguration,
        animator: UIEditMenuInteractionAnimating
    ) {
        menuVisible = true
    }

    func editMenuInteraction(
        _ interaction: UIEditMenuInteraction,
        willDismissMenuFor configuration: UIEditMenuConfiguration,
        animator: UIEditMenuInteractionAnimating
    ) {
        menuVisible = false
    }

    func showMenu(_ c: ShowMenuCall) {
        let pb = UIPasteboard.general
        let hasPaste = pb.hasStrings || pb.hasURLs || Host.hasClipboardImage(pb)
        var nextActions = c.actions.filter { act in
            if act == "paste" { return hasPaste }
            if editing && act == "selectAll" {
                return length > 0 && !(selStart == 0 && selEnd == length)
            }
            return true
        }
        if editing && selStart == selEnd && length > 0 && !nextActions.contains("select") {
            nextActions.insert("select", at: 0)
        }
        // For focused editable inputs, still present UIEditMenuInteraction even
        // when nextActions is empty (e.g. empty field + empty clipboard) so iOS 17+
        // can surface native AutoFill (Contacts, Passwords, Credit Card, Scan Text).
        guard !nextActions.isEmpty || editing else {
            hideMenu()
            return
        }
        let pt = CGPoint(x: c.x, y: c.y)
        if !editing && !c.text.isEmpty {
            if menuShown || menuVisible {
                menuShown = false
                menuVisible = false
                editMenu.dismissMenu()
            }
            menuActions = nextActions
            let allowed = Set(nextActions.filter { !$0.hasPrefix("custom:") })
            let custom = parseCustomMenuActions(nextActions)
            ensureSelectionProxy().present(text: c.text, in: bounds, at: pt, allowed: allowed, custom: custom)
            return
        }
        selectionProxy?.dismissMenu()
        // Never resurrect the keyboard or edit menu if editing has already ended
        // (e.g. focus moved to a modal image lightbox while a menu call was in flight).
        guard editing else {
            hideMenu()
            return
        }
        menuShown = true
        if !isFirstResponder { becomeFirstResponder() }
        let lineH = max(caret.height, 20)
        let topClearance: CGFloat = selStart != selEnd ? 8 : 2
        let target = CGRect(
            x: max(8, min(bounds.width - 10, pt.x - 1)),
            y: max(0, pt.y - topClearance),
            width: 2,
            height: lineH + topClearance
        )
        // Flicker-free re-anchoring across multi-tap transitions (e.g. double -> triple tap):
        // smoothly animate menu position in place when the action set is unchanged.
        if menuVisible && nextActions == menuActions {
            menuTargetRect = target
            editMenu.updateVisibleMenuPosition(animated: true)
            return
        }
        menuActions = nextActions
        menuTargetRect = target
        let cfg = UIEditMenuConfiguration(identifier: nil, sourcePoint: CGPoint(x: target.midX, y: target.minY))
        cfg.preferredArrowDirection = .down
        editMenu.presentEditMenu(with: cfg)
    }

    func hideMenu() { hideEditMenu() }

    override func canPerformAction(_ action: Selector, withSender sender: Any?) -> Bool {
        switch action {
        case #selector(UIResponderStandardEditActions.cut(_:)):
            guard editing, selStart != selEnd else { return false }
            return menuVisible ? menuActions.contains("cut") : true
        case #selector(UIResponderStandardEditActions.copy(_:)):
            guard selStart != selEnd else { return false }
            return menuVisible ? menuActions.contains("copy") : true
        case #selector(UIResponderStandardEditActions.paste(_:)):
            guard editing else { return false }
            let pb = UIPasteboard.general
            return pb.hasStrings || pb.hasURLs || Host.hasClipboardImage(pb) || menuActions.contains("paste")
        case #selector(UIResponderStandardEditActions.select(_:)):
            guard editing, selStart == selEnd, length > 0 else { return false }
            return menuVisible ? menuActions.contains("select") : true
        case #selector(UIResponderStandardEditActions.selectAll(_:)):
            guard editing, length > 0, !(selStart == 0 && selEnd == length) else { return false }
            return menuVisible ? menuActions.contains("selectAll") : true
        case #selector(UIResponderStandardEditActions.delete(_:)):
            return false
        default:
            // Delegate other actions to UIResponder while editing so native iOS
            // AutoFill and Live Text (captureTextFromCamera:) work seamlessly.
            guard editing else { return false }
            return super.canPerformAction(action, withSender: sender)
        }
    }

    override func select(_ sender: Any?) { edit(Event.textCommand(id: id, command: "selectWord")) }

    override func cut(_ sender: Any?) { edit(Event.textCommand(id: id, command: "cut")) }
    override func copy(_ sender: Any?) { edit(Event.textCommand(id: id, command: "copy")) }
    override func paste(_ sender: Any?) {
        // Snapshot UIPasteboard synchronously inside UIKit's system-authorized paste(_:) callback
        // so iOS 16+ grants silent clipboard access (no "Allow Paste" prompt), while offloading
        // heavy image decode/transcode off the main thread before routing textCommand("paste").
        Host.shared.capturePasteSnapshotAsync { [weak self] in
            guard let self, self.editing else { return }
            self.edit(Event.textCommand(id: self.id, command: "paste"))
        }
    }

    override func canPaste(_ itemProviders: [NSItemProvider]) -> Bool {
        guard editing else { return false }
        return itemProviders.contains { provider in
            Host.hasImageProvider(provider)
                || provider.hasItemConformingToTypeIdentifier(UTType.plainText.identifier)
                || provider.canLoadObject(ofClass: NSString.self)
        }
    }

    override func paste(itemProviders: [NSItemProvider]) {
        guard editing else { return }
        if itemProviders.contains(where: Host.hasImageProvider) {
            Host.loadFirstImagePNG(from: itemProviders) { [weak self] data in
                guard let self, self.editing else { return }
                if let data, !data.isEmpty {
                    Host.shared.withPasteSnapshot(text: "", png: Array(data)) {
                        self.edit(Event.textCommand(id: self.id, command: "paste"))
                    }
                    return
                }
                self.paste(nil)
            }
            return
        }
        if let textProvider = itemProviders.first(where: { $0.canLoadObject(ofClass: NSString.self) }) {
            _ = textProvider.loadObject(ofClass: NSString.self) { [weak self] object, _ in
                let str = (object as? NSString) as String? ?? ""
                DispatchQueue.main.async {
                    guard let self, self.editing else { return }
                    if !str.isEmpty {
                        Host.shared.withPasteSnapshot(text: str, png: []) {
                            self.edit(Event.textCommand(id: self.id, command: "paste"))
                        }
                    } else {
                        self.paste(nil)
                    }
                }
            }
            return
        }
        paste(nil)
    }
    override func selectAll(_ sender: Any?) { edit(Event.textCommand(id: id, command: "selectAll")) }

    // The system's magnifier, while a finger drags a handle.

    private var loupe: UITextLoupeSession?

    func showMagnifier(_ c: ShowMagnifierCall) {
        let at = CGPoint(x: c.x, y: c.y)
        let candidate = CGRect(x: c.caretX, y: c.caretY, width: max(c.caretWidth, 2), height: c.caretHeight)
        let validCaret = c.caretHeight > 0 &&
            c.caretX.isFinite && c.caretY.isFinite && c.caretWidth.isFinite && c.caretHeight.isFinite &&
            bounds.insetBy(dx: -24, dy: -24).intersects(candidate)
        let target = validCaret ? candidate : CGRect(x: at.x - 1, y: at.y - 11, width: 2, height: 22)
        if let l = loupe {
            l.move(to: at, withCaretRect: target, trackingCaret: true)
        } else {
            let l = UITextLoupeSession.begin(at: at, fromSelectionWidgetView: nil, in: self)
            l?.move(to: at, withCaretRect: target, trackingCaret: true)
            loupe = l
        }
    }

    func hideMagnifier() {
        loupe?.invalidate()
        loupe = nil
    }
}

/// A position in the text being edited, in characters.
private final class Position: UITextPosition {
    let i: Int
    init(_ i: Int) { self.i = i }
}

private final class Range: UITextRange {
    let lo: Position, hi: Position
    init(_ a: Position, _ b: Position) {
        lo = a.i <= b.i ? a : b
        hi = a.i <= b.i ? b : a
    }
    override var start: UITextPosition { lo }
    override var end: UITextPosition { hi }
    override var isEmpty: Bool { lo.i == hi.i }
}

/// A line of a selection, for the system's text interactions.
private final class SelectionRect: UITextSelectionRect {
    let box: CGRect
    var starts = false, ends = false
    init(_ box: CGRect) { self.box = box }
    override var rect: CGRect { box }
    override var writingDirection: NSWritingDirection { .natural }
    override var containsStart: Bool { starts }
    override var containsEnd: Bool { ends }
    override var isVertical: Bool { false }
}

/// An element of native UI, as VoiceOver reads it.
final class AccessElement: UIAccessibilityElement {
    var node = 0
    var actions = 0
    var box = CGRect.zero
    weak var surface: SurfaceWindow?

    /// What makes VoiceOver say "text field", which UIKit's text fields have
    /// and names no constant for.
    private static let textEntry = UIAccessibilityTraits(rawValue: 1 << 18)
    /// platform.ActionScrollIntoView.
    private static let scrollIntoView = 1 << 5

    // platform.AccessRole and its states, as Go numbers them.
    private enum Role: Int {
        case group = 0, text, button, link, checkBox, radio, toggle, slider, progress, textField, image
        case popUpButton = 16, menuButton = 28, comboBox = 32, disclosure = 33
        case tab = 18, toggleButton = 31, menuItem = 40, heading = 43
    }

    /// The elements Go encoded, those of old that are still there among them.
    static func decode(_ b: [UInt8], in surface: SurfaceWindow, keeping old: [AccessElement]) -> [AccessElement] {
        let kept = Dictionary(old.map { ($0.node, $0) }, uniquingKeysWith: { a, _ in a })
        var out: [AccessElement] = []
        b.withUnsafeBytes { buf in
            var r = WireReader(buf)
            while r.at < buf.count {
                let node = r.int()
                let e = kept[node] ?? AccessElement(accessibilityContainer: surface)
                e.surface = surface
                e.node = node
                _ = r.int() // the parent: VoiceOver reads the elements in order
                let role = r.int()
                let label = r.string(), value = r.string(), hint = r.string()
                e.box = CGRect(x: r.float(), y: r.float(), width: r.float(), height: r.float())
                let states = r.int()
                e.actions = r.int()
                let level = r.int()
                e.accessibilityLabel = label
                e.accessibilityValue = value.isEmpty ? nil : value
                e.accessibilityHint = hint.isEmpty ? nil : hint
                e.accessibilityFrameInContainerSpace = e.box
                var traits: UIAccessibilityTraits = []
                switch Role(rawValue: role) {
                // What is chosen among others, and a button that stays
                // pressed, is selected while on, as UIKit's are.
                case .button, .popUpButton, .menuButton, .toggleButton, .disclosure, .menuItem, .tab, .radio: traits.insert(.button)
                case .checkBox, .toggle:
                    // As a UISwitch: VoiceOver reads the value as on or off,
                    // and 2 as mixed, which WebKit's check boxes give.
                    traits.insert([.button, .toggleButton])
                    if value.isEmpty { e.accessibilityValue = states & 8 != 0 ? "2" : states & 4 != 0 ? "1" : "0" }
                case .link: traits.insert(.link)
                case .slider: traits.insert(.adjustable)
                case .image: traits.insert(.image)
                case .heading: traits.insert(.header)
                case .textField: traits.insert(AccessElement.textEntry)
                case .text: traits.insert(.staticText)
                default: break
                }
                if role == Role.text.rawValue || role == Role.heading.rawValue { _ = level }
                if states & 2 != 0 { traits.insert(.notEnabled) }
                if states & 16 != 0 || states & 4 != 0 && !traits.contains(.toggleButton) { traits.insert(.selected) }
                if #available(iOS 18.0, *) {
                    // What always opens something says so while closed too.
                    switch Role(rawValue: role) {
                    case _ where states & 32 != 0: e.accessibilityExpandedStatus = .expanded
                    case .popUpButton, .menuButton, .comboBox, .disclosure: e.accessibilityExpandedStatus = .collapsed
                    default: e.accessibilityExpandedStatus = states & (1 << 17) != 0 ? .collapsed : .unsupported
                    }
                }
                e.accessibilityTraits = traits
                // Groups without a name of their own hold others, which
                // VoiceOver reads instead.
                if role == Role.group.rawValue && label.isEmpty && value.isEmpty { continue }
                out.append(e)
            }
        }
        return out
    }

    override func accessibilityActivate() -> Bool { surface?.accessAction(node, "press") ?? false }
    override func accessibilityIncrement() { _ = surface?.accessAction(node, "increment") }
    override func accessibilityDecrement() { _ = surface?.accessAction(node, "decrement") }
    override func accessibilityScroll(_ direction: UIAccessibilityScrollDirection) -> Bool { surface?.accessScroll(node, direction) ?? false }

    /// VoiceOver goes on to elements past the edge of what scrolls, which
    /// come into view then.
    override func accessibilityElementDidBecomeFocused() {
        if actions & AccessElement.scrollIntoView != 0 { _ = surface?.accessAction(node, "scrollIntoView") }
    }
}

/// Invisible read-only UITextView proxy used to present UIEditMenuInteraction
/// over non-editable selected text. Because it is a real non-editable UITextView
/// holding the selected string, UIKit automatically supplies Copy, Look Up,
/// Translate, Search Web, Learn..., and Share... in the system edit menu and its
/// iOS 26 overflow sheet while keeping the software keyboard closed.
private final class SelectionMenuProxyView: UITextView, UIEditMenuInteractionDelegate, UITextViewDelegate {
    var allowedActions: Set<String> = []
    var customActions: [(id: String, title: String)] = []
    var onCommand: ((String) -> Void)?
    private var menuSourcePoint: CGPoint = .zero

    private lazy var proxyEditMenu: UIEditMenuInteraction = {
        let i = UIEditMenuInteraction(delegate: self)
        addInteraction(i)
        return i
    }()

    override init(frame: CGRect, textContainer: NSTextContainer?) {
        super.init(frame: frame, textContainer: textContainer)
        isEditable = false
        isSelectable = true
        isScrollEnabled = false
        isUserInteractionEnabled = false
        isAccessibilityElement = false
        accessibilityElementsHidden = true
        backgroundColor = .clear
        textColor = .clear
        tintColor = .clear
        isOpaque = false
        alpha = 0.02
        clipsToBounds = true
        textContainerInset = .zero
        self.textContainer.lineFragmentPadding = 0
        delegate = self
        if #available(iOS 18.0, *) {
            writingToolsBehavior = .none
        }
    }

    required init?(coder: NSCoder) { fatalError() }

    override var canBecomeFirstResponder: Bool { true }

    func present(
        text selectedText: String,
        in parentBounds: CGRect,
        at point: CGPoint,
        allowed: Set<String>,
        custom: [(id: String, title: String)]
    ) {
        allowedActions = allowed
        customActions = custom

        let w: CGFloat = min(max(parentBounds.width - 32, 80), 240)
        let h: CGFloat = 24
        let ox = max(0, min(max(0, parentBounds.width - w), point.x - w / 2))
        let oy = max(0, min(max(0, parentBounds.height - h), point.y))
        frame = CGRect(x: ox, y: oy, width: w, height: h)

        self.text = selectedText
        let utf16Len = (selectedText as NSString).length
        selectedRange = NSRange(location: 0, length: utf16Len)

        menuSourcePoint = CGPoint(
            x: max(0, min(w, point.x - ox)),
            y: max(0, min(h, point.y - oy))
        )

        if !isFirstResponder {
            _ = becomeFirstResponder()
        }
        let cfg = UIEditMenuConfiguration(identifier: nil, sourcePoint: menuSourcePoint)
        cfg.preferredArrowDirection = .down
        proxyEditMenu.presentEditMenu(with: cfg)
    }

    func dismissMenu() {
        proxyEditMenu.dismissMenu()
        if isFirstResponder {
            _ = resignFirstResponder()
        }
    }

    private static func localizedSearchWebTitle() -> String {
        let lang = (Locale.preferredLanguages.first ?? "").lowercased()
        if lang.hasPrefix("zh-hant") || lang.hasPrefix("zh-tw") || lang.hasPrefix("zh-hk") {
            return "搜尋網頁"
        }
        if lang.hasPrefix("zh") {
            return "搜索网页"
        }
        return "Search Web"
    }

    private static func containsSearchWeb(_ elements: [UIMenuElement]) -> Bool {
        for el in elements {
            if let menu = el as? UIMenu {
                if containsSearchWeb(menu.children) { return true }
            } else if let cmd = el as? UICommand {
                let sel = NSStringFromSelector(cmd.action).lowercased()
                if sel.contains("searchweb") { return true }
                if cmd.title == "Search Web" || cmd.title == "搜索网页" || cmd.title == "搜尋網頁" { return true }
            } else if let act = el as? UIAction {
                if act.title == "Search Web" || act.title == "搜索网页" || act.title == "搜尋網頁" { return true }
            }
        }
        return false
    }

    private func makeSearchWebAction() -> UIAction? {
        let query = (self.text ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !query.isEmpty else { return nil }
        return UIAction(
            title: Self.localizedSearchWebTitle(),
            image: UIImage(systemName: "magnifyingglass")
        ) { [weak self] _ in
            guard let self else { return }
            var comps = URLComponents(string: "https://www.google.com/search")
            comps?.queryItems = [URLQueryItem(name: "q", value: query)]
            if let url = comps?.url {
                UIApplication.shared.open(url)
            }
            self.dismissMenu()
        }
    }

    private func buildCombinedMenu(suggestedActions: [UIMenuElement]) -> UIMenu? {
        let items = customActions.map { act in
            UIAction(title: act.title) { [weak self] _ in
                guard let self else { return }
                self.onCommand?("custom:\(act.id)")
                self.dismissMenu()
            }
        }
        var children = suggestedActions
        if !Self.containsSearchWeb(children), let searchAction = makeSearchWebAction() {
            if let idx = children.firstIndex(where: { ($0 as? UIMenu)?.identifier == .lookup }),
               let lookupMenu = children[idx] as? UIMenu {
                children[idx] = lookupMenu.replacingChildren(lookupMenu.children + [searchAction])
            } else {
                let searchGroup = UIMenu(options: .displayInline, children: [searchAction])
                if let shareIdx = children.firstIndex(where: { ($0 as? UIMenu)?.identifier == .share }) {
                    children.insert(searchGroup, at: shareIdx)
                } else {
                    children.append(searchGroup)
                }
            }
        }
        if !items.isEmpty {
            let customGroup = UIMenu(options: .displayInline, children: items)
            children.insert(customGroup, at: 0)
        }
        return UIMenu(children: children)
    }

    func editMenuInteraction(
        _ interaction: UIEditMenuInteraction,
        menuFor configuration: UIEditMenuConfiguration,
        suggestedActions: [UIMenuElement]
    ) -> UIMenu? {
        buildCombinedMenu(suggestedActions: suggestedActions)
    }

    func editMenuInteraction(
        _ interaction: UIEditMenuInteraction,
        targetRectFor configuration: UIEditMenuConfiguration
    ) -> CGRect {
        CGRect(x: menuSourcePoint.x - 1, y: menuSourcePoint.y, width: 2, height: 1)
    }

    func textView(
        _ textView: UITextView,
        editMenuForTextIn range: NSRange,
        suggestedActions: [UIMenuElement]
    ) -> UIMenu? {
        buildCombinedMenu(suggestedActions: suggestedActions)
    }

    override func canPerformAction(_ action: Selector, withSender sender: Any?) -> Bool {
        switch action {
        case #selector(UIResponderStandardEditActions.copy(_:)):
            return allowedActions.contains("copy") && selectedRange.length > 0
        case #selector(UIResponderStandardEditActions.selectAll(_:)):
            return allowedActions.contains("selectAll")
        case #selector(UIResponderStandardEditActions.cut(_:)),
             #selector(UIResponderStandardEditActions.paste(_:)),
             #selector(UIResponderStandardEditActions.delete(_:)):
            return false
        default:
            return super.canPerformAction(action, withSender: sender)
        }
    }

    override func copy(_ sender: Any?) {
        onCommand?("copy")
    }

    override func selectAll(_ sender: Any?) {
        onCommand?("selectAll")
    }
}

struct PopupMenuItem {
    let id: Int
    let label: String
    let enabled: Bool
    let checked: Bool
}

/// Presents on-demand app ContextMenus (e.g. Selectable's Copy / Select All)
/// using UIKit's native UIEditMenuInteraction (iOS 26 Liquid Glass callout)
/// anchored at the touch point without requiring first-responder focus or
/// opening the software keyboard.
final class PopupMenuHost: NSObject, UIEditMenuInteractionDelegate {
    private weak var hostView: UIView?
    private lazy var interaction: UIEditMenuInteraction = {
        let i = UIEditMenuInteraction(delegate: self)
        hostView?.addInteraction(i)
        return i
    }()

    private var activeReq: Int = 0
    private var activeMenu: UIMenu?
    private var targetPoint: CGPoint = .zero
    private var didPresent = false
    private var answered = false

    init(hostView: UIView) {
        self.hostView = hostView
        super.init()
    }

    deinit {
        cancelActiveIfUnanswered()
    }

    func cancelActiveIfUnanswered() {
        guard activeReq != 0, !answered else { return }
        let req = activeReq
        activeReq = 0
        activeMenu = nil
        answered = true
        Go.send(Event.menuPicked(req: req, item: 0))
    }

    func present(req: Int, at point: CGPoint, items: [PopupMenuItem], fallback: @escaping () -> Void) -> Bool {
        guard let view = hostView, view.window != nil else { return false }
        cancelActiveIfUnanswered()

        let menu = buildMenu(req: req, items: items)
        guard !menu.children.isEmpty else { return false }

        let bounds = view.bounds
        let safeTop = max(view.safeAreaInsets.top + 16, 16)
        let raw = (point == .zero) ? CGPoint(x: bounds.midX, y: bounds.midY) : point
        let clamped = CGPoint(
            x: min(max(raw.x, 16), max(16, bounds.width - 16)),
            y: min(max(raw.y, safeTop), max(safeTop, bounds.height - 16))
        )

        activeReq = req
        activeMenu = menu
        targetPoint = clamped
        didPresent = false
        answered = false

        _ = interaction
        let cfg = UIEditMenuConfiguration(identifier: NSNumber(value: req), sourcePoint: clamped)
        cfg.preferredArrowDirection = clamped.y > safeTop + 80 ? .down : .up
        interaction.presentEditMenu(with: cfg)

        // Safety fallback: if UIKit suppresses UIEditMenuInteraction presentation
        // (e.g. during a view-controller transition), fall back to UIAlertController
        // so Go's PopupMenu request loop never stalls.
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.35) { [weak self] in
            guard let self else { return }
            guard self.activeReq == req, !self.didPresent, !self.answered else { return }
            self.activeReq = 0
            self.activeMenu = nil
            self.answered = true
            fallback()
        }
        return true
    }

    private func buildMenu(req: Int, items: [PopupMenuItem]) -> UIMenu {
        var groups: [[UIMenuElement]] = [[]]
        for it in items {
            if it.id == 0 {
                if !(groups.last?.isEmpty ?? true) {
                    groups.append([])
                }
                continue
            }
            let title = Self.localizedTitle(it.label)
            let symbol = Self.symbolName(for: it.label)
            let img = symbol.flatMap { UIImage(systemName: $0) }
            var attrs: UIMenuElement.Attributes = []
            if !it.enabled { attrs.insert(.disabled) }
            let itemID = it.id
            let act = UIAction(
                title: title,
                image: img,
                attributes: attrs,
                state: it.checked ? .on : .off
            ) { [weak self] _ in
                self?.finish(req: req, item: itemID)
            }
            groups[groups.count - 1].append(act)
        }
        let nonEmpty = groups.filter { !$0.isEmpty }
        if nonEmpty.count <= 1 {
            return UIMenu(title: "", children: nonEmpty.first ?? [])
        }
        let inlineMenus = nonEmpty.map { UIMenu(title: "", options: .displayInline, children: $0) }
        return UIMenu(title: "", children: inlineMenus)
    }

    private func finish(req: Int, item: Int) {
        guard activeReq == req, !answered else { return }
        answered = true
        activeReq = 0
        activeMenu = nil
        Go.send(Event.menuPicked(req: req, item: item))
    }

    func editMenuInteraction(
        _ interaction: UIEditMenuInteraction,
        menuFor configuration: UIEditMenuConfiguration,
        suggestedActions: [UIMenuElement]
    ) -> UIMenu? {
        activeMenu
    }

    func editMenuInteraction(
        _ interaction: UIEditMenuInteraction,
        targetRectFor configuration: UIEditMenuConfiguration
    ) -> CGRect {
        CGRect(x: targetPoint.x - 1, y: targetPoint.y, width: 2, height: 1)
    }

    func editMenuInteraction(
        _ interaction: UIEditMenuInteraction,
        willPresentMenuFor configuration: UIEditMenuConfiguration,
        animator: UIEditMenuInteractionAnimating
    ) {
        didPresent = true
    }

    func editMenuInteraction(
        _ interaction: UIEditMenuInteraction,
        willDismissMenuFor configuration: UIEditMenuConfiguration,
        animator: UIEditMenuInteractionAnimating
    ) {
        let req = activeReq
        if req != 0 {
            finish(req: req, item: 0)
        }
    }

    static func localizedTitle(_ raw: String) -> String {
        let lang = (Locale.preferredLanguages.first ?? "").lowercased()
        let isZhHant = lang.hasPrefix("zh-hant") || lang.hasPrefix("zh-tw") || lang.hasPrefix("zh-hk")
        let isZh = lang.hasPrefix("zh")
        guard isZh else { return raw }
        switch raw {
        case "Copy":
            return isZhHant ? "拷貝" : "拷贝"
        case "Cut":
            return isZhHant ? "剪下" : "剪切"
        case "Paste":
            return isZhHant ? "貼上" : "粘贴"
        case "Select All":
            return isZhHant ? "全選" : "全选"
        case "Undo":
            return isZhHant ? "還原" : "撤销"
        case "Delete":
            return isZhHant ? "刪除" : "删除"
        case "Copy as Markdown":
            return isZhHant ? "拷貝為 Markdown" : "拷贝为 Markdown"
        default:
            return raw
        }
    }

    private static func symbolName(for raw: String) -> String? {
        switch raw {
        case "Copy", "拷贝", "复制", "拷貝", "Copy as Markdown":
            return "doc.on.doc"
        case "Cut", "剪切", "剪下":
            return "scissors"
        case "Paste", "粘贴", "貼上":
            return "doc.on.clipboard"
        case "Select All", "全选", "全選":
            return "selection.pin.in.out"
        case "Undo", "撤销", "還原":
            return "arrow.uturn.backward"
        case "Delete", "删除", "刪除":
            return "trash"
        default:
            return nil
        }
    }
}
