package main

import (
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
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

// hoverRow follows the pointer onto and off the row of number, loading its
// item once it rests there long enough.
func (a *App) hoverRow(number int, in bool) {
	if !in {
		if a.hover.number == number {
			a.hover = hoverIntent{}
		}
		return
	}
	c := ui.Current()
	var wait func()
	wait = func() {
		if a.hover.number != number {
			return
		}
		if rest := a.dwell(number, c.Now()); rest > 0 {
			c.After(rest, wait)
		}
	}
	a.hover = hoverIntent{}
	wait()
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
	if i := slices.IndexFunc(a.issues, func(i Issue) bool { return i.Number == number }); i >= 0 {
		a.prefetchDiff(a.issues[i])
	}
	return 0
}

// maxPrefetchedDiffs bounds the diffs kept before they are asked for, and
// maxPrefetchFiles the size of one worth loading on the chance.
const (
	maxPrefetchedDiffs = 6
	maxPrefetchFiles   = 100
)

// prefetchDiff loads a pull request's diff, so that its files show at once.
// One loads at a time; diffs shown or kept already are left alone.
func (a *App) prefetchDiff(pr Issue) {
	number := pr.Number
	if a.closed || a.kind != KindPRs || pr.Kind != KindPRs || number <= 0 || pr.ChangedFiles > maxPrefetchFiles {
		return
	}
	if number == a.prefetchingDiff || (number == a.diffFor && (a.diffLoaded || a.diffLoading)) {
		return
	}
	if _, ok := a.recentDiffs[number]; ok {
		return
	}
	if _, ok := a.prefetchedDiffs[number]; ok {
		return
	}
	read, repo := a.reads.prefetchDiff.begin(), a.repo
	a.prefetchingDiff = number
	a.spawn(func() {
		text, err := fetchPullRequestDiff(read.ctx, repo, number)
		var patches []editor.FilePatch
		if err == nil {
			patches, err = editor.ParsePatch(text)
		}
		if cancelled(read.ctx) {
			return
		}
		a.post(func() {
			if !a.reads.prefetchDiff.accepts(read) {
				return
			}
			a.prefetchingDiff = 0
			if err != nil || number == a.diffFor && (a.diffLoaded || a.diffLoading) {
				return
			}
			if a.prefetchedDiffs == nil || len(a.prefetchedDiffs) >= maxPrefetchedDiffs {
				a.prefetchedDiffs = map[int][]editor.FilePatch{}
			}
			a.prefetchedDiffs[number] = patches
		})
	})
}

func (a *App) stopDiffPrefetch() {
	a.reads.prefetchDiff.cancel()
	a.prefetchingDiff = 0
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
