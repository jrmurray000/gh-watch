package github

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestClientETagCaching(t *testing.T) {
	var hits int
	var sawIfNoneMatch string

	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			hits++
			h := make(http.Header)
			h.Set("X-RateLimit-Limit", "5000")
			h.Set("X-RateLimit-Remaining", "4999")
			if inm := r.Header.Get("If-None-Match"); inm != "" {
				sawIfNoneMatch = inm
				return &http.Response{
					StatusCode: http.StatusNotModified,
					Header:     h,
					Body:       io.NopCloser(strings.NewReader("")),
				}, nil
			}
			h.Set("ETag", `"abc123"`)
			h.Set("Content-Type", "application/json")
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     h,
				Body:       io.NopCloser(strings.NewReader(`{"workflow_runs":[{"id":42,"name":"CI","status":"in_progress","head_branch":"main"}]}`)),
			}, nil
		}),
	}

	c := NewClientWithConfig("https://api.github.test", "test-token", httpClient)

	runs1, notMod1, err := c.ListWorkflowRuns(context.Background(), "acme/app", 10)
	if err != nil {
		t.Fatalf("first call error: %v", err)
	}
	if notMod1 {
		t.Fatalf("expected first call notMod=false")
	}
	if len(runs1) != 1 || runs1[0].ID != 42 {
		t.Fatalf("unexpected runs1: %+v", runs1)
	}

	runs2, notMod2, err := c.ListWorkflowRuns(context.Background(), "acme/app", 10)
	if err != nil {
		t.Fatalf("second call error: %v", err)
	}
	if !notMod2 {
		t.Fatalf("expected second call notMod=true (304 cached)")
	}
	if sawIfNoneMatch != `"abc123"` {
		t.Fatalf("expected If-None-Match \"abc123\", got %q", sawIfNoneMatch)
	}
	if len(runs2) != 1 || runs2[0].Name != "CI" {
		t.Fatalf("expected cached runs on 304, got %+v", runs2)
	}
	if hits != 2 {
		t.Fatalf("expected 2 server hits, got %d", hits)
	}
	if rl := c.RateLimit(); rl.CoreRemaining != 4999 {
		t.Fatalf("expected CoreRemaining=4999, got %d", rl.CoreRemaining)
	}
}

func TestComputeInterval(t *testing.T) {
	rlOK := RateLimit{CoreRemaining: 4500, CoreLimit: 5000, SearchRemaining: 25, SearchLimit: 30}
	rlLow := RateLimit{CoreRemaining: 50, CoreLimit: 5000, SearchRemaining: 25, SearchLimit: 30}

	if d := ComputeInterval(30*time.Second, 8*time.Second, true, rlOK, false); d != 8*time.Second {
		t.Errorf("active foreground interval = %v, want 8s", d)
	}
	if d := ComputeInterval(30*time.Second, 8*time.Second, false, rlOK, false); d != 30*time.Second {
		t.Errorf("idle foreground interval = %v, want 30s", d)
	}
	if d := ComputeInterval(30*time.Second, 8*time.Second, false, rlLow, false); d != 60*time.Second {
		t.Errorf("low-quota backoff interval = %v, want 60s", d)
	}
	if d := ComputeInterval(30*time.Second, 8*time.Second, false, rlOK, true); d != 60*time.Second {
		t.Errorf("background tab interval = %v, want 60s", d)
	}
}

func TestClientMergePR(t *testing.T) {
	var gotMethod, gotPath, gotBody string
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			gotMethod = r.Method
			gotPath = r.URL.Path
			b, _ := io.ReadAll(r.Body)
			gotBody = string(b)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"merged":true}`)),
			}, nil
		}),
	}

	c := NewClientWithConfig("https://api.github.test", "test-token", httpClient)
	if err := c.MergePR(context.Background(), "acme/app", 101, "deadbeef", "squash"); err != nil {
		t.Fatalf("MergePR error: %v", err)
	}
	if gotMethod != http.MethodPut || gotPath != "/repos/acme/app/pulls/101/merge" {
		t.Fatalf("unexpected request: %s %s", gotMethod, gotPath)
	}
	if !strings.Contains(gotBody, `"sha":"deadbeef"`) || !strings.Contains(gotBody, `"merge_method":"squash"`) {
		t.Fatalf("expected sha and merge_method in merge body, got %q", gotBody)
	}
}

func TestLRUCacheEviction(t *testing.T) {
	c := NewClientWithConfig("https://api.github.test", "tok", nil)
	c.maxCache = 2
	c.cachePut("u1", "e1", []byte("1"))
	c.cachePut("u2", "e2", []byte("2"))
	// Touch u1 so u2 becomes LRU.
	if _, ok := c.cacheGet("u1"); !ok {
		t.Fatalf("expected u1 in cache")
	}
	c.cachePut("u3", "e3", []byte("3"))
	if _, ok := c.cacheGet("u2"); ok {
		t.Fatalf("expected u2 to be evicted")
	}
	if _, ok := c.cacheGet("u1"); !ok {
		t.Fatalf("expected u1 to remain")
	}
	if _, ok := c.cacheGet("u3"); !ok {
		t.Fatalf("expected u3 to remain")
	}
}

func TestCommitStatusesAndReviewCollapsing(t *testing.T) {
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			h := make(http.Header)
			switch r.URL.Path {
			case "/repos/acme/app/commits/abc123/status":
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     h,
					Body: io.NopCloser(strings.NewReader(`{"statuses":[
						{"id":1,"context":"vercel","state":"success","target_url":"https://vercel.com/1"},
						{"id":2,"context":"circleci","state":"pending"}
					]}`)),
				}, nil
			case "/repos/acme/app/pulls/5/reviews":
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     h,
					Body: io.NopCloser(strings.NewReader(`[
						{"user":{"login":"alice"},"state":"APPROVED"},
						{"user":{"login":"alice"},"state":"COMMENTED"},
						{"user":{"login":"bob"},"state":"APPROVED"},
						{"user":{"login":"bob"},"state":"DISMISSED"},
						{"user":{"login":"carol"},"state":"CHANGES_REQUESTED"}
					]`)),
				}, nil
			default:
				h.Set("Retry-After", "45")
				return &http.Response{
					StatusCode: http.StatusTooManyRequests,
					Header:     h,
					Body:       io.NopCloser(strings.NewReader(`{"message":"secondary rate limit"}`)),
				}, nil
			}
		}),
	}

	c := NewClientWithConfig("https://api.github.test", "tok", httpClient)
	statuses, err := c.GetCommitStatuses(context.Background(), "acme/app", "abc123")
	if err != nil {
		t.Fatalf("GetCommitStatuses err: %v", err)
	}
	if len(statuses) != 2 || statuses[0].AggregateStatus() != CISuccess || statuses[1].AggregateStatus() != CIPending {
		t.Fatalf("unexpected statuses: %+v", statuses)
	}

	reviews, err := c.GetPRReviews(context.Background(), "acme/app", 5)
	if err != nil {
		t.Fatalf("GetPRReviews err: %v", err)
	}
	if len(reviews) != 2 {
		t.Fatalf("expected 2 reviews (alice APPROVED, carol CHANGES_REQUESTED; bob DISMISSED removed), got %+v", reviews)
	}
	if reviews[0].Author != "alice" || reviews[0].State != "APPROVED" {
		t.Fatalf("expected alice APPROVED (not overwritten by COMMENTED), got %+v", reviews[0])
	}
	if reviews[1].Author != "carol" || reviews[1].State != "CHANGES_REQUESTED" {
		t.Fatalf("expected carol CHANGES_REQUESTED, got %+v", reviews[1])
	}

	// Verify APIError captures Retry-After on 429.
	_, _, err = c.SearchPRs(context.Background(), "repo:acme/app is:open", 10)
	apiErr, ok := err.(*APIError)
	if !ok {
		t.Fatalf("expected *APIError, got %T (%v)", err, err)
	}
	if apiErr.StatusCode != 429 || apiErr.RetryAfter != 45*time.Second {
		t.Fatalf("unexpected APIError: %+v", apiErr)
	}
}

func TestRestBaseURL(t *testing.T) {
	if got := restBaseURL("github.com"); got != "https://api.github.com" {
		t.Errorf("github.com -> %q", got)
	}
	if got := restBaseURL("acme.ghe.com"); got != "https://api.acme.ghe.com" {
		t.Errorf("acme.ghe.com -> %q", got)
	}
	if got := restBaseURL("git.corp.local"); got != "https://git.corp.local/api/v3" {
		t.Errorf("git.corp.local -> %q", got)
	}
}

func TestGetPRReviewThreads(t *testing.T) {
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.Method != http.MethodPost || r.URL.Path != "/graphql" {
				t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body: io.NopCloser(strings.NewReader(`{"data":{"repository":{"pullRequest":{"reviewThreads":{
					"totalCount":3,
					"nodes":[{"isResolved":true},{"isResolved":false},{"isResolved":true}]
				}}}}}`)),
			}, nil
		}),
	}
	c := NewClientWithConfig("https://api.github.test", "tok", httpClient)
	tot, res, unres, err := c.GetPRReviewThreads(context.Background(), "acme/app", 12)
	if err != nil {
		t.Fatalf("GetPRReviewThreads error: %v", err)
	}
	if tot != 3 || res != 2 || unres != 1 {
		t.Fatalf("got (%d, %d, %d), want (3, 2, 1)", tot, res, unres)
	}
}

func TestParseAPIErrorIncludesNestedValidationMessage(t *testing.T) {
	body := []byte(`{"message":"Validation Failed","errors":[{"message":"The listed users and repositories cannot be searched either because the resources do not exist or you do not have permission to view them.","resource":"Search","field":"q","code":"invalid"}]}`)
	apiErr := parseAPIError("/search/issues", http.StatusUnprocessableEntity, make(http.Header), body)
	if !strings.Contains(apiErr.Message, "Validation Failed") || !strings.Contains(apiErr.Message, "cannot be searched") {
		t.Fatalf("expected nested validation error detail, got %q", apiErr.Message)
	}
}

func TestFetchActionsSortsByCreatedAtDesc(t *testing.T) {
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			var payload string
			if strings.HasSuffix(r.URL.Path, "/jobs") {
				payload = `{"jobs":[]}`
			} else {
				// Run 1 was created earlier but updated later than Run 2; Run 3 ties CreatedAt with Run 2 and has higher ID.
				payload = `{"workflow_runs":[
					{"id":1,"name":"OlderSlow","status":"completed","conclusion":"success","created_at":"2026-12-15T10:00:00Z","updated_at":"2026-12-15T10:30:00Z"},
					{"id":2,"name":"NewerFast","status":"completed","conclusion":"success","created_at":"2026-12-15T10:15:00Z","updated_at":"2026-12-15T10:16:00Z"},
					{"id":3,"name":"NewerTie","status":"in_progress","created_at":"2026-12-15T10:15:00Z","updated_at":"2026-12-15T10:15:30Z"}
				]}`
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(payload)),
			}, nil
		}),
	}
	c := NewClientWithConfig("https://api.github.test", "tok", httpClient)
	runs, _, err := c.FetchActions(context.Background(), []string{"acme/app"}, "")
	if err != nil {
		t.Fatalf("FetchActions error: %v", err)
	}
	want := []int64{3, 2, 1}
	if len(runs) != len(want) {
		t.Fatalf("got %d runs, want %d", len(runs), len(want))
	}
	for i, w := range want {
		if runs[i].ID != w {
			t.Fatalf("runs[%d].ID = %d, want %d", i, runs[i].ID, w)
		}
	}
}
