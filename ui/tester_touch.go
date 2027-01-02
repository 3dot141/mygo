package ui

import "github.com/egoist/mygo/internal/platform"

// FingerDown puts a finger on a touch screen at p; FingerMove moves it and
// FingerUp lifts it: a press that moves pans what scrolls under it, and
// lifted as it moves it flings it on, which advancing the clock (Advance)
// shows. The window follows fingers from the first, as a phone's does.
func (t *Tester) FingerDown(p Point) {
	t.e.enableTouch()
	t.e.event(platform.SurfaceEvent{Kind: platform.PointerMove, X: float64(p.X), Y: float64(p.Y), Touch: true, Pointer: platform.PointerTouch})
	t.e.event(platform.SurfaceEvent{Kind: platform.PointerDown, X: float64(p.X), Y: float64(p.Y), Clicks: 1, Touch: true, Pointer: platform.PointerTouch})
	t.Frame()
}

// FingerMove moves the finger on the screen to p.
func (t *Tester) FingerMove(p Point) {
	t.send(platform.SurfaceEvent{Kind: platform.PointerMove, X: float64(p.X), Y: float64(p.Y), Touch: true, Pointer: platform.PointerTouch})
}

// FingerUp lifts the finger at p.
func (t *Tester) FingerUp(p Point) {
	t.e.event(platform.SurfaceEvent{Kind: platform.PointerUp, X: float64(p.X), Y: float64(p.Y), Clicks: 1, Touch: true, Pointer: platform.PointerTouch})
	t.e.event(platform.SurfaceEvent{Kind: platform.PointerLeave, Touch: true})
	t.Frame()
}

// FingerDownClicks puts a finger down at p with the given multi-tap click count
// (1=single tap, 2=double tap, 3=triple tap), matching mobile surface.touch.
func (t *Tester) FingerDownClicks(p Point, clicks int) {
	t.e.enableTouch()
	t.e.event(platform.SurfaceEvent{Kind: platform.PointerMove, X: float64(p.X), Y: float64(p.Y), Touch: true})
	t.e.event(platform.SurfaceEvent{Kind: platform.PointerDown, X: float64(p.X), Y: float64(p.Y), Clicks: max(clicks, 1), Touch: true})
	t.Frame()
}

// FingerUpClicks lifts a finger at p with the given multi-tap click count.
func (t *Tester) FingerUpClicks(p Point, clicks int) {
	t.e.event(platform.SurfaceEvent{Kind: platform.PointerUp, X: float64(p.X), Y: float64(p.Y), Clicks: max(clicks, 1), Touch: true})
	t.e.event(platform.SurfaceEvent{Kind: platform.PointerLeave, Touch: true})
	t.Frame()
}

// CancelPress ends the pointer's press as the system does when it takes
// it (Pointer Events' pointercancel): what was pressed hears a
// PointerCancel and clicks nothing.
func (t *Tester) CancelPress() {
	t.send(platform.SurfaceEvent{Kind: platform.PointerCancel, Canceled: true})
	t.Frame()
}

// FingerCancel ends the finger as the system does when it takes it away:
// as a system gesture starts, or a call comes.
func (t *Tester) FingerCancel() {
	t.e.event(platform.SurfaceEvent{Kind: platform.PointerCancel, Touch: true, Pointer: platform.PointerTouch, Canceled: true})
	t.e.event(platform.SurfaceEvent{Kind: platform.PointerLeave, Touch: true})
	t.Frame()
}

// SetInsets sets how far in from each edge the window is covered, in
// DIPs, as a phone's bars, cutout and keyboard cover its screen: the view
// lays out inside them.
func (t *Tester) SetInsets(top, right, bottom, left float32) {
	t.e.enableTouch()
	t.e.setInsets(platform.Insets{Top: float64(top), Right: float64(right), Bottom: float64(bottom), Left: float64(left)})
	t.Frame()
}

// SetReserved has the window report what the system keeps of it
// (Context.Reserved), as a phone's: in the window's DIPs.
func (t *Tester) SetReserved(r Reserved) {
	t.e.enableTouch()
	rects := func(v []Rect) []platform.RectF {
		var f []platform.RectF
		for _, r := range v {
			f = append(f, platform.RectF{X: float64(r.X), Y: float64(r.Y), W: float64(r.W), H: float64(r.H)})
		}
		return f
	}
	in := platform.Reserved{Divisions: rects(r.Divisions), Occlusions: rects(r.Occlusions)}
	switch r.VerticalBar {
	case SideLeft:
		in.VerticalBar = "left"
	case SideRight:
		in.VerticalBar = "right"
	}
	t.e.setReserved(in)
	t.Frame()
}

// Animating reports whether fingers left something moving, or anything
// else animates: the window asks for frames until it stops.
func (t *Tester) FingersMoving() bool { return t.e.fingersMove }

// EnableBounceOverscroll configures this Tester to use iOS-style rubber-band
// bounce overscroll (required to exercise PullToRefresh and bounce physics on
// desktop test hosts). Tester.Close restores the previous mode.
func (t *Tester) EnableBounceOverscroll() {
	if !t.restoreOverscroll {
		t.prevOverscroll = overscrollKind
		t.restoreOverscroll = true
	}
	overscrollKind = overscrollBounce
	t.e.enableTouch()
}

// Haptics returns the haptic kinds triggered by touch gestures on this Tester.
func (t *Tester) Haptics() []string {
	return append([]string(nil), t.h.touch.haptics...)
}

// testTouch is a Tester's window as a touch screen's surface: it keeps
// the edit menu and the magnifier showing.
type testTouch struct {
	menu           []string
	menuAt         Point
	menuText       string
	magnifier      *Point
	magnifierCaret Rect
	haptics        []string
}

func (h *testHost) touchSurface() platform.TouchSurface { return &h.touch }

func (h *testHost) stackSurface() platform.StackSurface { return h.stack }

func (s *testTouch) Haptic(kind string) { s.haptics = append(s.haptics, kind) }
func (s *testTouch) ShowEditMenu(x, y float64, actions []string, text string) {
	s.menu, s.menuAt, s.menuText = actions, Point{float32(x), float32(y)}, text
}
func (s *testTouch) HideEditMenu() { s.menu, s.menuText = nil, "" }
func (s *testTouch) ShowMagnifier(x, y float64, caret platform.RectF) {
	s.magnifier = &Point{float32(x), float32(y)}
	s.magnifierCaret = Rect{float32(caret.X), float32(caret.Y), float32(caret.W), float32(caret.H)}
}
func (s *testTouch) HideMagnifier()        { s.magnifier = nil; s.magnifierCaret = Rect{} }
func (s *testTouch) SetBackAvailable(bool) {}

// EditMenu returns the commands of the system's edit menu showing over
// a text a finger edits ("cut", "copy", "paste", "selectAll"), and
// where, nil while none shows.
func (t *Tester) EditMenu() ([]string, Point) { return t.h.touch.menu, t.h.touch.menuAt }

// EditMenuText returns the selected plain text passed to the system's edit
// menu, or "" when none shows.
func (t *Tester) EditMenuText() string { return t.h.touch.menuText }

// Magnifier reports where the system's magnifier shows, as a finger
// drags a text's handle.
func (t *Tester) Magnifier() (Point, bool) {
	if m := t.h.touch.magnifier; m != nil {
		return *m, true
	}
	return Point{}, false
}

// MagnifierCaret reports the active caret/handle rect passed with the last
// ShowMagnifier call, and whether a non-empty rect was provided.
func (t *Tester) MagnifierCaret() (Rect, bool) {
	if t.h.touch.magnifier == nil || t.h.touch.magnifierCaret.H <= 0 {
		return Rect{}, false
	}
	return t.h.touch.magnifierCaret, true
}
