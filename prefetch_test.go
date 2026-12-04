package main

import (
	"strings"
	"testing"
	"time"
)

func prefetchedNumbers(f *fakeGH) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var numbers []string
	for _, call := range f.calls {
		for _, arg := range call {
			if n, ok := strings.CutPrefix(arg, "number="); ok {
				numbers = append(numbers, n)
			}
		}
	}
	return numbers
}

func TestPrefetchWaitsForThePointerToRest(t *testing.T) {
	f := &fakeGH{responses: map[string]string{"graphql": `{"data":{}}`}}
	f.install(t)
	a, _ := testApp(t, KindIssues)
	a.issues = []Issue{{Kind: KindIssues, Number: 1, State: "OPEN"}, {Kind: KindIssues, Number: 2, State: "OPEN"}}
	at := time.Unix(0, 0)
	frame := func(after time.Duration, row int) time.Duration {
		at = at.Add(after)
		a.startHoverFrame()
		if row == 0 {
			return 0
		}
		return a.dwell(row, at)
	}

	frame(0, 1)
	frame(300*time.Millisecond, 2)
	frame(300*time.Millisecond, 0)
	if rest := frame(300*time.Millisecond, 2); rest != prefetchDwell {
		t.Fatalf("coming back to a row waits %v, not the whole dwell", rest)
	}
	frame(prefetchDwell-time.Millisecond, 2)
	a.bg.Wait()
	if got := prefetchedNumbers(f); len(got) != 0 {
		t.Fatalf("passing over rows prefetched %v", got)
	}

	frame(time.Millisecond, 2)
	frame(time.Second, 2)
	a.bg.Wait()
	got := prefetchedNumbers(f)
	if len(got) == 0 || strings.Join(got, ",") != strings.Repeat("2,", len(got)-1)+"2" {
		t.Fatalf("resting on #2 prefetched %v", got)
	}
	calls := len(got)
	frame(time.Second, 2)
	a.bg.Wait()
	if len(prefetchedNumbers(f)) != calls {
		t.Fatal("resting on a row prefetched it again")
	}
}

func TestPrefetchedItemOpensLoaded(t *testing.T) {
	(&fakeGH{responses: map[string]string{"graphql": `{"data":{}}`}}).install(t)
	a, _ := testApp(t, KindIssues)
	a.issues = []Issue{{Kind: KindIssues, Number: 4, State: "OPEN", Title: "listed"}}
	read := a.reads.prefetch.begin()
	r := DetailRequest{Kind: KindIssues, Repo: a.repo, Number: 4, read: read}
	a.landPrefetch(DetailResult{Request: r, Part: PartComments, Detail: IssueDetail{Comments: []Comment{{ID: "c1", Body: "first"}}}, Done: true})
	a.landPrefetch(DetailResult{Request: r, Part: PartBody, Detail: IssueDetail{Issue: Issue{Kind: KindIssues, Number: 4, State: "OPEN", Title: "fetched", Body: "body"}}, Done: true})

	a.openIssue(4)
	if !a.detailLoaded || !a.detailCommentsLoaded || a.detail.Issue.Body != "body" || len(a.detail.Comments) != 1 {
		t.Errorf("a prefetched item opened without what was fetched: loaded %v, comments %v, %+v", a.detailLoaded, a.detailCommentsLoaded, a.detail)
	}
}

func TestPrefetchLandsNothingOnceStopped(t *testing.T) {
	(&fakeGH{responses: map[string]string{"graphql": `{"data":{}}`}}).install(t)
	a, _ := testApp(t, KindIssues)
	a.issues = []Issue{{Kind: KindIssues, Number: 4, State: "OPEN"}, {Kind: KindIssues, Number: 5, State: "OPEN"}}
	body := func(read readToken) DetailResult {
		r := DetailRequest{Kind: KindIssues, Repo: a.repo, Number: 4, read: read}
		return DetailResult{Request: r, Part: PartBody, Detail: IssueDetail{Issue: Issue{Kind: KindIssues, Number: 4, State: "OPEN", Title: "stale"}}, Done: true}
	}

	read := a.reads.prefetch.begin()
	a.landWrite(a.issues[0], func(i Issue) Issue { i.State = "CLOSED"; return i })
	a.landPrefetch(body(read))
	if c, ok := a.detailCache[4]; ok && c.Detail.Issue.Title == "stale" {
		t.Error("a prefetch begun before a write landed after it")
	}

	read = a.reads.prefetch.begin()
	a.openIssue(5)
	a.landPrefetch(body(read))
	if _, ok := a.detailCache[4]; ok {
		t.Error("a prefetch landed after an item was opened")
	}
}

const prefetchPatch = "diff --git a/a.v b/a.v\n--- a/a.v\n+++ b/a.v\n@@ -1 +1 @@\n-old\n+new\n"

func diffCalls(f *fakeGH) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var numbers []string
	for _, call := range f.calls {
		if len(call) > 2 && call[0] == "pr" && call[1] == "diff" {
			numbers = append(numbers, call[2])
		}
	}
	return numbers
}

func TestRestingOnAPullRequestLoadsItsFiles(t *testing.T) {
	f := &fakeGH{responses: map[string]string{"graphql": `{"data":{}}`, "pr diff": prefetchPatch}}
	f.install(t)
	a, q := testApp(t, KindPRs)
	a.issues = []Issue{{Kind: KindPRs, Number: 7, State: "OPEN", ChangedFiles: 1}, {Kind: KindPRs, Number: 8, State: "OPEN", ChangedFiles: maxPrefetchFiles + 1}}
	at := time.Unix(0, 0)
	for _, row := range []int{7, 8} {
		a.startHoverFrame()
		a.dwell(row, at)
		at = at.Add(prefetchDwell)
		a.startHoverFrame()
		a.dwell(row, at)
		a.bg.Wait()
		for _, fn := range q.take() {
			fn()
		}
	}
	if got := strings.Join(diffCalls(f), ","); got != "7" {
		t.Fatalf("diffs prefetched: %s", got)
	}

	a.openIssue(7)
	a.showDiff()
	if !a.diffVisible || !a.diffLoaded || len(a.diffFiles) != 1 {
		t.Fatalf("prefetched files did not show at once: loaded %v, %d files", a.diffLoaded, len(a.diffFiles))
	}
	if !a.diffLoading {
		t.Error("prefetched files were not brought up to date")
	}
}

func TestOpeningAPullRequestLoadsItsFilesAhead(t *testing.T) {
	f := &fakeGH{responses: map[string]string{"graphql": `{"data":{}}`, "pr diff": prefetchPatch}}
	f.install(t)
	a, q := testApp(t, KindPRs)
	a.issues = []Issue{{Kind: KindPRs, Number: 7, State: "OPEN", ChangedFiles: 1}}
	a.openIssue(7)
	a.bg.Wait()
	for _, fn := range q.take() {
		fn()
	}
	if got := strings.Join(diffCalls(f), ","); got != "7" {
		t.Fatalf("diffs prefetched: %s", got)
	}
	a.showDiff()
	if !a.diffLoaded || len(a.diffFiles) != 1 {
		t.Fatalf("files did not show at once: loaded %v, %d files", a.diffLoaded, len(a.diffFiles))
	}
}

func TestSwitchingRepositoryForgetsADiffPrefetch(t *testing.T) {
	f := &fakeGH{responses: map[string]string{"graphql": `{"data":{}}`, "pr diff": prefetchPatch}}
	f.install(t)
	a, q := testApp(t, KindPRs)
	pr := Issue{Kind: KindPRs, Number: 7, State: "OPEN", ChangedFiles: 1}
	a.prefetchDiff(pr)
	a.changeRepository(Repository{Owner: "vlang", Name: "ui"})
	a.bg.Wait()
	for _, fn := range q.take() {
		fn()
	}
	before := len(diffCalls(f))
	a.prefetchDiff(pr)
	a.bg.Wait()
	if len(diffCalls(f)) == before {
		t.Error("the new repository's pull request #7 was not prefetched")
	}
}
