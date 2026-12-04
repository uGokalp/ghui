package main

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"
)

// workspaceState is what a launch restores of the last session.
type workspaceState struct {
	tabs      []savedTab
	active    int
	favorites []Repository
	settings  map[string]string
	reviews   map[string]ChatgptReview
	recent    []Repository
}

type savedTab struct {
	repo Repository
	kind ItemKind
}

// loadWorkspaceState reads everything a launch restores. On an error it
// still returns what it could read.
func loadWorkspaceState() (workspaceState, error) {
	state := workspaceState{settings: map[string]string{}, reviews: map[string]ChatgptReview{}}
	db, err := database()
	if err != nil {
		return state, err
	}
	var errs []error
	query := func(sql string, each func(v []any)) {
		rows, err := db.Query(context.Background(), sql)
		if err != nil {
			errs = append(errs, err)
			return
		}
		for _, v := range rows.Values {
			each(v)
		}
	}
	query(`SELECT name, kind, active FROM window_tabs ORDER BY position`, func(v []any) {
		r, err := parseRepository(str(v[0]))
		if err != nil {
			return
		}
		kind := KindPRs
		if str(v[1]) == KindIssues.key() {
			kind = KindIssues
		}
		if boolean(v[2]) {
			state.active = len(state.tabs)
		}
		state.tabs = append(state.tabs, savedTab{r, kind})
	})
	repositories := func(list *[]Repository) func(v []any) {
		return func(v []any) {
			if r, err := parseRepository(str(v[0])); err == nil {
				*list = append(*list, r)
			}
		}
	}
	query(`SELECT name FROM favorite_repositories ORDER BY position`, repositories(&state.favorites))
	query(`SELECT name FROM recent_repositories ORDER BY opened DESC LIMIT 30`, repositories(&state.recent))
	query(`SELECT key, value FROM settings`, func(v []any) { state.settings[str(v[0])] = str(v[1]) })
	query(`SELECT key, pr_url, conversation_url FROM chatgpt_reviews`, func(v []any) {
		state.reviews[str(v[0])] = ChatgptReview{Key: str(v[0]), PRURL: str(v[1]), ConversationURL: str(v[2])}
	})
	return state, errors.Join(errs...)
}

func storeOpenTabs(tabs []savedTab, active int) error {
	return withTransaction(func(ctx context.Context, db *sqlite.DB) error {
		if _, err := db.Execute(ctx, `DELETE FROM window_tabs`); err != nil {
			return err
		}
		for i, t := range tabs {
			if _, err := db.Execute(ctx, `INSERT INTO window_tabs (position, name, kind, active) VALUES (?, ?, ?, ?)`,
				i, t.repo.String(), t.kind.key(), either(i == active, 1, 0)); err != nil {
				return err
			}
		}
		return nil
	})
}

func storeFavorites(names []string) error {
	return withTransaction(func(ctx context.Context, db *sqlite.DB) error {
		if _, err := db.Execute(ctx, `DELETE FROM favorite_repositories`); err != nil {
			return err
		}
		for i, name := range names {
			if _, err := db.Execute(ctx, `INSERT INTO favorite_repositories (position, name) VALUES (?, ?)`, i, name); err != nil {
				return err
			}
		}
		return nil
	})
}

func storeSettings(values map[string]string) error {
	return withTransaction(func(ctx context.Context, db *sqlite.DB) error {
		for key, value := range values {
			if _, err := db.Execute(ctx, `INSERT OR REPLACE INTO settings (key, value) VALUES (?, ?)`, key, value); err != nil {
				return err
			}
		}
		return nil
	})
}

func storeRecentRepository(repo Repository) error {
	return withTransaction(func(ctx context.Context, db *sqlite.DB) error {
		_, err := db.Execute(ctx, `INSERT OR REPLACE INTO recent_repositories (key, name, opened) VALUES (?, ?, ?)`,
			repo.lower(), repo.String(), time.Now().UnixMilli())
		return err
	})
}

func storeChatgptReview(review ChatgptReview) error {
	if review.Key == "" {
		return errors.New("missing review key")
	}
	return withTransaction(func(ctx context.Context, db *sqlite.DB) error {
		_, err := db.Execute(ctx, `INSERT OR REPLACE INTO chatgpt_reviews (key, pr_url, conversation_url) VALUES (?, ?, ?)`,
			review.Key, review.PRURL, review.ConversationURL)
		return err
	})
}

// restore applies the last session's state to a new workspace and opens
// its tabs, without showing one.
func (w *Workspace) restore(state workspaceState, err error) {
	w.applySettings(state.settings)
	for _, t := range state.tabs {
		w.add(t.repo, t.kind)
	}
	w.active = min(state.active, max(len(w.tabs)-1, 0))
	w.favorites, w.reviews, w.recentRepos = state.favorites, state.reviews, state.recent
	if err != nil {
		w.storageError = "Could not load the last session: " + err.Error()
	}
}

// saveInBackground runs save off the main thread; a failure shows as the
// workspace's storage error, naming what was not saved.
func (w *Workspace) saveInBackground(what string, save func() error) {
	w.saves.Add(1)
	w.bg.Go(func() {
		defer w.saves.Done()
		if err := save(); err != nil {
			w.saveFailed(what, err)
		}
	})
}

func (w *Workspace) saveFailed(what string, err error) {
	w.post(func() { w.storageError = "Could not save " + what + ": " + err.Error() })
}

// orderedSave keeps one part of the workspace: saves run in the background,
// and an older one cannot land after a newer one.
type orderedSave struct {
	what  string
	asked int
	mu    sync.Mutex
	done  int
}

func (s *orderedSave) run(w *Workspace, save func() error) {
	s.asked++
	n := s.asked
	w.saveInBackground(s.what, func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if n <= s.done {
			return nil
		}
		s.done = n
		return save()
	})
}
