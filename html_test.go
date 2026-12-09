package main

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestFoldDetails(t *testing.T) {
	in := "Before\n<details>\n<summary>Release <b>notes</b></summary>\n\n```html\n<details>kept</details>\n```\n<details open><summary>Inner</summary>\nx\n</details>\n</details>\nAfter `<details>` stays"
	got := foldDetails(in)
	want := "Before\n\n\n~~~~" + detailsLanguage + " Release notes\n```html\n<details>kept</details>\n```\n\n\n~~~" + openDetailsLanguage + " Inner\nx\n~~~\n~~~~\n\n\nAfter `<details>` stays"
	if got != want {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
	if s := "<details><summary>Open</summary> never closed"; foldDetails(s) != s {
		t.Error("an unclosed <details> should stay")
	}
}

func TestHTMLToMarkdown(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`<ul>
<li><a href="https://github.com/o/r/commit/abc"><code>abc</code></a> fix: a thing</li>
<li>See full diff in <a href="https://github.com/o/r/compare/a...b">compare view</a></li>
</ul>`, "- [<code>abc</code>](https://github.com/o/r/commit/abc) fix: a thing\n- See full diff in [compare view](https://github.com/o/r/compare/a...b)\n\n"},
		{`<p align="center"><a href="https://x.y"><img src="https://x.y/logo.png" alt="Logo [1]" width="200"></a></p>`, "[![Logo 1](https://x.y/logo.png)](https://x.y)\n\n"},
		{"<h3>Title</h3>\nText", "### Title\n\n\nText"},
		{"<table><tr><th>A</th><th>B</th></tr><tr><td>1 | 2</td><td><img src=\"i.png\"></td></tr></table>", "| A | B |\n| --- | --- |\n| 1 \\| 2 | ![](i.png) |\n\n"},
		{"Use `<ul>` and `<a href=\"x\">` here", "Use `<ul>` and `<a href=\"x\">` here"},
		{"A List<String> of <b>bold</b><br>lines", "A List<String> of <b>bold</b><br>lines"},
		{"<ol><li>one<ul><li>inner</li></ul></li><li>two</li></ol>", "1. one\n  - inner\n2. two\n\n"},
		{"<pre>a &lt; b\n</pre>", "```\na < b\n```\n\n"},
	} {
		if got := htmlToMarkdown(c.in); got != c.want {
			t.Errorf("htmlToMarkdown(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
	}
}

func TestDecodeImageUnwrapsAnSVGsPicture(t *testing.T) {
	var buf bytes.Buffer
	png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 90, 40)))
	svg := `<svg width="45" height="20" viewBox="0 0 90 40" xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><image width="90" height="40" xlink:href="data:image/png;base64,` +
		base64.StdEncoding.EncodeToString(buf.Bytes()) + `"/></svg>`
	src, err := decodeImage([]byte(svg))
	if err != nil {
		t.Fatal(err)
	}
	b, ok := src.(*ui.Bitmap)
	if w, h := b.Size(); !ok || w != 45 || h != 20 {
		t.Errorf("decoded %T %v×%v", src, w, h)
	}
	if _, err := decodeImage([]byte(`<svg width="10" height="10" xmlns="http://www.w3.org/2000/svg"><rect width="10" height="10"/></svg>`)); err != nil {
		t.Errorf("a plain SVG: %v", err)
	}
}
