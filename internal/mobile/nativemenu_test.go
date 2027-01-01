package mobile

import (
	"testing"

	"github.com/egoist/mygo/internal/mobile/wire"
	"github.com/egoist/mygo/internal/platform"
)

func TestEncodeNativeMenusRoundTrip(t *testing.T) {
	in := []platform.NativeMenuPlacement{
		{
			AnchorID:   7,
			Frame:      platform.RectF{X: 332, Y: 54, W: 38, H: 38},
			Clip:       platform.RectF{X: 332, Y: 54, W: 38, H: 38},
			Covers:     []platform.RectF{{X: 0, Y: 0, W: 200, H: 844}},
			Radius:     19,
			Appearance: platform.NativeMenuGlassCircle,
			Label:         "显示选项",
			Symbol:        "ellipsis",
			MenuRev:       3,
			LongPressOnly: true,
			Items: []platform.NativeMenuNode{
				{ID: 1, Kind: platform.NativeMenuAction, Label: "切换到会话列表", Symbol: "list.bullet"},
				{Kind: platform.NativeMenuSeparator},
				{
					Kind:     platform.NativeMenuSubmenu,
					Label:    "任务信息",
					Subtitle: "项目图标、时间",
					Symbol:   "info.circle",
					Children: []platform.NativeMenuNode{
						{
							Kind:  platform.NativeMenuSection,
							Label: "任务标识",
							Children: []platform.NativeMenuNode{
								{ID: 2, Kind: platform.NativeMenuAction, Label: "项目图标", Checked: true, KeepOpen: true},
								{ID: 3, Kind: platform.NativeMenuAction, Label: "重置筛选", Disabled: true},
							},
						},
					},
				},
			},
		},
	}

	var w wire.Writer
	encodeNativeMenus(&w, in)
	r := wire.Reader{Buf: w.Buf}

	if got := r.Int(); got != 1 {
		t.Fatalf("anchor count = %d, want 1", got)
	}
	if got := r.Int(); got != 7 {
		t.Fatalf("anchorID = %d, want 7", got)
	}
	if x, y, width, height := r.Float(), r.Float(), r.Float(), r.Float(); x != 332 || y != 54 || width != 38 || height != 38 {
		t.Fatalf("frame = (%v,%v,%v,%v)", x, y, width, height)
	}
	_, _, _, _ = r.Float(), r.Float(), r.Float(), r.Float() // clip
	if cc := r.Int(); cc != 1 {
		t.Fatalf("cover count = %d, want 1", cc)
	}
	_, _, _, _ = r.Float(), r.Float(), r.Float(), r.Float() // cover[0]
	if rad := r.Float(); rad != 19 {
		t.Fatalf("radius = %v, want 19", rad)
	}
	if app := r.Int(); app != int(platform.NativeMenuGlassCircle) {
		t.Fatalf("appearance = %d, want glassCircle", app)
	}
	if lbl, sym := r.String(), r.String(); lbl != "显示选项" || sym != "ellipsis" {
		t.Fatalf("label/symbol = %q/%q", lbl, sym)
	}
	_ = r.Bytes() // iconPNG
	if rev := r.Int(); rev != 3 {
		t.Fatalf("menuRev = %d, want 3", rev)
	}
	if !r.Bool() {
		t.Fatalf("longPressOnly = false, want true")
	}
	if n := r.Int(); n != 3 {
		t.Fatalf("root items = %d, want 3", n)
	}
	// Item 0: action
	if id, kind, lbl := r.Int(), r.Int(), r.String(); id != 1 || kind != int(platform.NativeMenuAction) || lbl != "切换到会话列表" {
		t.Fatalf("item0 = (%d,%d,%q)", id, kind, lbl)
	}
	_, _, _, _, _ = r.String(), r.String(), r.Bytes(), r.Int(), r.Int()
	// Item 1: separator
	if _, kind := r.Int(), r.Int(); kind != int(platform.NativeMenuSeparator) {
		t.Fatalf("item1 kind = %d, want separator", kind)
	}
	_, _, _, _, _, _ = r.String(), r.String(), r.String(), r.Bytes(), r.Int(), r.Int()
	// Item 2: submenu -> section -> keepOpen + disabled actions
	if _, kind, lbl, sub := r.Int(), r.Int(), r.String(), r.String(); kind != int(platform.NativeMenuSubmenu) || lbl != "任务信息" || sub != "项目图标、时间" {
		t.Fatalf("item2 = (%d,%q,%q)", kind, lbl, sub)
	}
	_, _, _ = r.String(), r.Bytes(), r.Int()
	if subCount := r.Int(); subCount != 1 {
		t.Fatalf("submenu children = %d, want 1", subCount)
	}
	if _, kind, secLbl := r.Int(), r.Int(), r.String(); kind != int(platform.NativeMenuSection) || secLbl != "任务标识" {
		t.Fatalf("section = (%d,%q)", kind, secLbl)
	}
	_, _, _, _ = r.String(), r.String(), r.Bytes(), r.Int()
	if secCount := r.Int(); secCount != 2 {
		t.Fatalf("section children = %d, want 2", secCount)
	}
	// Checked + KeepOpen
	id1, _, lbl1, _, _, _, flags1, _ := r.Int(), r.Int(), r.String(), r.String(), r.String(), r.Bytes(), r.Int(), r.Int()
	if id1 != 2 || lbl1 != "项目图标" || flags1 != ((1<<0)|(1<<3)) {
		t.Fatalf("action1 = (%d,%q,flags=%b)", id1, lbl1, flags1)
	}
	// Disabled
	id2, _, lbl2, _, _, _, flags2, _ := r.Int(), r.Int(), r.String(), r.String(), r.String(), r.Bytes(), r.Int(), r.Int()
	if id2 != 3 || lbl2 != "重置筛选" || flags2 != (1<<1) {
		t.Fatalf("action2 = (%d,%q,flags=%b)", id2, lbl2, flags2)
	}
}
