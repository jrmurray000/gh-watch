package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cli/go-gh/v2/pkg/auth"
)

type cacheEntry struct {
	etag string
	body []byte
}

// Client is a GitHub REST API client with transparent ETag (304 Not Modified) caching
// and rate-limit tracking.
type Client struct {
	baseURL    string
	token      string
	httpClient *http.Client

	mu        sync.RWMutex
	cache     map[string]cacheEntry
	rateLimit RateLimit
}

// NewClient creates a Client authenticated via go-gh (inheriting gh CLI credentials).
func NewClient() (*Client, error) {
	host, _ := auth.DefaultHost()
	if host == "" {
		host = "github.com"
	}
	token, _ := auth.TokenForHost(host)
	if token == "" {
		return nil, errors.New("not authenticated with GitHub: run `gh auth login` or set GITHUB_TOKEN")
	}

	baseURL := "https://api.github.com"
	if host != "github.com" {
		baseURL = fmt.Sprintf("https://%s/api/v3", host)
	}

	return NewClientWithConfig(baseURL, token, nil), nil
}

// NewClientWithConfig creates a Client with an explicit base URL, token, and optional http.Client (useful for testing).
func NewClientWithConfig(baseURL, token string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	return &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		token:      token,
		httpClient: httpClient,
		cache:      make(map[string]cacheEntry),
		rateLimit: RateLimit{
			CoreRemaining:   5000,
			CoreLimit:       5000,
			SearchRemaining: 30,
			SearchLimit:     30,
		},
	}
}

// RateLimit returns the most recently observed GitHub API rate limits.
func (c *Client) RateLimit() RateLimit {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.rateLimit
}

// getJSON performs a GET request with If-None-Match caching.
// Returns (body, notModified, error). When notModified is true, body is the cached payload
// and zero rate-limit quota was consumed.
func (c *Client) getJSON(ctx context.Context, path string, isSearch bool) ([]byte, bool, error) {
	fullURL := c.baseURL + path

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "gh-watch")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	c.mu.RLock()
	cached, hasCache := c.cache[fullURL]
	c.mu.RUnlock()
	if hasCache && cached.etag != "" {
		req.Header.Set("If-None-Match", cached.etag)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()

	c.updateRateLimit(resp.Header, isSearch)

	if resp.StatusCode == http.StatusNotModified && hasCache {
		return cached.body, true, nil
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, false, err
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, false, fmt.Errorf("github api %s: status %d: %s", path, resp.StatusCode, truncateErr(body))
	}

	if etag := resp.Header.Get("ETag"); etag != "" {
		c.mu.Lock()
		c.cache[fullURL] = cacheEntry{etag: etag, body: body}
		c.mu.Unlock()
	}

	return body, false, nil
}

func (c *Client) updateRateLimit(h http.Header, isSearch bool) {
	remStr := h.Get("X-RateLimit-Remaining")
	limStr := h.Get("X-RateLimit-Limit")
	rstStr := h.Get("X-RateLimit-Reset")
	if remStr == "" && limStr == "" {
		return
	}

	rem, remErr := strconv.Atoi(remStr)
	lim, limErr := strconv.Atoi(limStr)
	rstUnix, rstErr := strconv.ParseInt(rstStr, 10, 64)

	c.mu.Lock()
	defer c.mu.Unlock()
	if isSearch {
		if remErr == nil {
			c.rateLimit.SearchRemaining = rem
		}
		if limErr == nil {
			c.rateLimit.SearchLimit = lim
		}
		if rstErr == nil {
			c.rateLimit.SearchReset = time.Unix(rstUnix, 0)
		}
	} else {
		if remErr == nil {
			c.rateLimit.CoreRemaining = rem
		}
		if limErr == nil {
			c.rateLimit.CoreLimit = lim
		}
		if rstErr == nil {
			c.rateLimit.CoreReset = time.Unix(rstUnix, 0)
		}
	}
}

func truncateErr(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 160 {
		return s[:160] + "..."
	}
	return s
}

// --- API wire structs ---

type searchIssuesResponse struct {
	Items []struct {
		Number        int       `json:"number"`
		Title         string    `json:"title"`
		State         string    `json:"state"`
		Draft         bool      `json:"draft"`
		Body          string    `json:"body"`
		HTMLURL       string    `json:"html_url"`
		RepositoryURL string    `json:"repository_url"`
		Comments      int       `json:"comments"`
		CreatedAt     time.Time `json:"created_at"`
		UpdatedAt     time.Time `json:"updated_at"`
		User          struct {
			Login string `json:"login"`
		} `json:"user"`
		Labels []struct {
			Name string `json:"name"`
		} `json:"labels"`
		Assignees []struct {
			Login string `json:"login"`
		} `json:"assignees"`
		Milestone *struct {
			Title string `json:"title"`
		} `json:"milestone"`
	} `json:"items"`
}

// SearchPRs runs a faceted GitHub search scoped to Pull Requests.
func (c *Client) SearchPRs(ctx context.Context, query string, perPage int) ([]PullRequest, bool, error) {
	if perPage <= 0 {
		perPage = 25
	}
	scoped := ScopeQueryForType(query, "pr")
	path := fmt.Sprintf("/search/issues?q=%s&sort=updated&order=desc&per_page=%d", url.QueryEscape(scoped), perPage)

	body, notMod, err := c.getJSON(ctx, path, true)
	if err != nil {
		return nil, false, err
	}

	var raw searchIssuesResponse
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, notMod, err
	}

	prs := make([]PullRequest, 0, len(raw.Items))
	for _, it := range raw.Items {
		prs = append(prs, PullRequest{
			Repo:      RepoFromAPIURL(it.RepositoryURL),
			Number:    it.Number,
			Title:     it.Title,
			Author:    it.User.Login,
			State:     it.State,
			Draft:     it.Draft,
			Body:      it.Body,
			HTMLURL:   it.HTMLURL,
			Comments:  it.Comments,
			CreatedAt: it.CreatedAt,
			UpdatedAt: it.UpdatedAt,
		})
	}
	return prs, notMod, nil
}

// SearchIssues runs a faceted GitHub search scoped to Issues.
func (c *Client) SearchIssues(ctx context.Context, query string, perPage int) ([]Issue, bool, error) {
	if perPage <= 0 {
		perPage = 25
	}
	scoped := ScopeQueryForType(query, "issue")
	path := fmt.Sprintf("/search/issues?q=%s&sort=updated&order=desc&per_page=%d", url.QueryEscape(scoped), perPage)

	body, notMod, err := c.getJSON(ctx, path, true)
	if err != nil {
		return nil, false, err
	}

	var raw searchIssuesResponse
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, notMod, err
	}

	issues := make([]Issue, 0, len(raw.Items))
	for _, it := range raw.Items {
		labels := make([]string, 0, len(it.Labels))
		for _, l := range it.Labels {
			labels = append(labels, l.Name)
		}
		assignees := make([]string, 0, len(it.Assignees))
		for _, a := range it.Assignees {
			assignees = append(assignees, a.Login)
		}
		milestone := ""
		if it.Milestone != nil {
			milestone = it.Milestone.Title
		}
		issues = append(issues, Issue{
			Repo:      RepoFromAPIURL(it.RepositoryURL),
			Number:    it.Number,
			Title:     it.Title,
			Author:    it.User.Login,
			State:     it.State,
			Labels:    labels,
			Assignees: assignees,
			Milestone: milestone,
			Comments:  it.Comments,
			Body:      it.Body,
			HTMLURL:   it.HTMLURL,
			CreatedAt: it.CreatedAt,
			UpdatedAt: it.UpdatedAt,
		})
	}
	return issues, notMod, nil
}

type prDetailResponse struct {
	Draft          bool   `json:"draft"`
	MergeableState string `json:"mergeable_state"`
	Additions      int    `json:"additions"`
	Deletions      int    `json:"deletions"`
	ReviewComments int    `json:"review_comments"`
	Head           struct {
		SHA string `json:"sha"`
		Ref string `json:"ref"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
}

// EnrichPR fetches PR head SHA, mergeability, diff stats, check runs, and reviews (all ETag-cached).
func (c *Client) EnrichPR(ctx context.Context, pr PullRequest) (PullRequest, error) {
	if pr.Repo == "" || pr.Number <= 0 {
		return pr, nil
	}

	detailPath := fmt.Sprintf("/repos/%s/pulls/%d", pr.Repo, pr.Number)
	body, _, err := c.getJSON(ctx, detailPath, false)
	if err != nil {
		return pr, err
	}
	var det prDetailResponse
	if err := json.Unmarshal(body, &det); err != nil {
		return pr, err
	}

	pr.Draft = det.Draft
	pr.MergeableState = det.MergeableState
	pr.Additions = det.Additions
	pr.Deletions = det.Deletions
	pr.ReviewComments = det.ReviewComments
	pr.HeadSHA = det.Head.SHA
	pr.HeadRef = det.Head.Ref
	pr.BaseRef = det.Base.Ref

	var wg sync.WaitGroup
	var checks []CheckRun
	var reviews []Review

	if pr.HeadSHA != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if cr, err := c.GetCheckRuns(ctx, pr.Repo, pr.HeadSHA); err == nil {
				checks = cr
			}
		}()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		if rv, err := c.GetPRReviews(ctx, pr.Repo, pr.Number); err == nil {
			reviews = rv
		}
	}()

	wg.Wait()
	pr.Checks = checks
	pr.Reviews = reviews
	pr.Enriched = true
	return pr, nil
}

type checkRunsResponse struct {
	CheckRuns []struct {
		ID          int64     `json:"id"`
		Name        string    `json:"name"`
		Status      string    `json:"status"`
		Conclusion  string    `json:"conclusion"`
		HTMLURL     string    `json:"html_url"`
		StartedAt   time.Time `json:"started_at"`
		CompletedAt time.Time `json:"completed_at"`
	} `json:"check_runs"`
}

// GetCheckRuns fetches all check runs for a commit SHA (ETag-cached).
func (c *Client) GetCheckRuns(ctx context.Context, repo, sha string) ([]CheckRun, error) {
	path := fmt.Sprintf("/repos/%s/commits/%s/check-runs?per_page=100", repo, sha)
	body, _, err := c.getJSON(ctx, path, false)
	if err != nil {
		return nil, err
	}

	var raw checkRunsResponse
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}

	// Deduplicate by name, keeping the latest check run per name (e.g. after re-runs).
	byName := make(map[string]CheckRun, len(raw.CheckRuns))
	order := make([]string, 0, len(raw.CheckRuns))
	for _, r := range raw.CheckRuns {
		cr := CheckRun{
			ID:         r.ID,
			Name:       r.Name,
			Status:     r.Status,
			Conclusion: r.Conclusion,
			HTMLURL:    r.HTMLURL,
			StartedAt:  r.StartedAt,
			UpdatedAt:  r.CompletedAt,
		}
		if prev, exists := byName[r.Name]; !exists {
			order = append(order, r.Name)
			byName[r.Name] = cr
		} else if cr.ID > prev.ID {
			byName[r.Name] = cr
		}
	}

	out := make([]CheckRun, 0, len(order))
	for _, name := range order {
		out = append(out, byName[name])
	}
	return out, nil
}

type prReviewItem struct {
	User struct {
		Login string `json:"login"`
	} `json:"user"`
	State string `json:"state"`
}

// GetPRReviews fetches PR reviews and collapses them to the latest decision per reviewer.
func (c *Client) GetPRReviews(ctx context.Context, repo string, number int) ([]Review, error) {
	path := fmt.Sprintf("/repos/%s/pulls/%d/reviews?per_page=100", repo, number)
	body, _, err := c.getJSON(ctx, path, false)
	if err != nil {
		return nil, err
	}

	var raw []prReviewItem
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}

	latest := make(map[string]string)
	var order []string
	for _, r := range raw {
		login := r.User.Login
		if login == "" {
			continue
		}
		// Only track meaningful review states; comments don't overwrite an approval/request-changes.
		switch r.State {
		case "APPROVED", "CHANGES_REQUESTED", "DISMISSED":
			if _, ok := latest[login]; !ok {
				order = append(order, login)
			}
			latest[login] = r.State
		case "COMMENTED":
			if _, ok := latest[login]; !ok {
				order = append(order, login)
				latest[login] = r.State
			}
		}
	}

	out := make([]Review, 0, len(order))
	for _, login := range order {
		if latest[login] == "DISMISSED" {
			continue
		}
		out = append(out, Review{Author: login, State: latest[login]})
	}
	return out, nil
}

type workflowRunsResponse struct {
	WorkflowRuns []struct {
		ID           int64     `json:"id"`
		Name         string    `json:"name"`
		DisplayTitle string    `json:"display_title"`
		HeadBranch   string    `json:"head_branch"`
		HeadSHA      string    `json:"head_sha"`
		Event        string    `json:"event"`
		Status       string    `json:"status"`
		Conclusion   string    `json:"conclusion"`
		RunNumber    int       `json:"run_number"`
		RunAttempt   int       `json:"run_attempt"`
		HTMLURL      string    `json:"html_url"`
		CreatedAt    time.Time `json:"created_at"`
		UpdatedAt    time.Time `json:"updated_at"`
		Actor        struct {
			Login string `json:"login"`
		} `json:"actor"`
	} `json:"workflow_runs"`
}

// ListWorkflowRuns fetches recent GitHub Actions workflow runs for a repo (ETag-cached).
func (c *Client) ListWorkflowRuns(ctx context.Context, repo string, perPage int) ([]WorkflowRun, bool, error) {
	if repo == "" {
		return nil, false, nil
	}
	if perPage <= 0 {
		perPage = 20
	}
	path := fmt.Sprintf("/repos/%s/actions/runs?per_page=%d", repo, perPage)
	body, notMod, err := c.getJSON(ctx, path, false)
	if err != nil {
		return nil, false, err
	}

	var raw workflowRunsResponse
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, notMod, err
	}

	runs := make([]WorkflowRun, 0, len(raw.WorkflowRuns))
	for _, r := range raw.WorkflowRuns {
		runs = append(runs, WorkflowRun{
			ID:           r.ID,
			Repo:         repo,
			Name:         r.Name,
			DisplayTitle: r.DisplayTitle,
			HeadBranch:   r.HeadBranch,
			HeadSHA:      r.HeadSHA,
			Event:        r.Event,
			Actor:        r.Actor.Login,
			Status:       r.Status,
			Conclusion:   r.Conclusion,
			RunNumber:    r.RunNumber,
			RunAttempt:   r.RunAttempt,
			HTMLURL:      r.HTMLURL,
			CreatedAt:    r.CreatedAt,
			UpdatedAt:    r.UpdatedAt,
		})
	}
	return runs, notMod, nil
}

type workflowJobsResponse struct {
	Jobs []struct {
		ID          int64     `json:"id"`
		Name        string    `json:"name"`
		Status      string    `json:"status"`
		Conclusion  string    `json:"conclusion"`
		HTMLURL     string    `json:"html_url"`
		StartedAt   time.Time `json:"started_at"`
		CompletedAt time.Time `json:"completed_at"`
		Steps       []struct {
			Number     int    `json:"number"`
			Name       string `json:"name"`
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
		} `json:"steps"`
	} `json:"jobs"`
}

// ListWorkflowJobs fetches the jobs for a single workflow run (ETag-cached).
func (c *Client) ListWorkflowJobs(ctx context.Context, repo string, runID int64) ([]WorkflowJob, error) {
	path := fmt.Sprintf("/repos/%s/actions/runs/%d/jobs?per_page=100", repo, runID)
	body, _, err := c.getJSON(ctx, path, false)
	if err != nil {
		return nil, err
	}

	var raw workflowJobsResponse
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}

	jobs := make([]WorkflowJob, 0, len(raw.Jobs))
	for _, j := range raw.Jobs {
		steps := make([]WorkflowStep, 0, len(j.Steps))
		for _, s := range j.Steps {
			steps = append(steps, WorkflowStep{
				Number:     s.Number,
				Name:       s.Name,
				Status:     s.Status,
				Conclusion: s.Conclusion,
			})
		}
		jobs = append(jobs, WorkflowJob{
			ID:          j.ID,
			Name:        j.Name,
			Status:      j.Status,
			Conclusion:  j.Conclusion,
			HTMLURL:     j.HTMLURL,
			StartedAt:   j.StartedAt,
			CompletedAt: j.CompletedAt,
			Steps:       steps,
		})
	}
	return jobs, nil
}

// MergePR merges a pull request via GitHub's REST API, passing sha when non-empty
// to prevent merging if a new commit was pushed since the PR was last loaded.
func (c *Client) MergePR(ctx context.Context, repo string, number int, sha string) error {
	if repo == "" || number <= 0 {
		return errors.New("invalid pull request target")
	}
	path := fmt.Sprintf("/repos/%s/pulls/%d/merge", repo, number)
	payload := map[string]string{}
	if sha != "" {
		payload["sha"] = sha
	}
	rawBody, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.baseURL+path, bytes.NewReader(rawBody))
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "gh-watch")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	c.updateRateLimit(resp.Header, false)
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var apiErr struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(body, &apiErr) == nil && apiErr.Message != "" {
			return fmt.Errorf("merge #%d failed: %s", number, apiErr.Message)
		}
		return fmt.Errorf("merge #%d failed (status %d): %s", number, resp.StatusCode, truncateErr(body))
	}

	// Clear cached ETags so the immediate refresh picks up the merged state cleanly.
	c.mu.Lock()
	c.cache = make(map[string]cacheEntry)
	c.mu.Unlock()
	return nil
}
