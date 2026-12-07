package main

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

// welcomeState is the window before any tab, as at the first launch: a
// repository to open, typed or chosen from the recent and the account's.
type welcomeState struct {
	query  string
	index  int
	reveal bool
	err    string
	scroll ui.ScrollState
}

// welcomeChoices are the repositories offered, filtered by the query: the
// typed one first, then the recent and the account's, without repeats.
func (w *Workspace) welcomeChoices() []Repository {
	query := strings.TrimSpace(w.welcome.query)
	var out []Repository
	seen := map[string]bool{}
	add := func(r Repository) {
		if !seen[r.lower()] {
			seen[r.lower()] = true
			out = append(out, r)
		}
	}
	if r, ok := typedRepository(query); ok && strings.Contains(query, "/") {
		add(r)
	}
	for _, list := range [][]Repository{w.favorites, w.recentRepos, w.accountRepos} {
		for _, r := range list {
			if query == "" || fuzzy(query, r.String()) >= 0 {
				add(r)
			}
		}
	}
	return out
}

// openFromWelcome opens what was typed, a repository or any GitHub address
// in one, else the choice highlighted.
func (w *Workspace) openFromWelcome(choices []Repository) {
	query := strings.TrimSpace(w.welcome.query)
	if d, err := parseGithubDestination(query); err == nil && strings.Contains(query, "://") {
		w.welcome = welcomeState{}
		w.show(d.Repo, d.Kind).openDestination(d)
		return
	}
	if len(choices) == 0 {
		w.welcome.err = "Type a repository as owner/repo, or a GitHub URL."
		return
	}
	w.openWelcomeChoice(choices[min(w.welcome.index, len(choices)-1)])
}

func (w *Workspace) openWelcomeChoice(r Repository) {
	w.welcome = welcomeState{}
	w.show(r, KindPRs)
}

func (w *Workspace) welcomeView(c *ui.Context) {
	pal := paletteFor(c)
	choices := w.welcomeChoices()
	w.welcome.index = min(max(w.welcome.index, 0), max(len(choices)-1, 0))
	row := ui.Row(c).Fill().AlignItems(ui.Center).Justify(ui.Center).DragWindow()
	backdrop(c, row, pal)
	row.Children(func() {
		card := paned(ui.Column(c).Width(560).Height(520).Radius(cardRadius).Background(pal.card), pal).Clip()
		card.Children(func() {
			ui.Column(c).Padding(28, 28, 16, 28).Gap(6).Shrink(0).Children(func() {
				ui.Text(c, "Open a repository").FontSize(20).FontWeight(650).TextColor(pal.text)
				ui.Text(c, "Browse its pull requests and issues with your gh account.").
					FontSize(13).TextColor(pal.textMuted)
			})
			ui.Row(c).Height(44).Shrink(0).Margin(0, 28, 0, 28).Padding(0, 12).Gap(10).Radius(10).AlignItems(ui.Center).
				Background(pal.chip).Children(func() {
				ui.Icon(c, iconSearch).Size(15, 15).TextColor(pal.textMuted)
				in := ui.TextInputBase(c.Key("welcome_query"), &w.welcome.query).Grow(1).FontSize(14).
					Label("Repository").Placeholder("owner/repo or a GitHub URL").AutoFocus()
				in.OnChange(func() { w.welcome.index, w.welcome.reveal, w.welcome.err = 0, true, "" })
				down := func() { w.welcome.index, w.welcome.reveal = min(w.welcome.index+1, len(choices)-1), true }
				up := func() { w.welcome.index, w.welcome.reveal = max(w.welcome.index-1, 0), true }
				in.OnShortcut(0, ui.KeyDown, down).OnShortcut(ui.Ctrl, ui.KeyN, down)
				in.OnShortcut(0, ui.KeyUp, up).OnShortcut(ui.Ctrl, ui.KeyP, up)
				in.OnSubmit(func() { w.openFromWelcome(choices) })
			})
			if w.welcome.err != "" {
				ui.Text(c, w.welcome.err).FontSize(12).TextColor(pal.delText).Padding(8, 28, 0, 28)
			}
			reveal := w.welcome.reveal
			w.welcome.reveal = false
			ui.Scroll(c.Key("welcome_results")).Grow(1).MinHeight(0).Padding(12, 22, 16, 22).TrackScroll(&w.welcome.scroll).Children(func() {
				for i, r := range choices {
					w.welcomeRow(c, pal, i, r, reveal)
				}
				switch {
				case w.accountReposError != "":
					ui.Text(c, "Could not load your repositories: "+w.accountReposError).FontSize(12).TextColor(pal.textFaint).Padding(10)
				case w.accountRepos == nil:
					ui.Text(c, "Loading your repositories…").FontSize(12).TextColor(pal.textFaint).Padding(10)
				case len(choices) == 0:
					ui.Text(c, "Nothing matches. Press Return to open what you typed.").FontSize(12).TextColor(pal.textFaint).Padding(10)
				}
			})
		})
	})
}

func (w *Workspace) welcomeRow(c *ui.Context, pal *palette, i int, r Repository, reveal bool) {
	row := ui.Row(c.Key(r.lower())).Height(36).Padding(0, 10).Gap(10).AlignItems(ui.Center).Radius(8).
		Cursor(ui.CursorPointer).Label("Open " + r.String())
	bg := ui.Transparent
	switch {
	case i == w.welcome.index:
		bg = c.Theme().Accent.Alpha(0.14)
		if reveal {
			row.ScrollIntoView()
		}
	case row.Hovered():
		bg = pal.rowHover
	}
	row.Background(row.AnimateColor("bg", bg, quick))
	row.OnClick(func() { w.openWelcomeChoice(r) })
	row.Children(func() {
		icon, color := iconRepo, pal.textMuted
		if w.isFavorite(r) {
			icon, color = iconStarFilled, pal.attention
		}
		ui.Icon(c, icon).Size(15, 15).TextColor(color).Shrink(0)
		ui.Row(c).Shrink(1).MinWidth(0).Children(func() {
			ui.Text(c, r.Owner+"/").FontSize(13.5).TextColor(pal.textMuted).SingleLine().Shrink(1).MinWidth(0)
			ui.Text(c, r.Name).FontSize(13.5).FontWeight(600).TextColor(pal.text).SingleLine().Shrink(0)
		})
	})
}
