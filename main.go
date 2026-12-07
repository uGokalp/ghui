// Ghui is a desktop browser for the issues and pull requests of a GitHub
// repository, with data from the authenticated GitHub CLI.
package main

import (
	"fmt"
	"log"
	"os"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const usage = `Usage: ghui OWNER/REPO|GITHUB_URL [--issues] [--check]
       ghui guide PULL_REQUEST [--agent NAME | --file FILE] [--open]

  ghui vlang/v                Open the pull requests
  ghui vlang/v --issues       Start with issues
  ghui https://github.com/vlang/v/pull/42
  ghui vlang/v --check        Fetch one page and print a summary
  ghui guide vlang/v#42       Write a pull request's guided review (ghui guide --help)

Requires GitHub CLI (gh). Authenticate with gh auth login.`

func main() {
	args := appArgs(os.Args[1:])
	if len(args) == 2 && args[0] == "--can-open" {
		if _, err := parseGithubDestination(args[1]); err != nil {
			os.Exit(1)
		}
		return
	}
	if len(args) > 0 && args[0] == "guide" {
		os.Exit(guideCommand(args[1:], os.Stdout, os.Stderr, os.Stdin))
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Println(usage)
		return
	}
	state, stateErr := loadWorkspaceState()
	if len(args) == 0 {
		args = launchArgs(state, os.Getenv("GHUI_REPO"))
	}
	if len(args) == 0 {
		run(nil, "", state, stateErr)
		return
	}
	if len(args) > 3 || slices.ContainsFunc(args[1:], func(a string) bool { return a != "--check" && a != "--prs" && a != "--issues" }) {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(1)
	}
	var dest GithubDestination
	if strings.Contains(args[0], "://") {
		d, err := parseGithubDestination(args[0])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		dest = d
	} else {
		repo, err := parseRepository(args[0])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		dest = GithubDestination{Repo: repo, Kind: KindPRs}
		if slices.Contains(args, "--issues") {
			dest.Kind = KindIssues
		}
	}
	if slices.Contains(args, "--check") {
		os.Exit(check(dest))
	}
	run(&dest, args[0], state, stateErr)
}

// launchArgs are the arguments of a launch without any, as from Finder:
// GHUI_REPO, else the tab shown when the app last quit, else the last
// repository opened. None at the first launch, which asks for one.
func launchArgs(state workspaceState, envRepo string) []string {
	switch {
	case envRepo != "":
		return []string{envRepo}
	case len(state.tabs) > 0:
		t := state.tabs[min(state.active, len(state.tabs)-1)]
		if t.kind == KindIssues {
			return []string{t.repo.String(), "--issues"}
		}
		return []string{t.repo.String()}
	case len(state.recent) > 0:
		return []string{state.recent[0].String()}
	}
	return nil
}

// appArgs drops the arguments macOS adds to apps opened from Finder.
func appArgs(args []string) []string {
	return slices.DeleteFunc(slices.Clone(args), func(a string) bool { return strings.HasPrefix(a, "-psn_") })
}

func check(dest GithubDestination) int {
	r := FetchRequest{Kind: dest.Kind, Repo: dest.Repo, State: "OPEN", Sort: "Newest"}
	page, err := fetchIssues(r)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if _, err := storeIssuePage(r, page, true); err != nil {
		fmt.Fprintf(os.Stderr, "Could not save %s locally: %v\n", dest.Kind.Label(), err)
	}
	fmt.Printf("%s: %d open · %d closed · %d %s loaded\n", dest.Repo, page.OpenCount, page.ClosedCount, len(page.Issues), dest.Kind.Label())
	for _, i := range page.Issues {
		fmt.Printf("#%d %s\n", i.Number, i.Title)
	}
	return 0
}

// run opens the window on dest, or on the repository picker without one.
func run(dest *GithubDestination, startURL string, state workspaceState, stateErr error) {
	w := newWorkspace()
	w.restore(state, stateErr)
	ready := false
	var pending []string
	mygo.App.OnOpenURL(func(url string) {
		if !ready {
			pending = append(pending, url)
			return
		}
		w.openURL(url)
		w.win.Show()
		w.win.Focus()
	})
	mygo.App.OnWillQuit(func(e *mygo.QuitEvent) {
		w.quitting()
		w.saves.Wait()
	})
	mygo.App.WhenReady(func() {
		mygo.App.SetMenu(w.menu())
		w.win = mygo.NewWindow(mygo.WindowOptions{
			Title:     "ghui",
			Width:     1440,
			Height:    860,
			MinWidth:  720,
			MinHeight: 480,
			StateKey:  "main",
			// The content draws its own title bar, under the window controls,
			// and the sidebar shows the window's material.
			TitleBarStyle:  mygo.TitleBarHiddenInset,
			TitleBarHeight: titleBarHeight,
			Vibrancy:       mygo.VibrancySidebar,
			Content:        ui.View(w.view),
		})
		w.startInboxFetch()
		w.checkForUpdates(false)
		switch {
		case dest == nil:
			w.loadAccountRepositories()
		case dest.Number > 0:
			w.openURL(startURL)
		default:
			w.show(dest.Repo, dest.Kind).openDestination(*dest)
		}
		ready = true
		for _, url := range pending {
			w.openURL(url)
		}
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
