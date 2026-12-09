package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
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

func (a *App) sidebar(pal *palette) {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Row().Style(s.Height(titleBarHeight), s.NoShrink(true)).DragWindow()
		when(func() bool { return a.activeIssue > 0 && a.diffVisible }, func() { a.diffSidebar(pal) }, func() {
			ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Padding(0, 10), s.Gap(3)).DragWindow().Children(func() {
				a.repositoryHeader(pal)
				a.navigation(pal)
			})
			a.ws.updateBanner(pal)
			a.sidebarFooter(pal)
		})
	})
}

// repositoryHeader names the repository, a long owner giving way to the
// name; a click switches to another. Its tip goes below it, clear of the
// window's controls above.
func (a *App) repositoryHeader(pal *palette) {
	on(func() Repository { return a.repo }, func(repo Repository) {
		url := repo.url()
		ui.Row().Style(s.Gap(2), s.Align(s.Center)).Children(func() {
			h := ui.ButtonBase().Label("Switch repository").
				Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Height(30), s.Padding(0, 8, 0, rowInset), s.Gap(4), s.Radius(8), s.Align(s.Center), s.Justify(s.Start),
					s.Background(s.Transparent), s.Hover(s.Background(pal.rowHover)), eased).
				Group()
			tipBelow(h, repo.String()+"\nSwitch repository"+a.hint("repository"))
			h.ContextMenu(func(m *ui.Menu) {
				m.Item("Switch Repository…").OnClick(a.openRepositoryPicker)
				m.Item("New Tab…").OnClick(a.ws.newTab)
				m.Separator()
				a.repositoryMenu(m, repo)
				m.Item("Open on GitHub").OnClick(func() { openBrowser(url) })
			})
			h.OnClick(a.openRepositoryPicker).Children(func() {
				type title struct {
					alias string
					owner bool
				}
				on(func() title {
					alias := a.ws.alias(repo)
					return title{alias, alias == "" && a.headerFitsOwner()}
				}, func(t title) {
					ui.Row().Style(s.Shrink(1), s.MinWidth(0)).Children(func() {
						name := t.alias
						if name == "" {
							name = repo.Name
						}
						if t.owner {
							ui.Text(repo.Owner+"/").Style(s.FontSize(13), s.FontWeight(500), s.TextColor(pal.textFaint), s.SingleLine(true), s.NoShrink(true))
						}
						ui.Text(name).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(pal.textMuted), s.SingleLine(true), s.Shrink(1), s.MinWidth(0)).TruncateMiddle()
					})
				})
				ui.Icon(iconChevronDown).Style(s.Width(12), s.Height(12), s.NoShrink(true),
					s.TextColor(pal.textFaint), s.GroupHover(s.TextColor(pal.textMuted)), eased)
			})
			on(func() bool { return a.ws.isFavorite(repo) }, func(starred bool) {
				what := either(starred, "Remove from favorites", "Add to favorites")
				star := iconButton(either(starred, iconStarFilled, iconStar), "").Label(what).Style(s.NoShrink(true))
				if starred {
					star.Style(s.TextColor(pal.attention), s.Hover(s.TextColor(pal.attention)))
				}
				tipBelow(star, what+a.hint("favorite"))
				star.OnClick(func() { a.ws.toggleFavorite(repo) })
			})
		})
	})
}

// headerFitsOwner tells whether the repository's owner and name both fit
// the header; else it shows the name alone, which tells repositories of
// one owner apart.
func (a *App) headerFitsOwner() bool {
	const around = 10*2 + 28 + 2 + rowInset + 8 + 4 + 12
	owner := ui.ShapeText(a.repo.Owner+"/", s.Of(s.FontSize(13), s.FontWeight(500)), 0).Width
	name := ui.ShapeText(a.repo.Name, s.Of(s.FontSize(13), s.FontWeight(600)), 0).Width
	return owner+name <= a.ws.sidebarWidth-around
}

// tipDelay is how long the pointer rests on a control before tipBelow's
// tip shows, as long as MyGo's own tooltips wait.
const tipDelay = 600 * time.Millisecond

// tipBelow is a tooltip under anchor, for controls near the window's top
// edge, where one above would sit under the traffic lights.
func tipBelow(anchor ui.Element, text string) {
	pal := paletteFor()
	c := ui.Current()
	shown := ui.NewSignal(false)
	var cancel func()
	hide := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
		shown.Set(false)
	}
	anchor.OnHover(func(in bool) {
		hide()
		if in {
			cancel = c.After(tipDelay, func() { shown.Set(true) })
		}
	}).OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress {
			hide()
		}
	})
	ui.OnCleanup(func() {
		if cancel != nil {
			cancel()
		}
	})
	ui.Show(shown, func() {
		ui.AttachTo(anchor, ui.Placement{Side: ui.SideBottom, Align: s.Start, Offset: 6}, func(tip ui.Element) {
			tip.Role(ui.RoleTooltip).Style(s.MaxWidth(320), s.Padding(5, 8), s.Radius(5), s.Background(pal.text), s.TextColor(pal.card), s.FontSize(12),
				s.Shadow(s.BoxShadow{Y: 2, Blur: 8, Color: s.RGBA(0, 0, 0, 0.2)}))
			ui.Text(text)
		})
	})
}

// sidebarTheme draws MyGo's sidebar in kero's colors: rows on the wash,
// gray icons, and the chosen row lit in gray while it has the focus.
func sidebarTheme(pal *palette) *ui.Theme {
	t := *theme()
	t.Surface, t.SurfaceHover, t.SurfacePressed = s.Transparent, pal.rowHover, pal.rowSelected
	t.Text, t.TextMuted = pal.text, pal.textFaint
	t.Accent, t.InactiveAccent, t.AccentText = pal.textMuted, pal.textMuted, onChosen(pal)
	return &t
}

// onChosen colors text on the item chosen while the sidebar has the focus.
func onChosen(pal *palette) s.Color {
	return either(pal.dark, pal.card, s.Hex("#ffffff"))
}

// navShownNow is the sidebar's item for what the tab shows.
func (a *App) navShownNow() string {
	if a.inboxShown {
		return "inbox"
	}
	return a.kind.key()
}

// navigation is the sidebar's list: the inbox, the tab's lists and the
// favorites. A click on an item, or the keys choosing it, does what the
// item does; a click on the item shown goes back to its list.
func (a *App) navigation(pal *palette) {
	choice := ui.NewSignal(a.navShownNow())
	ui.Watch(live(a.navShownNow), func(v, _ string) { choice.Set(v) })
	ui.Themed(sidebarTheme(pal)).Style(s.Background(s.Transparent), s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Sidebar(choice, func() {
			a.navItem(pal, choice, "inbox", iconInbox, "Inbox", func() string {
				if a.ws.inbox.loaded {
					if n := a.ws.inboxCount(inboxReviews); n > 0 {
						return strconv.Itoa(n)
					}
				}
				return ""
			}).Tooltip(live(func() string { return "Reviews, assignments and mentions across your repositories" + a.hint("inbox") }))
			for _, kind := range []ItemKind{KindPRs, KindIssues} {
				label := either(kind == KindPRs, "Pull requests", "Issues")
				a.navItem(pal, choice, kind.key(), either(kind == KindPRs, iconPROpen, iconIssueOpen), label, func() string {
					if n, ok := a.openCounts[kind]; ok {
						return formatCount(n)
					}
					return ""
				}).Tooltip(live(func() string { return label + a.hint(kind.key()) }))
			}
			ui.SidebarSection("Favorites", nil, func() {
				on(a.favoritesKey, func(string) {
					if len(a.ws.favorites) == 0 {
						ui.Text("Star a repository to keep it here.").Style(s.FontSize(12), s.TextColor(pal.textFaint), s.Padding(2, 0, 0, rowInset))
					}
					for _, group := range favoritesByOwner(a.ws.favorites) {
						ui.Text(group[0].Owner).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(pal.textFaint), s.SingleLine(true), s.Padding(6, 10, 2, rowInset)).TruncateMiddle()
						for _, r := range group {
							a.favoriteItem(pal, choice, r, group)
						}
					}
				})
			}).Style(s.Padding(0)).Style(s.Margin(13, 0, 0, 0))
		}).Ref(&a.navHandle).Style(s.Grow(1), s.MinHeight(0), s.Padding(0), s.Gap(3), s.Background(s.Transparent)).OnChange(func() {
			if id, shown := choice.Peek(), a.navShownNow(); id != shown {
				choice.Set(shown)
				a.chooseNav(id)
			}
		})
	})
}

// favoritesKey is what the favorites shown are made of.
func (a *App) favoritesKey() string {
	var b strings.Builder
	for _, r := range a.ws.favorites {
		b.WriteString(r.lower())
		b.WriteByte(' ')
	}
	fmt.Fprintf(&b, "|%s|%d|%t|%s", a.repo.lower(), a.ws.aliasVersion, a.ws.shortNames, a.tabsKey())
	return b.String()
}

// lit is whether the item id is chosen while the sidebar has the focus.
func (a *App) lit(choice *ui.Signal[string], id string) func() bool {
	return live(func() bool { return choice.Get() == id && a.navHandle.Focused() })
}

func (a *App) navItem(pal *palette, choice *ui.Signal[string], id string, icon *ui.SVG, label string, count func() string) ui.Element {
	item := ui.SidebarItem(id, icon, label).Style(s.Height(34), s.Padding(0, 10, 0, rowInset), s.Gap(10), s.Radius(8), s.BorderWidth(1), s.BorderColor(s.Transparent), s.FontSize(13.5),
		s.When(func() bool { return choice.Get() == id }, s.FontWeight(600), chosen(pal)))
	// The click acts, and leaves the Sidebar's choice to what is shown.
	item.OnClick(func() { a.chooseNav(id) })
	if count != nil {
		count = live(count)
		lit := a.lit(choice, id)
		item.Children(func() {
			ui.Text(count).Hidden(func() bool { return count() == "" }).
				Style(s.FontSize(12.5), s.FontWeight(400), s.TextColor(func() s.Color { return either(lit(), onChosen(pal).Alpha(0.75), pal.textFaint) }), s.FontFeatures("tnum"))
		})
	}
	return item
}

// favoriteItem is a starred repository; choosing it shows it in its tab,
// opening a tab for it if none has it.
func (a *App) favoriteItem(pal *palette, choice *ui.Signal[string], r Repository, group []Repository) {
	w := a.ws
	here := r.lower() == a.repo.lower()
	id := "fav:" + r.lower()
	lit := a.lit(choice, id)
	// The item's own label cuts names at their end, where repositories
	// that share a prefix differ, so the name is a child cut in its middle,
	// growing over the empty label.
	item := a.navItem(pal, choice, id, iconRepo, "", nil).
		Style(s.Height(30), s.Gap(8), s.FontSize(13), s.FontWeight(s.Weight(either(here, 600, 500))),
			s.TextColor(func() s.Color { return either(lit(), onChosen(pal), either(here, pal.text, pal.textMuted)) })).
		Label("Open " + r.String()).Tooltip(r.String())
	item.ContextMenu(func(m *ui.Menu) { a.repositoryMenu(m, r) })
	item.Children(func() {
		ui.Text(w.shortLabel(r, group)).Style(s.SingleLine(true), s.Grow(1000), s.Shrink(1), s.MinWidth(0)).TruncateMiddle()
		if w.find(r) >= 0 && !here {
			ui.Box().Style(s.Width(5), s.Height(5), s.Radius(2.5), s.Background(pal.textFaint), s.NoShrink(true)).Tooltip("Open in a tab")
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
func (a *App) sidebarFooter(pal *palette) {
	ui.Row().Style(s.Height(40), s.NoShrink(true), s.Padding(0, 12, 4, 12), s.Gap(2), s.Align(s.Center)).DragWindow().Children(func() {
		iconButton(iconExternal, live(func() string { return "Open " + a.repo.String() + " on GitHub" })).OnClick(func() { openBrowser(a.repo.url()) })
		iconButton(iconSearch, live(func() string { return "Search commands, " + a.kind.Plural() + " and files" + a.hint("palette") })).OnClick(a.togglePalette)
		iconButton(iconSettings, live(func() string { return "Settings" + a.hint("settings") })).OnClick(func() { a.ws.openSettings(settingsGeneral) })
		ui.Spacer()
		ci := ui.ButtonBase().Label("GitHub Actions").
			Tooltip(live(func() string {
				return "GitHub Actions: " + a.ciCountsLabel() + "\nClick to count the runs" + a.hint("ci.count") + ", right-click to open them"
			})).
			Style(s.Height(26), s.Padding(0, 2), s.Radius(6), s.Align(s.Center), s.Background(s.Transparent), s.Hover(s.Background(pal.rowHover)), eased)
		ci.ContextMenu(func(m *ui.Menu) {
			m.Item("Open Runs on GitHub").OnClick(func() { openBrowser(a.repo.url() + "/actions") })
		})
		type runs struct {
			loading, known, failed bool
			running, queued        int
		}
		ci.OnClick(a.startCICounts).Children(func() {
			on(func() runs {
				return runs{a.ciCountsLoading, a.ciCountsKnown, a.ciCountsError != "", a.ciInProgress, a.ciQueued}
			}, func(r runs) {
				faint := func(text string) {
					ui.Text(text).Style(s.FontSize(12), s.TextColor(pal.textFaint), s.Padding(0, 6))
				}
				switch {
				case r.loading:
					faint("Counting runs…")
				case !r.known:
					faint(either(r.failed, "CI runs unavailable", "Count CI runs"))
				case r.running == 0 && r.queued == 0:
					faint("No CI runs")
				default:
					if r.running > 0 {
						ciChip(pal, pal.attention, r.running, "running")
					}
					if r.queued > 0 {
						ciChip(pal, pal.textFaint, r.queued, "queued")
					}
				}
			})
		})
	})
}

func ciChip(pal *palette, dot s.Color, n int, what string) {
	ui.Row().Style(s.Height(24), s.Padding(0, 7), s.Gap(5), s.Align(s.Center)).Label(formatCount(n) + " " + what).Children(func() {
		ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(dot))
		ui.Text(formatCount(n)+" "+what).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(pal.textMuted), s.FontFeatures("tnum"))
	})
}

// repositoryMenu is what a repository's context menu offers wherever it is
// named: starring it and copying its link.
func (a *App) repositoryMenu(m *ui.Menu, r Repository) {
	m.Item(either(a.ws.isFavorite(r), "Remove from Favorites", "Add to Favorites")).OnClick(func() {
		a.ws.toggleFavorite(r)
	})
	m.Item("Rename…").OnClick(func() {
		a.ws.startRename(r)
	})
	m.Item("Copy GitHub URL").OnClick(func() {
		a.copyText(r.url())
	})
}
