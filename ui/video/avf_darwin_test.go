package video

import (
	"image/color"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"

	"github.com/egoist/mygo/internal/scene"
	"github.com/egoist/mygo/internal/wait"
	"github.com/egoist/mygo/ui"
)

// TestFailedStays checks that a video AVFoundation gives no picture for
// stays failed, its player paused, as the watching goroutine polls it
// on, and as the app plays it again or changes its rate: the poll after
// the one that failed it made it ready again, with its error, and a
// looping one that played to its end without a picture played again.
// It opens each from a file, which AVFoundation reads as its container.
func TestFailedStays(t *testing.T) {
	for _, v := range []struct {
		name string
		data []byte
	}{{"vp9.mp4", vp9MP4}, {"h264.avi", h264AVI}} {
		t.Run(v.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), v.name)
			if err := os.WriteFile(path, v.data, 0o644); err != nil {
				t.Fatal(err)
			}
			eng, err := newEngine(source{url: fileURL(path), path: path})
			if err != nil {
				t.Fatal(err)
			}
			e := eng.(*avEngine)
			t.Cleanup(func() { e.Close() })
			e.SetMuted(true)
			e.SetLoop(true)
			e.Play()
			wait.Until(t, "a picture or an error", func() bool {
				_, _, ok := e.Frame(time.Now())
				st, _ := e.State()
				return ok || st == ui.VideoFailed
			})
			if st, _ := e.State(); st != ui.VideoFailed {
				t.Skip("the system plays it")
			}
			check := func(after string) {
				t.Helper()
				defer pooled()()
				e.mu.Lock()
				e.poll()
				e.mu.Unlock()
				if st, err := e.State(); st != ui.VideoFailed || err == nil {
					t.Errorf("after %s: state %v, err %v; want failed", after, st, err)
				}
				if r := msgFloat32(e.player, sel("rate")); r != 0 {
					t.Errorf("after %s: the player plays at %v", after, r)
				}
			}
			check("another poll")
			e.Play()
			check("Play")
			e.SetRate(2)
			check("SetRate")
		})
	}
}

// TestEndBeforeSeekPassedOver checks that an end of a playthrough before
// a seek, which AVFoundation says after the seek started, as it is not
// done or once it is, does not end the video as it plays on from where it
// was sought: on a busy machine a video that played to its end, sought to
// its start and played again stopped at once.
func TestEndBeforeSeekPassedOver(t *testing.T) {
	t.Run("as the seek is not done", func(t *testing.T) {
		e := openedPaused(t)
		// On the main queue, where AVFoundation completes the seek, which
		// is not done before the block returns.
		onMainQueue(t, func() {
			defer pooled()()
			e.Seek(0)
			sayEnd(e)
			e.Play()
			e.mu.Lock()
			e.poll()
			e.mu.Unlock()
		})
		if st, _ := e.State(); st == ui.VideoEnded {
			t.Fatal("an end said as it sought ended it as it played again")
		}
	})
	t.Run("once the seek is done", func(t *testing.T) {
		e := openedPaused(t)
		e.Seek(600 * time.Millisecond)
		wait.Until(t, "the picture sought, green", func() bool {
			e.Frame(time.Now())
			return near(centre(e), green)
		})
		defer pooled()()
		sayEnd(e)
		e.Play()
		e.mu.Lock()
		e.poll()
		e.mu.Unlock()
		if st, _ := e.State(); st == ui.VideoEnded {
			t.Fatalf("an end said once it sought ended it as it played again, at %v", e.Position())
		}
	})
	// AVFoundation may say only that end, of a playthrough as the seek
	// was not done, and none as the video plays on from where it was
	// sought, past its end: the video ends there all the same. The engine
	// hears no more ends from AVFoundation, for the test to say which.
	t.Run("said once, as the seek is not done", func(t *testing.T) {
		e := openedPaused(t)
		onMainQueue(t, func() {
			defer pooled()()
			e.Seek(0)
			sayEnd(e)
			stopHearingEnds(e)
			e.Play()
		})
		wait.Until(t, "the end", func() bool { st, _ := e.State(); return st == ui.VideoEnded })
	})
	t.Run("said once, once the seek is done", func(t *testing.T) {
		e := openedPaused(t)
		e.Seek(600 * time.Millisecond)
		wait.Until(t, "the picture sought, green", func() bool {
			e.Frame(time.Now())
			return near(centre(e), green)
		})
		onMainQueue(t, func() {
			defer pooled()()
			sayEnd(e)
			stopHearingEnds(e)
			e.Play()
		})
		wait.Until(t, "the end", func() bool { st, _ := e.State(); return st == ui.VideoEnded })
	})
}

// stopHearingEnds stops the engine hearing that its item played to its
// end, as Close does.
func stopHearingEnds(e *avEngine) {
	send(send(class("NSNotificationCenter"), "defaultCenter"), "removeObserver:name:object:",
		endObserver, objc.ID(avPlayedToEnd), e.item)
}

// TestDelegateClassOnce checks that goroutines that each open the first
// video in memory register the class of its loader's delegates once: a
// second of its name fails.
func TestDelegateClassOnce(t *testing.T) {
	if os.Getenv("MYGO_VIDEO_FIRST_OPENS") == "" {
		// Each of a process of its own, whose first videos they are.
		if runtime.GOOS == "ios" {
			t.Skip("an app of iOS starts no process")
		}
		for range 5 {
			cmd := exec.Command(os.Args[0], "-test.run=^TestDelegateClassOnce$")
			cmd.Env = append(os.Environ(), "MYGO_VIDEO_FIRST_OPENS=1")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
		}
		return
	}
	if err := loadAVFoundation(); err != nil {
		t.Skip(err)
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			<-start
			e, err := newEngine(source{data: rgbMP4})
			if err != nil {
				t.Error(err)
				return
			}
			e.Close()
		})
	}
	close(start)
	wg.Wait()
}

// openedPaused opens rgb.mp4 in an engine, which stands paused at its
// first picture once the watching goroutine read its video track.
func openedPaused(t *testing.T) *avEngine {
	t.Helper()
	eng, err := newEngine(source{data: rgbMP4})
	if err != nil {
		t.Fatal(err)
	}
	e := eng.(*avEngine)
	t.Cleanup(func() { e.Close() })
	e.SetMuted(true)
	wait.Until(t, "the first picture", func() bool {
		_, _, ok := e.Frame(time.Now())
		return ok && e.interval.Load() != 0
	})
	return e
}

// sayEnd says the engine's item played to its end, as AVFoundation does.
func sayEnd(e *avEngine) {
	send(send(class("NSNotificationCenter"), "defaultCenter"), "postNotificationName:object:",
		objc.ID(avPlayedToEnd), e.item)
}

// TestPictureStaysWhileSeeking checks that the picture showing stays until
// a seek is done, and that the first after it is the one sought. The
// output's pictures as a seek is not done may be of the time before it,
// and nothing tells those from the one sought: on a busy machine a video
// sought to its start and played went on from where it stood, then
// jumped back as the seek was done, and a paused one showed a picture
// from before the seek in place of the one sought.
func TestPictureStaysWhileSeeking(t *testing.T) {
	e := openedPaused(t)
	onMainQueue(t, func() {
		e.Seek(900 * time.Millisecond)
		e.Play()
		wait.Until(t, "a picture as the seek is not done", func() bool {
			defer pooled()()
			return e.outputHasPicture()
		})
		if _, changed, _ := e.Frame(time.Now()); changed {
			t.Errorf("showed a picture, %v, as the seek was not done", centre(e))
		}
	})
	wait.Until(t, "a picture once the seek is done", func() bool {
		_, changed, _ := e.Frame(time.Now())
		return changed
	})
	if c := centre(e); !near(c, blue) {
		t.Errorf("the first picture once the seek was done is %v, not the one sought, blue", c)
	}
}

// centre is the colour at the centre of the picture the engine's Frame
// last returned.
func centre(e *avEngine) color.RGBA {
	if e.buf == 0 {
		return color.RGBA{}
	}
	s := &scene.Surface{Format: scene.SurfaceNV12, Matrix: matrixOf(e.buf), Native: e.buf}
	w, h := e.w, e.h
	b := pixelBufferPixels(s, nil, w, h)
	if len(b) < w*h*4 {
		return color.RGBA{}
	}
	i := (h/2*w + w/2) * 4
	return color.RGBA{b[i], b[i+1], b[i+2], b[i+3]}
}

// onMainQueue runs fn on the main queue and waits for it.
func onMainQueue(t *testing.T, fn func()) {
	t.Helper()
	sys, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_GLOBAL|purego.RTLD_NOW)
	if err != nil {
		t.Fatal(err)
	}
	mainQueue, err := purego.Dlsym(sys, "_dispatch_main_q")
	if err != nil {
		t.Fatal(err)
	}
	var dispatchSync func(queue uintptr, block objc.Block)
	purego.RegisterLibFunc(&dispatchSync, sys, "dispatch_sync")
	block := objc.NewBlock(func(objc.Block) { fn() })
	defer block.Release()
	dispatchSync(mainQueue, block)
}

// TestHDRHLGVideoToneMapsToSDR709 verifies that 10-bit HLG BT.2020 video (as
// recorded by default on iPhones) is decoded natively as 10-bit P010 (x420)
// for Metal HDR/wide-gamut playback, and tone-mapped to SDR BT.709 in Reader.
func TestHDRHLGVideoToneMapsToSDR709(t *testing.T) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	hdrPath := filepath.Join(t.TempDir(), "hdr_hlg.mp4")
	cmd := exec.Command(ffmpegPath,
		"-y", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "color=c=0x2266cc:s=160x120:d=1:r=30",
		"-c:v", "libx265", "-pix_fmt", "yuv420p10le",
		"-tag:v", "hvc1",
		"-color_primaries", "bt2020",
		"-color_trc", "arib-std-b67",
		"-colorspace", "bt2020nc",
		"-x265-params", "colorprim=bt2020:transfer=arib-std-b67:colormatrix=bt2020nc",
		hdrPath,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("ffmpeg could not synthesize 10-bit HLG HEVC sample: %v (%s)", err, string(out))
	}

	// 1. AVPlayer (live playback) must decode native 10-bit x420 with HLG + BT.2020 metadata.
	eng, err := newEngine(source{url: fileURL(hdrPath), path: hdrPath})
	if err != nil {
		t.Fatalf("newEngine(hdr): %v", err)
	}
	e := eng.(*avEngine)
	t.Cleanup(func() { e.Close() })
	if !e.hdr10Bit.Load() {
		t.Fatalf("expected 10-bit x420 output for 10-bit HLG BT.2020 video")
	}
	e.SetMuted(true)
	e.Play()
	wait.Until(t, "HDR video first frame", func() bool {
		_, _, ok := e.Frame(time.Now())
		return ok && e.buf != 0
	})
	if got := cvPixelBufferGetPixelFormat(e.buf); got != cvPixelFormatX420 {
		t.Fatalf("expected 10-bit x420 CVPixelBuffer, got 0x%08x", got)
	}
	if got := transferOf(e.buf); got != scene.TransferHLG {
		t.Fatalf("expected TransferHLG on CVPixelBuffer, got %v", got)
	}
	if got := primariesOf(e.buf); got != scene.PrimariesBT2020 {
		t.Fatalf("expected PrimariesBT2020 on CVPixelBuffer, got %v", got)
	}

	// 2. AVAssetReader (frame extraction / thumbnails / pause annotate) must tone-map to BT.709.
	rd, err := NewReader(hdrPath, ReaderOptions{MaxWidth: 80, MaxHeight: 80})
	if err != nil {
		t.Fatalf("NewReader(hdr): %v", err)
	}
	defer rd.Close()
	frame, _, err := rd.Frame(100 * time.Millisecond)
	if err != nil {
		t.Fatalf("Reader.Frame(hdr): %v", err)
	}
	if frame.Matrix != ui.BT709 {
		t.Fatalf("expected Reader HDR frame matrix BT709, got %v", frame.Matrix)
	}
	if frame.Width != 80 || frame.Height != 60 {
		t.Fatalf("unexpected Reader HDR frame dimensions %dx%d", frame.Width, frame.Height)
	}
}

// TestHDRPQ100NitScreenRecordingPreservesWhiteAndSaturation verifies that
// 10-bit PQ BT.2020 video with MaxCLL=100 nits (as produced by iOS HDR screen
// recording) preserves full SDR white brightness and color saturation instead
// of halving luminance to mid-grey via BT.2408 203-nit down-mapping.
func TestHDRPQ100NitScreenRecordingPreservesWhiteAndSaturation(t *testing.T) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	pqPath := filepath.Join(t.TempDir(), "hdr_pq_100nit.mp4")
	cmd := exec.Command(ffmpegPath,
		"-y", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "color=c=0xf5f5f5:s=160x120:d=1:r=30",
		"-vf", "zscale=pin=bt709:tin=bt709:min=bt709:p=bt2020:t=smpte2084:m=bt2020nc:npl=100",
		"-c:v", "libx265", "-pix_fmt", "yuv420p10le",
		"-tag:v", "hvc1",
		"-color_primaries", "bt2020",
		"-color_trc", "smpte2084",
		"-colorspace", "bt2020nc",
		"-x265-params", "colorprim=bt2020:transfer=smpte2084:colormatrix=bt2020nc:max-cll=100,0",
		pqPath,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("ffmpeg could not synthesize 10-bit PQ HEVC sample: %v (%s)", err, string(out))
	}

	eng, err := newEngine(source{url: fileURL(pqPath), path: pqPath})
	if err != nil {
		t.Fatalf("newEngine(pq): %v", err)
	}
	e := eng.(*avEngine)
	t.Cleanup(func() { e.Close() })
	if !e.hdr10Bit.Load() {
		t.Fatalf("expected 10-bit x420 output for 10-bit PQ video")
	}
	e.SetMuted(true)
	e.Play()
	wait.Until(t, "PQ video first frame", func() bool {
		_, _, ok := e.Frame(time.Now())
		return ok && e.buf != 0
	})
	if got := transferOf(e.buf); got != scene.TransferPQ {
		t.Fatalf("expected TransferPQ, got %v", got)
	}
	// Verify CPU fallback RGBA conversion preserves near-white (~245), not dimmed ~128/182.
	s := &scene.Surface{
		Format:    scene.SurfaceP010,
		Matrix:    matrixOf(e.buf),
		Primaries: primariesOf(e.buf),
		Transfer:  transferOf(e.buf),
		MaxCLL:    float32(e.trackCLL.Load()),
		Native:    e.buf,
	}
	rgba := pixelBufferPixels(s, nil, e.w, e.h)
	if len(rgba) < 4*e.w*e.h {
		t.Fatalf("pixelBufferPixels returned empty/short buffer")
	}
	off := 4 * ((e.h/2)*e.w + e.w/2)
	r, g, b := rgba[off], rgba[off+1], rgba[off+2]
	if r < 230 || g < 230 || b < 230 {
		t.Fatalf("expected 100-nit PQ white (#f5f5f5) to decode to >=230 sRGB, got (%d,%d,%d)", r, g, b)
	}

	// Verify AVAssetReader also preserves full white brightness.
	rd, err := NewReader(pqPath, ReaderOptions{MaxWidth: 80, MaxHeight: 80})
	if err != nil {
		t.Fatalf("NewReader(pq): %v", err)
	}
	defer rd.Close()
	frame, _, err := rd.Frame(100 * time.Millisecond)
	if err != nil {
		t.Fatalf("Reader.Frame(pq): %v", err)
	}
	yMid := frame.Planes[0][(frame.Height/2)*frame.Strides[0]+frame.Width/2]
	if yMid < 210 {
		t.Fatalf("expected Reader PQ white luma >=210 (video range BT.709), got Y=%d", yMid)
	}
}
