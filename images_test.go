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
	want := repositoryFile{Repository{"octocat", "hello-world"}, []string{"pr-shots", "issue-150", "a.jpg"}}
	for _, address := range []string{
		"https://github.com/octocat/hello-world/blob/pr-shots/issue-150/a.jpg?raw=true",
		"https://github.com/octocat/hello-world/raw/pr-shots/issue-150/a.jpg",
		"https://raw.githubusercontent.com/octocat/hello-world/pr-shots/issue-150/a.jpg",
	} {
		got, ok := parseRepositoryFile(address)
		if !ok || got.repo != want.repo || !slices.Equal(got.refAndPath, want.refAndPath) {
			t.Errorf("parseRepositoryFile(%q) = %+v, %v", address, got, ok)
		}
	}
	for _, address := range []string{
		"https://github.com/octocat/hello-world/blob/pr-shots/a.jpg",
		"https://github.com/user-attachments/assets/0f1e2d3c",
		"https://example.com/octocat/hello-world/raw/main/a.jpg",
		"http://raw.githubusercontent.com/octocat/hello-world/main/a.jpg",
		"https://raw.githubusercontent.com/octocat/hello-world/main/../secret",
	} {
		if got, ok := parseRepositoryFile(address); ok {
			t.Errorf("parseRepositoryFile(%q) = %+v", address, got)
		}
	}
}

func TestIsAttachment(t *testing.T) {
	if !isAttachment("https://github.com/user-attachments/assets/b92c83c1-3440-43ef-8b16-b9ee8e577c34") {
		t.Error("an upload should be an attachment")
	}
	for _, address := range []string{
		"http://github.com/user-attachments/assets/b92c83c1",
		"https://evil.com/user-attachments/assets/b92c83c1",
		"https://github.com/user-attachments/assets/",
		"https://github.com/user-attachments/assets/b92c83c1/../../repos",
		"https://github.com/user-attachments/assets/b92c83c1?x=1",
		"https://user@github.com/user-attachments/assets/b92c83c1",
	} {
		if isAttachment(address) {
			t.Errorf("isAttachment(%q)", address)
		}
	}
}

func TestAttachmentLoadsThroughGH(t *testing.T) {
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	address := "https://github.com/user-attachments/assets/b92c83c1"
	f := &fakeGH{responses: map[string]string{address: data.String()}}
	f.install(t)
	if _, err := loadImage(address); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 || !slices.Equal(f.calls[0], []string{"api", address}) {
		t.Errorf("gh calls %v", f.calls)
	}
}

func TestPrivateRepositoryImageLoadsThroughGH(t *testing.T) {
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	f := &fakeGH{responses: map[string]string{"contents/a.png?ref=feature%2Fshots": data.String()}}
	f.install(t)
	img, err := loadImage("https://github.com/octocat/hello-world/blob/feature/shots/a.png?raw=true")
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
