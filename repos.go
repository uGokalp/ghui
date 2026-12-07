package main

import (
	"context"
	"encoding/json"
	"strings"
	"time"
)

// Repositories to switch to: those opened before, most recent first, and
// those of the gh account, by when they were last pushed to.

func fetchAccountRepositories(ctx context.Context) ([]Repository, error) {
	out, err := runGHRaw(ctx, "api", "user/repos?sort=pushed&per_page=100&affiliation=owner,collaborator,organization_member",
		"--jq", ".[].full_name")
	if err != nil {
		return nil, err
	}
	var repos []Repository
	for _, line := range strings.Fields(out) {
		var name string
		if json.Unmarshal([]byte(line), &name) != nil {
			name = line
		}
		if r, err := parseRepository(name); err == nil {
			repos = append(repos, r)
		}
	}
	return repos, nil
}

// loadAccountRepositories reads the gh account's repositories, once a
// session unless it fails.
func (w *Workspace) loadAccountRepositories() {
	if w.accountReposAsked {
		return
	}
	w.accountReposAsked, w.accountReposError = true, ""
	w.bg.Go(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		account, err := fetchAccountRepositories(ctx)
		w.post(func() {
			w.accountRepos = account
			if err != nil {
				w.accountReposAsked, w.accountReposError = false, err.Error()
			}
		})
	})
}

// rememberRepository puts repo first among the recent ones.
func (w *Workspace) rememberRepository(repo Repository) {
	recent := []Repository{repo}
	for _, r := range w.recentRepos {
		if r.lower() != repo.lower() {
			recent = append(recent, r)
		}
	}
	w.recentRepos = recent
	w.saveInBackground("your recent repositories", func() error { return storeRecentRepository(repo) })
}

// switchRepository opens another repository's pull requests in this tab,
// or shows the tab that has it open. From a new tab's picker, it opens one.
func (a *App) switchRepository(repo Repository) {
	w := a.ws
	if i := w.find(repo); (i >= 0 && w.tabs[i] != a) || (a.pal.newTab && a.pal.mode == paletteRepositories) {
		a.pal.newTab = false
		w.show(repo, KindPRs)
		return
	}
	a.openDestination(GithubDestination{Repo: repo, Kind: KindPRs})
}

func (a *App) openRepositoryPicker() {
	a.pal.open, a.pal.mode, a.pal.newTab, a.pal.matches, a.pal.baseItems = true, paletteRepositories, false, nil, nil
	a.pal.query, a.pal.index, a.pal.reveal = "", 0, true
	a.ws.loadAccountRepositories()
}
