package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	green  = s.Hex("#1a7f37")
	purple = s.Hex("#8250df")
	blue   = s.Hex("#0969da")
	red    = s.Hex("#cf222e")
	gray   = s.Hex("#59636e")
)

// stateColors are GitHub's colors of open, merged, closed and draft, for
// the light or the dark; the view sets them as the window is made.
type stateColors struct{ open, merged, closed, draft s.Color }

var (
	lightStates = stateColors{green, purple, red, gray}
	darkStates  = stateColors{s.Hex("#3fb950"), s.Hex("#ab7df8"), s.Hex("#f85149"), s.Hex("#9198a1")}
	states      = lightStates
)

func statusColor(i Issue) s.Color {
	switch {
	case i.Kind == KindPRs && i.State == "MERGED":
		return states.merged
	case i.Kind == KindPRs && i.State == "CLOSED":
		return states.closed
	case i.State == "OPEN" && !i.IsDraft:
		return states.open
	case i.Kind == KindIssues && i.State == "CLOSED" && i.StateReason != "NOT_PLANNED":
		return states.merged
	}
	return states.draft
}

func statusIcon(i Issue) *ui.SVG {
	if i.Kind == KindIssues {
		switch {
		case i.State == "OPEN" || i.State == "":
			return iconIssueOpen
		case i.StateReason == "NOT_PLANNED":
			return iconNotPlanned
		}
		return iconIssueClosed
	}
	switch {
	case i.State == "MERGED":
		return iconPRMerged
	case i.State == "CLOSED":
		return iconPRClosed
	case i.IsDraft:
		return iconPRDraft
	}
	return iconPROpen
}

func hexDigit(b byte) (uint8, bool) {
	switch {
	case b >= '0' && b <= '9':
		return b - '0', true
	case b >= 'a' && b <= 'f':
		return b - 'a' + 10, true
	case b >= 'A' && b <= 'F':
		return b - 'A' + 10, true
	}
	return 0, false
}

func labelColor(color string) s.Color {
	if len(color) != 6 {
		return gray
	}
	r1, ok1 := hexDigit(color[0])
	r2, ok2 := hexDigit(color[1])
	g1, ok3 := hexDigit(color[2])
	g2, ok4 := hexDigit(color[3])
	b1, ok5 := hexDigit(color[4])
	b2, ok6 := hexDigit(color[5])
	if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 {
		return gray
	}
	return s.RGB(r1<<4|r2, g1<<4|g2, b1<<4|b2)
}

func (a *App) listView(pal *palette) {
	items := a.kind.Plural()
	ui.Column().Style(s.Padding(8, 14, 0), s.Gap(8)).
		Hidden(live(func() bool { return a.chatgptReviewError == "" && a.err == "" })).
		Children(func() {
			when(func() bool { return a.chatgptReviewError != "" }, func() {
				notice(live(func() string { return a.chatgptReviewError }))
			})
			when(func() bool { return a.err != "" }, func() {
				notice(live(func() string { return "Could not load " + items + ". Refresh to try again.\n" + a.err }))
			})
		})
	// The rows scroll under the filter bar and the footer, which float on
	// them as glass.
	ui.Box().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		on(func() string { return a.repo.lower() + "_" + a.listKey() }, func(string) { a.issueList(pal) })
		ui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Height(listBarH)).PassThrough(true).
			Material(glass.ScrollEdge{Hard: true, Background: pal.card})
		ui.Box().Style(s.Position(s.Absolute), s.Bottom(0), s.Left(0), s.Right(0), s.Height(footerH)).PassThrough(true).
			Material(glass.ScrollEdge{Hard: true, Bottom: true, Background: pal.card})
		ui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0)).Children(func() { a.listHeader(pal) })
		ui.Box().Style(s.Position(s.Absolute), s.Bottom(0), s.Left(0), s.Right(0)).Children(func() { a.listFooter() })
	})
}

const (
	listBarH = 46
	footerH  = 40
)

// checkbox is a checkbox showing get, which a click asks set to change.
func checkbox(get func() bool, set func(bool)) ui.Element {
	checked := ui.NewSignal(get())
	ui.Watch(live(get), func(v, _ bool) { checked.Set(v) })
	return ui.Checkbox(checked, "").OnChange(func() {
		set(checked.Peek())
		checked.Set(get())
	})
}

func (a *App) listHeader(pal *palette) {
	items := a.kind.Plural()
	kind := a.kind.Label()
	ui.Row().Style(s.Height(listBarH), s.Gap(8), s.Padding(0, 12, 0, 16), s.Align(s.Center)).Children(func() {
		checkbox(func() bool { return a.allVisibleSelected(a.visibleIssues()) }, func(bool) { a.toggleAll() }).
			Label("Select all").Tooltip("Select all shown")
		field, input := searchField(&a.searchInput, "Filter by title, #number or author", func() { a.searchChanged(ui.Current().Now()) })
		input.Label("Filter loaded " + items).Ref(&a.searchHandle)
		field.Tooltip("Filter loaded "+items+" locally. Load more to include older "+items+". ⌘F").
			Style(s.Grow(1), s.MinWidth(140), s.MaxWidth(420))
		ui.ButtonBase().Label("Clear filters").
			Style(s.Height(26), s.Padding(0, 8), s.Radius(6), s.TextColor(pal.textMuted), s.Invisible(liveIf(func() bool { return !a.filtered() }))).
			OnClick(func() {
				a.clearFilters()
				a.listState().ScrollTo(0, s.Start)
			}).Children(func() { ui.Text("Clear").Style(s.FontSize(12)) })
		ui.Spacer()
		for _, f := range []struct {
			name  string
			value *string
		}{{allAuthors, &a.author}, {allLabels, &a.label}, {allMilestones, &a.milestone}, {allAssignees, &a.assignee}} {
			name := f.name
			filterMenu(name, bindText(f.value), func() []string { return a.filterOptions(name) }, nil, "Filter the loaded "+kind+" by "+strings.ToLower(name))
		}
		sort := ui.NewSignal(a.sort)
		ui.Watch(live(func() string { return a.sort }), func(v, _ string) { sort.Set(v) })
		tip := "Sort loaded " + kind + " by creation date, latest activity (Recently updated), or comment count."
		filterMenu("Sort "+kind, sort, func() []string { return sortOptions }, iconSort, tip).OnChange(func() {
			a.changeSort(sort.Peek())
			a.listState().ScrollTo(0, s.Start)
		})
	})
}

func (a *App) issueList(pal *palette) {
	p := a.listState()
	visible := ui.NewMemoFunc(live(a.visibleIssues), func(x, y []Issue) bool { return sliceID(x) == sliceID(y) && len(x) == len(y) })
	// Inset by the card's hairline, which the rows' opaque backgrounds
	// would cover.
	list := ui.List(visible, func(i Issue) int { return i.Number }, a.issueRow(pal, p)).
		Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(listBarH, 1, footerH, 1))
	list.ScrollbarInsets(s.Pad(listBarH, 0, footerH, 0))
	when(func() bool { return len(visible.Get()) == 0 }, func() {
		ui.Column().Style(s.Position(s.Absolute), s.Left(1), s.Right(1), s.Top(listBarH)).Children(func() {
			when(func() bool { return a.loading && len(a.issues) == 0 }, func() {
				for i := range 10 {
					ui.Row().Style(s.Gap(10), s.Padding(12, 12, 12, 46), s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Palette.Border)).Children(func() {
						ui.Box().Style(s.Width(18), s.Height(18), s.Radius(9), s.Background(s.Palette.Surface))
						ui.Column().Style(s.Gap(8), s.Grow(1)).Children(func() {
							ui.Box().Style(s.Height(14), s.Width(s.Percent(float32(65-i%3*9))), s.Radius(4), s.Background(s.Palette.Surface))
							ui.Box().Style(s.Height(10), s.Width(s.Percent(28)), s.Radius(3), s.Background(s.Palette.Surface))
						})
					})
				}
			}, func() {
				ui.Column().Style(s.Gap(10), s.Padding(72, 24), s.Align(s.Center)).Children(func() {
					ui.Text(live(func() string { t, _ := a.emptyList(); return t })).Style(s.FontSize(20), s.FontWeight(s.Bold))
					ui.Text(live(func() string { _, m := a.emptyList(); return m })).Style(s.FontSize(14), s.TextColor(s.Palette.TextMuted))
				})
			})
		})
	})
	keepPlace(list, p)
}

// emptyList is what the list says when it shows no rows.
func (a *App) emptyList() (title, message string) {
	items := a.kind.Plural()
	switch {
	case a.err != "":
		return a.kind.Label() + " could not be loaded", "Check the message above and use Refresh to try again."
	case len(a.issues) > 0:
		return "No " + items + " match your filters", "Try another search or clear the filters."
	}
	return "No " + strings.ToLower(a.state) + " " + items, "You’re all caught up."
}

func (a *App) metaText(i Issue, now time.Time) string {
	meta := "#" + strconv.Itoa(i.Number)
	if i.Kind == KindPRs && (i.IsDraft || i.State == "MERGED") {
		meta += " · " + i.status()
	}
	meta += " · " + authorName(i.Author) + " opened " + relativeTime(i.CreatedAt, now)
	if i.Kind == KindPRs && i.State == "MERGED" && i.MergedAt != "" {
		meta += " · merged " + relativeTime(i.MergedAt, now)
	}
	if i.codexReviewPassed() && i.State != "OPEN" {
		meta += " · review passed"
	}
	return meta + a.chatgptReviewMarker(i)
}

func (a *App) titleMenu(i Issue) func(m *ui.Menu) {
	return func(m *ui.Menu) {
		target := i.githubURL(a.repo)
		m.Item("Copy GitHub URL").OnClick(func() { a.copyText(target) })
		if i.Kind == KindPRs {
			m.Item("Review on ChatGPT.com").Shortcut(ui.Cmd|ui.Shift, ui.KeyR).OnClick(func() { a.startChatgptReview(target) })
		}
	}
}

// issueRow makes the rows of the list keeping p: an item chosen is lit
// in the accent, with a bar at its start, the keys' row in gray.
func (a *App) issueRow(pal *palette, p *place) func(i Issue, r ui.ListRow) {
	accent := theme().Accent
	return func(i Issue, r ui.ListRow) {
		n := i.Number
		selected := func() bool { return a.selected[n] }
		keyed := func() bool { return p.chosen == n }
		// Opaque, so that the list's own rounded hover and choice under it
		// do not show.
		row := ui.Row().Style(s.Gap(10), s.Align(s.Start), s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.divider), s.Cursor(s.CursorPointer),
			s.Dynamic(live(func() s.Attr {
				pad := float32(either(a.compact(), 8, 11))
				padding := s.Padding(pad, 16, pad, 16)
				switch {
				case selected():
					return s.Of(padding, s.Shadow(s.BoxShadow{X: 3, Color: accent, Inset: true}))
				case keyed():
					return s.Of(padding, s.Shadow(s.BoxShadow{X: 3, Color: accent.Alpha(0.55), Inset: true}))
				}
				return padding
			})),
			s.Background(color(func() s.Color {
				switch {
				case selected():
					return accent.Alpha(0.08).Over(pal.card)
				case keyed():
					return pal.rowHover.Over(pal.card)
				}
				return pal.card
			})),
			s.When(liveIf(func() bool { return !selected() && !keyed() }), s.Hover(s.Background(pal.rowHover.Over(pal.card)))),
			eased).
			Label(i.Kind.Singular() + " #" + strconv.Itoa(n) + ": " + i.Title + ". Open description and comments.").
			OnHover(func(in bool) { a.hoverRow(n, in) }).
			OnClick(func() { a.openIssue(n) })
		row.Children(func() {
			checkbox(selected, func(on bool) { a.setSelected(n, on) }).Label("Select #" + strconv.Itoa(n)).Style(s.Margin(1, 0, 0, 0))
			ui.Icon(statusIcon(i)).Style(s.TextColor(statusColor(i)), s.Width(16), s.Height(16), s.Margin(1, 0, 0, 0), s.NoShrink(true), s.AlignSelf(s.Start)).Tooltip(i.status())
			on(a.compact, func(compact bool) {
				if compact {
					a.compactBody(i)
				} else {
					a.comfortableBody(i)
				}
			})
		})
	}
}

func (a *App) titleText(i Issue) ui.Element {
	return ui.Text(i.Title).Style(s.FontSize(14), s.FontWeight(600)).Tooltip(i.Title).ContextMenu(a.titleMenu(i))
}

func (a *App) rowLabels(i Issue) {
	for _, l := range i.Labels {
		labelPill(l)
	}
	if i.hasMergeConflicts() {
		labelPill(Label{Name: "Conflicts", Color: "cf222e"}).Tooltip("Resolve merge conflicts before squash merging.")
	}
}

func (a *App) rowBadges(i Issue) {
	associationBadge(i.AuthorAssociation)
	if i.Kind == KindPRs && i.State == "OPEN" && i.codexReviewPassed() {
		passedBadge("review passed").Style(s.Height(18), s.Padding(0, 6))
		on(func() bool { return a.listMergeReady(i) }, func(ready bool) {
			if ready {
				a.listMergeButton(i)
			}
		})
	}
}

// comfortableBody is a row as GitHub's list shows it: the title and its
// labels, the details under them, and the counts in columns at the right.
func (a *App) comfortableBody(i Issue) {
	ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(5)).Children(func() {
		ui.Row().Style(s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
			a.titleText(i).Style(s.MaxLines(2))
			a.rowLabels(i)
		})
		ui.Row().Style(s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text(live(func() string { return a.metaText(i, time.Now()) })).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			a.rowBadges(i)
			if i.State == "OPEN" {
				ciSummary(i.CIState)
				reviewBadge(i.ReviewDecision)
			}
		})
	})
	ui.Row().Style(s.Gap(0), s.NoShrink(true), s.AlignSelf(s.Center), s.Align(s.Center)).Children(func() {
		if i.Kind == KindPRs {
			diffColumn(i, false)
			linkedColumn(i, false)
		}
		commentsColumn(i, false)
	})
}

// compactBody is a row of GitHub's list view: one line, then a column for
// each count, which says "—" when it has none.
func (a *App) compactBody(i Issue) {
	ui.Row().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(6), s.Align(s.Center)).Children(func() {
		a.titleText(i).Style(s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(60))
		a.rowLabels(i)
		meta := live(func() string {
			return "#" + strconv.Itoa(i.Number) + " · " + authorName(i.Author) + " · " + relativeTime(i.CreatedAt, time.Now()) + a.chatgptReviewMarker(i)
		})
		ui.Text(meta).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.NoShrink(true))
		a.rowBadges(i)
	})
	ui.Row().Style(s.Gap(0), s.NoShrink(true), s.Align(s.Center)).Children(func() {
		if i.Kind == KindPRs {
			diffColumn(i, true)
			linkedColumn(i, true)
			reviewColumn(i)
			checksColumn(i)
		}
		commentsColumn(i, true)
	})
}

// countColumn is one of a row's columns at the right, of a fixed width so
// that they line up from row to row. A compact row marks an empty one.
func countColumn(width float32, empty, dash bool, tip string, fill func()) {
	alignedColumn(width, s.Center, empty, dash, tip, fill)
}

func alignedColumn(width float32, justify s.Alignment, empty, dash bool, tip string, fill func()) {
	col := ui.Row().Style(s.Width(width), s.Height(20), s.NoShrink(true), s.Gap(4), s.Align(s.Center), s.Justify(justify))
	if empty {
		col.Children(func() {
			if dash {
				ui.Text("—").Style(s.FontSize(12), s.TextColor(paletteFor().textFaint))
			}
		})
		return
	}
	col.Tooltip(tip).Children(fill)
}

func diffColumn(i Issue, dash bool) {
	pal := paletteFor()
	tip := fmt.Sprintf("%d lines added, %d lines removed", i.Additions, i.Deletions)
	alignedColumn(96, s.End, i.Additions+i.Deletions == 0, dash, tip, func() {
		ui.Text("+"+strconv.Itoa(i.Additions)).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(pal.addText), s.FontFeatures("tnum"))
		ui.Text("−"+strconv.Itoa(i.Deletions)).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(pal.delText), s.FontFeatures("tnum"))
	})
}

func linkedColumn(i Issue, dash bool) {
	countColumn(52, i.LinkedIssues == 0, dash, "Closes "+plural(i.LinkedIssues, "issue"), func() {
		ui.Icon(iconIssueOpen).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.TextMuted))
		ui.Text(strconv.Itoa(i.LinkedIssues)).Style(s.FontSize(12.5), s.TextColor(s.Palette.TextMuted), s.FontFeatures("tnum"))
	})
}

func commentsColumn(i Issue, dash bool) {
	countColumn(56, i.Comments == 0, dash, plural(i.Comments, "comment"), func() {
		ui.Icon(iconComment).Style(s.Width(15), s.Height(15), s.TextColor(s.Palette.TextMuted))
		ui.Text(strconv.Itoa(i.Comments)).Style(s.FontSize(12.5), s.TextColor(s.Palette.TextMuted), s.FontFeatures("tnum"))
	})
}

func reviewColumn(i Issue) {
	pal := paletteFor()
	var svg *ui.SVG
	var color s.Color
	tip := ""
	switch i.ReviewDecision {
	case "APPROVED":
		svg, color, tip = iconCheck, pal.addText, "Approved"
	case "CHANGES_REQUESTED":
		svg, color, tip = iconX, pal.delText, "Changes requested"
	case "REVIEW_REQUIRED":
		svg, color, tip = iconMinus, pal.attention, "Review required"
	}
	countColumn(44, svg == nil || i.State != "OPEN", true, tip, func() {
		ui.Box().Style(s.Width(18), s.Height(18), s.Radius(9), s.Background(color), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Icon(svg).Style(s.Width(12), s.Height(12), s.TextColor(pal.card))
		})
	})
}

func checksColumn(i Issue) {
	svg, color, word := ciStyle(paletteFor(), i.CIState)
	countColumn(44, svg == nil, true, "Checks "+word, func() {
		ui.Icon(svg).Style(s.Width(14), s.Height(14), s.TextColor(color))
	})
}

// ciSummary is the checks' state among a row's details, as GitHub puts it.
func ciSummary(state string) {
	svg, color, word := ciStyle(paletteFor(), state)
	if svg == nil {
		return
	}
	ui.Row().Style(s.Gap(3), s.Align(s.Center), s.NoShrink(true)).Tooltip("Checks " + word).Children(func() {
		ui.Icon(svg).Style(s.Width(12), s.Height(12), s.TextColor(color))
		ui.Text("Checks "+word).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(color), s.SingleLine(true))
	})
}

func (a *App) listMergeButton(i Issue) {
	number := i.Number
	merging := func() bool { return a.mergeOp.loading && a.mergeOp.number == number }
	label := live(func() string {
		switch {
		case merging():
			return "Merging…"
		case a.mergeOp.errors[number] != "":
			return "Retry merge"
		}
		return "Squash & merge"
	})
	tip := live(func() string {
		if failure := a.mergeOp.errors[number]; failure != "" && !merging() {
			return "Squash merge failed: " + failure
		}
		return "Squash this pull request into its base branch."
	})
	button(label, primaryButton, func() bool { return a.mergeOp.loading || a.readyOp.loading || a.closePROp.loading }).
		Style(s.Height(22), s.Padding(0, 9), s.Radius(6), s.FontSize(11.5)).Tooltip(tip).
		Label(fmt.Sprintf("Squash merge pull request #%d", number)).
		OnClick(func() { a.squashMergeFromList(number) })
}

// listStatus is the footer's account of the list.
func (a *App) listStatus() string {
	items := a.kind.Plural()
	shown := len(a.visibleIssues())
	var status string
	switch {
	case a.err != "" && len(a.issues) > 0:
		status = fmt.Sprintf("Refresh failed · %d previously loaded %s retained", len(a.issues), items)
	case a.err != "":
		status = "Could not load " + items
	case a.loading && len(a.issues) == 0:
		status = "Loading " + items + " from GitHub…"
	case a.loading && a.listReceived:
		status = fmt.Sprintf("%d shown · loading more %s…", shown, items)
	case a.loading && a.listCached:
		status = fmt.Sprintf("%d stored %s shown · refreshing…", shown, items)
	case a.loading:
		status = "Refreshing " + items + "…"
	case a.loadedState == "":
		status = "Waiting for GitHub"
	default:
		total := a.openCount
		if a.state == "CLOSED" {
			total = a.closedCount
		}
		status = fmt.Sprintf("%d shown · %d of %s %s loaded", shown, len(a.issues), formatCount(total), strings.ToLower(a.state))
	}
	if len(a.selected) > 0 {
		status += fmt.Sprintf(" · %d selected", len(a.selected))
	}
	if a.stopCILoading {
		status += " · Stopping CI runs…"
	} else if a.stopCIMessage != "" {
		status += " · " + a.stopCIMessage
	}
	if a.storageProblem() != "" {
		status += " · Could not save " + items + " locally"
	}
	return status
}

func (a *App) listFooter() {
	items := a.kind.Plural()
	// A fixed height, so that its button coming and going moves nothing.
	ui.Row().Style(s.Height(footerH), s.NoShrink(true), s.Padding(0, 10, 0, 16), s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Text(live(a.listStatus)).Style(s.FontSize(11.5), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.Shrink(1), s.SingleLine(true), s.FontFeatures("tnum")).
			Tooltip(live(a.storageProblem))
		on(func() int {
			switch {
			case a.hasNext:
				return 1
			case a.updated != "" && !a.loading:
				return 2
			}
			return 0
		}, func(which int) {
			switch which {
			case 1:
				label := live(func() string { return either(a.loading, "Loading…", "Load more "+items) })
				button(label, neutralButton, func() bool { return a.loading }).Style(s.Height(26)).OnClick(func() { a.startFetch(true) })
			case 2:
				ui.Text(live(func() string { return "Updated at " + a.updated })).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted))
			}
		})
	})
}

// ---- Open pull request ----

func (a *App) openPRDialog() {
	open := bindBool(func() bool { return a.openPRVisible }, func(v bool) { a.openPRVisible = v })
	ui.Dialog(open, func(panel ui.Element) {
		ui.Column().Style(s.Width(380), s.Gap(10)).Children(func() {
			ui.Text("Open pull request").Style(s.FontSize(18), s.FontWeight(s.Bold))
			ui.Text(live(a.repo.String)).Style(s.FontSize(13), s.TextColor(s.Palette.TextMuted))
			text := bindText(&a.openPRText)
			submit := func() {
				a.openPRText = text.Peek()
				a.submitOpenPR()
			}
			ui.TextInput(text).Placeholder("PR number, e.g. 42").OnChange(func() { a.openPRError = "" }).OnSubmit(submit).
				Label("Pull request number").AutoFocus()
			when(func() bool { return a.openPRError != "" }, func() {
				ui.Text(live(func() string { return a.openPRError })).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
			})
			ui.Row().Style(s.Gap(8), s.Justify(s.End), s.Margin(8, 0, 0, 0)).Children(func() {
				button("Cancel", neutralButton, nil).OnClick(func() { a.openPRVisible = false })
				button("Open PR", primaryButton, nil).OnClick(submit)
			})
		})
	})
}

// filterMenu is a drop-down of the list's bar as GitHub draws it: a quiet
// label and a caret, which reads as chosen once it filters. Its options
// are read as it opens.
func filterMenu(name string, value *ui.Signal[string], options func() []string, svg *ui.SVG, tip string) ui.Element {
	pal := paletteFor()
	sel := ui.SelectBase(value)
	chosen := func() bool { return svg == nil && value.Get() != name }
	b := sel.Trigger.Label(name).Tooltip(tip).Style(s.Height(28), s.Padding(0, 8), s.Gap(6), s.Radius(6), s.Align(s.Center), s.Shrink(1), s.MinWidth(0),
		s.Background(s.Transparent), s.TextColor(func() s.Color { return either(chosen(), pal.text, pal.textMuted) }),
		s.Hover(s.Background(pal.rowHover), s.TextColor(pal.text)), eased)
	b.Children(func() {
		if svg != nil {
			ui.Icon(svg).Style(s.Width(15), s.Height(15), s.NoShrink(true))
		}
		ui.Text(value).Style(s.FontSize(13), s.SingleLine(true), s.Ellipsis("…"), s.MaxWidth(150), s.MinWidth(0), s.Shrink(1),
			s.Dynamic(func() s.Attr { return either(chosen(), s.FontWeight(600), s.Attr{}) }))
		ui.Icon(iconCaret).Style(s.Width(12), s.Height(12), s.NoShrink(true))
	})
	sel.Popup(func(panel ui.Element) {
		panel.Style(s.Padding(5), s.Radius(14), s.Shadow(s.BoxShadow{Y: 8, Blur: 24, Color: s.RGBA(0, 0, 0, 0.12)})).Material(glass.Glass{})
		ui.ScrollView().Style(s.MaxHeight(400), s.MinWidth(180)).Children(func() {
			filterItems(sel, value, options())
		})
	})
	return b
}

func filterItems(sel *ui.SelectParts[string], value *ui.Signal[string], options []string) {
	for _, opt := range options {
		sel.Item(opt).Label(opt).Style(s.Direction(s.Horizontal), s.Padding(6, 10), s.Radius(6), s.Gap(8), s.Align(s.Center),
			s.Checked(s.Background(s.Palette.Surface)),
			s.Focused(s.Background(s.Palette.Accent), s.TextColor(s.Palette.AccentText))).
			Children(func() {
				ui.Icon(iconCheck).Style(s.Width(13), s.Height(13), s.NoShrink(true), s.Invisible(func() bool { return value.Get() != opt }))
				ui.Text(opt).Style(s.FontSize(13), s.SingleLine(true))
			})
	}
}

func (a *App) setSelected(number int, on bool) {
	if on {
		a.selected[number] = true
	} else {
		delete(a.selected, number)
	}
}

func (a *App) toggleSelected(number int) { a.setSelected(number, !a.selected[number]) }
