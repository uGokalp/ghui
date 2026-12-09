package main

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestWithoutSharedPrefix(t *testing.T) {
	for _, c := range []struct {
		name   string
		others []string
		want   string
	}{
		{"live-agents-api", []string{"live-agents-web", "live-agents-worker"}, "…api"},
		{"live-agents-worker", []string{"live-agents-api"}, "…worker"},
		{"live-agents", []string{"live-agents-api"}, "…agents"},
		{"live-agents-api", []string{"live-agents"}, "…api"},
		{"v", []string{"vlang"}, "v"},
		{"lively", []string{"live-agents"}, "lively"},
		{"api", nil, "api"},
	} {
		if got := withoutSharedPrefix(c.name, c.others); got != c.want {
			t.Errorf("withoutSharedPrefix(%q, %v) = %q, want %q", c.name, c.others, got, c.want)
		}
	}
}

func TestFavoritesGroupByOwner(t *testing.T) {
	groups := favoritesByOwner([]Repository{{"acme", "a"}, {"vlang", "v"}, {"Acme", "b"}})
	if len(groups) != 2 || len(groups[0]) != 2 || groups[0][1].Name != "b" || groups[1][0].Name != "v" {
		t.Errorf("groups = %v", groups)
	}
}

func TestShortLabels(t *testing.T) {
	w, _ := testWorkspace(t)
	api, web := Repository{"acme", "live-agents-api"}, Repository{"acme", "live-agents-web"}
	siblings := []Repository{api, web}
	if got := w.shortLabel(api, siblings); got != "live-agents-api" {
		t.Errorf("without short names = %q", got)
	}
	w.shortNames = true
	if got := w.shortLabel(api, siblings); got != "…api" {
		t.Errorf("with short names = %q", got)
	}
	w.setAlias(web, "Website")
	if got := w.shortLabel(web, siblings); got != "Website" {
		t.Errorf("renamed = %q", got)
	}
	w.setAlias(web, " ")
	if got := w.shortLabel(web, siblings); got != "…web" {
		t.Errorf("an emptied name = %q", got)
	}
}

func TestNamesAndSidebarWidthOutliveALaunch(t *testing.T) {
	w, _ := testWorkspace(t)
	repo := Repository{"acme", "live-agents-api"}
	w.setAlias(repo, "API")
	w.shortNames, w.sidebarWidth = true, 300
	w.savePreferences()
	state := savedState(t, w)
	next, _ := testWorkspace(t)
	next.restore(state, nil)
	if next.alias(repo) != "API" || !next.shortNames || next.sidebarWidth != 300 {
		t.Errorf("restored alias %q, short names %v, sidebar %v", next.alias(repo), next.shortNames, next.sidebarWidth)
	}
	w.setAlias(repo, "")
	next.restore(savedState(t, w), nil)
	if next.alias(repo) != "" {
		t.Errorf("a removed name came back: %q", next.alias(repo))
	}
}

func TestRenameFromTheRepositoryMenu(t *testing.T) {
	(&fakeGH{responses: map[string]string{"graphql": `{"data":{}}`}}).install(t)
	a, _ := testApp(t, KindPRs)
	a.ws.startRename(a.repo)
	tt := newTester(a.view, 1200, 700)
	tt.Frame()
	if err := tt.Click("Name"); err != nil {
		t.Fatal(err)
	}
	tt.Type("Compiler")
	if err := tt.Click("Rename"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.ws.alias(a.repo) != "Compiler" || !tt.HasText("Compiler") {
		t.Errorf("alias = %q", a.ws.alias(a.repo))
	}
	a.ws.favorites = []Repository{a.repo}
	items := a.repositoryItems()
	if !slices.ContainsFunc(items, func(it paletteItem) bool {
		return it.title == a.repo.String() && strings.HasPrefix(it.detail, "Compiler")
	}) {
		t.Error("⌘O does not show the repository's name")
	}
}

func TestSharedPrefixScreenshots(t *testing.T) {
	if os.Getenv("SNAP") == "" {
		t.Skip()
	}
	(&fakeGH{responses: map[string]string{"graphql": `{"data":{}}`}}).install(t)
	a, _ := testApp(t, KindPRs)
	w := a.ws
	org := "acme-platform-engineering"
	api := Repository{org, "live-agents-api"}
	a.changeRepository(api)
	for _, name := range []string{"live-agents-web", "live-agents-worker"} {
		w.add(Repository{org, name}, KindPRs).retire()
	}
	w.favorites = []Repository{api, {org, "live-agents-web"}, {org, "live-agents-worker"}, {org, "live-agents-scheduler-service"}, {"vlang", "v"}}
	tt := newTester(a.view, 1200, 600)
	tt.Frame()
	savePNG(t, tt, "names_full.png")
	w.shortNames = true
	tt.Frame()
	savePNG(t, tt, "names_short.png")
	w.shortNames = false
	w.setAlias(Repository{org, "live-agents-scheduler-service"}, "Scheduler")
	w.sidebarWidth = 300
	tt.Frame()
	tt.Frame()
	savePNG(t, tt, "names_alias_wide.png")
}

func TestSidebarResizesWithinItsLimits(t *testing.T) {
	(&fakeGH{responses: map[string]string{"graphql": `{"data":{}}`}}).install(t)
	a, _ := testApp(t, KindPRs)
	tt := newTester(a.view, 1200, 700)
	tt.Frame()
	r, ok := tt.Find("Divider")
	if !ok {
		t.Fatal("no divider by the sidebar")
	}
	x, y := r.X+r.W/2, r.Y+r.H/2
	drag := func(fromX, toX float32) {
		tt.Press(ui.Point{X: fromX, Y: y}, 0)
		tt.Frame()
		tt.MoveTo(ui.Point{X: toX, Y: y})
		tt.Frame()
		tt.Release(ui.Point{X: toX, Y: y})
		tt.Frame()
		// A press soon after would be a double click, which resets the width.
		tt.Advance(time.Second)
	}
	drag(x, x+600)
	if a.ws.sidebarWidth != sidebarMaxWidth {
		t.Errorf("dragged far, the sidebar is %v wide", a.ws.sidebarWidth)
	}
	drag(x+(sidebarMaxWidth-sidebarWidth), x-600)
	if a.ws.sidebarWidth != sidebarMinWidth {
		t.Errorf("dragged back, the sidebar is %v wide", a.ws.sidebarWidth)
	}
}
