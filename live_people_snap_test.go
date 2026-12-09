package main

import (
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// liveDetail opens a real pull request, its body and comments loaded.
func liveDetail(t *testing.T, repo Repository, number int) (*App, *ui.Tester) {
	a, _ := testApp(t, KindPRs)
	a.changeRepository(repo)
	a.activeIssue = number
	a.detail = IssueDetail{Issue: Issue{Kind: KindPRs, Number: number}}
	r := a.beginDetailFetch(false)
	for _, part := range []DetailPart{PartBody, PartComments} {
		d, err := fetchDetailPart(r, part)
		if err != nil {
			t.Fatal(err)
		}
		a.applyDetailResult(DetailResult{Request: r, Part: part, Detail: d, Done: true})
	}
	tt := ui.NewTester(a.view, 1440, 1000)
	for range 8 {
		tt.Frame()
		tt.Advance(5e8)
		time.Sleep(500 * time.Millisecond)
	}
	return a, tt
}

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
		_, tt := liveDetail(t, c.repo, c.number)
		savePNG(t, tt, "people_"+c.repo.Name+".png")
	}
}

// TestLiveMarkdownScreenshots renders the HTML bots and people write:
// Dependabot's lists and <details>, Renovate's tables and badges, and
// pictures, as GitHub shows them.
func TestLiveMarkdownScreenshots(t *testing.T) {
	if os.Getenv("SNAP") == "" {
		t.Skip()
	}
	for _, c := range []struct {
		name   string
		repo   Repository
		number int
		open   string
	}{
		{"dependabot", Repository{"cli", "cli"}, 15294, "Commits"},
		{"renovate", Repository{"grafana", "grafana"}, 140024, "rstackjs/ts-checker-rspack-plugin (ts-checker-rspack-plugin)"},
		{"pictures", Repository{"microsoft", "vscode"}, 351610, ""},
		{"botcomment", Repository{"python", "cpython"}, 163374, ""},
	} {
		a, tt := liveDetail(t, c.repo, c.number)
		if c.open != "" {
			if err := tt.Click(c.open); err != nil {
				t.Fatal(err)
			}
			for range 4 {
				tt.Frame()
				tt.Advance(5e8)
			}
		}
		if c.name == "botcomment" {
			a.detailList.ScrollTo(detailComments, ui.Start)
			for range 4 {
				tt.Frame()
				tt.Advance(5e8)
			}
		}
		savePNG(t, tt, "md_"+c.name+".png")
	}
}
