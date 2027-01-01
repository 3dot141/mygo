package mobile

import (
	"math"
	"testing"

	"github.com/egoist/mygo/internal/mobile/wire"
	"github.com/egoist/mygo/internal/platform"
)

func newTestTouchSurface() (*surface, *surfaceEvents) {
	ev := &surfaceEvents{}
	w := &window{h: ev, b: &Backend{}}
	return newSurface(w), ev
}

func approxEqual(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func TestTouchPinchReportsMidpointDeltaAndAnchorsHeldFinger(t *testing.T) {
	s, ev := newTestTouchSurface()

	// Finger 1 holds still at (100, 100); finger 2 lands at (160, 100) and stretches to (220, 100).
	s.touch(&wire.TouchEvent{Pointer: 1, Phase: "down", Kind: "touch", X: 100, Y: 100, Time: 1.0})
	s.touch(&wire.TouchEvent{Pointer: 2, Phase: "down", Kind: "touch", X: 160, Y: 100, Time: 1.01})
	s.touch(&wire.TouchEvent{Pointer: 2, Phase: "move", Kind: "touch", X: 220, Y: 100, Time: 1.02})

	var zooms []platform.SurfaceEvent
	for _, e := range ev.events {
		if e.Kind == platform.PointerZoom {
			zooms = append(zooms, e)
		}
	}
	if len(zooms) != 1 {
		t.Fatalf("expected 1 PointerZoom event, got %d (%+v)", len(zooms), zooms)
	}
	z := zooms[0]
	if !approxEqual(z.X, 160, 1e-6) || !approxEqual(z.Y, 100, 1e-6) {
		t.Fatalf("midpoint = (%v, %v), want (160, 100)", z.X, z.Y)
	}
	if !approxEqual(z.DX, 30, 1e-6) || !approxEqual(z.DY, 0, 1e-6) {
		t.Fatalf("midpoint delta = (%v, %v), want (30, 0)", z.DX, z.DY)
	}
	if !approxEqual(z.Scale, 2.0, 1e-6) {
		t.Fatalf("scale = %v, want 2.0", z.Scale)
	}

	// Two-finger pan with constant spread: both fingers shift (+20, +15) in sequence.
	ev.events = nil
	s.touch(&wire.TouchEvent{Pointer: 1, Phase: "move", Kind: "touch", X: 120, Y: 115, Time: 1.03})
	s.touch(&wire.TouchEvent{Pointer: 2, Phase: "move", Kind: "touch", X: 240, Y: 115, Time: 1.03})

	var totalDX, totalDY float64
	totalScale := 1.0
	for _, e := range ev.events {
		if e.Kind == platform.PointerZoom {
			totalDX += e.DX
			totalDY += e.DY
			totalScale *= e.Scale
		}
	}
	if !approxEqual(totalDX, 20, 1e-6) || !approxEqual(totalDY, 15, 1e-6) || !approxEqual(totalScale, 1.0, 1e-6) {
		t.Fatalf("two-finger pan accumulated dx=%v dy=%v scale=%v, want dx=20 dy=15 scale=1", totalDX, totalDY, totalScale)
	}
}

func TestTouchPinchLiftOneFingerResumesDragWithoutStrayTap(t *testing.T) {
	t.Run("normal two-finger release does not synthesize tap", func(t *testing.T) {
		s, ev := newTestTouchSurface()
		s.touch(&wire.TouchEvent{Pointer: 1, Phase: "down", Kind: "touch", X: 100, Y: 100, Time: 1.0})
		s.touch(&wire.TouchEvent{Pointer: 2, Phase: "down", Kind: "touch", X: 200, Y: 100, Time: 1.01})
		s.touch(&wire.TouchEvent{Pointer: 2, Phase: "move", Kind: "touch", X: 260, Y: 100, Time: 1.02})
		ev.events = nil

		// Lift finger 2, then lift finger 1 with slight jitter (< TouchSlop).
		s.touch(&wire.TouchEvent{Pointer: 2, Phase: "up", Kind: "touch", X: 260, Y: 100, Time: 1.05})
		s.touch(&wire.TouchEvent{Pointer: 1, Phase: "move", Kind: "touch", X: 102, Y: 101, Time: 1.06})
		s.touch(&wire.TouchEvent{Pointer: 1, Phase: "up", Kind: "touch", X: 102, Y: 101, Time: 1.07})

		for _, e := range ev.events {
			if e.Kind == platform.PointerDown || e.Kind == platform.PointerUp {
				t.Fatalf("normal pinch release must not synthesize %v, events=%+v", e.Kind, ev.events)
			}
		}
	})

	t.Run("lifting one finger and dragging past slop resumes single-finger pan", func(t *testing.T) {
		s, ev := newTestTouchSurface()
		s.touch(&wire.TouchEvent{Pointer: 1, Phase: "down", Kind: "touch", X: 100, Y: 100, Time: 1.0})
		s.touch(&wire.TouchEvent{Pointer: 2, Phase: "down", Kind: "touch", X: 200, Y: 100, Time: 1.01})
		s.touch(&wire.TouchEvent{Pointer: 2, Phase: "move", Kind: "touch", X: 260, Y: 100, Time: 1.02})
		ev.events = nil

		// Lift finger 2, then drag finger 1 smoothly past TouchSlop.
		s.touch(&wire.TouchEvent{Pointer: 2, Phase: "up", Kind: "touch", X: 260, Y: 100, Time: 1.05})
		s.touch(&wire.TouchEvent{Pointer: 1, Phase: "move", Kind: "touch", X: 130, Y: 110, Time: 1.06})
		s.touch(&wire.TouchEvent{Pointer: 1, Phase: "up", Kind: "touch", X: 130, Y: 110, Time: 1.08})

		var sawDown, sawMove, sawUp bool
		for _, e := range ev.events {
			switch e.Kind {
			case platform.PointerDown:
				sawDown = true
				if e.Clicks != 0 || e.X != 100 || e.Y != 100 {
					t.Fatalf("unexpected resumed PointerDown: %+v", e)
				}
			case platform.PointerMove:
				if sawDown && e.X == 130 && e.Y == 110 {
					sawMove = true
				}
			case platform.PointerUp:
				if sawDown {
					sawUp = true
				}
			}
		}
		if !sawDown || !sawMove || !sawUp {
			t.Fatalf("expected resumed drag PointerDown->PointerMove->PointerUp, got events=%+v", ev.events)
		}
	})
}
