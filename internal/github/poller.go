package github

import (
	"context"
	"sort"
	"sync"
	"time"
)

const (
	maxEnrichPRs   = 20
	enrichWorkers  = 4
	coreLowWater   = 200
	searchLowWater = 5
)

// ComputeInterval picks the next poll duration based on whether active CI is running
// and whether GitHub rate-limit quotas are running low.
func ComputeInterval(base, fast time.Duration, hasActive bool, rl RateLimit, isBackground bool) time.Duration {
	d := base
	if hasActive && fast > 0 && fast < base {
		d = fast
	}
	if isBackground {
		d = max(d*2, 60*time.Second)
	}
	if rl.CoreLimit > 0 && rl.CoreRemaining < coreLowWater {
		d *= 2
	}
	if rl.SearchLimit > 0 && rl.SearchRemaining < searchLowWater {
		d *= 2
	}
	if d < 3*time.Second {
		d = 3 * time.Second
	}
	return d
}

// HasActivePRChecks returns true if any PR has queued or in-progress CI checks.
func HasActivePRChecks(prs []PullRequest) bool {
	for _, pr := range prs {
		if pr.CIState().IsActive() {
			return true
		}
	}
	return false
}

// HasActiveWorkflowRuns returns true if any workflow run is queued or in-progress.
func HasActiveWorkflowRuns(runs []WorkflowRun) bool {
	for _, r := range runs {
		if r.AggregateStatus().IsActive() {
			return true
		}
	}
	return false
}

// FetchPRs searches for up to maxEnrichPRs PRs matching query and concurrently enriches
// every returned PR with check-runs, commit statuses, reviews, and mergeability.
func (c *Client) FetchPRs(ctx context.Context, query string) ([]PullRequest, RateLimit, error) {
	prs, _, err := c.SearchPRs(ctx, query, maxEnrichPRs)
	if err != nil {
		return nil, c.RateLimit(), err
	}

	limit := len(prs)
	if limit > maxEnrichPRs {
		limit = maxEnrichPRs
	}

	type job struct {
		idx int
		pr  PullRequest
	}
	jobs := make(chan job, limit)
	for i := 0; i < limit; i++ {
		jobs <- job{idx: i, pr: prs[i]}
	}
	close(jobs)

	var wg sync.WaitGroup
	workers := enrichWorkers
	if limit < workers {
		workers = limit
	}
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				if enriched, err := c.EnrichPR(ctx, j.pr); err == nil {
					prs[j.idx] = enriched
				}
			}
		}()
	}
	wg.Wait()

	return prs, c.RateLimit(), nil
}

// FetchIssues searches for Issues matching query.
func (c *Client) FetchIssues(ctx context.Context, query string) ([]Issue, RateLimit, error) {
	issues, _, err := c.SearchIssues(ctx, query, 25)
	if err != nil {
		return nil, c.RateLimit(), err
	}
	return issues, c.RateLimit(), nil
}

// FetchActions fetches workflow runs across one or more target repos, merges them
// by most recently created (matching gh run list), and loads jobs+steps for the selected run (or the first run).
func (c *Client) FetchActions(ctx context.Context, repos []string, selectedKey string) ([]WorkflowRun, RateLimit, error) {
	if len(repos) == 0 {
		return nil, c.RateLimit(), nil
	}

	var mu sync.Mutex
	var allRuns []WorkflowRun
	var firstErr error
	var wg sync.WaitGroup

	for _, repo := range repos {
		repo := repo
		wg.Add(1)
		go func() {
			defer wg.Done()
			runs, _, err := c.ListWorkflowRuns(ctx, repo, 50)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				return
			}
			allRuns = append(allRuns, runs...)
		}()
	}
	wg.Wait()

	if len(allRuns) == 0 && firstErr != nil {
		return nil, c.RateLimit(), firstErr
	}

	sort.Slice(allRuns, func(i, j int) bool {
		if !allRuns[i].CreatedAt.Equal(allRuns[j].CreatedAt) {
			return allRuns[i].CreatedAt.After(allRuns[j].CreatedAt)
		}
		return allRuns[i].ID > allRuns[j].ID
	})
	if len(allRuns) > 50 {
		allRuns = allRuns[:50]
	}

	// Fetch jobs+steps for the selected run (defaulting to the first run) so the detail pane is immediately populated.
	targetIdx := -1
	if selectedKey != "" {
		for i := range allRuns {
			if allRuns[i].Key() == selectedKey {
				targetIdx = i
				break
			}
		}
	}
	if targetIdx < 0 && len(allRuns) > 0 {
		targetIdx = 0
	}
	if targetIdx >= 0 {
		if jobs, err := c.ListWorkflowJobs(ctx, allRuns[targetIdx].Repo, allRuns[targetIdx].ID); err == nil {
			allRuns[targetIdx].Jobs = jobs
			allRuns[targetIdx].JobsLoaded = true
		}
	}

	return allRuns, c.RateLimit(), nil
}
