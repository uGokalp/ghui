package main

import (
	"path"
	"strconv"
	"strings"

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
	colorAdded       = ui.Hex("#0dbe4e")
	colorDeleted     = ui.Hex("#ff2e3f")
	colorModified    = ui.Hex("#d4a72c")
	colorGeneratedFg = ui.Hex("#c56e0e")
	colorGeneratedBg = colorGeneratedFg.Alpha(0.14)
	colorWhite       = ui.Hex("#ffffff")
	summaryRowKeyAny = any(diffRowKey{})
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
	headerKeyAny      any
	diffKeyAny        any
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
	f.headerKeyAny = diffRowKey{f.name, false}
	f.diffKeyAny = diffRowKey{f.name, true}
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
	// Fresh slices: the lists' Key and Header closures keep the previous ones.
	l.heads = make([]int, len(a.diffFiles))
	l.rows = make([]diffRow, 1, 1+2*len(a.diffFiles))
	l.rows[0] = diffRow{file: -1}
	for i, f := range a.diffFiles {
		l.heads[i] = len(l.rows)
		l.rows = append(l.rows, diffRow{file: i})
		if !a.folded(f) {
			l.rows = append(l.rows, diffRow{file: i, diff: true})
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
	a.diffList.ScrollTo(heads[i], ui.Start)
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
	list    ui.ListState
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
		a.diffList, a.diffFileList = ui.ListState{}, ui.ListState{}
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

func statusLetter(status string) (string, ui.Color) {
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

func lineCounts(c *ui.Context, added, gone int, size float32) {
	pal := paletteFor(c)
	ui.Row(c).Gap(6).Shrink(0).Children(func() {
		ui.Text(c, "+"+formatCount(added)).Font(codeFont).FontSize(size).FontWeight(600).TextColor(pal.addText)
		ui.Text(c, "−"+formatCount(gone)).Font(codeFont).FontSize(size).FontWeight(600).TextColor(pal.delText)
	})
}

// ---- The diff's main area ----

func (a *App) diffView(c *ui.Context, pal *palette) {
	if a.diffLoaded && a.diffHidesSpace != (a.ws.whitespace == 1) {
		a.setDiffFiles(a.diffPatches)
	}
	if a.guideShown && a.diffLoaded && len(a.diffFiles) > 0 {
		ui.Column(c).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Background(pal.diffBg).Children(func() { a.guideView(c, pal) })
		return
	}
	ui.Column(c).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Background(pal.diffBg).Children(func() {
		if a.diffError != "" {
			ui.Column(c).Padding(12, 14, 0).Children(func() { notice(c, "Diff could not be loaded: "+a.diffError) })
		}
		switch {
		case a.diffLoaded && len(a.diffFiles) == 0:
			ui.Column(c).Grow(1).Center().Children(func() {
				ui.Text(c, "No changes in this pull request.").FontSize(14).TextColor(pal.textMuted)
			})
		case a.diffLoaded:
			a.diffCards(c, pal)
		case a.diffLoading:
			ui.Column(c).Grow(1).Center().Children(func() { ui.Spinner(c).Label("Loading changes") })
		}
	})
}

func (a *App) diffCards(c *ui.Context, pal *palette) {
	rows, _ := a.diffRows()
	ls := &a.diffList
	ls.Header = func(i int) bool { return rows[i].file >= 0 && !rows[i].diff }
	ls.Key = func(i int) any {
		r := rows[i]
		if r.file < 0 {
			return summaryRowKeyAny
		}
		f := a.diffFiles[r.file]
		if r.diff {
			return f.diffKeyAny
		}
		return f.headerKeyAny
	}
	ui.List(c.Key("diff_"+strconv.Itoa(a.activeIssue)), ls, len(rows), func(i int) {
		r := rows[i]
		if r.file < 0 {
			a.pullSummary(c, pal)
			return
		}
		f := a.diffFiles[r.file]
		if r.diff {
			a.fileDiff(c, pal, f)
			return
		}
		// The band above the header spaces the cards, and hides the lines
		// scrolling under it while it is pinned.
		ui.Column(c).FillWidth().AlignItems(ui.Stretch).Padding(12, 0, 0, 0).Background(pal.diffBg).Children(func() {
			a.fileHeader(c, pal, f, func() { ls.ScrollIntoView(i) })
		})
	}).Grow(1).MinHeight(0).Padding(0, 14, 24).ScrollbarInsets(diffHeaderHeight+12, 0, 0, 0)
}

// pullSummary is the card above the files: who wants to merge what.
func (a *App) pullSummary(c *ui.Context, pal *palette) {
	issue := a.detail.Issue
	author := authorName(issue.Author)
	ui.Row(c).Margin(12, 0, 0, 0).Padding(12, 16).Gap(12).AlignItems(ui.Center).Radius(cardRadius).
		Background(pal.fileHeader).Border(1, pal.divider).Children(func() {
		initial := "?"
		if author != "" {
			initial = strings.ToUpper(author[:1])
		}
		ui.Box(c).Size(34, 34).Radius(17).Center().Shrink(0).Background(avatarColor(author)).Children(func() {
			ui.Text(c, initial).FontSize(14).FontWeight(650).TextColor(colorWhite)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			ui.Text(c, issue.Title).FontSize(14).FontWeight(650).SingleLine().Ellipsis("…").Tooltip(issue.Title)
			meta := author + " wants to merge"
			if issue.HeadRef != "" && issue.BaseRef != "" {
				meta += " " + issue.HeadRef + " into " + issue.BaseRef
			}
			ui.Text(c, meta).FontSize(12).TextColor(pal.textMuted).SingleLine().Ellipsis("…")
		})
		files, added, gone := a.diffStats()
		ui.Text(c, plural(files, "file")).FontSize(12).TextColor(pal.textMuted).Shrink(0)
		ui.Row(c).Padding(4, 9).Radius(14).Background(pal.chip).Shrink(0).Children(func() { lineCounts(c, added, gone, 12) })
	})
}

var avatarColors = []ui.Color{ui.Hex("#b45f8f"), ui.Hex("#6d5fb4"), ui.Hex("#3f7fb8"), ui.Hex("#2f9a7a"), ui.Hex("#b8863f"), ui.Hex("#b8553f")}

func avatarColor(name string) ui.Color {
	h := 0
	for _, r := range name {
		h = h*31 + int(r)
	}
	if h < 0 {
		h = -h
	}
	return avatarColors[h%len(avatarColors)]
}

func (a *App) fileHeader(c *ui.Context, pal *palette, f *diffFile, folding func()) {
	t := c.Theme()
	folded := a.folded(f)
	viewed := a.viewed(f)
	hdr := ui.Row(c.Key("hdr")).Height(diffHeaderHeight).Padding(0, 8, 0, 8).Gap(8).AlignItems(ui.Center).
		Background(pal.fileHeader).Border(1, pal.divider)
	if folded {
		hdr.Radius(cardRadius)
	} else {
		hdr.Radius(cardRadius, cardRadius, 0, 0)
	}
	if a.diffFocus == f.name {
		hdr.BorderColor(t.Accent.Alpha(0.5))
	}
	hdr.ContextMenu(func(m *ui.Menu) {
		if m.Item("Copy Path").Chosen() {
			a.copyText(f.name)
		}
		if m.Item("Viewed").Checked(viewed).Chosen() {
			a.setViewed(f, !viewed)
			folding()
		}
		m.Separator()
		if m.Item("Collapse All").Chosen() {
			a.setAllFolded(true)
		}
		if m.Item("Expand All").Chosen() {
			a.setAllFolded(false)
		}
	})
	hdr.Children(func() {
		toggle := ui.ButtonBase(c.Key("toggle")).Height(diffHeaderHeight).Gap(8).Grow(1).Shrink(1).MinWidth(0).AlignItems(ui.Center).Justify(ui.Start).
			Label(f.name).Tooltip(f.tip).FocusRing(false)
		toggle.OnClick(func() {
			folding()
			a.setFolded(f, !folded)
		})
		toggle.Children(func() {
			chevron := ui.Box(c).Size(26, 26).Radius(13).Center().Shrink(0)
			chevron.Background(chevron.AnimateColor("bg", either(toggle.Hovered(), pal.rowHover, ui.Transparent), quick))
			chevron.Children(func() {
				ic := ui.Icon(c, iconChevron).Size(13, 13).TextColor(pal.textMuted)
				var turned float32 = 90
				if folded {
					turned = 0
				}
				ic.Rotate(ic.AnimateTo("turn", turned, snap))
			})
			color := pal.text
			if folded || viewed || f.status == "deleted" {
				color = pal.textMuted
			}
			ui.RichText(c,
				ui.Span{Text: f.dir, Color: pal.textMuted},
				ui.Span{Text: f.base, Color: color, Weight: 650},
			).Font(codeFont).FontSize(12.5).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		})
		letter, color := statusLetter(f.status)
		ui.Text(c, letter).Font(codeFont).FontSize(11).FontWeight(700).TextColor(color).Shrink(0).Tooltip(f.status)
		switch {
		case f.spaceOnly:
			pill(c, "Whitespace", pal.chip, pal.textMuted)
		case f.binary():
			pill(c, "Binary", pal.chip, pal.textMuted)
		case f.generated:
			pill(c, "Generated", colorGeneratedBg, colorGeneratedFg)
		}
		if f.added+f.gone > 0 {
			ui.Row(c).Padding(4, 9).Radius(14).Background(pal.chip).Shrink(0).
				Tooltip(f.linesTip).Children(func() { lineCounts(c, f.added, f.gone, 12) })
		}
		a.viewedButton(c, pal, f, viewed, folding)
	})
}

// viewedButton marks a file viewed, which folds it.
func (a *App) viewedButton(c *ui.Context, pal *palette, f *diffFile, viewed bool, folding func()) {
	on := viewed
	b := ui.CheckboxBase(c.Key("viewed"), &on).Gap(7).Height(28).Padding(0, 11).Radius(14).Shrink(0).AlignItems(ui.Center).
		Label("Viewed").Tooltip("Mark viewed and fold (V)")
	b.OnClick(func() {
		a.setViewed(f, on)
		folding()
	})
	border, bg := ui.RGBA(127, 127, 127, 0.25), ui.Transparent
	if viewed {
		border = pal.viewed.Alpha(0.44)
	}
	if b.Hovered() {
		bg = pal.rowHover
	}
	b.Border(1, b.AnimateColor("border", border, quick)).Background(b.AnimateColor("bg", bg, quick))
	b.Children(func() {
		box := ui.Box(c).Size(15, 15).Radius(4).Center()
		box.Background(box.AnimateColor("fill", either(viewed, pal.viewed, ui.Transparent), quick))
		if viewed {
			box.Children(func() { ui.Icon(c, iconCheck).Size(11, 11).TextColor(pal.card) })
		} else {
			box.Border(1.5, ui.RGBA(127, 127, 127, 0.45))
		}
		ui.Text(c, "Viewed").FontSize(12).FontWeight(600).TextColor(either(viewed, pal.viewed, pal.text))
	})
}

func (a *App) fileDiff(c *ui.Context, pal *palette, f *diffFile) {
	ui.Column(c).FillWidth().AlignItems(ui.Stretch).Children(func() {
		ui.Column(c).BorderWidth(0, 1, 1, 1).BorderColor(pal.divider).Radius(0, 0, cardRadius, cardRadius).Background(pal.card).Clip().Children(func() {
			if f.spaceOnly {
				ui.Text(c, "Only whitespace changed in this file.").FontSize(13).TextColor(pal.textMuted).Padding(14)
				return
			}
			if f.binary() {
				ui.Text(c, "No text changes to show for this file.").FontSize(13).TextColor(pal.textMuted).Padding(14)
				return
			}
			if f.state == nil {
				f.state = &editor.DiffState{}
				f.state.SetPatch(f.patch)
			}
			d := f.state
			d.FitContent = true
			d.Font = ui.Font{Family: codeFont, Size: 12}
			d.Layout = editor.DiffUnified
			if a.ws.diffLayout == 1 {
				d.Layout = editor.DiffSplit
			}
			d.OnGutterButton = func(r editor.DiffLineRange) { a.openLineDraft(f, r) }
			d.Annotations = a.lineAnnotations(c, f, f.width)
			d.RenderAnnotation = func(c *ui.Context, an editor.DiffAnnotation) { a.lineAnnotation(c, f, an) }
			view := editor.DiffView(c.Key("diff"), d).FillWidth()
			f.width = view.Bounds().W / float32(either(d.Layout == editor.DiffSplit, 2, 1))
		})
	})
}

// ---- The diff's sidebar: the files as a tree ----

type treeNode struct {
	key, name, tooltip string
	keyAny             any
	depth              int
	file               int // -1 for a directory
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
				full := a.diffFiles[i].name
				key := "f:" + full
				nodes = append(nodes, treeNode{key: key, keyAny: key, name: name, tooltip: full, depth: depth, file: i})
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
			nodes = append(nodes, treeNode{key: key, keyAny: key, name: label, tooltip: tip, depth: depth, file: -1})
			if !a.diffClosedDirs[key] {
				walk(sub, tip+"/", depth+1)
			}
		}
	}
	walk(root, "", 0)
	return nodes
}

func (a *App) diffSidebar(c *ui.Context, pal *palette) {
	if a.diffLoaded && len(a.diffFiles) > 0 {
		a.diffModeTabs(c)
	}
	if a.guideShown && a.diffLoaded && len(a.diffFiles) > 0 {
		a.guideSidebar(c, pal)
		return
	}
	ui.Column(c).Padding(0, 10, 6).Gap(8).Children(func() {
		_, input, _ := searchField(c.Key("diff_filter"), &a.diffFilter, "Filter files")
		input.Label("Filter files").Bind(&a.diffFilterHandle)
	})
	nodes := a.diffTree()
	current := -1
	if len(a.diffFiles) > 0 {
		current = a.currentFile()
	}
	// The tree keeps the file at the top of the diff in view as it scrolls.
	if current != a.diffTreeFollows {
		a.diffTreeFollows = current
		for row, n := range nodes {
			if n.file == current {
				a.diffFileList.ScrollIntoView(row)
				break
			}
		}
	}
	a.diffFileList.Key = func(i int) any { return nodes[i].keyAny }
	a.diffFileList.Label = func(i int) string { return nodes[i].name }
	ui.List(c.Key("diff_files"), &a.diffFileList, len(nodes), func(row int) {
		n := nodes[row]
		item := ui.ButtonBase(c.Key(n.key)).Height(28).Padding(0, 8, 0, 6+float32(n.depth)*14).Gap(6).Radius(6).
			AlignItems(ui.Center).Justify(ui.Start).Label(n.name).Tooltip(n.tooltip)
		item.Border(1, ui.Transparent)
		bg := ui.Transparent
		switch {
		case n.file >= 0 && n.file == current:
			bg = pal.rowSelected
			chosen(item, pal)
		case item.Hovered():
			bg = pal.rowHover
		}
		item.Background(item.AnimateColor("bg", bg, quick))
		if n.file < 0 {
			key := n.key
			item.OnClick(func() {
				a.diffClosedDirs[key] = !a.diffClosedDirs[key]
				a.diffChanged()
			})
			item.Children(func() {
				ic := ui.Icon(c, iconChevron).Size(11, 11).TextColor(pal.textMuted).Shrink(0)
				var turned float32 = 90
				if a.diffClosedDirs[key] {
					turned = 0
				}
				ic.Rotate(ic.AnimateTo("turn", turned, snap))
				ui.Icon(c, iconFolder).Size(14, 14).TextColor(pal.textMuted).Shrink(0)
				ui.Text(c, n.name).FontSize(13).TextColor(pal.text).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
			})
			return
		}
		i := n.file
		f := a.diffFiles[i]
		item.OnClick(func() { a.revealFile(i) })
		item.Children(func() {
			ui.Box(c).Size(11, 11).Shrink(0)
			viewed := a.viewed(f)
			muted := pal.textMuted
			ui.Icon(c, iconFile).Size(14, 14).TextColor(muted).Shrink(0)
			color := pal.text
			if viewed {
				color = pal.textMuted
			}
			ui.Text(c, n.name).FontSize(13).TextColor(color).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
			if f.statText != "" {
				ui.Text(c, f.statText).Font(codeFont).FontSize(10).
					FontWeight(600).TextColor(pal.textFaint).Shrink(0)
			}
			letter, lc := statusLetter(f.status)
			if viewed {
				ui.Icon(c, iconCheck).Size(12, 12).TextColor(pal.viewed).Shrink(0).Tooltip("Viewed")
				return
			}
			ui.Text(c, letter).Font(codeFont).FontSize(11).FontWeight(700).TextColor(lc).Width(12).TextAlign(ui.Center).Shrink(0).Tooltip(f.status)
		})
	}).Grow(1).MinHeight(0).Padding(0, 8).Gap(2)
	ui.Row(c).Height(40).Shrink(0).Padding(0, 16, 4, 16).Gap(6).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(pal.divider).Children(func() {
		if !a.diffLoaded || len(a.diffFiles) == 0 {
			return
		}
		l := a.layoutDiff()
		ui.Text(c, l.viewedLabel).FontSize(12).TextColor(pal.textMuted).Grow(1).FontFeatures("tnum")
		lineCounts(c, l.added, l.gone, 11.5)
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
