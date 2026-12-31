//go:build !darwin

package text

// WordRange falls back to WordBoundary on platforms without CoreFoundation.
func WordRange(s string, runeIdx int) (start, end int, ok bool) {
	return 0, 0, false
}
