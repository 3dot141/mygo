package ui

import (
	"bytes"
	"slices"
	"time"

	"github.com/egoist/mygo/internal/platform"
)

// NativeMenuAppearance controls how a native pull-down menu anchor renders
// on platforms with native menu button support (iOS UIButton + UIMenu).
type NativeMenuAppearance = platform.NativeMenuAppearance

const (
	// NativeMenuOverlay mounts an invisible native UIButton over Go-painted UI.
	NativeMenuOverlay = platform.NativeMenuOverlay
	// NativeMenuGlassCircle renders an iOS 26 Liquid Glass circular button that
	// morphs directly into the native UIMenu on press.
	NativeMenuGlassCircle = platform.NativeMenuGlassCircle
	// NativeMenuGlassPill renders an iOS 26 Liquid Glass capsule pill button.
	NativeMenuGlassPill = platform.NativeMenuGlassPill
)

// NativeMenuItem describes one entry in a native pull-down menu tree.
type NativeMenuItem struct {
	Label         string
	Subtitle      string
	Symbol        string // SF Symbol name on iOS
	IconPNG       []byte // Optional fallback template PNG bytes
	Checked       bool
	Disabled      bool
	Danger        bool
	KeepOpen      bool // Keeps the menu presented after selection (.keepsMenuPresented)
	Separator     bool
	SectionHeader string // Renders an inline titled section (UIMenu .displayInline)
	Children      []NativeMenuItem
	OnClick       func()
}

// NativeMenuSpec configures a native pull-down menu attached to an element.
type NativeMenuSpec struct {
	Appearance      NativeMenuAppearance
	Label           string
	Symbol          string
	IconPNG         []byte
	LongPressOnly   bool   // when true, tap invokes OnPrimaryAction and long-press opens the native UIMenu
	OnPrimaryAction func() // invoked on short tap when LongPressOnly is true
	Build           func() []NativeMenuItem
}

// NativeMenuSupported reports whether the current window surface supports
// native pull-down UIButton + UIMenu anchors (true on iOS).
func (c *Context) NativeMenuSupported() bool {
	if c == nil || c.e == nil {
		return false
	}
	h, ok := c.e.host.(nativeMenuHost)
	return ok && h.nativeMenuSupported()
}

// NativeMenu attaches a native pull-down menu anchor to el when the surface
// supports it (NativeMenuSupported). On unsupported platforms it is a no-op so
// callers can fall back to a drawn popover menu.
func (el Element) NativeMenu(spec NativeMenuSpec) Element {
	id := el.node()
	if id == 0 || spec.Build == nil || !el.c.NativeMenuSupported() {
		return el
	}
	e := el.c.e
	nm, _ := e.nativeMenus.(*nativeMenus)
	if nm == nil {
		nm = &nativeMenus{
			e:       e,
			byID:    make(map[int]*nativeMenuElem),
			nextID:  1,
			dirty:   true,
			handler: nil,
		}
		e.nativeMenus = nm
		e.afterFrame(nm.place)
		if h, ok := e.host.(nativeMenuHost); ok {
			h.setNativeMenuHandler(nm.picked)
		}
	}
	anchorID := nm.nextID
	nm.nextID++
	ne := &nativeMenuElem{
		anchorID: anchorID,
		id:       id,
		gen:      el.gen,
		spec:     spec,
		actions:  make(map[int]func()),
	}
	nm.elems = append(nm.elems, ne)
	nm.byID[anchorID] = ne
	nm.dirty = true
	x := e.x(id)
	m := x.moreOf()
	prevGone := m.gone
	m.gone = func() {
		if prevGone != nil {
			prevGone()
		}
		delete(nm.byID, anchorID)
		nm.elems = slices.DeleteFunc(nm.elems, func(o *nativeMenuElem) bool { return o == ne })
		nm.dirty = true
		e.wake()
	}
	e.mark(id, dirtyPaint)
	return el
}

type nativeMenuHost interface {
	nativeMenuSupported() bool
	placeNativeMenus(places []platform.NativeMenuPlacement)
	setNativeMenuHandler(fn func(anchorID, itemID int))
}

func (h *windowHost) nativeMenuSupported() bool {
	s, ok := h.conn.Surface.(platform.NativeMenuSurface)
	return ok && s.NativeMenuSupported()
}

func (h *windowHost) placeNativeMenus(places []platform.NativeMenuPlacement) {
	if r, ok := h.gpu.(overlaySyncRenderer); ok {
		if r.PendingPresent() {
			h.pendingMenus = append([]platform.NativeMenuPlacement(nil), places...)
			h.hasPendingMenus = true
			return
		}
		r.SyncBeforeOverlay()
	}
	h.pendingMenus, h.hasPendingMenus = nil, false
	if s, ok := h.conn.Surface.(platform.NativeMenuSurface); ok {
		s.PlaceNativeMenus(places)
	}
}

func (h *windowHost) setNativeMenuHandler(fn func(anchorID, itemID int)) {
	if s, ok := h.conn.Surface.(platform.NativeMenuSurface); ok {
		s.SetNativeMenuHandler(fn)
	}
}

type nativeMenus struct {
	e                *engine
	elems            []*nativeMenuElem
	byID             map[int]*nativeMenuElem
	nextID           int
	dirty            bool
	placed           []platform.NativeMenuPlacement
	handler          func(anchorID, itemID int)
	lastPickedAnchor int
	lastPickedAt     time.Time
}

type nativeMenuElem struct {
	anchorID  int
	id        nodeID
	gen       uint32
	spec      NativeMenuSpec
	menuRev   int
	lastNodes []platform.NativeMenuNode
	actions   map[int]func()
}

func (nm *nativeMenus) picked(anchorID, itemID int) {
	ne := nm.byID[anchorID]
	if ne == nil {
		return
	}
	if itemID == 0 {
		if ne.spec.OnPrimaryAction != nil {
			nm.e.handle(ne.spec.OnPrimaryAction)
		}
		nm.dirty = true
		if nm.e.alive(ne.id, ne.gen) {
			nm.e.mark(ne.id, dirtyPaint)
		}
		nm.e.wake()
		return
	}
	nm.lastPickedAnchor = anchorID
	nm.lastPickedAt = time.Now()
	if fn := ne.actions[itemID]; fn != nil {
		nm.e.handle(fn)
	}
	nm.dirty = true
	if nm.e.alive(ne.id, ne.gen) {
		nm.e.mark(ne.id, dirtyPaint)
	}
	nm.e.wake()
}

func (nm *nativeMenus) takeRecentAnchor(maxAge time.Duration) int {
	if nm == nil || nm.lastPickedAnchor == 0 {
		return 0
	}
	id := nm.lastPickedAnchor
	at := nm.lastPickedAt
	nm.lastPickedAnchor = 0
	if time.Since(at) > maxAge {
		return 0
	}
	return id
}

func (nm *nativeMenus) clearRecentAnchor() {
	if nm != nil {
		nm.lastPickedAnchor = 0
	}
}

func (nm *nativeMenus) place() {
	e := nm.e
	h, ok := e.host.(nativeMenuHost)
	if !ok || !h.nativeMenuSupported() {
		return
	}
	elems := slices.Clone(nm.elems)
	slices.SortStableFunc(elems, func(a, b *nativeMenuElem) int {
		switch {
		case a.id == b.id:
			return 0
		case e.paintsBefore(a.id, b.id):
			return -1
		}
		return 1
	})

	var list []platform.NativeMenuPlacement
	for _, ne := range elems {
		if !e.alive(ne.id, ne.gen) || !e.shown(ne.id) || !e.n(ne.id).painted || e.isInert(ne.id) {
			continue
		}
		b, clip, covers, ok := e.nativeOverlayBox(ne.id)
		if !ok {
			continue
		}

		if ne.menuRev == 0 || nm.dirty || (!e.inSlideLayer(ne.id) && !e.moves()) {
			nextActionID := 1
			actions := make(map[int]func())
			nodes := compileNativeMenuNodes(ne.spec.Build(), &nextActionID, actions)
			if !sameNativeMenuNodes(nodes, ne.lastNodes) || ne.menuRev == 0 {
				ne.menuRev++
				ne.lastNodes = nodes
			}
			ne.actions = actions
		}

		list = append(list, platform.NativeMenuPlacement{
			AnchorID:      ne.anchorID,
			Frame:         rectF(b),
			Clip:          rectF(clip),
			Covers:        covers,
			Radius:        float64(e.style(ne.id).Radius),
			Appearance:    ne.spec.Appearance,
			Label:         ne.spec.Label,
			Symbol:        ne.spec.Symbol,
			IconPNG:       ne.spec.IconPNG,
			MenuRev:       ne.menuRev,
			LongPressOnly: ne.spec.LongPressOnly,
			Items:         ne.lastNodes,
		})
	}
	e.windowNativeMenus(list)
	if !nm.dirty && slices.EqualFunc(list, nm.placed, sameNativeMenuPlacement) {
		return
	}
	nm.dirty = false
	nm.placed = list
	h.placeNativeMenus(list)
}

func compileNativeMenuNodes(items []NativeMenuItem, nextID *int, actions map[int]func()) []platform.NativeMenuNode {
	if len(items) == 0 {
		return nil
	}
	out := make([]platform.NativeMenuNode, 0, len(items))
	for _, it := range items {
		switch {
		case it.Separator:
			out = append(out, platform.NativeMenuNode{Kind: platform.NativeMenuSeparator})
		case it.SectionHeader != "":
			out = append(out, platform.NativeMenuNode{
				Kind:     platform.NativeMenuSection,
				Label:    it.SectionHeader,
				Children: compileNativeMenuNodes(it.Children, nextID, actions),
			})
		case len(it.Children) > 0:
			out = append(out, platform.NativeMenuNode{
				Kind:     platform.NativeMenuSubmenu,
				Label:    it.Label,
				Subtitle: it.Subtitle,
				Symbol:   it.Symbol,
				IconPNG:  it.IconPNG,
				Children: compileNativeMenuNodes(it.Children, nextID, actions),
			})
		default:
			id := *nextID
			*nextID++
			if it.OnClick != nil {
				actions[id] = it.OnClick
			}
			out = append(out, platform.NativeMenuNode{
				ID:       id,
				Kind:     platform.NativeMenuAction,
				Label:    it.Label,
				Subtitle: it.Subtitle,
				Symbol:   it.Symbol,
				IconPNG:  it.IconPNG,
				Checked:  it.Checked,
				Disabled: it.Disabled,
				Danger:   it.Danger,
				KeepOpen: it.KeepOpen,
			})
		}
	}
	return out
}

func sameNativeMenuPlacement(a, b platform.NativeMenuPlacement) bool {
	return a.AnchorID == b.AnchorID &&
		a.Frame == b.Frame &&
		a.Clip == b.Clip &&
		a.Radius == b.Radius &&
		a.Appearance == b.Appearance &&
		a.Label == b.Label &&
		a.Symbol == b.Symbol &&
		a.MenuRev == b.MenuRev &&
		a.LongPressOnly == b.LongPressOnly &&
		bytes.Equal(a.IconPNG, b.IconPNG) &&
		slices.Equal(a.Covers, b.Covers)
}

func sameNativeMenuNodes(a, b []platform.NativeMenuNode) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID ||
			a[i].Kind != b[i].Kind ||
			a[i].Label != b[i].Label ||
			a[i].Subtitle != b[i].Subtitle ||
			a[i].Symbol != b[i].Symbol ||
			a[i].Checked != b[i].Checked ||
			a[i].Disabled != b[i].Disabled ||
			a[i].Danger != b[i].Danger ||
			a[i].KeepOpen != b[i].KeepOpen ||
			!bytes.Equal(a[i].IconPNG, b[i].IconPNG) ||
			!sameNativeMenuNodes(a[i].Children, b[i].Children) {
			return false
		}
	}
	return true
}
