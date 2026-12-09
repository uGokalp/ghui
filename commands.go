package main

import (
	"fmt"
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
		return a.activeIssue == 0 && !a.inboxShown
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
	// menuTitle is the title in the menu bar, where it is not title.
	menuTitle string
}

func (cmd *command) titleFor(a *App) string {
	if cmd.label != nil {
		return cmd.label(a)
	}
	return cmd.title
}

func (cmd *command) menuLabel() string {
	return either(cmd.menuTitle != "", cmd.menuTitle, cmd.title)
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

func hasManyTabs(a *App) bool  { return len(a.ws.tabs) > 1 }
func isPR(a *App) bool         { return a.kind == KindPRs }
func hasDiffFiles(a *App) bool { return a.diffLoaded && len(a.diffFiles) > 0 }
func hasVisible(a *App) bool   { return len(a.visibleIssues()) > 0 }
func itemURL(a *App) string    { return a.detail.Issue.githubURL(a.repo) }

func pageURL(a *App) string {
	switch {
	case a.activeIssue > 0 && a.diffVisible:
		return itemURL(a) + "/files"
	case a.activeIssue > 0:
		return itemURL(a)
	}
	return a.repo.url()
}

var commands = func() []*command {
	cmd, cmdShift, alt, ctrl := ui.Cmd, ui.Cmd|ui.Shift, ui.Cmd|ui.Alt, ui.Ctrl
	list := []*command{
		{id: "palette", group: groupGeneral, title: "Command palette", words: "search commands find anything",
			menuTitle: "Command Palette…", unlisted: true,
			icon: iconSearch, keys: []Binding{key(cmd, ui.KeyK), key(cmdShift, ui.KeyP)}, run: (*App).togglePalette},
		{id: "update", group: groupGeneral, title: "Check for updates…", menuTitle: "Check for Updates…", words: "upgrade version release install new",
			icon: iconRefresh, label: func(a *App) string {
				if v := a.ws.updateAvailable(); v != "" {
					return "Update to ghui " + v
				}
				return "Check for updates…"
			}, run: func(a *App) {
				if a.ws.updateAvailable() != "" {
					a.ws.installUpdate()
					return
				}
				a.ws.checkForUpdates(true)
			}},
		{id: "settings", group: groupGeneral, title: "Settings…", words: "preferences options", icon: iconSettings,
			keys: []Binding{key(cmd, ui.KeyComma)}, run: func(a *App) { a.ws.openSettings(settingsGeneral) }},
		{id: "shortcuts", group: groupGeneral, title: "Keyboard shortcuts", menuTitle: "Keyboard Shortcuts…", words: "keybindings keys hotkeys settings", icon: iconKeyboard,
			keys: []Binding{key(cmd, ui.KeySlash)}, run: func(a *App) { a.ws.openSettings(settingsShortcuts) }},
		{id: "refresh", group: groupGeneral, title: "Refresh", words: "reload update", icon: iconRefresh,
			keys: []Binding{key(cmd, ui.KeyR), key(0, ui.KeyF5)}, run: (*App).refresh},
		{id: "back", group: groupGeneral, title: "Back", words: "history previous page return swipe", icon: iconBack,
			keys: []Binding{key(cmd, ui.KeyBracketLeft), key(ui.Alt, ui.KeyLeft), key(0, ui.KeyBack)},
			when: func(a *App) bool { return a.activeIssue > 0 || a.pal.open || a.openPRVisible || a.canGoBack() }, run: (*App).back},
		{id: "forward", group: groupGeneral, title: "Forward", words: "history next page swipe", icon: iconChevron,
			keys: []Binding{key(cmd, ui.KeyBracketRight), key(ui.Alt, ui.KeyRight), key(0, ui.KeyForward)},
			when: (*App).canGoForward, run: (*App).goForward},
		{id: "close", group: groupGeneral, title: "Close", words: "escape up list conversation", icon: iconX, unlisted: true,
			keys: []Binding{key(0, ui.KeyEscape)},
			when: func(a *App) bool { return a.activeIssue > 0 || a.pal.open || a.openPRVisible }, run: (*App).up},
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
		{id: "goto", group: groupGeneral, title: "Go to number…", menuTitle: "Go to Number…", words: "open pull request issue number", icon: iconHash,
			keys: []Binding{key(cmd, ui.KeyG)}, run: (*App).showOpenPR},
		{id: "inbox", group: groupGeneral, title: "Inbox", words: "reviews requested mentions assigned notifications", icon: iconInbox,
			keys: []Binding{key(cmdShift, ui.KeyI)}, run: (*App).showInbox},
		{id: "prs", group: groupGeneral, title: "Pull requests", menuTitle: "Pull Requests", words: "prs pulls", icon: iconPROpen,
			keys: []Binding{key(cmd, ui.Key1)}, run: func(a *App) { a.selectKind(KindPRs) }},
		{id: "issues", group: groupGeneral, title: "Issues", icon: iconIssueOpen,
			keys: []Binding{key(cmd, ui.Key2)}, run: func(a *App) { a.selectKind(KindIssues) }},
		{id: "repository", group: groupGeneral, title: "Switch repository…", menuTitle: "Switch Repository…", words: "repo open change project", icon: iconRepo,
			keys: []Binding{key(cmd, ui.KeyO)}, run: (*App).openRepositoryPicker},
		{id: "favorite", group: groupGeneral, title: "Add to favorites", words: "star unstar favourite bookmark pin", icon: iconStar,
			keys: []Binding{key(cmd, ui.KeyD)},
			label: func(a *App) string {
				if a.ws.isFavorite(a.repo) {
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
			run: func(a *App) { openBrowser(a.repo.url() + "/actions") }},
		{id: "ci.count", group: groupGeneral, title: "Count CI runs", words: "github actions workflows running queued", icon: iconRefresh,
			run: func(a *App) { a.startCICounts() }},
		{id: "chatgpt", group: groupGeneral, title: "Review with ChatGPT", words: "ai review", icon: iconComment,
			keys: []Binding{key(cmdShift, ui.KeyR)},
			when: func(a *App) bool { _, ok := a.chatgptReviewShortcutTarget(); return ok },
			run: func(a *App) {
				if target, ok := a.chatgptReviewShortcutTarget(); ok {
					a.startChatgptReview(target)
				}
			}},

		{id: "tab.new", group: groupTabs, title: "New tab…", menuTitle: "New Tab…", words: "repository open add", icon: iconPlus,
			keys: []Binding{key(cmd, ui.KeyT)}, run: func(a *App) { a.ws.newTab() }},
		{id: "tab.close", group: groupTabs, title: "Close tab", menuTitle: "Close Tab", words: "repository remove", icon: iconX,
			keys: []Binding{key(cmd, ui.KeyW)}, run: func(a *App) { a.ws.close(a.ws.active) }},
		{id: "tab.reopen", group: groupTabs, title: "Reopen closed tab", menuTitle: "Reopen Closed Tab", words: "restore undo", icon: iconRepo,
			keys: []Binding{key(cmdShift, ui.KeyT)}, when: func(a *App) bool { return len(a.ws.closed) > 0 },
			run: func(a *App) { a.ws.reopen() }},
		{id: "tab.next", group: groupTabs, title: "Next tab", menuTitle: "Show Next Tab", words: "repository switch", icon: iconRepo,
			keys: []Binding{key(ctrl, ui.KeyTab), key(cmdShift, ui.KeyBracketRight)}, when: hasManyTabs, run: func(a *App) { a.ws.step(1) }},
		{id: "tab.previous", group: groupTabs, title: "Previous tab", menuTitle: "Show Previous Tab", words: "repository switch", icon: iconRepo,
			keys: []Binding{key(ctrl|ui.Shift, ui.KeyTab), key(cmdShift, ui.KeyBracketLeft)}, when: hasManyTabs, run: func(a *App) { a.ws.step(-1) }},
	}
	for n := 1; n <= 9; n++ {
		title := either(n == 9, "Show last tab", "Show tab "+itoa(n))
		list = append(list, &command{id: "tab." + itoa(n), group: groupTabs, title: title, unlisted: true,
			keys: []Binding{key(ctrl, ui.Key0+ui.Key(n))},
			run: func(a *App) {
				last := len(a.ws.tabs) - 1
				a.ws.activate(either(n == 9, last, min(n-1, last)))
			}})
	}
	list = append(list, []*command{
		{id: "list.next", group: groupLists, title: "Next item", words: "down move", scope: scopeList, icon: iconChevron,
			keys: []Binding{key(0, ui.KeyJ), key(0, ui.KeyDown)}, when: hasVisible, run: func(a *App) { a.moveCursor(1) }},
		{id: "list.previous", group: groupLists, title: "Previous item", words: "up move", scope: scopeList, icon: iconChevron,
			keys: []Binding{key(0, ui.KeyK), key(0, ui.KeyUp)}, when: hasVisible, run: func(a *App) { a.moveCursor(-1) }},
		{id: "list.open", group: groupLists, title: "Open item", words: "enter show", scope: scopeList, icon: iconChevron,
			keys: []Binding{key(0, ui.KeyEnter), key(0, ui.KeyO)}, when: func(a *App) bool { return a.keyRowIndex() >= 0 },
			run: (*App).openKeyRow},
		{id: "list.select", group: groupLists, title: "Select item", words: "check toggle", scope: scopeList, icon: iconCheck,
			keys: []Binding{key(0, ui.KeyX)}, when: func(a *App) bool { return a.keyRowIndex() >= 0 },
			run: func(a *App) { a.toggleSelected(a.keyRow()) }},
		{id: "list.state", group: groupLists, title: "Switch open / closed", words: "state toggle", scope: scopeList, icon: iconFilter,
			keys:  []Binding{key(cmdShift, ui.KeyO)},
			label: func(a *App) string { return "Show " + strings.ToLower(a.otherState()) + " " + a.kind.Plural() },
			run:   func(a *App) { a.selectState(a.otherState()) }},
		{id: "list.compact", group: groupLists, title: "Compact rows", menuTitle: "Toggle Compact Rows", words: "density comfortable dense toggle", scope: scopeList, icon: iconCompact,
			keys:  []Binding{key(cmdShift, ui.KeyD)},
			label: func(a *App) string { return either(a.compact(), "Comfortable rows", "Compact rows") },
			run:   func(a *App) { a.ws.density = 1 - a.ws.density }},
		{id: "list.more", group: groupLists, title: "Load more", words: "older next page", scope: scopeList, icon: iconRefresh,
			when: func(a *App) bool { return a.hasNext && !a.loading }, run: func(a *App) { a.startFetch(true) }},
		{id: "list.clear", group: groupLists, title: "Clear filters", words: "reset search", scope: scopeList, icon: iconFilter,
			when: (*App).filtered, run: (*App).clearFilters},

		{id: "item.conversation", group: groupItems, title: "Conversation", words: "discussion comments description", scope: scopeFiles, icon: iconComment,
			keys: []Binding{key(cmdShift, ui.KeyC)}, run: (*App).closeDiff},
		{id: "item.files", group: groupItems, title: "Files changed", menuTitle: "Files Changed", words: "diff review changes", scope: scopeConversation, icon: iconFile,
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
		{id: "item.panel", group: groupItems, title: "Details panel", menuTitle: "Toggle Details Panel", words: "sidebar reviewers assignees labels milestone participants people", scope: scopeConversation, icon: iconPanel,
			keys:  []Binding{key(alt, ui.KeyI)},
			label: func(a *App) string { return either(a.ws.detailPanel, "Hide details panel", "Show details panel") },
			run:   func(a *App) { a.ws.detailPanel = !a.ws.detailPanel }},
		{id: "item.checks", group: groupItems, title: "Checks on GitHub", words: "ci actions", scope: scopeItem, icon: iconExternal,
			when: isPR, run: func(a *App) { openBrowser(itemURL(a) + "/checks") }},

		{id: "files.next", group: groupFiles, title: "Next file", words: "down", scope: scopeFiles, icon: iconFile,
			keys: []Binding{key(0, ui.KeyJ), key(ui.Alt, ui.KeyDown)}, when: hasDiffFiles,
			label: func(a *App) string { return either(a.guideShown, "Next stop", "Next file") },
			run: func(a *App) {
				if a.guideShown {
					a.guideStep(1)
					return
				}
				a.revealFile(min(a.currentFile()+1, len(a.diffFiles)-1))
			}},
		{id: "files.previous", group: groupFiles, title: "Previous file", words: "up", scope: scopeFiles, icon: iconFile,
			keys: []Binding{key(0, ui.KeyK), key(ui.Alt, ui.KeyUp)}, when: hasDiffFiles,
			label: func(a *App) string { return either(a.guideShown, "Previous stop", "Previous file") },
			run: func(a *App) {
				if a.guideShown {
					a.guideStep(-1)
					return
				}
				a.revealFile(max(a.currentFile()-1, 0))
			}},
		{id: "files.guide", group: groupFiles, title: "Guided review", menuTitle: "Toggle Guided Review", words: "walkthrough ai agent claude codex tour explain", scope: scopeFiles, icon: iconGuide,
			keys: []Binding{key(0, ui.KeyG)}, when: hasDiffFiles,
			label: func(a *App) string { return either(a.guideShown, "Show files", "Guided review") },
			run:   (*App).toggleGuide},
		{id: "files.viewed", group: groupFiles, title: "Mark file viewed", words: "review done toggle", scope: scopeFiles, icon: iconCheck,
			keys: []Binding{key(0, ui.KeyV)}, when: hasDiffFiles, run: (*App).toggleViewed},
		{id: "files.layout", group: groupFiles, title: "Split diff", menuTitle: "Toggle Split Diff", words: "layout side by side unified toggle", scope: scopeFiles, icon: iconSplit,
			keys:  []Binding{key(cmdShift, ui.KeyL)},
			label: func(a *App) string { return either(a.ws.diffLayout == 1, "Unified diff", "Split diff") },
			run:   func(a *App) { a.ws.diffLayout = 1 - a.ws.diffLayout }},
		{id: "files.whitespace", group: groupFiles, title: "Hide whitespace changes", menuTitle: "Toggle Whitespace Changes", words: "ignore spaces indentation -w toggle", scope: scopeFiles, icon: iconWhitespace,
			keys: []Binding{key(cmdShift, ui.KeyW)},
			label: func(a *App) string {
				return either(a.ws.whitespace == 1, "Show whitespace changes", "Hide whitespace changes")
			},
			run: (*App).toggleWhitespace},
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

var commandsByID = func() map[string]*command {
	m := make(map[string]*command, len(commands))
	for _, cmd := range commands {
		m[cmd.id] = cmd
	}
	return m
}()

func commandByID(id string) *command { return commandsByID[id] }

func (a *App) bindings(cmd *command) []Binding { return a.ws.keys.of(cmd) }

// hint is a command's first key for a tooltip, as " (⌘R)".
func (a *App) hint(id string) string {
	return a.ws.keys.hint(id)
}

func (a *App) keysLabel(cmd *command) string {
	if keys := a.bindings(cmd); len(keys) > 0 {
		return keys[0].Label()
	}
	return ""
}

// shortcuts declares the commands' keys. Keys the menu bar has are left
// to it, so that a command runs once.
func (a *App) shortcuts() {
	if len(a.cmdRunners) != len(commands) {
		a.cmdRunners = make([]func(), len(commands))
		for i, cmd := range commands {
			a.cmdRunners[i] = func() { cmd.run(a) }
		}
	}
	on(func() string {
		if a.ws.settings.open {
			return ""
		}
		a.keyScratch = a.ws.keys.listeningInto(a.keyScratch[:0], a.enabled, a.typing())
		var b strings.Builder
		for _, use := range a.keyScratch {
			fmt.Fprintf(&b, "%d:%d:%d;", use.index, use.key.Mods, use.key.Key)
		}
		return b.String()
	}, func(string) {
		for _, use := range slices.Clone(a.keyScratch) {
			ui.Shortcut(use.key.Mods, use.key.Key, a.cmdRunners[use.index])
		}
	})
}

func (a *App) enabled(cmd *command) bool { return cmd.enabled(a) }

func (a *App) commandWords(cmd *command) string {
	return strings.Join([]string{cmd.title, cmd.words, cmd.group, a.keysLabel(cmd)}, " ")
}

// keyRowIndex is the row of the list the keys are on, -1 for none: the
// list's choice, which j and k move as the arrow keys do.
func (a *App) keyRowIndex() int {
	chosen := a.listState().chosen
	if chosen == 0 {
		return -1
	}
	return slices.IndexFunc(a.visibleIssues(), func(i Issue) bool { return i.Number == chosen })
}

func (a *App) keyRow() int {
	if i := a.keyRowIndex(); i >= 0 {
		return a.visibleIssues()[i].Number
	}
	return 0
}

func (a *App) setKeyRow(number int) {
	a.listState().chosen = number
}

func (a *App) openKeyRow() { a.openIssue(a.keyRow()) }

// moveCursor moves the keyboard's place in the list, starting from the
// first row in view.
func (a *App) moveCursor(by int) {
	n := len(a.visibleIssues())
	if n == 0 {
		return
	}
	s := a.listState()
	i := a.keyRowIndex()
	if i < 0 {
		first, _ := s.Visible()
		i = min(max(first, 0), n-1)
	} else {
		i = min(max(i+by, 0), n-1)
	}
	s.chosen = a.visibleIssues()[i].Number
	s.ScrollTo(i, 0)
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

func (a *App) compact() bool { return a.ws.density == 1 }

func (a *App) otherState() string { return either(a.state == "CLOSED", "OPEN", "CLOSED") }
