package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	cmdpal "github.com/egoist/mygo/ui/command"
)

// The command palette (⌘K): the commands of what is shown, the loaded pull
// requests or issues, and the files of a diff, found by typing.

type paletteMode int

const (
	paletteCommands paletteMode = iota
	paletteRepositories
)

type paletteState struct {
	cmdpal.State
	mode paletteMode
	// newTab opens the repository chosen in a tab of its own.
	newTab bool
	// items are kept while what they are made from stays the same, as the
	// palette builds on every frame.
	itemsKey paletteKey
	items    []cmdpal.Item
	runs     map[string]func()
}

// paletteKey is everything the palette's items are made from.
type paletteKey struct {
	mode                      paletteMode
	query                     string
	repo                      Repository
	kind                      ItemKind
	state                     string
	activeIssue, diffLayout   int
	diffVisible               bool
	diffVersion               int
	issues                    *Issue
	issueCount                int
	recent, account, favorite *Repository
	recentCount, accountCount int
	favoriteCount             int
	accountError              string
	tabs                      string
}

type paletteItem struct {
	cmdpal.Item
	run func()
}

func (a *App) togglePalette() {
	a.pal.Open = !a.pal.Open || a.pal.mode != paletteCommands
	a.pal.mode, a.pal.newTab, a.pal.items = paletteCommands, false, nil
}

// typedRepository is the repository the query names, as owner/repo or a
// GitHub URL, if it names one.
func typedRepository(query string) (Repository, bool) {
	query = strings.TrimSpace(query)
	if r, err := parseRepository(strings.TrimSuffix(query, "/")); err == nil {
		return r, true
	}
	if d, err := parseGithubDestination(query); err == nil {
		return d.Repo, true
	}
	return Repository{}, false
}

// typed is an item made from the query itself, which ranks first as the
// query is its keywords.
func (a *App) typed(id, title, detail string, run func()) paletteItem {
	return paletteItem{cmdpal.Item{ID: id, Title: title, Detail: detail, Keywords: strings.TrimSpace(a.pal.Query)}, run}
}

func (a *App) repositoryItems() []paletteItem {
	var items []paletteItem
	seen := map[string]bool{}
	if r, ok := typedRepository(a.pal.Query); ok {
		seen[r.lower()] = true
		items = append(items, a.typed("typed-repo", "Open "+r.String(), "", func() { a.switchRepository(r) }))
	}
	add := func(group string, r Repository) {
		if seen[r.lower()] {
			return
		}
		seen[r.lower()] = true
		detail := group
		switch {
		case r.lower() == a.repo.lower():
			detail += " · open now"
		case a.ws.find(r) >= 0:
			detail += " · open in a tab"
		}
		items = append(items, paletteItem{cmdpal.Item{ID: "repo:" + r.lower(), Title: r.String(), Detail: detail,
			Keywords: r.Owner + " " + r.Name}, func() { a.switchRepository(r) }})
	}
	for _, r := range a.ws.favorites {
		add("Favorite", r)
	}
	for _, r := range a.ws.recentRepos {
		add("Recent", r)
	}
	for _, r := range a.ws.accountRepos {
		add("Your repository", r)
	}
	if a.ws.accountRepos == nil {
		message := "Loading your repositories…"
		if a.ws.accountReposError != "" {
			message = "Could not load your repositories: " + a.ws.accountReposError
		}
		loading := a.typed("loading", message, "", nil)
		loading.Disabled = true
		items = append(items, loading)
	}
	return items
}

func (a *App) paletteItems() []paletteItem {
	if a.pal.mode == paletteRepositories {
		return a.repositoryItems()
	}
	var items []paletteItem
	if n, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(a.pal.Query), "#")); err == nil && n > 0 {
		items = append(items, a.typed("typed-number", fmt.Sprintf("Open #%d", n), a.repo.String(), func() { a.openNumber(n) }))
	}
	if r, ok := typedRepository(a.pal.Query); ok && strings.Contains(a.pal.Query, "/") {
		items = append(items, a.typed("typed-repo", "Open repository "+r.String(), "", func() { a.switchRepository(r) }))
	}
	for _, cmd := range commands {
		if cmd.unlisted || !cmd.enabled(a) {
			continue
		}
		var shortcut cmdpal.Shortcut
		if keys := a.bindings(cmd); len(keys) > 0 {
			shortcut = cmdpal.Shortcut{Mods: keys[0].Mods, Key: keys[0].Key}
		}
		items = append(items, paletteItem{cmdpal.Item{ID: "cmd:" + cmd.id, Title: cmd.titleFor(a), Keywords: cmd.words,
			Shortcut: shortcut}, func() { cmd.run(a) }})
	}
	if a.diffVisible {
		for i, f := range a.diffFiles {
			dir, name := splitPath(f.name)
			items = append(items, paletteItem{cmdpal.Item{ID: "file:" + f.name, Title: name, Detail: dir, Keywords: f.name},
				func() { a.revealFile(i) }})
		}
	}
	seen := map[int]bool{}
	for _, issue := range a.issues {
		number := issue.Number
		if seen[number] {
			continue
		}
		seen[number] = true
		items = append(items, paletteItem{cmdpal.Item{ID: "item:" + strconv.Itoa(number), Title: issue.Title,
			Detail:   fmt.Sprintf("#%d · %s", number, authorName(issue.Author)),
			Keywords: strconv.Itoa(number) + " " + issue.Author}, func() { a.openIssue(number) }})
	}
	return items
}

func splitPath(p string) (dir, name string) {
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[:i], p[i+1:]
	}
	return "", p
}

// openNumber opens a pull request or issue by its number, asking GitHub
// which it is unless it is known.
func (a *App) openNumber(n int) {
	if kind, ok := a.knownReferenceKind(n); ok {
		a.openReference(n, kind)
		return
	}
	a.lookUpReference(n)
}

func (a *App) paletteCommands() []cmdpal.Item {
	key := paletteKey{mode: a.pal.mode, query: a.pal.Query, repo: a.repo, kind: a.kind, state: a.state,
		activeIssue: a.activeIssue, diffLayout: a.ws.diffLayout, diffVisible: a.diffVisible, diffVersion: a.diffVersion,
		issues: sliceID(a.issues), issueCount: len(a.issues), recent: sliceID(a.ws.recentRepos), recentCount: len(a.ws.recentRepos),
		account: sliceID(a.ws.accountRepos), accountCount: len(a.ws.accountRepos), accountError: a.ws.accountReposError,
		favorite: sliceID(a.ws.favorites), favoriteCount: len(a.ws.favorites), tabs: a.tabsKey()}
	if a.pal.items != nil && a.pal.itemsKey == key {
		return a.pal.items
	}
	items := a.paletteItems()
	a.pal.itemsKey, a.pal.items, a.pal.runs = key, make([]cmdpal.Item, len(items)), make(map[string]func(), len(items))
	for i, it := range items {
		a.pal.items[i], a.pal.runs[it.ID] = it.Item, it.run
	}
	return a.pal.items
}

// paletteTheme marks the row chosen with a tint, as the rows of the list
// are, rather than the accent's solid fill.
func paletteTheme(c *ui.Context, pal *palette) *ui.Theme {
	t := *c.Theme()
	t.Accent, t.AccentText = t.Accent.Alpha(0.14), pal.text
	return &t
}

func (a *App) paletteView(c *ui.Context, pal *palette) {
	a.pal.Width, a.pal.Height = 620, 400
	switch {
	case a.pal.mode == paletteRepositories && a.pal.newTab:
		a.pal.Label, a.pal.Placeholder = "Open repository in a new tab", "Type owner/repo or a GitHub URL for a new tab, or choose one"
	case a.pal.mode == paletteRepositories:
		a.pal.Label, a.pal.Placeholder = "Switch repository", "Type owner/repo or a GitHub URL, or choose one"
	default:
		a.pal.Label, a.pal.Placeholder = "Search commands, pull requests and files", "Search commands, "+a.kind.Plural()+", files… or type a #number"
	}
	a.pal.EmptyText = "Nothing matches."
	var items []cmdpal.Item
	if a.pal.Open {
		items = a.paletteCommands()
	}
	var id string
	var chosen bool
	ui.Themed(c, paletteTheme(c, pal)).Width(0).Height(0).Children(func() {
		id, chosen = cmdpal.Palette(c, &a.pal.State, items)
	})
	if run := a.pal.runs[id]; chosen && run != nil {
		run()
	}
}
