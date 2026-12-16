package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/jrmurray000/gh-watch/internal/config"
	gh "github.com/jrmurray000/gh-watch/internal/github"
)

const (
	mergeDoubleClickGuard = 400 * time.Millisecond
	mergeAutoDisarmDelay  = 6 * time.Second
)

// Update handles keyboard, mouse, resize, timer, and async fetch messages.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = max(24, msg.Width)
		m.height = max(12, msg.Height)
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

	case uiActionMsg:
		return m.handleAction(msg)

	case tea.KeyPressMsg:
		return m.handleKey(msg)

	case prsLoadedMsg:
		// Ignore stale fetches from an older poll generation so timer loops never multiply.
		if msg.gen != m.tabs[TabPRs].gen {
			return m, nil
		}
		m.tabs[TabPRs].loading = false
		m.rateLimit = msg.rateLimit
		if msg.err != nil {
			m.recordTabError(TabPRs, msg.err)
		} else if msg.query == m.query {
			prevKey := m.currentSelectedKey(TabPRs)
			if m.queryIsOpenOnly() && len(m.mergedKeys) > 0 {
				filtered := make([]gh.PullRequest, 0, len(msg.prs))
				for _, p := range msg.prs {
					if !m.mergedKeys[p.Key()] {
						filtered = append(filtered, p)
					}
				}
				m.prs = filtered
			} else {
				m.prs = msg.prs
			}
			m.clearTabError(TabPRs)
			m.restoreSelection(TabPRs, prevKey)
			m.ensureDefaultSelectedRepo()
		}
		var cmds []tea.Cmd
		if next := m.scheduleNextPoll(TabPRs); next != nil {
			cmds = append(cmds, next)
		}
		if idx := m.tabs[TabPRs].selected; idx >= 0 && idx < len(m.prs) {
			if rc := m.ensureRepoMergeSettingsCmd(m.prs[idx].Repo); rc != nil {
				cmds = append(cmds, rc)
			}
		}
		return m, m.batchWithSpinner(tea.Batch(cmds...))

	case issuesLoadedMsg:
		if msg.gen != m.tabs[TabIssues].gen {
			return m, nil
		}
		m.tabs[TabIssues].loading = false
		m.rateLimit = msg.rateLimit
		if msg.err != nil {
			m.recordTabError(TabIssues, msg.err)
		} else if msg.query == m.query {
			prevKey := m.currentSelectedKey(TabIssues)
			m.issues = msg.issues
			m.clearTabError(TabIssues)
			m.restoreSelection(TabIssues, prevKey)
			m.ensureDefaultSelectedRepo()
		}
		return m, m.batchWithSpinner(m.scheduleNextPoll(TabIssues))

	case actionsLoadedMsg:
		if msg.gen != m.tabs[TabActions].gen {
			return m, nil
		}
		m.tabs[TabActions].loading = false
		m.rateLimit = msg.rateLimit
		if msg.err != nil {
			m.recordTabError(TabActions, msg.err)
		} else {
			prevKey := m.currentSelectedKey(TabActions)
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
			m.clearTabError(TabActions)
			m.restoreSelection(TabActions, prevKey)
		}
		var cmds []tea.Cmd
		if next := m.scheduleNextPoll(TabActions); next != nil {
			cmds = append(cmds, next)
		}
		if idx := m.tabs[TabActions].selected; idx >= 0 && idx < len(m.actions) {
			cmds = append(cmds, m.fetchRunJobsCmd(m.actions[idx]))
		}
		return m, m.batchWithSpinner(tea.Batch(cmds...))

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

	case prEnrichedMsg:
		if msg.err == nil {
			for i := range m.prs {
				if m.prs[i].Key() == msg.pr.Key() {
					m.prs[i] = msg.pr
					break
				}
			}
		}
		return m, nil

	case pollTickMsg:
		if msg.gen != m.tabs[msg.tab].gen {
			return m, nil
		}
		switch msg.tab {
		case TabPRs:
			m.tabs[TabPRs].loading = true
			return m, m.batchWithSpinner(m.fetchPRsCmd())
		case TabIssues:
			m.tabs[TabIssues].loading = true
			return m, m.batchWithSpinner(m.fetchIssuesCmd())
		case TabActions:
			m.tabs[TabActions].loading = true
			return m, m.batchWithSpinner(m.fetchActionsCmd())
		}

	case browserErrMsg:
		if msg.err != nil {
			m.tabs[m.activeTab].err = "open browser: " + msg.err.Error()
		}
		return m, nil

	case prMergedMsg:
		m.mergingKey = ""
		m.mergeArmedKey = ""
		if msg.err != nil {
			m.tabs[TabPRs].err = msg.err.Error()
			return m, nil
		}
		m.tabs[TabPRs].err = ""
		m.mergedKeys[msg.prKey] = true
		m.statusNotice = fmt.Sprintf("✓ Merged #%d", msg.number)
		if m.queryIsOpenOnly() {
			prevKey := m.currentSelectedKey(TabPRs)
			filtered := make([]gh.PullRequest, 0, len(m.prs))
			for _, p := range m.prs {
				if p.Key() != msg.prKey {
					filtered = append(filtered, p)
				}
			}
			m.prs = filtered
			m.restoreSelection(TabPRs, prevKey)
		}
		// Bump poll generations before refetching so existing loops don't multiply.
		m.tabs[TabPRs].gen++
		m.tabs[TabActions].gen++
		m.tabs[TabPRs].loading = true
		m.tabs[TabActions].loading = true
		return m, m.batchWithSpinner(tea.Batch(m.fetchPRsCmd(), m.fetchActionsCmd()))

	case mergeDisarmMsg:
		if m.mergeArmedKey == msg.key && m.mergeArmedAt.Equal(msg.at) {
			m.mergeArmedKey = ""
		}
		return m, nil

	case repoMergeSettingsMsg:
		if msg.err == nil && msg.repo != "" {
			m.repoMergeSettings[strings.ToLower(msg.repo)] = msg.settings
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

func (m *Model) recordTabError(t Tab, err error) {
	st := &m.tabs[t]
	st.err = err.Error()
	st.errCount++
	st.retryAfter = 0

	var apiErr *gh.APIError
	if errors.As(err, &apiErr) {
		if apiErr.StatusCode == 422 {
			st.pausedQuery = m.query
		}
		if apiErr.RetryAfter > 0 {
			st.retryAfter = apiErr.RetryAfter
		} else if (apiErr.StatusCode == 403 || apiErr.StatusCode == 429) && !apiErr.RateLimitReset.IsZero() {
			if d := time.Until(apiErr.RateLimitReset); d > 0 {
				st.retryAfter = min(d, 5*time.Minute)
			}
		}
	}
}

func (m *Model) clearTabError(t Tab) {
	st := &m.tabs[t]
	st.err = ""
	st.errCount = 0
	st.retryAfter = 0
	st.pausedQuery = ""
	st.lastSync = time.Now()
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

	if msg.Key().Code == tea.KeySpace {
		m.focusDetail = !m.focusDetail
		return m, nil
	}

	switch k {
	case "q":
		return m, tea.Quit
	case "esc":
		m.presetMenuOpen = false
		m.repoMenuOpen = false
		m.mergeArmedKey = ""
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
	case "space", " ":
		m.focusDetail = !m.focusDetail
		return m, nil
	case "j", "down":
		if m.focusDetail {
			m.scrollDetailBy(2)
			return m, nil
		}
		return m.moveSelection(1)
	case "k", "up":
		if m.focusDetail {
			m.scrollDetailBy(-2)
			return m, nil
		}
		return m.moveSelection(-1)
	case "J", "shift+j", "shift+down", "pgdown", "ctrl+d":
		m.scrollDetailBy(3)
		return m, nil
	case "K", "shift+k", "shift+up", "pgup", "ctrl+u":
		m.scrollDetailBy(-3)
		return m, nil
	case "enter", "o":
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
	case "m":
		if m.activeTab == TabPRs {
			idx := m.tabs[TabPRs].selected
			if idx >= 0 && idx < len(m.prs) {
				pr := m.prs[idx]
				if _, _, ready := m.prMergeabilitySummary(pr); ready {
					if m.mergeArmedKey == pr.Key() {
						return m.confirmMergePR(pr.Key(), false)
					}
					return m.armMergePR(pr.Key())
				}
			}
		}
		return m, nil
	case "y":
		if m.activeTab == TabPRs && m.mergeArmedKey != "" {
			idx := m.tabs[TabPRs].selected
			if idx >= 0 && idx < len(m.prs) && m.prs[idx].Key() == m.mergeArmedKey {
				return m.confirmMergePR(m.mergeArmedKey, false)
			}
		}
		return m, nil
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
		m.actions = nil
		m.detailScroll = 0
		m.tabs[TabActions].gen++
		m.tabs[TabActions].loading = true
		m.tabs[TabActions].selected = 0
		m.tabs[TabActions].selectedKey = ""
		m.tabs[TabActions].scroll = 0
		m.tabs[TabActions].err = ""
		m.tabs[TabActions].pausedQuery = ""
		return m, m.batchWithSpinner(m.fetchActionsCmd())
	case actionSelectItem:
		m.presetMenuOpen = false
		m.repoMenuOpen = false
		m.focusDetail = false
		return m.selectItem(act.index)
	case actionOpenURL:
		if act.value != "" {
			return m, openBrowserCmd(act.value)
		}
		return m, nil
	case actionRefresh:
		return m.refreshActive()
	case actionScrollMaster:
		m.scrollMasterBy(act.index)
		return m, nil
	case actionScrollDetail:
		m.scrollDetailBy(act.index)
		return m, nil
	case actionMergeArm:
		return m.armMergePR(act.key)
	case actionMergeCancel:
		m.mergeArmedKey = ""
		return m, nil
	case actionMergeConfirm:
		return m.confirmMergePR(act.key, true)
	case actionFocusDetail:
		m.presetMenuOpen = false
		m.repoMenuOpen = false
		m.focusDetail = true
		return m, nil
	}
	return m, nil
}

func (m Model) switchTab(t Tab) (Model, tea.Cmd) {
	m.presetMenuOpen = false
	m.repoMenuOpen = false
	m.mergeArmedKey = ""
	m.focusDetail = false
	if m.activeTab == t {
		return m, nil
	}
	m.activeTab = t
	m.detailScroll = 0
	return m.refreshTab(t)
}

func (m Model) applyQuery(q string) (Model, tea.Cmd) {
	m.query = q
	m.queryRepos = gh.ExtractRepos(q)
	m.filterInput.SetValue(q)
	m.prs = nil
	m.issues = nil
	m.actions = nil
	m.mergeArmedKey = ""
	m.statusNotice = ""
	for i := range m.tabs {
		m.tabs[i].gen++
		m.tabs[i].loading = true
		m.tabs[i].selected = 0
		m.tabs[i].selectedKey = ""
		m.tabs[i].scroll = 0
		m.tabs[i].err = ""
		m.tabs[i].pausedQuery = ""
		m.tabs[i].errCount = 0
		m.tabs[i].retryAfter = 0
	}
	m.detailScroll = 0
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
	m.tabs[t].gen++
	m.tabs[t].loading = true
	m.tabs[t].pausedQuery = ""
	switch t {
	case TabPRs:
		return m, m.batchWithSpinner(m.fetchPRsCmd())
	case TabIssues:
		return m, m.batchWithSpinner(m.fetchIssuesCmd())
	case TabActions:
		return m, m.batchWithSpinner(m.fetchActionsCmd())
	}
	return m, nil
}

func (m Model) selectItem(idx int) (Model, tea.Cmd) {
	n := m.activeCount()
	if n == 0 {
		return m, nil
	}
	if idx < 0 {
		idx = 0
	}
	if idx >= n {
		idx = n - 1
	}
	if m.tabs[m.activeTab].selected != idx {
		m.tabs[m.activeTab].selected = idx
		m.detailScroll = 0
		m.mergeArmedKey = ""
		m.statusNotice = ""
	}
	m.tabs[m.activeTab].selectedKey = m.keyAt(m.activeTab, idx)
	if m.activeTab == TabActions && idx < len(m.actions) && (!m.actions[idx].JobsLoaded || m.actions[idx].AggregateStatus().IsActive()) {
		return m, m.fetchRunJobsCmd(m.actions[idx])
	}
	if m.activeTab == TabPRs && idx < len(m.prs) {
		var cmds []tea.Cmd
		if !m.prs[idx].Enriched {
			cmds = append(cmds, m.enrichPRCmd(m.prs[idx]))
		}
		if rc := m.ensureRepoMergeSettingsCmd(m.prs[idx].Repo); rc != nil {
			cmds = append(cmds, rc)
		}
		if len(cmds) > 0 {
			return m, tea.Batch(cmds...)
		}
	}
	return m, nil
}

func (m Model) moveSelection(delta int) (Model, tea.Cmd) {
	n := m.activeCount()
	if n == 0 {
		return m, nil
	}
	next := m.tabs[m.activeTab].selected + delta
	if next < 0 {
		next = 0
	}
	if next >= n {
		next = n - 1
	}
	m, cmd := m.selectItem(next)
	if next < m.tabs[m.activeTab].scroll {
		m.tabs[m.activeTab].scroll = next
	}
	return m, cmd
}

func (m *Model) scrollMasterBy(delta int) {
	lm := m.layoutMetrics()
	maxScroll := max(0, m.activeCount()-lm.masterListH)
	off := m.tabs[m.activeTab].scroll + delta
	if off < 0 {
		off = 0
	}
	if off > maxScroll {
		off = maxScroll
	}
	m.tabs[m.activeTab].scroll = off
}

func (m *Model) scrollDetailBy(delta int) {
	lm := m.layoutMetrics()
	totalLines := len(m.renderDetailPane(lm.detailW))
	maxScroll := max(0, totalLines-lm.detailH)
	off := m.detailScroll + delta
	if off < 0 {
		off = 0
	}
	if off > maxScroll {
		off = maxScroll
	}
	m.detailScroll = off
}

func (m Model) armMergePR(key string) (Model, tea.Cmd) {
	now := time.Now()
	m.mergeArmedKey = key
	m.mergeArmedAt = now
	m.statusNotice = ""
	disarm := tea.Tick(mergeAutoDisarmDelay, func(time.Time) tea.Msg {
		return mergeDisarmMsg{key: key, at: now}
	})
	for _, pr := range m.prs {
		if pr.Key() == key {
			if fetchCmd := m.ensureRepoMergeSettingsCmd(pr.Repo); fetchCmd != nil {
				return m, tea.Batch(disarm, fetchCmd)
			}
			break
		}
	}
	return m, disarm
}

func (m Model) mergeMethodForRepo(repo string) (method, label string) {
	settings, hasSettings := m.repoMergeSettings[strings.ToLower(repo)]
	allowed := func(meth string) bool {
		if !hasSettings {
			return true
		}
		switch meth {
		case "merge":
			return settings.AllowMergeCommit
		case "squash":
			return settings.AllowSquashMerge
		case "rebase":
			return settings.AllowRebaseMerge
		default:
			return false
		}
	}
	labelFor := func(meth string) string {
		switch meth {
		case "squash":
			return "Squash"
		case "rebase":
			return "Rebase"
		default:
			return "Merge"
		}
	}

	if pref := m.cfg.PreferredMergeMethod(repo); pref != "" && allowed(pref) {
		return pref, labelFor(pref)
	}
	for _, cand := range []string{"merge", "squash", "rebase"} {
		if allowed(cand) {
			return cand, labelFor(cand)
		}
	}
	return "merge", "Merge"
}

func (m Model) confirmMergePR(key string, fromMouse bool) (Model, tea.Cmd) {
	if m.mergingKey != "" {
		return m, nil
	}
	if fromMouse && !m.mergeArmedAt.IsZero() && time.Since(m.mergeArmedAt) < mergeDoubleClickGuard {
		return m, nil
	}
	for _, pr := range m.prs {
		if pr.Key() == key {
			m.mergeArmedKey = ""
			m.mergingKey = key
			client := m.client
			method, _ := m.mergeMethodForRepo(pr.Repo)
			return m, m.batchWithSpinner(func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				err := client.MergePR(ctx, pr.Repo, pr.Number, pr.HeadSHA, method)
				return prMergedMsg{prKey: key, number: pr.Number, err: err}
			})
		}
	}
	m.mergeArmedKey = ""
	return m, nil
}
