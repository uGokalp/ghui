package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type labelPaletteEntry struct {
	bg, border, text s.Color
}

var labelColorCache = [2]map[string]labelPaletteEntry{{}, {}}

// labelPill draws a label as GitHub does in the dark and on its new
// light theme: a tint of the label's color, an edge of it, and its color
// made legible for text, rather than a solid fill of any color.
func labelPill(l Label) ui.Element {
	pal := paletteFor()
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
	return centeredBadge(20, 7).Style(s.Radius(10), s.Background(entry.bg), s.BorderWidth(1), s.BorderColor(entry.border)).Children(func() {
		ui.Text(l.Name).Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(entry.text), s.SingleLine(true))
	})
}

// centeredBadge is a pill of a fixed height whose text centers in it; a
// text given the height itself sits at its top.
func centeredBadge(height, padding float32) ui.Element {
	return ui.Row().Style(s.Height(height), s.Padding(0, padding), s.Align(s.Center), s.NoShrink(true))
}

// legible moves a color toward white in the dark, or black in the light,
// until text in it reads on the card.
func legible(col s.Color, dark bool) s.Color {
	toward := s.RGB(0, 0, 0)
	if dark {
		toward = s.RGB(255, 255, 255)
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

func luminance(c s.Color) float32 {
	return (0.2126*float32(c.R) + 0.7152*float32(c.G) + 0.0722*float32(c.B)) / 255
}

func mix(a, b s.Color, t float32) s.Color {
	at := func(x, y uint8) uint8 { return uint8(float32(x) + (float32(y)-float32(x))*t + 0.5) }
	return s.RGB(at(a.R, b.R), at(a.G, b.G), at(a.B, b.B))
}

var associations = map[string]string{
	"OWNER": "Owner", "MEMBER": "Member", "COLLABORATOR": "Collaborator", "CONTRIBUTOR": "Contributor",
	"FIRST_TIME_CONTRIBUTOR": "First-time contributor", "FIRST_TIMER": "First-time contributor",
}

// associationBadge says who the author is to the repository, as GitHub's
// rows do: Member, Contributor and so on.
func associationBadge(association string) {
	name := associations[association]
	if name == "" {
		return
	}
	outlineBadge(name)
}

// outlineBadge is a word in an outlined pill, as GitHub marks a bot or a
// member beside their name.
func outlineBadge(name string) {
	pal := paletteFor()
	centeredBadge(17, 6).Style(s.Radius(9), s.BorderWidth(1), s.BorderColor(pal.textFaint.Alpha(0.5))).Children(func() {
		ui.Text(name).Style(s.FontSize(10.5), s.FontWeight(500), s.TextColor(pal.textMuted), s.SingleLine(true))
	})
}

// reviewBadge is the review's verdict, when there is one.
func reviewBadge(decision string) {
	pal := paletteFor()
	var svg *ui.SVG
	var label string
	var color s.Color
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
	ui.Row().Style(s.Gap(3), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		ui.Icon(svg).Style(s.Width(11), s.Height(11), s.TextColor(color))
		ui.Text(label).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(color), s.SingleLine(true))
	})
}

func ciStyle(pal *palette, state string) (*ui.SVG, s.Color, string) {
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
	return nil, s.Transparent, ""
}

// ciIcon is the state of a pull request's checks, by its title, as on
// GitHub: a check, a cross or a dot.
func ciIcon(state string) {
	svg, color, word := ciStyle(paletteFor(), state)
	if svg == nil {
		return
	}
	ui.Icon(svg).Style(s.Width(13), s.Height(13), s.TextColor(color), s.NoShrink(true)).Tooltip("Checks " + word)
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

// hoverFill is a quiet control's fill: none, and fill as the pointer is
// over it, eased in and out.
func hoverFill(fill s.Color) s.Attr {
	return s.Of(s.Background(s.Transparent), s.Hover(s.Background(fill)), eased)
}

// branchLine is what a pull request merges, beside its state, as GitHub's
// header says it: who wants to merge which branch into which.
func (a *App) branchLine(issue Issue) {
	pal := paletteFor()
	muted := func(text string) {
		ui.Text(text).Style(s.FontSize(14), s.TextColor(pal.textMuted), s.SingleLine(true))
	}
	who, verb := authorName(issue.Author), " wants to merge into"
	if issue.State == "MERGED" {
		verb = " merged into"
		if issue.MergedBy != "" {
			who = issue.MergedBy
		}
	}
	ui.Row().Style(s.Gap(5), s.Wrap(true), s.Align(s.Center), s.Margin(0, 0, 0, 2)).Children(func() {
		ui.Text(who).Style(s.FontSize(14), s.FontWeight(600), s.SingleLine(true))
		muted(verb)
		a.branchChip(issue.BaseRef)
		muted("from")
		a.branchChip(issue.HeadRef)
		head := issue.HeadRef
		ui.ButtonBase().Label("Copy branch name").Tooltip("Copy "+head).
			Style(s.Width(24), s.Height(24), s.Radius(5), s.Align(s.Center), s.Justify(s.Center), hoverFill(pal.rowHover)).
			OnClick(func() { a.copyText(head) }).Children(func() {
			ui.Icon(iconCopy).Style(s.Width(13), s.Height(13), s.TextColor(pal.textMuted))
		})
		if issue.State == "MERGED" && issue.MergedAt != "" {
			mergedAt := issue.MergedAt
			ui.Text(live(func() string { return relativeTime(mergedAt, time.Now()) })).
				Style(s.FontSize(14), s.TextColor(pal.textMuted), s.SingleLine(true)).Tooltip("Merged at " + formatTimestamp(mergedAt))
		}
		muted("·")
		muted(plural(issue.ChangedFiles, "file"))
		lineCounts(issue.Additions, issue.Deletions, 13.5)
		if marker := a.chatgptReviewMarker(issue); marker != "" {
			muted(marker)
		}
		ui.ButtonBase().Label("Review changes").Tooltip("Show the files changed").
			Style(s.Height(24), s.Padding(0, 6), s.Radius(5), hoverFill(s.Palette.Accent.Alpha(0.1))).
			OnClick(a.showDiff).Children(func() {
			ui.Text("Review changes →").Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(s.Palette.Accent))
		})
	})
}

// mergeSection is one row of the merge box: a state in a tinted circle,
// what it says, and what it offers on its right. detail is a string, or a
// function of one to follow.
func mergeSection[D ui.StringValue](svg *ui.SVG, color s.Color, title string, detail D, trailing func()) {
	pal := paletteFor()
	ui.Row().Style(s.Padding(14, 16), s.Gap(12), s.Align(s.Center)).Children(func() {
		ui.Box().Style(s.Width(32), s.Height(32), s.Radius(16), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Background(color.Alpha(0.16))).Children(func() {
			ui.Icon(svg).Style(s.Width(16), s.Height(16), s.TextColor(color))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(title).Style(s.FontSize(14.5), s.FontWeight(650))
			if text, ok := any(detail).(string); !ok || text != "" {
				ui.Text(detail).Style(s.FontSize(13.5), s.TextColor(pal.textMuted))
			}
		})
		if trailing != nil {
			trailing()
		}
	})
}

// mergeBox is GitHub's box under a pull request's conversation: the
// review, the checks, whether the branch merges, and the merge button.
func (a *App) mergeBox(issue Issue, checksExpanded bool) {
	pal := paletteFor()
	edge := pal.text.Alpha(0.12)
	var sections []func()
	if issue.State == "MERGED" {
		sections = append(sections, func() {
			if issue.MergedAt == "" {
				mergeSection(iconPRMerged, purple, "Pull request successfully merged and closed", "The changes are in "+issue.BaseRef+".", nil)
				return
			}
			mergeSection(iconPRMerged, purple, "Pull request successfully merged and closed", live(func() string {
				return fmt.Sprintf("Merged into %s %s.", issue.BaseRef, relativeTime(issue.MergedAt, time.Now()))
			}), nil)
		})
	} else if issue.State == "CLOSED" {
		sections = append(sections, func() {
			mergeSection(iconPRClosed, states.closed, "Closed with unmerged commits", "This pull request is closed.", nil)
		})
	} else {
		if svg, color, title, detail := reviewState(pal, issue.ReviewDecision); svg != nil {
			sections = append(sections, func() { mergeSection(svg, color, title, detail, nil) })
		}
		if len(issue.Checks) > 0 {
			sections = append(sections, func() { a.checksSection(issue, checksExpanded) })
		}
		sections = append(sections, func() {
			svg, color, title, detail := mergeability(pal, issue)
			mergeSection(svg, color, title, detail, nil)
		}, func() { a.mergeActions(issue) })
	}
	ui.Column().Style(s.Radius(8), s.BorderWidth(1), s.BorderColor(edge), s.Overflow(s.Clip), s.Margin(4, 0, 0, 0)).Children(func() {
		for k, section := range sections {
			if k > 0 {
				ui.Box().Style(s.Height(1), s.Width(s.Fill), s.Background(edge))
			}
			section()
		}
	})
	for _, e := range []struct {
		op     *writeOp
		prefix string
	}{{&a.readyOp, "Pull request could not be marked ready: "}, {&a.mergeOp, "Squash merge failed: "}} {
		failure := func() string {
			if a.kind != KindPRs {
				return ""
			}
			return e.op.errors[a.activeIssue]
		}
		when(func() bool { return failure() != "" }, func() {
			notice(live(func() string { return e.prefix + failure() }))
		})
	}
}

func reviewState(pal *palette, decision string) (*ui.SVG, s.Color, string, string) {
	switch decision {
	case "APPROVED":
		return iconCheck, pal.addText, "Changes approved", "This pull request has an approving review."
	case "CHANGES_REQUESTED":
		return iconX, pal.delText, "Changes requested", "A reviewer asked for changes before this merges."
	case "REVIEW_REQUIRED":
		return iconEye, pal.attention, "Review required", "At least one approving review is required to merge."
	}
	return nil, s.Transparent, "", ""
}

func mergeability(pal *palette, issue Issue) (*ui.SVG, s.Color, string, string) {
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

func (a *App) mergeActions(issue Issue) {
	pal := paletteFor()
	ui.Row().Style(s.Padding(12, 16), s.Gap(12), s.Wrap(true), s.Align(s.Center), s.Background(pal.chip)).Children(func() {
		if issue.IsDraft {
			label := live(func() string { return either(a.markingReady(), "Marking ready…", "Ready for review") })
			button(label, primaryButton, func() bool { return !a.canMarkReady() }).
				Tooltip("Mark this draft pull request ready for review on GitHub.").
				Label(fmt.Sprintf("Mark pull request #%d ready for review", issue.Number)).OnClick(a.startMarkReady)
		} else {
			label := live(func() string { return either(a.merging(), "Merging…", "Squash and merge") })
			tip := "Squash this pull request into " + issue.BaseRef + "."
			if issue.hasMergeConflicts() {
				tip = "Resolve merge conflicts and refresh before squash merging."
			}
			button(label, primaryButton, func() bool { return !a.canSquashMerge() }).Tooltip(tip).
				Label(fmt.Sprintf("Squash merge pull request #%d", issue.Number)).OnClick(a.squashMergeCurrent)
		}
		if issue.codexReviewPassed() {
			passedBadge("Review passed").Tooltip("Codex reviewed this pull request and found no issues.")
		}
		ui.Spacer()
		if !issue.IsDraft {
			ui.Text("Squashes the commits into one on "+issue.BaseRef).Style(s.FontSize(13), s.TextColor(pal.textMuted), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
		}
	})
}

// checksSection lists the checks of a pull request's last commit, failing
// ones first; the passing ones fold behind a row while there are many.
func (a *App) checksSection(issue Issue, expanded bool) {
	pal := paletteFor()
	checks := issue.Checks
	if !slices.IsSortedFunc(checks, compareChecks) {
		// Rows cached before checks were sorted on arrival.
		checks = slices.Clone(checks)
		slices.SortStableFunc(checks, compareChecks)
	}
	shown := checks
	const folded = 6
	if !expanded && len(checks) > folded {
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
	ui.Column().Children(func() {
		mergeSection(svg, color, title, checksSummary(checks), func() {
			target := issue.githubURL(a.repo) + "/checks"
			iconButton(iconExternal, "Open checks on GitHub").OnClick(func() { openBrowser(target) })
		})
		ui.Column().Style(s.Padding(0, 0, 6)).Children(func() {
			for _, ch := range shown {
				url := ch.URL
				ui.ButtonBase().Label(ch.Name).Tooltip("Open "+ch.Name).Disabled(url == "").
					Style(s.Height(30), s.Padding(0, 16, 0, 60), s.Gap(8), s.Align(s.Center), s.Justify(s.Start), hoverFill(pal.rowHover)).
					OnClick(func() { openBrowser(url) }).Children(func() {
					ciIcon(ch.State)
					if ch.Workflow != "" {
						ui.Text(ch.Workflow+" /").Style(s.FontSize(13.5), s.TextColor(pal.textMuted), s.SingleLine(true), s.NoShrink(true))
					}
					ui.Text(ch.Name).Style(s.FontSize(13.5), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
				})
			}
			if len(checks) > folded {
				label := fmt.Sprintf("Show all %d checks", len(checks))
				if expanded {
					label = "Show fewer checks"
				}
				ui.ButtonBase().Label(label).
					Style(s.Height(30), s.Padding(0, 16, 0, 60), s.Justify(s.Start), s.Align(s.Center), hoverFill(pal.rowHover)).
					OnClick(func() { a.checksExpanded = !a.checksExpanded }).Children(func() {
					ui.Text(label).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(s.Palette.Accent))
				})
			}
		})
	})
}
