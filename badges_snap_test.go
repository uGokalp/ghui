package main

import (
	"os"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestBadgeScreenshots(t *testing.T) {
	if os.Getenv("SNAP") == "" {
		t.Skip()
	}
	view := func() {
		pal := paletteFor()
		// TODO(mygo 1.0): .Background(pal.card) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Gap(12), s.Background(pal.card)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text("Title of a pull request").Style(s.FontSize(14), s.FontWeight(600))
				labelPill(Label{Name: "Conflicts", Color: "cf222e"})
				labelPill(Label{Name: "bug", Color: "d73a4a"})
				labelPill(Label{Name: "enhancement", Color: "a2eeef"})
			})
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text("#42 · someone opened 2h ago").Style(s.FontSize(12))
				associationBadge("MEMBER")
				outlineBadge("bot")
				passedBadge("review passed").Style(s.Height(18), s.Padding(0, 6))
				ciSummary("SUCCESS")
				reviewBadge("APPROVED")
				pill("Generated", colorGeneratedBg, colorGeneratedFg)
			})
		})
	}
	for _, dark := range []bool{false, true} {
		tt := newTester(view, 760, 110)
		tt.SetDark(dark)
		tt.Frame()
		savePNG(t, tt, either(dark, "badges_dark.png", "badges.png"))
	}
}
