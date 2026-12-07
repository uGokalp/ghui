package main

import (
	"os"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestFirstLaunchAsksForARepository(t *testing.T) {
	if args := launchArgs(workspaceState{}, ""); args != nil {
		t.Errorf("a first launch opens %v", args)
	}
	state := workspaceState{recent: []Repository{{"vlang", "ui"}}}
	if args := launchArgs(state, ""); len(args) != 1 || args[0] != "vlang/ui" {
		t.Errorf("a later launch opens %v", args)
	}
	if args := launchArgs(state, "cli/cli"); len(args) != 1 || args[0] != "cli/cli" {
		t.Errorf("GHUI_REPO opens %v", args)
	}
}

func TestWelcomeOpensTheTypedRepository(t *testing.T) {
	(&fakeGH{responses: map[string]string{"graphql": `{"data":{}}`}}).install(t)
	w, _ := testWorkspace(t)
	w.accountRepos = []Repository{{"egoist", "mygo"}, {"vlang", "v"}}
	tt := ui.NewTester(w.view, 1200, 800)
	tt.Frame()
	if !tt.HasText("Open a repository") || !tt.HasText("mygo") {
		t.Fatal("the picker does not show the account's repositories")
	}
	if err := tt.Click("Repository"); err != nil {
		t.Fatal(err)
	}
	tt.Type("cli/cli")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a := w.current(); a == nil || a.repo != (Repository{"cli", "cli"}) {
		t.Fatalf("the tab shown is %v", a)
	}
}

func TestWelcomeFiltersTheChoices(t *testing.T) {
	w, _ := testWorkspace(t)
	w.accountRepos = []Repository{{"egoist", "mygo"}, {"vlang", "v"}}
	w.welcome.query = "myg"
	if got := w.welcomeChoices(); len(got) != 1 || got[0] != (Repository{"egoist", "mygo"}) {
		t.Errorf("choices = %v", got)
	}
}

func TestWelcomeScreenshots(t *testing.T) {
	if os.Getenv("SNAP") == "" {
		t.Skip()
	}
	w, _ := testWorkspace(t)
	w.recentRepos = []Repository{{"vlang", "v"}}
	w.favorites = []Repository{{"egoist", "mygo"}}
	w.accountRepos = []Repository{{"cli", "cli"}, {"golang", "go"}, {"vlang", "ui"}}
	tt := ui.NewTester(w.view, 1440, 860)
	tt.Frame()
	savePNG(t, tt, "welcome.png")
	tt.SetDark(true)
	tt.Frame()
	savePNG(t, tt, "welcome_dark.png")
}
