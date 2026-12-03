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
	cfg := config.Load()

	var (
		queryFlag        string
		repoFlag         string
		tabFlag          string
		fastIntervalSecs int
		intervalSecs     int
		listPercent      int
		detailPercent    int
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
	flag.Parse()

	if fastIntervalSecs > 0 {
		cfg.FastIntervalSeconds = fastIntervalSecs
	}
	if intervalSecs > 0 {
		cfg.IntervalSeconds = intervalSecs
	}
	if detailPercent > 0 {
		cfg.ListPercent = 100 - detailPercent
	}
	if listPercent > 0 {
		cfg.ListPercent = listPercent
	}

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

func detectCurrentRepo() string {
	r, err := repository.Current()
	if err != nil || r.Owner == "" || r.Name == "" {
		return ""
	}
	return r.Owner + "/" + r.Name
}
