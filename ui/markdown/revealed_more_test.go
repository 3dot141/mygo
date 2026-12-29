package markdown

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// revealChat is a chat's reply streamed, its time stamp shown below it
// once it is done and Revealed.
type revealChat struct {
	text *ui.Signal[string]
	done *ui.Signal[bool]
	md   *ViewElement
}

func newRevealChat(t *testing.T, text string, o *Options, w, h float32) (*revealChat, *ui.Tester) {
	m := &revealChat{text: ui.NewSignal(text), done: ui.NewSignal(false)}
	tt := ui.NewTester(func() {
		ui.Column().Children(func() {
			m.md = Stream(m.text, m.done, o)
			ui.Show(func() bool { return m.done.Get() && m.md.Revealed().Get() }, func() { ui.Text("12:04") })
		})
	}, w, h)
	return m, tt
}

func (m *revealChat) revealed() bool { return m.md.Revealed().Peek() }

// shows returns the text of the reply the view shows, without the time.
func shows(tt *ui.Tester) string {
	return strings.TrimSuffix(strings.Join(tt.Texts(), ""), "12:04")
}

// A Stream revealed turns unrevealed as more text comes, and revealed
// again once that shows.
func TestRevealedGrows(t *testing.T) {
	m, tt := newRevealChat(t, "First words. ", &Options{}, 600, 400)
	settle := func(what string) {
		t.Helper()
		for range 100 {
			if m.revealed() {
				return
			}
			tt.Advance(16 * time.Millisecond)
		}
		t.Fatalf("%s: never revealed", what)
	}
	settle("the first words")
	m.text.Set(m.text.Peek() + strings.Repeat("and more words ", 20))
	tt.Frame()
	if m.revealed() {
		t.Fatal("still revealed as more text came")
	}
	settle("more text")
	if got, want := shows(tt), strings.TrimSpace(m.text.Peek()); got != want {
		t.Errorf("revealed, showing %q, want %q", got, want)
	}
	m.done.Set(true)
	tt.Frame()
	if !m.revealed() || !tt.HasText("12:04") {
		t.Error("done with all shown, not revealed")
	}
}

// Without a fade, by Reveal.Fade or the desktop's Reduce Motion, text is
// revealed once its last word shows, and the view asks for no more
// frames.
func TestRevealedWithoutFade(t *testing.T) {
	text := strings.Repeat("word ", 100)
	for _, c := range []struct {
		name   string
		o      *Options
		reduce bool
	}{
		{"negative fade", &Options{Reveal: &Reveal{Fade: -1}}, false},
		{"reduce motion", &Options{}, true},
	} {
		m, tt := newRevealChat(t, "", c.o, 600, 800)
		if c.reduce {
			tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1})
		}
		m.text.Set(text)
		tt.Frame()
		for range 200 {
			all := shows(tt) == strings.TrimSpace(text)
			if m.revealed() != all {
				t.Fatalf("%s: Revealed is %v with all shown %v", c.name, m.revealed(), all)
			}
			if all {
				break
			}
			tt.Advance(16 * time.Millisecond)
		}
		if !m.revealed() {
			t.Errorf("%s: never revealed", c.name)
		}
		if tt.FrameRequested() || tt.Timers() > 0 {
			t.Errorf("%s: the view still asks for frames once revealed (%d timers)", c.name, tt.Timers())
		}
	}
}

// A sentence Stream holds back keeps the view unrevealed, without frames,
// until the stream is done and shows it.
func TestRevealedBySentence(t *testing.T) {
	m, tt := newRevealChat(t, "A whole sentence. And half of", &Options{Reveal: &Reveal{Unit: BySentence, Fade: -1}}, 600, 400)
	tt.Advance(time.Second)
	if m.revealed() {
		t.Error("revealed with a sentence held back")
	}
	if tt.FrameRequested() || tt.Timers() > 0 {
		t.Errorf("the view asks for frames while a sentence waits for its end (%d timers)", tt.Timers())
	}
	m.done.Set(true)
	tt.Frame()
	tt.Advance(time.Second)
	if !m.revealed() || !tt.HasText("12:04") {
		t.Errorf("done: not revealed, showing %q", shows(tt))
	}
}

// With Reveal.ShowInitial, remounting a streaming view shows already-received
// text immediately without fading or replaying it, while text arriving
// afterward still reveals and fades in smoothly.
func TestRevealShowInitialSkipsRemountReplayAndFadesDelta(t *testing.T) {
	const initial = "已有正文不会重放。"
	m, tt := newRevealChat(t, initial, &Options{Reveal: &Reveal{ShowInitial: true}}, 600, 400)
	if got := shows(tt); got != initial {
		t.Fatalf("first frame showed %q, want %q", got, initial)
	}
	if !m.revealed() {
		t.Fatal("initial text with ShowInitial was not immediately revealed")
	}
	if tt.Timers() > 0 {
		t.Fatalf("ShowInitial scheduled %d timers with no new delta", tt.Timers())
	}

	// Appending new text afterward reveals smoothly with fade-in.
	const delta = "后续新吐出的内容继续淡入。"
	m.text.Set(initial + delta)
	tt.Frame()
	if m.revealed() {
		t.Fatal("appended delta should not be immediately revealed")
	}
	faded := false
	for range 40 {
		tt.Advance(16 * time.Millisecond)
		if m.md.st.reveal.fading() {
			faded = true
		}
		if m.revealed() {
			break
		}
	}
	if !faded {
		t.Error("appended delta did not fade in")
	}
	if !m.revealed() || shows(tt) != initial+delta {
		t.Fatalf("after reveal: revealed=%v shows=%q", m.revealed(), shows(tt))
	}

	// Starting empty with ShowInitial still reveals the very first tokens smoothly.
	m2, tt2 := newRevealChat(t, "", &Options{Reveal: &Reveal{ShowInitial: true}}, 600, 400)
	m2.text.Set("首句新词也会平滑淡入。")
	tt2.Frame()
	if m2.revealed() {
		t.Fatal("first tokens arriving after empty mount should reveal smoothly")
	}
	for range 40 {
		tt2.Advance(16 * time.Millisecond)
		if m2.revealed() {
			break
		}
	}
	if !m2.revealed() || shows(tt2) != "首句新词也会平滑淡入。" {
		t.Fatalf("empty mount reveal failed: revealed=%v shows=%q", m2.revealed(), shows(tt2))
	}
}
