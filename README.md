# gh-watch

A lightweight, mouse-friendly terminal UI for watching live **GitHub Pull Requests, Issues, and Actions** inside a narrow pane of a terminal multiplexer (such as [`herdr`](https://herdr.dev)) alongside running AI coding agents.

## Features

- **Mouse-first, keyboard-complete:** Left-click tabs, filter bar, presets, repo selector, list rows, check/job links, `[Open ↗]`, and `[Merge]`; scroll list and detail panes independently with the mouse wheel. Designed for `herdr` (SGR cell mouse reporting, no right-click required).
- **Responsive master-detail layout:** Splits **top/bottom** in narrow sidebars (< 80 cols) and **left/right** when widened (≥ 80 cols), with configurable `--list-percent` / `--detail-percent`.
- **Rich detail views:**
  - **PRs:** GitHub-style mergeability summary card (`Checks` / `Comments` / `Approvals` bars + inline `Merge` button with confirmation when ready to merge), reviews, clickable check-runs, and PR description.
  - **Issues:** State, labels, assignees, milestone, and wrapped issue description.
  - **Actions:** Run metadata, clickable jobs with step counts, and step-level breakdown for active/failing jobs.
- **Fast live polling without burning rate limits:** Core REST endpoints (PR details, check-runs, commit statuses, reviews, Actions runs/jobs) use `ETag` / `If-None-Match` conditional caching (`304 Not Modified` costs 0 core quota), while `/search/issues` respects GitHub's 30 req/min search quota with adaptive intervals, `Retry-After` handling, and automatic low-quota / error backoff.
- **Faceted search:** Driven by standard GitHub search qualifiers (`repo:owner/name is:open`, `author:@me`, `review-requested:@me`, etc.) with saved presets.
- **Actions repo selector:** Automatically follows `repo:` in your filter, or shows a clickable repo picker on the Actions tab when viewing cross-repo queries.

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
| Left-click tab | `1` / `2` / `3` / `Tab` | Switch between PRs, Issues, Actions |
| Left-click list / detail pane | `Space` | Toggle keyboard focus between list and detail panes |
| Left-click row / scroll pane | `j` / `k` or `↓` / `↑` | Move selection (list focused) or scroll (detail focused) |
| Scroll wheel over either pane | `Ctrl+d` / `Ctrl+u`, `Shift+J/K`, `PgUp` / `PgDn` | Scroll detail pane directly |
| Left-click `[Open ↗]` or check/job | `Enter` / `o` | Open in browser |
| Left-click `[Merge]` → `[Confirm?]` | `m` to arm, `m`/`y` to confirm, `Esc` to cancel | Merge a Ready-to-merge PR |
| Left-click filter bar | `/` | Edit faceted search query (`Enter` apply, `Esc` cancel) |
| Left-click `[▾]` | `p` | Open saved filter presets |
| Left-click `↻ Xs ago` in footer | `r` | Manual refresh |
| — | `q` / `Ctrl+c` / `Ctrl+z` | Quit or suspend |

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

[MIT](LICENSE)
