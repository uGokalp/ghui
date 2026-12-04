package main

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestReviewsLoadedAfterTabsShowInEveryTab(t *testing.T) {
	w, _ := testWorkspace(t)
	v := w.add(Repository{"vlang", "v"}, KindPRs)
	other := w.add(Repository{"vlang", "ui"}, KindPRs)
	pr := Issue{Kind: KindPRs, Number: 7}
	w.reviews = map[string]ChatgptReview{
		"https://github.com/vlang/v/pull/7":  {},
		"https://github.com/vlang/ui/pull/7": {},
	}
	if v.chatgptReviewMarker(pr) == "" || other.chatgptReviewMarker(pr) == "" {
		t.Error("reviews loaded after the tabs opened should show in each")
	}
}

func TestRememberedRepositoryShowsFirstInEveryTab(t *testing.T) {
	(&fakeGH{responses: map[string]string{"graphql": `{"data":{}}`}}).install(t)
	w, _ := testWorkspace(t)
	v := w.show(Repository{"vlang", "v"}, KindPRs)
	other := w.show(Repository{"vlang", "ui"}, KindPRs)
	w.activate(w.find(v.repo))
	items := other.repositoryItems()
	var recent []string
	for _, item := range items {
		if strings.HasPrefix(item.Detail, "Recent") {
			recent = append(recent, item.Title)
		}
	}
	if len(recent) < 2 || recent[0] != "vlang/v" {
		t.Errorf("recent in the other tab = %v", recent)
	}
}

func TestDraftSurvivesSwitchingRepository(t *testing.T) {
	(&fakeGH{responses: map[string]string{"graphql": `{"data":{}}`}}).install(t)
	a, _ := testApp(t, KindIssues)
	v := a.repo
	a.drafts()[7] = "half written"
	a.changeRepository(Repository{"vlang", "ui"})
	if a.drafts()[7] != "" {
		t.Error("another repository's tab shows the draft")
	}
	a.changeRepository(v)
	if a.drafts()[7] != "half written" {
		t.Errorf("the draft did not come back: %v", a.drafts())
	}
}

func TestWorkspaceStorageErrorShowsInATab(t *testing.T) {
	(&fakeGH{responses: map[string]string{"graphql": `{"data":{}}`}}).install(t)
	a, _ := testApp(t, KindIssues)
	a.ws.storageError = "Could not load saved ChatGPT reviews: locked"
	a.beginFetch(false)
	if !strings.Contains(a.storageProblem(), "ChatGPT") {
		t.Errorf("storage problem = %q", a.storageProblem())
	}
	a.storageError = "disk full"
	if a.storageProblem() != "disk full" {
		t.Errorf("the tab's own error should come first: %q", a.storageProblem())
	}
}

func TestCIRunsAreCountedOnlyWhenAsked(t *testing.T) {
	f := &fakeGH{responses: map[string]string{"graphql": `{"data":{}}`, "actions/runs": "3"}}
	f.install(t)
	w, q := testWorkspace(t)
	v := w.show(Repository{"vlang", "v"}, KindPRs)
	w.show(Repository{"vlang", "ui"}, KindPRs)
	w.activate(w.find(v.repo))
	v.changeRepository(Repository{"vlang", "pkg"})
	countCalls := func() int {
		f.mu.Lock()
		defer f.mu.Unlock()
		n := 0
		for _, call := range f.calls {
			if strings.Contains(strings.Join(call, " "), "actions/runs") {
				n++
			}
		}
		return n
	}
	for _, a := range w.tabs {
		a.bg.Wait()
	}
	if n := countCalls(); n != 0 {
		t.Fatalf("showing tabs and switching repositories read CI runs %d times", n)
	}
	tt := ui.NewTester(w.view, 1400, 800)
	tt.Frame()
	if err := tt.Click("GitHub Actions"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Counting runs…") {
		t.Errorf("no progress shown: %q", tt.Texts())
	}
	v.bg.Wait()
	for _, fn := range q.take() {
		fn()
	}
	tt.Frame()
	if n := countCalls(); n != 2 || !v.ciCountsKnown || v.ciInProgress != 3 || v.ciQueued != 3 {
		t.Errorf("after a click: %d calls, known %v, %d running, %d queued", n, v.ciCountsKnown, v.ciInProgress, v.ciQueued)
	}
}
