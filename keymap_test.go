package main

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestKeymapAssignTakesOnlyFromOverlappingScopes(t *testing.T) {
	k := newKeymap()
	refresh, newTab := commandByID("refresh"), commandByID("tab.new")
	cmdT := key(ui.Cmd, ui.KeyT)
	defaults := refresh.keys
	taken := k.assign(refresh, len(k.of(refresh)), cmdT)
	if len(taken) != 1 || taken[0] != newTab || len(k.of(newTab)) != 0 {
		t.Errorf("taken %v, new tab keys %v", taken, k.of(newTab))
	}
	if got := k.of(refresh); !slices.Equal(got, append(slices.Clone(defaults), cmdT)) {
		t.Errorf("refresh keys %v", got)
	}

	compact, layout := commandByID("list.compact"), commandByID("files.layout")
	shared := key(ui.Alt, ui.KeyK)
	k.assign(compact, 0, shared)
	if taken := k.assign(layout, 0, shared); len(taken) != 0 || !slices.Contains(k.of(compact), shared) {
		t.Errorf("a list key should stay in the list while the files take it too: taken %v", taken)
	}
}

func TestKeymapDefaultsDropTheChange(t *testing.T) {
	k := newKeymap()
	refresh := commandByID("refresh")
	k.assign(refresh, len(refresh.keys), key(ui.Cmd, ui.KeyY))
	k.remove(refresh, len(refresh.keys))
	if k.customized(refresh) {
		t.Errorf("keys back at their defaults should not count as changed: %v", k.overrides)
	}
	k.set(refresh, nil)
	k.reset()
	if k.customized(refresh) {
		t.Error("reset should give back the defaults")
	}
}

func TestKeymapSavesAndLoads(t *testing.T) {
	k := newKeymap()
	k.set(commandByID("refresh"), []Binding{key(ui.Cmd|ui.Shift, ui.KeyR)})
	k.set(commandByID("tab.new"), []Binding{})
	loaded := newKeymap()
	loaded.load(k.saved())
	loaded.load(`{"no.such.command":["cmd+r"],"back":["nonsense"]}`)
	if got := loaded.of(commandByID("refresh")); !slices.Equal(got, []Binding{key(ui.Cmd|ui.Shift, ui.KeyR)}) {
		t.Errorf("refresh %v", got)
	}
	if !loaded.customized(commandByID("tab.new")) || len(loaded.of(commandByID("tab.new"))) != 0 {
		t.Error("a command left without keys should stay so")
	}
	if _, ok := loaded.overrides["no.such.command"]; ok || len(loaded.of(commandByID("back"))) != 0 {
		t.Errorf("unknown commands and keys should be skipped: %v", loaded.overrides)
	}
}

func TestKeymapMenuHoldsEachKeyOnce(t *testing.T) {
	k := newKeymap()
	refresh, newTab := commandByID("refresh"), commandByID("tab.new")
	k.set(newTab, []Binding{key(0, ui.KeyN), key(ui.Cmd, ui.KeyR), key(ui.Cmd, ui.KeyT)})
	given := k.giveMenu([]string{"refresh", "tab.new"})
	if given["refresh"] != key(ui.Cmd, ui.KeyR) || given["tab.new"] != key(ui.Cmd, ui.KeyT) {
		t.Errorf("menu keys %v", given)
	}
	if b, ok := k.menuKey("tab.new"); !ok || b != key(ui.Cmd, ui.KeyT) {
		t.Errorf("tab.new's menu key %v %v", b, ok)
	}
	everywhere := func(*command) bool { return true }
	for _, use := range k.listening(everywhere, false) {
		if use.key == key(ui.Cmd, ui.KeyR) || use.key == key(ui.Cmd, ui.KeyT) {
			t.Errorf("the views should leave %v to the menu", use.key.Label())
		}
	}
	if !slices.Contains(k.listening(everywhere, false), keyUse{index: slices.Index(commands, newTab), cmd: newTab, key: key(0, ui.KeyN)}) {
		t.Error("a key the menu cannot show should be the views'")
	}
	if slices.Contains(k.listening(everywhere, true), keyUse{index: slices.Index(commands, newTab), cmd: newTab, key: key(0, ui.KeyN)}) {
		t.Error("a plain key should type while a field has the keys")
	}
	if cmd := k.command(key(ui.Cmd, ui.KeyR), func(c *command) bool { return c != refresh }); cmd != newTab {
		t.Errorf("where Refresh cannot run, ⌘R should run %v", cmd)
	}
}
