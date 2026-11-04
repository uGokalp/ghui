package main

import (
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func filmstrip(t *testing.T, tt *ui.Tester, name string, crop image.Rectangle, frames int, step time.Duration, act func()) {
	var shots []image.Image
	tt.Frame()
	shots = append(shots, tt.Image().SubImage(crop))
	act()
	for range frames {
		tt.Advance(step)
		tt.Frame()
		shots = append(shots, tt.Image().SubImage(crop))
	}
	h := crop.Dy()
	out := image.NewRGBA(image.Rect(0, 0, crop.Dx(), h*len(shots)))
	for i, s := range shots {
		draw.Draw(out, image.Rect(0, i*h, crop.Dx(), (i+1)*h), s, s.Bounds().Min, draw.Src)
	}
	f, _ := os.Create(filepath.Join(os.Getenv("SNAP"), name))
	defer f.Close()
	png.Encode(f, out)
}

func TestAnimFilm(t *testing.T) {
	if os.Getenv("SNAP") == "" {
		t.Skip()
	}
	f := &fakeGH{responses: map[string]string{}}
	f.install(t)
	a, _ := testApp(t, KindPRs)
	page, _ := decodePage(pagePRs)
	a.issues, a.loadedState, a.openCount, a.closedCount = page.Issues, "OPEN", 105, 18181
	tt := ui.NewTester(a.view, 1200, 500)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Advance(time.Second)
	filmstrip(t, tt, "film_open.png", image.Rect(240, 52, 1200, 120), 9, 16*time.Millisecond, func() {
		if err := tt.Click("Fix docs"); err != nil {
			t.Fatal(err)
		}
	})
	a.closeIssue()
	tt.Frame()
	tt.Advance(time.Second)
	filmstrip(t, tt, "film_state.png", image.Rect(240, 8, 760, 52), 12, 16*time.Millisecond, func() {
		if err := tt.Click("Closed"); err != nil {
			t.Fatal(err)
		}
	})
	a.activeIssue = 7
	a.detail = IssueDetail{Issue: Issue{Kind: KindPRs, Number: 7, Title: "Add arm64", State: "OPEN", ChangedFiles: 3, Comments: 2}}
	a.detailLoaded = true
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	bar := image.Rect(240, 8, 1200, 52)
	filmstrip(t, tt, "film_files.png", bar, 12, 16*time.Millisecond, func() {
		if err := tt.Click("Files changed"); err != nil {
			t.Fatal(err)
		}
	})
	tt.Advance(time.Second)
	filmstrip(t, tt, "film_conv.png", bar, 12, 16*time.Millisecond, func() {
		if err := tt.Click("Conversation"); err != nil {
			t.Fatal(err)
		}
	})
	tt.Advance(time.Second)
	tt.Frame()
	body := image.Rect(240, 52, 1200, 140)
	filmstrip(t, tt, "film_body.png", body, 9, 16*time.Millisecond, func() {
		if err := tt.Click("Files changed"); err != nil {
			t.Fatal(err)
		}
	})
	fmt.Println("ok")
}
