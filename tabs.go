package main

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/sqlite"
	"github.com/egoist/mygo/ui"
)

// Workspace is the window's tabs, one repository each. Every tab is an App
// of its own, so a tab keeps its lists, pages, drafts and scroll while
// another shows; only the one shown reads CI counts.
type Workspace struct {
	win *mygo.Window
	// postFn replaces Window.Update in tests, as App's does.
	postFn   func(func())
	tabs     []*App
	active   int
	shown    *App
	nextID   int
	wake     chan struct{}
	tabSaves orderedSave
	// closed are the tabs closed, last last, for reopening.
	closed []savedTab

	// keys are the user's keys of the commands whose defaults they changed.
	keys          map[string][]Binding
	keySaves      orderedSave
	onKeysChanged func()
	// menuKeys are the keys the menu bar has; the views leave them to it.
	menuKeys  map[Binding]bool
	menuItems map[string]*mygo.MenuItem
	menuBuilt bool
	settings  settingsState

	density, diffLayout int
	prefSaves           orderedSave

	// favorites are the starred repositories, shared by every tab.
	favorites     []Repository
	favoriteSaves orderedSave

	// drafts are the unsent comments of every repository, by repository,
	// so that they outlive a tab's closing.
	drafts map[string]map[int]string

	reviews       map[string]ChatgptReview
	reviewPending map[string]bool
	storageError  string
}

func newWorkspace() *Workspace {
	return &Workspace{
		wake:   make(chan struct{}, 1),
		drafts: map[string]map[int]string{},
		keys:   map[string][]Binding{}, menuKeys: map[Binding]bool{},
		reviews: map[string]ChatgptReview{}, reviewPending: map[string]bool{},
	}
}

func (w *Workspace) current() *App {
	if len(w.tabs) == 0 {
		return nil
	}
	return w.tabs[w.active]
}

func (w *Workspace) find(repo Repository) int {
	return slices.IndexFunc(w.tabs, func(a *App) bool { return a.repo.lower() == repo.lower() })
}

// add opens a tab after the one shown, without showing it.
func (w *Workspace) add(repo Repository, kind ItemKind) *App {
	a := newApp(repo, kind)
	w.nextID++
	a.ws, a.id, a.win, a.postFn = w, w.nextID, w.win, w.postFn
	a.chatgptReviews, a.chatgptReviewPending = w.reviews, w.reviewPending
	a.repositoryDrafts = w.drafts
	if drafts := w.drafts[repo.lower()]; drafts != nil {
		a.commentDrafts = drafts
	}
	a.storageError = w.storageError
	if cur := w.current(); cur != nil {
		a.recentRepos, a.accountRepos = cur.recentRepos, cur.accountRepos
		a.accountReposAsked = cur.accountRepos != nil
	}
	a.setDensity(w.density)
	a.setDiffLayout(w.diffLayout)
	w.tabs = slices.Insert(w.tabs, min(w.active+1, len(w.tabs)), a)
	return a
}

// show brings repo's tab forward, opening one for it if none has it.
func (w *Workspace) show(repo Repository, kind ItemKind) *App {
	i := w.find(repo)
	if i < 0 {
		w.add(repo, kind)
		i = w.find(repo)
	}
	w.activate(i)
	return w.tabs[i]
}

func (w *Workspace) activate(i int) {
	if i < 0 || i >= len(w.tabs) {
		return
	}
	a := w.tabs[i]
	changed := a != w.shown
	w.active, w.shown = i, a
	a.begin()
	if changed && w.win != nil {
		repo := a.repo
		a.spawn(func() { a.pollCICountsOnce(repo) })
	}
	a.rememberRepository(a.repo)
	if w.win != nil {
		w.win.SetTitle("GitHub · " + a.repo.String())
	}
	w.save()
}

func (w *Workspace) step(by int) {
	if len(w.tabs) > 1 {
		w.activate((w.active + by + len(w.tabs)) % len(w.tabs))
	}
}

// close drops a tab and its reads; its writes finish on their own. The
// last tab closes the window.
func (w *Workspace) close(i int) {
	if i < 0 || i >= len(w.tabs) {
		return
	}
	if len(w.tabs) == 1 {
		if w.win != nil {
			w.win.Close()
		}
		return
	}
	w.tabs[i].retire()
	w.closed = append(w.closed, savedTab{w.tabs[i].repo, w.tabs[i].kind})
	w.tabs = slices.Delete(w.tabs, i, i+1)
	if w.active > i || w.active == len(w.tabs) {
		w.active--
	}
	w.activate(w.active)
}

func (w *Workspace) closeOthers(keep int) {
	if keep < 0 || keep >= len(w.tabs) {
		return
	}
	for i, a := range w.tabs {
		if i != keep {
			a.retire()
			w.closed = append(w.closed, savedTab{a.repo, a.kind})
		}
	}
	w.tabs = []*App{w.tabs[keep]}
	w.active = 0
	w.activate(0)
}

// reopen opens the tab closed last again.
func (w *Workspace) reopen() {
	if len(w.closed) == 0 {
		return
	}
	t := w.closed[len(w.closed)-1]
	w.closed = w.closed[:len(w.closed)-1]
	a := w.show(t.repo, t.kind)
	a.changeKind(t.kind)
	a.startFetch(false)
}

func (w *Workspace) newTab() {
	if a := w.current(); a != nil {
		a.openRepositoryPicker()
		a.pal.newTab = true
	}
}

// openURL shows a GitHub URL in its repository's tab.
func (w *Workspace) openURL(target string) {
	dest, err := parseGithubDestination(target)
	if err != nil {
		openBrowser(target)
		return
	}
	w.show(dest.Repo, dest.Kind).openDestination(dest)
}

func (w *Workspace) post(fn func()) {
	switch {
	case w.postFn != nil:
		w.postFn(fn)
	case w.win != nil:
		w.win.Update(fn)
	default:
		mygo.RunOnMain(fn)
	}
}

func (w *Workspace) view(c *ui.Context) {
	a := w.current()
	// Each tab's elements are its own, so one tab's fields and animations
	// do not carry into another's.
	ui.Column(c.Key(a.id)).Fill().AlignItems(ui.Stretch).Children(func() { a.view(c) })
	w.syncPreferences(a)
}

// pollCICounts reads the shown tab's CI counts every ciPollInterval while
// the window shows. Hidden or minimized, it skips them, and catches up as
// wake says the window is back.
func (w *Workspace) pollCICounts() {
	ticker := time.NewTicker(ciPollInterval)
	defer ticker.Stop()
	missed := false
	poll := func() {
		missed = !w.win.IsVisible() || w.win.IsMinimized()
		if missed {
			return
		}
		result := make(chan *App, 1)
		mygo.RunOnMain(func() { result <- w.current() })
		a := <-result
		a.pollCICountsOnce(a.repoSnapshot())
	}
	poll()
	for {
		select {
		case <-ticker.C:
			poll()
		case <-w.wake:
			if missed {
				poll()
			}
		}
	}
}

func (w *Workspace) notify() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// save keeps the tabs for the next launch.
func (w *Workspace) save() {
	tabs := make([]savedTab, len(w.tabs))
	for i, a := range w.tabs {
		tabs[i] = savedTab{a.repo, a.kind}
	}
	active := w.active
	w.tabSaves.run(w.current(), func() error { return storeOpenTabs(tabs, active) })
}

// orderedSave runs saves in the background so that an older one cannot
// land after a newer one.
type orderedSave struct {
	asked int
	mu    sync.Mutex
	done  int
}

func (s *orderedSave) run(a *App, save func() error) {
	if a == nil {
		return
	}
	s.asked++
	n := s.asked
	a.spawn(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if n > s.done {
			s.done = n
			save()
		}
	})
}

func (w *Workspace) isFavorite(repo Repository) bool {
	return slices.ContainsFunc(w.favorites, func(r Repository) bool { return r.lower() == repo.lower() })
}

// toggleFavorite stars or unstars repo. The list is replaced, never changed
// in place, as the palette caches what it is made from.
func (w *Workspace) toggleFavorite(repo Repository) {
	if w.isFavorite(repo) {
		w.favorites = slices.DeleteFunc(slices.Clone(w.favorites), func(r Repository) bool { return r.lower() == repo.lower() })
	} else {
		w.favorites = append(slices.Clone(w.favorites), repo)
	}
	names := make([]string, len(w.favorites))
	for i, r := range w.favorites {
		names[i] = r.String()
	}
	w.favoriteSaves.run(w.current(), func() error { return storeFavorites(names) })
}

func storeFavorites(names []string) error {
	return withTransaction(func(ctx context.Context, db *sqlite.DB) error {
		if _, err := db.Execute(ctx, `DELETE FROM favorite_repositories`); err != nil {
			return err
		}
		for i, name := range names {
			if _, err := db.Execute(ctx, `INSERT INTO favorite_repositories (position, name) VALUES (?, ?)`, i, name); err != nil {
				return err
			}
		}
		return nil
	})
}

func loadFavorites() []Repository {
	db, err := database()
	if err != nil {
		return nil
	}
	rows, err := db.Query(context.Background(), `SELECT name FROM favorite_repositories ORDER BY position`)
	if err != nil {
		return nil
	}
	var repos []Repository
	for _, v := range rows.Values {
		if r, err := parseRepository(str(v[0])); err == nil {
			repos = append(repos, r)
		}
	}
	return repos
}

func (a *App) favorites() []Repository {
	if a.ws == nil {
		return nil
	}
	return a.ws.favorites
}

func (a *App) isFavorite(repo Repository) bool { return a.ws != nil && a.ws.isFavorite(repo) }

// tabStrip is the window's tabs, beside its controls, which drags the
// window where no tab is.
func (a *App) tabStrip(c *ui.Context, pal *palette) {
	w := a.ws
	ui.Row(c).Height(headerH+cardGap).Shrink(0).Padding(0, 0, cardGap, 0).Gap(4).AlignItems(ui.Center).DragWindow().Children(func() {
		for i, t := range w.tabs {
			a.tab(c, pal, i, t)
		}
		iconButton(c, iconPlus, "New tab"+a.hint("tab.new")).Shrink(0).OnClick(w.newTab)
	})
}

func (a *App) tab(c *ui.Context, pal *palette, i int, t *App) {
	w := a.ws
	on := t == a
	row := ui.Row(c.Key(t.id)).Height(32).Width(220).Shrink(1).MinWidth(96).Gap(2).Padding(0, 4, 0, 0).AlignItems(ui.Center).Radius(8)
	hovered := row.Hovered()
	bg := ui.Transparent
	switch {
	case on:
		bg = pal.card
		row.Shadow(0, 0.5, 1.5, 0, ui.RGBA(0, 0, 0, 0.1))
	case hovered:
		bg = pal.rowHover
	}
	row.Background(row.AnimateColor("bg", bg, quick))
	row.Children(func() {
		b := ui.ButtonBase(c).Grow(1).MinWidth(0).Height(32).Padding(0, 4, 0, 10).Gap(6).AlignItems(ui.Center).Justify(ui.Start).
			Label("Show " + t.repo.String()).Tooltip(t.repo.String())
		b.ContextMenu(func(m *ui.Menu) {
			label := "Add to Favorites"
			if w.isFavorite(t.repo) {
				label = "Remove from Favorites"
			}
			if m.Item(label).Chosen() {
				w.toggleFavorite(t.repo)
			}
			if m.Item("Copy GitHub URL").Chosen() {
				a.copyText("https://github.com/" + t.repo.String())
			}
			if len(w.tabs) > 1 {
				m.Separator()
				if m.Item("Close Tab").Chosen() {
					w.close(i)
				}
				if m.Item("Close Other Tabs").Chosen() {
					w.closeOthers(i)
				}
			}
		})
		b.OnClick(func() { w.activate(i) }).Children(func() {
			icon, color := iconRepo, pal.textFaint
			if w.isFavorite(t.repo) {
				icon, color = iconStarFilled, pal.attention
			}
			ui.Icon(c, icon).Size(13, 13).TextColor(color).Shrink(0)
			ui.Row(c).Shrink(1).MinWidth(0).Children(func() {
				ui.Text(c, t.repo.Owner+"/").FontSize(12.5).TextColor(pal.textFaint).SingleLine().Shrink(1).MinWidth(0)
				name := ui.Text(c, t.repo.Name).FontSize(12.5).FontWeight(600).SingleLine().Shrink(0)
				name.TextColor(either(on, pal.text, pal.textMuted))
			})
		})
		closeTab := ui.ButtonBase(c).Size(20, 20).Radius(5).Center().Shrink(0).Label("Close tab").Tooltip("Close tab" + a.hint("tab.close"))
		closeTab.Background(closeTab.AnimateColor("bg", either(closeTab.Hovered(), pal.rowHover, ui.Transparent), quick))
		closeTab.TextColor(pal.textMuted).OnClick(func() { w.close(i) }).Children(func() { ui.Icon(c, iconX).Size(12, 12) })
		if len(w.tabs) == 1 || (!on && !hovered) {
			closeTab.Invisible()
		}
	})
}

type savedTab struct {
	repo Repository
	kind ItemKind
}

func storeOpenTabs(tabs []savedTab, active int) error {
	return withTransaction(func(ctx context.Context, db *sqlite.DB) error {
		if _, err := db.Execute(ctx, `DELETE FROM window_tabs`); err != nil {
			return err
		}
		for i, t := range tabs {
			if _, err := db.Execute(ctx, `INSERT INTO window_tabs (position, name, kind, active) VALUES (?, ?, ?, ?)`,
				i, t.repo.String(), t.kind.key(), boolInt(i == active)); err != nil {
				return err
			}
		}
		return nil
	})
}

// loadOpenTabs reads the tabs of the last session, and which one showed.
func loadOpenTabs() ([]savedTab, int) {
	db, err := database()
	if err != nil {
		return nil, 0
	}
	rows, err := db.Query(context.Background(), `SELECT name, kind, active FROM window_tabs ORDER BY position`)
	if err != nil {
		return nil, 0
	}
	var tabs []savedTab
	active := 0
	for _, v := range rows.Values {
		r, err := parseRepository(str(v[0]))
		if err != nil {
			continue
		}
		kind := KindPRs
		if str(v[1]) == KindIssues.key() {
			kind = KindIssues
		}
		if boolean(v[2]) {
			active = len(tabs)
		}
		tabs = append(tabs, savedTab{r, kind})
	}
	return tabs, active
}

// begin starts a tab's first reads, as it first shows.
func (a *App) begin() {
	if a.begun {
		return
	}
	a.begun = true
	a.startFetch(false)
	repo := a.repo
	a.spawn(func() { a.loadOpenCounts(repo) })
}

// retire closes a tab: its reads stop and none start, its drafts stay for
// the repository's next tab, and its writes finish on their own.
func (a *App) retire() {
	a.closed, a.loading = true, false
	a.repositoryDrafts[a.repo.lower()] = a.commentDrafts
	a.generation++
	a.detailGeneration++
	a.diffGeneration++
	a.referenceGeneration++
	for _, cancel := range []context.CancelFunc{a.listCancel, a.detailCancel, a.diffCancel, a.referenceCancel, a.mergeInfoCancel} {
		stop(cancel)
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// tabsKey names the repositories open in tabs, for the palette's cache.
func (a *App) tabsKey() string {
	var b strings.Builder
	for _, t := range a.tabs() {
		b.WriteString(t.repo.lower())
		b.WriteByte(' ')
	}
	return b.String()
}

func (a *App) tabs() []*App {
	if a.ws == nil {
		return []*App{a}
	}
	return a.ws.tabs
}
