//go:build darwin

package ui

import (
	"testing"
	"unsafe"

	"github.com/ebitengine/purego"
)

func TestDarwinDecodeImageConvertsDisplayP3ToSRGBAndPreservesOrientation(t *testing.T) {
	cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_GLOBAL|purego.RTLD_NOW)
	if err != nil {
		t.Fatalf("dlopen CF: %v", err)
	}
	cg, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_GLOBAL|purego.RTLD_NOW)
	if err != nil {
		t.Fatalf("dlopen CG: %v", err)
	}
	iio, err := purego.Dlopen("/System/Library/Frameworks/ImageIO.framework/ImageIO", purego.RTLD_GLOBAL|purego.RTLD_NOW)
	if err != nil {
		t.Fatalf("dlopen ImageIO: %v", err)
	}

	var (
		cfDataCreateMutable func(alloc uintptr, cap int) uintptr
		cfDataGetLength     func(d uintptr) int
		cfDataGetBytePtr    func(d uintptr) unsafe.Pointer
		cfStringCreate      func(alloc uintptr, cstr string, enc uint32) uintptr
		cfRel               func(cf uintptr)
		cgSpaceCreate       func(name uintptr) uintptr
		cgCtxCreate         func(data unsafe.Pointer, w, h, bpc, bpr, space uintptr, info uint32) uintptr
		cgCtxMakeImage      func(ctx uintptr) uintptr
		cgCtxRel            func(ctx uintptr)
		cgImgRel            func(img uintptr)
		destCreateData      func(data, uti uintptr, count uintptr, opts uintptr) uintptr
		destAddImage        func(dest, img, props uintptr)
		destFinalize        func(dest uintptr) bool
	)
	purego.RegisterLibFunc(&cfDataCreateMutable, cf, "CFDataCreateMutable")
	purego.RegisterLibFunc(&cfDataGetLength, cf, "CFDataGetLength")
	purego.RegisterLibFunc(&cfDataGetBytePtr, cf, "CFDataGetBytePtr")
	purego.RegisterLibFunc(&cfStringCreate, cf, "CFStringCreateWithCString")
	purego.RegisterLibFunc(&cfRel, cf, "CFRelease")
	purego.RegisterLibFunc(&cgSpaceCreate, cg, "CGColorSpaceCreateWithName")
	purego.RegisterLibFunc(&cgCtxCreate, cg, "CGBitmapContextCreate")
	purego.RegisterLibFunc(&cgCtxMakeImage, cg, "CGBitmapContextCreateImage")
	purego.RegisterLibFunc(&cgCtxRel, cg, "CGContextRelease")
	purego.RegisterLibFunc(&cgImgRel, cg, "CGImageRelease")
	purego.RegisterLibFunc(&destCreateData, iio, "CGImageDestinationCreateWithData")
	purego.RegisterLibFunc(&destAddImage, iio, "CGImageDestinationAddImage")
	purego.RegisterLibFunc(&destFinalize, iio, "CGImageDestinationFinalize")

	p3Sym, err := purego.Dlsym(cg, "kCGColorSpaceDisplayP3")
	if err != nil {
		t.Fatalf("dlsym kCGColorSpaceDisplayP3: %v", err)
	}
	p3Space := cgSpaceCreate(*(*uintptr)(*(*unsafe.Pointer)(unsafe.Pointer(&p3Sym))))
	if p3Space == 0 {
		t.Fatal("failed to create Display P3 color space")
	}
	defer cfRel(p3Space)

	// Build a 2x2 Display P3 bitmap:
	// Top row (y=0): vibrant P3 coral-red (220, 60, 40, 255) -> in sRGB, R jumps significantly higher (>235)
	// while G drops lower (<50) because P3 primaries are wider than sRGB.
	// Bottom row (y=1): blue (40, 80, 220, 255) to verify row order is top-to-bottom (not flipped).
	pix := []byte{
		220, 60, 40, 255, 220, 60, 40, 255,
		40, 80, 220, 255, 40, 80, 220, 255,
	}
	const premulRGBA = 1 | (4 << 12)
	ctx := cgCtxCreate(unsafe.Pointer(&pix[0]), 2, 2, 8, 8, p3Space, premulRGBA)
	if ctx == 0 {
		t.Fatal("failed to create Display P3 bitmap context")
	}
	cgImg := cgCtxMakeImage(ctx)
	cgCtxRel(ctx)
	if cgImg == 0 {
		t.Fatal("failed to create CGImage")
	}
	defer cgImgRel(cgImg)

	mutData := cfDataCreateMutable(0, 0)
	defer cfRel(mutData)
	uti := cfStringCreate(0, "public.png", 0x08000100) // kCFStringEncodingUTF8
	defer cfRel(uti)
	dest := destCreateData(mutData, uti, 1, 0)
	if dest == 0 {
		t.Fatal("failed to create PNG image destination")
	}
	destAddImage(dest, cgImg, 0)
	ok := destFinalize(dest)
	cfRel(dest)
	if !ok {
		t.Fatal("CGImageDestinationFinalize failed")
	}

	n := cfDataGetLength(mutData)
	pngBytes := make([]byte, n)
	copy(pngBytes, unsafe.Slice((*byte)(cfDataGetBytePtr(mutData)), n))

	if !hasEmbeddedColorProfile(pngBytes) {
		t.Fatalf("expected Display P3 PNG to report embedded ICC profile")
	}
	got, err := decodeImage(pngBytes)
	if err != nil {
		t.Fatalf("decodeImage(Display P3 PNG): %v", err)
	}
	if got.W != 2 || got.H != 2 {
		t.Fatalf("unexpected decoded size %dx%d", got.W, got.H)
	}
	// Top-left pixel (row 0): must be color-converted to sRGB (R > 235, G < 52), NOT raw P3 (220, 60, 40).
	r0, g0, b0, a0 := got.Pix[0], got.Pix[1], got.Pix[2], got.Pix[3]
	if r0 <= 235 || g0 >= 52 || a0 != 255 {
		t.Fatalf("expected Display P3 (220,60,40) converted to vivid sRGB (R>235, G<52), got (%d,%d,%d,%d)", r0, g0, b0, a0)
	}
	// Bottom-left pixel (row 1): must be the blue row (B > 200, R < 60), verifying non-flipped orientation.
	off1 := 4 * 2
	r1, g1, b1, a1 := got.Pix[off1], got.Pix[off1+1], got.Pix[off1+2], got.Pix[off1+3]
	if b1 <= 200 || r1 >= 60 || a1 != 255 {
		t.Fatalf("expected bottom row to be blue (non-flipped), got (%d,%d,%d,%d)", r1, g1, b1, a1)
	}
}

func TestDarwinDecodeHEICAndScaledAndRGBA(t *testing.T) {
	cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_GLOBAL|purego.RTLD_NOW)
	if err != nil {
		t.Fatalf("dlopen CF: %v", err)
	}
	cg, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_GLOBAL|purego.RTLD_NOW)
	if err != nil {
		t.Fatalf("dlopen CG: %v", err)
	}
	iio, err := purego.Dlopen("/System/Library/Frameworks/ImageIO.framework/ImageIO", purego.RTLD_GLOBAL|purego.RTLD_NOW)
	if err != nil {
		t.Fatalf("dlopen ImageIO: %v", err)
	}

	var (
		cfDataCreateMutable func(alloc uintptr, cap int) uintptr
		cfDataGetLength     func(d uintptr) int
		cfDataGetBytePtr    func(d uintptr) unsafe.Pointer
		cfStringCreate      func(alloc uintptr, cstr string, enc uint32) uintptr
		cfRel               func(cf uintptr)
		cgSpaceCreate       func(name uintptr) uintptr
		cgCtxCreate         func(data unsafe.Pointer, w, h, bpc, bpr, space uintptr, info uint32) uintptr
		cgCtxMakeImage      func(ctx uintptr) uintptr
		cgCtxRel            func(ctx uintptr)
		cgImgRel            func(img uintptr)
		destCreateData      func(data, uti uintptr, count uintptr, opts uintptr) uintptr
		destAddImage        func(dest, img, props uintptr)
		destFinalize        func(dest uintptr) bool
	)
	purego.RegisterLibFunc(&cfDataCreateMutable, cf, "CFDataCreateMutable")
	purego.RegisterLibFunc(&cfDataGetLength, cf, "CFDataGetLength")
	purego.RegisterLibFunc(&cfDataGetBytePtr, cf, "CFDataGetBytePtr")
	purego.RegisterLibFunc(&cfStringCreate, cf, "CFStringCreateWithCString")
	purego.RegisterLibFunc(&cfRel, cf, "CFRelease")
	purego.RegisterLibFunc(&cgSpaceCreate, cg, "CGColorSpaceCreateWithName")
	purego.RegisterLibFunc(&cgCtxCreate, cg, "CGBitmapContextCreate")
	purego.RegisterLibFunc(&cgCtxMakeImage, cg, "CGBitmapContextCreateImage")
	purego.RegisterLibFunc(&cgCtxRel, cg, "CGContextRelease")
	purego.RegisterLibFunc(&cgImgRel, cg, "CGImageRelease")
	purego.RegisterLibFunc(&destCreateData, iio, "CGImageDestinationCreateWithData")
	purego.RegisterLibFunc(&destAddImage, iio, "CGImageDestinationAddImage")
	purego.RegisterLibFunc(&destFinalize, iio, "CGImageDestinationFinalize")

	srgbSym, err := purego.Dlsym(cg, "kCGColorSpaceSRGB")
	if err != nil {
		t.Fatalf("dlsym kCGColorSpaceSRGB: %v", err)
	}
	srgbSpace := cgSpaceCreate(*(*uintptr)(*(*unsafe.Pointer)(unsafe.Pointer(&srgbSym))))
	if srgbSpace == 0 {
		t.Fatal("failed to create sRGB color space")
	}
	defer cfRel(srgbSpace)

	const srcW, srcH = 64, 48
	pix := make([]byte, 4*srcW*srcH)
	for y := 0; y < srcH; y++ {
		for x := 0; x < srcW; x++ {
			off := 4 * (y*srcW + x)
			if y < srcH/2 {
				pix[off], pix[off+1], pix[off+2], pix[off+3] = 230, 40, 30, 255
			} else {
				pix[off], pix[off+1], pix[off+2], pix[off+3] = 30, 80, 230, 255
			}
		}
	}
	const premulRGBA = 1 | (4 << 12)
	ctx := cgCtxCreate(unsafe.Pointer(&pix[0]), srcW, srcH, 8, 4*srcW, srgbSpace, premulRGBA)
	if ctx == 0 {
		t.Fatal("failed to create sRGB bitmap context")
	}
	cgImg := cgCtxMakeImage(ctx)
	cgCtxRel(ctx)
	if cgImg == 0 {
		t.Fatal("failed to create CGImage")
	}
	defer cgImgRel(cgImg)

	mutData := cfDataCreateMutable(0, 0)
	defer cfRel(mutData)
	uti := cfStringCreate(0, "public.heic", 0x08000100)
	defer cfRel(uti)
	dest := destCreateData(mutData, uti, 1, 0)
	if dest == 0 {
		t.Fatal("failed to create HEIC image destination")
	}
	destAddImage(dest, cgImg, 0)
	ok := destFinalize(dest)
	cfRel(dest)
	if !ok {
		t.Fatal("CGImageDestinationFinalize(HEIC) failed")
	}

	n := cfDataGetLength(mutData)
	heicBytes := make([]byte, n)
	copy(heicBytes, unsafe.Slice((*byte)(cfDataGetBytePtr(mutData)), n))

	fullBmp, err := DecodeBitmap(heicBytes)
	if err != nil {
		t.Fatalf("DecodeBitmap(HEIC): %v", err)
	}
	if w, h := fullBmp.Size(); w != srcW || h != srcH {
		t.Fatalf("DecodeBitmap(HEIC) size = %dx%d, want %dx%d", w, h, srcW, srcH)
	}
	rgba := fullBmp.RGBA()
	if rgba == nil || rgba.Bounds().Dx() != srcW || rgba.Bounds().Dy() != srcH {
		t.Fatalf("Bitmap.RGBA() bounds = %v, want %dx%d", rgba, srcW, srcH)
	}
	topPx := rgba.RGBAAt(srcW/2, 4)
	if topPx.R < 180 || topPx.B > 80 {
		t.Fatalf("expected reddish top pixel from HEIC RGBA, got %+v", topPx)
	}

	scaledBmp, err := DecodeBitmapScaled(heicBytes, 32)
	if err != nil {
		t.Fatalf("DecodeBitmapScaled(HEIC, 32): %v", err)
	}
	if w, h := scaledBmp.Size(); w != 32 || h != 24 {
		t.Fatalf("DecodeBitmapScaled(HEIC, 32) size = %dx%d, want 32x24", w, h)
	}
}
