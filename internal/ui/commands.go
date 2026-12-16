package ui

import (
	"context"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/cli/go-gh/v2/pkg/browser"

	gh "github.com/jrmurray000/gh-watch/internal/github"
)

// --- Async messages ---

type prsLoadedMsg struct {
	gen       int
	query     string
	prs       []gh.PullRequest
	rateLimit gh.RateLimit
	err       error
}

type issuesLoadedMsg struct {
	gen       int
	query     string
	issues    []gh.Issue
	rateLimit gh.RateLimit
	err       error
}

type actionsLoadedMsg struct {
	gen       int
	repos     []string
	runs      []gh.WorkflowRun
	rateLimit gh.RateLimit
	err       error
}

type runJobsLoadedMsg struct {
	runKey string
	jobs   []gh.WorkflowJob
	err    error
}

type prEnrichedMsg struct {
	pr  gh.PullRequest
	err error
}

type pollTickMsg struct {
	tab Tab
	gen int
}

type spinnerTickMsg struct{}

type clockTickMsg struct{}

type browserErrMsg struct{ err error }

type prMergedMsg struct {
	prKey  string
	number int
	err    error
}

type mergeDisarmMsg struct {
	key string
	at  time.Time
}

type repoMergeSettingsMsg struct {
	repo     string
	settings gh.RepoMergeSettings
	err      error
}

// --- Commands ---

func (m Model) fetchPRsCmd() tea.Cmd {
	client := m.client
	q := m.query
	gen := m.tabs[TabPRs].gen
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		prs, rl, err := client.FetchPRs(ctx, q)
		return prsLoadedMsg{gen: gen, query: q, prs: prs, rateLimit: rl, err: err}
	}
}

func (m Model) fetchIssuesCmd() tea.Cmd {
	client := m.client
	q := m.query
	gen := m.tabs[TabIssues].gen
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		issues, rl, err := client.FetchIssues(ctx, q)
		return issuesLoadedMsg{gen: gen, query: q, issues: issues, rateLimit: rl, err: err}
	}
}

func (m Model) fetchActionsCmd() tea.Cmd {
	client := m.client
	repos := m.actionsRepos()
	gen := m.tabs[TabActions].gen
	return func() tea.Msg {
		if len(repos) == 0 {
			return actionsLoadedMsg{gen: gen, repos: nil, runs: nil, rateLimit: client.RateLimit()}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		runs, rl, err := client.FetchActions(ctx, repos)
		return actionsLoadedMsg{gen: gen, repos: repos, runs: runs, rateLimit: rl, err: err}
	}
}

func (m Model) fetchRunJobsCmd(run gh.WorkflowRun) tea.Cmd {
	client := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		jobs, err := client.ListWorkflowJobs(ctx, run.Repo, run.ID)
		return runJobsLoadedMsg{runKey: run.Key(), jobs: jobs, err: err}
	}
}

func (m Model) enrichPRCmd(pr gh.PullRequest) tea.Cmd {
	client := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		enriched, err := client.EnrichPR(ctx, pr)
		return prEnrichedMsg{pr: enriched, err: err}
	}
}

func (m Model) ensureRepoMergeSettingsCmd(repo string) tea.Cmd {
	if !gh.ValidRepo(repo) {
		return nil
	}
	if _, ok := m.repoMergeSettings[strings.ToLower(repo)]; ok {
		return nil
	}
	client := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		s, err := client.GetRepoMergeSettings(ctx, repo)
		return repoMergeSettingsMsg{repo: repo, settings: s, err: err}
	}
}

func (m Model) scheduleNextPoll(t Tab) tea.Cmd {
	st := m.tabs[t]
	// Pause polling on invalid query (422) until the user edits the query or refreshes.
	if st.pausedQuery != "" && st.pausedQuery == m.query {
		return nil
	}
	gen := st.gen
	hasActive := false
	switch t {
	case TabPRs:
		hasActive = gh.HasActivePRChecks(m.prs)
	case TabActions:
		hasActive = gh.HasActiveWorkflowRuns(m.actions)
	}
	// Actions uses ETag-cached REST endpoints (304 Not Modified costs 0 core quota),
	// so keep polling it at the normal/fast interval even when in the background.
	isBg := t != m.activeTab && t != TabActions
	d := gh.ComputeInterval(m.cfg.Interval(), m.cfg.FastInterval(), hasActive, m.rateLimit, isBg)

	// Exponential backoff on consecutive errors (capped at 5 minutes).
	if st.errCount > 0 {
		shift := min(st.errCount, 4)
		d = min(d<<shift, 5*time.Minute)
	}
	if st.retryAfter > d {
		d = st.retryAfter
	}

	return tea.Tick(d, func(time.Time) tea.Msg {
		return pollTickMsg{tab: t, gen: gen}
	})
}

func spinnerTickCmd() tea.Cmd {
	// 32 steps * 62.5ms = 2.0s full sinusoidal cycle.
	return tea.Tick(62500*time.Microsecond, func(time.Time) tea.Msg {
		return spinnerTickMsg{}
	})
}

func clockTickCmd() tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg {
		return clockTickMsg{}
	})
}

func openBrowserCmd(u string) tea.Cmd {
	return func() tea.Msg {
		b := browser.New("", os.Stdout, os.Stderr)
		return browserErrMsg{err: b.Browse(u)}
	}
}
