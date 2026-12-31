package ui

import (
	"bytes"
	"slices"

	"github.com/egoist/mygo/internal/platform"
)

// NativeQuickInputSpec configures a native iOS 26+ Liquid Glass floating button
// that morphs into an expanded native UITextField glass capsule on tap.
type NativeQuickInputSpec struct {
	Symbol       string
	IconPNG      []byte  // Optional custom icon PNG bytes (used instead of Symbol when non-empty).
	IconTemplate bool    // When true, tint IconPNG with system label color (for monochrome SVGs); when false, render original colors.
	IconSize     float32 // Optional custom icon size in pt (<=0 defaults to 24pt).
	Label        string
	Placeholder  func() string
	ActionOnly   bool // When true, renders the same iOS 26 UIGlassEffect interactive circle button and fires OnOpen on tap without expanding into a text input.
	OnSubmit     func(text string)
	OnOpen       func()
	OnExpanded   func(expanded bool)
}

// NativeQuickInputSupported reports whether the surface supports native Liquid
// Glass expandable quick-input controls (true on iOS).
func (c *Context) NativeQuickInputSupported() bool {
	if c == nil || c.e == nil {
		return false
	}
	h, ok := c.e.host.(nativeQuickInputHost)
	return ok && h.nativeQuickInputSupported()
}

// NativeQuickInput attaches a native Liquid Glass expandable quick-input button
// to el when supported. On other platforms it is a no-op so callers can render
// a Go fallback.
func (el Element) NativeQuickInput(spec NativeQuickInputSpec) Element {
	id := el.node()
	if id == 0 || !el.c.NativeQuickInputSupported() {
		return el
	}
	e := el.c.e
	nq, _ := e.nativeQuickInputs.(*nativeQuickInputs)
	if nq == nil {
		nq = &nativeQuickInputs{
			e:      e,
			byID:   make(map[int]*nativeQuickInputElem),
			nextID: 1,
			dirty:  true,
		}
		e.nativeQuickInputs = nq
		e.afterFrame(nq.place)
		if h, ok := e.host.(nativeQuickInputHost); ok {
			h.setNativeQuickInputHandlers(nq.onSubmit, nq.onOpen, nq.onExpanded)
		}
	}
	anchorID := nq.nextID
	nq.nextID++
	ne := &nativeQuickInputElem{
		anchorID: anchorID,
		id:       id,
		gen:      el.gen,
		spec:     spec,
	}
	nq.elems = append(nq.elems, ne)
	nq.byID[anchorID] = ne
	nq.dirty = true
	x := e.x(id)
	m := x.moreOf()
	prevGone := m.gone
	m.gone = func() {
		if prevGone != nil {
			prevGone()
		}
		delete(nq.byID, anchorID)
		nq.elems = slices.DeleteFunc(nq.elems, func(o *nativeQuickInputElem) bool { return o == ne })
		nq.dirty = true
		e.wake()
	}
	e.mark(id, dirtyPaint)
	return el
}

type nativeQuickInputHost interface {
	nativeQuickInputSupported() bool
	placeNativeQuickInputs(places []platform.NativeQuickInputPlacement)
	setNativeQuickInputHandlers(
		onSubmit func(anchorID int, text string),
		onOpen func(anchorID int),
		onExpanded func(anchorID int, expanded bool),
	)
}

func (h *windowHost) nativeQuickInputSupported() bool {
	s, ok := h.conn.Surface.(platform.NativeQuickInputSurface)
	return ok && s.NativeQuickInputSupported()
}

func (h *windowHost) placeNativeQuickInputs(places []platform.NativeQuickInputPlacement) {
	if s, ok := h.conn.Surface.(platform.NativeQuickInputSurface); ok {
		s.PlaceNativeQuickInputs(places)
	}
}

func (h *windowHost) setNativeQuickInputHandlers(
	onSubmit func(anchorID int, text string),
	onOpen func(anchorID int),
	onExpanded func(anchorID int, expanded bool),
) {
	if s, ok := h.conn.Surface.(platform.NativeQuickInputSurface); ok {
		s.SetNativeQuickInputHandlers(onSubmit, onOpen, onExpanded)
	}
}

type nativeQuickInputs struct {
	e      *engine
	elems  []*nativeQuickInputElem
	byID   map[int]*nativeQuickInputElem
	nextID int
	dirty  bool
	placed []platform.NativeQuickInputPlacement
}

type nativeQuickInputElem struct {
	anchorID int
	id       nodeID
	gen      uint32
	spec     NativeQuickInputSpec
}

func (nq *nativeQuickInputs) onSubmit(anchorID int, text string) {
	if ne := nq.byID[anchorID]; ne != nil && ne.spec.OnSubmit != nil {
		ne.spec.OnSubmit(text)
	}
}

func (nq *nativeQuickInputs) onOpen(anchorID int) {
	if ne := nq.byID[anchorID]; ne != nil && ne.spec.OnOpen != nil {
		ne.spec.OnOpen()
	}
}

func (nq *nativeQuickInputs) onExpanded(anchorID int, expanded bool) {
	if ne := nq.byID[anchorID]; ne != nil && ne.spec.OnExpanded != nil {
		ne.spec.OnExpanded(expanded)
	}
}

func (nq *nativeQuickInputs) place() {
	e := nq.e
	h, ok := e.host.(nativeQuickInputHost)
	if !ok || !h.nativeQuickInputSupported() {
		return
	}
	elems := slices.Clone(nq.elems)
	slices.SortStableFunc(elems, func(a, b *nativeQuickInputElem) int {
		switch {
		case a.id == b.id:
			return 0
		case e.paintsBefore(a.id, b.id):
			return -1
		}
		return 1
	})

	var list []platform.NativeQuickInputPlacement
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
		ph := ""
		if ne.spec.Placeholder != nil {
			ph = ne.spec.Placeholder()
		}
		list = append(list, platform.NativeQuickInputPlacement{
			AnchorID:     ne.anchorID,
			Frame:        rectF(b),
			Clip:         rectF(clip),
			Covers:       covers,
			Symbol:       ne.spec.Symbol,
			Label:        ne.spec.Label,
			Placeholder:  ph,
			ActionOnly:   ne.spec.ActionOnly,
			IconPNG:      ne.spec.IconPNG,
			IconTemplate: ne.spec.IconTemplate,
			IconSize:     ne.spec.IconSize,
		})
	}
	e.windowNativeQuickInputs(list)
	if !nq.dirty && slices.EqualFunc(list, nq.placed, sameNativeQuickInputPlacement) {
		return
	}
	nq.dirty = false
	nq.placed = list
	h.placeNativeQuickInputs(list)
}

func sameNativeQuickInputPlacement(a, b platform.NativeQuickInputPlacement) bool {
	return a.AnchorID == b.AnchorID &&
		a.Frame == b.Frame &&
		a.Clip == b.Clip &&
		a.Symbol == b.Symbol &&
		a.Label == b.Label &&
		a.Placeholder == b.Placeholder &&
		a.ActionOnly == b.ActionOnly &&
		a.IconTemplate == b.IconTemplate &&
		a.IconSize == b.IconSize &&
		bytes.Equal(a.IconPNG, b.IconPNG) &&
		slices.Equal(a.Covers, b.Covers)
}
