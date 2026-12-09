# ghui

A native macOS app (Apple silicon) for browsing and reviewing a GitHub repository's pull
requests and issues. Written in Go with [MyGo](https://github.com/egoist/mygo)'s
UI, drawn on the GPU: no webview, one small binary. Everything goes through
the [GitHub CLI](https://cli.github.com), so private repositories your
account can read work too, and ghui never asks for a token.

Inspired by [vlang/ghui](https://github.com/vlang/ghui), the V desktop client
for GitHub.

![Pull requests](docs/list.png)

| Conversation | Files | Dark |
| --- | --- | --- |
| ![A pull request's conversation](docs/detail.png) | ![A pull request's diff](docs/diff.png) | ![The dark theme](docs/dark.png) |

## Install

Requires a Mac with Apple silicon (M1 or later).

1. Install the GitHub CLI and sign in: `brew install gh && gh auth login`.
2. Download `ghui-*.dmg` from the
   [latest release](../../releases/latest), open it and drag **ghui** to
   Applications.
3. The app is not notarized, so macOS says it is damaged and offers to move
   it to the Trash. Click **Cancel**, then clear the download's quarantine
   and sign the app locally:

   ```sh
   xattr -dr com.apple.quarantine /Applications/ghui.app && codesign --force --deep --sign - /Applications/ghui.app
   ```

   After that it opens normally, and later versions install from the app's
   **Update** button without this step.

ghui checks for a new release at launch; when there is one, **Update** in the
sidebar (or **ghui → Check for Updates…**, or Settings) downloads it,
replaces the app and starts it again.

The first launch asks for a repository: type `owner/repo` or paste a GitHub
URL, or pick one of your account's. Later launches reopen your tabs.

To use `ghui` from a terminal too, link it onto your `PATH`:

```sh
ln -s /Applications/ghui.app/Contents/MacOS/ghui /usr/local/bin/ghui
ghui owner/repo                 # open a repository's pull requests
ghui owner/repo --issues        # or its issues
ghui https://github.com/owner/repo/pull/42/files
```

ghui registers the `ghui://` scheme: `ghui://github.com/owner/repo/pull/42`
opens that pull request in the running app, as does
`open -a ghui https://github.com/owner/repo/issues/7`.

## What it does

- **Tabs**, one repository each (`⌘T`, `⌘W`, `⇧⌘T`), and starred favorites
  in the sidebar, grouped by owner. Right-click a tab or favorite and choose
  **Rename…** to give a repository a shorter name; Settings' **Short names**
  drops the start that names share, so `live-agents-api` beside
  `live-agents-web` shows as `…api`. Drag the sidebar's edge to widen it. `⌘O` switches repository; `⌘K` searches commands, loaded
  pull requests and issues, and a diff's files. Every shortcut can be changed
  in Settings (`⌘,`).
- **Lists** as GitHub's: CI state, labels, the author's association, the
  review's verdict, `+additions −deletions`, linked issues and comments.
  Filter by title, number or author (`⌘F`), by author, label, milestone and
  assignee, and sort, all on the loaded pages without more requests.
  Comfortable and compact rows. Rows show as soon as stored ones load, and
  GitHub's answer replaces them.
- **Inbox**: review requests, assignments, mentions and your open pull
  requests across every repository, each saying why it is there: asked of
  you or of which team. Filter by reason, or right-click a team to hide
  its requests, as one sent to a whole organization.
- **Details panel** beside a conversation, as GitHub's sidebar: reviewers
  (teams and code owners, with their verdicts), assignees, labels,
  milestone and participants (`⌥⌘I` hides it).
- **Conversations** in Markdown as GitHub renders it: tables, task lists,
  code, alerts, images (a private repository's too), and the HTML bots
  write, with `<details>` folded, reactions, review summaries and inline review
  comments in order, and the merge box: reviews, checks, conflicts and
  **Squash and merge**.
- **Diffs** as one scroll of files with sticky headers: unified or split
  (`⇧⌘L`), syntax and word highlighting, a file tree with a filter, **Viewed**
  boxes that fold a file until it changes, generated and lock files folded,
  whitespace-only changes hidden on request (`⇧⌘W`). `J`/`K` move between
  files and `V` marks one viewed. Click a line's **+** to comment on it.
- **Writes** with your account: comment, close, mark ready for review and
  squash merge. They finish even if you navigate away.
- **Guided review**: a coding agent you have installed (Claude Code, Codex
  or Pi) reads the diff and writes a walkthrough of it in chapters, kept per
  commit. `ghui guide owner/repo#42` prints the brief for an agent you run
  yourself.
- **Review on ChatGPT** (`⇧⌘R`, macOS with Firefox): opens ChatGPT in Firefox
  with a review prompt for the pull request, and later finds that chat again
  in Firefox's history.
- **✓ review passed** marks pull requests the Codex review bot gave a 👍,
  its sign that it found no issues.
- Back and forward (`⌘[`, `⌘]`, the mouse's side buttons, a two-finger
  swipe), light and dark themes.

## Build from source

Requires Go 1.27.3+, [just](https://github.com/casey/just) and
[zig](https://ziglang.org) (for the SQLite plugin, built without cgo):
`brew install go just zig gh`.

```sh
just run owner/repo         # run from source (--issues for issues)
just test                   # vet and tests; views run headless
just shots                  # PNGs of the views with live data, in build/shots
just app                    # ghui.app and a .dmg in build/
just install                # ghui.app into ~/Applications, ghui into ~/.local/bin
just release                # an Apple silicon .dmg, uploaded as a GitHub release
```

`AGENTS.md` describes the code, for people and coding agents.
`third_party/mygo` is MyGo v1.0.0-beta.9 with a few patches, listed there.

## Environment

- `GHUI_REPO=owner/repo` opens that repository when ghui starts without
  arguments.
- `GHGUI_DB_PATH` sets the database file, `GHGUI_CACHE_DIR` its directory.
  By default it is `~/Library/Application Support/ghui/ghui.sqlite3`.
- `GHGUI_NO_CACHE=1` turns local storage off; `GHGUI_PROFILE=1` prints fetch
  timings.

## License

[MIT](LICENSE)
