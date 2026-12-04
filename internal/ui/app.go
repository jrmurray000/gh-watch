package ui

import (
	"os"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/jrmurray000/gh-watch/internal/config"
	gh "github.com/jrmurray000/gh-watch/internal/github"
)

// Tab identifies one of the three primary views.
type Tab int

const (
	TabPRs Tab = iota
	TabIssues
	TabActions
)

const wideSplitThreshold = 80

// ParseTab converts a string flag/config value into a Tab.
func ParseTab(s string) Tab {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "issues", "issue":
		return TabIssues
	case "actions", "action", "runs":
		return TabActions
	default:
		return TabPRs
	}
}

// Options configures the root TUI model.
type Options struct {
	Client       *gh.Client
	Config       config.Config
	InitialQuery string
	CurrentRepo  string
	InitialTab   Tab
}

// tabState consolidates all per-tab UI, polling, and error state.
type tabState struct {
	loading     bool
	gen         int
	selected    int
	selectedKey string
	scroll      int
	err         string
	errCount    int
	retryAfter  time.Duration
	pausedQuery string
	lastSync    time.Time
}

// layoutMetrics is the single source of truth for both View() and scroll clamping.
type layoutMetrics struct {
	width       int
	height      int
	wide        bool
	bodyTopY    int
	bodyHeight  int
	masterW     int
	masterH     int
	masterListH int
	detailW     int
	detailH     int
	detailRect  paneRect
}

// Model is the root Bubble Tea v2 model for gh-watch.
type Model struct {
	client      *gh.Client
	cfg         config.Config
	icons       iconSet
	currentRepo string

	width  int
	height int

	activeTab  Tab
	query      string
	queryRepos []string // cached gh.ExtractRepos(query)

	filterInput  textinput.Model
	filterActive bool

	presetMenuOpen bool
	repoMenuOpen   bool
	selectedRepo   string // manual override for Actions tab when query has no repo:

	prs     []gh.PullRequest
	issues  []gh.Issue
	actions []gh.WorkflowRun

	tabs         [3]tabState
	detailScroll int
	focusDetail  bool
	rateLimit    gh.RateLimit

	mergeArmedKey     string
	mergeArmedAt      time.Time
	mergingKey        string
	mergedKeys        map[string]bool
	repoMergeSettings map[string]gh.RepoMergeSettings
	statusNotice      string

	spinnerFrame int
	spinnerOn    bool
}

// NewModel builds the initial Bubble Tea v2 model.
func NewModel(opts Options) Model {
	ti := textinput.New()
	ti.Prompt = ""
	ti.Placeholder = "repo:owner/name is:open"
	ti.SetValue(opts.InitialQuery)
	ti.CharLimit = 256

	m := Model{
		client:            opts.Client,
		cfg:               opts.Config,
		icons:             resolveIcons(opts.Config.Icons, os.Getenv),
		currentRepo:       opts.CurrentRepo,
		width:             44,
		height:            30,
		activeTab:         opts.InitialTab,
		query:             opts.InitialQuery,
		queryRepos:        gh.ExtractRepos(opts.InitialQuery),
		filterInput:       ti,
		mergedKeys:        make(map[string]bool),
		repoMergeSettings: make(map[string]gh.RepoMergeSettings),
		rateLimit:         opts.Client.RateLimit(),
	}
	for i := range m.tabs {
		m.tabs[i].gen = 1
	}
	if opts.CurrentRepo != "" {
		m.selectedRepo = opts.CurrentRepo
	}
	return m
}

// Init kicks off initial fetches for all three tabs and starts the throbber and clock.
func (m Model) Init() tea.Cmd {
	return tea.Batch(
		m.fetchPRsCmd(),
		m.fetchIssuesCmd(),
		m.fetchActionsCmd(),
		spinnerTickCmd(),
		clockTickCmd(),
	)
}

func (m Model) layoutMetrics() layoutMetrics {
	w := max(24, m.width)
	h := max(12, m.height)

	// Header rows: tab bar (1) + filter bar (1) + optional preset menu + optional repo selector + top divider (1)
	headerRows := 3
	if m.presetMenuOpen {
		headerRows += len(m.cfg.Presets)
	}
	if m.activeTab == TabActions && len(m.queryRepos) == 0 {
		headerRows++
		if m.repoMenuOpen {
			headerRows += len(m.candidateRepos())
		}
	}

	bodyTopY := headerRows
	bodyHeight := max(4, h-bodyTopY-2)
	splitPct := m.cfg.ListPct()

	lm := layoutMetrics{
		width:      w,
		height:     h,
		wide:       w >= wideSplitThreshold,
		bodyTopY:   bodyTopY,
		bodyHeight: bodyHeight,
	}
	if lm.wide {
		lm.masterW = max(24, (w-1)*splitPct/100)
		if w-1-lm.masterW < 20 {
			lm.masterW = w - 1 - 20
		}
		lm.detailW = w - 1 - lm.masterW
		lm.masterH = bodyHeight
		lm.masterListH = max(1, bodyHeight-1)
		lm.detailH = bodyHeight
		lm.detailRect = paneRect{x0: lm.masterW + 1, y0: bodyTopY, x1: w, y1: bodyTopY + bodyHeight}
	} else {
		lm.masterW = w
		lm.detailW = w
		lm.masterH = max(3, (bodyHeight-1)*splitPct/100)
		if bodyHeight-1-lm.masterH < 2 {
			lm.masterH = max(3, bodyHeight-3)
		}
		lm.masterListH = max(1, lm.masterH-1)
		lm.detailH = max(2, bodyHeight-lm.masterH-1)
		detailTopY := bodyTopY + lm.masterH + 1
		lm.detailRect = paneRect{x0: 0, y0: detailTopY, x1: w, y1: detailTopY + lm.detailH}
	}
	return lm
}

func (m Model) keyAt(t Tab, idx int) string {
	switch t {
	case TabPRs:
		if idx >= 0 && idx < len(m.prs) {
			return m.prs[idx].Key()
		}
	case TabIssues:
		if idx >= 0 && idx < len(m.issues) {
			return m.issues[idx].Key()
		}
	case TabActions:
		if idx >= 0 && idx < len(m.actions) {
			return m.actions[idx].Key()
		}
	}
	return ""
}

func (m Model) indexOfKey(t Tab, key string) int {
	if key == "" {
		return -1
	}
	switch t {
	case TabPRs:
		for i, p := range m.prs {
			if p.Key() == key {
				return i
			}
		}
	case TabIssues:
		for i, is := range m.issues {
			if is.Key() == key {
				return i
			}
		}
	case TabActions:
		for i, r := range m.actions {
			if r.Key() == key {
				return i
			}
		}
	}
	return -1
}

// currentSelectedKey returns the stable key of the currently focused item on tab t.
func (m Model) currentSelectedKey(t Tab) string {
	if k := m.keyAt(t, m.tabs[t].selected); k != "" {
		return k
	}
	return m.tabs[t].selectedKey
}

// restoreSelection keeps focus pinned to prevKey across list re-sorts, falling back
// to a clamped index only if that item disappeared from the list.
func (m *Model) restoreSelection(t Tab, prevKey string) {
	if idx := m.indexOfKey(t, prevKey); idx >= 0 {
		m.tabs[t].selected = idx
		m.tabs[t].selectedKey = prevKey
		return
	}
	m.clampSelection(t)
	m.tabs[t].selectedKey = m.keyAt(t, m.tabs[t].selected)
	if t == m.activeTab {
		m.detailScroll = 0
	}
}

func (m *Model) clampSelection(t Tab) {
	n := m.countForTab(t)
	if n == 0 {
		m.tabs[t].selected = 0
		m.tabs[t].scroll = 0
		return
	}
	if m.tabs[t].selected >= n {
		m.tabs[t].selected = n - 1
	}
}

func (m Model) activeCount() int {
	return m.countForTab(m.activeTab)
}

func (m Model) countForTab(t Tab) int {
	switch t {
	case TabPRs:
		return len(m.prs)
	case TabIssues:
		return len(m.issues)
	case TabActions:
		return len(m.actions)
	default:
		return 0
	}
}

func (m Model) actionsRepos() []string {
	if len(m.queryRepos) > 0 {
		return m.queryRepos
	}
	if m.selectedRepo != "" {
		return []string{m.selectedRepo}
	}
	return nil
}

func (m Model) candidateRepos() []string {
	seen := make(map[string]struct{})
	var out []string
	add := func(r string) {
		if r == "" {
			return
		}
		low := strings.ToLower(r)
		if _, ok := seen[low]; !ok {
			seen[low] = struct{}{}
			out = append(out, r)
		}
	}
	add(m.currentRepo)
	add(m.selectedRepo)
	for _, p := range m.prs {
		add(p.Repo)
	}
	for _, is := range m.issues {
		add(is.Repo)
	}
	return out
}

func (m *Model) ensureDefaultSelectedRepo() {
	if m.selectedRepo == "" {
		if cands := m.candidateRepos(); len(cands) > 0 {
			m.selectedRepo = cands[0]
		}
	}
}

func (m Model) queryIsOpenOnly() bool {
	low := strings.ToLower(m.query)
	return strings.Contains(low, "is:open") && !strings.Contains(low, "is:closed") && !strings.Contains(low, "is:merged")
}

func (m Model) needsSpinner() bool {
	return m.tabs[TabPRs].loading || m.tabs[TabIssues].loading || m.tabs[TabActions].loading ||
		m.mergingKey != "" || gh.HasActivePRChecks(m.prs) || gh.HasActiveWorkflowRuns(m.actions)
}

func (m *Model) batchWithSpinner(cmd tea.Cmd) tea.Cmd {
	if !m.spinnerOn && m.needsSpinner() {
		m.spinnerOn = true
		return tea.Batch(cmd, spinnerTickCmd())
	}
	return cmd
}

func (m Model) selectedURL() string {
	idx := m.tabs[m.activeTab].selected
	switch m.activeTab {
	case TabPRs:
		if idx >= 0 && idx < len(m.prs) {
			return m.prs[idx].HTMLURL
		}
	case TabIssues:
		if idx >= 0 && idx < len(m.issues) {
			return m.issues[idx].HTMLURL
		}
	case TabActions:
		if idx >= 0 && idx < len(m.actions) {
			return m.actions[idx].HTMLURL
		}
	}
	return ""
}

func (m Model) selectedActionKey() string {
	idx := m.tabs[TabActions].selected
	if idx >= 0 && idx < len(m.actions) {
		return m.actions[idx].Key()
	}
	return ""
}
