package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func syntheticIssues(n int) []Issue {
	out := make([]Issue, n)
	labels := [][]Label{
		{{Name: "bug", Color: "d73a4a"}, {Name: "ui", Color: "0075ca"}},
		{{Name: "performance", Color: "fbca04"}, {Name: "go", Color: "0e8a16"}},
		{{Name: "enhancement", Color: "a2eeef"}},
	}
	for i := range n {
		num := n - i
		out[i] = Issue{
			Kind:              KindPRs,
			Number:            num,
			Title:             fmt.Sprintf("Improve rendering pipeline and SQLite caching for view #%d", num),
			State:             "OPEN",
			Author:            fmt.Sprintf("author-%d", i%40),
			AuthorAssociation: "MEMBER",
			CreatedAt:         fmt.Sprintf("2026-05-%02dT12:%02d:00Z", (i%28)+1, i%60),
			UpdatedAt:         fmt.Sprintf("2026-06-%02dT15:%02d:00Z", (i%28)+1, i%60),
			Comments:          (i * 3) % 45,
			Labels:            labels[i%len(labels)],
			ReviewDecision:    "APPROVED",
			CIState:           "SUCCESS",
			Mergeable:         "MERGEABLE",
			HeadOID:           fmt.Sprintf("%040x", num),
			HeadRef:           fmt.Sprintf("feat/fast-%d", num),
			BaseRef:           "main",
			Additions:         120 + i%300,
			Deletions:         40 + i%90,
			Reactions: []ReactionGroup{
				{Content: "THUMBS_UP", Total: 3, Users: []string{"alice", "chatgpt-codex-connector", "bob"}},
			},
		}
	}
	return out
}

func syntheticPatch(files, hunksPerFile, linesPerHunk int) string {
	var b strings.Builder
	b.Grow(files * hunksPerFile * linesPerHunk * 90)
	for f := range files {
		name := fmt.Sprintf("pkg/module%02d/handler_%03d.go", f%12, f)
		fmt.Fprintf(&b, "diff --git a/%s b/%s\nindex 1111111..2222222 100644\n--- a/%s\n+++ b/%s\n", name, name, name, name)
		line := 10
		for h := range hunksPerFile {
			fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@ func handle%d() error {\n", line, linesPerHunk+4, line, linesPerHunk+4, h)
			b.WriteString(" \tctx := context.Background()\n \tif ctx == nil {\n")
			for l := range linesPerHunk {
				if l%3 == 0 {
					fmt.Fprintf(&b, "-\t\treturn fmt.Errorf(\"old slow path %d in %s\")\n", l, name)
					fmt.Fprintf(&b, "+\t\treturn fmt.Errorf(\"new fast path %d in %s\")\n", l, name)
				} else {
					fmt.Fprintf(&b, "-\t\t   value%d := computeWork(%d)\n", l, l)
					fmt.Fprintf(&b, "+\t\tvalue%d := computeWork(%d)\n", l, l)
				}
			}
			b.WriteString(" \t}\n \treturn nil\n")
			line += linesPerHunk + 20
		}
	}
	return b.String()
}

func syntheticComments(n int, filePaths []string) []Comment {
	out := make([]Comment, n)
	for i := range n {
		kind := CommentConversation
		path := ""
		line := 0
		if i%3 == 0 && len(filePaths) > 0 {
			kind = CommentInline
			path = filePaths[i%len(filePaths)]
			line = 13 + (i%5)*2
		}
		out[i] = Comment{
			ID:        fmt.Sprintf("IC_%d", i+1),
			Author:    fmt.Sprintf("reviewer-%d", i%15),
			CreatedAt: fmt.Sprintf("2026-06-%02dT10:%02d:00Z", (i%28)+1, i%60),
			Kind:      kind,
			Path:      path,
			Line:      line,
			Body:      fmt.Sprintf("## Review note %d\n\nChecked implementation in #%d and compared with `storeIssuePage`.\n\n```go\nfunc check%d() bool { return true }\n```\n\nLooks good overall, also see #42 and https://github.com/vlang/v/pull/100.", i, 100+i, i),
		}
	}
	return out
}

func resetBenchDatabase() {
	dbWrite.Lock()
	defer dbWrite.Unlock()
	if dbConn != nil {
		dbConn.Close()
		dbConn = nil
	}
	dbErr = nil
	dbOnce = sync.Once{}
}

func withBenchDB(b *testing.B) {
	b.Helper()
	resetBenchDatabase()
	dir := b.TempDir()
	b.Setenv("GHGUI_DB_PATH", filepath.Join(dir, "bench.sqlite"))
	b.Setenv("GHGUI_NO_CACHE", "0")
	b.Cleanup(resetBenchDatabase)
}

func downStep(tt tester, list *place, x, y, mag float32) float32 {
	step := -mag
	tt.Scroll(ui.Point{X: x, Y: y}, 0, step)
	tt.Advance(16 * time.Millisecond)
	if first, _ := list.Visible(); first == 0 {
		step = mag
		tt.Scroll(ui.Point{X: x, Y: y}, 0, step)
		tt.Advance(16 * time.Millisecond)
	}
	list.ScrollTo(0, style.Start)
	tt.Advance(300 * time.Millisecond)
	return step
}

func BenchmarkSQLiteStorePage50(b *testing.B) {
	withBenchDB(b)
	issues := syntheticIssues(50)
	req := FetchRequest{Repo: Repository{"vlang", "v"}, Kind: KindPRs, State: "OPEN", Sort: "Newest"}
	page := IssuePage{Issues: issues, OpenCount: 50, ClosedCount: 500, HasNext: true, Cursor: "cursor-50"}
	if _, err := storeIssuePage(req, page, true); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		page.Issues[0].Comments = i
		if _, err := storeIssuePage(req, page, true); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSQLiteWorkspaceSave(b *testing.B) {
	withBenchDB(b)
	tabs := []savedTab{
		{repo: Repository{"vlang", "v"}, kind: KindPRs},
		{repo: Repository{"egoist", "mygo"}, kind: KindPRs},
		{repo: Repository{"golang", "go"}, kind: KindIssues},
		{repo: Repository{"ziglang", "zig"}, kind: KindPRs},
		{repo: Repository{"odin-lang", "Odin"}, kind: KindIssues},
	}
	favs := []string{"vlang/v", "egoist/mygo", "golang/go", "ziglang/zig", "odin-lang/Odin"}
	settings := map[string]string{
		"key.refresh":          "cmd+r",
		"key.palette":          "cmd+k",
		"key.files.whitespace": "cmd+shift+w",
		"diff.mode":            "split",
		"diff.hide_whitespace": "true",
	}
	if _, err := database(); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if err := storeOpenTabs(tabs, 2); err != nil {
			b.Fatal(err)
		}
		if err := storeFavorites(favs); err != nil {
			b.Fatal(err)
		}
		if err := storeSettings(settings); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkListFilterAndSort1000(b *testing.B) {
	a, _ := testApp(b, KindPRs)
	a.issues = syntheticIssues(1000)
	queries := []string{"", "sqlite", "author-12", "#500", "rendering"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		a.search = queries[i%len(queries)]
		vis := a.filterVisible()
		_ = sortIssues(vis, sortOptions[i%len(sortOptions)])
	}
}

func BenchmarkListViewScroll1000(b *testing.B) {
	a, _ := testApp(b, KindPRs)
	a.issues = syntheticIssues(1000)
	a.loading = false
	a.listReceived = true
	var buildTotal time.Duration
	tt := newTester(func() {
		s := time.Now()
		a.ws.view()
		buildTotal += time.Since(s)
	}, 1280, 860)
	tt.Advance(300 * time.Millisecond)
	step := downStep(tt, a.listState(), 700, 450, 220)
	buildTotal = 0
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		dy := step
		if (i/40)%2 == 1 {
			dy = -step
		}
		tt.Scroll(ui.Point{X: 700, Y: 450}, 0, dy)
		tt.Advance(16 * time.Millisecond)
	}
	b.ReportMetric(float64(buildTotal.Nanoseconds())/float64(b.N), "build-ns/op")
}

func BenchmarkDetailViewScroll100(b *testing.B) {
	a, _ := testApp(b, KindPRs)
	pr := syntheticIssues(1)[0]
	pr.Number = 1
	comments := syntheticComments(100, []string{"pkg/module00/handler_000.go"})
	pr.Comments = len(comments)
	pr.Body = "## Summary\n\nImproves startup and scrolling in #42 and #99.\n\n```go\nfunc fast() {}\n```"
	a.issues = []Issue{pr}
	a.activeIssue = 1
	a.detail = IssueDetail{Issue: pr, Comments: comments}
	a.detailLoaded = true
	a.detailCommentsLoaded = true
	var buildTotal time.Duration
	tt := newTester(func() {
		s := time.Now()
		a.ws.view()
		buildTotal += time.Since(s)
	}, 1280, 860)
	tt.Advance(300 * time.Millisecond)
	step := downStep(tt, a.detailList, 700, 450, 260)
	buildTotal = 0
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		dy := step
		if (i/35)%2 == 1 {
			dy = -step
		}
		tt.Scroll(ui.Point{X: 700, Y: 450}, 0, dy)
		tt.Advance(16 * time.Millisecond)
	}
	b.ReportMetric(float64(buildTotal.Nanoseconds())/float64(b.N), "build-ns/op")
}

func BenchmarkDiscussionMarkdown100(b *testing.B) {
	comments := syntheticComments(100, []string{"pkg/module00/handler_000.go"})
	repo := Repository{"vlang", "v"}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for i := range comments {
			_ = discussionMarkdown(comments[i].Body, repo)
		}
	}
}

func BenchmarkWhitespaceFilter60Files(b *testing.B) {
	raw, err := editor.ParsePatch(syntheticPatch(60, 3, 18))
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for _, p := range raw {
			_ = withoutWhitespace(p)
		}
	}
}

func BenchmarkDiffPrepareAndScroll60Files(b *testing.B) {
	patchText := syntheticPatch(60, 3, 18)
	raw, err := editor.ParsePatch(patchText)
	if err != nil {
		b.Fatal(err)
	}
	names := make([]string, len(raw))
	for i, p := range raw {
		names[i] = p.NewName
	}
	comments := syntheticComments(90, names)

	a, _ := testApp(b, KindPRs)
	pr := syntheticIssues(1)[0]
	pr.Number = 1
	pr.Comments = len(comments)
	a.issues = []Issue{pr}
	a.activeIssue = 1
	a.detail = IssueDetail{Issue: pr, Comments: comments}
	a.detailLoaded = true
	a.detailCommentsLoaded = true
	a.diffVisible = true
	a.diffLoaded = true
	a.diffFor = 1
	a.setDiffFiles(raw)

	var buildTotal, frameBuild, worstBuild time.Duration
	tt := newTester(func() {
		s := time.Now()
		a.ws.view()
		d := time.Since(s)
		buildTotal += d
		frameBuild += d
	}, 1440, 900)
	tt.Advance(300 * time.Millisecond)
	step := downStep(tt, a.diffList, 900, 500, 480)
	buildTotal, worstBuild = 0, 0

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if a.diffList.AtEnd() {
			a.diffList.ScrollTo(0, style.Start)
		}
		frameBuild = 0
		tt.Scroll(ui.Point{X: 900, Y: 500}, 0, step)
		if frameBuild > worstBuild {
			worstBuild = frameBuild
		}
		tt.Advance(16 * time.Millisecond)
	}
	b.ReportMetric(float64(buildTotal.Nanoseconds())/float64(b.N), "build-ns/op")
	b.ReportMetric(float64(worstBuild.Microseconds()), "worst-build-us")
}

func BenchmarkPaletteSearch(b *testing.B) {
	a, _ := testApp(b, KindPRs)
	a.issues = syntheticIssues(500)
	raw, err := editor.ParsePatch(syntheticPatch(60, 2, 10))
	if err != nil {
		b.Fatal(err)
	}
	a.diffLoaded = true
	a.setDiffFiles(raw)
	a.ws.recentRepos = []Repository{{"vlang", "v"}, {"egoist", "mygo"}, {"golang", "go"}, {"ziglang", "zig"}}
	a.pal.open = true
	queries := []string{"", "handler 02", "whitespace", "improve 420", "refresh"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		a.pal.query = queries[i%len(queries)]
		_ = a.scorePalette()
	}
}
