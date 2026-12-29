package mobile

import (
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type sheetTestMaterial struct {
	painted *int
}

func (m sheetTestMaterial) PaintMaterial(p *ui.Painter, box ui.Rect, radii [4]float32) {
	if m.painted != nil {
		*m.painted++
	}
	p.FillRadii(box, radii, style.RGBA(28, 28, 30, 0.75))
}

func TestSheetKeyboardAvoidLiftsMediumDetentAndRestores(t *testing.T) {
	open := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		Sheet(open, SheetOptions{
			Detents:       []float32{0.64},
			KeyboardAvoid: true,
			Label:         "aside-sheet",
		}, func() {
			ui.Box().Label("sheet-body").Style(style.Width(style.Fill), style.Grow(1))
		})
	}, 400, 800)
	defer tt.Close()

	tt.SetInsets(0, 0, 34, 0)
	advance(tt, 1*time.Second)
	panelIdle, ok := tt.Find("aside-sheet")
	if !ok {
		t.Fatalf("aside-sheet not found while idle")
	}
	// 0.64 * 800 = 512pt.
	if panelIdle.H < 500 || panelIdle.H > 524 {
		t.Fatalf("idle panel height = %v, want ~512", panelIdle.H)
	}

	// Soft keyboard opens (320pt bottom inset): panel lifts upward to keep content roomy.
	tt.SetInsets(0, 0, 320, 0)
	advance(tt, 1*time.Second)
	panelKB, ok := tt.Find("aside-sheet")
	if !ok {
		t.Fatalf("aside-sheet not found while keyboard open")
	}
	if panelKB.H <= panelIdle.H+160 {
		t.Fatalf("expected KeyboardAvoid to lift panel height above idle (%v), got %v", panelIdle.H, panelKB.H)
	}
	bodyKB, ok := tt.Find("sheet-body")
	if !ok {
		t.Fatalf("sheet-body not found while keyboard open")
	}
	if bodyKB.H < 300 {
		t.Fatalf("expected generous visible body height above keyboard (>=300pt), got %v", bodyKB.H)
	}

	// Closing the keyboard returns the sheet to its resting detent.
	tt.SetInsets(0, 0, 34, 0)
	advance(tt, 1*time.Second)
	panelAfter, _ := tt.Find("aside-sheet")
	if panelAfter.H < 500 || panelAfter.H > 524 {
		t.Fatalf("restored panel height = %v, want ~512", panelAfter.H)
	}
}

func TestSheetMaterialOptionPaintsBackdrop(t *testing.T) {
	open := ui.NewSignal(true)
	painted := 0
	tt := ui.NewTester(func() {
		Sheet(open, SheetOptions{
			Detents:  []float32{0.6},
			Material: sheetTestMaterial{painted: &painted},
			Label:    "glass-sheet",
		}, func() {
			ui.Text("Hello")
		})
	}, 400, 800)
	defer tt.Close()

	advance(tt, 600*time.Millisecond)
	_ = tt.Image()
	if painted == 0 {
		t.Fatalf("expected SheetOptions.Material PaintMaterial to be invoked")
	}
}
