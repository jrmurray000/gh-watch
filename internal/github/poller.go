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

// FetchActions fetches recent and active (in_progress/queued) workflow runs across one or more
// target repos, deduplicates them, sorts active runs first followed by most recently updated,
// and loads jobs+steps for the selected run (or the first run).
func (c *Client) FetchActions(ctx context.Context, repos []string, selectedKey string) ([]WorkflowRun, RateLimit, error) {
	if len(repos) == 0 {
		return nil, c.RateLimit(), nil
	}

	type fetchSpec struct {
		status  string
		perPage int
	}
	specs := []fetchSpec{
		{status: "", perPage: 50},
		{status: "in_progress", perPage: 30},
		{status: "queued", perPage: 20},
	}

	var mu sync.Mutex
	byKey := make(map[string]WorkflowRun)
	var firstErr error
	var wg sync.WaitGroup

	for _, repo := range repos {
		repo := repo
		for _, sp := range specs {
			sp := sp
			wg.Add(1)
			go func() {
				defer wg.Done()
				runs, _, err := c.ListWorkflowRunsByStatus(ctx, repo, sp.status, sp.perPage)
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					// Only surface errors from the primary recent-runs query (or if nothing else succeeds).
					if firstErr == nil && sp.status == "" {
						firstErr = err
					}
					return
				}
				for _, r := range runs {
					k := r.Key()
					if prev, ok := byKey[k]; !ok || r.UpdatedAt.After(prev.UpdatedAt) {
						byKey[k] = r
					}
				}
			}()
		}
	}
	wg.Wait()

	if len(byKey) == 0 && firstErr != nil {
		return nil, c.RateLimit(), firstErr
	}

	allRuns := make([]WorkflowRun, 0, len(byKey))
	activeCount := 0
	for _, r := range byKey {
		if r.AggregateStatus().IsActive() {
			activeCount++
		}
		allRuns = append(allRuns, r)
	}

	sort.Slice(allRuns, func(i, j int) bool {
		si := allRuns[i].AggregateStatus()
		sj := allRuns[j].AggregateStatus()
		ai := si.IsActive()
		aj := sj.IsActive()
		if ai != aj {
			return ai
		}
		if ai && aj && si != sj {
			// Show in_progress runs ahead of queued runs.
			return si == CIPending
		}
		return allRuns[i].UpdatedAt.After(allRuns[j].UpdatedAt)
	})
	limit := 50
	if activeCount > limit {
		limit = activeCount
	}
	if len(allRuns) > limit {
		allRuns = allRuns[:limit]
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
