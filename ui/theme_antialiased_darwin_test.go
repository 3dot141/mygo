//go:build darwin && !ios

package ui

import (
	"testing"

	"github.com/egoist/mygo/style"
)

func TestThemeAntialiasedHotToggleProducesThinnerGlyphsOnMacOS(t *testing.T) {
	crisp := NewSignal(false)
	tt := NewTester(func() {
		c := Current()
		Effect(func() {
			th := DarkTheme()
			th.Antialiased = crisp.Get()
			c.SetTheme(th)
		})
		Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(12), style.Background(style.Hex("#000000"))).Children(func() {
			Text("Halo Sharp Typography 锋利字体").Style(style.FontSize(14), style.TextColor(style.Hex("#FFFFFF")))
		})
	}, 360, 80)
	defer tt.Close()

	measureInk := func() int {
		tt.Frame()
		img := tt.Image()
		b := img.Bounds()
		ink := 0
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				ink += int(img.RGBAAt(x, y).G)
			}
		}
		return ink
	}

	smoothed := measureInk()
	crisp.Set(true)
	flat := measureInk()
	crisp.Set(false)
	restored := measureInk()

	if flat <= 0 || smoothed <= 0 {
		t.Fatalf("expected positive glyph ink, got smoothed=%d flat=%d", smoothed, flat)
	}
	if flat >= smoothed {
		t.Fatalf("expected Theme.Antialiased=true to produce thinner unsmoothed glyphs on macOS: flat=%d >= smoothed=%d", flat, smoothed)
	}
	if restored != smoothed {
		t.Fatalf("expected hot-toggling Theme.Antialiased back to false to restore smoothed ink: restored=%d != smoothed=%d", restored, smoothed)
	}
	t.Logf("macOS glyph ink (white on black): smoothed=%d, antialiased(flat)=%d (%.1f%% thinner)", smoothed, flat, 100*float64(smoothed-flat)/float64(smoothed))
}
