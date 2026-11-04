package main

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"
)

// The command palette (⌘K): the commands of what is shown, the loaded pull
// requests or issues, and the files of a diff, found by typing.

type paletteMode int

const (
	paletteCommands paletteMode = iota
	paletteRepositories
)

type paletteState struct {
	open bool
	mode paletteMode
	// newTab opens the repository chosen in a tab of its own.
	newTab bool
	query  string
	index  int
	reveal bool
	scroll ui.ScrollState
	// matches are kept while what they are made from stays the same, as the
	// palette builds on every frame of its rows' animations.
	matchesKey paletteKey
	matches    []paletteItem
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
	tabs                      string
}

const (
	// paletteShownItems is how many loaded items or files show before typing.
	paletteShownItems = 30
	// paletteMaxMatches bounds the rows a query builds.
	paletteMaxMatches = 100
)

type paletteGroup int

const (
	groupTop paletteGroup = iota
	groupCommand
	groupFile
	groupItem
	groupFavorite
	groupRecent
	groupAccount
)

type paletteItem struct {
	group  paletteGroup
	icon   *ui.SVG
	color  ui.Color
	title  string
	detail string
	keys   string
	words  string
	run    func()
	score  int
}

func (a *App) togglePalette() {
	a.pal.open = !a.pal.open || a.pal.mode != paletteCommands
	a.pal.mode, a.pal.newTab = paletteCommands, false
	a.pal.query, a.pal.index, a.pal.reveal = "", 0, true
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

func (a *App) repositoryItems() []paletteItem {
	var items []paletteItem
	seen := map[string]bool{}
	if r, ok := typedRepository(a.pal.query); ok {
		seen[r.lower()] = true
		items = append(items, paletteItem{group: groupTop, icon: iconRepo, title: "Open " + r.String(), run: func() { a.switchRepository(r) }})
	}
	add := func(group paletteGroup, r Repository) {
		if seen[r.lower()] {
			return
		}
		seen[r.lower()] = true
		detail := ""
		switch {
		case r.lower() == a.repo.lower():
			detail = "open now"
		case a.ws != nil && a.ws.find(r) >= 0:
			detail = "open in a tab"
		}
		items = append(items, paletteItem{group: group, icon: iconRepo, title: r.String(), detail: detail,
			words: r.Owner + " " + r.Name, run: func() { a.switchRepository(r) }})
	}
	for _, r := range a.favorites() {
		add(groupFavorite, r)
	}
	for _, r := range a.recentRepos {
		add(groupRecent, r)
	}
	for _, r := range a.accountRepos {
		add(groupAccount, r)
	}
	return items
}

func (a *App) paletteItems() []paletteItem {
	if a.pal.mode == paletteRepositories {
		return a.repositoryItems()
	}
	var items []paletteItem
	command := func(title, keys, words string, svg *ui.SVG, run func()) {
		items = append(items, paletteItem{group: groupCommand, icon: svg, title: title, keys: keys, words: words, run: run})
	}
	if n, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(a.pal.query), "#")); err == nil && n > 0 {
		items = append(items, paletteItem{group: groupTop, icon: iconHash, title: fmt.Sprintf("Open #%d", n), detail: a.repo.String(),
			run: func() { a.openNumber(n) }})
	}
	command("Pull requests", "⌘1", "prs pulls", iconPROpen, func() { a.selectKind(KindPRs) })
	command("Issues", "⌘2", "", iconIssueOpen, func() { a.selectKind(KindIssues) })
	if a.activeIssue == 0 {
		other, title := "CLOSED", "Show closed "+a.kind.Plural()
		if a.state == "CLOSED" {
			other, title = "OPEN", "Show open "+a.kind.Plural()
		}
		command(title, "", "state", iconFilter, func() { a.selectState(other) })
		command("Filter "+a.kind.Plural(), "⌘F", "search find", iconSearch, func() { a.searchHandle.Focus() })
	}
	if r, ok := typedRepository(a.pal.query); ok && strings.Contains(a.pal.query, "/") {
		items = append(items, paletteItem{group: groupTop, icon: iconRepo, title: "Open repository " + r.String(), run: func() { a.switchRepository(r) }})
	}
	command("Go to pull request…", "⌘G", "open number", iconHash, a.showOpenPR)
	command("Switch repository…", "⌘O", "repo open change project", iconRepo, a.openRepositoryPicker)
	if a.ws != nil {
		command("New tab…", "⌘T", "repository open add", iconPlus, a.ws.newTab)
		if a.isFavorite(a.repo) {
			command("Remove "+a.repo.String()+" from favorites", "", "star unstar favourite", iconStar, func() { a.ws.toggleFavorite(a.repo) })
		} else {
			command("Add "+a.repo.String()+" to favorites", "", "star favourite pin", iconStarFilled, func() { a.ws.toggleFavorite(a.repo) })
		}
		if len(a.ws.tabs) > 1 {
			command("Close tab", "⌘W", "repository remove", iconX, func() { a.ws.close(a.ws.active) })
			command("Next tab", "⌃⇥", "repository switch", iconRepo, func() { a.ws.step(1) })
			command("Previous tab", "⌃⇧⇥", "repository switch", iconRepo, func() { a.ws.step(-1) })
		}
	}
	if a.activeIssue > 0 {
		target := a.detail.Issue.githubURL(a.repo)
		if a.kind == KindPRs {
			if a.diffVisible {
				command("Conversation", "", "discussion comments", iconComment, a.closeDiff)
				layout, other := "Split diff", 1
				if a.diffLayout == 1 {
					layout, other = "Unified diff", 0
				}
				command(layout, "", "layout side by side", iconSplit, func() { a.diffLayout = other })
				command("Collapse all files", "", "fold", iconFold, func() { a.setAllFolded(true) })
				command("Expand all files", "", "unfold", iconUnfold, func() { a.setAllFolded(false) })
				command("Filter files", "⌘F", "search find", iconSearch, func() { a.diffFilterHandle.Focus() })
			} else {
				command("Files changed", "", "diff review changes", iconFile, a.showDiff)
			}
			command("Checks on GitHub", "", "ci actions", iconExternal, func() { openBrowser(target + "/checks") })
		}
		command("Open on GitHub", "", "browser web", iconExternal, func() { openBrowser(target) })
		command("Copy GitHub URL", "", "link clipboard", iconHash, func() { a.copyText(target) })
		command("Back to "+a.kind.Label(), "Esc", "list", iconBack, a.closeIssue)
	} else {
		command("Open "+a.repo.String()+" on GitHub", "", "browser web", iconExternal, func() { openBrowser("https://github.com/" + a.repo.String()) })
	}
	command("GitHub Actions runs", "", "ci workflows", iconExternal, func() { openBrowser("https://github.com/" + a.repo.String() + "/actions") })
	command("Refresh", "⌘R", "reload", iconRefresh, a.refresh)
	if a.diffVisible {
		for i, f := range a.diffFiles {
			dir, name := splitPath(f.name)
			_, color := statusLetter(f.status)
			items = append(items, paletteItem{group: groupFile, icon: iconFile, color: color, title: name, detail: dir,
				words: f.name, run: func() { a.revealFile(i) }})
		}
	}
	for _, issue := range a.issues {
		number := issue.Number
		items = append(items, paletteItem{group: groupItem, icon: statusIcon(issue), color: statusColor(issue),
			title: issue.Title, detail: fmt.Sprintf("#%d · %s", issue.Number, authorName(issue.Author)),
			words: strconv.Itoa(issue.Number) + " " + issue.Author, run: func() { a.openIssue(number) }})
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

// matches are the items for the query, best first, at most
// paletteMaxMatches; with no query, the commands, then the first files and
// loaded items.
func (a *App) paletteMatches() []paletteItem {
	key := paletteKey{mode: a.pal.mode, query: a.pal.query, repo: a.repo, kind: a.kind, state: a.state,
		activeIssue: a.activeIssue, diffLayout: a.diffLayout, diffVisible: a.diffVisible, diffVersion: a.diffVersion,
		issues: sliceID(a.issues), issueCount: len(a.issues), recent: sliceID(a.recentRepos), recentCount: len(a.recentRepos),
		account: sliceID(a.accountRepos), accountCount: len(a.accountRepos),
		favorite: sliceID(a.favorites()), favoriteCount: len(a.favorites()), tabs: a.tabsKey()}
	if a.pal.matches != nil && a.pal.matchesKey == key {
		return a.pal.matches
	}
	a.pal.matchesKey, a.pal.matches = key, a.scorePalette()
	return a.pal.matches
}

func (a *App) scorePalette() []paletteItem {
	query := strings.TrimSpace(a.pal.query)
	items := []paletteItem{}
	shown := map[paletteGroup]int{}
	for _, it := range a.paletteItems() {
		score := fuzzy(query, it.title+" "+it.detail)
		score = max(score, keywords(query, it.words))
		if t := fuzzy(query, it.title); t >= 0 {
			score = max(score, t+50)
		}
		if it.group == groupTop {
			score = math.MaxInt32
		}
		if score < 0 {
			continue
		}
		if query == "" && (it.group == groupItem || it.group == groupFile) {
			if shown[it.group] >= paletteShownItems {
				continue
			}
			shown[it.group]++
		}
		it.score = score
		items = append(items, it)
	}
	if query != "" {
		slices.SortStableFunc(items, func(x, y paletteItem) int { return y.score - x.score })
		items = items[:min(len(items), paletteMaxMatches)]
	}
	return items
}

var groupTitles = map[paletteGroup]string{groupCommand: "Commands", groupFile: "Files", groupItem: "",
	groupFavorite: "Favorites", groupRecent: "Recent", groupAccount: "Your repositories"}

func (a *App) paletteView(c *ui.Context, pal *palette) {
	if !a.pal.open {
		return
	}
	items := a.paletteMatches()
	a.pal.index = min(max(a.pal.index, 0), max(len(items)-1, 0))
	var chosen func()
	ui.DialogBase(c.Key("palette"), &a.pal.open, func(backdrop, panel ui.Element) {
		overlay := ui.RGBA(10, 10, 30, 0.12)
		popover := ui.Hex("#ffffff")
		if pal.dark {
			overlay, popover = ui.RGBA(0, 0, 0, 0.35), ui.Hex("#26262b")
		}
		backdrop.Background(overlay).Justify(ui.Start).Padding(84, 0, 0, 0)
		panel.Width(620).MaxHeight(480).Radius(14).Background(popover).Border(1, pal.divider).
			Shadow(0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.12)).Shadow(0, 16, 40, 0, ui.RGBA(20, 20, 40, 0.22)).Clip().Label("Command palette")
		ui.Row(c).Height(50).Shrink(0).Padding(0, 16).Gap(10).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(pal.divider).Children(func() {
			ui.Icon(c, iconSearch).Size(16, 16).TextColor(pal.textMuted)
			label, placeholder := "Search commands, pull requests and files", "Search commands, "+a.kind.Plural()+", files… or type a #number"
			switch {
			case a.pal.mode == paletteRepositories && a.pal.newTab:
				label, placeholder = "Open repository in a new tab", "Type owner/repo or a GitHub URL for a new tab, or choose one"
			case a.pal.mode == paletteRepositories:
				label, placeholder = "Switch repository", "Type owner/repo or a GitHub URL, or choose one"
			}
			in := ui.TextInputBase(c.Key(fmt.Sprintf("q%d", a.pal.mode)), &a.pal.query).Grow(1).FontSize(15).Label(label).
				Placeholder(placeholder).AutoFocus()
			if in.Changed() {
				a.pal.index, a.pal.reveal = 0, true
			}
			if c.Shortcut(0, ui.KeyDown) || c.Shortcut(ui.Ctrl, ui.KeyN) {
				a.pal.index, a.pal.reveal = min(a.pal.index+1, len(items)-1), true
			}
			if c.Shortcut(0, ui.KeyUp) || c.Shortcut(ui.Ctrl, ui.KeyP) {
				a.pal.index, a.pal.reveal = max(a.pal.index-1, 0), true
			}
			if (in.Submitted() || c.Shortcut(0, ui.KeyEnter)) && len(items) > 0 {
				chosen = items[a.pal.index].run
			}
		})
		reveal := a.pal.reveal
		a.pal.reveal = false
		ui.Scroll(c.Key("results")).Grow(1).MinHeight(0).Padding(6).TrackScroll(&a.pal.scroll).Children(func() {
			if len(items) == 0 {
				ui.Text(c, "Nothing matches.").FontSize(13).TextColor(pal.textFaint).Padding(12)
			}
			if a.pal.mode == paletteRepositories && a.accountRepos == nil {
				defer func() {
					message := "Loading your repositories…"
					if a.accountReposError != "" {
						message = "Could not load your repositories: " + a.accountReposError
					}
					ui.Text(c, message).FontSize(12).TextColor(pal.textFaint).Padding(10)
				}()
			}
			last := groupTop
			for i, it := range items {
				if a.pal.query == "" && it.group != last && it.group != groupTop {
					title := groupTitles[it.group]
					if it.group == groupItem {
						title = a.kind.Label()
					}
					ui.Text(c, title).FontSize(11.5).FontWeight(600).TextColor(pal.textFaint).Padding(10, 10, 4, 10)
				}
				last = it.group
				row := ui.Row(c.Key(i)).Height(36).Padding(0, 10).Gap(10).AlignItems(ui.Center).Radius(8).Cursor(ui.CursorPointer)
				bg := ui.Transparent
				switch {
				case i == a.pal.index:
					bg = c.Theme().Accent.Alpha(0.14)
					if reveal {
						row.ScrollIntoView()
					}
				case row.Hovered():
					bg = pal.rowHover
				}
				row.Background(row.AnimateColor("bg", bg, quick))
				run := it.run
				if row.Clicked() {
					chosen = run
				}
				row.Children(func() {
					color := it.color
					if color == (ui.Color{}) {
						color = pal.textMuted
					}
					ui.Icon(c, it.icon).Size(15, 15).TextColor(color).Shrink(0)
					ui.Text(c, it.title).FontSize(13.5).TextColor(pal.text).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0).MaxWidth(380)
					ui.Text(c, it.detail).FontSize(12.5).TextColor(pal.textFaint).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
					if it.keys != "" {
						ui.Text(c, it.keys).FontSize(11).TextColor(pal.textMuted).Padding(1, 6).Radius(4).Background(pal.chip).SingleLine().Shrink(0)
					}
				})
			}
		})
	})
	if chosen != nil {
		a.pal.open = false
		chosen()
	}
}

// fuzzy scores how well query's letters appear in s in order, more for
// runs and starts of words; -1 when they do not.
func fuzzy(query, s string) int {
	if query == "" {
		return 0
	}
	q := []rune(strings.ToLower(query))
	r := []rune(strings.ToLower(s))
	score, qi, run := 0, 0, 0
	for i := 0; i < len(r) && qi < len(q); i++ {
		for qi < len(q) && q[qi] == ' ' {
			qi++
		}
		if qi == len(q) {
			break
		}
		if r[i] == q[qi] {
			bonus := 1
			if i == 0 || !unicode.IsLetter(r[i-1]) && !unicode.IsDigit(r[i-1]) {
				bonus += 6
			}
			run++
			score += bonus + run*2
			qi++
		} else {
			run = 0
		}
	}
	if qi < len(q) {
		return -1
	}
	return score*10 - len(r)
}

// keywords scores how well query finds words: each of its terms the start
// of one.
func keywords(query, words string) int {
	terms := strings.Fields(strings.ToLower(query))
	if len(terms) == 0 {
		return -1
	}
	score := 0
	for _, t := range terms {
		best := -1
		for _, w := range strings.Fields(strings.ToLower(words)) {
			if strings.HasPrefix(w, t) {
				best = max(best, fuzzy(t, w))
			}
		}
		if best < 0 {
			return -1
		}
		score += best
	}
	return score
}
