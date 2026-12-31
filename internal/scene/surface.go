package scene

import (
	"math"
	"sync/atomic"
)

var lastNativeID atomic.Uint64

// NextNativeID returns a process-wide unique identifier for a Surface.Native
// shared texture, so all producers in an app (ui.Video engines, native.Texture,
// custom decoders) share one namespace in renderer caches.
func NextNativeID() uint64 { return lastNativeID.Add(1) }

// A Surface is a picture that a system decoder left where it decoded it,
// a frame of video, which renderers sample where it is rather than upload
// as RGBA (Image.Surface). The image showing it keeps W and H, and its
// version changes with each frame; its Pixels, which the CPU renderer
// draws and blurs read, come from its Restore, which converts the frame.
type Surface struct {
	// Format is how the pixels are laid out: SurfaceNV12's luma, then
	// chroma at half the size both ways, Cb and Cr interleaved, which
	// renderers convert to RGB with Matrix as they sample them; or
	// SurfaceBGRA, opaque or premultiplied as Image's pixels are.
	Format SurfaceFormat
	Matrix YUVMatrix
	// Primaries and Transfer describe the color gamut and EOTF of video
	// frames when they differ from standard SDR BT.709/sRGB.
	Primaries ColorPrimaries
	Transfer  TransferFunction
	// MaxCLL is the video's maximum content light level in nits (from clli),
	// or 0 when unknown.
	MaxCLL float32
	// DisplaySize is the size in square pixels for fitting the picture.
	// Zero uses the image's W and H, which always size the planes.
	DisplaySize [2]float32
	// Planes are the frame in memory, for renderers to upload: the luma
	// and the chroma of NV12, or BGRA's one. Nil for a frame only on the
	// GPU, as Native has it.
	Planes [2]Plane
	// Native is the frame on the GPU, as the platform's renderer takes it:
	// a CVPixelBufferRef on macOS, which Metal wraps as textures; on
	// Windows the NT handle of a shared Direct3D 11 texture in BGRA with a
	// keyed mutex, which Direct3D opens on its device once (NativeID) and
	// acquires with key 0 around the frames reading it, as the producer
	// does around writing it; in browsers the number of the video element
	// playing it (AddElement), which WebGL uploads from. 0 for
	// none. The producer keeps it valid
	// while the image shows the surface; renderers keep what they made of
	// it until the GPU read it.
	Native uintptr
	// NativeID identifies Native's texture among all those the producers
	// of an app ever share, which renderers open once: a handle's number
	// may name another texture once closed.
	NativeID uint64
	// DMABUF is the frame in DMA-BUFs where a decoder on the GPU left it,
	// on Linux, which the Vulkan renderer imports rather than uploads:
	// NV12's planes, with no Planes in memory. Nil for none.
	DMABUF *DMABUF
}

// DMABUF is a frame of NV12 in DMA-BUFs: its plane of luma and its plane
// of chroma, laid out as the DRM format modifier says, which renderers
// import as images of one and two bytes a pixel, as the planes of NV12 in
// memory upload.
type DMABUF struct {
	Modifier uint64
	Planes   [2]DMABUFPlane
	// ID identifies the buffers among all those the producers of an app
	// ever share. A decoder hands the same few over again and again, each
	// time with another frame: renderers import each once, by its ID.
	ID uint64
	// Holder keeps the decoder from writing the buffers while frames in
	// flight read them.
	Holder DMABUFHolder
}

// DMABUFPlane is a plane of a DMA-BUF frame: the file descriptor of its
// buffer, which renderers duplicate to import, where in it the plane
// starts, and the bytes of a row. The producer keeps the descriptor open
// while the image shows the surface.
type DMABUFPlane struct {
	FD             int
	Offset, Stride uint32
}

// DMABUFHolder keeps a DMA-BUF frame from its decoder: a renderer calls
// Hold as a frame reads it, while the image shows it, and Release once the
// GPU drew that frame. Both may be called from any goroutine.
type DMABUFHolder interface {
	Hold()
	Release()
}

// SurfaceFormat is the pixel format of a Surface.
type SurfaceFormat uint8

const (
	// SurfaceNV12 is 8-bit YCbCr 4:2:0: a plane of luma, a byte a pixel,
	// then a plane of chroma half as wide and high, Cb and Cr a byte each.
	SurfaceNV12 SurfaceFormat = iota
	// SurfaceBGRA is a plane of 8-bit blue, green, red and alpha.
	SurfaceBGRA
	// SurfaceP010 is 10-bit YCbCr 4:2:0 stored in the upper 10 bits of
	// little-endian 16-bit samples (Apple CoreVideo x420 / xf20): a plane
	// of luma (uint16/pixel), then interleaved Cb/Cr (2×uint16 per 2×2).
	SurfaceP010
)

// ColorPrimaries identifies the RGB color primaries of a video surface.
type ColorPrimaries uint8

const (
	PrimariesDefault ColorPrimaries = iota
	PrimariesBT709
	PrimariesP3
	PrimariesBT2020
)

// TransferFunction identifies the opto-electronic transfer function of a video surface.
type TransferFunction uint8

const (
	TransferSDR TransferFunction = iota
	TransferPQ
	TransferHLG
)

// IsHDR reports whether s carries an HDR transfer function (PQ or HLG).
func (s *Surface) IsHDR() bool {
	return s != nil && (s.Transfer == TransferPQ || s.Transfer == TransferHLG)
}

// IsWideColor reports whether s carries wide-gamut or HDR color metadata
// that benefits from a float16 extended-sRGB render target.
func (s *Surface) IsWideColor() bool {
	if s == nil {
		return false
	}
	return s.Transfer == TransferPQ || s.Transfer == TransferHLG ||
		s.Primaries == PrimariesBT2020 || s.Primaries == PrimariesP3
}

// RefWhiteNits returns the PQ diffuse-white reference luminance in nits.
// iOS HDR screen recordings encode SDR UI white at 100 nits with MaxCLL=100;
// standard HDR10 content uses ITU-R BT.2408 diffuse white (203 nits).
func (s *Surface) RefWhiteNits() float32 {
	if s == nil || s.Transfer != TransferPQ {
		return 0
	}
	if s.MaxCLL > 0 && s.MaxCLL <= 203 {
		if s.MaxCLL < 80 {
			return 80
		}
		return s.MaxCLL
	}
	return 203
}

// Plane is a plane of a Surface in memory: rows of Stride bytes.
type Plane struct {
	Pix    []byte
	Stride int
}

// YUVMatrix is how a Surface's YCbCr converts to RGB: the coefficients of
// a standard, and whether the samples take their full range or the
// limited (video) range, 16 to 235 for luma and 16 to 240 for chroma.
type YUVMatrix uint8

const (
	BT601 YUVMatrix = iota
	BT709
	BT2020
	// FullRange is added to a matrix for samples of the full range.
	FullRange YUVMatrix = 3
)

// yuvCoeffs are Kr and Kb of each standard.
var yuvCoeffs = [3][2]float32{{0.299, 0.114}, {0.2126, 0.0722}, {0.2627, 0.0593}}

// YUVToRGB converts samples y, cb and cr, 0 to 1, to RGB, 0 to 1 and
// clamped, as the renderers' shaders do (yuvToRGB in each).
func (m YUVMatrix) YUVToRGB(y, cb, cr float32) (r, g, b float32) {
	std, full := m%FullRange, m >= FullRange
	if std > BT2020 {
		std = BT709
	}
	kr, kb := yuvCoeffs[std][0], yuvCoeffs[std][1]
	if full {
		cb -= 128.0 / 255
		cr -= 128.0 / 255
	} else {
		y = (y - 16.0/255) * (255.0 / 219)
		cb = (cb - 128.0/255) * (255.0 / 224)
		cr = (cr - 128.0/255) * (255.0 / 224)
	}
	r = y + 2*(1-kr)*cr
	b = y + 2*(1-kb)*cb
	g = (y - kr*r - kb*b) / (1 - kr - kb)
	return clamp01(r), clamp01(g), clamp01(b)
}

func clamp01(v float32) float32 { return min(max(v, 0), 1) }

// YUVToRGB10 converts normalized 10-bit MSB-aligned samples (uint16 / 65535, as
// in Apple CoreVideo x420/xf20 and Metal R16Unorm/RG16Unorm) to non-linear RGB.
func (m YUVMatrix) YUVToRGB10(y, cb, cr float32) (r, g, b float32) {
	std, full := m%FullRange, m >= FullRange
	if std > BT2020 {
		std = BT709
	}
	kr, kb := yuvCoeffs[std][0], yuvCoeffs[std][1]
	cb -= 32768.0 / 65535.0
	cr -= 32768.0 / 65535.0
	if full {
		y *= 65535.0 / 65472.0
		cb *= 65535.0 / 65472.0
		cr *= 65535.0 / 65472.0
	} else {
		y = (y - 4096.0/65535.0) * (65535.0 / 56064.0)
		cb *= 65535.0 / 57344.0
		cr *= 65535.0 / 57344.0
	}
	r = y + 2*(1-kr)*cr
	b = y + 2*(1-kb)*cb
	g = (y - kr*r - kb*b) / (1 - kr - kb)
	return clamp01(r), clamp01(g), clamp01(b)
}

func srgbToLinear64(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

func linearToSRGB64(v float64) float64 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 1
	}
	if v <= 0.0031308 {
		return 12.92 * v
	}
	return 1.055*math.Pow(v, 1.0/2.4) - 0.055
}

// ColorConvertToSRGB converts non-linear video RGB (in [0,1]) with the given
// transfer function, color primaries, and PQ reference white to SDR sRGB [0,1].
// It mirrors the Metal shader's videoColorToSRGB (with headroom=1, wide=false).
func ColorConvertToSRGB(r, g, b float32, primaries ColorPrimaries, transfer TransferFunction, refWhite float32) (float32, float32, float32) {
	if transfer == TransferSDR && primaries != PrimariesP3 && primaries != PrimariesBT2020 {
		return r, g, b
	}
	var lr, lg, lb float64
	switch transfer {
	case TransferPQ:
		const (
			m1 = 2610.0 / 16384.0
			m2 = 2523.0 / 4096.0 * 128.0
			c1 = 3424.0 / 4096.0
			c2 = 2413.0 / 4096.0 * 32.0
			c3 = 2392.0 / 4096.0 * 32.0
		)
		rw := float64(refWhite)
		if rw <= 1 {
			rw = 203.0
		}
		eotf := func(v float32) float64 {
			if v <= 0 {
				return 0
			}
			vp := math.Pow(float64(v), 1.0/m2)
			num := max(vp-c1, 0)
			den := max(c2-c3*vp, 1e-6)
			return (10000.0 * math.Pow(num/den, 1.0/m1)) / rw
		}
		lr, lg, lb = eotf(r), eotf(g), eotf(b)
	case TransferHLG:
		const (
			a = 0.17883277
			bC = 0.28466892
			c = 0.55991073
		)
		invOETF := func(v float32) float64 {
			vf := float64(max(v, 0))
			if vf <= 0.5 {
				return (vf * vf) / 3.0
			}
			return (math.Exp((vf-c)/a) + bC) / 12.0
		}
		er, eg, eb := invOETF(r), invOETF(g), invOETF(b)
		ys := max(0.2627*er+0.6780*eg+0.0593*eb, 1e-6)
		scale := math.Pow(ys, 0.2) * (1000.0 / 203.0)
		lr, lg, lb = er*scale, eg*scale, eb*scale
	default:
		lr, lg, lb = srgbToLinear64(float64(r)), srgbToLinear64(float64(g)), srgbToLinear64(float64(b))
	}

	switch primaries {
	case PrimariesBT2020:
		nr := 1.6604910*lr - 0.5876411*lg - 0.0728499*lb
		ng := -0.1245505*lr + 1.1328999*lg - 0.0083494*lb
		nb := -0.0181508*lr - 0.1005789*lg + 1.1187297*lb
		lr, lg, lb = nr, ng, nb
	case PrimariesP3:
		nr := 1.2249401*lr - 0.2249401*lg
		ng := -0.0420569*lr + 1.0420569*lg
		nb := -0.0196376*lr - 0.0786361*lg + 1.0982737*lb
		lr, lg, lb = nr, ng, nb
	}

	if transfer != TransferSDR {
		knee := 0.92
		if refWhite > 1 && refWhite <= 150 {
			knee = 1.0
		}
		lum := 0.2126*max(lr, 0) + 0.7152*max(lg, 0) + 0.0722*max(lb, 0)
		maxC := max(lr, max(lg, lb))
		metric := max(lum, maxC*0.85)
		if metric > knee {
			span := max(1.0-knee, 0.05)
			compressed := knee + span*math.Tanh((metric-knee)/span)
			s := compressed / metric
			lr, lg, lb = lr*s, lg*s, lb*s
		}
	}
	return float32(linearToSRGB64(lr)), float32(linearToSRGB64(lg)), float32(linearToSRGB64(lb))
}

// RGBA converts the surface's planes in memory into premultiplied RGBA,
// 4×W×H bytes, into dst when it has room, as the shaders sample them:
// each pixel's chroma bilinear between the chroma samples around it
// (centered between luma's, as MPEG-1 and JPEG place them). It returns
// nil without planes, or with planes too short for their size and
// stride: draw nothing, as sampleNV12 does for short ones.
func (s *Surface) RGBA(dst []byte, w, h int) []byte {
	if s.Planes[0].Pix == nil || w <= 0 || h <= 0 {
		return nil
	}
	switch s.Format {
	case SurfaceBGRA:
		p := s.Planes[0]
		if p.Stride < 4*w || len(p.Pix) < (h-1)*p.Stride+4*w {
			return nil
		}
	case SurfaceNV12:
		lp, cp := s.Planes[0], s.Planes[1]
		cw, ch := (w+1)/2, (h+1)/2
		if lp.Stride < w || cp.Stride < 2*cw ||
			len(lp.Pix) < (h-1)*lp.Stride+w || len(cp.Pix) < (ch-1)*cp.Stride+2*cw {
			return nil
		}
	case SurfaceP010:
		lp, cp := s.Planes[0], s.Planes[1]
		cw, ch := (w+1)/2, (h+1)/2
		if lp.Stride < 2*w || cp.Stride < 4*cw ||
			len(lp.Pix) < (h-1)*lp.Stride+2*w || len(cp.Pix) < (ch-1)*cp.Stride+4*cw {
			return nil
		}
	}
	n := 4 * w * h
	if cap(dst) < n {
		dst = make([]byte, n)
	}
	dst = dst[:n]
	switch s.Format {
	case SurfaceBGRA:
		p := s.Planes[0]
		for y := range h {
			src, out := p.Pix[y*p.Stride:][:4*w], dst[4*w*y:][:4*w]
			for x := 0; x < 4*w; x += 4 {
				out[x], out[x+1], out[x+2], out[x+3] = src[x+2], src[x+1], src[x], src[x+3]
			}
		}
	case SurfaceNV12:
		lp, cp := s.Planes[0], s.Planes[1]
		cw, ch := (w+1)/2, (h+1)/2
		chroma := func(x, y int, k int) float32 {
			x, y = min(max(x, 0), cw-1), min(max(y, 0), ch-1)
			return float32(cp.Pix[y*cp.Stride+2*x+k]) / 255
		}
		for y := range h {
			// The chroma sample's center is at (2i+1)/2 in luma pixels.
			fy := (float32(y)+0.5)/2 - 0.5
			y0 := floor(fy)
			ty := fy - float32(y0)
			for x := range w {
				fx := (float32(x)+0.5)/2 - 0.5
				x0 := floor(fx)
				tx := fx - float32(x0)
				var c [2]float32
				for k := range 2 {
					a := chroma(x0, y0, k)*(1-tx) + chroma(x0+1, y0, k)*tx
					b := chroma(x0, y0+1, k)*(1-tx) + chroma(x0+1, y0+1, k)*tx
					c[k] = a*(1-ty) + b*ty
				}
				r, g, b := s.Matrix.YUVToRGB(float32(lp.Pix[y*lp.Stride+x])/255, c[0], c[1])
				if s.IsWideColor() {
					r, g, b = ColorConvertToSRGB(r, g, b, s.Primaries, s.Transfer, s.RefWhiteNits())
				}
				o := dst[4*(w*y+x):]
				o[0], o[1], o[2], o[3] = to8(r), to8(g), to8(b), 255
			}
		}
	case SurfaceP010:
		lp, cp := s.Planes[0], s.Planes[1]
		cw, ch := (w+1)/2, (h+1)/2
		u16 := func(buf []byte, off int) float32 {
			v := uint16(buf[off]) | uint16(buf[off+1])<<8
			return float32(v) / 65535.0
		}
		chroma := func(x, y int, k int) float32 {
			x, y = min(max(x, 0), cw-1), min(max(y, 0), ch-1)
			return u16(cp.Pix, y*cp.Stride+4*x+2*k)
		}
		rw := s.RefWhiteNits()
		wide := s.IsWideColor()
		for y := range h {
			fy := (float32(y)+0.5)/2 - 0.5
			y0 := floor(fy)
			ty := fy - float32(y0)
			for x := range w {
				fx := (float32(x)+0.5)/2 - 0.5
				x0 := floor(fx)
				tx := fx - float32(x0)
				var c [2]float32
				for k := range 2 {
					a := chroma(x0, y0, k)*(1-tx) + chroma(x0+1, y0, k)*tx
					b := chroma(x0, y0+1, k)*(1-tx) + chroma(x0+1, y0+1, k)*tx
					c[k] = a*(1-ty) + b*ty
				}
				r, g, b := s.Matrix.YUVToRGB10(u16(lp.Pix, y*lp.Stride+2*x), c[0], c[1])
				if wide {
					r, g, b = ColorConvertToSRGB(r, g, b, s.Primaries, s.Transfer, rw)
				}
				o := dst[4*(w*y+x):]
				o[0], o[1], o[2], o[3] = to8(r), to8(g), to8(b), 255
			}
		}
	}
	return dst
}

func floor(v float32) int {
	i := int(v)
	if float32(i) > v {
		i--
	}
	return i
}

func to8(v float32) byte { return byte(v*255 + 0.5) }
