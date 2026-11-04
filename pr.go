package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
)

// labelPill draws a label as GitHub does in the dark and on its new
// light theme: a tint of the label's color, an edge of it, and its color
// made legible for text, rather than a solid fill of any color.
func labelPill(c *ui.Context, l Label) ui.Element {
	pal := paletteFor(c)
	base := labelColor(l.Color)
	text := legible(base, pal.dark)
	return ui.Text(c, l.Name).FontSize(11.5).FontWeight(600).SingleLine().Padding(0, 7).Height(20).Radius(10).
		Background(base.Alpha(0.16)).Border(1, base.Alpha(0.4)).TextColor(text).Shrink(0)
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
	pal := paletteFor(c)
	ui.Text(c, name).FontSize(10.5).FontWeight(500).TextColor(pal.textMuted).SingleLine().Padding(0, 6).Height(17).
		Radius(9).Border(1, pal.textFaint.Alpha(0.5)).Shrink(0)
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

// checksCard lists the checks of a pull request's last commit, failing
// ones first; the passing ones fold behind a row while there are many.
func (a *App) checksCard(c *ui.Context, issue Issue) {
	if len(issue.Checks) == 0 {
		return
	}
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
	ui.Column(c.Key("checks")).Radius(10).Border(1, pal.divider).Clip().Children(func() {
		ui.Row(c).Height(40).Padding(0, 14).Gap(8).AlignItems(ui.Center).Background(pal.chip).Children(func() {
			ciIcon(c, issue.CIState)
			ui.Text(c, "Checks").FontSize(13).FontWeight(650)
			ui.Text(c, checksSummary(checks)).FontSize(12).TextColor(pal.textMuted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
			target := issue.githubURL(a.repo) + "/checks"
			iconButton(c, iconExternal, "Open checks on GitHub").OnClick(func() { openBrowser(target) })
		})
		for k, ch := range shown {
			url := ch.URL
			row := ui.ButtonBase(c.Key("check_"+strconv.Itoa(k))).Height(32).Padding(0, 14).Gap(8).
				AlignItems(ui.Center).Justify(ui.Start).BorderWidth(1, 0, 0, 0).BorderColor(pal.divider).
				Label(ch.Name).Tooltip("Open " + ch.Name).Disabled(url == "")
			row.Background(row.AnimateColor("bg", either(row.Hovered(), pal.rowHover, ui.Transparent), quick))
			row.OnClick(func() { openBrowser(url) }).Children(func() {
				ciIcon(c, ch.State)
				if ch.Workflow != "" {
					ui.Text(c, ch.Workflow+" /").FontSize(12.5).TextColor(pal.textMuted).SingleLine().Shrink(0)
				}
				ui.Text(c, ch.Name).FontSize(12.5).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
			})
		}
		if len(checks) > folded {
			label := fmt.Sprintf("Show all %d checks", len(checks))
			if a.checksExpanded {
				label = "Show fewer checks"
			}
			more := ui.ButtonBase(c.Key("checks_more")).Height(32).Padding(0, 14).Justify(ui.Start).AlignItems(ui.Center).
				BorderWidth(1, 0, 0, 0).BorderColor(pal.divider).Label(label)
			more.Background(more.AnimateColor("bg", either(more.Hovered(), pal.rowHover, ui.Transparent), quick))
			more.OnClick(func() { a.checksExpanded = !a.checksExpanded }).Children(func() {
				ui.Text(c, label).FontSize(12).FontWeight(600).TextColor(c.Theme().Accent)
			})
		}
	})
}
