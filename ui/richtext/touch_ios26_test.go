package richtext

import (
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// TestRichTextTouchProgressiveChineseSelectionAndHandleColor tests iOS 26
// touch gestures on richtext.EditorBase:
//   - tap 1 places caret
//   - tap 2 performs Chinese word segmentation (on Darwin via CFStringTokenizer)
//     and shows edit menu + custom-tinted selection handles
//   - tap 3 expands to full paragraph without flickering the edit menu
//   - single tap outside selection clears selection back to caret without losing focus
func TestRichTextTouchProgressiveChineseSelectionAndHandleColor(t *testing.T) {
	doc := NewDocument(NewText("今天天气真好\n第二段文字"))
	customCaret := style.Hex("#5675B8")
	var edEl ui.Element
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(16)).Children(func() {
			edEl = EditorBase(doc, EditorOptions{
				Label:      "Composer",
				FontSize:   16,
				LineHeight: 1.45,
				NoMarkdown: true,
				Theme: &Theme{
					Caret:     customCaret,
					Selection: style.RGBA(86, 117, 184, 0.30),
				},
			}).Style(style.Width(style.Fill), style.Height(120))
		})
	}, 360, 240)
	defer tt.Close()
	tt.EnableBounceOverscroll()
	tt.Frame()

	box := edEl.LayoutBounds()
	// Position over the 1st/2nd character ("今天") on the first line.
	pt := ui.Point{X: box.X + 20, Y: box.Y + 12}

	// Tap 1: focus & place caret (no menu).
	tt.FingerDownClicks(pt, 1)
	tt.Advance(30 * time.Millisecond)
	tt.FingerUpClicks(pt, 1)
	tt.Advance(16 * time.Millisecond)
	if !tt.Focused("Composer") {
		t.Fatalf("expected Composer focused on tap 1")
	}
	if a, b := doc.Selection(); a != b {
		t.Fatalf("tap 1 expected caret, got selection %d..%d", a, b)
	}
	if menu, _ := tt.EditMenu(); menu != nil {
		t.Fatalf("tap 1 should not show edit menu, got %q", menu)
	}

	// Tap 2: double tap -> selects Chinese word ("今天" on Darwin) and pops edit menu.
	tt.FingerDownClicks(pt, 2)
	tt.Advance(30 * time.Millisecond)
	tt.FingerUpClicks(pt, 2)
	tt.Advance(16 * time.Millisecond)
	a, b := doc.Selection()
	if a > b {
		a, b = b, a
	}
	selWord := doc.Text().Slice(a, b).String()
	if runtime.GOOS == "darwin" {
		if selWord != "今天" {
			t.Fatalf("double-tap Chinese segmentation selected %q (%d..%d), want %q", selWord, a, b, "今天")
		}
	} else if b <= a {
		t.Fatalf("double-tap selected empty range %d..%d", a, b)
	}
	if menu, _ := tt.EditMenu(); !slices.Contains(menu, "copy") || !slices.Contains(menu, "cut") {
		t.Fatalf("double-tap edit menu = %q, want copy & cut", menu)
	}

	// Verify HandleColor matches custom caret color on the editor.
	ed := doc.shown
	if ed == nil || ed.HandleColor() != customCaret {
		t.Fatalf("editor HandleColor() = %v, want %v", ed.HandleColor(), customCaret)
	}

	// Tap 3: triple tap -> keeps menu alive on FingerDown (zero flicker) and selects full paragraph.
	tt.FingerDownClicks(pt, 3)
	if menu, _ := tt.EditMenu(); menu == nil {
		t.Fatalf("triple-tap FingerDown dismissed menu prematurely")
	}
	tt.Advance(30 * time.Millisecond)
	tt.FingerUpClicks(pt, 3)
	tt.Advance(16 * time.Millisecond)
	a, b = doc.Selection()
	if a > b {
		a, b = b, a
	}
	paraRunes := len([]rune("今天天气真好"))
	if a != 0 || b < paraRunes {
		t.Fatalf("triple-tap selected %d..%d (%q), want full first paragraph (0..>=%d)", a, b, doc.Text().Slice(a, b).String(), paraRunes)
	}
	if menu, _ := tt.EditMenu(); !slices.Contains(menu, "copy") {
		t.Fatalf("triple-tap edit menu = %q, want copy", menu)
	}

	// Single tap on second line (outside first paragraph selection) clears selection
	// back to caret without losing focus (soft keyboard stays open) and hides menu.
	line2 := ui.Point{X: box.X + 40, Y: box.Y + 40}
	tt.FingerDownClicks(line2, 1)
	tt.Advance(30 * time.Millisecond)
	tt.FingerUpClicks(line2, 1)
	tt.Advance(16 * time.Millisecond)
	if !tt.Focused("Composer") {
		t.Fatalf("single tap outside selection unexpectedly lost focus")
	}
	if a, b := doc.Selection(); a != b {
		t.Fatalf("single tap outside selection did not clear selection: %d..%d", a, b)
	}
	if menu, _ := tt.EditMenu(); menu != nil {
		t.Fatalf("single tap clearing selection should hide edit menu, got %q", menu)
	}
}

// TestRichTextTouchIOSFreeCaretDrag verifies both iOS free caret dragging
// paths on richtext.EditorBase:
//  1. direct grab on the blinking caret + 2D drag across lines with magnifier
//  2. long-press anywhere in the text + 2D drag across lines with magnifier
//  3. quick swipe away from the caret does not accidentally mouse-drag-select
func TestRichTextTouchIOSFreeCaretDrag(t *testing.T) {
	doc := NewDocument(NewText("今天天气真好\n第二段文字内容"))
	var edEl ui.Element
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(16)).Children(func() {
			edEl = EditorBase(doc, EditorOptions{
				Label:      "Composer",
				FontSize:   16,
				LineHeight: 1.45,
				NoMarkdown: true,
			}).Style(style.Width(style.Fill), style.Height(120))
		})
	}, 360, 240)
	defer tt.Close()
	tt.EnableBounceOverscroll()
	tt.Frame()

	box := edEl.LayoutBounds()
	// Tap on second line near end to focus and place caret.
	line2End := ui.Point{X: box.X + 120, Y: box.Y + 42}
	tt.FingerDown(line2End)
	tt.Advance(30 * time.Millisecond)
	tt.FingerUp(line2End)
	tt.Advance(16 * time.Millisecond)
	a0, b0 := doc.Selection()
	line1Len := len([]rune("今天天气真好"))
	if a0 != b0 || a0 <= line1Len {
		t.Fatalf("expected caret on line 2, got %d..%d", a0, b0)
	}

	// 1. Direct caret grab & 2D drag to line 1.
	cr, ok := doc.CaretRect()
	if !ok {
		t.Fatal("expected CaretRect on focused richtext editor")
	}
	caretWin := ui.Point{X: box.X + cr.X, Y: box.Y + cr.Y + cr.H/2}
	targetLine1 := ui.Point{X: box.X + 22, Y: box.Y + 12}
	tt.FingerDown(caretWin)
	tt.FingerMove(ui.Point{X: caretWin.X - 24, Y: caretWin.Y})
	if _, ok := tt.Magnifier(); !ok {
		t.Fatal("expected magnifier during direct caret drag")
	}
	if a, b := doc.Selection(); a != b || a >= a0 {
		t.Fatalf("horizontal direct caret drag expected caret moved left, got %d..%d (was %d)", a, b, a0)
	}
	tt.FingerMove(targetLine1)
	a1, b1 := doc.Selection()
	if a1 != b1 || a1 > line1Len {
		t.Fatalf("vertical direct caret drag did not move onto line 1: %d..%d", a1, b1)
	}
	tt.FingerUp(targetLine1)
	tt.Frame()
	if _, ok := tt.Magnifier(); ok {
		t.Fatal("magnifier stayed visible after direct caret drag lift")
	}
	if menu, _ := tt.EditMenu(); menu != nil {
		t.Fatalf("direct caret drag release should not pop edit menu, got %q", menu)
	}

	// 2. Long-press anywhere in line 2 -> magnifier loupe + free caret drag back across lines.
	holdStart := ui.Point{X: box.X + 36, Y: box.Y + 42}
	tt.FingerDown(holdStart)
	tt.Advance(600 * time.Millisecond)
	if _, ok := tt.Magnifier(); !ok {
		t.Fatal("expected magnifier immediately on iOS editable long press")
	}
	ah, bh := doc.Selection()
	if ah != bh || ah <= line1Len {
		t.Fatalf("long press on line 2 expected caret on line 2, got %d..%d", ah, bh)
	}
	dragTo := ui.Point{X: box.X + 80, Y: box.Y + 12}
	tt.FingerMove(dragTo)
	a2, b2 := doc.Selection()
	if a2 != b2 || a2 > line1Len {
		t.Fatalf("long-press caret drag to line 1 got %d..%d, want caret on line 1", a2, b2)
	}
	tt.FingerUp(dragTo)
	tt.Frame()
	if _, ok := tt.Magnifier(); ok {
		t.Fatal("magnifier stayed visible after long-press caret drag lift")
	}

	// 3. Quick swipe starting far from the caret must not trigger desktop drag-selection.
	farStart := ui.Point{X: box.X + 140, Y: box.Y + 42}
	tt.FingerDown(farStart)
	tt.FingerMove(ui.Point{X: box.X + 20, Y: box.Y + 42})
	tt.FingerUp(ui.Point{X: box.X + 20, Y: box.Y + 42})
	tt.Frame()
	if a, b := doc.Selection(); a != b {
		t.Fatalf("quick swipe away from caret unexpectedly created selection %d..%d", a, b)
	}
}
