package ui

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/internal/platform"
	"github.com/egoist/mygo/internal/scene"
	"github.com/egoist/mygo/internal/surface"
	"github.com/egoist/mygo/style"
)

type fakeOverlaySyncGPU struct {
	pending   bool
	onPresent func()
	log       *[]string
}

func (g *fakeOverlaySyncGPU) Render(*scene.Scene) error { return nil }
func (g *fakeOverlaySyncGPU) Release()                  {}
func (g *fakeOverlaySyncGPU) PendingPresent() bool      { return g.pending }
func (g *fakeOverlaySyncGPU) SetOnPresent(fn func())    { g.onPresent = fn }
func (g *fakeOverlaySyncGPU) SyncBeforeOverlay()        { *g.log = append(*g.log, "sync") }

type fakeOverlaySurface struct {
	platform.Surface
	log *[]string
}

func (s *fakeOverlaySurface) RequestFrame()                  {}
func (s *fakeOverlaySurface) Native() platform.SurfaceNative { return platform.SurfaceNative{HWND: 1} }
func (s *fakeOverlaySurface) NativeMenuSupported() bool      { return true }
func (s *fakeOverlaySurface) PlaceNativeMenus([]platform.NativeMenuPlacement) {
	*s.log = append(*s.log, "menu")
}
func (s *fakeOverlaySurface) SetNativeMenuHandler(func(anchorID, itemID int)) {}
func (s *fakeOverlaySurface) NativeTabDockSupported() bool                    { return true }
func (s *fakeOverlaySurface) PlaceNativeTabDocks([]platform.NativeTabDockPlacement) {
	*s.log = append(*s.log, "tabdock")
}
func (s *fakeOverlaySurface) SetNativeTabDockHandler(func(anchorID, index int)) {}
func (s *fakeOverlaySurface) NativeQuickInputSupported() bool                   { return true }
func (s *fakeOverlaySurface) PlaceNativeQuickInputs([]platform.NativeQuickInputPlacement) {
	*s.log = append(*s.log, "quickinput")
}
func (s *fakeOverlaySurface) SetNativeQuickInputHandlers(func(int, string), func(int), func(int, bool)) {
}

func TestNativeOverlaysSyncWithPendingAndHeavyGPUPresent(t *testing.T) {
	t.Setenv("MYGO_GPU", "")
	var log []string
	g := &fakeOverlaySyncGPU{log: &log}
	newGPU = func(platform.SurfaceNative) (gpuRenderer, error) { return g, nil }
	t.Cleanup(func() { newGPU = newGPURenderer })

	s := &fakeOverlaySurface{log: &log}
	h := &windowHost{conn: &surface.Conn{Surface: s}}
	h.e = newEngine(h)
	h.makeGPU()
	if g.onPresent == nil {
		t.Fatal("expected makeGPU to wire SetOnPresent on overlaySyncRenderer")
	}

	// Case 1: GPU has a stashed frame awaiting its drawable -> hold overlay wire calls.
	g.pending = true
	h.placeNativeMenus([]platform.NativeMenuPlacement{{AnchorID: 1}})
	h.placeNativeTabDocks([]platform.NativeTabDockPlacement{{AnchorID: 2}})
	h.placeNativeQuickInputs([]platform.NativeQuickInputPlacement{{AnchorID: 3}})
	if len(log) != 0 {
		t.Fatalf("expected overlays held while GPU frame is pending, got %v", log)
	}

	// Once finishPending commits the drawable and invokes onPresent, all buffered
	// overlays sync and flush together.
	g.pending = false
	g.onPresent()
	want := []string{"sync", "menu", "tabdock", "quickinput"}
	if !slices.Equal(log, want) {
		t.Fatalf("after onPresent: log = %v, want %v", log, want)
	}

	// Case 2: Non-stashed heavy frame -> SyncBeforeOverlay runs strictly before delivery.
	log = log[:0]
	h.placeNativeMenus(nil)
	if want := []string{"sync", "menu"}; !slices.Equal(log, want) {
		t.Fatalf("direct heavy frame: log = %v, want %v", log, want)
	}
}

func TestNativeMenuSlidingPageOcclusionAndOffscreenClip(t *testing.T) {
	r := NewRouter("/a")
	r.Transition = PageSlide
	r.Animation = &Animation{
		Spring: SpringOptions{Duration: 340 * time.Millisecond, Bounce: 0, Precision: 0.08},
	}
	ready := NewSignal(false)
	tt := NewTester(func() {
		Box().Style(style.Width(400), style.Height(800)).Children(func() {
			Show(ready.Get, func() {
				r.View(func(rt *Route) {
					Box().Style(style.Width(400), style.Height(800), style.Background(style.Hex("#ffffff"))).Children(func() {
						Text("page " + rt.Path())
						Box().Style(style.Position(style.Absolute), style.Top(54), style.Left(340), style.Width(38), style.Height(38)).
							NativeMenu(NativeMenuSpec{
								Appearance: NativeMenuGlassCircle,
								Label:      rt.Path(),
								Symbol:     "ellipsis",
								Build:      func() []NativeMenuItem { return []NativeMenuItem{{Label: "操作"}} },
							})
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
	if got := host.placed[len(host.placed)-1]; len(got) != 1 || got[0].Label != "/a" {
		t.Fatalf("initial placed = %+v, want single /a menu", got)
	}

	// Push /b: on Frame 1 /b starts near X=+100% (offscreen right), so its
	// NativeMenu must be clipped outside the window rather than placed at X>400.
	r.Push("/b")
	tt.Frame()
	if got := host.placed[len(host.placed)-1]; len(got) != 0 {
		t.Fatalf("Frame 1 push: expected offscreen /b NativeMenu clipped out, got %+v", got)
	}

	// Settle -> /b is on screen at X=0 and its NativeMenu is placed cleanly.
	tt.Advance(time.Second)
	tt.Frame()
	if got := host.placed[len(host.placed)-1]; len(got) != 1 || got[0].Label != "/b" || got[0].Frame.X != 340 {
		t.Fatalf("settled /b placed = %+v, want /b at X=340", got)
	}

	// Back to /a: on Frame 1 opaque /b still covers /a near X=0, so /a's
	// NativeMenu receives a real screen-space Cover covering its center.
	r.Back()
	tt.Frame()
	got := host.placed[len(host.placed)-1]
	if len(got) != 1 || got[0].Label != "/a" {
		t.Fatalf("Frame 1 back placed = %+v, want /a menu", got)
	}
	cx := got[0].Frame.X + got[0].Frame.W/2
	cy := got[0].Frame.Y + got[0].Frame.H/2
	covered := false
	for _, c := range got[0].Covers {
		if cx >= c.X && cx <= c.X+c.W && cy >= c.Y && cy <= c.Y+c.H {
			covered = true
			break
		}
	}
	if !covered {
		t.Fatalf("Frame 1 back: expected opaque sliding /b to cover /a NativeMenu center (%.1f, %.1f), covers=%+v", cx, cy, got[0].Covers)
	}

	// Once /b slides offscreen and settles, /a's NativeMenu is uncovered at X=340.
	tt.Advance(time.Second)
	tt.Frame()
	got = host.placed[len(host.placed)-1]
	if len(got) != 1 || got[0].Label != "/a" || len(got[0].Covers) != 0 || got[0].Frame.X != 340 {
		t.Fatalf("settled /a after back: placed = %+v, want uncovered /a at X=340", got)
	}
}
