package markdown

import (
	"bytes"
	"image"
	"image/png"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestTableCellOfImagesShowsThem(t *testing.T) {
	var data bytes.Buffer
	png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 40, 30)))
	o := &Options{LoadImage: func(string) (ui.ImageSource, error) { return ui.DecodeImage(data.Bytes()) }}
	tt := ui.NewTester(func(c *ui.Context) { View(c, "| Before |\n|---|\n| ![pic](https://example.com/a.png) |\n", o) }, 600, 400)
	var r ui.Rect
	for range 100 {
		tt.Frame()
		if found, ok := tt.Find("pic"); ok && found.W == 40 {
			r = found
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if r.W != 40 || r.H < 29.9 || r.H > 30.1 {
		t.Errorf("the image shows at %+v; texts %q", r, tt.Texts())
	}
	if tt.HasText("[pic]") {
		t.Error("a cell of images alone should not write them as text")
	}
}
