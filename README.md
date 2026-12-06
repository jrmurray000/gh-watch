# gh-watch

A lightweight, mouse-friendly terminal UI for watching live **GitHub Pull Requests, Issues, and Actions**. Designed primarily to work  inside a narrow pane of a terminal multiplexer (such as tmux or [`herdr`](https://herdr.dev)) alongside AI coding agents, but it runs fine in a standalone terminal window.

watch is a lighter, actively synced alternative to richer Github TUI clients like the excellent `gh dash` ([see here](https://github.com/dlvhdr/gh-dash)) for anyone looking to monitor PR and Action status in the same window as coding agents and files.

### Narrow sidebar (top/bottom split alongside an agent pane)

![gh-watch narrow sidebar layout alongside an AI coding agent in herdr](docs/screenshots/sidebar.png)

### Wide layout (left/right split when column space allows)

![gh-watch wide left/right master-detail layout](docs/screenshots/wide.png)

## Features

- **Mouse and keyboard compatible:** Designed to handle mouse inputs for navigation and scrolling with the mouse wheel, but everythign works keyboard only as well.
- **Responsive layout:** Splits **top/bottom** in narrow sidebars (< 80 cols) and **left/right** when widened (≥ 80 cols), with configurable `--list-percent` / `--detail-percent`.
- **Rich detail views:**
  - **PRs:** Mergeability summary card (`Checks` / `Comments` / `Approvals`), merge button, reviews, check run status, and PR description.
  - **Issues:** State, labels, assignees, milestone, and issue description.
  - **Actions:** Run metadata, clickable jobs with step counts, and step-level breakdown for active/failing jobs.
- **Fast live polling without burning rate limits:** Uses `ETag` / `If-None-Match` conditional caching to poll, which greatly reduces impact on Github rate limits. Search (`/search/issues`) respects GitHub's 30 req/min search quota with adaptive intervals, `Retry-After` handling, and automatic low-quota / error backoff.
- **Faceted search:** Uses standard GitHub search qualifiers (`repo:owner/name is:open`, `author:@me`, `review-requested:@me`, etc.) with saved presets.

## Install as a `gh` CLI Extension

From GitHub releases (precompiled binary, no Go required):

```bash
gh extension install jrmurray000/gh-watch
gh watch
```

Or build and install locally from this checkout:

```bash
go build -o gh-watch ./cmd/gh-watch
gh extension install .
gh watch
```

To cut a new precompiled release:

```bash
git tag v0.2.0 && git push origin v0.2.0
```

## Usage

```bash
gh watch [flags]
# or standalone: gh-watch [flags]

Flags:
  -q, --query string     Initial faceted search query (default: "repo:<cwd> is:open")
  -R, --repo string      Override repository (owner/name)
  -t, --tab string       Initial tab: prs | issues | actions (default: "prs")
      --fast-interval    Poll interval in seconds while CI/Actions are active (default: 8)
      --interval         Standard poll interval in seconds (default: 30)
      --list-percent     Percentage of space for the list pane, 20-80 (default: 50)
      --detail-percent   Percentage of space for the detail pane, 20-80 (default: 50)
      --icons            Header icon set: auto | nerd | unicode (default: "auto")
```

### Controls

| Mouse | Keyboard | Action |
| :--- | :--- | :--- |
| Left-click tab | `1` / `2` / `3`, `Tab` / `Shift+Tab` | Switch between PRs, Issues, and Actions tabs |
| Left-click list / detail pane | `Space` | Toggle keyboard focus between list and detail panes |
| Left-click row | `j` / `k` or `↓` / `↑` | Move selection (list focused) or scroll (detail focused) |
| Scroll wheel over either pane | `Ctrl+d` / `Ctrl+u`, `Shift+J` / `Shift+K`, `Shift+↓` / `Shift+↑`, `PgDn` / `PgUp` | Scroll detail pane directly (regardless of focus) |
| Left-click `[Open ↗]` or check/job | `Enter` / `o` | Open selected item (or clicked check/job) in browser |
| Left-click `[Merge]` → `[Confirm?]` | `m` to arm, `m` / `y` to confirm, `Esc` to cancel | Merge a ready-to-merge PR |
| Left-click filter bar | `/` | Edit faceted search query (`Enter` to apply, `Esc` to cancel) |
| Left-click `[▾]` | `p` | Toggle saved filter presets menu |
| Left-click `Repo:` chip (Actions tab) | — | Toggle Actions repository selector |
| Left-click `↻ Xs ago` in footer | `r` | Manual refresh of active tab |
| — | `Esc` | Close open menus, cancel filter edit, or disarm merge |
| — | `q` / `Ctrl+c` | Quit (`Ctrl+c` works from any mode) |
| — | `Ctrl+z` | Suspend process (works from any mode) |

### Optional Config (`~/.config/gh-watch/config.yml`)

```yaml
default_tab: prs
fast_interval_seconds: 8
interval_seconds: 30
list_percent: 50
presets:
  - name: Repo Open
    query: "repo:{{current}} is:open"
  - name: My Open
    query: "is:open author:@me"
  - name: Review Queue
    query: "is:open review-requested:@me"
```

## License

Free as in beer _and_ speech. Eternal salvation or triple your money back.

[MIT](LICENSE)


