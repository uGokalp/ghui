package main

import (
	"fmt"
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	quick = ui.Animation{Duration: 110 * time.Millisecond}
	// snap is a curve rather than a spring: a spring's long tail creeps
	// under a pixel a frame and reads as lag. This one lands in 180 ms.
	snap = ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.CubicBezier(0.25, 1, 0.5, 1)}
	// snapped animates the colors an element's style changes to as snap.
	snapped = ui.Animate(&ui.Transition{Animation: snap, Colors: true})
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

func (a *App) view() {
	c := ui.Current()
	pal := paletteFor()
	states = lightStates
	if pal.dark {
		states = darkStates
	}
	ui.Watch(live(func() string { return a.toast }), func(t, _ string) {
		if t != "" {
			c.Toast(t)
			a.toast = ""
		}
	})
	ui.Effect(func() {
		track()
		a.trackPage()
	})
	a.shortcuts()
	row := ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).OnScrollAfter(a.swipeInput)
	backdrop(row, pal)
	row.Children(func() {
		width := ui.NewSignal(a.ws.sidebarWidth)
		ui.Watch(live(func() float32 { return a.ws.sidebarWidth }), func(v, _ float32) { width.Set(v) })
		ui.Watch(width.Get, func(v, _ float32) {
			if a.ws.sidebarWidth != v {
				act(func() { a.ws.sidebarWidth = v })
			}
		})
		ui.Split(width, func() { a.sidebar(pal) }, func() { a.main(pal) }).Gap(0).
			Limits(ui.SplitLimits{FirstMin: sidebarMinWidth, FirstMax: sidebarMaxWidth}).Reset(sidebarWidth).
			Style(s.Width(s.Fill), s.Height(s.Fill))
	})
	a.openPRDialog()
	a.ws.renameDialog()
	a.paletteView(pal)
	a.settingsView(pal)
}

// main is the window beside the sidebar: the tabs over the card.
func (a *App) main(pal *palette) {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.Padding(cardGap, cardGap, cardGap, 0)).DragWindow().Children(func() {
		a.tabStrip(pal)
		ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Radius(cardRadius), s.Background(pal.card), paned(pal), s.Overflow(s.Clip)).Children(func() {
			a.toolbar(pal)
			swiped := ui.AnimateTo(live(a.swipeShown), snap)
			page := ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch),
				s.Dynamic(func() s.Attr {
					if x := swiped.Get(); x != 0 {
						return s.X(-x * swipeShift)
					}
					return s.Attr{}
				}))
			page.Children(func() {
				on(a.screen, func(string) {
					enter := s.Enter(s.Opacity(0))
					if a.navigated != 0 {
						// Back slides the page in from the left, forward from the right.
						enter = s.Enter(s.Opacity(0), s.X(float32(a.navigated)*36))
						a.navigated = 0
					}
					ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Align(s.Stretch), enter,
						ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 150 * time.Millisecond}, Opacity: true, Pose: true})).Children(func() {
						switch {
						case a.activeIssue > 0 && a.diffVisible:
							a.diffView(pal)
						case a.activeIssue > 0:
							a.detailView()
						case a.inboxShown:
							a.inboxView(pal)
						default:
							a.listView(pal)
						}
					})
				})
			})
			a.swipeArrow(pal, swiped)
		})
	})
}

// typing tells whether a text field has the keys, which single-letter
// shortcuts leave to it. A binding reading it follows the focus.
func (a *App) typing() bool {
	return a.pal.open || a.openPRVisible || a.ws.settings.open ||
		a.searchHandle.Focused() || a.diffFilterHandle.Focused() || a.commentHandle.Focused() || a.lineDraftHandle.Focused()
}

// iconButton is a quiet square button with an icon, as in a toolbar.
func iconButton[T ui.StringValue](svg *ui.SVG, tip T) ui.Element {
	pal := paletteFor()
	b := ui.ButtonBase().Label(tip).Tooltip(tip).Style(s.Width(28), s.Height(26), s.Radius(6), s.Align(s.Center), s.Justify(s.Center),
		s.Background(s.Transparent), s.TextColor(pal.textMuted),
		s.Hover(s.Background(pal.rowHover), s.TextColor(s.Palette.Text)),
		s.Pressed(s.Background(pal.rowHover.Alpha(0.1)), s.TextColor(s.Palette.Text)),
		s.Disabled(s.Opacity(0.4), s.Background(s.Transparent), s.TextColor(pal.textMuted)),
		eased)
	b.Children(func() { ui.Icon(svg).Style(s.Width(16), s.Height(16)) })
	return b
}

// chip is a pull request's number by its state's icon: the icon alone in
// the state's color, the number in the text's.
func chip(svg *ui.SVG, label string, color s.Color) ui.Element {
	pal := paletteFor()
	return ui.Row().Style(s.Gap(5), s.Padding(0, 4), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		if svg != nil {
			ui.Icon(svg).Style(s.Width(15), s.Height(15), s.TextColor(color))
		}
		ui.Text(label).Style(s.FontSize(13.5), s.FontWeight(500), s.TextColor(pal.textMuted), s.SingleLine(true), s.FontFeatures("tnum"))
	})
}

// tabs is a segmented control whose face slides to the segment chosen.
// Each segment has a fixed width, so a count that arrives moves nothing.
// selected follows the state; pick, when given, chooses a segment.
func tabs(selected func() int, label string, widths []float32, labels []string, pick func(i int), segment func(i int, on func() bool)) {
	pal := paletteFor()
	const pad, gap = 2, 2
	selected = live(selected)
	chosen := ui.NewSignal(selected())
	ui.Watch(selected, func(v, _ int) { chosen.Set(v) })
	ui.Watch(chosen.Get, func(v, _ int) {
		if v != selected() && pick != nil {
			act(func() { pick(v) })
		}
	})
	seg := ui.SegmentedBase(chosen)
	track := seg.Group.Label(label).Style(s.Padding(pad), s.Gap(gap), s.Radius(8))
	left := ui.AnimateTo(func() float32 {
		x := float32(pad)
		for i := range chosen.Get() {
			x += widths[i] + gap
		}
		return x
	}, snap)
	width := ui.AnimateTo(func() float32 { return widths[chosen.Get()] }, snap)
	face, dark := pal.segFace, pal.dark
	// The face is painted under the segments, so their labels stay on it,
	// raised as the sidebar's chosen row is.
	drawn(track.Draw(func(p *ui.Painter, r ui.Rect) {
		f := ui.Rect{X: r.X + float32(math.Round(float64(left.Peek()))), Y: r.Y + pad, W: float32(math.Round(float64(width.Peek()))), H: r.H - 2*pad}
		if dark {
			p.Fill(f, s.RGBA(255, 255, 255, 0.08), 6)
			p.Fill(ui.Rect{X: f.X + 1, Y: f.Y + 1, W: f.W - 2, H: f.H - 2}, face, 5)
			return
		}
		p.Shadow(f, 6, 0, 0.5, 2, 0, s.RGBA(0, 0, 0, 0.05))
		p.Shadow(f, 6, 0, 0, 0, 0.5, s.RGBA(0, 0, 0, 0.06))
		p.Fill(f, face, 6)
	}), left, width)
	track.Children(func() {
		for i, w := range widths {
			on := func() bool { return chosen.Get() == i }
			seg.Segment().Label(labels[i]).Style(s.Height(26), s.Width(w), s.Radius(6), s.Align(s.Center), s.Justify(s.Center),
				s.Background(s.Transparent), s.When(func() bool { return !on() }, s.Hover(s.Background(pal.rowHover))), eased).
				Children(func() {
					ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() { segment(i, on) })
				})
		}
	})
}

func tabLabel[T ui.StringValue](text T, on func() bool) {
	pal := paletteFor()
	ui.Text(text).Style(s.FontSize(12.5), s.FontWeight(600), s.SingleLine(true), s.FontFeatures("tnum"),
		s.TextColor(func() s.Color { return either(on(), pal.text, pal.textMuted) }), snapped)
}

func tabIcon(svg *ui.SVG, on func() bool) {
	pal := paletteFor()
	ui.Icon(svg).Style(s.Width(13), s.Height(13), s.TextColor(func() s.Color { return either(on(), pal.textMuted, pal.textFaint) }), snapped)
}

func tabCount(text func() string, on func() bool) {
	pal := paletteFor()
	ui.Text(text).Style(s.FontSize(11.5), s.FontWeight(600), s.SingleLine(true), s.FontFeatures("tnum"),
		s.TextColor(func() s.Color { return either(on(), pal.textMuted, pal.textFaint) }), snapped)
}

// toolbar is the card's header, beside the window's controls, which drags
// the window.
func (a *App) toolbar(pal *palette) {
	ui.Row().Style(s.Height(headerH), s.NoShrink(true), s.Padding(0, 10, 0, 14), s.Gap(8), s.Align(s.Center),
		s.BorderWidth(s.Pad(0, 0, 1, 0)), s.BorderColor(pal.divider)).DragWindow().Children(func() {
		loading := live(func() bool { l, _ := a.toolbarRefresh(); return l })
		when(func() bool { return a.activeIssue > 0 }, func() {
			iconButton(iconBack, live(func() string {
				return either(a.canGoBack(), "Back", "Back to "+a.kind.Label()) + a.hint("back")
			})).OnClick(a.historyBack)
		})
		on(func() int {
			switch {
			case a.activeIssue == 0 && a.inboxShown:
				return 0
			case a.activeIssue == 0:
				return 1
			}
			return 2
		}, func(which int) {
			switch which {
			case 0:
				ui.Text("Inbox").Style(s.FontSize(14), s.FontWeight(650), s.SingleLine(true), s.NoShrink(true))
				ui.Text("across your repositories").Style(s.FontSize(12.5), s.TextColor(pal.textMuted), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
			case 1:
				ui.Text(live(func() string { return either(a.kind == KindPRs, "Pull requests", "Issues") })).
					Style(s.FontSize(14), s.FontWeight(650), s.SingleLine(true), s.NoShrink(true))
				ui.Text(live(a.repo.String)).Style(s.FontSize(12.5), s.TextColor(pal.textMuted), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
				a.stateTabs()
			default:
				on(func() string {
					return fmt.Sprintf("%d %s", a.activeIssue, a.detail.Issue.status())
				}, func(string) {
					issue := a.detail.Issue
					chip(statusIcon(issue), fmt.Sprintf("#%d", a.activeIssue), statusColor(issue)).Style(s.NoShrink(true)).Tooltip(issue.status())
				})
				title := live(func() string { return a.detail.Issue.Title })
				ui.Text(title).Style(s.FontSize(13.5), s.FontWeight(620), s.SingleLine(true), s.Shrink(1), s.MinWidth(0)).Tooltip(title)
			}
		})
		// The spinner has its room always, so that it comes and goes in place.
		ui.Box().Style(s.Width(16), s.Height(16), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Show(loading, func() {
				ui.Spinner().Label("Loading").Style(s.Width(14), s.Height(14))
			})
		})
		ui.Spacer()
		// A discussion and its files share the bar: the tabs stay where
		// they are, and the controls of each take the same room.
		when(func() bool { return a.activeIssue > 0 && a.kind == KindPRs }, a.detailTabs)
		when(func() bool { return a.activeIssue == 0 && !a.inboxShown }, a.densityControl)
		when(func() bool { return a.activeIssue > 0 }, func() {
			ui.Row().Style(s.Width(146), s.NoShrink(true), s.Gap(8), s.Justify(s.End), s.Align(s.Center)).Children(func() {
				when(func() bool { return a.diffVisible }, a.diffControls, func() {
					ui.ButtonBase().Label("Jump to comments").Tooltip(live(func() string { return "Jump to comments" + a.hint("item.comments") })).
						Disabled(live(func() bool { return !a.detailLoaded && !a.detailCommentsLoaded })).
						OnClick(func() { a.jumpToComments = true }).
						Style(s.Height(26), s.Padding(0, 8), s.Gap(5), s.Radius(6), s.Align(s.Center), s.TextColor(pal.textMuted),
							s.Hover(s.Background(pal.rowHover)), eased).
						Children(func() {
							ui.Icon(iconComment).Style(s.Width(15), s.Height(15))
							ui.Text(live(func() string { return itoa(a.detail.Issue.Comments) })).Style(s.FontSize(12), s.FontFeatures("tnum"))
						})
				})
			})
			iconButton(iconExternal, "Open on GitHub").OnClick(func() {
				target := a.detail.Issue.githubURL(a.repo)
				if a.diffVisible {
					target += "/files"
				}
				openBrowser(target)
			})
		})
		iconButton(iconRefresh, live(func() string { _, tip := a.toolbarRefresh(); return tip })).
			Disabled(live(func() bool {
				l, _ := a.toolbarRefresh()
				return l || (a.activeIssue > 0 && !a.diffVisible && (a.merging() || a.markingReady() || a.closingIssue() || a.closingPR()))
			})).OnClick(a.refresh)
	})
}

// toolbarRefresh is whether what the card shows is loading, and what
// refreshing it does.
func (a *App) toolbarRefresh() (loading bool, tip string) {
	refresh := a.hint("refresh")
	switch {
	case a.diffVisible:
		return a.diffLoading, "Refresh the diff" + refresh
	case a.activeIssue > 0:
		return a.detailLoading, "Refresh " + strings.ToLower(a.kind.Singular()) + " and comments" + refresh
	case a.inboxShown:
		return a.ws.inbox.loading, "Refresh the inbox" + refresh
	}
	return a.loading, "Refresh " + a.kind.Plural() + refresh
}

func (a *App) diffControls() {
	anyOpen := func() bool { return a.diffLoaded && len(a.diffFiles) > 0 && a.layoutDiff().openFiles > 0 }
	on(anyOpen, func(open bool) {
		svg, tip := iconUnfold, "Expand all files"
		if open {
			svg, tip = iconFold, "Collapse all files"
		}
		iconButton(svg, tip).Disabled(live(func() bool { return !a.diffLoaded || len(a.diffFiles) == 0 })).
			OnClick(func() { a.setAllFolded(anyOpen()) })
	})
	hiding := func() bool { return a.ws.whitespace == 1 }
	iconButton(iconWhitespace, live(func() string {
		return either(hiding(), "Show whitespace changes", "Hide whitespace changes") + a.hint("files.whitespace")
	})).Style(s.When(liveIf(hiding), s.Background(s.Palette.Accent.Alpha(0.14)), s.TextColor(s.Palette.Accent))).
		OnClick(a.toggleWhitespace)
	a.layoutControl()
}

func (a *App) toggleWhitespace() { a.ws.whitespace = 1 - a.ws.whitespace }

func (a *App) whitespaceControl() {
	hide := bindBool(func() bool { return a.ws.whitespace == 1 }, func(v bool) { a.ws.whitespace = b2i(v) })
	ui.Switch(hide, "").Label("Hide whitespace changes")
}

// stateTabs choose open or closed items, with their counts.
func (a *App) stateTabs() {
	count := func(i int) func() string {
		return live(func() string {
			if a.loadedState == "" && a.openCount+a.closedCount == 0 {
				return ""
			}
			return formatCount([2]int{a.openCount, a.closedCount}[i])
		})
	}
	names := [2]string{"Open", "Closed"}
	pick := func(i int) { a.selectState([]string{"OPEN", "CLOSED"}[i]) }
	tabs(func() int { return a.stateTab }, "Open or closed", []float32{92, 104}, names[:], pick, func(i int, on func() bool) {
		tabLabel(names[i], on)
		tabCount(count(i), on)
	})
}

// detailTabs switch a pull request between its discussion and its files.
func (a *App) detailTabs() {
	files := live(func() string {
		if n := a.detail.Issue.ChangedFiles; n > 0 {
			return formatCount(n)
		}
		return ""
	})
	pick := func(i int) {
		if i == 1 {
			a.showDiff()
		} else {
			a.closeDiff()
		}
	}
	tabs(func() int { return b2i(a.diffVisible) }, "Conversation or files changed", []float32{110, 126}, []string{"Conversation", "Files changed"}, pick, func(i int, on func() bool) {
		if i == 0 {
			tabIcon(iconComment, on)
			tabLabel("Conversation", on)
			return
		}
		tabIcon(iconFile, on)
		tabLabel("Files", on)
		tabCount(files, on)
	})
}

func (a *App) densityControl() {
	segmentedIcons(&a.ws.density, "Row density", []*ui.SVG{iconComfortable, iconCompact}, []string{"Comfortable rows", "Compact rows"})
}

func segmentedIcons(selected *int, label string, icons []*ui.SVG, names []string) {
	widths := make([]float32, len(icons))
	for i := range widths {
		widths[i] = 30
	}
	pal := paletteFor()
	tabs(func() int { return *selected }, label, widths, names, func(i int) { *selected = i }, func(i int, on func() bool) {
		ui.Icon(icons[i]).Style(s.Width(15), s.Height(15), s.TextColor(func() s.Color { return either(on(), pal.text, pal.textMuted) }), snapped)
	})
}

func (a *App) layoutControl() {
	segmentedIcons(&a.ws.diffLayout, "Diff layout", []*ui.SVG{iconUnified, iconSplit}, []string{"Unified", "Split"})
}

func notice[T ui.StringValue](message T) {
	ui.Column().Style(s.Padding(10, 12), s.Radius(8), s.Background(s.Palette.Danger.Alpha(0.08))).Children(func() {
		ui.Text(message).Style(s.FontSize(12), s.TextColor(s.Palette.Danger)).Selectable()
	})
}

func pill(text string, background, color s.Color) ui.Element {
	return ui.Text(text).Style(s.FontSize(11), s.FontWeight(600), s.SingleLine(true), s.Padding(1, 8), s.Radius(10), s.Background(background), s.TextColor(color))
}

// searchField is a capsule as AppKit's search field: a faint fill the
// backdrop shows through, a magnifier, and a clear button while it holds
// text, as Escape clears it then; focused, it rings in the accent. It gives
// the capsule, for layout and tooltips, and the input, for Label and Ref;
// changed runs as typing or clearing changes the query.
func searchField(query *string, placeholder string, changed func()) (field ui.Element, input *ui.TextInputElement) {
	pal := paletteFor()
	text := bindText(query)
	edited := func() {
		*query = text.Peek()
		if changed != nil {
			changed()
		}
	}
	var focused func() bool
	field = ui.Row().Role(ui.RoleSearch).Style(s.Height(28), s.Gap(6), s.Padding(0, 7, 0, 9), s.Radius(14), s.Align(s.Center),
		s.Background(pal.searchBG), s.Cursor(s.CursorText), s.BorderWidth(1),
		s.BorderColor(func() s.Color { return either(focused != nil && focused(), s.Palette.Accent, s.Transparent) }),
		s.Dynamic(func() s.Attr {
			if focused != nil && focused() {
				return s.Shadow(s.BoxShadow{Spread: 2, Color: s.Palette.Accent.Alpha(0.3)})
			}
			return s.Attr{}
		}))
	field.Children(func() {
		ui.Icon(iconSearch).Style(s.Width(13), s.Height(13), s.NoShrink(true), s.TextColor(pal.textMuted))
		input = ui.TextInputBase(text).Placeholder(placeholder).Search().OnChange(edited)
		input.FocusRing(false).Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.FontSize(13), s.TextColor(pal.text))
		clear := func() {
			text.Set("")
			edited()
			input.Focus()
		}
		input.OnShortcut(0, ui.KeyEscape, func() {
			if text.Peek() != "" {
				clear()
			}
		})
		ui.Show(func() bool { return text.Get() != "" }, func() {
			ui.ButtonBase().Label("Clear").FocusRing(false).OnClick(clear).
				Style(s.Width(16), s.Height(16), s.NoShrink(true), s.Radius(8), s.Align(s.Center), s.Justify(s.Center),
					s.Background(pal.textFaint), s.TextColor(pal.card)).
				Children(func() { ui.Icon(iconX).Style(s.Width(9), s.Height(9)) })
		})
	})
	focused = input.Focused
	field.OnClick(func() { input.Focus() })
	return field, input
}
