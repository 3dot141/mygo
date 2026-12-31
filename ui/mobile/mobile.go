// Package mobile holds what phones' interfaces are made of and desktops'
// aren't: sheets that come up from the bottom edge, pages and rows that a
// finger swipes, wheels that it spins, bars at the screen's edges, and the
// press of Material's ink, each looking as on its system.
//
// It is built on package ui's public API, as any app could be, and apps
// that don't import it don't pay for it. It works with a mouse too, and on
// desktops, with the look of the system that Current chooses.
package mobile

import (
	"math"
	"runtime"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Look is the design a widget follows.
type Look uint8

const (
	// Automatic chooses by the system the app runs on.
	Automatic Look = iota
	// Cupertino follows Apple's Human Interface Guidelines.
	Cupertino
	// Material follows Google's Material Design.
	Material
)

var look = Automatic

// SetLook makes the widgets follow a design whatever the system, as an app
// with one design everywhere, or to see the other system's on this one.
// Widgets made after it follow it.
func SetLook(l Look) { look = l }

// Current returns the look widgets follow: Cupertino on Apple's systems
// unless SetLook said otherwise, Material elsewhere.
func Current() Look {
	if look != Automatic {
		return look
	}
	switch runtime.GOOS {
	case "ios", "darwin":
		return Cupertino
	}
	return Material
}

// overlayRadius is the corner of what comes up from the bottom of the
// screen.
func overlayRadius() float32 {
	if Current() == Cupertino {
		return 14
	}
	return 28
}

// scrim is the color that dims what is under a sheet or a drawer.
func scrim(fraction float32) style.Color {
	return style.RGBA(0, 0, 0, 0.4*max(0, min(fraction, 1)))
}

// settle is how what a finger let go of settles where it rests.
var settle *ui.Transition

var settleAnim = ui.Animation{
	Spring: ui.SpringOptions{
		Duration:  340 * time.Millisecond,
		Bounce:    0.08,
		Precision: 0.5,
	},
}

func settleTransition() *ui.Transition {
	if settle == nil {
		settle = &ui.Transition{Animation: settleAnim, Pose: true, Colors: true}
	}
	return settle
}

// drag follows a finger, or the pointer, along one axis of an element from
// its press to its release: at is how far it went from where the element
// rests, which the element's style adds to its Pose, and release tells
// where it went and how fast, for the element to choose where it rests.
type drag struct {
	c        *ui.Context
	axis     style.Axis
	at       *ui.Signal[float32]
	dragging *ui.Signal[bool]
	// bounds returns how far it goes each way from where it rests, past
	// which it follows less and less far.
	bounds  func() (lo, hi float32)
	onStart func()
	onEnd   func()
	clamp   func(raw float32) float32
	onMove  func(pos float32)
	release func(pos, velocity float32)
	active  bool
	start   float32
	lo, hi  float32
	// moved says the last press moved past a tap's slop: its release is no
	// click.
	moved     bool
	from      float32
	samples   [6]sample
	n         int
	hostTimed bool
}

type sample struct {
	t time.Time
	v float32
}

func newDrag(c *ui.Context, axis style.Axis) *drag {
	return &drag{c: c, axis: axis, at: ui.NewSignal[float32](0), dragging: ui.NewSignal(false)}
}

// on has el follow the finger.
func (d *drag) on(el ui.Element) ui.Element {
	return el.DragAxis(d.axis).OnPointer(d.pointer)
}

// transition is the element's: none while it follows the finger, which it
// does at once, and a spring to where it rests.
func (d *drag) transition() *ui.Transition {
	if d.dragging.Get() {
		return nil
	}
	return settleTransition()
}

func (d *drag) along(p ui.Point) float32 {
	if d.axis == style.Horizontal {
		return p.X
	}
	return p.Y
}

const dragDeadzone = float32(4)

func (d *drag) sampleTime(ev ui.PointerEvent) (time.Time, bool) {
	if ev.Time > 0 {
		return time.Unix(0, int64(ev.Time*float64(time.Millisecond))), true
	}
	return d.c.Now(), false
}

func (d *drag) pointer(ev ui.PointerEvent) {
	v := d.along(ev.Window)
	now, hostTimed := d.sampleTime(ev)
	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button != 0 {
			return
		}
		d.active = true
		d.start = v - d.at.Peek()
		d.from, d.moved = v, false
		if d.onStart != nil {
			d.onStart()
		}
		d.lo, d.hi = float32(math.Inf(-1)), float32(math.Inf(1))
		if d.bounds != nil {
			d.lo, d.hi = d.bounds()
		}
		d.n = 0
		d.sample(now, hostTimed, v)
		if d.at.Peek() != 0 {
			d.dragging.Set(true)
		}
	case ui.PointerMove:
		if !d.active {
			return
		}
		d.sample(now, hostTimed, v)
		delta := v - d.from
		if !d.dragging.Peek() {
			if abs(delta) < dragDeadzone {
				return
			}
			// Shift start past the deadzone so the row/sheet glides smoothly from 0
			// instead of snapping by touchSlop on its first moving frame.
			if delta > 0 {
				d.start += dragDeadzone
			} else {
				d.start -= dragDeadzone
			}
			d.dragging.Set(true)
		}
		if abs(delta) > 8 {
			d.moved = true
		}
		raw := v - d.start
		pos := band(raw, d.lo, d.hi)
		if d.clamp != nil {
			pos = d.clamp(raw)
		}
		d.at.Set(pos)
		if d.onMove != nil {
			d.onMove(pos)
		}
	case ui.PointerRelease, ui.PointerCancel:
		if !d.active {
			return
		}
		d.active = false
		if !d.dragging.Peek() {
			if d.onEnd != nil {
				d.onEnd()
			}
			return
		}
		pos := d.at.Peek()
		vel := float32(0)
		if ev.Kind == ui.PointerRelease {
			d.sample(now, hostTimed, v)
			vel = d.velocity(now)
		}
		d.dragging.Set(false)
		if d.release != nil {
			d.release(pos, vel)
		}
		d.at.Set(0)
		if d.onEnd != nil {
			d.onEnd()
		}
	}
}

// stop lets go of what the finger holds, where it rests: as the app closes
// it, whose element goes before the finger lifts and hears no release.
func (d *drag) stop() {
	wasActive := d.active || d.dragging.Peek()
	d.active = false
	d.dragging.Set(false)
	d.at.Set(0)
	if wasActive && d.onEnd != nil {
		d.onEnd()
	}
}

// sample records v at t: by the host's timestamp (PointerEvent.Time) when
// available so batched samples delivered together don't read as a fast
// throw, else by Context.Now. Samples of the two clocks never mix.
func (d *drag) sample(t time.Time, hostTimed bool, v float32) {
	if hostTimed != d.hostTimed {
		d.n, d.hostTimed = 0, hostTimed
	}
	copy(d.samples[1:], d.samples[:len(d.samples)-1])
	d.samples[0] = sample{t, v}
	d.n = min(d.n+1, len(d.samples))
}

// velocity is how fast the finger went over its last tenth of a second,
// in DIPs a second, zeroed if the finger paused before lifting.
func (d *drag) velocity(now time.Time) float32 {
	if d.n < 2 {
		return 0
	}
	last := d.samples[0]
	if now.Sub(last.t) > 45*time.Millisecond {
		return 0
	}
	first := last
	for i := 1; i < d.n; i++ {
		if now.Sub(d.samples[i].t) > 100*time.Millisecond {
			break
		}
		first = d.samples[i]
	}
	dt := float32(last.t.Sub(first.t).Seconds())
	if dt <= 0 {
		return 0
	}
	return (last.v - first.v) / dt
}

// throw is how far a throw at velocity takes what a finger let go of,
// past where it is: as far as it goes slowing down as a scroll view's.
func throw(velocity float32) float32 { return velocity * 0.15 }

// band keeps v within lo and hi, past which it yields with iOS's
// asymptotic rubber-banding curve.
func band(v, lo, hi float32) float32 {
	const dim = float32(72)
	switch {
	case v < lo:
		over := lo - v
		return lo - (1-1/(1+(over*0.55)/dim))*dim
	case v > hi:
		over := v - hi
		return hi + (1-1/(1+(over*0.55)/dim))*dim
	}
	return v
}

// nearest returns the index of the value of points nearest v.
func nearest(v float32, points []float32) int {
	best := 0
	for i, p := range points {
		if abs(p-v) < abs(points[best]-v) {
			best = i
		}
	}
	return best
}

func abs(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// pressStyle is the look of a press: Cupertino's highlight. Material's is
// its ink (Ink), and no attribute.
func pressStyle() style.Attr {
	if Current() == Material {
		return style.Attr{}
	}
	return style.Pressed(style.Background(style.Palette.SurfacePressed))
}

// insideRing is the offset of the focus ring of what reaches the edges of
// the window, or of a box that clips it: inside its own edge.
const insideRing = -2

// press gives a row or a button the look of a press of the current look.
func press(el ui.Element) ui.Element {
	if Current() == Material {
		return Ink(el)
	}
	return el
}
