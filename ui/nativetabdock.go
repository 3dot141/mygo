package ui

import (
	"slices"

	"github.com/egoist/mygo/internal/platform"
)

// NativeTabDockItem describes one tab inside a native iOS 26+ Liquid Glass tab dock.
type NativeTabDockItem = platform.NativeTabDockItem

// NativeTabDockSpec configures a native iOS 26+ Liquid Glass floating tab bar
// capsule anchored to an element's layout box.
type NativeTabDockSpec struct {
	Items    func() []NativeTabDockItem
	OnSelect func(index int)
}

// NativeTabDockSupported reports whether the surface supports native Liquid
// Glass floating tab docks (true on iOS).
func (c *Context) NativeTabDockSupported() bool {
	if c == nil || c.e == nil {
		return false
	}
	h, ok := c.e.host.(nativeTabDockHost)
	return ok && h.nativeTabDockSupported()
}

// NativeTabDock attaches a native iOS 26+ Liquid Glass floating tab bar capsule
// to el when supported. On other platforms it is a no-op so callers can render
// a Go fallback.
func (el Element) NativeTabDock(spec NativeTabDockSpec) Element {
	id := el.node()
	if id == 0 || spec.Items == nil || !el.c.NativeTabDockSupported() {
		return el
	}
	e := el.c.e
	nt, _ := e.nativeTabDocks.(*nativeTabDocks)
	if nt == nil {
		nt = &nativeTabDocks{
			e:      e,
			byID:   make(map[int]*nativeTabDockElem),
			nextID: 1,
			dirty:  true,
		}
		e.nativeTabDocks = nt
		e.afterFrame(nt.place)
		if h, ok := e.host.(nativeTabDockHost); ok {
			h.setNativeTabDockHandler(nt.onSelect)
		}
	}
	anchorID := nt.nextID
	nt.nextID++
	ne := &nativeTabDockElem{
		anchorID: anchorID,
		id:       id,
		gen:      el.gen,
		spec:     spec,
	}
	nt.elems = append(nt.elems, ne)
	nt.byID[anchorID] = ne
	nt.dirty = true

	// Reactively re-evaluate Items() when any signal read by Items() changes so
	// active tab / unread badge / localized title updates immediately sync to UIKit.
	Effect(func() {
		_ = spec.Items()
		nt.dirty = true
		e.wake()
	})

	x := e.x(id)
	m := x.moreOf()
	prevGone := m.gone
	m.gone = func() {
		if prevGone != nil {
			prevGone()
		}
		delete(nt.byID, anchorID)
		nt.elems = slices.DeleteFunc(nt.elems, func(o *nativeTabDockElem) bool { return o == ne })
		nt.dirty = true
		e.wake()
	}
	e.mark(id, dirtyPaint)
	return el
}

type nativeTabDockHost interface {
	nativeTabDockSupported() bool
	placeNativeTabDocks(places []platform.NativeTabDockPlacement)
	setNativeTabDockHandler(onSelect func(anchorID, index int))
}

func (h *windowHost) nativeTabDockSupported() bool {
	s, ok := h.conn.Surface.(platform.NativeTabDockSurface)
	return ok && s.NativeTabDockSupported()
}

func (h *windowHost) placeNativeTabDocks(places []platform.NativeTabDockPlacement) {
	if s, ok := h.conn.Surface.(platform.NativeTabDockSurface); ok {
		s.PlaceNativeTabDocks(places)
	}
}

func (h *windowHost) setNativeTabDockHandler(onSelect func(anchorID, index int)) {
	if s, ok := h.conn.Surface.(platform.NativeTabDockSurface); ok {
		s.SetNativeTabDockHandler(onSelect)
	}
}

type nativeTabDocks struct {
	e      *engine
	elems  []*nativeTabDockElem
	byID   map[int]*nativeTabDockElem
	nextID int
	dirty  bool
	placed []platform.NativeTabDockPlacement
}

type nativeTabDockElem struct {
	anchorID int
	id       nodeID
	gen      uint32
	spec     NativeTabDockSpec
}

func (nt *nativeTabDocks) onSelect(anchorID, index int) {
	if ne := nt.byID[anchorID]; ne != nil && ne.spec.OnSelect != nil {
		ne.spec.OnSelect(index)
	}
}

func (nt *nativeTabDocks) place() {
	e := nt.e
	h, ok := e.host.(nativeTabDockHost)
	if !ok || !h.nativeTabDockSupported() {
		return
	}
	elems := slices.Clone(nt.elems)
	slices.SortStableFunc(elems, func(a, b *nativeTabDockElem) int {
		switch {
		case a.id == b.id:
			return 0
		case e.paintsBefore(a.id, b.id):
			return -1
		}
		return 1
	})

	var list []platform.NativeTabDockPlacement
	for _, ne := range elems {
		if !e.alive(ne.id, ne.gen) || !e.shown(ne.id) || !e.n(ne.id).painted || e.isInert(ne.id) {
			continue
		}
		b := e.absRect(ne.id)
		clip := e.clipOf(ne.id).Intersect(b)
		if b.Empty() || clip.Empty() {
			continue
		}
		posed := func(r Rect) Rect { return r }
		if lb, sb := e.absRect(ne.id), e.shownBox(ne.id); lb != sb && lb.W > 0 && lb.H > 0 {
			sx, sy := sb.W/lb.W, sb.H/lb.H
			posed = func(r Rect) Rect { return Rect{sb.X + (r.X-lb.X)*sx, sb.Y + (r.Y-lb.Y)*sy, r.W * sx, r.H * sy} }
		}
		covers := e.covers(ne.id, clip)
		for i, c := range covers {
			covers[i] = rectF(posed(Rect{float32(c.X), float32(c.Y), float32(c.W), float32(c.H)}))
		}
		b, clip = posed(b), posed(clip)
		items := Untrack(ne.spec.Items)
		if len(items) == 0 {
			continue
		}
		list = append(list, platform.NativeTabDockPlacement{
			AnchorID: ne.anchorID,
			Frame:    rectF(b),
			Clip:     rectF(clip),
			Covers:   covers,
			Items:    slices.Clone(items),
		})
	}
	e.windowNativeTabDocks(list)
	if !nt.dirty && slices.EqualFunc(list, nt.placed, sameNativeTabDockPlacement) {
		return
	}
	nt.dirty = false
	nt.placed = list
	h.placeNativeTabDocks(list)
}

func sameNativeTabDockPlacement(a, b platform.NativeTabDockPlacement) bool {
	return a.AnchorID == b.AnchorID &&
		a.Frame == b.Frame &&
		a.Clip == b.Clip &&
		slices.Equal(a.Covers, b.Covers) &&
		slices.Equal(a.Items, b.Items)
}
