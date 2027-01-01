package editor

import (
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestDiffUnifiedTapExtendAndCrossSideDragSelection(t *testing.T) {
	oldSrc := "ctx0\nold1\nold2\nctx3\nctx4\n"
	newSrc := "ctx0\nnew1\nnew2\nctx3\nctx4\n"
	d := &DiffState{
		Old:                NewBuffer(oldSrc),
		New:                NewBuffer(newSrc),
		Layout:             DiffUnified,
		ExpandUnchanged:    true,
		LineSelection:      true,
		TapExtendSelection: true,
	}
	tt := newTester(func() { DiffView(d).Style(fillStyle) }, 390, 400)
	tt.Frame()
	tt.Frame()

	ed := &d.eds[1]
	x := ed.root.Bounds().X + 10
	atOld := func(line int) ui.Point {
		return ui.Point{X: x, Y: float32(d.LineTop(DiffOld, line)-d.ScrollY()) + ed.view.lineHeight/2}
	}
	atNew := func(line int) ui.Point {
		return ui.Point{X: x, Y: float32(d.LineTop(DiffNew, line)-d.ScrollY()) + ed.view.lineHeight/2}
	}

	// 1. Tap deleted line old1 (DiffOld, 1) -> single line selected
	p1 := atOld(1)
	tt.FingerDown(p1)
	tt.FingerUp(p1)
	tt.Frame()
	got := d.SelectedUnifiedLines()
	if len(got) != 1 || got[0] != (DiffUnifiedLine{Side: DiffOld, Line: 1}) {
		t.Fatalf("after tapping old1, SelectedUnifiedLines = %+v", got)
	}

	// 2. Tap added line new2 (DiffNew, 2) without Shift -> extends across deleted old1, old2 + added new1, new2!
	p2 := atNew(2)
	tt.FingerDown(p2)
	tt.FingerUp(p2)
	tt.Frame()
	got = d.SelectedUnifiedLines()
	want := []DiffUnifiedLine{
		{Side: DiffOld, Line: 1},
		{Side: DiffOld, Line: 2},
		{Side: DiffNew, Line: 1},
		{Side: DiffNew, Line: 2},
	}
	if len(got) != len(want) {
		t.Fatalf("after tap-extend across -/+, got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("idx %d: got %+v, want %+v (all=%+v)", i, got[i], want[i], got)
		}
	}
	if !d.lineSelected(DiffOld, 2) || !d.lineSelected(DiffNew, 1) {
		t.Fatalf("expected intermediate deleted/added lines painted selected")
	}

	// 3. Clear & finger-drag vertically from old2 down into ctx3 across sides
	d.SetSelectedLines(DiffLineRange{}, false)
	tt.Frame()
	a, b := atOld(2), atNew(3)
	tt.FingerDown(a)
	for i := float32(1); i <= 8; i++ {
		tt.Advance(16 * time.Millisecond)
		tt.FingerMove(ui.Point{X: x, Y: a.Y + (b.Y-a.Y)*i/8})
	}
	tt.FingerUp(b)
	tt.Frame()
	got = d.SelectedUnifiedLines()
	wantDrag := []DiffUnifiedLine{
		{Side: DiffOld, Line: 2},
		{Side: DiffNew, Line: 1},
		{Side: DiffNew, Line: 2},
		{Side: DiffNew, Line: 3},
	}
	if len(got) != len(wantDrag) {
		t.Fatalf("after cross-side finger drag, got %+v, want %+v", got, wantDrag)
	}
	for i := range wantDrag {
		if got[i] != wantDrag[i] {
			t.Fatalf("drag idx %d: got %+v, want %+v", i, got[i], wantDrag[i])
		}
	}
}

func TestDiffGutterYieldsHorizontalEdgeSwipeWhileKeepingVerticalDrag(t *testing.T) {
	oldSrc := "a\nold1\nb\nc\nd\n"
	newSrc := "a\nnew1\nb\nc\nd\n"
	d := &DiffState{
		Old:                NewBuffer(oldSrc),
		New:                NewBuffer(newSrc),
		Layout:             DiffUnified,
		ExpandUnchanged:    true,
		LineSelection:      true,
		TapExtendSelection: true,
		CompactGutter:      true,
	}
	swiped := false
	tt := newTester(func() {
		ui.Box().Style(fillStyle).DragAxisWhere(func(x, y float32) bool {
			return x <= 16
		}, style.Horizontal).OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerMove {
				swiped = true
			}
		}).Children(func() {
			DiffView(d).Style(fillStyle)
		})
	}, 390, 400)
	tt.Frame()
	tt.Frame()

	ed := &d.eds[1]
	at := func(line int) ui.Point {
		return ui.Point{X: 8, Y: float32(d.LineTop(DiffNew, line)-d.ScrollY()) + ed.view.lineHeight/2}
	}

	// 1. Horizontal right-swipe starting at x=8 over gutter triggers parent edge swipe and cancels stray selection!
	start := at(0)
	tt.FingerDown(start)
	tt.Advance(16 * time.Millisecond)
	tt.FingerMove(ui.Point{X: 140, Y: start.Y})
	tt.Advance(16 * time.Millisecond)
	tt.FingerUp(ui.Point{X: 140, Y: start.Y})
	tt.Frame()
	if !swiped {
		t.Fatal("expected horizontal right-swipe at x=8 over gutter to trigger DragAxisWhere parent")
	}
	if _, ok := d.SelectedLines(); ok {
		t.Fatal("expected canceled gutter press after horizontal swipe takeover not to leave stray selection")
	}

	// 2. Vertical drag starting at x=8 over gutter selects multiple lines without triggering horizontal swipe!
	swiped = false
	a, b := at(0), at(3)
	tt.FingerDown(a)
	for i := float32(1); i <= 6; i++ {
		tt.Advance(16 * time.Millisecond)
		tt.FingerMove(ui.Point{X: 8, Y: a.Y + (b.Y-a.Y)*i/6})
	}
	tt.FingerUp(b)
	tt.Frame()
	if swiped {
		t.Fatal("expected vertical drag at x=8 over gutter NOT to trigger horizontal swipe")
	}
	if got := d.SelectedUnifiedLines(); len(got) < 3 {
		t.Fatalf("expected multi-line selection from x=8 vertical drag, got %+v", got)
	}
}
