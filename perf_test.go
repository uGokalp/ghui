package main

import (
	"os"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// TestDiffScrollPerf scrolls through a large live pull request and reports
// the slowest frames: PERF=31692 go test -run DiffScrollPerf -v
func TestDiffScrollPerf(t *testing.T) {
	number, _ := strconv.Atoi(os.Getenv("PERF"))
	if number == 0 {
		t.Skip()
	}
	a, _ := testApp(t, KindPRs)
	a.activeIssue = number
	text, err := fetchPullRequestDiff(nil, a.repo, number)
	if err != nil {
		t.Fatal(err)
	}
	files, err := editor.ParsePatch(text)
	if err != nil {
		t.Fatal(err)
	}
	a.setDiffFiles(files)
	a.diffVisible, a.diffLoaded, a.diffFor = true, true, number
	var build time.Duration
	tt := newTester(func() {
		s := time.Now()
		a.view()
		build += time.Since(s)
	}, 1440, 860)
	start := time.Now()
	tt.Frame()
	t.Logf("first frame %v, %d files", time.Since(start), len(files))
	type frame struct {
		i     int
		d     time.Duration
		build time.Duration
		file  int
	}
	var frames []frame
	step := float32(-150)
	tt.Scroll(ui.Point{X: 800, Y: 500}, 0, step)
	tt.Frame()
	if first, _ := a.diffList.Visible(); first == 0 {
		step = -step
		tt.Scroll(ui.Point{X: 800, Y: 500}, 0, step)
		tt.Frame()
	}
	first, last := a.diffList.Visible()
	t.Logf("after one scroll: rows %d-%d", first, last)
	for i := range 4000 {
		build = 0
		s := time.Now()
		tt.Scroll(ui.Point{X: 800, Y: 500}, 0, step)
		tt.Frame()
		frames = append(frames, frame{i, time.Since(s), build, a.currentFile()})
		if a.diffList.AtEnd() {
			break
		}
		tt.Advance(16 * time.Millisecond)
	}
	var total, built time.Duration
	for _, f := range frames {
		total += f.d
		built += f.build
	}
	n := time.Duration(len(frames))
	t.Logf("%d frames to the end", len(frames))
	sort.Slice(frames, func(i, j int) bool { return frames[i].build > frames[j].build })
	t.Logf("build mean %v, p95 %v, worst %v", built/n, frames[len(frames)/20].build, frames[0].build)
	t.Logf("frame mean %v, with the headless software rasterizer", total/n)
	for _, f := range frames[:12] {
		t.Logf("frame %d: %v (build %v) at file %d %s (+%d)", f.i, f.d, f.build, f.file, a.diffFiles[f.file].name, a.diffFiles[f.file].added)
	}
}
