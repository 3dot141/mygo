package markdown

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// A table's header cells are named by their text, and a link in one is
// in the tree too.
func TestViewTableHeaderLinks(t *testing.T) {
	src := "| [Name](https://go.dev) | Size |\n|---|---|\n| a.txt | 1 KB |\n"
	tt := ui.NewTester(func() { View(src, nil) }, 600, 400)
	for _, name := range []string{"Name", "Size"} {
		if _, ok := tt.AccessByRole(ui.RoleColumnHeader, name); !ok {
			t.Errorf("no column header named %q", name)
		}
	}
	if _, ok := tt.AccessByRole(ui.RoleLink, "Name"); !ok {
		t.Error("the header's link is not in the tree")
	}
}

// Text streamed again, after the view showed it whole and was emptied,
// fades in again.
func TestFadeReplayed(t *testing.T) {
	const src = "First paragraph here.\n\n1. An item\n2. Another\n\nLast one.\n"
	text, done := ui.NewSignal(src), ui.NewSignal(true)
	var v *ViewElement
	tt := ui.NewTester(func() {
		v = Stream(text, done, &Options{Reveal: &Reveal{Unit: ByParagraph}})
	}, 600, 400)
	text.Set("")
	done.Set(false)
	tt.Frame()
	text.Set(src)
	tt.Frame()
	faded := false
	for range 20 {
		tt.Advance(10 * time.Millisecond)
		for _, n := range v.st.elems {
			if n.row.pass != v.st.pass {
				continue
			}
			for _, sp := range n.row.para.spans {
				a := style.Resolve(sp.Style).TextColor().A
				faded = faded || style.Resolve(sp.Style).TextColor().IsSet() && a > 0 && a < 200
			}
		}
	}
	if !faded {
		t.Error("text streamed again did not fade in")
	}
}

// Without Theme.InlineCodeSize, a theme's CodeSize sets the size of
// inline code too, as it did before InlineCodeSize: relative to the text
// around it, a heading's included, with the code's font and background
// and the weight of bold around it.
func TestLegacyCodeSizeStillSetsInlineSize(t *testing.T) {
	o := &Options{Theme: &Theme{FontSize: 14, CodeSize: 12.0 / 14}}
	for _, dark := range []bool{false, true} {
		base := ui.LightTheme()
		if dark {
			base = ui.DarkTheme()
		}
		th := resolve(o.Theme, DefaultTheme(base))
		found := 0
		for _, sp := range spansOf(t, "已改成：**`安全设备统计.xlsx`** → `01-危险源`（17 项）\n\n# 标题 `heading`\n", o) {
			want := float32(12)
			switch sp.Text {
			case "安全设备统计.xlsx", "01-危险源":
			case "heading":
				want = th.em(th.Headings[0].Size) * (12.0 / 14)
			default:
				continue
			}
			found++
			if style.Resolve(sp.Style).FontSize() != want || style.Resolve(sp.Style).Font() != th.CodeFont {
				t.Errorf("dark %v: %q: %+v, want size %v in the code's font", dark, sp.Text, sp.Style, want)
			}
			if sp.Text == "安全设备统计.xlsx" && style.Resolve(sp.Style).FontWeight() != th.StrongWeight {
				t.Error("bold code lost weight")
			}
		}
		if found != 3 {
			t.Fatalf("found %d inline code spans", found)
		}
		if th.em(th.CodeSize) != 12 {
			t.Fatal("code block size changed")
		}
	}
	tt := ui.NewTester(func() { View("text\n\n```text\nblock\n```", o) }, 320, 300)
	if _, ok := tt.Find("block"); !ok {
		t.Fatal("code block missing")
	}
}

// Without a theme, or with one leaving it, inline code is 0.875 em.
func TestInlineCodeSizeWithoutTheme(t *testing.T) {
	for i, o := range []*Options{nil, {}} {
		th := DefaultTheme(ui.LightTheme())
		found := false
		for _, sp := range spansOf(t, "run `go test`", o) {
			if sp.Text == "go test" {
				found = true
				if want := th.em(0.875); style.Resolve(sp.Style).FontSize() != want {
					t.Errorf("options %d: code span size %v, want %v", i, style.Resolve(sp.Style).FontSize(), want)
				}
			}
		}
		if !found {
			t.Fatalf("options %d: no code span", i)
		}
	}
}

// OnLink handles every link, and an anchor it sets, read by Anchor, is
// scrolled to.
func TestViewOnLinkSetsAnchor(t *testing.T) {
	anchor := ui.NewSignal("")
	var clicked []string
	o := &Options{Anchor: anchor.Get, OnLink: func(dest string) bool {
		clicked = append(clicked, dest)
		if strings.HasPrefix(dest, "#") {
			anchor.Set(dest)
		}
		return true
	}}
	source := "[Jump](#target) [File](next.md)\n\n" + strings.Repeat("A paragraph before the destination.\n\n", 30) + "# Target\n\nDestination.\n"
	scroll := ui.NewScrollState()
	tt := ui.NewTester(func() {
		ui.ScrollView().TrackScroll(scroll).Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			View(source, o)
		})
	}, 400, 160)
	clickText(t, tt, "Jump File", "File")
	clickText(t, tt, "Jump File", "Jump")
	tt.Advance(time.Second)
	if len(clicked) != 2 || clicked[0] != "next.md" || clicked[1] != "#target" {
		t.Fatalf("OnLink got %q, want next.md and #target", clicked)
	}
	if scroll.Y() <= 0 {
		t.Fatal("the anchor OnLink set did not reveal its heading")
	}
	if len(tt.OpenedURLs()) != 0 {
		t.Fatalf("links escaped to the system opener: %q", tt.OpenedURLs())
	}
}

// Code streamed in parts becomes a link once CodeLink takes it whole.
func TestViewCodeLinkStreaming(t *testing.T) {
	asked := 0
	var opened []string
	o := &Options{Reveal: &Reveal{Unit: AtOnce, Fade: -1},
		CodeLink: func(code string) (string, bool) {
			asked++
			return "file:" + code, strings.Contains(code, "/")
		},
		OnLink: func(dest string) bool {
			opened = append(opened, dest)
			return true
		},
	}
	src := ui.NewSignal("")
	tt := ui.NewTester(func() { Stream(src, false, o) }, 600, 400)
	for _, part := range []string{"Open `a/b", ".go` now", " and `c/d.go`."} {
		src.Set(src.Peek() + part)
		tt.Frame()
	}
	clickText(t, tt, "Open a/b.go now and c/d.go.", "c/d.go")
	clickText(t, tt, "Open a/b.go now and c/d.go.", "a/b.go")
	if want := []string{"file:c/d.go", "file:a/b.go"}; strings.Join(opened, " ") != strings.Join(want, " ") {
		t.Errorf("opened %q, want %q", opened, want)
	}
	if asked == 0 {
		t.Error("never asked")
	}
}

// Options.Block is asked again for a block whose source changes without
// its length changing.
func TestBlockAskedAsItChanges(t *testing.T) {
	for _, tc := range []struct{ name, from, to string }{
		{"code", "```\nabc\n```\n", "```\nxyz\n```\n"},
		{"heading", "# abc\n", "# xyz\n"},
		{"paragraph", "abc\n", "xyz\n"},
		{"HTML", "<div>abc</div>\n", "<div>xyz</div>\n"},
		{"math", "$$\nabc\n$$\n", "$$\nxyz\n$$\n"},
		{"table", "| a | b |\n|---|---|\n| c | d\n", "| a | b |\n|---|---|\n| c | x\n"},
		{"list", "- abc\n- def\n", "- abc\n- xyz\n"},
		{"task", "- [ ] abc\n", "- [x] abc\n"},
		{"quote", "> abc\n", "> xyz\n"},
	} {
		src := ui.NewSignal(tc.from)
		tt := ui.NewTester(func() {
			View(src, &Options{Block: func(d *parser.Document, i int) bool {
				b := d.Block(i)
				if b.Parent != 0 {
					return false
				}
				ui.Text(d.Source()[b.Start:b.End])
				return true
			}})
		}, 400, 300)
		src.Set(tc.to)
		tt.Frame()
		if got, want := tt.Texts(), strings.TrimSuffix(tc.to, "\n"); len(got) != 1 || got[0] != want {
			t.Errorf("%s: shows %q, want %q", tc.name, got, want)
		}
	}
}

// Options.Block is not asked again for a block as only others change.
func TestBlockKeptAsOthersChange(t *testing.T) {
	const kept = "# Title\n\n```\ncode\n```\n\n"
	src := ui.NewSignal(kept + "one\n")
	asked := 0
	tt := ui.NewTester(func() {
		View(src, &Options{Block: func(d *parser.Document, i int) bool {
			if d.Block(i).Kind == parser.Paragraph {
				return false
			}
			asked++
			ui.Text("block")
			return true
		}})
	}, 400, 300)
	for _, s := range []string{"two\n", "three\n", "three and more\n"} {
		src.Set(kept + s)
		tt.Frame()
	}
	if asked != 2 {
		t.Errorf("asked %d times for two blocks that stay", asked)
	}
}

// TestStreamListItemGrownWhileDeferredDoesNotOverlap verifies that a Markdown
// list item laid out at 1 line, scrolled out of view (deferred), and then
// streamed to multiple lines updates its Row height so the following bullet
// never overlaps it when scrolled back into view.
func TestStreamListItemGrownWhileDeferredDoesNotOverlap(t *testing.T) {
	bullet0 := "- " + strings.Repeat("这是第一条很长的列表项，用来把后面的列表项推到视口之外触发延迟布局。", 24)
	bullet1Short := "\n- 等主线这轮测试跑完后"
	bullet1Mid := "\n- 等主线这轮测试跑完后，直接"
	bullet2Full := "\n- 如果还要直接升级 `reflect` skill 本身，也可以等主线收尾后单独改它的复盘提取维度与分流策略。"

	cases := []struct {
		name        string
		bullet1Full string
		want1       string
		finish      bool
	}{
		{
			name:        "plain-streaming",
			bullet1Full: "\n- 等主线这轮测试跑完后，直接跑一次复盘流程，把禁止错位绕检原则和报错文案收尾落盘，确保多行换行后不与下一条重叠。",
			want1:       "等主线这轮测试跑完后，直接跑一次复盘流程，把禁止错位绕检原则和报错文案收尾落盘，确保多行换行后不与下一条重叠。",
			finish:      false,
		},
		{
			name:        "codelink-settled",
			bullet1Full: "\n- 等主线这轮测试跑完后，直接跑一次 `/reflect`，把「禁止错位绕检」原则和 `design_guard_ast_test.go` 报错文案收尾落盘。",
			want1:       "等主线这轮测试跑完后，直接跑一次 /reflect，把「禁止错位绕检」原则和 design_guard_ast_test.go 报错文案收尾落盘。",
			finish:      true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := ui.NewSignal(bullet0 + bullet1Short + bullet2Full)
			done := ui.NewSignal(false)
			scroll := ui.NewScrollState()
			opts := &Options{
				PreserveLineBreaks: true,
				ShareSelection:     true,
				Reveal:             &Reveal{Unit: AtOnce, Fade: -1},
				CodeLink: func(code string) (string, bool) {
					if strings.HasPrefix(code, "/") || strings.HasSuffix(code, ".go") {
						return code, true
					}
					return "", false
				},
			}

			tt := ui.NewTester(func() {
				ui.ScrollView().TrackScroll(scroll).Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Padding(10, 16, 20, 16)).Children(func() {
						Stream(src, done, opts)
					})
				})
			}, 390, 400)
			defer tt.Close()

			// Lay out bullet 1 on-screen at 1 line.
			scroll.ScrollTo(0, 5000)
			tt.Frame()

			// Scroll away and mutate bullet 1 once (still 1 line -> list item Row becomes deferred).
			scroll.ScrollTo(0, 0)
			tt.Frame()
			src.Set(bullet0 + bullet1Mid + bullet2Full)
			tt.Frame()

			// Grow bullet 1 across multiple lines while still deferred.
			src.Set(bullet0 + tc.bullet1Full + bullet2Full)
			if tc.finish {
				done.Set(true)
			}
			tt.Frame()

			// Scroll back to the bottom and verify bullet 2 starts below bullet 1.
			scroll.ScrollTo(0, 5000)
			tt.Frame()

			b1, ok1 := tt.Find(tc.want1)
			b2, ok2 := tt.Find("如果还要直接升级 reflect skill 本身，也可以等主线收尾后单独改它的复盘提取维度与分流策略。")
			if !ok1 || !ok2 {
				t.Fatalf("missing list bullets after scroll: ok1=%v ok2=%v", ok1, ok2)
			}
			if b2.Y < b1.Y+b1.H-0.5 {
				t.Fatalf("bullet 2 overlaps bullet 1: b1=%+v (bottom %.1f) b2=%+v (top %.1f)", b1, b1.Y+b1.H, b2, b2.Y)
			}
		})
	}
}
