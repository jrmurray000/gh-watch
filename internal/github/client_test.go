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
	if err := c.MergePR(context.Background(), "acme/app", 101, "deadbeef"); err != nil {
		t.Fatalf("MergePR error: %v", err)
	}
	if gotMethod != http.MethodPut || gotPath != "/repos/acme/app/pulls/101/merge" {
		t.Fatalf("unexpected request: %s %s", gotMethod, gotPath)
	}
	if !strings.Contains(gotBody, `"sha":"deadbeef"`) {
		t.Fatalf("expected sha in merge body, got %q", gotBody)
	}
}
