package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	// The window follows kero's look: a wash of color under the sidebar and
	// around one rounded card, which holds the content.
)

const (
	cardGap    = 8
	cardRadius = 12
	headerH    = titleBarHeight - 2*cardGap
	rowInset   = 12
)

type palette struct {
	dark        bool
	wash        []string
	glow        s.Color
	text        s.Color
	textMuted   s.Color
	textFaint   s.Color
	rowHover    s.Color
	rowSelected s.Color
	card        s.Color
	divider     s.Color
	chip        s.Color
	diffBg      s.Color
	fileHeader  s.Color
	addText     s.Color
	delText     s.Color
	viewed      s.Color
	attention   s.Color
	// segFace is a segmented control's chosen segment.
	segFace  s.Color
	searchBG s.Color
}

var lightPalette = palette{
	wash:        []string{"#e9e4f3", "#f0eaf3", "#f6f0ea", "#f5f1e1"},
	glow:        s.RGBA(232, 222, 248, 0.7),
	text:        s.Hex("#1d1d1f"),
	textMuted:   s.Hex("#6e6e78"),
	textFaint:   s.Hex("#a3a3ad"),
	rowHover:    s.RGBA(0, 0, 0, 0.04),
	rowSelected: s.Hex("#ffffff"),
	card:        s.Hex("#ffffff"),
	divider:     s.RGBA(0, 0, 0, 0.07),
	chip:        s.RGBA(0, 0, 0, 0.045),
	diffBg:      s.Hex("#f8f8f6"),
	fileHeader:  s.Hex("#ffffff"),
	addText:     s.Hex("#1a7f37"),
	delText:     s.Hex("#d1242f"),
	viewed:      s.Hex("#1a7f37"),
	attention:   s.Hex("#9a6700"),
	segFace:     s.Hex("#ffffff"),
	searchBG:    s.RGBA(0, 0, 0, 0.055),
}

var darkPalette = palette{
	dark:        true,
	wash:        []string{"#17121f", "#1a1320", "#1d1715"},
	glow:        s.RGBA(110, 70, 150, 0.25),
	text:        s.Hex("#ececf0"),
	textMuted:   s.Hex("#a9a9b4"),
	textFaint:   s.Hex("#83838f"),
	rowHover:    s.RGBA(255, 255, 255, 0.05),
	rowSelected: s.RGBA(255, 255, 255, 0.10),
	card:        s.Hex("#232328"),
	divider:     s.RGBA(255, 255, 255, 0.07),
	chip:        s.RGBA(255, 255, 255, 0.07),
	diffBg:      s.Hex("#1c1c20"),
	fileHeader:  s.Hex("#28282d"),
	addText:     s.Hex("#3fb950"),
	delText:     s.Hex("#f85149"),
	viewed:      s.Hex("#3fb950"),
	attention:   s.Hex("#d29922"),
	segFace:     s.RGBA(255, 255, 255, 0.10),
	searchBG:    s.RGBA(255, 255, 255, 0.08),
}

// githubTheme is the window's theme in GitHub's blue, which links, chips
// and focus take, in place of the system's accent.
func githubTheme() *ui.Theme {
	t := *theme()
	t.Accent = either(t.Dark, s.Hex("#4493f8"), s.Hex("#0969da"))
	t.AccentText = s.Hex("#ffffff")
	return &t
}

// theme is the window's theme as a view is made: the whole window is
// made anew as it turns light or dark.
func theme() *ui.Theme { return ui.Untrack(ui.Current().Theme) }

func paletteFor() *palette {
	if theme().Dark {
		return &darkPalette
	}
	return &lightPalette
}

type backdropGradients struct {
	opaque  []ui.GradientStop
	vibrant []ui.GradientStop
	glow    []ui.GradientStop
}

func makeBackdropGradients(pal *palette) backdropGradients {
	makeWash := func(alpha float32) []ui.GradientStop {
		stops := make([]ui.GradientStop, len(pal.wash))
		for i, h := range pal.wash {
			stops[i] = ui.GradientStop{Color: s.Hex(h).Alpha(alpha), At: float32(i) / float32(len(pal.wash)-1)}
		}
		return stops
	}
	return backdropGradients{
		opaque:  makeWash(1),
		vibrant: makeWash(0.95),
		glow:    []ui.GradientStop{{Color: pal.glow, At: 0}, {Color: pal.glow.Alpha(0), At: 0.5}},
	}
}

var (
	lightBackdrop = makeBackdropGradients(&lightPalette)
	darkBackdrop  = makeBackdropGradients(&darkPalette)
)

// backdrop paints the wash on the root and a glow from the top right on
// row, letting the window's material show through a little.
func backdrop(row ui.Element, pal *palette) {
	c := ui.Current()
	bg := &lightBackdrop
	if pal.dark {
		bg = &darkBackdrop
	}
	vibrant := c.Vibrancy()
	c.Root().Style(s.Dynamic(func() s.Attr {
		stops := bg.opaque
		if vibrant.Get() {
			stops = bg.vibrant
		}
		return ui.GradientFill(ui.LinearGradient{Angle: 180, Oklab: true, Stops: stops})
	}))
	row.Style(ui.GradientFill(ui.LinearGradient{Angle: 225, Oklab: true, Stops: bg.glow}))
}

// paned edges the card on the wash: a hairline in the light, a lit edge
// over a dark shadow in the dark.
func paned(pal *palette) s.Attr {
	if pal.dark {
		return s.Of(s.BorderWidth(1), s.BorderColor(pal.text.Alpha(0.1)),
			s.Shadow(s.BoxShadow{Y: 1, Blur: 1, Color: s.RGBA(0, 0, 0, 0.2)}, s.BoxShadow{Y: 4, Blur: 6, Spread: -3, Color: s.RGBA(0, 0, 0, 0.24)}))
	}
	return s.Of(s.BorderWidth(0.5), s.BorderColor(s.RGBA(0, 0, 0, 0.106)),
		s.Shadow(s.BoxShadow{Spread: 0.5, Color: s.RGBA(0, 0, 0, 0.063), Inset: true}))
}

// chosen lifts the chosen row of the sidebar a hair off the wash.
func chosen(pal *palette) s.Attr {
	if pal.dark {
		return s.Of(s.BorderWidth(1), s.BorderColor(pal.text.Alpha(0.08)))
	}
	return s.Shadow(s.BoxShadow{Spread: 0.5, Color: s.RGBA(0, 0, 0, 0.06)}, s.BoxShadow{Y: 0.5, Blur: 2, Color: s.RGBA(0, 0, 0, 0.05)})
}

// either is cond ? yes : no.
func either[T any](cond bool, yes, no T) T {
	if cond {
		return yes
	}
	return no
}
