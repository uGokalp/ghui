package main

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

const (
	searchDelay = 100 * time.Millisecond
	// maxCachedDetails bounds the issues and PRs whose pages stay in memory.
	maxCachedDetails = 64
	// maxCachedMarkdown bounds the comment bodies kept prepared for display.
	maxCachedMarkdown = 1024
)

const (
	allAuthors    = "Author"
	allLabels     = "Labels"
	allAssignees  = "Assignees"
	allMilestones = "Milestones"
)

type CachedDetail struct {
	Detail         IssueDetail
	BodyLoaded     bool
	CommentsLoaded bool
}

// writeOp tracks one kind of write to GitHub: only one runs at a time, and
// its errors are kept per issue or PR.
type writeOp struct {
	loading    bool
	generation int
	number     int
	errors     map[int]string
}

func newWriteOp() writeOp { return writeOp{errors: map[int]string{}} }

func (o *writeOp) begin(number int) int {
	o.generation++
	o.loading = true
	o.number = number
	delete(o.errors, number)
	return o.generation
}

// finish reports whether the result belongs to the write in progress.
func (o *writeOp) finish(generation, number int, err error) bool {
	if !o.loading || generation != o.generation || number != o.number {
		return false
	}
	o.loading = false
	if err != nil {
		o.errors[number] = err.Error()
		return false
	}
	delete(o.errors, number)
	return true
}

func (o *writeOp) reset() {
	o.generation++
	o.loading = false
	clear(o.errors)
}

type App struct {
	win *mygo.Window
	ws  *Workspace
	// id keys the tab's elements; begun says its first reads have started.
	id     int
	begun  bool
	closed bool
	// keyRow is the number of the list's row the keyboard is on, shown
	// once a key moves it.
	keyRow          int
	keyRowShown     bool
	focusCommentBox bool
	commentHandle   ui.Handle
	// postFn replaces post in tests, which run without a window.
	postFn func(func())
	// bg tracks background work, so tests can wait for it.
	bg sync.WaitGroup

	repo  Repository
	kind  ItemKind
	state string
	sort  string

	search       string
	searchInput  string
	searchGen    int
	author       string
	label        string
	assignee     string
	milestone    string
	searchHandle ui.Handle

	issues       []Issue
	supplemental []Issue
	selected     map[int]bool
	openCount    int
	closedCount  int
	loadedState  string
	loading      bool
	listReceived bool
	listCached   bool
	listCache    map[string]IssuePage
	listCancel   context.CancelFunc
	generation   int
	hasNext      bool
	cursor       string
	err          string
	storageError string
	updated      string
	compact      bool
	lists        map[string]*ui.ListState
	density      int
	stateTab     int

	activeIssue           int
	detail                IssueDetail
	detailLoading         bool
	detailLoaded          bool
	detailBodyLoading     bool
	detailCommentsLoading bool
	detailCommentsLoaded  bool
	detailCache           map[int]CachedDetail
	detailCacheOrder      []int
	detailCancel          context.CancelFunc
	detailError           string
	detailGeneration      int
	detailList            ui.ListState
	jumpToComments        bool

	diffVisible       bool
	diffLoading       bool
	diffLoaded        bool
	diffFiles         []*diffFile
	diffList          ui.ListState
	diffLayout        int
	diffFilter        string
	diffFocus         string
	diffViewed        map[string]bool
	diffFileList      ui.ListState
	diffFor           int
	checksExpanded    bool
	diffTreeFollows   int
	pal               paletteState
	toast             string
	recentRepos       []Repository
	accountRepos      []Repository
	accountReposAsked bool
	accountReposError string
	services          ui.Services
	diffClosedDirs    map[string]bool
	diffFilterHandle  ui.Handle
	openCounts        map[ItemKind]int
	diffCollapsed     map[string]bool
	diffVersion       int
	diffCache         diffLayout
	diffError         string
	diffGeneration    int
	diffCancel        context.CancelFunc
	pendingURLDiff    bool

	referenceGeneration int
	referenceLoading    bool
	referenceNumber     int
	referenceError      string
	referenceCancel     context.CancelFunc

	closeOp   writeOp
	closePROp writeOp
	mergeOp   writeOp
	readyOp   writeOp
	commentOp writeOp
	// commentKind and commentBody describe the comment being posted.
	commentKind ItemKind
	commentBody string

	mergeInfos       map[int]MergeInfo
	mergeInfoPending map[int]bool
	mergeInfoFailed  map[int]bool
	// mergeInfoGeneration drops lookups begun before a repository switch.
	mergeInfoGeneration int
	mergeInfoCtx        context.Context
	mergeInfoCancel     context.CancelFunc

	stopCILoading    bool
	stopCIGeneration int
	stopCIMessage    string
	ciInProgress     int
	ciQueued         int
	ciCountsKnown    bool
	// ciPolls numbers the CI count reads, so a slower, older one cannot land last.
	ciPolls       atomic.Int64
	ciPollApplied int64

	commentDrafts    map[int]string
	repositoryDrafts map[string]map[int]string

	chatgptReviews       map[string]ChatgptReview
	chatgptReviewPending map[string]bool
	chatgptReviewError   string
	lastReviewPR         string

	openPRVisible bool
	openPRText    string
	openPRError   string

	md            *markdown.Options
	markdownCache map[string]string
	visibleCache  visibleIssuesCache
	optionsCache  filterOptionsCache
}

type visibleIssuesKey struct {
	issues                                     *Issue
	count                                      int
	search, author, label, assignee, milestone string
}

type visibleIssuesCache struct {
	key    visibleIssuesKey
	issues []Issue
	valid  bool
}

type filterOptionsCache struct {
	issues  *Issue
	count   int
	options map[string][]string
}

// sliceID identifies a slice's contents for a cache: the app replaces
// a.issues rather than changing it in place.
func sliceID[T any](s []T) *T {
	if len(s) == 0 {
		return nil
	}
	return &s[0]
}

func newApp(repo Repository, kind ItemKind) *App {
	a := &App{
		repo: repo, kind: kind, state: "OPEN", sort: "Newest",
		author: allAuthors, label: allLabels, assignee: allAssignees, milestone: allMilestones,
		selected: map[int]bool{}, listCache: map[string]IssuePage{}, lists: map[string]*ui.ListState{},
		detailCache: map[int]CachedDetail{},
		diffViewed:  map[string]bool{}, diffClosedDirs: map[string]bool{}, diffCollapsed: map[string]bool{}, openCounts: map[ItemKind]int{},
		closeOp: newWriteOp(), closePROp: newWriteOp(), mergeOp: newWriteOp(), readyOp: newWriteOp(), commentOp: newWriteOp(),
		mergeInfos: map[int]MergeInfo{}, mergeInfoPending: map[int]bool{}, mergeInfoFailed: map[int]bool{},
		commentDrafts: map[int]string{}, repositoryDrafts: map[string]map[int]string{},
		chatgptReviews: map[string]ChatgptReview{}, chatgptReviewPending: map[string]bool{},
		markdownCache: map[string]string{},
	}
	return a
}

// post runs fn on the main thread with the app's state, then redraws.
func (a *App) post(fn func()) {
	if a.postFn != nil {
		a.postFn(fn)
		return
	}
	if a.win != nil {
		a.win.Update(fn)
		return
	}
	mygo.RunOnMain(fn)
}

func (a *App) spawn(fn func()) { a.bg.Go(fn) }

func (a *App) listKey() string { return a.kind.key() + "_" + a.state }

func (a *App) listState() *ui.ListState {
	key := a.repo.lower() + "_" + a.listKey()
	s := a.lists[key]
	if s == nil {
		s = &ui.ListState{}
		a.lists[key] = s
	}
	return s
}

// cacheDetail keeps a page for reopening, dropping the least recently
// loaded one beyond maxCachedDetails.
func (a *App) cacheDetail(number int, detail CachedDetail) {
	a.detailCacheOrder = slices.DeleteFunc(a.detailCacheOrder, func(n int) bool { return n == number })
	a.detailCacheOrder = append(a.detailCacheOrder, number)
	if len(a.detailCacheOrder) > maxCachedDetails {
		delete(a.detailCache, a.detailCacheOrder[0])
		a.detailCacheOrder = slices.Delete(a.detailCacheOrder, 0, 1)
	}
	a.detailCache[number] = detail
}

func (a *App) clearDetailCache() {
	clear(a.detailCache)
	a.detailCacheOrder = a.detailCacheOrder[:0]
}

func newCancel() (context.Context, context.CancelFunc) {
	return context.WithCancel(context.Background())
}

func stop(cancel context.CancelFunc) {
	if cancel != nil {
		cancel()
	}
}

// ---- List ----

func (a *App) startFetch(appendPage bool) {
	if a.closed || appendPage && (a.loading || !a.hasNext) {
		return
	}
	r := a.beginFetch(appendPage)
	a.spawn(func() { fetchList(r, func(result FetchResult) { a.post(func() { a.applyResult(result) }) }) })
}

func (a *App) beginFetch(appendPage bool) FetchRequest {
	stop(a.listCancel)
	ctx, cancel := newCancel()
	a.listCancel = cancel
	a.generation++
	a.loading = true
	a.listReceived = false
	a.listCached = !appendPage && len(a.issues) > 0
	a.err = ""
	a.storageError = ""
	var refreshThrough Issue
	if !appendPage {
		supplemental := numbersOf(a.supplemental)
		for _, issue := range a.issues {
			if supplemental[issue.Number] {
				continue
			}
			if refreshThrough.Number == 0 || compareOldest(issue, refreshThrough) < 0 {
				refreshThrough = issue
			}
		}
	}
	r := FetchRequest{Kind: a.kind, Generation: a.generation, Repo: a.repo, State: a.state, Sort: a.sort,
		Append: appendPage, UseCache: !appendPage && len(a.issues) == 0, RefreshThrough: refreshThrough, ctx: ctx}
	if appendPage {
		r.Cursor = a.cursor
	}
	return r
}

func (a *App) applyResult(result FetchResult) {
	// A tab change can supersede a request still in flight; sorting stays local.
	if result.Request.Generation != a.generation || result.Request.Kind != a.kind {
		return
	}
	a.loading = !result.Done && result.Err == ""
	if result.StorageError != "" {
		a.storageError = result.StorageError
	}
	if result.Err != "" {
		a.err = result.Err
		return
	}
	if result.Request.Append {
		loaded := numbersOf(result.Page.Issues)
		supplemental := numbersOf(a.supplemental)
		a.supplemental = filterIssues(a.issues, func(i Issue) bool {
			return supplemental[i.Number] && !loaded[i.Number] && i.listState() == a.state
		})
	} else if !result.Cached {
		a.supplemental = result.Page.Supplemental
	}
	switch {
	case result.Stored:
		a.issues = mergeIssues(result.Page.Issues, a.supplemental)
		if !a.listReceived && !result.Request.Append {
			clear(a.selected)
		}
	case result.Request.Append:
		a.issues = mergeIssues(a.issues, result.Page.Issues)
	default:
		if !result.Done && !result.Cached {
			a.issues = mergeIssues(result.Page.Issues, a.issues)
		} else {
			a.issues = result.Page.Issues
		}
		if !a.listReceived && !result.Cached {
			clear(a.selected)
		}
	}
	a.issues = sortIssues(a.issues, a.sort)
	a.loadedState = result.Request.State
	a.openCount = result.Page.OpenCount
	a.closedCount = result.Page.ClosedCount
	a.openCounts[a.kind] = a.openCount
	a.hasNext = result.Page.HasNext
	a.cursor = result.Page.Cursor
	if result.Cached {
		a.listCached = true
	} else {
		a.listReceived = true
		a.updated = time.Now().Format("15:04")
		if result.Done {
			a.listCached = false
		}
	}
	if result.Done && !result.Cached {
		page := result.Page
		page.Issues, page.Supplemental = a.issues, a.supplemental
		a.listCache[a.listKey()] = page
	}
	a.startMergeInfoFetches()
}

func (a *App) changeState(state string) {
	if state != a.state && a.loadedState == a.state {
		a.listCache[a.listKey()] = a.currentPage()
	}
	a.state = state
	a.stateTab = 0
	if state == "CLOSED" {
		a.stateTab = 1
	}
	a.issues, a.supplemental = nil, nil
	clear(a.selected)
	a.hasNext, a.cursor, a.loadedState, a.err = false, "", "", ""
	a.clearFilters()
	a.restoreList()
}

func (a *App) changeKind(kind ItemKind) {
	if kind == a.kind {
		return
	}
	if a.loadedState != "" {
		a.listCache[a.listKey()] = a.currentPage()
	}
	stop(a.listCancel)
	a.generation++
	a.closeIssue()
	a.kind = kind
	if a.ws != nil && a.ws.current() == a {
		a.ws.save()
	}
	a.loadedState = ""
	a.loading = false
	a.openCount, a.closedCount = 0, 0
	a.storageError, a.updated = "", ""
	a.changeState("OPEN")
}

func (a *App) currentPage() IssuePage {
	return IssuePage{Issues: a.issues, Supplemental: a.supplemental, OpenCount: a.openCount,
		ClosedCount: a.closedCount, HasNext: a.hasNext, Cursor: a.cursor}
}

func (a *App) changeSort(sort string) {
	if !slices.Contains(sortOptions, sort) {
		return
	}
	a.sort = sort
	a.issues = sortIssues(a.issues, sort)
}

func (a *App) restoreList() {
	page, ok := a.listCache[a.listKey()]
	if !ok {
		return
	}
	inState := func(i Issue) bool { return i.listState() == a.state }
	a.issues = sortIssues(filterIssues(page.Issues, inState), a.sort)
	a.supplemental = filterIssues(page.Supplemental, inState)
	a.openCount, a.closedCount = page.OpenCount, page.ClosedCount
	a.hasNext, a.cursor = page.HasNext, page.Cursor
	a.loadedState = a.state
}

func (a *App) clearFilters() {
	a.searchGen++
	a.search, a.searchInput = "", ""
	a.author, a.label, a.assignee, a.milestone = allAuthors, allLabels, allAssignees, allMilestones
}

func (a *App) filtered() bool {
	return a.searchInput != "" || a.search != "" || a.author != allAuthors || a.label != allLabels || a.assignee != allAssignees || a.milestone != allMilestones
}

// searchChanged filters after a pause in typing, so each key stays cheap.
func (a *App) searchChanged() {
	a.searchGen++
	generation, text := a.searchGen, a.searchInput
	time.AfterFunc(searchDelay, func() {
		a.post(func() {
			if generation == a.searchGen {
				a.search = text
				a.listState().ScrollTo(0, ui.Start)
			}
		})
	})
}

// visibleIssues are the loaded items the filters keep, remembered until the
// items or the filters change, as the list asks on every frame it draws.
func (a *App) visibleIssues() []Issue {
	key := visibleIssuesKey{sliceID(a.issues), len(a.issues), a.search, a.author, a.label, a.assignee, a.milestone}
	if a.visibleCache.valid && a.visibleCache.key == key {
		return a.visibleCache.issues
	}
	a.visibleCache = visibleIssuesCache{key: key, issues: a.filterVisible(), valid: true}
	return a.visibleCache.issues
}

func (a *App) filterVisible() []Issue {
	query := strings.ToLower(strings.TrimSpace(a.search))
	number := strings.TrimPrefix(query, "#")
	return filterIssues(a.issues, func(i Issue) bool {
		return (query == "" || strings.Contains(strings.ToLower(i.Title), query) || strconv.Itoa(i.Number) == number ||
			strings.Contains(strings.ToLower(i.Author), query)) &&
			(a.author == allAuthors || i.Author == a.author) &&
			(a.label == allLabels || slices.ContainsFunc(i.Labels, func(l Label) bool { return l.Name == a.label })) &&
			(a.assignee == allAssignees || slices.Contains(i.Assignees, a.assignee)) &&
			(a.milestone == allMilestones || i.Milestone == a.milestone)
	})
}

func (a *App) filterOptions(kind string) []string {
	cache := &a.optionsCache
	if cache.issues != sliceID(a.issues) || cache.count != len(a.issues) || cache.options == nil {
		*cache = filterOptionsCache{issues: sliceID(a.issues), count: len(a.issues), options: map[string][]string{}}
	}
	if options, ok := cache.options[kind]; ok {
		return options
	}
	options := a.collectFilterOptions(kind)
	cache.options[kind] = options
	return options
}

func (a *App) collectFilterOptions(kind string) []string {
	unique := map[string]bool{}
	for _, i := range a.issues {
		switch kind {
		case allAuthors:
			unique[i.Author] = true
		case allLabels:
			for _, l := range i.Labels {
				unique[l.Name] = true
			}
		case allAssignees:
			for _, u := range i.Assignees {
				unique[u] = true
			}
		case allMilestones:
			unique[i.Milestone] = true
		}
	}
	delete(unique, "")
	options := make([]string, 0, len(unique)+1)
	for k := range unique {
		options = append(options, k)
	}
	slices.Sort(options)
	return append([]string{kind}, options...)
}

func (a *App) allVisibleSelected(issues []Issue) bool {
	if len(issues) == 0 {
		return false
	}
	for _, i := range issues {
		if !a.selected[i.Number] {
			return false
		}
	}
	return true
}

func (a *App) toggleAll() {
	issues := a.visibleIssues()
	all := a.allVisibleSelected(issues)
	for _, i := range issues {
		if all {
			delete(a.selected, i.Number)
		} else {
			a.selected[i.Number] = true
		}
	}
}

func (a *App) refresh() {
	switch {
	case a.diffVisible:
		a.startDiffFetch()
	case a.activeIssue > 0:
		if !a.detailLoading {
			a.startDetailFetch(false)
		}
	case !a.loading:
		a.startFetch(false)
	}
}

// ---- Detail ----

func (a *App) openIssue(number int) {
	if number <= 0 {
		return
	}
	a.pendingURLDiff = false
	a.keyRow = number
	if number != a.diffFor {
		a.dropDiff()
	}
	a.closeDiff()
	a.cancelReference()
	stop(a.detailCancel)
	a.activeIssue = number
	a.checksExpanded = false
	a.detailLoaded, a.detailCommentsLoaded = false, false
	a.detailError = ""
	a.detail = IssueDetail{Issue: Issue{Kind: a.kind, Number: number}}
	for _, i := range a.issues {
		if i.Number == number {
			a.detail = IssueDetail{Issue: i}
			break
		}
	}
	if cached, ok := a.detailCache[number]; ok && cached.Detail.Issue.Kind == a.kind {
		a.detail = cached.Detail
		a.detailLoaded = cached.BodyLoaded
		a.detailCommentsLoaded = cached.CommentsLoaded
	}
	a.detailList = ui.ListState{}
	a.startDetailFetch(false)
}

func (a *App) closeIssue() {
	a.pendingURLDiff = false
	a.closeDiff()
	a.cancelReference()
	stop(a.detailCancel)
	a.activeIssue = 0
	a.detailGeneration++
	a.detailLoading, a.detailBodyLoading, a.detailCommentsLoading = false, false, false
}

func (a *App) startDetailFetch(appendPage bool) {
	if a.closed || a.activeIssue == 0 || a.merging() || a.closeOp.loading && a.closeOp.number == a.activeIssue || a.closingPR() {
		return
	}
	if appendPage && (a.detailLoading || !a.detail.HasNext) {
		return
	}
	r := a.beginDetailFetch(appendPage)
	a.spawn(func() { fetchDetail(r, func(result DetailResult) { a.post(func() { a.applyDetailResult(result) }) }) })
}

func (a *App) beginDetailFetch(appendPage bool) DetailRequest {
	a.cancelReference()
	stop(a.detailCancel)
	ctx, cancel := newCancel()
	a.detailCancel = cancel
	a.detailGeneration++
	a.detailLoading = true
	a.detailBodyLoading = !appendPage
	a.detailCommentsLoading = true
	a.detailError = ""
	r := DetailRequest{Kind: a.kind, Generation: a.detailGeneration, Repo: a.repo, Number: a.activeIssue, Append: appendPage, ctx: ctx}
	if appendPage {
		r.Cursor = a.detail.Cursor
	}
	return r
}

func (a *App) applyDetailResult(result DetailResult) {
	if result.Request.Generation != a.detailGeneration || result.Request.Number != a.activeIssue || result.Request.Kind != a.kind {
		return
	}
	if result.Part == PartBody && !result.Cached {
		a.detailBodyLoading = false
	}
	if result.Part == PartComments {
		a.detailCommentsLoading = !result.Done && result.Err == ""
	}
	a.detailLoading = a.detailBodyLoading || a.detailCommentsLoading
	if result.StorageError != "" {
		a.storageError = result.StorageError
	}
	if result.Err != "" {
		if a.detailError == "" {
			a.detailError = result.Err
		} else {
			a.detailError += "\n" + result.Err
		}
		return
	}
	if result.Part == PartBody {
		a.detail.Issue = result.Detail.Issue
		a.detailLoaded = true
	} else {
		// Comments added from here stay last until a later read returns the whole discussion.
		complete := result.Done && !result.Detail.HasNext
		var posted, loaded []Comment
		for _, c := range a.detail.Comments {
			if c.Posted == 0 {
				loaded = append(loaded, c)
			} else if !complete || result.Request.Generation <= c.Posted {
				posted = append(posted, c)
			}
		}
		var fetched []Comment
		switch {
		case result.Request.Append:
			fetched = mergeComments(loaded, result.Detail.Comments)
		case !result.Done:
			// Keep cached replies visible until their replacements have arrived.
			fetched = mergeComments(result.Detail.Comments, loaded)
		default:
			fetched = result.Detail.Comments
		}
		if a.kind == KindPRs {
			fetched = sortDiscussion(fetched)
		}
		comments := mergeComments(fetched, posted)
		a.detail.Issue.Comments = max(result.Detail.Issue.Comments, len(comments))
		a.detail.Comments = comments
		a.detail.HasNext = result.Detail.HasNext
		a.detail.Cursor = result.Detail.Cursor
		a.detailCommentsLoaded = true
	}
	a.cacheDetail(a.activeIssue, CachedDetail{Detail: a.detail, BodyLoaded: a.detailLoaded, CommentsLoaded: a.detailCommentsLoaded})
	for i, issue := range a.issues {
		if issue.Number == a.activeIssue && a.detailLoaded {
			a.issues[i] = a.detail.Issue
			break
		}
	}
	a.issues = sortIssues(filterIssues(a.issues, func(i Issue) bool { return i.listState() == a.state }), a.sort)
	if a.pendingURLDiff && a.detailLoaded && !a.detailLoading {
		a.pendingURLDiff = false
		a.startDiffFetch()
	}
}

// ---- References and URLs ----

func (a *App) cancelReference() {
	stop(a.referenceCancel)
	a.referenceGeneration++
	a.referenceLoading = false
	a.referenceError = ""
}

func (a *App) knownReferenceKind(number int) (ItemKind, bool) {
	if cached, ok := a.detailCache[number]; ok {
		return cached.Detail.Issue.Kind, true
	}
	for _, i := range a.issues {
		if i.Number == number {
			return i.Kind, true
		}
	}
	for _, page := range a.listCache {
		for _, i := range page.Issues {
			if i.Number == number {
				return i.Kind, true
			}
		}
	}
	return 0, false
}

func (a *App) lookUpReference(number int) {
	a.cancelReference()
	ctx, cancel := newCancel()
	a.referenceCancel = cancel
	a.referenceLoading = true
	a.referenceNumber = number
	generation, detailGeneration, repo := a.referenceGeneration, a.detailGeneration, a.repo
	a.spawn(func() {
		kind, err := resolveReference(ctx, repo, number)
		if cancelled(ctx) {
			return
		}
		a.post(func() {
			if !a.referenceLoading || generation != a.referenceGeneration || detailGeneration != a.detailGeneration {
				return
			}
			a.referenceLoading = false
			if err != nil {
				a.referenceError = "Could not open #" + strconv.Itoa(number) + ": " + err.Error()
				return
			}
			a.openReference(number, kind)
		})
	})
}

func (a *App) openReference(number int, kind ItemKind) {
	if kind != a.kind {
		a.changeKind(kind)
		a.startFetch(false)
	}
	a.openIssue(number)
}

func (a *App) handleLink(target string) {
	a.cancelReference()
	if ref, ok := localDiscussionReference(target, a.repo); ok {
		if !ref.NeedsLookup {
			a.openReference(ref.Number, ref.Kind)
		} else if kind, ok := a.knownReferenceKind(ref.Number); ok {
			a.openReference(ref.Number, kind)
		} else {
			a.lookUpReference(ref.Number)
		}
		return
	}
	if dest, err := parseGithubDestination(target); err == nil {
		if a.ws != nil {
			a.ws.show(dest.Repo, dest.Kind).openDestination(dest)
			return
		}
		a.openDestination(dest)
		return
	}
	if err := openBrowser(target); err != nil {
		a.referenceError = err.Error()
	}
}

func openBrowser(target string) error {
	if !ui.SafeToOpen(target) {
		return nil
	}
	return mygo.Shell.OpenExternal(target)
}

func (a *App) handleOpenURL(target string) {
	if a.ws != nil {
		a.ws.openURL(target)
		return
	}
	dest, err := parseGithubDestination(target)
	if err != nil {
		openBrowser(target)
		return
	}
	a.openDestination(dest)
}

func (a *App) changeRepository(repo Repository) bool {
	if repo.lower() == a.repo.lower() {
		return false
	}
	a.repositoryDrafts[a.repo.lower()] = a.commentDrafts
	a.closeIssue()
	a.dropDiff()
	stop(a.listCancel)
	a.generation++
	a.repo = repo
	a.loadedState = ""
	clear(a.listCache)
	a.clearDetailCache()
	clear(a.markdownCache)
	a.issues = nil
	clear(a.selected)
	a.commentDrafts = a.repositoryDrafts[repo.lower()]
	if a.commentDrafts == nil {
		a.commentDrafts = map[int]string{}
	}
	for _, op := range []*writeOp{&a.commentOp, &a.closeOp, &a.closePROp, &a.mergeOp, &a.readyOp} {
		op.reset()
	}
	a.resetMergeInfos()
	a.loading, a.listCached, a.listReceived = false, false, false
	a.openCount, a.closedCount = 0, 0
	a.updated, a.storageError = "", ""
	a.ciCountsKnown = false
	a.changeState("OPEN")
	if a.win != nil && (a.ws == nil || a.ws.current() == a) {
		a.win.SetTitle("GitHub · " + repo.String())
	}
	clear(a.openCounts)
	a.spawn(func() { a.pollCICountsOnce(repo) })
	a.spawn(func() { a.loadOpenCounts(repo) })
	return true
}

func (a *App) openDestination(dest GithubDestination) {
	changed := a.changeRepository(dest.Repo)
	if changed {
		a.rememberRepository(dest.Repo)
		if a.ws != nil {
			a.ws.save()
		}
	}
	oldKind := a.kind
	a.changeKind(dest.Kind)
	a.closeIssue()
	if changed || oldKind != a.kind {
		a.startFetch(false)
	}
	if dest.Number > 0 {
		if !dest.NeedsLookup {
			a.openReference(dest.Number, dest.Kind)
		} else if kind, ok := a.knownReferenceKind(dest.Number); ok {
			a.openReference(dest.Number, kind)
		} else {
			a.lookUpReference(dest.Number)
		}
	} else {
		a.listState().ScrollTo(0, ui.Start)
	}
	a.pendingURLDiff = dest.Diff
	if a.pendingURLDiff && a.activeIssue > 0 && a.detailLoaded && !a.detailLoading {
		a.pendingURLDiff = false
		a.startDiffFetch()
	}
}

// ---- Writes ----

func (a *App) canCloseIssue() bool {
	i := a.detail.Issue
	return a.kind == KindIssues && a.activeIssue > 0 && i.Number == a.activeIssue && i.Kind == KindIssues && i.State == "OPEN" &&
		a.detailLoaded && !a.detailBodyLoading && !a.closeOp.loading
}

func (a *App) closingIssue() bool {
	return a.kind == KindIssues && a.closeOp.loading && a.closeOp.number == a.activeIssue
}

func (a *App) canClosePR() bool {
	i := a.detail.Issue
	return a.kind == KindPRs && a.activeIssue > 0 && i.Number == a.activeIssue && i.Kind == KindPRs && i.State == "OPEN" &&
		a.detailLoaded && !a.detailBodyLoading && !a.closePROp.loading && !a.mergeOp.loading && !a.readyOp.loading
}

func (a *App) closingPR() bool {
	return a.kind == KindPRs && a.closePROp.loading && a.closePROp.number == a.activeIssue
}

func (a *App) canSquashMerge() bool {
	i := a.detail.Issue
	return a.kind == KindPRs && a.activeIssue > 0 && i.Number == a.activeIssue && i.Kind == KindPRs && i.State == "OPEN" &&
		!i.IsDraft && !i.hasMergeConflicts() && a.detailLoaded && !a.detailBodyLoading && i.HeadOID != "" &&
		!a.mergeOp.loading && !a.readyOp.loading && !a.closePROp.loading
}

func (a *App) merging() bool {
	return a.kind == KindPRs && a.mergeOp.loading && a.mergeOp.number == a.activeIssue
}

func (a *App) canMarkReady() bool {
	i := a.detail.Issue
	return a.kind == KindPRs && a.activeIssue > 0 && i.Number == a.activeIssue && i.Kind == KindPRs && i.State == "OPEN" && i.IsDraft &&
		a.detailLoaded && !a.detailBodyLoading && !a.readyOp.loading && !a.mergeOp.loading && !a.closePROp.loading
}

func (a *App) markingReady() bool {
	return a.kind == KindPRs && a.readyOp.loading && a.readyOp.number == a.activeIssue
}

// startClose closes the open issue or PR on GitHub.
func (a *App) startClose() {
	op, can := &a.closeOp, a.canCloseIssue()
	if a.kind == KindPRs {
		op, can = &a.closePROp, a.canClosePR()
	}
	if !can {
		return
	}
	issue, repo := a.detail.Issue, a.repo
	generation := op.begin(issue.Number)
	a.spawn(func() {
		closed, storageError, err := closeItem(repo, issue)
		a.post(func() {
			if repo != a.repo || !op.finish(generation, issue.Number, err) {
				return
			}
			a.applyClosed(closed, storageError)
		})
	})
}

func issueWithClosure(issue, closed Issue) Issue {
	// Keep replies and metadata that may have changed while the write was running.
	issue.State, issue.StateReason, issue.UpdatedAt = closed.State, closed.StateReason, closed.UpdatedAt
	issue.MergedAt = closed.MergedAt
	return issue
}

func closedIssuePage(page IssuePage, issue Issue, state, sort string) IssuePage {
	issues := filterIssues(page.Issues, func(i Issue) bool { return i.Number != issue.Number })
	if state == "CLOSED" {
		issues = append(issues, issue)
	}
	page.Issues = sortIssues(issues, sort)
	page.OpenCount = max(0, page.OpenCount-1)
	page.ClosedCount++
	return page
}

// applyClosed moves a closed or merged item to the Closed lists and stops
// reads begun before the write, so they cannot restore OPEN.
func (a *App) applyClosed(result Issue, storageError string) {
	if storageError != "" {
		a.storageError = storageError
	}
	number, kind := result.Number, result.Kind
	issue := result
	if cached, ok := a.detailCache[number]; ok && cached.Detail.Issue.Kind == kind {
		issue = issueWithClosure(cached.Detail.Issue, result)
		cached.Detail.Issue = issue
		a.detailCache[number] = cached
	}
	for _, state := range []string{"OPEN", "CLOSED"} {
		key := kind.key() + "_" + state
		if page, ok := a.listCache[key]; ok {
			a.listCache[key] = closedIssuePage(page, issue, state, a.sort)
		}
	}
	if a.kind != kind {
		return
	}
	stop(a.listCancel)
	a.generation++
	a.loading = false
	page := closedIssuePage(IssuePage{Issues: a.issues, OpenCount: a.openCount, ClosedCount: a.closedCount}, issue, a.state, a.sort)
	a.issues, a.openCount, a.closedCount = page.Issues, page.OpenCount, page.ClosedCount
	delete(a.selected, number)
	if a.activeIssue == number {
		stop(a.detailCancel)
		a.detailGeneration++
		a.detailLoading, a.detailBodyLoading, a.detailCommentsLoading = false, false, false
		a.detail.Issue = issueWithClosure(a.detail.Issue, result)
	}
	a.startFetch(false)
	if a.activeIssue == number {
		a.startDetailFetch(false)
	}
}

func (a *App) startSquashMerge(issue Issue) {
	repo := a.repo
	generation := a.mergeOp.begin(issue.Number)
	a.spawn(func() {
		merged, storageError, err := squashMerge(repo, issue)
		a.post(func() {
			if repo != a.repo {
				return
			}
			if !a.mergeOp.finish(generation, issue.Number, err) {
				if err != nil {
					// The head may have moved; look the PR up again before offering a retry.
					delete(a.mergeInfos, issue.Number)
					delete(a.mergeInfoFailed, issue.Number)
				}
				return
			}
			a.applyClosed(merged, storageError)
		})
	})
}

func (a *App) squashMergeCurrent() {
	if a.canSquashMerge() {
		a.startSquashMerge(a.detail.Issue)
	}
}

func (a *App) listMergeReady(issue Issue) bool {
	info, ok := a.mergeInfos[issue.Number]
	return ok && issue.wantsListMerge() && info.MergeableNow
}

func (a *App) squashMergeFromList(number int) {
	if a.kind != KindPRs || a.mergeOp.loading || a.readyOp.loading || a.closePROp.loading {
		return
	}
	for _, issue := range a.issues {
		if issue.Number != number {
			continue
		}
		info, ok := a.mergeInfos[number]
		if !ok || !a.listMergeReady(issue) {
			return
		}
		issue.HeadOID, issue.Mergeable = info.HeadOID, info.Mergeable
		a.startSquashMerge(issue)
		return
	}
}

// startMergeInfoFetches looks up a few PRs at a time, so merge buttons
// appear in the list as each result arrives.
func (a *App) startMergeInfoFetches() {
	if a.closed || a.kind != KindPRs || a.activeIssue > 0 {
		return
	}
	for _, issue := range a.issues {
		if len(a.mergeInfoPending) >= maxMergeInfoFetches {
			return
		}
		number := issue.Number
		if !issue.wantsListMerge() || a.mergeInfoPending[number] || a.mergeInfoFailed[number] {
			continue
		}
		if _, ok := a.mergeInfos[number]; ok {
			continue
		}
		a.mergeInfoPending[number] = true
		repo, generation := a.repo, a.mergeInfoGeneration
		ctx, _ := a.mergeInfoContext()
		a.spawn(func() {
			info, err := fetchMergeInfo(ctx, repo, number)
			a.post(func() {
				if generation != a.mergeInfoGeneration {
					return
				}
				delete(a.mergeInfoPending, number)
				if err != nil {
					a.mergeInfoFailed[number] = true
				} else {
					a.mergeInfos[number] = info
				}
				a.startMergeInfoFetches()
			})
		})
	}
}

func (a *App) mergeInfoContext() (context.Context, context.CancelFunc) {
	if a.mergeInfoCtx == nil {
		a.mergeInfoCtx, a.mergeInfoCancel = newCancel()
	}
	return a.mergeInfoCtx, a.mergeInfoCancel
}

// resetMergeInfos forgets the merge states and stops their lookups.
func (a *App) resetMergeInfos() {
	stop(a.mergeInfoCancel)
	a.mergeInfoCtx, a.mergeInfoCancel = nil, nil
	a.mergeInfoGeneration++
	clear(a.mergeInfos)
	clear(a.mergeInfoPending)
	clear(a.mergeInfoFailed)
}

func (a *App) startMarkReady() {
	if !a.canMarkReady() {
		return
	}
	issue, repo := a.detail.Issue, a.repo
	generation := a.readyOp.begin(issue.Number)
	a.spawn(func() {
		ready, storageError, err := markReady(repo, issue)
		a.post(func() {
			if repo != a.repo || !a.readyOp.finish(generation, issue.Number, err) {
				return
			}
			a.applyReady(ready, storageError)
		})
	})
}

func issueMarkedReady(issue, ready Issue) Issue {
	// Preserve metadata and replies that changed while the request was running.
	issue.IsDraft = false
	if ready.UpdatedAt > issue.UpdatedAt {
		issue.UpdatedAt = ready.UpdatedAt
	}
	return issue
}

func readyPage(issues []Issue, ready Issue, sort string) []Issue {
	issues = slices.Clone(issues)
	for i, issue := range issues {
		if issue.Number == ready.Number {
			issues[i] = issueMarkedReady(issue, ready)
		}
	}
	return sortIssues(issues, sort)
}

func (a *App) applyReady(ready Issue, storageError string) {
	if storageError != "" {
		a.storageError = storageError
	}
	for _, state := range []string{"OPEN", "CLOSED"} {
		key := "prs_" + state
		if page, ok := a.listCache[key]; ok {
			page.Issues = readyPage(page.Issues, ready, a.sort)
			a.listCache[key] = page
		}
	}
	if cached, ok := a.detailCache[ready.Number]; ok && cached.Detail.Issue.Kind == KindPRs {
		cached.Detail.Issue = issueMarkedReady(cached.Detail.Issue, ready)
		a.detailCache[ready.Number] = cached
	}
	if a.kind != KindPRs {
		return
	}
	// Reads started before this write must not restore the draft status.
	stop(a.listCancel)
	a.generation++
	a.loading = false
	a.issues = readyPage(a.issues, ready, a.sort)
	if a.activeIssue == ready.Number {
		stop(a.detailCancel)
		a.detailGeneration++
		a.detailLoading, a.detailBodyLoading, a.detailCommentsLoading = false, false, false
		a.detail.Issue = issueMarkedReady(a.detail.Issue, ready)
	}
	a.startFetch(false)
	if a.activeIssue == ready.Number {
		a.startDetailFetch(false)
	}
}

func (a *App) commentDraft() string { return a.commentDrafts[a.activeIssue] }

func (a *App) postingComment() bool {
	return a.commentOp.loading && a.commentKind == a.kind && a.commentOp.number == a.activeIssue
}

func (a *App) canAddComment() bool {
	return a.activeIssue > 0 && !a.commentOp.loading && strings.TrimSpace(a.commentDraft()) != ""
}

func (a *App) startAddComment() {
	if !a.canAddComment() {
		return
	}
	repo, kind, number, body := a.repo, a.kind, a.activeIssue, a.commentDraft()
	generation := a.commentOp.begin(number)
	a.commentKind, a.commentBody = kind, body
	a.spawn(func() {
		comment, err := addComment(repo, number, body)
		a.post(func() {
			if repo != a.repo || !a.commentOp.finish(generation, number, err) {
				return
			}
			a.applyComment(kind, number, body, comment)
		})
	})
}

func detailWithComment(detail IssueDetail, comment Comment) IssueDetail {
	detail.Issue.Comments++
	detail.Comments = mergeComments(detail.Comments, []Comment{comment})
	return detail
}

func (a *App) applyComment(kind ItemKind, number int, body string, comment Comment) {
	if a.commentDrafts[number] == body {
		delete(a.commentDrafts, number)
	}
	// Reads that began before now may not include the comment yet.
	comment.Posted = a.detailGeneration
	if cached, ok := a.detailCache[number]; ok && cached.Detail.Issue.Kind == kind {
		cached.Detail = detailWithComment(cached.Detail, comment)
		a.detailCache[number] = cached
	}
	if a.kind != kind {
		return
	}
	if i := slices.IndexFunc(a.issues, func(issue Issue) bool { return issue.Number == number }); i >= 0 {
		a.issues = slices.Clone(a.issues)
		a.issues[i].Comments++
	}
	if a.activeIssue == number {
		a.detail = detailWithComment(a.detail, comment)
	}
}

// ---- CI ----

func (a *App) startStopCI() {
	if a.stopCILoading {
		return
	}
	a.stopCIGeneration++
	a.stopCILoading = true
	a.stopCIMessage = ""
	generation, repo := a.stopCIGeneration, a.repo
	a.spawn(func() {
		result := stopAllCI(repo)
		a.post(func() {
			if !a.stopCILoading || generation != a.stopCIGeneration {
				return
			}
			a.stopCILoading = false
			a.stopCIMessage = stopCISummary(result)
			current := a.repo
			a.spawn(func() { a.pollCICountsOnce(current) })
		})
	})
}

func (a *App) pollCICountsOnce(repo Repository) {
	poll := a.ciPolls.Add(1)
	inProgress, queued, err := fetchCICounts(repo)
	a.post(func() {
		if repo != a.repo || poll < a.ciPollApplied {
			return
		}
		a.ciPollApplied = poll
		a.ciCountsKnown = err == nil
		if err == nil {
			a.ciInProgress, a.ciQueued = inProgress, queued
		}
	})
}

func (a *App) repoSnapshot() Repository {
	result := make(chan Repository, 1)
	mygo.RunOnMain(func() { result <- a.repo })
	return <-result
}

func (a *App) ciCountsLabel() string {
	if !a.ciCountsKnown {
		return "CI: –"
	}
	return "CI: " + strconv.Itoa(a.ciInProgress) + " running · " + strconv.Itoa(a.ciQueued) + " queued"
}

// ---- ChatGPT review ----

func (a *App) chatgptReviewMarker(issue Issue) string {
	if issue.Kind != KindPRs {
		return ""
	}
	if _, ok := a.chatgptReviews[strings.ToLower(issue.githubURL(a.repo))]; ok {
		return " · ChatGPT review"
	}
	return ""
}

func (a *App) chatgptReviewShortcutTarget() (string, bool) {
	if a.kind != KindPRs {
		return "", false
	}
	if a.activeIssue > 0 {
		return a.detail.Issue.githubURL(a.repo), true
	}
	var selected []Issue
	for _, i := range a.visibleIssues() {
		if a.selected[i.Number] {
			selected = append(selected, i)
		}
	}
	switch {
	case len(selected) == 1:
		return selected[0].githubURL(a.repo), true
	case len(selected) > 1:
		return "", false
	}
	return a.lastReviewPR, a.lastReviewPR != ""
}

func (a *App) startChatgptReview(target string) {
	ref, ok := localDiscussionReference(target, a.repo)
	if !ok || ref.Kind != KindPRs {
		return
	}
	key := strings.ToLower(target)
	if a.chatgptReviewPending[key] {
		return
	}
	review, ok := a.chatgptReviews[key]
	if !ok {
		review = ChatgptReview{Key: key, PRURL: target}
	}
	a.chatgptReviews[key] = review
	a.chatgptReviewPending[key] = true
	a.lastReviewPR = target
	a.chatgptReviewError = ""
	a.spawn(func() {
		resolved, launchError, storageError := runChatgptReview(review)
		a.post(func() {
			delete(a.chatgptReviewPending, resolved.Key)
			a.chatgptReviews[resolved.Key] = resolved
			a.chatgptReviewError = launchError
			if storageError != "" {
				a.storageError = storageError
			}
		})
	})
}

// ---- Open pull request dialog ----

func (a *App) showOpenPR() {
	if a.openPRVisible {
		return
	}
	a.openPRVisible = true
	a.openPRText, a.openPRError = "", ""
}

func (a *App) submitOpenPR() {
	if !a.openPRVisible {
		return
	}
	number, err := parsePRNumber(a.openPRText)
	if err != nil {
		a.openPRError = err.Error()
		return
	}
	a.openPRVisible = false
	a.openPRText, a.openPRError = "", ""
	a.openReference(number, KindPRs)
}

func (a *App) back() {
	switch {
	case a.pal.open:
		a.pal.open = false
	case a.openPRVisible:
		a.openPRVisible = false
	case a.diffVisible:
		a.closeDiff()
	case a.activeIssue > 0:
		a.closeIssue()
	}
}

func (a *App) selectKind(kind ItemKind) {
	if kind != a.kind {
		a.changeKind(kind)
		a.startFetch(false)
	} else {
		a.closeIssue()
	}
}

func (a *App) selectState(state string) {
	if state != a.state {
		a.changeState(state)
		a.startFetch(false)
	}
}
