package ui

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/internal/platform"
	"github.com/egoist/mygo/internal/scene"
	"github.com/egoist/mygo/style"
)

// asyncIOSHost mirrors iOS SurfaceWindow + internal/mobile/surface.go:
// RequestFrame crosses the wire asynchronously to the main thread after the
// current RunLoop tick, while touchesMoved and CADisplayLink.tick execute in
// the same VSync turn on the main thread before Go drains its queue.
type asyncIOSHost struct {
	*testHost
	// Go-side surface.pending (cleared when Event.frame starts).
	pending bool
	// Wire messages queued from Go to UIKit main thread (drained after Go handles events).
	wireRequests int
	// UIKit main-thread CADisplayLink state.
	frameWanted bool
	paused      bool

	presented    int
	missedVSyncs int
	pauses       int
}

func (h *asyncIOSHost) frameAhead() bool { return true }

func (h *asyncIOSHost) requestFrame() {
	if h.pending {
		return
	}
	h.pending = true
	h.wireRequests++
	h.testHost.requestFrame()
}

func (h *asyncIOSHost) present(s *scene.Scene) {
	h.presented++
	h.testHost.present(s)
}

func (h *asyncIOSHost) drainWireToMain() {
	if h.wireRequests > 0 {
		h.wireRequests = 0
		h.frameWanted = true
		h.paused = false
	}
}

// TestRouterSwipeFrameAheadPacing verifies that an interactive swipe-back drag
// keeps the display link armed ahead on every VSync (zero missed refreshes,
// zero display-link pauses), updates page positions without interning
// throwaway styles or re-rendering cached slide layers, and settles cleanly
// idle on both cancel and finish in LTR and RTL.
func TestRouterSwipeFrameAheadPacing(t *testing.T) {
	withOverscroll(t, overscrollBounce)
	for _, tc := range []struct {
		name   string
		rtl    bool
		finish bool
	}{
		{"LTR cancel", false, false},
		{"LTR finish", false, true},
		{"RTL cancel", true, false},
		{"RTL finish", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewRouter("/a")
			r.Transition = PageSlide
			tt := phoneTester(nil, func() {
				dir := LeftToRight
				if tc.rtl {
					dir = RightToLeft
				}
				Box().Direction(dir).Style(fillStyle).Children(func() {
					r.View(func(rt *Route) {
						Text("page " + rt.Path())
						Box().Style(fillStyle)
					})
				})
			}, 400, 800)
			h := &asyncIOSHost{testHost: tt.h, paused: true}
			tt.e.host = h

			r.Push("/a/b")
			tt.Advance(time.Second)
			h.pending, h.wireRequests, h.frameWanted, h.paused = false, 0, false, true

			// Begin edge swipe past touch slop.
			startX := float32(10)
			dir := float32(1)
			if tc.rtl {
				startX = 390
				dir = -1
			}
			tt.e.event(platform.SurfaceEvent{Kind: platform.PointerDown, X: float64(startX), Y: 300, Touch: true, Pointer: platform.PointerTouch, TouchTime: 1.0})
			tt.e.event(platform.SurfaceEvent{Kind: platform.PointerMove, X: float64(startX + 25*dir), Y: 300, Touch: true, Pointer: platform.PointerTouch, TouchTime: 1.008})
			h.drainWireToMain()
			if !h.frameWanted {
				t.Fatal("initial edge swipe did not request a frame")
			}
			h.frameWanted = false
			h.pending = false
			tt.frameAt(tt.now.Add(8333 * time.Microsecond))
			h.drainWireToMain()

			// Steady-state interactive drag back and forth for 60 VSyncs at 120 Hz,
			// with 2 coalesced touch samples per VSync (240 Hz touch digitizer).
			const vsyncs = 60
			h.presented, h.missedVSyncs, h.pauses = 0, 0, 0
			stBefore := tt.Stats()
			grownBefore := tt.e.styles.grown
			touchTime := 1.016
			var lastX float32

			for i := range vsyncs {
				var frac float32
				if tc.finish {
					frac = 0.08 + 0.62*float32(i)/vsyncs
				} else if i < 30 {
					frac = 0.08 + 0.40*float32(i)/30
				} else {
					frac = 0.48 - 0.40*float32(i-30)/30
				}
				xMid := startX + (frac*400-2)*dir
				xEnd := startX + (frac*400)*dir
				lastX = xEnd

				// 1. UIKit main thread: touchesMoved queues coalesced samples to Go,
				//    then CADisplayLink.tick fires in the same VSync before Go drains.
				sendFrame := false
				if !h.frameWanted {
					h.missedVSyncs++
					if !h.paused {
						h.paused = true
						h.pauses++
					}
				} else {
					h.frameWanted = false
					sendFrame = true
				}

				// 2. Go main thread processes queued touches, then queued frame.
				touchTime += 0.004
				tt.e.event(platform.SurfaceEvent{Kind: platform.PointerMove, X: float64(xMid), Y: 300, Touch: true, Pointer: platform.PointerTouch, TouchTime: touchTime})
				touchTime += 0.004333
				tt.e.event(platform.SurfaceEvent{Kind: platform.PointerMove, X: float64(xEnd), Y: 300, Touch: true, Pointer: platform.PointerTouch, TouchTime: touchTime})
				if sendFrame {
					h.pending = false
					tt.frameAt(tt.now.Add(8333 * time.Microsecond))
				}

				// 3. UIKit main thread drains async wire.RequestFrame calls after tick.
				h.drainWireToMain()
			}

			stAfter := tt.Stats()
			grownDelta := tt.e.styles.grown - grownBefore
			t.Logf("%s: presented=%d/%d missedVSyncs=%d displayLinkPauses=%d restyled=%d layers=%d styleGrown=%d",
				tc.name, h.presented, vsyncs, h.missedVSyncs, h.pauses,
				stAfter.Restyled-stBefore.Restyled, stAfter.Layers-stBefore.Layers, grownDelta)

			if h.missedVSyncs != 0 {
				t.Errorf("%s: missed %d/%d VSyncs (displayLinkPauses=%d)", tc.name, h.missedVSyncs, vsyncs, h.pauses)
			}
			if h.pauses != 0 {
				t.Errorf("%s: display link paused %d times during continuous drag", tc.name, h.pauses)
			}
			if d := stAfter.Restyled - stBefore.Restyled; d != 0 {
				t.Errorf("%s: restyled %d times during drag, want 0", tc.name, d)
			}
			if d := stAfter.Layers - stBefore.Layers; d != 0 {
				t.Errorf("%s: re-rendered slide layers %d times during drag, want 0", tc.name, d)
			}
			if grownDelta != 0 {
				t.Errorf("%s: interned %d throwaway styles during drag, want 0", tc.name, grownDelta)
			}

			// Release finger slowly -> cancels or finishes cleanly and settles idle.
			tt.e.event(platform.SurfaceEvent{Kind: platform.PointerUp, X: float64(lastX), Y: 300, Touch: true, Pointer: platform.PointerTouch, TouchTime: touchTime + 0.2})
			tt.Advance(time.Second)
			tt.Frame()
			if tt.Animating() || tt.FrameRequested() {
				t.Errorf("%s: not idle after release: animating=%v frameRequested=%v", tc.name, tt.Animating(), tt.FrameRequested())
			}
			wantPath := "/a/b"
			if tc.finish {
				wantPath = "/a"
			}
			if r.Path() != wantPath {
				t.Errorf("%s: after release at %q, want %q", tc.name, r.Path(), wantPath)
			}
			if got := shownX(tt, "page "+wantPath); got != 0 {
				t.Errorf("%s: settled page at X=%v, want 0", tc.name, got)
			}
		})
	}
}

// TestPredictiveBackCommitSettlesIdle verifies that Android's predictive back
// keeps FrameAhead active during progress and clears cleanly to idle once
// KeyBack commits the pop.
func TestPredictiveBackCommitSettlesIdle(t *testing.T) {
	r := NewRouter("/a")
	r.Transition = PageSlideFade
	tt := swipeTester(r)
	h := &asyncIOSHost{testHost: tt.h, paused: true}
	tt.e.host = h

	r.Push("/a/b")
	tt.Advance(time.Second)

	tt.e.event(platform.SurfaceEvent{Kind: platform.SurfaceBackGesture, Text: "started"})
	tt.e.event(platform.SurfaceEvent{Kind: platform.SurfaceBackGesture, Text: "progress", Scale: 0.5})
	tt.Frame()
	if !tt.FingersMoving() {
		t.Fatal("predictive back progress did not keep fingers moving for FrameAhead")
	}

	// Commit with KeyBack, as Android does when the user completes the gesture.
	tt.e.event(platform.SurfaceEvent{Kind: platform.KeyPressed, Key: platform.KeyBack})
	tt.Advance(time.Second)
	tt.Frame()
	if r.Path() != "/a" {
		t.Fatalf("after predictive back commit: at %q, want /a", r.Path())
	}
	if tt.FingersMoving() || tt.Animating() || tt.FrameRequested() {
		t.Errorf("not idle after predictive back commit: fingers=%v animating=%v requested=%v",
			tt.FingersMoving(), tt.Animating(), tt.FrameRequested())
	}
}

// TestBackGestureUpdateNoStyleChurn verifies that programmatic BackGesture.Update
// moves both pages via paint-time poses without interning styles or restyling.
func TestBackGestureUpdateNoStyleChurn(t *testing.T) {
	r := NewRouter("/a")
	r.Transition = PageSlide
	tt := swipeTester(r)
	r.Push("/a/b")
	tt.Advance(time.Second)

	g := r.BeginBack()
	if g == nil {
		t.Fatal("BeginBack returned nil")
	}
	g.Update(0.05)
	tt.Frame()

	stBefore := tt.Stats()
	grownBefore := tt.e.styles.grown
	for i := 1; i <= 40; i++ {
		g.Update(0.05 + 0.5*float32(i)/40)
		tt.Frame()
	}
	stAfter := tt.Stats()
	if d := stAfter.Restyled - stBefore.Restyled; d != 0 {
		t.Errorf("BackGesture.Update restyled %d times, want 0", d)
	}
	if d := stAfter.Layers - stBefore.Layers; d != 0 {
		t.Errorf("BackGesture.Update re-rendered layers %d times, want 0", d)
	}
	if d := tt.e.styles.grown - grownBefore; d != 0 {
		t.Errorf("BackGesture.Update interned %d styles, want 0", d)
	}
	if x := shownX(tt, "page /a/b"); x < 210 || x > 230 {
		t.Errorf("page /a/b at X=%v after Update(0.55), want ~220", x)
	}
	g.Cancel()
	tt.Advance(time.Second)
	tt.Frame()
	if tt.Animating() || tt.FrameRequested() || shownX(tt, "page /a/b") != 0 {
		t.Errorf("after Cancel: animating=%v requested=%v x=%v", tt.Animating(), tt.FrameRequested(), shownX(tt, "page /a/b"))
	}
}

var testBackdropEffect = &scene.Effect{
	Name:     "test-backdrop",
	Backdrop: true,
}

type testBackdropMaterial struct{}

func (testBackdropMaterial) PaintMaterial(p *Painter, box Rect, radii [4]float32) {
	p.Effect(testBackdropEffect, box, radii, 16, [5][4]float32{})
}

// TestRouterSwipeBackdropSlideLayerCached verifies P0: opaque router pages
// containing backdrop effects (e.g. Liquid Glass blur/glass headers) keep
// their GPU slide layers cached across an entire 120Hz swipe drag without
// flattening or re-rendering per frame, even while child content ticks, and
// without leaking page-internal backdrop effects into the top-level scene.
func TestRouterSwipeBackdropSlideLayerCached(t *testing.T) {
	withOverscroll(t, overscrollBounce)
	r := NewRouter("/a")
	r.Transition = PageSlide
	r.Animation = &Animation{
		Spring: SpringOptions{Duration: 340 * time.Millisecond, Bounce: 0, Precision: 0.08},
	}
	tick := NewSignal(0)
	tt := phoneTester(nil, func() {
		Box().Style(fillStyle).Children(func() {
			r.View(func(rt *Route) {
				Box().Style(fillStyle).Children(func() {
					Text(func() string {
						if rt.Path() == "/a/b" && tick.Get() > 0 {
							return "page /a/b streaming"
						}
						return "page " + rt.Path()
					})
					// Backdrop material simulating GlassScrollEdgeTop / GlassCircleButton.
					Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Height(64)).
						Material(testBackdropMaterial{})
				})
			})
		})
	}, 400, 800)
	defer tt.Close()
	h := &asyncIOSHost{testHost: tt.h, paused: true}
	tt.e.host = h

	r.Push("/a/b")
	tt.Advance(time.Second)
	h.pending, h.wireRequests, h.frameWanted, h.paused = false, 0, false, true

	// Begin edge swipe past slop.
	tt.e.event(platform.SurfaceEvent{Kind: platform.PointerDown, X: 10, Y: 300, Touch: true, Pointer: platform.PointerTouch, TouchTime: 1.0})
	tt.e.event(platform.SurfaceEvent{Kind: platform.PointerMove, X: 36, Y: 300, Touch: true, Pointer: platform.PointerTouch, TouchTime: 1.008})
	h.drainWireToMain()
	h.frameWanted = false
	h.pending = false
	tt.frameAt(tt.now.Add(8333 * time.Microsecond))
	h.drainWireToMain()

	// Both pages must be cached in offscreen slide layers, so the top-level
	// scene contains zero backdrop effects during the drag.
	if got := len(tt.e.prev.Effects); got != 0 {
		t.Fatalf("expected 0 top-level backdrop effects while pages are cached in slide layers, got %d", got)
	}

	const vsyncs = 40
	h.presented, h.missedVSyncs, h.pauses = 0, 0, 0
	stBefore := tt.Stats()
	grownBefore := tt.e.styles.grown
	touchTime := 1.016
	var lastX float32
	for i := range vsyncs {
		// Simulate live streaming updates inside the dragged chat page.
		tick.Set(i + 1)
		lastX = 36 + 240*float32(i)/vsyncs
		sendFrame := h.frameWanted
		h.frameWanted = false
		if !sendFrame {
			h.missedVSyncs++
		}
		touchTime += 0.008333
		tt.e.event(platform.SurfaceEvent{Kind: platform.PointerMove, X: float64(lastX), Y: 300, Touch: true, Pointer: platform.PointerTouch, TouchTime: touchTime})
		if sendFrame {
			h.pending = false
			tt.frameAt(tt.now.Add(8333 * time.Microsecond))
		}
		h.drainWireToMain()
	}

	stAfter := tt.Stats()
	if h.missedVSyncs != 0 {
		t.Errorf("missed %d/%d VSyncs during backdrop-page swipe", h.missedVSyncs, vsyncs)
	}
	if d := stAfter.Layers - stBefore.Layers; d != 0 {
		t.Errorf("re-rendered slide layers %d times during drag (want 0)", d)
	}
	if d := stAfter.Restyled - stBefore.Restyled; d != 0 {
		t.Errorf("restyled %d times during drag (want 0)", d)
	}
	if d := tt.e.styles.grown - grownBefore; d != 0 {
		t.Errorf("interned %d throwaway styles during drag (want 0)", d)
	}
	if got := len(tt.e.prev.Effects); got != 0 {
		t.Errorf("expected 0 top-level backdrop effects at end of drag, got %d", got)
	}

	// Release past halfway -> spring settles cleanly to /a and goes idle.
	tt.e.event(platform.SurfaceEvent{Kind: platform.PointerUp, X: float64(lastX), Y: 300, Touch: true, Pointer: platform.PointerTouch, TouchTime: touchTime + 0.008})
	tt.Advance(time.Second)
	tt.Frame()
	if r.Path() != "/a" {
		t.Fatalf("after swipe release: at %q, want /a", r.Path())
	}
	if tt.Animating() || tt.FrameRequested() {
		t.Errorf("not idle after spring settle: animating=%v requested=%v", tt.Animating(), tt.FrameRequested())
	}
}

// TestHasSlideLayerBlockerHoleStillBlocks ensures OpHole (WebView underlay)
// always blocks slide layers even on opaque pages, while Backdrop effects only
// block when the page lacks an opaque background.
func TestHasSlideLayerBlockerHoleStillBlocks(t *testing.T) {
	backdropScene := &scene.Scene{
		Effects: []scene.EffectOp{{Effect: testBackdropEffect}},
		Ops:     []scene.Op{{Kind: scene.OpEffect, Start: 0}},
	}
	if hasSlideLayerBlocker(backdropScene, true) {
		t.Error("opaque page should allow Backdrop effect inside slide layer")
	}
	if !hasSlideLayerBlocker(backdropScene, false) {
		t.Error("translucent page must still block Backdrop effect inside slide layer")
	}
	holeScene := &scene.Scene{
		Ops: []scene.Op{{Kind: scene.OpHole}},
	}
	if !hasSlideLayerBlocker(holeScene, true) {
		t.Error("OpHole must always block slide layer even on opaque page")
	}
}

// TestRouterSwipeSpringVelocityAndSlopSmoothStart verifies P1: crossing touch
// slop starts smoothly from 0 without snapping forward by slop DIPs, and
// spring settle transitions inherit the finger's release velocity on both
// commit and cancel.
func TestRouterSwipeSpringVelocityAndSlopSmoothStart(t *testing.T) {
	withOverscroll(t, overscrollBounce)
	springAnim := &Animation{
		Spring: SpringOptions{Duration: 340 * time.Millisecond, Bounce: 0, Precision: 0.08},
	}

	// 1. Slop smooth ramp: just past slop (d = 9 with slop = 8) should move ~1.5 DIPs, not snap to 9 DIPs.
	r := NewRouter("/a")
	r.Transition = PageSlide
	r.Animation = springAnim
	tt := swipeTester(r)
	defer tt.Close()
	r.Push("/a/b")
	tt.Advance(time.Second)

	tt.FingerDown(Point{10, 200})
	tt.Advance(8 * time.Millisecond)
	tt.FingerMove(Point{19, 200}) // d = 9, just past slop = 8
	tt.Frame()
	if x := shownX(tt, "page /a/b"); x <= 0 || x > 3 {
		t.Errorf("just past slop (d=9): page snapped to X=%v, want smooth start in (0, 3]", x)
	}
	tt.FingerMove(Point{110, 200}) // d = 100 >= 3*slop -> exact 1:1
	tt.Frame()
	if x := shownX(tt, "page /a/b"); x != 100 {
		t.Errorf("past 3*slop (d=100): page at X=%v, want exact 100", x)
	}
	tt.FingerCancel()
	tt.Advance(time.Second)

	// 2. Spring finish velocity inheritance: fast flick advances further in first 32ms than slow release from same X.
	measureFinish := func(fast bool) float32 {
		rr := NewRouter("/a")
		rr.Transition = PageSlide
		rr.Animation = springAnim
		t2 := swipeTester(rr)
		defer t2.Close()
		rr.Push("/a/b")
		t2.Advance(time.Second)
		t2.FingerDown(Point{10, 200})
		t2.Advance(8 * time.Millisecond)
		t2.FingerMove(Point{40, 200})
		t2.Advance(8 * time.Millisecond)
		if fast {
			t2.FingerMove(Point{110, 200})
			t2.Advance(8 * time.Millisecond)
			t2.FingerMove(Point{170, 200})
			t2.Advance(8 * time.Millisecond)
			t2.FingerMove(Point{230, 200})
			t2.FingerUp(Point{230, 200})
		} else {
			t2.FingerMove(Point{230, 200})
			t2.Advance(250 * time.Millisecond)
			t2.FingerUp(Point{230, 200})
		}
		if rr.Path() != "/a" {
			t.Fatalf("fast=%v: expected pop to /a, got %q", fast, rr.Path())
		}
		t2.Advance(16 * time.Millisecond)
		t2.Advance(16 * time.Millisecond)
		x := shownX(t2, "page /a/b")
		t2.Advance(time.Second)
		t2.Frame()
		if t2.Animating() || t2.FrameRequested() || shownX(t2, "page /a") != 0 {
			t.Errorf("fast=%v: did not settle cleanly: animating=%v requested=%v x=%v",
				fast, t2.Animating(), t2.FrameRequested(), shownX(t2, "page /a"))
		}
		return x
	}
	slowX := measureFinish(false)
	fastX := measureFinish(true)
	if fastX <= slowX+15 {
		t.Errorf("expected fast flick spring settle to inherit momentum: fastX=%v vs slowX=%v", fastX, slowX)
	}

	// 3. Spring cancel velocity inheritance: pushing back toward 0 returns faster in first 32ms than stationary release.
	measureCancel := func(pushBack bool) float32 {
		rr := NewRouter("/a")
		rr.Transition = PageSlide
		rr.Animation = springAnim
		t2 := swipeTester(rr)
		defer t2.Close()
		rr.Push("/a/b")
		t2.Advance(time.Second)
		t2.FingerDown(Point{10, 200})
		t2.Advance(8 * time.Millisecond)
		t2.FingerMove(Point{40, 200})
		t2.Advance(8 * time.Millisecond)
		if pushBack {
			t2.FingerMove(Point{220, 200})
			t2.Advance(8 * time.Millisecond)
			t2.FingerMove(Point{180, 200})
			t2.Advance(8 * time.Millisecond)
			t2.FingerMove(Point{140, 200})
			t2.FingerUp(Point{140, 200})
		} else {
			t2.FingerMove(Point{140, 200})
			t2.Advance(250 * time.Millisecond)
			t2.FingerUp(Point{140, 200})
		}
		if rr.Path() != "/a/b" {
			t.Fatalf("pushBack=%v: expected stay on /a/b, got %q", pushBack, rr.Path())
		}
		t2.Advance(16 * time.Millisecond)
		t2.Advance(16 * time.Millisecond)
		x := shownX(t2, "page /a/b")
		t2.Advance(time.Second)
		t2.Frame()
		if t2.Animating() || t2.FrameRequested() || shownX(t2, "page /a/b") != 0 {
			t.Errorf("pushBack=%v: cancel did not settle cleanly: animating=%v requested=%v x=%v",
				pushBack, t2.Animating(), t2.FrameRequested(), shownX(t2, "page /a/b"))
		}
		return x
	}
	stillCancelX := measureCancel(false)
	pushCancelX := measureCancel(true)
	if pushCancelX >= stillCancelX-15 {
		t.Errorf("expected push-back cancel to inherit return momentum: pushCancelX=%v vs stillCancelX=%v", pushCancelX, stillCancelX)
	}
}

// TestRouterSwipeSkipsInertNativeMenus verifies P2: native menu anchors on the
// inert background page peeking underneath are neither rebuilt nor placed on
// top of the sliding foreground page during an interactive swipe, and reappear
// once the pop settles.
func TestRouterSwipeSkipsInertNativeMenus(t *testing.T) {
	withOverscroll(t, overscrollBounce)
	r := NewRouter("/a")
	r.Transition = PageSlide
	r.Animation = &Animation{
		Spring: SpringOptions{Duration: 340 * time.Millisecond, Bounce: 0, Precision: 0.08},
	}
	ready := NewSignal(false)
	builds := 0
	tt := phoneTester(nil, func() {
		Box().Style(fillStyle).Children(func() {
			Show(ready.Get, func() {
				r.View(func(rt *Route) {
					Box().Style(fillStyle).Children(func() {
						Text("page " + rt.Path())
						if rt.Path() == "/a" {
							Box().Style(style.Position(style.Absolute), style.Top(16), style.Left(340), style.Width(38), style.Height(38)).
								NativeMenu(NativeMenuSpec{
									Appearance: NativeMenuGlassCircle,
									Label:      "选项",
									Symbol:     "ellipsis",
									Build: func() []NativeMenuItem {
										builds++
										return []NativeMenuItem{{Label: "操作"}}
									},
								})
						}
					})
				})
			})
		})
	}, 400, 800)
	defer tt.Close()

	host := &fakeNativeMenuHost{testHost: tt.h}
	tt.e.host = host
	ready.Set(true)
	tt.Frame()
	if builds == 0 || len(host.placed) == 0 || len(host.placed[len(host.placed)-1]) != 1 {
		t.Fatalf("expected initial /a native menu placed: builds=%d placed=%+v", builds, host.placed)
	}

	r.Push("/a/b")
	tt.Advance(time.Second)
	tt.Frame()

	buildsBefore := builds
	placedBefore := len(host.placed)

	tt.FingerDown(Point{10, 300})
	tt.Advance(8 * time.Millisecond)
	for i := 1; i <= 20; i++ {
		tt.FingerMove(Point{10 + float32(i)*12, 300})
		tt.Advance(8 * time.Millisecond)
		tt.Frame()
	}
	if builds != buildsBefore {
		t.Errorf("inert background NativeMenu rebuilt %d times during swipe drag (want 0)", builds-buildsBefore)
	}
	if len(host.placed) != placedBefore {
		t.Errorf("inert background NativeMenu triggered %d wire updates during swipe drag (want 0)", len(host.placed)-placedBefore)
	}

	// Finish swipe -> /a becomes active and its NativeMenu is placed again.
	tt.FingerUp(Point{250, 300})
	tt.Advance(time.Second)
	tt.Frame()
	if r.Path() != "/a" {
		t.Fatalf("expected /a after swipe, got %q", r.Path())
	}
	if len(host.placed) == 0 || len(host.placed[len(host.placed)-1]) != 1 {
		t.Errorf("expected /a NativeMenu to reappear after settle, got %+v", host.placed)
	}
}

// TestRouterPushSlowFirstFramePreservesSmoothSlide verifies that when a newly
// pushed PageSlide route incurs a heavy Frame 1 layout/paint/GPU-bake stall
// (e.g. 600ms), Frame 2 does not swallow the entire 340ms spring in one step
// and teleport straight to x=0; instead, Frame 1's render overrun is excluded
// from Frame 2's elapsed time so the full spring slide plays out smoothly.
func TestRouterPushSlowFirstFramePreservesSmoothSlide(t *testing.T) {
	r := NewRouter("/a")
	r.Transition = PageSlide
	r.Animation = &Animation{
		Spring: SpringOptions{Duration: 340 * time.Millisecond, Bounce: 0, Precision: 0.08},
	}

	var tt *Tester
	stallPending := false
	tt = NewTester(func() {
		Box().Style(fillStyle).Children(func() {
			r.View(func(rt *Route) {
				Box().Style(fillStyle).Children(func() {
					Text("page " + rt.Path())
					if rt.Path() == "/b" {
						Box().Style(style.Width(10), style.Height(10)).Draw(func(*Painter, Rect) {
							if stallPending {
								stallPending = false
								// Simulate a heavy 600ms Frame 1 layout/paint/layer-bake stall.
								tt.now = tt.now.Add(600 * time.Millisecond)
								tt.h.clock = tt.h.clock.Add(600 * time.Millisecond)
							}
						})
					}
				})
			})
		})
	}, 400, 800)
	defer tt.Close()
	tt.Frame()

	stallPending = true
	r.Push("/b")

	// Frame 1 renders with the initial latched step (~16ms) and stalls 600ms during paint.
	tt.Frame()
	if stallPending {
		t.Fatal("expected Frame 1 paint hook to simulate heavy first-frame stall")
	}
	x1 := shownX(tt, "page /b")
	if x1 <= 300 {
		t.Fatalf("Frame 1 of PageSlide should start near right edge, got x=%.1f", x1)
	}

	// Frame 2 arrives one vsync (16ms) after Frame 1 finished presenting.
	// Without post-first-frame overrun latching, dt=616ms would snap straight to x=0.
	tt.now = tt.now.Add(16 * time.Millisecond)
	tt.Frame()
	x2 := shownX(tt, "page /b")
	if !r.Transitioning() {
		t.Fatalf("PageSlide must still be transitioning on Frame 2 after a heavy Frame 1 (x1=%.1f, x2=%.1f)", x1, x2)
	}
	if x2 <= 250 || x2 >= x1 {
		t.Fatalf("Frame 2 should advance smoothly by ~1 frame, not teleport: x1=%.1f -> x2=%.1f", x1, x2)
	}

	// Subsequent 16ms frames glide smoothly to rest at x=0.
	tt.Advance(time.Second)
	tt.Frame()
	if r.Transitioning() {
		t.Fatalf("PageSlide should settle after 1s, still transitioning at x=%.1f", shownX(tt, "page /b"))
	}
	if xf := shownX(tt, "page /b"); xf != 0 {
		t.Fatalf("settled /b should rest at x=0, got x=%.1f", xf)
	}
}

// TestRouterPageSlideFreezesIncomingLayerAndRepaintsOnSettle verifies that
// Router.Push and Router.Back freeze the incoming page's slide layer (matching
// interactive swipe-back) so live signal updates / streaming repaints inside
// the incoming page do not re-bake its full-screen offscreen layer mid-slide,
// and that the latest live state paints fresh as soon as the slide settles.
func TestRouterPageSlideFreezesIncomingLayerAndRepaintsOnSettle(t *testing.T) {
	r := NewRouter("/a")
	r.Transition = PageSlide
	r.Animation = &Animation{
		Spring: SpringOptions{Duration: 340 * time.Millisecond, Bounce: 0, Precision: 0.08},
	}

	tickA := NewSignal(0)
	tickB := NewSignal(0)
	tt := NewTester(func() {
		Box().Style(fillStyle).Children(func() {
			r.View(func(rt *Route) {
				Box().Style(fillStyle, style.Background(style.Hex("#ffffff"))).Children(func() {
					if rt.Path() == "/a" {
						Text(func() string { return fmt.Sprintf("a-%d", tickA.Get()) })
					} else {
						Text(func() string { return fmt.Sprintf("b-%d", tickB.Get()) })
					}
				})
			})
		})
	}, 400, 800)
	defer tt.Close()
	tt.Frame()

	// Push /b: Frame 1 bakes both slide layers once.
	r.Push("/b")
	tt.Frame()
	if !r.Transitioning() {
		t.Fatal("expected /b push to be transitioning after Frame 1")
	}

	layersBefore := tt.Stats().Layers
	for i := 1; i <= 10; i++ {
		tickB.Set(i)
		tt.now = tt.now.Add(16 * time.Millisecond)
		tt.Frame()
	}
	if !r.Transitioning() {
		t.Fatal("expected /b push to still be mid-slide after 160ms")
	}
	if delta := tt.Stats().Layers - layersBefore; delta != 0 {
		t.Fatalf("incoming /b re-baked slide layer %d times mid-slide (want 0)", delta)
	}

	// Settle -> slide layer drops and /b paints the latest live value ("b-10").
	tt.Advance(time.Second)
	tt.Frame()
	if r.Transitioning() {
		t.Fatal("expected /b push to settle after 1s")
	}
	if !tt.HasText("b-10") {
		t.Fatal("expected settled /b to show updated live text b-10")
	}

	// Back to /a: Frame 1 bakes slide layers once; live updates in /a incur 0 mid-slide re-bakes.
	r.Back()
	tt.Frame()
	layersBefore = tt.Stats().Layers
	for i := 1; i <= 10; i++ {
		tickA.Set(i)
		tt.now = tt.now.Add(16 * time.Millisecond)
		tt.Frame()
	}
	if delta := tt.Stats().Layers - layersBefore; delta != 0 {
		t.Fatalf("incoming /a re-baked slide layer %d times mid-slide on Back (want 0)", delta)
	}
	tt.Advance(time.Second)
	tt.Frame()
	if r.Transitioning() {
		t.Fatal("expected /a back to settle after 1s")
	}
	if !tt.HasText("a-10") {
		t.Fatal("expected settled /a to show updated live text a-10")
	}
}
