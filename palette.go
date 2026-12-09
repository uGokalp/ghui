package main

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"

	s "github.com/egoist/mygo/style"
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
	// matches are kept while what they are made from stays the same, as every
	// change of the state asks for them.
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

type paletteItem struct {
	group  paletteGroup
	icon   *ui.SVG
	color  s.Color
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

// paletteIndex is the row chosen, within the matches.
func (a *App) paletteIndex() int {
	return min(max(a.pal.index, 0), max(len(a.paletteMatches())-1, 0))
}

func (a *App) paletteView(pal *palette) {
	open := bindBool(func() bool { return a.pal.open }, func(v bool) { a.pal.open = v })
	choose := func(run func()) {
		a.pal.open = false
		run()
	}
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		overlay := s.RGBA(10, 10, 30, 0.22)
		popover := s.Hex("#ffffff")
		if pal.dark {
			overlay, popover = s.RGBA(0, 0, 0, 0.35), s.Hex("#26262b")
		}
		backdrop.Style(s.Background(overlay), s.Justify(s.Start), s.Padding(84, 0, 0, 0))
		panel.Style(s.Width(620), s.MaxHeight(480), s.Radius(14), s.Background(popover), s.BorderWidth(1), s.BorderColor(pal.divider),
			s.Shadow(s.BoxShadow{Y: 1, Blur: 3, Color: s.RGBA(0, 0, 0, 0.12)}, s.BoxShadow{Y: 16, Blur: 40, Color: s.RGBA(20, 20, 40, 0.22)}),
			s.Overflow(s.Clip)).Label("Command palette")
		ui.Row().Style(s.Height(50), s.NoShrink(true), s.Padding(0, 16), s.Gap(10), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.divider)).Children(func() {
			ui.Icon(iconSearch).Style(s.Width(16), s.Height(16), s.TextColor(pal.textMuted))
			type mode struct {
				mode   paletteMode
				newTab bool
			}
			on(func() mode { return mode{a.pal.mode, a.pal.newTab} }, func(m mode) { a.paletteInput(choose) })
		})
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Padding(6)).Children(func() {
			on(func() paletteKey {
				a.paletteMatches()
				return a.pal.matchesKey
			}, func(paletteKey) { a.paletteRows(pal, choose) })
		})
	})
}

func (a *App) paletteInput(choose func(func())) {
	label, placeholder := "Search commands, pull requests and files", "Search commands, "+a.kind.Plural()+", files… or type a #number"
	switch {
	case a.pal.mode == paletteRepositories && a.pal.newTab:
		label, placeholder = "Open repository in a new tab", "Type owner/repo or a GitHub URL for a new tab, or choose one"
	case a.pal.mode == paletteRepositories:
		label, placeholder = "Switch repository", "Type owner/repo or a GitHub URL, or choose one"
	}
	query := bindText(&a.pal.query)
	typed := func() { a.pal.query = query.Peek() }
	move := func(by int) func() {
		return func() {
			typed()
			a.pal.index, a.pal.reveal = min(max(a.paletteIndex()+by, 0), max(len(a.paletteMatches())-1, 0)), true
		}
	}
	ui.TextInputBase(query).Placeholder(placeholder).
		OnChange(func() {
			typed()
			a.pal.index, a.pal.reveal = 0, true
		}).
		OnSubmit(func() {
			typed()
			if items := a.paletteMatches(); len(items) > 0 {
				choose(items[a.paletteIndex()].run)
			}
		}).
		Label(label).AutoFocus().
		OnShortcut(0, ui.KeyDown, move(1)).OnShortcut(ui.Ctrl, ui.KeyN, move(1)).
		OnShortcut(0, ui.KeyUp, move(-1)).OnShortcut(ui.Ctrl, ui.KeyP, move(-1)).
		Style(s.Grow(1), s.FontSize(15))
}

// paletteRows are the matches, under their groups' titles before typing;
// the row chosen scrolls into view as it changes.
func (a *App) paletteRows(pal *palette, choose func(func())) {
	items := a.pal.matches
	if len(items) == 0 {
		ui.Text("Nothing matches.").Style(s.FontSize(13), s.TextColor(pal.textFaint), s.Padding(12))
	}
	rows := make([]ui.Element, len(items))
	last := groupTop
	for i, it := range items {
		if a.pal.query == "" && it.group != last && it.group != groupTop {
			title := groupTitles[it.group]
			if it.group == groupItem {
				title = a.kind.Label()
			}
			ui.Text(title).Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(pal.textFaint), s.Padding(10, 10, 4, 10))
		}
		last = it.group
		chosen := func() bool { return a.paletteIndex() == i }
		run := it.run
		rows[i] = ui.Row().Style(s.Height(36), s.Padding(0, 10), s.Gap(10), s.Align(s.Center), s.Radius(8), s.Cursor(s.CursorPointer),
			s.Background(color(func() s.Color { return either(chosen(), s.Palette.Accent.Alpha(0.14), s.Transparent) })),
			s.When(liveIf(func() bool { return !chosen() }), s.Hover(s.Background(pal.rowHover))), eased).
			OnClick(func() { choose(run) }).
			Children(func() {
				tint := it.color
				if tint == (s.Color{}) {
					tint = pal.textMuted
				}
				ui.Icon(it.icon).Style(s.Width(15), s.Height(15), s.TextColor(tint), s.NoShrink(true))
				ui.Text(it.title).Style(s.FontSize(13.5), s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0), s.MaxWidth(380))
				ui.Text(it.detail).Style(s.FontSize(12.5), s.TextColor(pal.textFaint), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
				if it.keys != "" {
					ui.Text(it.keys).Style(s.FontSize(11), s.TextColor(pal.textMuted), s.Padding(1, 6), s.Radius(4), s.Background(pal.chip), s.SingleLine(true), s.NoShrink(true))
				}
			})
	}
	if a.pal.mode == paletteRepositories && a.ws.accountRepos == nil {
		ui.Text(live(func() string {
			if a.ws.accountReposError != "" {
				return "Could not load your repositories: " + a.ws.accountReposError
			}
			return "Loading your repositories…"
		})).Style(s.FontSize(12), s.TextColor(pal.textFaint), s.Padding(10))
	}
	reveal := func(i int) {
		if i < len(rows) {
			rows[i].ScrollIntoView(ui.ScrollIntoViewOptions{})
		}
	}
	reveal(a.paletteIndex())
	ui.Watch(live(a.paletteIndex), func(i, _ int) { reveal(i) })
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
