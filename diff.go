package main

import (
	"path"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// A pull request's diff is one list of the files' cards, as GitHub's Files
// changed: each file is a header, which the list pins at its top while its
// diff scrolls under it, and its diff while unfolded.

const (
	diffHeaderHeight = 36
	// Files with more changed lines than this start folded, as generated
	// files and binaries do, so a large pull request opens at once.
	foldedLines = 600
	codeFont    = "SF Mono, Menlo, Consolas, monospace"
)

var (
	colorAdded       = s.Hex("#0dbe4e")
	colorDeleted     = s.Hex("#ff2e3f")
	colorModified    = s.Hex("#d4a72c")
	colorGeneratedFg = s.Hex("#c56e0e")
	colorGeneratedBg = colorGeneratedFg.Alpha(0.14)
	colorWhite       = s.Hex("#ffffff")
)

type diffAnnotationCache struct {
	commentsID  *Comment
	commentsLen int
	width       float32
	hasDraft    bool
	draftSide   editor.DiffSide
	draftLine   int
	draftErr    bool
	valid       bool
	out         []editor.DiffAnnotation
}

type diffFile struct {
	name       string
	dir, base  string
	tip        string
	statText   string
	linesTip   string
	key        string // in diffViewed and diffCollapsed: repository, pull request and path
	status     string
	patch      editor.FilePatch
	lines      patchLines
	linesBuilt bool
	state      *editor.DiffState
	added      int
	gone       int
	// startsFolded: binary, generated or very large.
	startsFolded bool
	generated    bool
	// view tells the file's diff from a guide's view of one of its hunks.
	view string
	// width is the viewer's, a side's in a split view, last frame.
	width float32
	// spaceOnly: every change was of whitespace, which is hidden.
	spaceOnly bool
	// rawAdded and rawGone count the lines GitHub's patch changes, whatever
	// whitespace hides, to tell a file changed since it was viewed.
	rawAdded, rawGone int
	annCache          diffAnnotationCache
}

func (f *diffFile) patchLines() patchLines {
	if !f.linesBuilt {
		f.lines = linesOf(f.patch)
		f.linesBuilt = true
	}
	return f.lines
}

// diffLayout is what the diff's views derive from its files, kept until a
// file folds, is viewed, or the filter or a directory changes.
type diffLayout struct {
	version     int
	rows        []diffRow
	items       []diffItem
	heads       []int
	viewed      int
	openFiles   int
	added       int
	gone        int
	viewedLabel string
	tree        []treeNode
	treeVersion int
	treeFilter  string
}

// diffRowKey names a row of the diff by its file's path, so the rows in
// view stay put as a refresh adds or drops files above them.
type diffRowKey struct {
	file string
	diff bool
}

type diffRow struct {
	file int // -1 for the pull request's summary
	diff bool
}

func newDiffFile(p editor.FilePatch) *diffFile {
	return newShownDiffFile(p, false)
}

// newShownDiffFile is the file of raw, shown without its changes of
// whitespace alone when hideSpace.
func newShownDiffFile(raw editor.FilePatch, hideSpace bool) *diffFile {
	p := raw
	if hideSpace {
		p = withoutWhitespace(raw)
	}
	f := &diffFile{name: p.NewName, patch: p, status: "modified"}
	f.rawAdded, f.rawGone = countLines(raw)
	f.spaceOnly = hideSpace && len(p.Hunks) == 0 && len(raw.Hunks) > 0
	switch {
	case p.OldName == "":
		f.status = "added"
	case p.NewName == "":
		f.name, f.status = p.OldName, "deleted"
	case p.OldName != p.NewName:
		f.status = "renamed"
	}
	if hideSpace {
		f.added, f.gone = countLines(p)
	} else {
		f.added, f.gone = f.rawAdded, f.rawGone
	}
	f.dir, f.base = path.Split(f.name)
	f.tip = f.name
	if f.status == "renamed" {
		f.tip = f.patch.OldName + " → " + f.patch.NewName
	}
	if f.added+f.gone > 0 {
		f.statText = "+" + compactCount(f.added) + " -" + compactCount(f.gone)
		f.linesTip = strconv.Itoa(f.added) + " lines added, " + strconv.Itoa(f.gone) + " removed"
	}
	f.generated = generated(f.name)
	f.startsFolded = f.binary() || f.spaceOnly || f.generated || f.added+f.gone > foldedLines
	return f
}

func countLines(p editor.FilePatch) (added, gone int) {
	for _, h := range p.Hunks {
		for _, line := range h.Lines {
			if line == "" {
				continue
			}
			switch line[0] {
			case '+':
				added++
			case '-':
				gone++
			}
		}
	}
	return added, gone
}

var generatedNames = map[string]bool{
	"go.sum": true, "package-lock.json": true, "yarn.lock": true, "pnpm-lock.yaml": true, "bun.lock": true,
	"bun.lockb": true, "Cargo.lock": true, "Gemfile.lock": true, "poetry.lock": true, "composer.lock": true, "uv.lock": true,
}

// generated tells files a review skips: lockfiles, minified bundles and
// vendored dependencies.
func generated(name string) bool {
	base := path.Base(name)
	if generatedNames[base] || strings.HasSuffix(base, ".min.js") || strings.HasSuffix(base, ".min.css") || strings.HasSuffix(base, ".map") {
		return true
	}
	for _, dir := range []string{"vendor/", "node_modules/", "dist/"} {
		if strings.HasPrefix(name, dir) || strings.Contains(name, "/"+dir) {
			return true
		}
	}
	return false
}

func (f *diffFile) binary() bool { return f.patch.Binary || len(f.patch.Hunks) == 0 && !f.spaceOnly }

func (a *App) diffKey(name string) string {
	return a.repo.lower() + "#" + strconv.Itoa(a.activeIssue) + "|" + name
}

func (a *App) viewed(f *diffFile) bool { return a.diffViewed[f.key] }

// folded tells whether a file shows its header alone: as the user left it,
// else when viewed, generated, binary or very large.
func (a *App) folded(f *diffFile) bool {
	if v, ok := a.diffCollapsed[f.key]; ok {
		return v
	}
	return a.viewed(f) || f.startsFolded
}

func (a *App) setViewed(f *diffFile, viewed bool) {
	a.diffViewed[f.key] = viewed
	delete(a.diffCollapsed, f.key)
	a.diffChanged()
}

func (a *App) setFolded(f *diffFile, fold bool) {
	a.diffCollapsed[f.key] = fold
	a.diffChanged()
}

// diffChanged drops the layout derived from the files' folds and views.
func (a *App) diffChanged() { a.diffVersion++ }

func (a *App) layoutDiff() *diffLayout {
	l := &a.diffCache
	if l.version == a.diffVersion && l.rows != nil {
		return l
	}
	l.version, l.viewed, l.openFiles, l.added, l.gone = a.diffVersion, 0, 0, 0, 0
	// Fresh slices: the lists tell a change of them by their identity.
	l.heads = make([]int, len(a.diffFiles))
	l.rows = make([]diffRow, 1, 1+2*len(a.diffFiles))
	l.rows[0] = diffRow{file: -1}
	l.items = make([]diffItem, 1, cap(l.rows))
	for i, f := range a.diffFiles {
		l.heads[i] = len(l.rows)
		l.rows = append(l.rows, diffRow{file: i})
		l.items = append(l.items, diffItem{f: f})
		if !a.folded(f) {
			l.rows = append(l.rows, diffRow{file: i, diff: true})
			l.items = append(l.items, diffItem{f: f, diff: true})
			l.openFiles++
		}
		if a.viewed(f) {
			l.viewed++
		}
		l.added += f.added
		l.gone += f.gone
	}
	l.viewedLabel = strconv.Itoa(l.viewed) + " of " + strconv.Itoa(len(a.diffFiles)) + " viewed"
	return l
}

func (a *App) viewedCount() int { return a.layoutDiff().viewed }

func (a *App) diffRows() (rows []diffRow, heads []int) {
	l := a.layoutDiff()
	return l.rows, l.heads
}

// currentFile is the file whose card is at the top of the list.
func (a *App) currentFile() int {
	rows, _ := a.diffRows()
	first, _ := a.diffList.Visible()
	if first < 0 || first >= len(rows) {
		return 0
	}
	return max(rows[first].file, 0)
}

func (a *App) revealFile(i int) {
	if i < 0 || i >= len(a.diffFiles) {
		return
	}
	_, heads := a.diffRows()
	a.diffFocus = a.diffFiles[i].name
	a.diffList.ScrollTo(heads[i], s.Start)
}

func (a *App) setAllFolded(fold bool) {
	top := a.currentFile()
	for _, f := range a.diffFiles {
		a.diffCollapsed[f.key] = fold
	}
	a.diffChanged()
	a.revealFile(top)
}

// showDiff shows the files of the pull request open, fetched once.
func (a *App) showDiff() {
	if a.diffFor == a.activeIssue && (a.diffLoaded || a.diffLoading) {
		a.diffVisible = true
		return
	}
	if d, ok := a.recentDiffs[a.activeIssue]; ok && a.kind == KindPRs {
		// Shown at once as it was, and brought up to date behind.
		a.startDiffFetch()
		a.setDiffFiles(d.patches)
		a.diffLoaded = true
		if a.travelTo != nil {
			a.diffList = d.list
		}
		return
	}
	if patches, ok := a.prefetchedDiffs[a.activeIssue]; ok && a.kind == KindPRs {
		a.startDiffFetch()
		a.setDiffFiles(patches)
		a.diffLoaded = true
		return
	}
	a.startDiffFetch()
}

// recentDiff is a pull request's diff kept as another opens, so that going
// back to its files shows them at once.
type recentDiff struct {
	patches []editor.FilePatch
	list    *place
}

const maxRecentDiffs = 6

func (a *App) keepDiff() {
	if !a.diffLoaded || a.diffFor <= 0 || len(a.diffPatches) == 0 {
		return
	}
	if a.recentDiffs == nil || len(a.recentDiffs) >= maxRecentDiffs {
		a.recentDiffs = map[int]recentDiff{}
	}
	a.recentDiffs[a.diffFor] = recentDiff{a.diffPatches, a.diffList}
}

func prepareDiffStates(patches []editor.FilePatch, hideSpace bool) map[string]*editor.DiffState {
	states := make(map[string]*editor.DiffState, len(patches))
	for _, raw := range patches {
		f := newShownDiffFile(raw, hideSpace)
		if f.startsFolded || f.spaceOnly || f.binary() {
			continue
		}
		st := &editor.DiffState{}
		st.SetPatch(f.patch)
		states[f.name] = st
	}
	return states
}

func (a *App) startDiffFetch() {
	if a.kind != KindPRs || a.activeIssue <= 0 || a.diffLoading {
		return
	}
	if a.diffFor != a.activeIssue {
		a.diffFiles, a.diffPatches, a.diffLoaded, a.diffFocus, a.diffFilter = nil, nil, false, "", ""
		a.lineDraft = nil
		a.resetGuideStop()
		a.diffList, a.diffFileList = newPlace(), newPlace()
		clear(a.diffClosedDirs)
		a.diffChanged()
	}
	a.diffFor = a.activeIssue
	if a.prefetchingDiff == a.activeIssue {
		a.stopDiffPrefetch()
	}
	read, repo, number, hideSpace := a.reads.diff.begin(), a.repo, a.activeIssue, a.ws.whitespace == 1
	head := a.detail.Issue.HeadOID
	a.diffVisible, a.diffLoading, a.diffError = true, true, ""
	a.spawn(func() {
		if cached, ok := readDiffCache(repo, number, head); ok {
			if files, err := editor.ParsePatch(cached); err == nil && !cancelled(read.ctx) {
				prepared := prepareDiffStates(files, hideSpace)
				a.post(func() {
					if !a.reads.diff.accepts(read) || a.diffLoaded {
						return
					}
					a.setDiffFilesWithStates(files, prepared, hideSpace)
					a.diffLoaded = true
				})
			}
		}
		text, err := fetchPullRequestDiff(read.ctx, repo, number)
		var files []editor.FilePatch
		var prepared map[string]*editor.DiffState
		if err == nil {
			files, err = editor.ParsePatch(text)
			if err == nil && !cancelled(read.ctx) {
				prepared = prepareDiffStates(files, hideSpace)
				if head != "" {
					_ = storeDiffCache(repo, number, head, text)
				}
			}
		}
		if cancelled(read.ctx) {
			return
		}
		a.post(func() {
			if !a.reads.diff.accepts(read) {
				return
			}
			a.diffLoading = false
			if err != nil {
				if !a.diffLoaded {
					a.diffError = err.Error()
				}
				return
			}
			a.setDiffFilesWithStates(files, prepared, hideSpace)
			a.diffLoaded = true
			delete(a.recentDiffs, number)
			delete(a.prefetchedDiffs, number)
		})
	})
}

func (a *App) setDiffFiles(patches []editor.FilePatch) {
	a.setDiffFilesWithStates(patches, nil, false)
}

func (a *App) setDiffFilesWithStates(patches []editor.FilePatch, prepared map[string]*editor.DiffState, preparedHideSpace bool) {
	previous := make(map[string]*diffFile, len(a.diffFiles))
	for _, f := range a.diffFiles {
		previous[f.name] = f
	}
	hideSpace := a.ws.whitespace == 1
	a.diffPatches, a.diffHidesSpace = patches, hideSpace
	a.guideFiles = nil
	a.diffFiles = make([]*diffFile, 0, len(patches))
	defer a.diffChanged()
	totalOpenLines := 0
	for _, p := range patches {
		f := newShownDiffFile(p, hideSpace)
		f.key, f.view = a.diffKey(f.name), f.name
		old := previous[f.name]
		// A file whose change is the same keeps its viewer, and where it was.
		if old != nil && old.added == f.added && old.gone == f.gone && old.spaceOnly == f.spaceOnly && old.state != nil {
			f.state = old.state
		} else if prepared != nil && preparedHideSpace == hideSpace {
			f.state = prepared[f.name]
		}
		if old != nil && (old.rawAdded != f.rawAdded || old.rawGone != f.rawGone) && a.viewed(f) {
			// It changed since it was viewed: it opens again.
			a.setViewed(f, false)
		}
		if f.state == nil && !a.folded(f) && !f.spaceOnly && !f.binary() && totalOpenLines < 6000 {
			f.state = &editor.DiffState{}
			f.state.SetPatch(f.patch)
			totalOpenLines += f.added + f.gone
		}
		a.diffFiles = append(a.diffFiles, f)
	}
}

func (a *App) diffStats() (files, added, deleted int) {
	l := a.layoutDiff()
	return len(a.diffFiles), l.added, l.gone
}

// closeDiff goes back to the discussion; a diff still loading goes on, to
// show when its tab is chosen again.
func (a *App) closeDiff() {
	a.diffVisible = false
}

// dropDiff forgets the diff, as another pull request opens.
func (a *App) dropDiff() {
	a.keepDiff()
	a.reads.diff.cancel()
	a.diffVisible, a.diffLoading, a.diffFor = false, false, 0
}

// diffItem is a row of the diff's list: the pull request's summary (no
// file), a file's header, or its diff.
type diffItem struct {
	f    *diffFile
	diff bool
}

func (it diffItem) key() diffRowKey {
	if it.f == nil {
		return diffRowKey{}
	}
	return diffRowKey{it.f.name, it.diff}
}

// sameSlice tells a slice made again from one kept: what is derived is
// cached, and made anew, in a fresh slice, only as it changes.
func sameSlice[T any](a, b []T) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
}

func statusLetter(status string) (string, s.Color) {
	switch status {
	case "added":
		return "A", colorAdded
	case "deleted":
		return "D", colorDeleted
	case "renamed":
		return "R", blue
	}
	return "M", colorModified
}

func lineCounts(added, gone int, size float32) {
	countsRow("+"+formatCount(added), "−"+formatCount(gone), size)
}

// liveLineCounts is lineCounts of counts following the state.
func liveLineCounts(counts func() (added, gone int), size float32) {
	countsRow(live(func() string { n, _ := counts(); return "+" + formatCount(n) }),
		live(func() string { _, n := counts(); return "−" + formatCount(n) }), size)
}

func countsRow[T ui.StringValue](added, gone T, size float32) {
	pal := paletteFor()
	ui.Row().Style(s.Gap(6), s.NoShrink(true)).Children(func() {
		ui.Text(added).Style(s.Font(codeFont), s.FontSize(size), s.FontWeight(600), s.TextColor(pal.addText))
		ui.Text(gone).Style(s.Font(codeFont), s.FontSize(size), s.FontWeight(600), s.TextColor(pal.delText))
	})
}

// ---- The diff's main area ----

type diffScreen int

const (
	diffBlank diffScreen = iota
	diffEmpty
	diffShown
	diffSpinner
	diffGuide
)

func (a *App) diffScreen() diffScreen {
	switch {
	case a.guideShown && a.diffLoaded && len(a.diffFiles) > 0:
		return diffGuide
	case a.diffLoaded && len(a.diffFiles) == 0:
		return diffEmpty
	case a.diffLoaded:
		return diffShown
	case a.diffLoading:
		return diffSpinner
	}
	return diffBlank
}

func (a *App) diffView(pal *palette) {
	ui.Watch(live(func() bool { return a.diffLoaded && a.diffHidesSpace != (a.ws.whitespace == 1) }), func(stale, _ bool) {
		if stale {
			act(func() { a.setDiffFiles(a.diffPatches) })
		}
	})
	ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch), s.Background(pal.diffBg)).Children(func() {
		on(a.diffScreen, func(screen diffScreen) {
			if screen == diffGuide {
				a.guideView(pal)
				return
			}
			when(func() bool { return a.diffError != "" }, func() {
				ui.Column().Style(s.Padding(12, 14, 0)).Children(func() {
					notice(live(func() string { return "Diff could not be loaded: " + a.diffError }))
				})
			})
			switch screen {
			case diffEmpty:
				ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Text("No changes in this pull request.").Style(s.FontSize(14), s.TextColor(pal.textMuted))
				})
			case diffShown:
				a.diffCards(pal)
			case diffSpinner:
				ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() { ui.Spinner().Label("Loading changes") })
			}
		})
	})
}

func (a *App) diffCards(pal *palette) {
	items := ui.NewMemoFunc(live(func() []diffItem { return a.layoutDiff().items }), sameSlice[diffItem])
	var list *ui.ListElement[diffItem, diffRowKey]
	list = ui.List(items, diffItem.key, func(it diffItem, r ui.ListRow) {
		switch {
		case it.f == nil:
			a.pullSummary(pal)
		case it.diff:
			a.fileDiff(pal, it.f)
		default:
			// The band above the header spaces the cards, and hides the
			// lines scrolling under it while it is pinned.
			ui.Column().Style(s.Width(s.Fill), s.Align(s.Stretch), s.Padding(12, 0, 0, 0), s.Background(pal.diffBg)).Children(func() {
				a.fileHeader(pal, it.f, func() { list.ScrollTo(r.Index(), 0) })
			})
		}
	}).Header(func(it diffItem) bool { return it.f != nil && !it.diff }).
		Style(s.Grow(1), s.MinHeight(0), s.Padding(0, 14, 24))
	list.ScrollbarInsets(s.Pad(diffHeaderHeight+12, 0, 0, 0))
	// The sidebar's tree follows the file at the top as the list scrolls.
	scroll := ui.NewScrollState()
	list.TrackScroll(scroll)
	shown := false
	ui.Watch(func() int {
		scroll.Y()
		return a.currentFile()
	}, func(int, int) {
		if shown {
			changed()
		}
		shown = true
	})
	keepPlace(list, a.diffList)
}

// pullSummary is the card above the files: who wants to merge what.
func (a *App) pullSummary(pal *palette) {
	author := func() string { return authorName(a.detail.Issue.Author) }
	ui.Row().Style(s.Margin(12, 0, 0, 0), s.Padding(12, 16), s.Gap(12), s.Align(s.Center), s.Radius(cardRadius), s.Background(pal.fileHeader), s.BorderWidth(1), s.BorderColor(pal.divider)).Children(func() {
		ui.Box().Style(s.Width(34), s.Height(34), s.Radius(17), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			s.Background(color(func() s.Color { return avatarColor(author()) }))).Children(func() {
			ui.Text(live(func() string {
				if name := author(); name != "" {
					return strings.ToUpper(name[:1])
				}
				return "?"
			})).Style(s.FontSize(14), s.FontWeight(650), s.TextColor(colorWhite))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			title := live(func() string { return a.detail.Issue.Title })
			ui.Text(title).Style(s.FontSize(14), s.FontWeight(650), s.SingleLine(true), s.Ellipsis("…")).Tooltip(title)
			ui.Text(live(func() string {
				issue := a.detail.Issue
				meta := author() + " wants to merge"
				if issue.HeadRef != "" && issue.BaseRef != "" {
					meta += " " + issue.HeadRef + " into " + issue.BaseRef
				}
				return meta
			})).Style(s.FontSize(12), s.TextColor(pal.textMuted), s.SingleLine(true), s.Ellipsis("…"))
		})
		ui.Text(live(func() string { return plural(len(a.diffFiles), "file") })).Style(s.FontSize(12), s.TextColor(pal.textMuted), s.NoShrink(true))
		ui.Row().Style(s.Padding(4, 9), s.Radius(14), s.Background(pal.chip), s.NoShrink(true)).Children(func() {
			liveLineCounts(func() (int, int) { _, added, gone := a.diffStats(); return added, gone }, 12)
		})
	})
}

var avatarColors = []s.Color{s.Hex("#b45f8f"), s.Hex("#6d5fb4"), s.Hex("#3f7fb8"), s.Hex("#2f9a7a"), s.Hex("#b8863f"), s.Hex("#b8553f")}

func avatarColor(name string) s.Color {
	h := 0
	for _, r := range name {
		h = h*31 + int(r)
	}
	if h < 0 {
		h = -h
	}
	return avatarColors[h%len(avatarColors)]
}

func (a *App) fileHeader(pal *palette, f *diffFile, folding func()) {
	folded := liveIf(func() bool { return a.folded(f) })
	hdr := ui.Row().Style(s.Height(diffHeaderHeight), s.Padding(0, 8, 0, 8), s.Gap(8), s.Align(s.Center), s.Background(pal.fileHeader), s.BorderWidth(1),
		s.BorderColor(color(func() s.Color { return either(a.diffFocus == f.name, s.Palette.Accent.Alpha(0.5), pal.divider) })),
		s.Dynamic(func() s.Attr {
			if folded() {
				return s.Radius(cardRadius)
			}
			return s.Radius(cardRadius, cardRadius, 0, 0)
		}))
	hdr.ContextMenu(func(m *ui.Menu) {
		viewed := a.viewed(f)
		m.Item("Copy Path").OnClick(func() { a.copyText(f.name) })
		m.Item("Viewed").Checked(viewed).OnClick(func() {
			a.setViewed(f, !viewed)
			folding()
		})
		m.Separator()
		m.Item("Collapse All").OnClick(func() { a.setAllFolded(true) })
		m.Item("Expand All").OnClick(func() { a.setAllFolded(false) })
	})
	hdr.Children(func() {
		hovered := ui.NewSignal(false)
		toggle := ui.ButtonBase().Label(f.name).Tooltip(f.tip).FocusRing(false).
			Style(s.Height(diffHeaderHeight), s.Gap(8), s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Align(s.Center), s.Justify(s.Start)).
			OnHover(func(in bool) { hovered.Set(in) })
		toggle.OnClick(func() {
			folding()
			a.setFolded(f, !a.folded(f))
		})
		toggle.Children(func() {
			turn := ui.AnimateTo(func() float32 { return either[float32](folded(), 0, 90) }, snap)
			ui.Box().Style(s.Width(26), s.Height(26), s.Radius(13), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				s.Background(func() s.Color { return either(hovered.Get(), pal.rowHover, s.Transparent) }), eased).Children(func() {
				ui.Icon(iconChevron).Style(s.Width(13), s.Height(13), s.TextColor(pal.textMuted), s.Rotate(turn.Get))
			})
			ui.RichText(func() {
				ui.Text(f.dir).Style(s.TextColor(pal.textMuted))
				ui.Text(f.base).Style(s.FontWeight(650), s.TextColor(color(func() s.Color {
					return either(a.folded(f) || a.viewed(f) || f.status == "deleted", pal.textMuted, pal.text)
				})))
			}).Style(s.Font(codeFont), s.FontSize(12.5), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
		})
		letter, color := statusLetter(f.status)
		ui.Text(letter).Style(s.Font(codeFont), s.FontSize(11), s.FontWeight(700), s.TextColor(color), s.NoShrink(true)).Tooltip(f.status)
		switch {
		case f.spaceOnly:
			pill("Whitespace", pal.chip, pal.textMuted)
		case f.binary():
			pill("Binary", pal.chip, pal.textMuted)
		case f.generated:
			pill("Generated", colorGeneratedBg, colorGeneratedFg)
		}
		if f.added+f.gone > 0 {
			ui.Row().Style(s.Padding(4, 9), s.Radius(14), s.Background(pal.chip), s.NoShrink(true)).
				Tooltip(f.linesTip).Children(func() { lineCounts(f.added, f.gone, 12) })
		}
		a.viewedButton(pal, f, folding)
	})
}

// viewedButton marks a file viewed, which folds it.
func (a *App) viewedButton(pal *palette, f *diffFile, folding func()) {
	viewed := liveIf(func() bool { return a.viewed(f) })
	on := bindBool(func() bool { return a.viewed(f) }, func(v bool) {
		a.setViewed(f, v)
		folding()
	})
	ui.CheckboxBase(on).Label("Viewed").Tooltip("Mark viewed and fold (V)").
		Style(s.Gap(7), s.Height(28), s.Padding(0, 11), s.Radius(14), s.NoShrink(true), s.Align(s.Center), s.BorderWidth(1),
			s.BorderColor(color(func() s.Color { return either(viewed(), pal.viewed.Alpha(0.44), s.RGBA(127, 127, 127, 0.25)) })),
			s.Background(s.Transparent), s.Hover(s.Background(pal.rowHover)), eased).
		Children(func() {
			ui.Box().Style(s.Width(15), s.Height(15), s.Radius(4), s.Align(s.Center), s.Justify(s.Center), s.BorderColor(s.RGBA(127, 127, 127, 0.45)),
				s.BorderWidth(func() float32 { return either[float32](viewed(), 0, 1.5) }),
				s.Background(color(func() s.Color { return either(viewed(), pal.viewed, s.Transparent) })), eased).Children(func() {
				ui.Icon(iconCheck).Style(s.Width(11), s.Height(11), s.TextColor(pal.card)).Hidden(func() bool { return !viewed() })
			})
			ui.Text("Viewed").Style(s.FontSize(12), s.FontWeight(600), s.TextColor(color(func() s.Color { return either(viewed(), pal.viewed, pal.text) })))
		})
}

func (a *App) fileDiff(pal *palette, f *diffFile) {
	ui.Column().Style(s.Width(s.Fill), s.Align(s.Stretch)).Children(func() {
		ui.Column().Style(s.BorderWidth(0, 1, 1, 1), s.BorderColor(pal.divider), s.Radius(0, 0, cardRadius, cardRadius), s.Background(pal.card), s.Overflow(s.Clip)).Children(func() {
			if f.spaceOnly {
				ui.Text("Only whitespace changed in this file.").Style(s.FontSize(13), s.TextColor(pal.textMuted), s.Padding(14))
				return
			}
			if f.binary() {
				ui.Text("No text changes to show for this file.").Style(s.FontSize(13), s.TextColor(pal.textMuted), s.Padding(14))
				return
			}
			if f.state == nil {
				f.state = &editor.DiffState{}
				f.state.SetPatch(f.patch)
			}
			d := f.state
			d.FitContent = true
			d.Font = editor.Font{Family: codeFont, Size: 12}
			d.OnGutterButton = func(r editor.DiffLineRange) { a.openLineDraft(f, r) }
			d.RenderAnnotation = func(an editor.DiffAnnotation) { a.lineAnnotation(f, an) }
			layout := func() editor.DiffLayout { return either(a.ws.diffLayout == 1, editor.DiffSplit, editor.DiffUnified) }
			on(layout, func(layout editor.DiffLayout) {
				d.Layout = layout
				d.Annotations = slices.Clone(a.lineAnnotations(f, f.width))
				view := editor.DiffView(d).Style(s.Width(s.Fill))
				size := view.Size()
				sides := float32(either(layout == editor.DiffSplit, 2, 1))
				// The comments under the lines follow the state, each as
				// high as its text wraps to in the viewer's width.
				ui.WatchFunc(func() []editor.DiffAnnotation {
					track()
					if w := size.Get().Width; w > 0 {
						f.width = w / sides
					}
					return slices.Clone(a.lineAnnotations(f, f.width))
				}, func(anns, _ []editor.DiffAnnotation) {
					if !slices.Equal(anns, d.Annotations) {
						d.Annotations = anns
						d.Refresh()
					}
				}, slices.Equal[[]editor.DiffAnnotation])
			})
		})
	})
}

// ---- The diff's sidebar: the files as a tree ----

type treeNode struct {
	key, name, tooltip string
	depth              int
	file               int // -1 for a directory
	status             string
}

// diffTree lists the files matching the filter under their directories,
// a directory holding one directory alone joined to it, as godiff does.
func (a *App) diffTree() []treeNode {
	l := a.layoutDiff()
	if l.tree != nil && l.treeVersion == a.diffVersion && l.treeFilter == a.diffFilter {
		return l.tree
	}
	l.tree, l.treeVersion, l.treeFilter = a.buildDiffTree(), a.diffVersion, a.diffFilter
	return l.tree
}

func (a *App) buildDiffTree() []treeNode {
	type dir struct {
		dirs  map[string]*dir
		order []string
		files map[string]int
	}
	newDir := func() *dir { return &dir{dirs: map[string]*dir{}, files: map[string]int{}} }
	root := newDir()
	query := strings.ToLower(strings.TrimSpace(a.diffFilter))
	for i, f := range a.diffFiles {
		if query != "" && !containsFold(f.name, query) {
			continue
		}
		parts := strings.Split(f.name, "/")
		d := root
		for _, p := range parts[:len(parts)-1] {
			next := d.dirs[p]
			if next == nil {
				next = newDir()
				d.dirs[p] = next
				d.order = append(d.order, "d"+p)
			}
			d = next
		}
		d.files[parts[len(parts)-1]] = i
		d.order = append(d.order, "f"+parts[len(parts)-1])
	}
	nodes := make([]treeNode, 0, len(a.diffFiles)*2)
	var walk func(d *dir, prefix string, depth int)
	walk = func(d *dir, prefix string, depth int) {
		for _, o := range d.order {
			name := o[1:]
			if o[0] == 'f' {
				i := d.files[name]
				f := a.diffFiles[i]
				nodes = append(nodes, treeNode{key: "f:" + f.name, name: name, tooltip: strings.TrimSpace(f.name + "  " + f.statText), depth: depth, file: i, status: f.status})
				continue
			}
			sub, label := d.dirs[name], name
			for len(sub.order) == 1 && sub.order[0][0] == 'd' {
				child := sub.order[0][1:]
				label += "/" + child
				sub = sub.dirs[child]
			}
			tip := prefix + label
			key := "d:" + tip
			nodes = append(nodes, treeNode{key: key, name: label, tooltip: tip, depth: depth, file: -1})
			if !a.diffClosedDirs[key] {
				walk(sub, tip+"/", depth+1)
			}
		}
	}
	walk(root, "", 0)
	return nodes
}

func (a *App) diffSidebar(pal *palette) {
	ready := func() bool { return a.diffLoaded && len(a.diffFiles) > 0 }
	when(ready, a.diffModeTabs)
	on(func() bool { return a.guideShown && ready() }, func(guide bool) {
		if guide {
			a.guideSidebar(pal)
			return
		}
		a.diffFileTree(pal, ready)
	})
}

func (a *App) diffFileTree(pal *palette, ready func() bool) {
	ui.Column().Style(s.Padding(0, 10, 6), s.Gap(8)).Children(func() {
		_, input := searchField(&a.diffFilter, "Filter files", nil)
		input.Label("Filter files").Ref(&a.diffFilterHandle)
	})
	current := live(func() int {
		if len(a.diffFiles) == 0 {
			return -1
		}
		return a.currentFile()
	})
	// The tree keeps the file at the top of the diff in view as it scrolls.
	ui.Watch(current, func(file, _ int) {
		a.diffTreeFollows = file
		for row, n := range a.diffTree() {
			if n.file == file {
				a.diffFileList.ScrollTo(row, 0)
				break
			}
		}
	})
	nodes := ui.NewMemoFunc(live(a.diffTree), sameSlice[treeNode])
	list := ui.List(nodes, func(n treeNode) string { return n.key }, func(n treeNode, _ ui.ListRow) {
		item := ui.ButtonBase().Label(n.name).Tooltip(n.tooltip)
		base := s.Of(s.Height(28), s.Padding(0, 8, 0, 6+float32(n.depth)*12), s.Gap(6), s.Radius(6), s.Align(s.Center), s.Justify(s.Start))
		if n.file < 0 {
			key := n.key
			item.Style(base, s.BorderWidth(1), s.BorderColor(s.Transparent), s.Background(s.Transparent), s.Hover(s.Background(pal.rowHover)), eased).
				OnClick(func() {
					a.diffClosedDirs[key] = !a.diffClosedDirs[key]
					a.diffChanged()
				}).
				Children(func() {
					turn := ui.AnimateTo(live(func() float32 { return either[float32](a.diffClosedDirs[key], 0, 90) }), snap)
					ui.Icon(iconChevron).Style(s.Width(11), s.Height(11), s.TextColor(pal.textMuted), s.NoShrink(true), s.Rotate(turn.Get))
					ui.Icon(iconFolder).Style(s.Width(14), s.Height(14), s.TextColor(pal.textMuted), s.NoShrink(true))
					ui.Text(n.name).Style(s.FontSize(13), s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
				})
			return
		}
		i := n.file
		isCurrent := func() bool { return current() == i }
		viewed := liveIf(func() bool { return i < len(a.diffFiles) && a.viewed(a.diffFiles[i]) })
		item.Style(base, s.Background(color(func() s.Color { return either(isCurrent(), pal.rowSelected, s.Transparent) })),
			s.When(func() bool { return !isCurrent() }, s.BorderWidth(1), s.BorderColor(s.Transparent), s.Hover(s.Background(pal.rowHover))),
			s.When(isCurrent, chosen(pal)), eased).
			OnClick(func() { a.revealFile(i) }).
			Children(func() {
				ui.Box().Style(s.Width(11), s.Height(11), s.NoShrink(true))
				ui.Icon(iconFile).Style(s.Width(14), s.Height(14), s.TextColor(pal.textMuted), s.NoShrink(true))
				ui.Text(n.name).Style(s.FontSize(13), s.TextColor(color(func() s.Color { return either(viewed(), pal.textMuted, pal.text) })),
					s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
				ui.Icon(iconCheck).Style(s.Width(12), s.Height(12), s.TextColor(pal.viewed), s.NoShrink(true)).Tooltip("Viewed").
					Hidden(func() bool { return !viewed() })
				letter, lc := statusLetter(n.status)
				ui.Text(letter).Style(s.Font(codeFont), s.FontSize(11), s.FontWeight(700), s.TextColor(lc), s.Width(12), s.TextAlign(s.Center), s.NoShrink(true)).
					Tooltip(n.status).Hidden(viewed)
			})
	}).RowLabel(func(n treeNode) string { return n.name }).Style(s.Grow(1), s.MinHeight(0), s.Padding(0, 8), s.Gap(2))
	keepPlace(list, a.diffFileList)
	ui.Row().Style(s.Height(40), s.NoShrink(true), s.Padding(0, 16, 4, 16), s.Gap(6), s.Align(s.Center), s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.divider)).Children(func() {
		when(ready, func() {
			ui.Text(live(func() string { return a.layoutDiff().viewedLabel })).Style(s.FontSize(12), s.TextColor(pal.textMuted), s.Grow(1), s.FontFeatures("tnum"))
			liveLineCounts(func() (int, int) { l := a.layoutDiff(); return l.added, l.gone }, 11.5)
		})
	})
}

func compactCount(n int) string {
	switch {
	case n < 1000:
		return strconv.Itoa(n)
	case n < 10000:
		tenths := (n + 50) / 100
		if tenths%10 == 0 {
			return strconv.Itoa(tenths/10) + "k"
		}
		return strconv.Itoa(tenths/10) + "." + strconv.Itoa(tenths%10) + "k"
	}
	return strconv.Itoa((n+500)/1000) + "k"
}
