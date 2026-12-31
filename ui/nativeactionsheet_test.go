package ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/internal/platform"
	"github.com/egoist/mygo/style"
)

type stubNativeActionSheetHost struct {
	testHost
	menuHandler func(anchorID, itemID int)
	lastSpec    platform.NativeActionSheetSpec
	lastCB      func(int)
	calls       int
}

func (h *stubNativeActionSheetHost) nativeMenuSupported() bool                          { return true }
func (h *stubNativeActionSheetHost) placeNativeMenus([]platform.NativeMenuPlacement)    {}
func (h *stubNativeActionSheetHost) setNativeMenuHandler(fn func(anchorID, itemID int)) { h.menuHandler = fn }
func (h *stubNativeActionSheetHost) nativeActionSheetSupported() bool                   { return true }
func (h *stubNativeActionSheetHost) showNativeActionSheet(spec platform.NativeActionSheetSpec, cb func(int)) {
	h.calls++
	h.lastSpec = spec
	h.lastCB = cb
}

func TestNativeActionSheetAutoAnchorFromNativeMenu(t *testing.T) {
	host := &stubNativeActionSheetHost{}
	e := newEngine(host)
	e.setSize(390, 844, 1)

	pickedIdx := -99
	var openSheet func()
	e.mount(func() {
		ctx := Current()
		openSheet = func() {
			ctx.ShowNativeActionSheet(NativeActionSheetSpec{
				Title:   "删除此会话？",
				Message: "删除后会话记录将无法恢复。",
				Cancel:  "取消",
				Actions: []NativeActionSheetAction{{Label: "永久删除", Destructive: true}},
			}, func(idx int) {
				pickedIdx = idx
			})
		}
		Box().Style(style.Width(40), style.Height(40)).NativeMenu(NativeMenuSpec{
			Appearance: NativeMenuGlassCircle,
			Symbol:     "ellipsis",
			Build: func() []NativeMenuItem {
				return []NativeMenuItem{
					{Label: "删除会话", Danger: true, OnClick: openSheet},
				}
			},
		})
	})
	e.frame(time.Now())

	nm := e.nativeMenus.(*nativeMenus)
	if len(nm.elems) != 1 {
		t.Fatalf("expected 1 native menu anchor, got %d", len(nm.elems))
	}
	wantAnchor := nm.elems[0].anchorID

	// 1. Triggering ShowNativeActionSheet from NativeMenu item inherits anchorID.
	host.menuHandler(wantAnchor, 1)
	if host.calls != 1 {
		t.Fatalf("calls = %d, want 1", host.calls)
	}
	if host.lastSpec.AnchorID != wantAnchor {
		t.Fatalf("AnchorID = %d, want %d", host.lastSpec.AnchorID, wantAnchor)
	}
	host.lastCB(0)
	if pickedIdx != 0 {
		t.Fatalf("pickedIdx = %d, want 0", pickedIdx)
	}

	// 2. Subsequent call without a new NativeMenu pick does NOT reuse the consumed anchor.
	openSheet()
	if host.lastSpec.AnchorID != 0 {
		t.Fatalf("second call AnchorID = %d, want 0", host.lastSpec.AnchorID)
	}

	// 3. A normal pointerDown clears an unconsumed recent NativeMenu anchor.
	nm.lastPickedAnchor = wantAnchor
	e.pointerDown(Point{X: 20, Y: 20}, 0, 1, 0)
	openSheet()
	if host.lastSpec.AnchorID != 0 {
		t.Fatalf("after pointerDown AnchorID = %d, want 0", host.lastSpec.AnchorID)
	}
}
