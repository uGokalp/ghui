package main

import "github.com/egoist/mygo/ui"

type buttonStyle int

const (
	neutralButton buttonStyle = iota
	primaryButton
	dangerButton
)

// button is the app's push button, after kero's: a raised face of the
// control's color, the primary one green as GitHub's, a dangerous one's
// label red until hovered. disabled is known before the face is chosen.
func button(c *ui.Context, label string, style buttonStyle, disabled bool) ui.Element {
	pal := paletteFor(c)
	b := ui.ButtonBase(c).Height(30).Padding(0, 14).Gap(6).Radius(8).AlignItems(ui.Center).Label(label).Disabled(disabled).FontSize(13)
	face, text := ui.Hex("#ffffff"), pal.text
	hover := ui.Hex("#f6f6f8")
	if pal.dark {
		face, hover = ui.Hex("#3a3a41"), ui.Hex("#45454d")
	}
	switch style {
	case primaryButton:
		face, hover, text = ui.Hex("#1f883d"), ui.Hex("#1a7f37"), ui.Hex("#ffffff")
		if pal.dark {
			face, hover = ui.Hex("#238636"), ui.Hex("#2ea043")
		}
	case dangerButton:
		text = legible(ui.Hex("#d1242f"), pal.dark)
	}
	bg := face
	switch {
	case disabled:
		b.Opacity(0.5)
	case b.Pressed():
		bg = hover.Alpha(0.85)
	case b.Hovered():
		bg = hover
		if style == dangerButton {
			bg, text = ui.Hex("#d1242f"), ui.Hex("#ffffff")
		}
	}
	b.Background(b.AnimateColor("bg", bg, quick))
	b.TextColor(b.AnimateColor("fg", text, quick))
	if pal.dark {
		b.Border(1, ui.RGBA(255, 255, 255, 0.08)).Shadow(0, 1, 2, 0, ui.RGBA(0, 0, 0, 0.3))
	} else {
		b.Shadow(0, 0.5, 1.5, 0, ui.RGBA(0, 0, 0, 0.14)).Shadow(0, 0, 0, 0.5, ui.RGBA(0, 0, 0, 0.06))
	}
	b.Children(func() { ui.Text(c, label).FontWeight(600).SingleLine() })
	return b
}

// passedBadge says the review bot found no issues, tinted as a label.
func passedBadge(c *ui.Context, text string) ui.Element {
	pal := paletteFor(c)
	return ui.Row(c).Height(24).Padding(0, 9).Gap(5).Radius(12).AlignItems(ui.Center).Shrink(0).
		Background(pal.addText.Alpha(0.13)).Border(1, pal.addText.Alpha(0.3)).Children(func() {
		ui.Icon(c, iconCheck).Size(12, 12).TextColor(pal.addText)
		ui.Text(c, text).FontSize(12).FontWeight(600).TextColor(pal.addText).SingleLine()
	})
}
