package mobile

import (
	"sync"
	"testing"

	"github.com/egoist/mygo/internal/mobile/wire"
	"github.com/egoist/mygo/internal/platform"
	"github.com/egoist/mygo/internal/wait"
)

func TestShowNativeActionSheetWireRoundTrip(t *testing.T) {
	b, h := startBackend(t)

	var (
		mu                               sync.Mutex
		gotID, gotReq, gotAnchorID       int
		gotTitle, gotMessage, gotCancel  string
		gotLabels                        []string
		gotDestructive, gotDisabled      []bool
		gotX, gotY, gotW, gotH           float64
	)
	h.answer = func(op uint64, r *wire.Reader) []byte {
		if op == wire.CallShowActionSheet {
			mu.Lock()
			gotID = r.Int()
			gotReq = r.Int()
			gotTitle = r.String()
			gotMessage = r.String()
			gotCancel = r.String()
			gotLabels = r.Strings()
			gotDestructive = r.Bools()
			gotDisabled = r.Bools()
			gotAnchorID = r.Int()
			gotX = r.Float()
			gotY = r.Float()
			gotW = r.Float()
			gotH = r.Float()
			mu.Unlock()
		}
		return nil
	}

	w := &window{id: 11, b: b}
	s := newSurface(w)
	gotIdx := make(chan int, 1)

	onMain(b, func() {
		s.ShowNativeActionSheet(platform.NativeActionSheetSpec{
			Title:    "删除此会话？",
			Message:  "删除后会话记录将无法恢复。",
			Cancel:   "取消",
			AnchorID: 7,
			Anchor:   platform.RectF{X: 332, Y: 54, W: 38, H: 38},
			Actions: []platform.NativeActionSheetAction{
				{Label: "永久删除", Destructive: true},
				{Label: "归档", Disabled: true},
			},
		}, func(idx int) {
			gotIdx <- idx
		})
	})

	wait.Until(t, "ShowActionSheet call", func() bool { return h.called(wire.CallShowActionSheet) })

	mu.Lock()
	req := gotReq
	if gotID != 11 || gotTitle != "删除此会话？" || gotMessage != "删除后会话记录将无法恢复。" || gotCancel != "取消" {
		mu.Unlock()
		t.Fatalf("unexpected header: id=%d title=%q msg=%q cancel=%q", gotID, gotTitle, gotMessage, gotCancel)
	}
	if gotAnchorID != 7 || gotX != 332 || gotY != 54 || gotW != 38 || gotH != 38 {
		mu.Unlock()
		t.Fatalf("unexpected anchor: id=%d rect=(%v,%v,%v,%v)", gotAnchorID, gotX, gotY, gotW, gotH)
	}
	if len(gotLabels) != 2 || gotLabels[0] != "永久删除" || !gotDestructive[0] || gotDisabled[0] || gotDestructive[1] || !gotDisabled[1] {
		mu.Unlock()
		t.Fatalf("unexpected actions: labels=%v destructive=%v disabled=%v", gotLabels, gotDestructive, gotDisabled)
	}
	mu.Unlock()

	h.onUI(func() {
		deliver(encodeEvent(func(w *wire.Writer) {
			w.Uvarint(wire.EventActionSheetPicked)
			w.Int(req)
			w.Int(0)
		}), true)
	})

	if idx := wait.For(t, "ActionSheetPicked", gotIdx); idx != 0 {
		t.Fatalf("callback index = %d, want 0", idx)
	}
}
