package mobile

import (
	"testing"

	"github.com/egoist/mygo/internal/mobile/wire"
	"github.com/egoist/mygo/internal/platform"
)

func TestMobileSurfaceMultiTapToleranceAndDragReset(t *testing.T) {
	handler := &surfaceEvents{}
	s := newSurface(&window{h: handler})

	tap := func(x, y, at float64) {
		s.touch(&wire.TouchEvent{Pointer: 1, Phase: "down", Kind: "touch", X: x, Y: y, Time: at})
		s.touch(&wire.TouchEvent{Pointer: 1, Phase: "up", Kind: "touch", X: x, Y: y, Time: at + 0.04})
	}
	// Three rapid taps within 350ms and 44pt drift -> progressive Clicks 1, 2, 3.
	tap(100, 100, 1.00)
	tap(130, 110, 1.32) // 31.6pt drift, 0.28s after tap1 up -> Clicks=2
	tap(112, 104, 1.66) // 19.0pt drift, 0.30s after tap2 up -> Clicks=3

	var downClicks []int
	for _, ev := range handler.events {
		if ev.Kind == platform.PointerDown {
			downClicks = append(downClicks, ev.Clicks)
		}
	}
	if len(downClicks) != 3 || downClicks[0] != 1 || downClicks[1] != 2 || downClicks[2] != 3 {
		t.Fatalf("progressive triple tap clicks = %v, want [1 2 3]", downClicks)
	}

	// A drag followed immediately by a tap must reset tap count to 1.
	handler.events = nil
	s.touch(&wire.TouchEvent{Pointer: 1, Phase: "down", Kind: "touch", X: 100, Y: 200, Time: 5.00})
	s.touch(&wire.TouchEvent{Pointer: 1, Phase: "move", Kind: "touch", X: 100, Y: 240, Time: 5.05})
	s.touch(&wire.TouchEvent{Pointer: 1, Phase: "up", Kind: "touch", X: 100, Y: 240, Time: 5.08})
	tap(100, 240, 5.18)

	downClicks = nil
	for _, ev := range handler.events {
		if ev.Kind == platform.PointerDown {
			downClicks = append(downClicks, ev.Clicks)
		}
	}
	if len(downClicks) != 2 || downClicks[1] != 1 {
		t.Fatalf("tap after drag clicks = %v, want second down Clicks=1", downClicks)
	}
}
