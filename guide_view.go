package main

import (
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

// guideJob is a pull request's guide at one head commit: being written,
// written, or refused. Every tab shares them.
type guideJob struct {
	guide   *guide
	loading bool
	err     string
	started time.Time
	agent   string
	hunks   int
	// visited are the stops left behind; the one shown counts as read too.
	visited map[int]bool
}

func (j *guideJob) read(i, shown int) bool { return i == shown || j.visited[i] }

func (j *guideJob) readCount(shown int) int { return len(j.visited) + b2i(!j.visited[shown]) }

func (a *App) guideKey() string { return guideKey(a.repo, a.activeIssue, a.detail.Issue.HeadOID) }

func (a *App) guideJob() *guideJob { return a.ws.guides[a.guideKey()] }

func (a *App) canWriteGuide() bool {
	job := a.guideJob()
	return a.kind == KindPRs && a.diffLoaded && len(a.diffPatches) > 0 && (job == nil || !job.loading)
}

// startGuide has the agent chosen in Settings write a guide, which is
// kept for the next look.
func (a *App) startGuide() {
	if !a.canWriteGuide() {
		return
	}
	key, issue, repo, patches := a.guideKey(), a.detail.Issue, a.repo, a.diffPatches
	agent, err := findGuideAgent(a.ws.guideAgent)
	job := &guideJob{started: time.Now(), visited: map[int]bool{}}
	a.ws.guides[key] = job
	a.resetGuideStop()
	if err != nil {
		job.err = err.Error()
		return
	}
	digest, refs := guideDigest(issue, repo, patches)
	job.loading, job.agent, job.hunks = true, agent.Name(), len(refs)
	a.ws.bg.Go(func() {
		g, err := writeGuide(a.ws.life, agent, digest, len(refs))
		if err == nil {
			g.resolve(refs, patches)
			if len(g.Chapters) == 0 {
				err = fmt.Errorf("%s's guide named none of the changes. Try again.", agent.Name())
			}
		}
		var storeErr error
		if err == nil && issue.HeadOID != "" {
			storeErr = storeGuide(key, g)
		}
		a.post(func() {
			if storeErr != nil {
				a.ws.saveFailed("the guide", storeErr)
			}
			if a.ws.guides[key] != job {
				return
			}
			job.loading = false
			if err != nil {
				job.err = err.Error()
				return
			}
			job.guide = g
		})
	})
}

// loadGuide shows the guide kept for the pull request's head, which ghui
// guide or an earlier look wrote, else has one written when write.
func (a *App) loadGuide(write bool) {
	key, head, patches := a.guideKey(), a.detail.Issue.HeadOID, a.diffPatches
	if job := a.ws.guides[key]; job != nil && job.loading {
		return
	}
	if head == "" || len(patches) == 0 {
		if write {
			a.startGuide()
		}
		return
	}
	job := &guideJob{loading: true, started: time.Now(), agent: "ghui", visited: map[int]bool{}}
	a.ws.guides[key] = job
	a.resetGuideStop()
	a.ws.bg.Go(func() {
		g, err := readGuide(key)
		if g != nil {
			g.place(patches)
		}
		a.post(func() {
			if a.ws.guides[key] != job {
				return
			}
			job.loading = false
			switch {
			case g != nil && len(g.Chapters) > 0:
				job.guide = g
			case write:
				delete(a.ws.guides, key)
				a.startGuide()
			case err != nil:
				job.err = "The saved guide could not be read: " + err.Error()
			}
		})
	})
}

func (a *App) toggleGuide() {
	a.guideShown = !a.guideShown
	if job := a.guideJob(); a.guideShown && (job == nil || job.guide == nil && !job.loading) {
		a.loadGuide(job == nil)
	}
}

// guidePlaces are the guide's stops, and its other changes last when it
// has some.
func (j *guideJob) places() int {
	if j == nil || j.guide == nil {
		return 0
	}
	return len(j.guide.stops()) + min(len(j.guide.others), 1)
}

func (a *App) guideStep(by int) {
	job := a.guideJob()
	if n := job.places(); n > 0 {
		a.showGuideStop(min(max(a.guideStop+by, 0), n-1))
	}
}

func (a *App) showGuideStop(i int) {
	if job := a.guideJob(); job != nil {
		job.visited[a.guideStop] = true
	}
	a.guideStop = i
	a.guideList = ui.ListState{}
}

func (a *App) resetGuideStop() {
	a.guideStop, a.guideFiles = 0, nil
	a.guideList = ui.ListState{}
}

// guideFile is the file of one hunk, as a stop shows it, kept so that its
// viewer keeps its state.
func (a *App) guideFile(ref hunkRef) *diffFile {
	hide := a.ws.whitespace == 1
	key := fmt.Sprintf("%s|%d|%v", ref.File, ref.Hunk, hide)
	if f := a.guideFiles[key]; f != nil {
		return f
	}
	for _, p := range a.diffPatches {
		name := either(p.NewName != "", p.NewName, p.OldName)
		if name != ref.File || ref.Hunk >= len(p.Hunks) {
			continue
		}
		one := p
		one.Hunks = p.Hunks[ref.Hunk : ref.Hunk+1]
		f := newShownDiffFile(one, hide)
		f.key, f.view = a.diffKey(f.name), key
		if a.guideFiles == nil {
			a.guideFiles = map[string]*diffFile{}
		}
		a.guideFiles[key] = f
		return f
	}
	return nil
}

// ---- The sidebar ----

func (a *App) diffModeTabs(c *ui.Context) {
	mode := b2i(a.guideShown)
	ui.Row(c).Padding(0, 10, 8).Children(func() {
		tabs(c, "diff_mode", &mode, "Files or guide", []float32{106, 106}, []string{"Files", "Guide"}, func(i int) {
			if (i == 1) != a.guideShown {
				a.toggleGuide()
			}
		}, func(i int, on bool) {
			tabIcon(c, either(i == 0, iconFile, iconGuide), on)
			tabLabel(c, either(i == 0, "Files", "Guide"), on)
		})
	})
}

func importanceColor(pal *palette, importance string) ui.Color {
	switch importance {
	case "critical":
		return pal.delText
	case "context":
		return pal.textFaint
	}
	return blue
}

func (a *App) guideSidebar(c *ui.Context, pal *palette) {
	job := a.guideJob()
	ui.Column(c.Key("guide_side")).Grow(1).MinHeight(0).Children(func() {
		if job == nil || job.guide == nil {
			ui.Text(c, either(job != nil && job.loading, "Writing the guide…", "No guide yet.")).FontSize(13).TextColor(pal.textMuted).Padding(6, 0, 0, 22)
			return
		}
		g := job.guide
		ui.Scroll(c).Grow(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(2, 10, 12).Gap(2).Children(func() {
				ui.Column(c).Padding(4, 10, 10).Gap(4).Children(func() {
					ui.Text(c, g.Title).FontSize(13.5).FontWeight(650)
					ui.Text(c, strings.ReplaceAll(g.Summary, "`", "")).FontSize(12.5).TextColor(pal.textMuted)
				})
				place := 0
				for _, ch := range g.Chapters {
					ui.Text(c, ch.Title).FontSize(11.5).FontWeight(650).TextColor(pal.textFaint).Padding(10, 0, 4, 10)
					for _, s := range ch.Stops {
						i := place
						a.guideRow(c, pal, i, s.Title, importanceColor(pal, s.Importance), job.read(i, a.guideStop), "")
						place++
					}
				}
				if len(g.others) > 0 {
					ui.Box(c).Height(1).Background(pal.divider).Margin(8, 10)
					a.guideRow(c, pal, place, "Other changes", pal.textFaint, job.read(place, a.guideStop), strconv.Itoa(len(g.others)))
				}
			})
		})
		ui.Row(c).Height(40).Shrink(0).Padding(0, 16, 4, 16).Gap(6).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(pal.divider).Children(func() {
			ui.Text(c, fmt.Sprintf("%d of %d read", job.readCount(a.guideStop), job.places())).FontSize(12).TextColor(pal.textMuted).Grow(1).FontFeatures("tnum")
			if g.Agent != "" {
				ui.Text(c, "by "+g.Agent).FontSize(12).TextColor(pal.textFaint)
			}
		})
	})
}

func (a *App) guideRow(c *ui.Context, pal *palette, i int, title string, mark ui.Color, visited bool, count string) {
	current := a.guideStop == i
	row := ui.ButtonBase(c.Key("stop_"+strconv.Itoa(i))).Padding(6, 8, 6, 10).Gap(9).Radius(6).AlignItems(ui.Center).Justify(ui.Start).Label(title)
	row.Border(1, ui.Transparent)
	bg := ui.Transparent
	switch {
	case current:
		bg = pal.rowSelected
		chosen(row, pal)
	case row.Hovered():
		bg = pal.rowHover
	}
	row.Background(row.AnimateColor("bg", bg, quick))
	row.OnClick(func() { a.showGuideStop(i) }).Children(func() {
		if visited && !current {
			ui.Icon(c, iconCheck).Size(12, 12).TextColor(pal.viewed).Shrink(0)
		} else {
			ui.Box(c).Size(12, 12).Center().Shrink(0).Children(func() { ui.Box(c).Size(7, 7).Radius(3.5).Background(mark) })
		}
		ui.Text(c, title).FontSize(13).TextColor(either(visited && !current, pal.textMuted, pal.text)).FontWeight(either(current, 600, 400)).
			Grow(1).MinWidth(0)
		if count != "" {
			ui.Text(c, count).FontSize(12).TextColor(pal.textFaint).FontFeatures("tnum").Shrink(0)
		}
	})
}

// ---- The main area ----

func (a *App) guideView(c *ui.Context, pal *palette) {
	job := a.guideJob()
	if job == nil {
		a.loadGuide(false)
		job = a.guideJob()
	}
	switch {
	case job == nil || job.guide == nil && !job.loading:
		a.guideStart(c, pal, job)
	case job.loading:
		c.After(time.Second)
		ui.Column(c).Grow(1).Center().Gap(10).Children(func() {
			ui.Spinner(c).Label("Writing the guide")
			if job.agent == "ghui" {
				ui.Text(c, "Looking for a saved guide…").FontSize(14).FontWeight(600)
				return
			}
			ui.Text(c, fmt.Sprintf("%s is reading %s…", job.agent, plural(job.hunks, "change"))).FontSize(14).FontWeight(600)
			ui.Text(c, fmt.Sprintf("%ds · usually under a minute", int(time.Since(job.started).Seconds()))).FontSize(12.5).TextColor(pal.textMuted).FontFeatures("tnum")
		})
	default:
		a.guideStopView(c, pal, job)
	}
}

func (a *App) guideStart(c *ui.Context, pal *palette, job *guideJob) {
	ui.Column(c).Grow(1).Center().Children(func() {
		ui.Column(c).MaxWidth(460).Gap(12).AlignItems(ui.Center).Padding(0, 24).Children(func() {
			ui.Box(c).Size(44, 44).Radius(22).Center().Background(blue.Alpha(0.14)).Children(func() {
				ui.Icon(c, iconGuide).Size(22, 22).TextColor(blue)
			})
			ui.Text(c, "Guided review").FontSize(17).FontWeight(650)
			ui.Text(c, "An agent reads the changes and walks you through them in order: the core change first, then what follows from it, with formatting and other mechanical edits set aside.").
				FontSize(13.5).TextColor(pal.textMuted).TextAlign(ui.Center)
			if job != nil && job.err != "" {
				notice(c, job.err)
			}
			button(c, either(job != nil && job.err != "", "Try again", "Write a guide"), primaryButton, !a.canWriteGuide()).
				Tooltip("Ask " + a.guideAgentName() + " to write a guide of this pull request").OnClick(a.startGuide)
			ui.Text(c, fmt.Sprintf("Or have your own agent write one: ghui guide %s#%d", a.repo, a.activeIssue)).
				FontSize(12.5).TextColor(pal.textFaint).Font(codeFont).Selectable()
		})
	})
}

func (a *App) guideStopView(c *ui.Context, pal *palette, job *guideJob) {
	g := job.guide
	stops := g.stops()
	if a.guideStop >= job.places() {
		a.guideStop = 0
	}
	var refs []hunkRef
	var title, summary, chapter, importance string
	if a.guideStop < len(stops) {
		s := stops[a.guideStop]
		refs, title, summary, importance = s.Refs, s.Title, s.Summary, s.Importance
		place := 0
		for _, ch := range g.Chapters {
			if a.guideStop < place+len(ch.Stops) {
				chapter = ch.Title
				break
			}
			place += len(ch.Stops)
		}
	} else {
		refs, title = g.others, "Other changes"
		summary = "What the guide left out: formatting, tests that follow the change, generated files and other mechanical edits."
	}
	rows := len(refs) + 2
	ls := &a.guideList
	keys := uniqueKeys(refs)
	ls.Key = func(i int) any {
		switch i {
		case 0:
			return "header"
		case rows - 1:
			return "nav"
		}
		return keys[i-1]
	}
	ui.List(c.Key("guide_"+strconv.Itoa(a.guideStop)), ls, rows, func(i int) {
		ui.Column(c).MaxWidth(1100).Margin(0, ui.Auto).FillWidth().Children(func() {
			switch {
			case i == 0:
				a.guideStopHeader(c, pal, chapter, title, summary, importance)
			case i == rows-1:
				a.guideNav(c, pal, job)
			default:
				if f := a.guideFile(refs[i-1]); f != nil {
					a.guideHunk(c, pal, f, refs[i-1])
				}
			}
		})
	}).Grow(1).MinHeight(0).Padding(0, 14, 24).Gap(12)
}

func (a *App) guideStopHeader(c *ui.Context, pal *palette, chapter, title, summary, importance string) {
	n := a.guideJob().places()
	ui.Column(c).Padding(18, 4, 4).Gap(8).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			label := fmt.Sprintf("%d of %d", a.guideStop+1, n)
			if chapter != "" {
				label = chapter + " · " + label
			}
			ui.Text(c, label).FontSize(12.5).FontWeight(600).TextColor(pal.textMuted).FontFeatures("tnum")
			switch importance {
			case "critical":
				pill(c, "Critical", pal.delText.Alpha(0.14), pal.delText)
			case "context":
				pill(c, "Context", pal.chip, pal.textMuted)
			}
		})
		ui.Text(c, title).FontSize(20).FontWeight(650)
		markdown.View(c.Key("summary"), summary, a.markdownOptions())
	})
}

func (a *App) guideHunk(c *ui.Context, pal *palette, f *diffFile, ref hunkRef) {
	ui.Column(c.Key(f.view)).FillWidth().AlignItems(ui.Stretch).Children(func() {
		ui.Row(c).Height(diffHeaderHeight).Padding(0, 8, 0, 14).Gap(8).AlignItems(ui.Center).Background(pal.fileHeader).
			Border(1, pal.divider).Radius(cardRadius, cardRadius, 0, 0).Children(func() {
			dir, name := path.Split(f.name)
			ui.RichText(c, ui.Span{Text: dir, Color: pal.textMuted}, ui.Span{Text: name, Color: pal.text, Weight: 650}).
				Font(codeFont).FontSize(12.5).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			ui.Spacer(c)
			if f.added+f.gone > 0 {
				ui.Row(c).Padding(4, 9).Radius(14).Background(pal.chip).Shrink(0).Children(func() { lineCounts(c, f.added, f.gone, 12) })
			}
			i := a.fileIndex(ref.File)
			iconButton(c, iconFile, "Show in Files").Disabled(i < 0).OnClick(func() {
				a.guideShown = false
				a.revealFile(i)
			})
		})
		a.fileDiff(c, pal, f)
	})
}

func (a *App) fileIndex(name string) int {
	for i, f := range a.diffFiles {
		if f.name == name {
			return i
		}
	}
	return -1
}

func (a *App) guideNav(c *ui.Context, pal *palette, job *guideJob) {
	n := job.places()
	ui.Row(c).Padding(8, 0).Gap(8).AlignItems(ui.Center).Children(func() {
		button(c, "← Previous", neutralButton, a.guideStop == 0).Tooltip("Previous stop (K)").OnClick(func() { a.guideStep(-1) })
		ui.Spacer(c)
		iconButton(c, iconRefresh, "Write the guide again").OnClick(func() {
			delete(a.ws.guides, a.guideKey())
			a.startGuide()
		})
		if a.guideStop < n-1 {
			button(c, "Next stop →", primaryButton, false).Tooltip("Next stop (J)").OnClick(func() { a.guideStep(1) })
		} else {
			ui.Text(c, "That's every stop.").FontSize(13).TextColor(pal.textMuted)
		}
	})
}

// guideAgentName is the agent Settings choose, as the Write button says it.
func (a *App) guideAgentName() string {
	for _, k := range guideAgentKinds {
		if k.id == a.ws.guideAgent {
			return k.name
		}
	}
	return "the first agent installed (Claude, Codex or Pi)"
}
