package main

import "testing"

// runPosted waits for a's background work and runs what it posted once.
func runPosted(a *App, q *queue) {
	a.bg.Wait()
	for _, fn := range q.take() {
		fn()
	}
}

func TestMarkingReadyLeavesTheClosedPageAlone(t *testing.T) {
	(&fakeGH{responses: map[string]string{"pr ready": ""}}).install(t)
	a, q := testApp(t, KindPRs)
	draft := Issue{Kind: KindPRs, Number: 7, State: "OPEN", IsDraft: true}
	closed := IssuePage{Issues: []Issue{{Kind: KindPRs, Number: 3, State: "CLOSED"}}, OpenCount: 1, ClosedCount: 1}
	a.listCache["prs_CLOSED"] = closed
	a.issues, a.openCount, a.closedCount, a.loadedState = []Issue{draft}, 1, 1, "OPEN"
	a.activeIssue, a.detail, a.detailLoaded = 7, IssueDetail{Issue: draft}, true
	a.startMarkReady()
	runPosted(a, q)
	if err := a.readyOp.errors[7]; err != "" {
		t.Fatal(err)
	}
	if len(a.issues) != 1 || a.issues[0].IsDraft || a.detail.Issue.IsDraft || a.openCount != 1 || a.closedCount != 1 {
		t.Errorf("open list %+v counts %d/%d, detail draft %v", a.issues, a.openCount, a.closedCount, a.detail.Issue.IsDraft)
	}
	if page := a.listCache["prs_CLOSED"]; len(page.Issues) != 1 || page.Issues[0].Number != 3 || page.OpenCount != 1 || page.ClosedCount != 1 {
		t.Errorf("the Closed page changed: %+v", page)
	}
}

func TestClosingMovesTheItemToTheCachedClosedPage(t *testing.T) {
	(&fakeGH{responses: map[string]string{
		"repos/vlang/v/issues/5": `{"number":5,"state":"closed","state_reason":"completed","updated_at":"2024-06-01T00:00:00Z"}`,
	}}).install(t)
	a, q := testApp(t, KindIssues)
	open := Issue{Kind: KindIssues, Number: 5, State: "OPEN", Title: "Bug"}
	a.listCache["issues_CLOSED"] = IssuePage{OpenCount: 1}
	a.issues, a.openCount, a.loadedState = []Issue{open}, 1, "OPEN"
	a.activeIssue, a.detail, a.detailLoaded = 5, IssueDetail{Issue: open}, true
	a.startClose()
	runPosted(a, q)
	page := a.listCache["issues_CLOSED"]
	if len(page.Issues) != 1 || page.Issues[0].Title != "Bug" || page.Issues[0].State != "CLOSED" || page.OpenCount != 0 || page.ClosedCount != 1 {
		t.Errorf("Closed page = %+v", page)
	}
}

func TestFailedMergeForgetsTheMergeInfo(t *testing.T) {
	(&fakeGH{responses: map[string]string{}}).install(t)
	a, q := testApp(t, KindPRs)
	pr := Issue{Kind: KindPRs, Number: 7, State: "OPEN"}
	a.issues = []Issue{pr}
	a.mergeInfos[7] = MergeInfo{MergeableNow: true}
	a.mergeInfoFailed[7] = true
	a.startSquashMerge(pr)
	runPosted(a, q)
	if a.mergeOp.errors[7] == "" {
		t.Fatal("the merge should have failed")
	}
	if _, ok := a.mergeInfos[7]; ok || a.mergeInfoFailed[7] {
		t.Error("a failed merge should look the PR up again")
	}
}

func TestWriteFinishingAfterARepositorySwitchChangesNothing(t *testing.T) {
	(&fakeGH{responses: map[string]string{
		"repos/vlang/v/issues/5": `{"number":5,"state":"closed","state_reason":"completed","updated_at":"2024-06-01T00:00:00Z"}`,
	}}).install(t)
	a, q := testApp(t, KindIssues)
	open := Issue{Kind: KindIssues, Number: 5, State: "OPEN"}
	a.issues, a.loadedState = []Issue{open}, "OPEN"
	a.activeIssue, a.detail, a.detailLoaded = 5, IssueDetail{Issue: open}, true
	a.startClose()
	a.bg.Wait()
	late := q.take()
	a.changeRepository(Repository{"vlang", "ui"})
	a.issues = []Issue{open}
	a.listCache["issues_CLOSED"] = IssuePage{}
	for _, fn := range late {
		fn()
	}
	if len(a.issues) != 1 || a.issues[0].State != "OPEN" || len(a.listCache["issues_CLOSED"].Issues) != 0 || a.closeOp.errors[5] != "" {
		t.Errorf("a write from the previous repository landed: %+v", a.issues)
	}
}
