package main

import (
	"context"
	"fmt"
	"strconv"

	"github.com/egoist/mygo/ui"
)

// titleBarHeight is the height of the bars along the top, which centers
// their controls on the traffic lights of a window with an inset title bar.
const (
	titleBarHeight = 60
	sidebarWidth   = 240
)

const openCountsQuery = `query OpenCounts($owner: String!, $name: String!) {
  repository(owner: $owner, name: $name) {
    issues(states: OPEN) { totalCount }
    pullRequests(states: OPEN) { totalCount }
  }
}`

func fetchOpenCounts(ctx context.Context, repo Repository) (issues, prs int, err error) {
	out, err := runGH(ctx, graphqlArgs(openCountsQuery, "-f", "owner="+repo.Owner, "-f", "name="+repo.Name)...)
	if err != nil {
		return 0, 0, err
	}
	data, err := decodeGraphQL[struct {
		Repository *struct {
			Issues       gqlCount `json:"issues"`
			PullRequests gqlCount `json:"pullRequests"`
		} `json:"repository"`
	}](out)
	if err != nil {
		return 0, 0, err
	}
	if data.Repository == nil {
		return 0, 0, fmt.Errorf("Repository was not found, or your gh account does not have access.")
	}
	return data.Repository.Issues.TotalCount, data.Repository.PullRequests.TotalCount, nil
}

func (a *App) startOpenCounts() {
	if a.closed {
		return
	}
	read, repo := a.reads.openCounts.begin(), a.repo
	a.spawn(func() {
		issues, prs, err := fetchOpenCounts(read.ctx, repo)
		if err != nil {
			return
		}
		a.post(func() {
			if a.reads.openCounts.accepts(read) {
				a.openCounts[KindIssues], a.openCounts[KindPRs] = issues, prs
			}
		})
	})
}

func (a *App) sidebar(c *ui.Context, pal *palette) {
	ui.Column(c).Width(sidebarWidth).Shrink(0).Children(func() {
		ui.Row(c).Height(titleBarHeight).Shrink(0).Padding(0, 10).Gap(2).AlignItems(ui.Center).DragWindow().Children(func() {
			ui.Spacer(c)
			iconButton(c, iconHash, "Open pull request…"+a.hint("goto")).OnClick(a.showOpenPR)
		})
		if a.activeIssue > 0 && a.diffVisible {
			a.diffSidebar(c, pal)
			return
		}
		ui.Column(c).Grow(1).MinHeight(0).Padding(0, 10).Gap(3).DragWindow().Children(func() {
			a.repositoryHeader(c, pal)
			a.navigation(c, pal)
			a.favoritesSection(c, pal)
		})
		a.sidebarFooter(c, pal)
	})
}

// favoritesSection lists the starred repositories; a click shows one in
// its tab, opening a tab for it if none has it.
func (a *App) favoritesSection(c *ui.Context, pal *palette) {
	w := a.ws
	ui.Text(c, "Favorites").FontSize(11.5).FontWeight(600).TextColor(pal.textFaint).Padding(16, 0, 4, rowInset)
	if len(w.favorites) == 0 {
		ui.Text(c, "Star a repository to keep it here.").FontSize(12).TextColor(pal.textFaint).Padding(2, 0, 0, rowInset)
		return
	}
	for _, r := range w.favorites {
		here := r.lower() == a.repo.lower()
		row := ui.ButtonBase(c.Key("fav_"+r.lower())).Height(30).Padding(0, 8, 0, rowInset).Gap(8).Radius(8).AlignItems(ui.Center).
			Justify(ui.Start).Label("Open " + r.String()).Tooltip(r.String())
		row.Background(row.AnimateColor("bg", either(row.Hovered(), pal.rowHover, ui.Transparent), quick))
		row.ContextMenu(func(m *ui.Menu) { a.repositoryMenu(m, r) })
		row.OnClick(func() { w.show(r, KindPRs) }).Children(func() {
			ui.Icon(c, iconRepo).Size(13, 13).TextColor(pal.textFaint).Shrink(0)
			ui.Row(c).Shrink(1).MinWidth(0).Grow(1).Children(func() {
				ui.Text(c, r.Owner+"/").FontSize(13).TextColor(pal.textFaint).SingleLine().Shrink(1).MinWidth(0)
				ui.Text(c, r.Name).FontSize(13).FontWeight(either(here, 600, 500)).TextColor(either(here, pal.text, pal.textMuted)).SingleLine().Shrink(0)
			})
			if w.find(r) >= 0 && !here {
				ui.Box(c).Size(5, 5).Radius(2.5).Background(pal.textFaint).Shrink(0).Tooltip("Open in a tab")
			}
		})
	}
}

// repositoryHeader names the repository; a click switches to another.
func (a *App) repositoryHeader(c *ui.Context, pal *palette) {
	url := a.repo.url()
	ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
		h := ui.ButtonBase(c.Key("repo")).Grow(1).MinWidth(0).Height(30).Padding(0, 8, 0, rowInset).Gap(4).Radius(8).AlignItems(ui.Center).
			Justify(ui.Start).Label("Switch repository").Tooltip(a.repo.String() + " · Switch repository" + a.hint("repository"))
		h.Background(h.AnimateColor("bg", either(h.Hovered(), pal.rowHover, ui.Transparent), quick))
		h.ContextMenu(func(m *ui.Menu) {
			if m.Item("Switch Repository…").Chosen() {
				a.openRepositoryPicker()
			}
			if m.Item("New Tab…").Chosen() {
				a.ws.newTab()
			}
			m.Separator()
			a.repositoryMenu(m, a.repo)
			if m.Item("Open on GitHub").Chosen() {
				openBrowser(url)
			}
		})
		h.OnClick(a.openRepositoryPicker).Children(func() {
			ui.Text(c, a.repo.Owner+"/").FontSize(13).FontWeight(500).TextColor(pal.textFaint).SingleLine().Shrink(1).MinWidth(0)
			ui.Text(c, a.repo.Name).FontSize(13).FontWeight(600).TextColor(pal.textMuted).SingleLine().Shrink(0)
			ic := ui.Icon(c, iconChevronDown).Size(12, 12).Shrink(0)
			ic.TextColor(ic.AnimateColor("fg", either(h.Hovered(), pal.textMuted, pal.textFaint), quick))
		})
		starred := a.ws.isFavorite(a.repo)
		star := iconButton(c, either(starred, iconStarFilled, iconStar), either(starred, "Remove from favorites", "Add to favorites")).Shrink(0)
		if starred {
			star.TextColor(pal.attention)
		}
		star.OnClick(func() { a.ws.toggleFavorite(a.repo) })
	})
}

// navRow is a row of the sidebar's navigation, lit while chosen.
func navRow(c *ui.Context, pal *palette, key, label, tip string, svg *ui.SVG, selected bool, count string, onClick func()) {
	row := ui.ButtonBase(c.Key(key)).Justify(ui.Start).Height(34).Padding(0, 10, 0, rowInset).Gap(10).Radius(8).AlignItems(ui.Center).
		Label(label).Tooltip(tip)
	// Every row has room for the chosen row's edge, so choosing one
	// moves nothing.
	row.Border(1, ui.Transparent)
	bg := ui.Transparent
	switch {
	case selected:
		bg = pal.rowSelected
		chosen(row, pal)
	case row.Hovered():
		bg = pal.rowHover
	}
	row.Background(row.AnimateColor("bg", bg, quick))
	row.OnClick(onClick)
	row.Children(func() {
		ui.Icon(c, svg).Size(15, 15).TextColor(either(selected, pal.text, pal.textMuted)).Shrink(0)
		name := ui.Text(c, label).FontSize(13.5).TextColor(pal.text).SingleLine().Grow(1).MinWidth(0)
		if selected {
			name.FontWeight(600)
		}
		if count != "" {
			ui.Text(c, count).FontSize(12.5).TextColor(pal.textFaint).FontFeatures("tnum")
		}
	})
}

func (a *App) navigation(c *ui.Context, pal *palette) {
	count := ""
	if a.ws.inbox.loaded {
		if n := a.ws.inboxCount(inboxReviews); n > 0 {
			count = strconv.Itoa(n)
		}
	}
	navRow(c, pal, "inbox", "Inbox", "Reviews, assignments and mentions across your repositories"+a.hint("inbox"), iconInbox,
		a.inboxShown, count, a.showInbox)
	for _, item := range []struct {
		kind  ItemKind
		icon  *ui.SVG
		label string
		key   string
	}{{KindPRs, iconPROpen, "Pull requests", "prs"}, {KindIssues, iconIssueOpen, "Issues", "issues"}} {
		kind := item.kind
		count := ""
		if n, ok := a.openCounts[kind]; ok {
			count = formatCount(n)
		}
		// Choosing the kind already shown goes back to its list.
		navRow(c, pal, kind.key(), item.label, item.label+a.hint(item.key), item.icon, a.kind == kind && !a.inboxShown, count,
			func() { a.selectKind(kind) })
	}
}

// sidebarFooter shows the repository's GitHub Actions runs, and stops them.
func (a *App) sidebarFooter(c *ui.Context, pal *palette) {
	ui.Row(c).Height(40).Shrink(0).Padding(0, 12, 4, 12).Gap(2).AlignItems(ui.Center).DragWindow().Children(func() {
		iconButton(c, iconExternal, "Open "+a.repo.String()+" on GitHub").OnClick(func() { openBrowser(a.repo.url()) })
		iconButton(c, iconSearch, "Search commands, "+a.kind.Plural()+" and files"+a.hint("palette")).OnClick(a.togglePalette)
		iconButton(c, iconSettings, "Settings"+a.hint("settings")).OnClick(func() { a.ws.openSettings(settingsGeneral) })
		ui.Spacer(c)
		ci := ui.ButtonBase(c).Height(26).Padding(0, 2).Radius(6).AlignItems(ui.Center).Label("GitHub Actions").
			Tooltip("GitHub Actions: " + a.ciCountsLabel() + "\nClick to count the runs" + a.hint("ci.count") + ", right-click to open them")
		ci.Background(ci.AnimateColor("bg", either(ci.Hovered(), pal.rowHover, ui.Transparent), quick))
		ci.ContextMenu(func(m *ui.Menu) {
			if m.Item("Open Runs on GitHub").Chosen() {
				openBrowser(a.repo.url() + "/actions")
			}
		})
		ci.OnClick(a.startCICounts).Children(func() {
			switch {
			case a.ciCountsLoading:
				ui.Text(c, "Counting runs…").FontSize(12).TextColor(pal.textFaint).Padding(0, 6)
				return
			case !a.ciCountsKnown:
				ui.Text(c, either(a.ciCountsError != "", "CI runs unavailable", "Count CI runs")).FontSize(12).TextColor(pal.textFaint).Padding(0, 6)
				return
			}
			ciChip(c, pal, pal.attention, a.ciInProgress, "running")
			ciChip(c, pal, pal.textFaint, a.ciQueued, "queued")
		})
	})
}

func ciChip(c *ui.Context, pal *palette, dot ui.Color, n int, what string) {
	ui.Row(c).Height(24).Padding(0, 7).Gap(5).AlignItems(ui.Center).Label(formatCount(n) + " " + what).Children(func() {
		ui.Box(c).Size(6, 6).Radius(3).Background(dot)
		ui.Text(c, formatCount(n)).FontSize(12).FontWeight(500).TextColor(pal.textMuted).FontFeatures("tnum")
	})
}

// repositoryMenu is what a repository's context menu offers wherever it is
// named: starring it and copying its link.
func (a *App) repositoryMenu(m *ui.Menu, r Repository) {
	if m.Item(either(a.ws.isFavorite(r), "Remove from Favorites", "Add to Favorites")).Chosen() {
		a.ws.toggleFavorite(r)
	}
	if m.Item("Copy GitHub URL").Chosen() {
		a.copyText(r.url())
	}
}
