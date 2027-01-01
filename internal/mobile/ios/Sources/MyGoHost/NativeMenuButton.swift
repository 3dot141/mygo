// Native UIButton + UIMenu overlay for iOS pull-down menus.
// On iOS 26+, glass buttons use UIButton.Configuration.glass() so UIKit
// performs the native Liquid Glass button-to-menu morph transition, multi-level
// inline submenu expansion, section headers, keepsMenuPresented live updates,
// sticky headers, and rubber-band scrolling natively.

import UIKit

final class NativeMenuOverlayView: UIView {
    private struct NodeSpec {
        let id: Int
        let kind: Int // 0 action, 1 submenu, 2 section, 3 separator
        let label: String
        let subtitle: String
        let symbol: String
        let iconPNG: [UInt8]
        let checked: Bool
        let disabled: Bool
        let danger: Bool
        let keepOpen: Bool
        let children: [NodeSpec]
    }

    private struct AnchorSpec {
        let anchorID: Int
        let frame: CGRect
        let clip: CGRect
        let covers: [CGRect]
        let radius: CGFloat
        let appearance: Int // 0 overlay, 1 glassCircle, 2 glassPill
        let label: String
        let symbol: String
        let iconPNG: [UInt8]
        let menuRev: Int
        let longPressOnly: Bool
        let items: [NodeSpec]
    }

    private final class TriggerButton: UIButton {
        var isMenuPresenting = false
        var pendingMenu: UIMenu?
        var onPrimaryTap: (() -> Void)?
        var onLongPressPrepare: (() -> Void)?
        var onLongPressMenuWillDisplay: (() -> Void)?

        override func contextMenuInteraction(
            _ interaction: UIContextMenuInteraction,
            willDisplayMenuFor configuration: UIContextMenuConfiguration,
            animator: (any UIContextMenuInteractionAnimating)?
        ) {
            super.contextMenuInteraction(interaction, willDisplayMenuFor: configuration, animator: animator)
            let wasPresenting = isMenuPresenting
            isMenuPresenting = true
            if !wasPresenting && !showsMenuAsPrimaryAction {
                onLongPressMenuWillDisplay?()
            }
        }

        override func contextMenuInteraction(
            _ interaction: UIContextMenuInteraction,
            willEndFor configuration: UIContextMenuConfiguration,
            animator: (any UIContextMenuInteractionAnimating)?
        ) {
            super.contextMenuInteraction(interaction, willEndFor: configuration, animator: animator)
            isMenuPresenting = false
            if let pending = pendingMenu {
                pendingMenu = nil
                self.menu = pending
            }
        }
    }

    private final class Entry {
        let anchorID: Int
        let clipView: UIView
        let button: TriggerButton
        var clip: CGRect = .zero
        var covers: [CGRect] = []
        var appearance: Int = -1
        var label: String = ""
        var symbol: String = ""
        var iconPNG: [UInt8] = []
        var menuRev: Int = -1

        init(anchorID: Int) {
            self.anchorID = anchorID
            let clip = UIView()
            clip.isOpaque = false
            clip.backgroundColor = .clear
            clip.clipsToBounds = true
            self.clipView = clip

            let btn = TriggerButton(type: .system)
            btn.showsMenuAsPrimaryAction = true
            btn.changesSelectionAsPrimaryAction = false
            btn.addAction(UIAction { [weak btn] _ in
                guard let btn, !btn.showsMenuAsPrimaryAction else { return }
                btn.onLongPressPrepare?()
            }, for: .touchDown)
            btn.addAction(UIAction { [weak btn] _ in
                btn?.onPrimaryTap?()
            }, for: .touchUpInside)
            self.button = btn
            clip.addSubview(btn)
        }

        func takes(_ p: CGPoint) -> Bool {
            !clipView.isHidden && clip.contains(p) && !covers.contains { $0.contains(p) }
        }
    }

    private var entries: [Int: Entry] = [:]
    private var order: [Int] = []
    private lazy var longPressHaptic: UIImpactFeedbackGenerator = {
        if #available(iOS 17.5, *) {
            return UIImpactFeedbackGenerator(style: .medium, view: self)
        }
        return UIImpactFeedbackGenerator(style: .medium)
    }()

    override init(frame: CGRect) {
        super.init(frame: frame)
        isOpaque = false
        backgroundColor = .clear
    }

    required init?(coder: NSCoder) { fatalError() }

    override func hitTest(_ point: CGPoint, with event: UIEvent?) -> UIView? {
        for id in order.reversed() {
            guard let entry = entries[id], entry.takes(point) else { continue }
            let local = convert(point, to: entry.button)
            if entry.button.point(inside: local, with: event) {
                return entry.button
            }
        }
        return nil
    }

    func anchorView(for anchorID: Int) -> UIView? {
        guard let entry = entries[anchorID], !entry.clipView.isHidden else { return nil }
        return entry.button
    }

    func apply(_ data: [UInt8], windowID: Int) {
        let specs = Self.decodeAnchors(data)
        var orderChanged = false
        var activeIDs = Set<Int>()
        var newOrder: [Int] = []

        for spec in specs {
            activeIDs.insert(spec.anchorID)
            newOrder.append(spec.anchorID)

            let entry: Entry
            if let existing = entries[spec.anchorID] {
                entry = existing
            } else {
                entry = Entry(anchorID: spec.anchorID)
                entries[spec.anchorID] = entry
                addSubview(entry.clipView)
                orderChanged = true
            }

            entry.clip = spec.clip
            entry.covers = spec.covers
            if entry.clipView.frame != spec.clip {
                entry.clipView.frame = spec.clip
            }
            let center = CGPoint(x: spec.frame.midX, y: spec.frame.midY)
            let occluded = !entry.button.isMenuPresenting && spec.covers.contains { $0.contains(center) }
            let hidden = spec.clip.isEmpty || spec.frame.isEmpty || occluded
            if entry.clipView.isHidden != hidden {
                entry.clipView.isHidden = hidden
            }
            let btnFrame = spec.frame.offsetBy(dx: -spec.clip.minX, dy: -spec.clip.minY)
            if entry.button.frame != btnFrame {
                entry.button.frame = btnFrame
            }
            let accLabel = spec.label.isEmpty ? nil : spec.label
            if entry.button.accessibilityLabel != accLabel {
                entry.button.accessibilityLabel = accLabel
            }

            let styleChanged = entry.appearance != spec.appearance ||
                entry.symbol != spec.symbol ||
                entry.label != spec.label ||
                entry.iconPNG != spec.iconPNG
            if styleChanged {
                entry.appearance = spec.appearance
                entry.symbol = spec.symbol
                entry.label = spec.label
                entry.iconPNG = spec.iconPNG
                Self.applyAppearance(entry.button, spec: spec)
            }

            let primary = !spec.longPressOnly
            if entry.button.showsMenuAsPrimaryAction != primary {
                entry.button.showsMenuAsPrimaryAction = primary
            }
            if spec.longPressOnly {
                let anchorID = spec.anchorID
                entry.button.onPrimaryTap = {
                    Go.send(Event.nativeMenuPicked(id: windowID, anchor: anchorID, item: 0))
                }
                entry.button.onLongPressPrepare = { [weak self] in
                    self?.longPressHaptic.prepare()
                }
                entry.button.onLongPressMenuWillDisplay = { [weak self] in
                    guard let self else { return }
                    self.longPressHaptic.impactOccurred()
                    self.longPressHaptic.prepare()
                }
            } else {
                entry.button.onPrimaryTap = nil
                entry.button.onLongPressPrepare = nil
                entry.button.onLongPressMenuWillDisplay = nil
            }

            if entry.menuRev != spec.menuRev || entry.button.menu == nil {
                entry.menuRev = spec.menuRev
                var menusByID: [UIMenu.Identifier: UIMenu] = [:]
                let built = Self.buildRootMenu(
                    nodes: spec.items,
                    windowID: windowID,
                    anchorID: spec.anchorID,
                    menusByID: &menusByID
                )
                if entry.button.isMenuPresenting, let interaction = entry.button.contextMenuInteraction {
                    entry.button.pendingMenu = built
                    interaction.updateVisibleMenu { visible in
                        menusByID[visible.identifier] ?? built
                    }
                } else {
                    entry.button.pendingMenu = nil
                    entry.button.menu = built
                }
            }
        }

        if orderChanged || newOrder != order {
            for id in newOrder {
                if let entry = entries[id] {
                    bringSubviewToFront(entry.clipView)
                }
            }
        }
        order = newOrder
        for (id, entry) in entries where !activeIDs.contains(id) {
            entry.clipView.removeFromSuperview()
            entries.removeValue(forKey: id)
        }
    }

    private static func applyAppearance(_ button: UIButton, spec: AnchorSpec) {
        switch spec.appearance {
        case 1: // NativeMenuGlassCircle
            let img = resolveImage(symbol: spec.symbol, png: spec.iconPNG, pointSize: 17, weight: .medium)
            if #available(iOS 26.0, *) {
                var cfg = UIButton.Configuration.glass()
                cfg.cornerStyle = .capsule
                cfg.image = img
                cfg.contentInsets = .zero
                button.configuration = cfg
            } else {
                var cfg = UIButton.Configuration.filled()
                cfg.cornerStyle = .capsule
                cfg.baseBackgroundColor = UIColor.secondarySystemBackground.withAlphaComponent(0.84)
                cfg.baseForegroundColor = UIColor.label
                cfg.image = img
                cfg.contentInsets = .zero
                button.configuration = cfg
            }
            button.backgroundColor = .clear
        case 2: // NativeMenuGlassPill
            let img = resolveImage(symbol: spec.symbol, png: spec.iconPNG, pointSize: 15, weight: .medium)
            if #available(iOS 26.0, *) {
                var cfg = UIButton.Configuration.glass()
                cfg.cornerStyle = .capsule
                cfg.image = img
                cfg.title = spec.label.isEmpty ? nil : spec.label
                cfg.imagePadding = 6
                cfg.contentInsets = NSDirectionalEdgeInsets(top: 6, leading: 12, bottom: 6, trailing: 12)
                button.configuration = cfg
            } else {
                var cfg = UIButton.Configuration.filled()
                cfg.cornerStyle = .capsule
                cfg.baseBackgroundColor = UIColor.secondarySystemBackground.withAlphaComponent(0.84)
                cfg.baseForegroundColor = UIColor.label
                cfg.image = img
                cfg.title = spec.label.isEmpty ? nil : spec.label
                cfg.imagePadding = 6
                cfg.contentInsets = NSDirectionalEdgeInsets(top: 6, leading: 12, bottom: 6, trailing: 12)
                button.configuration = cfg
            }
            button.backgroundColor = .clear
        default: // NativeMenuOverlay (transparent trigger over Go-drawn control)
            button.configuration = nil
            button.setTitle(nil, for: .normal)
            button.setImage(nil, for: .normal)
            button.backgroundColor = .clear
            button.tintColor = .clear
        }
    }

    private static func resolveImage(symbol: String, png: [UInt8], pointSize: CGFloat, weight: UIImage.SymbolWeight) -> UIImage? {
        if !symbol.isEmpty {
            let symCfg = UIImage.SymbolConfiguration(pointSize: pointSize, weight: weight)
            if let sym = UIImage(systemName: symbol, withConfiguration: symCfg) {
                return sym
            }
        }
        if !png.isEmpty {
            let data = Data(png)
            if let img = UIImage(data: data, scale: UIScreen.main.scale) {
                return img.withRenderingMode(.alwaysTemplate)
            }
        }
        return nil
    }

    private static func buildRootMenu(
        nodes: [NodeSpec],
        windowID: Int,
        anchorID: Int,
        menusByID: inout [UIMenu.Identifier: UIMenu]
    ) -> UIMenu {
        let rootID = UIMenu.Identifier("mygo.menu.\(anchorID).root")
        let children = buildElements(
            nodes: nodes,
            windowID: windowID,
            anchorID: anchorID,
            path: "r",
            menusByID: &menusByID
        )
        let root = UIMenu(title: "", identifier: rootID, children: children)
        menusByID[rootID] = root
        return root
    }

    private static func buildElements(
        nodes: [NodeSpec],
        windowID: Int,
        anchorID: Int,
        path: String,
        menusByID: inout [UIMenu.Identifier: UIMenu]
    ) -> [UIMenuElement] {
        let hasSep = nodes.contains { $0.kind == 3 }
        if !hasSep {
            return nodes.enumerated().compactMap { idx, node in
                buildNode(node, windowID: windowID, anchorID: anchorID, path: "\(path).\(idx)", menusByID: &menusByID)
            }
        }
        var result: [UIMenuElement] = []
        var run: [UIMenuElement] = []
        var groupIdx = 0
        func flushRun() {
            guard !run.isEmpty else { return }
            let gid = UIMenu.Identifier("mygo.menu.\(anchorID).\(path).g\(groupIdx)")
            groupIdx += 1
            let m = UIMenu(title: "", identifier: gid, options: .displayInline, children: run)
            menusByID[gid] = m
            result.append(m)
            run.removeAll(keepingCapacity: true)
        }
        for (idx, node) in nodes.enumerated() {
            if node.kind == 3 {
                flushRun()
                continue
            }
            if node.kind == 2 {
                flushRun()
                if let sec = buildNode(node, windowID: windowID, anchorID: anchorID, path: "\(path).\(idx)", menusByID: &menusByID) {
                    result.append(sec)
                }
                continue
            }
            if let el = buildNode(node, windowID: windowID, anchorID: anchorID, path: "\(path).\(idx)", menusByID: &menusByID) {
                run.append(el)
            }
        }
        flushRun()
        return result
    }

    private static func buildNode(
        _ node: NodeSpec,
        windowID: Int,
        anchorID: Int,
        path: String,
        menusByID: inout [UIMenu.Identifier: UIMenu]
    ) -> UIMenuElement? {
        switch node.kind {
        case 3: // separator
            return nil
        case 2: // section (displayInline with section header title)
            let secID = UIMenu.Identifier("mygo.menu.\(anchorID).sec.\(path)")
            let children = buildElements(
                nodes: node.children,
                windowID: windowID,
                anchorID: anchorID,
                path: path,
                menusByID: &menusByID
            )
            let sec = UIMenu(title: node.label, identifier: secID, options: .displayInline, children: children)
            menusByID[secID] = sec
            return sec
        case 1: // submenu
            let subID = UIMenu.Identifier("mygo.menu.\(anchorID).sub.\(path)")
            let children = buildElements(
                nodes: node.children,
                windowID: windowID,
                anchorID: anchorID,
                path: path,
                menusByID: &menusByID
            )
            let img = resolveImage(symbol: node.symbol, png: node.iconPNG, pointSize: 16, weight: .regular)
            let sub = UIMenu(
                title: node.label,
                subtitle: node.subtitle.isEmpty ? nil : node.subtitle,
                image: img,
                identifier: subID,
                children: children
            )
            menusByID[subID] = sub
            return sub
        default: // action
            var attrs: UIMenuElement.Attributes = []
            if node.disabled { attrs.insert(.disabled) }
            if node.danger { attrs.insert(.destructive) }
            if node.keepOpen { attrs.insert(.keepsMenuPresented) }
            let img = resolveImage(symbol: node.symbol, png: node.iconPNG, pointSize: 16, weight: .regular)
            let itemID = node.id
            let actID = UIAction.Identifier("mygo.act.\(anchorID).\(path)")
            return UIAction(
                title: node.label,
                subtitle: node.subtitle.isEmpty ? nil : node.subtitle,
                image: img,
                identifier: actID,
                attributes: attrs,
                state: node.checked ? .on : .off
            ) { _ in
                Go.send(Event.nativeMenuPicked(id: windowID, anchor: anchorID, item: itemID))
            }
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
                let radius = CGFloat(r.float())
                let appearance = r.int()
                let label = r.string()
                let symbol = r.string()
                let iconPNG = r.bytes()
                let menuRev = r.int()
                let longPressOnly = r.bool()
                let items = decodeNodes(&r, limit: buf.count)
                out.append(AnchorSpec(
                    anchorID: anchorID, frame: frame, clip: clip, covers: covers,
                    radius: radius, appearance: appearance, label: label,
                    symbol: symbol, iconPNG: iconPNG, menuRev: menuRev,
                    longPressOnly: longPressOnly, items: items
                ))
            }
            return out
        }
    }

    private static func decodeNodes(_ r: inout WireReader, limit: Int) -> [NodeSpec] {
        let count = r.int()
        var out: [NodeSpec] = []
        out.reserveCapacity(max(0, count))
        for _ in 0..<max(0, count) {
            guard r.at < limit else { break }
            let id = r.int()
            let kind = r.int()
            let label = r.string()
            let subtitle = r.string()
            let symbol = r.string()
            let iconPNG = r.bytes()
            let flags = r.int()
            let children = decodeNodes(&r, limit: limit)
            out.append(NodeSpec(
                id: id,
                kind: kind,
                label: label,
                subtitle: subtitle,
                symbol: symbol,
                iconPNG: iconPNG,
                checked: (flags & (1 << 0)) != 0,
                disabled: (flags & (1 << 1)) != 0,
                danger: (flags & (1 << 2)) != 0,
                keepOpen: (flags & (1 << 3)) != 0,
                children: children
            ))
        }
        return out
    }
}
