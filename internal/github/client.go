package github

import (
	"bytes"
	"container/list"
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

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/cli/go-gh/v2/pkg/auth"
)

const defaultMaxCacheEntries = 256

type cacheEntry struct {
	key  string
	etag string
	body []byte
}

// Client is a GitHub REST API client with bounded LRU ETag (304 Not Modified) caching,
// go-gh ASCII sanitization, and rate-limit / Retry-After tracking.
type Client struct {
	baseURL    string
	token      string
	httpClient *http.Client
	maxCache   int

	mu        sync.Mutex
	cache     map[string]*list.Element
	lru       *list.List
	rateLimit RateLimit
}

// restBaseURL derives the REST API base URL for github.com, *.ghe.com, or GHE Server.
func restBaseURL(host string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	switch {
	case h == "" || h == "github.com":
		return "https://api.github.com"
	case strings.HasSuffix(h, ".ghe.com"):
		return fmt.Sprintf("https://api.%s", h)
	default:
		return fmt.Sprintf("https://%s/api/v3", h)
	}
}

// NewClient creates a Client authenticated via go-gh (inheriting gh CLI credentials,
// Enterprise host config, and go-gh's asciisanitizer HTTP transport).
func NewClient() (*Client, error) {
	host, _ := auth.DefaultHost()
	if host == "" {
		host = "github.com"
	}
	token, _ := auth.TokenForHost(host)
	if token == "" {
		return nil, errors.New("not authenticated with GitHub: run `gh auth login` or set GITHUB_TOKEN")
	}

	httpClient, err := api.NewHTTPClient(api.ClientOptions{
		Host:      host,
		AuthToken: token,
		Timeout:   15 * time.Second,
		Headers: map[string]string{
			"Accept":               "application/vnd.github+json",
			"X-GitHub-Api-Version": "2022-11-28",
			"User-Agent":           "gh-watch",
		},
	})
	if err != nil {
		return nil, fmt.Errorf("init github http client: %w", err)
	}

	// Token is already attached by go-gh's auth transport; keep c.token empty so we don't duplicate it.
	return NewClientWithConfig(restBaseURL(host), "", httpClient), nil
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
		maxCache:   defaultMaxCacheEntries,
		cache:      make(map[string]*list.Element),
		lru:        list.New(),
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
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rateLimit
}

func (c *Client) cacheGet(key string) (cacheEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	elem, ok := c.cache[key]
	if !ok {
		return cacheEntry{}, false
	}
	c.lru.MoveToFront(elem)
	return elem.Value.(cacheEntry), true
}

func (c *Client) cachePut(key, etag string, body []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.cache[key]; ok {
		elem.Value = cacheEntry{key: key, etag: etag, body: body}
		c.lru.MoveToFront(elem)
		return
	}
	elem := c.lru.PushFront(cacheEntry{key: key, etag: etag, body: body})
	c.cache[key] = elem
	limit := c.maxCache
	if limit <= 0 {
		limit = defaultMaxCacheEntries
	}
	for c.lru.Len() > limit {
		back := c.lru.Back()
		if back == nil {
			break
		}
		c.lru.Remove(back)
		delete(c.cache, back.Value.(cacheEntry).key)
	}
}

func (c *Client) cacheClear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cache = make(map[string]*list.Element)
	c.lru.Init()
}

// getJSON performs a GET request with If-None-Match caching.
// Returns (body, notModified, error). When notModified is true, body is the cached payload.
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

	cached, hasCache := c.cacheGet(fullURL)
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
		return nil, false, parseAPIError(path, resp.StatusCode, resp.Header, body)
	}

	if etag := resp.Header.Get("ETag"); etag != "" {
		c.cachePut(fullURL, etag, body)
	}

	return body, false, nil
}

func parseAPIError(path string, statusCode int, h http.Header, body []byte) *APIError {
	msg := truncateErr(body)
	var apiBody struct {
		Message string `json:"message"`
		Errors  []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if json.Unmarshal(body, &apiBody) == nil {
		var detail string
		for _, e := range apiBody.Errors {
			if strings.TrimSpace(e.Message) != "" {
				detail = strings.TrimSpace(e.Message)
				break
			}
		}
		switch {
		case apiBody.Message != "" && detail != "":
			msg = apiBody.Message + ": " + detail
		case apiBody.Message != "":
			msg = apiBody.Message
		case detail != "":
			msg = detail
		}
	}

	apiErr := &APIError{
		Path:       path,
		StatusCode: statusCode,
		Message:    msg,
	}
	if ra := strings.TrimSpace(h.Get("Retry-After")); ra != "" {
		if secs, err := strconv.Atoi(ra); err == nil && secs > 0 {
			apiErr.RetryAfter = time.Duration(secs) * time.Second
		} else if t, err := http.ParseTime(ra); err == nil {
			if d := time.Until(t); d > 0 {
				apiErr.RetryAfter = d
			}
		}
	}
	if rst := strings.TrimSpace(h.Get("X-RateLimit-Reset")); rst != "" {
		if unix, err := strconv.ParseInt(rst, 10, 64); err == nil {
			apiErr.RateLimitReset = time.Unix(unix, 0)
		}
	}
	return apiErr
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
		perPage = 20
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

// EnrichPR fetches PR head SHA, mergeability, diff stats, check runs, commit statuses, and reviews (all ETag-cached).
func (c *Client) EnrichPR(ctx context.Context, pr PullRequest) (PullRequest, error) {
	if !ValidRepo(pr.Repo) || pr.Number <= 0 {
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
	var checkRuns []CheckRun
	var commitStatuses []CheckRun
	var reviews []Review
	var threadsTotal, threadsResolved, threadsUnresolved int

	if pr.HeadSHA != "" {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if cr, err := c.GetCheckRuns(ctx, pr.Repo, pr.HeadSHA); err == nil {
				checkRuns = cr
			}
		}()
		go func() {
			defer wg.Done()
			if cs, err := c.GetCommitStatuses(ctx, pr.Repo, pr.HeadSHA); err == nil {
				commitStatuses = cs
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

	// Only query GraphQL reviewThreads when the PR has inline review comments (saves GraphQL quota).
	if pr.ReviewComments > 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if tot, res, unres, err := c.GetPRReviewThreads(ctx, pr.Repo, pr.Number); err == nil {
				threadsTotal = tot
				threadsResolved = res
				threadsUnresolved = unres
			}
		}()
	}

	wg.Wait()
	pr.Checks = mergeChecks(checkRuns, commitStatuses)
	pr.Reviews = reviews
	pr.ReviewThreadsTotal = threadsTotal
	pr.ReviewThreadsResolved = threadsResolved
	pr.ReviewThreadsUnresolved = threadsUnresolved
	pr.Enriched = true
	return pr, nil
}

// mergeChecks combines check-runs and legacy commit statuses, avoiding duplicate names.
func mergeChecks(checkRuns, statuses []CheckRun) []CheckRun {
	if len(statuses) == 0 {
		return checkRuns
	}
	seen := make(map[string]struct{}, len(checkRuns))
	out := make([]CheckRun, 0, len(checkRuns)+len(statuses))
	for _, c := range checkRuns {
		seen[c.Name] = struct{}{}
		out = append(out, c)
	}
	for _, s := range statuses {
		if _, exists := seen[s.Name]; !exists {
			seen[s.Name] = struct{}{}
			out = append(out, s)
		}
	}
	return out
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
	if !ValidRepo(repo) || sha == "" {
		return nil, fmt.Errorf("invalid repo or sha")
	}
	path := fmt.Sprintf("/repos/%s/commits/%s/check-runs?per_page=100", repo, url.PathEscape(sha))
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

type commitStatusResponse struct {
	Statuses []struct {
		ID        int64     `json:"id"`
		Context   string    `json:"context"`
		State     string    `json:"state"` // pending, success, failure, error
		TargetURL string    `json:"target_url"`
		CreatedAt time.Time `json:"created_at"`
		UpdatedAt time.Time `json:"updated_at"`
	} `json:"statuses"`
}

// GetCommitStatuses fetches legacy commit statuses (e.g. Vercel, CircleCI, Jenkins)
// and normalizes them into CheckRun values (ETag-cached).
func (c *Client) GetCommitStatuses(ctx context.Context, repo, sha string) ([]CheckRun, error) {
	if !ValidRepo(repo) || sha == "" {
		return nil, fmt.Errorf("invalid repo or sha")
	}
	path := fmt.Sprintf("/repos/%s/commits/%s/status?per_page=100", repo, url.PathEscape(sha))
	body, _, err := c.getJSON(ctx, path, false)
	if err != nil {
		return nil, err
	}

	var raw commitStatusResponse
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}

	out := make([]CheckRun, 0, len(raw.Statuses))
	for _, s := range raw.Statuses {
		status := "completed"
		conclusion := s.State
		if s.State == "pending" {
			status = "in_progress"
			conclusion = ""
		}
		out = append(out, CheckRun{
			ID:         s.ID,
			Name:       s.Context,
			Status:     status,
			Conclusion: conclusion,
			HTMLURL:    s.TargetURL,
			StartedAt:  s.CreatedAt,
			UpdatedAt:  s.UpdatedAt,
		})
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
	if !ValidRepo(repo) || number <= 0 {
		return nil, fmt.Errorf("invalid repo or pr number")
	}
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

// GetPRReviewThreads queries GitHub's GraphQL API for review thread resolution counts
// (the REST API does not expose whether inline review conversations are resolved).
func (c *Client) GetPRReviewThreads(ctx context.Context, repo string, number int) (total, resolved, unresolved int, err error) {
	if !ValidRepo(repo) || number <= 0 {
		return 0, 0, 0, fmt.Errorf("invalid repo or pr number")
	}
	owner, name, _ := strings.Cut(repo, "/")

	const query = `query($owner: String!, $repo: String!, $number: Int!) {
  repository(owner: $owner, name: $repo) {
    pullRequest(number: $number) {
      reviewThreads(first: 100) {
        totalCount
        nodes {
          isResolved
        }
      }
    }
  }
}`
	payload := map[string]any{
		"query": query,
		"variables": map[string]any{
			"owner":  owner,
			"repo":   name,
			"number": number,
		},
	}
	rawBody, err := json.Marshal(payload)
	if err != nil {
		return 0, 0, 0, err
	}

	gqlURL := c.graphqlURL()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, gqlURL, bytes.NewReader(rawBody))
	if err != nil {
		return 0, 0, 0, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "gh-watch")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, 0, 0, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, 0, 0, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, 0, 0, parseAPIError("/graphql", resp.StatusCode, resp.Header, body)
	}

	var parsed struct {
		Data struct {
			Repository struct {
				PullRequest struct {
					ReviewThreads struct {
						TotalCount int `json:"totalCount"`
						Nodes      []struct {
							IsResolved bool `json:"isResolved"`
						} `json:"nodes"`
					} `json:"reviewThreads"`
				} `json:"pullRequest"`
			} `json:"repository"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return 0, 0, 0, err
	}

	rt := parsed.Data.Repository.PullRequest.ReviewThreads
	for _, n := range rt.Nodes {
		if n.IsResolved {
			resolved++
		} else {
			unresolved++
		}
	}
	total = rt.TotalCount
	if total < resolved+unresolved {
		total = resolved + unresolved
	}
	return total, resolved, unresolved, nil
}

func (c *Client) graphqlURL() string {
	if strings.HasSuffix(c.baseURL, "/api/v3") {
		return strings.TrimSuffix(c.baseURL, "/v3") + "/graphql"
	}
	return c.baseURL + "/graphql"
}

type repoSettingsResponse struct {
	AllowMergeCommit *bool `json:"allow_merge_commit"`
	AllowSquashMerge *bool `json:"allow_squash_merge"`
	AllowRebaseMerge *bool `json:"allow_rebase_merge"`
}

// GetRepoMergeSettings fetches which merge methods a repository allows (ETag-cached).
func (c *Client) GetRepoMergeSettings(ctx context.Context, repo string) (RepoMergeSettings, error) {
	if !ValidRepo(repo) {
		return RepoMergeSettings{AllowMergeCommit: true}, fmt.Errorf("invalid repo %q", repo)
	}
	path := fmt.Sprintf("/repos/%s", repo)
	body, _, err := c.getJSON(ctx, path, false)
	if err != nil {
		return RepoMergeSettings{}, err
	}
	var raw repoSettingsResponse
	if err := json.Unmarshal(body, &raw); err != nil {
		return RepoMergeSettings{}, err
	}
	s := RepoMergeSettings{
		AllowMergeCommit: true,
		AllowSquashMerge: true,
		AllowRebaseMerge: true,
	}
	if raw.AllowMergeCommit != nil {
		s.AllowMergeCommit = *raw.AllowMergeCommit
	}
	if raw.AllowSquashMerge != nil {
		s.AllowSquashMerge = *raw.AllowSquashMerge
	}
	if raw.AllowRebaseMerge != nil {
		s.AllowRebaseMerge = *raw.AllowRebaseMerge
	}
	return s, nil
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
		RunStartedAt time.Time `json:"run_started_at"`
		UpdatedAt    time.Time `json:"updated_at"`
		Actor        struct {
			Login string `json:"login"`
		} `json:"actor"`
	} `json:"workflow_runs"`
}

// ListWorkflowRuns fetches recent GitHub Actions workflow runs for a repo (ETag-cached).
func (c *Client) ListWorkflowRuns(ctx context.Context, repo string, perPage int) ([]WorkflowRun, bool, error) {
	return c.ListWorkflowRunsByStatus(ctx, repo, "", perPage)
}

// ListWorkflowRunsByStatus fetches GitHub Actions workflow runs for a repo,
// optionally filtered by status (e.g. "in_progress", "queued") (ETag-cached).
func (c *Client) ListWorkflowRunsByStatus(ctx context.Context, repo, status string, perPage int) ([]WorkflowRun, bool, error) {
	if !ValidRepo(repo) {
		return nil, false, nil
	}
	if perPage <= 0 {
		perPage = 50
	}
	path := fmt.Sprintf("/repos/%s/actions/runs?per_page=%d", repo, perPage)
	if status != "" {
		path += "&status=" + url.QueryEscape(status)
	}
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
			RunStartedAt: r.RunStartedAt,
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
	if !ValidRepo(repo) || runID <= 0 {
		return nil, fmt.Errorf("invalid repo or run id")
	}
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

// MergePR merges a pull request via GitHub's REST API, passing sha (to prevent merging stale commits)
// and optional mergeMethod ("merge", "squash", or "rebase").
func (c *Client) MergePR(ctx context.Context, repo string, number int, sha, mergeMethod string) error {
	if !ValidRepo(repo) || number <= 0 {
		return errors.New("invalid pull request target")
	}
	path := fmt.Sprintf("/repos/%s/pulls/%d/merge", repo, number)
	payload := map[string]string{}
	if sha != "" {
		payload["sha"] = sha
	}
	if mergeMethod != "" {
		payload["merge_method"] = mergeMethod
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
		return parseAPIError(path, resp.StatusCode, resp.Header, body)
	}

	c.cacheClear()
	return nil
}
