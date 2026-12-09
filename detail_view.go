package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"math"
	"net/http"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

var imageClient = &http.Client{Timeout: 20 * time.Second}

// maxRefSegments bounds the tries at telling a ref with slashes from its path.
const maxRefSegments = 4

// loadImage fetches an image of a discussion, as GitHub's pages show them.
// Uploads and files in a repository come through gh, so that a private
// repository's show.
func loadImage(url string) (ui.ImageSource, error) {
	if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
		return nil, fmt.Errorf("unsupported image address")
	}
	if isAttachment(url) {
		out, err := runGHRaw(context.Background(), "api", url)
		if err != nil {
			return nil, err
		}
		return decodeImage([]byte(out))
	}
	if file, ok := parseRepositoryFile(url); ok {
		var err error
		for n := 1; n < len(file.refAndPath) && n <= maxRefSegments; n++ {
			var out string
			if out, err = runGHRaw(context.Background(), file.contentsArgs(n)...); err == nil {
				return decodeImage([]byte(out))
			}
		}
		return nil, err
	}
	resp, err := imageClient.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("image: %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	return decodeImage(data)
}

var (
	svgEmbeddedImage = regexp.MustCompile(`<image\b[^>]*href="data:image/(?:png|jpeg|gif);base64,([A-Za-z0-9+/=\s]+)"`)
	svgSize          = regexp.MustCompile(`<svg\b[^>]*?\swidth="([\d.]+)"[^>]*?\sheight="([\d.]+)"`)
)

// decodeImage decodes a picture, and an SVG that only wraps one, as the
// badges of Mend's, as that picture at the SVG's size: SVGs draw no
// <image>.
func decodeImage(data []byte) (ui.ImageSource, error) {
	if m := svgEmbeddedImage.FindSubmatch(data); m != nil && bytes.Contains(data[:min(len(data), 512)], []byte("<svg")) {
		if raw, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(string(m[1])), "")); err == nil {
			side := 0
			if size := svgSize.FindSubmatch(data); size != nil {
				w, _ := strconv.ParseFloat(string(size[1]), 32)
				h, _ := strconv.ParseFloat(string(size[2]), 32)
				side = int(math.Ceil(max(w, h)))
			}
			if side > 0 {
				if b, err := ui.DecodeBitmapScaled(raw, side); err == nil {
					return b, nil
				}
			}
		}
	}
	return ui.DecodeImage(data)
}

func (a *App) copyText(text string) {
	ui.Current().Clipboard().SetText(text)
	a.toast = "Copied " + ellipsize(text, 60)
}

func ellipsize(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// branchChip is a branch's name in code, as GitHub writes them, which a
// click copies.
func (a *App) branchChip(name string) {
	ui.ButtonBase().Label(name).Tooltip("Copy "+name).
		Style(style.Height(22), style.Padding(0, 7), style.Radius(6), style.Align(style.Center),
			style.Background(style.Palette.Accent.Alpha(0.1)), style.Hover(style.Background(style.Palette.Accent.Alpha(0.2))), eased).
		OnClick(func() { a.copyText(name) }).Children(func() {
		ui.Text(name).Style(style.Font(codeFont), style.FontSize(13), style.TextColor(style.Palette.Accent), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(360))
	})
}

func (a *App) markdownOptions() *markdown.Options {
	if a.md == nil {
		a.md = &markdown.Options{
			OnLink: func(url string) { a.handleLink(url) },
			LinkMenu: func(m *ui.Menu, url string) {
				if strings.HasPrefix(url, "/") {
					url = "https://github.com" + url
				}
				m.Item("Copy Link").OnClick(func() { a.copyText(url) })
				m.Item("Open in Browser").OnClick(func() { openBrowser(url) })
			},
			LoadImage: loadImage,
			WrapCode:  true,
			Theme:     &markdown.Theme{FontSize: discussionFontSize},
			CodeBlock: a.codeBlock,
			Code:      map[string]func(*markdown.CodeBlockView){detailsLanguage: a.detailsBlock, openDetailsLanguage: a.detailsBlock},
		}
	}
	return a.md
}

// linkedMarkdown is discussionMarkdown, remembered: the regular
// expressions are its most expensive part.
func (a *App) linkedMarkdown(body string) string {
	if out, ok := a.markdownCache[body]; ok {
		return out
	}
	if len(a.markdownCache) >= maxCachedMarkdown {
		clear(a.markdownCache)
	}
	out := discussionMarkdown(body, a.repo)
	a.markdownCache[body] = out
	return out
}

// discussionFontSize is the size of a discussion's text, GitHub's 14px
// and a little more, which reads better than the system's 13.
const discussionFontSize = 14.5

// The rows of the detail's list besides the comments, which follow
// detailHeading: one per comment, by its ID.
const (
	detailTop = iota
	detailDescription
	detailHeading
	detailComments
	detailFooter
	detailMerge
	detailForm
)

// detailRow is a row of the conversation, with what it shows: a row is
// made anew as that changes.
type detailRow struct {
	key      string
	kind     int
	head     detailHead
	d        discussion
	foot     detailFoot
	issue    Issue
	expanded bool
}

// detailHead is what the top of the conversation shows.
type detailHead struct {
	issue                                     Issue
	number                                    int
	singular, title, marker                   string
	chatgptError, referenceError, detailError string
	referenceLoading                          bool
	referenceNumber                           int
	labels                                    bool
}

// detailFoot is what the end of the comments shows.
type detailFoot struct {
	comments                       bool
	loaded, total                  int
	hasNext, loading, loadingNotes bool
	commentsLoading, commentsGone  bool
	note                           string
}

// detailRows are the conversation's rows: the header, the description,
// the comments, a note or Load more, the merge box and the form.
func (a *App) detailRows() []detailRow {
	issue := a.detail.Issue
	now := time.Now()
	singular := strings.ToLower(a.kind.Singular())
	title := issue.Title
	if title == "" {
		title = fmt.Sprintf("%s #%d", a.kind.Singular(), a.activeIssue)
	}
	rows := []detailRow{
		{key: "top", kind: detailTop, head: detailHead{issue: issue, number: a.activeIssue, singular: singular, title: title, marker: a.chatgptReviewMarker(issue),
			chatgptError: a.chatgptReviewError, referenceError: a.referenceError, detailError: a.detailError,
			referenceLoading: a.referenceLoading, referenceNumber: a.referenceNumber, labels: len(issue.Labels) > 0 && !a.ws.detailPanel}},
		{key: "description", kind: detailDescription, d: a.descriptionDiscussion(singular)},
		{key: "heading", kind: detailHeading},
	}
	for i, comment := range a.detail.Comments {
		key := comment.ID
		if key == "" {
			key = "#" + strconv.Itoa(i)
		}
		action := comment.action(now)
		rows = append(rows, detailRow{key: key, kind: detailComments, d: discussion{id: comment.ID, author: authorName(comment.Author), avatar: comment.AuthorAvatar, bot: comment.AuthorBot,
			verb: strings.TrimSuffix(action, " "+relativeTime(comment.CreatedAt, now)),
			at:   comment.CreatedAt, url: comment.URL, source: comment.Body, body: comment.displayBody(), reactions: comment.Reactions}})
	}
	if a.detailFooterShown() {
		rows = append(rows, detailRow{key: "footer", kind: detailFooter, foot: detailFoot{
			comments: len(a.detail.Comments) > 0, loaded: len(a.detail.Comments), total: issue.Comments,
			hasNext: a.detail.HasNext, loading: a.detailLoading, loadingNotes: a.detailLoading && (a.detailLoaded || a.detailCommentsLoaded),
			commentsLoading: a.detailCommentsLoading, commentsGone: !a.detailCommentsLoaded}})
	}
	if issue.Kind == KindPRs && issue.State != "" {
		rows = append(rows, detailRow{key: "merge", kind: detailMerge, issue: issue, expanded: a.checksExpanded})
	}
	return append(rows, detailRow{key: "form", kind: detailForm})
}

func (a *App) descriptionDiscussion(singular string) discussion {
	issue := a.detail.Issue
	body := issue.Body
	switch {
	case !a.detailLoaded && a.detailBodyLoading:
		body = "*Loading " + singular + " description…*"
	case !a.detailLoaded:
		body = "*Description could not be loaded.*"
	case strings.TrimSpace(body) == "":
		body = "*No description provided.*"
	}
	return discussion{id: "description", author: authorName(issue.Author), avatar: issue.AuthorAvatar, bot: issue.AuthorBot, verb: "opened",
		at: issue.CreatedAt, url: issue.githubURL(a.repo), source: issue.Body, body: body, reactions: issue.Reactions, association: issue.AuthorAssociation}
}

// detailView is the conversation, one list so that a long discussion builds
// only the cards in view, beside the panel of its people.
func (a *App) detailView() {
	pal := paletteFor()
	ui.Watch(live(func() bool { return a.jumpToComments }), func(jump, _ bool) {
		if jump {
			act(func() { a.jumpToComments = false })
			a.detailList.ScrollTo(detailHeading, style.Start)
		}
	})
	ui.Row().Style(style.Grow(1), style.MinHeight(0), style.Align(style.Stretch)).Children(func() {
		on(func() *place { return a.detailList }, func(p *place) { a.detailThread(p) })
		when(func() bool { return a.ws.detailPanel }, func() {
			ui.Box().Style(style.Width(1), style.NoShrink(true), style.Background(pal.divider))
			a.detailPanel(pal)
		})
	})
}

// maxConversationRows is how many of a conversation's cards are made
// at once, all of them up to it: its cards differ in height so much that
// a list guessing at those it has not made jumps as it makes them.
const maxConversationRows = 400

func (a *App) detailThread(p *place) {
	// The rows change as the conversation does, not as the window scrolls,
	// so that the cards in view are not made again and measured afresh.
	rows := ui.NewMemoFunc(live(a.detailRows), func(x, y []detailRow) bool { return reflect.DeepEqual(x, y) })
	list := ui.List(rows, func(r detailRow) string { return r.key }, func(r detailRow, _ ui.ListRow) {
		ui.Column().Style(style.MaxWidth(1040), style.Margin(0, style.AutoMargin), style.Padding(0, 18), style.Width(style.Fill), style.Gap(14)).Children(func() {
			switch r.kind {
			case detailTop:
				a.detailTop(r.head)
			case detailDescription, detailComments:
				a.discussionCard(r.d)
			case detailFooter:
				a.detailFooter(r.foot)
			case detailMerge:
				a.mergeBox(r.issue, r.expanded)
			case detailForm:
				a.commentForm()
			}
		})
	}).Style(style.Grow(1), style.MinWidth(0), style.Gap(14), style.Padding(16, 0, 32)).
		Overscan(maxConversationRows)
	keepPlace(list, p)
}

// detailFooterShown tells whether the comments end with a note or Load more.
func (a *App) detailFooterShown() bool {
	return len(a.detail.Comments) == 0 && (a.detailCommentsLoading || !a.detailCommentsLoaded) || a.detail.HasNext || a.detailLoading && (a.detailLoaded || a.detailCommentsLoaded)
}

func (a *App) detailTop(h detailHead) {
	issue := h.issue
	if h.chatgptError != "" {
		notice(h.chatgptError)
	}
	if h.referenceLoading {
		ui.Textf("Opening #%d…", h.referenceNumber).Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted))
	}
	if h.referenceError != "" {
		notice(h.referenceError)
	}
	if h.detailError != "" {
		notice("Some " + h.singular + " data could not be loaded. Refresh to try again.\n" + h.detailError)
	}
	ui.RichText(func() {
		ui.Text(h.title + " ")
		ui.Text(fmt.Sprintf("#%d", h.number)).Style(style.FontWeight(300), style.TextColor(style.Palette.TextMuted))
	}).Style(style.FontSize(26), style.FontWeight(500), style.LineHeight(1.25), style.Margin(4, 0, 0, 0)).Selectable().ContextMenu(a.titleMenu(issue))
	ui.Row().Style(style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
		ui.Row().Style(style.Gap(6), style.Height(30), style.Padding(0, 12), style.Radius(15), style.Align(style.Center), style.Background(statusFill(issue)), style.TextColor(style.Hex("#ffffff"))).Children(func() {
			ui.Icon(statusIcon(issue)).Style(style.Width(15), style.Height(15))
			ui.Text(issue.status()).Style(style.FontSize(14), style.FontWeight(600))
		})
		if issue.Kind == KindPRs && issue.BaseRef != "" {
			a.branchLine(issue)
			return
		}
		ui.RichText(func() {
			ui.Text(authorName(issue.Author)).Style(style.FontWeight(600), style.TextColor(style.Palette.Text))
			ui.Text(live(func() string {
				return fmt.Sprintf(" opened this %s %s · %s%s", h.singular, relativeTime(issue.CreatedAt, time.Now()), plural(issue.Comments, "comment"), h.marker)
			}))
		}).Style(style.FontSize(14), style.TextColor(style.Palette.TextMuted), style.Margin(0, 0, 0, 2))
	})
	if h.labels {
		ui.Row().Style(style.Wrap(true), style.Gap(6)).Children(func() {
			for _, l := range issue.Labels {
				labelPill(l)
			}
		})
	}
	ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(paletteFor().divider), style.Margin(2, 0))
}

func (a *App) detailFooter(f detailFoot) {
	if !f.comments {
		switch {
		case f.commentsLoading:
			ui.Text("Loading comments…").Style(style.FontSize(14), style.TextColor(style.Palette.TextMuted))
		case f.commentsGone:
			ui.Text("Comments could not be loaded.").Style(style.FontSize(14), style.TextColor(style.Palette.TextMuted))
		}
	}
	switch {
	case f.hasNext:
		ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
			button(either(f.loading, "Loading…", "Load more comments"), neutralButton, func() bool { return f.loading }).OnClick(func() { a.startDetailFetch(true) })
			ui.Textf("%d of %d comments loaded", f.loaded, f.total).Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted))
		})
	case f.loadingNotes:
		ui.Text(either(f.commentsLoading, "Loading comments…", "Loading description…")).Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted))
	}
}

// statusFill is the fill of a state's pill: its color, deepened in the dark
// so that white reads on it, as GitHub's.
func statusFill(issue Issue) style.Color {
	col := statusColor(issue)
	if paletteFor().dark {
		return mix(col, style.RGB(0, 0, 0), 0.3)
	}
	return col
}

// discussion is the description of an issue or pull request, or a comment
// on it, as its card shows it: what its author did (verb), and when (at).
type discussion struct {
	id, author, avatar, verb, at, url string
	source, body                      string
	association                       string
	bot                               bool
	reactions                         []ReactionGroup
}

func (d discussion) action() string { return d.verb + " " + relativeTime(d.at, time.Now()) }

func (a *App) discussionMenu(m *ui.Menu, d discussion) {
	if d.url != "" {
		m.Item("Copy Link").OnClick(func() { a.copyText(d.url) })
		m.Item("Open on GitHub").OnClick(func() { openBrowser(d.url) })
		m.Separator()
	}
	m.Item("Copy Text").Disabled(strings.TrimSpace(d.source) == "").OnClick(func() { a.copyText(d.source) })
	m.Item("Quote Reply").Disabled(strings.TrimSpace(d.source) == "").OnClick(func() { a.quoteReply(d.source) })
}

// quoteReply quotes text in the comment being written, as GitHub's Quote
// reply does.
func (a *App) quoteReply(text string) {
	quoted := "> " + strings.ReplaceAll(strings.TrimSpace(text), "\n", "\n> ") + "\n\n"
	draft := a.drafts()[a.activeIssue]
	if draft != "" && !strings.HasSuffix(draft, "\n\n") {
		draft = strings.TrimRight(draft, "\n") + "\n\n"
	}
	a.setCommentDraft(a.activeIssue, draft+quoted)
}

func (a *App) discussionCard(d discussion) {
	pal := paletteFor()
	edge := pal.text.Alpha(0.12)
	ui.Column().Style(style.Radius(8), style.BorderWidth(1), style.BorderColor(edge), style.Overflow(style.Clip)).Children(func() {
		head := ui.Row().Style(style.Height(42), style.Padding(0, 8, 0, 10), style.Gap(6), style.Align(style.Center), style.Background(pal.chip),
			style.BorderColor(edge), style.BorderWidth(0, 0, 1, 0)).ContextMenu(func(m *ui.Menu) { a.discussionMenu(m, d) })
		head.Children(func() {
			a.personAvatar(d.author, d.avatar, 24, "")
			ui.Text(d.author).Style(style.FontSize(14.5), style.FontWeight(650), style.SingleLine(true), style.NoShrink(true), style.Margin(0, 0, 0, 2))
			if d.bot {
				outlineBadge("bot")
			}
			action := live(d.action)
			tip := formatTimestamp(d.at)
			fill := style.Of(style.Background(style.Transparent))
			if d.url != "" {
				tip += "\nClick to copy the link"
				fill = style.Of(hoverFill(pal.rowHover), style.Cursor(style.CursorPointer))
			}
			stamp := ui.ButtonBase().Label(action).Tooltip(tip).
				Style(style.Height(24), style.Padding(0, 4), style.Radius(5), style.Align(style.Center), style.Shrink(1), style.MinWidth(0), fill)
			if d.url != "" {
				stamp.OnClick(func() { a.copyText(d.url) })
			}
			stamp.Children(func() {
				ui.Text(action).Style(style.FontSize(13.5), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…"))
			})
			ui.Spacer()
			associationBadge(d.association)
			ui.ButtonBase().Label("Comment actions").Tooltip("Copy link, copy text, quote reply").
				Style(style.Width(28), style.Height(26), style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.TextColor(pal.textMuted), hoverFill(pal.rowHover)).
				Menu(func(m *ui.Menu) { a.discussionMenu(m, d) }).Children(func() { ui.Icon(iconMore).Style(style.Width(16), style.Height(16)) })
		})
		ui.Column().Style(style.Padding(14, 16, 16)).Children(func() {
			markdown.View(a.linkedMarkdown(d.body), a.markdownOptions())
		})
		if len(d.reactions) > 0 {
			reactionRow(d.reactions)
		}
	})
}

var timestampCache = map[string]string{}

// formatTimestamp is a GitHub timestamp in the local time, as GitHub's
// tooltips show it: Nov 4, 2026, 12:52 PM.
func formatTimestamp(at string) string {
	if formatted, ok := timestampCache[at]; ok {
		return formatted
	}
	t, err := parseRFC3339(at)
	if err != nil {
		return at
	}
	formatted := t.Local().Format("Jan 2, 2006, 3:04 PM MST")
	if len(timestampCache) >= 2048 {
		clear(timestampCache)
	}
	timestampCache[at] = formatted
	return formatted
}

var reactionEmoji = map[string]string{"THUMBS_UP": "👍", "THUMBS_DOWN": "👎", "LAUGH": "😄", "HOORAY": "🎉", "CONFUSED": "😕", "HEART": "❤️", "ROCKET": "🚀", "EYES": "👀"}

var reactionNames = map[string]string{"THUMBS_UP": "Thumbs up", "THUMBS_DOWN": "Thumbs down", "LAUGH": "Laugh", "HOORAY": "Hooray", "CONFUSED": "Confused", "HEART": "Heart", "ROCKET": "Rocket", "EYES": "Eyes"}

func (g ReactionGroup) description() string {
	text := reactionNames[g.Content] + ": " + plural(g.Total, "reaction")
	if g.ViewerHasReacted {
		text += " · You reacted"
	}
	if len(g.Users) > 0 {
		users := make([]string, len(g.Users))
		for i, u := range g.Users {
			users[i] = "@" + u
		}
		text += "\n" + strings.Join(users, ", ")
		if remaining := g.Total - len(g.Users); remaining > 0 {
			text += fmt.Sprintf(" and %d other", remaining)
			if remaining != 1 {
				text += "s"
			}
		}
	}
	return text
}

func reactionRow(groups []ReactionGroup) {
	ui.Row().Style(style.Wrap(true), style.Gap(6), style.Padding(0, 14, 10)).Children(func() {
		for _, content := range reactionContents {
			for _, g := range groups {
				if g.Content != content || g.Total <= 0 {
					continue
				}
				background, border, color := style.Palette.Surface, style.Palette.Border, style.Palette.TextMuted
				if g.ViewerHasReacted {
					background, border, color = style.RGBA(9, 105, 218, 0.12), blue, blue
				}
				ui.Textf("%s %d", reactionEmoji[content], g.Total).Style(style.FontSize(13), style.TextColor(color), style.Padding(3, 10), style.Radius(13), style.Background(background), style.BorderWidth(1), style.BorderColor(border)).Tooltip(g.description())
				break
			}
		}
	})
}

func (a *App) commentForm() {
	number := a.activeIssue
	ui.Column().Style(style.Gap(10), style.Margin(8, 0, 0, 0)).Children(func() {
		ui.Text("Add a comment").Style(style.FontSize(16), style.FontWeight(style.Bold))
		draft := ui.NewSignal(a.drafts()[number])
		ui.Watch(draft.Get, func(text, _ string) {
			if a.drafts()[number] != text {
				act(func() { a.setCommentDraft(number, text) })
			}
		})
		ui.Watch(live(func() string { return a.drafts()[number] }), func(text, _ string) { draft.Set(text) })
		area := ui.TextArea(draft).Lines(5, 16).Placeholder("Use Markdown to format your comment").
			OnTextKey(func(k ui.TextKey) bool {
				if k.Key == ui.KeyEnter && k.Mods == ui.Cmd {
					a.setCommentDraft(number, k.Text())
					a.startAddComment()
					return true
				}
				return false
			})
		area.Style(style.FontSize(discussionFontSize)).Disabled(live(a.postingComment)).Label("Comment").Ref(&a.commentHandle)
		ui.Watch(live(func() bool { return a.focusCommentBox }), func(focus, _ bool) {
			if focus {
				act(func() { a.focusCommentBox = false })
				area.AutoFocus()
			}
		})
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text("Markdown is supported · ⌘↩ to comment").Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted))
			ui.Spacer()
			a.closeButton()
			label := live(func() string { return either(a.postingComment(), "Commenting…", "Comment") })
			tip := live(func() string {
				if a.commentOp.loading && !a.postingComment() {
					return "Another comment is still being posted."
				}
				return "Post this comment to GitHub (⌘↩ / Ctrl+Enter)"
			})
			button(label, primaryButton, func() bool { return !a.canAddComment() }).Tooltip(tip).
				Label(fmt.Sprintf("Comment on %s #%d", strings.ToLower(a.kind.Singular()), number)).OnClick(a.startAddComment)
		})
		for _, e := range []struct {
			failure func() string
			prefix  string
		}{
			{func() string { return either(a.kind == KindIssues, a.closeOp.errors[number], "") }, "Issue could not be closed: "},
			{func() string { return either(a.kind == KindPRs, a.closePROp.errors[number], "") }, "Pull request could not be closed: "},
			{func() string { return a.commentOp.errors[number] }, "Comment was not posted: "},
		} {
			when(func() bool { return e.failure() != "" }, func() {
				notice(live(func() string { return e.prefix + e.failure() }))
			})
		}
	})
}

func (a *App) setCommentDraft(number int, text string) {
	if text == "" {
		delete(a.drafts(), number)
	} else {
		a.drafts()[number] = text
	}
}

// closeButton closes an open issue or pull request from beside Comment,
// as GitHub's.
func (a *App) closeButton() {
	on(func() ItemKind {
		if issue := a.detail.Issue; issue.State == "OPEN" && issue.Kind == a.kind {
			return issue.Kind
		}
		return -1
	}, func(kind ItemKind) {
		number := a.detail.Issue.Number
		switch kind {
		case KindPRs:
			button(live(func() string { return either(a.closingPR(), "Closing…", "Close pull request") }), neutralButton, func() bool { return !a.canClosePR() }).
				Tooltip("Close this pull request without merging on GitHub.").
				Label(fmt.Sprintf("Close pull request #%d without merging", number)).OnClick(a.startClose)
		case KindIssues:
			button(live(func() string { return either(a.closingIssue(), "Closing…", "Close issue") }), neutralButton, func() bool { return !a.canCloseIssue() }).
				Tooltip("Close this issue as completed on GitHub.").
				Label(fmt.Sprintf("Close issue #%d", number)).OnClick(a.startClose)
		}
	})
}

// codeBlock is a code block as GitHub draws them: the code on a quiet
// fill, with a button copying it at the top right.
func (a *App) codeBlock(b *markdown.CodeBlockView) {
	pal := paletteFor()
	fill := either(pal.dark, style.RGBA(0, 0, 0, 0.22), style.Hex("#f6f8fa"))
	box := ui.Column().Style(style.Background(fill), style.Radius(6), style.AlignSelf(style.Stretch)).Role(ui.RoleGroup).Label(codeLabel(b.Language)).Group()
	box.Children(func() {
		ui.Column().Style(style.Padding(9, 40, 0, 0)).Children(func() { b.Body() })
		ui.ButtonBase().Label("Copy code").Tooltip("Copy").Disabled(b.Open).
			Style(style.Width(30), style.Height(30), style.Radius(6), style.Align(style.Center), style.Justify(style.Center),
				style.Attach(style.AnchorTopRight, style.AnchorTopRight), style.Top(7), style.Right(8),
				style.Background(fill), style.Hover(style.Background(pal.rowHover)), style.BorderWidth(1), style.BorderColor(pal.text.Alpha(0.14)),
				style.Opacity(0), style.GroupHover(style.Opacity(1)), style.Focused(style.Opacity(1)),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond}, Opacity: true, Colors: true})).
			OnClick(func() { a.copyText(strings.TrimRight(b.Code(), "\n")) }).Children(func() {
			ui.Icon(iconCopy).Style(style.Width(14), style.Height(14), style.TextColor(pal.textMuted))
		})
	})
}

func codeLabel(lang string) string {
	if lang == "" {
		return "Code"
	}
	return "Code, " + lang
}
