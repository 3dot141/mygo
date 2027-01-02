package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/internal/platform"
	"github.com/egoist/mygo/style"
)

// textTester is a text input holding "hello world", 300 wide.
func textTester(t *testing.T) (*Tester, *Signal[string]) {
	t.Helper()
	v := NewSignal("hello world")
	tt := NewTester(func() {
		Column().Style(style.Padding(20), style.Align(style.Start)).Children(func() {
			TextInput(v).Label("Note").Style(style.Width(300))
		})
	}, 400, 200)
	return tt, v
}

// selected returns the selection of the focused input, in runes.
func selected(tt *Tester) (int, int) {
	in := tt.TextInputState()
	return in.Start, in.End
}

// TestTouchTextHandles: on iOS, double-tapping a word chooses it with the
// system's edit menu and draggable selection handles; dragging a handle shows
// the magnifier and the menu returns on lift; keys typed take the menu away.
func TestTouchTextHandles(t *testing.T) {
	withOverscroll(t, overscrollBounce)
	tt, _ := textTester(t)
	r := box(t, tt, "Note")
	// On "world", past the middle.
	at := Point{r.X + r.W*0.75 - 100, r.Y + r.H/2}
	tt.FingerDownClicks(at, 2)
	tt.Advance(40 * time.Millisecond)
	tt.FingerUpClicks(at, 2)
	tt.Frame()
	if a, b := selected(tt); a != 6 || b != 11 {
		t.Fatalf("held on world: selected %d to %d", a, b)
	}
	menu, _ := tt.EditMenu()
	if !slices.Contains(menu, "copy") || !slices.Contains(menu, "cut") {
		t.Fatalf("the edit menu shows %q", menu)
	}
	f := tt.e.touch.(*fingers)
	_, start, end, _, ok := f.handles()
	if !ok {
		t.Fatal("no handles show")
	}
	// iOS's knob at the end of the selection, below its line.
	knob := tt.Image().RGBAAt(int(end.X), int(end.Y+end.H+4))
	if accent := tt.e.theme.Resolve(tt.e.theme.Accent); knob.R != accent.R || knob.G != accent.G || knob.B != accent.B {
		t.Errorf("the end's knob shows %v, not the accent %v", knob, accent)
	}
	// The end handle, dragged back to before "world"'s second letter.
	from := Point{float32(end.X), float32(end.Y + end.H)}
	tt.FingerDown(from)
	if menu, _ := tt.EditMenu(); menu != nil {
		t.Error("a finger landing leaves the edit menu")
	}
	to := Point{float32(start.X) + (float32(end.X-start.X))/5 + 1, from.Y}
	tt.FingerMove(Point{(from.X + to.X) / 2, from.Y})
	tt.FingerMove(to)
	if a, b := selected(tt); a != 6 || b >= 11 || b <= 6 {
		t.Errorf("the end dragged: selected %d to %d", a, b)
	}
	if _, ok := tt.Magnifier(); !ok {
		t.Error("no magnifier as the handle moves")
	}
	tt.FingerUp(to)
	tt.Frame()
	if _, ok := tt.Magnifier(); ok {
		t.Error("the magnifier stays as the finger lifts")
	}
	if menu, _ := tt.EditMenu(); menu == nil {
		t.Error("no edit menu as the finger lifts off the handle")
	}
	tt.Type("X")
	if menu, _ := tt.EditMenu(); menu != nil {
		t.Error("typing leaves the edit menu")
	}
}

// TestTouchTextTapCaret: a tap places the caret; another on it shows the
// edit menu, and one more takes it away. On Android, the caret has a
// handle for a while.
func TestTouchTextTapCaret(t *testing.T) {
	withOverscroll(t, overscrollStretch)
	tt, _ := textTester(t)
	r := box(t, tt, "Note")
	tap := func(p Point) {
		t.Helper()
		tt.FingerDown(p)
		tt.Advance(50 * time.Millisecond)
		tt.FingerUp(p)
		tt.Advance(16 * time.Millisecond)
	}
	p := Point{r.X + r.W - 10, r.Y + r.H/2}
	tap(p)
	if a, b := selected(tt); a != 11 || b != 11 {
		t.Fatalf("a tap at the end: %d to %d", a, b)
	}
	f := tt.e.touch.(*fingers)
	if menu, _ := tt.EditMenu(); menu != nil || !f.caretHandle() {
		t.Errorf("a first tap: menu %q, caret handle %v", menu, f.caretHandle())
	}
	tap(p)
	if menu, _ := tt.EditMenu(); !slices.Contains(menu, "paste") && !slices.Contains(menu, "selectAll") {
		t.Errorf("a tap on the caret shows %q", menu)
	}
	tap(p)
	if menu, _ := tt.EditMenu(); menu != nil {
		t.Errorf("a tap with the menu showing leaves %q", menu)
	}
	tt.Advance(5 * time.Second)
	if f.caretHandle() {
		t.Error("the caret's handle stays")
	}
}

// TestTouchTextZoom: zoomed, the system's edit menu and magnifier show
// where the text is in the window, and the input method's client tells
// the window's places, as the window's DIPs are the zoom's times the
// content's.
func TestTouchTextZoom(t *testing.T) {
	withOverscroll(t, overscrollBounce)
	type told struct {
		menu, magnifier, finger Point
		bounds, magCaret        Rect
		index                   int
	}
	at := func(z float32) told {
		t.Helper()
		tt, _ := textTester(t)
		tt.SetZoom(z)
		r := box(t, tt, "Note") // in the window's DIPs
		win := func(p Point) Point { return Point{p.X * z, p.Y * z} }
		// Double-tap on "world" to select it with iOS handles and edit menu.
		p := Point{r.X + r.W*0.75 - 100*z, r.Y + r.H/2}
		tt.FingerDownClicks(p, 2)
		tt.Advance(40 * time.Millisecond)
		tt.FingerUpClicks(p, 2)
		tt.Frame()
		if a, b := selected(tt); a != 6 || b != 11 {
			t.Fatalf("zoomed %v, held on world: selected %d to %d", z, a, b)
		}
		var w told
		_, w.menu = tt.EditMenu()
		c := tt.TextInputState().Client
		b, _, ok := c.BoundsForRange(platform.TextRange{Start: 6, End: 6})
		if !ok {
			t.Fatalf("zoomed %v: no bounds", z)
		}
		w.bounds = Rect{float32(b.X), float32(b.Y), float32(b.W), float32(b.H)}
		w.index, _ = c.IndexForPoint(b.X+1, b.Y+b.H/2)
		f := tt.e.touch.(*fingers)
		_, _, end, _, _ := f.handles()
		from := win(Point{float32(end.X), float32(end.Y + end.H)})
		tt.FingerDown(from)
		w.finger = Point{from.X - 10*z, from.Y}
		tt.FingerMove(Point{from.X - 5*z, from.Y})
		tt.FingerMove(w.finger)
		w.magnifier, _ = tt.Magnifier()
		w.magCaret, _ = tt.MagnifierCaret()
		tt.FingerUp(w.finger)
		return w
	}
	a, b := at(1), at(2)
	if a.menu == (Point{}) || b.menu != (Point{2 * a.menu.X, 2 * a.menu.Y}) {
		t.Errorf("edit menu at %v zoomed 2 times, %v unzoomed", b.menu, a.menu)
	}
	if a.magnifier != a.finger || b.magnifier != b.finger {
		t.Errorf("magnifier at %v under the finger at %v, %v under %v unzoomed", b.magnifier, b.finger, a.magnifier, a.finger)
	}
	if a.magCaret.H <= 0 || b.magCaret != (Rect{2 * a.magCaret.X, 2 * a.magCaret.Y, 2 * a.magCaret.W, 2 * a.magCaret.H}) {
		t.Errorf("magnifier caret %v zoomed 2 times, %v unzoomed", b.magCaret, a.magCaret)
	}
	if b.bounds != (Rect{2 * a.bounds.X, 2 * a.bounds.Y, 2 * a.bounds.W, 2 * a.bounds.H}) {
		t.Errorf("the client's bounds %v zoomed 2 times, %v unzoomed", b.bounds, a.bounds)
	}
	if a.index != 6 || b.index != 6 {
		t.Errorf("the client's index at the bounds: %d zoomed, %d unzoomed", b.index, a.index)
	}
}

// TestTouchPansSelectableText: a finger dragging over a text that can be
// selected, alone or in a Selectable container, pans what scrolls around
// it rather than selecting, also once it rested past the press delay, as
// before 1.0 (#3450); what the app gave OnPointer does too, unless it
// claims the drag (DragAxis, #4416).
func TestTouchPansSelectableText(t *testing.T) {
	long := strings.Repeat("A line of text to drag a finger over. ", 200)
	cases := []struct {
		name  string
		body  func()
		still bool
	}{
		{"text", func() { Text(long).Selectable() }, false},
		{"column", func() { Column().Children(func() { Text(long) }).Selectable() }, false},
		{"rich text", func() {
			RichText(func() { Text(long); Link("a link", "https://example.com") }).Selectable()
		}, false},
		{"rich text in a column", func() {
			Column().Children(func() { RichText(func() { Text(long) }) }).Selectable()
		}, false},
		{"OnPointer", func() { Text(long).Selectable().OnPointer(func(PointerEvent) {}) }, false},
		{"OnPointer with DragAxis", func() {
			Text(long).Selectable().OnPointer(func(PointerEvent) {}).DragAxis()
		}, true},
	}
	for _, c := range cases {
		for _, rest := range []time.Duration{0, 150 * time.Millisecond} {
			var sv Element
			tt := NewTester(func() {
				sv = ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(c.body)
			}, 390, 760)
			tt.Frame()
			tt.FingerDown(Point{200, 500})
			tt.Advance(rest)
			for i := 1; i <= 20; i++ {
				tt.FingerMove(Point{200, 500 - float32(i)*15})
				tt.Advance(16 * time.Millisecond)
			}
			tt.FingerUp(Point{200, 200})
			tt.Advance(16 * time.Millisecond)
			y, _ := scrollOf(tt, sv)
			if c.still && y != 0 {
				t.Errorf("%s, rested %v: scrolled %v, not following the finger", c.name, rest, y)
			} else if !c.still && y < 250 {
				t.Errorf("%s, rested %v: scrolled %v", c.name, rest, y)
			}
			tt.Close()
		}
	}
}

// TestTouchHoldSelectsWord: a finger held on a text that can be selected
// chooses the word under it, with the system's edit menu, as before 1.0.
func TestTouchHoldSelectsWord(t *testing.T) {
	withOverscroll(t, overscrollBounce)
	for _, name := range []string{"text", "column"} {
		tt := NewTester(func() {
			ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Start)).Children(func() {
				if name == "text" {
					Text("alpha beta gamma").Selectable()
				} else {
					Column().Children(func() { Text("alpha beta gamma") }).Selectable()
				}
				Box().Style(style.Height(2000), style.NoShrink(true))
			})
		}, 390, 760)
		tt.Frame()
		r := box(t, tt, "alpha beta gamma")
		at := Point{r.X + r.W/2, r.Y + r.H/2} // on "beta"
		tt.FingerDown(at)
		tt.Advance(600 * time.Millisecond)
		tt.FingerUp(at)
		tt.Frame()
		if menu, _ := tt.EditMenu(); !slices.Contains(menu, "copy") {
			t.Errorf("%s: the edit menu shows %q", name, menu)
		}
		if !tt.Command("copy") || tt.Clipboard() != "beta" {
			t.Errorf("%s: held on beta, copied %q", name, tt.Clipboard())
		}
		// Dragging the end handle across "gamma" expands the selection with native handles & magnifier.
		f := tt.e.touch.(*fingers)
		ends, ok := f.ends()
		if !ok {
			t.Fatalf("%s: expected read-only selection handles to show", name)
		}
		end := ends.end
		from := Point{float32(end.X), float32(end.Y + end.H)}
		to := Point{r.X + r.W - 2, from.Y}
		tt.FingerDown(from)
		tt.FingerMove(Point{(from.X + to.X) / 2, from.Y})
		tt.FingerMove(to)
		if _, ok := tt.Magnifier(); !ok {
			t.Errorf("%s: expected magnifier while dragging read-only handle", name)
		}
		tt.FingerUp(to)
		tt.Frame()
		if !tt.Command("copy") || !strings.Contains(tt.Clipboard(), "gamma") {
			t.Errorf("%s: dragged end handle over gamma, copied %q", name, tt.Clipboard())
		}
		tt.Close()
	}
}

func TestTouchSelectionActionsMenuPayload(t *testing.T) {
	withOverscroll(t, overscrollBounce)
	var picked string
	tt := NewTester(func() {
		ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Start)).Children(func() {
			Column().Selectable().SelectionActions(
				SelectionAction{ID: "addToChat", Label: "Add to chat", OnRun: func(s string) { picked = s }},
				SelectionAction{ID: "askAside", Label: "Side chats", OnRun: func(string) {}},
			).Children(func() {
				Text("alpha beta gamma")
			})
			Box().Style(style.Height(1200), style.NoShrink(true))
		})
	}, 390, 760)
	defer tt.Close()
	tt.Frame()
	r := box(t, tt, "alpha beta gamma")
	at := Point{r.X + r.W/2, r.Y + r.H/2}
	tt.FingerDown(at)
	tt.Advance(600 * time.Millisecond)
	tt.FingerUp(at)
	tt.Frame()

	menu, _ := tt.EditMenu()
	if !slices.Contains(menu, "copy") {
		t.Fatalf("expected copy in edit menu, got %q", menu)
	}
	if slices.Contains(menu, "selectAll") {
		t.Fatalf("expected selectAll omitted when custom SelectionActions are present, got %q", menu)
	}
	if !slices.Contains(menu, "custom:addToChat:Add to chat") || !slices.Contains(menu, "custom:askAside:Side chats") {
		t.Fatalf("expected custom actions in edit menu, got %q", menu)
	}
	if got := tt.EditMenuText(); got != "beta" {
		t.Fatalf("EditMenuText() = %q, want %q", got, "beta")
	}
	if !tt.Command("custom:addToChat") || picked != "beta" {
		t.Fatalf("custom:addToChat picked %q, want %q", picked, "beta")
	}
}

type readOnlyTouchClient struct {
	primitiveClient
	readOnly bool
}

func (c *readOnlyTouchClient) NoInputMethod() bool { return false }
func (c *readOnlyTouchClient) ReadOnly() bool      { return c.readOnly }
func (c *readOnlyTouchClient) SetTextSelection(r TextInputRange) {
	c.selection = TextInputSelection{Range: r}
}
func (c *readOnlyTouchClient) Command(name string, run bool) bool {
	a, b := c.selection.Range.Start, c.selection.Range.End
	switch name {
	case "copy":
		return a != b
	case "selectAll":
		if run {
			c.selection = TextInputSelection{Range: TextInputRange{Start: 0, End: UTF16Len(c.text)}}
		}
		return len(c.text) > 0
	}
	return false
}

// TestTouchReadOnlyTextInputClientHandles: a read-only TextInputClient
// shows draggable selection handles for a selection while keeping input
// methods off and disallowing edits; a plain caret gets no handle.
func TestTouchReadOnlyTextInputClientHandles(t *testing.T) {
	withOverscroll(t, overscrollBounce)
	c := &readOnlyTouchClient{
		text:      "alpha beta gamma",
		selection: TextInputSelection{Range: TextInputRange{Start: 0, End: 5}},
		readOnly:  true,
	}
	tt := NewTester(func() {
		Box().Style(style.Width(250), style.Height(80)).Label("ro").TextInputClient(c).OnPointer(func(ev PointerEvent) {
			if ev.Kind == PointerPress && ev.Clicks == 2 {
				c.selection = TextInputSelection{Range: TextInputRange{Start: 0, End: 5}}
			}
		})
	}, 300, 120)
	tt.Frame()
	r := box(t, tt, "ro")
	p := Point{r.X + 10, r.Y + 12}
	tt.FingerDown(p)
	tt.Advance(600 * time.Millisecond)
	tt.FingerUp(p)
	tt.Frame()
	if active, _ := tt.TextInputActive(); active {
		t.Fatal("a read-only TextInputClient activated input methods")
	}
	if tt.TextInputState().Client != nil {
		t.Fatal("a read-only TextInputClient exposed a platform IME client")
	}
	f := tt.e.touch.(*fingers)
	_, start, end, sel, ok := f.handles()
	if !ok || sel.Start != 0 || sel.End != 5 {
		t.Fatalf("read-only client handles: ok=%v sel=%v", ok, sel)
	}
	knob := tt.Image().RGBAAt(int(end.X), int(end.Y+end.H+4))
	if accent := tt.e.theme.Resolve(tt.e.theme.Accent); knob.R != accent.R || knob.G != accent.G || knob.B != accent.B {
		t.Errorf("read-only client end knob shows %v, want accent %v", knob, accent)
	}
	from := Point{float32(end.X), float32(end.Y + end.H)}
	tt.FingerDown(from)
	if f.tx.held != handleEnd {
		t.Fatalf("on end handle, finger holds %d", f.tx.held)
	}
	to := Point{from.X + 40, from.Y}
	tt.FingerMove(to)
	if _, ok := tt.Magnifier(); !ok {
		t.Error("no magnifier while dragging read-only client handle")
	}
	tt.FingerUp(to)
	if menu, _ := tt.EditMenu(); !slices.Contains(menu, "copy") || slices.Contains(menu, "cut") {
		t.Errorf("read-only edit menu shows %q", menu)
	}
	if c.selection.Range.End <= 5 {
		t.Errorf("dragging end handle left selection at %v", c.selection.Range)
	}
	tt.Type("NOPE")
	if c.text != "alpha beta gamma" {
		t.Errorf("read-only client was edited to %q", c.text)
	}
	_ = start

	// Android: a tap leaving a plain caret on a read-only client shows no caret handle.
	withOverscroll(t, overscrollStretch)
	c.selection = TextInputSelection{Range: TextInputRange{Start: 2, End: 2}}
	tt.FingerDown(p)
	tt.FingerUp(p)
	tt.Advance(16 * time.Millisecond)
	if _, _, _, _, ok := f.handles(); ok {
		t.Error("read-only client caret showed a handle")
	}
}

// TestTouchStandaloneTextHoldDragAndHandles: standalone Text.Selectable()
// extends selection when held and dragged without lifting, shows draggable
// handles at its ends, hides them for mouse selections, and keeps the
// selection on FingerCancel.
func TestTouchStandaloneTextHoldDragAndHandles(t *testing.T) {
	withOverscroll(t, overscrollBounce)
	const line = "alpha beta gamma delta"
	var sv Element
	tt := NewTester(func() {
		sv = ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Start)).Children(func() {
			Text(line).Selectable()
			Box().Style(style.Height(1000), style.NoShrink(true))
		})
	}, 390, 200)
	tt.Frame()
	p := textAt(t, tt, line, 1)   // "alpha"
	to := textAt(t, tt, line, 12) // "gamma"
	tt.FingerDown(p)
	tt.Advance(600 * time.Millisecond)
	tt.FingerMove(to)
	tt.Advance(16 * time.Millisecond)
	if _, ok := tt.Magnifier(); !ok {
		t.Error("no magnifier while hold-dragging standalone Text.Selectable()")
	}
	tt.FingerUp(to)
	tt.Frame()
	if _, ok := tt.Magnifier(); ok {
		t.Error("magnifier remained after lift")
	}
	if y, _ := scrollOf(tt, sv); y != 0 {
		t.Errorf("hold-dragging scrolled to %v", y)
	}
	if menu, _ := tt.EditMenu(); !slices.Contains(menu, "copy") {
		t.Errorf("edit menu after hold-drag shows %q", menu)
	}
	if got := copied(tt); got != "alpha beta gamma" {
		t.Fatalf("hold-drag selected %q, want %q", got, "alpha beta gamma")
	}

	// Drag the end handle to "delta" and the start handle to "beta".
	f := tt.e.touch.(*fingers)
	endPos := textAt(t, tt, line, len("alpha beta gamma"))
	endHandle := Point{endPos.X, endPos.Y + 6}
	tt.FingerDown(endHandle)
	if f.tx.held != handleEnd {
		t.Fatalf("on standalone text end handle, finger holds %d", f.tx.held)
	}
	dragTo := textAt(t, tt, line, len(line))
	dragTo = Point{dragTo.X + 20, dragTo.Y + 12}
	tt.FingerMove(dragTo)
	if _, ok := tt.Magnifier(); !ok {
		t.Error("no magnifier while dragging standalone text handle")
	}
	tt.FingerUp(dragTo)
	tt.Frame()
	if got := copied(tt); got != line {
		t.Fatalf("end handle drag selected %q, want %q", got, line)
	}

	startPos := textAt(t, tt, line, 0)
	startHandle := Point{startPos.X, startPos.Y - 6}
	tt.FingerDown(startHandle)
	if f.tx.held != handleStart {
		t.Fatalf("on standalone text start handle, finger holds %d", f.tx.held)
	}
	dragStart := textAt(t, tt, line, len("alpha "))
	dragStart.Y += 12
	tt.FingerMove(dragStart)
	tt.FingerUp(dragStart)
	tt.Frame()
	if got := copied(tt); got != "beta gamma delta" {
		t.Fatalf("start handle drag selected %q, want %q", got, "beta gamma delta")
	}

	// Dragging start past end stops one grapheme short of end.
	startPos = textAt(t, tt, line, len("alpha "))
	tt.FingerDown(Point{startPos.X, startPos.Y - 6})
	if f.tx.held != handleStart {
		t.Fatalf("re-grabbing start handle: finger holds %d", f.tx.held)
	}
	tt.FingerMove(Point{dragTo.X + 30, dragTo.Y})
	tt.FingerUp(Point{dragTo.X + 30, dragTo.Y})
	if got := copied(tt); got != "a" {
		t.Errorf("start dragged past end selected %q, want %q", got, "a")
	}

	// Mouse selection has no touch handles.
	selectBetween(t, tt, line, 0, line, 5)
	if got := copied(tt); got != "alpha" {
		t.Fatalf("mouse selected %q", got)
	}
	endPos = textAt(t, tt, line, 5)
	if h := f.handleAt(endPos.X, endPos.Y+6); h != handleNone {
		t.Errorf("mouse selection exposed handle %d", h)
	}

	// FingerCancel during hold-drag preserves the selection and hides the magnifier.
	tt.FingerDown(p)
	tt.Advance(600 * time.Millisecond)
	tt.FingerMove(to)
	tt.FingerCancel()
	if _, ok := tt.Magnifier(); ok {
		t.Error("magnifier remained after FingerCancel")
	}
	if got := copied(tt); got != "alpha beta gamma" {
		t.Errorf("after FingerCancel copied %q, want %q", got, "alpha beta gamma")
	}
}

// TestTouchHoldDragTextInput: long-pressing and dragging without lifting on
// a read-only TextArea (or Android editable TextArea) extends word selection
// with the magnifier and edit menu; on iOS editable TextArea, long-pressing
// activates the magnifier loupe and freely drags the caret without creating
// an unintended word selection or popping the edit menu on release.
func TestTouchHoldDragTextInput(t *testing.T) {
	t.Run("ios-readOnly-selects-words", func(t *testing.T) {
		withOverscroll(t, overscrollBounce)
		v := NewSignal("alpha beta gamma delta")
		tt := NewTester(func() {
			TextArea(v).ReadOnly(true).Label("Area").Style(style.Width(300), style.Height(100))
		}, 340, 140)
		defer tt.Close()
		tt.Frame()
		r := box(t, tt, "Area")
		from := Point{r.X + 16, r.Y + 14} // "alpha"
		to := Point{r.X + 120, r.Y + 14}  // "gamma"
		tt.FingerDown(from)
		tt.Advance(600 * time.Millisecond)
		tt.FingerMove(to)
		if _, ok := tt.Magnifier(); !ok {
			t.Errorf("readOnly=true: no magnifier while hold-dragging TextArea")
		}
		tt.FingerUp(to)
		tt.Frame()
		if _, ok := tt.Magnifier(); ok {
			t.Errorf("readOnly=true: magnifier stayed after lift")
		}
		if menu, _ := tt.EditMenu(); !slices.Contains(menu, "copy") {
			t.Errorf("readOnly=true: edit menu shows %q", menu)
		}
		got := copied(tt)
		if got == "alpha" || !strings.HasPrefix(got, "alpha ") {
			t.Errorf("readOnly=true: hold-drag copied %q, want extended word selection", got)
		}
	})

	t.Run("android-editable-selects-words", func(t *testing.T) {
		withOverscroll(t, overscrollStretch)
		v := NewSignal("alpha beta gamma delta")
		tt := NewTester(func() {
			TextArea(v).Label("Area").Style(style.Width(300), style.Height(100))
		}, 340, 140)
		defer tt.Close()
		tt.Frame()
		r := box(t, tt, "Area")
		from := Point{r.X + 16, r.Y + 14} // "alpha"
		to := Point{r.X + 120, r.Y + 14}  // "gamma"
		tt.FingerDown(from)
		tt.Advance(600 * time.Millisecond)
		tt.FingerMove(to)
		if _, ok := tt.Magnifier(); !ok {
			t.Errorf("android: no magnifier while hold-dragging TextArea")
		}
		tt.FingerUp(to)
		tt.Frame()
		if menu, _ := tt.EditMenu(); !slices.Contains(menu, "copy") {
			t.Errorf("android: edit menu shows %q", menu)
		}
		got := copied(tt)
		if got == "alpha" || !strings.HasPrefix(got, "alpha ") {
			t.Errorf("android: hold-drag copied %q, want extended word selection", got)
		}
	})

	t.Run("ios-editable-loupe-drags-caret", func(t *testing.T) {
		withOverscroll(t, overscrollBounce)
		v := NewSignal("alpha beta gamma delta")
		tt := NewTester(func() {
			TextArea(v).Label("Area").Style(style.Width(300), style.Height(100))
		}, 340, 140)
		defer tt.Close()
		tt.Frame()
		r := box(t, tt, "Area")
		from := Point{r.X + 16, r.Y + 14} // inside "alpha"
		to := Point{r.X + 120, r.Y + 14}  // inside "gamma"
		tt.FingerDown(from)
		tt.Advance(600 * time.Millisecond)
		if _, ok := tt.Magnifier(); !ok {
			t.Errorf("ios editable: expected magnifier immediately on long press")
		}
		startA, startB := selected(tt)
		if startA != startB {
			t.Fatalf("ios editable: long press selected %d..%d, want caret", startA, startB)
		}
		tt.FingerMove(to)
		if _, ok := tt.Magnifier(); !ok {
			t.Errorf("ios editable: expected magnifier while dragging caret")
		}
		midA, midB := selected(tt)
		if midA != midB || midA <= startA {
			t.Fatalf("ios editable: caret did not move forward on drag: start=%d now=%d..%d", startA, midA, midB)
		}
		tt.FingerUp(to)
		tt.Frame()
		if _, ok := tt.Magnifier(); ok {
			t.Errorf("ios editable: magnifier stayed after lift")
		}
		if menu, _ := tt.EditMenu(); menu != nil {
			t.Errorf("ios editable: releasing dragged caret should not pop edit menu, got %q", menu)
		}
		endA, endB := selected(tt)
		if endA != endB || endA != midA {
			t.Errorf("ios editable: caret changed on release: got %d..%d, want %d", endA, endB, midA)
		}
	})
}

// TestTouchStandaloneTextClippedEnd: when one end of a standalone
// Text.Selectable() selection is scrolled or clipped out of view, only the
// visible end's handle shows and the edit menu anchors at the visible end.
func TestTouchStandaloneTextClippedEnd(t *testing.T) {
	withOverscroll(t, overscrollBounce)
	const long = "alpha beta gamma delta epsilon zeta"
	tt := NewTester(func() {
		Box().Style(style.Width(100), style.Overflow(style.Clip)).Children(func() {
			Text(long).Selectable().Style(style.NoWrap(true))
		})
	}, 300, 100)
	tt.Frame()
	p := textAt(t, tt, long, 1)
	tt.FingerDown(p)
	tt.Advance(600 * time.Millisecond)
	tt.FingerUp(p)
	tt.Key(Cmd, KeyA)
	f := tt.e.touch.(*fingers)
	s, ok := f.ends()
	if !ok || !s.startShows || s.endShows || s.end.X <= 100 {
		t.Fatalf("clipped standalone text ends: ok=%v %+v", ok, s)
	}
	f.showEditMenu()
	if menu, at := tt.EditMenu(); menu == nil || at != (Point{float32(s.start.X), float32(s.start.Y)}) {
		t.Errorf("edit menu shows %q at %v, want at visible start (%v, %v)", menu, at, s.start.X, s.start.Y)
	}
}

// hold holds a finger still at p, long enough to long-press.
func hold(tt *Tester, p Point) {
	tt.FingerDown(p)
	tt.Advance(600 * time.Millisecond)
}

// TestTouchHoldExtendsSelection: a finger held on a word of a Selectable
// container, moved on without lifting, extends the selection from that
// word, as iOS's text does, rather than panning what holds it; moved back
// before the word, it keeps the word. It lifts with the edit menu.
func TestTouchHoldExtendsSelection(t *testing.T) {
	withOverscroll(t, overscrollBounce)
	const first, second = "Alpha beta", "Gamma delta"
	var sv Element
	tt := NewTester(func() {
		sv = ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Start)).Children(func() {
			Column().Selectable().Style(style.Padding(12), style.Gap(8)).Children(func() {
				Text(first)
				Text(second)
				Box().Style(style.Height(600), style.NoShrink(true))
			})
		})
	}, 300, 200)
	tt.Frame()
	hold(tt, textAt(t, tt, first, 7))
	to := textAt(t, tt, second, 2)
	tt.FingerMove(to)
	tt.Frame()
	if _, ok := tt.Magnifier(); !ok {
		t.Error("no magnifier as the finger selects")
	}
	tt.FingerUp(to)
	if menu, _ := tt.EditMenu(); !slices.Contains(menu, "copy") {
		t.Errorf("lifted: the edit menu shows %q", menu)
	}
	if _, ok := tt.Magnifier(); ok {
		t.Error("the magnifier stays as the finger lifts")
	}
	// By words, as from a double click.
	if got := copied(tt); got != "beta\nGamma" {
		t.Errorf("held on beta and moved: copied %q", got)
	}
	if y, _ := scrollOf(tt, sv); y != 0 {
		t.Errorf("the finger scrolled to %v", y)
	}
	// A tap first, away from the handles, which take a finger near them.
	p := textAt(t, tt, first, 0)
	tt.FingerDown(p)
	tt.FingerUp(p)
	hold(tt, textAt(t, tt, second, 8))
	to = textAt(t, tt, first, 1)
	tt.FingerMove(to)
	tt.FingerUp(to)
	if got := copied(tt); got != "Alpha beta\nGamma delta" {
		t.Errorf("held on delta and moved back: copied %q", got)
	}
}

// TestTouchHoldSelectsNearEdge: a finger extending a Selectable
// container's selection near the bottom of its ScrollView scrolls it, as
// the mouse does, the selection following the lines coming in.
func TestTouchHoldSelectsNearEdge(t *testing.T) {
	withOverscroll(t, overscrollBounce)
	var sv Element
	tt := NewTester(func() {
		sv = ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Start)).Children(func() {
			Column().Selectable().Style(style.Padding(12), style.Gap(8)).Children(func() {
				for i := range 30 {
					Text(fmt.Sprintf("Line %02d here", i))
				}
			})
		})
	}, 300, 200)
	tt.Frame()
	hold(tt, textAt(t, tt, "Line 01 here", 1))
	tt.FingerMove(Point{60, 195})
	for range 40 {
		tt.Advance(16 * time.Millisecond)
	}
	if y, _ := scrollOf(tt, sv); y <= 0 {
		t.Fatalf("held near the bottom edge: scrolled to %v", y)
	}
	tt.FingerUp(Point{60, 195})
	if got := copied(tt); !strings.HasPrefix(got, "Line 01 here\nLine 02") || strings.Count(got, "\n") < 8 {
		t.Errorf("selected while scrolling: %q", got)
	}
}

// TestTouchHoldSelectingCanceled: the system taking the finger away
// leaves the selection as it was, and the finger's moves select no more.
func TestTouchHoldSelectingCanceled(t *testing.T) {
	const first, second = "Alpha beta", "Gamma delta"
	var col Element
	tt := NewTester(func() {
		col = Column().Selectable().Style(style.Padding(12), style.Gap(8)).Children(func() {
			Text(first)
			Text(second)
		})
	}, 300, 150)
	tt.Frame()
	hold(tt, textAt(t, tt, first, 7))
	tt.FingerMove(textAt(t, tt, second, 2))
	tt.FingerCancel()
	if col.Selecting() {
		t.Error("still selecting after the cancel")
	}
	if _, ok := tt.Magnifier(); ok {
		t.Error("the magnifier stays after the cancel")
	}
	if got := copied(tt); got != "beta\nGamma" {
		t.Errorf("canceled: copied %q", got)
	}
}

// pairTester is a Selectable column of two paragraphs, 300 by 150.
func pairTester() *Tester {
	return NewTester(func() {
		Column().Selectable().Style(style.Padding(12), style.Gap(8)).Children(func() {
			Text("Alpha beta")
			Text("Gamma delta")
		})
	}, 300, 150)
}

// holdWord long-presses rune at of text s, and lifts the finger.
func holdWord(t *testing.T, tt *Tester, s string, at int) {
	t.Helper()
	p := textAt(t, tt, s, at)
	hold(tt, p)
	tt.FingerUp(p)
}

// scopeEnds returns the ends of the selection a finger edits.
func scopeEnds(t *testing.T, tt *Tester) selEnds {
	t.Helper()
	s, ok := tt.e.touch.(*fingers).ends()
	if !ok {
		t.Fatal("no handles show")
	}
	return s
}

// TestTouchHandleSelecting: Selecting is true while a finger holds a
// handle of the selection, of a Selectable container and of a Selectable
// text alone, until the finger lifts or the system takes it away, and an
// effect follows it.
func TestTouchHandleSelecting(t *testing.T) {
	for _, c := range []struct {
		name string
		view func() Element
	}{
		{"container", func() Element {
			return Column().Selectable().Style(style.Padding(12)).Children(func() { Text("Alpha beta gamma") })
		}},
		{"text alone", func() Element { return Text("Alpha beta gamma").Selectable().Style(style.Padding(12)) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			withOverscroll(t, overscrollBounce)
			var el Element
			var seen []bool
			tt := NewTester(func() {
				el = c.view()
				Effect(func() { seen = append(seen, el.Selecting()) })
			}, 300, 150)
			tt.Frame()
			holdWord(t, tt, "Alpha beta gamma", 7)
			for _, cancel := range []bool{false, true} {
				s := scopeEnds(t, tt)
				seen = nil
				tt.FingerDown(Point{float32(s.end.X), float32(s.end.Y + s.end.H)})
				if !el.Selecting() {
					t.Errorf("cancel %v: not selecting as the finger takes the handle", cancel)
				}
				to := textAt(t, tt, "Alpha beta gamma", 14)
				to.Y += 12
				tt.FingerMove(to)
				if !el.Selecting() {
					t.Errorf("cancel %v: not selecting as the handle moves", cancel)
				}
				if cancel {
					tt.FingerCancel()
				} else {
					tt.FingerUp(to)
				}
				if el.Selecting() {
					t.Errorf("cancel %v: still selecting after the finger went", cancel)
				}
				if len(seen) == 0 || !seen[0] || seen[len(seen)-1] {
					t.Errorf("cancel %v: the effect saw %v", cancel, seen)
				}
			}
		})
	}
}

// TestTouchHandleSelectingDropped: Selecting is false once the text whose
// handle a finger holds goes, before the finger lifts.
func TestTouchHandleSelectingDropped(t *testing.T) {
	withOverscroll(t, overscrollBounce)
	shown := NewSignal(true)
	var doc Element
	tt := NewTester(func() {
		doc = Column().Selectable().Style(style.Padding(12)).Children(func() {
			Show(shown, func() { Text("Alpha beta") })
			Text("Gamma delta")
		})
	}, 300, 150)
	tt.Frame()
	holdWord(t, tt, "Alpha beta", 7)
	s := scopeEnds(t, tt)
	from := Point{float32(s.end.X), float32(s.end.Y + s.end.H)}
	tt.FingerDown(from)
	if !doc.Selecting() {
		t.Fatal("not selecting as the finger takes the handle")
	}
	shown.Set(false)
	tt.Frame()
	if doc.Selecting() || len(doc.SelectedTexts()) != 0 {
		t.Errorf("the text went: selecting %v, selected %+v", doc.Selecting(), doc.SelectedTexts())
	}
	tt.FingerUp(from)
	if doc.Selecting() {
		t.Error("selecting after the finger lifted")
	}
}

// TestTouchScopeHandles: a Selectable container's selection that a finger
// chose has handles at its ends, which drag them across its paragraphs;
// a tap leaves a caret, without them.
func TestTouchScopeHandles(t *testing.T) {
	withOverscroll(t, overscrollBounce)
	tt := pairTester()
	tt.Frame()
	holdWord(t, tt, "Alpha beta", 7)
	s := scopeEnds(t, tt)
	if !s.startShows || !s.endShows || s.caret {
		t.Fatalf("held on beta: %+v", s)
	}
	f := tt.e.touch.(*fingers)
	from := Point{float32(s.end.X), float32(s.end.Y + s.end.H)}
	tt.FingerDown(from)
	if f.tx.held != handleEnd {
		t.Fatalf("on the end's handle, the finger holds %d", f.tx.held)
	}
	to := textAt(t, tt, "Gamma delta", 11)
	to = Point{to.X + 20, to.Y + 12}
	tt.FingerMove(to)
	if _, ok := tt.Magnifier(); !ok {
		t.Error("no magnifier as the handle moves")
	}
	tt.FingerUp(to)
	if menu, _ := tt.EditMenu(); !slices.Contains(menu, "copy") {
		t.Errorf("the handle let go: the edit menu shows %q", menu)
	}
	if got := copied(tt); got != "beta\nGamma delta" {
		t.Fatalf("the end dragged: copied %q", got)
	}
	s = scopeEnds(t, tt)
	from = Point{float32(s.start.X), float32(s.start.Y)}
	tt.FingerDown(from)
	if f.tx.held != handleStart {
		t.Fatalf("on the start's handle, the finger holds %d", f.tx.held)
	}
	to = textAt(t, tt, "Alpha beta", 0)
	to = Point{to.X - 10, to.Y + 12}
	tt.FingerMove(to)
	tt.FingerUp(to)
	if got := copied(tt); got != "Alpha beta\nGamma delta" {
		t.Fatalf("the start dragged: copied %q", got)
	}
	p := textAt(t, tt, "Gamma delta", 3)
	tt.FingerDown(p)
	tt.FingerUp(p)
	if _, ok := f.ends(); ok {
		t.Error("handles after a tap")
	}
}

// TestTouchScopeHandleStopsShort: a container's handle dragged past the
// other end stops a grapheme short of it, as an input's does.
func TestTouchScopeHandleStopsShort(t *testing.T) {
	withOverscroll(t, overscrollBounce)
	tt := pairTester()
	tt.Frame()
	holdWord(t, tt, "Gamma delta", 8)
	f := tt.e.touch.(*fingers)
	s := scopeEnds(t, tt)
	tt.FingerDown(Point{float32(s.end.X), float32(s.end.Y + s.end.H)})
	if f.tx.held != handleEnd {
		t.Fatalf("on the end's handle, the finger holds %d", f.tx.held)
	}
	to := textAt(t, tt, "Alpha beta", 2)
	to.Y += 12
	tt.FingerMove(to)
	tt.FingerUp(to)
	if got := copied(tt); got != "d" {
		t.Errorf("the end dragged before the start: copied %q", got)
	}
	holdWord(t, tt, "Gamma delta", 1)
	s = scopeEnds(t, tt)
	tt.FingerDown(Point{float32(s.start.X), float32(s.start.Y)})
	if f.tx.held != handleStart {
		t.Fatalf("on the start's handle, the finger holds %d", f.tx.held)
	}
	to = textAt(t, tt, "Gamma delta", 11)
	to = Point{to.X + 20, to.Y + 12}
	tt.FingerMove(to)
	tt.FingerUp(to)
	if got := copied(tt); got != "a" {
		t.Errorf("the start dragged past the end: copied %q", got)
	}
}

// TestTouchScopeMouseNoHandles: a selection the mouse makes in a
// Selectable container has no handles, though a finger's had.
func TestTouchScopeMouseNoHandles(t *testing.T) {
	tt := pairTester()
	tt.Frame()
	holdWord(t, tt, "Alpha beta", 7)
	scopeEnds(t, tt)
	selectBetween(t, tt, "Alpha beta", 0, "Gamma delta", 5)
	if got := copied(tt); got != "Alpha beta\nGamma" {
		t.Fatalf("the mouse selected %q", got)
	}
	if _, ok := tt.e.touch.(*fingers).ends(); ok {
		t.Error("the mouse's selection has handles")
	}
}

// TestTouchScopeShownEnd: an end of a container's selection scrolled or
// clipped out of what holds it has no handle, and the edit menu shows
// over the end that does, in the window.
func TestTouchScopeShownEnd(t *testing.T) {
	withOverscroll(t, overscrollBounce)
	var sv Element
	tt := NewTester(func() {
		sv = ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Start)).Children(func() {
			Column().Selectable().Style(style.Padding(12), style.Gap(8)).Children(func() {
				for i := range 30 {
					Text(fmt.Sprintf("Line %02d here", i))
				}
			})
		})
	}, 300, 200)
	tt.Frame()
	hold(tt, textAt(t, tt, "Line 01 here", 1))
	to := textAt(t, tt, "Line 05 here", 4)
	tt.FingerMove(to)
	tt.FingerUp(to)
	sv.ScrollTo(0, 80)
	tt.Frame()
	s := scopeEnds(t, tt)
	if s.startShows || !s.endShows || s.start.Y >= 0 {
		t.Fatalf("scrolled: %+v", s)
	}
	tt.e.touch.(*fingers).showEditMenu()
	if menu, at := tt.EditMenu(); menu == nil || at != (Point{float32(s.end.X), float32(s.end.Y)}) {
		t.Errorf("the menu shows %q at %v, not over the end at %v,%v", menu, at, s.end.X, s.end.Y)
	}
	// A text area's selection from above the window shows the menu at its
	// top.
	v := NewSignal(strings.Repeat("A line of a text area\n", 40))
	tt = NewTester(func() {
		sv = ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Start)).Children(func() {
			TextArea(v).Label("Area").Style(style.Width(style.Fill), style.Height(1200), style.NoShrink(true))
		})
	}, 300, 200)
	tt.Frame()
	at := Point{40, 60}
	hold(tt, at)
	tt.FingerUp(at)
	tt.Command("selectAll")
	sv.ScrollTo(0, 100)
	tt.Frame()
	tt.e.touch.(*fingers).showEditMenu()
	if menu, at := tt.EditMenu(); menu == nil || at.Y != 0 {
		t.Errorf("the menu over a selection from above shows %q at %v", menu, at)
	}
	// Sideways, in a box narrower than its line.
	const long = "Alpha beta gamma delta epsilon zeta"
	tt = NewTester(func() {
		Box().Style(style.Width(120), style.Overflow(style.Clip)).Children(func() {
			Column().Selectable().Style(style.Padding(12)).Children(func() {
				Text(long).Style(style.NoWrap(true))
			})
		})
	}, 300, 150)
	tt.Frame()
	holdWord(t, tt, long, 1)
	tt.Key(Cmd, KeyA)
	s = scopeEnds(t, tt)
	if !s.startShows || s.endShows || s.end.X <= 120 {
		t.Errorf("clipped at its end: %+v", s)
	}
}

// TestTouchReadOnlyHandles: a word held in a read-only text area has
// handles, as in an editable one, which drag its ends; the text does not
// change, and input methods still see none of it.
func TestTouchReadOnlyHandles(t *testing.T) {
	withOverscroll(t, overscrollBounce)
	const text = "hello big world\nsecond line here"
	v := NewSignal(text)
	tt := NewTester(func() {
		TextArea(v).ReadOnly(true).Label("Area").Style(style.Width(style.Fill), style.Height(style.Fill))
	}, 300, 120)
	tt.Frame()
	r := box(t, tt, "Area")
	at := Point{r.X + 20, r.Y + 14}
	hold(tt, at)
	tt.FingerUp(at)
	f := tt.e.touch.(*fingers)
	_, _, end, sel, ok := f.handles()
	if !ok || sel.Start != 0 || sel.End != 5 {
		t.Fatalf("held on hello: handles %v, selected %v", ok, sel)
	}
	from := Point{float32(end.X), float32(end.Y + end.H)}
	tt.FingerDown(from)
	if f.tx.held != handleEnd {
		t.Fatalf("on the end's handle, the finger holds %d", f.tx.held)
	}
	to := Point{from.X + 250, from.Y + 40}
	tt.FingerMove(to)
	tt.FingerUp(to)
	if got := copied(tt); got != text {
		t.Errorf("the end dragged to the end: copied %q", got)
	}
	if v.Peek() != text {
		t.Errorf("the read-only text changed to %q", v.Peek())
	}
	if active, _ := tt.TextInputActive(); active {
		t.Error("a read-only text area is open to input methods")
	}
}

// TestTouchReadOnlyCaretNoHandle: a tap on a read-only text area leaves
// a caret without the handle an editable one's has on Android.
func TestTouchReadOnlyCaretNoHandle(t *testing.T) {
	withOverscroll(t, overscrollStretch)
	for _, readOnly := range []bool{false, true} {
		v := NewSignal("hello big world")
		tt := NewTester(func() {
			TextArea(v).ReadOnly(readOnly).Label("Area").Style(style.Width(style.Fill), style.Height(style.Fill))
		}, 300, 120)
		tt.Frame()
		r := box(t, tt, "Area")
		at := Point{r.X + 30, r.Y + 14}
		tt.FingerDown(at)
		tt.FingerUp(at)
		if s, ok := tt.e.touch.(*fingers).ends(); ok == readOnly || ok && !s.caret {
			t.Errorf("read-only %v: a tap leaves %+v, handles %v", readOnly, s, ok)
		}
		tt.Close()
	}
}

// TestTouchTextTapShowsKeyboard: tapping an already-focused editable text
// input, text area, password field or TextInputClient increments
// TextInputState.ShowKeyboard so mobile hosts re-open a dismissed soft
// keyboard; first focus, mouse clicks and read-only inputs do not, and
// TimeInput's own ShowKeyboard counter is preserved.
func TestTouchTextTapShowsKeyboard(t *testing.T) {
	tap := func(t *testing.T, tt *Tester, p Point) {
		t.Helper()
		tt.FingerDown(p)
		tt.Advance(50 * time.Millisecond)
		tt.FingerUp(p)
		tt.Advance(16 * time.Millisecond)
	}

	t.Run("TextInput", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			kind overscroll
		}{
			{"iOS", overscrollBounce},
			{"Android", overscrollStretch},
		} {
			t.Run(tc.name, func(t *testing.T) {
				withOverscroll(t, tc.kind)
				tt, _ := textTester(t)
				defer tt.Close()
				r := box(t, tt, "Note")
				// Near the right edge of the 300px field, well away from the
				// caret handle at the end of "hello world".
				p := Point{r.X + r.W - 10, r.Y + r.H/2}
				tap(t, tt, p)
				if in := tt.TextInputState(); !in.Active || in.ShowKeyboard != 0 {
					t.Fatalf("first tap focusing input: Active=%v ShowKeyboard=%d, want true and 0", in.Active, in.ShowKeyboard)
				}
				tap(t, tt, p)
				if in := tt.TextInputState(); !in.Active || in.ShowKeyboard != 1 {
					t.Fatalf("second tap on focused input: Active=%v ShowKeyboard=%d, want true and 1", in.Active, in.ShowKeyboard)
				}
				tap(t, tt, p)
				if in := tt.TextInputState(); !in.Active || in.ShowKeyboard != 2 {
					t.Fatalf("third tap on focused input: Active=%v ShowKeyboard=%d, want true and 2", in.Active, in.ShowKeyboard)
				}
				// A mouse click on the already-focused input does not request the on-screen keyboard.
				tt.Click("Note")
				if in := tt.TextInputState(); !in.Active || in.ShowKeyboard != 2 {
					t.Fatalf("mouse click on focused input: Active=%v ShowKeyboard=%d, want true and 2", in.Active, in.ShowKeyboard)
				}
			})
		}
	})

	t.Run("TextArea", func(t *testing.T) {
		withOverscroll(t, overscrollBounce)
		v := NewSignal("hello world\nsecond line")
		tt := NewTester(func() {
			Column().Style(style.Padding(20), style.Align(style.Start)).Children(func() {
				TextArea(v).Label("Area").Style(style.Width(300), style.Height(100))
			})
		}, 400, 200)
		defer tt.Close()
		r := box(t, tt, "Area")
		p := Point{r.X + r.W - 10, r.Y + 14}
		tap(t, tt, p)
		if in := tt.TextInputState(); !in.Active || in.ShowKeyboard != 0 {
			t.Fatalf("first tap on TextArea: Active=%v ShowKeyboard=%d, want true and 0", in.Active, in.ShowKeyboard)
		}
		tap(t, tt, p)
		if in := tt.TextInputState(); !in.Active || in.ShowKeyboard != 1 {
			t.Fatalf("second tap on TextArea: Active=%v ShowKeyboard=%d, want true and 1", in.Active, in.ShowKeyboard)
		}
	})

	t.Run("Password", func(t *testing.T) {
		withOverscroll(t, overscrollBounce)
		v := NewSignal("secret")
		tt := NewTester(func() {
			Column().Style(style.Padding(20), style.Align(style.Start)).Children(func() {
				TextInput(v).Password(true).Label("Secret").Style(style.Width(300))
			})
		}, 400, 200)
		defer tt.Close()
		r := box(t, tt, "Secret")
		p := Point{r.X + r.W - 10, r.Y + r.H/2}
		tap(t, tt, p)
		if in := tt.TextInputState(); !in.Active || !in.Traits.Secure || in.ShowKeyboard != 0 {
			t.Fatalf("first tap on password input: Active=%v Secure=%v ShowKeyboard=%d", in.Active, in.Traits.Secure, in.ShowKeyboard)
		}
		tap(t, tt, p)
		if in := tt.TextInputState(); !in.Active || in.ShowKeyboard != 1 {
			t.Fatalf("second tap on password input: Active=%v ShowKeyboard=%d, want true and 1", in.Active, in.ShowKeyboard)
		}
	})

	t.Run("TextInputClient", func(t *testing.T) {
		withOverscroll(t, overscrollBounce)
		c := &readOnlyTouchClient{
			text:     "alpha beta",
			readOnly: false,
		}
		tt := NewTester(func() {
			Box().Style(style.Width(250), style.Height(80)).Label("ed").TextInputClient(c)
		}, 300, 120)
		defer tt.Close()
		r := box(t, tt, "ed")
		p := Point{r.X + 180, r.Y + 40}
		tap(t, tt, p)
		if in := tt.TextInputState(); !in.Active || in.ShowKeyboard != 0 {
			t.Fatalf("first tap on TextInputClient: Active=%v ShowKeyboard=%d, want true and 0", in.Active, in.ShowKeyboard)
		}
		tap(t, tt, p)
		if in := tt.TextInputState(); !in.Active || in.ShowKeyboard != 1 {
			t.Fatalf("second tap on TextInputClient: Active=%v ShowKeyboard=%d, want true and 1", in.Active, in.ShowKeyboard)
		}
	})

	t.Run("ReadOnly", func(t *testing.T) {
		withOverscroll(t, overscrollBounce)
		editVal := NewSignal("hello")
		roVal := NewSignal("locked")
		roAreaVal := NewSignal("locked area")
		roClient := &readOnlyTouchClient{
			text:     "locked client",
			readOnly: true,
		}
		tt := NewTester(func() {
			Column().Style(style.Padding(12), style.Gap(8), style.Align(style.Start)).Children(func() {
				TextInput(editVal).Label("Edit").Style(style.Width(240))
				TextInput(roVal).ReadOnly(true).Label("ROInput").Style(style.Width(240))
				TextArea(roAreaVal).ReadOnly(true).Label("ROArea").Style(style.Width(240), style.Height(50))
				Box().Style(style.Width(240), style.Height(30)).Label("ROClient").TextInputClient(roClient)
			})
		}, 300, 260)
		defer tt.Close()

		// First bump the window's keyboardShows via the editable input so we
		// also verify inactive/read-only states never inherit a non-zero count.
		editBox := box(t, tt, "Edit")
		editP := Point{editBox.X + editBox.W - 10, editBox.Y + editBox.H/2}
		tap(t, tt, editP)
		tap(t, tt, editP)
		if in := tt.TextInputState(); !in.Active || in.ShowKeyboard != 1 {
			t.Fatalf("editable input before read-only check: Active=%v ShowKeyboard=%d, want true and 1", in.Active, in.ShowKeyboard)
		}

		for _, label := range []string{"ROInput", "ROArea", "ROClient"} {
			rb := box(t, tt, label)
			rp := Point{rb.X + rb.W - 10, rb.Y + rb.H/2}
			tap(t, tt, rp)
			tap(t, tt, rp)
			if in := tt.TextInputState(); in.Active || in.ShowKeyboard != 0 {
				t.Errorf("%s after retap: Active=%v ShowKeyboard=%d, want false and 0", label, in.Active, in.ShowKeyboard)
			}
		}

		// Returning focus to the editable input keeps the prior count (not bumped
		// by tapping read-only inputs or by initial focus), and another tap bumps it.
		tap(t, tt, editP)
		if in := tt.TextInputState(); !in.Active || in.ShowKeyboard != 1 {
			t.Fatalf("refocusing editable input: Active=%v ShowKeyboard=%d, want true and 1", in.Active, in.ShowKeyboard)
		}
		tap(t, tt, editP)
		if in := tt.TextInputState(); !in.Active || in.ShowKeyboard != 2 {
			t.Fatalf("retapping editable input: Active=%v ShowKeyboard=%d, want true and 2", in.Active, in.ShowKeyboard)
		}
	})

	t.Run("TimeInput", func(t *testing.T) {
		withOverscroll(t, overscrollBounce)
		note := NewSignal("hello")
		alarm := NewSignal(time.Date(2026, 10, 4, 7, 30, 0, 0, time.UTC))
		tt := NewTester(func() {
			Column().Style(style.Padding(12), style.Gap(12), style.Align(style.Start)).Children(func() {
				TextInput(note).Label("Note").Style(style.Width(240))
				TimeInput(alarm).Label("Alarm")
			})
		}, 320, 160)
		defer tt.Close()
		tt.SetRegion(i18n.Region{Locale: "en-US", FirstWeekday: time.Sunday, HourCycle: 12})

		noteBox := box(t, tt, "Note")
		noteP := Point{noteBox.X + noteBox.W - 10, noteBox.Y + noteBox.H/2}
		tap(t, tt, noteP)
		tap(t, tt, noteP)
		if in := tt.TextInputState(); !in.Active || in.ShowKeyboard != 1 {
			t.Fatalf("Note retap: Active=%v ShowKeyboard=%d, want true and 1", in.Active, in.ShowKeyboard)
		}

		hr, ok := tt.Find("7")
		if !ok {
			t.Fatalf("no %q among %q", "7", shownTexts(tt))
		}
		tap(t, tt, hr.Center())
		first := tt.TextInputState()
		if !first.Active || first.Traits.Keyboard != KeyboardNumber || first.ShowKeyboard == 0 {
			t.Fatalf("first tap on TimeInput hours: %+v", first)
		}
		tap(t, tt, hr.Center())
		second := tt.TextInputState()
		if !second.Active || second.ShowKeyboard <= first.ShowKeyboard {
			t.Fatalf("second tap on TimeInput hours: ShowKeyboard=%d, want > %d", second.ShowKeyboard, first.ShowKeyboard)
		}
	})
}

func TestTouchKeepFocusDoesNotShowKeyboard(t *testing.T) {
	for _, name := range []string{"TextInput", "Password", "TextInputClient"} {
		t.Run(name, func(t *testing.T) {
			withOverscroll(t, overscrollStretch)
			val := NewSignal("draft")
			client := &readOnlyTouchClient{text: "draft"}
			var focused bool
			var clicks int
			tt := NewTester(func() {
				Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
					ScrollView().KeyboardDismiss().Style(style.Width(style.Fill), style.Height(180)).Children(func() {
						Button("Pin").KeepFocus().OnClick(func() { clicks++ }).Style(style.Width(style.Fill), style.Height(60))
					})
					field := style.Of(style.Width(style.Fill), style.Height(40))
					onFocus := func(f bool) { focused = f }
					if name == "TextInputClient" {
						Box().TextInputClient(client).OnFocus(onFocus).Style(field).Children(func() {
							Box().Style(style.Width(style.Fill), style.Height(style.Fill))
						})
					} else {
						TextInput(val).Password(name == "Password").OnFocus(onFocus).Style(field)
					}
				})
			}, 320, 240)
			defer tt.Close()

			tap := func(p Point) {
				tt.FingerDown(p)
				tt.FingerUp(p)
				tt.Advance(16 * time.Millisecond)
			}
			field := Point{300, 200} // Away from the caret handle after "draft".
			tap(field)
			before := tt.TextInputState()
			if !focused || !before.Active || before.ShowKeyboard != 0 {
				t.Fatalf("first tap: focused=%v active=%v shows=%d", focused, before.Active, before.ShowKeyboard)
			}
			tap(Point{160, 30})
			if in := tt.TextInputState(); clicks != 1 || !focused || !in.Active || in.ShowKeyboard != before.ShowKeyboard {
				t.Fatalf("Pin: clicks=%d focused=%v active=%v shows=%d, want 1 true true %d", clicks, focused, in.Active, in.ShowKeyboard, before.ShowKeyboard)
			}
			tap(field)
			if in := tt.TextInputState(); !focused || !in.Active || in.ShowKeyboard != before.ShowKeyboard+1 {
				t.Fatalf("field retap: focused=%v active=%v shows=%d, want true true %d", focused, in.Active, in.ShowKeyboard, before.ShowKeyboard+1)
			}
		})
	}
}

func TestTouchEmbeddedKeepFocusDoesNotShowKeyboard(t *testing.T) {
	withOverscroll(t, overscrollStretch)
	client := &readOnlyTouchClient{text: "draft"}
	clicks := 0
	tt := NewTester(func() {
		Box().Label("Composer").TextInputClient(client).Style(style.Width(320), style.Height(160)).Children(func() {
			Button("Pin").KeepFocus().OnClick(func() { clicks++ }).Style(style.Width(80), style.Height(40))
		})
	}, 360, 200)
	defer tt.Close()

	field := box(t, tt, "Composer").Center()
	tt.FingerDown(field)
	tt.FingerUp(field)
	if in := tt.TextInputState(); !tt.Focused("Composer") || !in.Active || in.ShowKeyboard != 0 {
		t.Fatalf("first tap: focused=%v active=%v shows=%d", tt.Focused("Composer"), in.Active, in.ShowKeyboard)
	}
	pin := box(t, tt, "Pin").Center()
	tt.FingerDown(pin)
	tt.FingerUp(pin)
	if in := tt.TextInputState(); clicks != 1 || !tt.Focused("Composer") || !in.Active || in.ShowKeyboard != 0 {
		t.Fatalf("Pin: clicks=%d focused=%v active=%v shows=%d, want 1 true true 0", clicks, tt.Focused("Composer"), in.Active, in.ShowKeyboard)
	}
}

func TestTouchDecorationAllowsKeyboardRequest(t *testing.T) {
	withOverscroll(t, overscrollStretch)
	val := NewSignal("hello world")
	tt := NewTester(func() {
		Box().Style(style.Width(300), style.Height(50)).Children(func() {
			TextInput(val).Label("Note").Style(style.Width(300), style.Height(50))
			Box().Label("Decoration").Style(style.Position(style.Absolute), style.Right(0), style.Top(0), style.Width(150), style.Height(50))
		})
	}, 350, 140)
	defer tt.Close()

	r := box(t, tt, "Note")
	start := Point{r.X + 11, r.Y + r.H/2}
	tt.FingerDown(start)
	tt.FingerUp(start)
	before := tt.TextInputState()
	if !tt.Focused("Note") || !before.Active || before.ShowKeyboard != 0 {
		t.Fatalf("first tap: focused=%v active=%v shows=%d", tt.Focused("Note"), before.Active, before.ShowKeyboard)
	}
	covered := box(t, tt, "Decoration").Center()
	tt.FingerDown(covered)
	tt.FingerUp(covered)
	after := tt.TextInputState()
	if !tt.Focused("Note") || !after.Active || after.Start == before.Start || after.ShowKeyboard != before.ShowKeyboard+1 {
		t.Fatalf("through decoration: focused=%v active=%v caret=%d -> %d shows=%d -> %d", tt.Focused("Note"), after.Active, before.Start, after.Start, before.ShowKeyboard, after.ShowKeyboard)
	}
}

// TestTouchQueuedTapsKeyboardShows: mobile hosts may deliver multiple touch
// sequences in one batch before a frame or timer runs. Each completed tap
// must evaluate its own keyboard request independently, matching separate
// frames across direct taps, ScrollView fast taps, password fields,
// embedded KeepFocus buttons, and non-interactive decorations.
func TestTouchQueuedTapsKeyboardShows(t *testing.T) {
	tapRaw := func(tt *Tester, p Point, at float64) {
		x, y := float64(p.X), float64(p.Y)
		tt.e.event(platform.SurfaceEvent{Kind: platform.PointerMove, X: x, Y: y, Touch: true, Pointer: platform.PointerTouch, Time: at * 1000})
		tt.e.event(platform.SurfaceEvent{Kind: platform.PointerDown, X: x, Y: y, Clicks: 1, Touch: true, Pointer: platform.PointerTouch, TouchTime: at, Time: at * 1000})
		tt.e.event(platform.SurfaceEvent{Kind: platform.PointerUp, X: x, Y: y, Clicks: 1, Touch: true, Pointer: platform.PointerTouch, TouchTime: at + 0.04, Time: (at + 0.04) * 1000})
		tt.e.event(platform.SurfaceEvent{Kind: platform.PointerLeave, Touch: true})
	}

	t.Run("TextInput", func(t *testing.T) {
		withOverscroll(t, overscrollStretch)
		for _, tc := range []struct {
			name                   string
			buttonFirst, sameBatch bool
		}{
			{"field-then-pin/separate", false, false},
			{"pin-then-field/separate", true, false},
			{"field-then-pin/queued", false, true},
			{"pin-then-field/queued", true, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				clicks := 0
				value := NewSignal("draft")
				tt := NewTester(func() {
					Column().Style(style.Width(320), style.Gap(18)).Children(func() {
						TextInput(value).Label("Composer").Style(style.Width(300), style.Height(50))
						Button("Pin").KeepFocus().OnClick(func() { clicks++ }).Style(style.Width(100), style.Height(50))
					})
				}, 340, 200)
				defer tt.Close()

				r := box(t, tt, "Composer")
				start := Point{r.X + 10, r.Y + r.H/2}
				tt.FingerDown(start)
				tt.FingerUp(start)
				if in := tt.TextInputState(); !tt.Focused("Composer") || !in.Active || in.ShowKeyboard != 0 {
					t.Fatalf("initial focus: focused=%v active=%v shows=%d", tt.Focused("Composer"), in.Active, in.ShowKeyboard)
				}
				a, b := Point{r.X + 240, r.Y + r.H/2}, box(t, tt, "Pin").Center()
				if tc.buttonFirst {
					a, b = b, a
				}
				tapRaw(tt, a, 10)
				if !tc.sameBatch {
					tt.Frame()
				}
				tapRaw(tt, b, 10.1)
				tt.Frame()

				in := tt.TextInputState()
				if clicks != 1 || !tt.Focused("Composer") || !in.Active || in.Start != 5 || in.ShowKeyboard != 1 {
					t.Fatalf("got clicks=%d focused=%v active=%v caret=%d shows=%d, want 1 true true 5 1",
						clicks, tt.Focused("Composer"), in.Active, in.Start, in.ShowKeyboard)
				}
			})
		}

		for _, sameBatch := range []bool{false, true} {
			mode := "separate"
			if sameBatch {
				mode = "queued"
			}
			t.Run("initial-focus-then-retap/"+mode, func(t *testing.T) {
				value := NewSignal("draft")
				tt := NewTester(func() {
					TextInput(value).Label("Composer").Style(style.Width(300), style.Height(50))
				}, 340, 120)
				defer tt.Close()
				tt.e.enableTouch()

				r := box(t, tt, "Composer")
				tapRaw(tt, Point{r.X + 10, r.Y + r.H/2}, 10)
				if !sameBatch {
					tt.Frame()
				}
				tapRaw(tt, Point{r.X + 240, r.Y + r.H/2}, 10.1)
				tt.Frame()

				in := tt.TextInputState()
				if !tt.Focused("Composer") || !in.Active || in.Start != 5 || in.ShowKeyboard != 1 {
					t.Fatalf("got focused=%v active=%v caret=%d shows=%d, want true true 5 1",
						tt.Focused("Composer"), in.Active, in.Start, in.ShowKeyboard)
				}
			})

			t.Run("field-then-pin-then-field/"+mode, func(t *testing.T) {
				clicks := 0
				value := NewSignal("draft")
				tt := NewTester(func() {
					Column().Style(style.Width(320), style.Gap(18)).Children(func() {
						TextInput(value).Label("Composer").Style(style.Width(300), style.Height(50))
						Button("Pin").KeepFocus().OnClick(func() { clicks++ }).Style(style.Width(100), style.Height(50))
					})
				}, 340, 200)
				defer tt.Close()

				r := box(t, tt, "Composer")
				start := Point{r.X + 10, r.Y + r.H/2}
				tt.FingerDown(start)
				tt.FingerUp(start)

				field := Point{r.X + 240, r.Y + r.H/2}
				pin := box(t, tt, "Pin").Center()
				tapRaw(tt, field, 10)
				if !sameBatch {
					tt.Frame()
				}
				tapRaw(tt, pin, 10.1)
				if !sameBatch {
					tt.Frame()
				}
				tapRaw(tt, field, 10.2)
				tt.Frame()

				in := tt.TextInputState()
				if clicks != 1 || !tt.Focused("Composer") || !in.Active || in.ShowKeyboard != 2 {
					t.Fatalf("got clicks=%d focused=%v active=%v shows=%d, want 1 true true 2",
						clicks, tt.Focused("Composer"), in.Active, in.ShowKeyboard)
				}
			})
		}
	})

	t.Run("ScrollViewFastTap", func(t *testing.T) {
		withOverscroll(t, overscrollStretch)
		for _, tc := range []struct {
			name        string
			buttonFirst bool
		}{
			{"field-then-pin", false},
			{"pin-then-field", true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				clicks := 0
				value := NewSignal("draft")
				tt := NewTester(func() {
					ScrollView().Style(style.Width(320), style.Height(160)).Children(func() {
						Column().Style(style.Width(300), style.Gap(16)).Children(func() {
							TextInput(value).Label("Composer").Style(style.Width(300), style.Height(44))
							Button("Pin").KeepFocus().OnClick(func() { clicks++ }).Style(style.Width(100), style.Height(44))
							Box().Style(style.Height(400), style.NoShrink(true))
						})
					})
				}, 340, 200)
				defer tt.Close()

				r := box(t, tt, "Composer")
				start := Point{r.X + 10, r.Y + r.H/2}
				tt.FingerDown(start)
				tt.FingerUp(start)
				if in := tt.TextInputState(); !tt.Focused("Composer") || !in.Active || in.ShowKeyboard != 0 {
					t.Fatalf("initial focus: focused=%v active=%v shows=%d", tt.Focused("Composer"), in.Active, in.ShowKeyboard)
				}
				a, b := Point{r.X + 240, r.Y + r.H/2}, box(t, tt, "Pin").Center()
				if tc.buttonFirst {
					a, b = b, a
				}
				tapRaw(tt, a, 10)
				tapRaw(tt, b, 10.05)
				tt.Frame()

				in := tt.TextInputState()
				if clicks != 1 || !tt.Focused("Composer") || !in.Active || in.Start != 5 || in.ShowKeyboard != 1 {
					t.Fatalf("got clicks=%d focused=%v active=%v caret=%d shows=%d, want 1 true true 5 1",
						clicks, tt.Focused("Composer"), in.Active, in.Start, in.ShowKeyboard)
				}
			})
		}
	})

	t.Run("Password", func(t *testing.T) {
		withOverscroll(t, overscrollStretch)
		for _, tc := range []struct {
			name        string
			buttonFirst bool
		}{
			{"field-then-pin", false},
			{"pin-then-field", true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				clicks := 0
				value := NewSignal("secret")
				tt := NewTester(func() {
					Column().Style(style.Width(320), style.Gap(18)).Children(func() {
						TextInput(value).Password(true).Label("Secret").Style(style.Width(300), style.Height(50))
						Button("Pin").KeepFocus().OnClick(func() { clicks++ }).Style(style.Width(100), style.Height(50))
					})
				}, 340, 200)
				defer tt.Close()

				r := box(t, tt, "Secret")
				start := Point{r.X + 10, r.Y + r.H/2}
				tt.FingerDown(start)
				tt.FingerUp(start)
				a, b := Point{r.X + 240, r.Y + r.H/2}, box(t, tt, "Pin").Center()
				if tc.buttonFirst {
					a, b = b, a
				}
				tapRaw(tt, a, 10)
				tapRaw(tt, b, 10.1)
				tt.Frame()

				in := tt.TextInputState()
				if clicks != 1 || !tt.Focused("Secret") || !in.Active || in.ShowKeyboard != 1 {
					t.Fatalf("got clicks=%d focused=%v active=%v shows=%d, want 1 true true 1",
						clicks, tt.Focused("Secret"), in.Active, in.ShowKeyboard)
				}
			})
		}
	})

	t.Run("EmbeddedKeepFocus", func(t *testing.T) {
		withOverscroll(t, overscrollStretch)
		for _, tc := range []struct {
			name        string
			buttonFirst bool
		}{
			{"field-then-pin", false},
			{"pin-then-field", true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				clicks := 0
				client := &readOnlyTouchClient{text: "draft"}
				tt := NewTester(func() {
					Box().Label("Composer").TextInputClient(client).Style(style.Width(320), style.Height(160)).Children(func() {
						Button("Pin").KeepFocus().OnClick(func() { clicks++ }).Style(style.Width(80), style.Height(40))
					})
				}, 360, 200)
				defer tt.Close()

				r := box(t, tt, "Composer")
				field := Point{r.X + 240, r.Y + 110}
				tt.FingerDown(field)
				tt.FingerUp(field)
				a, b := field, box(t, tt, "Pin").Center()
				if tc.buttonFirst {
					a, b = b, a
				}
				tapRaw(tt, a, 10)
				tapRaw(tt, b, 10.1)
				tt.Frame()

				in := tt.TextInputState()
				if clicks != 1 || !tt.Focused("Composer") || !in.Active || in.ShowKeyboard != 1 {
					t.Fatalf("got clicks=%d focused=%v active=%v shows=%d, want 1 true true 1",
						clicks, tt.Focused("Composer"), in.Active, in.ShowKeyboard)
				}
			})
		}
	})

	t.Run("Decoration", func(t *testing.T) {
		withOverscroll(t, overscrollStretch)
		for _, tc := range []struct {
			name        string
			buttonFirst bool
		}{
			{"decoration-then-pin", false},
			{"pin-then-decoration", true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				clicks := 0
				val := NewSignal("hello world")
				tt := NewTester(func() {
					Column().Style(style.Width(320), style.Gap(18)).Children(func() {
						Box().Style(style.Width(300), style.Height(50)).Children(func() {
							TextInput(val).Label("Note").Style(style.Width(300), style.Height(50))
							Box().Label("Decoration").Style(style.Position(style.Absolute), style.Right(0), style.Top(0), style.Width(150), style.Height(50))
						})
						Button("Pin").KeepFocus().OnClick(func() { clicks++ }).Style(style.Width(100), style.Height(50))
					})
				}, 350, 200)
				defer tt.Close()

				r := box(t, tt, "Note")
				start := Point{r.X + 11, r.Y + r.H/2}
				tt.FingerDown(start)
				tt.FingerUp(start)
				a, b := box(t, tt, "Decoration").Center(), box(t, tt, "Pin").Center()
				if tc.buttonFirst {
					a, b = b, a
				}
				tapRaw(tt, a, 10)
				tapRaw(tt, b, 10.1)
				tt.Frame()

				in := tt.TextInputState()
				if clicks != 1 || !tt.Focused("Note") || !in.Active || in.Start == 0 || in.ShowKeyboard != 1 {
					t.Fatalf("got clicks=%d focused=%v active=%v caret=%d shows=%d, want 1 true true >0 1",
						clicks, tt.Focused("Note"), in.Active, in.Start, in.ShowKeyboard)
				}
			})
		}
	})
}

// TestTouchQueuedCancelDoesNotShowKeyboard: tapping a KeepFocus button
// followed by a canceled press on the focused editor must not request the
// keyboard, even when both arrive before a frame or timer runs.
func TestTouchQueuedCancelDoesNotShowKeyboard(t *testing.T) {
	withOverscroll(t, overscrollStretch)
	for _, tc := range []struct {
		name     string
		queued   bool
		password bool
		inScroll bool
	}{
		{"separate", false, false, false},
		{"queued", true, false, false},
		{"queued-password", true, true, false},
		{"queued-scrollview", true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := NewSignal("draft")
			clicks := 0
			tt := NewTester(func() {
				body := func() {
					Column().Style(style.Width(300), style.Gap(18)).Children(func() {
						TextInput(text).Password(tc.password).Label("Composer").Style(style.Width(300), style.Height(50))
						Button("Pin").KeepFocus().OnClick(func() { clicks++ }).Style(style.Width(100), style.Height(50))
						if tc.inScroll {
							Box().Style(style.Height(400), style.NoShrink(true))
						}
					})
				}
				if tc.inScroll {
					ScrollView().Style(style.Width(320), style.Height(160)).Children(body)
				} else {
					body()
				}
			}, 340, 200)
			defer tt.Close()

			r := box(t, tt, "Composer")
			p := Point{r.X + 10, r.Y + r.H/2}
			tt.FingerDown(p)
			tt.FingerUp(p)
			if in := tt.TextInputState(); !tt.Focused("Composer") || !in.Active || in.ShowKeyboard != 0 {
				t.Fatalf("initial focus: focused=%v active=%v shows=%d", tt.Focused("Composer"), in.Active, in.ShowKeyboard)
			}

			btn := box(t, tt, "Pin").Center()
			tt.FingerDown(btn)
			tt.e.event(platform.SurfaceEvent{Kind: platform.PointerUp, X: float64(btn.X), Y: float64(btn.Y), Clicks: 1, Touch: true, Pointer: platform.PointerTouch})
			tt.e.event(platform.SurfaceEvent{Kind: platform.PointerLeave, Touch: true})
			if !tc.queued {
				tt.Frame()
			}
			tt.FingerDown(Point{r.X + 240, r.Y + r.H/2})
			tt.FingerCancel()

			in := tt.TextInputState()
			if clicks != 1 || !tt.Focused("Composer") || !in.Active || in.ShowKeyboard != 0 {
				t.Fatalf("got clicks=%d focused=%v active=%v shows=%d, want 1 true true 0",
					clicks, tt.Focused("Composer"), in.Active, in.ShowKeyboard)
			}
		})
	}
}

// TestTouchMultiTapSelectionEditMenuAndFlickerFreeReanchor verifies iOS 26
// progressive tap semantics: double-tap selects word + shows edit menu;
// triple-tap expands to paragraph and keeps menu alive across FingerDown
// without dismiss flicker; single tap outside selection clears selection back
// to caret while keeping focus (keyboard open) and hiding menu; selectWord /
// selectAll commands re-anchor the edit menu.
func TestTouchMultiTapSelectionEditMenuAndFlickerFreeReanchor(t *testing.T) {
	withOverscroll(t, overscrollBounce)
	v := NewSignal("hello world again")
	tt := NewTester(func() {
		Column().Style(style.Padding(20), style.Align(style.Start)).Children(func() {
			TextInput(v).Label("Note").Style(style.Width(300))
		})
	}, 400, 200)
	defer tt.Close()

	r := box(t, tt, "Note")
	// Tap 1 on "world" -> places caret, no edit menu.
	mid := Point{r.X + 75, r.Y + r.H/2}
	tt.FingerDownClicks(mid, 1)
	tt.Advance(40 * time.Millisecond)
	tt.FingerUpClicks(mid, 1)
	tt.Advance(16 * time.Millisecond)
	if a, b := selected(tt); a != b {
		t.Fatalf("tap 1 selected %d..%d, want caret", a, b)
	}
	if menu, _ := tt.EditMenu(); menu != nil {
		t.Fatalf("tap 1 unexpectedly showed menu %q", menu)
	}

	// Tap 2 (double tap) -> selects word "world" AND pops edit menu.
	tt.FingerDownClicks(mid, 2)
	tt.Advance(40 * time.Millisecond)
	tt.FingerUpClicks(mid, 2)
	tt.Advance(16 * time.Millisecond)
	a2, b2 := selected(tt)
	if b2 <= a2 {
		t.Fatalf("double tap failed to select word: %d..%d", a2, b2)
	}
	menu2, _ := tt.EditMenu()
	if !slices.Contains(menu2, "copy") || !slices.Contains(menu2, "cut") {
		t.Fatalf("double tap edit menu = %q, want copy & cut", menu2)
	}

	// Tap 3 (triple tap) -> FingerDown must NOT dismiss the edit menu (zero flicker),
	// and FingerUp selects the full line/paragraph with edit menu still shown.
	tt.FingerDownClicks(mid, 3)
	if menuDown, _ := tt.EditMenu(); menuDown == nil {
		t.Fatalf("triple tap FingerDown dismissed edit menu prematurely (causes iOS flicker)")
	}
	tt.Advance(40 * time.Millisecond)
	tt.FingerUpClicks(mid, 3)
	tt.Advance(16 * time.Millisecond)
	a3, b3 := selected(tt)
	if a3 != 0 || b3 != len("hello world again") {
		t.Fatalf("triple tap selected %d..%d, want 0..%d", a3, b3, len("hello world again"))
	}
	if menu3, _ := tt.EditMenu(); !slices.Contains(menu3, "copy") {
		t.Fatalf("triple tap edit menu = %q, want copy", menu3)
	}

	// Single tap at the end (outside selection or resetting selection) clears
	// selection back to caret, hides menu, and keeps focus (keyboard stays up).
	endPt := Point{r.X + r.W - 8, r.Y + r.H/2}
	tt.FingerDownClicks(endPt, 1)
	tt.Advance(40 * time.Millisecond)
	tt.FingerUpClicks(endPt, 1)
	tt.Advance(16 * time.Millisecond)
	if !tt.Focused("Note") {
		t.Fatalf("single tap to clear selection unexpectedly lost focus")
	}
	if a, b := selected(tt); a != b {
		t.Fatalf("single tap did not clear selection: %d..%d", a, b)
	}
	if menu, _ := tt.EditMenu(); menu != nil {
		t.Fatalf("single tap clearing selection should hide menu, got %q", menu)
	}

	// Touch-triggered selectWord command selects word and shows edit menu.
	tt.e.event(platform.SurfaceEvent{Kind: platform.SurfaceCommand, Text: "selectWord"})
	tt.Advance(16 * time.Millisecond)
	if a, b := selected(tt); b <= a {
		t.Fatalf("selectWord command did not select word: %d..%d", a, b)
	}
	if menu, _ := tt.EditMenu(); !slices.Contains(menu, "copy") {
		t.Fatalf("selectWord command did not show edit menu: %q", menu)
	}
}

// TestTouchHandleAtPrefersNearerHandle verifies that on a tight selection,
// tapping near the start handle's top knob grabs handleStart rather than
// biasing toward handleEnd.
func TestTouchHandleAtPrefersNearerHandle(t *testing.T) {
	withOverscroll(t, overscrollBounce)
	v := NewSignal("ab cd")
	tt := NewTester(func() {
		Column().Style(style.Padding(20), style.Align(style.Start)).Children(func() {
			TextInput(v).Label("Note").Style(style.Width(200))
		})
	}, 300, 160)
	defer tt.Close()

	r := box(t, tt, "Note")
	p := Point{r.X + 12, r.Y + r.H/2}
	tt.FingerDownClicks(p, 2)
	tt.Advance(30 * time.Millisecond)
	tt.FingerUpClicks(p, 2)
	tt.Advance(16 * time.Millisecond)

	f := tt.e.touch.(*fingers)
	_, start, end, sel, ok := f.handles()
	if !ok || sel.Start == sel.End {
		t.Fatalf("expected non-empty selection handles, got ok=%v sel=%+v", ok, sel)
	}
	if got := f.handleAt(float32(start.X), float32(start.Y-4)); got != handleStart {
		t.Errorf("handleAt(start top knob) = %d, want handleStart (%d)", got, handleStart)
	}
	if got := f.handleAt(float32(end.X), float32(end.Y+end.H+4)); got != handleEnd {
		t.Errorf("handleAt(end bottom knob) = %d, want handleEnd (%d)", got, handleEnd)
	}
}

// TestTouchIOSDirectCaretDrag2D verifies iOS direct caret dragging:
// grabbing near the focused caret and dragging horizontally or vertically
// across lines moves the caret freely with the system magnifier, without
// creating an unintended selection or popping the edit menu on release;
// tapping the caret without dragging still toggles the edit menu.
func TestTouchIOSDirectCaretDrag2D(t *testing.T) {
	withOverscroll(t, overscrollBounce)
	v := NewSignal("first line text\nsecond line text")
	tt := NewTester(func() {
		TextArea(v).Label("Area").Style(style.Width(300), style.Height(120))
	}, 340, 160)
	defer tt.Close()
	tt.Frame()

	r := box(t, tt, "Area")
	// Tap near end of second line to focus and place caret.
	line2End := Point{r.X + 120, r.Y + 34}
	tt.FingerDown(line2End)
	tt.Advance(30 * time.Millisecond)
	tt.FingerUp(line2End)
	tt.Advance(16 * time.Millisecond)
	c := tt.TextInputState().Client
	if c == nil {
		t.Fatal("expected active TextInputClient")
	}
	initSel := c.Selection().Range
	if initSel.Start != initSel.End || initSel.Start <= len("first line text\n") {
		t.Fatalf("initial tap expected caret on second line, got %+v", initSel)
	}
	cb, _, ok := c.BoundsForRange(platform.TextRange{Start: initSel.Start, End: initSel.Start})
	if !ok {
		t.Fatal("expected caret bounds")
	}

	// Grab directly on the caret and drag up-left onto the first line.
	caretPt := Point{float32(cb.X), float32(cb.Y + cb.H/2)}
	targetLine1 := Point{r.X + 24, r.Y + 12}
	tt.FingerDown(caretPt)
	tt.FingerMove(Point{caretPt.X - 16, caretPt.Y})
	if _, ok := tt.Magnifier(); !ok {
		t.Fatal("expected magnifier while directly dragging caret horizontally")
	}
	midSel := c.Selection().Range
	if midSel.Start != midSel.End {
		t.Fatalf("direct caret drag created a selection %+v instead of moving caret", midSel)
	}
	tt.FingerMove(targetLine1)
	upSel := c.Selection().Range
	if upSel.Start != upSel.End || upSel.Start >= len("first line text") {
		t.Fatalf("direct caret drag vertically did not reach first line: %+v", upSel)
	}
	tt.FingerUp(targetLine1)
	tt.Frame()
	if _, ok := tt.Magnifier(); ok {
		t.Error("magnifier stayed visible after releasing direct caret drag")
	}
	if menu, _ := tt.EditMenu(); menu != nil {
		t.Errorf("releasing direct caret drag should not pop edit menu, got %q", menu)
	}

	// A tap right on the new caret without dragging still pops the edit menu.
	cb2, _, ok := c.BoundsForRange(platform.TextRange{Start: upSel.Start, End: upSel.Start})
	if !ok {
		t.Fatal("expected updated caret bounds")
	}
	tapCaret := Point{float32(cb2.X), float32(cb2.Y + cb2.H/2)}
	tt.FingerDown(tapCaret)
	tt.Advance(30 * time.Millisecond)
	tt.FingerUp(tapCaret)
	tt.Advance(16 * time.Millisecond)
	if menu, _ := tt.EditMenu(); !slices.Contains(menu, "selectAll") {
		t.Errorf("tap on caret without drag should still show edit menu, got %q", menu)
	}
}

// TestTouchIOSLongPressShowsEditMenuForPasteAndAutoFill verifies that on iOS,
// a stationary long-press inside an editable input pops the native edit menu
// on release (enabling Paste and iOS AutoFill for Contacts/Passwords/Scan Text),
// whether the input is empty or non-empty and even when the clipboard is empty.
func TestTouchIOSLongPressShowsEditMenuForPasteAndAutoFill(t *testing.T) {
	t.Run("empty-input-empty-clipboard", func(t *testing.T) {
		withOverscroll(t, overscrollBounce)
		v := NewSignal("")
		tt := NewTester(func() {
			TextInput(v).Label("Field").Style(style.Width(240), style.Height(40))
		}, 300, 100)
		defer tt.Close()
		tt.Frame()
		r := box(t, tt, "Field")
		pt := Point{r.X + 20, r.Y + r.H/2}
		tt.FingerDown(pt)
		tt.Advance(600 * time.Millisecond)
		if _, ok := tt.Magnifier(); !ok {
			t.Errorf("expected magnifier while holding empty input")
		}
		tt.FingerUp(pt)
		tt.Frame()
		if !tt.Focused("Field") {
			t.Fatalf("expected Field to be focused after long press")
		}
		if _, ok := tt.Magnifier(); ok {
			t.Errorf("magnifier stayed visible after lift")
		}
		if menu, _ := tt.EditMenu(); menu == nil {
			t.Errorf("stationary long press on empty iOS input should open edit menu for AutoFill, got nil")
		}
	})

	t.Run("empty-input-with-clipboard", func(t *testing.T) {
		withOverscroll(t, overscrollBounce)
		v := NewSignal("")
		tt := NewTester(func() {
			TextInput(v).Label("Field").Style(style.Width(240), style.Height(40))
		}, 300, 100)
		defer tt.Close()
		tt.h.clipboard().WriteText("clip-payload")
		tt.Frame()
		r := box(t, tt, "Field")
		pt := Point{r.X + 20, r.Y + r.H/2}
		tt.FingerDown(pt)
		tt.Advance(600 * time.Millisecond)
		tt.FingerUp(pt)
		tt.Frame()
		if menu, _ := tt.EditMenu(); !slices.Contains(menu, "paste") {
			t.Errorf("stationary long press with clipboard text: edit menu = %q, want paste", menu)
		}
	})

	t.Run("non-empty-stationary-hold", func(t *testing.T) {
		withOverscroll(t, overscrollBounce)
		v := NewSignal("alpha beta gamma")
		tt := NewTester(func() {
			TextArea(v).Label("Area").Style(style.Width(300), style.Height(100))
		}, 340, 140)
		defer tt.Close()
		tt.h.clipboard().WriteText("clip-payload")
		tt.Frame()
		r := box(t, tt, "Area")
		pt := Point{r.X + 40, r.Y + 14}
		tt.FingerDown(pt)
		tt.Advance(600 * time.Millisecond)
		if _, ok := tt.Magnifier(); !ok {
			t.Errorf("expected magnifier during long press")
		}
		tt.FingerUp(pt)
		tt.Frame()
		if _, ok := tt.Magnifier(); ok {
			t.Errorf("magnifier stayed after lift")
		}
		if a, b := selected(tt); a != b {
			t.Fatalf("stationary long press should keep caret un-selected, got %d..%d", a, b)
		}
		menu, _ := tt.EditMenu()
		if !slices.Contains(menu, "paste") || !slices.Contains(menu, "selectAll") {
			t.Errorf("stationary long press on non-empty iOS input: edit menu = %q, want paste & selectAll", menu)
		}
	})

	t.Run("password-input-long-press", func(t *testing.T) {
		withOverscroll(t, overscrollBounce)
		v := NewSignal("")
		tt := NewTester(func() {
			TextInput(v).Password(true).Label("Pass").Style(style.Width(240), style.Height(40))
		}, 300, 100)
		defer tt.Close()
		tt.Frame()
		r := box(t, tt, "Pass")
		pt := Point{r.X + 20, r.Y + r.H/2}
		tt.FingerDown(pt)
		tt.Advance(600 * time.Millisecond)
		tt.FingerUp(pt)
		tt.Frame()
		if !tt.Focused("Pass") {
			t.Fatalf("expected Pass focused after long press")
		}
		if menu, _ := tt.EditMenu(); menu == nil {
			t.Errorf("long press on iOS password input should open edit menu for AutoFill/Paste, got nil")
		}
	})
}

// TestTouchMagnifierCaretTracksActiveSelection verifies that ShowMagnifier
// always reports the live caret/handle rect in window coordinates across
// read-only Selectable containers, standalone Selectable texts, and multiline
// editable inputs (including unfocused long-press and dragging handleStart vs
// handleEnd) so iOS UITextLoupeSession never snaps to a zero or stale caret.
func TestTouchMagnifierCaretTracksActiveSelection(t *testing.T) {
	t.Run("selectable-container", func(t *testing.T) {
		withOverscroll(t, overscrollBounce)
		tt := NewTester(func() {
			Column().Selectable().Style(style.Padding(40), style.Gap(12)).Children(func() {
				Text("alpha beta gamma delta").Style(style.Width(280))
				Text("epsilon zeta eta theta").Style(style.Width(280))
			})
		}, 360, 260)
		defer tt.Close()
		tt.Frame()

		r1, ok := tt.Find("alpha beta gamma delta")
		if !ok {
			t.Fatal("line 1 not found")
		}
		r2, ok := tt.Find("epsilon zeta eta theta")
		if !ok {
			t.Fatal("line 2 not found")
		}
		// Hold-drag across line 2 to select words.
		from := Point{r2.X + 60, r2.Y + r2.H/2}
		to := Point{r2.X + 160, r2.Y + r2.H/2}
		tt.FingerDown(from)
		tt.Advance(600 * time.Millisecond)
		tt.FingerMove(to)
		caretHold, ok := tt.MagnifierCaret()
		if !ok {
			t.Fatal("selectable container hold-drag: expected non-empty MagnifierCaret")
		}
		if caretHold.Y < r2.Y-4 || caretHold.Y > r2.Y+r2.H+4 || caretHold.X < r2.X {
			t.Fatalf("selectable container hold-drag: MagnifierCaret %v outside line 2 %v", caretHold, r2)
		}
		tt.FingerUp(to)
		tt.Frame()

		// Drag start handle up into line 1: MagnifierCaret must follow start handle on line 1.
		f := tt.e.touch.(*fingers)
		ends, ok := f.scopeEnds()
		if !ok {
			t.Fatal("expected visible scope selection handles")
		}
		startPt := Point{float32(ends.start.X), float32(ends.start.Y - 4)}
		dragUp := Point{r1.X + 20, r1.Y + r1.H/2 + 12}
		tt.FingerDown(startPt)
		tt.FingerMove(dragUp)
		caretStart, ok := tt.MagnifierCaret()
		if !ok {
			t.Fatal("selectable container handleStart drag: expected non-empty MagnifierCaret")
		}
		if caretStart.Y < r1.Y-4 || caretStart.Y > r1.Y+r1.H+4 {
			t.Fatalf("selectable container handleStart drag: MagnifierCaret %v not on line 1 %v", caretStart, r1)
		}
		tt.FingerUp(dragUp)
		tt.Frame()

		// Drag end handle on line 2: MagnifierCaret must follow end handle on line 2.
		ends, ok = f.scopeEnds()
		if !ok {
			t.Fatal("expected scope handles after handleStart drag")
		}
		endPt := Point{float32(ends.end.X), float32(ends.end.Y + ends.end.H + 4)}
		dragRight := Point{r2.X + 220, r2.Y + r2.H/2 + 12}
		tt.FingerDown(endPt)
		tt.FingerMove(dragRight)
		caretEnd, ok := tt.MagnifierCaret()
		if !ok {
			t.Fatal("selectable container handleEnd drag: expected non-empty MagnifierCaret")
		}
		if caretEnd.Y < r2.Y-4 || caretEnd.Y > r2.Y+r2.H+4 {
			t.Fatalf("selectable container handleEnd drag: MagnifierCaret %v not on line 2 %v", caretEnd, r2)
		}
		tt.FingerUp(dragRight)
	})

	t.Run("standalone-selectable-text", func(t *testing.T) {
		withOverscroll(t, overscrollBounce)
		tt := NewTester(func() {
			Column().Style(style.Padding(40)).Children(func() {
				Text("one two three four").Selectable().Style(style.Width(260))
			})
		}, 340, 180)
		defer tt.Close()
		tt.Frame()

		r, ok := tt.Find("one two three four")
		if !ok {
			t.Fatal("standalone text not found")
		}
		from := Point{r.X + 12, r.Y + r.H/2}
		to := Point{r.X + 110, r.Y + r.H/2}
		tt.FingerDown(from)
		tt.Advance(600 * time.Millisecond)
		tt.FingerMove(to)
		cr, ok := tt.MagnifierCaret()
		if !ok {
			t.Fatal("standalone Selectable text hold-drag: expected non-empty MagnifierCaret")
		}
		if cr.Y < r.Y-4 || cr.Y > r.Y+r.H+4 || cr.X < r.X {
			t.Fatalf("standalone Selectable text hold-drag: MagnifierCaret %v outside %v", cr, r)
		}
		tt.FingerUp(to)
	})

	t.Run("editable-multiline-handles", func(t *testing.T) {
		withOverscroll(t, overscrollBounce)
		v := NewSignal("first line words\nsecond line words\nthird line words")
		tt := NewTester(func() {
			Column().Style(style.Padding(40)).Children(func() {
				TextArea(v).Label("Editor").Style(style.Width(260), style.Height(140))
			})
		}, 340, 240)
		defer tt.Close()
		tt.Frame()

		r := box(t, tt, "Editor")
		// 1. Long-press directly on line 3 while unfocused: MagnifierCaret must be
		// immediately on line 3 (never zero/top-left).
		line3Pt := Point{r.X + 60, r.Y + 56}
		tt.FingerDown(line3Pt)
		tt.Advance(600 * time.Millisecond)
		crHold, ok := tt.MagnifierCaret()
		if !ok {
			t.Fatal("unfocused editable long-press: expected non-empty MagnifierCaret")
		}
		if crHold.Y < r.Y+30 || crHold.Y > r.Y+r.H {
			t.Fatalf("unfocused editable long-press: MagnifierCaret %v not on line 3 inside %v", crHold, r)
		}
		tt.FingerUp(line3Pt)
		tt.Frame()

		// 2. Select across line 1..line 3 and drag handleStart on line 1:
		// MagnifierCaret must stay on line 1 (sel.Start), not line 3 (sel.End).
		f := tt.e.touch.(*fingers)
		c, ok := f.textClient()
		if !ok {
			t.Fatal("expected focused textClient")
		}
		c.setSelection(platform.TextRange{Start: 6, End: len(v.Peek()) - 2})
		tt.Frame()
		_, ends, _, ok := f.inputHandles()
		if !ok {
			t.Fatal("expected visible input handles")
		}
		startHandle := Point{float32(ends.start.X), float32(ends.start.Y - 4)}
		dragLeft := Point{r.X + 14, float32(ends.start.Y) + 12}
		tt.FingerDown(startHandle)
		tt.FingerMove(dragLeft)
		crStart, ok := tt.MagnifierCaret()
		if !ok {
			t.Fatal("editable handleStart drag: expected non-empty MagnifierCaret")
		}
		if crStart.Y >= float32(ends.end.Y)-4 {
			t.Fatalf("editable handleStart drag: MagnifierCaret %v jumped toward end handle %v", crStart, ends.end)
		}
		tt.FingerUp(dragLeft)
	})
}
