package main

import (
	"time"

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
// code at its left edge, goes back or forward once.
type swipe struct {
	dx, dy float32
	last   time.Time
	done   bool
	// sideways is set once the gesture has gone a little way mostly
	// sideways, vertical once it has not: a scroll never turns into a
	// swipe, nor a swipe into a scroll.
	sideways, vertical bool
}

const (
	swipeDistance = 80
	swipeGap      = 200 * time.Millisecond
)

func (a *App) swipeInput(ev ui.InputEvent) bool {
	if ev.Kind != ui.InputScroll || !ev.Precise || ev.Mods != 0 {
		return false
	}
	s := &a.swiping
	if ev.Time.Sub(s.last) > swipeGap {
		*s = swipe{}
	}
	s.last = ev.Time
	// What follows the fingers' leaving glides on, and starts nothing.
	if ev.Momentum || s.done {
		return false
	}
	s.dx += ev.DX
	s.dy += ev.DY
	if !s.sideways && !s.vertical && abs32(s.dx)+abs32(s.dy) > 8 {
		s.sideways = abs32(s.dx) > 2*abs32(s.dy)
		s.vertical = !s.sideways
	}
	if !s.sideways || a.typingNow {
		return false
	}
	if abs32(s.dx) < swipeDistance {
		// The arrow follows the fingers.
		a.post(func() {})
		return false
	}
	s.done = true
	// Fingers sweeping right move the view left, as back does in Safari.
	if s.dx < 0 {
		a.historyBack()
	} else {
		a.goForward()
	}
	return false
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
	if s.done || !s.sideways || now.Sub(s.last) > swipeGap {
		return 0
	}
	p := max(min(s.dx/swipeDistance, 1), -1)
	if p < 0 && !a.canGoBack() && a.activeIssue == 0 || p > 0 && !a.canGoForward() {
		return 0
	}
	return p
}

// swipeArrow is the arrow at the card's edge that follows a swipe, as
// Safari's does, and goes as the swipe ends.
func (a *App) swipeArrow(c *ui.Context, pal *palette) {
	p := a.swipeProgress(c.Now())
	if p == 0 {
		return
	}
	c.After(swipeGap)
	back := p < 0
	size := 22 + 14*abs32(p)
	arrow := ui.Box(c.Key("swipe_arrow")).Absolute().Size(size, size).Radius(size / 2).Center().
		Background(either(abs32(p) >= 1, c.Theme().Accent, pal.text.Alpha(0.16))).Opacity(0.35 + 0.65*abs32(p))
	if back {
		arrow.Left(12 + 24*abs32(p))
	} else {
		arrow.Right(12 + 24*abs32(p))
	}
	arrow.TopPercent(50).Children(func() {
		ui.Icon(c, either(back, iconBack, iconForward)).Size(size*0.5, size*0.5).TextColor(either(abs32(p) >= 1, ui.Hex("#ffffff"), pal.text))
	})
}

func abs32(v float32) float32 { return max(v, -v) }
