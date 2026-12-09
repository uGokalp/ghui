package main

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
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
	list    *place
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

func (a *App) inboxView(pal *palette) {
	in := &a.ws.inbox
	ui.Column().Style(s.Padding(12, 14, 0)).Hidden(live(func() bool { return in.err == "" })).Children(func() {
		notice(live(func() string { return "The inbox could not be loaded: " + in.err }))
	})
	a.inboxFilterBar(pal)
	lines := ui.NewMemoFunc(live(a.ws.inboxLines), func(x, y []inboxLine) bool { return reflect.DeepEqual(x, y) })
	on(func() int {
		switch {
		case len(lines.Get()) == 0 && in.loading:
			return 0
		case len(lines.Get()) == 0 && in.loaded:
			return 1
		}
		return 2
	}, func(which int) {
		switch which {
		case 0:
			ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() { ui.Spinner().Label("Loading the inbox") })
		case 1:
			ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(6)).Children(func() {
				ui.Text(live(func() string {
					return either(in.filter == "" && len(in.items) == 0, "Nothing waiting on you", "Nothing here")
				})).Style(s.FontSize(15), s.FontWeight(600))
				ui.Text("Review requests, assignments, mentions and your open pull requests show here.").Style(s.FontSize(13), s.TextColor(pal.textMuted))
			})
		default:
			on(in.place, func(p *place) { a.inboxList(pal, lines, p) })
		}
	})
}

// inboxLine is a row of the inbox's list: a section's header, or an item.
type inboxLine struct {
	section inboxSection
	header  bool
	item    inboxItem
}

func (w *Workspace) inboxLines() []inboxLine {
	rows := w.inboxRows()
	lines := make([]inboxLine, len(rows))
	for i, r := range rows {
		lines[i] = inboxLine{section: r.section, header: r.item < 0}
		if r.item >= 0 {
			lines[i].item = w.inbox.items[r.item]
		}
	}
	return lines
}

func (a *App) inboxList(pal *palette, lines *ui.Memo[[]inboxLine], p *place) {
	key := func(l inboxLine) string {
		if l.header {
			return "s" + strconv.Itoa(int(l.section))
		}
		return l.item.Issue.URL
	}
	list := ui.List(lines, key, func(l inboxLine, _ ui.ListRow) {
		if l.header {
			ui.Row().Style(s.Height(34), s.Padding(10, 18, 0), s.Gap(8), s.Align(s.Center), s.Background(pal.card)).Children(func() {
				ui.Text(inboxTitles[l.section]).Style(s.FontSize(12.5), s.FontWeight(650), s.TextColor(pal.textMuted))
				ui.Text(live(func() string { return strconv.Itoa(a.ws.inboxCount(l.section)) })).
					Style(s.FontSize(12), s.TextColor(pal.textFaint), s.FontFeatures("tnum"))
			})
			return
		}
		a.inboxItemRow(pal, l.item)
	}).Header(func(l inboxLine) bool { return l.header }).
		RowLabel(func(l inboxLine) string {
			if l.header {
				return inboxTitles[l.section]
			}
			return l.item.Issue.Title
		}).
		Style(s.Grow(1), s.MinHeight(0), s.Padding(0, 0, 16))
	keepPlace(list, p)
}

func (a *App) inboxItemRow(pal *palette, it inboxItem) {
	issue := it.Issue
	row := ui.ButtonBase().Label(issue.Title).Tooltip(it.Repo.String()+" #"+strconv.Itoa(issue.Number)).
		Style(s.Padding(9, 18), s.Gap(12), s.Align(s.Center), s.Justify(s.Start), s.Shrink(1),
			s.Background(s.Transparent), s.Hover(s.Background(pal.rowHover)), eased)
	row.ContextMenu(func(m *ui.Menu) {
		url := issue.URL
		m.Item("Open on GitHub").OnClick(func() { openBrowser(url) })
		m.Item("Copy Link").OnClick(func() { a.copyText(url) })
	})
	row.OnClick(func() { a.openInboxItem(it) }).Children(func() {
		ui.Icon(statusIcon(issue)).Style(s.Width(16), s.Height(16), s.TextColor(statusColor(issue)), s.NoShrink(true))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Text(issue.Title).Style(s.FontSize(14), s.FontWeight(600), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
				ciIcon(issue.CIState)
			})
			meta := live(func() string {
				return fmt.Sprintf("%s #%d · %s · updated %s", it.Repo, issue.Number, authorName(issue.Author), relativeTime(it.updatedAt, time.Now()))
			})
			ui.Text(meta).Style(s.FontSize(12.5), s.TextColor(pal.textMuted), s.SingleLine(true), s.Ellipsis("…"))
		})
		on(func() string { return a.ws.inbox.reasonsKey(it) }, func(string) { a.reasonBadges(pal, it) })
		if issue.Kind == KindPRs {
			reviewBadge(issue.ReviewDecision)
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

// place is where the inbox's list is, anew as its filter changes.
func (in *inboxState) place() *place {
	if in.list == nil {
		in.list = newPlace()
	}
	return in.list
}

func (w *Workspace) setInboxFilter(key string) {
	in := &w.inbox
	in.filter = either(in.filter == key, "", key)
	in.list = newPlace()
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
func (a *App) inboxFilterBar(pal *palette) {
	in := &a.ws.inbox
	type bar struct {
		filters  string
		selected string
		muted    string
	}
	on(func() bar {
		var keys []string
		for _, f := range in.inboxFilters() {
			keys = append(keys, f.reason.key+"\x00"+f.reason.label)
		}
		return bar{strings.Join(keys, "\x01"), in.filter, a.ws.mutedSetting()}
	}, func(bar) {
		filters := in.inboxFilters()
		if len(filters) < 2 && in.filter == "" && len(in.muted) == 0 {
			return
		}
		ui.Row().Style(s.Wrap(true), s.Gap(6), s.Padding(12, 18, 4), s.NoShrink(true)).Children(func() {
			all := inboxFilter{reason: inboxReason{label: "All"}}
			a.inboxChip(pal, all, func() int { return in.unmuted() }, in.filter == "", false).
				OnClick(func() { a.ws.setInboxFilter("") })
			for _, f := range filters {
				key, muted := f.reason.key, in.muted[f.reason.key]
				count := func() int {
					for _, g := range in.inboxFilters() {
						if g.reason.key == key {
							return g.count
						}
					}
					return 0
				}
				a.inboxChip(pal, f, count, in.filter == key, muted).
					OnClick(func() { a.ws.setInboxFilter(key) }).
					Tooltip(either(muted, "Hidden from the inbox; right-click to show it", "Show only these; right-click to hide them")).
					ContextMenu(func(m *ui.Menu) {
						m.Item(either(muted, "Show in Inbox", "Hide from Inbox")).OnClick(func() { a.ws.muteInboxReason(key, !muted) })
					})
			}
		})
	})
}

func (a *App) inboxChip(pal *palette, f inboxFilter, count func() int, selected, muted bool) ui.Element {
	fg := either(muted, pal.textFaint, pal.textMuted)
	look := s.Of(s.Background(s.Transparent), s.BorderWidth(1), s.BorderColor(pal.divider), s.Hover(s.Background(pal.rowHover)))
	if selected {
		fg = pal.text
		look = s.Of(s.Background(s.Palette.Accent.Alpha(0.14)), s.BorderWidth(1), s.BorderColor(s.Transparent))
	}
	chip := ui.ButtonBase().Label(f.reason.label).
		Style(s.Height(26), s.Padding(0, 10), s.Gap(6), s.Radius(13), s.Align(s.Center), look, eased)
	chip.Children(func() {
		switch {
		case muted:
			ui.Icon(iconEyeOff).Style(s.Width(12), s.Height(12), s.TextColor(fg))
		case f.reason.team:
			ui.Icon(iconTeam).Style(s.Width(12), s.Height(12), s.TextColor(fg))
		}
		ui.Text(f.reason.label).Style(s.FontSize(12.5), s.FontWeight(s.Weight(either(selected, 600, 500))), s.TextColor(fg), s.SingleLine(true))
		ui.Text(live(func() string { return strconv.Itoa(count()) })).Style(s.FontSize(12), s.TextColor(pal.textFaint), s.FontFeatures("tnum"))
	})
	return chip
}

// reasonsKey is what reasonBadges show of it.
func (in *inboxState) reasonsKey(it inboxItem) string {
	section, _ := in.placed(it)
	key := strconv.Itoa(int(section))
	for _, r := range in.reasons(it) {
		key += "\x00" + r.key + "\x01" + r.label + "\x01" + strconv.FormatBool(in.muted[r.key])
	}
	return key
}

// reasonBadges say on a row why the item is there, past its section's
// title: who the review is asked of, and the other sections it is in.
func (a *App) reasonBadges(pal *palette, it inboxItem) {
	in := &a.ws.inbox
	section, _ := in.placed(it)
	for _, r := range in.reasons(it) {
		if r.section == section && !r.team && r.key != "you" || r.key == "authored" {
			continue
		}
		centeredBadge(20, 7).Style(s.Radius(10), s.Gap(4), s.BorderWidth(1), s.BorderColor(pal.divider)).Children(func() {
			if r.team {
				ui.Icon(iconTeam).Style(s.Width(11), s.Height(11), s.TextColor(pal.textMuted))
			}
			label := r.label
			if r.key == "you" {
				label = "Requested from you"
			}
			ui.Text(label).Style(s.FontSize(11), s.FontWeight(500), s.TextColor(either(in.muted[r.key], pal.textFaint, pal.textMuted)), s.SingleLine(true))
		})
	}
}
