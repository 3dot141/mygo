package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/internal/platform"
	"github.com/egoist/mygo/style"
)

type fakeNativeMenuHost struct {
	*testHost
	placed  [][]platform.NativeMenuPlacement
	handler func(anchorID, itemID int)
}

func (f *fakeNativeMenuHost) nativeMenuSupported() bool { return true }
func (f *fakeNativeMenuHost) placeNativeMenus(places []platform.NativeMenuPlacement) {
	cp := make([]platform.NativeMenuPlacement, len(places))
	copy(cp, places)
	f.placed = append(f.placed, cp)
}
func (f *fakeNativeMenuHost) setNativeMenuHandler(fn func(anchorID, itemID int)) { f.handler = fn }

func TestNativeMenuPlacementKeepOpenAndOcclusion(t *testing.T) {
	ready := NewSignal(false)
	checked := NewSignal(false)
	coverOpen := NewSignal(false)

	tt := NewTester(func() {
		Box().Style(style.Width(390), style.Height(844)).Children(func() {
			Show(ready.Get, func() {
				Box().Style(style.Position(style.Absolute), style.Top(54), style.Left(332), style.Width(38), style.Height(38), style.Radius(19)).
					NativeMenu(NativeMenuSpec{
						Appearance: NativeMenuGlassCircle,
						Label:      "显示选项",
						Symbol:     "ellipsis",
						Build: func() []NativeMenuItem {
							on := checked.Peek()
							sub := "无"
							if on {
								sub = "项目图标"
							}
							return []NativeMenuItem{
								{
									Label:    "卡片信息",
									Subtitle: sub,
									Children: []NativeMenuItem{
										{
											SectionHeader: "会话标识",
											Children: []NativeMenuItem{
												{
													Label:    "项目图标",
													Checked:  on,
													KeepOpen: true,
													OnClick: func() {
														checked.Set(!checked.Peek())
													},
												},
											},
										},
									},
								},
							}
						},
					})
			})
			Show(coverOpen.Get, func() {
				Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Width(390), style.Height(844)).OnClick(func() {})
			})
		})
	}, 390, 844)
	defer tt.Close()

	// Swap in a surface host that supports NativeMenu, then mount the anchor.
	host := &fakeNativeMenuHost{testHost: &testHost{}}
	tt.e.host = host
	ready.Set(true)
	tt.Frame()

	if len(host.placed) == 0 || len(host.placed[len(host.placed)-1]) != 1 {
		t.Fatalf("expected 1 placed native menu anchor, got %+v", host.placed)
	}
	p0 := host.placed[len(host.placed)-1][0]
	if p0.Frame.X != 332 || p0.Frame.Y != 54 || p0.Frame.W != 38 || p0.Frame.H != 38 {
		t.Fatalf("unexpected frame: %+v", p0.Frame)
	}
	if p0.MenuRev != 1 || p0.Items[0].Subtitle != "无" {
		t.Fatalf("unexpected initial menu: rev=%d items=%+v", p0.MenuRev, p0.Items)
	}
	actionID := p0.Items[0].Children[0].Children[0].ID
	if host.handler == nil {
		t.Fatal("expected native menu handler to be registered")
	}

	// Simulate picking the KeepOpen action from UIKit.
	host.handler(p0.AnchorID, actionID)
	tt.Frame()
	if !checked.Peek() {
		t.Fatal("expected KeepOpen click to toggle checked signal")
	}
	p1 := host.placed[len(host.placed)-1][0]
	if p1.MenuRev <= p0.MenuRev {
		t.Fatalf("expected MenuRev to increment after state change: before=%d after=%d", p0.MenuRev, p1.MenuRev)
	}
	if !p1.Items[0].Children[0].Children[0].Checked || p1.Items[0].Subtitle != "项目图标" {
		t.Fatalf("expected updated menu state in place: %+v", p1.Items)
	}

	// Open covering sheet/drawer overlay and ensure Covers captures occlusion.
	coverOpen.Set(true)
	tt.Frame()
	p2 := host.placed[len(host.placed)-1][0]
	if len(p2.Covers) == 0 {
		t.Fatalf("expected occlusion cover over native menu anchor, got %+v", p2.Covers)
	}
}

func TestNativeMenuLongPressOnlyPrimaryActionAndMenuPick(t *testing.T) {
	ready := NewSignal(false)
	primaryTaps := 0
	menuPicks := 0

	tt := NewTester(func() {
		Box().Style(style.Width(390), style.Height(844)).Children(func() {
			Show(ready.Get, func() {
				Box().Style(style.Position(style.Absolute), style.Top(54), style.Left(332), style.Width(38), style.Height(38)).
					NativeMenu(NativeMenuSpec{
						Appearance:      NativeMenuOverlay,
						Label:           "工作区标签页",
						LongPressOnly:   true,
						OnPrimaryAction: func() { primaryTaps++ },
						Build: func() []NativeMenuItem {
							return []NativeMenuItem{
								{Label: "新建标签页", Symbol: "plus.square", OnClick: func() { menuPicks++ }},
							}
						},
					})
			})
		})
	}, 390, 844)
	defer tt.Close()

	host := &fakeNativeMenuHost{testHost: &testHost{}}
	tt.e.host = host
	ready.Set(true)
	tt.Frame()

	if len(host.placed) == 0 || len(host.placed[len(host.placed)-1]) != 1 {
		t.Fatalf("expected 1 placed native menu anchor, got %+v", host.placed)
	}
	p0 := host.placed[len(host.placed)-1][0]
	if !p0.LongPressOnly {
		t.Fatalf("expected LongPressOnly=true, got %+v", p0)
	}
	if host.handler == nil {
		t.Fatal("expected native menu handler to be registered")
	}

	// Short tap arrives as itemID=0 and runs OnPrimaryAction without anchoring an action sheet.
	host.handler(p0.AnchorID, 0)
	tt.Frame()
	if primaryTaps != 1 || menuPicks != 0 {
		t.Fatalf("after primary tap: primary=%d menu=%d, want 1/0", primaryTaps, menuPicks)
	}
	if nm, _ := tt.e.nativeMenus.(*nativeMenus); nm == nil || nm.takeRecentAnchor(time.Second) != 0 {
		t.Fatalf("primary tap should not record recent menu anchor")
	}

	// Long-press menu selection runs item OnClick and records anchor for chained action sheets.
	actionID := p0.Items[0].ID
	host.handler(p0.AnchorID, actionID)
	tt.Frame()
	if primaryTaps != 1 || menuPicks != 1 {
		t.Fatalf("after menu pick: primary=%d menu=%d, want 1/1", primaryTaps, menuPicks)
	}
	if nm, _ := tt.e.nativeMenus.(*nativeMenus); nm == nil || nm.takeRecentAnchor(time.Second) != p0.AnchorID {
		t.Fatalf("menu pick should record recent menu anchor %d", p0.AnchorID)
	}
}

func TestNativeMenuCallbacksEnterWindowContext(t *testing.T) {
	ready := NewSignal(false)
	var copied string
	var primaryCtx, itemCtx *Context

	tt := NewTester(func() {
		Box().Style(style.Width(390), style.Height(844)).Children(func() {
			Show(ready.Get, func() {
				Box().Style(style.Position(style.Absolute), style.Top(54), style.Left(332), style.Width(38), style.Height(38)).
					NativeMenu(NativeMenuSpec{
						Appearance:    NativeMenuOverlay,
						Label:         "更多",
						LongPressOnly: true,
						OnPrimaryAction: func() {
							primaryCtx = Current()
						},
						Build: func() []NativeMenuItem {
							return []NativeMenuItem{
								{
									Label: "复制会话 ID",
									OnClick: func() {
										itemCtx = Current()
										itemCtx.WriteClipboard("halo://session/tab_1")
										copied = "halo://session/tab_1"
									},
								},
							}
						},
					})
			})
		})
	}, 390, 844)
	defer tt.Close()

	host := &fakeNativeMenuHost{testHost: &testHost{}}
	tt.e.host = host
	ready.Set(true)
	tt.Frame()

	p0 := host.placed[len(host.placed)-1][0]
	host.handler(p0.AnchorID, 0)
	if primaryCtx != tt.e.ctx {
		t.Fatalf("OnPrimaryAction ui.Current() = %p, want window ctx %p", primaryCtx, tt.e.ctx)
	}
	host.handler(p0.AnchorID, p0.Items[0].ID)
	if itemCtx != tt.e.ctx {
		t.Fatalf("menu item OnClick ui.Current() = %p, want window ctx %p", itemCtx, tt.e.ctx)
	}
	if copied != "halo://session/tab_1" {
		t.Fatalf("copied = %q, want halo://session/tab_1", copied)
	}
}

func TestNativeMenuSkipsRebuildWhileMoving(t *testing.T) {
	ready := NewSignal(false)
	builds := 0
	tt := NewTester(func() {
		Box().Style(style.Width(390), style.Height(844)).Children(func() {
			Show(ready.Get, func() {
				Box().Style(style.Position(style.Absolute), style.Top(54), style.Left(332), style.Width(38), style.Height(38)).
					NativeMenu(NativeMenuSpec{
						Appearance: NativeMenuOverlay,
						Label:      "更多",
						Build: func() []NativeMenuItem {
							builds++
							return []NativeMenuItem{{Label: "项"}}
						},
					})
			})
		})
	}, 390, 844)
	defer tt.Close()

	host := &fakeNativeMenuHost{testHost: &testHost{}}
	tt.e.host = host
	ready.Set(true)
	tt.Frame()
	if builds != 1 {
		t.Fatalf("initial mount builds = %d, want 1", builds)
	}

	// Simulate active touch scroll/fling (fingersMove=true): already-built menus must not rebuild every frame.
	tt.e.fingersMove = true
	for range 5 {
		tt.e.mark(tt.e.root, dirtyPaint)
		tt.Frame()
	}
	if builds != 1 {
		t.Fatalf("builds during active scroll/movement = %d, want 1 (no per-frame rebuild)", builds)
	}

	// Once movement stops, next frame refreshes cleanly.
	tt.e.fingersMove = false
	tt.e.mark(tt.e.root, dirtyPaint)
	tt.Frame()
	if builds != 2 {
		t.Fatalf("builds after movement settled = %d, want 2", builds)
	}
}

