package markdown

import (
	"bytes"
	"image"
	"image/png"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func pngOf(w, h int) []byte {
	var data bytes.Buffer
	png.Encode(&data, image.NewRGBA(image.Rect(0, 0, w, h)))
	return data.Bytes()
}

func waitFor(tt *ui.Tester, name string, w float32) ui.Rect {
	for range 200 {
		tt.Frame()
		if found, ok := tt.Find(name); ok && found.W == w {
			return found
		}
		time.Sleep(5 * time.Millisecond)
	}
	r, _ := tt.Find(name)
	return r
}

func TestTableCellOfImagesShowsThem(t *testing.T) {
	data := pngOf(240, 30)
	o := &Options{LoadImage: func(string) (ui.ImageSource, error) { return ui.DecodeImage(data) }}
	tt := ui.NewTester(func() { View("| Before |\n|---|\n| ![pic](https://example.com/a.png) |\n", o) }, 600, 400)
	if r := waitFor(tt, "pic", 240); r.W != 240 || r.H < 29.9 || r.H > 30.1 {
		t.Errorf("the image shows at %+v; texts %q", r, tt.Texts())
	}
	if tt.HasText("[pic]") {
		t.Error("a cell of images alone should not write them as text")
	}
}

func TestLinkedImagesShowSideBySide(t *testing.T) {
	data := pngOf(40, 20)
	var followed string
	o := &Options{LoadImage: func(string) (ui.ImageSource, error) { return ui.DecodeImage(data) },
		OnLink: func(dest string) { followed = dest }}
	tt := ui.NewTester(func() {
		View("[![one](https://example.com/1.png)](https://example.com/a) [![two](https://example.com/2.png)](https://example.com/b)\n", o)
	}, 600, 400)
	one, two := waitFor(tt, "one", 40), waitFor(tt, "two", 40)
	if one.W != 40 || two.W != 40 || one.Y != two.Y || two.X <= one.X {
		t.Fatalf("one %+v, two %+v; texts %q", one, two, tt.Texts())
	}
	tt.Click("two")
	if followed != "https://example.com/b" {
		t.Errorf("followed %q", followed)
	}
}
