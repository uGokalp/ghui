package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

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
	a.services.WriteClipboard(text)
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
func (a *App) branchChip(c *ui.Context, name string) {
	t := c.Theme()
	b := ui.ButtonBase(c).Height(22).Padding(0, 7).Radius(6).AlignItems(ui.Center).Label(name).Tooltip("Copy " + name)
	b.Background(b.AnimateColor("bg", either(b.Hovered(), t.Accent.Alpha(0.2), t.Accent.Alpha(0.1)), quick))
	b.OnClick(func() { a.copyText(name) }).Children(func() {
		ui.Text(c, name).Font(codeFont).FontSize(13).TextColor(t.Accent).SingleLine().Ellipsis("…").MaxWidth(360)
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
				if m.Item("Copy Link").Chosen() {
					a.copyText(url)
				}
				if m.Item("Open in Browser").Chosen() {
					openBrowser(url)
				}
			},
			LoadImage: loadImage,
			WrapCode:  true,
			Theme:     &markdown.Theme{FontSize: discussionFontSize},
			CodeBlock: a.codeBlock,
			Code:      map[string]func(*ui.Context, *markdown.CodeBlockView){detailsLanguage: a.detailsBlock, openDetailsLanguage: a.detailsBlock},
		}
	}
	return a.md
}

// linkedMarkdown is discussionMarkdown, remembered: the view builds on every
// animated frame, and the regular expressions are its most expensive part.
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
)

// detailView is the conversation, one list so that a long discussion builds
// only the cards in view on each frame, beside the panel of its people.
func (a *App) detailView(c *ui.Context) {
	now := time.Now()
	comments := a.detail.Comments
	rows, footerAt, mergeAt := detailComments+len(comments), -1, -1
	if a.detailFooterShown() {
		footerAt, rows = rows, rows+1
	}
	if a.detail.Issue.Kind == KindPRs && a.detail.Issue.State != "" {
		mergeAt, rows = rows, rows+1
	}
	rows++
	ls := &a.detailList
	ls.Key = func(i int) any {
		switch {
		case i < detailComments:
			return i
		case i < detailComments+len(comments) && comments[i-detailComments].ID != "":
			return comments[i-detailComments].ID
		case i == rows-1:
			return -1
		case i == footerAt:
			return -2
		case i == mergeAt:
			return -3
		}
		return i
	}
	if a.jumpToComments {
		ls.ScrollTo(detailHeading, ui.Start)
		a.jumpToComments = false
	}
	pal := paletteFor(c)
	ui.Row(c).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
		a.detailThread(c, now, rows, footerAt, mergeAt)
		if a.ws.detailPanel {
			ui.Box(c).Width(1).Shrink(0).Background(pal.divider)
			a.detailPanel(c, pal)
		}
	})
}

func (a *App) detailThread(c *ui.Context, now time.Time, rows, footerAt, mergeAt int) {
	comments := a.detail.Comments
	ls := &a.detailList
	ui.List(c.Key("detail_"+a.kind.key()+"_"+strconv.Itoa(a.activeIssue)), ls, rows, func(i int) {
		ui.Column(c).MaxWidth(1040).Margin(0, ui.Auto).Padding(0, 18).FillWidth().Gap(14).Children(func() {
			switch {
			case i == detailTop:
				a.detailTop(c, now)
			case i == detailDescription:
				a.detailDescription(c, now)
			case i == detailHeading:
			case i < detailComments+len(comments):
				comment := comments[i-detailComments]
				a.discussionCard(c, discussion{id: comment.ID, author: authorName(comment.Author), avatar: comment.AuthorAvatar, bot: comment.AuthorBot, action: comment.action(now),
					at: comment.CreatedAt, url: comment.URL, source: comment.Body, body: comment.displayBody(), reactions: comment.Reactions})
			case i == rows-1:
				a.commentForm(c)
			case i == mergeAt:
				a.mergeBox(c, now)
			default:
				a.detailFooter(c)
			}
		})
	}).Grow(1).MinWidth(0).Gap(14).Padding(16, 0, 32)
}

// detailFooterShown tells whether the comments end with a note or Load more.
func (a *App) detailFooterShown() bool {
	return len(a.detail.Comments) == 0 && (a.detailCommentsLoading || !a.detailCommentsLoaded) || a.detail.HasNext || a.detailLoading && (a.detailLoaded || a.detailCommentsLoaded)
}

func (a *App) detailTop(c *ui.Context, now time.Time) {
	t := c.Theme()
	issue := a.detail.Issue
	singular := strings.ToLower(a.kind.Singular())
	if a.chatgptReviewError != "" {
		notice(c, a.chatgptReviewError)
	}
	if a.referenceLoading {
		ui.Text(c, fmt.Sprintf("Opening #%d…", a.referenceNumber)).FontSize(13).TextColor(t.TextMuted)
	}
	if a.referenceError != "" {
		notice(c, a.referenceError)
	}
	if a.detailError != "" {
		notice(c, "Some "+singular+" data could not be loaded. Refresh to try again.\n"+a.detailError)
	}
	title := issue.Title
	if title == "" {
		title = fmt.Sprintf("%s #%d", a.kind.Singular(), a.activeIssue)
	}
	ui.RichText(c.Key("title"), ui.Span{Text: title + " "}, ui.Span{Text: fmt.Sprintf("#%d", a.activeIssue), Weight: 300, Color: t.TextMuted}).
		FontSize(26).FontWeight(500).LineHeight(1.25).Selectable().ContextMenu(a.titleMenu(issue)).Margin(4, 0, 0, 0)
	ui.Row(c).Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
		ui.Row(c).Gap(6).Height(30).Padding(0, 12).Radius(15).AlignItems(ui.Center).Background(statusFill(c, issue)).TextColor(ui.Hex("#ffffff")).Children(func() {
			ui.Icon(c, statusIcon(issue)).Size(15, 15)
			ui.Text(c, issue.status()).FontSize(14).FontWeight(600)
		})
		if issue.Kind == KindPRs && issue.BaseRef != "" {
			a.branchLine(c, issue, now)
			return
		}
		ui.RichText(c, ui.Span{Text: authorName(issue.Author), Weight: 600, Color: t.Text},
			ui.Span{Text: fmt.Sprintf(" opened this %s %s · %s%s", singular, relativeTime(issue.CreatedAt, now), plural(issue.Comments, "comment"), a.chatgptReviewMarker(issue))}).
			FontSize(14).TextColor(t.TextMuted).Margin(0, 0, 0, 2)
	})
	if len(issue.Labels) > 0 && !a.ws.detailPanel {
		ui.Row(c).Wrap().Gap(6).Children(func() {
			for _, l := range issue.Labels {
				labelPill(c, l)
			}
		})
	}
	ui.Box(c).Height(1).FillWidth().Background(paletteFor(c).divider).Margin(2, 0)
}

func (a *App) detailDescription(c *ui.Context, now time.Time) {
	issue := a.detail.Issue
	singular := strings.ToLower(a.kind.Singular())
	body := issue.Body
	switch {
	case !a.detailLoaded && a.detailBodyLoading:
		body = "*Loading " + singular + " description…*"
	case !a.detailLoaded:
		body = "*Description could not be loaded.*"
	case strings.TrimSpace(body) == "":
		body = "*No description provided.*"
	}
	a.discussionCard(c, discussion{id: "description", author: authorName(issue.Author), avatar: issue.AuthorAvatar, bot: issue.AuthorBot, action: "opened " + relativeTime(issue.CreatedAt, now),
		at: issue.CreatedAt, url: issue.githubURL(a.repo), source: issue.Body, body: body, reactions: issue.Reactions, association: issue.AuthorAssociation})
}

func (a *App) detailFooter(c *ui.Context) {
	t := c.Theme()
	issue := a.detail.Issue
	if len(a.detail.Comments) == 0 {
		switch {
		case a.detailCommentsLoading:
			ui.Text(c, "Loading comments…").FontSize(14).TextColor(t.TextMuted)
		case !a.detailCommentsLoaded:
			ui.Text(c, "Comments could not be loaded.").FontSize(14).TextColor(t.TextMuted)
		}
	}
	switch {
	case a.detail.HasNext:
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			label := "Load more comments"
			if a.detailLoading {
				label = "Loading…"
			}
			button(c, label, neutralButton, a.detailLoading).OnClick(func() { a.startDetailFetch(true) })
			ui.Text(c, fmt.Sprintf("%d of %d comments loaded", len(a.detail.Comments), issue.Comments)).FontSize(13).TextColor(t.TextMuted)
		})
	case a.detailLoading && (a.detailLoaded || a.detailCommentsLoaded):
		message := "Loading description…"
		if a.detailCommentsLoading {
			message = "Loading comments…"
		}
		ui.Text(c, message).FontSize(13).TextColor(t.TextMuted)
	}
}

// statusFill is the fill of a state's pill: its color, deepened in the dark
// so that white reads on it, as GitHub's.
func statusFill(c *ui.Context, issue Issue) ui.Color {
	col := statusColor(issue)
	if paletteFor(c).dark {
		return mix(col, ui.RGB(0, 0, 0), 0.3)
	}
	return col
}

// discussion is the description of an issue or pull request, or a comment
// on it, as its card shows it.
type discussion struct {
	id, author, avatar, action, at, url string
	source, body                        string
	association                         string
	bot                                 bool
	reactions                           []ReactionGroup
}

func (a *App) discussionMenu(m *ui.Menu, d discussion) {
	if d.url != "" {
		if m.Item("Copy Link").Chosen() {
			a.copyText(d.url)
		}
		if m.Item("Open on GitHub").Chosen() {
			openBrowser(d.url)
		}
		m.Separator()
	}
	if m.Item("Copy Text").Disabled(strings.TrimSpace(d.source) == "").Chosen() {
		a.copyText(d.source)
	}
	if m.Item("Quote Reply").Disabled(strings.TrimSpace(d.source) == "").Chosen() {
		a.quoteReply(d.source)
	}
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

func (a *App) discussionCard(c *ui.Context, d discussion) {
	t := c.Theme()
	pal := paletteFor(c)
	ui.Column(c.Key(d.id)).Radius(8).Border(1, pal.text.Alpha(0.12)).Clip().Children(func() {
		head := ui.Row(c).Height(42).Padding(0, 8, 0, 10).Gap(6).AlignItems(ui.Center).Background(pal.chip).
			BorderWidth(0, 0, 1, 0).BorderColor(pal.text.Alpha(0.12)).ContextMenu(func(m *ui.Menu) { a.discussionMenu(m, d) })
		head.Children(func() {
			ui.Avatar(c, d.author, a.ws.avatar(d.avatar)).Size(24, 24).Shrink(0)
			ui.Text(c, d.author).FontSize(14.5).FontWeight(650).SingleLine().Shrink(0).Margin(0, 0, 0, 2)
			if d.bot {
				outlineBadge(c, "bot")
			}
			when := ui.ButtonBase(c.Key("when")).Height(24).Padding(0, 4).Radius(5).AlignItems(ui.Center).Label(d.action).Shrink(1).MinWidth(0)
			tip := formatTimestamp(d.at)
			if d.url != "" {
				tip += "\nClick to copy the link"
				when.OnClick(func() { a.copyText(d.url) })
				when.Cursor(ui.CursorPointer)
			}
			when.Tooltip(tip)
			when.Background(when.AnimateColor("bg", either(when.Hovered() && d.url != "", pal.rowHover, ui.Transparent), quick))
			when.Children(func() {
				ui.Text(c, d.action).FontSize(13.5).TextColor(t.TextMuted).SingleLine().Ellipsis("…")
			})
			ui.Spacer(c)
			associationBadge(c, d.association)
			more := ui.ButtonBase(c.Key("more")).Size(28, 26).Radius(6).Center().Label("Comment actions").Tooltip("Copy link, copy text, quote reply")
			more.Background(more.AnimateColor("bg", either(more.Hovered(), pal.rowHover, ui.Transparent), quick)).TextColor(pal.textMuted)
			more.Menu(func(m *ui.Menu) { a.discussionMenu(m, d) }).Children(func() { ui.Icon(c, iconMore).Size(16, 16) })
		})
		ui.Column(c).Padding(14, 16, 16).Children(func() {
			markdown.View(c, a.linkedMarkdown(d.body), a.markdownOptions())
		})
		if len(d.reactions) > 0 {
			reactionRow(c, d.reactions)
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

func reactionRow(c *ui.Context, groups []ReactionGroup) {
	t := c.Theme()
	ui.Row(c).Wrap().Gap(6).Padding(0, 14, 10).Children(func() {
		for _, content := range reactionContents {
			for _, g := range groups {
				if g.Content != content || g.Total <= 0 {
					continue
				}
				background, border, color := t.Surface, t.Border, t.TextMuted
				if g.ViewerHasReacted {
					background, border, color = ui.RGBA(9, 105, 218, 0.12), blue, blue
				}
				ui.Text(c, fmt.Sprintf("%s %d", reactionEmoji[content], g.Total)).FontSize(13).TextColor(color).
					Padding(3, 10).Radius(13).Background(background).Border(1, border).Tooltip(g.description())
				break
			}
		}
	})
}

func (a *App) commentForm(c *ui.Context) {
	t := c.Theme()
	number := a.activeIssue
	posting := a.postingComment()
	ui.Column(c.Key(fmt.Sprintf("new_comment_%s_%d", a.kind.key(), number))).Gap(10).Margin(8, 0, 0, 0).Children(func() {
		ui.Text(c, "Add a comment").FontSize(16).Bold()
		draft := a.drafts()[number]
		area := ui.TextArea(c, &draft).FontSize(discussionFontSize).Lines(5, 16).Disabled(posting).Label("Comment").Placeholder("Use Markdown to format your comment").Bind(&a.commentHandle).
			OnTextKey(func(k ui.TextKey) bool {
				if k.Key == ui.KeyEnter && k.Mods == ui.Cmd {
					a.setCommentDraft(number, k.Text())
					a.startAddComment()
					return true
				}
				return false
			})
		if area.Changed() {
			a.setCommentDraft(number, draft)
		}
		if a.focusCommentBox {
			a.focusCommentBox = false
			a.commentHandle.Focus()
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "Markdown is supported · ⌘↩ to comment").FontSize(13).TextColor(t.TextMuted)
			ui.Spacer(c)
			a.closeButton(c)
			label := "Comment"
			if posting {
				label = "Commenting…"
			}
			tip := "Post this comment to GitHub (⌘↩ / Ctrl+Enter)"
			if a.commentOp.loading && !posting {
				tip = "Another comment is still being posted."
			}
			button(c.Key("comment"), label, primaryButton, !a.canAddComment()).Tooltip(tip).
				Label(fmt.Sprintf("Comment on %s #%d", strings.ToLower(a.kind.Singular()), number)).OnClick(a.startAddComment)
		})
		if err := a.closeOp.errors[number]; a.kind == KindIssues && err != "" {
			notice(c, "Issue could not be closed: "+err)
		}
		if err := a.closePROp.errors[number]; a.kind == KindPRs && err != "" {
			notice(c, "Pull request could not be closed: "+err)
		}
		if err := a.commentOp.errors[number]; err != "" {
			notice(c, "Comment was not posted: "+err)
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
func (a *App) closeButton(c *ui.Context) {
	issue := a.detail.Issue
	if issue.State != "OPEN" || issue.Kind != a.kind {
		return
	}
	if issue.Kind == KindPRs {
		label := "Close pull request"
		if a.closingPR() {
			label = "Closing…"
		}
		button(c.Key("close"), label, neutralButton, !a.canClosePR()).Tooltip("Close this pull request without merging on GitHub.").
			Label(fmt.Sprintf("Close pull request #%d without merging", issue.Number)).OnClick(a.startClose)
		return
	}
	label := "Close issue"
	if a.closingIssue() {
		label = "Closing…"
	}
	button(c.Key("close"), label, neutralButton, !a.canCloseIssue()).Tooltip("Close this issue as completed on GitHub.").
		Label(fmt.Sprintf("Close issue #%d", issue.Number)).OnClick(a.startClose)
}

// codeBlock is a code block as GitHub draws them: the code on a quiet
// fill, with a button copying it at the top right.
func (a *App) codeBlock(c *ui.Context, b *markdown.CodeBlockView) {
	pal := paletteFor(c)
	fill := either(pal.dark, ui.RGBA(0, 0, 0, 0.22), ui.Hex("#f6f8fa"))
	box := ui.Column(c.Key("code")).Background(fill).Radius(6).AlignSelf(ui.Stretch).Role(ui.RoleGroup).Label(codeLabel(b.Language))
	box.Children(func() {
		ui.Column(c).Padding(9, 40, 0, 0).Children(func() { b.Body(c) })
		copy := ui.ButtonBase(c.Key("copy")).Size(30, 30).Radius(6).Center().Label("Copy code").Tooltip("Copy").Disabled(b.Open).
			Attach(ui.AnchorTopRight, ui.AnchorTopRight).Top(7).Right(8)
		copy.Background(copy.AnimateColor("bg", either(copy.Hovered(), pal.rowHover, fill), quick)).Border(1, pal.text.Alpha(0.14))
		copy.Opacity(copy.Animate("shown", either(box.Hovered() || copy.Focused(), float32(1), 0), 120*time.Millisecond))
		code := b.Code()
		copy.OnClick(func() { a.copyText(strings.TrimRight(code, "\n")) }).Children(func() {
			ui.Icon(c, iconCopy).Size(14, 14).TextColor(pal.textMuted)
		})
	})
}

func codeLabel(lang string) string {
	if lang == "" {
		return "Code"
	}
	return "Code, " + lang
}
