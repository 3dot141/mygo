//go:build darwin

package text

import (
	"sync"
	"unicode/utf16"
	"unsafe"

	"github.com/ebitengine/purego"
)

// kCFStringTokenizerUnitWordBoundary = 4 (CoreFoundation/CFStringTokenizer.h).
// Matches UIKit UITextView / AppKit NSTextView double-tap word segmentation,
// including Chinese and Japanese dictionary-backed word boundaries.
const cfTokenizerUnitWordBoundary = 4

var (
	cfTokOnce        sync.Once
	cfTokReady       bool
	cfStrCreateChars uintptr
	cfTokCreate      uintptr
	cfTokGoToIndex   uintptr
	cfTokGetRange    uintptr
	cfTokRelease     uintptr
)

func initCFTokenizer() {
	cfTokOnce.Do(func() {
		cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil || cf == 0 {
			return
		}
		sym := func(name string) uintptr {
			p, err := purego.Dlsym(cf, name)
			if err != nil {
				return 0
			}
			return p
		}
		cfStrCreateChars = sym("CFStringCreateWithCharacters")
		cfTokCreate = sym("CFStringTokenizerCreate")
		cfTokGoToIndex = sym("CFStringTokenizerGoToTokenAtIndex")
		cfTokGetRange = sym("CFStringTokenizerGetCurrentTokenRange")
		cfTokRelease = sym("CFRelease")
		cfTokReady = cfStrCreateChars != 0 && cfTokCreate != 0 && cfTokGoToIndex != 0 && cfTokGetRange != 0 && cfTokRelease != 0
	})
}

// WordRange returns the [start, end) rune range of the natural-language word
// containing runeIdx inside paragraph s, using CoreFoundation's
// CFStringTokenizer (same engine as iOS UITextView / macOS NSTextView).
// Returns ok=false if unavailable or no valid word token covers runeIdx.
func WordRange(s string, runeIdx int) (start, end int, ok bool) {
	runes := []rune(s)
	n := len(runes)
	if n == 0 || runeIdx < 0 || runeIdx >= n {
		return 0, 0, false
	}
	initCFTokenizer()
	if !cfTokReady {
		return 0, 0, false
	}
	u16 := make([]uint16, 0, n)
	runeToU16 := make([]int, n+1)
	for i, r := range runes {
		runeToU16[i] = len(u16)
		u16 = utf16.AppendRune(u16, r)
	}
	runeToU16[n] = len(u16)
	if len(u16) == 0 {
		return 0, 0, false
	}

	cfStr, _, _ := purego.SyscallN(cfStrCreateChars, 0, uintptr(unsafe.Pointer(&u16[0])), uintptr(len(u16)))
	if cfStr == 0 {
		return 0, 0, false
	}
	defer purego.SyscallN(cfTokRelease, cfStr)

	tok, _, _ := purego.SyscallN(cfTokCreate, 0, cfStr, 0, uintptr(len(u16)), cfTokenizerUnitWordBoundary, 0)
	if tok == 0 {
		return 0, 0, false
	}
	defer purego.SyscallN(cfTokRelease, tok)

	targetU16 := runeToU16[runeIdx]
	tokType, _, _ := purego.SyscallN(cfTokGoToIndex, tok, uintptr(targetU16))
	if tokType == 0 {
		return 0, 0, false
	}
	locU, lenU, _ := purego.SyscallN(cfTokGetRange, tok)
	loc, length := int(locU), int(lenU)
	if loc < 0 || length <= 0 || loc+length > len(u16) {
		return 0, 0, false
	}

	// Map UTF-16 [loc, loc+length) back to rune indices.
	u16End := loc + length
	sr, er := 0, n
	for i := 0; i <= n; i++ {
		if runeToU16[i] >= loc {
			sr = i
			break
		}
	}
	for i := sr; i <= n; i++ {
		if runeToU16[i] >= u16End {
			er = i
			break
		}
	}
	if er <= sr {
		return 0, 0, false
	}
	return sr, er, true
}
