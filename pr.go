package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

type labelPaletteEntry struct {
	bg, border, text ui.Color
}

var labelColorCache = [2]map[string]labelPaletteEntry{{}, {}}

// labelPill draws a label as GitHub does in the dark and on its new
// light theme: a tint of the label's color, an edge of it, and its color
// made legible for text, rather than a solid fill of any color.
func labelPill(c *ui.Context, l Label) ui.Element {
	pal := paletteFor(c)
	idx := 0
	if pal.dark {
		idx = 1
	}
	entry, ok := labelColorCache[idx][l.Color]
	if !ok {
		base := labelColor(l.Color)
		entry = labelPaletteEntry{bg: base.Alpha(0.16), border: base.Alpha(0.4), text: legible(base, pal.dark)}
		if len(labelColorCache[idx]) >= 512 {
			clear(labelColorCache[idx])
		}
		labelColorCache[idx][l.Color] = entry
	}
	return centeredBadge(c, 20, 7).Radius(10).Background(entry.bg).Border(1, entry.border).Children(func() {
		ui.Text(c, l.Name).FontSize(11.5).FontWeight(600).TextColor(entry.text).SingleLine()
	})
}

// centeredBadge is a pill of a fixed height whose text centers in it; a
// text given the height itself sits at its top.
func centeredBadge(c *ui.Context, height, padding float32) ui.Element {
	return ui.Row(c).Height(height).Padding(0, padding).AlignItems(ui.Center).Shrink(0)
}

// legible moves a color toward white in the dark, or black in the light,
// until text in it reads on the card.
func legible(col ui.Color, dark bool) ui.Color {
	toward := ui.RGB(0, 0, 0)
	if dark {
		toward = ui.RGB(255, 255, 255)
	}
	for i := 0; i < 10; i++ {
		l := luminance(col)
		if (dark && l >= 0.45) || (!dark && l <= 0.22) {
			break
		}
		col = mix(col, toward, 0.2)
	}
	return col
}

func luminance(c ui.Color) float32 {
	return (0.2126*float32(c.R) + 0.7152*float32(c.G) + 0.0722*float32(c.B)) / 255
}

func mix(a, b ui.Color, t float32) ui.Color {
	at := func(x, y uint8) uint8 { return uint8(float32(x) + (float32(y)-float32(x))*t + 0.5) }
	return ui.RGB(at(a.R, b.R), at(a.G, b.G), at(a.B, b.B))
}

var associations = map[string]string{
	"OWNER": "Owner", "MEMBER": "Member", "COLLABORATOR": "Collaborator", "CONTRIBUTOR": "Contributor",
	"FIRST_TIME_CONTRIBUTOR": "First-time contributor", "FIRST_TIMER": "First-time contributor",
}

// associationBadge says who the author is to the repository, as GitHub's
// rows do: Member, Contributor and so on.
func associationBadge(c *ui.Context, association string) {
	name := associations[association]
	if name == "" {
		return
	}
	outlineBadge(c, name)
}

// outlineBadge is a word in an outlined pill, as GitHub marks a bot or a
// member beside their name.
func outlineBadge(c *ui.Context, name string) {
	pal := paletteFor(c)
	centeredBadge(c, 17, 6).Radius(9).Border(1, pal.textFaint.Alpha(0.5)).Children(func() {
		ui.Text(c, name).FontSize(10.5).FontWeight(500).TextColor(pal.textMuted).SingleLine()
	})
}

// reviewBadge is the review's verdict, when there is one.
func reviewBadge(c *ui.Context, decision string) {
	pal := paletteFor(c)
	var svg *ui.SVG
	var label string
	var color ui.Color
	switch decision {
	case "APPROVED":
		svg, label, color = iconCheck, "Approved", pal.addText
	case "CHANGES_REQUESTED":
		svg, label, color = iconX, "Changes requested", pal.delText
	case "REVIEW_REQUIRED":
		svg, label, color = iconEye, "Review required", pal.textMuted
	default:
		return
	}
	ui.Row(c).Gap(3).AlignItems(ui.Center).Shrink(0).Children(func() {
		ui.Icon(c, svg).Size(11, 11).TextColor(color)
		ui.Text(c, label).FontSize(11).FontWeight(600).TextColor(color).SingleLine()
	})
}

func ciStyle(pal *palette, state string) (*ui.SVG, ui.Color, string) {
	switch state {
	case "SUCCESS":
		return iconCheck, pal.addText, "passed"
	case "FAILURE", "ERROR":
		return iconX, pal.delText, "failed"
	case "PENDING", "EXPECTED":
		return iconPending, pal.attention, "running"
	case "CANCELLED":
		return iconSkipped, pal.textMuted, "cancelled"
	case "NEUTRAL":
		return iconSkipped, pal.textMuted, "skipped"
	}
	return nil, ui.Transparent, ""
}

// ciIcon is the state of a pull request's checks, by its title, as on
// GitHub: a check, a cross or a dot.
func ciIcon(c *ui.Context, state string) {
	svg, color, word := ciStyle(paletteFor(c), state)
	if svg == nil {
		return
	}
	ui.Icon(c, svg).Size(13, 13).TextColor(color).Shrink(0).Tooltip("Checks " + word)
}

func compareChecks(a, b Check) int { return checkRank(a.State) - checkRank(b.State) }

func checkRank(state string) int {
	switch state {
	case "FAILURE":
		return 0
	case "PENDING":
		return 1
	case "CANCELLED":
		return 2
	case "SUCCESS":
		return 3
	}
	return 4
}

func checksSummary(checks []Check) string {
	counts := map[string]int{}
	for _, ch := range checks {
		counts[ch.State]++
	}
	var parts []string
	for _, p := range []struct{ state, word string }{{"FAILURE", "failing"}, {"PENDING", "running"}, {"CANCELLED", "cancelled"}, {"SUCCESS", "successful"}, {"NEUTRAL", "skipped"}} {
		if n := counts[p.state]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, p.word))
		}
	}
	return strings.Join(parts, ", ")
}

// branchLine is what a pull request merges, beside its state, as GitHub's
// header says it: who wants to merge which branch into which.
func (a *App) branchLine(c *ui.Context, issue Issue, now time.Time) {
	pal := paletteFor(c)
	muted := func(text string) { ui.Text(c, text).FontSize(14).TextColor(pal.textMuted).SingleLine() }
	who, verb := authorName(issue.Author), " wants to merge into"
	if issue.State == "MERGED" {
		verb = " merged into"
		if issue.MergedBy != "" {
			who = issue.MergedBy
		}
	}
	ui.Row(c).Gap(5).Wrap().AlignItems(ui.Center).Margin(0, 0, 0, 2).Children(func() {
		ui.Text(c, who).FontSize(14).FontWeight(600).SingleLine()
		muted(verb)
		a.branchChip(c.Key("base"), issue.BaseRef)
		muted("from")
		a.branchChip(c.Key("head"), issue.HeadRef)
		head := issue.HeadRef
		copyHead := ui.ButtonBase(c.Key("copy_head")).Size(24, 24).Radius(5).Center().Label("Copy branch name").Tooltip("Copy " + head)
		copyHead.Background(copyHead.AnimateColor("bg", either(copyHead.Hovered(), pal.rowHover, ui.Transparent), quick))
		copyHead.OnClick(func() { a.copyText(head) }).Children(func() { ui.Icon(c, iconCopy).Size(13, 13).TextColor(pal.textMuted) })
		if issue.State == "MERGED" && issue.MergedAt != "" {
			ui.Text(c, relativeTime(issue.MergedAt, now)).FontSize(14).TextColor(pal.textMuted).SingleLine().Tooltip("Merged at " + formatTimestamp(issue.MergedAt))
		}
		muted("·")
		muted(plural(issue.ChangedFiles, "file"))
		lineCounts(c, issue.Additions, issue.Deletions, 13.5)
		if marker := a.chatgptReviewMarker(issue); marker != "" {
			muted(marker)
		}
		review := ui.ButtonBase(c.Key("review")).Height(24).Padding(0, 6).Radius(5).Label("Review changes").Tooltip("Show the files changed")
		review.Background(review.AnimateColor("bg", either(review.Hovered(), c.Theme().Accent.Alpha(0.1), ui.Transparent), quick))
		review.OnClick(a.showDiff).Children(func() {
			ui.Text(c, "Review changes →").FontSize(13.5).FontWeight(600).TextColor(c.Theme().Accent)
		})
	})
}

// mergeSection is one row of the merge box: a state in a tinted circle,
// what it says, and what it offers on its right.
func mergeSection(c *ui.Context, svg *ui.SVG, color ui.Color, title, detail string, trailing func()) {
	pal := paletteFor(c)
	ui.Row(c).Padding(14, 16).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Size(32, 32).Radius(16).Center().Shrink(0).Background(color.Alpha(0.16)).Children(func() {
			ui.Icon(c, svg).Size(16, 16).TextColor(color)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, title).FontSize(14.5).FontWeight(650)
			if detail != "" {
				ui.Text(c, detail).FontSize(13.5).TextColor(pal.textMuted)
			}
		})
		if trailing != nil {
			trailing()
		}
	})
}

// mergeBox is GitHub's box under a pull request's conversation: the
// review, the checks, whether the branch merges, and the merge button.
func (a *App) mergeBox(c *ui.Context, now time.Time) {
	issue := a.detail.Issue
	pal := paletteFor(c)
	edge := pal.text.Alpha(0.12)
	var sections []func()
	if issue.State == "MERGED" {
		detail := "The changes are in " + issue.BaseRef + "."
		if issue.MergedAt != "" {
			detail = fmt.Sprintf("Merged into %s %s.", issue.BaseRef, relativeTime(issue.MergedAt, now))
		}
		sections = append(sections, func() {
			mergeSection(c, iconPRMerged, purple, "Pull request successfully merged and closed", detail, nil)
		})
	} else if issue.State == "CLOSED" {
		sections = append(sections, func() {
			mergeSection(c, iconPRClosed, states.closed, "Closed with unmerged commits", "This pull request is closed.", nil)
		})
	} else {
		if svg, color, title, detail := reviewState(pal, issue.ReviewDecision); svg != nil {
			sections = append(sections, func() { mergeSection(c, svg, color, title, detail, nil) })
		}
		if len(issue.Checks) > 0 {
			sections = append(sections, func() { a.checksSection(c, issue) })
		}
		sections = append(sections, func() {
			svg, color, title, detail := mergeability(pal, issue)
			mergeSection(c, svg, color, title, detail, nil)
		}, func() { a.mergeActions(c, issue) })
	}
	ui.Column(c.Key("merge_box")).Radius(8).Border(1, edge).Clip().Margin(4, 0, 0, 0).Children(func() {
		for k, section := range sections {
			if k > 0 {
				ui.Box(c).Height(1).FillWidth().Background(edge)
			}
			section()
		}
	})
	for _, e := range []struct {
		op     *writeOp
		prefix string
	}{{&a.readyOp, "Pull request could not be marked ready: "}, {&a.mergeOp, "Squash merge failed: "}} {
		if err := e.op.errors[a.activeIssue]; a.kind == KindPRs && err != "" {
			notice(c, e.prefix+err)
		}
	}
}

func reviewState(pal *palette, decision string) (*ui.SVG, ui.Color, string, string) {
	switch decision {
	case "APPROVED":
		return iconCheck, pal.addText, "Changes approved", "This pull request has an approving review."
	case "CHANGES_REQUESTED":
		return iconX, pal.delText, "Changes requested", "A reviewer asked for changes before this merges."
	case "REVIEW_REQUIRED":
		return iconEye, pal.attention, "Review required", "At least one approving review is required to merge."
	}
	return nil, ui.Transparent, "", ""
}

func mergeability(pal *palette, issue Issue) (*ui.SVG, ui.Color, string, string) {
	switch {
	case issue.hasMergeConflicts():
		return iconAlert, pal.delText, "This branch has conflicts that must be resolved", "Resolve them and refresh before squash merging."
	case issue.IsDraft:
		return iconPRDraft, pal.textMuted, "This pull request is still a work in progress", "Draft pull requests must be marked ready before merging."
	case issue.Mergeable == "MERGEABLE":
		return iconCheck, pal.addText, "No conflicts with the base branch", "Merging can be performed automatically."
	}
	return iconPending, pal.textMuted, "Checking whether this merges", "GitHub has not yet said whether the branch merges cleanly."
}

func (a *App) mergeActions(c *ui.Context, issue Issue) {
	pal := paletteFor(c)
	ui.Row(c).Padding(12, 16).Gap(12).Wrap().AlignItems(ui.Center).Background(pal.chip).Children(func() {
		if issue.IsDraft {
			label := "Ready for review"
			if a.markingReady() {
				label = "Marking ready…"
			}
			button(c.Key("ready"), label, primaryButton, !a.canMarkReady()).
				Tooltip("Mark this draft pull request ready for review on GitHub.").
				Label(fmt.Sprintf("Mark pull request #%d ready for review", issue.Number)).OnClick(a.startMarkReady)
		} else {
			label := "Squash and merge"
			if a.merging() {
				label = "Merging…"
			}
			tip := "Squash this pull request into " + issue.BaseRef + "."
			if issue.hasMergeConflicts() {
				tip = "Resolve merge conflicts and refresh before squash merging."
			}
			button(c.Key("squash"), label, primaryButton, !a.canSquashMerge()).Tooltip(tip).
				Label(fmt.Sprintf("Squash merge pull request #%d", issue.Number)).OnClick(a.squashMergeCurrent)
		}
		if issue.codexReviewPassed() {
			passedBadge(c, "Review passed").Tooltip("Codex reviewed this pull request and found no issues.")
		}
		ui.Spacer(c)
		if !issue.IsDraft {
			ui.Text(c, "Squashes the commits into one on "+issue.BaseRef).FontSize(13).TextColor(pal.textMuted).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		}
	})
}

// checksSection lists the checks of a pull request's last commit, failing
// ones first; the passing ones fold behind a row while there are many.
func (a *App) checksSection(c *ui.Context, issue Issue) {
	pal := paletteFor(c)
	checks := issue.Checks
	if !slices.IsSortedFunc(checks, compareChecks) {
		// Rows cached before checks were sorted on arrival.
		checks = slices.Clone(checks)
		slices.SortStableFunc(checks, compareChecks)
	}
	shown := checks
	const folded = 6
	if !a.checksExpanded && len(checks) > folded {
		shown = checks[:folded]
	}
	svg, color, _ := ciStyle(pal, issue.CIState)
	title := "Checks"
	switch issue.CIState {
	case "SUCCESS":
		title = "All checks have passed"
	case "FAILURE", "ERROR":
		title = "Some checks were not successful"
	case "PENDING", "EXPECTED":
		title = "Some checks haven’t completed yet"
	}
	if svg == nil {
		svg, color = iconPending, pal.textMuted
	}
	ui.Column(c.Key("checks")).Children(func() {
		mergeSection(c, svg, color, title, checksSummary(checks), func() {
			target := issue.githubURL(a.repo) + "/checks"
			iconButton(c, iconExternal, "Open checks on GitHub").OnClick(func() { openBrowser(target) })
		})
		ui.Column(c).Padding(0, 0, 6).Children(func() {
			keys := uniqueKeys(shown)
			for k, ch := range shown {
				url := ch.URL
				row := ui.ButtonBase(c.Key(keys[k])).Height(30).Padding(0, 16, 0, 60).Gap(8).
					AlignItems(ui.Center).Justify(ui.Start).Label(ch.Name).Tooltip("Open " + ch.Name).Disabled(url == "")
				row.Background(row.AnimateColor("bg", either(row.Hovered(), pal.rowHover, ui.Transparent), quick))
				row.OnClick(func() { openBrowser(url) }).Children(func() {
					ciIcon(c, ch.State)
					if ch.Workflow != "" {
						ui.Text(c, ch.Workflow+" /").FontSize(13.5).TextColor(pal.textMuted).SingleLine().Shrink(0)
					}
					ui.Text(c, ch.Name).FontSize(13.5).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
				})
			}
			if len(checks) > folded {
				label := fmt.Sprintf("Show all %d checks", len(checks))
				if a.checksExpanded {
					label = "Show fewer checks"
				}
				more := ui.ButtonBase(c.Key("checks_more")).Height(30).Padding(0, 16, 0, 60).Justify(ui.Start).AlignItems(ui.Center).Label(label)
				more.Background(more.AnimateColor("bg", either(more.Hovered(), pal.rowHover, ui.Transparent), quick))
				more.OnClick(func() { a.checksExpanded = !a.checksExpanded }).Children(func() {
					ui.Text(c, label).FontSize(13).FontWeight(600).TextColor(c.Theme().Accent)
				})
			}
		})
	})
}
