package main

import (
	"os"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestLivePeopleScreenshots renders real pull requests' panels: code owners
// as people, and teams the account cannot see.
func TestLivePeopleScreenshots(t *testing.T) {
	if os.Getenv("SNAP") == "" {
		t.Skip()
	}
	for _, c := range []struct {
		repo   Repository
		number int
	}{{Repository{"python", "cpython"}, 163374}, {Repository{"grafana", "grafana"}, 140013}} {
		a, _ := testApp(t, KindPRs)
		a.changeRepository(c.repo)
		a.activeIssue = c.number
		a.detail = IssueDetail{Issue: Issue{Kind: KindPRs, Number: c.number}}
		r := a.beginDetailFetch(false)
		for _, part := range []DetailPart{PartBody, PartComments} {
			d, err := fetchDetailPart(r, part)
			if err != nil {
				t.Fatal(err)
			}
			a.applyDetailResult(DetailResult{Request: r, Part: part, Detail: d, Done: true})
		}
		tt := ui.NewTester(a.view, 1440, 860)
		tt.Frame()
		tt.Advance(2e9)
		tt.Frame()
		savePNG(t, tt, "people_"+c.repo.Name+".png")
	}
}
