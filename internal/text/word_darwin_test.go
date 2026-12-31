//go:build darwin

package text

import "testing"

func TestWordRangeDarwinChineseSegmentation(t *testing.T) {
	cases := []struct {
		text    string
		runeIdx int
		want    string
	}{
		{"今天天气真好", 0, "今天"},
		{"今天天气真好", 1, "今天"},
		{"今天天气真好", 2, "天气"},
		{"今天天气真好", 3, "天气"},
		{"我喜欢人工智能技术", 3, "人工智能"},
		{"Go语言很有趣", 2, "语言"},
		{"你好👍世界", 3, "世界"},
	}
	for _, tc := range cases {
		s, e, ok := WordRange(tc.text, tc.runeIdx)
		if !ok {
			t.Fatalf("WordRange(%q, %d): expected ok=true", tc.text, tc.runeIdx)
		}
		got := string([]rune(tc.text)[s:e])
		if got != tc.want {
			t.Errorf("WordRange(%q, %d) = [%d,%d) %q, want %q", tc.text, tc.runeIdx, s, e, got, tc.want)
		}
	}
}
