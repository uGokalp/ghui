package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Updates come from the GitHub releases of releasesRepo: the newest
// release's Apple silicon .dmg replaces the running app's bundle, and the
// app starts again.
const releasesRepo = "uGokalp/ghui"

type updateState struct {
	checking, installing bool
	// latest is the newest release's version and asset, once known.
	latest, asset string
	err           string
}

// appVersion is the running app's version; empty when run from source.
var appVersion = func() string { return mygo.App.Version() }

func fetchLatestRelease(ctx context.Context) (version, asset string, err error) {
	out, err := runGH(ctx, "api", "repos/"+releasesRepo+"/releases/latest",
		"--jq", `.tag_name + " " + ([.assets[].name | select(endswith("-arm64.dmg"))][0] // "")`)
	if err != nil {
		return "", "", err
	}
	tag, asset, _ := strings.Cut(out, " ")
	if tag == "" {
		return "", "", fmt.Errorf("The latest release has no version.")
	}
	return strings.TrimPrefix(tag, "v"), asset, nil
}

// newerVersion tells whether version a is newer than b, comparing their
// dotted numbers.
func newerVersion(a, b string) bool {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(as), len(bs)) {
		var x, y int
		if i < len(as) {
			x, _ = strconv.Atoi(as[i])
		}
		if i < len(bs) {
			y, _ = strconv.Atoi(bs[i])
		}
		if x != y {
			return x > y
		}
	}
	return false
}

// updateAvailable is the newer version there is to install, or "".
func (w *Workspace) updateAvailable() string {
	u := w.update
	if u.asset == "" || appVersion() == "" || !newerVersion(u.latest, appVersion()) {
		return ""
	}
	return u.latest
}

// checkForUpdates asks for the newest release; asked, it says what it
// found, where a check at launch stays quiet unless there is one.
func (w *Workspace) checkForUpdates(asked bool) {
	if w.update.checking || w.update.installing {
		return
	}
	w.update.checking, w.update.err = true, ""
	w.bg.Go(func() {
		ctx, cancel := context.WithTimeout(w.life, 20*time.Second)
		defer cancel()
		version, asset, err := fetchLatestRelease(ctx)
		w.post(func() {
			w.update.checking = false
			if err != nil {
				w.update.err = err.Error()
				if asked {
					w.say("Could not check for updates: " + err.Error())
				}
				return
			}
			w.update.latest, w.update.asset = version, asset
			switch {
			case !asked:
			case appVersion() == "":
				w.say("ghui runs from source here: git pull to update it.")
			case w.updateAvailable() == "":
				w.say("ghui " + appVersion() + " is the latest version.")
			}
		})
	})
}

// installUpdate puts the newest release in place of the running app and
// starts it again.
func (w *Workspace) installUpdate() {
	version := w.updateAvailable()
	if version == "" || w.update.installing {
		return
	}
	bundle, err := runningBundle()
	if err != nil {
		w.say(err.Error())
		return
	}
	w.update.installing, w.update.err = true, ""
	asset := w.update.asset
	w.bg.Go(func() {
		ctx, cancel := context.WithTimeout(w.life, 5*time.Minute)
		defer cancel()
		err := replaceBundle(ctx, bundle, "v"+version, asset)
		w.post(func() {
			w.update.installing = false
			if err != nil {
				w.update.err = err.Error()
				w.say("Could not update ghui: " + err.Error())
				return
			}
			mygo.App.Relaunch()
		})
	})
}

func (w *Workspace) say(message string) {
	if a := w.current(); a != nil {
		a.toast = message
	}
}

// runningBundle is the .app the running executable is in.
func runningBundle() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	exe, _ = filepath.EvalSymlinks(exe)
	bundle := filepath.Dir(filepath.Dir(filepath.Dir(exe)))
	if filepath.Ext(bundle) != ".app" {
		return "", fmt.Errorf("ghui is not running from its app, so it cannot update itself.")
	}
	return bundle, nil
}

// replaceBundle downloads tag's asset, mounts it, and swaps its app in
// for bundle, keeping the old one until the new one is in place.
func replaceBundle(ctx context.Context, bundle, tag, asset string) error {
	dir, err := os.MkdirTemp("", "ghui-update-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if _, err := runGHRawWithin(ctx, 5*time.Minute, "release", "download", tag, "--repo", releasesRepo,
		"--pattern", asset, "--dir", dir); err != nil {
		return err
	}
	mount := filepath.Join(dir, "mount")
	if out, err := exec.CommandContext(ctx, "hdiutil", "attach", "-nobrowse", "-readonly", "-noautoopen",
		"-mountpoint", mount, filepath.Join(dir, asset)).CombinedOutput(); err != nil {
		return fmt.Errorf("could not open the disk image: %s", strings.TrimSpace(string(out)))
	}
	defer exec.Command("hdiutil", "detach", "-force", mount).Run()
	staged, old := bundle+".new", bundle+".old"
	os.RemoveAll(staged)
	os.RemoveAll(old)
	if out, err := exec.CommandContext(ctx, "ditto", filepath.Join(mount, "ghui.app"), staged).CombinedOutput(); err != nil {
		os.RemoveAll(staged)
		return fmt.Errorf("could not copy the new app: %s", strings.TrimSpace(string(out)))
	}
	if err := os.Rename(bundle, old); err != nil {
		os.RemoveAll(staged)
		return err
	}
	if err := os.Rename(staged, bundle); err != nil {
		os.Rename(old, bundle)
		return err
	}
	os.RemoveAll(old)
	return nil
}

func (w *Workspace) versionDetail() string {
	v := appVersion()
	switch {
	case v == "":
		return "ghui runs from source; git pull to update it."
	case w.updateAvailable() != "":
		return "ghui " + v + " is installed; " + w.updateAvailable() + " is available."
	case w.update.err != "":
		return "ghui " + v + ". The last check failed: " + w.update.err
	}
	return "ghui " + v + ", from github.com/" + releasesRepo + "."
}

// updateButton checks for a new version, or installs the one found.
func (w *Workspace) updateButton(c *ui.Context) {
	u := w.update
	available := w.updateAvailable()
	switch {
	case u.installing:
		button(c, "Updating…", neutralButton, true).Shrink(0)
	case available != "":
		button(c, "Update to "+available, primaryButton, false).Shrink(0).OnClick(w.installUpdate)
	case u.checking:
		button(c, "Checking…", neutralButton, true).Shrink(0)
	default:
		button(c, "Check for Updates", neutralButton, appVersion() == "").Shrink(0).OnClick(func() { w.checkForUpdates(true) })
	}
}

// updateBanner tells, over the sidebar's footer, that a new version is
// out, with the button that installs it.
func (w *Workspace) updateBanner(c *ui.Context, pal *palette) {
	available := w.updateAvailable()
	if available == "" {
		return
	}
	ui.Row(c).Margin(0, 10, 6, 10).Padding(8, 8, 8, 12).Gap(8).Radius(10).AlignItems(ui.Center).
		Background(pal.card).Border(1, pal.divider).Children(func() {
		ui.Text(c, "ghui "+available+" is out").FontSize(12.5).FontWeight(550).TextColor(pal.text).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		label := either(w.update.installing, "Updating…", "Update")
		button(c, label, primaryButton, w.update.installing).Height(26).Padding(0, 10).FontSize(12.5).Shrink(0).OnClick(w.installUpdate)
	})
}
