package main

import (
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// A tab keeps the pages it showed, as a browser does, for back and forward:
// ⌘[ and ⌘], the mouse's side buttons, and swiping on a trackpad.

// page is what a tab shows: a list, the inbox, or an item, its files or
// its guide.
type page struct {
	repo   Repository
	kind   ItemKind
	number int
	files  bool
	guide  bool
	inbox  bool
}

const maxHistory = 100

func (a *App) page() page {
	p := page{repo: a.repo, kind: a.kind, number: a.activeIssue}
	switch {
	case a.activeIssue > 0 && a.diffVisible:
		p.files, p.guide = true, a.guideShown
	case a.activeIssue == 0:
		p.inbox = a.inboxShown
	}
	return p
}

// sameItem tells pages of one item apart from pages of others.
func (p page) sameItem(q page) bool {
	return p.repo.lower() == q.repo.lower() && p.kind == q.kind && p.number == q.number && p.inbox == q.inbox
}

// trackPage keeps the page before each change, once the view shows a
// page another than the last. A page on the way to one that back or
// forward goes to, as an item whose files have yet to load, is not kept.
func (a *App) trackPage() {
	now := a.page()
	if a.pageSeen && now == a.lastPage {
		return
	}
	if t := a.travelTo; t != nil {
		if now == *t || now.sameItem(*t) {
			if now == *t {
				a.travelTo = nil
			}
			a.lastPage = now
			return
		}
		a.travelTo = nil
	}
	if a.pageSeen {
		a.backPages = append(a.backPages, a.lastPage)
		if len(a.backPages) > maxHistory {
			a.backPages = a.backPages[1:]
		}
		a.forwardPages = nil
	}
	a.lastPage, a.pageSeen = now, true
}

func (a *App) canGoBack() bool    { return len(a.backPages) > 0 }
func (a *App) canGoForward() bool { return len(a.forwardPages) > 0 }

func (a *App) goBack() {
	if n := len(a.backPages); n > 0 {
		a.navigated = -1
		p := a.backPages[n-1]
		a.backPages = a.backPages[:n-1]
		a.forwardPages = append(a.forwardPages, a.page())
		a.goTo(p)
	}
}

func (a *App) goForward() {
	if n := len(a.forwardPages); n > 0 {
		a.navigated = 1
		p := a.forwardPages[n-1]
		a.forwardPages = a.forwardPages[:n-1]
		a.backPages = append(a.backPages, a.page())
		a.goTo(p)
	}
}

// goTo shows a page of the history, keeping where a list was scrolled.
func (a *App) goTo(p page) {
	a.travelTo, a.lastPage = &p, a.page()
	sameRepo := p.repo.lower() == a.repo.lower()
	switch {
	case p.inbox && sameRepo:
		a.showInbox()
	case p.number == 0 && sameRepo:
		a.inboxShown = false
		a.closeIssue()
		if a.kind != p.kind {
			a.changeKind(p.kind)
			a.startFetch(false)
		}
	case p.number == a.activeIssue && p.kind == a.kind && sameRepo:
		a.guideShown = p.guide
		if p.files {
			a.showDiff()
		} else {
			a.closeDiff()
		}
	default:
		a.openDestination(GithubDestination{Repo: p.repo, Kind: p.kind, Number: p.number, Diff: p.files, Guide: p.guide})
		if p.inbox {
			a.showInbox()
		}
		// The files need not wait for the conversation to load.
		if p.files && a.activeIssue == p.number {
			a.pendingURLDiff = false
			a.showDiff()
		}
	}
}

// swipe is two fingers swept sideways across a trackpad, which macOS sends
// as scrolling: a sweep that nothing under the pointer scrolls with, as
// code at its left edge, goes back or forward once. Where the trackpad
// says when the fingers leave it (phases), the page follows them and goes
// as they leave, far or fast enough, as Safari's does; elsewhere it goes
// once they have come far enough.
type swipe struct {
	dx, dy float32
	// speed is how fast the fingers were moving sideways, in DIPs a
	// millisecond, smoothed over the last moves.
	speed float32
	last  time.Time
	done  bool
	// sideways is set once the gesture has gone a little way mostly
	// sideways while nothing is being typed, vertical once it has not: a
	// scroll never turns into a swipe, nor a swipe into a scroll. A swipe
	// keeps the rest of its gesture, as browsers do, so the page under it
	// does not scroll up or down as the fingers drift.
	sideways, vertical bool
	phases             bool
}

const (
	swipeDistance = 80
	swipeGap      = 200 * time.Millisecond
	// A flick of swipeFlickDistance at swipeFlickSpeed DIPs a millisecond
	// goes too.
	swipeFlickDistance = 24
	swipeFlickSpeed    = 0.6
	swipeSpring        = 160 * time.Millisecond
	// swipeShift is how far the page moves with the fingers.
	swipeShift = 48
)

func (a *App) swipeInput(ev ui.ScrollEvent) bool {
	if !ev.Precise || ev.Mods != 0 {
		unchanged()
		return false
	}
	was := a.swipeShown()
	took := a.swipeAt(ev, time.Now())
	if !took && was == 0 && a.swipeShown() == 0 {
		unchanged()
	}
	if a.swipeShown() != 0 && !a.swiping.phases {
		// Without phases, the swipe ends as the fingers pause.
		ui.Current().After(swipeGap+time.Millisecond, func() {})
	}
	return took
}

func (a *App) swipeAt(ev ui.ScrollEvent, now time.Time) bool {
	s := &a.swiping
	s.phases = s.phases || ev.Began || ev.Ended
	if ev.Began || !s.phases && now.Sub(s.last) > swipeGap {
		*s = swipe{phases: s.phases}
	}
	dt := now.Sub(s.last)
	s.last = now
	// What follows the fingers' leaving glides on, and starts nothing.
	if ev.Momentum || s.done {
		return s.sideways
	}
	if ev.Ended {
		a.swipeEnd()
		return s.sideways
	}
	if ev.Taken && !s.sideways {
		// What the content under the fingers scrolls with is a scroll.
		s.vertical = true
		return false
	}
	s.dx += ev.DX
	s.dy += ev.DY
	if dt > 0 && dt < swipeGap {
		ms := max(float32(dt.Microseconds())/1000, 4)
		s.speed = 0.5*s.speed + 0.5*ev.DX/ms
	}
	if !s.sideways && !s.vertical && abs32(s.dx)+abs32(s.dy) > 8 {
		s.sideways = abs32(s.dx) > 2*abs32(s.dy) && !a.typing()
		s.vertical = !s.sideways
	}
	if !s.sideways {
		return false
	}
	if s.phases || abs32(s.dx) < swipeDistance {
		// The page and the arrow follow the fingers.
		return true
	}
	s.done = true
	a.swipeGo(s.dx < 0)
	return true
}

// swipeEnd goes back or forward as the fingers leave a swipe that came
// far enough, or was flicked, and springs the page back otherwise.
func (a *App) swipeEnd() {
	s := &a.swiping
	p := a.swipeProgress(s.last)
	s.done = true
	if p == 0 {
		return
	}
	flick := abs32(s.dx) >= swipeFlickDistance && abs32(s.speed) >= swipeFlickSpeed && (s.speed < 0) == (s.dx < 0)
	if abs32(s.dx) >= swipeDistance || flick {
		a.swipeGo(s.dx < 0)
		return
	}
}

// swipeGo goes back as fingers sweeping right move the view left, as
// Safari does, or forward.
func (a *App) swipeGo(back bool) {
	if back {
		a.historyBack()
	} else {
		a.goForward()
	}
}

// historyBack goes back a page, or up from an item when the tab has no
// page to go back to, as when it opened on one.
func (a *App) historyBack() {
	switch {
	case a.canGoBack():
		a.goBack()
	case a.activeIssue > 0:
		a.navigated = -1
		a.up()
	}
}

// swipeProgress is how far the swipe under way has gone, -1 to 1, toward
// back (negative) or forward, while there is a page that way.
func (a *App) swipeProgress(now time.Time) float32 {
	s := &a.swiping
	if s.done || !s.sideways || !s.phases && now.Sub(s.last) > swipeGap {
		return 0
	}
	p := max(min(s.dx/swipeDistance, 1), -1)
	if p < 0 && !a.canGoBack() && a.activeIssue == 0 || p > 0 && !a.canGoForward() {
		return 0
	}
	return p
}

// swipeShown is the swipe's progress as the page shows it, which springs
// back as it animates to none.
func (a *App) swipeShown() float32 { return a.swipeProgress(time.Now()) }

// swipeArrow is the arrow at the card's edge that follows a swipe, as
// Safari's does, and goes as the swipe ends.
func (a *App) swipeArrow(pal *palette, swiped *ui.Animated) {
	p := func() float32 { return swiped.Get() }
	size := func() float32 { return 22 + 14*abs32(p()) }
	full := func() bool { return abs32(p()) >= 1 }
	ui.Box().Style(style.Position(style.Absolute), style.Top(style.Percent(50)), style.Align(style.Center), style.Justify(style.Center),
		style.Width(size), style.Height(size), style.Radius(func() float32 { return size() / 2 }),
		style.Background(func() style.Color { return either(full(), style.Palette.Accent, pal.text.Alpha(0.16)) }),
		style.Invisible(func() bool { return abs32(p()) < 0.01 }),
		style.Opacity(func() float32 { return 0.35 + 0.65*abs32(p()) }),
		style.Dynamic(func() style.Attr {
			edge := style.Length(12 + 24*abs32(p()))
			if p() < 0 {
				return style.Left(edge)
			}
			return style.Right(edge)
		})).Children(func() {
		ui.Show(func() bool { return p() < 0 }, func() { swipeIcon(pal, iconBack, size, full) }, func() { swipeIcon(pal, iconForward, size, full) })
	})
}

func swipeIcon(pal *palette, svg *ui.SVG, size func() float32, full func() bool) {
	half := func() float32 { return size() * 0.5 }
	ui.Icon(svg).Style(style.Width(half), style.Height(half), style.TextColor(func() style.Color { return either(full(), style.Hex("#ffffff"), pal.text) }))
}

func abs32(v float32) float32 { return max(v, -v) }
