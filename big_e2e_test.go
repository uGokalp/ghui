package main

import (
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"
)

func TestLargePullRequestDiff(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip()
	}
	s := time.Now()
	text, err := fetchPullRequestDiff(nil, Repository{"vlang", "v"}, 31629)
	if err != nil {
		t.Fatal(err)
	}
	files, err := editor.ParsePatch(text)
	if err != nil {
		t.Fatal(err)
	}
	added, binary := 0, 0
	for _, p := range files {
		f := newDiffFile(p)
		added += f.added
		if f.binary() {
			binary++
		}
	}
	t.Logf("%d files, +%d, %d without text, in %v", len(files), added, binary, time.Since(s))
}
