package ui

import (
	"slices"
	"time"

	"github.com/egoist/mygo/internal/platform"
	"github.com/egoist/mygo/style"
)

// Going back with a gesture, in a Router: iOS's swipe from the screen's
// edge, which UIKit's stacks have and native UI draws for itself, and
// Android's predictive back, which the system reports as it goes
// (platform.SurfaceBackGesture). The page shown follows the finger off the
// page before it, which shows beneath; let go past half the way, or
// thrown, it goes back, sliding on from where it was, and otherwise it
// slides back over the page before. Router.View attaches this to fingers
// through backSwiper, so apps without a Router do not link it, and
// desktops link no fingers.

// predictiveReach is how far Android's predictive back takes the page, of
// the gesture's progress: part of the way, as the system's own preview of
// going back.
const predictiveReach = 0.35

// pagePeek is a gesture's page before, under the page shown.
type pagePeek struct {
	v *routeView
	// entry distinguishes pages that share the layout beneath the gesture.
	entry *routeEntry
	// under is the page before, and shown the page the gesture takes
	// back.
	under, shown *routePage
	// loc is where the page beneath was before, empty for one just made.
	loc string
	// inner are the pages shown for it in the layouts beneath.
	inner []innerPeek
	// side is +1 left to right, -1 right to left, matching v.slide().
	side float32
	// settle cancels the slide back of a gesture given up.
	settle func()
}

// innerPeek is a page shown inside a layout for a gesture, where it was
// before, empty for one just made, and the page the layout showed.
type innerPeek struct {
	page  *routePage
	loc   string
	shown uint64
}

// routerSwipe handles touch back swipes and Android predictive back for a
// window's Routers (backSwiper).
type routerSwipe struct {
	e     *engine
	swipe *routeView
}

// routerSwipes is attachRouterSwipe once the app shows a Router, for the
// windows that follow fingers only after their views are made, as a
// Tester's (enableTouch).
var routerSwipes func(e *engine)

// attachRouterSwipe connects a window's touch handler to Router back
// gestures once, when its first Router.View mounts on a touch platform.
func attachRouterSwipe(e *engine) {
	rs := &routerSwipe{e: e}
	if e.touch.setBackSwiper(rs) {
		e.on(platform.SurfaceBackGesture, rs.backGesture)
	}
}

// backRouter returns the Router the Back key goes back in now, nil when
// it goes elsewhere or nowhere: what is open, as a menu or a sheet, takes
// the system's back first.
func (s *routerSwipe) backRouter() *Router {
	e := s.e
	if e.takesKey(KeyEscape) || e.layerTakesBack() {
		return nil
	}
	for i := len(e.shortcuts) - 1; i >= 0; i-- {
		sc := e.shortcuts[i]
		if sc.key == KeyBack && sc.mods == 0 && !e.shortcutHeld(sc.at) && sc.takes() {
			r, _ := sc.router.(*Router)
			return r
		}
	}
	return nil
}

func (s *routerSwipe) edgeRTL() (rtl, ok bool) {
	r := s.backRouter()
	if r == nil {
		return false, false
	}
	if v, _ := backRouteView(r); v != nil {
		return s.e.rtlAt(v.stage.id), true
	}
	if len(r.views) > 0 {
		return s.e.rtlAt(r.views[len(r.views)-1].stage.id), true
	}
	return false, false
}

func (s *routerSwipe) skipEdgeSwipe() bool {
	r := s.backRouter()
	return r != nil && (r.stackMoves || r.DisableEdgeSwipe)
}

// backRouteView returns the shallowest view whose page going back in r
// replaces, and the entry it goes back to. nil when r cannot go back or
// the entry before shows the same page (as with another query).
func backRouteView(r *Router) (*routeView, *routeEntry) {
	if r == nil || r.at == 0 {
		return nil, nil
	}
	cur, prev := r.entries[r.at], r.entries[r.at-1]
	level := 0
	for level < len(cur.pages) && level < len(prev.pages) && cur.pages[level] == prev.pages[level] {
		level++
	}
	if level >= len(cur.pages) {
		return nil, nil
	}
	for _, v := range r.views {
		if v.level == level && v.shown == cur.pages[level] && v.pages[v.shown] != nil &&
			(v.parent == nil || v.parent.page.id == cur.pages[level-1]) {
			return v, prev
		}
	}
	return nil, nil
}

// backView returns the view whose page a gesture going back moves in r,
// and the entry it goes back to: the shallowest view whose page the entry
// before shows another of. nil where the pages do not slide, the page shown
// prevents its pop, or the entry before is the same page with another query.
func backView(r *Router) (*routeView, *routeEntry) {
	v, prev := backRouteView(r)
	if v == nil || r.stackMoves || v.c.e.reduceMotion || r.prevents(r.current()) {
		return nil, nil
	}
	switch v.pages[v.shown].pageTransition() {
	case PageAuto, PageSlide, PageSlideFade:
		return v, prev
	}
	return nil, nil
}

// start starts a gesture going back in the Router the Back key goes back
// in, if its page slides.
func (s *routerSwipe) start() {
	s.giveUp()
	if v, prev := backView(s.backRouter()); v != nil {
		v.peekStart(prev)
		s.swipe = v
	}
}

// to takes the page of the gesture going on x of the way back, from 0 to 1.
func (s *routerSwipe) to(x float32) {
	if v := s.swipe; v != nil && v.peek != nil && v.peek.settle == nil {
		v.peekAt(max(0, min(x, 1)))
	}
}

// giveUp sends the page of the gesture going on back over the page before.
func (s *routerSwipe) giveUp() {
	if v := s.swipe; v != nil {
		s.swipe = nil
		v.peekGiveUp()
	}
}

func (s *routerSwipe) moving() bool {
	if s.swipe == nil {
		return false
	}
	if s.swipe.peek != nil && s.swipe.peek.settle == nil {
		return true
	}
	s.swipe = nil
	return false
}

func (s *routerSwipe) clear() { s.swipe = nil }

// backGesture follows Android's predictive back. Letting go goes back
// with the back key, which commits it (routeView.showPage); or it comes as
// cancelled.
func (s *routerSwipe) backGesture(ev platform.SurfaceEvent) bool {
	switch ev.Text {
	case "started":
		s.start()
	case "progress":
		s.to(float32(ev.Scale) * predictiveReach)
	case "cancelled":
		s.giveUp()
	}
	return true
}

// peekStart shows the page of entry prev under the page shown, for a
// gesture going back: the page shown slides over it, as the gesture
// takes it (peekAt).
func (v *routeView) peekStart(prev *routeEntry) {
	if v.unpeek != nil {
		v.unpeek(true)
	}
	v.clearTransition()
	e := v.c.e
	id := v.r.pageAt(prev, v.level)
	loc := ""
	if pg := v.pages[id]; pg != nil {
		loc = pg.loc.Peek()
	}
	under := v.show(id, prev, false)
	shown := v.pages[v.shown]
	p := &pagePeek{v: v, entry: prev, under: under, shown: shown, loc: loc}
	// The page shown in front, over the one before.
	e.unlink(shown.frame.id)
	e.insert(v.stage.id, shown.frame.id, 0)
	// The page beneath takes neither the pointer nor the focus until it
	// shows. Cache both in temporary layers while the gesture moves them.
	e.inertRoots = append(e.inertRoots, under.frame.id)
	// After a jump the layout may have last shown a different child.
	// Follow the previous entry, including layouts made along the way.
	for i := 0; i < len(v.r.views); i++ {
		inner := v.r.views[i]
		if inner.level <= v.level || len(prev.pages) < inner.level ||
			prev.pages[inner.level-1] != inner.parent.page.id || !e.within(inner.box.id, under.frame.id) {
			continue
		}
		if inner.unpeek != nil {
			// A gesture of its own still sliding back.
			inner.unpeek(true)
		}
		inner.done()
		target := v.r.pageAt(prev, inner.level)
		loc := ""
		if pg := inner.pages[target]; pg != nil {
			loc = pg.loc.Peek()
			if target == inner.shown && loc == prev.loc {
				continue
			}
		}
		if old := inner.pages[inner.shown]; old != nil && old.id != target {
			old.frame.Hidden(true)
		}
		pg := inner.show(target, prev, false)
		// Shown already, it stays as the gesture goes back, whichever
		// of the views follows the router first.
		p.inner = append(p.inner, innerPeek{pg, loc, inner.shown})
		inner.shown = target
	}
	prev.restoring = false
	e.setSlideLayer(under.frame.id, true, true)
	e.setSlideLayer(shown.frame.id, true, true)
	upper, lower, _ := v.slide()
	side := float32(1)
	if e.rtlAt(v.stage.id) {
		side = -1
	}
	// Set the slide base styles once; peekAt updates only paint-time poses
	// so every touch move avoids interning throwaway styles or restyling.
	v.still(shown)
	shown.frame.baseResolved(&upper)
	v.still(under)
	under.frame.baseResolved(&lower)
	p.side = side
	v.peek, v.peekX, v.peekVel, v.unpeek, v.giveUp = p, 0, 0, p.end, v.peekGiveUp
	v.peekAt(0)
	v.r.syncTransitioning()
}

// peekAt takes the page shown x of the way back, from 0 to 1, the page
// before moving less beneath it.
func (v *routeView) peekAt(x float32) {
	p := v.peek
	e := v.c.e
	v.peekX = x
	if shown := v.pages[v.shown]; shown != nil {
		v.still(shown)
		e.setPeekPose(shown.frame.id, 100*x*p.side)
	}
	v.still(p.under)
	e.setPeekPose(p.under.frame.id, -30*(1-x)*p.side)
}

// setPeekPose updates id's horizontal slide offset (in percent of its width)
// at paint time without interning a style or triggering a restyle.
func (e *engine) setPeekPose(id nodeID, xPercent float32) {
	l := e.liveOf(id)
	if !l.posed {
		l.posed = true
		e.n(id).flags |= flagPosed
		e.overflowUp(id)
	}
	e.setLivePose(id, style.Transform{XPercent: xPercent})
}

// clearPeekPose drops the temporary paint-time pose set by setPeekPose.
func (e *engine) clearPeekPose(id nodeID) {
	if x := e.ext[id]; x != nil && x.more.motion != nil && x.more.motion.live != nil {
		x.more.motion.live = nil
		e.n(id).live = false
	}
}

// still stops what moves page pg: a gesture given up sliding it back.
func (v *routeView) still(pg *routePage) {
	if e := v.c.e; pg.frame.Valid() && e.n(pg.frame.id).flags&flagMoving != 0 {
		e.stopMotion(pg.frame.id)
	}
}

// swipeSettleAnim scales a curve-based interactive swipe settle animation
// proportionally to the remaining travel and finger release velocity (in
// page-width fractions per second toward the target), while preserving any
// explicit per-route Animation untouched.
func swipeSettleAnim(pg *routePage, anim Animation, remaining, towardVel float32) Animation {
	if pg != nil && pg.anim != nil || anim.Duration <= 0 {
		return anim
	}
	rem := max(0, min(remaining, 1))
	scale := max(float32(0.64), min(rem*1.2, 1))
	dur := time.Duration(float32(anim.Duration) * scale)
	if towardVel > 0.25 && rem > 0 {
		velDur := time.Duration(float64(rem/towardVel) * float64(time.Second))
		if velDur < dur {
			dur = velDur
		}
	}
	const minSettle = 155 * time.Millisecond
	if dur < minSettle && anim.Duration > minSettle {
		dur = minSettle
	}
	if dur > anim.Duration {
		dur = anim.Duration
	}
	anim.Duration = dur
	return anim
}

// maxSwipeVel caps release velocity (in page-width fractions per second)
// seeded into a spring settle track so flick momentum feels brisk without
// extreme overshoot or numerical spikes.
const maxSwipeVel = 6

func clampSwipeVel(v float32) float32 {
	if v > maxSwipeVel {
		return maxSwipeVel
	}
	if v < -maxSwipeVel {
		return -maxSwipeVel
	}
	return v
}

// setPoseXPercentVelocity seeds the initial Pose.XPercent velocity (in
// percentage points per second) on id's active spring pose track so an
// interactive swipe settle seamlessly inherits finger momentum.
func (e *engine) setPoseXPercentVelocity(id nodeID, vel float64) {
	if vel == 0 {
		return
	}
	x := e.ext[id]
	if x == nil || x.more.motion == nil {
		return
	}
	t := x.more.motion.tracks[propPose]
	if t == nil || t.curve || !t.moving || t.n <= 2 {
		return
	}
	t.velocity[2] = vel
}

// pageMoving reports whether pg currently has an active motion track.
func pageMoving(e *engine, pg *routePage) bool {
	return pg != nil && pg.frame.Valid() && e.n(pg.frame.id).flags&flagMoving != 0
}

// peekGiveUp slides the page shown back over the page before, which then
// hides. It does nothing once the gesture ended or was given up.
func (v *routeView) peekGiveUp() {
	if v.peek == nil || v.peek.settle != nil {
		return
	}
	e := v.c.e
	upper, lower, at := v.slide()
	x := v.peekX
	rawVel := clampSwipeVel(v.peekVel)
	vel := -rawVel // positive when moving back toward x=0
	v.peekX = 0
	v.peekVel = 0
	p := v.peek
	anim := swipeSettleAnim(p.shown, p.shown.animation(-1), x, vel)
	if e.motion == nil {
		e.motion = motionCode{}
	}
	tr := &Transition{Animation: anim, Pose: true}
	move := func(pg *routePage, from, to cstyle, pctVel float64) {
		v.still(pg)
		e.clearPeekPose(pg.frame.id)
		pg.frame.baseResolved(&to)
		e.animateWith(pg.frame.id, &from, &to, tr, anim)
		if anim.Duration == 0 && pctVel != 0 {
			e.setPoseXPercentVelocity(pg.frame.id, pctVel)
		}
	}
	shown := v.pages[v.shown]
	if shown != nil {
		move(shown, at(upper, 100*x), upper, float64(100*rawVel*p.side))
	}
	move(p.under, at(lower, -30*(1-x)), at(lower, -30), float64(30*rawVel*p.side))
	if p.settle != nil {
		p.settle()
	}
	finish := func() {
		p.settle = nil
		if v.peek == p {
			v.unpeek(true)
		}
	}
	if anim.Duration == 0 {
		// Spring settle: Pose.XPercent travels up to 100 units whereas
		// SpringOptions.SettleTime measures unit travel (1 -> 0). End once
		// both spring tracks actually come to rest, with a safety fallback.
		stop := e.settleAfter(max(anim.length()*4, 3*time.Second)+anim.Delay, finish)
		var watch *FrameLoop
		watch = newFrameLoop(e, func(Frame) bool {
			if v.peek != p {
				return false
			}
			if !pageMoving(e, shown) && !pageMoving(e, p.under) {
				finish()
				return false
			}
			return true
		})
		watch.Start()
		p.settle = func() {
			stop()
			watch.Stop()
		}
	} else {
		p.settle = e.settleAfter(anim.length()+anim.Delay, finish)
	}
	e.wake()
}

// end ends the gesture: the page before hides and both stand as they did
// before, if reset; else the page before shows, as going back, which
// poses them anew.
func (p *pagePeek) end(reset bool) {
	v := p.v
	e := v.c.e
	if p.settle != nil {
		p.settle()
		p.settle = nil
	}
	if v.peek == p {
		v.peek, v.peekX, v.peekVel, v.unpeek, v.giveUp = nil, 0, 0, nil, nil
	}
	for _, child := range slices.Backward(p.inner) {
		pg := child.page
		inner := pg.view
		if reset && inner.pages[inner.shown] == pg && !pg.current() {
			if child.loc != "" {
				pg.loc.Set(child.loc)
			} else if pg.noKeepAlive {
				inner.drop(pg)
			}
			if pg.frame.Valid() {
				pg.frame.Hidden(true)
			}
			inner.shown = child.shown
			if old := inner.pages[inner.shown]; old != nil {
				old.frame.Hidden(false)
			}
		}
		inner.keep()
	}
	e.inertRoots = slices.DeleteFunc(e.inertRoots, func(id nodeID) bool { return id == p.under.frame.id })
	e.hitDirty = true
	for _, pg := range [2]*routePage{p.shown, p.under} {
		if pg.frame.Valid() {
			e.clearPeekPose(pg.frame.id)
		}
	}
	if !reset {
		return
	}
	for _, pg := range [2]*routePage{p.shown, p.under} {
		if !pg.frame.Valid() {
			continue
		}
		v.still(pg)
		e.setSlideLayer(pg.frame.id, false, false)
		pg.frame.baseStyle(pageStyle())
		if pg.id != v.shown {
			pg.hide()
		}
	}
	if v.stage.Valid() {
		v.stage.baseStyle(pageStyle())
	}
	if p.loc != "" {
		p.under.loc.Set(p.loc)
	}
	v.keep()
	v.r.syncTransitioning()
	e.wake()
}

// BackGesture is going back in a Router as the app's own gesture goes,
// as UIKit's percent-driven transitions are: the page shown follows the
// gesture off the page before, which shows beneath it as it was left,
// with its state and where it was scrolled (BeginBack).
type BackGesture struct {
	r *Router
	// v is the view whose page moves, nil where the pages do not slide;
	// peek is the gesture's, which ends as it does, or as something else
	// shows another page.
	v    *routeView
	peek *pagePeek
	done bool
}

// BeginBack starts going back as a gesture of the app's own goes, as a
// drag from the window's edge on a desktop's touchscreen or with the
// mouse, or a swipe on Android with three-button navigation: Update takes
// the page shown the gesture's way off the page before, Finish goes back
// one entry from there, and Cancel slides it back, staying. Where the
// pages do not slide (Transition, reduced motion, SystemStack), Update
// moves nothing and Finish goes back all the same; where the page prevents
// its pop (Route.PreventPop), Finish calls its OnPopAttempt instead. It
// returns nil where there is no page before. The swipe from iOS's edge and Android's
// predictive back need none of it.
//
//	var back *ui.BackGesture
//	var from float32
//	edge.OnPointer(func(p ui.PointerEvent) {
//		switch p.Kind {
//		case ui.PointerPress:
//			back, from = router.BeginBack(), p.Window.X
//		case ui.PointerMove:
//			back.Update((p.Window.X - from) / width)
//		case ui.PointerRelease:
//			if p.Window.X-from > width/2 {
//				back.Finish()
//			} else {
//				back.Cancel()
//			}
//		}
//	})
//
// Its methods do nothing on nil, or once it ended.
func (r *Router) BeginBack() *BackGesture {
	r.current()
	if r.at == 0 {
		return nil
	}
	g := &BackGesture{r: r}
	v, prev := backView(r)
	if v == nil {
		return g
	}
	if v.c.e.touch != nil {
		// A finger's swipe going on gives way.
		v.c.e.touch.clearBackSwipe()
	}
	v.peekStart(prev)
	g.v, g.peek = v, v.peek
	return g
}

// moving reports whether the gesture still moves the page.
func (g *BackGesture) moving() bool {
	return g.v != nil && g.v.peek == g.peek && g.peek.settle == nil
}

// Update takes the page shown progress of the way back, from 0, where it
// is, to 1, off the page before: the gesture's way, right to left too.
func (g *BackGesture) Update(progress float32) {
	if g == nil || g.done || !g.moving() {
		return
	}
	g.v.peekAt(max(0, min(progress, 1)))
	g.v.c.e.wake()
}

// Finish goes back, the page sliding on from where the gesture took it.
func (g *BackGesture) Finish() {
	if g == nil || g.done {
		return
	}
	g.done = true
	if g.v == nil || g.moving() {
		g.r.userBack(1)
	}
}

// Cancel slides the page shown back over the page before, staying.
func (g *BackGesture) Cancel() {
	if g == nil || g.done {
		return
	}
	g.done = true
	if g.moving() {
		g.v.peekGiveUp()
	}
}
