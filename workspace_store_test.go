package main

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestWorkspaceSavesWithoutTabs(t *testing.T) {
	w, _ := testWorkspace(t)
	rust := Repository{"rust-lang", "rust"}
	w.toggleFavorite(rust)
	w.density = 1
	w.savePreferences()
	state := savedState(t, w)
	if !slices.Contains(state.favorites, rust) || state.settings["density"] != "1" {
		t.Errorf("saved with no tab open: favorites %v, settings %v", state.favorites, state.settings)
	}
}

func TestWorkspaceStateRoundTrip(t *testing.T) {
	v, other := Repository{"vlang", "v"}, Repository{"vlang", "ui"}
	review := ChatgptReview{Key: "https://github.com/vlang/v/pull/7", PRURL: "https://github.com/vlang/v/pull/7", ConversationURL: "https://chatgpt.com/c/1"}
	for _, err := range []error{
		storeOpenTabs([]savedTab{{v, KindPRs}, {other, KindIssues}}, 1),
		storeFavorites([]string{"vlang/ui"}),
		storeSettings(map[string]string{"keybindings": `{"refresh":["cmd+t"]}`, "diff_layout": "1"}),
		storeRecentRepository(other),
		storeChatgptReview(review),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	state, err := loadWorkspaceState()
	if err != nil {
		t.Fatal(err)
	}
	w, _ := testWorkspace(t)
	w.restore(state, nil)
	if len(w.tabs) != 2 || w.tabs[w.active].repo != other || w.tabs[w.active].kind != KindIssues {
		t.Errorf("tabs %d, active %d", len(w.tabs), w.active)
	}
	if !slices.Equal(w.favorites, []Repository{other}) || !slices.Contains(w.recentRepos, other) || w.reviews[review.Key] != review {
		t.Errorf("favorites %v, recent %v, reviews %v", w.favorites, w.recentRepos, w.reviews)
	}
	if w.diffLayout != 1 || w.bindings(commandByID("refresh"))[0] != key(ui.Cmd, ui.KeyT) {
		t.Errorf("settings: layout %d, refresh keys %v", w.diffLayout, w.bindings(commandByID("refresh")))
	}
}

func TestFailedWorkspaceSaveShows(t *testing.T) {
	w, q := testWorkspace(t)
	w.tabSaves.run(w, func() error { return errors.New("disk full") })
	w.bg.Wait()
	for _, fn := range q.take() {
		fn()
	}
	if w.storageError != "Could not save your tabs: disk full" {
		t.Errorf("storage error = %q", w.storageError)
	}
	restored, _ := testWorkspace(t)
	restored.restore(workspaceState{}, errors.New("locked"))
	if !strings.Contains(restored.storageError, "locked") {
		t.Errorf("a failed load should show: %q", restored.storageError)
	}
}
