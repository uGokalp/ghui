# AGENTS.md

ghui is a desktop browser for a GitHub repository's issues and pull requests,
written in Go with [MyGo](https://github.com/egoist/mygo)'s native UI (package
`ui`, drawn on the GPU, no webview), inspired by
[vlang/ghui](https://github.com/vlang/ghui). MIT licensed.
All GitHub access goes through the `gh` CLI, never a token of its own.

## Commands

```sh
just run vlang/v      # run the app on its pull requests (--issues for issues)
just test             # go vet, mygo vet, go test; views run headless with ui.Tester
just shots            # PNGs of the list, detail and diff views with live data
just check vlang/v    # fetch one page without a window
just app              # ghui.app and a .dmg in build/
just install          # ghui.app into ~/Applications, and ~/.local/bin/ghui
just release          # an Apple silicon .dmg, uploaded as the version's GitHub release
just trace vlang/v    # run, logging frames over 30 ms to build/frames.log
just perf 31692       # scroll a large PR's diff headlessly, slowest frames
```

Run `just test` after every change, and `just app` before reporting a
feature done. For UI changes, run `just shots` and look at the PNGs.

## Layout

- `main.go`: arguments, `--check`, the menu, the window, deep links (`ghui://`).
  A launch without arguments reopens the last tabs; the first shows
  `welcome.go`'s repository picker, the window's view while it has no tab.
- `names.go`: what tabs and favorites call a repository: the user's name
  for it (Rename…, kept in `settings` as `alias:owner/repo`), else its name,
  less the prefix it shares with its siblings when Short names is on.
  Names are cut in the middle (`TruncateMiddle`), where such names differ.
- `update.go`: updates from this repository's GitHub releases: a check at
  launch and on request, and installing the newest `-arm64.dmg` over the
  running bundle (`gh release download`, `hdiutil`, `ditto`), then
  `mygo.App.Relaunch`. The sidebar's banner and Settings offer it.
- `app.go`: `App`, all state and its transitions (lists, detail, writes,
  references, CI, ChatGPT review). Only the main thread touches it.
- `issues.go`, `detail.go`: GraphQL queries and decoding, progressive fetches.
- `reads.go`: the read slot: one per kind of read in a tab. Beginning a read
  cancels the one before; results carry its token and stale ones are dropped.
  `App.reads.cancel()` stops every read, as a tab retires or switches repository.
- `prefetch.go`: a list row the pointer rests on (`prefetchDwell`) loads its
  item into the detail cache, one at a time in the `prefetch` read slot;
  opening an item, a write or a refresh stops it. A pull request's diff
  loads the same way, as it is rested on or opened, in `prefetchDiff`, into
  `prefetchedDiffs`, so its files show at once and refresh behind.
- `writes.go`: writes from the app's side: `startWrite` runs one and lands it,
  patching every copy of the item (moving it between Open and Closed by its
  state) and superseding older reads; a write supplies only its `gh` call and
  its item patch. Comments land on their own, kept until a read includes them.
- `actions.go`: writes (close, merge, ready, comment), diff, CI runs.
- `store.go`: the SQLite cache (MyGo's sqlite plugin, no cgo).
- `workspace_store.go`: what a launch restores (tabs, favorites, settings,
  recent repositories, ChatGPT reviews): one `loadWorkspaceState`, a store
  function per part, and the `Workspace`'s background saves, whose failures
  show as its storage error.
- `links.go`: GitHub URL parsing and Markdown reference linking. Uploaded
  images (`user-attachments`) and files in a repository load through `gh`
  (`loadImage`), so a private repository's show.
- `html.go`: the HTML of discussions as Markdown, since the Markdown view
  shows an HTML block as its source: `<details>` becomes a fenced block
  (`ghui-details`) that `detailsBlock` folds, and lists, links, images,
  headings and tables their Markdown, outside code. `decodeImage` shows an
  SVG wrapping one picture (Mend's badges) as that picture.
- `avatars.go`: people's pictures, loaded once per address for every tab
  (`w.avatar`), drawn in a discussion card's header with `ui.Avatar`.
- `chatgpt.go`: the ChatGPT review flow and Firefox history lookup.
- `theme.go`: kero's look: the wash, the card, the palette (light and dark),
  in GitHub's blue, green and red (`githubTheme` sets the accent).
- `chrome.go`: the window's shell, the card's toolbar, tabs, animations.
  The toolbar keeps its controls in fixed slots, so switching Open/Closed or
  Conversation/Files moves nothing.
- `view.go`, `sidebar.go`, `detail_view.go`, `diff.go`: the views. The diff is
  godiff's: a file tree in the sidebar, then one `ui.List` of a summary card
  and file cards with sticky headers and `editor.DiffView`s.
  The detail is one `ui.List` too (header, description, comments, form),
  so a long thread builds only the cards in view.
- `whitespace.go`: hiding changes of whitespace alone (`git diff -w`),
  locally, from the patch GitHub sent; ⇧⌘W and Settings toggle it.
- `linecomments.go`: commenting on a line of the diff (the gutter's +),
  and inline comments shown under their lines, as the viewer's
  annotations; viewer lines map to files' lines through `linesOf`.
- `inbox.go`: the account's inbox across repositories (review requests,
  assignments, mentions, its open pull requests), one GraphQL search,
  shared by every tab and shown in place of a tab's list. Each item keeps
  its reasons: a review asked of the account or of one of its teams
  (`gh api user/teams`), an assignment, a mention. The filter row shows
  one reason alone; a reason's menu hides it (`inbox_muted` in `settings`).
- `people.go`: reviewers (people and teams, code owners, verdicts),
  participants and their pictures, decoded with a page's body, and the
  details panel beside a conversation (⌥⌘I).
- `guide.go`, `guide_view.go`: guided review, after codiff's walkthroughs:
  a digest of the diff with hunk aliases goes to an agent; its chapters of
  stops map back to hunks, the rest are other changes. Guides are kept in
  SQLite by pull request and head commit.
- `guide_agents.go`: the agents that write guides, one `guideAgent` each
  (Claude, Codex, Pi), run with no tools, plugins or rules in an empty
  directory. Add an agent by adding a `guideAgentKind`.
- `guide_cli.go`: `ghui guide PR` prints the brief for an agent the user
  runs, `--file` saves what it wrote, `--agent` has one of ours write it;
  `ghui://github.com/o/r/pull/N/guide` opens it.
- `pr.go`: what pull requests show beyond issues: GitHub-style labels, the
  author's association, the review's verdict, CI state, the branch line
  under the title and the merge box under the conversation (review,
  checks, conflicts, Squash and merge), as GitHub's.
- `history.go`: a tab's pages for back and forward (⌘[ ⌘], the mouse's
  side buttons, a two-finger swipe the content under the pointer does not
  scroll with); `trackPage` keeps each page as the view leaves it. Esc
  goes up a level instead (`up`).
- `palette.go`: the ⌘K command palette: commands, loaded items, diff files;
  in its repository mode (⌘O), the repositories to switch to.
- `tabs.go`: `Workspace`, the window's tabs: one `App` per repository, so a
  tab keeps its state while another shows, drawn as a strip above the card.
  Tabs and favorites (starred repositories, in the sidebar and first in ⌘O)
  are saved in SQLite; deep links and cross-repository links open in their
  repository's tab.
  What every tab shares lives on `Workspace` and tabs read it through
  `a.ws`: the window and `post`, drafts by repository (`a.drafts()`),
  ChatGPT reviews, recent and account repositories, and storage errors that
  are not one tab's. `App` keeps only its own tab's state.
- `commands.go`: every command (id, scope, default keys, action). Keys, the
  ⌘K palette, the menu bar (`menu.go`) and Settings all read this list;
  add a command here rather than a `c.Shortcut` in a view. `keys.go` names
  keys (saved as `cmd+shift+r`, shown as ⇧⌘R) and says which a menu takes.
- `keymap.go`: every command's keys as one value (`w.keys`): defaults and the
  user's changes, scoped conflicts, which key the menu holds and which
  command a key runs. Pure; `keymap_test.go` tests it without an `App`.
- `settings.go`: ⌘, Settings: recording shortcuts (a key taken from a
  command where both can run moves, with a notice), and the general
  preferences, all kept in SQLite's `settings`.
- `repos.go`: recent repositories (SQLite) and the gh account's; a launch
  without arguments reopens the last one.
- `automation_e2e.go`: `go build -tags e2e` adds MyGo's automation plugin;
  run with `MYGO_AUTOMATION=<socket>` to drive the real window (input,
  capture) without Accessibility access. See its docs in MyGo.
- `ghui_test.go`: unit and view tests with a fake `gh` (`fakeGH`).
- `state.go`: how views follow the app's plain state. Every handler, post
  and timer ends by moving one signal, `revision` (MyGo's
  `ui.AfterHandlers`, a patch); bindings read it through `live`, parts
  whose structure follows the state are `on(key, …)` (`ui.DynamicOn`), and
  `place` keeps a list's scroll and chosen row across its elements.
- `third_party/mygo`: MyGo v1.0.0-beta.9 with seven changes, used through
  `replace` in `go.mod`: Godot's files highlight: GDScript, Godot shaders,
  and `.tscn`, `.tres`, `.godot`, `.import` as INI (`ui/syntax/languages.go`);
  a Markdown table cell of images alone shows them, its column as wide as
  they are (`ui/markdown/table.go`, `imagesWidth`), and linked images show
  side by side, as badges (`ui/markdown/image.go`); a touchpad's scroll says
  when the fingers start and leave (`ScrollEvent.Began`, `Ended`, from
  AppKit's `phase`), so a swipe goes as they leave; `ui.AfterHandlers`
  (`internal/reactive`); `Context.ClearFocus` (`ui/async.go`); and a
  `Split`'s divider over its panes, so its handle takes the pointer over
  the second too (`ui/split.go`); and `Element.OnScrollAfter`, which hears
  a scroll after the content under it, for the swipe between pages
  (`ui/hooks.go`). Drop them once upstream has them.
  Because MyGo is replaced with a directory, its SQLite builds from its Zig
  sources: `just native` (a step of `just test` and `just run`) needs `zig`.

## Rules

- No cgo. Everything builds with `CGO_ENABLED=0`.
- Background work runs in goroutines and publishes with `a.post`, which is
  `Window.Update` (a queue in tests). Never block the main thread on `gh`.
- Reads carry a generation and a context; reject stale results and cancel
  obsolete reads. Writes are never cancelled by navigation, and their
  results stop older reads so they cannot restore stale state.
- Arguments go to `gh` as a list, never through a shell.
- Views run once (MyGo 1.0): read state in bindings (`live`), never in a
  view's body, unless the part is remade as it changes (`on`). Keep
  `*ui.Context` out of app state. See the
  `.agents/skills/mygo-maintenance` skill and the MyGo docs at
  `$(go list -m -f '{{.Dir}}' github.com/egoist/mygo)/docs/ui`.
  The skill is MyGo's own, refreshed with `go tool mygo install-skills`;
  change it upstream, not here.
- Tests use a temporary database (`GHGUI_DB_PATH`, set in `TestMain`),
  never the user's. Tests never depend on the network or wall-clock time; fake `gh` with
  `fakeGH` and run background work through `testApp`'s queue.
- Good code is self-documenting: comment only what the code cannot say.
