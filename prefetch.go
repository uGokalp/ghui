package main

import (
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
)

// prefetchDwell is how long the pointer rests on a row of the list before
// its item loads in the background, so that opening it shows it at once.
// The pointer passing over rows on its way, or the list scrolling under
// it, loads nothing.
const prefetchDwell = 500 * time.Millisecond

// hoverIntent is the row the pointer rests on, since when, and whether
// its item has been asked for.
type hoverIntent struct {
	number  int
	since   time.Time
	fetched bool
}

// startHoverFrame forgets the row rested on when the frame before showed
// the pointer over none, or another.
func (a *App) startHoverFrame() {
	if a.hoverSeen != a.hover.number {
		a.hover = hoverIntent{}
	}
	a.hoverSeen = 0
}

// hoverRow tells that the pointer is over the row of number in this frame.
func (a *App) hoverRow(c *ui.Context, number int) {
	if rest := a.dwell(number, c.Now()); rest > 0 {
		c.After(rest)
	}
}

// dwell prefetches the item of the row the pointer has rested on long
// enough, and otherwise says how much longer it has to.
func (a *App) dwell(number int, now time.Time) time.Duration {
	a.hoverSeen = number
	h := &a.hover
	if h.number != number {
		*h = hoverIntent{number: number, since: now}
	}
	if h.fetched {
		return 0
	}
	if rest := prefetchDwell - now.Sub(h.since); rest > 0 {
		return rest
	}
	h.fetched = true
	a.prefetchDetail(number)
	return 0
}

// prefetchDetail loads an item's description and first replies into the
// detail cache, one item at a time: a newer prefetch stops the one before.
// Items already cached, and the one open, are left to their own reads.
func (a *App) prefetchDetail(number int) {
	if a.closed || number <= 0 || number == a.activeIssue {
		return
	}
	if _, ok := a.detailCache[number]; ok {
		return
	}
	r := DetailRequest{Kind: a.kind, Repo: a.repo, Number: number, read: a.reads.prefetch.begin()}
	a.spawn(func() {
		fetchDetail(r, func(result DetailResult) { a.post(func() { a.landPrefetch(result) }) })
	})
}

func (a *App) landPrefetch(result DetailResult) {
	r := result.Request
	if !a.reads.prefetch.accepts(r.read) || result.Err != "" || r.Kind != a.kind || r.Number == a.activeIssue {
		return
	}
	if result.StorageError != "" {
		a.storageError = result.StorageError
	}
	cached, ok := a.detailCache[r.Number]
	if !ok {
		i := slices.IndexFunc(a.issues, func(i Issue) bool { return i.Number == r.Number })
		if i < 0 {
			return
		}
		cached.Detail.Issue = a.issues[i]
	}
	if result.Part == PartBody {
		cached.Detail.Issue = result.Detail.Issue
		cached.BodyLoaded = true
	} else {
		comments := result.Detail.Comments
		if r.Kind == KindPRs {
			comments = sortDiscussion(comments)
		}
		cached.Detail.Comments = comments
		cached.Detail.Issue.Comments = max(result.Detail.Issue.Comments, len(comments))
		cached.Detail.HasNext = result.Detail.HasNext
		cached.Detail.Cursor = result.Detail.Cursor
		cached.CommentsLoaded = true
	}
	a.cacheDetail(r.Number, cached)
}
