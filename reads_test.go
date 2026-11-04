package main

import "testing"

func TestReadSlotDropsOlderTokens(t *testing.T) {
	var s readSlot
	if s.accepts(readToken{}) {
		t.Error("a token never begun should be stale")
	}
	first := s.begin()
	if !s.accepts(first) || !s.accepts(first) {
		t.Error("a streaming read should be accepted for every result")
	}
	second := s.begin()
	if s.accepts(first) || first.ctx.Err() == nil {
		t.Error("a newer begin should make the older read stale and cancel it")
	}
	s.cancel()
	if s.accepts(second) || second.ctx.Err() == nil {
		t.Error("a cancel should make the read stale and cancel it")
	}
}

func TestTabReadsCancelEverySlot(t *testing.T) {
	var r tabReads
	slots := []*readSlot{&r.list, &r.detail, &r.diff, &r.reference, &r.mergeInfo, &r.ciCounts, &r.openCounts}
	tokens := make([]readToken, len(slots))
	for i, s := range slots {
		tokens[i] = s.begin()
	}
	r.cancel()
	for i, s := range slots {
		if s.accepts(tokens[i]) {
			t.Errorf("slot %d still accepts a read begun before the cancel", i)
		}
	}
}

func TestChangingKindDropsAPendingList(t *testing.T) {
	(&fakeGH{responses: map[string]string{"graphql": `{"data":{}}`}}).install(t)
	a, _ := testApp(t, KindIssues)
	read := a.beginFetch(false)
	a.changeKind(KindPRs)
	a.applyResult(FetchResult{Request: read, Page: IssuePage{Issues: []Issue{{Kind: KindIssues, Number: 1, State: "OPEN"}}}, Done: true})
	if len(a.issues) != 0 {
		t.Errorf("a list read before the kind changed landed: %+v", a.issues)
	}
}

func TestOpeningAnotherItemDropsAPendingDetail(t *testing.T) {
	(&fakeGH{responses: map[string]string{"graphql": `{"data":{}}`}}).install(t)
	a, _ := testApp(t, KindIssues)
	a.activeIssue = 5
	read := a.beginDetailFetch(false)
	a.openIssue(6)
	a.applyDetailResult(DetailResult{Request: read, Part: PartBody, Detail: IssueDetail{Issue: Issue{Kind: KindIssues, Number: 5, Title: "stale"}}})
	if a.detail.Issue.Title == "stale" {
		t.Error("a detail read for the previous item landed")
	}
}

func TestChangingRepositoryDropsAPendingDiff(t *testing.T) {
	(&fakeGH{responses: map[string]string{"pulls/7": "diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1 +1 @@\n-a\n+b\n"}}).install(t)
	a, q := testApp(t, KindPRs)
	a.activeIssue = 7
	a.startDiffFetch()
	a.bg.Wait()
	late := q.take()
	a.changeRepository(Repository{"vlang", "ui"})
	for _, fn := range late {
		fn()
	}
	if a.diffLoaded || a.diffError != "" || len(a.diffFiles) != 0 {
		t.Error("a diff read in the previous repository landed")
	}
}

func TestReturningToARepositoryDropsItsFirstOpenCounts(t *testing.T) {
	(&fakeGH{responses: map[string]string{
		"graphql": `{"data":{"repository":{"issues":{"totalCount":3},"pullRequests":{"totalCount":4}}}}`,
	}}).install(t)
	a, q := testApp(t, KindIssues)
	v := a.repo
	a.startOpenCounts()
	a.bg.Wait()
	late := q.take()
	a.changeRepository(Repository{"vlang", "ui"})
	a.changeRepository(v)
	a.bg.Wait()
	q.take()
	clear(a.openCounts)
	for _, fn := range late {
		fn()
	}
	if len(a.openCounts) != 0 {
		t.Errorf("counts read before leaving the repository landed: %v", a.openCounts)
	}
}

func TestRetiredTabIgnoresLateMergeInfoAndCICounts(t *testing.T) {
	(&fakeGH{responses: map[string]string{"actions/runs": "2"}}).install(t)
	a, q := testApp(t, KindPRs)
	a.issues = []Issue{{Kind: KindPRs, Number: 7, State: "OPEN",
		Reactions: []ReactionGroup{{Content: "THUMBS_UP", Users: []string{"chatgpt-codex-connector"}}}}}
	a.startMergeInfoFetches()
	a.startCICounts()
	a.bg.Wait()
	late := q.take()
	if len(late) != 2 {
		t.Fatalf("expected a merge info and a CI result, got %d", len(late))
	}
	a.retire()
	for _, fn := range late {
		fn()
	}
	if len(a.mergeInfos) != 0 || len(a.mergeInfoFailed) != 0 {
		t.Error("a retired tab took a merge info result")
	}
	if a.ciCountsKnown {
		t.Error("a retired tab took CI counts")
	}
}

func TestClosingAnIssueDropsAPendingReference(t *testing.T) {
	(&fakeGH{responses: map[string]string{
		"DiscussionReference":    `{"data":{"repository":{"issueOrPullRequest":{"__typename":"Issue"}}}}`,
		"repos/vlang/v/issues/5": `{"number":5,"state":"closed","state_reason":"completed","updated_at":"2024-06-01T00:00:00Z"}`,
	}}).install(t)
	a, q := testApp(t, KindIssues)
	a.issues = []Issue{{Kind: KindIssues, Number: 5, State: "OPEN"}}
	a.openCount, a.loadedState = 1, "OPEN"
	a.openIssue(5)
	a.bg.Wait()
	q.take()
	a.lookUpReference(9)
	a.bg.Wait()
	late := q.take()
	closed, storageError, err := closeItem(a.repo, a.detail.Issue)
	if err != nil {
		t.Fatal(err)
	}
	a.applyClosed(closed, storageError)
	for _, fn := range late {
		fn()
	}
	if a.activeIssue != 5 || a.referenceLoading {
		t.Errorf("a reference looked up before the closure opened #%d", a.activeIssue)
	}
}
