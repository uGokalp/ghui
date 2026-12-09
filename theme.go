package main

import "github.com/egoist/mygo/ui"

// The window follows kero's look: a wash of color under the sidebar and
// around one rounded card, which holds the content.

const (
	cardGap    = 8
	cardRadius = 12
	headerH    = titleBarHeight - 2*cardGap
	rowInset   = 12
)

type palette struct {
	dark        bool
	wash        []string
	glow        ui.Color
	text        ui.Color
	textMuted   ui.Color
	textFaint   ui.Color
	rowHover    ui.Color
	rowSelected ui.Color
	card        ui.Color
	divider     ui.Color
	chip        ui.Color
	diffBg      ui.Color
	fileHeader  ui.Color
	addText     ui.Color
	delText     ui.Color
	viewed      ui.Color
	attention   ui.Color
	// segFace is a segmented control's chosen segment.
	segFace  ui.Color
	searchBG ui.Color
}

var lightPalette = palette{
	wash:        []string{"#e9e4f3", "#f0eaf3", "#f6f0ea", "#f5f1e1"},
	glow:        ui.RGBA(232, 222, 248, 0.7),
	text:        ui.Hex("#1d1d1f"),
	textMuted:   ui.Hex("#6e6e78"),
	textFaint:   ui.Hex("#a3a3ad"),
	rowHover:    ui.RGBA(0, 0, 0, 0.04),
	rowSelected: ui.Hex("#ffffff"),
	card:        ui.Hex("#ffffff"),
	divider:     ui.RGBA(0, 0, 0, 0.07),
	chip:        ui.RGBA(0, 0, 0, 0.045),
	diffBg:      ui.Hex("#f8f8f6"),
	fileHeader:  ui.Hex("#ffffff"),
	addText:     ui.Hex("#1a7f37"),
	delText:     ui.Hex("#d1242f"),
	viewed:      ui.Hex("#1a7f37"),
	attention:   ui.Hex("#9a6700"),
	segFace:     ui.Hex("#ffffff"),
	searchBG:    ui.RGBA(0, 0, 0, 0.055),
}

var darkPalette = palette{
	dark:        true,
	wash:        []string{"#17121f", "#1a1320", "#1d1715"},
	glow:        ui.RGBA(110, 70, 150, 0.25),
	text:        ui.Hex("#ececf0"),
	textMuted:   ui.Hex("#a9a9b4"),
	textFaint:   ui.Hex("#83838f"),
	rowHover:    ui.RGBA(255, 255, 255, 0.05),
	rowSelected: ui.RGBA(255, 255, 255, 0.10),
	card:        ui.Hex("#232328"),
	divider:     ui.RGBA(255, 255, 255, 0.07),
	chip:        ui.RGBA(255, 255, 255, 0.07),
	diffBg:      ui.Hex("#1c1c20"),
	fileHeader:  ui.Hex("#28282d"),
	addText:     ui.Hex("#3fb950"),
	delText:     ui.Hex("#f85149"),
	viewed:      ui.Hex("#3fb950"),
	attention:   ui.Hex("#d29922"),
	segFace:     ui.RGBA(255, 255, 255, 0.10),
	searchBG:    ui.RGBA(255, 255, 255, 0.08),
}

// githubTheme is the window's theme in GitHub's blue, which links, chips
// and focus take, in place of the system's accent.
func githubTheme(c *ui.Context) *ui.Theme {
	t := *c.Theme()
	t.Accent = either(t.Dark, ui.Hex("#4493f8"), ui.Hex("#0969da"))
	t.AccentText = ui.Hex("#ffffff")
	return &t
}

func paletteFor(c *ui.Context) *palette {
	if c.Theme().Dark {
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
			stops[i] = ui.GradientStop{Color: ui.Hex(h).Alpha(alpha), At: float32(i) / float32(len(pal.wash)-1)}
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
func backdrop(c *ui.Context, row ui.Element, pal *palette) {
	bg := &lightBackdrop
	if pal.dark {
		bg = &darkBackdrop
	}
	stops := bg.opaque
	if c.Vibrancy() {
		stops = bg.vibrant
	}
	c.Root().LinearGradient(ui.LinearGradient{Angle: 180, Oklab: true, Stops: stops})
	row.LinearGradient(ui.LinearGradient{Angle: 225, Oklab: true, Stops: bg.glow})
}

// paned edges the card on the wash: a hairline in the light, a lit edge
// over a dark shadow in the dark.
func paned(e ui.Element, pal *palette) ui.Element {
	if pal.dark {
		return e.Border(1, pal.text.Alpha(0.1)).Shadow(0, 1, 1, 0, ui.RGBA(0, 0, 0, 0.2)).Shadow(0, 4, 6, -3, ui.RGBA(0, 0, 0, 0.24))
	}
	return e.Border(0.5, ui.RGBA(0, 0, 0, 0.106)).InsetShadow(0, 0, 0, 0.5, ui.RGBA(0, 0, 0, 0.063))
}

// chosen lifts the chosen row of the sidebar a hair off the wash.
func chosen(e ui.Element, pal *palette) ui.Element {
	if pal.dark {
		return e.Border(1, pal.text.Alpha(0.08))
	}
	return e.Shadow(0, 0, 0, 0.5, ui.RGBA(0, 0, 0, 0.06)).Shadow(0, 0.5, 2, 0, ui.RGBA(0, 0, 0, 0.05))
}

// either is cond ? yes : no.
func either[T any](cond bool, yes, no T) T {
	if cond {
		return yes
	}
	return no
}
