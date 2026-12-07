package main

import (
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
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

type App struct {
	ws *Workspace
	// id keys the tab's elements; begun says its first reads have started.
	id              int
	begun           bool
	closed          bool
	focusCommentBox bool
	commentHandle   ui.Handle
	// bg tracks background work, so tests can wait for it.
	bg sync.WaitGroup

	repo  Repository
	kind  ItemKind
	state string
	sort  string

	search      string
	searchInput string
	// searchDue is when the typed search applies, zero when none waits.
	searchDue    time.Time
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
	reads        tabReads
	hasNext      bool
	cursor       string
	err          string
	storageError string
	updated      string
	lists        map[string]*issueList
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
	hover                 hoverIntent
	hoverSeen             int
	detailError           string
	detailList            ui.ListState
	jumpToComments        bool

	diffVisible bool
	diffLoading bool
	diffLoaded  bool
	diffFiles   []*diffFile
	// diffPatches are the files as GitHub sent them; diffFiles show them
	// with whitespace changes hidden while diffHidesSpace.
	diffPatches      []editor.FilePatch
	diffHidesSpace   bool
	diffList         ui.ListState
	diffFilter       string
	diffFocus        string
	diffViewed       map[string]bool
	diffFileList     ui.ListState
	diffFor          int
	checksExpanded   bool
	diffTreeFollows  int
	pal              paletteState
	toast            string
	services         ui.Services
	diffClosedDirs   map[string]bool
	diffFilterHandle ui.Handle
	openCounts       map[ItemKind]int
	diffCollapsed    map[string]bool
	diffVersion      int
	diffCache        diffLayout
	diffError        string
	pendingURLDiff   bool

	referenceLoading bool
	referenceNumber  int
	referenceError   string

	closeOp   writeOp
	closePROp writeOp
	mergeOp   writeOp
	readyOp   writeOp
	commentOp writeOp
	// lineDraft is the comment being written on a line of the diff.
	lineDraft       *lineDraft
	lineDraftHandle ui.Handle
	focusLineDraft  bool
	lineCommentOp   writeOp
	// inboxShown shows the account's inbox in place of the tab's list.
	inboxShown bool
	// navChoice is the sidebar's item chosen; navShown is the item the tab
	// shows, which navChoice follows as it changes.
	navChoice, navShown string
	navHandle           ui.Handle
	// guideShown shows the pull request's guide in place of its files, at
	// its stop guideStop; guideFiles are the hunks' files it shows.
	guideShown bool
	guideStop  int
	guideList  ui.ListState
	guideFiles map[string]*diffFile

	// backPages and forwardPages are the tab's history, around lastPage,
	// the page it shows; travelTo is the page back or forward goes to.
	backPages, forwardPages []page
	lastPage                page
	pageSeen                bool
	travelTo                *page
	swiping                 swipe
	typingNow               bool
	// navigated is -1 or 1 as back or forward changes the page, which
	// slides in from that side.
	navigated int
	// recentDiffs are the diffs of pull requests shown last, and
	// detailScrolls where items were scrolled, for back and forward.
	recentDiffs map[int]recentDiff
	// prefetchedDiffs are diffs loaded before their files were asked for,
	// and prefetchingDiff the pull request whose diff is loading so.
	prefetchedDiffs map[int][]editor.FilePatch
	prefetchingDiff int
	cmdRunners      []func()
	keyScratch      []keyUse
	inlineIdx       inlineCommentIndex
	detailScrolls   map[int]ui.ListState
	// commentKind and commentBody describe the comment being posted.
	commentKind ItemKind
	commentBody string

	mergeInfos       map[int]MergeInfo
	mergeInfoPending map[int]bool
	mergeInfoFailed  map[int]bool
	// mergeInfoRead is shared by the lookups running together.
	mergeInfoRead readToken

	stopCILoading    bool
	stopCIGeneration int
	stopCIMessage    string
	ciInProgress     int
	ciQueued         int
	ciCountsKnown    bool
	// ciCountsLoading and ciCountsError are the count asked for last; the
	// counts are read only when asked, as each costs two REST calls.
	ciCountsLoading bool
	ciCountsError   string

	chatgptReviewError string
	lastReviewPR       string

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
		selected: map[int]bool{}, listCache: map[string]IssuePage{}, lists: map[string]*issueList{},
		detailCache: map[int]CachedDetail{},
		diffViewed:  map[string]bool{}, diffClosedDirs: map[string]bool{}, diffCollapsed: map[string]bool{}, openCounts: map[ItemKind]int{},
		closeOp: newWriteOp(), closePROp: newWriteOp(), mergeOp: newWriteOp(), readyOp: newWriteOp(), commentOp: newWriteOp(), lineCommentOp: newWriteOp(),
		mergeInfos: map[int]MergeInfo{}, mergeInfoPending: map[int]bool{}, mergeInfoFailed: map[int]bool{},
		markdownCache: map[string]string{},
	}
	return a
}

// post runs fn on the main thread with the app's state, then redraws.
func (a *App) post(fn func()) { a.ws.post(fn) }

// drafts are the unsent comments of the tab's repository, by item.
func (a *App) drafts() map[int]string {
	key := a.repo.lower()
	if a.ws.drafts[key] == nil {
		a.ws.drafts[key] = map[int]string{}
	}
	return a.ws.drafts[key]
}

// storageProblem is the tab's storage error, or else the workspace's.
func (a *App) storageProblem() string {
	if a.storageError != "" {
		return a.storageError
	}
	return a.ws.storageError
}

func (a *App) spawn(fn func()) { a.bg.Go(fn) }

func (a *App) listKey() string { return a.kind.key() + "_" + a.state }

func (a *App) listState() *ui.ListState {
	key := a.repo.lower() + "_" + a.listKey()
	s := a.lists[key]
	if s == nil {
		s = &issueList{row: -1}
		s.Selected = &s.row
		a.lists[key] = s
	}
	return &s.ListState
}

// issueList is a list's place and the row its keys are on.
type issueList struct {
	ui.ListState
	row int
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
	a.reads.prefetch.cancel()
	clear(a.detailCache)
	a.detailCacheOrder = a.detailCacheOrder[:0]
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
	read := a.reads.list.begin()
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
	r := FetchRequest{Kind: a.kind, Repo: a.repo, State: a.state, Sort: a.sort,
		Append: appendPage, UseCache: !appendPage && len(a.issues) == 0, RefreshThrough: refreshThrough, read: read}
	if appendPage {
		r.Cursor = a.cursor
	}
	return r
}

func (a *App) applyResult(result FetchResult) {
	if !a.reads.list.accepts(result.Request.read) {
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
	a.reads.list.cancel()
	a.closeIssue()
	a.kind = kind
	if a.ws.current() == a {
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
	a.searchDue = time.Time{}
	a.search, a.searchInput = "", ""
	a.author, a.label, a.assignee, a.milestone = allAuthors, allLabels, allAssignees, allMilestones
}

func (a *App) filtered() bool {
	return a.searchInput != "" || a.search != "" || a.author != allAuthors || a.label != allLabels || a.assignee != allAssignees || a.milestone != allMilestones
}

// searchChanged filters after a pause in typing, so each key stays cheap.
func (a *App) searchChanged(now time.Time) { a.searchDue = now.Add(searchDelay) }

func (a *App) applySearchWhenDue(c *ui.Context) {
	if a.searchDue.IsZero() {
		return
	}
	if rest := a.searchDue.Sub(c.Now()); rest > 0 {
		c.After(rest)
		return
	}
	a.searchDue = time.Time{}
	a.search = a.searchInput
	a.listState().ScrollTo(0, ui.Start)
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
	number, hasNumber := parsePositiveInt(strings.TrimPrefix(query, "#"))
	return filterIssues(a.issues, func(i Issue) bool {
		return (query == "" || (hasNumber && i.Number == number) || containsFold(i.Title, query) ||
			containsFold(i.Author, query)) &&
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
	case a.inboxShown && a.activeIssue == 0:
		a.ws.startInboxFetch()
	case a.diffVisible:
		a.startDiffFetch()
		// A guide ghui guide wrote since shows.
		if job := a.guideJob(); a.guideShown && (job == nil || !job.loading) {
			delete(a.ws.guides, a.guideKey())
			a.loadGuide(false)
		}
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
	a.setKeyRow(number)
	if number != a.diffFor {
		a.dropDiff()
	}
	a.closeDiff()
	a.stopDetail()
	a.reads.prefetch.cancel()
	a.keepDetailScroll()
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
	if s, ok := a.detailScrolls[number]; ok && a.travelTo != nil {
		a.detailList = s
	}
	a.startDetailFetch(false)
	a.prefetchDiff(a.detail.Issue)
}

// keepDetailScroll keeps where the item shown is scrolled, for going back
// to it.
func (a *App) keepDetailScroll() {
	if a.activeIssue <= 0 {
		return
	}
	if a.detailScrolls == nil || len(a.detailScrolls) >= maxHistory {
		a.detailScrolls = map[int]ui.ListState{}
	}
	a.detailScrolls[a.activeIssue] = a.detailList
}

func (a *App) closeIssue() {
	a.pendingURLDiff = false
	a.closeDiff()
	a.stopDetail()
	a.keepDetailScroll()
	a.activeIssue = 0
}

// stopDetail drops the open item's reads, with any reference looked up from it.
func (a *App) stopDetail() {
	a.cancelReference()
	a.reads.detail.cancel()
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
	read := a.reads.detail.begin()
	a.detailLoading = true
	a.detailBodyLoading = !appendPage
	a.detailCommentsLoading = true
	a.detailError = ""
	r := DetailRequest{Kind: a.kind, Repo: a.repo, Number: a.activeIssue, Append: appendPage, read: read}
	if appendPage {
		r.Cursor = a.detail.Cursor
	}
	return r
}

func (a *App) applyDetailResult(result DetailResult) {
	if !a.reads.detail.accepts(result.Request.read) {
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
			} else if !complete || result.Request.read.generation <= c.Posted {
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
	a.reads.reference.cancel()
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
	read, repo := a.reads.reference.begin(), a.repo
	a.referenceLoading = true
	a.referenceNumber = number
	a.spawn(func() {
		kind, err := resolveReference(read.ctx, repo, number)
		if cancelled(read.ctx) {
			return
		}
		a.post(func() {
			if !a.reads.reference.accepts(read) {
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
		a.ws.show(dest.Repo, dest.Kind).openDestination(dest)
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

func (a *App) changeRepository(repo Repository) bool {
	if repo.lower() == a.repo.lower() {
		return false
	}
	a.closeIssue()
	a.dropDiff()
	a.reads.cancel()
	a.prefetchingDiff = 0
	clear(a.recentDiffs)
	clear(a.prefetchedDiffs)
	clear(a.detailScrolls)
	a.repo = repo
	a.loadedState = ""
	clear(a.listCache)
	a.clearDetailCache()
	clear(a.markdownCache)
	a.issues = nil
	clear(a.selected)
	for _, op := range []*writeOp{&a.commentOp, &a.lineCommentOp, &a.closeOp, &a.closePROp, &a.mergeOp, &a.readyOp} {
		op.reset()
	}
	a.resetMergeInfos()
	a.loading, a.listCached, a.listReceived = false, false, false
	a.openCount, a.closedCount = 0, 0
	a.updated, a.storageError = "", ""
	a.ciCountsKnown, a.ciCountsLoading, a.ciCountsError = false, false, ""
	a.stopCIGeneration++
	a.stopCILoading, a.stopCIMessage = false, ""
	a.changeState("OPEN")
	if a.ws.win != nil && a.ws.current() == a {
		a.ws.win.SetTitle("GitHub · " + repo.String())
	}
	clear(a.openCounts)
	a.startOpenCounts()
	return true
}

func (a *App) openDestination(dest GithubDestination) {
	changed := a.changeRepository(dest.Repo)
	if changed {
		a.ws.rememberRepository(dest.Repo)
		a.ws.save()
	}
	oldKind := a.kind
	a.inboxShown = false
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
	if dest.Diff {
		a.guideShown = dest.Guide
		// What ghui guide saved since replaces what was looked at.
		prefix := guideKey(dest.Repo, dest.Number, "")
		for key, job := range a.ws.guides {
			if strings.HasPrefix(key, prefix) && !job.loading {
				delete(a.ws.guides, key)
			}
		}
	}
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
		if issue.HeadOID != "" && issue.Mergeable != "" && issue.Mergeable != "UNKNOWN" {
			a.mergeInfos[number] = MergeInfo{HeadOID: issue.HeadOID, Mergeable: issue.Mergeable,
				MergeableNow: issue.State == "OPEN" && !issue.IsDraft && issue.Mergeable != "CONFLICTING"}
			continue
		}
		a.mergeInfoPending[number] = true
		if !a.reads.mergeInfo.accepts(a.mergeInfoRead) {
			a.mergeInfoRead = a.reads.mergeInfo.begin()
		}
		read, repo := a.mergeInfoRead, a.repo
		a.spawn(func() {
			info, err := fetchMergeInfo(read.ctx, repo, number)
			a.post(func() {
				if !a.reads.mergeInfo.accepts(read) {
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

// resetMergeInfos forgets the merge states and stops their lookups.
func (a *App) resetMergeInfos() {
	a.reads.mergeInfo.cancel()
	clear(a.mergeInfos)
	clear(a.mergeInfoPending)
	clear(a.mergeInfoFailed)
}

func (a *App) commentDraft() string { return a.drafts()[a.activeIssue] }

func (a *App) postingComment() bool {
	return a.commentOp.loading && a.commentKind == a.kind && a.commentOp.number == a.activeIssue
}

func (a *App) canAddComment() bool {
	return a.activeIssue > 0 && !a.commentOp.loading && strings.TrimSpace(a.commentDraft()) != ""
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
			a.startCICounts()
		})
	})
}

func (a *App) startCICounts() {
	if a.closed {
		return
	}
	read, repo := a.reads.ciCounts.begin(), a.repo
	a.ciCountsLoading, a.ciCountsError = true, ""
	a.spawn(func() {
		inProgress, queued, err := fetchCICounts(read.ctx, repo)
		a.post(func() {
			if !a.reads.ciCounts.accepts(read) {
				return
			}
			a.ciCountsLoading = false
			if err != nil {
				a.ciCountsError = err.Error()
				return
			}
			a.ciCountsKnown = true
			a.ciInProgress, a.ciQueued = inProgress, queued
		})
	})
}

func (a *App) ciCountsLabel() string {
	switch {
	case a.ciCountsError != "":
		return "could not count the runs: " + a.ciCountsError
	case !a.ciCountsKnown:
		return "not counted yet"
	}
	return strconv.Itoa(a.ciInProgress) + " running · " + strconv.Itoa(a.ciQueued) + " queued"
}

// ---- ChatGPT review ----

func (a *App) chatgptReviewMarker(issue Issue) string {
	if len(a.ws.reviews) == 0 || issue.Kind != KindPRs {
		return ""
	}
	if _, ok := a.ws.reviews[strings.ToLower(issue.githubURL(a.repo))]; ok {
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
	if a.ws.reviewPending[key] {
		return
	}
	review, ok := a.ws.reviews[key]
	if !ok {
		review = ChatgptReview{Key: key, PRURL: target}
	}
	a.ws.reviews[key] = review
	a.ws.reviewPending[key] = true
	a.lastReviewPR = target
	a.chatgptReviewError = ""
	a.spawn(func() {
		resolved, launchError, storageError := runChatgptReview(review)
		a.post(func() {
			delete(a.ws.reviewPending, resolved.Key)
			a.ws.reviews[resolved.Key] = resolved
			a.chatgptReviewError = launchError
			if storageError != "" {
				a.ws.storageError = storageError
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

// back closes the palette or a dialog, else goes back a page.
func (a *App) back() {
	switch {
	case a.pal.open:
		a.pal.open = false
	case a.openPRVisible:
		a.openPRVisible = false
	default:
		a.historyBack()
	}
}

// up closes the palette or a dialog, else goes from the files to the
// conversation, and from an item to its list.
func (a *App) up() {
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
	if a.inboxShown {
		a.inboxShown = false
		a.closeIssue()
		if kind == a.kind {
			return
		}
	}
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
