package main

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type settingsSection int

const (
	settingsShortcuts settingsSection = iota
	settingsGeneral
)

type settingsState struct {
	open    bool
	section settingsSection
	query   string
	// recording is the command whose key is being pressed, and slot which
	// of its keys it replaces, or len(keys) to add one.
	recording string
	slot      int
	notice    string
	scroll    *ui.ScrollState
}

func (w *Workspace) openSettings(section settingsSection) {
	s := &w.settings
	if s.open && s.section == section {
		s.open = false
		return
	}
	s.open, s.section, s.recording, s.notice = true, section, "", ""
	if a := w.current(); a != nil {
		a.pal.open, a.openPRVisible = false, false
	}
}

func (w *Workspace) setKeys(cmd *command, keys []Binding) {
	w.keys.set(cmd, keys)
	w.keysChanged()
}

func (w *Workspace) resetKeys() {
	w.keys.reset()
	w.settings.notice = ""
	w.keysChanged()
}

// keysChanged gives the menu the keys as they now are, and keeps them.
func (w *Workspace) keysChanged() {
	if w.menuItems != nil {
		w.updateMenuKeys()
	}
	value := w.keys.saved()
	w.keySaves.run(w, func() error { return storeSettings(map[string]string{"keybindings": value}) })
}

func (w *Workspace) startRecording(cmd *command, slot int) {
	w.settings.recording, w.settings.slot, w.settings.notice = cmd.id, slot, ""
}

// record gives the command being recorded b, taking it from the commands
// it ran where this one can run.
func (w *Workspace) record(b Binding) {
	s := &w.settings
	cmd := commandByID(s.recording)
	s.recording = ""
	if cmd == nil {
		return
	}
	var taken []string
	for _, other := range w.keys.assign(cmd, s.slot, b) {
		taken = append(taken, "“"+other.title+"”")
	}
	w.keysChanged()
	if len(taken) > 0 {
		s.notice = b.Label() + " was taken from " + strings.Join(taken, ", ") + "."
	}
}

func (w *Workspace) removeKey(cmd *command, slot int) {
	w.keys.remove(cmd, slot)
	w.keysChanged()
	w.settings.recording = ""
}

// savePreferences keeps the general settings for the next launch, once
// they change.
func (w *Workspace) preferences() map[string]string {
	return map[string]string{"density": strconv.Itoa(w.density), "diff_layout": strconv.Itoa(w.diffLayout),
		"diff_whitespace": strconv.Itoa(w.whitespace), "guide_agent": w.guideAgent,
		"short_names": strconv.FormatBool(w.shortNames), "sidebar_width": strconv.Itoa(int(w.sidebarWidth)),
		"detail_panel": strconv.FormatBool(w.detailPanel), "inbox_muted": w.mutedSetting()}
}

func (w *Workspace) savePreferences() {
	values := w.preferences()
	if maps.Equal(values, w.saved) {
		return
	}
	w.saved = values
	w.prefSaves.run(w, func() error { return storeSettings(values) })
}

func (w *Workspace) applySettings(saved map[string]string) {
	if v, ok := saved["keybindings"]; ok {
		w.keys.load(v)
	}
	if n, err := strconv.Atoi(saved["density"]); err == nil {
		w.density = min(max(n, 0), 1)
	}
	if n, err := strconv.Atoi(saved["diff_layout"]); err == nil {
		w.diffLayout = min(max(n, 0), 1)
	}
	if n, err := strconv.Atoi(saved["diff_whitespace"]); err == nil {
		w.whitespace = min(max(n, 0), 1)
	}
	if id := saved["guide_agent"]; slices.Contains(guideAgentIDs(), id) {
		w.guideAgent = id
	}
	w.shortNames = saved["short_names"] == "true"
	w.detailPanel = saved["detail_panel"] != "false"
	w.loadMuted(saved["inbox_muted"])
	if n, err := strconv.Atoi(saved["sidebar_width"]); err == nil {
		w.sidebarWidth = float32(min(max(n, sidebarMinWidth), sidebarMaxWidth))
	}
	w.loadAliases(saved)
	w.saved = w.preferences()
}

// ---- The view ----

var sectionEnter = s.Of(s.Enter(s.Opacity(0)), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond}, Opacity: true}))

func (a *App) settingsView(pal *palette) {
	w := a.ws
	st := &w.settings
	open := bindBool(func() bool { return st.open }, func(v bool) {
		st.open = v
		if !v {
			st.recording = ""
		}
	})
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		overlay, popover, side := s.RGBA(10, 10, 30, 0.12), s.Hex("#ffffff"), s.Hex("#f6f6f8")
		if pal.dark {
			overlay, popover, side = s.RGBA(0, 0, 0, 0.35), s.Hex("#26262b"), s.Hex("#202024")
		}
		backdrop.Style(s.Background(overlay))
		panel.Label("Settings").Style(s.Width(860), s.MaxWidth(s.Percent(94)), s.Height(620), s.MaxHeight(s.Percent(90)), s.Radius(14),
			s.Background(popover), s.BorderWidth(1), s.BorderColor(pal.divider), s.Overflow(s.Clip),
			s.Shadow(s.BoxShadow{Y: 1, Blur: 3, Color: s.RGBA(0, 0, 0, 0.12)}, s.BoxShadow{Y: 16, Blur: 40, Color: s.RGBA(20, 20, 40, 0.22)}))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
			ui.Column().Style(s.Width(200), s.NoShrink(true), s.Padding(18, 10), s.Gap(2), s.Background(side), s.BorderColor(pal.divider), s.BorderWidth(0, 1, 0, 0)).Children(func() {
				ui.Text("Settings").Style(s.FontSize(15), s.FontWeight(650), s.Padding(0, 10, 12, 10))
				a.settingsNav(pal, settingsShortcuts, iconKeyboard, "Keyboard shortcuts")
				a.settingsNav(pal, settingsGeneral, iconSettings, "General")
			})
			on(func() settingsSection { return st.section }, func(section settingsSection) {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Stretch), sectionEnter).Children(func() {
					if section == settingsGeneral {
						a.generalSettings(pal)
						return
					}
					a.shortcutSettings(pal)
				})
			})
		})
	})
}

func (a *App) settingsNav(pal *palette, section settingsSection, svg *ui.SVG, title string) {
	st := &a.ws.settings
	on := liveIf(func() bool { return st.section == section })
	off := liveIf(func() bool { return st.section != section })
	ui.ButtonBase().Label(title).Style(s.Height(32), s.Padding(0, 10), s.Gap(9), s.Radius(8), s.Align(s.Center), s.Justify(s.Start),
		s.Background(color(func() s.Color { return either(on(), pal.rowSelected, s.Transparent) })),
		s.When(off, s.BorderWidth(1), s.BorderColor(s.Transparent), s.Hover(s.Background(pal.rowHover))),
		s.When(on, chosen(pal)), eased).
		OnClick(func() { st.section, st.recording = section, "" }).Children(func() {
		ui.Icon(svg).Style(s.Width(15), s.Height(15), s.TextColor(color(func() s.Color { return either(on(), pal.text, pal.textMuted) })))
		ui.Text(title).Style(s.FontSize(13), s.FontWeight(live(func() s.Weight { return either[s.Weight](on(), 600, 500) })), s.TextColor(pal.text))
	})
}

func settingsHeader(pal *palette, title, subtitle string, actions func()) {
	ui.Row().Style(s.Padding(22, 24, 6, 24), s.Gap(12), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		ui.Column().Style(s.Grow(1), s.Gap(3)).Children(func() {
			ui.Text(title).Style(s.FontSize(18), s.FontWeight(650))
			ui.Text(subtitle).Style(s.FontSize(12.5), s.TextColor(pal.textMuted))
		})
		if actions != nil {
			actions()
		}
	})
}

func (a *App) shortcutSettings(pal *palette) {
	w := a.ws
	st := &w.settings
	settingsHeader(pal, "Keyboard shortcuts", "Click a key to record another. Esc cancels, ⌫ removes it.", func() {
		ui.ButtonBase().Label("Reset all shortcuts").Tooltip("Give every command its default keys").
			Disabled(live(func() bool { return len(w.keys.overrides) == 0 })).
			Style(s.Height(28), s.Padding(0, 10), s.Radius(7), s.BorderWidth(1), s.BorderColor(pal.divider), s.Background(s.Transparent),
				s.Hover(s.Background(pal.rowHover)), s.Disabled(s.Opacity(0.45), s.Background(s.Transparent)), eased).
			OnClick(w.resetKeys).Children(func() { ui.Text("Reset all").Style(s.FontSize(12.5), s.FontWeight(500)) })
	})
	ui.Column().Style(s.Padding(10, 24, 8, 24), s.Gap(8), s.NoShrink(true)).Children(func() {
		_, input := searchField(&st.query, "Search commands or keys, as ⌘R", nil)
		input.Label("Search shortcuts")
		when(func() bool { return st.notice != "" }, func() {
			ui.Row().Style(s.Padding(8, 12), s.Radius(8), s.Background(pal.attention.Alpha(0.12))).Children(func() {
				ui.Text(live(func() string { return st.notice })).Style(s.FontSize(12.5), s.TextColor(pal.text))
			})
		})
	})
	if st.scroll == nil {
		st.scroll = ui.NewScrollState()
	}
	ui.ScrollView().TrackScroll(st.scroll).Style(s.Grow(1), s.MinHeight(0), s.Padding(0, 24, 20, 24)).Children(func() {
		on(func() string { return strings.ToLower(strings.TrimSpace(st.query)) }, func(query string) {
			found := false
			for _, group := range commandGroups {
				var shown []*command
				for _, cmd := range commands {
					if cmd.group == group && (query == "" || keywords(query, a.commandWords(cmd)) >= 0 || fuzzy(query, cmd.title) >= 0) {
						shown = append(shown, cmd)
					}
				}
				if len(shown) == 0 {
					continue
				}
				found = true
				ui.Text(group).Style(s.FontSize(11.5), s.FontWeight(650), s.TextColor(pal.textFaint), s.Padding(16, 4, 6, 4))
				ui.Column().Style(s.Radius(10), s.BorderWidth(1), s.BorderColor(pal.divider), s.Overflow(s.Clip)).Children(func() {
					for i, cmd := range shown {
						a.shortcutRow(pal, cmd, i < len(shown)-1)
					}
				})
			}
			if !found {
				ui.Text("No command matches.").Style(s.FontSize(13), s.TextColor(pal.textFaint), s.Padding(16, 4))
			}
		})
	})
}

func (a *App) shortcutRow(pal *palette, cmd *command, divider bool) {
	w := a.ws
	st := &w.settings
	recording := liveIf(func() bool { return st.recording == cmd.id })
	hovered := ui.NewSignal(false)
	row := ui.Row().Style(s.MinHeight(44), s.Padding(6, 10, 6, 14), s.Gap(10), s.Align(s.Center), s.Background(s.Transparent),
		s.Hover(s.Background(pal.rowHover)), s.When(recording, s.Background(pal.rowHover)), eased).
		OnHover(func(in bool) { hovered.Set(in) })
	if divider {
		row.Style(s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.divider))
	}
	row.Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(cmd.title).Style(s.FontSize(13), s.FontWeight(500), s.SingleLine(true))
			if label := scopeLabels[cmd.scope]; label != "" {
				ui.Text("In "+strings.ToLower(label)).Style(s.FontSize(11.5), s.TextColor(pal.textFaint), s.SingleLine(true))
			}
		})
		// The keys, and the recorder in the place of the one replaced: made
		// anew as they, their conflicts or the recording change.
		on(func() string {
			var b strings.Builder
			for _, k := range w.keys.of(cmd) {
				b.WriteString(k.Label())
				b.WriteString(either(len(w.keys.conflicts(cmd, k)) > 0, "!", "") + "\x00")
			}
			if st.recording == cmd.id {
				b.WriteString("rec" + itoa(st.slot))
			}
			return b.String()
		}, func(string) {
			keys := w.keys.of(cmd)
			rec := st.recording == cmd.id
			for i, b := range keys {
				if rec && st.slot == i {
					a.recorder(pal)
					continue
				}
				a.keyChip(pal, cmd, i, b)
			}
			if rec && st.slot >= len(keys) {
				a.recorder(pal)
			}
			if len(keys) == 0 && !rec {
				ui.Text("No shortcut").Style(s.FontSize(12), s.TextColor(pal.textFaint))
			}
		})
		// Faded rather than invisible, so the keyboard still reaches it.
		iconButton(iconPlus, "Add a shortcut for "+cmd.title).Style(s.NoShrink(true), s.Invisible(recording),
			s.Opacity(func() float64 { return either(hovered.Get() || row.FocusWithin(), 1.0, 0) })).
			OnClick(func() { w.startRecording(cmd, len(w.keys.of(cmd))) })
		iconButton(iconUndo, "Reset to "+keysText(cmd.keys)).Style(s.NoShrink(true), s.Invisible(liveIf(func() bool { return !w.keys.customized(cmd) }))).
			OnClick(func() { w.setKeys(cmd, cmd.keys) })
	})
}

func keysText(keys []Binding) string {
	if len(keys) == 0 {
		return "no shortcut"
	}
	names := make([]string, len(keys))
	for i, b := range keys {
		names[i] = b.Label()
	}
	return strings.Join(names, ", ")
}

func (a *App) keyChip(pal *palette, cmd *command, i int, b Binding) {
	w := a.ws
	conflict := len(w.keys.conflicts(cmd, b)) > 0
	ui.ButtonBase().Label(b.Label()+" for "+cmd.title).Tooltip("Click to change, right-click for more").
		Style(s.Height(26), s.Padding(0, 9), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			s.BorderWidth(1), s.BorderColor(either(conflict, pal.attention, pal.divider)),
			s.Background(pal.chip), s.Hover(s.Background(pal.card)), eased).
		ContextMenu(func(m *ui.Menu) {
			m.Item("Change Shortcut").OnClick(func() { w.startRecording(cmd, i) })
			m.Item("Remove Shortcut").OnClick(func() { w.removeKey(cmd, i) })
		}).
		OnClick(func() { w.startRecording(cmd, i) }).Children(func() {
		ui.Text(b.Label()).Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(pal.text), s.FontFeatures("tnum"), s.SingleLine(true))
	})
}

// recorder takes the next key pressed for the command being recorded.
func (a *App) recorder(pal *palette) {
	w := a.ws
	st := &w.settings
	accent := s.Palette.Accent
	ui.Row().Label("Press the new shortcut").Focusable().AutoFocus().
		Style(s.Height(26), s.Padding(0, 10), s.Radius(6), s.Align(s.Center), s.NoShrink(true), s.BorderWidth(1.5), s.BorderColor(accent), s.Background(accent.Alpha(0.08))).
		OnKey(func(ev ui.KeyEvent) bool {
			if !known(ev.Key) {
				return true
			}
			mods := ev.Mods & (ui.Shift | ui.Ctrl | ui.Alt | ui.Super)
			switch {
			case mods == 0 && ev.Key == ui.KeyEscape:
				st.recording = ""
			case mods == 0 && (ev.Key == ui.KeyBackspace || ev.Key == ui.KeyDelete):
				w.removeKey(commandByID(st.recording), st.slot)
			default:
				w.record(Binding{mods, ev.Key})
			}
			return true
		}).
		OnPressOutside(func() { st.recording = "" }).
		Children(func() {
			ui.Text("Press keys…").Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(accent))
		})
}

func (a *App) generalSettings(pal *palette) {
	settingsHeader(pal, "General", "These apply to every tab, and are kept for the next launch.", nil)
	ui.Column().Style(s.Padding(14, 24), s.Gap(0)).Children(func() {
		ui.Column().Style(s.Radius(10), s.BorderWidth(1), s.BorderColor(pal.divider), s.Overflow(s.Clip)).Children(func() {
			settingRow(pal, "Row density", "How much room each issue and pull request takes in lists"+a.hint("list.compact")+".", true, a.densityControl)
			settingRow(pal, "Diff layout", "Show changes one over the other, or side by side"+a.hint("files.layout")+".", true, a.layoutControl)
			settingRow(pal, "Whitespace", "Show or hide lines whose only change is whitespace"+a.hint("files.whitespace")+".", true, a.whitespaceControl)
			settingRow(pal, "Guide agent", "The coding agent's CLI that writes guided reviews; Automatic uses the first installed.", true, a.guideAgentControl)
			settingRow(pal, "Short names", "Tabs and favorites drop the start their names share: live-agents-api beside live-agents-web shows …api.", true, a.shortNamesControl)
			settingRow(pal, "Updates", live(a.ws.versionDetail), false, a.ws.updateButton)
		})
	})
}

func settingRow[T ui.StringValue](pal *palette, title string, detail T, divider bool, control func()) {
	row := ui.Row().Style(s.Padding(12, 14), s.Gap(16), s.Align(s.Center))
	if divider {
		row.Style(s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.divider))
	}
	row.Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			ui.Text(title).Style(s.FontSize(13), s.FontWeight(550))
			ui.Text(detail).Style(s.FontSize(12), s.TextColor(pal.textMuted))
		})
		control()
	})
}

func (a *App) guideAgentControl() {
	ids := append([]string{""}, guideAgentIDs()...)
	names := []string{"Automatic"}
	for _, k := range guideAgentKinds {
		names = append(names, k.name)
	}
	widths := make([]float32, len(names))
	for i := range widths {
		widths[i] = either(i == 0, float32(88), 62)
	}
	tabs(func() int { return max(slices.Index(ids, a.ws.guideAgent), 0) }, "Guide agent", widths, names, func(i int) { a.ws.guideAgent = ids[i] }, func(i int, on func() bool) {
		tabLabel(names[i], on)
	})
}

func (a *App) shortNamesControl() {
	short := bindBool(func() bool { return a.ws.shortNames }, func(v bool) { a.ws.shortNames = v })
	ui.Switch(short, "").Label("Short names")
}
