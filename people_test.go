package main

import (
	"os"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestDecodeReviewers(t *testing.T) {
	d, err := decodeDetail(`{"data":{"repository":{"issue":{"__typename":"PullRequest","number":7,"title":"T","url":"u",
		"assignees":{"nodes":[{"login":"ann","avatarUrl":"https://a/ann"}]},
		"reviewRequests":{"nodes":[
			{"asCodeOwner":true,"requestedReviewer":{"__typename":"Team","combinedSlug":"acme/backend","avatarUrl":"https://a/t"}},
			{"asCodeOwner":false,"requestedReviewer":{"__typename":"User","login":"bob"}},
			{"asCodeOwner":false,"requestedReviewer":null}]},
		"latestReviews":{"nodes":[{"state":"APPROVED","author":{"login":"cy"}},{"state":"COMMENTED","author":{"login":"bob"}}]},
		"participants":{"nodes":[{"login":"ann","avatarUrl":"https://a/ann"},{"login":"cy"}]}}}}}`, PartBody)
	if err != nil {
		t.Fatal(err)
	}
	got := d.Issue.Reviewers
	want := []Reviewer{{Login: "acme/backend", Team: true, CodeOwner: true}, {Login: "bob"}, {Team: true}, {Login: "cy", State: "APPROVED"}}
	if !slices.Equal(got, want) {
		t.Errorf("reviewers = %+v", got)
	}
	if !slices.Equal(d.Issue.Participants, []string{"ann", "cy"}) || d.Issue.Avatars["ann"] != "https://a/ann" || d.Issue.Avatars["acme/backend"] != "https://a/t" {
		t.Errorf("participants %v, avatars %v", d.Issue.Participants, d.Issue.Avatars)
	}
	if !slices.Equal(requestedFrom(d.Issue), []string{"acme/backend", "bob", "A team you cannot see"}) {
		t.Errorf("requested from %v", requestedFrom(d.Issue))
	}
}

func inboxFixture() inboxState {
	pr := func(n int, reviewers ...Reviewer) Issue {
		return Issue{Kind: KindPRs, Number: n, Title: "PR " + itoa(n), URL: "https://github.com/acme/app/pull/" + itoa(n), Reviewers: reviewers}
	}
	app := Repository{"acme", "app"}
	return inboxState{viewer: "me", loaded: true, teams: map[string]bool{"acme/backend": true, "acme/everyone": true}, items: []inboxItem{
		{Repo: app, Issue: pr(1, Reviewer{Login: "me"}), sections: []inboxSection{inboxReviews}},
		{Repo: app, Issue: pr(2, Reviewer{Login: "acme/backend", Team: true}, Reviewer{Login: "acme/design", Team: true}), sections: []inboxSection{inboxReviews}},
		{Repo: app, Issue: pr(3, Reviewer{Login: "acme/everyone", Team: true}), sections: []inboxSection{inboxReviews}},
		{Repo: app, Issue: pr(4, Reviewer{Login: "acme/everyone", Team: true}), sections: []inboxSection{inboxReviews, inboxMentions}},
		{Repo: app, Issue: Issue{Kind: KindIssues, Number: 5, Title: "Crash", URL: "https://github.com/acme/app/issues/5"}, sections: []inboxSection{inboxAssigned}},
	}}
}

func TestInboxReasonsNameTheTeamsAsked(t *testing.T) {
	in := inboxFixture()
	keys := func(it inboxItem) []string {
		var out []string
		for _, r := range in.reasons(it) {
			out = append(out, r.key)
		}
		return out
	}
	if got := keys(in.items[1]); !slices.Equal(got, []string{"team:acme/backend"}) {
		t.Errorf("a team the account is not in counts: %v", got)
	}
	if got := keys(in.items[3]); !slices.Equal(got, []string{"team:acme/everyone", "mentioned"}) {
		t.Errorf("reasons = %v", got)
	}
	in.teams = nil
	if got := keys(in.items[1]); !slices.Equal(got, []string{"team:acme/backend", "team:acme/design"}) {
		t.Errorf("with the teams unknown, every team asked should show: %v", got)
	}
	var labels []string
	for _, f := range in.inboxFilters() {
		labels = append(labels, f.reason.label+":"+itoa(f.count))
	}
	if !slices.Equal(labels, []string{"You:1", "acme/backend:1", "acme/design:1", "acme/everyone:2", "Assigned:1", "Mentioned:1"}) {
		t.Errorf("filters = %v", labels)
	}
}

func TestMutingATeamHidesItsRequests(t *testing.T) {
	w, _ := testWorkspace(t)
	w.inbox = inboxFixture()
	if w.inboxCount(inboxReviews) != 4 {
		t.Fatalf("reviews = %d", w.inboxCount(inboxReviews))
	}
	w.muteInboxReason("team:acme/everyone", true)
	if n := w.inboxCount(inboxReviews); n != 2 {
		t.Errorf("muted team's requests still count: %d", n)
	}
	if n := w.inboxCount(inboxMentions); n != 1 {
		t.Errorf("an item also mentioning the account should move to Mentions: %d", n)
	}
	w.setInboxFilter("team:acme/everyone")
	if rows := w.inboxRows(); len(rows) != 3 {
		t.Errorf("filtering by a muted team should still show its items: %+v", rows)
	}
	w.setInboxFilter("team:acme/everyone")
	if w.inbox.filter != "" {
		t.Error("choosing the filter again should clear it")
	}
	if w.preferences()["inbox_muted"] != "team:acme/everyone" {
		t.Errorf("muted not saved: %v", w.preferences())
	}
	w.loadMuted("a,b")
	if !w.inbox.muted["a"] || !w.inbox.muted["b"] || len(w.inbox.muted) != 2 {
		t.Errorf("muted = %v", w.inbox.muted)
	}
}

func TestInboxFilterBarMutesFromItsMenu(t *testing.T) {
	(&fakeGH{responses: map[string]string{"graphql": `{"data":{}}`}}).install(t)
	a, _ := testApp(t, KindPRs)
	a.ws.inbox = inboxFixture()
	a.inboxShown = true
	tt := ui.NewTester(a.view, 1200, 700)
	tt.Frame()
	if !tt.HasText("Requested from you") || !tt.HasText("acme/everyone") {
		t.Fatal("rows should say why they are in the inbox")
	}
	tt.Click("acme/backend")
	tt.Frame()
	if a.ws.inbox.filter != "team:acme/backend" {
		t.Errorf("filter = %q", a.ws.inbox.filter)
	}
}

func TestDetailPanelShowsReviewersAndToggles(t *testing.T) {
	(&fakeGH{responses: map[string]string{"graphql": `{"data":{}}`}}).install(t)
	a, _ := testApp(t, KindPRs)
	a.activeIssue = 7
	a.detailLoaded = true
	a.detail = IssueDetail{Issue: Issue{Kind: KindPRs, Number: 7, Title: "Speed up", State: "OPEN", Assignees: []string{"ann"},
		Labels: []Label{{Name: "perf", Color: "0e8a16"}}, Milestone: "v1.0", Participants: []string{"ann", "cy"},
		Reviewers: []Reviewer{{Login: "acme/everyone", Team: true}, {Login: "cy", State: "APPROVED"}}}}
	tt := ui.NewTester(a.view, 1200, 700)
	tt.Frame()
	for _, s := range []string{"Reviewers", "acme/everyone", "cy", "Assignees", "ann", "v1.0", "2 participants"} {
		if !tt.HasText(s) {
			t.Errorf("panel lacks %q", s)
		}
	}
	if os.Getenv("SNAP") != "" {
		savePNG(t, tt, "detail_panel.png")
		tt.SetDark(true)
		tt.Frame()
		savePNG(t, tt, "detail_panel_dark.png")
		tt.SetDark(false)
	}
	commandByID("item.panel").run(a)
	tt.Frame()
	if tt.HasText("Reviewers") {
		t.Error("the panel should hide")
	}
}

func TestInboxScreenshots(t *testing.T) {
	if os.Getenv("SNAP") == "" {
		t.Skip()
	}
	(&fakeGH{responses: map[string]string{"graphql": `{"data":{}}`}}).install(t)
	a, _ := testApp(t, KindPRs)
	a.ws.inbox = inboxFixture()
	a.ws.inbox.muted = map[string]bool{"team:acme/everyone": true}
	a.inboxShown = true
	tt := ui.NewTester(a.view, 1200, 600)
	tt.Frame()
	savePNG(t, tt, "inbox_reasons.png")
}
