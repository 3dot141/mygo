package video

import (
	"image/color"
	"testing"
	"unsafe"

	"github.com/ebitengine/purego"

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
