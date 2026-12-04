package main

import (
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"
)

// Binding is a key with the modifiers held with it, as ⌘⇧R.
type Binding struct {
	Mods ui.Modifiers
	Key  ui.Key
}

func key(mods ui.Modifiers, k ui.Key) Binding { return Binding{mods, k} }

var mac = runtime.GOOS == "darwin"

// keyName is how a key is saved, shown and given to the menu.
type keyName struct {
	id, glyph, accelerator string
}

var keyNames = func() map[ui.Key]keyName {
	m := map[ui.Key]keyName{
		ui.KeyEnter: {"enter", "↩", "Enter"}, ui.KeyEscape: {"esc", "Esc", ""}, ui.KeyBackspace: {"backspace", "⌫", "Backspace"},
		ui.KeyTab: {"tab", "⇥", "Tab"}, ui.KeySpace: {"space", "Space", "Space"}, ui.KeyDelete: {"delete", "⌦", "Delete"},
		ui.KeyHome: {"home", "↖", "Home"}, ui.KeyEnd: {"end", "↘", "End"}, ui.KeyPageUp: {"pageup", "⇞", "PageUp"},
		ui.KeyPageDown: {"pagedown", "⇟", "PageDown"}, ui.KeyLeft: {"left", "←", "Left"}, ui.KeyRight: {"right", "→", "Right"},
		ui.KeyUp: {"up", "↑", "Up"}, ui.KeyDown: {"down", "↓", "Down"},
		ui.KeyMinus: {"-", "-", "-"}, ui.KeyEqual: {"=", "=", "="}, ui.KeyComma: {",", ",", ","}, ui.KeyPeriod: {".", ".", "."},
		ui.KeySlash: {"/", "/", "/"}, ui.KeySemicolon: {";", ";", ";"}, ui.KeyQuote: {"'", "'", "'"},
		ui.KeyBracketLeft: {"[", "[", "["}, ui.KeyBracketRight: {"]", "]", "]"}, ui.KeyBackslash: {"\\", "\\", "\\"},
		ui.KeyBackquote: {"`", "`", "`"}, ui.KeyBack: {"back", "Back", ""}, ui.KeyForward: {"forward", "Forward", ""},
	}
	for i, k := range []ui.Key{ui.KeyF1, ui.KeyF2, ui.KeyF3, ui.KeyF4, ui.KeyF5, ui.KeyF6, ui.KeyF7, ui.KeyF8, ui.KeyF9, ui.KeyF10, ui.KeyF11, ui.KeyF12} {
		n := "F" + itoa(i+1)
		m[k] = keyName{strings.ToLower(n), n, n}
	}
	for i := range 10 {
		d := string(rune('0' + i))
		m[ui.Key0+ui.Key(i)] = keyName{d, d, d}
	}
	for i := range 26 {
		l := string(rune('A' + i))
		m[ui.KeyA+ui.Key(i)] = keyName{strings.ToLower(l), l, l}
	}
	return m
}()

var modNames = []struct {
	mod                    ui.Modifiers
	id, glyph, word, accel string
}{
	{ui.Ctrl, "ctrl", "⌃", "Ctrl", "Ctrl"},
	{ui.Alt, "alt", "⌥", "Alt", "Alt"},
	{ui.Shift, "shift", "⇧", "Shift", "Shift"},
	{ui.Super, "cmd", "⌘", "Super", "Cmd"},
}

// String is how a binding is saved, as cmd+shift+r.
func (b Binding) String() string {
	var parts []string
	for _, m := range modNames {
		if b.Mods&m.mod != 0 {
			parts = append(parts, m.id)
		}
	}
	return strings.Join(append(parts, keyNames[b.Key].id), "+")
}

func parseBinding(s string) (Binding, bool) {
	parts := strings.Split(strings.ToLower(s), "+")
	var b Binding
	for _, p := range parts[:len(parts)-1] {
		found := false
		for _, m := range modNames {
			if p == m.id {
				b.Mods |= m.mod
				found = true
			}
		}
		if !found {
			return Binding{}, false
		}
	}
	last := parts[len(parts)-1]
	if last == "" && strings.HasSuffix(s, "+") {
		last = "+"
	}
	for k, n := range keyNames {
		if n.id == last {
			b.Key = k
			return b, true
		}
	}
	return Binding{}, false
}

// Label is how a binding shows: ⌘⇧R on macOS, Ctrl+Shift+R elsewhere.
func (b Binding) Label() string {
	name := keyNames[b.Key].glyph
	if mac {
		var s strings.Builder
		for _, m := range modNames {
			if b.Mods&m.mod != 0 {
				s.WriteString(m.glyph)
			}
		}
		return s.String() + name
	}
	var parts []string
	for _, m := range modNames {
		if b.Mods&m.mod != 0 {
			parts = append(parts, m.word)
		}
	}
	return strings.Join(append(parts, name), "+")
}

// accelerator is the binding as a menu takes it, "" for one it cannot:
// keys without Command, Control or Option, which typing needs.
func (b Binding) accelerator() string {
	name := keyNames[b.Key].accelerator
	fn := b.Key >= ui.KeyF1 && b.Key <= ui.KeyF12
	if name == "" || (b.Mods&(ui.Super|ui.Ctrl|ui.Alt) == 0 && !fn) {
		return ""
	}
	var parts []string
	for _, m := range modNames {
		if b.Mods&m.mod != 0 {
			parts = append(parts, m.accel)
		}
	}
	return strings.Join(append(parts, name), "+")
}

// whileTyping tells whether the binding acts while a text field has the
// keys: one with Command or Control, Escape, or a function key. Others
// type or move the caret.
func (b Binding) whileTyping() bool {
	return b.Mods&(ui.Super|ui.Ctrl) != 0 || b.Key == ui.KeyEscape || b.Key >= ui.KeyF1 && b.Key <= ui.KeyF12
}

// known tells whether a key can be bound: not a modifier pressed alone,
// which a binding being recorded waits past.
func known(k ui.Key) bool {
	_, ok := keyNames[k]
	return ok
}
