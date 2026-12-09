package main

import (
	"os"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestLongNameScreenshots(t *testing.T) {
	if os.Getenv("SNAP") == "" {
		t.Skip()
	}
	(&fakeGH{responses: map[string]string{"graphql": `{"data":{}}`}}).install(t)
	a, _ := testApp(t, KindPRs)
	long := Repository{"some-organization-name", "a-really-long-repository-name-here"}
	a.changeRepository(long)
	a.ws.favorites = []Repository{long, {"vlang", "v"}, {"another-long-owner", "another-quite-long-repository"}}
	tt := newTester(a.view, 1200, 700)
	tt.Frame()
	savePNG(t, tt, "long_name.png")
	if r, ok := tt.Find("a-really-long-repository-name-here"); ok {
		tt.MoveTo(ui.Point{X: r.X + 10, Y: r.Y + r.H/2})
	}
	tt.Advance(2e9)
	tt.Frame()
	tt.Frame()
	savePNG(t, tt, "long_name_hover.png")
}
