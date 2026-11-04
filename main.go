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

  ghui vlang/v                Open the pull requests
  ghui vlang/v --issues       Start with issues
  ghui https://github.com/vlang/v/pull/42
  ghui vlang/v --check        Fetch one page and print a summary

Requires GitHub CLI (gh). Authenticate with gh auth login.`

// defaultRepository is the repository a packaged app opens without
// arguments, as from Finder; GHUI_REPO overrides it.
const defaultRepository = "vlang/v"

func main() {
	args := appArgs(os.Args[1:])
	if len(args) == 2 && args[0] == "--can-open" {
		if _, err := parseGithubDestination(args[1]); err != nil {
			os.Exit(1)
		}
		return
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Println(usage)
		return
	}
	if len(args) == 0 {
		args = []string{defaultRepository}
		if repo, ok := lastRepository(); ok {
			args[0] = repo.String()
		}
		if repo := os.Getenv("GHUI_REPO"); repo != "" {
			args[0] = repo
		}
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
	run(dest, args[0])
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

func run(dest GithubDestination, startURL string) {
	a := newApp(dest.Repo, dest.Kind)
	a.rememberRepository(dest.Repo)
	if reviews, err := loadChatgptReviews(); err != nil {
		a.storageError = "Could not load saved ChatGPT reviews: " + err.Error()
	} else {
		a.chatgptReviews = reviews
	}
	ready := false
	var pending []string
	mygo.App.OnOpenURL(func(url string) {
		if !ready {
			pending = append(pending, url)
			return
		}
		a.handleOpenURL(url)
		a.win.Show()
		a.win.Focus()
	})
	mygo.App.WhenReady(func() {
		mygo.App.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
			{Role: mygo.RoleAppMenu},
			{Label: "File", Submenu: []*mygo.MenuItem{
				{Label: "Open Repository…", Accelerator: "CmdOrCtrl+O", Click: func(*mygo.MenuItem, *mygo.Window) { a.post(a.openRepositoryPicker) }},
				{Label: "Open pull request…", Accelerator: "CmdOrCtrl+G", Click: func(*mygo.MenuItem, *mygo.Window) {
					a.post(a.showOpenPR)
				}},
				mygo.Separator(),
				{Role: mygo.RoleClose},
			}},
			{Role: mygo.RoleEditMenu},
			{Label: "View", Submenu: []*mygo.MenuItem{
				{Label: "Refresh", Accelerator: "CmdOrCtrl+R", Click: func(*mygo.MenuItem, *mygo.Window) { a.post(a.refresh) }},
				{Role: mygo.RoleToggleFullScreen},
			}},
			{Role: mygo.RoleWindowMenu},
		}))
		a.win = mygo.NewWindow(mygo.WindowOptions{
			Title:     "GitHub · " + dest.Repo.String(),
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
			Content:        ui.View(a.view),
		})
		a.startFetch(false)
		wake := make(chan struct{}, 1)
		notify := func() {
			select {
			case wake <- struct{}{}:
			default:
			}
		}
		a.win.OnShow(notify)
		a.win.OnRestore(notify)
		a.win.OnFocus(notify)
		go a.pollCICounts(wake)
		repo := a.repo
		a.spawn(func() { a.loadOpenCounts(repo) })
		if dest.Number > 0 {
			a.handleOpenURL(startURL)
		}
		ready = true
		for _, url := range pending {
			a.handleOpenURL(url)
		}
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
