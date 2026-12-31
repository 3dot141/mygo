// Native iOS 26+ Liquid Glass expandable quick-input button (UIGlassEffect + UITextField).
// Resting state: 56x56 interactive UIGlassEffect capsule circle sampling live Metal pixels underneath.
// Tapped state: morphs the exact same UIGlassEffect view with a UIKit spring into a floating
// full-width glass capsule containing a native UITextField that tracks the iOS keyboard smoothly.

import UIKit

final class NativeQuickInputOverlayView: UIView, UITextFieldDelegate {
    private struct AnchorSpec {
        let anchorID: Int
        let frame: CGRect
        let clip: CGRect
        let covers: [CGRect]
        let symbol: String
        let label: String
        let placeholder: String
        let actionOnly: Bool
        let iconPNG: [UInt8]
        let iconTemplate: Bool
        let iconSize: CGFloat
    }

    private final class Entry {
        let anchorID: Int
        let glassView: UIVisualEffectView
        let iconButton: UIButton
        let closeButton: UIButton
        let textField: UITextField
        let sendButton: UIButton
        var collapsedFrame: CGRect = .zero
        var clip: CGRect = .zero
        var covers: [CGRect] = []
        var symbol: String = ""
        var iconPNG: [UInt8] = []
        var iconTemplate: Bool = true
        var iconSize: CGFloat = 0
        var label: String = ""
        var placeholder: String = ""
        var actionOnly: Bool = false
        var expanded: Bool = false

        init(anchorID: Int) {
            self.anchorID = anchorID
            let gv: UIVisualEffectView
            if #available(iOS 26.0, *) {
                let eff = UIGlassEffect(style: .regular)
                eff.isInteractive = true
                gv = UIVisualEffectView(effect: eff)
                gv.cornerConfiguration = .capsule()
            } else {
                gv = UIVisualEffectView(effect: UIBlurEffect(style: .systemChromeMaterial))
                gv.layer.cornerRadius = 28
                gv.layer.masksToBounds = true
                gv.layer.borderWidth = 0.5
                gv.layer.borderColor = UIColor.separator.withAlphaComponent(0.35).cgColor
            }
            self.glassView = gv

            let ib = UIButton(type: .system)
            ib.tintColor = .label
            self.iconButton = ib

            let cb = UIButton(type: .system)
            let xCfg = UIImage.SymbolConfiguration(pointSize: 15, weight: .semibold)
            cb.setImage(UIImage(systemName: "xmark", withConfiguration: xCfg), for: .normal)
            cb.tintColor = .secondaryLabel
            cb.alpha = 0
            cb.isHidden = true
            self.closeButton = cb

            let tf = UITextField()
            tf.font = UIFont.systemFont(ofSize: 16, weight: .regular)
            tf.textColor = .label
            tf.returnKeyType = .send
            tf.enablesReturnKeyAutomatically = true
            tf.autocorrectionType = .default
            tf.alpha = 0
            tf.isHidden = true
            self.textField = tf

            let sb = UIButton(type: .system)
            let sCfg = UIImage.SymbolConfiguration(pointSize: 15, weight: .bold)
            sb.setImage(UIImage(systemName: "arrow.up", withConfiguration: sCfg), for: .normal)
            sb.layer.cornerRadius = 18
            sb.layer.masksToBounds = true
            sb.alpha = 0
            sb.isHidden = true
            self.sendButton = sb

            gv.contentView.addSubview(ib)
            gv.contentView.addSubview(cb)
            gv.contentView.addSubview(tf)
            gv.contentView.addSubview(sb)
        }

        func takesCollapsed(_ p: CGPoint) -> Bool {
            !glassView.isHidden && clip.contains(p) && !covers.contains { $0.contains(p) }
        }

        func updateSendAppearance() {
            let hasText = !(textField.text ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            sendButton.backgroundColor = hasText ? UIColor.label : UIColor.secondarySystemFill
            sendButton.tintColor = hasText ? UIColor.systemBackground : UIColor.tertiaryLabel
            sendButton.isEnabled = hasText
        }

        func layoutSubviewsForState() {
            let b = glassView.contentView.bounds
            iconButton.frame = b
            let padL: CGFloat = 10
            let padR: CGFloat = 9
            let btnSize: CGFloat = 36
            let midY = b.midY
            closeButton.frame = CGRect(x: padL, y: midY - btnSize / 2, width: btnSize, height: btnSize)
            sendButton.frame = CGRect(x: max(padL + btnSize + 8, b.width - padR - btnSize), y: midY - btnSize / 2, width: btnSize, height: btnSize)
            let tfX = closeButton.frame.maxX + 4
            let tfW = max(0, sendButton.frame.minX - tfX - 8)
            textField.frame = CGRect(x: tfX, y: 0, width: tfW, height: b.height)
        }
    }

    private var entries: [Int: Entry] = [:]
    private var order: [Int] = []
    private var windowID: Int = 0
    private var hasShownButton = false
    private var expandedAnchorID: Int?
    private var keyboardHeight: CGFloat = 0

    private let backdrop: UIControl = {
        let v = UIControl()
        v.backgroundColor = .clear
        v.isHidden = true
        return v
    }()

    private lazy var lightHaptic = UIImpactFeedbackGenerator(style: .light)
    private lazy var mediumHaptic = UIImpactFeedbackGenerator(style: .medium)

    override init(frame: CGRect) {
        super.init(frame: frame)
        isOpaque = false
        backgroundColor = .clear
        backdrop.frame = bounds
        backdrop.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        backdrop.addTarget(self, action: #selector(backdropTapped), for: .touchUpInside)
        addSubview(backdrop)

        NotificationCenter.default.addObserver(
            self,
            selector: #selector(keyboardChanged(_:)),
            name: UIResponder.keyboardWillChangeFrameNotification,
            object: nil
        )
        NotificationCenter.default.addObserver(
            self,
            selector: #selector(keyboardWillHide(_:)),
            name: UIResponder.keyboardWillHideNotification,
            object: nil
        )
    }

    required init?(coder: NSCoder) { fatalError() }

    deinit {
        NotificationCenter.default.removeObserver(self)
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        backdrop.frame = bounds
        if let aid = expandedAnchorID, let entry = entries[aid], entry.expanded {
            entry.glassView.frame = expandedFrame()
            entry.layoutSubviewsForState()
        }
    }

    override func hitTest(_ point: CGPoint, with event: UIEvent?) -> UIView? {
        if let aid = expandedAnchorID, let entry = entries[aid], entry.expanded {
            let local = convert(point, to: entry.glassView)
            if entry.glassView.point(inside: local, with: event) {
                return entry.glassView.hitTest(local, with: event) ?? entry.glassView
            }
            return backdrop
        }
        for id in order.reversed() {
            guard let entry = entries[id], entry.takesCollapsed(point) else { continue }
            let local = convert(point, to: entry.glassView)
            if entry.glassView.point(inside: local, with: event) {
                return entry.glassView.hitTest(local, with: event) ?? entry.iconButton
            }
        }
        return nil
    }

    func apply(_ data: [UInt8], windowID: Int) {
        self.windowID = windowID
        let specs = Self.decodeAnchors(data)
        var activeIDs = Set<Int>()
        var newOrder: [Int] = []

        for spec in specs {
            activeIDs.insert(spec.anchorID)
            newOrder.append(spec.anchorID)

            let isNew: Bool
            let entry: Entry
            if let existing = entries[spec.anchorID] {
                entry = existing
                isNew = false
            } else {
                entry = Entry(anchorID: spec.anchorID)
                isNew = true
                entry.iconButton.tag = spec.anchorID
                entry.iconButton.addTarget(self, action: #selector(iconTapped(_:)), for: .touchUpInside)
                let lp = UILongPressGestureRecognizer(target: self, action: #selector(iconLongPressed(_:)))
                lp.minimumPressDuration = 0.42
                entry.iconButton.addGestureRecognizer(lp)

                entry.closeButton.tag = spec.anchorID
                entry.closeButton.addTarget(self, action: #selector(closeTapped(_:)), for: .touchUpInside)

                entry.sendButton.tag = spec.anchorID
                entry.sendButton.addTarget(self, action: #selector(sendTapped(_:)), for: .touchUpInside)

                entry.textField.tag = spec.anchorID
                entry.textField.delegate = self
                entry.textField.addTarget(self, action: #selector(textEdited(_:)), for: .editingChanged)

                entries[spec.anchorID] = entry
                addSubview(entry.glassView)
            }

            let prevFrame = entry.collapsedFrame
            entry.collapsedFrame = spec.frame
            entry.clip = spec.clip
            entry.covers = spec.covers
            entry.actionOnly = spec.actionOnly
            if spec.actionOnly && entry.expanded {
                setExpanded(false, for: spec.anchorID)
            }

            let iconChanged = entry.symbol != spec.symbol ||
                entry.iconPNG != spec.iconPNG ||
                entry.iconTemplate != spec.iconTemplate ||
                entry.iconSize != spec.iconSize ||
                entry.iconButton.image(for: .normal) == nil
            if iconChanged {
                entry.symbol = spec.symbol
                entry.iconPNG = spec.iconPNG
                entry.iconTemplate = spec.iconTemplate
                entry.iconSize = spec.iconSize
                if !spec.iconPNG.isEmpty, let raw = UIImage(data: Data(spec.iconPNG)), let cg = raw.cgImage {
                    let targetPt: CGFloat = spec.iconSize > 0 ? spec.iconSize : 24
                    let longest = CGFloat(max(cg.width, cg.height))
                    let scale = max(1, longest / targetPt)
                    let scaled = UIImage(cgImage: cg, scale: scale, orientation: .up)
                    let rendered = spec.iconTemplate
                        ? scaled.withRenderingMode(.alwaysTemplate)
                        : scaled.withRenderingMode(.alwaysOriginal)
                    entry.iconButton.setImage(rendered, for: .normal)
                } else {
                    let symName = spec.symbol.isEmpty ? "sparkles" : spec.symbol
                    // Filled symbols like "sparkles" carry ~2.5x ink weight of stroke glyphs ("square.and.pencil", "plus");
                    // use a lighter, slightly smaller configuration so all three dock triggers match optically.
                    let cfg: UIImage.SymbolConfiguration
                    if symName == "sparkles" || symName == "sparkle" {
                        cfg = UIImage.SymbolConfiguration(pointSize: 18, weight: .thin)
                    } else {
                        cfg = UIImage.SymbolConfiguration(pointSize: 19, weight: .regular)
                    }
                    entry.iconButton.setImage(UIImage(systemName: symName, withConfiguration: cfg), for: .normal)
                }
            }
            if entry.label != spec.label {
                entry.label = spec.label
                entry.iconButton.accessibilityLabel = spec.label.isEmpty ? nil : spec.label
            }
            if entry.placeholder != spec.placeholder {
                entry.placeholder = spec.placeholder
                entry.textField.placeholder = spec.placeholder
            }

            if !entry.expanded {
                let center = CGPoint(x: spec.frame.midX, y: spec.frame.midY)
                let occluded = spec.covers.contains { $0.contains(center) }
                let hidden = spec.clip.isEmpty || spec.frame.isEmpty || occluded
                entry.glassView.isHidden = hidden
                if prevFrame != spec.frame || isNew {
                    entry.glassView.bounds = CGRect(origin: .zero, size: spec.frame.size)
                    entry.glassView.center = center
                    entry.layoutSubviewsForState()
                }
                if isNew && !hidden && hasShownButton {
                    entry.glassView.alpha = 0
                    entry.glassView.transform = CGAffineTransform(translationX: 0, y: 12)
                    UIView.animate(withDuration: 0.18, delay: 0, options: [.curveEaseOut, .allowUserInteraction]) {
                        entry.glassView.alpha = 1
                        entry.glassView.transform = .identity
                    }
                }
                if !hidden {
                    hasShownButton = true
                }
            }
            bringSubviewToFront(entry.glassView)
        }

        order = newOrder
        for (id, entry) in entries where !activeIDs.contains(id) {
            entries.removeValue(forKey: id)
            if expandedAnchorID == id {
                entry.textField.resignFirstResponder()
                expandedAnchorID = nil
                backdrop.isHidden = true
                entry.glassView.removeFromSuperview()
                continue
            }
            let v = entry.glassView
            v.isUserInteractionEnabled = false
            if v.isHidden || v.alpha <= 0.01 {
                v.removeFromSuperview()
            } else {
                UIView.animate(withDuration: 0.16, delay: 0, options: [.curveEaseOut, .beginFromCurrentState, .allowUserInteraction]) {
                    v.alpha = 0
                    v.transform = CGAffineTransform(translationX: 0, y: 18)
                } completion: { _ in
                    v.removeFromSuperview()
                }
            }
        }
    }

    private func expandedFrame() -> CGRect {
        let barH: CGFloat = 54
        let padX: CGFloat = 14
        let bottomInset = max(keyboardHeight, safeAreaInsets.bottom)
        let y = max(safeAreaInsets.top + 12, bounds.height - bottomInset - barH - 10)
        return CGRect(x: padX, y: y, width: max(120, bounds.width - padX * 2), height: barH)
    }

    private func setExpanded(_ expand: Bool, for anchorID: Int) {
        guard let entry = entries[anchorID] else { return }
        if entry.expanded == expand { return }
        entry.expanded = expand
        if expand {
            expandedAnchorID = anchorID
            backdrop.isHidden = false
            bringSubviewToFront(backdrop)
            bringSubviewToFront(entry.glassView)
            entry.closeButton.isHidden = false
            entry.textField.isHidden = false
            entry.sendButton.isHidden = false
            entry.updateSendAppearance()
            Go.send(Event.nativeQuickInputExpanded(id: windowID, anchor: anchorID, expanded: true))

            let target = expandedFrame()
            UIView.animate(springDuration: 0.36, bounce: 0.16, initialSpringVelocity: 0.3) {
                entry.glassView.frame = target
                entry.layoutSubviewsForState()
                entry.iconButton.alpha = 0
                entry.closeButton.alpha = 1
                entry.textField.alpha = 1
                entry.sendButton.alpha = 1
            } completion: { _ in
                if entry.expanded {
                    entry.iconButton.isHidden = true
                }
            }
            entry.textField.becomeFirstResponder()
        } else {
            entry.textField.resignFirstResponder()
            if expandedAnchorID == anchorID {
                expandedAnchorID = nil
            }
            backdrop.isHidden = true
            entry.iconButton.isHidden = false
            Go.send(Event.nativeQuickInputExpanded(id: windowID, anchor: anchorID, expanded: false))

            let target = entry.collapsedFrame
            UIView.animate(springDuration: 0.30, bounce: 0.12, initialSpringVelocity: 0.2) {
                entry.glassView.frame = target
                entry.layoutSubviewsForState()
                entry.iconButton.alpha = 1
                entry.closeButton.alpha = 0
                entry.textField.alpha = 0
                entry.sendButton.alpha = 0
            } completion: { _ in
                if !entry.expanded {
                    entry.closeButton.isHidden = true
                    entry.textField.isHidden = true
                    entry.sendButton.isHidden = true
                }
            }
        }
    }

    private func submit(anchorID: Int) {
        guard let entry = entries[anchorID] else { return }
        let trimmed = (entry.textField.text ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return }
        lightHaptic.impactOccurred()
        entry.textField.text = ""
        entry.updateSendAppearance()
        setExpanded(false, for: anchorID)
        Go.send(Event.nativeQuickInputSubmit(id: windowID, anchor: anchorID, text: trimmed))
    }

    @objc private func iconTapped(_ sender: UIButton) {
        lightHaptic.impactOccurred()
        if let entry = entries[sender.tag], entry.actionOnly {
            Go.send(Event.nativeQuickInputOpen(id: windowID, anchor: sender.tag))
            return
        }
        setExpanded(true, for: sender.tag)
    }

    @objc private func iconLongPressed(_ g: UILongPressGestureRecognizer) {
        guard g.state == .began, let btn = g.view as? UIButton else { return }
        mediumHaptic.impactOccurred()
        Go.send(Event.nativeQuickInputOpen(id: windowID, anchor: btn.tag))
    }

    @objc private func closeTapped(_ sender: UIButton) {
        lightHaptic.impactOccurred()
        setExpanded(false, for: sender.tag)
    }

    @objc private func sendTapped(_ sender: UIButton) {
        submit(anchorID: sender.tag)
    }

    @objc private func backdropTapped() {
        if let aid = expandedAnchorID {
            setExpanded(false, for: aid)
        }
    }

    @objc private func textEdited(_ tf: UITextField) {
        entries[tf.tag]?.updateSendAppearance()
    }

    func textFieldShouldReturn(_ textField: UITextField) -> Bool {
        submit(anchorID: textField.tag)
        return false
    }

    @objc private func keyboardChanged(_ note: Notification) {
        guard let info = note.userInfo,
              let endFrame = (info[UIResponder.keyboardFrameEndUserInfoKey] as? NSValue)?.cgRectValue else { return }
        let localEnd = convert(endFrame, from: nil)
        let overlap = max(0, bounds.maxY - localEnd.minY)
        keyboardHeight = overlap
        guard let aid = expandedAnchorID, let entry = entries[aid], entry.expanded else { return }
        let duration = (info[UIResponder.keyboardAnimationDurationUserInfoKey] as? Double) ?? 0.25
        let curveRaw = (info[UIResponder.keyboardAnimationCurveUserInfoKey] as? UInt) ?? 7
        let opts = UIView.AnimationOptions(rawValue: curveRaw << 16)
        UIView.animate(withDuration: duration, delay: 0, options: [opts, .beginFromCurrentState]) {
            entry.glassView.frame = self.expandedFrame()
            entry.layoutSubviewsForState()
        }
    }

    @objc private func keyboardWillHide(_ note: Notification) {
        keyboardHeight = 0
        guard let aid = expandedAnchorID, let entry = entries[aid], entry.expanded else { return }
        let duration = (note.userInfo?[UIResponder.keyboardAnimationDurationUserInfoKey] as? Double) ?? 0.22
        UIView.animate(withDuration: duration) {
            entry.glassView.frame = self.expandedFrame()
            entry.layoutSubviewsForState()
        }
    }

    private static func decodeAnchors(_ data: [UInt8]) -> [AnchorSpec] {
        guard !data.isEmpty else { return [] }
        return data.withUnsafeBytes { buf in
            var r = WireReader(buf)
            let count = r.int()
            var out: [AnchorSpec] = []
            out.reserveCapacity(max(0, count))
            for _ in 0..<max(0, count) {
                guard r.at < buf.count else { break }
                let anchorID = r.int()
                let frame = CGRect(x: r.float(), y: r.float(), width: r.float(), height: r.float())
                let clip = CGRect(x: r.float(), y: r.float(), width: r.float(), height: r.float())
                let coverCount = r.int()
                var covers: [CGRect] = []
                covers.reserveCapacity(max(0, coverCount))
                for _ in 0..<max(0, coverCount) {
                    covers.append(CGRect(x: r.float(), y: r.float(), width: r.float(), height: r.float()))
                }
                let symbol = r.string()
                let label = r.string()
                let placeholder = r.string()
                let actionOnly = r.bool()
                let iconPNG: [UInt8] = r.at < buf.count ? r.bytes() : []
                let iconTemplate: Bool = r.at < buf.count ? r.bool() : true
                let iconSize: CGFloat = r.at < buf.count ? CGFloat(r.float()) : 0
                out.append(AnchorSpec(
                    anchorID: anchorID, frame: frame, clip: clip, covers: covers,
                    symbol: symbol, label: label, placeholder: placeholder, actionOnly: actionOnly,
                    iconPNG: iconPNG, iconTemplate: iconTemplate, iconSize: iconSize
                ))
            }
            return out
        }
    }
}
