package main

import (
	"encoding/json"
	"slices"
)

// A keymap is the keys of every command: their defaults, the user's
// changes, and which of them the menu bar holds.
type keymap struct {
	// overrides are the keys of the commands whose defaults the user changed.
	overrides map[string][]Binding
	// menu is the command the menu bar gives each key it holds.
	menu map[Binding]string
	// hints caches each command's tooltip suffix (" (⌘R)").
	hints map[string]string
}

func newKeymap() keymap {
	return keymap{overrides: map[string][]Binding{}, menu: map[Binding]string{}, hints: map[string]string{}}
}

func (k *keymap) of(cmd *command) []Binding {
	if keys, ok := k.overrides[cmd.id]; ok {
		return keys
	}
	return cmd.keys
}

func (k *keymap) hint(id string) string {
	if k.hints != nil {
		if h, ok := k.hints[id]; ok {
			return h
		}
	}
	cmd := commandByID(id)
	if cmd == nil {
		return ""
	}
	h := ""
	if keys := k.of(cmd); len(keys) > 0 {
		if label := keys[0].Label(); label != "" {
			h = " (" + label + ")"
		}
	}
	if k.hints == nil {
		k.hints = map[string]string{}
	}
	k.hints[id] = h
	return h
}

func (k *keymap) customized(cmd *command) bool {
	_, ok := k.overrides[cmd.id]
	return ok
}

// set gives cmd keys; its defaults drop what it kept of the user's.
func (k *keymap) set(cmd *command, keys []Binding) {
	if slices.Equal(keys, cmd.keys) {
		delete(k.overrides, cmd.id)
	} else {
		k.overrides[cmd.id] = keys
	}
	clear(k.hints)
}

func (k *keymap) reset() {
	clear(k.overrides)
	clear(k.hints)
}

// conflicts are the commands that b already runs where cmd could run.
func (k *keymap) conflicts(cmd *command, b Binding) []*command {
	var out []*command
	for _, other := range commands {
		if other != cmd && other.scope.overlaps(cmd.scope) && slices.Contains(k.of(other), b) {
			out = append(out, other)
		}
	}
	return out
}

// assign puts b in cmd's slot, or after its keys, taking it from the
// commands it ran where cmd can run; it returns those.
func (k *keymap) assign(cmd *command, slot int, b Binding) []*command {
	taken := k.conflicts(cmd, b)
	for _, other := range taken {
		k.set(other, without(k.of(other), b))
	}
	keys := without(k.of(cmd), b)
	if slot < len(keys) {
		keys[slot] = b
	} else {
		keys = append(keys, b)
	}
	k.set(cmd, keys)
	return taken
}

func (k *keymap) remove(cmd *command, slot int) {
	if keys := k.of(cmd); slot < len(keys) {
		k.set(cmd, slices.Delete(slices.Clone(keys), slot, slot+1))
	}
}

func without(keys []Binding, b Binding) []Binding {
	return slices.DeleteFunc(slices.Clone(keys), func(k Binding) bool { return k == b })
}

// saved is the user's changes, as kept in settings.
func (k *keymap) saved() string {
	saved := map[string][]string{}
	for id, keys := range k.overrides {
		names := []string{}
		for _, b := range keys {
			names = append(names, b.String())
		}
		saved[id] = names
	}
	data, _ := json.Marshal(saved)
	return string(data)
}

// load takes the user's changes from settings, skipping commands and keys
// this version does not know.
func (k *keymap) load(saved string) {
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
		k.overrides[id] = keys
	}
	clear(k.hints)
}

// giveMenu gives each of the menu's commands the first of its keys a menu
// can show and no item before it took; it returns them by command.
func (k *keymap) giveMenu(ids []string) map[string]Binding {
	clear(k.menu)
	given := map[string]Binding{}
	for _, id := range ids {
		for _, b := range k.of(commandByID(id)) {
			if _, taken := k.menu[b]; !taken && b.accelerator() != "" {
				k.menu[b], given[id] = id, b
				break
			}
		}
	}
	return given
}

// menuKey is the key the menu gave the command id.
func (k *keymap) menuKey(id string) (Binding, bool) {
	for b, owner := range k.menu {
		if owner == id {
			return b, true
		}
	}
	return Binding{}, false
}

// command is the command b runs where enabled says which can.
func (k *keymap) command(b Binding, enabled func(*command) bool) *command {
	for _, cmd := range commands {
		if enabled(cmd) && slices.Contains(k.of(cmd), b) {
			return cmd
		}
	}
	return nil
}

type keyUse struct {
	index int
	cmd   *command
	key   Binding
}

// listening are the keys the views run commands by: those of the commands
// enabled, but not those the menu holds, as it runs them, nor, while
// typing, those the text field takes.
func (k *keymap) listening(enabled func(*command) bool, typing bool) []keyUse {
	return k.listeningInto(nil, enabled, typing)
}

func (k *keymap) listeningInto(uses []keyUse, enabled func(*command) bool, typing bool) []keyUse {
	for i, cmd := range commands {
		if !enabled(cmd) {
			continue
		}
		for _, b := range k.of(cmd) {
			if _, held := k.menu[b]; !held && (!typing || b.whileTyping()) {
				uses = append(uses, keyUse{i, cmd, b})
			}
		}
	}
	return uses
}
