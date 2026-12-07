package main

import (
	"maps"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

// What tabs and favorites call a repository: the name the user gave it,
// else its name, which with short names set loses the start it shares
// with the others shown beside it.

const aliasSettingPrefix = "alias:"

func (w *Workspace) alias(r Repository) string {
	return w.aliases[r.lower()]
}

// setAlias names r; an empty name gives it back its own.
func (w *Workspace) setAlias(r Repository, name string) {
	name = strings.TrimSpace(name)
	aliases := maps.Clone(w.aliases)
	if aliases == nil {
		aliases = map[string]string{}
	}
	if name == "" || name == r.Name || name == r.String() {
		delete(aliases, r.lower())
		name = ""
	} else {
		aliases[r.lower()] = name
	}
	w.aliases = aliases
	w.aliasVersion++
	key := aliasSettingPrefix + r.lower()
	w.aliasSaves.run(w, func() error { return storeSettings(map[string]string{key: name}) })
}

func (w *Workspace) loadAliases(saved map[string]string) {
	w.aliases = map[string]string{}
	for key, name := range saved {
		if repo, ok := strings.CutPrefix(key, aliasSettingPrefix); ok && name != "" {
			w.aliases[repo] = name
		}
	}
}

// shortLabel is what a tab or favorite shows for r among siblings.
func (w *Workspace) shortLabel(r Repository, siblings []Repository) string {
	if a := w.alias(r); a != "" {
		return a
	}
	if !w.shortNames {
		return r.Name
	}
	return withoutSharedPrefix(r.Name, siblingNames(r, siblings))
}

func siblingNames(r Repository, siblings []Repository) []string {
	var names []string
	for _, s := range siblings {
		if s.lower() != r.lower() {
			names = append(names, s.Name)
		}
	}
	return names
}

// withoutSharedPrefix drops the start that name shares with the most
// alike of others, up to a separator, so "live-agents-api" beside
// "live-agents-web" is "…api". It keeps name whole when nothing is shared.
func withoutSharedPrefix(name string, others []string) string {
	shared := 0
	for _, o := range others {
		n := 0
		for n < len(name) && n < len(o) && lowerByte(name[n]) == lowerByte(o[n]) {
			n++
		}
		shared = max(shared, n)
	}
	cut := 0
	for i := 1; i <= min(shared+1, len(name)-1); i++ {
		if isNameSeparator(name[i-1]) {
			cut = i
		}
	}
	if cut == 0 {
		return name
	}
	return "…" + name[cut:]
}

func isNameSeparator(b byte) bool { return b == '-' || b == '_' || b == '.' }

func lowerByte(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + 'a' - 'A'
	}
	return b
}

// favoritesByOwner groups the favorites by owner, in the order each owner
// is first starred.
func favoritesByOwner(favorites []Repository) [][]Repository {
	var groups [][]Repository
	for _, r := range favorites {
		i := slices.IndexFunc(groups, func(g []Repository) bool { return strings.EqualFold(g[0].Owner, r.Owner) })
		if i < 0 {
			groups = append(groups, []Repository{r})
			continue
		}
		groups[i] = append(groups[i], r)
	}
	return groups
}

func (w *Workspace) tabRepos() []Repository {
	repos := make([]Repository, len(w.tabs))
	for i, a := range w.tabs {
		repos[i] = a.repo
	}
	return repos
}

// renameDialog asks for the name tabs and favorites give a repository.
func (w *Workspace) renameDialog(c *ui.Context) {
	if !w.rename.open {
		return
	}
	t := c.Theme()
	r := w.rename.repo
	done := func() {
		w.setAlias(r, w.rename.text)
		w.rename.open = false
	}
	ui.Modal(c.Key("rename"), &w.rename.open, func() {
		ui.Column(c).Width(380).Gap(10).Children(func() {
			ui.Text(c, "Rename "+r.Name).FontSize(18).Bold()
			ui.Text(c, "Tabs and favorites show this name for "+r.String()+". Leave it empty for the repository's own.").
				FontSize(13).TextColor(t.TextMuted)
			input := ui.TextInput(c, &w.rename.text).Placeholder(r.Name).Label("Name").AutoFocus()
			if input.Submitted() {
				done()
			}
			ui.Row(c).Gap(8).Justify(ui.End).Margin(8, 0, 0, 0).Children(func() {
				button(c, "Cancel", neutralButton, false).OnClick(func() { w.rename.open = false })
				button(c, "Rename", primaryButton, false).OnClick(done)
			})
		})
	})
}

type renameState struct {
	open bool
	repo Repository
	text string
}

func (w *Workspace) startRename(r Repository) {
	w.rename = renameState{open: true, repo: r, text: w.alias(r)}
}
