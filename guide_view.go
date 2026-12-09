package main

import (
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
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
	a.guideList = newPlace()
}

func (a *App) resetGuideStop() {
	a.guideStop, a.guideFiles = 0, nil
	a.guideList = newPlace()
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

func (a *App) diffModeTabs() {
	ui.Row().Style(s.Padding(0, 10, 8)).Children(func() {
		tabs(func() int { return b2i(a.guideShown) }, "Files or guide", []float32{106, 106}, []string{"Files", "Guide"}, func(i int) {
			if (i == 1) != a.guideShown {
				a.toggleGuide()
			}
		}, func(i int, on func() bool) {
			tabIcon(either(i == 0, iconFile, iconGuide), on)
			tabLabel(either(i == 0, "Files", "Guide"), on)
		})
	})
}

func importanceColor(pal *palette, importance string) s.Color {
	switch importance {
	case "critical":
		return pal.delText
	case "context":
		return pal.textFaint
	}
	return blue
}

// guideState is what decides the structure of a guide's views: the job,
// its guide, and whether it is being written.
type guideState struct {
	job     *guideJob
	guide   *guide
	loading bool
	err     string
}

func (a *App) guideStateNow() guideState {
	job := a.guideJob()
	if job == nil {
		return guideState{}
	}
	return guideState{job, job.guide, job.loading, job.err}
}

func (a *App) guideSidebar(pal *palette) {
	ui.Column().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		on(a.guideStateNow, func(shown guideState) {
			job, g := shown.job, shown.guide
			if g == nil {
				ui.Text(either(shown.loading, "Writing the guide…", "No guide yet.")).Style(s.FontSize(13), s.TextColor(pal.textMuted), s.Padding(6, 0, 0, 22))
				return
			}
			ui.ScrollView().Style(s.Grow(1), s.MinHeight(0)).Children(func() {
				ui.Column().Style(s.Padding(2, 10, 12), s.Gap(2)).Children(func() {
					ui.Column().Style(s.Padding(4, 10, 10), s.Gap(4)).Children(func() {
						ui.Text(g.Title).Style(s.FontSize(13.5), s.FontWeight(650))
						ui.Text(strings.ReplaceAll(g.Summary, "`", "")).Style(s.FontSize(12.5), s.TextColor(pal.textMuted))
					})
					place := 0
					for _, ch := range g.Chapters {
						ui.Text(ch.Title).Style(s.FontSize(11.5), s.FontWeight(650), s.TextColor(pal.textFaint), s.Padding(10, 0, 4, 10))
						for _, stop := range ch.Stops {
							a.guideRow(pal, job, place, stop.Title, importanceColor(pal, stop.Importance), "")
							place++
						}
					}
					if len(g.others) > 0 {
						ui.Box().Style(s.Height(1), s.Background(pal.divider), s.Margin(8, 10))
						a.guideRow(pal, job, place, "Other changes", pal.textFaint, strconv.Itoa(len(g.others)))
					}
				})
			})
			ui.Row().Style(s.Height(40), s.NoShrink(true), s.Padding(0, 16, 4, 16), s.Gap(6), s.Align(s.Center), s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.divider)).Children(func() {
				ui.Text(live(func() string { return fmt.Sprintf("%d of %d read", job.readCount(a.guideStop), job.places()) })).
					Style(s.FontSize(12), s.TextColor(pal.textMuted), s.Grow(1), s.FontFeatures("tnum"))
				if g.Agent != "" {
					ui.Text("by "+g.Agent).Style(s.FontSize(12), s.TextColor(pal.textFaint))
				}
			})
		})
	})
}

func (a *App) guideRow(pal *palette, job *guideJob, i int, title string, mark s.Color, count string) {
	current := liveIf(func() bool { return a.guideStop == i })
	other := liveIf(func() bool { return a.guideStop != i })
	done := liveIf(func() bool { return a.guideStop != i && job.read(i, a.guideStop) })
	ui.ButtonBase().Label(title).Style(s.Padding(6, 8, 6, 10), s.Gap(9), s.Radius(6), s.Align(s.Center), s.Justify(s.Start),
		s.Background(color(func() s.Color { return either(current(), pal.rowSelected, s.Transparent) })),
		s.When(other, s.BorderWidth(1), s.BorderColor(s.Transparent), s.Hover(s.Background(pal.rowHover))),
		s.When(current, chosen(pal)), eased).
		OnClick(func() { a.showGuideStop(i) }).Children(func() {
		ui.Icon(iconCheck).Style(s.Width(12), s.Height(12), s.TextColor(pal.viewed), s.NoShrink(true)).Hidden(func() bool { return !done() })
		ui.Box().Style(s.Width(12), s.Height(12), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Hidden(done).Children(func() {
			ui.Box().Style(s.Width(7), s.Height(7), s.Radius(3.5), s.Background(mark))
		})
		ui.Text(title).Style(s.FontSize(13), s.Grow(1), s.MinWidth(0),
			s.TextColor(color(func() s.Color { return either(done(), pal.textMuted, pal.text) })),
			s.FontWeight(live(func() s.Weight { return either[s.Weight](current(), 600, 400) })))
		if count != "" {
			ui.Text(count).Style(s.FontSize(12), s.TextColor(pal.textFaint), s.FontFeatures("tnum"), s.NoShrink(true))
		}
	})
}

// ---- The main area ----

func (a *App) guideView(pal *palette) {
	ui.Watch(live(func() bool { return a.guideJob() == nil }), func(none, _ bool) {
		if none {
			act(func() { a.loadGuide(false) })
		}
	})
	on(a.guideStateNow, func(shown guideState) {
		job := shown.job
		switch {
		case job == nil || shown.guide == nil && !shown.loading:
			a.guideStart(pal, job)
		case shown.loading:
			a.guideWriting(pal, job)
		default:
			a.guideStopView(pal, job)
		}
	})
}

func (a *App) guideWriting(pal *palette, job *guideJob) {
	c := ui.Current()
	var cancel func()
	var tick func()
	tick = func() { cancel = c.After(time.Second, tick) }
	tick()
	ui.OnCleanup(func() { cancel() })
	ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(10)).Children(func() {
		ui.Spinner().Label("Writing the guide")
		if job.agent == "ghui" {
			ui.Text("Looking for a saved guide…").Style(s.FontSize(14), s.FontWeight(600))
			return
		}
		ui.Text(fmt.Sprintf("%s is reading %s…", job.agent, plural(job.hunks, "change"))).Style(s.FontSize(14), s.FontWeight(600))
		ui.Text(live(func() string {
			return fmt.Sprintf("%ds · usually under a minute", int(time.Since(job.started).Seconds()))
		})).
			Style(s.FontSize(12.5), s.TextColor(pal.textMuted), s.FontFeatures("tnum"))
	})
}

func (a *App) guideStart(pal *palette, job *guideJob) {
	failed := job != nil && job.err != ""
	ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		ui.Column().Style(s.MaxWidth(460), s.Gap(12), s.Align(s.Center), s.Padding(0, 24)).Children(func() {
			ui.Box().Style(s.Width(44), s.Height(44), s.Radius(22), s.Align(s.Center), s.Justify(s.Center), s.Background(blue.Alpha(0.14))).Children(func() {
				ui.Icon(iconGuide).Style(s.Width(22), s.Height(22), s.TextColor(blue))
			})
			ui.Text("Guided review").Style(s.FontSize(17), s.FontWeight(650))
			ui.Text("An agent reads the changes and walks you through them in order: the core change first, then what follows from it, with formatting and other mechanical edits set aside.").
				Style(s.FontSize(13.5), s.TextColor(pal.textMuted), s.TextAlign(s.Center))
			if failed {
				notice(job.err)
			}
			button(either(failed, "Try again", "Write a guide"), primaryButton, func() bool { return !a.canWriteGuide() }).
				Tooltip(live(func() string { return "Ask " + a.guideAgentName() + " to write a guide of this pull request" })).OnClick(a.startGuide)
			ui.Text(live(func() string {
				return fmt.Sprintf("Or have your own agent write one: ghui guide %s#%d", a.repo, a.activeIssue)
			})).
				Style(s.FontSize(12.5), s.TextColor(pal.textFaint), s.Font(codeFont)).Selectable()
		})
	})
}

// guidePage is what one stop's list is made of: the stop, its guide, and
// whether whitespace is hidden, which its files show.
type guidePage struct {
	guide *guide
	stop  int
	hide  bool
}

type guideItem struct {
	kind int // guideHeaderItem, guideHunkItem or guideNavItem
	ref  repeat[hunkRef]
}

const (
	guideHeaderItem = iota
	guideHunkItem
	guideNavItem
)

func (a *App) guideStopView(pal *palette, job *guideJob) {
	ui.Watch(live(func() bool { return a.guideStop >= job.places() }), func(past, _ bool) {
		if past {
			act(func() { a.guideStop = 0 })
		}
	})
	page := func() guidePage {
		return guidePage{job.guide, min(a.guideStop, max(job.places()-1, 0)), a.ws.whitespace == 1}
	}
	on(page, func(p guidePage) {
		g := p.guide
		stops := g.stops()
		var refs []hunkRef
		var title, summary, chapter, importance string
		if p.stop < len(stops) {
			st := stops[p.stop]
			refs, title, summary, importance = st.Refs, st.Title, st.Summary, st.Importance
			place := 0
			for _, ch := range g.Chapters {
				if p.stop < place+len(ch.Stops) {
					chapter = ch.Title
					break
				}
				place += len(ch.Stops)
			}
		} else {
			refs, title = g.others, "Other changes"
			summary = "What the guide left out: formatting, tests that follow the change, generated files and other mechanical edits."
		}
		items := []guideItem{{kind: guideHeaderItem}}
		for _, k := range uniqueKeys(refs) {
			items = append(items, guideItem{kind: guideHunkItem, ref: k})
		}
		items = append(items, guideItem{kind: guideNavItem})
		list := ui.List(items, func(it guideItem) guideItem { return it }, func(it guideItem, _ ui.ListRow) {
			ui.Column().Style(s.MaxWidth(1100), s.Margin(0, s.AutoMargin), s.Width(s.Fill)).Children(func() {
				switch it.kind {
				case guideHeaderItem:
					a.guideStopHeader(pal, job, p.stop, chapter, title, summary, importance)
				case guideNavItem:
					a.guideNav(pal, job, p.stop)
				default:
					if f := a.guideFile(it.ref.value); f != nil {
						a.guideHunk(pal, f, it.ref.value)
					}
				}
			})
		}).Style(s.Grow(1), s.MinHeight(0), s.Padding(0, 14, 24), s.Gap(12))
		keepPlace(list, a.guideList)
	})
}

func (a *App) guideStopHeader(pal *palette, job *guideJob, stop int, chapter, title, summary, importance string) {
	ui.Column().Style(s.Padding(18, 4, 4), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			label := fmt.Sprintf("%d of %d", stop+1, job.places())
			if chapter != "" {
				label = chapter + " · " + label
			}
			ui.Text(label).Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(pal.textMuted), s.FontFeatures("tnum"))
			switch importance {
			case "critical":
				pill("Critical", pal.delText.Alpha(0.14), pal.delText)
			case "context":
				pill("Context", pal.chip, pal.textMuted)
			}
		})
		ui.Text(title).Style(s.FontSize(20), s.FontWeight(650))
		markdown.View(summary, a.markdownOptions())
	})
}

func (a *App) guideHunk(pal *palette, f *diffFile, ref hunkRef) {
	ui.Column().Style(s.Width(s.Fill), s.Align(s.Stretch)).Children(func() {
		ui.Row().Style(s.Height(diffHeaderHeight), s.Padding(0, 8, 0, 14), s.Gap(8), s.Align(s.Center), s.Background(pal.fileHeader),
			s.BorderWidth(1), s.BorderColor(pal.divider), s.Radius(cardRadius, cardRadius, 0, 0)).Children(func() {
			dir, name := path.Split(f.name)
			ui.RichText(func() {
				ui.Text(dir).Style(s.TextColor(pal.textMuted))
				ui.Text(name).Style(s.TextColor(pal.text), s.FontWeight(650))
			}).Style(s.Font(codeFont), s.FontSize(12.5), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
			ui.Spacer()
			if f.added+f.gone > 0 {
				ui.Row().Style(s.Padding(4, 9), s.Radius(14), s.Background(pal.chip), s.NoShrink(true)).Children(func() { lineCounts(f.added, f.gone, 12) })
			}
			iconButton(iconFile, "Show in Files").Disabled(live(func() bool { return a.fileIndex(ref.File) < 0 })).OnClick(func() {
				a.guideShown = false
				a.revealFile(a.fileIndex(ref.File))
			})
		})
		a.fileDiff(pal, f)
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

func (a *App) guideNav(pal *palette, job *guideJob, stop int) {
	n := job.places()
	ui.Row().Style(s.Padding(8, 0), s.Gap(8), s.Align(s.Center)).Children(func() {
		button("← Previous", neutralButton, func() bool { return stop == 0 }).Tooltip("Previous stop (K)").OnClick(func() { a.guideStep(-1) })
		ui.Spacer()
		iconButton(iconRefresh, "Write the guide again").OnClick(func() {
			delete(a.ws.guides, a.guideKey())
			a.startGuide()
		})
		if stop < n-1 {
			button("Next stop →", primaryButton, nil).Tooltip("Next stop (J)").OnClick(func() { a.guideStep(1) })
		} else {
			ui.Text("That's every stop.").Style(s.FontSize(13), s.TextColor(pal.textMuted))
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
