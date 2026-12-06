package github

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// CIStatus summarizes a check run, workflow run, or aggregate PR CI status.
type CIStatus string

const (
	CINone    CIStatus = "none"
	CIQueued  CIStatus = "queued"
	CIPending CIStatus = "pending" // actively in_progress
	CISuccess CIStatus = "success"
	CISkipped CIStatus = "skipped" // skipped or neutral (did not run)
	CIFailure CIStatus = "failure"
)

// IsActive reports whether a check or workflow run is queued or actively in progress.
func (s CIStatus) IsActive() bool {
	return s == CIPending || s == CIQueued
}

// ReviewStatus summarizes aggregate review state for a Pull Request.
type ReviewStatus string

const (
	ReviewNone             ReviewStatus = "none"
	ReviewPending          ReviewStatus = "pending"
	ReviewApproved         ReviewStatus = "approved"
	ReviewChangesRequested ReviewStatus = "changes_requested"
)

// APIError is a typed GitHub API error carrying status code and retry hints.
type APIError struct {
	Path           string
	StatusCode     int
	Message        string
	RetryAfter     time.Duration
	RateLimitReset time.Time
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("github api %s: status %d: %s", e.Path, e.StatusCode, e.Message)
	}
	return fmt.Sprintf("github api %s: status %d", e.Path, e.StatusCode)
}

// RepoMergeSettings records which merge strategies a repository allows.
type RepoMergeSettings struct {
	AllowMergeCommit bool
	AllowSquashMerge bool
	AllowRebaseMerge bool
}

// statusFrom normalizes GitHub's (status, conclusion) pair into a CIStatus.
func statusFrom(status, conclusion string) CIStatus {
	st := strings.ToLower(strings.TrimSpace(status))
	conc := strings.ToLower(strings.TrimSpace(conclusion))
	switch st {
	case "in_progress":
		return CIPending
	case "queued", "waiting", "requested", "pending":
		return CIQueued
	case "completed":
		switch conc {
		case "success":
			return CISuccess
		case "neutral", "skipped":
			return CISkipped
		case "":
			return CIPending
		default:
			return CIFailure
		}
	default:
		return CIQueued
	}
}

// CheckRun represents a single CI check (GitHub Actions check-run or legacy commit status).
type CheckRun struct {
	ID         int64
	Name       string
	Status     string // queued, in_progress, completed
	Conclusion string // success, failure, neutral, cancelled, skipped, timed_out, action_required
	HTMLURL    string
	StartedAt  time.Time
	UpdatedAt  time.Time
}

// AggregateStatus converts Status/Conclusion into a normalized CIStatus.
func (c CheckRun) AggregateStatus() CIStatus {
	return statusFrom(c.Status, c.Conclusion)
}

// Review represents the latest meaningful review decision by a single user.
type Review struct {
	Author string
	State  string // APPROVED, CHANGES_REQUESTED, COMMENTED, DISMISSED
}

// PullRequest is the normalized PR model rendered by the UI.
type PullRequest struct {
	Repo           string // owner/name
	Number         int
	Title          string
	Author         string
	State          string
	Draft          bool
	HTMLURL        string
	HeadSHA        string
	HeadRef        string
	BaseRef        string
	MergeableState string // clean, dirty, blocked, behind, unstable, unknown
	Additions               int
	Deletions               int
	Comments                int
	ReviewComments          int
	ReviewThreadsTotal      int
	ReviewThreadsResolved   int
	ReviewThreadsUnresolved int
	Body                    string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	Checks         []CheckRun
	Reviews        []Review
	Enriched       bool
}

// Key uniquely identifies a PR across repos.
func (p PullRequest) Key() string {
	return p.Repo + "#" + strconv.Itoa(p.Number)
}

// CIState aggregates all check-runs and commit statuses on this PR.
func (p PullRequest) CIState() CIStatus {
	if len(p.Checks) == 0 {
		return CINone
	}
	hasRunning := false
	hasQueued := false
	for _, c := range p.Checks {
		switch c.AggregateStatus() {
		case CIFailure:
			return CIFailure
		case CIPending:
			hasRunning = true
		case CIQueued:
			hasQueued = true
		}
	}
	if hasRunning {
		return CIPending
	}
	if hasQueued {
		return CIQueued
	}
	return CISuccess
}

// CheckCounts returns (passed, total, pending, failed).
func (p PullRequest) CheckCounts() (passed, total, pending, failed int) {
	total = len(p.Checks)
	for _, c := range p.Checks {
		switch c.AggregateStatus() {
		case CISuccess, CISkipped:
			passed++
		case CIPending, CIQueued:
			pending++
		case CIFailure:
			failed++
		}
	}
	return passed, total, pending, failed
}

// ReviewState aggregates the latest review decisions.
func (p PullRequest) ReviewState() ReviewStatus {
	if len(p.Reviews) == 0 {
		return ReviewNone
	}
	approved := false
	for _, r := range p.Reviews {
		if r.State == "CHANGES_REQUESTED" {
			return ReviewChangesRequested
		}
		if r.State == "APPROVED" {
			approved = true
		}
	}
	if approved {
		return ReviewApproved
	}
	return ReviewPending
}

// Issue is the normalized Issue model rendered by the UI.
type Issue struct {
	Repo      string
	Number    int
	Title     string
	Author    string
	State     string
	Labels    []string
	Assignees []string
	Milestone string
	Comments  int
	Body      string
	HTMLURL   string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Key uniquely identifies an issue across repos.
func (i Issue) Key() string {
	return i.Repo + "#" + strconv.Itoa(i.Number)
}

// WorkflowStep represents a single step inside a GitHub Actions job.
type WorkflowStep struct {
	Number     int
	Name       string
	Status     string // queued, in_progress, completed
	Conclusion string
}

// AggregateStatus converts step status/conclusion to CIStatus.
func (s WorkflowStep) AggregateStatus() CIStatus {
	return statusFrom(s.Status, s.Conclusion)
}

// WorkflowJob represents a single job inside a GitHub Actions workflow run.
type WorkflowJob struct {
	ID          int64
	Name        string
	Status      string // queued, in_progress, completed
	Conclusion  string
	HTMLURL     string
	StartedAt   time.Time
	CompletedAt time.Time
	Steps       []WorkflowStep
}

// AggregateStatus converts job status/conclusion to CIStatus.
func (j WorkflowJob) AggregateStatus() CIStatus {
	return statusFrom(j.Status, j.Conclusion)
}

// WorkflowRun represents a GitHub Actions workflow run.
type WorkflowRun struct {
	ID           int64
	Repo         string
	Name         string
	DisplayTitle string
	HeadBranch   string
	HeadSHA      string
	Event        string
	Actor        string
	Status       string // queued, in_progress, completed, waiting
	Conclusion   string
	RunNumber    int
	RunAttempt   int
	HTMLURL      string
	CreatedAt    time.Time
	RunStartedAt time.Time
	UpdatedAt    time.Time
	Jobs         []WorkflowJob
	JobsLoaded   bool
}

// Key uniquely identifies a workflow run.
func (w WorkflowRun) Key() string {
	return w.Repo + ":run:" + strconv.FormatInt(w.ID, 10)
}

// StartedAt returns RunStartedAt when available, falling back to CreatedAt (matching gh run list).
func (w WorkflowRun) StartedAt() time.Time {
	if !w.RunStartedAt.IsZero() {
		return w.RunStartedAt
	}
	return w.CreatedAt
}

// IsCompleted reports whether the workflow run has finished executing.
func (w WorkflowRun) IsCompleted() bool {
	return strings.EqualFold(strings.TrimSpace(w.Status), "completed")
}

// AggregateStatus converts run status/conclusion to CIStatus.
func (w WorkflowRun) AggregateStatus() CIStatus {
	return statusFrom(w.Status, w.Conclusion)
}

// RateLimit tracks remaining GitHub API quotas.
type RateLimit struct {
	CoreRemaining   int
	CoreLimit       int
	CoreReset       time.Time
	SearchRemaining int
	SearchLimit     int
	SearchReset     time.Time
}
