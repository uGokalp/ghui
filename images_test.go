package main

import (
	"bytes"
	"image"
	"image/png"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestParseRepositoryFile(t *testing.T) {
	want := repositoryFile{Repository{"uGokalp", "zombieroad"}, []string{"pr-shots", "ZR-150", "a.jpg"}}
	for _, address := range []string{
		"https://github.com/uGokalp/zombieroad/blob/pr-shots/ZR-150/a.jpg?raw=true",
		"https://github.com/uGokalp/zombieroad/raw/pr-shots/ZR-150/a.jpg",
		"https://raw.githubusercontent.com/uGokalp/zombieroad/pr-shots/ZR-150/a.jpg",
	} {
		got, ok := parseRepositoryFile(address)
		if !ok || got.repo != want.repo || !slices.Equal(got.refAndPath, want.refAndPath) {
			t.Errorf("parseRepositoryFile(%q) = %+v, %v", address, got, ok)
		}
	}
	for _, address := range []string{
		"https://github.com/uGokalp/zombieroad/blob/pr-shots/a.jpg",
		"https://github.com/user-attachments/assets/0f1e2d3c",
		"https://example.com/uGokalp/zombieroad/raw/main/a.jpg",
		"http://raw.githubusercontent.com/uGokalp/zombieroad/main/a.jpg",
		"https://raw.githubusercontent.com/uGokalp/zombieroad/main/../secret",
	} {
		if got, ok := parseRepositoryFile(address); ok {
			t.Errorf("parseRepositoryFile(%q) = %+v", address, got)
		}
	}
}

func TestPrivateRepositoryImageLoadsThroughGH(t *testing.T) {
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	f := &fakeGH{responses: map[string]string{"contents/a.png?ref=feature%2Fshots": data.String()}}
	f.install(t)
	img, err := loadImage("https://github.com/uGokalp/zombieroad/blob/feature/shots/a.png?raw=true")
	if err != nil {
		t.Fatal(err)
	}
	if w, h := ui.ImageSize(img); w != 3 || h != 2 {
		t.Errorf("image is %vx%v", w, h)
	}
	if len(f.calls) != 2 || !strings.Contains(strings.Join(f.calls[0], " "), "contents/shots/a.png?ref=feature") {
		t.Errorf("gh calls %v", f.calls)
	}
}
