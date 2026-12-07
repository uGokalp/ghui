package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
)

var (
	green  = ui.Hex("#1a7f37")
	purple = ui.Hex("#8250df")
	blue   = ui.Hex("#0969da")
	red    = ui.Hex("#cf222e")
	gray   = ui.Hex("#59636e")
)

// stateColors are GitHub's colors of open, merged, closed and draft, for
// the light or the dark; the view sets them each frame.
type stateColors struct{ open, merged, closed, draft ui.Color }

var (
	lightStates = stateColors{green, purple, red, gray}
	darkStates  = stateColors{ui.Hex("#3fb950"), ui.Hex("#ab7df8"), ui.Hex("#f85149"), ui.Hex("#9198a1")}
	states      = lightStates
)

func statusColor(i Issue) ui.Color {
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

func labelColor(color string) ui.Color {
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
	return ui.RGB(r1<<4|r2, g1<<4|g2, b1<<4|b2)
}

func (a *App) listView(c *ui.Context, pal *palette) {
	a.applySearchWhenDue(c)
	visible := a.visibleIssues()
	items := a.kind.Plural()
	if a.chatgptReviewError != "" || a.err != "" {
		ui.Column(c).Padding(8, 14, 0).Gap(8).Children(func() {
			if a.chatgptReviewError != "" {
				notice(c, a.chatgptReviewError)
			}
			if a.err != "" {
				notice(c, "Could not load "+items+". Refresh to try again.\n"+a.err)
			}
		})
	}
	// The rows scroll under the filter bar and the footer, which float on
	// them as glass.
	ui.Box(c).Grow(1).MinHeight(0).Children(func() {
		a.issueList(c, visible)
		ui.Box(c).Absolute().Top(0).Left(0).Right(0).Height(listBarH).PassThrough().
			Material(glass.ScrollEdge{Hard: true, Background: pal.card})
		ui.Box(c).Absolute().Bottom(0).Left(0).Right(0).Height(footerH).PassThrough().
			Material(glass.ScrollEdge{Hard: true, Bottom: true, Background: pal.card})
		ui.Box(c).Absolute().Top(0).Left(0).Right(0).Children(func() { a.listHeader(c, pal, visible) })
		ui.Box(c).Absolute().Bottom(0).Left(0).Right(0).Children(func() { a.listFooter(c, pal, visible) })
	})
}

const (
	listBarH = 46
	footerH  = 40
)

func (a *App) listHeader(c *ui.Context, pal *palette, visible []Issue) {
	items := a.kind.Plural()
	kind := a.kind.Label()
	ui.Row(c).Height(listBarH).Gap(8).Padding(0, 12, 0, 16).AlignItems(ui.Center).Children(func() {
		all := a.allVisibleSelected(visible)
		if ui.Checkbox(c, &all, "").Label("Select all").Tooltip("Select all shown").Changed() {
			a.toggleAll()
		}
		field, input, changed := searchField(c.Key("search"), &a.searchInput, "Filter by title, #number or author")
		input.Label("Filter loaded " + items).Bind(&a.searchHandle)
		field.Tooltip("Filter loaded " + items + " locally. Load more to include older " + items + ". ⌘F").
			Grow(1).MinWidth(140).MaxWidth(420)
		if changed {
			a.searchChanged(c.Now())
			c.After(searchDelay)
		}
		clear := ui.ButtonBase(c).Height(26).Padding(0, 8).Radius(6).Label("Clear filters").TextColor(pal.textMuted)
		if !a.filtered() {
			clear.Invisible()
		}
		clear.OnClick(func() {
			a.clearFilters()
			a.listState().ScrollTo(0, ui.Start)
		}).Children(func() { ui.Text(c, "Clear").FontSize(12) })
		ui.Spacer(c)
		for _, f := range []struct {
			name  string
			value *string
		}{{allAuthors, &a.author}, {allLabels, &a.label}, {allMilestones, &a.milestone}, {allAssignees, &a.assignee}} {
			filterMenu(c, f.name, f.value, a.filterOptions(f.name), nil, "Filter the loaded "+kind+" by "+strings.ToLower(f.name))
		}
		sort := a.sort
		tip := "Sort loaded " + kind + " by creation date, latest activity (Recently updated), or comment count."
		if filterMenu(c, "Sort "+kind, &sort, sortOptions, iconSort, tip).Changed() {
			a.changeSort(sort)
			a.listState().ScrollTo(0, ui.Start)
		}
	})
}

func (a *App) issueList(c *ui.Context, visible []Issue) {
	t := c.Theme()
	state := a.listState()
	state.Key = func(i int) any { return boxedInt(visible[i].Number) }
	state.SelectionColor = paletteFor(c).rowHover
	now := time.Now()
	// Inset by the card's hairline, which the rows' opaque backgrounds
	// would cover.
	list := ui.List(c, state, len(visible)).Fill().Padding(listBarH, 1, footerH, 1).ScrollbarInsets(listBarH, 0, footerH, 0).Children(func() {
		if len(visible) > 0 {
			return
		}
		if a.loading && len(a.issues) == 0 {
			for i := range 10 {
				ui.Row(c).Gap(10).Padding(12, 12, 12, 46).BorderWidth(0, 0, 1, 0).BorderColor(t.Border).Children(func() {
					ui.Box(c).Size(18, 18).Radius(9).Background(t.Surface)
					ui.Column(c).Gap(8).Grow(1).Children(func() {
						ui.Box(c).Height(14).WidthPercent(float32(65 - i%3*9)).Radius(4).Background(t.Surface)
						ui.Box(c).Height(10).WidthPercent(28).Radius(3).Background(t.Surface)
					})
				})
			}
			return
		}
		items := a.kind.Plural()
		title, message := "No "+strings.ToLower(a.state)+" "+items, "You’re all caught up."
		switch {
		case a.err != "":
			title, message = a.kind.Label()+" could not be loaded", "Check the message above and use Refresh to try again."
		case len(a.issues) > 0:
			title, message = "No "+items+" match your filters", "Try another search or clear the filters."
		}
		ui.Column(c).Gap(10).Padding(72, 24).AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontSize(20).Bold()
			ui.Text(c, message).FontSize(14).TextColor(t.TextMuted)
		})
	})
	list.Rows(func(row ui.ListRow) { a.issueRow(row, visible[row.Index], now) })
	if list.Submitted() {
		a.openKeyRow()
	}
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
		if m.Item("Copy GitHub URL").Chosen() {
			a.copyText(target)
		}
		if i.Kind == KindPRs && m.Item("Review on ChatGPT.com").Shortcut(ui.Cmd|ui.Shift, ui.KeyR).Chosen() {
			a.startChatgptReview(target)
		}
	}
}

func (a *App) issueRow(r ui.ListRow, i Issue, now time.Time) {
	c := r.Context
	t := c.Theme()
	pal := paletteFor(c)
	selected := a.selected[i.Number]
	pad := float32(11)
	if a.compact() {
		pad = 8
	}
	row := ui.Row(c).Gap(10).Padding(pad, 16, pad, 16).AlignItems(ui.Start).BorderWidth(0, 0, 1, 0).BorderColor(pal.divider).
		Cursor(ui.CursorPointer).Label(i.Kind.Singular() + " #" + strconv.Itoa(i.Number) + ": " + i.Title + ". Open description and comments.")
	bg := ui.Transparent
	switch {
	case selected:
		bg = t.Accent.Alpha(0.08)
		row.InsetShadow(3, 0, 0, 0, t.Accent)
	case r.Selected():
		bg = pal.rowHover
		row.InsetShadow(3, 0, 0, 0, t.Accent.Alpha(0.55))
	case r.Hovered():
		bg = pal.rowHover
	}
	if r.Hovered() {
		a.hoverRow(c, i.Number)
	}
	// Opaque, so that the list's own rounded hover and choice under it
	// do not show.
	row.Background(row.AnimateColor("bg", bg.Over(pal.card), quick))
	if row.RowClicked() {
		a.openIssue(i.Number)
	}
	row.Children(func() {
		checked := selected
		if ui.Checkbox(c.Key("select"), &checked, "").Label("Select #"+strconv.Itoa(i.Number)).Margin(1, 0, 0, 0).Changed() {
			a.setSelected(i.Number, checked)
		}
		ui.Icon(c, statusIcon(i)).TextColor(statusColor(i)).Size(16, 16).Margin(1, 0, 0, 0).Shrink(0).Tooltip(i.status())
		if a.compact() {
			a.compactBody(c, i, now)
		} else {
			a.comfortableBody(c, i, now)
		}
	})
}

func (a *App) titleText(c *ui.Context, i Issue) ui.Element {
	return ui.Text(c, i.Title).FontSize(14).FontWeight(600).Tooltip(i.Title).ContextMenu(a.titleMenu(i))
}

func (a *App) rowLabels(c *ui.Context, i Issue) {
	for _, l := range i.Labels {
		labelPill(c, l)
	}
	if i.hasMergeConflicts() {
		labelPill(c, Label{Name: "Conflicts", Color: "cf222e"}).Tooltip("Resolve merge conflicts before squash merging.")
	}
}

func (a *App) rowBadges(c *ui.Context, i Issue) {
	associationBadge(c, i.AuthorAssociation)
	if i.Kind == KindPRs && i.State == "OPEN" && i.codexReviewPassed() {
		passedBadge(c, "review passed").Height(18).Padding(0, 6)
		if a.listMergeReady(i) {
			a.listMergeButton(c, i)
		}
	}
}

// comfortableBody is a row as GitHub's list shows it: the title and its
// labels, the details under them, and the counts in columns at the right.
func (a *App) comfortableBody(c *ui.Context, i Issue, now time.Time) {
	t := c.Theme()
	ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(5).Children(func() {
		ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
			a.titleText(c, i).MaxLines(2)
			a.rowLabels(c, i)
		})
		ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, a.metaText(i, now)).FontSize(12).TextColor(t.TextMuted)
			a.rowBadges(c, i)
			if i.State == "OPEN" {
				ciSummary(c, i.CIState)
				reviewBadge(c, i.ReviewDecision)
			}
		})
	})
	ui.Row(c).Gap(0).Shrink(0).AlignSelf(ui.Center).AlignItems(ui.Center).Children(func() {
		if i.Kind == KindPRs {
			diffColumn(c, i, false)
			linkedColumn(c, i, false)
		}
		commentsColumn(c, i, false)
	})
}

// compactBody is a row of GitHub's list view: one line, then a column for
// each count, which says "—" when it has none.
func (a *App) compactBody(c *ui.Context, i Issue, now time.Time) {
	t := c.Theme()
	ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(6).AlignItems(ui.Center).Children(func() {
		a.titleText(c, i).SingleLine().Ellipsis("…").Shrink(1).MinWidth(60)
		a.rowLabels(c, i)
		meta := "#" + strconv.Itoa(i.Number) + " · " + authorName(i.Author) + " · " + relativeTime(i.CreatedAt, now) + a.chatgptReviewMarker(i)
		ui.Text(c, meta).FontSize(12).TextColor(t.TextMuted).SingleLine().Shrink(0)
		a.rowBadges(c, i)
	})
	ui.Row(c).Gap(0).Shrink(0).AlignItems(ui.Center).Children(func() {
		if i.Kind == KindPRs {
			diffColumn(c, i, true)
			linkedColumn(c, i, true)
			reviewColumn(c, i)
			checksColumn(c, i)
		}
		commentsColumn(c, i, true)
	})
}

// countColumn is one of a row's columns at the right, of a fixed width so
// that they line up from row to row. A compact row marks an empty one.
func countColumn(c *ui.Context, width float32, empty, dash bool, tip string, fill func()) {
	alignedColumn(c, width, ui.Center, empty, dash, tip, fill)
}

func alignedColumn(c *ui.Context, width float32, justify ui.Align, empty, dash bool, tip string, fill func()) {
	col := ui.Row(c).Width(width).Height(20).Shrink(0).Gap(4).AlignItems(ui.Center).Justify(justify)
	if empty {
		col.Children(func() {
			if dash {
				ui.Text(c, "—").FontSize(12).TextColor(paletteFor(c).textFaint)
			}
		})
		return
	}
	col.Tooltip(tip).Children(fill)
}

func diffColumn(c *ui.Context, i Issue, dash bool) {
	pal := paletteFor(c)
	tip := fmt.Sprintf("%d lines added, %d lines removed", i.Additions, i.Deletions)
	alignedColumn(c, 96, ui.End, i.Additions+i.Deletions == 0, dash, tip, func() {
		ui.Text(c, "+"+strconv.Itoa(i.Additions)).FontSize(12).FontWeight(600).TextColor(pal.addText).FontFeatures("tnum")
		ui.Text(c, "−"+strconv.Itoa(i.Deletions)).FontSize(12).FontWeight(600).TextColor(pal.delText).FontFeatures("tnum")
	})
}

func linkedColumn(c *ui.Context, i Issue, dash bool) {
	t := c.Theme()
	countColumn(c, 52, i.LinkedIssues == 0, dash, "Closes "+plural(i.LinkedIssues, "issue"), func() {
		ui.Icon(c, iconIssueOpen).Size(14, 14).TextColor(t.TextMuted)
		ui.Text(c, strconv.Itoa(i.LinkedIssues)).FontSize(12.5).TextColor(t.TextMuted).FontFeatures("tnum")
	})
}

func commentsColumn(c *ui.Context, i Issue, dash bool) {
	t := c.Theme()
	countColumn(c, 56, i.Comments == 0, dash, plural(i.Comments, "comment"), func() {
		ui.Icon(c, iconComment).Size(15, 15).TextColor(t.TextMuted)
		ui.Text(c, strconv.Itoa(i.Comments)).FontSize(12.5).TextColor(t.TextMuted).FontFeatures("tnum")
	})
}

func reviewColumn(c *ui.Context, i Issue) {
	pal := paletteFor(c)
	var svg *ui.SVG
	var color ui.Color
	tip := ""
	switch i.ReviewDecision {
	case "APPROVED":
		svg, color, tip = iconCheck, pal.addText, "Approved"
	case "CHANGES_REQUESTED":
		svg, color, tip = iconX, pal.delText, "Changes requested"
	case "REVIEW_REQUIRED":
		svg, color, tip = iconMinus, pal.attention, "Review required"
	}
	countColumn(c, 44, svg == nil || i.State != "OPEN", true, tip, func() {
		ui.Box(c).Size(18, 18).Radius(9).Background(color).Center().Children(func() {
			ui.Icon(c, svg).Size(12, 12).TextColor(pal.card)
		})
	})
}

func checksColumn(c *ui.Context, i Issue) {
	svg, color, word := ciStyle(paletteFor(c), i.CIState)
	countColumn(c, 44, svg == nil, true, "Checks "+word, func() {
		ui.Icon(c, svg).Size(14, 14).TextColor(color)
	})
}

// ciSummary is the checks' state among a row's details, as GitHub puts it.
func ciSummary(c *ui.Context, state string) {
	svg, color, word := ciStyle(paletteFor(c), state)
	if svg == nil {
		return
	}
	ui.Row(c).Gap(3).AlignItems(ui.Center).Shrink(0).Tooltip("Checks " + word).Children(func() {
		ui.Icon(c, svg).Size(12, 12).TextColor(color)
		ui.Text(c, "Checks "+word).FontSize(11).FontWeight(600).TextColor(color).SingleLine()
	})
}

func (a *App) listMergeButton(c *ui.Context, i Issue) {
	merging := a.mergeOp.loading && a.mergeOp.number == i.Number
	failure := a.mergeOp.errors[i.Number]
	label, tip := "Squash & merge", "Squash this pull request into its base branch."
	switch {
	case merging:
		label = "Merging…"
	case failure != "":
		label, tip = "Retry merge", "Squash merge failed: "+failure
	}
	number := i.Number
	button(c, label, primaryButton, a.mergeOp.loading || a.readyOp.loading || a.closePROp.loading).
		Height(22).Padding(0, 9).Radius(6).FontSize(11.5).Tooltip(tip).
		Label(fmt.Sprintf("Squash merge pull request #%d", number)).
		OnClick(func() { a.squashMergeFromList(number) })
}

func (a *App) listFooter(c *ui.Context, pal *palette, visible []Issue) {
	t := c.Theme()
	items := a.kind.Plural()
	var status string
	switch {
	case a.err != "" && len(a.issues) > 0:
		status = fmt.Sprintf("Refresh failed · %d previously loaded %s retained", len(a.issues), items)
	case a.err != "":
		status = "Could not load " + items
	case a.loading && len(a.issues) == 0:
		status = "Loading " + items + " from GitHub…"
	case a.loading && a.listReceived:
		status = fmt.Sprintf("%d shown · loading more %s…", len(visible), items)
	case a.loading && a.listCached:
		status = fmt.Sprintf("%d stored %s shown · refreshing…", len(visible), items)
	case a.loading:
		status = "Refreshing " + items + "…"
	case a.loadedState == "":
		status = "Waiting for GitHub"
	default:
		total := a.openCount
		if a.state == "CLOSED" {
			total = a.closedCount
		}
		status = fmt.Sprintf("%d shown · %d of %s %s loaded", len(visible), len(a.issues), formatCount(total), strings.ToLower(a.state))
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
	// A fixed height, so that its button coming and going moves nothing.
	ui.Row(c).Height(footerH).Shrink(0).Padding(0, 10, 0, 16).Gap(8).AlignItems(ui.Center).Children(func() {
		text := ui.Text(c, status).FontSize(11.5).TextColor(t.TextMuted).Grow(1).Shrink(1).SingleLine().FontFeatures("tnum")
		if problem := a.storageProblem(); problem != "" {
			text.Tooltip(problem)
		}
		switch {
		case a.hasNext:
			label := "Load more " + items
			if a.loading {
				label = "Loading…"
			}
			button(c, label, neutralButton, a.loading).Height(26).OnClick(func() { a.startFetch(true) })
		case a.updated != "" && !a.loading:
			ui.Text(c, "Updated at "+a.updated).FontSize(11).TextColor(t.TextMuted)
		}
	})
}

// ---- Open pull request ----

func (a *App) openPRDialog(c *ui.Context) {
	t := c.Theme()
	ui.Modal(c, &a.openPRVisible, func() {
		ui.Column(c).Width(380).Gap(10).Children(func() {
			ui.Text(c, "Open pull request").FontSize(18).Bold()
			ui.Text(c, a.repo.String()).FontSize(13).TextColor(t.TextMuted)
			input := ui.TextInput(c, &a.openPRText).Placeholder("PR number, e.g. 42").Label("Pull request number").AutoFocus()
			if input.Changed() {
				a.openPRError = ""
			}
			if input.Submitted() {
				a.submitOpenPR()
			}
			if a.openPRError != "" {
				ui.Text(c, a.openPRError).FontSize(12).TextColor(t.Danger)
			}
			ui.Row(c).Gap(8).Justify(ui.End).Margin(8, 0, 0, 0).Children(func() {
				button(c, "Cancel", neutralButton, false).OnClick(func() { a.openPRVisible = false })
				button(c, "Open PR", primaryButton, false).OnClick(a.submitOpenPR)
			})
		})
	})
}

// filterMenu is a drop-down of the list's bar as GitHub draws it: a quiet
// label and a caret, which reads as chosen once it filters.
func filterMenu(c *ui.Context, name string, value *string, options []string, svg *ui.SVG, tip string) ui.Element {
	pal := paletteFor(c)
	sel := ui.SelectBase(c.Key("filter_"+name), value)
	b := sel.Trigger.Height(28).Padding(0, 8).Gap(6).Radius(6).AlignItems(ui.Center).Shrink(1).MinWidth(0).
		Label(name).Tooltip(tip)
	chosen := svg == nil && *value != name
	fg := pal.textMuted
	if chosen || b.Hovered() {
		fg = pal.text
	}
	b.Background(b.AnimateColor("bg", either(b.Hovered(), pal.rowHover, ui.Transparent), quick)).TextColor(fg)
	b.Children(func() {
		if svg != nil {
			ui.Icon(c, svg).Size(15, 15).Shrink(0)
		}
		label := ui.Text(c, *value).FontSize(13).SingleLine().Ellipsis("…").MaxWidth(150).MinWidth(0).Shrink(1)
		if chosen {
			label.FontWeight(600)
		}
		ui.Icon(c, iconCaret).Size(12, 12).Shrink(0)
	})
	sel.Popup(func(panel ui.Element) {
		panel.Margin(4, 0, 0, 0).Padding(5).Radius(14).Material(glass.Glass{}).Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, 0.12))
		ui.Scroll(c).MaxHeight(400).MinWidth(180).Children(func() {
			filterItems(c, sel, value, options)
		})
	})
	return b
}

func filterItems(c *ui.Context, sel ui.SelectParts[string], value *string, options []string) {
	t := c.Theme()
	for _, opt := range options {
		item := sel.Item(opt).Padding(6, 10).Radius(6).Gap(8).AlignItems(ui.Center)
		switch {
		case item.Highlighted():
			item.Background(t.Accent).TextColor(t.AccentText)
		case opt == *value:
			item.Background(t.Surface)
		}
		item.Children(func() {
			check := ui.Icon(c, iconCheck).Size(13, 13).Shrink(0)
			if opt != *value {
				check.Invisible()
			}
			ui.Text(c, opt).FontSize(13).SingleLine()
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
