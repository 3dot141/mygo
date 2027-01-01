package mobile

import (
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestZoomableInScroll(t *testing.T) {
	z := ui.NewSignal(Zoom{Scale: 2})
	scroll := ui.NewScrollState()
	tt := ui.NewTester(func() {
		ui.ScrollView().TrackScroll(scroll).Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			Zoomable(z, ZoomOptions{}, func() {}).Style(style.Width(style.Fill), style.Height(400), style.NoShrink(true))
			ui.Box().Style(style.Width(style.Fill), style.Height(600), style.NoShrink(true))
		})
	}, 200, 400)
	defer tt.Close()

	swipe(tt, ui.Point{X: 100, Y: 300}, ui.Point{X: 100, Y: 200})
	if v := z.Peek(); v.Y > -50 {
		t.Errorf("a finger going up dragged the content to %+v", v)
	}
	if scroll.Y() != 0 {
		t.Errorf("dragging the zoomed content scrolled %v", scroll.Y())
	}

	z.Set(Zoom{})
	scroll.ScrollTo(0, 0)
	tt.Frame()
	swipe(tt, ui.Point{X: 100, Y: 300}, ui.Point{X: 100, Y: 200})
	if scroll.Y() <= 0 {
		t.Errorf("a swipe over the unzoomed content scrolled %v", scroll.Y())
	}
	if v := z.Peek(); v != (Zoom{}) {
		t.Errorf("a swipe over the unzoomed content moved it to %+v", v)
	}
}

func TestZoomablePinchAnchoredToHeldFingerAndTwoFingerPan(t *testing.T) {
	z := ui.NewSignal(Zoom{Scale: 1})
	tt := ui.NewTester(func() {
		Zoomable(z, ZoomOptions{Min: 1, Max: 4}, func() {
			ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill)).Label("photo")
		}).Style(style.Width(style.Fill), style.Height(style.Fill))
	}, 400, 400)
	defer tt.Close()

	// Finger 1 holds (100, 100), finger 2 moves from (200, 200) to (300, 300):
	// midpoint shifts (150,150) -> (200,200), dx=+50, dy=+50, scale=2.0.
	tt.PinchPan(ui.Point{X: 200, Y: 200}, 50, 50, 2.0)
	tt.Frame()

	v := z.Peek()
	if v.Scale != 2.0 || v.X != 100 || v.Y != 100 {
		t.Fatalf("held-finger pinch: got %+v, want Scale=2 X=100 Y=100", v)
	}
	// Verify photo screen rect keeps finger 1's normalized content point (0.25, 0.25) at (100, 100)
	// and finger 2's normalized content point (0.50, 0.50) at (300, 300).
	r, ok := tt.Find("photo")
	if !ok {
		t.Fatal("expected photo box")
	}
	u1 := (100 - r.X) / r.W
	v1 := (100 - r.Y) / r.H
	u2 := (300 - r.X) / r.W
	v2 := (300 - r.Y) / r.H
	if u1 < 0.249 || u1 > 0.251 || v1 < 0.249 || v1 > 0.251 {
		t.Fatalf("finger 1 drifted: normalized=(%.4f, %.4f), want (0.25, 0.25); rect=%+v", u1, v1, r)
	}
	if u2 < 0.499 || u2 > 0.501 || v2 < 0.499 || v2 > 0.501 {
		t.Fatalf("finger 2 drifted: normalized=(%.4f, %.4f), want (0.50, 0.50); rect=%+v", u2, v2, r)
	}

	// Pure two-finger pan (scale=1.0, dx=-25, dy=-15) translates smoothly while zoomed.
	tt.PinchPan(ui.Point{X: 175, Y: 185}, -25, -15, 1.0)
	tt.Frame()
	if got := z.Peek(); got.Scale != 2.0 || got.X != 75 || got.Y != 85 {
		t.Fatalf("two-finger pan: got %+v, want Scale=2 X=75 Y=85", got)
	}
}

func TestZoomablePinchOutBelowOneAndDoubleTapRestoresFit(t *testing.T) {
	z := ui.NewSignal(Zoom{Scale: 1})
	tt := ui.NewTester(func() {
		Zoomable(z, ZoomOptions{Min: 0.25, Max: 6, DoubleTap: 2.5}, func() {
			ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill)).Label("photo")
		}).Style(style.Width(style.Fill), style.Height(style.Fill))
	}, 400, 400)
	defer tt.Close()

	// Pinch inward from 1.0x shrinks below 1.0x and stays centered.
	tt.PinchPan(ui.Point{X: 140, Y: 160}, 10, -10, 0.5)
	tt.Frame()
	if got := z.Peek(); got.Scale != 0.5 || got.X != 0 || got.Y != 0 {
		t.Fatalf("pinch below 1.0x: got %+v, want Scale=0.5 X=0 Y=0", got)
	}

	// Pinch further inward clamps cleanly at Min (0.25).
	tt.PinchPan(ui.Point{X: 200, Y: 200}, 0, 0, 0.2)
	tt.Frame()
	if got := z.Peek(); got.Scale != 0.25 || got.X != 0 || got.Y != 0 {
		t.Fatalf("pinch past min: got %+v, want Scale=0.25 X=0 Y=0", got)
	}

	// Double-tap from shrunk (<1.0x) restores 1.0x instead of clamping to Min.
	tt.PressButton(ui.Point{X: 200, Y: 200}, 0, 2)
	tt.ReleaseButton(ui.Point{X: 200, Y: 200}, 0)
	tt.Frame()
	if got := z.Peek(); got.Scale != 1.0 || got.X != 0 || got.Y != 0 {
		t.Fatalf("double-tap from 0.25x: got %+v, want Scale=1.0 X=0 Y=0", got)
	}

	// Double-tap at 1.0x zooms in to DoubleTap (2.5x), and a second double-tap returns to 1.0x.
	tt.PressButton(ui.Point{X: 200, Y: 200}, 0, 2)
	tt.ReleaseButton(ui.Point{X: 200, Y: 200}, 0)
	tt.Frame()
	if got := z.Peek(); got.Scale != 2.5 {
		t.Fatalf("double-tap from 1.0x: got %+v, want Scale=2.5", got)
	}
	tt.PressButton(ui.Point{X: 200, Y: 200}, 0, 2)
	tt.ReleaseButton(ui.Point{X: 200, Y: 200}, 0)
	tt.Frame()
	if got := z.Peek(); got.Scale != 1.0 || got.X != 0 || got.Y != 0 {
		t.Fatalf("double-tap from 2.5x: got %+v, want Scale=1.0 X=0 Y=0", got)
	}
}
