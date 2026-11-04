package main

import (
	"slices"

	"github.com/egoist/mygo"
)

// menuLayout is the menu bar's commands, by menu; "" separates them.
var menuLayout = []struct {
	title string
	ids   []string
}{
	{"File", []string{"tab.new", "tab.reopen", "repository", "goto", "", "tab.close"}},
	{"View", []string{"refresh", "", "prs", "issues", "", "item.conversation", "item.files", "", "list.compact", "files.layout", "", "palette"}},
	{"Go", []string{"back", "", "tab.next", "tab.previous", "", "github", "copyurl"}},
}

var menuTitles = map[string]string{
	"tab.new": "New Tab…", "tab.reopen": "Reopen Closed Tab", "repository": "Switch Repository…", "goto": "Go to Number…",
	"tab.close": "Close Tab", "prs": "Pull Requests", "issues": "Issues", "item.conversation": "Conversation",
	"item.files": "Files Changed", "list.compact": "Toggle Compact Rows", "files.layout": "Toggle Split Diff",
	"palette": "Command Palette…", "tab.next": "Show Next Tab", "tab.previous": "Show Previous Tab",
	"github": "Open on GitHub", "copyurl": "Copy GitHub URL", "settings": "Settings…", "refresh": "Refresh", "back": "Back", "shortcuts": "Keyboard Shortcuts…",
}

// menu builds the menu bar of the workspace's commands. Each item takes
// the first key of its command that a menu can, and keeps it as the user
// changes the keys.
func (w *Workspace) menu() *mygo.Menu {
	items := map[string]*mygo.MenuItem{}
	item := func(id string) *mygo.MenuItem {
		if id == "" {
			return mygo.Separator()
		}
		it := &mygo.MenuItem{Label: menuTitles[id], Click: func(*mygo.MenuItem, *mygo.Window) { w.post(func() { w.choose(id) }) }}
		items[id] = it
		return it
	}
	app := []*mygo.MenuItem{{Role: mygo.RoleAbout}, mygo.Separator(), item("settings"), item("shortcuts"), mygo.Separator(),
		{Role: mygo.RoleServices}, mygo.Separator(), {Role: mygo.RoleHide}, {Role: mygo.RoleHideOthers}, {Role: mygo.RoleUnhide},
		mygo.Separator(), {Role: mygo.RoleQuit}}
	bar := []*mygo.MenuItem{{Role: mygo.RoleAppMenu, Submenu: app}}
	for _, m := range menuLayout {
		var sub []*mygo.MenuItem
		for _, id := range m.ids {
			sub = append(sub, item(id))
		}
		if m.title == "View" {
			sub = append(sub, mygo.Separator(), &mygo.MenuItem{Role: mygo.RoleToggleFullScreen})
		}
		bar = append(bar, &mygo.MenuItem{Label: m.title, Submenu: sub})
		if m.title == "File" {
			bar = append(bar, &mygo.MenuItem{Role: mygo.RoleEditMenu})
		}
	}
	bar = append(bar, &mygo.MenuItem{Role: mygo.RoleWindowMenu})
	w.menuItems = items
	w.onKeysChanged = w.updateMenuKeys
	w.updateMenuKeys()
	menu := mygo.NewMenu(bar)
	w.menuBuilt = true
	return menu
}

// updateMenuKeys gives the menu's items their commands' keys, each key to
// one item only.
func (w *Workspace) updateMenuKeys() {
	clear(w.menuKeys)
	ids := make([]string, 0, len(w.menuItems))
	for id := range w.menuItems {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		accelerator := ""
		for _, b := range w.bindings(commandByID(id)) {
			if acc := b.accelerator(); acc != "" && !w.menuKeys[b] {
				accelerator = acc
				w.menuKeys[b] = true
				break
			}
		}
		if it := w.menuItems[id]; !w.menuBuilt {
			it.Accelerator = accelerator
		} else {
			it.SetAccelerator(accelerator)
		}
	}
}

// choose runs a menu item's command, or, as its key was pressed where the
// command cannot run, the command that key runs there. While a key is
// being recorded, the item's key is the key recorded.
func (w *Workspace) choose(id string) {
	a := w.current()
	cmd := commandByID(id)
	if a == nil || cmd == nil {
		return
	}
	keys := w.bindings(cmd)
	var menuKey *Binding
	for i, b := range keys {
		if b.accelerator() != "" && w.menuKeys[b] {
			menuKey = &keys[i]
			break
		}
	}
	switch {
	case w.settings.recording != "":
		if menuKey != nil {
			w.record(*menuKey)
		}
	case w.settings.open && id != "settings" && id != "shortcuts":
	case cmd.enabled(a):
		cmd.run(a)
	case menuKey != nil:
		a.runBinding(*menuKey)
	}
}
