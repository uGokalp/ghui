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
		p := a.backPages[n-1]
		a.backPages = a.backPages[:n-1]
		a.forwardPages = append(a.forwardPages, a.page())
		a.goTo(p)
	}
}

func (a *App) goForward() {
	if n := len(a.forwardPages); n > 0 {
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
	}
}

// swipe is two fingers swept sideways across a trackpad, which macOS sends
// as scrolling: a sweep that nothing under the pointer scrolls with, as
// code at its left edge, goes back or forward once.
type swipe struct {
	dx, dy float32
	last   time.Time
	done   bool
}

const (
	swipeDistance = 120
	swipeGap      = 250 * time.Millisecond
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
	if abs32(s.dx) < swipeDistance || abs32(s.dx) < 3*abs32(s.dy) || a.typingNow {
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
	case a.diffVisible && a.activeIssue > 0:
		a.closeDiff()
	case a.activeIssue > 0:
		a.closeIssue()
	}
}

func abs32(v float32) float32 { return max(v, -v) }
