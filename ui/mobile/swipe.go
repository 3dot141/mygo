package mobile

import (
	"math"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// SwipeStyle chooses how a SwipeRow draws its revealed action buttons.
type SwipeStyle uint8

const (
	// SwipeStyleTiles draws 80pt rectangular (or Rounded) tiles, the default
	// for backwards compatibility.
	SwipeStyleTiles SwipeStyle = iota
	// SwipeStylePill draws compact circular icon buttons (44pt) that expand
	// into a labeled pill capsule when pulled past the full-swipe threshold.
	SwipeStylePill
)

// SwipeAction is a button a SwipeRow reveals.
type SwipeAction struct {
	Label string
	// Icon, when set, shows above the label (SwipeStyleTiles) or inside the
	// circular button (SwipeStylePill).
	Icon *ui.SVG
	// Color is its background, the theme's Danger for one that is
	// Destructive, or else its Accent, when not set.
	Color       style.Color
	Destructive bool
	// FullSwipe marks this action as the side's primary full-swipe target.
	// Pulling past the full-swipe threshold arms it (expanding it into a wide
	// labeled capsule) and releasing runs its OnTap directly.
	FullSwipe bool
	OnTap     func()
}

// SwipeOptions are the actions a SwipeRow reveals.
type SwipeOptions struct {
	Leading, Trailing []SwipeAction
	// Rounded draws each tile action as a rounded tile, a little apart from
	// the next and from the row's edges, as iOS 26's Mail does; else they
	// fill the row's height edge to edge. Ignored when Style is SwipeStylePill.
	Rounded bool
	// Style selects the visual layout of action buttons (SwipeStyleTiles or SwipeStylePill).
	Style SwipeStyle
	// FullSwipeLeading enables two-stage distance-triggered full-swipe on the leading (right-swipe) side.
	FullSwipeLeading bool
	// FullSwipeTrailing enables two-stage distance-triggered full-swipe on the trailing (left-swipe) side.
	FullSwipeTrailing bool
	// FullSwipeThreshold overrides the full-swipe arm distance in DIPs when > 0.
	FullSwipeThreshold float32
}

// SwipeState is how a SwipeRow rests, for the app to close it: its zero
// value is a closed row.
type SwipeState struct {
	rest     *ui.Signal[float32] // how far toward its end: over 0, Leading shows
	dragging *ui.Signal[bool]    // true while a pointer gesture is active on the row
}

func (s *SwipeState) offset() *ui.Signal[float32] {
	if s.rest == nil {
		s.rest = ui.NewSignal[float32](0)
	}
	return s.rest
}

func (s *SwipeState) dragSignal() *ui.Signal[bool] {
	if s.dragging == nil {
		s.dragging = ui.NewSignal(false)
	}
	return s.dragging
}

func (s *SwipeState) setDragging(v bool) {
	sig := s.dragSignal()
	if sig.Peek() != v {
		sig.Set(v)
	}
}

// Close puts the row back, hiding its actions.
func (s *SwipeState) Close() { s.offset().Set(0) }

// Open reports whether the row shows its actions.
func (s *SwipeState) Open() bool { return s.offset().Get() != 0 }

// Dragging reports whether a finger/pointer is actively interacting with the row.
// Lists can read this signal to defer full-tree rebuilds until the swipe finishes.
func (s *SwipeState) Dragging() bool { return s.dragSignal().Get() }

const (
	swipeActionWidth = float32(80)
	// swipeTileInset is the room around a Rounded action's tile.
	swipeTileInset = float32(6)

	// SwipeStylePill geometry (aligned with iOS circular -> wide pill full-swipe).
	swipePillDiameter   = float32(44)
	swipePillGap        = float32(10)
	swipePillOuterPad   = float32(14)
	swipePillInnerPad   = float32(12)
	swipePillPreStretch = float32(36) // circular button pre-arm elongation before snapping to armed pill

	swipeDisarmHysteresis = float32(20)
	swipeMorphWindow      = 360 * time.Millisecond
)

type swipePillGeom struct {
	width    float32
	scale    float32
	scaleX   float32
	scaleY   float32
	opacity  float32
	collapse bool
}

// computeSwipePillGeom computes the 4-stage jelly button geometry:
//  1. Reveal (0..openW): circular buttons pop in smoothly.
//  2. Pre-arm tension (openW..armW): primary button elongates & slims slightly
//     (volume-preserving squash & stretch) while sibling yields.
//  3. Armed (armed == true): sibling collapses and primary pops into a wide
//     selected pill capsule with subtle over-pull elasticity.
//  4. Non-full-swipe over-pull: gentle rubber-band tug without arming.
func computeSwipePillGeom(dist, openW, armW float32, hasFullSwipe, isPrimary, armed bool) swipePillGeom {
	if armed {
		if !isPrimary {
			return swipePillGeom{
				width:    0,
				scale:    0.42,
				scaleX:   1,
				scaleY:   1,
				opacity:  0,
				collapse: true,
			}
		}
		pillW := max(float32(112), dist-swipePillOuterPad-swipePillInnerPad)
		maxFit := max(swipePillDiameter, dist-swipePillOuterPad-8)
		if pillW > maxFit {
			pillW = maxFit
		}
		over := min(float32(1), max(float32(0), (dist-armW)/96))
		return swipePillGeom{
			width:   pillW,
			scale:   1.05,
			scaleX:  1 + 0.06*over,
			scaleY:  1 - 0.07*over,
			opacity: 1,
		}
	}

	prog := min(float32(1), max(float32(0), dist/max(openW, 1)))
	sc := 0.56 + 0.44*prog
	op := min(float32(1), prog*1.6)
	w := swipePillDiameter
	sx, sy := float32(1), float32(1)

	if prog > 0 && prog < 1 {
		// Subtle volume-preserving droplet squeeze as circular pills emerge from the edge,
		// returning cleanly to (1, 1) at prog == 1.
		squeeze := float32(math.Sin(math.Pi * float64(prog)))
		sx = 1 + 0.14*squeeze
		sy = 1 - 0.10*squeeze
	}

	if dist > openW {
		if hasFullSwipe && armW > openW {
			tension := min(float32(1), (dist-openW)/(armW-openW))
			// Smooth concave curve: gentle near openW, palpable jelly tension near armW.
			stretch := tension * (0.40 + 0.60*tension)
			if isPrimary {
				w = swipePillDiameter + swipePillPreStretch*stretch
				sx = 1 + 0.14*stretch
				sy = 1 - 0.16*stretch
			} else {
				sc = 1 - 0.30*stretch
				op = 1 - 0.58*stretch
				sy = 1 - 0.10*stretch
			}
		} else {
			over := min(float32(1), (dist-openW)/48)
			sx = 1 + 0.16*over
			sy = 1 - 0.13*over
		}
	}

	return swipePillGeom{
		width:   w,
		scale:   sc,
		scaleX:  sx,
		scaleY:  sy,
		opacity: op,
	}
}

func primaryFullSwipeIndex(list []SwipeAction, sideEnabled bool) int {
	if len(list) == 0 {
		return -1
	}
	for i, a := range list {
		if a.FullSwipe {
			return i
		}
	}
	if sideEnabled {
		// Innermost for leading ([snooze, markRead] -> markRead) and
		// outermost for trailing ([more, archive] -> archive); both are len-1.
		return len(list) - 1
	}
	return -1
}

// SwipeRow shows content that a finger swipes aside to reveal actions
// behind it, as UITableView's swipe actions: Trailing as it goes left,
// Leading as it goes right, and the other way around right to left. A
// finger going down the list scrolls the list instead. s keeps how it
// rests, nil for the row's own.
//
// SwipeRow enforces a zero-crossing stage lock: swiping back from an open
// state stops cleanly at 0 (closed) without crossing over to expose the
// opposite side's actions in the same gesture. When full-swipe is enabled on
// a side, pulling past the arm threshold expands the primary action and
// releasing triggers it directly (pulling back past the hysteresis band
// disarms it).
func SwipeRow(s *SwipeState, o SwipeOptions, content func()) ui.Element {
	c := ui.Current()
	if s == nil {
		s = &SwipeState{}
	}
	rest := s.offset()
	width := func(list []SwipeAction) float32 {
		if len(list) == 0 {
			return 0
		}
		if o.Style == SwipeStylePill {
			n := float32(len(list))
			return swipePillOuterPad + n*swipePillDiameter + (n-1)*swipePillGap + swipePillInnerPad
		}
		w := float32(len(list)) * swipeActionWidth
		if o.Rounded {
			w += swipeTileInset
		}
		return w
	}
	trailing, leading := width(o.Trailing), width(o.Leading)
	leadFullIdx := primaryFullSwipeIndex(o.Leading, o.FullSwipeLeading)
	trailFullIdx := primaryFullSwipeIndex(o.Trailing, o.FullSwipeTrailing)

	box := ui.Box().BaseStyle(style.Width(style.Fill), style.Overflow(style.Clip))
	d := newDrag(c, style.Horizontal)
	// armedSide tracks Stage 2 full-swipe arm state: +1 (leading), -1 (trailing), 0 (none).
	armedSide := ui.NewSignal(0)

	armThreshold := func(list []SwipeAction, openW float32) float32 {
		if o.FullSwipeThreshold > 0 {
			return max(openW+24, o.FullSwipeThreshold)
		}
		w := box.Bounds().W
		if w <= 0 {
			w = 390
		}
		ratio := float32(0.42)
		if len(list) >= 2 {
			ratio = 0.45
		}
		arm := max(openW+52, w*ratio)
		if capW := float32(236); arm > capW && capW > openW+44 {
			arm = capW
		}
		return arm
	}

	var startRest float32
	var lockSide int // +1 leading, -1 trailing, 0 undecided
	var morphUntil time.Time
	ui.OnCleanup(func() { s.setDragging(false) })

	pillAnim := func() *ui.Transition {
		if !d.dragging.Get() {
			return swipePillJellyTransition()
		}
		if !morphUntil.IsZero() && c.Now().Before(morphUntil) {
			return swipePillMorphTransition()
		}
		return nil
	}

	faceTransition := func() *ui.Transition {
		if d.dragging.Get() {
			return nil
		}
		if rest.Get() != 0 {
			return swipeFaceOpenTransition()
		}
		return swipeFaceCloseTransition()
	}

	box.Children(func() {
		// Made anew as the direction turns, as a PageView's pages.
		ui.Dynamic(func() {
			// dirSign is which way the row's end is: 1 for the right, -1 for the
			// left right to left.
			dirSign := float32(1)
			if c.Direction() == ui.RightToLeft {
				dirSign = -1
			}

			// Mount only the side currently being revealed or resting open so at rest
			// no action layer exists behind the face (#2931) and dragging one side
			// never leaks opposite-side pixels.
			showLeading := ui.NewMemo(func() bool {
				if leading == 0 {
					return false
				}
				r := rest.Get()
				if r > 0 {
					return true
				}
				return d.dragging.Get() && (r+dirSign*d.at.Get()) > 0
			})
			showTrailing := ui.NewMemo(func() bool {
				if trailing == 0 {
					return false
				}
				r := rest.Get()
				if r < 0 {
					return true
				}
				return d.dragging.Get() && (r+dirSign*d.at.Get()) < 0
			})

			renderSide := func(list []SwipeAction, end bool, openW float32, fullIdx int) {
				if len(list) == 0 {
					return
				}
				side := 1
				if end {
					side = -1
				}
				atRight := end == (dirSign > 0)
				st := style.Of(style.Direction(style.Horizontal), style.Position(style.Absolute), style.Top(0), style.Bottom(0))
				if end {
					st = style.Of(st, style.InsetEnd(0))
				} else {
					st = style.Of(st, style.InsetStart(0))
				}
				if atRight {
					st = style.Of(st, style.Exit(style.ClipInset(style.Inset{Left: 100, Percent: true})))
				} else {
					st = style.Of(st, style.Exit(style.ClipInset(style.Inset{Right: 100, Percent: true})))
				}
				if o.Style == SwipeStylePill {
					st = style.Of(st, style.Align(style.Center))
					if atRight {
						st = style.Of(st, style.Padding(0, swipePillOuterPad, 0, swipePillInnerPad))
					} else {
						st = style.Of(st, style.Padding(0, swipePillInnerPad, 0, swipePillOuterPad))
					}
				} else {
					st = style.Of(st, style.Align(style.Stretch))
					if o.Rounded {
						st = style.Of(st, style.Padding(swipeTileInset, swipeTileInset/2))
					}
				}

				ui.Row().Style(st, ui.Animate(coverTransition())).Children(func() {
					for idx, act := range list {
						a := act
						isPrimary := idx == fullIdx
						bg := a.Color
						if !bg.IsSet() {
							bg = style.Palette.Accent
							if a.Destructive {
								bg = style.Palette.Danger
							}
						}

						if o.Style == SwipeStylePill {
							halfGap := swipePillGap / 2
							originX := float32(0)
							if atRight {
								originX = 1
							}
							btn := ui.Row().Style(style.Dynamic(func() style.Attr {
								armed := armedSide.Get() == side
								dist := abs(rest.Get() + dirSign*d.at.Get())
								armW := armThreshold(list, openW)
								g := computeSwipePillGeom(dist, openW, armW, fullIdx >= 0, isPrimary, armed)
								tr := pillAnim()
								if g.collapse {
									return style.Of(
										style.Width(0), style.Height(swipePillDiameter),
										style.Margin(0), style.Padding(0),
										style.Origin(originX, 0.5),
										style.Scale(g.scale), style.ScaleX(1), style.ScaleY(1),
										style.Opacity(0), style.Overflow(style.Clip),
										ui.Animate(tr),
									)
								}
								if armed && isPrimary {
									return style.Of(
										style.Direction(style.Horizontal),
										style.Width(g.width), style.Height(swipePillDiameter),
										style.Margin(0),
										style.Radius(swipePillDiameter/2),
										style.Padding(0, 14), style.Gap(6),
										style.Align(style.Center), style.Justify(style.Center),
										style.Background(bg), style.Overflow(style.Clip),
										style.Origin(originX, 0.5),
										style.Scale(g.scale), style.ScaleX(g.scaleX), style.ScaleY(g.scaleY),
										style.Opacity(g.opacity),
										ui.Animate(tr),
									)
								}
								dynHalfGap := halfGap
								if len(list) > 1 && dist > openW {
									dynHalfGap += min(float32(7), (dist-openW)*0.11)
								}
								var ml, mr float32
								if idx > 0 {
									ml = dynHalfGap
								}
								if idx < len(list)-1 {
									mr = dynHalfGap
								}
								return style.Of(
									style.Direction(style.Horizontal),
									style.Width(g.width), style.Height(swipePillDiameter),
									style.Margin(0, mr, 0, ml),
									style.Radius(swipePillDiameter/2),
									style.Align(style.Center), style.Justify(style.Center),
									style.Background(bg), style.Overflow(style.Clip),
									style.Origin(originX, 0.5),
									style.Scale(g.scale), style.ScaleX(g.scaleX), style.ScaleY(g.scaleY),
									style.Opacity(g.opacity),
									ui.Animate(tr),
								)
							})).Role(ui.RoleButton).Label(a.Label).OnClick(func() {
								s.Close()
								if a.OnTap != nil {
									a.OnTap()
								}
							})
							btn.Children(func() {
								showLabel := ui.NewMemo(func() bool {
									if a.Icon == nil {
										return true
									}
									return isPrimary && armedSide.Get() == side
								})
								labelStyle := func() style.Attr {
									sz := float32(13.5)
									if a.Icon == nil && armedSide.Get() != side {
										sz = 11.5
									}
									return style.Of(
										style.TextColor(style.RGB(255, 255, 255)),
										style.FontSize(sz), style.FontWeight(style.Medium),
										style.SingleLine(true),
										style.Enter(style.Opacity(0), style.Scale(0.84)),
										style.Exit(style.Opacity(0), style.Scale(0.84)),
										ui.Animate(swipePillLabelTransition()),
									)
								}
								if !atRight {
									// Visually-left armed pill: [Label] [Icon].
									ui.Show(showLabel, func() {
										ui.Text(a.Label).Style(labelStyle())
									})
									if a.Icon != nil {
										ui.Icon(a.Icon).Style(style.Width(20), style.Height(20), style.TextColor(style.RGB(255, 255, 255)), style.NoShrink(true))
									}
								} else {
									// Visually-right armed pill: [Icon] [Label].
									if a.Icon != nil {
										ui.Icon(a.Icon).Style(style.Width(20), style.Height(20), style.TextColor(style.RGB(255, 255, 255)), style.NoShrink(true))
									}
									ui.Show(showLabel, func() {
										ui.Text(a.Label).Style(labelStyle())
									})
								}
							})
							continue
						}

						// SwipeStyleTiles (existing rectangular / Rounded tiles + optional full-swipe expansion).
						dir, size := style.Horizontal, float32(14)
						if a.Icon != nil {
							dir, size = style.Vertical, 12.5
						}
						baseW := swipeActionWidth
						if o.Rounded {
							baseW = swipeActionWidth - swipeTileInset
						}
						btnStyle := style.Dynamic(func() style.Attr {
							armed := armedSide.Get() == side
							if armed && !isPrimary {
								return style.Of(
									style.Width(0), style.Margin(0), style.Opacity(0),
									style.Overflow(style.Clip), ui.Animate(swipeTileTransition()),
								)
							}
							w := baseW
							if armed && isPrimary {
								dist := abs(rest.Get() + dirSign*d.at.Get())
								pad := float32(0)
								if o.Rounded {
									pad = swipeTileInset * 2
								}
								w = max(baseW, dist-pad)
							}
							shape := style.Of(style.Width(w))
							if o.Rounded {
								shape = style.Of(shape, style.Margin(0, swipeTileInset/2), style.Radius(14))
							}
							return style.Of(
								style.Direction(dir), style.Gap(4), shape,
								style.Align(style.Center), style.Justify(style.Center),
								style.Background(bg), style.Opacity(1),
								ui.Animate(swipeTileTransition()),
							)
						})
						ui.Row().Style(btnStyle).
							Role(ui.RoleButton).Label(a.Label).OnClick(func() {
							s.Close()
							if a.OnTap != nil {
								a.OnTap()
							}
						}).Children(func() {
							if a.Icon != nil {
								ui.Icon(a.Icon).Style(style.Width(22), style.Height(22), style.TextColor(style.RGB(255, 255, 255)))
							}
							ui.Text(a.Label).Style(style.TextColor(style.RGB(255, 255, 255)), style.FontSize(size), style.TextAlign(style.Center))
						})
					}
				})
			}

			ui.Show(showLeading, func() {
				renderSide(o.Leading, false, leading, leadFullIdx)
			})
			ui.Show(showTrailing, func() {
				renderSide(o.Trailing, true, trailing, trailFullIdx)
			})

			// The content, over them.
			face := ui.Box().Style(style.Dynamic(func() style.Attr {
				return style.Of(style.Width(style.Fill), style.Background(style.Palette.Background),
					style.X(dirSign*rest.Get()+d.at.Get()), style.Scale(1), ui.Animate(faceTransition()))
			}))
			d.on(face).OnClick(func() {
				// A tap on the content of an open row closes it.
				if !d.moved && rest.Peek() != 0 {
					s.Close()
				}
			})
			d.onStart = func() {
				s.setDragging(true)
				morphUntil = time.Time{}
				startRest = rest.Peek()
				switch {
				case startRest > 0:
					lockSide = 1
				case startRest < 0:
					lockSide = -1
				default:
					lockSide = 0
				}
				armedSide.Set(0)
			}
			d.onEnd = func() {
				s.setDragging(false)
			}
			d.clamp = func(raw float32) float32 {
				lraw := dirSign * raw
				if lockSide == 0 {
					switch {
					case lraw > 0 && leading > 0:
						lockSide = 1
					case lraw < 0 && trailing > 0:
						lockSide = -1
					default:
						return 0
					}
				}
				total := startRest + lraw
				if lockSide > 0 {
					// Zero-crossing stage lock: never cross past 0 into trailing.
					if total <= 0 {
						return -dirSign * startRest
					}
					if leadFullIdx >= 0 {
						arm := armThreshold(o.Leading, leading)
						w := box.Bounds().W
						if w <= 0 {
							w = 390
						}
						maxPull := max(arm+72, min(w*0.72, arm+96))
						total = band(total, 0, maxPull)
					} else {
						total = band(total, 0, leading)
					}
					return dirSign * (total - startRest)
				}
				// lockSide < 0: zero-crossing stage lock: never cross past 0 into leading.
				if total >= 0 {
					return -dirSign * startRest
				}
				if trailFullIdx >= 0 {
					arm := armThreshold(o.Trailing, trailing)
					w := box.Bounds().W
					if w <= 0 {
						w = 390
					}
					maxPull := max(arm+72, min(w*0.72, arm+96))
					total = band(total, -maxPull, 0)
				} else {
					total = band(total, -trailing, 0)
				}
				return dirSign * (total - startRest)
			}
			d.onMove = func(pos float32) {
				total := startRest + dirSign*pos
				if lockSide > 0 && leadFullIdx >= 0 {
					arm := armThreshold(o.Leading, leading)
					disarm := max(leading+12, arm-swipeDisarmHysteresis)
					if armedSide.Peek() != 1 && total >= arm {
						morphUntil = c.Now().Add(swipeMorphWindow)
						armedSide.Set(1)
						mygo.Haptics.Medium()
					} else if armedSide.Peek() == 1 && total <= disarm {
						morphUntil = c.Now().Add(swipeMorphWindow)
						armedSide.Set(0)
						mygo.Haptics.Light()
					}
					return
				}
				if lockSide < 0 && trailFullIdx >= 0 {
					arm := armThreshold(o.Trailing, trailing)
					disarm := max(trailing+12, arm-swipeDisarmHysteresis)
					if armedSide.Peek() != -1 && -total >= arm {
						morphUntil = c.Now().Add(swipeMorphWindow)
						armedSide.Set(-1)
						mygo.Haptics.Medium()
					} else if armedSide.Peek() == -1 && -total <= disarm {
						morphUntil = c.Now().Add(swipeMorphWindow)
						armedSide.Set(0)
						mygo.Haptics.Light()
					}
					return
				}
				if armedSide.Peek() != 0 {
					armedSide.Set(0)
				}
			}
			d.release = func(pos, velocity float32) {
				lpos, lvel := dirSign*pos, dirSign*velocity
				wasArmed := armedSide.Peek()
				armedSide.Set(0)
				curSide := lockSide
				lockSide = 0

				// Stage 2 full-swipe trigger (guard against sharp reverse cancel flick).
				if wasArmed == 1 && leadFullIdx >= 0 && lvel >= -450 {
					rest.Set(0)
					if fn := o.Leading[leadFullIdx].OnTap; fn != nil {
						fn()
					}
					return
				}
				if wasArmed == -1 && trailFullIdx >= 0 && lvel <= 450 {
					rest.Set(0)
					if fn := o.Trailing[trailFullIdx].OnTap; fn != nil {
						fn()
					}
					return
				}

				// Stage 1 settle: strictly within {0, activeSideOpen} — never jump to opposite side.
				if curSide > 0 && leading > 0 {
					if startRest > 0 && (lpos <= -28 || lvel <= -260) {
						rest.Set(0)
						return
					}
					to := startRest + lpos + throw(lvel)
					pts := []float32{0, leading}
					rest.Set(pts[nearest(to, pts)])
					return
				}
				if curSide < 0 && trailing > 0 {
					if startRest < 0 && (lpos >= 28 || lvel >= 260) {
						rest.Set(0)
						return
					}
					to := startRest + lpos + throw(lvel)
					pts := []float32{0, -trailing}
					rest.Set(pts[nearest(to, pts)])
					return
				}
				rest.Set(0)
			}
			face.Children(func() {
				// Untrack so theme or signal reads inside content do not
				// remake the row; only its own direction does.
				ui.Untrack(func() struct{} { content(); return struct{}{} })
			})
		})
	})
	return box
}

// cover is how a SwipeRow's actions leave as its face closes over them:
// with the face's spring (settleTransition), clipped from the face's side.
var (
	cover           *ui.Transition
	swipeFaceOpen   *ui.Transition
	swipeFaceClose  *ui.Transition
	swipePillJelly  *ui.Transition
	swipePillMorph  *ui.Transition
	swipePillLabel  *ui.Transition
	swipeTileMotion *ui.Transition
)

var swipeFaceOpenAnim = ui.Animation{
	Spring: ui.SpringOptions{
		Duration:  420 * time.Millisecond,
		Bounce:    0.30,
		Precision: 0.25,
	},
}

var swipeFaceCloseAnim = ui.Animation{
	Spring: ui.SpringOptions{
		Duration:  340 * time.Millisecond,
		Bounce:    0.14,
		Precision: 0.25,
	},
}

func swipeFaceOpenTransition() *ui.Transition {
	if swipeFaceOpen == nil {
		swipeFaceOpen = &ui.Transition{Animation: swipeFaceOpenAnim, Pose: true, Colors: true}
	}
	return swipeFaceOpen
}

func swipeFaceCloseTransition() *ui.Transition {
	if swipeFaceClose == nil {
		swipeFaceClose = &ui.Transition{Animation: swipeFaceCloseAnim, Pose: true, Colors: true}
	}
	return swipeFaceClose
}

var swipePillJellyAnim = ui.Animation{
	Spring: ui.SpringOptions{
		Duration:  420 * time.Millisecond,
		Bounce:    0.40,
		Precision: 0.25,
	},
}

var swipePillMorphAnim = ui.Animation{
	Spring: ui.SpringOptions{
		Duration:  360 * time.Millisecond,
		Bounce:    0.44,
		Precision: 0.25,
	},
}

func swipePillJellyTransition() *ui.Transition {
	if swipePillJelly == nil {
		swipePillJelly = &ui.Transition{
			Animation: swipePillJellyAnim,
			Width:     true,
			Position:  true,
			Opacity:   true,
			Pose:      true,
			Colors:    true,
			Radius:    true,
		}
	}
	return swipePillJelly
}

func swipePillMorphTransition() *ui.Transition {
	if swipePillMorph == nil {
		swipePillMorph = &ui.Transition{
			Animation: swipePillMorphAnim,
			Width:     true,
			Position:  true,
			Opacity:   true,
			Pose:      true,
			Colors:    true,
			Radius:    true,
		}
	}
	return swipePillMorph
}

func swipePillLabelTransition() *ui.Transition {
	if swipePillLabel == nil {
		swipePillLabel = &ui.Transition{
			Animation: ui.Animation{
				Duration: 200 * time.Millisecond,
				Ease:     ui.EaseOut,
			},
			Opacity: true,
			Pose:    true,
		}
	}
	return swipePillLabel
}

func swipeTileTransition() *ui.Transition {
	if swipeTileMotion == nil {
		swipeTileMotion = &ui.Transition{
			Animation: settleAnim,
			Width:     true,
			Position:  true,
			Opacity:   true,
			Pose:      true,
			Colors:    true,
		}
	}
	return swipeTileMotion
}

func coverTransition() *ui.Transition {
	if cover == nil {
		cover = &ui.Transition{Animation: settleAnim, ClipInset: true}
	}
	return cover
}
