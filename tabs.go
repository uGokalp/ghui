package main

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Workspace is the window's tabs, one repository each. Every tab is an App
// of its own, so a tab keeps its lists, pages, drafts and scroll while
// another shows.
type Workspace struct {
	win *mygo.Window
	// bg tracks the workspace's background work, so tests can wait for it;
	// saves, the part of it a quit waits for.
	bg, saves sync.WaitGroup
	// life ends as the app quits, stopping the agents writing guides.
	life     context.Context
	quitting context.CancelFunc
	// postFn replaces Window.Update in tests, as App's does.
	postFn   func(func())
	tabs     []*App
	active   int
	nextID   int
	tabSaves orderedSave
	// closed are the tabs closed, last last, for reopening.
	closed []savedTab
	// tabFocus gives the focus to the tab shown, as each tab builds its own
	// strip and the strip left had it.
	tabFocus bool
	// strip is the tab strip shown, and clearFocus takes the focus from it.
	strip      ui.Element
	clearFocus func()

	keys      keymap
	keySaves  orderedSave
	menuItems map[string]*mygo.MenuItem
	menuBuilt bool
	settings  settingsState

	// density and diffLayout are the general settings, the same in every tab;
	// saved is what was last kept of them.
	density, diffLayout int
	// whitespace is 1 while diffs hide changes of whitespace alone.
	whitespace int
	saved      map[string]string
	prefSaves  orderedSave

	// favorites are the starred repositories, shared by every tab.
	favorites     []Repository
	favoriteSaves orderedSave

	// drafts are the unsent comments of every repository, by repository,
	// so that they outlive a tab's closing.
	drafts map[string]map[int]string

	// reviews are the ChatGPT reviews, by PR URL.
	reviews       map[string]ChatgptReview
	reviewPending map[string]bool
	// storageError is a failure to load or save what every tab shares.
	storageError string

	// recentRepos and accountRepos are the repositories to switch to; the
	// account's are asked once a session.
	recentRepos       []Repository
	accountRepos      []Repository
	accountReposAsked bool
	accountReposError string

	// avatars are the people's pictures, by address, nil until loaded or
	// when they could not be.
	avatars map[string]*ui.Bitmap

	inbox   inboxState
	welcome welcomeState
	update  updateState

	// aliases are the names the user gave repositories, by lower name;
	// shortNames drops the start that tabs' or favorites' names share.
	aliases    map[string]string
	aliasSaves orderedSave
	// aliasVersion counts the changes of aliases, for what caches them.
	aliasVersion int
	rename       renameState
	shortNames   bool
	// sidebarWidth is the sidebar's, as the user drags its edge.
	sidebarWidth float32
	// detailPanel shows reviewers, assignees and the rest beside a conversation.
	detailPanel bool
	// guides are the pull requests' guides, by guideKey; guideAgent is
	// the agent writing them, the first installed when empty.
	guides     map[string]*guideJob
	guideAgent string
}

func newWorkspace() *Workspace {
	life, quitting := context.WithCancel(context.Background())
	return &Workspace{
		life: life, quitting: quitting,
		tabSaves: orderedSave{what: "your tabs"}, favoriteSaves: orderedSave{what: "your favorites"},
		keySaves: orderedSave{what: "your shortcuts"}, prefSaves: orderedSave{what: "your settings"},
		aliasSaves: orderedSave{what: "your repository names"}, sidebarWidth: sidebarWidth, detailPanel: true,
		drafts:  map[string]map[int]string{},
		keys:    newKeymap(),
		reviews: map[string]ChatgptReview{}, reviewPending: map[string]bool{},
		avatars: map[string]*ui.Bitmap{}, guides: map[string]*guideJob{},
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
	a.ws, a.id = w, w.nextID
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
	if !w.tabFocus && w.strip.FocusWithin() {
		// The strip made for the tab shown would keep the focus in place,
		// on another tab, and the arrows with it.
		w.clearFocus()
	}
	w.active = i
	a.begin()
	w.rememberRepository(a.repo)
	if w.win != nil {
		w.win.SetTitle("ghui · " + a.repo.String())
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
	w.retire(w.tabs[i])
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
			w.retire(a)
		}
	}
	w.tabs = []*App{w.tabs[keep]}
	w.activate(0)
}

func (w *Workspace) retire(a *App) {
	a.retire()
	w.closed = append(w.closed, savedTab{a.repo, a.kind})
}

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

func (w *Workspace) view() {
	c := ui.Current()
	followHandlers()
	ui.Effect(func() {
		track()
		w.savePreferences()
	})
	ui.DynamicOn(func() bool { return c.Theme().Dark }, func(bool) {
		ui.Themed(githubTheme()).Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			// Each tab's elements are its own, so one tab's fields and
			// animations do not carry into another's.
			on(func() int {
				if a := w.current(); a != nil {
					return a.id
				}
				return 0
			}, func(int) {
				a := w.current()
				if a == nil {
					w.welcomeView()
					return
				}
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(a.view)
			})
		})
	})
}

// save keeps the tabs for the next launch.
func (w *Workspace) save() {
	tabs := make([]savedTab, len(w.tabs))
	for i, a := range w.tabs {
		tabs[i] = savedTab{a.repo, a.kind}
	}
	active := w.active
	w.tabSaves.run(w, func() error { return storeOpenTabs(tabs, active) })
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
	w.favoriteSaves.run(w, func() error { return storeFavorites(names) })
}

// tabStrip is the window's tabs, beside its controls, which drags the
// window where no tab is. It paints over the card, so the tab shown joins
// the card as a browser's does. It is a tab list: the arrows, Home and End
// choose among the tabs while one has the focus.
func (a *App) tabStrip(pal *palette) {
	w := a.ws
	ui.Row().Style(s.Height(headerH+cardGap), s.NoShrink(true), s.Padding(0, 0, 0, cardRadius+tabFlare), s.Align(s.End), s.ZIndex(1)).DragWindow().Children(func() {
		on(func() string {
			var b strings.Builder
			for _, t := range w.tabs {
				b.WriteString(itoa(t.id) + ",")
			}
			return b.String()
		}, func(string) {
			chosen := ui.NewSignal(w.active)
			ui.Watch(live(func() int { return w.active }), func(v, _ int) { chosen.Set(v) })
			tabs := ui.TabsBase(chosen)
			w.strip, w.clearFocus = tabs.List, ui.Current().ClearFocus
			// A tab chosen by the keys keeps them in the strip; one clicked
			// leaves them where they were.
			clicked := false
			ui.Watch(chosen.Get, func(v, _ int) {
				if v != w.active {
					act(func() {
						w.tabFocus = !clicked && tabs.List.FocusWithin()
						w.activate(v)
					})
				}
				clicked = false
			})
			press := func() { clicked = true }
			tabs.List.Label("Repositories").Style(s.Shrink(1), s.MinWidth(0)).Children(func() {
				hovered := make([]*ui.Signal[bool], len(w.tabs))
				for i := range hovered {
					hovered[i] = ui.NewSignal(false)
				}
				lit := func(i int) bool { return w.tabs[i] == a || hovered[i].Get() }
				for i, t := range w.tabs {
					a.tab(pal, tabs, i, t, hovered[i], func() bool { return lit(i) }, func() bool { return i == 0 || lit(i) || lit(i-1) }, press)
				}
			})
		})
		ui.Row().Style(s.Height(tabH), s.Padding(0, 0, 0, 4), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			iconButton(iconPlus, live(func() string { return "New tab" + a.hint("tab.new") })).Style(s.NoShrink(true)).OnClick(w.newTab)
		})
	})
}

const (
	tabH = 38
	// tabFlare is the radius of the curve each foot of the tab shown
	// sweeps out into the card, and of its top corners.
	tabFlare = 8
)

// tab is one tab of the strip, lit when shown or hovered, with no
// separator before it beside a lit one.
func (a *App) tab(pal *palette, tabs *ui.TabsParts, i int, t *App, hovered *ui.Signal[bool], lit, unseparated func() bool, press func()) {
	w := a.ws
	on := t == a
	row := tabs.Tab().Key(t.id).Label(t.repo.String()).Tooltip(t.repo.String()).FocusRing(false).KeepFocus().
		Style(s.Height(tabH), s.Width(240), s.Shrink(1), s.MinWidth(112), s.Gap(2), s.Padding(0, tabFlare+4, 0, tabFlare), s.Align(s.Center)).
		OnHover(func(in bool) { hovered.Set(in) }).
		OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerPress {
				press()
			}
		})
	if on && w.tabFocus {
		row.AutoFocus()
		w.tabFocus = false
	}
	hover := ui.AnimateTo(func() float32 { return either(hovered.Get() && !on, float32(1), 0) }, quick)
	row.Draw(func(p *ui.Painter, r ui.Rect) {
		if !unseparated() {
			p.Fill(ui.Rect{X: r.X, Y: r.Y + (r.H-18)/2, W: 1, H: 18}, pal.textFaint.Alpha(0.35), 0)
		}
		if h := hover.Peek(); h > 0 {
			p.Fill(tabInside(r), s.Transparent.Mix(pal.rowHover, h), 8)
		}
		if on {
			p.FillPath(tabShape(r, true), pal.card)
			if pal.dark {
				p.StrokePath(tabShape(r, false), 1, pal.text.Alpha(0.1))
			} else {
				p.StrokePath(tabShape(r, false), 0.5, s.RGBA(0, 0, 0, 0.106))
			}
		}
	})
	row.DrawOver(func(p *ui.Painter, r ui.Rect) {
		if row.FocusVisible() {
			p.FocusRing(tabInside(r), 8)
		}
	})
	ui.Effect(func() {
		unseparated()
		hover.Get()
		row.FocusVisible()
		row.Repaint()
	})
	row.ContextMenu(func(m *ui.Menu) {
		a.repositoryMenu(m, t.repo)
		if len(w.tabs) > 1 {
			m.Separator()
			m.Item("Close Tab").OnClick(func() { w.close(i) })
			m.Item("Close Other Tabs").OnClick(func() { w.closeOthers(i) })
		}
	})
	row.Children(func() {
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Height(tabH), s.Padding(0, 4, 0, 10), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.DynamicOn(live(func() bool { return w.isFavorite(t.repo) }), func(favorite bool) {
				icon, color := iconRepo, pal.textFaint
				if favorite {
					icon, color = iconStarFilled, pal.attention
				}
				ui.Icon(icon).Style(s.Width(13), s.Height(13), s.TextColor(color), s.NoShrink(true))
			})
			ui.Text(live(func() string { return w.shortLabel(t.repo, w.tabRepos()) })).
				Style(s.FontSize(12.5), s.FontWeight(600), s.SingleLine(true), s.Shrink(1), s.MinWidth(0), s.TextColor(either(on, pal.text, pal.textMuted))).TruncateMiddle()
		})
		ui.ButtonBase().Hidden(live(func() bool { return len(w.tabs) == 1 })).PassThrough(live(func() bool { return !lit() })).Label("Close tab").Tooltip(live(func() string { return "Close tab" + a.hint("tab.close") })).OnClick(func() { w.close(i) }).
			Style(s.Width(20), s.Height(20), s.Radius(10), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				s.TextColor(pal.textMuted), s.Background(s.Transparent), s.Hover(s.Background(pal.rowHover)), eased,
				s.Invisible(live(func() bool { return !lit() }))).
			Children(func() { ui.Icon(iconX).Style(s.Width(12), s.Height(12)) })
	})
}

// tabInside is where a tab's hover and focus show: the tab less its feet.
func tabInside(r ui.Rect) ui.Rect {
	return ui.Rect{X: r.X + tabFlare - 2, Y: r.Y + 3, W: r.W - 2*tabFlare + 4, H: r.H - 8}
}

// tabShape is the outline of the tab shown in r: rounded on top, its feet
// curving out to r's bottom corners. Filled, it closes two pixels below r to
// cover the card's edge and its inner shadow; as an edge, it stays open there.
func tabShape(r ui.Rect, filled bool) *ui.Path {
	f := float32(tabFlare)
	x0, x1, y0, yb := r.X, r.X+r.W, r.Y, r.Y+r.H
	p := (&ui.Path{}).MoveTo(x0, yb).
		QuadTo(x0+f, yb, x0+f, yb-f).
		LineTo(x0+f, y0+f).
		QuadTo(x0+f, y0, x0+2*f, y0).
		LineTo(x1-2*f, y0).
		QuadTo(x1-f, y0, x1-f, y0+f).
		LineTo(x1-f, yb-f).
		QuadTo(x1-f, yb, x1, yb)
	if filled {
		p.LineTo(x1, yb+2).LineTo(x0, yb+2).Close()
	}
	return p
}

func (a *App) begin() {
	if a.begun {
		return
	}
	a.begun = true
	a.startFetch(false)
	a.startOpenCounts()
}

// retire closes a tab: its reads stop and none start, its drafts stay for
// the repository's next tab, and its writes finish on their own.
func (a *App) retire() {
	a.closed, a.loading = true, false
	a.reads.cancel()
}

// tabsKey names the repositories open in tabs, for the palette's cache.
func (a *App) tabsKey() string {
	if len(a.ws.tabs) == 1 {
		return a.ws.tabs[0].repo.Owner + "/" + a.ws.tabs[0].repo.Name
	}
	var b strings.Builder
	for _, t := range a.ws.tabs {
		b.WriteString(t.repo.lower())
		b.WriteByte(' ')
	}
	return b.String()
}
