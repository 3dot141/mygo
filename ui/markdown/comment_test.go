package markdown

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestViewHidesHTMLCommentBlocks(t *testing.T) {
	const src = "Done.\n\n<!-- GOAL_COMPLETE -->\n\nNext para.\n\n<!-- multi\nline comment -->\n"
	tt := ui.NewTester(func() { View(src, nil) }, 600, 300)
	tt.Frame()
	texts := tt.Texts()
	for _, txt := range texts {
		if strings.Contains(txt, "GOAL_COMPLETE") || strings.Contains(txt, "<!--") || strings.Contains(txt, "multi") {
			t.Fatalf("HTML comment leaked into view: %q", texts)
		}
	}
	if !slices.ContainsFunc(texts, func(s string) bool { return strings.Contains(s, "Done.") }) ||
		!slices.ContainsFunc(texts, func(s string) bool { return strings.Contains(s, "Next para.") }) {
		t.Fatalf("visible prose missing after hiding comments: %q", texts)
	}
}
