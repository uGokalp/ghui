package main

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func savePNG(t *testing.T, tt *ui.Tester, name string) {
	f, _ := os.Create(filepath.Join(os.Getenv("SNAP"), name))
	defer f.Close()
	png.Encode(f, tt.Image())
}

// TestScreenshots renders the list, detail and diff views of vlang/v with live
// data into the directory SNAP names: SNAP=/tmp/shots go test -run Screenshots
func TestScreenshots(t *testing.T) {
	if os.Getenv("SNAP") == "" {
		t.Skip()
	}
	for _, kind := range []ItemKind{KindIssues, KindPRs} {
		a, q := testApp(t, kind)
		page, err := fetchIssues(FetchRequest{Kind: kind, Repo: a.repo, State: "OPEN", Limit: 30})
		if err != nil {
			t.Fatal(err)
		}
		a.issues, a.openCount, a.closedCount, a.loadedState, a.hasNext = page.Issues, page.OpenCount, page.ClosedCount, "OPEN", true
		a.ciCountsKnown = true
		tt := ui.NewTester(a.view, 1440, 860)
		tt.Frame()
		savePNG(t, tt, kind.key()+"_list.png")
		if kind == KindPRs {
			other := a.ws.add(Repository{Owner: "vlang", Name: "ui"}, kind)
			other.retire()
			tt.SetDark(true)
			tt.Frame()
			tt.Advance(1e9)
			tt.Frame()
			savePNG(t, tt, "dark_tabs.png")
			tt.SetDark(false)
		}
		a.listState().ScrollTo(4, ui.Start)
		tt.Frame()
		tt.Advance(1e9)
		tt.Frame()
		savePNG(t, tt, kind.key()+"_list_scrolled.png")
		a.listState().ScrollTo(0, ui.Start)
		a.ws.density = 1
		tt.Frame()
		tt.Frame()
		savePNG(t, tt, kind.key()+"_list_compact.png")
		a.ws.density = 0
		if err := tt.Click("Author"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		savePNG(t, tt, kind.key()+"_list_filter.png")
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		n := page.Issues[0].Number
		a.activeIssue = n
		a.detail = IssueDetail{Issue: page.Issues[0]}
		r := a.beginDetailFetch(false)
		body, err := fetchDetailPart(r, PartBody)
		if err != nil {
			t.Fatal(err)
		}
		comments, err := fetchDetailPart(r, PartComments)
		if err != nil {
			t.Fatal(err)
		}
		a.applyDetailResult(DetailResult{Request: r, Part: PartBody, Detail: body, Done: true})
		a.applyDetailResult(DetailResult{Request: r, Part: PartComments, Detail: comments, Done: true})
		_ = q
		tt.Frame()
		tt.Advance(2e9)
		tt.Frame()
		savePNG(t, tt, kind.key()+"_detail.png")
		if kind == KindPRs {
			text, err := fetchPullRequestDiff(nil, a.repo, n)
			if err != nil {
				t.Fatal(err)
			}
			a.diffVisible, a.diffLoaded, a.diffFor = true, true, a.activeIssue
			files, _ := parsePatchForTest(text)
			a.setDiffFiles(files)
			tt.Frame()
			tt.Advance(1e9)
			tt.Frame()
			savePNG(t, tt, "prs_diff.png")
		}
	}
}

func parsePatchForTest(text string) ([]editor.FilePatch, error) { return editor.ParsePatch(text) }

// TestTabsScreenshot renders a window of three repository tabs, the first
// with live data, into SNAP.
func TestTabsScreenshot(t *testing.T) {
	if os.Getenv("SNAP") == "" {
		t.Skip()
	}
	w, _ := testWorkspace(t)
	for _, name := range []string{"vlang/v", "egoist/mygo", "cli/cli"} {
		r, _ := parseRepository(name)
		w.add(r, KindPRs).begun = true
	}
	w.active = 0
	w.favorites = []Repository{{"vlang", "v"}, {"egoist", "mygo"}, {"vlang", "ui"}}
	a := w.current()
	page, err := fetchIssues(FetchRequest{Kind: KindPRs, Repo: a.repo, State: "OPEN", Limit: 30})
	if err != nil {
		t.Fatal(err)
	}
	a.issues, a.openCount, a.closedCount, a.loadedState, a.hasNext = page.Issues, page.OpenCount, page.ClosedCount, "OPEN", true
	a.openCounts[KindPRs], a.openCounts[KindIssues] = page.OpenCount, 80
	a.ciCountsKnown = true
	tt := ui.NewTester(w.view, 1440, 860)
	tt.Frame()
	tt.Advance(1e9)
	tt.Frame()
	savePNG(t, tt, "tabs.png")
	w.activate(2)
	tt.Frame()
	tt.Advance(1e9)
	tt.Frame()
	savePNG(t, tt, "tabs_second.png")
	w.activate(0)
	tt.Frame()
	tt.Key(0, ui.KeyJ)
	tt.Key(0, ui.KeyJ)
	tt.Frame()
	tt.Advance(1e9)
	tt.Frame()
	savePNG(t, tt, "list_keyboard.png")
	a.togglePalette()
	tt.Frame()
	tt.Advance(1e9)
	tt.Frame()
	savePNG(t, tt, "palette.png")
	tt.Type("ref")
	tt.Frame()
	tt.Advance(1e9)
	tt.Frame()
	savePNG(t, tt, "palette_query.png")
	tt.SetDark(true)
	tt.Frame()
	tt.Advance(1e9)
	tt.Frame()
	savePNG(t, tt, "dark_palette_query.png")
	tt.SetDark(false)
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	w.openSettings(settingsShortcuts)
	w.keys.overrides["refresh"] = []Binding{key(ui.Cmd, ui.KeyR)}
	tt.Frame()
	tt.Advance(1e9)
	tt.Frame()
	savePNG(t, tt, "settings_shortcuts.png")
	w.startRecording(commandByID("palette"), 2)
	tt.Frame()
	tt.Advance(1e9)
	tt.Frame()
	savePNG(t, tt, "settings_recording.png")
	w.settings.recording = ""
	w.openSettings(settingsGeneral)
	tt.Frame()
	tt.Advance(1e9)
	tt.Frame()
	savePNG(t, tt, "settings_general.png")
}
