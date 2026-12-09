package main

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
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
  viewer { login }
  reviews: search(query: $reviews, type: ISSUE, first: 50) { nodes { ...item } }
  assigned: search(query: $assigned, type: ISSUE, first: 50) { nodes { ...item } }
  mentions: search(query: $mentions, type: ISSUE, first: 50) { nodes { ...item } }
  authored: search(query: $authored, type: ISSUE, first: 50) { nodes { ...item } }
}
fragment item on SearchResultItem {
  ... on Issue { ` + inboxItemFields + ` }
  ... on PullRequest { ` + inboxItemFields + ` isDraft reviewDecision commits(last: 1) { nodes { commit { statusCheckRollup { state } } } }
    ` + reviewRequestFields + ` }
}`

type inboxItem struct {
	Repo  Repository
	Issue Issue
	// sections are every section the item is in, in order.
	sections  []inboxSection
	updatedAt string
}

type inboxState struct {
	items   []inboxItem
	loading bool
	loaded  bool
	err     string
	read    int
	list    ui.ListState
	// viewer is the account's login; teams its teams as org/slug, lower
	// case, nil when they could not be read.
	viewer string
	teams  map[string]bool
	// filter is the reason the inbox shows alone, "" for all; muted are
	// the reasons it leaves out, saved.
	filter string
	muted  map[string]bool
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

type inboxResult struct {
	items  []inboxItem
	viewer string
	teams  map[string]bool
}

func fetchInbox(ctx context.Context) (inboxResult, error) {
	var teams map[string]bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		teams = fetchTeams(ctx)
	}()
	out, err := runGH(ctx, inboxArgs()...)
	<-done
	if err != nil {
		return inboxResult{}, err
	}
	res, err := decodeInbox(out)
	res.teams = teams
	return res, err
}

// fetchTeams are the account's teams, or nil when gh may not read them.
func fetchTeams(ctx context.Context) map[string]bool {
	out, err := runGH(ctx, "api", "user/teams", "--paginate", "--jq", `.[] | .organization.login + "/" + .slug`)
	if err != nil {
		return nil
	}
	teams := map[string]bool{}
	for _, line := range strings.Fields(out) {
		teams[strings.ToLower(line)] = true
	}
	return teams
}

// decodeInbox lists each item once, with every section it is in.
func decodeInbox(source string) (inboxResult, error) {
	type result struct {
		Nodes []gqlInboxNode `json:"nodes"`
	}
	data, err := decodeGraphQL[struct {
		Viewer   *gqlLogin `json:"viewer"`
		Reviews  result    `json:"reviews"`
		Assigned result    `json:"assigned"`
		Mentions result    `json:"mentions"`
		Authored result    `json:"authored"`
	}](source)
	if err != nil {
		return inboxResult{}, err
	}
	index := map[string]int{}
	var items []inboxItem
	for s, r := range []result{data.Reviews, data.Assigned, data.Mentions, data.Authored} {
		for _, n := range r.Nodes {
			if n.Repository == nil || n.Number <= 0 {
				continue
			}
			if i, ok := index[n.URL]; ok {
				items[i].sections = append(items[i].sections, inboxSection(s))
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
			index[n.URL] = len(items)
			items = append(items, inboxItem{Repo: repo, Issue: issue, sections: []inboxSection{inboxSection(s)}, updatedAt: n.UpdatedAt})
		}
	}
	return inboxResult{items: items, viewer: login(data.Viewer)}, nil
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
		res, err := fetchInbox(context.Background())
		w.post(func() {
			if read != in.read {
				return
			}
			in.loading = false
			if err != nil {
				in.err = err.Error()
				return
			}
			in.items, in.viewer, in.teams, in.loaded = res.items, res.viewer, res.teams, true
		})
	})
}

func (w *Workspace) inboxCount(s inboxSection) int {
	n := 0
	for _, it := range w.inbox.items {
		if section, ok := w.inbox.placed(it); ok && section == s {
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
			if section, ok := w.inbox.placed(it); !ok || section != s {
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
	a.inboxFilterBar(c, pal)
	rows := a.ws.inboxRows()
	switch {
	case len(rows) == 0 && in.loading:
		ui.Column(c).Grow(1).Center().Children(func() { ui.Spinner(c).Label("Loading the inbox") })
		return
	case len(rows) == 0 && in.loaded:
		ui.Column(c).Grow(1).Center().Gap(6).Children(func() {
			ui.Text(c, either(in.filter == "" && len(in.items) == 0, "Nothing waiting on you", "Nothing here")).FontSize(15).FontWeight(600)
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
		a.reasonBadges(c, pal, it)
		if issue.Kind == KindPRs {
			reviewBadge(c, issue.ReviewDecision)
		}
	})
}

// inboxReason is why an item is in the inbox: a review asked of the
// account ("you") or of one of its teams ("team:org/slug"), an
// assignment, a mention, or authorship.
type inboxReason struct {
	key, label string
	section    inboxSection
	team       bool
}

var sectionReasons = [inboxSections]inboxReason{
	{key: "review", label: "Review requested", section: inboxReviews},
	{key: "assigned", label: "Assigned", section: inboxAssigned},
	{key: "mentioned", label: "Mentioned", section: inboxMentions},
	{key: "authored", label: "Yours", section: inboxAuthored},
}

// reasons are why it is in the inbox, in its sections' order. A review
// asked of a team the account is in names that team; when the account's
// teams are unknown, every team asked.
func (in *inboxState) reasons(it inboxItem) []inboxReason {
	var out []inboxReason
	for _, s := range it.sections {
		if s != inboxReviews {
			out = append(out, sectionReasons[s])
			continue
		}
		n := len(out)
		for _, r := range it.Issue.Reviewers {
			switch {
			case !r.requested():
			case !r.Team && in.viewer != "" && strings.EqualFold(r.Login, in.viewer):
				out = append(out, inboxReason{key: "you", label: "You", section: s})
			case r.Team && r.Login == "":
				out = append(out, inboxReason{key: "team:", label: "A team you cannot see", section: s, team: true})
			case r.Team && (in.teams == nil || in.teams[strings.ToLower(r.Login)]):
				out = append(out, inboxReason{key: "team:" + strings.ToLower(r.Login), label: r.Login, section: s, team: true})
			}
		}
		if len(out) == n {
			out = append(out, sectionReasons[s])
		}
	}
	return out
}

// placed is the section it shows in: its first reason not muted, or, when
// filtered, the reason filtered by. ok is false where it does not show.
func (in *inboxState) placed(it inboxItem) (inboxSection, bool) {
	for _, r := range in.reasons(it) {
		if in.filter != "" && r.key == in.filter || in.filter == "" && !in.muted[r.key] {
			return r.section, true
		}
	}
	return 0, false
}

type inboxFilter struct {
	reason inboxReason
	count  int
}

// inboxFilters are the reasons the items have, with how many have each:
// the account first, then its teams by name, then the other sections.
func (in *inboxState) inboxFilters() []inboxFilter {
	var out []inboxFilter
	for _, it := range in.items {
		seen := map[string]bool{}
		for _, r := range in.reasons(it) {
			if seen[r.key] {
				continue
			}
			seen[r.key] = true
			i := slices.IndexFunc(out, func(f inboxFilter) bool { return f.reason.key == r.key })
			if i < 0 {
				out = append(out, inboxFilter{reason: r})
				i = len(out) - 1
			}
			out[i].count++
		}
	}
	rank := func(r inboxReason) int {
		switch {
		case r.key == "you":
			return 0
		case r.team:
			return 1
		}
		return 2 + int(r.section)
	}
	slices.SortStableFunc(out, func(a, b inboxFilter) int {
		if d := rank(a.reason) - rank(b.reason); d != 0 {
			return d
		}
		return strings.Compare(a.reason.key, b.reason.key)
	})
	return out
}

func (in *inboxState) unmuted() int {
	n := 0
	for _, it := range in.items {
		if slices.ContainsFunc(in.reasons(it), func(r inboxReason) bool { return !in.muted[r.key] }) {
			n++
		}
	}
	return n
}

func (w *Workspace) setInboxFilter(key string) {
	in := &w.inbox
	in.filter = either(in.filter == key, "", key)
	in.list = ui.ListState{}
}

func (w *Workspace) muteInboxReason(key string, mute bool) {
	muted := maps.Clone(w.inbox.muted)
	if muted == nil {
		muted = map[string]bool{}
	}
	if mute {
		muted[key] = true
	} else {
		delete(muted, key)
	}
	w.inbox.muted = muted
}

func (w *Workspace) mutedSetting() string {
	return strings.Join(slices.Sorted(maps.Keys(w.inbox.muted)), ",")
}

func (w *Workspace) loadMuted(saved string) {
	w.inbox.muted = map[string]bool{}
	for _, key := range strings.Split(saved, ",") {
		if key != "" {
			w.inbox.muted[key] = true
		}
	}
}

// inboxFilterBar offers the reasons to show alone; a reason's menu hides
// it from the inbox, as review requests to a whole organization.
func (a *App) inboxFilterBar(c *ui.Context, pal *palette) {
	in := &a.ws.inbox
	filters := in.inboxFilters()
	if len(filters) < 2 && in.filter == "" && len(in.muted) == 0 {
		return
	}
	ui.Row(c).Wrap().Gap(6).Padding(12, 18, 4).Shrink(0).Children(func() {
		a.inboxChip(c, pal, inboxFilter{reason: inboxReason{label: "All"}, count: in.unmuted()}, in.filter == "", false).
			OnClick(func() { a.ws.setInboxFilter("") })
		for _, f := range filters {
			key, muted := f.reason.key, in.muted[f.reason.key]
			chip := a.inboxChip(c, pal, f, in.filter == key, muted)
			chip.OnClick(func() { a.ws.setInboxFilter(key) })
			chip.Tooltip(either(muted, "Hidden from the inbox; right-click to show it", "Show only these; right-click to hide them"))
			chip.ContextMenu(func(m *ui.Menu) {
				if m.Item(either(muted, "Show in Inbox", "Hide from Inbox")).Chosen() {
					a.ws.muteInboxReason(key, !muted)
				}
			})
		}
	})
}

func (a *App) inboxChip(c *ui.Context, pal *palette, f inboxFilter, selected, muted bool) ui.Element {
	chip := ui.ButtonBase(c.Key("filter_"+f.reason.key+f.reason.label)).Height(26).Padding(0, 10).Gap(6).Radius(13).AlignItems(ui.Center).
		Label(f.reason.label)
	bg, fg := ui.Transparent, either(muted, pal.textFaint, pal.textMuted)
	switch {
	case selected:
		bg, fg = c.Theme().Accent.Alpha(0.14), pal.text
	case chip.Hovered():
		bg = pal.rowHover
	}
	chip.Background(chip.AnimateColor("bg", bg, quick)).Border(1, either(selected, ui.Transparent, pal.divider))
	chip.Children(func() {
		switch {
		case muted:
			ui.Icon(c, iconEyeOff).Size(12, 12).TextColor(fg)
		case f.reason.team:
			ui.Icon(c, iconTeam).Size(12, 12).TextColor(fg)
		}
		ui.Text(c, f.reason.label).FontSize(12.5).FontWeight(either(selected, 600, 500)).TextColor(fg).SingleLine()
		ui.Text(c, strconv.Itoa(f.count)).FontSize(12).TextColor(pal.textFaint).FontFeatures("tnum")
	})
	return chip
}

// reasonBadges say on a row why the item is there, past its section's
// title: who the review is asked of, and the other sections it is in.
func (a *App) reasonBadges(c *ui.Context, pal *palette, it inboxItem) {
	in := &a.ws.inbox
	section, _ := in.placed(it)
	for _, r := range in.reasons(it) {
		if r.section == section && !r.team && r.key != "you" || r.key == "authored" {
			continue
		}
		centeredBadge(c, 20, 7).Radius(10).Gap(4).Border(1, pal.divider).Children(func() {
			if r.team {
				ui.Icon(c, iconTeam).Size(11, 11).TextColor(pal.textMuted)
			}
			label := r.label
			if r.key == "you" {
				label = "Requested from you"
			}
			ui.Text(c, label).FontSize(11).FontWeight(500).TextColor(either(in.muted[r.key], pal.textFaint, pal.textMuted)).SingleLine()
		})
	}
}
