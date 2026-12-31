//go:build darwin

package ui

import (
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"

	"github.com/egoist/mygo/internal/scene"
)

const darwinColorManaged = true

type cgRect struct {
	x, y, w, h float64
}

var (
	imgIOOnce sync.Once
	imgIOOK   bool

	cfDataCreate       func(allocator uintptr, bytes unsafe.Pointer, length int) uintptr
	cfRelease          func(cf uintptr)
	cfDictGetValue     func(dict, key uintptr) uintptr
	cfNumberGetValue   func(num uintptr, numType int, valuePtr unsafe.Pointer) bool
	cgImgSrcCreateData func(data, options uintptr) uintptr
	cgImgSrcCreateImg  func(src uintptr, index uintptr, options uintptr) uintptr
	cgImgSrcCopyProps  func(src uintptr, index uintptr, options uintptr) uintptr
	cgImgGetWidth      func(img uintptr) uintptr
	cgImgGetHeight     func(img uintptr) uintptr
	cgImgRelease       func(img uintptr)
	cgBitmapCtxCreate  func(data unsafe.Pointer, w, h, bpc, bpr, space uintptr, info uint32) uintptr
	cgCtxDrawImage     func(ctx uintptr, rect cgRect, img uintptr)
	cgCtxRelease       func(ctx uintptr)

	cgColorSpaceSRGB     uintptr
	cgImgPropOrientation uintptr
)

func loadImageIO() bool {
	imgIOOnce.Do(func() {
		defer func() {
			if recover() != nil {
				imgIOOK = false
			}
		}()
		open := func(path string) uintptr {
			h, err := purego.Dlopen(path, purego.RTLD_GLOBAL|purego.RTLD_NOW)
			if err != nil {
				panic(err)
			}
			return h
		}
		cf := open("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation")
		cg := open("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics")
		iio := open("/System/Library/Frameworks/ImageIO.framework/ImageIO")

		purego.RegisterLibFunc(&cfDataCreate, cf, "CFDataCreate")
		purego.RegisterLibFunc(&cfRelease, cf, "CFRelease")
		purego.RegisterLibFunc(&cfDictGetValue, cf, "CFDictionaryGetValue")
		purego.RegisterLibFunc(&cfNumberGetValue, cf, "CFNumberGetValue")
		purego.RegisterLibFunc(&cgImgSrcCreateData, iio, "CGImageSourceCreateWithData")
		purego.RegisterLibFunc(&cgImgSrcCreateImg, iio, "CGImageSourceCreateImageAtIndex")
		purego.RegisterLibFunc(&cgImgSrcCopyProps, iio, "CGImageSourceCopyPropertiesAtIndex")
		purego.RegisterLibFunc(&cgImgGetWidth, cg, "CGImageGetWidth")
		purego.RegisterLibFunc(&cgImgGetHeight, cg, "CGImageGetHeight")
		purego.RegisterLibFunc(&cgImgRelease, cg, "CGImageRelease")
		purego.RegisterLibFunc(&cgBitmapCtxCreate, cg, "CGBitmapContextCreate")
		purego.RegisterLibFunc(&cgCtxDrawImage, cg, "CGContextDrawImage")
		purego.RegisterLibFunc(&cgCtxRelease, cg, "CGContextRelease")

		symPtr := func(lib uintptr, name string) uintptr {
			p, err := purego.Dlsym(lib, name)
			if err != nil {
				panic(err)
			}
			return *(*uintptr)(*(*unsafe.Pointer)(unsafe.Pointer(&p)))
		}
		var createSpace func(name uintptr) uintptr
		purego.RegisterLibFunc(&createSpace, cg, "CGColorSpaceCreateWithName")
		cgColorSpaceSRGB = createSpace(symPtr(cg, "kCGColorSpaceSRGB"))
		cgImgPropOrientation = symPtr(iio, "kCGImagePropertyOrientation")
		imgIOOK = cgColorSpaceSRGB != 0
	})
	return imgIOOK
}

// maxDarwinDecodedPixels caps ImageIO bitmap allocations at 128M pixels (~512 MiB).
const maxDarwinDecodedPixels = 128 << 20

// decodeImageColorManaged decodes data via Apple's ImageIO + CoreGraphics into
// premultiplied sRGB RGBA8888 so embedded Display P3 / AdobeRGB / BT.2020 ICC
// profiles (and HEIC/HEIF containers) render with accurate sRGB colors on both
// macOS and iOS instead of looking desaturated/washed out.
func decodeImageColorManaged(data []byte) (*scene.Image, bool) {
	return decodeImageColorManagedScaled(data, 0)
}

// decodeImageColorManagedScaled decodes data via Apple's ImageIO + CoreGraphics
// directly into a premultiplied sRGB RGBA8888 buffer capped at maxSide pixels
// on its longest edge (when maxSide > 0), avoiding full-resolution RGBA
// allocations for HEIC/HEIF and wide-gamut thumbnails on macOS and iOS.
func decodeImageColorManagedScaled(data []byte, maxSide int) (*scene.Image, bool) {
	if len(data) == 0 || !loadImageIO() {
		return nil, false
	}
	cfData := cfDataCreate(0, unsafe.Pointer(&data[0]), len(data))
	if cfData == 0 {
		return nil, false
	}
	defer cfRelease(cfData)

	src := cgImgSrcCreateData(cfData, 0)
	if src == 0 {
		return nil, false
	}
	defer cfRelease(src)

	cgImg := cgImgSrcCreateImg(src, 0, 0)
	if cgImg == 0 {
		return nil, false
	}
	defer cgImgRelease(cgImg)

	w := int(cgImgGetWidth(cgImg))
	h := int(cgImgGetHeight(cgImg))
	if w <= 0 || h <= 0 || uint64(w)*uint64(h) > maxDarwinDecodedPixels {
		return nil, false
	}
	dstW, dstH := shrunkSize(w, h, maxSide)
	if dstW <= 0 || dstH <= 0 || uint64(dstW)*uint64(dstH) > maxDarwinDecodedPixels {
		return nil, false
	}

	pix := make([]byte, 4*dstW*dstH)
	// kCGImageAlphaPremultipliedLast (1) | kCGBitmapByteOrder32Big (4 << 12)
	const premulRGBA = 1 | (4 << 12)
	ctx := cgBitmapCtxCreate(unsafe.Pointer(&pix[0]), uintptr(dstW), uintptr(dstH), 8, uintptr(4*dstW), cgColorSpaceSRGB, premulRGBA)
	if ctx == 0 {
		return nil, false
	}
	cgCtxDrawImage(ctx, cgRect{w: float64(dstW), h: float64(dstH)}, cgImg)
	cgCtxRelease(ctx)

	out := scene.NewImageRGBA(dstW, dstH, pix)
	// Apply EXIF/container orientation from ImageIO properties (works for JPEG, HEIC, TIFF, PNG).
	orientVal := 0
	if cgImgPropOrientation != 0 {
		if props := cgImgSrcCopyProps(src, 0, 0); props != 0 {
			if num := cfDictGetValue(props, cgImgPropOrientation); num != 0 {
				var v int32
				const cfNumberSInt32Type = 3
				if cfNumberGetValue(num, cfNumberSInt32Type, unsafe.Pointer(&v)) {
					orientVal = int(v)
				}
			}
			cfRelease(props)
		}
	}
	if orientVal <= 1 {
		orientVal = exifOrientation(data)
	}
	if orientVal > 1 {
		out = orient(out, orientVal)
	}
	return out, true
}
