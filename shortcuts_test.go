package main

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestBindingNames(t *testing.T) {
	for _, b := range []Binding{key(ui.Cmd, ui.KeyR), key(ui.Cmd|ui.Shift, ui.KeyBracketRight), key(ui.Ctrl|ui.Shift, ui.KeyTab),
		key(0, ui.KeyJ), key(ui.Alt, ui.KeyDown), key(0, ui.KeyF5), key(ui.Cmd, ui.KeyComma)} {
		got, ok := parseBinding(b.String())
		if !ok || got != b {
			t.Errorf("%q parsed as %v, %v", b.String(), got, ok)
		}
	}
	if mac {
		if got := key(ui.Cmd|ui.Shift, ui.KeyR).Label(); got != "⇧⌘R" {
			t.Errorf("label = %q", got)
		}
	}
	if key(0, ui.KeyJ).accelerator() != "" || key(0, ui.KeyJ).whileTyping() {
		t.Error("a plain letter belongs to typing, not to the menu")
	}
	if key(ui.Ctrl, ui.KeyTab).accelerator() != "Ctrl+Tab" {
		t.Errorf("accelerator = %q", key(ui.Ctrl, ui.KeyTab).accelerator())
	}
}

func TestDefaultShortcutsDoNotConflict(t *testing.T) {
	a, _ := testApp(t, KindPRs)
	seen := map[string]bool{}
	for _, cmd := range commands {
		if seen[cmd.id] {
			t.Errorf("command %q twice", cmd.id)
		}
		seen[cmd.id] = true
		if cmd.title == "" || cmd.run == nil {
			t.Errorf("command %q has no title or action", cmd.id)
		}
		for _, b := range cmd.keys {
			for _, other := range a.ws.keys.conflicts(cmd, b) {
				t.Errorf("%s is both %q and %q", b.Label(), cmd.id, other.id)
			}
		}
	}
	for _, m := range menuLayout {
		for _, id := range m.ids {
			if id != "" && commandByID(id) == nil {
				t.Errorf("menu item %q has no command", id)
			}
		}
	}
}

func TestListKeyboardNavigation(t *testing.T) {
	f := &fakeGH{responses: map[string]string{"graphql": `{"data":{}}`}}
	f.install(t)
	a, _ := testApp(t, KindIssues)
	a.issues = []Issue{{Kind: KindIssues, Number: 5, State: "OPEN", Title: "Bug"}, {Kind: KindIssues, Number: 6, State: "OPEN", Title: "Other"}}
	a.loadedState = "OPEN"
	tt := ui.NewTester(a.view, 1200, 700)
	tt.Frame()
	tt.Key(0, ui.KeyJ)
	tt.Frame()
	if a.keyRow() != 5 {
		t.Fatalf("j should land on the first row: %d %v", a.keyRow(), a.keyRowIndex())
	}
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeyX)
	tt.Frame()
	if a.keyRow() != 6 || !a.selected[6] {
		t.Errorf("↓ then x should select #6: row %d selected %v", a.keyRow(), a.selected)
	}
	tt.Key(0, ui.KeyK)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.activeIssue != 5 {
		t.Errorf("Enter should open #5, open is %d", a.activeIssue)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.activeIssue != 0 || a.keyRow() != 5 {
		t.Errorf("Esc should go back to the list on #5: open %d row %d", a.activeIssue, a.keyRow())
	}

	a.searchHandle.Focus()
	tt.Frame()
	tt.Key(0, ui.KeyJ)
	tt.Frame()
	if a.keyRow() != 5 {
		t.Error("j typed in the filter should not move the row")
	}
}

func TestListRowsChooseByIssue(t *testing.T) {
	f := &fakeGH{responses: map[string]string{"graphql": `{"data":{}}`}}
	f.install(t)
	a, _ := testApp(t, KindIssues)
	a.issues = []Issue{{Kind: KindIssues, Number: 5, State: "OPEN", Title: "Bug"}, {Kind: KindIssues, Number: 6, State: "OPEN", Title: "Other"},
		{Kind: KindIssues, Number: 7, State: "OPEN", Title: "Third"}}
	a.loadedState = "OPEN"
	tt := ui.NewTester(a.view, 1200, 700)
	tt.Frame()
	if a.keyRowIndex() != -1 {
		t.Fatalf("no row should be chosen before a key or a click: %d", a.keyRowIndex())
	}
	if err := tt.ClickWith(0, "Select #6"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.selected[6] || a.activeIssue != 0 {
		t.Fatalf("the checkbox should select #6 without opening it: selected %v open %d", a.selected, a.activeIssue)
	}
	r, ok := tt.Find("Issue #6: Other. Open description and comments.")
	if !ok {
		t.Fatal("no row for #6")
	}
	tt.ClickAt(r.X+r.W-8, r.Y+r.H/2)
	tt.Frame()
	if a.activeIssue != 6 || a.keyRow() != 6 {
		t.Fatalf("a click should open #6 and put the keys on it: open %d row %d", a.activeIssue, a.keyRow())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if a.keyRow() != 7 {
		t.Fatalf("↓ after a click should move one row, to #7: row %d", a.keyRow())
	}
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.activeIssue != 6 {
		t.Fatalf("↑ then Enter should open #6: open %d", a.activeIssue)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	a.issues = append([]Issue{{Kind: KindIssues, Number: 9, State: "OPEN", Title: "Newest"}}, a.issues...)
	tt.Frame()
	if a.keyRow() != 6 || a.keyRowIndex() != 2 {
		t.Errorf("the keys should stay on #6 as a row comes above it: row %d at %d", a.keyRow(), a.keyRowIndex())
	}
	tt.Key(0, ui.KeyK)
	tt.Frame()
	if a.keyRow() != 5 || !a.selected[6] || a.selected[5] {
		t.Errorf("k should move the keys to #5 and leave the checked rows: row %d selected %v", a.keyRow(), a.selected)
	}
	a.issues = []Issue{a.issues[0], a.issues[2], a.issues[3]}
	tt.Frame()
	if a.keyRowIndex() != -1 {
		t.Errorf("the keys should leave a row whose issue is gone: %d", a.keyRowIndex())
	}
}

func TestConversationAndFilesKeys(t *testing.T) {
	f := &fakeGH{responses: map[string]string{"graphql": `{"data":{}}`, "pr diff": ""}}
	f.install(t)
	a, _ := testApp(t, KindPRs)
	a.activeIssue, a.detailLoaded = 7, true
	a.detail.Issue = Issue{Kind: KindPRs, Number: 7, State: "OPEN"}
	a.diffFor, a.diffLoaded = 7, true
	tt := ui.NewTester(a.view, 1200, 700)
	tt.Frame()
	tt.Key(ui.Cmd|ui.Shift, ui.KeyF)
	tt.Frame()
	if !a.diffVisible {
		t.Fatal("⌘⇧F should show the files")
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyC)
	tt.Frame()
	if a.diffVisible {
		t.Fatal("⌘⇧C should show the conversation")
	}
	tt.Key(ui.Cmd, ui.KeyE)
	tt.Frame()
	if !a.diffVisible {
		t.Error("⌘E should switch to the files")
	}
	tt.Key(ui.Cmd, ui.KeyBracketLeft)
	tt.Frame()
	if a.diffVisible || a.activeIssue != 7 {
		t.Errorf("⌘[ should go back to the conversation: files %v, open %d", a.diffVisible, a.activeIssue)
	}
	tt.Key(ui.Cmd, ui.KeyBracketRight)
	tt.Frame()
	if !a.diffVisible {
		t.Error("⌘] should go forward to the files")
	}
	a.ws.density = 0
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Key(ui.Cmd|ui.Shift, ui.KeyD)
	tt.Frame()
	if a.activeIssue != 0 || !a.compact() {
		t.Errorf("Escape twice then ⌘⇧D: open %d density %d", a.activeIssue, a.ws.density)
	}
}

func TestHistoryAndSwipe(t *testing.T) {
	f := &fakeGH{responses: map[string]string{"graphql": `{"data":{}}`, "pr diff": ""}}
	f.install(t)
	a, _ := testApp(t, KindPRs)
	tt := ui.NewTester(a.view, 1200, 700)
	tt.Frame()
	a.openReference(7, KindPRs)
	tt.Frame()
	a.openReference(9, KindPRs)
	tt.Frame()
	if len(a.backPages) != 2 || a.backPages[1].number != 7 {
		t.Fatalf("history = %+v", a.backPages)
	}
	at := a.swiping.last
	sweep := func(dx float32) {
		at = at.Add(time.Second)
		for k := 0; k < 8; k++ {
			at = at.Add(16 * time.Millisecond)
			a.swipeInput(ui.InputEvent{Kind: ui.InputScroll, DX: dx, Precise: true, Time: at})
		}
		tt.Frame()
	}
	sweep(-30)
	if a.activeIssue != 7 {
		t.Errorf("a swipe right should go back to #7: open %d", a.activeIssue)
	}
	sweep(30)
	if a.activeIssue != 9 {
		t.Errorf("a swipe left should go forward to #9: open %d", a.activeIssue)
	}
	a.swipeInput(ui.InputEvent{Kind: ui.InputScroll, DX: -30, DY: 200, Precise: true, Time: at.Add(time.Second)})
	if a.activeIssue != 9 {
		t.Error("scrolling down should not go back")
	}
	a.goBack()
	tt.Frame()
	a.goBack()
	tt.Frame()
	if a.activeIssue != 0 || !a.canGoForward() {
		t.Errorf("back to the list: open %d, forward %v", a.activeIssue, a.forwardPages)
	}
}

func TestSwipeGoesAsFingersLeave(t *testing.T) {
	f := &fakeGH{responses: map[string]string{"graphql": `{"data":{}}`, "pr diff": ""}}
	f.install(t)
	a, _ := testApp(t, KindPRs)
	tt := ui.NewTester(a.view, 1200, 700)
	tt.Frame()
	a.openReference(7, KindPRs)
	tt.Frame()
	a.openReference(9, KindPRs)
	tt.Frame()
	at := a.swiping.last
	sweep := func(dx float32, moves int, every time.Duration) {
		at = at.Add(time.Second)
		a.swipeInput(ui.InputEvent{Kind: ui.InputScroll, Precise: true, Began: true, Time: at})
		for k := 0; k < moves; k++ {
			at = at.Add(every)
			a.swipeInput(ui.InputEvent{Kind: ui.InputScroll, DX: dx, Precise: true, Time: at})
		}
	}
	lift := func() {
		at = at.Add(16 * time.Millisecond)
		a.swipeInput(ui.InputEvent{Kind: ui.InputScroll, Precise: true, Ended: true, Time: at})
	}
	sweep(-30, 8, 16*time.Millisecond)
	tt.Frame()
	if a.activeIssue != 9 || a.swipeProgress(at) != -1 {
		t.Fatalf("a swipe should wait for the fingers to leave: open %d, progress %v", a.activeIssue, a.swipeProgress(at))
	}
	lift()
	tt.Frame()
	if a.activeIssue != 7 {
		t.Errorf("lifting after a long swipe should go back to #7: open %d", a.activeIssue)
	}
	sweep(10, 3, 40*time.Millisecond)
	lift()
	if a.activeIssue != 7 || a.swiping.springFrom <= 0 {
		t.Errorf("a short slow swipe should spring back: open %d, spring %v", a.activeIssue, a.swiping.springFrom)
	}
	tt.Frame()
	sweep(12, 3, 8*time.Millisecond)
	lift()
	tt.Frame()
	if a.activeIssue != 9 {
		t.Errorf("a flick should go forward to #9: open %d", a.activeIssue)
	}
	a.swipeInput(ui.InputEvent{Kind: ui.InputScroll, DX: 40, Precise: true, Momentum: true, Time: at.Add(16 * time.Millisecond)})
	if a.activeIssue != 9 || a.swipeProgress(at) != 0 {
		t.Error("momentum after a swipe should start nothing")
	}
}

func TestRecordShortcutInSettings(t *testing.T) {
	f := &fakeGH{responses: map[string]string{"graphql": `{"data":{}}`}}
	f.install(t)
	w, q := testWorkspace(t)
	a := w.show(Repository{"vlang", "v"}, KindPRs)
	tt := ui.NewTester(w.view, 1400, 860)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeySlash)
	tt.Frame()
	if !w.settings.open || w.settings.section != settingsShortcuts || !tt.HasText("Keyboard shortcuts") {
		t.Fatalf("⌘/ should open the shortcuts: %v", w.settings)
	}
	refresh := commandByID("refresh")
	w.settings.query = "refresh"
	tt.Frame()
	if err := tt.Click(key(ui.Cmd, ui.KeyR).Label() + " for Refresh"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if w.settings.recording != "refresh" {
		t.Fatalf("recording %q", w.settings.recording)
	}
	tt.Key(ui.Cmd, ui.KeyT)
	tt.Frame()
	if got := w.keys.of(refresh); got[0] != key(ui.Cmd, ui.KeyT) || len(got) != 2 {
		t.Errorf("refresh keys = %v", got)
	}
	if len(w.keys.of(commandByID("tab.new"))) != 0 || !strings.Contains(w.settings.notice, "New tab") {
		t.Errorf("⌘T should be taken from New tab: %v, %q", w.keys.of(commandByID("tab.new")), w.settings.notice)
	}

	w.settings.open = false
	a.bg.Wait()
	for _, fn := range q.take() {
		fn()
	}
	a.loading = false
	tt.Frame()
	generation := a.reads.list.generation
	tt.Key(ui.Cmd, ui.KeyT)
	tt.Frame()
	if a.reads.list.generation == generation || a.pal.Open {
		t.Errorf("⌘T should now refresh, not open a tab: generation %d→%d, palette %v", generation, a.reads.list.generation, a.pal.Open)
	}

	for _, fn := range q.take() {
		fn()
	}
	restored := newWorkspace()
	restored.applySettings(savedState(t, a.ws).settings)
	if got := restored.keys.of(refresh); len(got) != 2 || got[0] != key(ui.Cmd, ui.KeyT) {
		t.Errorf("saved refresh keys = %v", got)
	}

	w.resetKeys()
	if len(w.keys.overrides) != 0 || w.keys.of(refresh)[0] != key(ui.Cmd, ui.KeyR) {
		t.Errorf("reset left %v", w.keys)
	}
}

func TestPreferencesFollowEveryTab(t *testing.T) {
	f := &fakeGH{responses: map[string]string{"graphql": `{"data":{}}`}}
	f.install(t)
	w, _ := testWorkspace(t)
	w.show(Repository{"vlang", "v"}, KindPRs)
	tt := ui.NewTester(w.view, 1200, 700)
	tt.Frame()
	tt.Key(ui.Cmd|ui.Shift, ui.KeyD)
	tt.Frame()
	other := w.show(Repository{"vlang", "ui"}, KindPRs)
	if !other.compact() {
		t.Error("a new tab should take the density")
	}
	restored := newWorkspace()
	restored.applySettings(savedState(t, w).settings)
	if restored.density != 1 {
		t.Errorf("saved density = %d", restored.density)
	}
}

func TestBackToFilesShowsThemAtOnce(t *testing.T) {
	f := &fakeGH{responses: map[string]string{"graphql": `{"data":{}}`,
		"pr diff": "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-x\n+y\n"}}
	f.install(t)
	a, q := testApp(t, KindPRs)
	tt := ui.NewTester(a.view, 1200, 700)
	tt.Frame()
	a.openReference(7, KindPRs)
	tt.Frame()
	a.showDiff()
	a.bg.Wait()
	for _, fn := range q.take() {
		fn()
	}
	tt.Frame()
	if !a.diffLoaded || len(a.diffFiles) != 1 {
		t.Fatalf("diff of #7: loaded %v, %d files", a.diffLoaded, len(a.diffFiles))
	}
	a.openReference(9, KindPRs)
	tt.Frame()
	a.goBack()
	tt.Frame()
	if a.activeIssue != 7 || !a.diffVisible || !a.diffLoaded || len(a.diffFiles) != 1 {
		t.Errorf("back to #7's files before any reply: open %d, files %v, loaded %v, %d files", a.activeIssue, a.diffVisible, a.diffLoaded, len(a.diffFiles))
	}
}
