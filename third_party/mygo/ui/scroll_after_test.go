package ui

import (
	"testing"

	"github.com/egoist/mygo/style"
)

func TestOnScrollAfterHearsWhatTheContentLeaves(t *testing.T) {
	var heard []bool
	tt := NewTester(func() {
		Column().Style(style.Width(style.Fill), style.Height(style.Fill)).OnScrollAfter(func(ev ScrollEvent) bool {
			heard = append(heard, ev.Taken)
			return false
		}).Children(func() {
			Column().Style(style.Height(100), style.Overflow(style.Scroll)).Children(func() {
				Column().Style(style.Height(400)).Children(func() { Text("tall") })
			})
		})
	}, 200, 200)
	tt.Scroll(Point{50, 50}, 0, 30)
	tt.Scroll(Point{50, 150}, 0, 30)
	if len(heard) != 2 || !heard[0] || heard[1] {
		t.Errorf("heard %v, want the scroll the column took and then the one nothing took", heard)
	}
}
