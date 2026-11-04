package main

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/plugins/sqlite"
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
	scroll    ui.ScrollState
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

func (w *Workspace) bindings(cmd *command) []Binding {
	if keys, ok := w.keys[cmd.id]; ok {
		return keys
	}
	return cmd.keys
}

func (w *Workspace) customized(cmd *command) bool {
	_, ok := w.keys[cmd.id]
	return ok
}

// setKeys gives a command its keys; its defaults drop what it kept of the
// user's.
func (w *Workspace) setKeys(cmd *command, keys []Binding) {
	if slices.Equal(keys, cmd.keys) {
		delete(w.keys, cmd.id)
	} else {
		w.keys[cmd.id] = keys
	}
	w.keysChanged()
}

func (w *Workspace) resetKeys() {
	clear(w.keys)
	w.settings.notice = ""
	w.keysChanged()
}

func (w *Workspace) keysChanged() {
	if w.onKeysChanged != nil {
		w.onKeysChanged()
	}
	saved := map[string][]string{}
	for id, keys := range w.keys {
		names := []string{}
		for _, b := range keys {
			names = append(names, b.String())
		}
		saved[id] = names
	}
	data, _ := json.Marshal(saved)
	value := string(data)
	w.keySaves.run(w.current(), func() error { return storeSetting("keybindings", value) })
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
	for _, other := range commands {
		if other == cmd || !other.scope.overlaps(cmd.scope) || !slices.Contains(w.bindings(other), b) {
			continue
		}
		w.setKeys(other, slices.DeleteFunc(slices.Clone(w.bindings(other)), func(k Binding) bool { return k == b }))
		taken = append(taken, "“"+other.title+"”")
	}
	keys := slices.Clone(w.bindings(cmd))
	keys = slices.DeleteFunc(keys, func(k Binding) bool { return k == b })
	if s.slot < len(keys) {
		keys = slices.Insert(keys, s.slot, b)
		if s.slot+1 < len(keys) {
			keys = slices.Delete(keys, s.slot+1, s.slot+2)
		}
	} else {
		keys = append(keys, b)
	}
	w.setKeys(cmd, keys)
	if len(taken) > 0 {
		s.notice = b.Label() + " was taken from " + strings.Join(taken, ", ") + "."
	}
}

func (w *Workspace) removeKey(cmd *command, slot int) {
	keys := slices.Clone(w.bindings(cmd))
	if slot < len(keys) {
		w.setKeys(cmd, slices.Delete(keys, slot, slot+1))
	}
	w.settings.recording = ""
}

func (w *Workspace) loadKeys(saved string) {
	var stored map[string][]string
	if json.Unmarshal([]byte(saved), &stored) != nil {
		return
	}
	for id, names := range stored {
		if commandByID(id) == nil {
			continue
		}
		keys := []Binding{}
		for _, n := range names {
			if b, ok := parseBinding(n); ok {
				keys = append(keys, b)
			}
		}
		w.keys[id] = keys
	}
}

// syncPreferences carries the shown tab's density and diff layout to the
// other tabs, and keeps them for the next launch.
func (w *Workspace) syncPreferences(a *App) {
	if a.density == w.density && a.diffLayout == w.diffLayout {
		return
	}
	w.density, w.diffLayout = a.density, a.diffLayout
	for _, t := range w.tabs {
		t.setDensity(w.density)
		t.setDiffLayout(w.diffLayout)
	}
	density, layout := strconv.Itoa(w.density), strconv.Itoa(w.diffLayout)
	w.prefSaves.run(a, func() error {
		if err := storeSetting("density", density); err != nil {
			return err
		}
		return storeSetting("diff_layout", layout)
	})
}

func storeSetting(key, value string) error {
	return withTransaction(func(ctx context.Context, db *sqlite.DB) error {
		_, err := db.Execute(ctx, `INSERT OR REPLACE INTO settings (key, value) VALUES (?, ?)`, key, value)
		return err
	})
}

func loadSettings() map[string]string {
	db, err := database()
	if err != nil {
		return nil
	}
	rows, err := db.Query(context.Background(), `SELECT key, value FROM settings`)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, v := range rows.Values {
		out[str(v[0])] = str(v[1])
	}
	return out
}

func (w *Workspace) applySettings(saved map[string]string) {
	if v, ok := saved["keybindings"]; ok {
		w.loadKeys(v)
	}
	if n, err := strconv.Atoi(saved["density"]); err == nil {
		w.density = min(max(n, 0), 1)
	}
	if n, err := strconv.Atoi(saved["diff_layout"]); err == nil {
		w.diffLayout = min(max(n, 0), 1)
	}
}

// ---- The view ----

func (a *App) settingsView(c *ui.Context, pal *palette) {
	w := a.ws
	if w == nil || !w.settings.open {
		return
	}
	s := &w.settings
	ui.DialogBase(c.Key("settings"), &s.open, func(backdrop, panel ui.Element) {
		overlay, popover, side := ui.RGBA(10, 10, 30, 0.12), ui.Hex("#ffffff"), ui.Hex("#f6f6f8")
		if pal.dark {
			overlay, popover, side = ui.RGBA(0, 0, 0, 0.35), ui.Hex("#26262b"), ui.Hex("#202024")
		}
		backdrop.Background(overlay)
		panel.Width(860).MaxWidthPercent(94).Height(620).MaxHeightPercent(90).Radius(14).Background(popover).Border(1, pal.divider).
			Shadow(0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.12)).Shadow(0, 16, 40, 0, ui.RGBA(20, 20, 40, 0.22)).Clip().Label("Settings")
		ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
			ui.Column(c).Width(200).Shrink(0).Padding(18, 10).Gap(2).Background(side).BorderWidth(0, 1, 0, 0).BorderColor(pal.divider).Children(func() {
				ui.Text(c, "Settings").FontSize(15).FontWeight(650).Padding(0, 10, 12, 10)
				a.settingsNav(c, pal, settingsShortcuts, iconKeyboard, "Keyboard shortcuts")
				a.settingsNav(c, pal, settingsGeneral, iconSettings, "General")
			})
			ui.Column(c.Key(int(s.section))).Grow(1).MinWidth(0).AlignItems(ui.Stretch).Transition(viewEnter).Children(func() {
				switch s.section {
				case settingsGeneral:
					a.generalSettings(c, pal)
				default:
					a.shortcutSettings(c, pal)
				}
			})
		})
	})
	if !s.open {
		s.recording = ""
	}
}

func (a *App) settingsNav(c *ui.Context, pal *palette, section settingsSection, svg *ui.SVG, title string) {
	s := &a.ws.settings
	on := s.section == section
	row := ui.ButtonBase(c.Key(title)).Height(32).Padding(0, 10).Gap(9).Radius(8).AlignItems(ui.Center).Justify(ui.Start).Label(title)
	row.Background(row.AnimateColor("bg", either(on, pal.rowSelected, either(row.Hovered(), pal.rowHover, ui.Transparent)), quick))
	if on {
		chosen(row, pal)
	} else {
		row.Border(1, ui.Transparent)
	}
	row.OnClick(func() { s.section, s.recording = section, "" }).Children(func() {
		ui.Icon(c, svg).Size(15, 15).TextColor(either(on, pal.text, pal.textMuted))
		ui.Text(c, title).FontSize(13).FontWeight(either(on, 600, 500)).TextColor(pal.text)
	})
}

func settingsHeader(c *ui.Context, pal *palette, title, subtitle string, actions func()) {
	ui.Row(c).Padding(22, 24, 6, 24).Gap(12).AlignItems(ui.Center).Shrink(0).Children(func() {
		ui.Column(c).Grow(1).Gap(3).Children(func() {
			ui.Text(c, title).FontSize(18).FontWeight(650)
			ui.Text(c, subtitle).FontSize(12.5).TextColor(pal.textMuted)
		})
		if actions != nil {
			actions()
		}
	})
}

func (a *App) shortcutSettings(c *ui.Context, pal *palette) {
	w := a.ws
	s := &w.settings
	settingsHeader(c, pal, "Keyboard shortcuts", "Click a key to record another. Esc cancels, ⌫ removes it.", func() {
		reset := ui.ButtonBase(c).Height(28).Padding(0, 10).Radius(7).Border(1, pal.divider).Label("Reset all shortcuts").
			Tooltip("Give every command its default keys").Disabled(len(w.keys) == 0)
		reset.Background(reset.AnimateColor("bg", either(reset.Hovered(), pal.rowHover, ui.Transparent), quick))
		if reset.IsDisabled() {
			reset.Opacity(0.45)
		}
		reset.OnClick(w.resetKeys).Children(func() { ui.Text(c, "Reset all").FontSize(12.5).FontWeight(500) })
	})
	ui.Column(c).Padding(10, 24, 8, 24).Gap(8).Shrink(0).Children(func() {
		ui.SearchField(c.Key("shortcut_search"), &s.query).Placeholder("Search commands or keys, as ⌘R").Label("Search shortcuts")
		if s.notice != "" {
			ui.Row(c).Padding(8, 12).Radius(8).Background(pal.attention.Alpha(0.12)).Children(func() {
				ui.Text(c, s.notice).FontSize(12.5).TextColor(pal.text)
			})
		}
	})
	query := strings.ToLower(strings.TrimSpace(s.query))
	ui.Scroll(c.Key("shortcut_list")).Grow(1).MinHeight(0).Padding(0, 24, 20, 24).TrackScroll(&s.scroll).Children(func() {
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
			ui.Text(c, group).FontSize(11.5).FontWeight(650).TextColor(pal.textFaint).Padding(16, 4, 6, 4)
			ui.Column(c.Key(group)).Radius(10).Border(1, pal.divider).Clip().Children(func() {
				for i, cmd := range shown {
					a.shortcutRow(c, pal, cmd, i < len(shown)-1)
				}
			})
		}
		if !found {
			ui.Text(c, "No command matches.").FontSize(13).TextColor(pal.textFaint).Padding(16, 4)
		}
	})
}

func (a *App) shortcutRow(c *ui.Context, pal *palette, cmd *command, divider bool) {
	w := a.ws
	s := &w.settings
	keys := w.bindings(cmd)
	recording := s.recording == cmd.id
	row := ui.Row(c.Key(cmd.id)).MinHeight(44).Padding(6, 10, 6, 14).Gap(10).AlignItems(ui.Center)
	if divider {
		row.BorderWidth(0, 0, 1, 0).BorderColor(pal.divider)
	}
	hovered := row.Hovered()
	row.Background(row.AnimateColor("bg", either(hovered || recording, pal.rowHover, ui.Transparent), quick))
	row.Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, cmd.title).FontSize(13).FontWeight(500).SingleLine()
			if label := scopeLabels[cmd.scope]; label != "" {
				ui.Text(c, "In "+strings.ToLower(label)).FontSize(11.5).TextColor(pal.textFaint).SingleLine()
			}
		})
		for i, b := range keys {
			if recording && s.slot == i {
				a.recorder(c, pal)
				continue
			}
			a.keyChip(c, pal, cmd, i, b)
		}
		if recording && s.slot >= len(keys) {
			a.recorder(c, pal)
		}
		if len(keys) == 0 && !recording {
			ui.Text(c, "No shortcut").FontSize(12).TextColor(pal.textFaint)
		}
		add := iconButton(c, iconPlus, "Add a shortcut for "+cmd.title).Shrink(0)
		if !hovered || recording {
			add.Invisible()
		}
		add.OnClick(func() { w.startRecording(cmd, len(w.bindings(cmd))) })
		reset := iconButton(c, iconUndo, "Reset to "+keysText(cmd.keys)).Shrink(0)
		if !w.customized(cmd) {
			reset.Invisible()
		}
		reset.OnClick(func() { w.setKeys(cmd, cmd.keys) })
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

func (a *App) keyChip(c *ui.Context, pal *palette, cmd *command, i int, b Binding) {
	w := a.ws
	conflict := len(a.conflicts(cmd, b)) > 0
	chip := ui.ButtonBase(c.Key("key"+itoa(i))).Height(26).Padding(0, 9).Radius(6).Center().Shrink(0).
		Label(b.Label() + " for " + cmd.title).Tooltip("Click to change, right-click for more")
	chip.Border(1, either(conflict, pal.attention, pal.divider))
	chip.Background(chip.AnimateColor("bg", either(chip.Hovered(), pal.card, pal.chip), quick))
	chip.ContextMenu(func(m *ui.Menu) {
		if m.Item("Change Shortcut").Chosen() {
			w.startRecording(cmd, i)
		}
		if m.Item("Remove Shortcut").Chosen() {
			w.removeKey(cmd, i)
		}
	})
	chip.OnClick(func() { w.startRecording(cmd, i) }).Children(func() {
		ui.Text(c, b.Label()).FontSize(12.5).FontWeight(600).TextColor(pal.text).FontFeatures("tnum").SingleLine()
	})
}

// recorder takes the next key pressed for the command being recorded.
func (a *App) recorder(c *ui.Context, pal *palette) {
	w := a.ws
	s := &w.settings
	cmd := commandByID(s.recording)
	accent := c.Theme().Accent
	box := ui.Row(c.Key("recorder")).Height(26).Padding(0, 10).Radius(6).AlignItems(ui.Center).Shrink(0).
		Border(1.5, accent).Background(accent.Alpha(0.08)).Label("Press the new shortcut").Focusable().Focus()
	box.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind != ui.InputKeyDown {
			return false
		}
		if !known(ev.Key) {
			return true
		}
		mods := ev.Mods & (ui.Shift | ui.Ctrl | ui.Alt | ui.Super)
		switch {
		case mods == 0 && ev.Key == ui.KeyEscape:
			s.recording = ""
		case mods == 0 && (ev.Key == ui.KeyBackspace || ev.Key == ui.KeyDelete):
			w.removeKey(cmd, s.slot)
		default:
			w.record(Binding{mods, ev.Key})
		}
		return true
	})
	if box.PressedOutside() {
		s.recording = ""
	}
	box.Children(func() {
		ui.Text(c, "Press keys…").FontSize(12.5).FontWeight(600).TextColor(accent)
	})
}

func (a *App) generalSettings(c *ui.Context, pal *palette) {
	settingsHeader(c, pal, "General", "These apply to every tab, and are kept for the next launch.", nil)
	ui.Column(c).Padding(14, 24).Gap(0).Children(func() {
		ui.Column(c).Radius(10).Border(1, pal.divider).Clip().Children(func() {
			settingRow(c, pal, "Row density", "How much room each issue and pull request takes in lists"+a.hint("list.compact")+".", true, func() {
				segmentedIcons(c, "set_density", &a.density, "Row density", []*ui.SVG{iconComfortable, iconCompact}, []string{"Comfortable rows", "Compact rows"})
				a.compact = a.density == 1
			})
			settingRow(c, pal, "Diff layout", "Show changes one over the other, or side by side"+a.hint("files.layout")+".", false, func() {
				segmentedIcons(c, "set_layout", &a.diffLayout, "Diff layout", []*ui.SVG{iconUnified, iconSplit}, []string{"Unified", "Split"})
			})
		})
	})
}

func settingRow(c *ui.Context, pal *palette, title, detail string, divider bool, control func()) {
	row := ui.Row(c.Key(title)).Padding(12, 14).Gap(16).AlignItems(ui.Center)
	if divider {
		row.BorderWidth(0, 0, 1, 0).BorderColor(pal.divider)
	}
	row.Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			ui.Text(c, title).FontSize(13).FontWeight(550)
			ui.Text(c, detail).FontSize(12).TextColor(pal.textMuted)
		})
		control()
	})
}
