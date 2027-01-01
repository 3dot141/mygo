package markdown

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestMarkdownOnLinkSecondarySuppressesOuterMenu(t *testing.T) {
	var secURL string
	var secPos ui.Point
	var outerMenuOpened int
	tt := ui.NewTester(func() {
		ui.Current().SetMenuPresentation(ui.PopoverMenus)
		ui.Box().ContextMenu(func(m *ui.Menu) {
			outerMenuOpened++
			m.Item("Outer Action").OnClick(func() {})
		}).Children(func() {
			View("Hello [Docs](https://docs.example.com) world.", &Options{
				ShareSelection: true,
				OnLinkSecondary: func(url string, pos ui.Point) bool {
					secURL = url
					secPos = pos
					return true
				},
			})
		})
	}, 600, 200)
	defer tt.Close()
	tt.Advance(time.Second)

	r, ok := tt.Find("Hello Docs world.")
	if !ok {
		t.Fatalf("paragraph not found in %q", tt.Texts())
	}

	// Right-clicking the link triggers OnLinkSecondary and suppresses outer menu.
	linkPt := ui.Point{X: r.X + textX("Hello Do"), Y: r.Y + r.H/2}
	tt.RightClickAt(linkPt)
	tt.Frame()
	if secURL != "https://docs.example.com" {
		t.Fatalf("expected OnLinkSecondary URL, got %q", secURL)
	}
	if secPos.X <= 0 || secPos.Y <= 0 {
		t.Fatalf("expected positive secondary position, got %+v", secPos)
	}
	if outerMenuOpened != 0 || tt.HasText("Outer Action") {
		t.Fatalf("outer menu should not open when right-clicking link (opened=%d, texts=%q)", outerMenuOpened, tt.Texts())
	}

	// Right-clicking ordinary non-link text in the same paragraph still opens the outer menu.
	nonLinkPt := ui.Point{X: r.X + textX("Hello Docs wor"), Y: r.Y + r.H/2}
	tt.RightClickAt(nonLinkPt)
	tt.Frame()
	if outerMenuOpened == 0 || !tt.HasText("Outer Action") {
		t.Fatalf("outer menu should open on non-link text (opened=%d, texts=%q)", outerMenuOpened, tt.Texts())
	}
}

func TestMarkdownOnLinkLongPressBeatsWordSelection(t *testing.T) {
	var tapped []string
	var longURL string
	var longBounds ui.Rect
	var rootEl ui.Element

	tt := ui.NewTester(func() {
		rootEl = ui.Column().Selectable().Children(func() {
			View("Open [Link](https://halo.example.com) and regular words.", &Options{
				ShareSelection: true,
				OnLink: func(url string) bool {
					tapped = append(tapped, url)
					return true
				},
				OnLinkLongPress: func(url string, bounds ui.Rect) {
					longURL = url
					longBounds = bounds
				},
			})
		})
	}, 600, 200)
	defer tt.Close()
	tt.Advance(time.Second)

	r, ok := tt.Find("Open Link and regular words.")
	if !ok {
		t.Fatalf("paragraph not found in %q", tt.Texts())
	}

	// Long-press on link: fires OnLinkLongPress with valid bounds, does not tap or select text.
	linkPt := ui.Point{X: r.X + textX("Open Li"), Y: r.Y + r.H/2}
	tt.FingerDown(linkPt)
	tt.Advance(600 * time.Millisecond)
	tt.FingerUp(linkPt)
	tt.Frame()

	if longURL != "https://halo.example.com" {
		t.Fatalf("expected OnLinkLongPress URL, got %q", longURL)
	}
	if longBounds.W <= 0 || longBounds.H <= 0 {
		t.Fatalf("expected non-empty link bounds, got %+v", longBounds)
	}
	if len(tapped) != 0 {
		t.Fatalf("long-press should not trigger tap OnLink, got %v", tapped)
	}
	if sel := rootEl.SelectedTexts(); len(sel) != 0 {
		t.Fatalf("long-press on link should not select text, got %+v", sel)
	}

	// Long-press on ordinary non-link word in the same paragraph still selects the word.
	longURL = ""
	wordPt := ui.Point{X: r.X + textX("Open Link and reg"), Y: r.Y + r.H/2}
	tt.FingerDown(wordPt)
	tt.Advance(600 * time.Millisecond)
	tt.FingerUp(wordPt)
	tt.Frame()

	if longURL != "" {
		t.Fatalf("long-press on plain text should not call OnLinkLongPress, got %q", longURL)
	}
	if sel := rootEl.SelectedTexts(); len(sel) == 0 {
		t.Fatalf("long-press on plain text should still select word in Selectable container")
	}
}
