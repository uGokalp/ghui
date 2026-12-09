package main

import (
	"time"

	s "github.com/egoist/mygo/style"

	"github.com/egoist/mygo/ui"
)

// tester is MyGo's, for views of state the tests change directly: each
// frame first tells the views, as a handler would.
type tester struct{ *ui.Tester }

func newTester(view func(), width, height float32) tester {
	followHandlers()
	return tester{ui.NewTester(func() {
		followHandlers()
		// As the window's view, made anew as it turns light or dark.
		c := ui.Current()
		ui.DynamicOn(func() bool { return c.Theme().Dark }, func(bool) { view() })
	}, width, height)}
}

func (t tester) Frame() {
	changed()
	t.Tester.Frame()
}

func (t tester) Advance(d time.Duration) {
	changed()
	t.Tester.Advance(d)
}

// textWidth is how wide text shows at size, to point inside a line.
func textWidth(text string, size float32) float32 {
	var w float32
	ui.NewTester(func() {
		w = ui.Current().ShapeText(text, s.FontSize(size), 0).Width
	}, 10, 10)
	return w
}
