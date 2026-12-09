package main

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// welcomeState is the window before any tab, as at the first launch: a
// repository to open, typed or chosen from the recent and the account's.
type welcomeState struct {
	query  string
	index  int
	reveal bool
	err    string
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

func (w *Workspace) welcomeView() {
	pal := paletteFor()
	choices := ui.NewMemoFunc(live(w.welcomeChoices), slices.Equal)
	index := func() int { return min(max(w.welcome.index, 0), max(len(choices.Get())-1, 0)) }
	row := ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).DragWindow()
	backdrop(row, pal)
	row.Children(func() {
		ui.Column().Style(s.Width(560), s.Height(520), s.Radius(cardRadius), s.Background(pal.card), paned(pal), s.Overflow(s.Clip)).Children(func() {
			ui.Column().Style(s.Padding(28, 28, 16, 28), s.Gap(6), s.NoShrink(true)).Children(func() {
				ui.Text("Open a repository").Style(s.FontSize(20), s.FontWeight(650), s.TextColor(pal.text))
				ui.Text("Browse its pull requests and issues with your gh account.").
					Style(s.FontSize(13), s.TextColor(pal.textMuted))
			})
			ui.Row().Style(s.Height(44), s.NoShrink(true), s.Margin(0, 28, 0, 28), s.Padding(0, 12), s.Gap(10), s.Radius(10), s.Align(s.Center), s.Background(pal.chip)).Children(func() {
				ui.Icon(iconSearch).Style(s.Width(15), s.Height(15), s.TextColor(pal.textMuted))
				query := bindText(&w.welcome.query)
				in := ui.TextInputBase(query).Placeholder("owner/repo or a GitHub URL")
				in.OnChange(func() {
					w.welcome.query = query.Peek()
					w.welcome.index, w.welcome.reveal, w.welcome.err = 0, true, ""
				})
				down := func() { w.welcome.index, w.welcome.reveal = min(index()+1, len(choices.Peek())-1), true }
				up := func() { w.welcome.index, w.welcome.reveal = max(index()-1, 0), true }
				in.OnSubmit(func() {
					w.welcome.query = query.Peek()
					w.openFromWelcome(w.welcomeChoices())
				})
				in.Label("Repository").AutoFocus().Style(s.Grow(1), s.FontSize(14)).
					OnShortcut(0, ui.KeyDown, down).OnShortcut(ui.Ctrl, ui.KeyN, down).
					OnShortcut(0, ui.KeyUp, up).OnShortcut(ui.Ctrl, ui.KeyP, up)
			})
			when(func() bool { return w.welcome.err != "" }, func() {
				ui.Text(live(func() string { return w.welcome.err })).Style(s.FontSize(12), s.TextColor(pal.delText), s.Padding(8, 28, 0, 28))
			})
			ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(12, 22, 16, 22)).Children(func() {
				ui.For(choices, Repository.lower, func(r Repository) {
					w.welcomeRow(pal, r, func() bool {
						return index() < len(choices.Get()) && choices.Get()[index()].lower() == r.lower()
					})
				})
				ui.Text(live(func() string {
					switch {
					case w.accountReposError != "":
						return "Could not load your repositories: " + w.accountReposError
					case w.accountRepos == nil:
						return "Loading your repositories…"
					case len(choices.Get()) == 0:
						return "Nothing matches. Press Return to open what you typed."
					}
					return ""
				})).Hidden(live(func() bool { return w.accountReposError == "" && w.accountRepos != nil && len(choices.Get()) > 0 })).
					Style(s.FontSize(12), s.TextColor(pal.textFaint), s.Padding(10))
			})
		})
	})
}

func (w *Workspace) welcomeRow(pal *palette, r Repository, current func() bool) {
	row := ui.Row().Label("Open "+r.String()).Style(s.Height(36), s.Padding(0, 10), s.Gap(10), s.Align(s.Center), s.Radius(8), s.Cursor(s.CursorPointer),
		s.Background(func() s.Color { return either(current(), s.Palette.Accent.Alpha(0.14), s.Transparent) }),
		s.When(func() bool { return !current() }, s.Hover(s.Background(pal.rowHover))), eased)
	ui.Watch(live(func() bool { return current() && w.welcome.reveal }), func(reveal, _ bool) {
		if reveal {
			row.ScrollIntoView(ui.ScrollIntoViewOptions{})
			w.welcome.reveal = false
		}
	})
	row.OnClick(func() { w.openWelcomeChoice(r) })
	row.Children(func() {
		on(func() bool { return w.isFavorite(r) }, func(favorite bool) {
			icon, color := iconRepo, pal.textMuted
			if favorite {
				icon, color = iconStarFilled, pal.attention
			}
			ui.Icon(icon).Style(s.Width(15), s.Height(15), s.TextColor(color), s.NoShrink(true))
		})
		ui.Row().Style(s.Shrink(1), s.MinWidth(0)).Children(func() {
			ui.Text(r.Owner+"/").Style(s.FontSize(13.5), s.TextColor(pal.textMuted), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
			ui.Text(r.Name).Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(pal.text), s.SingleLine(true), s.NoShrink(true))
		})
	})
}
