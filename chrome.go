package main

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

var (
	quick = ui.Animation{Duration: 110 * time.Millisecond}
	// snap is a curve rather than a spring: a spring's long tail creeps
	// under a pixel a frame and reads as lag. This one lands in 180 ms.
	snap      = ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.CubicBezier(0.25, 1, 0.5, 1)}
	viewEnter = ui.ElementTransition{Duration: 120 * time.Millisecond, Enter: &ui.Motion{}}
)

// screen names what the card shows, so that a change of it fades in.
func (a *App) screen() string {
	switch {
	case a.activeIssue > 0 && a.diffVisible:
		return "diff_" + itoa(a.activeIssue)
	case a.activeIssue > 0:
		return "detail_" + a.kind.key() + "_" + itoa(a.activeIssue)
	case a.inboxShown:
		return "inbox"
	}
	return "list_" + a.kind.key()
}

func (a *App) view(c *ui.Context) {
	pal := paletteFor(c)
	a.services = c.Services()
	states = lightStates
	if pal.dark {
		states = darkStates
	}
	if a.toast != "" {
		c.Toast(a.toast)
		a.toast = ""
	}
	a.trackPage()
	a.typingNow = a.typing(c)
	a.startHoverFrame()
	a.shortcuts(c)
	row := ui.Row(c).Fill().AlignItems(ui.Stretch).HandleInput(a.swipeInput)
	backdrop(c, row, pal)
	row.Children(func() {
		ui.Split(c, &a.ws.sidebarWidth, func() { a.sidebar(c, pal) }, func() { a.main(c, pal) }).SplitGap(0).
			SplitLimits(ui.SplitLimits{FirstMin: sidebarMinWidth, FirstMax: sidebarMaxWidth}).SplitReset(sidebarWidth).Fill()
	})
	a.openPRDialog(c)
	a.ws.renameDialog(c)
	a.paletteView(c, pal)
	a.settingsView(c, pal)
}

// main is the window beside the sidebar: the tabs over the card.
func (a *App) main(c *ui.Context, pal *palette) {
	ui.Column(c).Fill().MinWidth(0).Padding(cardGap, cardGap, cardGap, 0).DragWindow().Children(func() {
		a.tabStrip(c, pal)
		card := paned(ui.Column(c).Grow(1).MinHeight(0).Radius(cardRadius).Background(pal.card), pal).Clip()
		card.Children(func() {
			a.toolbar(c, pal)
			enter := viewEnter
			if a.navigated != 0 {
				// Back slides the page in from the left, forward from the right.
				enter = ui.ElementTransition{Duration: 180 * time.Millisecond, Enter: &ui.Motion{X: float32(a.navigated) * 36}}
				a.navigated = 0
			}
			swiped := a.swipeShown(c)
			page := ui.Column(c).Grow(1).MinHeight(0).AlignItems(ui.Stretch)
			if swiped != 0 {
				page.Translate(-swiped*swipeShift, 0)
			}
			page.Children(func() {
				ui.Column(c.Key(a.screen())).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Transition(enter).Children(func() {
					switch {
					case a.activeIssue > 0 && a.diffVisible:
						a.diffView(c, pal)
					case a.activeIssue > 0:
						a.detailView(c)
					case a.inboxShown:
						a.inboxView(c, pal)
					default:
						a.listView(c, pal)
					}
				})
			})
			a.swipeArrow(c, pal, swiped)
		})
	})
}

// typing tells whether a text field has the keys, which single-letter
// shortcuts leave to it.
func (a *App) typing(c *ui.Context) bool {
	return a.pal.open || a.openPRVisible || a.ws.settings.open ||
		a.searchHandle.Focused(c) || a.diffFilterHandle.Focused(c) || a.commentHandle.Focused(c) || a.lineDraftHandle.Focused(c)
}

// iconButton is a quiet square button with an icon, as in a toolbar.
func iconButton(c *ui.Context, svg *ui.SVG, tip string) ui.Element {
	t := c.Theme()
	pal := paletteFor(c)
	b := ui.ButtonBase(c).Size(28, 26).Radius(6).Center().Label(tip).Tooltip(tip)
	bg, fg := ui.Transparent, pal.textMuted
	switch {
	case b.IsDisabled():
		b.Opacity(0.4)
	case b.Pressed():
		bg, fg = pal.rowHover.Alpha(0.1), t.Text
	case b.Hovered():
		bg, fg = pal.rowHover, t.Text
	}
	b.Background(b.AnimateColor("bg", bg, quick)).TextColor(fg)
	b.Children(func() { ui.Icon(c, svg).Size(16, 16) })
	return b
}

// chip is a pull request's number by its state's icon: the icon alone in
// the state's color, the number in the text's.
func chip(c *ui.Context, svg *ui.SVG, label string, color ui.Color) ui.Element {
	pal := paletteFor(c)
	return ui.Row(c).Gap(5).Padding(0, 4).AlignItems(ui.Center).Shrink(0).Children(func() {
		if svg != nil {
			ui.Icon(c, svg).Size(15, 15).TextColor(color)
		}
		ui.Text(c, label).FontSize(13.5).FontWeight(500).TextColor(pal.textMuted).SingleLine().FontFeatures("tnum")
	})
}

// tabs is a segmented control whose face slides to the segment chosen.
// Each segment has a fixed width, so a count that arrives moves nothing.
func tabs(c *ui.Context, group string, selected *int, label string, widths []float32, labels []string, pick func(i int), segment func(i int, on bool)) {
	pal := paletteFor(c)
	const pad, gap = 2, 2
	seg := ui.SegmentedBase(c.Key("tabs_"+group), selected, len(widths))
	track := seg.Track.Padding(pad).Gap(gap).Radius(8).Label(label)
	x := float32(pad)
	for i := range *selected {
		x += widths[i] + gap
	}
	left := float32(math.Round(float64(track.AnimateTo("face", x, snap))))
	width := float32(math.Round(float64(track.AnimateTo("faceW", widths[*selected], snap))))
	face, dark := pal.segFace, pal.dark
	// The face is painted under the segments, so their labels stay on it,
	// raised as the sidebar's chosen row is.
	track.Draw(func(p *ui.Painter, r ui.Rect) {
		f := ui.Rect{X: r.X + left, Y: r.Y + pad, W: width, H: r.H - 2*pad}
		if dark {
			p.Fill(f, ui.RGBA(255, 255, 255, 0.08), 6)
			p.Fill(ui.Rect{X: f.X + 1, Y: f.Y + 1, W: f.W - 2, H: f.H - 2}, face, 5)
			return
		}
		p.Shadow(f, 6, 0, 0.5, 2, 0, ui.RGBA(0, 0, 0, 0.05))
		p.Shadow(f, 6, 0, 0, 0, 0.5, ui.RGBA(0, 0, 0, 0.06))
		p.Fill(f, face, 6)
	})
	track.Children(func() {
		for i, w := range widths {
			on := i == *selected
			s := seg.Segment(i).Height(26).Width(w).Radius(6).Center().Label(labels[i])
			if !on {
				s.Background(s.AnimateColor("bg", either(s.Hovered(), pal.rowHover, ui.Transparent), quick))
				if pick != nil {
					s.OnClick(func() { pick(i) })
				}
			}
			s.Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() { segment(i, on) })
			})
		}
	})
}

func tabLabel(c *ui.Context, text string, on bool) {
	pal := paletteFor(c)
	color := pal.textMuted
	if on {
		color = pal.text
	}
	l := ui.Text(c, text).FontSize(12.5).FontWeight(600).SingleLine().FontFeatures("tnum")
	l.TextColor(l.AnimateColor("fg", color, snap))
}

func tabIcon(c *ui.Context, svg *ui.SVG, on bool) {
	pal := paletteFor(c)
	color := pal.textFaint
	if on {
		color = pal.textMuted
	}
	ic := ui.Icon(c, svg).Size(13, 13)
	ic.TextColor(ic.AnimateColor("fg", color, snap))
}

func tabCount(c *ui.Context, text string, on bool) {
	pal := paletteFor(c)
	color := pal.textFaint
	if on {
		color = pal.textMuted
	}
	l := ui.Text(c, text).FontSize(11.5).FontWeight(600).SingleLine().FontFeatures("tnum")
	l.TextColor(l.AnimateColor("fg", color, snap))
}

// toolbar is the card's header, beside the window's controls, which drags
// the window.
func (a *App) toolbar(c *ui.Context, pal *palette) {
	ui.Row(c).Height(headerH).Shrink(0).Padding(0, 10, 0, 14).Gap(8).AlignItems(ui.Center).DragWindow().
		BorderWidth(0, 0, 1, 0).BorderColor(pal.divider).Children(func() {
		loading := a.loading
		refresh := a.hint("refresh")
		tip := "Refresh " + a.kind.Plural() + refresh
		switch {
		case a.diffVisible:
			loading, tip = a.diffLoading, "Refresh the diff"+refresh
		case a.activeIssue > 0:
			loading, tip = a.detailLoading, "Refresh "+strings.ToLower(a.kind.Singular())+" and comments"+refresh
		}
		if a.activeIssue > 0 {
			iconButton(c.Key("back"), iconBack, either(a.canGoBack(), "Back", "Back to "+a.kind.Label())+a.hint("back")).OnClick(a.historyBack)
		}
		switch {
		case a.activeIssue == 0 && a.inboxShown:
			loading, tip = a.ws.inbox.loading, "Refresh the inbox"+refresh
			ui.Text(c, "Inbox").FontSize(14).FontWeight(650).SingleLine().Shrink(0)
			ui.Text(c, "across your repositories").FontSize(12.5).TextColor(pal.textMuted).SingleLine().Shrink(1).MinWidth(0)
		case a.activeIssue == 0:
			title := "Issues"
			if a.kind == KindPRs {
				title = "Pull requests"
			}
			ui.Text(c, title).FontSize(14).FontWeight(650).SingleLine().Shrink(0)
			ui.Text(c, a.repo.String()).FontSize(12.5).TextColor(pal.textMuted).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			a.stateTabs(c)
		default:
			issue := a.detail.Issue
			chip(c, statusIcon(issue), fmt.Sprintf("#%d", a.activeIssue), statusColor(issue)).Shrink(0).Tooltip(issue.status())
			ui.Text(c, issue.Title).FontSize(13.5).FontWeight(620).SingleLine().Shrink(1).MinWidth(0).Tooltip(issue.Title)
		}
		// The spinner has its room always, so that it comes and goes in place.
		ui.Box(c).Size(16, 16).Shrink(0).Center().Children(func() {
			if loading {
				ui.Spinner(c).Label("Loading").Size(14, 14)
			}
		})
		ui.Spacer(c)
		// A discussion and its files share the bar: the tabs stay where
		// they are, and the controls of each take the same room.
		if a.activeIssue > 0 && a.kind == KindPRs {
			a.detailTabs(c)
		}
		if a.activeIssue == 0 && !a.inboxShown {
			a.densityControl(c, "density")
		}
		if a.activeIssue > 0 {
			ui.Row(c).Width(146).Shrink(0).Gap(8).Justify(ui.End).AlignItems(ui.Center).Children(func() {
				if a.diffVisible {
					a.diffControls(c)
					return
				}
				ui.ButtonBase(c.Key("comments")).Height(26).Padding(0, 8).Gap(5).Radius(6).AlignItems(ui.Center).TextColor(pal.textMuted).
					Label("Jump to comments").Tooltip("Jump to comments" + a.hint("item.comments")).Disabled(!a.detailLoaded && !a.detailCommentsLoaded).
					OnClick(func() { a.jumpToComments = true }).Children(func() {
					ui.Icon(c, iconComment).Size(15, 15)
					ui.Textf(c, "%d", a.detail.Issue.Comments).FontSize(12).FontFeatures("tnum")
				})
			})
		}
		if a.activeIssue > 0 {
			target := a.detail.Issue.githubURL(a.repo)
			if a.diffVisible {
				target += "/files"
			}
			iconButton(c.Key("github"), iconExternal, "Open on GitHub").OnClick(func() { openBrowser(target) })
		}
		disabled := loading || (a.activeIssue > 0 && !a.diffVisible && (a.merging() || a.markingReady() || a.closingIssue() || a.closingPR()))
		iconButton(c.Key("refresh"), iconRefresh, tip).Disabled(disabled).OnClick(a.refresh)
	})
}

func (a *App) diffControls(c *ui.Context) {
	anyOpen := a.diffLoaded && len(a.diffFiles) > 0 && a.layoutDiff().openFiles > 0
	svg, tip := iconUnfold, "Expand all files"
	if anyOpen {
		svg, tip = iconFold, "Collapse all files"
	}
	fold := iconButton(c.Key("fold"), svg, tip)
	fold.Disabled(!a.diffLoaded || len(a.diffFiles) == 0).OnClick(func() { a.setAllFolded(anyOpen) })
	hiding := a.ws.whitespace == 1
	space := iconButton(c.Key("whitespace"), iconWhitespace, either(hiding, "Show whitespace changes", "Hide whitespace changes")+a.hint("files.whitespace"))
	if hiding {
		space.Background(c.Theme().Accent.Alpha(0.14)).TextColor(c.Theme().Accent)
	}
	space.OnClick(a.toggleWhitespace)
	a.layoutControl(c, "layout")
}

func (a *App) toggleWhitespace() { a.ws.whitespace = 1 - a.ws.whitespace }

func (a *App) whitespaceControl(c *ui.Context, group string) {
	hide := a.ws.whitespace == 1
	if ui.Switch(c.Key(group), &hide).Label("Hide whitespace changes").Changed() {
		a.ws.whitespace = b2i(hide)
	}
}

// stateTabs choose open or closed items, with their counts.
func (a *App) stateTabs(c *ui.Context) {
	counts := [2]string{"", ""}
	if a.loadedState != "" || a.openCount+a.closedCount > 0 {
		counts = [2]string{formatCount(a.openCount), formatCount(a.closedCount)}
	}
	tab := a.stateTab
	names := [2]string{"Open", "Closed"}
	pick := func(i int) { a.selectState([]string{"OPEN", "CLOSED"}[i]) }
	tabs(c, "state", &tab, "Open or closed", []float32{92, 104}, names[:], pick, func(i int, on bool) {
		tabLabel(c, names[i], on)
		tabCount(c, counts[i], on)
	})
}

// detailTabs switch a pull request between its discussion and its files.
func (a *App) detailTabs(c *ui.Context) {
	tab := 0
	if a.diffVisible {
		tab = 1
	}
	files := ""
	if n := a.detail.Issue.ChangedFiles; n > 0 {
		files = formatCount(n)
	}
	pick := func(i int) {
		if i == 1 {
			a.showDiff()
		} else {
			a.closeDiff()
		}
	}
	tabs(c, "detail", &tab, "Conversation or files changed", []float32{110, 126}, []string{"Conversation", "Files changed"}, pick, func(i int, on bool) {
		if i == 0 {
			tabIcon(c, iconComment, on)
			tabLabel(c, "Conversation", on)
			return
		}
		tabIcon(c, iconFile, on)
		tabLabel(c, "Files", on)
		tabCount(c, files, on)
	})
}

func (a *App) densityControl(c *ui.Context, group string) {
	segmentedIcons(c, group, &a.ws.density, "Row density", []*ui.SVG{iconComfortable, iconCompact}, []string{"Comfortable rows", "Compact rows"})
}

func segmentedIcons(c *ui.Context, group string, selected *int, label string, icons []*ui.SVG, names []string) {
	var widthsBuf [4]float32
	widths := widthsBuf[:len(icons)]
	for i := range widths {
		widths[i] = 30
	}
	tabs(c, group, selected, label, widths, names, nil, func(i int, on bool) {
		pal := paletteFor(c)
		color := pal.textMuted
		if on {
			color = pal.text
		}
		ic := ui.Icon(c, icons[i]).Size(15, 15)
		ic.TextColor(ic.AnimateColor("fg", color, snap))
	})
}

func (a *App) layoutControl(c *ui.Context, group string) {
	segmentedIcons(c, group, &a.ws.diffLayout, "Diff layout", []*ui.SVG{iconUnified, iconSplit}, []string{"Unified", "Split"})
}

func notice(c *ui.Context, message string) {
	t := c.Theme()
	ui.Column(c).Padding(10, 12).Radius(8).Background(t.Danger.Alpha(0.08)).Children(func() {
		ui.Text(c, message).FontSize(12).TextColor(t.Danger).Selectable()
	})
}

func pill(c *ui.Context, text string, background, color ui.Color) ui.Element {
	return ui.Text(c, text).FontSize(11).FontWeight(600).SingleLine().Padding(1, 8).Radius(10).Background(background).TextColor(color)
}

// searchField is a capsule as AppKit's search field: a faint fill the
// backdrop shows through, a magnifier, and a clear button while it holds
// text, as Escape clears it then; focused, it rings in the accent. It gives
// the capsule, for layout and tooltips, the input, for Label and Bind, and
// whether typing or clearing changed the query.
func searchField(c *ui.Context, query *string, placeholder string) (field, input ui.Element, changed bool) {
	pal := paletteFor(c)
	accent := c.Theme().Accent
	field = ui.Row(c).Height(28).Gap(6).Padding(0, 7, 0, 9).Radius(14).AlignItems(ui.Center).
		Background(pal.searchBG).Cursor(ui.CursorText).Role(ui.RoleSearch)
	field.Children(func() {
		ui.Icon(c, iconSearch).Size(13, 13).Shrink(0).TextColor(pal.textMuted)
		input = ui.TextInputBase(c, query).Grow(1).Shrink(1).MinWidth(0).FontSize(13).TextColor(pal.text).
			Placeholder(placeholder).FocusRing(false).Search()
		changed = input.Changed()
		if *query == "" {
			return
		}
		clear := ui.ButtonBase(c).Size(16, 16).Shrink(0).Radius(8).Center().Background(pal.textFaint).
			TextColor(pal.card).Label("Clear").FocusRing(false)
		clear.Children(func() { ui.Icon(c, iconX).Size(9, 9) })
		if clear.Clicked() || input.Shortcut(0, ui.KeyEscape) {
			*query = ""
			changed = true
			input.Focus()
		}
	})
	focused := input.Focused()
	field.Border(1, either(focused, accent, ui.Transparent))
	if focused {
		field.Shadow(0, 0, 0, 2, accent.Alpha(0.3))
	}
	if field.Clicked() {
		input.Focus()
	}
	return field, input, changed
}
