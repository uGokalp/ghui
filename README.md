# ghui

A desktop GitHub issue and pull request browser written in Go with
[MyGo](https://github.com/egoist/mygo)'s native UI: no webview, one small
binary. It is a port of [vlang/ghui](https://github.com/vlang/ghui) with the
same features. Data comes from the authenticated GitHub CLI, including private
repositories your account can read.

## Run locally

Requires Go 1.27.3+, the [GitHub CLI](https://cli.github.com) and
[just](https://github.com/casey/just) (`brew install gh just`).

```sh
gh auth login
just run                                          # vlang/v
just run owner/repo --prs                         # start with pull requests
just run https://github.com/vlang/v/pull/42/files # open a PR's diff
just dev                                          # live reload
just test                                         # vet and tests, no window needed
just shots                                        # PNGs of the views in build/shots
just check owner/repo                             # one page, no window
just app                                          # Github.app and a .dmg in build/
just install                                      # copy Github.app to ~/Applications
```

Without just, `go run . owner/repo` and `go tool mygo build` do the same.

The packaged app opens `vlang/v` without arguments (`GHUI_REPO=owner/repo`
overrides it). It registers the `ghui://` scheme: `ghui://github.com/owner/repo/pull/42`
opens that PR in the running app, as does `open -a Github https://github.com/owner/repo/issues/7`.
It finds `gh` on the `PATH` or in Homebrew's directories, so it works when
opened from Finder.

## What it does

- Switch repositories with ⌘O or by clicking the repository's name: recent
  ones, your account's, or any typed `owner/repo` or GitHub URL. The app
  reopens the last repository.
- A sidebar with the repository, **Pull requests** and **Issues** (`⌘1`,
  `⌘2`) with their open counts, and the repository's running and queued
  GitHub Actions runs, counted when you click them (or run **Count CI runs**
  from `⌘K`); right-click to open the Actions page.
- Pull request rows as GitHub's: CI state by the title, labels, the author's
  association (Member, Contributor…), the review's verdict, linked issues.
  A pull request's page lists the checks of its last commit, failing first.
- A local filter (`⌘F`) on title, `#number` or author, 100 ms after typing
  stops. Author, label, milestone and assignee filters, and sorting by
  newest, oldest, recently or least recently updated, and most or least
  commented, apply to the loaded pages without API calls. **Load more**
  fetches the next 50. Comfortable and compact rows; check boxes select rows.
- Lists load progressively, 15 rows first, then the rest of the page. Refresh
  revalidates every loaded page, so PRs merged further down leave the Open
  list. The Closed PR list also includes the 50 most recently updated PRs.
- PR rows show draft, merged and conflict states, `+additions −deletions`,
  comment counts, and **✓ review passed** when Codex's review bot approved;
  those that GitHub reports mergeable get a **Squash & merge** button.
- The detail view renders descriptions and comments as Markdown (tables,
  task lists, code, images), with emoji reactions whose tooltips name who
  reacted. `#123` and `owner/repo#123` open inside the app. PRs show
  conversation comments, review summaries and inline review comments in date
  order, each paginated on its own. **Comments** jumps to the discussion and
  **Load more comments** fetches the next 50.
- Writes with your account: **Close issue**, **Close PR**, **Ready for
  review**, **Squash merge** (keeps GitHub's default description without
  `Co-authored-by:` lines, and refuses if the head moved), and comments
  (`⌘↩` / `Ctrl+Enter`). They continue if you navigate away, and drafts are
  kept per issue while the app is open.
- **View diff** shows the PR's files as one scroll of cards, after
  [godiff](https://github.com/egoist/godiff) and [kero](https://github.com/egoist/kero):
  sticky file headers with status letters and line counts, unified or split
  diffs with syntax and word highlighting, **Viewed** check boxes that fold a
  file (it opens again if it changes), lockfiles, generated, binary and
  very large files folded at first, and collapse or expand all. The sidebar
  lists the files with a filter (`⌘F`) and how many were viewed; `J` / `K`
  go to the next and previous file and `V` marks the current one viewed.
- **File → Open pull request…** (`⌘G` / `Ctrl+G`) opens any PR by number.
- Right-click a title for **Copy GitHub URL** and, on PRs, **Review on
  ChatGPT.com** (`⌘⇧R`): Firefox opens ChatGPT with the review prompt
  prefilled; the PR is marked, and the action later reopens the chat it found
  in Firefox's history.
- Issues, descriptions and pagination positions are stored in SQLite (MyGo's
  SQLite plugin, no cgo), so repeat launches show stored rows before GitHub
  answers.

Requests time out after 30 seconds and are cancelled when you navigate away.
A refused localhost proxy connection is retried once directly.

## Environment

- `GHGUI_DB_PATH` sets the database file; `GHGUI_CACHE_DIR` a directory for
  it. By default it is `~/Library/Application Support/ghui/ghui.sqlite3` on
  macOS and `$XDG_DATA_HOME/ghui/ghui.sqlite3` on Linux.
- `GHGUI_NO_CACHE=1` turns local storage off; `GHGUI_PROFILE=1` prints fetch
  timings.

Refresh is `⌘R` / `F5`; Esc goes back. `AGENTS.md` (also `CLAUDE.md`)
describes the code for coding agents.
