package github

import "time"

// CIStatus summarizes a check run, workflow run, or aggregate PR CI status.
type CIStatus string

const (
	CINone    CIStatus = "none"
	CIPending CIStatus = "pending"
	CISuccess CIStatus = "success"
	CIFailure CIStatus = "failure"
)

// ReviewStatus summarizes aggregate review state for a Pull Request.
type ReviewStatus string

const (
	ReviewNone             ReviewStatus = "none"
	ReviewPending          ReviewStatus = "pending"
	ReviewApproved         ReviewStatus = "approved"
	ReviewChangesRequested ReviewStatus = "changes_requested"
)

// CheckRun represents a single CI check (e.g., a GitHub Actions job or external check).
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
	if c.Status != "completed" {
		return CIPending
	}
	switch c.Conclusion {
	case "success", "neutral", "skipped":
		return CISuccess
	case "":
		return CIPending
	default:
		return CIFailure
	}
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
	Additions      int
	Deletions      int
	Comments       int
	ReviewComments int
	Body           string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	Checks         []CheckRun
	Reviews        []Review
	Enriched       bool
}

// Key uniquely identifies a PR across repos.
func (p PullRequest) Key() string {
	return p.Repo + "#" + itoa(p.Number)
}

// CIState aggregates all check-runs on this PR.
func (p PullRequest) CIState() CIStatus {
	if len(p.Checks) == 0 {
		return CINone
	}
	hasPending := false
	for _, c := range p.Checks {
		switch c.AggregateStatus() {
		case CIFailure:
			return CIFailure
		case CIPending:
			hasPending = true
		}
	}
	if hasPending {
		return CIPending
	}
	return CISuccess
}

// CheckCounts returns (passed, total, pending, failed).
func (p PullRequest) CheckCounts() (passed, total, pending, failed int) {
	total = len(p.Checks)
	for _, c := range p.Checks {
		switch c.AggregateStatus() {
		case CISuccess:
			passed++
		case CIPending:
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
	return i.Repo + "#" + itoa(i.Number)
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
	if s.Status != "completed" {
		return CIPending
	}
	switch s.Conclusion {
	case "success", "neutral", "skipped":
		return CISuccess
	case "":
		return CIPending
	default:
		return CIFailure
	}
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
	if j.Status != "completed" {
		return CIPending
	}
	switch j.Conclusion {
	case "success", "neutral", "skipped":
		return CISuccess
	case "":
		return CIPending
	default:
		return CIFailure
	}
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
	UpdatedAt    time.Time
	Jobs         []WorkflowJob
	JobsLoaded   bool
}

// Key uniquely identifies a workflow run.
func (w WorkflowRun) Key() string {
	return w.Repo + ":run:" + itoa64(w.ID)
}

// AggregateStatus converts run status/conclusion to CIStatus.
func (w WorkflowRun) AggregateStatus() CIStatus {
	if w.Status != "completed" {
		return CIPending
	}
	switch w.Conclusion {
	case "success", "neutral", "skipped":
		return CISuccess
	case "":
		return CIPending
	default:
		return CIFailure
	}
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

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func itoa64(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [24]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
