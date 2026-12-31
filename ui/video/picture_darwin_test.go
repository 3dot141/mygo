package video

import (
	"image/color"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// TestPicturePixelBuffer checks that a pixel buffer in NV12, P010 (10-bit
// x420/xf20), or BGRA shows its colors, and that one in an unsupported format
// gives an empty picture.
func TestPicturePixelBuffer(t *testing.T) {
	if err := loadCoreVideo(); err != nil {
		t.Fatal(err)
	}
	cv, err := purego.Dlopen("/System/Library/Frameworks/CoreVideo.framework/CoreVideo", purego.RTLD_GLOBAL|purego.RTLD_NOW)
	if err != nil {
		t.Fatal(err)
	}
	var create func(alloc uintptr, w, h uint, format uint32, attrs uintptr, out *uintptr) int32
	purego.RegisterLibFunc(&create, cv, "CVPixelBufferCreate")
	for _, tc := range []struct {
		name     string
		format   uint32
		planes   []byte   // 8-bit plane fills (white)
		planes16 []uint16 // 16-bit plane fills (white, MSB-aligned 10-bit)
		empty    bool
	}{
		{"BGRA", cvPixelFormatBGRA, []byte{255}, nil, false},
		{"420v", cvPixelFormat420v, []byte{235, 128}, nil, false},
		{"420f", cvPixelFormat420f, []byte{255, 128}, nil, false},
		{"x420, 10 bits", cvPixelFormatX420, nil, []uint16{940 << 6, 512 << 6}, false},
		{"2vuy", 0x32767579, nil, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf uintptr
			if create(0, 4, 4, tc.format, 0, &buf) != 0 {
				t.Fatal("cannot create a CVPixelBuffer")
			}
			defer cvBufferRelease(buf)
			cvPixelBufferLock(buf, 0)
			for p, v := range tc.planes {
				rows := 4 >> p
				pix := unsafe.Slice((*byte)(cvPixelBufferPlaneBase(buf, uint(p))), rows*int(cvPixelBufferPlaneStride(buf, uint(p))))
				for i := range pix {
					pix[i] = v
				}
			}
			for p, v := range tc.planes16 {
				rows := 4 >> p
				stride := int(cvPixelBufferPlaneStride(buf, uint(p)))
				pix := unsafe.Slice((*byte)(cvPixelBufferPlaneBase(buf, uint(p))), rows*stride)
				for i := 0; i+1 < len(pix); i += 2 {
					pix[i] = byte(v)
					pix[i+1] = byte(v >> 8)
				}
			}
			cvPixelBufferUnlock(buf, 0)
			pic := PicturePixelBuffer(buf)
			if empty := pic == (ui.VideoPicture{}); empty != tc.empty {
				t.Fatalf("empty %v, want %v", empty, tc.empty)
			}
			if tc.empty {
				return
			}
			if got, want := show(t, pic), (color.RGBA{255, 255, 255, 255}); !closeColor(got, want) {
				t.Errorf("shows %v, want %v", got, want)
			}
		})
	}
}

type stepPictures struct {
	pics []ui.VideoPicture
	idx  int
	sent int
	wake func()
}

func (e *stepPictures) SetWake(fn func()) { e.wake = fn }
func (e *stepPictures) Frame(time.Time) (ui.VideoPicture, bool, bool) {
	if e.idx >= len(e.pics) {
		return ui.VideoPicture{}, false, false
	}
	changed := e.sent <= e.idx
	e.sent = e.idx + 1
	return e.pics[e.idx], changed, true
}
func (e *stepPictures) Interval() time.Duration       { return 0 }
func (e *stepPictures) State() (ui.VideoState, error) { return ui.VideoReady, nil }
func (e *stepPictures) Size() (int, int)              { return 4, 4 }
func (e *stepPictures) Duration() time.Duration       { return 0 }
func (e *stepPictures) Position() time.Duration       { return 0 }
func (e *stepPictures) Play()                         {}
func (e *stepPictures) Pause()                        {}
func (e *stepPictures) Seek(time.Duration)            {}
func (e *stepPictures) SetLoop(bool)                  {}
func (e *stepPictures) SetRate(float64)               {}
func (e *stepPictures) SetVolume(float64)             {}
func (e *stepPictures) SetMuted(bool)                 {}
func (e *stepPictures) Close() error                  { return nil }

// TestOneShotPixelBufferReleasesDeterministicallyWithoutGC verifies that
// AVFoundation one-shot CVPixelBuffer pictures release their retained buffer
// immediately when superseded by the next frame and when a closed player's
// views unmount, without waiting for Go GC (preventing off-heap IOSurface
// memory pile-up and iOS memory warnings during playback).
func TestOneShotPixelBufferReleasesDeterministicallyWithoutGC(t *testing.T) {
	if err := loadCoreVideo(); err != nil {
		t.Fatal(err)
	}
	cv, err := purego.Dlopen("/System/Library/Frameworks/CoreVideo.framework/CoreVideo", purego.RTLD_GLOBAL|purego.RTLD_NOW)
	if err != nil {
		t.Fatal(err)
	}
	cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_GLOBAL|purego.RTLD_NOW)
	if err != nil {
		t.Fatal(err)
	}
	var create func(alloc uintptr, w, h uint, format uint32, attrs uintptr, out *uintptr) int32
	var retainCount func(cfObj uintptr) int
	purego.RegisterLibFunc(&create, cv, "CVPixelBufferCreate")
	purego.RegisterLibFunc(&retainCount, cf, "CFGetRetainCount")

	var buf1, buf2 uintptr
	if create(0, 4, 4, cvPixelFormatBGRA, 0, &buf1) != 0 {
		t.Fatal("cannot create buf1")
	}
	defer cvBufferRelease(buf1)
	if create(0, 4, 4, cvPixelFormatBGRA, 0, &buf2) != 0 {
		t.Fatal("cannot create buf2")
	}
	defer cvBufferRelease(buf2)

	eng := &stepPictures{
		pics: []ui.VideoPicture{
			picturePixelBufferWithCLL(buf1, 0, true),
			picturePixelBufferWithCLL(buf2, 0, true),
		},
	}
	if rc := retainCount(buf1); rc != 2 {
		t.Fatalf("buf1 retain count before show = %d, want 2", rc)
	}
	if rc := retainCount(buf2); rc != 2 {
		t.Fatalf("buf2 retain count before show = %d, want 2", rc)
	}

	p := ui.NewEngineVideoPlayer(eng)
	visible := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		ui.Show(visible, func() {
			ui.Video(p).Fit(ui.FillBox).Style(style.Width(16), style.Height(16))
		})
	}, 16, 16)
	defer tt.Close()

	// Frame 1 displayed: buf1 still retained by the active picture.
	tt.Frame()
	if rc := retainCount(buf1); rc != 2 {
		t.Fatalf("buf1 retain count while active = %d, want 2", rc)
	}

	// Advance to frame 2 WITHOUT triggering Go GC: buf1 must be released immediately.
	eng.idx = 1
	if eng.wake != nil {
		eng.wake()
	}
	tt.Frame()
	if rc := retainCount(buf1); rc != 1 {
		t.Fatalf("buf1 retain count after supersede = %d, want 1 (released without GC)", rc)
	}
	if rc := retainCount(buf2); rc != 2 {
		t.Fatalf("buf2 retain count while active = %d, want 2", rc)
	}

	// Close player and unmount its Video view WITHOUT GC: buf2 must also release immediately.
	p.Close()
	visible.Set(false)
	tt.Frame()
	if rc := retainCount(buf2); rc != 1 {
		t.Fatalf("buf2 retain count after close+unmount = %d, want 1 (released without GC)", rc)
	}

	// Run GC afterwards to verify AddCleanup was stopped and does not double-release.
	eng.pics = nil
	runtime.GC()
	runtime.GC()
	if rc := retainCount(buf1); rc != 1 {
		t.Fatalf("buf1 retain count after GC = %d, want 1", rc)
	}
	if rc := retainCount(buf2); rc != 1 {
		t.Fatalf("buf2 retain count after GC = %d, want 1", rc)
	}
}
