# gh-watch

A lightweight, mouse-friendly terminal UI for watching live **GitHub Pull Requests, Issues, and Actions** inside a narrow pane of a terminal multiplexer (such as [`herdr`](https://herdr.dev)) alongside running AI coding agents.

## Features

- **Mouse-first, keyboard-complete:** Left-click tabs, filter bar, presets, repo selector, rows, check links, and `[Open ↗]` buttons; scroll with mouse wheel. Designed for `herdr` (SGR cell mouse reporting, no right-click required).
- **Multi-row expansion:** Click any PR, Issue, or Actions run to expand inline details (CI checks under PRs, reviews, jobs under Actions) — multiple rows can be expanded simultaneously.
- **Fast live polling without burning rate limits:** Uses GitHub's REST API with `ETag` / `If-None-Match` conditional caching (`304 Not Modified` costs 0 quota) and adaptive polling intervals (fast polling while CI/Actions are running, slower when idle, automatic backoff if quota gets low).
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
git tag v0.1.0 && git push origin v0.1.0
```

## Usage

```bash
gh-watch [flags]
# or: gh watch [flags]

Flags:
  -q, --query string     Initial faceted search query (default: "repo:<cwd> is:open")
  -R, --repo string      Override repository (owner/name)
  -t, --tab string       Initial tab: prs | issues | actions (default: "prs")
      --fast-interval    Poll interval in seconds while CI/Actions are active (default: 8)
      --interval         Standard poll interval in seconds (default: 30)
      --list-percent     Percentage of space for the list pane, 20-80 (default: 50)
      --detail-percent   Percentage of space for the detail pane, 20-80 (default: 50)
```

### Controls

| Mouse | Keyboard | Action |
| :--- | :--- | :--- |
| Left-click tab | `1` / `2` / `3` / `Tab` | Switch between PRs, Issues, Actions |
| Left-click row | `Enter` / `Space` | Toggle inline details (multiple rows allowed) |
| Left-click `[Open ↗]` or check/job | `o` | Open in browser |
| Left-click filter bar | `/` | Edit faceted search query (`Enter` apply, `Esc` cancel) |
| Left-click `[▾]` | `p` | Open saved filter presets |
| Left-click `↻` / sync indicator | `r` | Manual refresh |
| Scroll wheel | `j` / `k` / `↑` / `↓` | Scroll / navigate |
| — | `q` / `Ctrl+c` | Quit |

### Optional Config (`~/.config/gh-watch/config.yml`)

```yaml
default_tab: prs
fast_interval_seconds: 8
interval_seconds: 30
presets:
  - name: Repo Open
    query: "repo:{{current}} is:open"
  - name: My Open
    query: "is:open author:@me"
  - name: Review Queue
    query: "is:open review-requested:@me"
```
