package ui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/cli/go-gh/v2/pkg/browser"
	"github.com/mattn/go-runewidth"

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

// --- Async messages ---

type prsLoadedMsg struct {
	query     string
	prs       []gh.PullRequest
	rateLimit gh.RateLimit
	err       error
}

type issuesLoadedMsg struct {
	query     string
	issues    []gh.Issue
	rateLimit gh.RateLimit
	err       error
}

type actionsLoadedMsg struct {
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

type pollTickMsg struct {
	tab Tab
	gen int
}

type spinnerTickMsg struct{}

type clockTickMsg struct{}

type browserErrMsg struct{ err error }

// Model is the root Bubble Tea v2 model for gh-watch.
type Model struct {
	client      *gh.Client
	cfg         config.Config
	currentRepo string

	width  int
	height int

	activeTab Tab
	query     string

	filterInput  textinput.Model
	filterActive bool

	presetMenuOpen bool
	repoMenuOpen   bool
	selectedRepo   string // manual override for Actions tab when query has no repo:

	prs     []gh.PullRequest
	issues  []gh.Issue
	actions []gh.WorkflowRun

	loadingPRs     bool
	loadingIssues  bool
	loadingActions bool

	lastSync  time.Time
	lastErr   string
	rateLimit gh.RateLimit

	selectedIdx map[Tab]int
	scrollOff   map[Tab]int
	expanded    map[string]bool // multiple rows can be expanded simultaneously

	pollGen      map[Tab]int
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
		client:      opts.Client,
		cfg:         opts.Config,
		currentRepo: opts.CurrentRepo,
		width:       44,
		height:      30,
		activeTab:   opts.InitialTab,
		query:       opts.InitialQuery,
		filterInput: ti,
		selectedIdx: map[Tab]int{TabPRs: 0, TabIssues: 0, TabActions: 0},
		scrollOff:   map[Tab]int{TabPRs: 0, TabIssues: 0, TabActions: 0},
		expanded:    make(map[string]bool),
		pollGen:     map[Tab]int{TabPRs: 1, TabIssues: 1, TabActions: 1},
		rateLimit:   opts.Client.RateLimit(),
	}
	if opts.CurrentRepo != "" {
		m.selectedRepo = opts.CurrentRepo
	}
	return m
}

// Init kicks off initial fetches for all three tabs and starts the spinner if needed.
func (m Model) Init() tea.Cmd {
	m.loadingPRs = true
	m.loadingIssues = true
	m.loadingActions = true
	return tea.Batch(
		m.fetchPRsCmd(),
		m.fetchIssuesCmd(),
		m.fetchActionsCmd(),
		spinnerTickCmd(),
		clockTickCmd(),
	)
}

// Update handles keyboard, mouse, resize, timer, and async fetch messages.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		if m.width < 24 {
			m.width = 24
		}
		if m.height < 10 {
			m.height = 10
		}
		m.filterInput.SetWidth(max(10, m.width-10))
		return m, nil

	case spinnerTickMsg:
		if m.needsSpinner() {
			m.spinnerFrame = (m.spinnerFrame + 1) % throbberSteps
			m.spinnerOn = true
			return m, spinnerTickCmd()
		}
		m.spinnerOn = false
		return m, nil

	case clockTickMsg:
		return m, clockTickCmd()

	case tea.MouseWheelMsg:
		if msg.Button == tea.MouseWheelUp {
			m.scrollBy(-3)
		} else if msg.Button == tea.MouseWheelDown {
			m.scrollBy(3)
		}
		return m, nil

	case uiActionMsg:
		return m.handleAction(msg)

	case tea.KeyPressMsg:
		return m.handleKey(msg)

	case prsLoadedMsg:
		m.loadingPRs = false
		m.rateLimit = msg.rateLimit
		if msg.err != nil {
			m.lastErr = msg.err.Error()
		} else if msg.query == m.query {
			m.prs = msg.prs
			m.lastSync = time.Now()
			m.lastErr = ""
			m.clampSelection(TabPRs)
			m.ensureDefaultSelectedRepo()
		}
		return m, m.batchWithSpinner(m.scheduleNextPoll(TabPRs))

	case issuesLoadedMsg:
		m.loadingIssues = false
		m.rateLimit = msg.rateLimit
		if msg.err != nil {
			m.lastErr = msg.err.Error()
		} else if msg.query == m.query {
			m.issues = msg.issues
			m.lastSync = time.Now()
			m.lastErr = ""
			m.clampSelection(TabIssues)
			m.ensureDefaultSelectedRepo()
		}
		return m, m.batchWithSpinner(m.scheduleNextPoll(TabIssues))

	case actionsLoadedMsg:
		m.loadingActions = false
		m.rateLimit = msg.rateLimit
		if msg.err != nil {
			m.lastErr = msg.err.Error()
		} else {
			// Preserve already-loaded jobs for runs that remain expanded if not refreshed.
			prevJobs := make(map[string][]gh.WorkflowJob)
			for _, r := range m.actions {
				if r.JobsLoaded {
					prevJobs[r.Key()] = r.Jobs
				}
			}
			for i := range msg.runs {
				if !msg.runs[i].JobsLoaded {
					if pj, ok := prevJobs[msg.runs[i].Key()]; ok {
						msg.runs[i].Jobs = pj
						msg.runs[i].JobsLoaded = true
					}
				}
			}
			m.actions = msg.runs
			m.lastSync = time.Now()
			m.lastErr = ""
			m.clampSelection(TabActions)
		}
		return m, m.batchWithSpinner(m.scheduleNextPoll(TabActions))

	case runJobsLoadedMsg:
		if msg.err == nil {
			for i := range m.actions {
				if m.actions[i].Key() == msg.runKey {
					m.actions[i].Jobs = msg.jobs
					m.actions[i].JobsLoaded = true
					break
				}
			}
		}
		return m, nil

	case pollTickMsg:
		if msg.gen != m.pollGen[msg.tab] {
			return m, nil
		}
		switch msg.tab {
		case TabPRs:
			m.loadingPRs = true
			return m, m.batchWithSpinner(m.fetchPRsCmd())
		case TabIssues:
			m.loadingIssues = true
			return m, m.batchWithSpinner(m.fetchIssuesCmd())
		case TabActions:
			m.loadingActions = true
			return m, m.batchWithSpinner(m.fetchActionsCmd())
		}

	case browserErrMsg:
		if msg.err != nil {
			m.lastErr = "open browser: " + msg.err.Error()
		}
		return m, nil
	}

	if m.filterActive {
		var cmd tea.Cmd
		m.filterInput, cmd = m.filterInput.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := msg.String()

	// Always allow immediate quit or suspend regardless of focus/modal state.
	switch k {
	case "ctrl+c":
		return m, tea.Quit
	case "ctrl+z":
		return m, tea.Suspend
	}

	if m.filterActive {
		switch k {
		case "enter":
			m.filterActive = false
			m.filterInput.Blur()
			newQ := strings.TrimSpace(m.filterInput.Value())
			if newQ != "" && newQ != m.query {
				return m.applyQuery(newQ)
			}
			return m, nil
		case "esc":
			m.filterActive = false
			m.filterInput.Blur()
			m.filterInput.SetValue(m.query)
			return m, nil
		default:
			var cmd tea.Cmd
			m.filterInput, cmd = m.filterInput.Update(msg)
			return m, cmd
		}
	}

	switch k {
	case "q":
		return m, tea.Quit
	case "esc":
		m.presetMenuOpen = false
		m.repoMenuOpen = false
		return m, nil
	case "1":
		return m.switchTab(TabPRs)
	case "2":
		return m.switchTab(TabIssues)
	case "3":
		return m.switchTab(TabActions)
	case "tab":
		return m.switchTab((m.activeTab + 1) % 3)
	case "shift+tab":
		return m.switchTab((m.activeTab + 2) % 3)
	case "j", "down":
		m.moveSelection(1)
		return m, nil
	case "k", "up":
		m.moveSelection(-1)
		return m, nil
	case "enter", "space", " ":
		return m.toggleSelectedExpand()
	case "o":
		if u := m.selectedURL(); u != "" {
			return m, openBrowserCmd(u)
		}
		return m, nil
	case "/":
		m.presetMenuOpen = false
		m.repoMenuOpen = false
		m.filterActive = true
		m.filterInput.SetValue(m.query)
		m.filterInput.CursorEnd()
		return m, m.filterInput.Focus()
	case "r":
		return m.refreshActive()
	case "p":
		m.repoMenuOpen = false
		m.presetMenuOpen = !m.presetMenuOpen
		return m, nil
	}
	return m, nil
}

func (m Model) handleAction(act uiActionMsg) (tea.Model, tea.Cmd) {
	switch act.kind {
	case actionSwitchTab:
		return m.switchTab(act.tab)
	case actionFocusFilter:
		m.presetMenuOpen = false
		m.repoMenuOpen = false
		m.filterActive = true
		m.filterInput.SetValue(m.query)
		m.filterInput.CursorEnd()
		return m, m.filterInput.Focus()
	case actionTogglePresetMenu:
		m.filterActive = false
		m.filterInput.Blur()
		m.repoMenuOpen = false
		m.presetMenuOpen = !m.presetMenuOpen
		return m, nil
	case actionSelectPreset:
		m.presetMenuOpen = false
		expanded := config.ExpandPreset(act.value, m.currentRepo)
		if expanded != "" {
			return m.applyQuery(expanded)
		}
		return m, nil
	case actionToggleRepoMenu:
		m.filterActive = false
		m.filterInput.Blur()
		m.presetMenuOpen = false
		m.repoMenuOpen = !m.repoMenuOpen
		return m, nil
	case actionSelectRepo:
		m.repoMenuOpen = false
		m.selectedRepo = act.value
		m.pollGen[TabActions]++
		m.loadingActions = true
		return m, m.batchWithSpinner(m.fetchActionsCmd())
	case actionToggleExpand:
		m.presetMenuOpen = false
		m.repoMenuOpen = false
		m.selectedIdx[m.activeTab] = act.index
		return m.toggleExpandByKey(act.key)
	case actionOpenURL:
		if act.value != "" {
			return m, openBrowserCmd(act.value)
		}
		return m, nil
	case actionRefresh:
		return m.refreshActive()
	}
	return m, nil
}

func (m Model) switchTab(t Tab) (Model, tea.Cmd) {
	m.presetMenuOpen = false
	m.repoMenuOpen = false
	if m.activeTab == t {
		return m, nil
	}
	m.activeTab = t
	// Immediately refresh newly focused tab so it feels crisp.
	return m.refreshTab(t)
}

func (m Model) applyQuery(q string) (Model, tea.Cmd) {
	m.query = q
	m.filterInput.SetValue(q)
	m.pollGen[TabPRs]++
	m.pollGen[TabIssues]++
	m.pollGen[TabActions]++
	m.loadingPRs = true
	m.loadingIssues = true
	m.loadingActions = true
	m.scrollOff[TabPRs] = 0
	m.scrollOff[TabIssues] = 0
	m.scrollOff[TabActions] = 0
	return m, m.batchWithSpinner(tea.Batch(
		m.fetchPRsCmd(),
		m.fetchIssuesCmd(),
		m.fetchActionsCmd(),
	))
}

func (m Model) refreshActive() (Model, tea.Cmd) {
	return m.refreshTab(m.activeTab)
}

func (m Model) refreshTab(t Tab) (Model, tea.Cmd) {
	m.pollGen[t]++
	switch t {
	case TabPRs:
		m.loadingPRs = true
		return m, m.batchWithSpinner(m.fetchPRsCmd())
	case TabIssues:
		m.loadingIssues = true
		return m, m.batchWithSpinner(m.fetchIssuesCmd())
	case TabActions:
		m.loadingActions = true
		return m, m.batchWithSpinner(m.fetchActionsCmd())
	}
	return m, nil
}

func (m Model) toggleSelectedExpand() (Model, tea.Cmd) {
	idx := m.selectedIdx[m.activeTab]
	switch m.activeTab {
	case TabPRs:
		if idx >= 0 && idx < len(m.prs) {
			return m.toggleExpandByKey(m.prs[idx].Key())
		}
	case TabIssues:
		if idx >= 0 && idx < len(m.issues) {
			return m.toggleExpandByKey(m.issues[idx].Key())
		}
	case TabActions:
		if idx >= 0 && idx < len(m.actions) {
			return m.toggleExpandByKey(m.actions[idx].Key())
		}
	}
	return m, nil
}

func (m Model) toggleExpandByKey(key string) (Model, tea.Cmd) {
	if key == "" {
		return m, nil
	}
	nowExpanded := !m.expanded[key]
	if nowExpanded {
		m.expanded[key] = true
	} else {
		delete(m.expanded, key)
	}

	// If expanding an Actions run whose jobs haven't been loaded yet, fetch jobs now.
	if nowExpanded && m.activeTab == TabActions {
		for _, r := range m.actions {
			if r.Key() == key && !r.JobsLoaded {
				return m, m.fetchRunJobsCmd(r)
			}
		}
	}
	return m, nil
}

func (m Model) selectedURL() string {
	idx := m.selectedIdx[m.activeTab]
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

func (m *Model) moveSelection(delta int) {
	n := m.activeCount()
	if n == 0 {
		return
	}
	idx := m.selectedIdx[m.activeTab] + delta
	if idx < 0 {
		idx = 0
	}
	if idx >= n {
		idx = n - 1
	}
	m.selectedIdx[m.activeTab] = idx
}

func (m *Model) scrollBy(delta int) {
	off := m.scrollOff[m.activeTab] + delta
	if off < 0 {
		off = 0
	}
	m.scrollOff[m.activeTab] = off
}

func (m *Model) clampSelection(t Tab) {
	n := m.countForTab(t)
	if n == 0 {
		m.selectedIdx[t] = 0
		m.scrollOff[t] = 0
		return
	}
	if m.selectedIdx[t] >= n {
		m.selectedIdx[t] = n - 1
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

// actionsRepos returns the repo(s) to poll for the Actions tab:
// 1. Explicit repo: qualifiers from the active faceted search query, OR
// 2. The user's selectedRepo from the Actions repo selector.
func (m Model) actionsRepos() []string {
	if fromQuery := gh.ExtractRepos(m.query); len(fromQuery) > 0 {
		return fromQuery
	}
	if m.selectedRepo != "" {
		return []string{m.selectedRepo}
	}
	return nil
}

// candidateRepos collects unique repos from cwd, PRs, and Issues for the Actions repo picker.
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

func (m Model) needsSpinner() bool {
	return m.loadingPRs || m.loadingIssues || m.loadingActions ||
		gh.HasActivePRChecks(m.prs) || gh.HasActiveWorkflowRuns(m.actions)
}

func (m *Model) batchWithSpinner(cmd tea.Cmd) tea.Cmd {
	if !m.spinnerOn && m.needsSpinner() {
		m.spinnerOn = true
		return tea.Batch(cmd, spinnerTickCmd())
	}
	return cmd
}

// --- Commands ---

func (m Model) fetchPRsCmd() tea.Cmd {
	client := m.client
	q := m.query
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		prs, rl, err := client.FetchPRs(ctx, q)
		return prsLoadedMsg{query: q, prs: prs, rateLimit: rl, err: err}
	}
}

func (m Model) fetchIssuesCmd() tea.Cmd {
	client := m.client
	q := m.query
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		issues, rl, err := client.FetchIssues(ctx, q)
		return issuesLoadedMsg{query: q, issues: issues, rateLimit: rl, err: err}
	}
}

func (m Model) fetchActionsCmd() tea.Cmd {
	client := m.client
	repos := m.actionsRepos()
	expandedCopy := make(map[string]bool, len(m.expanded))
	for k, v := range m.expanded {
		expandedCopy[k] = v
	}
	return func() tea.Msg {
		if len(repos) == 0 {
			return actionsLoadedMsg{repos: nil, runs: nil, rateLimit: client.RateLimit()}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		runs, rl, err := client.FetchActions(ctx, repos, expandedCopy)
		return actionsLoadedMsg{repos: repos, runs: runs, rateLimit: rl, err: err}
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

func (m Model) scheduleNextPoll(t Tab) tea.Cmd {
	gen := m.pollGen[t]
	hasActive := false
	switch t {
	case TabPRs:
		hasActive = gh.HasActivePRChecks(m.prs)
	case TabActions:
		hasActive = gh.HasActiveWorkflowRuns(m.actions)
	}
	isBg := t != m.activeTab
	d := gh.ComputeInterval(m.cfg.Interval(), m.cfg.FastInterval(), hasActive, m.rateLimit, isBg)
	return tea.Tick(d, func(time.Time) tea.Msg {
		return pollTickMsg{tab: t, gen: gen}
	})
}

func spinnerTickCmd() tea.Cmd {
	// 32 steps * 78ms = 2.496s (~2.5s full sinusoidal cycle).
	return tea.Tick(78*time.Millisecond, func(time.Time) tea.Msg {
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

// --- View Rendering + Hit-Testing ---

type renderedLine struct {
	text    string
	regions []hitRegion // y will be filled in once placed on screen
}

// View renders the full TUI and attaches a view-local mouse handler with exact hitboxes.
func (m Model) View() tea.View {
	w := m.width
	h := m.height
	if w < 24 {
		w = 24
	}
	if h < 10 {
		h = 10
	}

	var outLines []string
	var regions []hitRegion

	pushLine := func(line string, lineRegions ...hitRegion) {
		y := len(outLines)
		for _, r := range lineRegions {
			r.y = y
			regions = append(regions, r)
		}
		outLines = append(outLines, line)
	}

	// Row 0: Tab bar + live pulse
	tabLine, tabRegs := m.renderHeader(w)
	pushLine(tabLine, tabRegs...)

	// Row 1: Faceted filter bar (clickable) + preset toggle [▾]
	filterLine, filterRegs := m.renderFilterBar(w)
	pushLine(filterLine, filterRegs...)

	// Optional inline preset picker dropdown
	if m.presetMenuOpen {
		for i, p := range m.cfg.Presets {
			expanded := config.ExpandPreset(p.Query, m.currentRepo)
			label := fmt.Sprintf(" %s  %s", p.Name, styleMuted.Render(truncate(expanded, max(8, w-len(p.Name)-5))))
			styled := styleMenuRow.Width(w).Render(truncate(label, w))
			if expanded == m.query {
				styled = styleMenuActive.Width(w).Render(truncate(" "+p.Name+" • "+expanded, w))
			}
			pushLine(styled, hitRegion{
				x0: 0, x1: w,
				action: uiActionMsg{kind: actionSelectPreset, index: i, value: p.Query},
			})
		}
	}

	// Optional Actions repo selector when query has no repo: qualifier
	if m.activeTab == TabActions && len(gh.ExtractRepos(m.query)) == 0 {
		repoLine, repoRegs := m.renderRepoSelector(w)
		pushLine(repoLine, repoRegs...)
		if m.repoMenuOpen {
			for i, r := range m.candidateRepos() {
				st := styleMenuRow.Width(w)
				if r == m.selectedRepo {
					st = styleMenuActive.Width(w)
				}
				pushLine(st.Render(truncate("  "+r, w)), hitRegion{
					x0: 0, x1: w,
					action: uiActionMsg{kind: actionSelectRepo, index: i, value: r},
				})
			}
		}
	}

	// Divider + pinned column headers
	pushLine(styleDivider.Render(strings.Repeat("─", w)))
	pushLine(m.renderColumnHeader(w))

	// Compute remaining height for the scrollable body (reserve 2 lines for bottom divider + footer)
	headerRows := len(outLines)
	bodyHeight := h - headerRows - 2
	if bodyHeight < 1 {
		bodyHeight = 1
	}

	bodyLines := m.renderBody(w)

	// Clamp scroll offset to available body lines
	maxScroll := len(bodyLines) - bodyHeight
	if maxScroll < 0 {
		maxScroll = 0
	}
	scroll := m.scrollOff[m.activeTab]
	if scroll > maxScroll {
		scroll = maxScroll
	}
	if scroll < 0 {
		scroll = 0
	}

	end := scroll + bodyHeight
	if end > len(bodyLines) {
		end = len(bodyLines)
	}
	for i := scroll; i < end; i++ {
		pushLine(bodyLines[i].text, bodyLines[i].regions...)
	}
	for len(outLines) < h-2 {
		pushLine("")
	}

	// Bottom divider + footer
	pushLine(styleDivider.Render(strings.Repeat("─", w)))
	footerLine, footerRegs := m.renderFooter(w)
	pushLine(footerLine, footerRegs...)

	content := strings.Join(outLines, "\n")
	v := tea.NewView(content)
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.OnMouse = makeMouseHandler(regions)
	v.WindowTitle = "gh-watch"
	return v
}

func (m Model) renderHeader(w int) (string, []hitRegion) {
	type tabDef struct {
		tab   Tab
		label string
	}
	tabs := []tabDef{
		{TabPRs, fmt.Sprintf("PRs %d", len(m.prs))},
		{TabIssues, fmt.Sprintf("Iss %d", len(m.issues))},
		{TabActions, fmt.Sprintf("Act %d", len(m.actions))},
	}
	if w >= 48 {
		tabs[1].label = fmt.Sprintf("Issues %d", len(m.issues))
		tabs[2].label = fmt.Sprintf("Actions %d", len(m.actions))
	}

	var b strings.Builder
	var regs []hitRegion
	x := 0
	for i, td := range tabs {
		var rendered string
		if td.tab == m.activeTab {
			rendered = styleTabActive.Render(td.label)
		} else {
			rendered = styleTabInactive.Render(td.label)
		}
		rw := lipgloss.Width(rendered)
		regs = append(regs, hitRegion{
			x0: x, x1: x + rw,
			action: uiActionMsg{kind: actionSwitchTab, tab: td.tab},
		})
		b.WriteString(rendered)
		x += rw
		if i < len(tabs)-1 {
			b.WriteByte(' ')
			x++
		}
	}

	return b.String(), regs
}

func (m Model) renderFilterBar(w int) (string, []hitRegion) {
	presetBtn := styleChip.Render("▾")
	presetW := lipgloss.Width(presetBtn)
	inputAvail := w - presetW - 3 // "🔍 " + space before presetBtn
	if inputAvail < 6 {
		inputAvail = 6
	}

	var left string
	if m.filterActive {
		left = styleFilterFocus.Render("/") + " " + m.filterInput.View()
	} else {
		qText := truncate(m.query, inputAvail)
		left = styleAccent.Render("⌕") + " " + styleFilterBar.Render(qText)
	}

	leftW := lipgloss.Width(left)
	pad := w - leftW - presetW
	if pad < 1 {
		pad = 1
	}

	regs := []hitRegion{
		{x0: 0, x1: w - presetW, action: uiActionMsg{kind: actionFocusFilter}},
		{x0: w - presetW, x1: w, action: uiActionMsg{kind: actionTogglePresetMenu}},
	}
	return left + strings.Repeat(" ", pad) + presetBtn, regs
}

func (m Model) renderRepoSelector(w int) (string, []hitRegion) {
	label := "Repo: "
	repoName := m.selectedRepo
	if repoName == "" {
		repoName = "select repo"
	}
	chip := styleChip.Render(truncate(repoName, max(8, w-len(label)-4)) + " ▾")
	line := styleMuted.Render(label) + chip
	reg := hitRegion{
		x0: 0, x1: w,
		action: uiActionMsg{kind: actionToggleRepoMenu},
	}
	return line, []hitRegion{reg}
}

func (m Model) renderColumnHeader(w int) string {
	const (
		revColW   = 3
		ciColW    = 3
		stateColW = 3
		ageColW   = 5
		durColW   = 6
	)
	switch m.activeTab {
	case TabPRs:
		showAge := w >= 52
		rightW := 0
		if showAge {
			rightW = ageColW
		}
		leftW := 1 + revColW + ciColW + 1
		titleW := max(6, w-leftW-rightW)
		line := " " +
			padCenterStyled(styleColHeader.Render(iconHeaderReview), revColW) +
			padCenterStyled(styleColHeader.Render(iconHeaderChecks), ciColW) +
			" " +
			styleColHeader.Render(padRight("Title", titleW))
		if showAge {
			line += padLeftStyled(styleColHeader.Render(iconHeaderUpdated)+" ", ageColW)
		}
		return line
	case TabIssues:
		leftW := 1 + stateColW + 1
		titleW := max(6, w-leftW-ageColW)
		return " " +
			padCenterStyled(styleColHeader.Render(iconHeaderIssue), stateColW) +
			" " +
			styleColHeader.Render(padRight("Title", titleW)) +
			padLeftStyled(styleColHeader.Render(iconHeaderUpdated)+" ", ageColW)
	case TabActions:
		leftW := 1 + ciColW + 1
		titleW := max(6, w-leftW-durColW)
		return " " +
			padCenterStyled(styleColHeader.Render(iconHeaderChecks), ciColW) +
			" " +
			styleColHeader.Render(padRight("Workflow", titleW)) +
			padLeftStyled(styleColHeader.Render(iconHeaderUpdated)+" ", durColW)
	default:
		return ""
	}
}

func (m Model) renderBody(w int) []renderedLine {
	switch m.activeTab {
	case TabPRs:
		return m.renderPRList(w)
	case TabIssues:
		return m.renderIssueList(w)
	case TabActions:
		return m.renderActionsList(w)
	default:
		return nil
	}
}

func (m Model) renderPRList(w int) []renderedLine {
	if len(m.prs) == 0 {
		msg := "No pull requests match filter."
		if m.loadingPRs {
			return []renderedLine{{text: " " + throbberGlyph(m.spinnerFrame) + styleMuted.Render(truncate(" Loading pull requests…", w-3))}}
		}
		return []renderedLine{{text: styleMuted.Render(" " + truncate(msg, w-1))}}
	}

	const (
		revColW = 3
		ciColW  = 3
		ageColW = 5
	)
	showAge := w >= 52
	rightW := 0
	if showAge {
		rightW = ageColW
	}
	leftW := 1 + revColW + ciColW + 1
	titleColW := max(6, w-leftW-rightW)

	crossRepo := len(gh.ExtractRepos(m.query)) != 1
	var lines []renderedLine
	for i, pr := range m.prs {
		key := pr.Key()
		isSel := i == m.selectedIdx[TabPRs]
		isExp := m.expanded[key]

		revGlyph := m.prReviewGlyph(pr)
		ciGlyph := m.prCIGlyph(pr)

		prefix := fmt.Sprintf("#%d ", pr.Number)
		if crossRepo && w >= 60 && pr.Repo != "" {
			prefix = shortRepo(pr.Repo) + "#" + fmt.Sprintf("%d ", pr.Number)
		}

		titleMax := max(4, titleColW-runewidth.StringWidth(prefix))
		title := padRight(pr.Title, titleMax)
		titleStyle := styleText
		if pr.Draft {
			titleStyle = styleMuted
		}

		rowText := " " +
			padCenterStyled(revGlyph, revColW) +
			padCenterStyled(ciGlyph, ciColW) +
			" " +
			styleMuted.Render(prefix) +
			titleStyle.Render(title)
		if showAge {
			rowText += padLeftStyled(styleMuted.Render(formatAge(pr.UpdatedAt))+" ", ageColW)
		}
		if isSel {
			rowText = styleRowSelected.Width(w).Render(rowText)
		}

		lines = append(lines, renderedLine{
			text: rowText,
			regions: []hitRegion{{
				x0: 0, x1: w,
				action: uiActionMsg{kind: actionToggleExpand, index: i, key: key},
			}},
		})

		if isExp {
			lines = append(lines, m.renderPRDetails(pr, w)...)
		}
	}
	return lines
}

func (m Model) renderPRDetails(pr gh.PullRequest, w int) []renderedLine {
	var lines []renderedLine
	indent := "   "
	avail := w - len(indent)
	if avail < 10 {
		avail = 10
	}

	// Line 1: Repo / branch / author / diff stats
	meta := fmt.Sprintf("%s • @%s • +%d -%d • %s",
		shortRepo(pr.Repo), pr.Author, pr.Additions, pr.Deletions, formatAge(pr.UpdatedAt))
	if pr.MergeableState == "dirty" {
		meta = "CONFLICT • " + meta
	}
	lines = append(lines, renderedLine{
		text: indent + styleMuted.Render(truncate(meta, avail)),
	})

	// Line 2: Reviews summary
	if len(pr.Reviews) > 0 {
		var parts []string
		for _, rv := range pr.Reviews {
			switch rv.State {
			case "APPROVED":
				parts = append(parts, styleGreen.Render("✓")+"@"+rv.Author)
			case "CHANGES_REQUESTED":
				parts = append(parts, styleRed.Render("!")+"@"+rv.Author)
			default:
				parts = append(parts, styleMuted.Render("○")+"@"+rv.Author)
			}
		}
		revLine := styleMuted.Render("Rev: ") + strings.Join(parts, " ")
		lines = append(lines, renderedLine{text: indent + truncateStyled(revLine, avail)})
	}

	// Checks / Actions under this PR (each check with a URL is clickable!)
	passed, total, pending, failed := pr.CheckCounts()
	if total > 0 {
		hdr := fmt.Sprintf("Checks: %d/%d", passed, total)
		if failed > 0 {
			hdr += fmt.Sprintf(" (%d fail)", failed)
		} else if pending > 0 {
			hdr += fmt.Sprintf(" (%d run)", pending)
		}
		lines = append(lines, renderedLine{
			text: indent + styleBold.Render(truncate(hdr, avail)),
		})
		for _, ck := range pr.Checks {
			g := m.ciGlyph(ck.AggregateStatus())
			name := truncate(ck.Name, max(6, avail-3))
			line := indent + " " + g + " " + styleText.Render(name)
			var regs []hitRegion
			if ck.HTMLURL != "" {
				regs = append(regs, hitRegion{
					x0: len(indent), x1: w,
					action: uiActionMsg{kind: actionOpenURL, value: ck.HTMLURL},
				})
			}
			lines = append(lines, renderedLine{text: line, regions: regs})
		}
	} else if pr.Enriched {
		lines = append(lines, renderedLine{
			text: indent + styleMuted.Render("Checks: none"),
		})
	} else {
		lines = append(lines, renderedLine{
			text: indent + styleMuted.Render("Loading checks…"),
		})
	}

	// Action button row: [Open ↗]
	btn := styleOpenBtn.Render("Open ↗")
	btnW := lipgloss.Width(btn)
	lines = append(lines, renderedLine{
		text: indent + btn,
		regions: []hitRegion{{
			x0: len(indent), x1: len(indent) + btnW,
			action: uiActionMsg{kind: actionOpenURL, value: pr.HTMLURL},
		}},
	})

	return lines
}

func (m Model) renderIssueList(w int) []renderedLine {
	if len(m.issues) == 0 {
		msg := "No issues match filter."
		if m.loadingIssues {
			return []renderedLine{{text: " " + throbberGlyph(m.spinnerFrame) + styleMuted.Render(truncate(" Loading issues…", w-3))}}
		}
		return []renderedLine{{text: styleMuted.Render(" " + truncate(msg, w-1))}}
	}

	const (
		stateColW = 3
		ageColW   = 5
	)
	leftW := 1 + stateColW + 1
	titleColW := max(6, w-leftW-ageColW)

	crossRepo := len(gh.ExtractRepos(m.query)) != 1
	var lines []renderedLine
	for i, is := range m.issues {
		key := is.Key()
		isSel := i == m.selectedIdx[TabIssues]
		isExp := m.expanded[key]

		glyph := styleGreen.Render("●")
		if is.State == "closed" {
			glyph = styleMuted.Render("✓")
		}
		prefix := fmt.Sprintf("#%d ", is.Number)
		if crossRepo && w >= 60 && is.Repo != "" {
			prefix = shortRepo(is.Repo) + "#" + fmt.Sprintf("%d ", is.Number)
		}
		titleMax := max(4, titleColW-runewidth.StringWidth(prefix))
		title := padRight(is.Title, titleMax)

		rowText := " " +
			padCenterStyled(glyph, stateColW) +
			" " +
			styleMuted.Render(prefix) +
			styleText.Render(title) +
			padLeftStyled(styleMuted.Render(formatAge(is.UpdatedAt))+" ", ageColW)
		if isSel {
			rowText = styleRowSelected.Width(w).Render(rowText)
		}

		lines = append(lines, renderedLine{
			text: rowText,
			regions: []hitRegion{{
				x0: 0, x1: w,
				action: uiActionMsg{kind: actionToggleExpand, index: i, key: key},
			}},
		})

		if isExp {
			lines = append(lines, m.renderIssueDetails(is, w)...)
		}
	}
	return lines
}

func (m Model) renderIssueDetails(is gh.Issue, w int) []renderedLine {
	var lines []renderedLine
	indent := "   "
	avail := max(10, w-len(indent))

	meta := fmt.Sprintf("%s • @%s • %d comments • %s",
		shortRepo(is.Repo), is.Author, is.Comments, formatAge(is.UpdatedAt))
	lines = append(lines, renderedLine{
		text: indent + styleMuted.Render(truncate(meta, avail)),
	})

	if len(is.Labels) > 0 {
		lines = append(lines, renderedLine{
			text: indent + styleAccent.Render(truncate("Labels: "+strings.Join(is.Labels, ", "), avail)),
		})
	}
	if len(is.Assignees) > 0 {
		lines = append(lines, renderedLine{
			text: indent + styleMuted.Render(truncate("Assignees: @"+strings.Join(is.Assignees, ", @"), avail)),
		})
	}

	btn := styleOpenBtn.Render("Open ↗")
	btnW := lipgloss.Width(btn)
	lines = append(lines, renderedLine{
		text: indent + btn,
		regions: []hitRegion{{
			x0: len(indent), x1: len(indent) + btnW,
			action: uiActionMsg{kind: actionOpenURL, value: is.HTMLURL},
		}},
	})

	return lines
}

func (m Model) renderActionsList(w int) []renderedLine {
	if len(m.actionsRepos()) == 0 {
		return []renderedLine{{
			text: styleMuted.Render(" " + truncate("Select a repo above or add repo:owner/name", w-1)),
		}}
	}
	if len(m.actions) == 0 {
		msg := "No workflow runs found."
		if m.loadingActions {
			return []renderedLine{{text: " " + throbberGlyph(m.spinnerFrame) + styleMuted.Render(truncate(" Loading workflow runs…", w-3))}}
		}
		return []renderedLine{{text: styleMuted.Render(" " + truncate(msg, w-1))}}
	}

	const (
		ciColW  = 3
		durColW = 6
	)
	leftW := 1 + ciColW + 1
	titleColW := max(6, w-leftW-durColW)

	var lines []renderedLine
	for i, run := range m.actions {
		key := run.Key()
		isSel := i == m.selectedIdx[TabActions]
		isExp := m.expanded[key]

		glyph := m.ciGlyph(run.AggregateStatus())
		age := formatAge(run.UpdatedAt)
		if run.AggregateStatus() == gh.CIPending {
			age = formatDuration(run.CreatedAt, time.Time{})
		}

		label := run.Name
		if run.HeadBranch != "" {
			label = fmt.Sprintf("%s (%s)", run.Name, run.HeadBranch)
		}
		title := padRight(label, titleColW)

		rowText := " " +
			padCenterStyled(glyph, ciColW) +
			" " +
			styleText.Render(title) +
			padLeftStyled(styleMuted.Render(age)+" ", durColW)
		if isSel {
			rowText = styleRowSelected.Width(w).Render(rowText)
		}

		lines = append(lines, renderedLine{
			text: rowText,
			regions: []hitRegion{{
				x0: 0, x1: w,
				action: uiActionMsg{kind: actionToggleExpand, index: i, key: key},
			}},
		})

		if isExp {
			lines = append(lines, m.renderActionDetails(run, w)...)
		}
	}
	return lines
}

func (m Model) renderActionDetails(run gh.WorkflowRun, w int) []renderedLine {
	var lines []renderedLine
	indent := "   "
	avail := max(10, w-len(indent))

	if run.DisplayTitle != "" {
		lines = append(lines, renderedLine{
			text: indent + styleMuted.Render(truncate(run.DisplayTitle, avail)),
		})
	}
	meta := fmt.Sprintf("#%d • %s • %s", run.RunNumber, run.Event, run.Status)
	if run.Conclusion != "" {
		meta = fmt.Sprintf("#%d • %s • %s", run.RunNumber, run.Event, run.Conclusion)
	}
	lines = append(lines, renderedLine{
		text: indent + styleMuted.Render(truncate(meta, avail)),
	})

	if !run.JobsLoaded {
		lines = append(lines, renderedLine{
			text: indent + throbberGlyph(m.spinnerFrame) + styleMuted.Render(" Loading jobs…"),
		})
	} else if len(run.Jobs) > 0 {
		for _, job := range run.Jobs {
			g := m.ciGlyph(job.AggregateStatus())
			dur := formatDuration(job.StartedAt, job.CompletedAt)
			nameMax := max(6, avail-4-runewidth.StringWidth(dur))
			line := indent + " " + g + " " + styleText.Render(padRight(job.Name, nameMax)) + " " + styleMuted.Render(dur)
			var regs []hitRegion
			if job.HTMLURL != "" {
				regs = append(regs, hitRegion{
					x0: len(indent), x1: w,
					action: uiActionMsg{kind: actionOpenURL, value: job.HTMLURL},
				})
			}
			lines = append(lines, renderedLine{text: line, regions: regs})
		}
	}

	btn := styleOpenBtn.Render("Open ↗")
	btnW := lipgloss.Width(btn)
	lines = append(lines, renderedLine{
		text: indent + btn,
		regions: []hitRegion{{
			x0: len(indent), x1: len(indent) + btnW,
			action: uiActionMsg{kind: actionOpenURL, value: run.HTMLURL},
		}},
	})

	return lines
}

func (m Model) renderFooter(w int) (string, []hitRegion) {
	if m.lastErr != "" {
		errText := styleRed.Render(" ✗ " + truncate(m.lastErr, max(8, w-4)))
		return errText, []hitRegion{{x0: 0, x1: w, action: uiActionMsg{kind: actionRefresh}}}
	}

	syncStr := "↻ syncing"
	if !m.lastSync.IsZero() {
		syncStr = "↻ " + formatAge(m.lastSync) + " ago"
	}

	quota := fmt.Sprintf("API %d", m.rateLimit.CoreRemaining)
	quotaStyle := styleMuted
	if m.rateLimit.CoreLimit > 0 && m.rateLimit.CoreRemaining < 200 {
		quotaStyle = styleYellow
	}

	left := styleMuted.Render(" " + syncStr)
	right := quotaStyle.Render(quota + " ")
	lw := lipgloss.Width(left)
	rw := lipgloss.Width(right)

	var line string
	if lw+rw+1 <= w {
		line = left + strings.Repeat(" ", w-lw-rw) + right
	} else {
		line = truncate(syncStr, w)
	}

	return line, []hitRegion{{
		x0: 0, x1: lw + 1,
		action: uiActionMsg{kind: actionRefresh},
	}}
}

func (m Model) prCIGlyph(pr gh.PullRequest) string {
	if pr.Draft {
		return styleMuted.Render("○")
	}
	return m.ciGlyph(pr.CIState())
}

func (m Model) ciGlyph(st gh.CIStatus) string {
	switch st {
	case gh.CIPending:
		return throbberGlyph(m.spinnerFrame)
	case gh.CISuccess:
		return styleGreen.Render("✓")
	case gh.CIFailure:
		return styleRed.Render("✗")
	default:
		return styleMuted.Render("○")
	}
}

func (m Model) prReviewGlyph(pr gh.PullRequest) string {
	if pr.MergeableState == "dirty" {
		return styleRed.Render("!")
	}
	switch pr.ReviewState() {
	case gh.ReviewApproved:
		return styleGreen.Render("✓")
	case gh.ReviewChangesRequested:
		return styleRed.Render("!")
	case gh.ReviewPending:
		return styleYellow.Render("○")
	default:
		return styleMuted.Render("·")
	}
}

func shortRepo(repo string) string {
	if idx := strings.Index(repo, "/"); idx >= 0 && idx+1 < len(repo) {
		return repo[idx+1:]
	}
	return repo
}

// truncateStyled avoids overflowing a line when styled segments are joined.
func truncateStyled(s string, maxW int) string {
	if lipgloss.Width(s) <= maxW {
		return s
	}
	// Fall back to plain truncation if styled string exceeds available width.
	return styleMuted.Render(truncate(stripBasicANSI(s), maxW))
}

func stripBasicANSI(s string) string {
	var b strings.Builder
	inEsc := false
	for i := 0; i < len(s); i++ {
		if s[i] == '\x1b' {
			inEsc = true
			continue
		}
		if inEsc {
			if (s[i] >= 'a' && s[i] <= 'z') || (s[i] >= 'A' && s[i] <= 'Z') {
				inEsc = false
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
