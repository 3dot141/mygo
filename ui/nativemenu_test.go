package ui

import (
	"testing"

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
