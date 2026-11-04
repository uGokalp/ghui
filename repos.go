package main

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
)

// Repositories to switch to: those opened before, most recent first, and
// those of the gh account, by when they were last pushed to.

func loadRecentRepositories() ([]Repository, error) {
	return loadRepositories(`SELECT name FROM recent_repositories ORDER BY opened DESC LIMIT 30`)
}

// loadRepositories reads the repositories that query names, skipping any
// that no longer parse.
func loadRepositories(query string) ([]Repository, error) {
	db, err := database()
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(context.Background(), query)
	if err != nil {
		return nil, err
	}
	var repos []Repository
	for _, v := range rows.Values {
		if r, err := parseRepository(str(v[0])); err == nil {
			repos = append(repos, r)
		}
	}
	return repos, nil
}

func storeRecentRepository(repo Repository) error {
	return withTransaction(func(ctx context.Context, db *sqlite.DB) error {
		_, err := db.Execute(ctx, `INSERT OR REPLACE INTO recent_repositories (key, name, opened) VALUES (?, ?, ?)`,
			repo.lower(), repo.String(), time.Now().UnixMilli())
		return err
	})
}

// lastRepository is the repository opened last, for a launch without one.
func lastRepository() (Repository, bool) {
	repos, err := loadRecentRepositories()
	if err != nil || len(repos) == 0 {
		return Repository{}, false
	}
	return repos[0], true
}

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

// loadRepositoryChoices reads the recent repositories and, once a session,
// the account's.
func (a *App) loadRepositoryChoices() {
	fetchAccount := !a.ws.accountReposAsked
	a.ws.accountReposAsked = true
	a.spawn(func() {
		if recent, err := loadRecentRepositories(); err == nil {
			a.post(func() { a.ws.recentRepos = recent })
		}
		if !fetchAccount {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		account, err := fetchAccountRepositories(ctx)
		a.post(func() {
			a.ws.accountRepos = account
			if err != nil {
				a.ws.accountReposError = err.Error()
			}
		})
	})
}

// rememberRepository puts repo first among the recent ones.
func (a *App) rememberRepository(repo Repository) {
	recent := []Repository{repo}
	for _, r := range a.ws.recentRepos {
		if r.lower() != repo.lower() {
			recent = append(recent, r)
		}
	}
	a.ws.recentRepos = recent
	a.spawn(func() { storeRecentRepository(repo) })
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
	a.pal.open, a.pal.mode, a.pal.newTab, a.pal.matches = true, paletteRepositories, false, nil
	a.pal.query, a.pal.index, a.pal.reveal = "", 0, true
	a.loadRepositoryChoices()
}
