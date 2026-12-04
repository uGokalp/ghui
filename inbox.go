package main

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"
)

// The inbox is what waits on the gh account across its repositories, as
// Linear's: reviews asked of it, what it is assigned, where it is
// mentioned, and its own open pull requests. Every tab shares it.

type inboxSection int

const (
	inboxReviews inboxSection = iota
	inboxAssigned
	inboxMentions
	inboxAuthored
	inboxSections
)

var inboxTitles = [inboxSections]string{"Review requests", "Assigned to you", "Mentions", "Your pull requests"}

var inboxQueries = [inboxSections]string{
	"is:pr is:open archived:false review-requested:@me sort:updated-desc",
	"is:open archived:false assignee:@me sort:updated-desc",
	"is:open archived:false mentions:@me sort:updated-desc",
	"is:pr is:open archived:false author:@me sort:updated-desc",
}

const inboxItemFields = `__typename number title url updatedAt author { login } repository { nameWithOwner }`

const inboxQuery = `query Inbox($reviews: String!, $assigned: String!, $mentions: String!, $authored: String!) {
  reviews: search(query: $reviews, type: ISSUE, first: 50) { nodes { ...item } }
  assigned: search(query: $assigned, type: ISSUE, first: 50) { nodes { ...item } }
  mentions: search(query: $mentions, type: ISSUE, first: 50) { nodes { ...item } }
  authored: search(query: $authored, type: ISSUE, first: 50) { nodes { ...item } }
}
fragment item on SearchResultItem {
  ... on Issue { ` + inboxItemFields + ` }
  ... on PullRequest { ` + inboxItemFields + ` isDraft reviewDecision commits(last: 1) { nodes { commit { statusCheckRollup { state } } } } }
}`

type inboxItem struct {
	Repo      Repository
	Issue     Issue
	section   inboxSection
	updatedAt string
}

type inboxState struct {
	items   []inboxItem
	loading bool
	loaded  bool
	err     string
	read    int
	list    ui.ListState
}

type gqlInboxNode struct {
	gqlIssue
	Repository *struct {
		NameWithOwner string `json:"nameWithOwner"`
	} `json:"repository"`
}

func inboxArgs() []string {
	fields := []string{}
	for i, name := range []string{"reviews", "assigned", "mentions", "authored"} {
		fields = append(fields, "-f", name+"="+inboxQueries[i])
	}
	return graphqlArgs(inboxQuery, fields...)
}

func fetchInbox(ctx context.Context) ([]inboxItem, error) {
	out, err := runGH(ctx, inboxArgs()...)
	if err != nil {
		return nil, err
	}
	return decodeInbox(out)
}

// decodeInbox lists each item once, in the first section it is in.
func decodeInbox(source string) ([]inboxItem, error) {
	type result struct {
		Nodes []gqlInboxNode `json:"nodes"`
	}
	data, err := decodeGraphQL[struct {
		Reviews  result `json:"reviews"`
		Assigned result `json:"assigned"`
		Mentions result `json:"mentions"`
		Authored result `json:"authored"`
	}](source)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var items []inboxItem
	for s, r := range []result{data.Reviews, data.Assigned, data.Mentions, data.Authored} {
		for _, n := range r.Nodes {
			if n.Repository == nil || n.Number <= 0 || seen[n.URL] {
				continue
			}
			repo, err := parseRepository(n.Repository.NameWithOwner)
			if err != nil {
				continue
			}
			if n.Typename == "" {
				n.Typename = "Issue"
			}
			n.State = "OPEN"
			issue, err := n.issue()
			if err != nil {
				continue
			}
			seen[n.URL] = true
			items = append(items, inboxItem{Repo: repo, Issue: issue, section: inboxSection(s), updatedAt: n.UpdatedAt})
		}
	}
	return items, nil
}

func (w *Workspace) startInboxFetch() {
	in := &w.inbox
	if in.loading {
		return
	}
	in.read++
	in.loading, in.err = true, ""
	read := in.read
	w.bg.Go(func() {
		items, err := fetchInbox(context.Background())
		w.post(func() {
			if read != in.read {
				return
			}
			in.loading = false
			if err != nil {
				in.err = err.Error()
				return
			}
			in.items, in.loaded = items, true
		})
	})
}

func (w *Workspace) inboxCount(s inboxSection) int {
	n := 0
	for _, it := range w.inbox.items {
		if it.section == s {
			n++
		}
	}
	return n
}

func (a *App) showInbox() {
	a.closeIssue()
	a.inboxShown = true
	if !a.ws.inbox.loaded {
		a.ws.startInboxFetch()
	}
}

func (a *App) openInboxItem(it inboxItem) {
	dest := GithubDestination{Repo: it.Repo, Kind: it.Issue.Kind, Number: it.Issue.Number}
	a.inboxShown = false
	a.ws.show(dest.Repo, dest.Kind).openDestination(dest)
}

type inboxRow struct {
	section inboxSection
	item    int // -1 for the section's header
}

func (w *Workspace) inboxRows() []inboxRow {
	var rows []inboxRow
	for s := range inboxSections {
		header := false
		for i, it := range w.inbox.items {
			if it.section != s {
				continue
			}
			if !header {
				rows = append(rows, inboxRow{section: s, item: -1})
				header = true
			}
			rows = append(rows, inboxRow{section: s, item: i})
		}
	}
	return rows
}

func (a *App) inboxView(c *ui.Context, pal *palette) {
	in := &a.ws.inbox
	if in.err != "" {
		ui.Column(c).Padding(12, 14, 0).Children(func() { notice(c, "The inbox could not be loaded: "+in.err) })
	}
	rows := a.ws.inboxRows()
	switch {
	case len(rows) == 0 && in.loading:
		ui.Column(c).Grow(1).Center().Children(func() { ui.Spinner(c).Label("Loading the inbox") })
		return
	case len(rows) == 0 && in.loaded:
		ui.Column(c).Grow(1).Center().Gap(6).Children(func() {
			ui.Text(c, "Nothing waiting on you").FontSize(15).FontWeight(600)
			ui.Text(c, "Review requests, assignments, mentions and your open pull requests show here.").FontSize(13).TextColor(pal.textMuted)
		})
		return
	}
	now := time.Now()
	items := in.items
	ls := &in.list
	ls.Header = func(i int) bool { return rows[i].item < 0 }
	ls.Key = func(i int) any {
		if rows[i].item < 0 {
			return "s" + strconv.Itoa(int(rows[i].section))
		}
		return items[rows[i].item].Issue.URL
	}
	ls.Label = func(i int) string {
		if rows[i].item < 0 {
			return inboxTitles[rows[i].section]
		}
		return items[rows[i].item].Issue.Title
	}
	ui.List(c.Key("inbox"), ls, len(rows), func(i int) {
		r := rows[i]
		if r.item < 0 {
			ui.Row(c).Height(34).Padding(10, 18, 0).Gap(8).AlignItems(ui.Center).Background(pal.card).Children(func() {
				ui.Text(c, inboxTitles[r.section]).FontSize(12.5).FontWeight(650).TextColor(pal.textMuted)
				ui.Text(c, strconv.Itoa(a.ws.inboxCount(r.section))).FontSize(12).TextColor(pal.textFaint).FontFeatures("tnum")
			})
			return
		}
		a.inboxItemRow(c, pal, items[r.item], now)
	}).Grow(1).MinHeight(0).Padding(0, 0, 16)
}

func (a *App) inboxItemRow(c *ui.Context, pal *palette, it inboxItem, now time.Time) {
	issue := it.Issue
	row := ui.ButtonBase(c.Key(issue.URL)).Padding(9, 18).Gap(12).AlignItems(ui.Center).Justify(ui.Start).
		Label(issue.Title).Tooltip(it.Repo.String() + " #" + strconv.Itoa(issue.Number))
	row.Background(row.AnimateColor("bg", either(row.Hovered(), pal.rowHover, ui.Transparent), quick))
	row.ContextMenu(func(m *ui.Menu) {
		url := issue.URL
		if m.Item("Open on GitHub").Chosen() {
			openBrowser(url)
		}
		if m.Item("Copy Link").Chosen() {
			a.copyText(url)
		}
	})
	row.OnClick(func() { a.openInboxItem(it) }).Children(func() {
		ui.Icon(c, statusIcon(issue)).Size(16, 16).TextColor(statusColor(issue)).Shrink(0)
		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, issue.Title).FontSize(14).FontWeight(600).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
				ciIcon(c, issue.CIState)
			})
			meta := fmt.Sprintf("%s #%d · %s · updated %s", it.Repo, issue.Number, authorName(issue.Author), relativeTime(it.updatedAt, now))
			ui.Text(c, meta).FontSize(12.5).TextColor(pal.textMuted).SingleLine().Ellipsis("…")
		})
		if issue.Kind == KindPRs {
			reviewBadge(c, issue.ReviewDecision)
		}
	})
}
