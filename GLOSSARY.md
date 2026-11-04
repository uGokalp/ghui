# ghui

A desktop browser for one GitHub repository's issues and pull requests, reading and writing through the `gh` CLI.

## Language

**Tab**:
One repository open in the window, keeping its own list, open item and drafts while another tab shows.
_Avoid_: App (the type's name, not the concept), window

**Read**:
A request to GitHub that only fetches, such as the list, an item's detail, a diff or merge info. Navigation may cancel it.
_Avoid_: fetch, load (as nouns)

**Write**:
A request that changes GitHub, such as close, merge, mark ready, comment or stop CI. Navigation never cancels it, and when it lands it supersedes older reads.
_Avoid_: action, mutation

**Read slot**:
One kind of read in a tab. A newer begin, or a cancel, makes every result of the older reads in that slot stale.
_Avoid_: generation, request id

**Stale result**:
A result from a read that its read slot has since superseded or cancelled. It is dropped, never shown.
