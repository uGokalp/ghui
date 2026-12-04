package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func TestMain(m *testing.M) {
	os.Setenv("GHGUI_NO_CACHE", "1")
	dir, err := os.MkdirTemp("", "ghui-test")
	if err != nil {
		panic(err)
	}
	os.Setenv("GHGUI_DB_PATH", filepath.Join(dir, "ghui.sqlite3"))
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// fakeGH answers gh calls by the first argument that matches a key.
type fakeGH struct {
	mu        sync.Mutex
	responses map[string]string
	calls     [][]string
}

func (f *fakeGH) install(t *testing.T) {
	previous := runGHCommand
	runGHCommand = func(_ context.Context, _ string, args []string, _ map[string]string) (string, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls = append(f.calls, args)
		joined := strings.Join(args, " ")
		for key, response := range f.responses {
			if strings.Contains(joined, key) {
				return response, nil
			}
		}
		return "", errors.New("unexpected gh call: " + joined)
	}
	t.Cleanup(func() { runGHCommand = previous })
}

// queue collects the main-thread work of background requests, which tests
// run in order.
type queue struct {
	mu   sync.Mutex
	work []func()
}

func (q *queue) post(fn func()) {
	q.mu.Lock()
	q.work = append(q.work, fn)
	q.mu.Unlock()
}

func (q *queue) take() []func() {
	q.mu.Lock()
	defer q.mu.Unlock()
	work := q.work
	q.work = nil
	return work
}

// testApp waits for its background work when the test ends, before
// fakeGH's cleanup restores gh, so no request outlives its test.
func testApp(t testing.TB, kind ItemKind) (*App, *queue) {
	w := newWorkspace()
	q := &queue{}
	w.postFn = q.post
	a := w.add(Repository{Owner: "vlang", Name: "v"}, kind)
	t.Cleanup(func() {
		a.bg.Wait()
		w.bg.Wait()
	})
	return a, q
}

func TestParseRepository(t *testing.T) {
	for _, bad := range []string{"vlang", "vlang/v/x", "/v", "vl ang/v", "../v", "vlang/.."} {
		if _, err := parseRepository(bad); err == nil {
			t.Errorf("parseRepository(%q) accepted", bad)
		}
	}
	repo, err := parseRepository("vlang/v.js")
	if err != nil || repo.String() != "vlang/v.js" {
		t.Errorf("parseRepository = %v, %v", repo, err)
	}
}

func TestParseGithubDestination(t *testing.T) {
	cases := map[string]GithubDestination{
		"https://github.com/vlang/v":              {Repo: Repository{"vlang", "v"}},
		"https://github.com/vlang/v/pulls":        {Repo: Repository{"vlang", "v"}, Kind: KindPRs},
		"https://github.com/vlang/v/issues/42":    {Repo: Repository{"vlang", "v"}, Number: 42, NeedsLookup: true},
		"https://www.github.com/vlang/v/pull/7":   {Repo: Repository{"vlang", "v"}, Kind: KindPRs, Number: 7},
		"https://github.com/vlang/v/pull/7/files": {Repo: Repository{"vlang", "v"}, Kind: KindPRs, Number: 7, Diff: true},
		"ghui://github.com/vlang/ui/pull/3?x=1":   {Repo: Repository{"vlang", "ui"}, Kind: KindPRs, Number: 3},
	}
	for target, want := range cases {
		got, err := parseGithubDestination(target)
		if err != nil || got != want {
			t.Errorf("parseGithubDestination(%q) = %+v, %v; want %+v", target, got, err, want)
		}
	}
	for _, target := range []string{
		"https://example.com/vlang/v", "https://github.com/vlang/v/issues/42#issuecomment-1",
		"https://github.com/vlang/v/issues?q=is:open", "https://github.com/vlang/v/actions",
		"https://github.com/vlang/v/issues/42/files", "https://github.com/vlang/v/pull/0",
		"https://github.com/vlang/v/pull/99999999999", "https://user@github.com/vlang/v",
	} {
		if _, err := parseGithubDestination(target); err == nil {
			t.Errorf("parseGithubDestination(%q) accepted", target)
		}
	}
}

func TestLocalDiscussionReference(t *testing.T) {
	repo := Repository{"vlang", "v"}
	ref, ok := localDiscussionReference("https://github.com/VLang/V/pull/12", repo)
	if !ok || ref.Number != 12 || ref.Kind != KindPRs || ref.NeedsLookup {
		t.Errorf("pull reference = %+v, %v", ref, ok)
	}
	ref, ok = localDiscussionReference("https://github.com/vlang/v/issues/5", repo)
	if !ok || !ref.NeedsLookup {
		t.Errorf("issue reference = %+v, %v", ref, ok)
	}
	for _, target := range []string{"https://github.com/other/v/issues/5", "https://github.com/vlang/v/issues/5#x", "https://github.com/vlang/v/issues/abc"} {
		if _, ok := localDiscussionReference(target, repo); ok {
			t.Errorf("%q treated as local", target)
		}
	}
}

func TestDiscussionMarkdownLinksReferences(t *testing.T) {
	repo := Repository{"vlang", "v"}
	got := discussionMarkdown("Fixes #12 and vlang/ui#3, not `#4` or [#5](https://x.y) or a&#6;\n```\n#7\n```\n<!-- hidden -->", repo)
	for _, want := range []string{"[#12](https://github.com/vlang/v/issues/12)", "[vlang/ui#3](https://github.com/vlang/ui/issues/3)", "`#4`", "[#5](https://x.y)", "\n#7\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	if strings.Contains(got, "hidden") || strings.Contains(got, "issues/4") || strings.Contains(got, "issues/7") || strings.Contains(got, "issues/6") {
		t.Errorf("unexpected rewrite in %q", got)
	}
	code := "```html\n<!-- kept --> <img src=\"x.png\">\n```\n<!-- gone -->"
	if got := discussionMarkdown(code, repo); got != "```html\n<!-- kept --> <img src=\"x.png\">\n```\n" {
		t.Errorf("code = %q", got)
	}
	img := discussionMarkdown(`<img width="20" alt="logo" src="https://e.x/a.png">`, repo)
	if img != "![logo](https://e.x/a.png)" {
		t.Errorf("image = %q", img)
	}
}

func TestParsePRNumber(t *testing.T) {
	if n, err := parsePRNumber(" #42 "); n != 42 || err != nil {
		t.Errorf("parsePRNumber = %d, %v", n, err)
	}
	for _, bad := range []string{"", "0", "-1", "4x", "#"} {
		if _, err := parsePRNumber(bad); err == nil {
			t.Errorf("parsePRNumber(%q) accepted", bad)
		}
	}
}

func TestProxyRetryOnlyForRefusedLoopback(t *testing.T) {
	env := map[string]string{"HTTPS_PROXY": "http://127.0.0.1:7890", "HTTP_PROXY": "x", "PATH": "/bin"}
	refused := "Post \"https://api.github.com/graphql\": proxyconnect tcp: dial tcp 127.0.0.1:7890: connect: connection refused"
	direct, ok := ghProxyRetryEnvironment(env, refused)
	if !ok || direct["HTTPS_PROXY"] != "" || direct["HTTP_PROXY"] != "" || direct["PATH"] != "/bin" {
		t.Errorf("retry env = %v, %v", direct, ok)
	}
	if _, ok := ghProxyRetryEnvironment(env, "HTTP 401: Bad credentials"); ok {
		t.Error("retried an API error")
	}
	if _, ok := ghProxyRetryEnvironment(map[string]string{"HTTPS_PROXY": "http://10.0.0.1:7890"}, strings.Replace(refused, "127.0.0.1", "10.0.0.1", 1)); ok {
		t.Error("retried a remote proxy")
	}
	if _, ok := ghProxyRetryEnvironment(map[string]string{"HTTPS_PROXY": "http://127.0.0.1:8080"}, refused); ok {
		t.Error("retried another port")
	}
}

func TestSortIssues(t *testing.T) {
	issues := []Issue{
		{Number: 1, CreatedAt: "2024-01-01T00:00:00Z", UpdatedAt: "2024-03-01T00:00:00Z", Comments: 5},
		{Number: 2, CreatedAt: "2024-02-01T00:00:00Z", UpdatedAt: "2024-02-02T00:00:00Z", Comments: 1},
		{Number: 3, CreatedAt: "2024-03-01T00:00:00Z", Comments: 5},
	}
	order := func(sort string) []int {
		var n []int
		for _, i := range sortIssues(issues, sort) {
			n = append(n, i.Number)
		}
		return n
	}
	for sort, want := range map[string][]int{
		"Newest": {3, 2, 1}, "Oldest": {1, 2, 3}, "Most commented": {3, 1, 2},
		"Least commented": {2, 3, 1}, "Recently updated": {3, 1, 2}, "Least recently updated": {2, 1, 3},
	} {
		if got := order(sort); !equalInts(got, want) {
			t.Errorf("%s = %v, want %v", sort, got, want)
		}
	}
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

const pagePRs = `{"data":{"repository":{"open":{"totalCount":2},"closed":{"totalCount":9},"issues":{"pageInfo":{"hasNextPage":true,"endCursor":"c1"},"nodes":[
{"__typename":"PullRequest","number":7,"title":"Add arm64","url":"https://github.com/vlang/v/pull/7","state":"OPEN","isDraft":false,"mergeable":"CONFLICTING","createdAt":"2024-05-01T00:00:00Z","updatedAt":"2024-05-02T00:00:00Z","totalCommentsCount":4,"baseRefName":"master","headRefName":"arm","additions":10,"deletions":2,"changedFiles":3,"mergedAt":null,"mergedBy":null,"author":{"login":"ada"},"labels":{"nodes":[{"name":"bug","color":"d73a4a"}]},"assignees":{"nodes":[{"login":"bob"}]},"milestone":{"title":"0.5"},"reactionGroups":[{"content":"THUMBS_UP","viewerHasReacted":true,"reactors":{"totalCount":3,"nodes":[{"login":"chatgpt-codex-connector"},{"login":"Ada"},{"login":"ada"}]}}],"comments":{"totalCount":1}},
{"__typename":"PullRequest","number":6,"title":"Fix docs","state":"OPEN","isDraft":true,"createdAt":"2024-04-01T00:00:00Z","author":null,"labels":{"nodes":[]},"assignees":{"nodes":[]},"milestone":null,"reactionGroups":[],"comments":{"totalCount":0},"totalCommentsCount":0}
]}}}}`

func TestDecodePage(t *testing.T) {
	page, err := decodePage(pagePRs)
	if err != nil {
		t.Fatal(err)
	}
	if page.OpenCount != 2 || page.ClosedCount != 9 || !page.HasNext || page.Cursor != "c1" || len(page.Issues) != 2 {
		t.Fatalf("page = %+v", page)
	}
	pr := page.Issues[0]
	if pr.Kind != KindPRs || pr.Comments != 4 || pr.Author != "ada" || pr.Milestone != "0.5" || !pr.hasMergeConflicts() ||
		len(pr.Labels) != 1 || pr.Labels[0].Color != "d73a4a" || pr.Assignees[0] != "bob" {
		t.Errorf("pr = %+v", pr)
	}
	if len(pr.Reactions) != 1 || len(pr.Reactions[0].Users) != 2 || !pr.codexReviewPassed() {
		t.Errorf("reactions = %+v", pr.Reactions)
	}
	if page.Issues[1].status() != "Draft" || authorName(page.Issues[1].Author) != "ghost" {
		t.Errorf("draft = %+v", page.Issues[1])
	}
	if _, err := decodePage(`{"errors":[{"message":"Bad"}]}`); err == nil || err.Error() != "Bad" {
		t.Errorf("errors = %v", err)
	}
	if _, err := decodePage(`{"data":{"repository":null}}`); err == nil {
		t.Error("missing repository accepted")
	}
}

const prComments = `{"data":{"repository":{"issue":{"__typename":"PullRequest","number":7,"totalCommentsCount":3,
"comments":{"totalCount":1,"pageInfo":{"hasNextPage":false,"endCursor":"cc"},"nodes":[{"id":"IC_1","body":"Looks good","createdAt":"2024-05-03T00:00:00Z","author":{"login":"bob","avatarUrl":"https://avatars.example/bob","__typename":"Bot"},"reactionGroups":[]}]},
"reviews":{"pageInfo":{"hasNextPage":true,"endCursor":"rc"},"nodes":[
{"id":"R_1","body":"Please fix","submittedAt":"2024-05-02T00:00:00Z","state":"CHANGES_REQUESTED","author":{"login":"eve"},"reactionGroups":[],
 "comments":{"pageInfo":{"hasNextPage":false,"endCursor":null},"nodes":[{"id":"RC_1","body":"here","createdAt":"2024-05-02T00:00:00Z","path":"a.v","line":null,"originalLine":4,"url":"https://github.com/vlang/v/pull/7#r1","author":{"login":"eve"},"reactionGroups":[]}]}},
{"id":"R_2","body":"","submittedAt":"2024-05-04T00:00:00Z","state":"COMMENTED","author":{"login":"eve"},"reactionGroups":[],"comments":{"pageInfo":{"hasNextPage":false},"nodes":[]}}
]}}}}}`

func TestDecodePRDiscussion(t *testing.T) {
	detail, err := decodeDetail(prComments, PartComments)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, c := range detail.Comments {
		ids = append(ids, c.ID)
	}
	if strings.Join(ids, ",") != "R_1,RC_1,IC_1" {
		t.Errorf("order = %v", ids)
	}
	if !detail.HasNext || detail.SourceCount != 3 || detail.Issue.Comments != 3 {
		t.Errorf("detail = %+v", detail)
	}
	cursor := parsePRCursor(detail.Cursor)
	if !cursor.CommentsDone || cursor.ReviewsDone || cursor.Reviews != "rc" {
		t.Errorf("cursor = %+v", cursor)
	}
	args := strings.Join(detailArgs(DetailRequest{Kind: KindPRs, Repo: Repository{"vlang", "v"}, Number: 7, Cursor: detail.Cursor}, PartComments), " ")
	if !strings.Contains(args, "loadComments=false") || !strings.Contains(args, "reviewCursor=rc") {
		t.Errorf("next page args = %s", args)
	}
	if bob, eve := detail.Comments[2], detail.Comments[0]; !bob.AuthorBot || bob.AuthorAvatar != "https://avatars.example/bob" || eve.AuthorBot {
		t.Errorf("authors = %+v, %+v", bob, eve)
	}
	inline := detail.Comments[1]
	if inline.Line != 4 || !strings.HasPrefix(inline.displayBody(), "Comment on [a.v:4](https://github.com/vlang/v/pull/7#r1)") {
		t.Errorf("inline = %q", inline.displayBody())
	}
	if detail.Comments[0].action(mustTime("2024-05-02T00:05:00Z")) != "requested changes 5m ago" {
		t.Errorf("action = %q", detail.Comments[0].action(mustTime("2024-05-02T00:05:00Z")))
	}
}

func TestRemoveCommitCoauthors(t *testing.T) {
	got := removeCommitCoauthors("Fix things\n\n* one\n\nCo-authored-by: A <a@x>\nco-authored-by: B <b@x>\n")
	if got != "Fix things\n\n* one" {
		t.Errorf("message = %q", got)
	}
	if removeCommitCoauthors("Keep\n") != "Keep\n" {
		t.Error("changed a message without co-authors")
	}
}

func TestSquashMergeMessageChecksHead(t *testing.T) {
	source := `{"data":{"repository":{"pullRequest":{"headRefOid":"abc","mergeable":"MERGEABLE","viewerMergeBodyText":"Body\n\nCo-authored-by: X <x@y>"}}}}`
	if msg, err := decodeSquashMergeMessage(source, "abc"); err != nil || msg != "Body" {
		t.Errorf("message = %q, %v", msg, err)
	}
	if _, err := decodeSquashMergeMessage(source, "def"); err == nil {
		t.Error("accepted a moved head")
	}
}

func TestChatgptURLs(t *testing.T) {
	u := chatgptReviewURL("https://github.com/vlang/v/pull/7")
	if u != "https://chatgpt.com/?prompt=Review%20PR%20https%3A%2F%2Fgithub.com%2Fvlang%2Fv%2Fpull%2F7.%20Ignore%20CI%2C%20Leave%20comment." {
		t.Errorf("url = %s", u)
	}
	if c, ok := chatgptConversationURL("https://chatgpt.com/c/abc-123?model=x"); !ok || c != "https://chatgpt.com/c/abc-123" {
		t.Errorf("conversation = %q, %v", c, ok)
	}
	if _, ok := chatgptConversationURL("https://chatgpt.com/c/local-chatgpt-1"); ok {
		t.Error("accepted a local conversation")
	}
}

func TestStopCI(t *testing.T) {
	if ids := parseRunIDs("12\n\nx\n-3\n45\n"); len(ids) != 2 || ids[0] != 12 || ids[1] != 45 {
		t.Errorf("ids = %v", ids)
	}
	if s := stopCISummary(StopCIResult{Cancelled: 2, Already: 1}); s != "Stopped 2 CI run(s) · 1 already stopping" {
		t.Errorf("summary = %q", s)
	}
	if s := stopCISummary(StopCIResult{}); s != "No running CI jobs to stop" {
		t.Errorf("summary = %q", s)
	}
	if _, err := listActiveRunsArgs(Repository{"vlang", "v"}, "completed", 1); err == nil {
		t.Error("accepted an inactive status")
	}
}

func TestFormatting(t *testing.T) {
	if formatCount(1234567) != "1,234,567" || formatCount(12) != "12" {
		t.Error("formatCount")
	}
	now := mustTime("2024-05-10T00:00:00Z")
	for source, want := range map[string]string{"2024-05-09T23:59:30Z": "just now", "2024-05-09T22:00:00Z": "2h ago", "2024-05-01T00:00:00Z": "9d ago", "x": "at an unknown time"} {
		if got := relativeTime(source, now); got != want {
			t.Errorf("relativeTime(%s) = %q, want %q", source, got, want)
		}
	}
}

func TestStaleListResultsAreIgnored(t *testing.T) {
	a, _ := testApp(t, KindIssues)
	old := a.beginFetch(false)
	current := a.beginFetch(false)
	a.applyResult(FetchResult{Request: old, Page: IssuePage{Issues: []Issue{{Number: 1, State: "OPEN"}}}, Done: true})
	if len(a.issues) != 0 {
		t.Fatal("applied a superseded result")
	}
	a.applyResult(FetchResult{Request: current, Page: IssuePage{Issues: []Issue{{Number: 2, State: "OPEN"}}, OpenCount: 1}, Done: true})
	if len(a.issues) != 1 || a.issues[0].Number != 2 || a.loading || a.openCount != 1 {
		t.Errorf("issues = %+v loading %v", a.issues, a.loading)
	}
}

func TestFiltersAndSelection(t *testing.T) {
	a, _ := testApp(t, KindIssues)
	a.issues = []Issue{
		{Number: 1, Title: "Parser crash", Author: "ada", Labels: []Label{{Name: "bug"}}, Milestone: "0.5"},
		{Number: 2, Title: "Docs", Author: "bob", Assignees: []string{"ada"}},
	}
	a.search = "#2"
	if v := a.visibleIssues(); len(v) != 1 || v[0].Number != 2 {
		t.Errorf("number search = %+v", v)
	}
	a.search = "ADA"
	if v := a.visibleIssues(); len(v) != 1 || v[0].Number != 1 {
		t.Errorf("author search = %+v", v)
	}
	a.search, a.assignee = "", "ada"
	if v := a.visibleIssues(); len(v) != 1 || v[0].Number != 2 {
		t.Errorf("assignee filter = %+v", v)
	}
	if opts := a.filterOptions(allLabels); strings.Join(opts, ",") != "Labels,bug" {
		t.Errorf("label options = %v", opts)
	}
	a.toggleAll()
	if !a.selected[2] || a.selected[1] {
		t.Errorf("selection = %v", a.selected)
	}
	a.clearFilters()
	if a.filtered() {
		t.Error("filters remain")
	}
}

func TestClosingAnIssueMovesItAndBlocksStaleReads(t *testing.T) {
	f := &fakeGH{responses: map[string]string{
		"repos/vlang/v/issues/5": `{"number":5,"state":"closed","state_reason":"completed","updated_at":"2024-06-01T00:00:00Z"}`,
	}}
	f.install(t)
	a, q := testApp(t, KindIssues)
	a.issues = []Issue{{Kind: KindIssues, Number: 5, State: "OPEN", Title: "Bug"}, {Kind: KindIssues, Number: 6, State: "OPEN", Title: "Other"}}
	a.openCount, a.closedCount, a.loadedState = 2, 0, "OPEN"
	a.activeIssue = 5
	a.detail = IssueDetail{Issue: a.issues[0]}
	a.detailLoaded = true
	staleRead := a.beginFetch(false)
	a.startClose()
	runPosted(a, q)
	if len(a.issues) != 1 || a.issues[0].Number != 6 || a.openCount != 1 || a.closedCount != 1 {
		t.Errorf("list = %+v counts %d/%d", a.issues, a.openCount, a.closedCount)
	}
	if a.detail.Issue.State != "CLOSED" || a.detail.Issue.StateReason != "COMPLETED" {
		t.Errorf("detail = %+v", a.detail.Issue)
	}
	a.applyResult(FetchResult{Request: staleRead, Page: IssuePage{Issues: []Issue{{Number: 5, State: "OPEN"}}}, Done: true})
	if len(a.issues) != 1 || a.issues[0].Number != 6 {
		t.Error("a read from before the closure restored the issue")
	}
}

func TestPostedCommentStaysUntilAReadIncludesIt(t *testing.T) {
	a, _ := testApp(t, KindIssues)
	a.issues = []Issue{{Kind: KindIssues, Number: 3, State: "OPEN", Comments: 1}}
	a.activeIssue = 3
	a.detail = IssueDetail{Issue: a.issues[0], Comments: []Comment{{ID: "a"}}}
	a.drafts()[3] = "hello"
	r := a.beginDetailFetch(false)
	a.applyComment(KindIssues, 3, "hello", Comment{ID: "new", Body: "hello"})
	if a.drafts()[3] != "" || len(a.detail.Comments) != 2 || a.issues[0].Comments != 2 {
		t.Fatalf("after posting: %+v drafts %v", a.detail, a.drafts())
	}
	a.applyDetailResult(DetailResult{Request: r, Part: PartComments, Done: true, Detail: IssueDetail{Comments: []Comment{{ID: "a"}}, Issue: Issue{Comments: 1}}})
	if len(a.detail.Comments) != 2 || a.detail.Comments[1].ID != "new" {
		t.Errorf("a read begun before posting dropped the comment: %+v", a.detail.Comments)
	}
}

func TestListView(t *testing.T) {
	a, _ := testApp(t, KindPRs)
	a.loadedState = "OPEN"
	a.openCount, a.closedCount = 2, 9
	page, err := decodePage(pagePRs)
	if err != nil {
		t.Fatal(err)
	}
	a.issues = page.Issues
	tt := ui.NewTester(a.view, 1400, 800)
	for _, text := range []string{"Add arm64", "Fix docs", "Conflicts", "bug", "review passed", "+10", "Open", "2", "Closed", "9", "vlang/", "Count CI runs"} {
		if !tt.HasText(text) {
			t.Errorf("no %q in %q", text, tt.Texts())
		}
	}
	if err := tt.Click("Filter loaded pull requests"); err != nil {
		t.Fatal(err)
	}
	tt.Type("docs")
	if a.searchInput != "docs" {
		t.Fatalf("search input = %q", a.searchInput)
	}
	tt.Frame()
	tt.Advance(searchDelay)
	if tt.HasText("Add arm64") || !tt.HasText("Fix docs") {
		t.Errorf("filter did not apply: %q", tt.Texts())
	}
}

func TestOpenPRDialog(t *testing.T) {
	f := &fakeGH{responses: map[string]string{}}
	f.install(t)
	a, _ := testApp(t, KindIssues)
	a.loadedState = "OPEN"
	tt := ui.NewTester(a.view, 1200, 800)
	a.showOpenPR()
	tt.Frame()
	if !tt.HasText("Open pull request") {
		t.Fatalf("no dialog in %q", tt.Texts())
	}
	tt.Type("abc")
	if err := tt.Click("Open PR"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Enter a valid PR number greater than zero.") {
		t.Errorf("no error in %q", tt.Texts())
	}
	a.openPRText = "#42"
	if err := tt.Click("Open PR"); err != nil {
		t.Fatal(err)
	}
	if a.openPRVisible || a.kind != KindPRs || a.activeIssue != 42 {
		t.Errorf("visible %v kind %v active %d", a.openPRVisible, a.kind, a.activeIssue)
	}
	if !tt.HasText("Pull request #42") {
		t.Errorf("no detail in %q", tt.Texts())
	}
}

func mustTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

const samplePatch = `diff --git a/vlib/os/os.v b/vlib/os/os.v
index 1111111..2222222 100644
--- a/vlib/os/os.v
+++ b/vlib/os/os.v
@@ -1,3 +1,3 @@
 module os
-fn old() {}
+fn new() {}
 // end
diff --git a/go.sum b/go.sum
index 1111111..2222222 100644
--- a/go.sum
+++ b/go.sum
@@ -1 +1 @@
-a v1
+a v2
diff --git a/docs/new.md b/docs/new.md
new file mode 100644
index 0000000..3333333
--- /dev/null
+++ b/docs/new.md
@@ -0,0 +1,2 @@
+# New
+text
`

func TestDiffFilesFoldAndViewed(t *testing.T) {
	a, _ := testApp(t, KindPRs)
	a.activeIssue = 7
	files, err := editor.ParsePatch(samplePatch)
	if err != nil {
		t.Fatal(err)
	}
	a.setDiffFiles(files)
	if len(a.diffFiles) != 3 || a.diffFiles[2].status != "added" || a.diffFiles[0].added != 1 || a.diffFiles[0].gone != 1 {
		t.Fatalf("files = %+v", a.diffFiles)
	}
	if a.folded(a.diffFiles[0]) || !a.folded(a.diffFiles[1]) {
		t.Error("a generated lockfile should start folded, source files open")
	}
	rows, heads := a.diffRows()
	if len(rows) != 6 || heads[2] != 4 {
		t.Errorf("rows = %+v heads %v", rows, heads)
	}
	a.setViewed(a.diffFiles[0], true)
	if !a.folded(a.diffFiles[0]) || a.viewedCount() != 1 {
		t.Error("a viewed file should fold")
	}
	// A file that changes after it was viewed opens again.
	changed, _ := editor.ParsePatch(strings.Replace(samplePatch, "+fn new() {}", "+fn new() {}\n+fn more() {}", 1))
	a.setDiffFiles(changed)
	if a.viewed(a.diffFiles[0]) {
		t.Error("a changed file stayed viewed")
	}
}

func TestDiffView(t *testing.T) {
	a, _ := testApp(t, KindPRs)
	a.activeIssue = 7
	a.detail = IssueDetail{Issue: Issue{Kind: KindPRs, Number: 7, Title: "Add arm64", State: "OPEN"}}
	files, _ := editor.ParsePatch(samplePatch)
	a.setDiffFiles(files)
	a.diffVisible, a.diffLoaded, a.diffFor = true, true, a.activeIssue
	tt := ui.NewTester(a.view, 1400, 800)
	for _, text := range []string{"os.v", "vlib/os", "go.sum", "Generated", "new.md", "0 of 3 viewed", "3 files", "+4", "wants to merge"} {
		if !tt.HasText(text) {
			t.Errorf("no %q in %q", text, tt.Texts())
		}
	}
	if err := tt.Click("Collapse all files"); err != nil {
		t.Fatal(err)
	}
	for _, f := range a.diffFiles {
		if !a.folded(f) {
			t.Errorf("%s still open", f.name)
		}
	}
	tt.Key(0, ui.KeyEscape)
	if a.diffVisible {
		t.Error("Escape did not return to the discussion")
	}
}

func TestSidebarSwitchesKind(t *testing.T) {
	f := &fakeGH{responses: map[string]string{}}
	f.install(t)
	a, _ := testApp(t, KindIssues)
	a.loadedState = "OPEN"
	tt := ui.NewTester(a.view, 1200, 800)
	if err := tt.Click("Pull requests"); err != nil {
		t.Fatal(err)
	}
	if a.kind != KindPRs || !a.loading {
		t.Errorf("kind %v loading %v", a.kind, a.loading)
	}
	a.activeIssue = 3
	tt.Frame()
	if err := tt.Click("Pull requests"); err != nil {
		t.Fatal(err)
	}
	if a.activeIssue != 0 {
		t.Error("choosing the current kind did not return to its list")
	}
}

func TestSidebarKeysAndTree(t *testing.T) {
	f := &fakeGH{responses: map[string]string{}}
	f.install(t)
	a, _ := testApp(t, KindIssues)
	a.loadedState = "OPEN"
	tt := ui.NewTester(a.view, 1200, 800)
	if err := tt.Click("Issues"); err != nil {
		t.Fatal(err)
	}
	if !tt.Focused("Issues") {
		t.Fatal("a click did not focus the sidebar")
	}
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if a.kind != KindPRs || a.inboxShown {
		t.Fatalf("Up chose kind %v, inbox %v", a.kind, a.inboxShown)
	}
	tt.Key(0, ui.KeyHome)
	tt.Frame()
	if !a.inboxShown {
		t.Fatal("Home did not show the inbox")
	}
	tt.Key(0, ui.KeyEnd)
	tt.Frame()
	if a.inboxShown || a.kind != KindIssues {
		t.Fatalf("End chose kind %v, inbox %v", a.kind, a.inboxShown)
	}
	if _, ok := tt.AccessByRole(ui.RoleTree, ""); !ok {
		t.Fatal("the sidebar is not a tree")
	}
	issues, ok := tt.AccessByRole(ui.RoleTreeItem, "Issues")
	if !ok || !issues.Selected || issues.Level != 1 {
		t.Errorf("Issues: %+v", issues)
	}
	if fav, ok := tt.AccessByRole(ui.RoleTreeItem, "Favorites"); !ok || fav.Level != 1 {
		t.Errorf("Favorites: %+v", fav)
	}
}

func TestStateSwitchKeepsListAndCounts(t *testing.T) {
	f := &fakeGH{responses: map[string]string{}}
	f.install(t)
	a, _ := testApp(t, KindPRs)
	page, err := decodePage(pagePRs)
	if err != nil {
		t.Fatal(err)
	}
	a.issues, a.loadedState, a.openCount, a.closedCount = page.Issues, "OPEN", 2, 9
	a.selectState("CLOSED")
	if a.openCount != 2 || a.closedCount != 9 {
		t.Errorf("counts lost on switching: %d %d", a.openCount, a.closedCount)
	}
	a.selectState("OPEN")
	if len(a.issues) != len(page.Issues) {
		t.Errorf("open list not restored: %d issues", len(a.issues))
	}
}

func TestFilesTab(t *testing.T) {
	f := &fakeGH{responses: map[string]string{}}
	f.install(t)
	a, _ := testApp(t, KindPRs)
	a.activeIssue = 7
	a.detail = IssueDetail{Issue: Issue{Kind: KindPRs, Number: 7, Title: "Add arm64", State: "OPEN", ChangedFiles: 3}}
	a.detailLoaded = true
	tt := ui.NewTester(a.view, 1400, 800)
	if err := tt.Click("Files changed"); err != nil {
		t.Fatal(err)
	}
	if !a.diffVisible || a.diffFor != 7 {
		t.Fatalf("files tab did not show the diff")
	}
	tt.Frame()
	if err := tt.Click("Conversation"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.diffVisible || a.activeIssue != 7 {
		t.Error("conversation tab did not return to the discussion")
	}
}

func TestFilesTabByArrowKeys(t *testing.T) {
	f := &fakeGH{responses: map[string]string{}}
	f.install(t)
	a, _ := testApp(t, KindPRs)
	a.activeIssue = 7
	a.detail = IssueDetail{Issue: Issue{Kind: KindPRs, Number: 7, Title: "Add arm64", State: "OPEN", ChangedFiles: 3}}
	a.detailLoaded = true
	tt := ui.NewTester(a.view, 1400, 800)
	if err := tt.Click("Conversation"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if !a.diffVisible {
		t.Fatal("the right arrow did not show the files")
	}
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	if a.diffVisible {
		t.Error("the left arrow did not return to the discussion")
	}
}

func TestPullRequestChecksAndReview(t *testing.T) {
	var n gqlIssue
	err := json.Unmarshal([]byte(`{"__typename":"PullRequest","number":5,"title":"x","authorAssociation":"MEMBER","reviewDecision":"APPROVED",
		"closingIssuesReferences":{"totalCount":2},
		"commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"FAILURE","contexts":{"nodes":[
			{"__typename":"CheckRun","name":"build","status":"COMPLETED","conclusion":"FAILURE","detailsUrl":"u","checkSuite":{"workflowRun":{"workflow":{"name":"CI"}}}},
			{"__typename":"CheckRun","name":"lint","status":"IN_PROGRESS"},
			{"__typename":"StatusContext","context":"deploy","state":"SUCCESS","targetUrl":"t"}]}}}}]}}`), &n)
	if err != nil {
		t.Fatal(err)
	}
	i, err := n.issue()
	if err != nil {
		t.Fatal(err)
	}
	if i.AuthorAssociation != "MEMBER" || i.ReviewDecision != "APPROVED" || i.LinkedIssues != 2 || i.CIState != "FAILURE" || len(i.Checks) != 3 {
		t.Fatalf("issue = %+v", i)
	}
	if i.Checks[0] != (Check{Name: "build", Workflow: "CI", State: "FAILURE", URL: "u"}) || i.Checks[1].State != "PENDING" || i.Checks[2].State != "SUCCESS" {
		t.Errorf("checks = %+v", i.Checks)
	}
	if got := checksSummary(i.Checks); got != "1 failing, 1 running, 1 successful" {
		t.Errorf("summary = %q", got)
	}
}

func TestCommandPalette(t *testing.T) {
	f := &fakeGH{responses: map[string]string{}}
	f.install(t)
	a, _ := testApp(t, KindPRs)
	page, _ := decodePage(pagePRs)
	a.issues, a.loadedState = page.Issues, "OPEN"
	tt := ui.NewTester(a.view, 1400, 800)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	if !a.pal.Open || !tt.HasText("Keyboard shortcuts") || !tt.HasText("⌘/") {
		t.Fatalf("⌘K did not open the palette with its commands and keys: %q", tt.Texts())
	}
	tt.Type("fix doc")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.pal.Open || a.activeIssue != 6 {
		t.Fatalf("choosing an item: open %v, issue %d", a.pal.Open, a.activeIssue)
	}
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.pal.Open || a.activeIssue != 6 {
		t.Errorf("Escape should close the palette and stay: open %v, issue %d", a.pal.Open, a.activeIssue)
	}
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	if err := tt.Click("Settings…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.pal.Open || !a.ws.settings.open || a.ws.settings.section != settingsGeneral {
		t.Fatalf("clicking a command: open %v, settings %v", a.pal.Open, a.ws.settings.open)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	for _, k := range []ui.Key{ui.KeyDown, ui.KeyDown, ui.KeyUp, ui.KeyEnter} {
		tt.Key(0, k)
		tt.Frame()
	}
	if a.pal.Open || !a.ws.settings.open || a.ws.settings.section != settingsShortcuts {
		t.Errorf("the arrows should choose the second command, Keyboard shortcuts: open %v, settings %v", a.pal.Open, a.ws.settings.open)
	}
}

func TestPaletteOffersATypedRepository(t *testing.T) {
	(&fakeGH{responses: map[string]string{"graphql": `{"data":{}}`}}).install(t)
	a, _ := testApp(t, KindPRs)
	tt := ui.NewTester(a.view, 1400, 800)
	tt.Frame()
	a.openRepositoryPicker()
	tt.Frame()
	tt.Type("someone/elsewhere")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.repo != (Repository{"someone", "elsewhere"}) || a.pal.Open {
		t.Errorf("Enter should open the typed repository: repo %v, open %v", a.repo, a.pal.Open)
	}
}

func TestFilesAPIPatch(t *testing.T) {
	text := filePatch(pullFile{Filename: "a/new.go", Status: "added", Patch: "@@ -0,0 +1,2 @@\n+x\n+y"}) +
		filePatch(pullFile{Filename: "b.go", PreviousFilename: "old.go", Status: "renamed"}) +
		filePatch(pullFile{Filename: "img.png", Status: "modified"})
	files, err := editor.ParsePatch(text)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 3 {
		t.Fatalf("files = %+v", files)
	}
	added := newDiffFile(files[0])
	if added.status != "added" || added.added != 2 || added.name != "a/new.go" {
		t.Errorf("added = %+v", added)
	}
	if r := newDiffFile(files[1]); r.status != "renamed" || r.patch.OldName != "old.go" {
		t.Errorf("renamed = %+v", r.patch)
	}
	if !newDiffFile(files[2]).binary() {
		t.Error("a file without a patch should show as binary")
	}
}

func TestCopyLinks(t *testing.T) {
	f := &fakeGH{responses: map[string]string{}}
	f.install(t)
	a, _ := testApp(t, KindPRs)
	a.activeIssue = 7
	a.detail = IssueDetail{Issue: Issue{Kind: KindPRs, Number: 7, Title: "Add arm64", State: "OPEN", URL: "https://github.com/vlang/v/pull/7",
		Body: "See [the docs](https://example.com/docs) please."},
		Comments: []Comment{{ID: "c1", Body: "line one\nline two", Author: "ada", URL: "https://github.com/vlang/v/pull/7#issuecomment-1"}}}
	a.detailLoaded, a.detailCommentsLoaded = true, true
	tt := ui.NewTester(a.view, 1400, 900)
	tt.Frame()
	if err := tt.RightClick("the docs"); err != nil {
		t.Fatal(err)
	}
	if got := tt.Menu(); !slices.Contains(got, "Copy Link") {
		t.Fatalf("link menu = %q", got)
	}
	if err := tt.ChooseMenuItem("Copy Link"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := tt.Clipboard(); got != "https://example.com/docs" {
		t.Errorf("clipboard = %q", got)
	}
	a.quoteReply(a.detail.Comments[0].Body)
	if got := a.drafts()[7]; got != "> line one\n> line two\n\n" {
		t.Errorf("quote = %q", got)
	}
	tt.Frame()
	if err := tt.RightClick("ada"); err != nil {
		t.Fatal(err)
	}
	if got := tt.Menu(); !slices.Contains(got, "Copy Link") || !slices.Contains(got, "Quote Reply") {
		t.Errorf("comment menu = %q", got)
	}
}

func TestSwitchRepository(t *testing.T) {
	f := &fakeGH{responses: map[string]string{"user/repos": "\"egoist/mygo\"\n\"cli/cli\"\n", "graphql": `{"data":{}}`}}
	f.install(t)
	a, q := testApp(t, KindPRs)
	a.ws.recentRepos = []Repository{{"vlang", "ui"}, {"vlang", "v"}}
	tt := ui.NewTester(a.view, 1400, 800)
	tt.Frame()
	if err := tt.Click("Switch repository"); err != nil {
		t.Fatal(err)
	}
	a.ws.bg.Wait()
	for _, fn := range q.take() {
		fn()
	}
	tt.Frame()
	for _, want := range []string{"Recent", "vlang/ui", "Your repository", "egoist/mygo", "cli/cli", "Recent · open now"} {
		if !tt.HasText(want) {
			t.Errorf("no %q in %q", want, tt.Texts())
		}
	}
	tt.Type("mygo")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.repo != (Repository{"egoist", "mygo"}) || a.pal.Open || a.kind != KindPRs {
		t.Fatalf("repo %v open %v kind %v", a.repo, a.pal.Open, a.kind)
	}
	if a.ws.recentRepos[0] != a.repo || len(a.ws.recentRepos) < 3 {
		t.Errorf("recent = %v", a.ws.recentRepos)
	}
	a.openRepositoryPicker()
	tt.Frame()
	tt.Type("https://github.com/cli/cli/pull/3")
	tt.Frame()
	if !tt.HasText("Open cli/cli") {
		t.Errorf("a typed URL should offer its repository: %q", tt.Texts())
	}
}

func testWorkspace(t *testing.T) (*Workspace, *queue) {
	w := newWorkspace()
	q := &queue{}
	w.postFn = q.post
	t.Cleanup(func() {
		for _, a := range w.tabs {
			a.bg.Wait()
		}
		w.bg.Wait()
	})
	return w, q
}

// savedState waits for w's saves, then reads what a launch would restore.
func savedState(t *testing.T, w *Workspace) workspaceState {
	t.Helper()
	w.bg.Wait()
	state, err := loadWorkspaceState()
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func TestWorkspaceTabs(t *testing.T) {
	f := &fakeGH{responses: map[string]string{"user/repos": "\"egoist/mygo\"\n", "graphql": `{"data":{}}`}}
	f.install(t)
	w, q := testWorkspace(t)
	v := w.show(Repository{"vlang", "v"}, KindPRs)
	v.searchInput = "kept"
	tt := ui.NewTester(w.view, 1400, 800)
	tt.Frame()
	if tt.HasText("Close tab") {
		t.Errorf("one tab should not offer to close: %q", tt.Texts())
	}

	if err := tt.Click("New tab (⌘T)"); err != nil {
		t.Fatal(err)
	}
	if !v.pal.Open || !v.pal.newTab {
		t.Fatalf("new tab should open the repository picker: open %v newTab %v", v.pal.Open, v.pal.newTab)
	}
	v.pal.Open = false
	v.switchRepository(Repository{"egoist", "mygo"})
	if len(w.tabs) != 2 || w.current().repo != (Repository{"egoist", "mygo"}) || v.repo != (Repository{"vlang", "v"}) {
		t.Fatalf("tabs %v active %d", w.tabs, w.active)
	}
	mygo := w.current()
	tt.Frame()
	if !tt.HasText("vlang/") || !tt.HasText("mygo") {
		t.Errorf("both tabs should show: %q", tt.Texts())
	}

	if err := tt.Click("vlang/v"); err != nil {
		t.Fatal(err)
	}
	if w.current() != v || v.searchInput != "kept" {
		t.Errorf("the first tab should show again with its state: active %d search %q", w.active, v.searchInput)
	}

	v.switchRepository(Repository{"egoist", "mygo"})
	if len(w.tabs) != 2 || w.current() != mygo || v.repo != (Repository{"vlang", "v"}) {
		t.Errorf("switching to an open repository should show its tab: %d tabs, v is %v", len(w.tabs), v.repo)
	}

	w.openURL("https://github.com/cli/cli/pull/3")
	if len(w.tabs) != 3 || w.current().repo != (Repository{"cli", "cli"}) || w.current().activeIssue != 3 {
		t.Errorf("a URL should open in its repository's tab: %d tabs, active %v", len(w.tabs), w.current().repo)
	}
	w.step(1)
	if w.current() != v {
		t.Errorf("next tab should wrap to the first, got %v", w.current().repo)
	}

	for _, fn := range q.take() {
		fn()
	}
	if state := savedState(t, w); len(state.tabs) != 3 || state.tabs[state.active].repo != v.repo {
		t.Errorf("saved tabs %v active %d", state.tabs, state.active)
	}

	if err := tt.Click("Add to favorites"); err != nil {
		t.Fatal(err)
	}
	if !w.isFavorite(v.repo) {
		t.Fatalf("favorites = %v", w.favorites)
	}
	w.activate(1)
	tt.Frame()
	if err := tt.Click("Open vlang/v"); err != nil {
		t.Fatal(err)
	}
	if w.current() != v || len(w.tabs) != 3 {
		t.Errorf("a favorite should show its open tab: %v of %d", w.current().repo, len(w.tabs))
	}
	w.toggleFavorite(Repository{"rust-lang", "rust"})
	tt.Frame()
	if err := tt.Click("Open rust-lang/rust"); err != nil {
		t.Fatal(err)
	}
	if w.current().repo != (Repository{"rust-lang", "rust"}) || len(w.tabs) != 4 {
		t.Errorf("a favorite without a tab should open one: %v of %d", w.current().repo, len(w.tabs))
	}
	if got := savedState(t, w).favorites; len(got) != 2 || got[0] != v.repo {
		t.Errorf("saved favorites = %v", got)
	}
	w.activate(w.find(v.repo))

	w.close(w.active)
	if len(w.tabs) != 3 || w.current().repo == v.repo {
		t.Errorf("close left %d tabs, showing %v", len(w.tabs), w.current().repo)
	}
	w.closeOthers(w.active)
	if len(w.tabs) != 1 || w.active != 0 {
		t.Errorf("close others left %d tabs", len(w.tabs))
	}
	tt.Frame()
}

func TestTabStripIsATabList(t *testing.T) {
	f := &fakeGH{responses: map[string]string{"graphql": `{"data":{}}`}}
	f.install(t)
	w, _ := testWorkspace(t)
	v := w.show(Repository{"vlang", "v"}, KindPRs)
	mygo := w.show(Repository{"egoist", "mygo"}, KindPRs)
	cli := w.show(Repository{"cli", "cli"}, KindIssues)
	w.activate(w.find(v.repo))
	tt := ui.NewTester(w.view, 1400, 800)
	tt.Frame()

	if _, ok := tt.AccessByRole(ui.RoleTabList, "Repositories"); !ok {
		t.Error("the tabs should be a tab list")
	}
	selected := func() []string {
		var on []string
		for _, r := range []Repository{v.repo, mygo.repo, cli.repo} {
			info, ok := tt.AccessByRole(ui.RoleTab, r.String())
			if !ok {
				t.Fatalf("%v should be a tab: %v", r, tt.AccessAll())
			}
			if info.Selected {
				on = append(on, r.String())
			}
		}
		return on
	}
	if got := selected(); !slices.Equal(got, []string{"vlang/v"}) {
		t.Errorf("selected tabs %v", got)
	}

	for range 40 {
		if tt.Focused("vlang/v") {
			break
		}
		tt.Key(0, ui.KeyTab)
	}
	if !tt.Focused("vlang/v") {
		t.Fatal("Tab should reach the tab shown")
	}
	tt.Key(0, ui.KeyRight)
	if w.current() != mygo || !tt.Focused("egoist/mygo") {
		t.Errorf("Right should show and focus the next tab: %v", w.current().repo)
	}
	if got := selected(); !slices.Equal(got, []string{"egoist/mygo"}) {
		t.Errorf("selected tabs %v", got)
	}
	tt.Key(0, ui.KeyEnd)
	if w.current() != cli || !tt.Focused("cli/cli") {
		t.Errorf("End should show and focus the last tab: %v", w.current().repo)
	}
	tt.Key(0, ui.KeyHome)
	if w.current() != v || !tt.Focused("vlang/v") {
		t.Errorf("Home should show and focus the first tab: %v", w.current().repo)
	}
	tt.Key(0, ui.KeyLeft)
	if w.current() != cli {
		t.Errorf("Left should wrap to the last tab: %v", w.current().repo)
	}
	if state := savedState(t, w); state.active != w.find(cli.repo) {
		t.Errorf("a tab chosen by keys should be saved as shown: %d", state.active)
	}
	w.step(1)
	tt.Frame()
	if w.current() != v || tt.Focused("vlang/v") {
		t.Error("a tab left by the keys should not take the focus when shown otherwise")
	}

	if err := tt.Click("egoist/mygo"); err != nil {
		t.Fatal(err)
	}
	if w.current() != mygo {
		t.Errorf("a click should show its tab: %v", w.current().repo)
	}
	if err := tt.Click("egoist/mygo"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyDown)
	if w.current() != mygo {
		t.Errorf("a click should leave the arrows to the list, not the tabs: %v", w.current().repo)
	}
	if err := tt.Click("Close tab"); err != nil {
		t.Fatal(err)
	}
	if len(w.tabs) != 2 || w.find(mygo.repo) >= 0 {
		t.Errorf("the close button should close its tab, not choose it: %v", w.tabs)
	}
	if err := tt.RightClick("vlang/v"); err != nil {
		t.Fatal(err)
	}
	if menu := tt.Menu(); !slices.Contains(menu, "Close Other Tabs") {
		t.Errorf("a tab's menu = %q", menu)
	}
	tt.CloseMenu()
}

func TestClosedTabKeepsDraftsAndStartsNoReads(t *testing.T) {
	f := &fakeGH{responses: map[string]string{"graphql": `{"data":{}}`}}
	f.install(t)
	w, _ := testWorkspace(t)
	v := w.show(Repository{"vlang", "v"}, KindPRs)
	other := w.show(Repository{"vlang", "ui"}, KindIssues)
	other.drafts()[7] = "half written"
	w.close(w.find(other.repo))
	if !other.closed {
		t.Fatal("a closed tab should be marked closed")
	}
	generation := other.reads.list.generation
	other.startFetch(false)
	if other.reads.list.generation != generation || other.loading {
		t.Error("a closed tab should not start reads")
	}
	again := w.show(Repository{"vlang", "ui"}, KindIssues)
	if again == other || again.drafts()[7] != "half written" {
		t.Errorf("a reopened repository should get its drafts back: %v", again.drafts())
	}

	w.activate(w.find(v.repo))
	v.selectKind(KindIssues)
	state := savedState(t, w)
	if len(state.tabs) != 2 || state.tabs[state.active] != (savedTab{v.repo, KindIssues}) {
		t.Errorf("saved tabs %v active %d", state.tabs, state.active)
	}
}

func TestWithoutWhitespace(t *testing.T) {
	p := editor.FilePatch{OldName: "a.go", NewName: "a.go", Hunks: []editor.PatchHunk{
		{OldStart: 1, OldLines: 3, NewStart: 1, NewLines: 3, Lines: []string{" keep", "-\tx := 1", "+    x := 1", " end"}},
		{OldStart: 10, OldLines: 2, NewStart: 10, NewLines: 2, Lines: []string{"-a  b", "-c", "+a b", "+d"}},
	}}
	got := withoutWhitespace(p)
	if len(got.Hunks) != 1 || strings.Join(got.Hunks[0].Lines, "|") != "-a  b|-c|+a b|+d" {
		t.Errorf("hunks = %+v", got.Hunks)
	}
	only := editor.FilePatch{OldName: "b.go", NewName: "b.go", Hunks: p.Hunks[:1]}
	f := newShownDiffFile(only, true)
	if !f.spaceOnly || f.binary() || f.added != 0 || f.rawAdded != 1 {
		t.Errorf("file = %+v", f)
	}
}

func TestLineComments(t *testing.T) {
	p := editor.FilePatch{OldName: "a.go", NewName: "a.go", Hunks: []editor.PatchHunk{
		{OldStart: 10, OldLines: 3, NewStart: 20, NewLines: 3, Lines: []string{" a", "-b", "+B", " c"}},
		{OldStart: 40, OldLines: 1, NewStart: 50, NewLines: 2, Lines: []string{" d", "+e"}},
	}}
	pl := linesOf(p)
	if got := pl.fileLine(editor.DiffNew, 1); got != 21 {
		t.Errorf("new line 1 = %d", got)
	}
	if got := pl.fileLine(editor.DiffOld, 1); got != 11 {
		t.Errorf("old line 1 = %d", got)
	}
	if got := pl.viewerLine(editor.DiffNew, 51); got != 4 {
		t.Errorf("viewer line of 51 = %d", got)
	}
	args, err := lineCommentArgs(Repository{"o", "r"}, 7, "abc", "a.go", 11, editor.DiffOld, "-x")
	if err != nil || !slices.Contains(args, "side=LEFT") || !slices.Contains(args, "line=11") || !slices.Contains(args, "body=-x") {
		t.Errorf("args = %v, %v", args, err)
	}
	if !endsOnDeletion("@@ -1 +1 @@\n a\n-b\n") || endsOnDeletion("@@ -1 +1 @@\n-a\n+b") {
		t.Error("endsOnDeletion")
	}
	c, err := decodeLineComment(`{"node_id":"PRRC_1","body":"hi","path":"a.go","line":11,"side":"LEFT","user":{"login":"me"}}`)
	if err != nil || c.Kind != CommentInline || !c.OldSide || c.Line != 11 {
		t.Errorf("comment = %+v, %v", c, err)
	}
	c, err = decodeAddedComment(`{"node_id":"IC_1","body":":(","user":{"login":"me","avatar_url":"https://avatars.githubusercontent.com/u/1?v=4","type":"User"}}`)
	if err != nil || c.AuthorAvatar != "https://avatars.githubusercontent.com/u/1?v=4" || c.AuthorBot {
		t.Errorf("a posted comment should keep its author's picture: %+v, %v", c, err)
	}
}

func TestDecodeInbox(t *testing.T) {
	items, err := decodeInbox(`{"data":{
"reviews":{"nodes":[{"__typename":"PullRequest","number":3,"title":"Fix","url":"https://github.com/o/r/pull/3","isDraft":false,"reviewDecision":"REVIEW_REQUIRED","repository":{"nameWithOwner":"o/r"}}]},
"assigned":{"nodes":[{"__typename":"PullRequest","number":3,"title":"Fix","url":"https://github.com/o/r/pull/3","repository":{"nameWithOwner":"o/r"}},
 {"__typename":"Issue","number":9,"title":"Crash","url":"https://github.com/o/s/issues/9","repository":{"nameWithOwner":"o/s"}}]},
"mentions":{"nodes":[{}]},"authored":{"nodes":[]}}}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].section != inboxReviews || items[0].Issue.Kind != KindPRs || items[0].Issue.ReviewDecision != "REVIEW_REQUIRED" ||
		items[1].section != inboxAssigned || items[1].Issue.Kind != KindIssues || items[1].Repo != (Repository{"o", "s"}) {
		t.Errorf("items = %+v", items)
	}
}

func TestGuideResolve(t *testing.T) {
	patches := []editor.FilePatch{
		{OldName: "a.go", NewName: "a.go", Hunks: []editor.PatchHunk{{OldStart: 1, NewStart: 1, Lines: []string{"-x", "+y"}}, {OldStart: 9, NewStart: 9, Lines: []string{"+z"}}}},
		{OldName: "go.sum", NewName: "go.sum", Hunks: []editor.PatchHunk{{OldStart: 1, NewStart: 1, Lines: []string{"+h"}}}},
		{OldName: "b.go", NewName: "b.go", Hunks: []editor.PatchHunk{{OldStart: 3, NewStart: 3, Lines: []string{"+w"}}}},
	}
	digest, refs := guideDigest(Issue{Number: 4, Title: "T", Body: "Why"}, Repository{"o", "r"}, patches)
	if len(refs) != 3 || refs["h3"] != (hunkRef{"b.go", 0}) || !strings.Contains(digest, "### h2 @@ -9") || !strings.Contains(digest, "left out: go.sum") {
		t.Fatalf("refs = %v\n%s", refs, digest)
	}
	g, err := decodeGuide([]byte("Here it is:\n```json\n" + `{"title":"T","summary":"S","chapters":[
		{"title":"Core","stops":[{"title":"One","summary":"s","importance":"critical","hunks":["h3","h1","h9"]}]},
		{"title":"Empty","stops":[{"title":"None","summary":"s","importance":"normal","hunks":["h9"]}]}]}` + "\n```"))
	if err != nil {
		t.Fatal(err)
	}
	g.resolve(refs, patches)
	if len(g.Chapters) != 1 || len(g.stops()) != 1 || len(g.stops()[0].Refs) != 2 || g.stops()[0].Refs[0] != (hunkRef{"b.go", 0}) {
		t.Errorf("chapters = %+v", g.Chapters)
	}
	if len(g.others) != 2 || g.others[0] != (hunkRef{"a.go", 1}) || g.others[1] != (hunkRef{"go.sum", 0}) {
		t.Errorf("others = %+v", g.others)
	}
}

func TestGuideAgentsAndLinks(t *testing.T) {
	if got := strings.Join(guideAgentIDs(), ","); got != "claude,codex,pi" {
		t.Errorf("agents = %s", got)
	}
	if _, err := findGuideAgent("copilot"); err == nil || !strings.Contains(err.Error(), "claude, codex, pi") {
		t.Errorf("unknown agent: %v", err)
	}
	for _, k := range guideAgentKinds {
		if a := k.make("/bin/" + k.bin); a.Name() != k.name {
			t.Errorf("%s names itself %s", k.id, a.Name())
		}
	}
	repo, n, err := parsePullRequestRef("vlang/v#42")
	if err != nil || repo != (Repository{"vlang", "v"}) || n != 42 {
		t.Errorf("ref = %v %d %v", repo, n, err)
	}
	if _, _, err := parsePullRequestRef("https://github.com/vlang/v/issues/3"); err == nil {
		t.Error("an issue was taken for a pull request")
	}
	d, err := parseGithubDestination("ghui://github.com/vlang/v/pull/42/guide")
	if err != nil || !d.Guide || !d.Diff || d.Number != 42 {
		t.Errorf("guide link = %+v, %v", d, err)
	}
	if _, err := parseGithubDestination("https://github.com/vlang/v/pull/42/guide"); err == nil {
		t.Error("a GitHub page named guide was taken")
	}
}

func TestGuideStoreRoundTrip(t *testing.T) {
	g := &guide{Title: "T", Agent: "Pi", Chapters: []guideChapter{{Title: "C", Stops: []guideStop{{Title: "S", Refs: []hunkRef{{"a.go", 0}}}}}}}
	if err := storeGuide("o/r#1@abc", g); err != nil {
		t.Fatal(err)
	}
	got, err := readGuide("o/r#1@abc")
	if err != nil || got == nil || got.Agent != "Pi" || got.stops()[0].Refs[0] != (hunkRef{"a.go", 0}) {
		t.Fatalf("read = %+v, %v", got, err)
	}
	got.place([]editor.FilePatch{{OldName: "a.go", NewName: "a.go", Hunks: []editor.PatchHunk{{}, {}}}})
	if len(got.stops()) != 1 || len(got.others) != 1 {
		t.Errorf("placed = %+v others %v", got.Chapters, got.others)
	}
	if missing, err := readGuide("o/r#1@def"); missing != nil || err != nil {
		t.Errorf("missing = %v, %v", missing, err)
	}
}

func TestSearchFieldClearsWithEscapeAndButton(t *testing.T) {
	a, _ := testApp(t, KindIssues)
	a.issues = []Issue{{Kind: KindIssues, Number: 5, State: "OPEN", Title: "Bug"}, {Kind: KindIssues, Number: 6, State: "OPEN", Title: "Other"}}
	a.openCount, a.loadedState = 2, "OPEN"
	tt := ui.NewTester(a.view, 1200, 700)
	tt.Frame()
	a.searchHandle.Focus()
	tt.Frame()
	tt.Type("bug")
	tt.Frame()
	if a.searchInput != "bug" || a.searchDue.IsZero() {
		t.Fatalf("typed: input %q, due %v", a.searchInput, a.searchDue)
	}
	if os.Getenv("SNAP") != "" {
		savePNG(t, tt, "search_focused.png")
		tt.SetDark(true)
		tt.Frame()
		savePNG(t, tt, "search_focused_dark.png")
		tt.SetDark(false)
		tt.Frame()
	}
	tt.Advance(searchDelay)
	if a.search != "bug" || !a.searchDue.IsZero() {
		t.Fatalf("after the pause: search %q, due %v", a.search, a.searchDue)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Advance(searchDelay)
	if a.searchInput != "" || a.search != "" {
		t.Fatalf("Escape: input %q, search %q", a.searchInput, a.search)
	}
	tt.Type("x")
	tt.Frame()
	if err := tt.Click("Clear"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(searchDelay)
	if a.searchInput != "" || a.search != "" || !a.searchDue.IsZero() {
		t.Fatalf("Clear: input %q, search %q, due %v", a.searchInput, a.search, a.searchDue)
	}
}

func TestSearchFieldFocusKeepsLayout(t *testing.T) {
	a, _ := testApp(t, KindIssues)
	a.issues = []Issue{{Kind: KindIssues, Number: 5, State: "OPEN", Title: "Other"}}
	a.openCount, a.loadedState = 1, "OPEN"
	a.searchInput = "query"
	tt := ui.NewTester(a.view, 1200, 700)
	tt.Frame()
	before, ok := tt.Find("Clear filters")
	if !ok {
		t.Fatal("no Clear filters button")
	}
	a.searchHandle.Focus()
	tt.Frame()
	after, _ := tt.Find("Clear filters")
	if before != after {
		t.Errorf("focusing moved Clear filters from %v to %v", before, after)
	}
}

// gatedGH answers a gh call with the page of the first reply whose key
// its arguments contain, once the test opens that reply's gate.
type gatedReply struct {
	key, page string
	gate      chan struct{}
}

func gatedGH(t *testing.T, replies ...*gatedReply) {
	for _, r := range replies {
		r.gate = make(chan struct{})
	}
	previous := runGHCommand
	runGHCommand = func(ctx context.Context, _ string, args []string, _ map[string]string) (string, error) {
		joined := strings.Join(args, " ")
		for _, r := range replies {
			if strings.Contains(joined, r.key) {
				select {
				case <-r.gate:
					return r.page, nil
				case <-ctx.Done():
					return "", errCancelled
				}
			}
		}
		return "", errors.New("unexpected gh call: " + joined)
	}
	t.Cleanup(func() { runGHCommand = previous })
}

func batchReply(limit int, page string) *gatedReply {
	return &gatedReply{key: "first=" + strconv.Itoa(limit), page: page}
}

func fetchListResults(r FetchRequest) <-chan FetchResult {
	results := make(chan FetchResult, 4)
	go func() {
		fetchList(r, func(result FetchResult) { results <- result })
		close(results)
	}()
	return results
}

func TestFetchListShowsFirstBatchWhileThePageLoads(t *testing.T) {
	whole := strings.Replace(pagePRs, `"hasNextPage":true`, `"hasNextPage":false`, 1)
	first := whole[:strings.Index(whole, ",\n{\"__typename\":\"PullRequest\",\"number\":6")] + "\n]}}}}"
	batch, page := batchReply(firstIssueBatch, first), batchReply(pageSize, whole)
	gatedGH(t, batch, page)
	results := fetchListResults(FetchRequest{Kind: KindPRs, Repo: Repository{"vlang", "v"}, State: "OPEN"})
	close(batch.gate)
	if r := <-results; r.Done || r.Err != "" || len(r.Page.Issues) != 1 {
		t.Fatalf("first batch = %+v", r)
	}
	close(page.gate)
	if r := <-results; !r.Done || r.Err != "" || len(r.Page.Issues) != 2 {
		t.Fatalf("page = %+v", r)
	}
	if r, more := <-results; more {
		t.Fatalf("extra result %+v", r)
	}
}

func TestFetchListDropsFirstBatchWhenThePageComesFirst(t *testing.T) {
	whole := strings.Replace(pagePRs, `"hasNextPage":true`, `"hasNextPage":false`, 1)
	page := batchReply(pageSize, whole)
	gatedGH(t, batchReply(firstIssueBatch, whole), page)
	results := fetchListResults(FetchRequest{Kind: KindPRs, Repo: Repository{"vlang", "v"}, State: "OPEN"})
	close(page.gate)
	if r := <-results; !r.Done || r.Err != "" || len(r.Page.Issues) != 2 {
		t.Fatalf("page = %+v", r)
	}
	if r, more := <-results; more {
		t.Fatalf("first batch shown after the page: %+v", r)
	}
}

func TestFetchListShowsClosedPRsBeforeRecentlyActiveOnes(t *testing.T) {
	whole := strings.Replace(pagePRs, `"hasNextPage":true`, `"hasNextPage":false`, 1)
	first := whole[:strings.Index(whole, ",\n{\"__typename\":\"PullRequest\",\"number\":6")] + "\n]}}}}"
	active := strings.Replace(strings.Replace(first, `"number":7`, `"number":3`, 1), "pull/7", "pull/3", 1)
	recent := &gatedReply{key: "UPDATED_AT", page: active}
	batch, page := batchReply(firstIssueBatch, first), batchReply(pageSize, whole)
	gatedGH(t, recent, batch, page)
	results := fetchListResults(FetchRequest{Kind: KindPRs, Repo: Repository{"vlang", "v"}, State: "CLOSED"})
	close(batch.gate)
	if r := <-results; r.Done || r.Err != "" || len(r.Page.Issues) != 1 || len(r.Page.Supplemental) != 0 {
		t.Fatalf("first batch = %+v", r)
	}
	close(page.gate)
	close(recent.gate)
	r := <-results
	if !r.Done || r.Err != "" || len(r.Page.Issues) != 3 || len(r.Page.Supplemental) != 1 || r.Page.Supplemental[0].Number != 3 {
		t.Fatalf("page = %+v", r)
	}
}

func TestToggleSelectedForgetsUnselected(t *testing.T) {
	a, _ := testApp(t, KindPRs)
	a.toggleSelected(7)
	a.toggleSelected(7)
	if len(a.selected) != 0 {
		t.Errorf("selected = %v after selecting and unselecting", a.selected)
	}
}

func TestStopCIResultStaysWithItsRepository(t *testing.T) {
	f := &fakeGH{responses: map[string]string{"actions/runs": "", "graphql": `{"data":{}}`}}
	f.install(t)
	a, q := testApp(t, KindPRs)
	a.startStopCI()
	a.changeRepository(Repository{Owner: "vlang", Name: "ui"})
	if a.stopCILoading {
		t.Error("the new repository waits on the old one's Stop CI")
	}
	a.bg.Wait()
	for _, fn := range q.take() {
		fn()
	}
	if a.stopCIMessage != "" {
		t.Errorf("the old repository's result showed in the new one: %q", a.stopCIMessage)
	}
}

func TestQuitWaitsForWorkspaceSaves(t *testing.T) {
	w := newWorkspace()
	w.postFn = (&queue{}).post
	release := make(chan struct{})
	saved := false
	w.saveInBackground("your tabs", func() error {
		<-release
		saved = true
		return nil
	})
	waited := make(chan struct{})
	go func() {
		w.saves.Wait()
		close(waited)
	}()
	select {
	case <-waited:
		t.Fatal("the quit did not wait for the save")
	default:
	}
	close(release)
	<-waited
	if !saved {
		t.Error("the save had not finished when the quit went on")
	}
}

func TestGuideStopsCountAsReadOnceShown(t *testing.T) {
	a, _ := testApp(t, KindPRs)
	a.activeIssue = 4
	g := &guide{Chapters: []guideChapter{{Stops: []guideStop{{Title: "a"}, {Title: "b"}, {Title: "c"}}}}}
	job := &guideJob{guide: g, visited: map[int]bool{}}
	a.ws.guides[a.guideKey()] = job
	if n := job.readCount(a.guideStop); n != 1 {
		t.Errorf("read before moving = %d, want the stop shown", n)
	}
	a.guideList.Key = func(int) any { return 0 }
	a.guideStep(1)
	if n := job.readCount(a.guideStop); n != 2 || !job.read(0, a.guideStop) || !job.read(1, a.guideStop) || job.read(2, a.guideStop) {
		t.Errorf("read after one step = %d, visited %v", n, job.visited)
	}
	if a.guideList.Key != nil {
		t.Error("the next stop kept the last one's list state")
	}
}

func TestUniqueKeysNumberRepeats(t *testing.T) {
	keys := uniqueKeys([]string{"a", "b", "a"})
	if keys[0] == keys[2] || keys[0] != (repeat[string]{"a", 0}) || keys[2] != (repeat[string]{"a", 1}) {
		t.Errorf("keys = %v", keys)
	}
}

func TestAccountRepositoriesRetryAfterAFailure(t *testing.T) {
	f := &fakeGH{responses: map[string]string{}}
	f.install(t)
	a, q := testApp(t, KindPRs)
	w := a.ws
	w.loadAccountRepositories()
	w.bg.Wait()
	for _, fn := range q.take() {
		fn()
	}
	if w.accountReposError == "" {
		t.Fatal("the failed load reported no error")
	}
	f.mu.Lock()
	f.responses["user/repos"] = "\"cli/cli\"\n"
	f.mu.Unlock()
	w.loadAccountRepositories()
	w.bg.Wait()
	for _, fn := range q.take() {
		fn()
	}
	if len(w.accountRepos) != 1 || w.accountReposError != "" {
		t.Errorf("after a retry: %v, %q", w.accountRepos, w.accountReposError)
	}
}
