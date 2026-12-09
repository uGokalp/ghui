package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type buttonStyle int

const (
	neutralButton buttonStyle = iota
	primaryButton
	dangerButton
)

// button is the app's push button, after kero's: a raised face of the
// control's color, the primary one green as GitHub's, a dangerous one's
// label red until hovered. disabled, when given, is followed.
func button[L ui.StringValue](label L, style buttonStyle, disabled func() bool) ui.Element {
	pal := paletteFor()
	face, text := s.Hex("#ffffff"), pal.text
	hover := s.Hex("#f6f6f8")
	if pal.dark {
		face, hover = s.Hex("#3a3a41"), s.Hex("#45454d")
	}
	hoverText := text
	switch style {
	case primaryButton:
		face, hover, text, hoverText = s.Hex("#1f883d"), s.Hex("#1a7f37"), s.Hex("#ffffff"), s.Hex("#ffffff")
		if pal.dark {
			face, hover = s.Hex("#238636"), s.Hex("#2ea043")
		}
	case dangerButton:
		text = legible(s.Hex("#d1242f"), pal.dark)
		hoverText = s.Hex("#ffffff")
	}
	hoverFace := hover
	if style == dangerButton {
		hoverFace = s.Hex("#d1242f")
	}
	edge := s.Of(s.BorderWidth(0.0), s.Shadow(s.BoxShadow{Y: 0.5, Blur: 1.5, Color: s.RGBA(0, 0, 0, 0.14)}, s.BoxShadow{Spread: 0.5, Color: s.RGBA(0, 0, 0, 0.06)}))
	if pal.dark {
		edge = s.Of(s.BorderWidth(1), s.BorderColor(s.RGBA(255, 255, 255, 0.08)), s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: s.RGBA(0, 0, 0, 0.3)}))
	}
	b := ui.ButtonBase().Label(label)
	if disabled != nil {
		b = b.Disabled(live(disabled))
	}
	b = b.Style(s.Height(30), s.Padding(0, 14), s.Gap(6), s.Radius(8), s.Align(s.Center), s.FontSize(13),
		s.Background(face), s.TextColor(text), edge,
		s.Hover(s.Background(hoverFace), s.TextColor(hoverText)),
		s.Pressed(s.Background(hover.Alpha(0.85))),
		s.Disabled(s.Opacity(0.5), s.Background(face), s.TextColor(text)),
		eased)
	b.Children(func() { ui.Text(label).Style(s.FontWeight(600), s.SingleLine(true)) })
	return b
}

// passedBadge says the review bot found no issues, tinted as a label.
func passedBadge(text string) ui.Element {
	pal := paletteFor()
	return ui.Row().Style(s.Height(24), s.Padding(0, 9), s.Gap(5), s.Radius(12), s.Align(s.Center), s.NoShrink(true), s.Background(pal.addText.Alpha(0.13)), s.BorderWidth(1), s.BorderColor(pal.addText.Alpha(0.3))).Children(func() {
		ui.Icon(iconCheck).Style(s.Width(12), s.Height(12), s.TextColor(pal.addText))
		ui.Text(text).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(pal.addText), s.SingleLine(true))
	})
}
