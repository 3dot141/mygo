package ui

import (
	"testing"

	"github.com/egoist/mygo/internal/platform"
	"github.com/egoist/mygo/style"
)

// The system's low memory (SurfaceLowMemory) lets go of what the next frame
// paints again: the renderer, the software frame buffer, the last scene,
// the scenes' room, the SVGs drawn and what painting paths reuses. The
// next frame paints all of it again.
func TestLowMemoryReleasesPaintCaches(t *testing.T) {
	logo := MustParseSVG([]byte(logoSrc))
	var made []*testGPU
	h, _, frame := windowGPUHost(t, func() {
		Column().Children(func() {
			Text("Hello")
			Image(logo).Style(style.Width(30), style.Height(10))
			Box().Style(style.Width(100), style.Height(100)).Draw(func(p *Painter, r Rect) {
				var path Path
				path.Circle(r.X+50, r.Y+50, 40)
				p.FillPath(&path, style.RGB(20, 60, 230))
			})
		})
	}, func() (gpuRenderer, error) {
		g := &testGPU{}
		made = append(made, g)
		return g, nil
	})
	frame()
	e := h.e
	if len(made) != 1 || len(e.pictures) == 0 || e.paths == nil || h.last == nil {
		t.Fatalf("first frame: %d renderers, %d pictures, paths %v, last %v", len(made), len(e.pictures), e.paths != nil, h.last != nil)
	}
	cur, prev := e.cur, e.prev
	h.event(platform.SurfaceEvent{Kind: platform.SurfaceLowMemory})
	if made[0].released != 1 || h.gpu != nil || h.last != nil || e.pictures != nil || e.paths != nil || e.cur == cur || e.prev == prev {
		t.Fatalf("low memory: released %d times, renderer %v, last %v, %d pictures, paths %v, scenes kept %v",
			made[0].released, h.gpu, h.last != nil, len(e.pictures), e.paths != nil, e.cur == cur || e.prev == prev)
	}
	frame()
	if len(made) != 2 || len(e.pictures) == 0 || e.paths == nil || h.last == nil || len(e.prev.Ops) == 0 {
		t.Fatalf("after low memory: %d renderers, %d pictures, paths %v, last %v, %d ops", len(made), len(e.pictures), e.paths != nil, h.last != nil, len(e.prev.Ops))
	}
}

type trimGPU struct {
	testGPU
	trimmed int
}

func (g *trimGPU) Trim() { g.trimmed++ }

// A renderer implementing trimRenderer (Metal on macOS/iOS) trims its caches
// in place on SurfaceLowMemory without releasing or recreating its layer,
// avoiding full-screen black flashes while still releasing CPU paint caches.
func TestLowMemoryTrimsRendererWithoutRelease(t *testing.T) {
	logo := MustParseSVG([]byte(logoSrc))
	var made []*trimGPU
	h, _, frame := windowGPUHost(t, func() {
		Column().Children(func() {
			Text("Hello")
			Image(logo).Style(style.Width(30), style.Height(10))
		})
	}, func() (gpuRenderer, error) {
		g := &trimGPU{}
		made = append(made, g)
		return g, nil
	})
	frame()
	e := h.e
	if len(made) != 1 || len(e.pictures) == 0 || h.last == nil {
		t.Fatalf("first frame: %d renderers, %d pictures, last %v", len(made), len(e.pictures), h.last != nil)
	}
	cur, prev := e.cur, e.prev
	h.event(platform.SurfaceEvent{Kind: platform.SurfaceLowMemory})
	if made[0].trimmed != 1 || made[0].released != 0 || h.gpu != made[0] {
		t.Fatalf("low memory: trimmed %d, released %d, same renderer %v", made[0].trimmed, made[0].released, h.gpu == made[0])
	}
	if h.last != nil || e.pictures != nil || e.paths != nil || e.cur == cur || e.prev == prev {
		t.Fatalf("low memory did not clear CPU paint caches: last %v, %d pictures, paths %v, scenes kept %v",
			h.last != nil, len(e.pictures), e.paths != nil, e.cur == cur || e.prev == prev)
	}
	frame()
	if len(made) != 1 || made[0].frames != 2 || len(e.pictures) == 0 || h.last == nil {
		t.Fatalf("after low memory trim: %d renderers, %d frames, %d pictures, last %v",
			len(made), made[0].frames, len(e.pictures), h.last != nil)
	}
	// SurfaceRenew must still release non-renewable renderers rather than calling Trim.
	h.event(platform.SurfaceEvent{Kind: platform.SurfaceRenew})
	if made[0].released != 1 || h.gpu != nil {
		t.Fatalf("surface renew: released %d, gpu %v", made[0].released, h.gpu)
	}
}
