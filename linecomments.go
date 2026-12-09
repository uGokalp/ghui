package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// patchLines are the files' lines (from 1) of a patch's sides, by the
// viewer's lines (from 0), which run through the hunks one after another.
type patchLines struct{ old, new []int }

func linesOf(p editor.FilePatch) patchLines {
	oldCap, newCap := 0, 0
	for _, h := range p.Hunks {
		oldCap += h.OldLines
		newCap += h.NewLines
	}
	pl := patchLines{
		old: make([]int, 0, oldCap),
		new: make([]int, 0, newCap),
	}
	for _, h := range p.Hunks {
		o, n := h.OldStart, h.NewStart
		for _, l := range h.Lines {
			if l == "" || l[0] == '\\' {
				continue
			}
			if l[0] != '+' {
				pl.old = append(pl.old, o)
				o++
			}
			if l[0] != '-' {
				pl.new = append(pl.new, n)
				n++
			}
		}
	}
	return pl
}

func (pl patchLines) side(s editor.DiffSide) []int {
	return either(s == editor.DiffOld, pl.old, pl.new)
}

// fileLine is the file's line of the viewer's line of a side, 0 if none.
func (pl patchLines) fileLine(s editor.DiffSide, line int) int {
	lines := pl.side(s)
	if line < 0 || line >= len(lines) {
		return 0
	}
	return lines[line]
}

// viewerLine is the viewer's line showing the file's line of a side, -1 if
// the patch leaves it out.
func (pl patchLines) viewerLine(s editor.DiffSide, line int) int {
	idx, ok := slices.BinarySearch(pl.side(s), line)
	if !ok {
		return -1
	}
	return idx
}

// lineDraft is a comment being written on a line of a file's diff.
type lineDraft struct {
	view string
	file string
	side editor.DiffSide
	line int // the viewer's
	text string
}

func (a *App) openLineDraft(f *diffFile, r editor.DiffLineRange) {
	if a.lineDraft != nil && strings.TrimSpace(a.lineDraft.text) != "" {
		a.toast = "Finish or cancel the comment you are writing first"
		return
	}
	a.lineDraft = &lineDraft{view: f.view, file: f.name, side: r.Side, line: r.End}
	a.focusLineDraft = true
	delete(a.lineCommentOp.errors, a.activeIssue)
}

func (a *App) cancelLineDraft() {
	a.lineDraft = nil
	delete(a.lineCommentOp.errors, a.activeIssue)
}

func (a *App) canPostLineComment() bool {
	d := a.lineDraft
	return d != nil && strings.TrimSpace(d.text) != "" && !a.lineCommentOp.loading && a.detail.Issue.HeadOID != ""
}

func (a *App) startLineComment(f *diffFile) {
	if !a.canPostLineComment() {
		return
	}
	d := *a.lineDraft
	line := f.patchLines().fileLine(d.side, d.line)
	if line == 0 {
		a.lineCommentOp.errors[a.activeIssue] = "That line is not in this pull request's diff."
		return
	}
	repo, number, commit := a.repo, a.activeIssue, a.detail.Issue.HeadOID
	generation := a.lineCommentOp.begin(number)
	a.spawn(func() {
		comment, err := addLineComment(repo, number, commit, d.file, line, d.side, d.text)
		a.post(func() {
			if repo != a.repo || !a.lineCommentOp.finish(generation, number, err) {
				return
			}
			if a.lineDraft != nil && a.lineDraft.view == d.view && a.lineDraft.line == d.line && a.activeIssue == number {
				a.lineDraft = nil
			}
			a.landComment(KindPRs, number, comment)
		})
	})
}

func lineCommentArgs(repo Repository, number int, commit, path string, line int, side editor.DiffSide, body string) ([]string, error) {
	if _, err := parseRepository(repo.String()); err != nil {
		return nil, err
	}
	switch {
	case number <= 0 || commit == "" || path == "" || line <= 0:
		return nil, errors.New("The pull request's head commit is not known yet. Refresh and try again.")
	case strings.TrimSpace(body) == "":
		return nil, errors.New("Write a comment before posting it.")
	}
	return []string{"api", "--hostname", "github.com", "--method", "POST", fmt.Sprintf("repos/%s/pulls/%d/comments", repo, number),
		"-f", "body=" + body, "-f", "commit_id=" + commit, "-f", "path=" + path,
		"-F", "line=" + strconv.Itoa(line), "-f", "side=" + either(side == editor.DiffOld, "LEFT", "RIGHT")}, nil
}

func addLineComment(repo Repository, number int, commit, path string, line int, side editor.DiffSide, body string) (Comment, error) {
	args, err := lineCommentArgs(repo, number, commit, path, line, side, body)
	if err != nil {
		return Comment{}, err
	}
	out, err := runGH(context.Background(), args...)
	if err != nil {
		return Comment{}, err
	}
	return decodeLineComment(out)
}

func decodeLineComment(source string) (Comment, error) {
	var r struct {
		NodeID    string   `json:"node_id"`
		Body      string   `json:"body"`
		CreatedAt string   `json:"created_at"`
		HTMLURL   string   `json:"html_url"`
		Path      string   `json:"path"`
		Line      int      `json:"line"`
		Side      string   `json:"side"`
		User      restUser `json:"user"`
	}
	if err := json.Unmarshal([]byte(source), &r); err != nil {
		return Comment{}, fmt.Errorf("Could not read GitHub’s comment response: %v", err)
	}
	if r.NodeID == "" {
		return Comment{}, restMessage(source, "GitHub did not confirm that the comment was posted.")
	}
	return Comment{ID: r.NodeID, Body: r.Body, CreatedAt: r.CreatedAt, Author: r.User.Login, AuthorAvatar: r.User.AvatarURL, AuthorBot: r.User.bot(),
		Kind: CommentInline, Path: r.Path, Line: r.Line, OldSide: r.Side == "LEFT", URL: r.HTMLURL}, nil
}

type inlineCommentIndex struct {
	commentsID  *Comment
	commentsLen int
	byPath      map[string][]int
	byID        map[string]int
}

func (a *App) inlineIndex() *inlineCommentIndex {
	idx := &a.inlineIdx
	id, n := sliceID(a.detail.Comments), len(a.detail.Comments)
	if idx.commentsID == id && idx.commentsLen == n && (n == 0 || idx.byPath != nil) {
		return idx
	}
	byPath := map[string][]int{}
	byID := map[string]int{}
	for i, cm := range a.detail.Comments {
		if cm.Kind != CommentInline || cm.Outdated {
			continue
		}
		byPath[cm.Path] = append(byPath[cm.Path], i)
		byID[cm.ID] = i
	}
	*idx = inlineCommentIndex{commentsID: id, commentsLen: n, byPath: byPath, byID: byID}
	return idx
}

// lineAnnotations are the comments on a file's lines the diff shows, and
// the one being written, each as high as its text wraps to at width.
func (a *App) lineAnnotations(f *diffFile, width float32) []editor.DiffAnnotation {
	idx := a.inlineIndex()
	indices := idx.byPath[f.name]
	d := a.lineDraft
	hasDraft := d != nil && d.view == f.view
	if len(indices) == 0 && !hasDraft {
		return nil
	}
	textWidth := max(width-lineCommentInset, 200)
	draftErr := hasDraft && a.lineCommentOp.errors[a.activeIssue] != ""
	var draftSide editor.DiffSide
	var draftLine int
	if hasDraft {
		draftSide, draftLine = d.side, d.line
	}
	ac := &f.annCache
	if ac.valid && ac.commentsID == idx.commentsID && ac.commentsLen == idx.commentsLen &&
		ac.width == textWidth && ac.hasDraft == hasDraft && ac.draftSide == draftSide &&
		ac.draftLine == draftLine && ac.draftErr == draftErr {
		return ac.out
	}
	out := ac.out[:0]
	if len(indices) > 0 {
		pl := f.patchLines()
		for _, ci := range indices {
			cm := a.detail.Comments[ci]
			side := either(cm.OldSide, editor.DiffOld, editor.DiffNew)
			line := pl.viewerLine(side, cm.Line)
			if line < 0 {
				continue
			}
			h := ui.ShapeText(cm.Body, style.FontSize(lineCommentFont), textWidth).Height
			out = append(out, editor.DiffAnnotation{Side: side, Line: line, Height: h + 70, Key: cm.ID})
		}
	}
	if hasDraft {
		height := float32(lineDraftHeight)
		if draftErr {
			height += 44
		}
		out = append(out, editor.DiffAnnotation{Side: draftSide, Line: draftLine, Height: height, Key: lineDraftKey})
	}
	*ac = diffAnnotationCache{
		commentsID:  idx.commentsID,
		commentsLen: idx.commentsLen,
		width:       textWidth,
		hasDraft:    hasDraft,
		draftSide:   draftSide,
		draftLine:   draftLine,
		draftErr:    draftErr,
		valid:       true,
		out:         out,
	}
	return out
}

const (
	lineDraftKey     = "draft"
	lineDraftHeight  = 176
	lineCommentFont  = 13.5
	lineCommentInset = 130 // the gutter, and the card's padding and margins around its text
)

func (a *App) lineAnnotation(f *diffFile, an editor.DiffAnnotation) {
	pal := paletteFor()
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(6, 12, 6, 10)).Children(func() {
		card := ui.Column().Style(style.Grow(1), style.Radius(8), style.BorderWidth(1), style.BorderColor(pal.text.Alpha(0.12)), style.Background(pal.card), style.Padding(10, 12), style.Gap(8), style.Overflow(style.Clip))
		if an.Key == lineDraftKey {
			card.Children(func() {
				on(func() *lineDraft { return a.lineDraft }, func(d *lineDraft) {
					if d != nil {
						a.lineDraftForm(f, d)
					}
				})
			})
			return
		}
		id, _ := an.Key.(string)
		idx := a.inlineIndex()
		if ci, ok := idx.byID[id]; ok && ci < len(a.detail.Comments) {
			cm := a.detail.Comments[ci]
			card.Children(func() { a.lineCommentCard(cm) })
			return
		}
		for _, cm := range a.detail.Comments {
			if cm.ID == id {
				card.Children(func() { a.lineCommentCard(cm) })
				return
			}
		}
	})
}

func (a *App) lineCommentCard(cm Comment) {
	pal := paletteFor()
	ui.Row().Style(style.Gap(7), style.Align(style.Center)).Children(func() {
		a.personAvatar(authorName(cm.Author), cm.AuthorAvatar, 20, "")
		ui.Text(authorName(cm.Author)).Style(style.FontSize(13.5), style.FontWeight(650), style.SingleLine(true), style.NoShrink(true))
		if cm.AuthorBot {
			outlineBadge("bot")
		}
		ui.Text(live(func() string { return relativeTime(cm.CreatedAt, time.Now()) })).
			Style(style.FontSize(12.5), style.TextColor(pal.textMuted), style.SingleLine(true)).Tooltip(formatTimestamp(cm.CreatedAt))
		ui.Spacer()
		if cm.URL != "" {
			url := cm.URL
			iconButton(iconExternal, "Open on GitHub").OnClick(func() { openBrowser(url) })
		}
	})
	ui.Text(cm.Body).Style(style.FontSize(lineCommentFont)).Selectable()
}

func (a *App) lineDraftForm(f *diffFile, d *lineDraft) {
	pal := paletteFor()
	posting := func() bool { return a.lineCommentOp.loading }
	line := f.patchLines().fileLine(d.side, d.line)
	ui.Textf("Comment on line %s%d", either(d.side == editor.DiffOld, "L", "R"), line).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(pal.textMuted))
	text := bindText(&d.text)
	area := ui.TextArea(text).Lines(3, 3).
		Placeholder("Leave a comment on this line").OnTextKey(func(k ui.TextKey) bool {
		switch {
		case k.Key == ui.KeyEnter && k.Mods == ui.Cmd:
			d.text = k.Text()
			a.startLineComment(f)
			return true
		case k.Key == ui.KeyEscape:
			a.cancelLineDraft()
			return true
		}
		return false
	})
	area.Style(style.FontSize(14)).Disabled(live(posting)).Label("Line comment").Ref(&a.lineDraftHandle)
	ui.Watch(live(func() bool { return a.focusLineDraft }), func(focus, _ bool) {
		if focus {
			act(func() { a.focusLineDraft = false })
			area.AutoFocus()
		}
	})
	ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
		ui.Text("⌘↩ to comment · Esc to cancel").Style(style.FontSize(12.5), style.TextColor(pal.textMuted))
		ui.Spacer()
		button("Cancel", neutralButton, posting).OnClick(a.cancelLineDraft)
		button(live(func() string { return either(posting(), "Commenting…", "Comment") }), primaryButton, func() bool { return !a.canPostLineComment() }).
			Tooltip("Post this comment on GitHub (⌘↩)").OnClick(func() { a.startLineComment(f) })
	})
	failure := func() string { return a.lineCommentOp.errors[a.activeIssue] }
	when(func() bool { return failure() != "" }, func() {
		notice(live(func() string { return "Comment was not posted: " + failure() }))
	})
}
