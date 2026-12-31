// Native iOS 26+ Liquid Glass floating tab bar dock (UIGlassEffect + interactive droplet lens).
// Samples live Metal pixels directly underneath via UIKit's real UIGlassEffect, with spring-gliding
// selection pill and an interactive Liquid Glass lens while pressing or scrubbing across tabs.

import UIKit

final class NativeTabDockOverlayView: UIView {
    private struct TabItemSpec: Equatable {
        let symbol: String
        let label: String
        let badge: Int
        let active: Bool
    }

    private struct AnchorSpec {
        let anchorID: Int
        let frame: CGRect
        let clip: CGRect
        let covers: [CGRect]
        let items: [TabItemSpec]
    }

    private final class TabSlotView: UIView {
        let iconView = UIImageView()
        let titleLabel = UILabel()
        let badgeDot = UIView()
        private var lastSymbol: String = ""
        private var lastActive: Bool = false

        override init(frame: CGRect) {
            super.init(frame: frame)
            isUserInteractionEnabled = false

            iconView.contentMode = .scaleAspectFit
            addSubview(iconView)

            titleLabel.font = UIFont.systemFont(ofSize: 10, weight: .medium)
            titleLabel.textAlignment = .center
            titleLabel.lineBreakMode = .byTruncatingTail
            addSubview(titleLabel)

            badgeDot.backgroundColor = .systemBlue
            badgeDot.layer.cornerRadius = 3.5
            badgeDot.isHidden = true
            addSubview(badgeDot)
        }

        required init?(coder: NSCoder) { fatalError() }

        func configure(item: TabItemSpec, highlighted: Bool) {
            titleLabel.text = item.label
            badgeDot.isHidden = item.badge <= 0

            let tint: UIColor = highlighted ? .label : .secondaryLabel
            iconView.tintColor = tint
            titleLabel.textColor = tint
            titleLabel.font = UIFont.systemFont(ofSize: 10, weight: highlighted ? .semibold : .medium)

            if lastSymbol != item.symbol || lastActive != highlighted {
                lastSymbol = item.symbol
                lastActive = highlighted
                let sym = item.symbol.isEmpty ? "circle" : item.symbol
                let cfg = UIImage.SymbolConfiguration(pointSize: 17, weight: highlighted ? .semibold : .medium)
                iconView.image = UIImage(systemName: sym, withConfiguration: cfg)
            }
        }

        override func layoutSubviews() {
            super.layoutSubviews()
            let w = bounds.width
            let h = bounds.height
            let iconSize: CGFloat = 22
            let iconY: CGFloat = max(4, (h - 34) * 0.5)
            iconView.frame = CGRect(x: (w - iconSize) * 0.5, y: iconY, width: iconSize, height: 20)
            titleLabel.frame = CGRect(x: 4, y: iconView.frame.maxY + 2, width: max(0, w - 8), height: 12)
            badgeDot.frame = CGRect(x: iconView.frame.maxX - 3, y: iconView.frame.minY - 1, width: 7, height: 7)
        }
    }

    private final class DockCapsuleView: UIView {
        let anchorID: Int
        let glassView: UIVisualEffectView
        let restSelectionView = UIView()
        let scrubLensView: UIVisualEffectView
        var slots: [TabSlotView] = []
        var items: [TabItemSpec] = []
        var activeIndex: Int = 0
        var onSelect: ((Int) -> Void)?

        private let padX: CGFloat = 5
        private let padY: CGFloat = 4
        private let selectionHaptic = UISelectionFeedbackGenerator()
        private var tracking = false
        private var scrubbing = false
        private var touchStartX: CGFloat = 0
        private var scrubIdx: Int = -1
        private var scrubCenterX: CGFloat = 0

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

            let lv: UIVisualEffectView
            if #available(iOS 26.0, *) {
                let lensEff = UIGlassEffect(style: .clear)
                lensEff.isInteractive = true
                lv = UIVisualEffectView(effect: lensEff)
                lv.cornerConfiguration = .capsule()
            } else {
                lv = UIVisualEffectView(effect: UIBlurEffect(style: .systemThinMaterial))
                lv.layer.cornerRadius = 24
                lv.layer.masksToBounds = true
            }
            lv.isUserInteractionEnabled = false
            lv.alpha = 0
            self.scrubLensView = lv

            super.init(frame: .zero)
            isOpaque = false
            backgroundColor = .clear
            isMultipleTouchEnabled = false

            gv.isUserInteractionEnabled = false
            addSubview(gv)

            restSelectionView.isUserInteractionEnabled = false
            restSelectionView.backgroundColor = UIColor { traits in
                if traits.userInterfaceStyle == .dark {
                    return UIColor(white: 1.0, alpha: 0.14)
                }
                return UIColor(white: 0.0, alpha: 0.08)
            }
            gv.contentView.addSubview(restSelectionView)
            gv.contentView.addSubview(lv)
        }

        required init?(coder: NSCoder) { fatalError() }

        func apply(items newItems: [TabItemSpec]) {
            let prevActive = activeIndex
            let countChanged = slots.count != newItems.count
            items = newItems
            if countChanged {
                for s in slots { s.removeFromSuperview() }
                slots = newItems.map { _ in
                    let sv = TabSlotView()
                    glassView.contentView.addSubview(sv)
                    return sv
                }
            }
            let nextActive = newItems.firstIndex(where: { $0.active }) ?? 0
            activeIndex = nextActive
            updateSlotStyles()

            if !tracking {
                if !countChanged && prevActive != nextActive && bounds.width > 0 {
                    UIView.animate(springDuration: 0.36, bounce: 0.22, initialSpringVelocity: 0.3) {
                        self.layoutSelection(animated: false)
                    }
                } else {
                    setNeedsLayout()
                }
            }
        }

        private func updateSlotStyles() {
            let hl = scrubbing && scrubIdx >= 0 ? scrubIdx : activeIndex
            for (i, slot) in slots.enumerated() where i < items.count {
                slot.configure(item: items[i], highlighted: i == hl)
            }
        }

        private func trackMetrics() -> (trackW: CGFloat, slotW: CGFloat, slotH: CGFloat) {
            let count = max(1, slots.count)
            let trackW = max(0, bounds.width - padX * 2)
            let slotW = trackW / CGFloat(count)
            let slotH = max(0, bounds.height - padY * 2)
            return (trackW, slotW, slotH)
        }

        private func slotFrame(index: Int) -> CGRect {
            let (_, slotW, slotH) = trackMetrics()
            let clamped = max(0, min(max(0, slots.count - 1), index))
            return CGRect(x: padX + CGFloat(clamped) * slotW, y: padY, width: slotW, height: slotH)
        }

        private func layoutSelection(animated: Bool) {
            guard !slots.isEmpty, bounds.width > 0 else { return }
            let (_, slotW, slotH) = trackMetrics()
            let targetFrame: CGRect
            if scrubbing {
                let minX = padX
                let maxX = max(padX, bounds.width - padX - slotW)
                let x = max(minX, min(maxX, scrubCenterX - slotW * 0.5))
                targetFrame = CGRect(x: x, y: padY, width: slotW, height: slotH)
            } else {
                targetFrame = slotFrame(index: activeIndex)
            }

            let applyFrames = {
                self.restSelectionView.frame = targetFrame
                self.restSelectionView.layer.cornerRadius = targetFrame.height * 0.5
                self.scrubLensView.bounds = CGRect(origin: .zero, size: targetFrame.size)
                self.scrubLensView.center = CGPoint(x: targetFrame.midX, y: targetFrame.midY)
                if #unavailable(iOS 26.0) {
                    self.scrubLensView.layer.cornerRadius = targetFrame.height * 0.5
                }
            }
            if animated {
                UIView.animate(springDuration: 0.34, bounce: 0.22, initialSpringVelocity: 0.25, animations: applyFrames)
            } else {
                applyFrames()
            }
        }

        override func layoutSubviews() {
            super.layoutSubviews()
            glassView.frame = bounds
            if #unavailable(iOS 26.0) {
                glassView.layer.cornerRadius = bounds.height * 0.5
            }
            let (_, slotW, slotH) = trackMetrics()
            for (i, slot) in slots.enumerated() {
                slot.frame = CGRect(x: padX + CGFloat(i) * slotW, y: padY, width: slotW, height: slotH)
            }
            layoutSelection(animated: false)
        }

        private func indexForX(_ x: CGFloat) -> Int {
            guard !slots.isEmpty else { return 0 }
            let (_, slotW, _) = trackMetrics()
            guard slotW > 0 else { return 0 }
            let raw = Int(floor((x - padX) / slotW))
            return max(0, min(slots.count - 1, raw))
        }

        private func setLensElevated(_ elevated: Bool) {
            glassView.contentView.bringSubviewToFront(scrubLensView)
            for s in slots { glassView.contentView.bringSubviewToFront(s) }
            UIView.animate(springDuration: 0.24, bounce: 0.24) {
                self.scrubLensView.alpha = elevated ? 1.0 : 0.0
                self.scrubLensView.transform = elevated ? CGAffineTransform(scaleX: 1.07, y: 1.14) : .identity
                self.restSelectionView.alpha = elevated ? 0.35 : 1.0
            }
        }

        override func touchesBegan(_ touches: Set<UITouch>, with event: UIEvent?) {
            guard let t = touches.first, !slots.isEmpty else { return }
            let pt = t.location(in: self)
            tracking = true
            scrubbing = false
            touchStartX = pt.x
            scrubCenterX = pt.x
            scrubIdx = indexForX(pt.x)
            selectionHaptic.prepare()
            setLensElevated(true)
        }

        override func touchesMoved(_ touches: Set<UITouch>, with event: UIEvent?) {
            guard tracking, let t = touches.first, !slots.isEmpty else { return }
            let pt = t.location(in: self)
            if !scrubbing && abs(pt.x - touchStartX) > 6 {
                scrubbing = true
            }
            if scrubbing {
                scrubCenterX = pt.x
                let idx = indexForX(pt.x)
                if idx != scrubIdx {
                    scrubIdx = idx
                    selectionHaptic.selectionChanged()
                    selectionHaptic.prepare()
                    updateSlotStyles()
                }
                layoutSelection(animated: false)
            }
        }

        override func touchesEnded(_ touches: Set<UITouch>, with event: UIEvent?) {
            guard tracking else { return }
            let target: Int
            if scrubbing {
                target = max(0, min(slots.count - 1, scrubIdx))
            } else if let t = touches.first {
                target = indexForX(t.location(in: self).x)
            } else {
                target = activeIndex
            }
            tracking = false
            scrubbing = false
            scrubIdx = -1

            let changed = target != activeIndex
            activeIndex = target
            updateSlotStyles()
            setLensElevated(false)
            layoutSelection(animated: true)
            if changed {
                selectionHaptic.selectionChanged()
            }
            onSelect?(target)
        }

        override func touchesCancelled(_ touches: Set<UITouch>, with event: UIEvent?) {
            guard tracking else { return }
            tracking = false
            scrubbing = false
            scrubIdx = -1
            updateSlotStyles()
            setLensElevated(false)
            layoutSelection(animated: true)
        }
    }

    private final class Entry {
        let anchorID: Int
        let capsule: DockCapsuleView
        var frame: CGRect = .zero
        var clip: CGRect = .zero
        var covers: [CGRect] = []

        init(anchorID: Int) {
            self.anchorID = anchorID
            self.capsule = DockCapsuleView(anchorID: anchorID)
        }

        func isOccluded() -> Bool {
            let area = frame.width * frame.height
            guard area > 0 else { return true }
            for c in covers {
                let inter = frame.intersection(c)
                if !inter.isNull && (inter.width * inter.height) >= area * 0.45 {
                    return true
                }
            }
            return false
        }

        func takes(_ p: CGPoint) -> Bool {
            !capsule.isHidden && clip.contains(p) && !covers.contains { $0.contains(p) }
        }
    }

    private var entries: [Int: Entry] = [:]
    private var order: [Int] = []
    private var windowID: Int = 0
    private var hasShownDock = false

    override init(frame: CGRect) {
        super.init(frame: frame)
        isOpaque = false
        backgroundColor = .clear
    }

    required init?(coder: NSCoder) { fatalError() }

    override func hitTest(_ point: CGPoint, with event: UIEvent?) -> UIView? {
        for id in order.reversed() {
            guard let entry = entries[id], entry.takes(point) else { continue }
            let local = convert(point, to: entry.capsule)
            if entry.capsule.point(inside: local, with: event) {
                return entry.capsule
            }
        }
        return nil
    }

    func apply(_ data: [UInt8], windowID: Int) {
        self.windowID = windowID
        let specs = Self.decodeAnchors(data)
        var seen = Set<Int>()
        var nextOrder: [Int] = []
        nextOrder.reserveCapacity(specs.count)

        for spec in specs {
            seen.insert(spec.anchorID)
            nextOrder.append(spec.anchorID)
            let isNew: Bool
            let entry: Entry
            if let existing = entries[spec.anchorID] {
                entry = existing
                isNew = false
            } else {
                entry = Entry(anchorID: spec.anchorID)
                isNew = true
                let aid = spec.anchorID
                entry.capsule.onSelect = { [weak self] idx in
                    guard let self else { return }
                    Go.send(Event.nativeTabDockSelect(id: self.windowID, anchor: aid, index: idx))
                }
                addSubview(entry.capsule)
                entries[spec.anchorID] = entry
            }

            let prevFrame = entry.frame
            entry.frame = spec.frame
            entry.clip = spec.clip
            entry.covers = spec.covers
            let hidden = spec.frame.isEmpty || spec.clip.isEmpty || spec.items.isEmpty || entry.isOccluded()
            entry.capsule.isHidden = hidden
            if !hidden {
                if prevFrame != spec.frame || isNew {
                    entry.capsule.bounds = CGRect(origin: .zero, size: spec.frame.size)
                    entry.capsule.center = CGPoint(x: spec.frame.midX, y: spec.frame.midY)
                }
                entry.capsule.apply(items: spec.items)
                if isNew && hasShownDock {
                    entry.capsule.alpha = 0
                    entry.capsule.transform = CGAffineTransform(translationX: 0, y: 12)
                    UIView.animate(withDuration: 0.18, delay: 0, options: [.curveEaseOut, .allowUserInteraction]) {
                        entry.capsule.alpha = 1
                        entry.capsule.transform = .identity
                    }
                }
                hasShownDock = true
            }
            bringSubviewToFront(entry.capsule)
        }

        for (id, entry) in entries where !seen.contains(id) {
            entries[id] = nil
            let v = entry.capsule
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
        order = nextOrder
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
                let itemCount = r.int()
                var items: [TabItemSpec] = []
                items.reserveCapacity(max(0, itemCount))
                for _ in 0..<max(0, itemCount) {
                    let sym = r.string()
                    let lbl = r.string()
                    let badge = r.int()
                    let active = r.bool()
                    items.append(TabItemSpec(symbol: sym, label: lbl, badge: badge, active: active))
                }
                out.append(AnchorSpec(anchorID: anchorID, frame: frame, clip: clip, covers: covers, items: items))
            }
            return out
        }
    }
}
