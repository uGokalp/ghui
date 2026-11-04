package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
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
		return ui.DecodeImage([]byte(out))
	}
	if file, ok := parseRepositoryFile(url); ok {
		var err error
		for n := 1; n < len(file.refAndPath) && n <= maxRefSegments; n++ {
			var out string
			if out, err = runGHRaw(context.Background(), file.contentsArgs(n)...); err == nil {
				return ui.DecodeImage([]byte(out))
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
		ui.Text(c, name).Font(codeFont).FontSize(12).TextColor(t.Accent).SingleLine().Ellipsis("…").MaxWidth(360)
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

// The rows of the detail's list besides the comments, which follow
// detailHeading: one per comment, by its ID.
const (
	detailTop = iota
	detailDescription
	detailHeading
	detailComments
)

// detailView is one list, so that a long discussion builds only the cards
// in view on each frame.
func (a *App) detailView(c *ui.Context) {
	now := time.Now()
	comments := a.detail.Comments
	footer := a.detailFooterShown()
	rows := detailComments + len(comments) + 1
	if footer {
		rows++
	}
	ls := &a.detailList
	ls.Key = func(i int) any {
		switch {
		case i < detailComments:
			return i
		case i < detailComments+len(comments) && comments[i-detailComments].ID != "":
			return comments[i-detailComments].ID
		case i == rows-1:
			return -1
		case footer && i == rows-2:
			return -2
		}
		return i
	}
	if a.jumpToComments {
		ls.ScrollTo(detailHeading, ui.Start)
		a.jumpToComments = false
	}
	ui.List(c.Key("detail_"+a.kind.key()+"_"+strconv.Itoa(a.activeIssue)), ls, rows, func(i int) {
		ui.Column(c).MaxWidth(1040).Margin(0, ui.Auto).Padding(0, 18).FillWidth().Gap(14).Children(func() {
			switch {
			case i == detailTop:
				a.detailTop(c, now)
			case i == detailDescription:
				a.detailDescription(c, now)
			case i == detailHeading:
				ui.Text(c, fmt.Sprintf("Comments (%d)", a.detail.Issue.Comments)).FontSize(16).Bold().Margin(8, 0, 0, 0)
			case i < detailComments+len(comments):
				comment := comments[i-detailComments]
				a.discussionCard(c, discussion{id: comment.ID, author: authorName(comment.Author), action: comment.action(now),
					at: comment.CreatedAt, url: comment.URL, source: comment.Body, body: comment.displayBody(), reactions: comment.Reactions})
			case i == rows-1:
				a.commentForm(c)
			default:
				a.detailFooter(c)
			}
		})
	}).Grow(1).Gap(14).Padding(16, 0, 32)
}

// detailFooterShown tells whether the comments end with a note or Load more.
func (a *App) detailFooterShown() bool {
	return len(a.detail.Comments) == 0 || a.detail.HasNext || a.detailLoading && (a.detailLoaded || a.detailCommentsLoaded)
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
	ui.Text(c, title).FontSize(22).Bold().Selectable().ContextMenu(a.titleMenu(issue))
	ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Row(c).Gap(5).Padding(3, 10).Radius(12).Background(statusFill(c, issue)).TextColor(ui.Hex("#ffffff")).Children(func() {
			ui.Icon(c, statusIcon(issue)).FontSize(13)
			ui.Text(c, issue.status()).FontSize(12).Bold()
		})
		ui.Text(c, fmt.Sprintf("#%d · %s opened %s%s", a.activeIssue, authorName(issue.Author), relativeTime(issue.CreatedAt, now), a.chatgptReviewMarker(issue))).
			FontSize(12).TextColor(t.TextMuted)
		associationBadge(c, issue.AuthorAssociation)
		if issue.State == "OPEN" {
			reviewBadge(c, issue.ReviewDecision)
		}
	})
	if len(issue.Labels) > 0 {
		ui.Row(c).Wrap().Gap(6).Children(func() {
			for _, l := range issue.Labels {
				labelPill(c, l)
			}
		})
	}
	if issue.Kind == KindPRs && issue.State == "MERGED" {
		summary := "This pull request was merged"
		if issue.MergedBy != "" {
			summary = issue.MergedBy + " merged this pull request"
		}
		if issue.BaseRef != "" {
			summary += " into " + issue.BaseRef
		}
		if issue.MergedAt != "" {
			summary += " " + relativeTime(issue.MergedAt, now)
		}
		box := ui.Column(c).Padding(10, 14).Radius(6).Background(ui.RGBA(130, 80, 223, 0.1)).BorderWidth(0, 0, 0, 3).BorderColor(purple)
		if issue.MergedAt != "" {
			box.Tooltip("Merged at " + issue.MergedAt)
		}
		box.Children(func() { ui.Text(c, summary).FontSize(13) })
	}
	if issue.Kind == KindIssues && issue.State == "OPEN" {
		label := "Close issue"
		if a.closingIssue() {
			label = "Closing…"
		}
		button(c, label, neutralButton, !a.canCloseIssue()).AlignSelf(ui.Start).Tooltip("Close this issue as completed on GitHub.").
			Label(fmt.Sprintf("Close issue #%d", issue.Number)).OnClick(a.startClose)
	}
	if err := a.closeOp.errors[a.activeIssue]; a.kind == KindIssues && err != "" {
		notice(c, "Issue could not be closed: "+err)
	}
	if issue.Kind == KindPRs && issue.BaseRef != "" {
		ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, authorName(issue.Author)+" wants to merge into").FontSize(12.5).TextColor(t.TextMuted)
			a.branchChip(c, issue.BaseRef)
			ui.Text(c, "from").FontSize(12.5).TextColor(t.TextMuted)
			a.branchChip(c, issue.HeadRef)
			copyHead := ui.ButtonBase(c).Size(24, 24).Radius(5).Center().Label("Copy branch name").Tooltip("Copy " + issue.HeadRef)
			copyHead.Background(copyHead.AnimateColor("bg", either(copyHead.Hovered(), paletteFor(c).rowHover, ui.Transparent), quick))
			head := issue.HeadRef
			copyHead.OnClick(func() { a.copyText(head) }).Children(func() { ui.Icon(c, iconCopy).Size(13, 13).TextColor(t.TextMuted) })
			ui.Text(c, fmt.Sprintf("· %s · +%d −%d", plural(issue.ChangedFiles, "file"), issue.Additions, issue.Deletions)).FontSize(12.5).TextColor(t.TextMuted)
			review := ui.ButtonBase(c).Height(22).Padding(0, 6).Radius(5).Label("Review changes").Tooltip("Show the files changed")
			review.Background(review.AnimateColor("bg", either(review.Hovered(), t.Accent.Alpha(0.1), ui.Transparent), quick))
			review.OnClick(a.showDiff).Children(func() {
				ui.Text(c, "Review changes →").FontSize(12).FontWeight(600).TextColor(t.Accent)
			})
		})
	}
	if issue.hasMergeConflicts() {
		notice(c, "This pull request has merge conflicts. Resolve them and refresh before squash merging.")
	}
	if issue.Kind == KindPRs {
		a.prActions(c, issue)
		a.checksCard(c, issue)
	}
	for _, e := range []struct {
		op     *writeOp
		prefix string
	}{{&a.closePROp, "Pull request could not be closed: "}, {&a.readyOp, "Pull request could not be marked ready: "}, {&a.mergeOp, "Squash merge failed: "}} {
		if err := e.op.errors[a.activeIssue]; a.kind == KindPRs && err != "" {
			notice(c, e.prefix+err)
		}
	}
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
	a.discussionCard(c, discussion{id: "description", author: authorName(issue.Author), action: "opened " + relativeTime(issue.CreatedAt, now),
		at: issue.CreatedAt, url: issue.githubURL(a.repo), source: issue.Body, body: body, reactions: issue.Reactions, association: issue.AuthorAssociation})
}

func (a *App) detailFooter(c *ui.Context) {
	t := c.Theme()
	issue := a.detail.Issue
	if len(a.detail.Comments) == 0 {
		message := "No comments yet."
		switch {
		case a.detailCommentsLoading:
			message = "Loading comments…"
		case !a.detailCommentsLoaded:
			message = "Comments could not be loaded."
		}
		ui.Text(c, message).FontSize(13).TextColor(t.TextMuted)
	}
	switch {
	case a.detail.HasNext:
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			label := "Load more comments"
			if a.detailLoading {
				label = "Loading…"
			}
			button(c, label, neutralButton, a.detailLoading).OnClick(func() { a.startDetailFetch(true) })
			ui.Text(c, fmt.Sprintf("%d of %d comments loaded", len(a.detail.Comments), issue.Comments)).FontSize(12).TextColor(t.TextMuted)
		})
	case a.detailLoading && (a.detailLoaded || a.detailCommentsLoaded):
		message := "Loading description…"
		if a.detailCommentsLoading {
			message = "Loading comments…"
		}
		ui.Text(c, message).FontSize(12).TextColor(t.TextMuted)
	}
}

func (a *App) prActions(c *ui.Context, issue Issue) {
	ui.Row(c).Gap(12).Wrap().AlignItems(ui.Center).Children(func() {
		if issue.State != "OPEN" {
			return
		}
		if issue.IsDraft {
			label := "Ready for review"
			if a.markingReady() {
				label = "Marking ready…"
			}
			button(c, label, primaryButton, !a.canMarkReady()).
				Tooltip("Mark this draft pull request ready for review on GitHub.").
				Label(fmt.Sprintf("Mark pull request #%d ready for review", issue.Number)).OnClick(a.startMarkReady)
		}
		if issue.codexReviewPassed() {
			passedBadge(c, "Review passed").Tooltip("Codex reviewed this pull request and found no issues.")
		}
		label := "Squash & merge"
		if a.merging() {
			label = "Merging…"
		}
		tip := "Squash this pull request into its base branch."
		switch {
		case issue.hasMergeConflicts():
			tip = "Resolve merge conflicts and refresh before squash merging."
		case issue.IsDraft:
			tip = "Draft pull requests must be marked ready before merging."
		}
		button(c, label, primaryButton, !a.canSquashMerge()).Tooltip(tip).
			Label(fmt.Sprintf("Squash merge pull request #%d", issue.Number)).OnClick(a.squashMergeCurrent)
		closeLabel := "Close PR"
		if a.closingPR() {
			closeLabel = "Closing…"
		}
		button(c, closeLabel, dangerButton, !a.canClosePR()).Tooltip("Close this pull request without merging on GitHub.").
			Label(fmt.Sprintf("Close pull request #%d without merging", issue.Number)).OnClick(a.startClose)
	})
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
	id, author, action, at, url string
	source, body                string
	association                 string
	reactions                   []ReactionGroup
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
	ui.Column(c.Key(d.id)).Radius(10).Border(1, pal.divider).Clip().Children(func() {
		head := ui.Row(c).Height(38).Padding(0, 6, 0, 14).Gap(8).AlignItems(ui.Center).Background(pal.chip).
			BorderWidth(0, 0, 1, 0).BorderColor(pal.divider).ContextMenu(func(m *ui.Menu) { a.discussionMenu(m, d) })
		head.Children(func() {
			ui.Text(c, d.author).FontSize(12.5).FontWeight(650).SingleLine().Shrink(0)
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
				ui.Text(c, d.action).FontSize(12).TextColor(t.TextMuted).SingleLine().Ellipsis("…")
			})
			ui.Spacer(c)
			associationBadge(c, d.association)
			more := ui.ButtonBase(c.Key("more")).Size(28, 26).Radius(6).Center().Label("Comment actions").Tooltip("Copy link, copy text, quote reply")
			more.Background(more.AnimateColor("bg", either(more.Hovered(), pal.rowHover, ui.Transparent), quick)).TextColor(pal.textMuted)
			more.Menu(func(m *ui.Menu) { a.discussionMenu(m, d) }).Children(func() { ui.Icon(c, iconMore).Size(16, 16) })
		})
		ui.Column(c).Padding(12, 16).Children(func() {
			markdown.View(c, a.linkedMarkdown(d.body), a.markdownOptions())
		})
		if len(d.reactions) > 0 {
			reactionRow(c, d.reactions)
		}
	})
}

// formatTimestamp is a GitHub timestamp in the local time, as GitHub's
// tooltips show it: Nov 4, 2026, 12:52 PM.
func formatTimestamp(at string) string {
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return at
	}
	return t.Local().Format("Jan 2, 2006, 3:04 PM MST")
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
				ui.Text(c, fmt.Sprintf("%s %d", reactionEmoji[content], g.Total)).FontSize(12).TextColor(color).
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
		area := ui.TextArea(c, &draft).Lines(5, 16).Disabled(posting).Label("Comment").Placeholder("Leave a comment").Bind(&a.commentHandle).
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
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			label := "Comment"
			if posting {
				label = "Commenting…"
			}
			tip := "Post this comment to GitHub (⌘↩ / Ctrl+Enter)"
			if a.commentOp.loading && !posting {
				tip = "Another comment is still being posted."
			}
			button(c, label, primaryButton, !a.canAddComment()).Tooltip(tip).
				Label(fmt.Sprintf("Comment on %s #%d", strings.ToLower(a.kind.Singular()), number)).OnClick(a.startAddComment)
			ui.Text(c, "Markdown is supported.").FontSize(12).TextColor(t.TextMuted)
		})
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
