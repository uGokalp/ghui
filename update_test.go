package main

import (
	"os"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestNewerVersion(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"0.2.0", "0.1.0", true}, {"0.10.0", "0.9.9", true}, {"1.0", "0.9.9", true},
		{"0.1.0", "0.1.0", false}, {"0.1.0", "0.2.0", false}, {"0.1", "0.1.0", false},
	} {
		if got := newerVersion(c.a, c.b); got != c.want {
			t.Errorf("newerVersion(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func withAppVersion(t *testing.T, v string) {
	previous := appVersion
	appVersion = func() string { return v }
	t.Cleanup(func() { appVersion = previous })
}

func checkedForUpdates(t *testing.T, latest string) *Workspace {
	t.Helper()
	(&fakeGH{responses: map[string]string{"releases/latest": latest}}).install(t)
	w, q := testWorkspace(t)
	w.checkForUpdates(false)
	w.bg.Wait()
	for _, fn := range q.take() {
		fn()
	}
	return w
}

func TestUpdateFoundAtLaunch(t *testing.T) {
	withAppVersion(t, "0.1.0")
	w := checkedForUpdates(t, "v0.2.0 ghui-0.2.0-arm64.dmg\n")
	if got := w.updateAvailable(); got != "0.2.0" {
		t.Fatalf("update available = %q", got)
	}
	if w.update.asset != "ghui-0.2.0-arm64.dmg" {
		t.Errorf("asset = %q", w.update.asset)
	}
}

func TestNoUpdateWhenLatestOrFromSource(t *testing.T) {
	withAppVersion(t, "0.2.0")
	if got := checkedForUpdates(t, "v0.2.0 ghui-0.2.0-arm64.dmg").updateAvailable(); got != "" {
		t.Errorf("the latest version offers %q", got)
	}
	withAppVersion(t, "0.1.0")
	if got := checkedForUpdates(t, "v0.2.0 ").updateAvailable(); got != "" {
		t.Errorf("a release without a .dmg offers %q", got)
	}
	withAppVersion(t, "")
	if got := checkedForUpdates(t, "v0.2.0 ghui-0.2.0-arm64.dmg").updateAvailable(); got != "" {
		t.Errorf("a build from source offers %q", got)
	}
}

func TestUpdateBannerShowsInTheSidebar(t *testing.T) {
	withAppVersion(t, "0.1.0")
	(&fakeGH{responses: map[string]string{"graphql": `{"data":{}}`}}).install(t)
	a, _ := testApp(t, KindPRs)
	tt := ui.NewTester(a.view, 1200, 700)
	tt.Frame()
	if tt.HasText("Update") {
		t.Fatal("an update shows before one is found")
	}
	a.ws.update.latest, a.ws.update.asset = "0.2.0", "ghui-0.2.0-arm64.dmg"
	tt.Frame()
	if !tt.HasText("ghui 0.2.0 is out") {
		t.Error("the sidebar does not offer the update")
	}
	if dir := os.Getenv("SNAP"); dir != "" {
		tt.Advance(1e9)
		tt.Frame()
		savePNG(t, tt, "update_banner.png")
		a.ws.openSettings(settingsGeneral)
		tt.Frame()
		tt.Advance(1e9)
		tt.Frame()
		savePNG(t, tt, "update_settings.png")
	}
}
