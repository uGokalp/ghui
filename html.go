package main

import (
	"html"
	"regexp"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	xhtml "golang.org/x/net/html"
)

// GitHub renders the HTML people and bots write in Markdown; the Markdown
// view shows an HTML block as its source. So the HTML of a discussion
// becomes Markdown before it shows: <details> a fenced block of its own
// that detailsBlock folds, and the rest its Markdown equivalent.

const (
	detailsLanguage     = "ghui-details"
	openDetailsLanguage = "ghui-details-open"
)

var (
	detailsTag = regexp.MustCompile(`(?i)<(/?)details(\s[^>]*)?>`)
	summaryTag = regexp.MustCompile(`(?is)<summary(?:\s[^>]*)?>(.*?)</summary>`)
	anyTag     = regexp.MustCompile(`(?s)<[^>]*>`)
	tildeRun   = regexp.MustCompile("(?m)^ {0,3}~{3,}")
	htmlTags   = regexp.MustCompile(`(?i)</?(p|div|a|img|ul|ol|li|h[1-6]|table|thead|tbody|tr|td|th|br|hr|picture|source|center|summary|details|blockquote|pre|span)\b`)
)

// fencedRanges are the byte ranges of body's fenced code blocks.
func fencedRanges(body string) [][2]int {
	var out [][2]int
	fence, start := "", 0
	for pos := 0; pos < len(body); {
		end := strings.IndexByte(body[pos:], '\n')
		if end < 0 {
			end = len(body)
		} else {
			end += pos + 1
		}
		trimmed := strings.TrimLeft(body[pos:end], " ")
		switch {
		case fence != "" && strings.HasPrefix(trimmed, fence):
			out = append(out, [2]int{start, end})
			fence = ""
		case fence == "" && (strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~")):
			fence, start = trimmed[:3], pos
		}
		pos = end
	}
	if fence != "" {
		out = append(out, [2]int{start, len(body)})
	}
	return out
}

func inRanges(ranges [][2]int, i int) bool {
	for _, r := range ranges {
		if i >= r[0] && i < r[1] {
			return true
		}
	}
	return false
}

// foldDetails makes each outermost <details> outside code a fenced block
// of detailsLanguage, its summary the info string and its content, folded
// in turn, the code. One left open stays as it is.
func foldDetails(body string) string {
	if !containsFold(body, "<details") {
		return body
	}
	code := fencedRanges(body)
	var out strings.Builder
	depth, start, last := 0, 0, 0
	open := false
	for _, m := range detailsTag.FindAllStringSubmatchIndex(body, -1) {
		if inRanges(code, m[0]) {
			continue
		}
		closing := m[3] > m[2]
		switch {
		case !closing && depth == 0:
			start, open = m[0], m[4] >= 0 && containsFold(body[m[4]:m[5]], "open")
			depth = 1
		case !closing:
			depth++
		case depth == 1:
			depth = 0
			out.WriteString(body[last:start])
			out.WriteString(detailsFence(body[start:m[1]], open))
			last = m[1]
		case depth > 1:
			depth--
		}
	}
	out.WriteString(body[last:])
	return out.String()
}

// detailsFence is the fenced block of one <details>…</details>.
func detailsFence(element string, open bool) string {
	inner := element[strings.IndexByte(element, '>')+1 : strings.LastIndex(element, "<")]
	summary := "Details"
	if m := summaryTag.FindStringSubmatchIndex(inner); m != nil && !inRanges(fencedRanges(inner), m[0]) {
		if s := strings.Join(strings.Fields(html.UnescapeString(anyTag.ReplaceAllString(inner[m[2]:m[3]], ""))), " "); s != "" {
			summary = s
		}
		inner = inner[:m[0]] + inner[m[1]:]
	}
	inner = strings.Trim(foldDetails(inner), "\n")
	fence := 3
	for _, run := range tildeRun.FindAllString(inner, -1) {
		fence = max(fence, len(strings.TrimLeft(run, " "))+1)
	}
	tildes := strings.Repeat("~", fence)
	return "\n\n" + tildes + either(open, openDetailsLanguage, detailsLanguage) + " " + summary + "\n" + inner + "\n" + tildes + "\n\n"
}

// htmlToMarkdown writes the HTML in text, Markdown outside code, as
// Markdown: links, images, lists, headings, paragraphs and tables. Tags
// of formatting stay, for the view applies them; others show as written.
func htmlToMarkdown(text string) string {
	if !htmlTags.MatchString(text) {
		return text
	}
	masked, spans := maskCodeSpans(text)
	h := &htmlWriter{}
	z := xhtml.NewTokenizer(strings.NewReader(masked))
	for {
		tt := z.Next()
		if tt == xhtml.ErrorToken {
			break
		}
		raw := string(z.Raw())
		switch tt {
		case xhtml.TextToken:
			h.text(raw)
		case xhtml.StartTagToken, xhtml.SelfClosingTagToken:
			name, _ := z.TagName()
			attrs := map[string]string{}
			for {
				k, v, more := z.TagAttr()
				attrs[string(k)] = string(v)
				if !more {
					break
				}
			}
			h.start(string(name), attrs, raw)
		case xhtml.EndTagToken:
			name, _ := z.TagName()
			h.end(string(name), raw)
		default:
			h.write(raw)
		}
	}
	out := h.finish()
	for i, s := range spans {
		out = strings.Replace(out, codeSpanMark(i), s, 1)
	}
	return out
}

// maskCodeSpans puts marks in place of text's code spans, whose tags are
// code, and returns them.
func maskCodeSpans(text string) (string, []string) {
	if strings.IndexByte(text, '`') < 0 {
		return text, nil
	}
	var out strings.Builder
	var spans []string
	for i := 0; i < len(text); {
		if text[i] != '`' {
			out.WriteByte(text[i])
			i++
			continue
		}
		n := 0
		for i+n < len(text) && text[i+n] == '`' {
			n++
		}
		run := text[i : i+n]
		end := -1
		for j := i + n; j < len(text); {
			k := strings.Index(text[j:], run)
			if k < 0 {
				break
			}
			k += j
			if (k+n == len(text) || text[k+n] != '`') && text[k-1] != '`' {
				end = k + n
				break
			}
			j = k + n
		}
		if end < 0 {
			out.WriteString(run)
			i += n
			continue
		}
		out.WriteString(codeSpanMark(len(spans)))
		spans = append(spans, text[i:end])
		i = end
	}
	return out.String(), spans
}

func codeSpanMark(i int) string { return "\x00" + itoa(i) + "\x00" }

type htmlList struct {
	ordered bool
	n       int
}

type htmlWriter struct {
	out   strings.Builder
	lists []htmlList
	links []string
	// inline counts the elements open whose content is one line: links,
	// headings, summaries; item the list items open.
	inline int
	item   int
	pre    int
	table  [][]string
	inCell bool
	cell   strings.Builder
}

func (h *htmlWriter) w() *strings.Builder {
	if h.inCell {
		return &h.cell
	}
	return &h.out
}

func (h *htmlWriter) write(s string) { h.w().WriteString(s) }

func (h *htmlWriter) text(raw string) {
	switch {
	case h.pre > 0:
		h.write(html.UnescapeString(raw))
	case h.inline > 0 || h.item > 0 || h.inCell || len(h.table) > 0:
		if strings.TrimSpace(raw) == "" {
			if raw != "" && !strings.HasSuffix(h.w().String(), " ") {
				h.write(" ")
			}
			return
		}
		h.write(collapseSpace(raw))
	case len(h.lists) > 0 && strings.TrimSpace(raw) == "":
	default:
		h.write(raw)
	}
}

func collapseSpace(s string) string {
	lead := s != "" && strings.ContainsRune(" \t\n\r", rune(s[0]))
	trail := len(s) > 1 && strings.ContainsRune(" \t\n\r", rune(s[len(s)-1]))
	out := strings.Join(strings.Fields(s), " ")
	if lead {
		out = " " + out
	}
	if trail {
		out += " "
	}
	return out
}

// block ends the line, and the paragraph when para.
func (h *htmlWriter) block(para bool) {
	if h.inline > 0 || h.inCell {
		h.write(" ")
		return
	}
	if len(h.table) > 0 {
		return
	}
	s := h.out.String()
	trimmed := strings.TrimRight(s, " \t")
	if trimmed == "" {
		return
	}
	h.out.Reset()
	h.out.WriteString(trimmed)
	want := either(para && len(h.lists) == 0, "\n\n", "\n")
	switch {
	case strings.HasSuffix(trimmed, want):
	case strings.HasSuffix(trimmed, "\n") && want == "\n\n":
		h.out.WriteString("\n")
	default:
		h.out.WriteString(want)
	}
}

func (h *htmlWriter) atLineStart() bool {
	s := h.w().String()
	return s == "" || strings.HasSuffix(strings.TrimRight(s, " \t"), "\n")
}

func (h *htmlWriter) start(name string, attrs map[string]string, raw string) {
	switch name {
	case "a":
		href := attrs["href"]
		h.links = append(h.links, href)
		if href != "" {
			h.inline++
			h.write("[")
		}
	case "img":
		if src := attrs["src"]; src != "" {
			h.write("![" + bracketRemover.Replace(attrs["alt"]) + "](" + markdownURL(src) + ")")
		}
	case "ul", "ol":
		h.block(len(h.lists) == 0)
		h.lists = append(h.lists, htmlList{ordered: name == "ol"})
	case "li":
		h.block(false)
		h.item++
		if len(h.lists) == 0 {
			h.write("- ")
			return
		}
		l := &h.lists[len(h.lists)-1]
		l.n++
		h.write(strings.Repeat("  ", len(h.lists)-1) + either(l.ordered, itoa(l.n)+". ", "- "))
	case "p", "div", "center", "details", "blockquote", "section":
		h.block(true)
	case "summary":
		h.block(true)
		h.write("**")
		h.inline++
	case "h1", "h2", "h3", "h4", "h5", "h6":
		h.block(true)
		h.write(strings.Repeat("#", int(name[1]-'0')) + " ")
		h.inline++
	case "hr":
		h.block(true)
		h.write("---\n\n")
	case "br":
		if h.inline > 0 || h.item > 0 || h.inCell || !h.atLineStart() {
			h.write(either(h.inline > 0 || h.item > 0 || h.inCell, " ", "<br>"))
		}
	case "pre":
		h.block(true)
		h.write("```\n")
		h.pre++
	case "code":
		if h.pre == 0 {
			h.write(raw)
		}
	case "table":
		h.block(true)
		h.table = [][]string{}
	case "tr":
		if h.table != nil {
			h.table = append(h.table, nil)
		}
	case "td", "th":
		if h.table != nil {
			h.inCell = true
			h.cell.Reset()
		}
	case "thead", "tbody", "tfoot", "picture", "source", "span", "colgroup", "col":
	default:
		h.write(raw)
	}
}

func (h *htmlWriter) end(name, raw string) {
	switch name {
	case "a":
		if len(h.links) == 0 {
			return
		}
		href := h.links[len(h.links)-1]
		h.links = h.links[:len(h.links)-1]
		if href != "" {
			h.inline--
			h.write("](" + markdownURL(href) + ")")
		}
	case "ul", "ol":
		if len(h.lists) > 0 {
			h.lists = h.lists[:len(h.lists)-1]
		}
		h.block(len(h.lists) == 0)
	case "li":
		h.item = max(h.item-1, 0)
	case "p", "div", "center", "details", "blockquote", "section":
		h.block(true)
	case "summary":
		h.write("**")
		h.inline = max(h.inline-1, 0)
		h.block(true)
	case "h1", "h2", "h3", "h4", "h5", "h6":
		h.inline = max(h.inline-1, 0)
		h.block(true)
	case "pre":
		if h.pre > 0 {
			h.pre--
			if !strings.HasSuffix(h.out.String(), "\n") {
				h.write("\n")
			}
			h.write("```")
			h.block(true)
		}
	case "code":
		if h.pre == 0 {
			h.write(raw)
		}
	case "td", "th":
		if h.inCell && len(h.table) > 0 {
			row := &h.table[len(h.table)-1]
			*row = append(*row, strings.ReplaceAll(strings.TrimSpace(h.cell.String()), "|", `\|`))
		}
		h.inCell = false
	case "table":
		rows := h.table
		h.table = nil
		h.writeTable(rows)
	case "tr", "thead", "tbody", "tfoot", "picture", "source", "span", "colgroup", "col", "img", "br", "hr":
	default:
		h.write(raw)
	}
}

func (h *htmlWriter) writeTable(rows [][]string) {
	cols := 0
	for _, r := range rows {
		cols = max(cols, len(r))
	}
	if cols == 0 {
		return
	}
	line := func(cells []string) {
		h.out.WriteString("|")
		for i := range cols {
			cell := ""
			if i < len(cells) {
				cell = cells[i]
			}
			h.out.WriteString(" " + cell + " |")
		}
		h.out.WriteString("\n")
	}
	for i, r := range rows {
		if r == nil {
			continue
		}
		line(r)
		if i == 0 {
			line(slicesRepeat("---", cols))
		}
	}
	h.out.WriteString("\n")
}

func slicesRepeat(s string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = s
	}
	return out
}

func (h *htmlWriter) finish() string {
	if h.inCell {
		h.end("td", "")
	}
	if h.table != nil {
		h.end("table", "")
	}
	return h.out.String()
}

func markdownURL(u string) string {
	return strings.NewReplacer(" ", "%20", "(", "%28", ")", "%29").Replace(u)
}

// detailsBlock is a <details>: its summary, which a click unfolds into
// its content.
func (a *App) detailsBlock(b *markdown.CodeBlockView) {
	pal := paletteFor()
	summary := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(b.Info, openDetailsLanguage), detailsLanguage))
	open := ui.NewSignal(b.Language == openDetailsLanguage)
	ui.Column().Style(style.AlignSelf(style.Stretch), style.Gap(6)).Children(func() {
		head := ui.ButtonBase().Style(style.Gap(6), style.Align(style.Center), style.Justify(style.Start), style.Padding(2, 0), style.Cursor(style.CursorPointer)).
			Label(summary).Role(ui.RoleButton).Group()
		head.OnClick(func() { open.Set(!open.Peek()) })
		head.Children(func() {
			ui.Icon(iconChevron).Style(style.Width(14), style.Height(14), style.TextColor(pal.textMuted), style.NoShrink(true),
				style.Rotate(func() float32 { return either(open.Get(), float32(90), 0) }),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond}, Pose: true}))
			ui.Text(summary).Style(style.FontSize(discussionFontSize), style.FontWeight(550), style.GroupHover(style.FontWeight(600)), style.TextColor(pal.text))
		})
		ui.Show(open, func() {
			ui.Column().Style(style.Padding(0, 0, 0, 20)).Children(func() {
				markdown.View(func() string { return a.linkedMarkdown(b.Code()) }, a.markdownOptions())
			})
		})
	})
}
