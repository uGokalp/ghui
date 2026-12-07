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
	baseKey    paletteKey
	baseItems  []paletteItem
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
	aliasVersion              int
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

type paletteRowKey struct {
	group         paletteGroup
	title, detail string
}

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
	a.pal.mode, a.pal.newTab, a.pal.matches, a.pal.baseItems = paletteCommands, false, nil, nil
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

func (a *App) currentPaletteBaseKey() paletteKey {
	return paletteKey{mode: a.pal.mode, repo: a.repo, kind: a.kind, state: a.state,
		activeIssue: a.activeIssue, diffLayout: a.ws.diffLayout, diffVisible: a.diffVisible, diffVersion: a.diffVersion,
		issues: sliceID(a.issues), issueCount: len(a.issues), recent: sliceID(a.ws.recentRepos), recentCount: len(a.ws.recentRepos),
		account: sliceID(a.ws.accountRepos), accountCount: len(a.ws.accountRepos),
		favorite: sliceID(a.ws.favorites), favoriteCount: len(a.ws.favorites), tabs: a.tabsKey(), aliasVersion: a.ws.aliasVersion}
}

func (a *App) staticRepositoryItems() []paletteItem {
	total := len(a.ws.favorites) + len(a.ws.recentRepos) + len(a.ws.accountRepos)
	items := make([]paletteItem, 0, total)
	seen := make(map[string]bool, total)
	hereLower := a.repo.lower()
	add := func(group paletteGroup, r Repository) {
		key := r.lower()
		if seen[key] {
			return
		}
		seen[key] = true
		detail := ""
		switch {
		case key == hereLower:
			detail = "open now"
		case a.ws.find(r) >= 0:
			detail = "open in a tab"
		}
		alias := a.ws.alias(r)
		if alias != "" {
			detail = strings.TrimSuffix(alias+" · "+detail, " · ")
		}
		items = append(items, paletteItem{group: group, icon: iconRepo, title: r.String(), detail: detail,
			words: r.Owner + " " + r.Name + " " + alias, run: func() { a.switchRepository(r) }})
	}
	for _, r := range a.ws.favorites {
		add(groupFavorite, r)
	}
	for _, r := range a.ws.recentRepos {
		add(groupRecent, r)
	}
	for _, r := range a.ws.accountRepos {
		add(groupAccount, r)
	}
	return items
}

func (a *App) staticCommandItems() []paletteItem {
	capHint := len(commands) + len(a.issues)
	if a.diffVisible {
		capHint += len(a.diffFiles)
	}
	items := make([]paletteItem, 0, capHint)
	for _, cmd := range commands {
		if cmd.unlisted || !cmd.enabled(a) {
			continue
		}
		cmd := cmd
		items = append(items, paletteItem{group: groupCommand, icon: cmd.icon, title: cmd.titleFor(a), keys: a.keysLabel(cmd),
			words: cmd.words, run: func() { cmd.run(a) }})
	}
	if a.diffVisible {
		for i, f := range a.diffFiles {
			i := i
			dir, name := splitPath(f.name)
			_, color := statusLetter(f.status)
			items = append(items, paletteItem{group: groupFile, icon: iconFile, color: color, title: name, detail: dir,
				words: f.name, run: func() { a.revealFile(i) }})
		}
	}
	for _, issue := range a.issues {
		number := issue.Number
		numStr := strconv.Itoa(number)
		items = append(items, paletteItem{group: groupItem, icon: statusIcon(issue), color: statusColor(issue),
			title: issue.Title, detail: "#" + numStr + " · " + authorName(issue.Author),
			words: numStr + " " + issue.Author, run: func() { a.openIssue(number) }})
	}
	return items
}

func (a *App) cachedStaticPaletteItems() []paletteItem {
	baseKey := a.currentPaletteBaseKey()
	if a.pal.baseItems != nil && a.pal.baseKey == baseKey {
		return a.pal.baseItems
	}
	var base []paletteItem
	if a.pal.mode == paletteRepositories {
		base = a.staticRepositoryItems()
	} else {
		base = a.staticCommandItems()
	}
	a.pal.baseKey, a.pal.baseItems = baseKey, base
	return base
}

func (a *App) repositoryItems() []paletteItem {
	base := a.staticRepositoryItems()
	r, ok := typedRepository(a.pal.query)
	if !ok {
		return base
	}
	topKey := r.lower()
	items := make([]paletteItem, 0, len(base)+1)
	items = append(items, paletteItem{group: groupTop, icon: iconRepo, title: "Open " + r.String(), run: func() { a.switchRepository(r) }})
	for _, it := range base {
		if !strings.EqualFold(it.title, topKey) {
			items = append(items, it)
		}
	}
	return items
}

func (a *App) topPaletteItems(query string) ([]paletteItem, string) {
	if a.pal.mode == paletteRepositories {
		if r, ok := typedRepository(query); ok {
			return []paletteItem{{group: groupTop, icon: iconRepo, title: "Open " + r.String(), run: func() { a.switchRepository(r) }}}, r.lower()
		}
		return nil, ""
	}
	var tops []paletteItem
	if n, err := strconv.Atoi(strings.TrimPrefix(query, "#")); err == nil && n > 0 {
		tops = append(tops, paletteItem{group: groupTop, icon: iconHash, title: "Open #" + strconv.Itoa(n), detail: a.repo.String(),
			run: func() { a.openNumber(n) }})
	}
	if r, ok := typedRepository(query); ok && strings.Contains(query, "/") {
		tops = append(tops, paletteItem{group: groupTop, icon: iconRepo, title: "Open repository " + r.String(), run: func() { a.switchRepository(r) }})
	}
	return tops, ""
}

func (a *App) paletteItems() []paletteItem {
	query := strings.TrimSpace(a.pal.query)
	base := a.cachedStaticPaletteItems()
	tops, skipRepo := a.topPaletteItems(query)
	if len(tops) == 0 {
		return base
	}
	items := make([]paletteItem, 0, len(tops)+len(base))
	items = append(items, tops...)
	for _, it := range base {
		if skipRepo != "" && strings.EqualFold(it.title, skipRepo) {
			continue
		}
		items = append(items, it)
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
	key := a.currentPaletteBaseKey()
	key.query = a.pal.query
	if a.pal.matches != nil && a.pal.matchesKey == key {
		return a.pal.matches
	}
	a.pal.matchesKey, a.pal.matches = key, a.scorePalette()
	return a.pal.matches
}

func (a *App) scorePalette() []paletteItem {
	query := strings.TrimSpace(a.pal.query)
	base := a.cachedStaticPaletteItems()
	if query == "" {
		items := make([]paletteItem, 0, min(len(base), len(commands)+2*paletteShownItems))
		var shownItems, shownFiles int
		for _, it := range base {
			switch it.group {
			case groupItem:
				if shownItems >= paletteShownItems {
					continue
				}
				shownItems++
			case groupFile:
				if shownFiles >= paletteShownItems {
					continue
				}
				shownFiles++
			}
			it.score = 0
			items = append(items, it)
		}
		return items
	}
	tops, skipRepo := a.topPaletteItems(query)
	items := make([]paletteItem, 0, min(len(base)+len(tops), 128))
	for _, it := range tops {
		it.score = math.MaxInt32
		items = append(items, it)
	}
	qLower := strings.ToLower(query)
	terms := strings.Fields(qLower)
	qASCII := isASCII(qLower)
	for _, it := range base {
		if skipRepo != "" && strings.EqualFold(it.title, skipRepo) {
			continue
		}
		score := fuzzyPairLower(qLower, qASCII, it.title, it.detail)
		score = max(score, keywordsLower(terms, qASCII, it.words))
		if t := fuzzySingleLower(qLower, qASCII, it.title); t >= 0 {
			score = max(score, t+50)
		}
		if score < 0 {
			continue
		}
		it.score = score
		items = append(items, it)
	}
	slices.SortStableFunc(items, func(x, y paletteItem) int { return y.score - x.score })
	items = items[:min(len(items), paletteMaxMatches)]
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
	choose := func(run func()) {
		a.pal.open = false
		run()
	}
	ui.DialogBase(c.Key("palette"), &a.pal.open, func(backdrop, panel ui.Element) {
		overlay := ui.RGBA(10, 10, 30, 0.22)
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
			in.OnChange(func() { a.pal.index, a.pal.reveal = 0, true })
			down := func() { a.pal.index, a.pal.reveal = min(a.pal.index+1, len(items)-1), true }
			up := func() { a.pal.index, a.pal.reveal = max(a.pal.index-1, 0), true }
			in.OnShortcut(0, ui.KeyDown, down).OnShortcut(ui.Ctrl, ui.KeyN, down)
			in.OnShortcut(0, ui.KeyUp, up).OnShortcut(ui.Ctrl, ui.KeyP, up)
			in.OnSubmit(func() {
				if len(items) > 0 {
					choose(items[a.pal.index].run)
				}
			})
		})
		reveal := a.pal.reveal
		a.pal.reveal = false
		ui.Scroll(c.Key("results")).Grow(1).MinHeight(0).Padding(6).TrackScroll(&a.pal.scroll).Children(func() {
			if len(items) == 0 {
				ui.Text(c, "Nothing matches.").FontSize(13).TextColor(pal.textFaint).Padding(12)
			}
			if a.pal.mode == paletteRepositories && a.ws.accountRepos == nil {
				defer func() {
					message := "Loading your repositories…"
					if a.ws.accountReposError != "" {
						message = "Could not load your repositories: " + a.ws.accountReposError
					}
					ui.Text(c, message).FontSize(12).TextColor(pal.textFaint).Padding(10)
				}()
			}
			names := make([]paletteRowKey, len(items))
			for i, it := range items {
				names[i] = paletteRowKey{it.group, it.title, it.detail}
			}
			keys := uniqueKeys(names)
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
				row := ui.Row(c.Key(keys[i])).Height(36).Padding(0, 10).Gap(10).AlignItems(ui.Center).Radius(8).Cursor(ui.CursorPointer)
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
				row.OnClick(func() { choose(run) })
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
}

func isASCIIAlphaNum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func fuzzySingleLower(qLower string, qASCII bool, s string) int {
	if qLower == "" {
		return 0
	}
	if !qASCII || !isASCII(s) {
		return fuzzyRunes(qLower, s)
	}
	score, qi, run := 0, 0, 0
	qn, sn := len(qLower), len(s)
	for i := 0; i < sn && qi < qn; i++ {
		for qi < qn && qLower[qi] == ' ' {
			qi++
		}
		if qi == qn {
			break
		}
		if asciiLower(s[i]) == qLower[qi] {
			bonus := 1
			if i == 0 || !isASCIIAlphaNum(s[i-1]) {
				bonus += 6
			}
			run++
			score += bonus + run*2
			qi++
		} else {
			run = 0
		}
	}
	for qi < qn && qLower[qi] == ' ' {
		qi++
	}
	if qi < qn {
		return -1
	}
	return score*10 - sn
}

// fuzzyPairLower scores qLower against a + " " + b without concatenating them.
func fuzzyPairLower(qLower string, qASCII bool, a, b string) int {
	if qLower == "" {
		return 0
	}
	if !qASCII || !isASCII(a) || !isASCII(b) {
		return fuzzyRunes(qLower, a+" "+b)
	}
	score, qi, run := 0, 0, 0
	qn, an, bn := len(qLower), len(a), len(b)
	totalLen := an + 1 + bn
	at := func(i int) byte {
		if i < an {
			return a[i]
		}
		if i == an {
			return ' '
		}
		return b[i-an-1]
	}
	for i := 0; i < totalLen && qi < qn; i++ {
		for qi < qn && qLower[qi] == ' ' {
			qi++
		}
		if qi == qn {
			break
		}
		if asciiLower(at(i)) == qLower[qi] {
			bonus := 1
			if i == 0 || !isASCIIAlphaNum(at(i-1)) {
				bonus += 6
			}
			run++
			score += bonus + run*2
			qi++
		} else {
			run = 0
		}
	}
	for qi < qn && qLower[qi] == ' ' {
		qi++
	}
	if qi < qn {
		return -1
	}
	return score*10 - totalLen
}

func fuzzyRunes(qLower, s string) int {
	q := []rune(qLower)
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
	for qi < len(q) && q[qi] == ' ' {
		qi++
	}
	if qi < len(q) {
		return -1
	}
	return score*10 - len(r)
}

// fuzzy scores how well query's letters appear in s in order, more for
// runs and starts of words; -1 when they do not.
func fuzzy(query, s string) int {
	if query == "" {
		return 0
	}
	qLower := strings.ToLower(query)
	return fuzzySingleLower(qLower, isASCII(qLower), s)
}

func hasPrefixFoldASCII(word, lowerTerm string) bool {
	if len(word) < len(lowerTerm) {
		return false
	}
	for i := 0; i < len(lowerTerm); i++ {
		if asciiLower(word[i]) != lowerTerm[i] {
			return false
		}
	}
	return true
}

func keywordsLower(terms []string, qASCII bool, words string) int {
	if len(terms) == 0 || words == "" {
		return -1
	}
	if !qASCII || !isASCII(words) {
		score := 0
		wFields := strings.Fields(strings.ToLower(words))
		for _, t := range terms {
			best := -1
			for _, w := range wFields {
				if strings.HasPrefix(w, t) {
					best = max(best, fuzzyRunes(t, w))
				}
			}
			if best < 0 {
				return -1
			}
			score += best
		}
		return score
	}
	score := 0
	wn := len(words)
	for _, t := range terms {
		best := -1
		for i := 0; i < wn; {
			for i < wn && isASCIISpace(words[i]) {
				i++
			}
			start := i
			for i < wn && !isASCIISpace(words[i]) {
				i++
			}
			if start == i {
				break
			}
			w := words[start:i]
			if hasPrefixFoldASCII(w, t) {
				best = max(best, fuzzySingleLower(t, true, w))
			}
		}
		if best < 0 {
			return -1
		}
		score += best
	}
	return score
}

// keywords scores how well query finds words: each of its terms the start
// of one.
func keywords(query, words string) int {
	qLower := strings.ToLower(query)
	return keywordsLower(strings.Fields(qLower), isASCII(qLower), words)
}
