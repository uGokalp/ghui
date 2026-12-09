package ui

import (
	"testing"

	"github.com/egoist/mygo/style"
)

// TestSplitGripOverSecondPane checks that the divider's handle takes the
// pointer over the pane after it too, though that pane takes clicks.
func TestSplitGripOverSecondPane(t *testing.T) {
	w := NewSignal[float32](100)
	tt := NewTester(func() {
		Split(w, func() { Text("a") }, func() {
			Column().Style(style.Width(style.Fill), style.Height(style.Fill)).OnClick(func() {}).Children(func() { Text("b") })
		}).Gap(0).Style(style.Width(style.Fill), style.Height(style.Fill))
	}, 400, 200)
	r, _ := tt.Find("Divider")
	at := Point{r.X + 2, r.Y + r.H/2}
	tt.Press(at, 0)
	tt.MoveTo(Point{at.X + 50, at.Y})
	tt.Release(Point{at.X + 50, at.Y})
	if w.Peek() != 150 {
		t.Errorf("dragged from over the second pane, the first is %v wide", w.Peek())
	}
}
