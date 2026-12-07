package main

import "testing"

func TestDiscussionAndDiffCache(t *testing.T) {
	t.Setenv("GHGUI_NO_CACHE", "0")
	r := DetailRequest{Kind: KindPRs, Repo: Repository{"vlang", "v"}, Number: 4242}
	stored := IssueDetail{Issue: Issue{Number: 4242, Kind: KindPRs, Comments: 3},
		Comments: []Comment{{ID: "c1", Body: "cached", Author: "ada", CreatedAt: "2026-06-01T00:00:00Z"}},
		Cursor:   "cur", HasNext: true}
	if err := storeDiscussion(r, stored); err != nil {
		t.Fatal(err)
	}
	got, ok := readDiscussion(r)
	if !ok || len(got.Comments) != 1 || got.Comments[0].Body != "cached" || got.Comments[0].Author != "ada" ||
		!got.HasNext || got.Cursor != "cur" || got.Issue.Comments != 3 {
		t.Fatalf("read discussion = %+v, %v", got, ok)
	}

	repo := Repository{"vlang", "v"}
	if err := storeDiffCache(repo, 4242, "abc", "diff --git a/x b/x\n"); err != nil {
		t.Fatal(err)
	}
	if text, ok := readDiffCache(repo, 4242, "abc"); !ok || text != "diff --git a/x b/x\n" {
		t.Fatalf("read diff = %q, %v", text, ok)
	}
	if _, ok := readDiffCache(repo, 4242, "moved"); ok {
		t.Error("a diff stored for another commit was returned")
	}
}

func TestCacheStaysOffWhenDisabled(t *testing.T) {
	r := DetailRequest{Kind: KindIssues, Repo: Repository{"vlang", "v"}, Number: 5252}
	if err := storeDiscussion(r, IssueDetail{Comments: []Comment{{ID: "x"}}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := readDiscussion(r); ok {
		t.Error("a discussion was cached while the cache is off")
	}
	if err := storeDiffCache(Repository{"vlang", "v"}, 5252, "h", "diff"); err != nil {
		t.Fatal(err)
	}
	if _, ok := readDiffCache(Repository{"vlang", "v"}, 5252, "h"); ok {
		t.Error("a diff was cached while the cache is off")
	}
}

func TestMergeInfoKnownFromTheListSkipsTheLookup(t *testing.T) {
	(&fakeGH{responses: map[string]string{}}).install(t)
	a, q := testApp(t, KindPRs)
	a.issues = []Issue{{Kind: KindPRs, Number: 7, State: "OPEN", HeadOID: "abc", Mergeable: "MERGEABLE",
		Reactions: []ReactionGroup{{Content: "THUMBS_UP", Users: []string{"chatgpt-codex-connector"}}}}}
	a.startMergeInfoFetches()
	a.bg.Wait()
	if n := len(q.take()); n != 0 {
		t.Fatalf("the list already knew the head and mergeability, but %d lookups ran", n)
	}
	info, ok := a.mergeInfos[7]
	if !ok || !info.MergeableNow || info.HeadOID != "abc" || info.Mergeable != "MERGEABLE" {
		t.Fatalf("merge info = %+v, %v", info, ok)
	}
}
