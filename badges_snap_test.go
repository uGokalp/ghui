package main

import (
	"os"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestBadgeScreenshots(t *testing.T) {
	if os.Getenv("SNAP") == "" {
		t.Skip()
	}
	view := func(c *ui.Context) {
		pal := paletteFor(c)
		ui.Column(c).Fill().Padding(20).Gap(12).Background(pal.card).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "Title of a pull request").FontSize(14).FontWeight(600)
				labelPill(c, Label{Name: "Conflicts", Color: "cf222e"})
				labelPill(c, Label{Name: "bug", Color: "d73a4a"})
				labelPill(c, Label{Name: "enhancement", Color: "a2eeef"})
			})
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "#42 · someone opened 2h ago").FontSize(12)
				associationBadge(c, "MEMBER")
				outlineBadge(c, "bot")
				passedBadge(c, "review passed").Height(18).Padding(0, 6)
				ciSummary(c, "SUCCESS")
				reviewBadge(c, "APPROVED")
				pill(c, "Generated", colorGeneratedBg, colorGeneratedFg)
			})
		})
	}
	for _, dark := range []bool{false, true} {
		tt := ui.NewTester(view, 760, 110)
		tt.SetDark(dark)
		tt.Frame()
		savePNG(t, tt, either(dark, "badges_dark.png", "badges.png"))
	}
}
