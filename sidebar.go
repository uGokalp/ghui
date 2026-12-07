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
	titleBarHeight  = 60
	sidebarWidth    = 240
	sidebarMinWidth = 180
	sidebarMaxWidth = 420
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
	ui.Column(c).Fill().Children(func() {
		ui.Row(c).Height(titleBarHeight).Shrink(0).DragWindow()
		if a.activeIssue > 0 && a.diffVisible {
			a.diffSidebar(c, pal)
			return
		}
		ui.Column(c).Grow(1).MinHeight(0).Padding(0, 10).Gap(3).DragWindow().Children(func() {
			a.repositoryHeader(c, pal)
			a.navigation(c, pal)
		})
		a.ws.updateBanner(c, pal)
		a.sidebarFooter(c, pal)
	})
}

// repositoryHeader names the repository, a long owner giving way to the
// name; a click switches to another. Its tip goes below it, clear of the
// window's controls above.
func (a *App) repositoryHeader(c *ui.Context, pal *palette) {
	url := a.repo.url()
	ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
		h := ui.ButtonBase(c.Key("repo")).Grow(1).MinWidth(0).Height(30).Padding(0, 8, 0, rowInset).Gap(4).Radius(8).AlignItems(ui.Center).
			Justify(ui.Start).Label("Switch repository")
		tipBelow(c, h, a.repo.String()+"\nSwitch repository"+a.hint("repository"))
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
			ui.Row(c).Shrink(1).MinWidth(0).Children(func() {
				name := a.ws.alias(a.repo)
				if name == "" {
					name = a.repo.Name
					if a.headerFitsOwner(c) {
						ui.Text(c, a.repo.Owner+"/").FontSize(13).FontWeight(500).TextColor(pal.textFaint).SingleLine().Shrink(0)
					}
				}
				ui.Text(c, name).FontSize(13).FontWeight(600).TextColor(pal.textMuted).SingleLine().TruncateMiddle().Shrink(1).MinWidth(0)
			})
			ic := ui.Icon(c, iconChevronDown).Size(12, 12).Shrink(0)
			ic.TextColor(ic.AnimateColor("fg", either(h.Hovered(), pal.textMuted, pal.textFaint), quick))
		})
		starred := a.ws.isFavorite(a.repo)
		star := iconButton(c, either(starred, iconStarFilled, iconStar), "").Shrink(0).Label(either(starred, "Remove from favorites", "Add to favorites"))
		tipBelow(c, star, either(starred, "Remove from favorites", "Add to favorites")+a.hint("favorite"))
		if starred {
			star.TextColor(pal.attention)
		}
		star.OnClick(func() { a.ws.toggleFavorite(a.repo) })
	})
}

// headerFitsOwner tells whether the repository's owner and name both fit
// the header; else it shows the name alone, which tells repositories of
// one owner apart.
func (a *App) headerFitsOwner(c *ui.Context) bool {
	const around = 10*2 + 28 + 2 + rowInset + 8 + 4 + 12
	owner, _ := c.MeasureText(0, ui.Span{Text: a.repo.Owner + "/", Size: 13, Weight: 500})
	name, _ := c.MeasureText(0, ui.Span{Text: a.repo.Name, Size: 13, Weight: 600})
	return owner+name <= a.ws.sidebarWidth-around
}

// tipBelow is a tooltip under anchor, for controls near the window's top
// edge, where one above would sit under the traffic lights.
func tipBelow(c *ui.Context, anchor ui.Element, text string) {
	pal := paletteFor(c)
	ui.TooltipBase(c, anchor, func(tip ui.Element) {
		tip.MaxWidth(320).Padding(5, 8).Radius(5).Background(pal.text).TextColor(pal.card).FontSize(12).
			Shadow(0, 2, 8, 0, ui.RGBA(0, 0, 0, 0.2))
		tip.Children(func() { ui.Text(c, text) })
		tip.AttachTo(anchor, ui.AnchorBottomStart, ui.AnchorTopStart).Margin(6, 0, 0, 0)
	})
}

// sidebarTheme draws MyGo's sidebar in kero's colors: rows on the wash,
// gray icons, and the chosen row lit in gray while it has the focus.
func sidebarTheme(c *ui.Context, pal *palette) *ui.Theme {
	t := *c.Theme()
	t.Surface, t.SurfaceHover, t.SurfacePressed = ui.Transparent, pal.rowHover, pal.rowSelected
	t.Text, t.TextMuted = pal.text, pal.textFaint
	t.Accent, t.InactiveAccent, t.AccentText = pal.textMuted, pal.textMuted, onChosen(pal)
	return &t
}

// onChosen colors text on the item chosen while the sidebar has the focus.
func onChosen(pal *palette) ui.Color {
	return either(pal.dark, pal.card, ui.Hex("#ffffff"))
}

// navigation is the sidebar's list: the inbox, the tab's lists and the
// favorites. A click on an item, or the keys choosing it, does what the
// item does; a click on the item shown goes back to its list.
func (a *App) navigation(c *ui.Context, pal *palette) {
	shown := "inbox"
	if !a.inboxShown {
		shown = a.kind.key()
	}
	if shown != a.navShown {
		a.navChoice, a.navShown = shown, shown
	}
	ui.Themed(c, sidebarTheme(c, pal)).Background(ui.Transparent).Grow(1).MinHeight(0).Children(func() {
		ui.Sidebar(c, &a.navChoice, func() {
			inbox := ""
			if a.ws.inbox.loaded {
				if n := a.ws.inboxCount(inboxReviews); n > 0 {
					inbox = strconv.Itoa(n)
				}
			}
			a.navItem(c, pal, "inbox", iconInbox, "Inbox", inbox).
				Tooltip("Reviews, assignments and mentions across your repositories" + a.hint("inbox"))
			for _, kind := range []ItemKind{KindPRs, KindIssues} {
				count := ""
				if n, ok := a.openCounts[kind]; ok {
					count = formatCount(n)
				}
				label := either(kind == KindPRs, "Pull requests", "Issues")
				a.navItem(c, pal, kind.key(), either(kind == KindPRs, iconPROpen, iconIssueOpen), label, count).Tooltip(label + a.hint(kind.key()))
			}
			ui.SidebarSection(c, "Favorites", nil, func() {
				if len(a.ws.favorites) == 0 {
					ui.Text(c, "Star a repository to keep it here.").FontSize(12).TextColor(pal.textFaint).Padding(2, 0, 0, rowInset)
				}
				for _, group := range favoritesByOwner(a.ws.favorites) {
					ui.Text(c, group[0].Owner).FontSize(11.5).FontWeight(500).TextColor(pal.textFaint).SingleLine().TruncateMiddle().
						Padding(6, 10, 2, rowInset)
					for _, r := range group {
						a.favoriteItem(c, pal, r, group)
					}
				}
			}).Margin(13, 0, 0, 0)
		}).Bind(&a.navHandle).Grow(1).MinHeight(0).Padding(0).Gap(3).Background(ui.Transparent).OnChange(func() {
			if a.navChoice != a.navShown {
				id := a.navChoice
				a.navChoice = a.navShown
				a.chooseNav(id)
			}
		})
	})
}

func (a *App) navItem(c *ui.Context, pal *palette, id string, icon *ui.SVG, label, count string) ui.Element {
	item := ui.SidebarItem(c, id, icon, label).Height(34).Padding(0, 10, 0, rowInset).Gap(10).Radius(8).Border(1, ui.Transparent).FontSize(13.5)
	lit := false
	if id == a.navChoice {
		item.FontWeight(600)
		chosen(item, pal)
		lit = a.navHandle.Focused(c)
	}
	item.OnClick(func() {
		a.chooseNav(id)
		// The click has acted, so the Sidebar's notice of it does not.
		a.navChoice = a.navShown
	})
	if count != "" {
		item.Children(func() {
			ui.Text(c, count).FontSize(12.5).FontWeight(400).TextColor(either(lit, onChosen(pal).Alpha(0.75), pal.textFaint)).FontFeatures("tnum")
		})
	}
	return item
}

// favoriteItem is a starred repository; choosing it shows it in its tab,
// opening a tab for it if none has it.
func (a *App) favoriteItem(c *ui.Context, pal *palette, r Repository, group []Repository) {
	w := a.ws
	here := r.lower() == a.repo.lower()
	id := "fav:" + r.lower()
	// The item's own label cuts names at their end, where repositories
	// that share a prefix differ, so the name is a child cut in its middle,
	// growing over the empty label.
	item := a.navItem(c, pal, id, iconRepo, "", "").Height(30).Gap(8).
		Label("Open " + r.String()).Tooltip(r.String()).FontSize(13).FontWeight(either(here, 600, 500))
	if !(a.navChoice == id && a.navHandle.Focused(c)) {
		item.TextColor(either(here, pal.text, pal.textMuted))
	}
	item.ContextMenu(func(m *ui.Menu) { a.repositoryMenu(m, r) })
	item.Children(func() {
		ui.Text(c, w.shortLabel(r, group)).SingleLine().TruncateMiddle().Grow(1000).Shrink(1).MinWidth(0)
		if w.find(r) >= 0 && !here {
			ui.Box(c).Size(5, 5).Radius(2.5).Background(pal.textFaint).Shrink(0).Tooltip("Open in a tab")
		}
	})
}

func (a *App) chooseNav(id string) {
	switch id {
	case "inbox":
		a.showInbox()
	case KindPRs.key():
		a.selectKind(KindPRs)
	case KindIssues.key():
		a.selectKind(KindIssues)
	default:
		for _, r := range a.ws.favorites {
			if "fav:"+r.lower() == id {
				a.ws.show(r, KindPRs)
			}
		}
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
			if a.ciInProgress == 0 && a.ciQueued == 0 {
				ui.Text(c, "No CI runs").FontSize(12).TextColor(pal.textFaint).Padding(0, 6)
				return
			}
			if a.ciInProgress > 0 {
				ciChip(c, pal, pal.attention, a.ciInProgress, "running")
			}
			if a.ciQueued > 0 {
				ciChip(c, pal, pal.textFaint, a.ciQueued, "queued")
			}
		})
	})
}

func ciChip(c *ui.Context, pal *palette, dot ui.Color, n int, what string) {
	ui.Row(c).Height(24).Padding(0, 7).Gap(5).AlignItems(ui.Center).Label(formatCount(n) + " " + what).Children(func() {
		ui.Box(c).Size(6, 6).Radius(3).Background(dot)
		ui.Text(c, formatCount(n)+" "+what).FontSize(12).FontWeight(500).TextColor(pal.textMuted).FontFeatures("tnum")
	})
}

// repositoryMenu is what a repository's context menu offers wherever it is
// named: starring it and copying its link.
func (a *App) repositoryMenu(m *ui.Menu, r Repository) {
	if m.Item(either(a.ws.isFavorite(r), "Remove from Favorites", "Add to Favorites")).Chosen() {
		a.ws.toggleFavorite(r)
	}
	if m.Item("Rename…").Chosen() {
		a.ws.startRename(r)
	}
	if m.Item("Copy GitHub URL").Chosen() {
		a.copyText(r.url())
	}
}
