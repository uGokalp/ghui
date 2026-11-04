package main

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

// scope is where a command acts. Two commands can share a key only where
// their scopes cannot both hold.
type scope int

const (
	scopeAnywhere scope = iota
	scopeList
	scopeItem
	scopeConversation
	scopeFiles
)

var scopeLabels = [...]string{"", "Lists", "Issue or pull request", "Conversation", "Files changed"}

func (s scope) overlaps(t scope) bool {
	if s == t || s == scopeAnywhere || t == scopeAnywhere {
		return true
	}
	inItem := func(x scope) bool { return x == scopeConversation || x == scopeFiles }
	return s == scopeItem && inItem(t) || t == scopeItem && inItem(s)
}

func (a *App) in(s scope) bool {
	switch s {
	case scopeList:
		return a.activeIssue == 0
	case scopeItem:
		return a.activeIssue > 0
	case scopeConversation:
		return a.activeIssue > 0 && !a.diffVisible
	case scopeFiles:
		return a.activeIssue > 0 && a.diffVisible
	}
	return true
}

// command is something the app does, which keys, the menu and the
// palette run.
type command struct {
	id    string
	group string
	title string
	// label is the title in the palette where it depends on the state.
	label func(a *App) string
	words string
	scope scope
	icon  *ui.SVG
	keys  []Binding
	// when tells whether the command can run now; nil is always, in its scope.
	when func(a *App) bool
	run  func(a *App)
	// unlisted commands are left out of the palette, as one per tab number.
	unlisted bool
}

func (cmd *command) titleFor(a *App) string {
	if cmd.label != nil {
		return cmd.label(a)
	}
	return cmd.title
}

func (cmd *command) enabled(a *App) bool {
	return a.in(cmd.scope) && (cmd.when == nil || cmd.when(a))
}

const (
	groupGeneral = "General"
	groupTabs    = "Tabs"
	groupLists   = "Lists"
	groupItems   = "Issues and pull requests"
	groupFiles   = "Files changed"
)

var commandGroups = []string{groupGeneral, groupTabs, groupLists, groupItems, groupFiles}

func hasTabs(a *App) bool         { return a.ws != nil }
func hasManyTabs(a *App) bool     { return a.ws != nil && len(a.ws.tabs) > 1 }
func isPR(a *App) bool            { return a.kind == KindPRs }
func hasDiffFiles(a *App) bool    { return a.diffLoaded && len(a.diffFiles) > 0 }
func hasVisible(a *App) bool      { return len(a.visibleIssues()) > 0 }
func itemURL(a *App) string       { return a.detail.Issue.githubURL(a.repo) }
func repositoryURL(a *App) string { return "https://github.com/" + a.repo.String() }

func pageURL(a *App) string {
	switch {
	case a.activeIssue > 0 && a.diffVisible:
		return itemURL(a) + "/files"
	case a.activeIssue > 0:
		return itemURL(a)
	}
	return repositoryURL(a)
}

var commands = func() []*command {
	cmd, cmdShift, alt, ctrl := ui.Cmd, ui.Cmd|ui.Shift, ui.Cmd|ui.Alt, ui.Ctrl
	list := []*command{
		{id: "palette", group: groupGeneral, title: "Command palette", words: "search commands find anything",
			icon: iconSearch, keys: []Binding{key(cmd, ui.KeyK), key(cmdShift, ui.KeyP)}, run: (*App).togglePalette},
		{id: "settings", group: groupGeneral, title: "Settings…", words: "preferences options", icon: iconSettings,
			keys: []Binding{key(cmd, ui.KeyComma)}, when: hasTabs, run: func(a *App) { a.ws.openSettings(settingsGeneral) }},
		{id: "shortcuts", group: groupGeneral, title: "Keyboard shortcuts", words: "keybindings keys hotkeys settings", icon: iconKeyboard,
			keys: []Binding{key(cmd, ui.KeySlash)}, when: hasTabs, run: func(a *App) { a.ws.openSettings(settingsShortcuts) }},
		{id: "refresh", group: groupGeneral, title: "Refresh", words: "reload update", icon: iconRefresh,
			keys: []Binding{key(cmd, ui.KeyR), key(0, ui.KeyF5)}, run: (*App).refresh},
		{id: "back", group: groupGeneral, title: "Back", words: "close return escape", icon: iconBack,
			keys: []Binding{key(cmd, ui.KeyBracketLeft), key(0, ui.KeyEscape), key(ui.Alt, ui.KeyLeft), key(0, ui.KeyBack)},
			when: func(a *App) bool { return a.activeIssue > 0 || a.pal.open || a.openPRVisible }, run: (*App).back},
		{id: "find", group: groupGeneral, title: "Find", words: "filter search", icon: iconSearch, keys: []Binding{key(cmd, ui.KeyF)},
			label: func(a *App) string {
				if a.diffVisible {
					return "Filter files"
				}
				return "Filter " + a.kind.Plural()
			},
			when: func(a *App) bool { return a.activeIssue == 0 || a.diffVisible },
			run: func(a *App) {
				if a.diffVisible {
					a.diffFilterHandle.Focus()
				} else {
					a.searchHandle.Focus()
				}
			}},
		{id: "goto", group: groupGeneral, title: "Go to number…", words: "open pull request issue number", icon: iconHash,
			keys: []Binding{key(cmd, ui.KeyG)}, run: (*App).showOpenPR},
		{id: "prs", group: groupGeneral, title: "Pull requests", words: "prs pulls", icon: iconPROpen,
			keys: []Binding{key(cmd, ui.Key1)}, run: func(a *App) { a.selectKind(KindPRs) }},
		{id: "issues", group: groupGeneral, title: "Issues", icon: iconIssueOpen,
			keys: []Binding{key(cmd, ui.Key2)}, run: func(a *App) { a.selectKind(KindIssues) }},
		{id: "repository", group: groupGeneral, title: "Switch repository…", words: "repo open change project", icon: iconRepo,
			keys: []Binding{key(cmd, ui.KeyO)}, run: (*App).openRepositoryPicker},
		{id: "favorite", group: groupGeneral, title: "Add to favorites", words: "star unstar favourite bookmark pin", icon: iconStar,
			keys: []Binding{key(cmd, ui.KeyD)}, when: hasTabs,
			label: func(a *App) string {
				if a.isFavorite(a.repo) {
					return "Remove " + a.repo.String() + " from favorites"
				}
				return "Add " + a.repo.String() + " to favorites"
			},
			run: func(a *App) { a.ws.toggleFavorite(a.repo) }},
		{id: "github", group: groupGeneral, title: "Open on GitHub", words: "browser web external", icon: iconExternal,
			keys: []Binding{key(cmdShift, ui.KeyG)}, run: func(a *App) { openBrowser(pageURL(a)) }},
		{id: "copyurl", group: groupGeneral, title: "Copy GitHub URL", words: "link clipboard", icon: iconHash,
			keys: []Binding{key(alt, ui.KeyC)}, run: func(a *App) { a.copyText(pageURL(a)) }},
		{id: "actions", group: groupGeneral, title: "GitHub Actions runs", words: "ci workflows", icon: iconExternal,
			run: func(a *App) { openBrowser(repositoryURL(a) + "/actions") }},
		{id: "chatgpt", group: groupGeneral, title: "Review with ChatGPT", words: "ai review", icon: iconComment,
			keys: []Binding{key(cmdShift, ui.KeyR)},
			when: func(a *App) bool { _, ok := a.chatgptReviewShortcutTarget(); return ok },
			run: func(a *App) {
				if target, ok := a.chatgptReviewShortcutTarget(); ok {
					a.startChatgptReview(target)
				}
			}},

		{id: "tab.new", group: groupTabs, title: "New tab…", words: "repository open add", icon: iconPlus,
			keys: []Binding{key(cmd, ui.KeyT)}, when: hasTabs, run: func(a *App) { a.ws.newTab() }},
		{id: "tab.close", group: groupTabs, title: "Close tab", words: "repository remove", icon: iconX,
			keys: []Binding{key(cmd, ui.KeyW)}, when: hasTabs, run: func(a *App) { a.ws.close(a.ws.active) }},
		{id: "tab.reopen", group: groupTabs, title: "Reopen closed tab", words: "restore undo", icon: iconRepo,
			keys: []Binding{key(cmdShift, ui.KeyT)}, when: func(a *App) bool { return a.ws != nil && len(a.ws.closed) > 0 },
			run: func(a *App) { a.ws.reopen() }},
		{id: "tab.next", group: groupTabs, title: "Next tab", words: "repository switch", icon: iconRepo,
			keys: []Binding{key(ctrl, ui.KeyTab), key(cmdShift, ui.KeyBracketRight)}, when: hasManyTabs, run: func(a *App) { a.ws.step(1) }},
		{id: "tab.previous", group: groupTabs, title: "Previous tab", words: "repository switch", icon: iconRepo,
			keys: []Binding{key(ctrl|ui.Shift, ui.KeyTab), key(cmdShift, ui.KeyBracketLeft)}, when: hasManyTabs, run: func(a *App) { a.ws.step(-1) }},
	}
	for n := 1; n <= 9; n++ {
		title, i := "Show tab "+itoa(n), n-1
		if n == 9 {
			title, i = "Show last tab", -1
		}
		list = append(list, &command{id: "tab." + itoa(n), group: groupTabs, title: title, unlisted: true,
			keys: []Binding{key(ctrl, ui.Key0+ui.Key(n))}, when: hasTabs,
			run: func(a *App) {
				if i < 0 {
					i = len(a.ws.tabs) - 1
				}
				a.ws.activate(min(i, len(a.ws.tabs)-1))
			}})
	}
	list = append(list, []*command{
		{id: "list.next", group: groupLists, title: "Next item", words: "down move", scope: scopeList, icon: iconChevron,
			keys: []Binding{key(0, ui.KeyJ), key(0, ui.KeyDown)}, when: hasVisible, run: func(a *App) { a.moveCursor(1) }},
		{id: "list.previous", group: groupLists, title: "Previous item", words: "up move", scope: scopeList, icon: iconChevron,
			keys: []Binding{key(0, ui.KeyK), key(0, ui.KeyUp)}, when: hasVisible, run: func(a *App) { a.moveCursor(-1) }},
		{id: "list.open", group: groupLists, title: "Open item", words: "enter show", scope: scopeList, icon: iconChevron,
			keys: []Binding{key(0, ui.KeyEnter), key(0, ui.KeyO)}, when: func(a *App) bool { return a.keyRowIndex() >= 0 },
			run: func(a *App) { a.openIssue(a.keyRow) }},
		{id: "list.select", group: groupLists, title: "Select item", words: "check toggle", scope: scopeList, icon: iconCheck,
			keys: []Binding{key(0, ui.KeyX)}, when: func(a *App) bool { return a.keyRowIndex() >= 0 },
			run: func(a *App) { a.selected[a.keyRow] = !a.selected[a.keyRow] }},
		{id: "list.state", group: groupLists, title: "Switch open / closed", words: "state toggle", scope: scopeList, icon: iconFilter,
			keys: []Binding{key(cmdShift, ui.KeyO)},
			label: func(a *App) string {
				if a.state == "CLOSED" {
					return "Show open " + a.kind.Plural()
				}
				return "Show closed " + a.kind.Plural()
			},
			run: func(a *App) {
				if a.state == "CLOSED" {
					a.selectState("OPEN")
				} else {
					a.selectState("CLOSED")
				}
			}},
		{id: "list.compact", group: groupLists, title: "Compact rows", words: "density comfortable dense toggle", scope: scopeList, icon: iconCompact,
			keys:  []Binding{key(cmdShift, ui.KeyD)},
			label: func(a *App) string { return either(a.density == 1, "Comfortable rows", "Compact rows") },
			run:   func(a *App) { a.setDensity(1 - a.density) }},
		{id: "list.more", group: groupLists, title: "Load more", words: "older next page", scope: scopeList, icon: iconRefresh,
			when: func(a *App) bool { return a.hasNext && !a.loading }, run: func(a *App) { a.startFetch(true) }},
		{id: "list.clear", group: groupLists, title: "Clear filters", words: "reset search", scope: scopeList, icon: iconFilter,
			when: (*App).filtered, run: (*App).clearFilters},

		{id: "item.conversation", group: groupItems, title: "Conversation", words: "discussion comments description", scope: scopeFiles, icon: iconComment,
			keys: []Binding{key(cmdShift, ui.KeyC)}, run: (*App).closeDiff},
		{id: "item.files", group: groupItems, title: "Files changed", words: "diff review changes", scope: scopeConversation, icon: iconFile,
			keys: []Binding{key(cmdShift, ui.KeyF)}, when: isPR, run: (*App).showDiff},
		{id: "item.toggle", group: groupItems, title: "Switch conversation / files", words: "toggle diff discussion", scope: scopeItem, icon: iconFile,
			keys: []Binding{key(cmd, ui.KeyE)}, when: isPR, unlisted: true,
			run: func(a *App) {
				if a.diffVisible {
					a.closeDiff()
				} else {
					a.showDiff()
				}
			}},
		{id: "item.comments", group: groupItems, title: "Jump to comments", words: "scroll discussion", scope: scopeConversation, icon: iconComment,
			keys: []Binding{key(cmd, ui.KeyJ)}, run: func(a *App) { a.jumpToComments = true }},
		{id: "item.comment", group: groupItems, title: "Write a comment", words: "reply respond", scope: scopeConversation, icon: iconComment,
			keys: []Binding{key(0, ui.KeyC)}, when: (*App).canAddComment, run: (*App).focusComment},
		{id: "item.checks", group: groupItems, title: "Checks on GitHub", words: "ci actions", scope: scopeItem, icon: iconExternal,
			when: isPR, run: func(a *App) { openBrowser(itemURL(a) + "/checks") }},

		{id: "files.next", group: groupFiles, title: "Next file", words: "down", scope: scopeFiles, icon: iconFile,
			keys: []Binding{key(0, ui.KeyJ), key(ui.Alt, ui.KeyDown)}, when: hasDiffFiles,
			run: func(a *App) { a.revealFile(min(a.currentFile()+1, len(a.diffFiles)-1)) }},
		{id: "files.previous", group: groupFiles, title: "Previous file", words: "up", scope: scopeFiles, icon: iconFile,
			keys: []Binding{key(0, ui.KeyK), key(ui.Alt, ui.KeyUp)}, when: hasDiffFiles,
			run: func(a *App) { a.revealFile(max(a.currentFile()-1, 0)) }},
		{id: "files.viewed", group: groupFiles, title: "Mark file viewed", words: "review done toggle", scope: scopeFiles, icon: iconCheck,
			keys: []Binding{key(0, ui.KeyV)}, when: hasDiffFiles, run: (*App).toggleViewed},
		{id: "files.layout", group: groupFiles, title: "Split diff", words: "layout side by side unified toggle", scope: scopeFiles, icon: iconSplit,
			keys:  []Binding{key(cmdShift, ui.KeyL)},
			label: func(a *App) string { return either(a.diffLayout == 1, "Unified diff", "Split diff") },
			run:   func(a *App) { a.setDiffLayout(1 - a.diffLayout) }},
		{id: "files.fold", group: groupFiles, title: "Collapse file", words: "fold hide", scope: scopeFiles, icon: iconFold,
			keys: []Binding{key(alt, ui.KeyLeft)}, when: hasDiffFiles, run: func(a *App) { a.foldCurrent(true) }},
		{id: "files.unfold", group: groupFiles, title: "Expand file", words: "unfold show", scope: scopeFiles, icon: iconUnfold,
			keys: []Binding{key(alt, ui.KeyRight)}, when: hasDiffFiles, run: func(a *App) { a.foldCurrent(false) }},
		{id: "files.foldall", group: groupFiles, title: "Collapse all files", words: "fold hide", scope: scopeFiles, icon: iconFold,
			keys: []Binding{key(alt|ui.Shift, ui.KeyLeft)}, when: hasDiffFiles, run: func(a *App) { a.setAllFolded(true) }},
		{id: "files.unfoldall", group: groupFiles, title: "Expand all files", words: "unfold show", scope: scopeFiles, icon: iconUnfold,
			keys: []Binding{key(alt|ui.Shift, ui.KeyRight)}, when: hasDiffFiles, run: func(a *App) { a.setAllFolded(false) }},
	}...)
	return list
}()

func commandByID(id string) *command {
	i := slices.IndexFunc(commands, func(c *command) bool { return c.id == id })
	if i < 0 {
		return nil
	}
	return commands[i]
}

// bindings are the keys of a command: the user's, else its defaults.
func (a *App) bindings(cmd *command) []Binding {
	if a.ws != nil {
		if keys, ok := a.ws.keys[cmd.id]; ok {
			return keys
		}
	}
	return cmd.keys
}

// hint is a command's first key for a tooltip, as " (⌘R)".
func (a *App) hint(id string) string {
	if cmd := commandByID(id); cmd != nil {
		if keys := a.bindings(cmd); len(keys) > 0 {
			return " (" + keys[0].Label() + ")"
		}
	}
	return ""
}

func (a *App) keysLabel(cmd *command) string {
	keys := a.bindings(cmd)
	if len(keys) == 0 {
		return ""
	}
	return keys[0].Label()
}

// shortcuts runs the commands whose keys were pressed. Keys the menu bar
// has are left to it, so that a command runs once.
func (a *App) shortcuts(c *ui.Context) {
	if a.ws != nil && a.ws.settings.open {
		return
	}
	typing := a.typing(c)
	for _, cmd := range commands {
		if !cmd.enabled(a) {
			continue
		}
		for _, b := range a.bindings(cmd) {
			if typing && !b.whileTyping() || a.menuHas(b) {
				continue
			}
			if c.Shortcut(b.Mods, b.Key) {
				cmd.run(a)
				break
			}
		}
	}
}

func (a *App) menuHas(b Binding) bool {
	return a.ws != nil && a.ws.menuKeys[b]
}

// runBinding runs the command that b is the key of here, as a menu item
// chosen by its key does.
func (a *App) runBinding(b Binding) bool {
	for _, cmd := range commands {
		if cmd.enabled(a) && slices.Contains(a.bindings(cmd), b) {
			cmd.run(a)
			return true
		}
	}
	return false
}

// conflicts are the commands that b already runs where cmd could run.
func (a *App) conflicts(cmd *command, b Binding) []*command {
	var out []*command
	for _, other := range commands {
		if other != cmd && other.scope.overlaps(cmd.scope) && slices.Contains(a.bindings(other), b) {
			out = append(out, other)
		}
	}
	return out
}

func (a *App) commandWords(cmd *command) string {
	return strings.Join([]string{cmd.title, cmd.words, cmd.group, a.keysLabel(cmd)}, " ")
}

// ---- What the commands do beyond what the views already did ----

func (a *App) keyRowIndex() int {
	if !a.keyRowShown {
		return -1
	}
	return slices.IndexFunc(a.visibleIssues(), func(i Issue) bool { return i.Number == a.keyRow })
}

// moveCursor moves the keyboard's place in the list, starting from the
// first row in view.
func (a *App) moveCursor(by int) {
	visible := a.visibleIssues()
	if len(visible) == 0 {
		return
	}
	i := a.keyRowIndex()
	if i < 0 {
		first, _ := a.listState().Visible()
		i = min(max(first, 0), len(visible)-1)
	} else {
		i = min(max(i+by, 0), len(visible)-1)
	}
	a.keyRow, a.keyRowShown = visible[i].Number, true
	a.listState().ScrollIntoView(i)
}

func (a *App) toggleViewed() {
	i := a.currentFile()
	f := a.diffFiles[i]
	a.setViewed(f, !a.viewed(f))
	a.revealFile(i)
}

func (a *App) foldCurrent(fold bool) {
	i := a.currentFile()
	a.setFolded(a.diffFiles[i], fold)
	a.revealFile(i)
}

func (a *App) focusComment() {
	a.focusCommentBox = true
	a.detailList.ScrollToEnd()
}

func (a *App) setDensity(d int) {
	a.density, a.compact = d, d == 1
}

func (a *App) setDiffLayout(l int) { a.diffLayout = l }
