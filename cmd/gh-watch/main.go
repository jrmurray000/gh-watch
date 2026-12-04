package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/cli/go-gh/v2/pkg/repository"

	"github.com/jrmurray000/gh-watch/internal/config"
	gh "github.com/jrmurray000/gh-watch/internal/github"
	"github.com/jrmurray000/gh-watch/internal/ui"
)

func main() {
	cfg, warnings := config.Load()
	for _, w := range warnings {
		fmt.Fprintf(os.Stderr, "gh-watch: warning: %s\n", w)
	}

	var (
		queryFlag        string
		repoFlag         string
		tabFlag          string
		fastIntervalSecs int
		intervalSecs     int
		listPercent      int
		detailPercent    int
		iconsFlag        string
	)

	flag.StringVar(&queryFlag, "query", "", "Initial GitHub faceted search query (e.g. 'repo:owner/name is:open')")
	flag.StringVar(&queryFlag, "q", "", "Initial GitHub faceted search query (shorthand)")
	flag.StringVar(&repoFlag, "repo", "", "Override repository (owner/name)")
	flag.StringVar(&repoFlag, "R", "", "Override repository (shorthand)")
	flag.StringVar(&tabFlag, "tab", cfg.DefaultTab, "Initial tab: prs | issues | actions")
	flag.StringVar(&tabFlag, "t", cfg.DefaultTab, "Initial tab (shorthand)")
	flag.IntVar(&fastIntervalSecs, "fast-interval", cfg.FastIntervalSeconds, "Poll interval in seconds while CI/Actions are active")
	flag.IntVar(&intervalSecs, "interval", cfg.IntervalSeconds, "Standard poll interval in seconds")
	flag.IntVar(&listPercent, "list-percent", 0, "Percentage of space for the list pane (20-80, default: 50)")
	flag.IntVar(&detailPercent, "detail-percent", 0, "Percentage of space for the detail pane (20-80, default: 50)")
	flag.StringVar(&iconsFlag, "icons", cfg.Icons, "Header icon set: auto | nerd | unicode")
	flag.Parse()

	if !config.ValidTab(tabFlag) {
		fmt.Fprintf(os.Stderr, "gh-watch: invalid --tab %q (expected prs, issues, or actions)\n", tabFlag)
		os.Exit(2)
	}
	if !config.ValidIcons(iconsFlag) {
		fmt.Fprintf(os.Stderr, "gh-watch: invalid --icons %q (expected auto, nerd, or unicode)\n", iconsFlag)
		os.Exit(2)
	}
	cfg.Icons = strings.ToLower(strings.TrimSpace(iconsFlag))
	if fastIntervalSecs > 0 {
		cfg.FastIntervalSeconds = fastIntervalSecs
	}
	if intervalSecs > 0 {
		cfg.IntervalSeconds = intervalSecs
	}
	resolvedPct, err := resolveListPercent(cfg.ListPercent, listPercent, detailPercent)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gh-watch: %v\n", err)
		os.Exit(2)
	}
	cfg.ListPercent = resolvedPct

	currentRepo := detectCurrentRepo()
	if repoFlag != "" {
		currentRepo = strings.TrimSpace(repoFlag)
	}

	initialQuery := strings.TrimSpace(queryFlag)
	if initialQuery == "" {
		if currentRepo != "" {
			initialQuery = fmt.Sprintf("repo:%s is:open", currentRepo)
		} else {
			initialQuery = "is:open involves:@me"
		}
	} else if repoFlag != "" {
		initialQuery = gh.WithRepo(initialQuery, repoFlag, true)
	}

	client, err := gh.NewClient()
	if err != nil {
		fmt.Fprintf(os.Stderr, "gh-watch: %v\n", err)
		os.Exit(1)
	}

	model := ui.NewModel(ui.Options{
		Client:       client,
		Config:       cfg,
		InitialQuery: initialQuery,
		CurrentRepo:  currentRepo,
		InitialTab:   ui.ParseTab(tabFlag),
	})

	p := tea.NewProgram(model)
	if _, err := p.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "gh-watch: %v\n", err)
		os.Exit(1)
	}
}

func resolveListPercent(defaultPct, listPct, detailPct int) (int, error) {
	if listPct < 0 || detailPct < 0 {
		return 0, fmt.Errorf("--list-percent and --detail-percent must be positive")
	}
	if listPct > 0 && (listPct < 20 || listPct > 80) {
		return 0, fmt.Errorf("--list-percent (%d) must be between 20 and 80", listPct)
	}
	if detailPct > 0 && (detailPct < 20 || detailPct > 80) {
		return 0, fmt.Errorf("--detail-percent (%d) must be between 20 and 80", detailPct)
	}
	if listPct > 0 && detailPct > 0 {
		if listPct+detailPct != 100 {
			return 0, fmt.Errorf("--list-percent (%d) and --detail-percent (%d) must sum to 100 (or set only one)", listPct, detailPct)
		}
		return listPct, nil
	}
	if listPct > 0 {
		return listPct, nil
	}
	if detailPct > 0 {
		return 100 - detailPct, nil
	}
	return defaultPct, nil
}

func detectCurrentRepo() string {
	r, err := repository.Current()
	if err != nil || r.Owner == "" || r.Name == "" {
		return ""
	}
	return r.Owner + "/" + r.Name
}
