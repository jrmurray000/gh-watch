package ui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jrmurray000/gh-watch/internal/config"
	gh "github.com/jrmurray000/gh-watch/internal/github"
)

func newTestModel() Model {
	c := gh.NewClientWithConfig("http://127.0.0.1:0", "tok", nil)
	m := NewModel(Options{
		Client:       c,
		Config:       config.Default(),
		InitialQuery: "repo:acme/app is:open",
		CurrentRepo:  "acme/app",
		InitialTab:   TabPRs,
	})
	m.width = 40
	m.height = 24
	m.icons = nerdIcons
	m.prs = []gh.PullRequest{
		{
			Repo:      "acme/app",
			Number:    101,
			Title:     "Add ETag cache for fast live CI polling",
			Author:    "alice",
			HeadRef:   "feat/etag",
			BaseRef:   "main",
			Body:      "Caches ETag headers so 304 responses cost zero quota.",
			HTMLURL:   "https://github.com/acme/app/pull/101",
			UpdatedAt: time.Now().Add(-5 * time.Minute),
			Enriched:  true,
			Checks: []gh.CheckRun{
				{ID: 1, Name: "lint", Status: "completed", Conclusion: "success", HTMLURL: "https://github.com/acme/app/runs/1"},
				{ID: 2, Name: "test", Status: "in_progress"},
			},
			Reviews: []gh.Review{{Author: "bob", State: "APPROVED"}},
		},
		{
			Repo:      "acme/app",
			Number:    102,
			Title:     "Fix narrow sidebar truncation",
			Author:    "bob",
			HTMLURL:   "https://github.com/acme/app/pull/102",
			UpdatedAt: time.Now().Add(-20 * time.Minute),
			Enriched:  true,
		},
	}
	return m
}

func TestNarrowTopBottomMasterDetail(t *testing.T) {
	m := newTestModel()

	v := m.View()
	if v.MouseMode != tea.MouseModeCellMotion {
		t.Fatalf("expected MouseModeCellMotion, got %v", v.MouseMode)
	}
	lines := strings.Split(v.Content, "\n")
	for idx, line := range lines {
		if w := lipgloss.Width(line); w > m.width {
			t.Errorf("line %d exceeds width %d (got %d): %q", idx, m.width, w, line)
		}
	}

	// Row 3 is the pinned column header with gh-dash Review, Checks, and Conflict icons on the left of Title.
	revIdx := strings.Index(lines[3], iconHeaderReview)
	ciIdx := strings.Index(lines[3], iconHeaderChecks)
	confIdx := strings.Index(lines[3], iconHeaderConflict)
	titleIdx := strings.Index(lines[3], "Title")
	if revIdx < 0 || ciIdx < 0 || confIdx < 0 || titleIdx < 0 || !(revIdx < ciIdx && ciIdx < confIdx && confIdx < titleIdx) {
		t.Fatalf("expected column header order %s < %s < %s < Title on row 3, got %q", iconHeaderReview, iconHeaderChecks, iconHeaderConflict, lines[3])
	}

	// Detail pane should be visible below the master list with [Open ↗] for PR #101.
	foundOpen := false
	for y, line := range lines {
		if idx := strings.Index(ansi.Strip(line), "Open ↗"); idx >= 0 {
			c := v.OnMouse(tea.MouseClickMsg{X: idx + 1, Y: y, Button: tea.MouseLeft})
			if c != nil {
				if act, ok := c().(uiActionMsg); ok && act.kind == actionOpenURL && act.value == "https://github.com/acme/app/pull/101" {
					foundOpen = true
					break
				}
			}
		}
	}
	if !foundOpen {
		t.Fatalf("expected clickable [Open ↗] button for PR #101 in bottom detail pane")
	}

	// Clicking row 5 (PR #102: header=0, filter=1, div=2, colHdr=3, PR#101=4, PR#102=5) selects PR #102.
	cmd := v.OnMouse(tea.MouseClickMsg{X: 5, Y: 5, Button: tea.MouseLeft})
	if cmd == nil {
		t.Fatalf("expected click on PR #102 row to return select cmd")
	}
	updated, _ := m.Update(cmd())
	m = updated.(Model)
	if m.tabs[TabPRs].selected != 1 {
		t.Fatalf("expected tabs[TabPRs].selected = 1, got %d", m.tabs[TabPRs].selected)
	}
}

func TestWideLeftRightMasterDetailAndWheelRouting(t *testing.T) {
	m := newTestModel()
	m.width = 100
	m.height = 24

	v := m.View()
	lines := strings.Split(v.Content, "\n")
	for idx, line := range lines {
		if w := lipgloss.Width(line); w > m.width {
			t.Errorf("wide line %d exceeds width %d (got %d): %q", idx, m.width, w, line)
		}
	}

	// Verify vertical divider '│' appears at the expected display column for 30% ListPercent.
	m.cfg.ListPercent = 30
	v30 := m.View()
	lines30 := strings.Split(v30.Content, "\n")
	plainRow4 := ansi.Strip(lines30[4])
	if !strings.HasPrefix(plainRow4, "▎") {
		t.Fatalf("expected active row indicator '▎' on selected row, got %q", plainRow4)
	}
	before, _, foundSep := strings.Cut(plainRow4, "│")
	if !foundSep {
		t.Fatalf("expected vertical divider '│' on row 4, got %q", plainRow4)
	}
	sepCol := lipgloss.Width(before)
	if sepCol < 25 || sepCol > 35 {
		t.Fatalf("expected vertical divider near display col ~29 for 30%% split on 100w, got col %d", sepCol)
	}

	// Verify mergeability card with Checks, Comments, and Approvals renders in PR detail pane.
	if !strings.Contains(v30.Content, "Checks") || !strings.Contains(v30.Content, "Comments") || !strings.Contains(v30.Content, "Approvals") {
		t.Fatalf("expected PR mergeability card with Checks/Comments/Approvals, got:\n%s", v30.Content)
	}
	if !strings.Contains(v30.Content, "Checks running") {
		t.Fatalf("expected 'Checks running' mergeability status for in-progress PR #101, got:\n%s", v30.Content)
	}

	if !strings.Contains(lines[4], "│") {
		t.Fatalf("expected vertical split divider '│' at wide width, got %q", lines[4])
	}

	// Scroll wheel on left (master) vs right (detail) routes independently.
	leftWheel := v.OnMouse(tea.MouseWheelMsg{X: 10, Y: 6, Button: tea.MouseWheelDown})
	if leftWheel == nil {
		t.Fatalf("expected wheel over master pane to return cmd")
	}
	if act, ok := leftWheel().(uiActionMsg); !ok || act.kind != actionScrollMaster {
		t.Fatalf("expected actionScrollMaster over left pane, got %#v", leftWheel())
	}

	rightWheel := v.OnMouse(tea.MouseWheelMsg{X: 75, Y: 6, Button: tea.MouseWheelDown})
	if rightWheel == nil {
		t.Fatalf("expected wheel over detail pane to return cmd")
	}
	if act, ok := rightWheel().(uiActionMsg); !ok || act.kind != actionScrollDetail {
		t.Fatalf("expected actionScrollDetail over right pane, got %#v", rightWheel())
	}
}

func TestRichIssueAndActionsDetailPanes(t *testing.T) {
	m := newTestModel()
	m.width = 90
	m.height = 28

	// Issue detail should display body, labels, and milestone.
	m.activeTab = TabIssues
	m.issues = []gh.Issue{{
		Repo:      "acme/app",
		Number:    77,
		Title:     "Support custom keybindings",
		Author:    "carol",
		State:     "open",
		Labels:    []string{"enhancement", "ux"},
		Milestone: "v1.1",
		Body:      "Allow users to remap navigation keys in config.yml.",
		HTMLURL:   "https://github.com/acme/app/issues/77",
		UpdatedAt: time.Now().Add(-10 * time.Minute),
	}}
	iv := m.View()
	if !strings.Contains(iv.Content, "v1.1") || !strings.Contains(iv.Content, "remap navigation keys") {
		t.Fatalf("expected issue milestone and body in detail pane, got:\n%s", iv.Content)
	}

	// Actions detail should display failing job step name.
	m.activeTab = TabActions
	m.actions = []gh.WorkflowRun{{
		ID:           999,
		Repo:         "acme/app",
		Name:         "CI",
		DisplayTitle: "fix: flaky test",
		HeadBranch:   "main",
		Event:        "push",
		Actor:        "alice",
		Status:       "completed",
		Conclusion:   "failure",
		RunNumber:    55,
		HTMLURL:      "https://github.com/acme/app/actions/runs/999",
		JobsLoaded:   true,
		Jobs: []gh.WorkflowJob{{
			ID:         1,
			Name:       "unit-tests",
			Status:     "completed",
			Conclusion: "failure",
			Steps: []gh.WorkflowStep{
				{Number: 1, Name: "Checkout", Status: "completed", Conclusion: "success"},
				{Number: 2, Name: "Run go test", Status: "completed", Conclusion: "failure"},
			},
		}},
	}}
	av := m.View()
	if !strings.Contains(av.Content, "Run go test") || !strings.Contains(av.Content, "unit-tests") {
		t.Fatalf("expected failing job and step name in Actions detail pane, got:\n%s", av.Content)
	}
}

func TestActionsRepoSelectorWhenNoRepoInQuery(t *testing.T) {
	m := newTestModel()
	m.query = "is:open author:@me"
	m.queryRepos = nil
	m.activeTab = TabActions
	m.selectedRepo = "acme/app"

	v := m.View()
	if !strings.Contains(v.Content, "Repo:") || !strings.Contains(v.Content, "acme/app") {
		t.Fatalf("expected Repo selector when query has no repo: qualifier, got:\n%s", v.Content)
	}
}

func TestFooterRelativeTimeAndClickRefresh(t *testing.T) {
	m := newTestModel()
	m.tabs[TabPRs].lastSync = time.Now().Add(-12 * time.Second)

	v := m.View()
	lines := strings.Split(v.Content, "\n")
	if strings.Contains(lines[0], "sync") {
		t.Fatalf("expected no sync indicator in header, got %q", lines[0])
	}
	footerY := len(lines) - 1
	if !strings.Contains(lines[footerY], "ago") {
		t.Fatalf("expected relative 'ago' label in footer, got %q", lines[footerY])
	}
	cmd := v.OnMouse(tea.MouseClickMsg{X: 3, Y: footerY, Button: tea.MouseLeft})
	if cmd == nil {
		t.Fatalf("expected click on footer sync label to trigger refresh")
	}
	if act, ok := cmd().(uiActionMsg); !ok || act.kind != actionRefresh {
		t.Fatalf("expected actionRefresh on footer click, got %#v", cmd())
	}
}

func TestCtrlCAndCtrlZWorkGlobally(t *testing.T) {
	m := newTestModel()
	m.filterActive = true

	_, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if cmd == nil {
		t.Fatalf("expected ctrl+c to return Quit cmd while filter is active")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatalf("expected tea.QuitMsg from ctrl+c, got %T", cmd())
	}

	_, cmd = m.Update(tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl})
	if cmd == nil {
		t.Fatalf("expected ctrl+z to return Suspend cmd")
	}
	if _, ok := cmd().(tea.SuspendMsg); !ok {
		t.Fatalf("expected tea.SuspendMsg from ctrl+z, got %T", cmd())
	}
}

func TestMergeButtonOnlyOnReadyPRAndConfirmFlow(t *testing.T) {
	m := newTestModel()
	m.width = 100
	m.height = 28

	// PR #101 has an in-progress check -> NOT ready -> should not show Merge button.
	vPending := m.View()
	if strings.Contains(vPending.Content, " Merge ") {
		t.Fatalf("did not expect Merge button when checks are running")
	}

	// Select PR #102 (clean, ready to merge) -> should show clickable Merge button.
	m.prs[1].MergeableState = "clean"
	m.tabs[TabPRs].selected = 1
	vReady := m.View()
	if !strings.Contains(vReady.Content, "Ready to merge") || !strings.Contains(vReady.Content, "Merge") {
		t.Fatalf("expected Ready to merge + Merge button for PR #102, got:\n%s", vReady.Content)
	}

	// Find and click the Merge button -> should arm confirmation (Confirm? + ✕).
	var armCmd tea.Cmd
	for y, line := range strings.Split(vReady.Content, "\n") {
		plain := ansi.Strip(line)
		if idx := strings.Index(plain, " Merge "); idx >= 0 {
			before := plain[:idx+2]
			armCmd = vReady.OnMouse(tea.MouseClickMsg{X: lipgloss.Width(before), Y: y, Button: tea.MouseLeft})
			break
		}
	}
	if armCmd == nil {
		t.Fatalf("expected click on Merge button to return arm cmd")
	}
	updated, _ := m.Update(armCmd())
	m = updated.(Model)
	if m.mergeArmedKey != "acme/app#102" {
		t.Fatalf("expected mergeArmedKey=acme/app#102, got %q", m.mergeArmedKey)
	}

	vArmed := m.View()
	if !strings.Contains(vArmed.Content, "Confirm?") {
		t.Fatalf("expected Confirm? button after clicking Merge, got:\n%s", vArmed.Content)
	}

	// Esc cancels armed merge.
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m = updated.(Model)
	if m.mergeArmedKey != "" {
		t.Fatalf("expected Esc to clear mergeArmedKey, got %q", m.mergeArmedKey)
	}

	// After prMergedMsg, PR #102 is immediately removed from is:open list and stays filtered even if search lags.
	updated, _ = m.Update(prMergedMsg{prKey: "acme/app#102", number: 102})
	m = updated.(Model)
	if len(m.prs) != 1 || m.prs[0].Number != 101 {
		t.Fatalf("expected PR #102 to be removed immediately after merge, got %+v", m.prs)
	}
	// Simulate stale GitHub search response still returning PR #102 (at current gen).
	updated, _ = m.Update(prsLoadedMsg{
		gen:   m.tabs[TabPRs].gen,
		query: m.query,
		prs: []gh.PullRequest{
			m.prs[0],
			{Repo: "acme/app", Number: 102, Title: "Stale merged PR", MergeableState: "clean", Enriched: true},
		},
	})
	m = updated.(Model)
	if len(m.prs) != 1 {
		t.Fatalf("expected stale merged PR #102 to remain filtered out, got %d PRs", len(m.prs))
	}
}

func TestScrollClampsAtBottomWithoutOvershoot(t *testing.T) {
	m := newTestModel()
	m.width = 40
	m.height = 18
	m.prs[0].Body = strings.Repeat("Long description line to make detail pane scrollable.\n", 20)

	// Scroll down aggressively past the bottom of both panes.
	for i := 0; i < 50; i++ {
		m.scrollMasterBy(3)
		m.scrollDetailBy(3)
	}
	bottomDetail := m.detailScroll
	if bottomDetail == 0 {
		t.Fatalf("expected detail pane to be scrollable (detailScroll > 0)")
	}

	// A single scroll-up tick must immediately move up off the bottom (no lag/overshoot).
	m.scrollDetailBy(-3)
	if m.detailScroll >= bottomDetail {
		t.Fatalf("expected detailScroll to decrease immediately from %d, got %d", bottomDetail, m.detailScroll)
	}
	if m.tabs[TabPRs].scroll != 0 {
		t.Fatalf("expected master scroll clamped to 0 when all 2 PRs fit, got %d", m.tabs[TabPRs].scroll)
	}

	// Ctrl+d / Ctrl+u and Shift+J / Shift+K scroll the detail pane.
	m.detailScroll = 0
	updated, _ := m.Update(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	m = updated.(Model)
	if m.detailScroll != 3 {
		t.Fatalf("expected ctrl+d to scroll detail to 3, got %d", m.detailScroll)
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	m = updated.(Model)
	if m.detailScroll != 0 {
		t.Fatalf("expected ctrl+u to scroll detail back to 0, got %d", m.detailScroll)
	}

	// Space toggles focus between master and detail panes.
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	m = updated.(Model)
	if !m.focusDetail {
		t.Fatalf("expected Space to focus detail pane")
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m = updated.(Model)
	if m.detailScroll != 2 || m.tabs[TabPRs].selected != 0 {
		t.Fatalf("expected down in focused detail to scroll detail (got scroll=%d sel=%d)", m.detailScroll, m.tabs[TabPRs].selected)
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	m = updated.(Model)
	if m.focusDetail {
		t.Fatalf("expected second Space to return focus to master pane")
	}
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m = updated.(Model)
	if m.tabs[TabPRs].selected != 1 {
		t.Fatalf("expected down in master pane to move selection to 1, got %d", m.tabs[TabPRs].selected)
	}
}

func TestPollGenerationDeduplicationAnd422Pause(t *testing.T) {
	m := newTestModel()
	oldGen := m.tabs[TabPRs].gen

	// User triggers a manual refresh while an older fetch is still in flight.
	updated, _ := m.Update(tea.KeyPressMsg{Code: 'r', Text: "r"})
	m = updated.(Model)
	if m.tabs[TabPRs].gen != oldGen+1 {
		t.Fatalf("expected gen to increment on refresh: got %d, want %d", m.tabs[TabPRs].gen, oldGen+1)
	}

	// Stale fetch from oldGen arrives: must be ignored and schedule NO timer loop.
	updated, cmd := m.Update(prsLoadedMsg{gen: oldGen, query: m.query, prs: m.prs})
	m = updated.(Model)
	if cmd != nil {
		t.Fatalf("expected nil cmd for stale poll generation, got non-nil cmd")
	}

	// Merge also bumps PRs and Actions poll generations so no duplicate loops are spawned.
	prGenBefore := m.tabs[TabPRs].gen
	actGenBefore := m.tabs[TabActions].gen
	updated, _ = m.Update(prMergedMsg{prKey: "acme/app#102", number: 102})
	m = updated.(Model)
	if m.tabs[TabPRs].gen <= prGenBefore || m.tabs[TabActions].gen <= actGenBefore {
		t.Fatalf("expected prMergedMsg to bump PRs and Actions poll generations")
	}

	// 422 APIError pauses polling on that tab until query changes.
	updated, _ = m.Update(prsLoadedMsg{
		gen:   m.tabs[TabPRs].gen,
		query: m.query,
		err:   &gh.APIError{StatusCode: 422, Message: "Validation Failed"},
	})
	m = updated.(Model)
	if next := m.scheduleNextPoll(TabPRs); next != nil {
		t.Fatalf("expected polling to pause on 422 invalid query")
	}
}

func TestPRMergeabilitySummaryTable(t *testing.T) {
	m := newTestModel()
	m.mergedKeys["acme/app#999"] = true

	tests := []struct {
		name      string
		pr        gh.PullRequest
		wantText  string
		wantReady bool
	}{
		{"merged key", gh.PullRequest{Repo: "acme/app", Number: 999, MergeableState: "clean", Enriched: true}, "Merged", false},
		{"closed state", gh.PullRequest{Repo: "acme/app", Number: 1, State: "closed", MergeableState: "clean", Enriched: true}, "Closed", false},
		{"draft", gh.PullRequest{Repo: "acme/app", Number: 2, Draft: true, MergeableState: "clean", Enriched: true}, "Draft", false},
		{"dirty conflicts", gh.PullRequest{Repo: "acme/app", Number: 3, MergeableState: "dirty", Enriched: true}, "Merge conflicts", false},
		{"changes requested", gh.PullRequest{Repo: "acme/app", Number: 4, MergeableState: "clean", Enriched: true, Reviews: []gh.Review{{Author: "a", State: "CHANGES_REQUESTED"}}}, "Changes requested", false},
		{"checks failing", gh.PullRequest{Repo: "acme/app", Number: 5, MergeableState: "clean", Enriched: true, Checks: []gh.CheckRun{{Name: "ci", Status: "completed", Conclusion: "failure"}}}, "Checks failing", false},
		{"checks pending", gh.PullRequest{Repo: "acme/app", Number: 6, MergeableState: "clean", Enriched: true, Checks: []gh.CheckRun{{Name: "ci", Status: "in_progress"}}}, "Checks running", false},
		{"unknown state", gh.PullRequest{Repo: "acme/app", Number: 7, MergeableState: "unknown", Enriched: true}, "Checking mergeability", false},
		{"empty state", gh.PullRequest{Repo: "acme/app", Number: 8, MergeableState: "", Enriched: true}, "Checking mergeability", false},
		{"blocked", gh.PullRequest{Repo: "acme/app", Number: 9, MergeableState: "blocked", Enriched: true}, "Merge blocked", false},
		{"behind", gh.PullRequest{Repo: "acme/app", Number: 10, MergeableState: "behind", Enriched: true}, "Branch out of date", false},
		{"clean ready", gh.PullRequest{Repo: "acme/app", Number: 11, MergeableState: "clean", Enriched: true}, "Ready to merge", true},
		{"has_hooks ready", gh.PullRequest{Repo: "acme/app", Number: 12, MergeableState: "has_hooks", Enriched: true}, "Ready to merge", true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, text, ready := m.prMergeabilitySummary(tc.pr)
			plain := ansi.Strip(text)
			if ready != tc.wantReady {
				t.Errorf("ready = %v, want %v (text=%q)", ready, tc.wantReady, plain)
			}
			if !strings.Contains(plain, tc.wantText) {
				t.Errorf("text = %q, want substring %q", plain, tc.wantText)
			}
		})
	}
}

func TestPerTabErrorsAndMergeMethodAndKeyboardMerge(t *testing.T) {
	m := newTestModel()
	m.tabs[TabPRs].err = "pr fetch boom"

	// Issues succeeding must NOT clear PRs tab error.
	updated, _ := m.Update(issuesLoadedMsg{gen: m.tabs[TabIssues].gen, query: m.query, issues: nil})
	m = updated.(Model)
	if m.tabs[TabPRs].err != "pr fetch boom" {
		t.Fatalf("expected PRs error to survive Issues success, got %q", m.tabs[TabPRs].err)
	}

	// Repo allowing only squash selects squash + "Squash" label.
	m.repoMergeSettings["acme/app"] = gh.RepoMergeSettings{AllowMergeCommit: false, AllowSquashMerge: true, AllowRebaseMerge: false}
	method, label := m.mergeMethodForRepo("acme/app")
	if method != "squash" || label != "Squash" {
		t.Fatalf("expected squash/Squash, got %q/%q", method, label)
	}

	// Keyboard 'm' arms merge on a ready PR.
	m.prs[1].MergeableState = "clean"
	m.tabs[TabPRs].selected = 1
	updated, _ = m.Update(tea.KeyPressMsg{Code: 'm', Text: "m"})
	m = updated.(Model)
	if m.mergeArmedKey != "acme/app#102" {
		t.Fatalf("expected 'm' key to arm merge, got %q", m.mergeArmedKey)
	}

	// highlightRow re-applies background after background-only reset (\x1b[49m).
	highlighted := highlightRow(" hello\x1b[49mworld", 20)
	if strings.Contains(highlighted, "\x1b[49m") {
		t.Fatalf("expected highlightRow to replace \\x1b[49m with selection background")
	}
}

func TestActionsQueuedVsRunningAndCompletedStepsVisible(t *testing.T) {
	m := newTestModel()
	m.width = 90
	m.height = 28
	m.activeTab = TabActions
	m.actions = []gh.WorkflowRun{
		{
			ID: 1, Repo: "acme/app", Name: "CI", HeadBranch: "main",
			Status: "in_progress", RunNumber: 10, JobsLoaded: true,
			Jobs: []gh.WorkflowJob{
				{
					ID: 101, Name: "build", Status: "in_progress",
					Steps: []gh.WorkflowStep{
						{Number: 1, Name: "Checkout", Status: "completed", Conclusion: "success"},
						{Number: 2, Name: "Compile", Status: "in_progress"},
						{Number: 3, Name: "Test", Status: "queued"},
					},
				},
				{ID: 102, Name: "deploy", Status: "queued"},
			},
		},
	}

	if g := ansi.Strip(m.ciGlyph(gh.CIQueued)); g != "○" {
		t.Fatalf("expected static '○' for queued status, got %q", g)
	}
	skippedJob := gh.WorkflowJob{Name: "optional", Status: "completed", Conclusion: "skipped"}
	if skippedJob.AggregateStatus() != gh.CISkipped {
		t.Fatalf("expected CISkipped for skipped job, got %v", skippedJob.AggregateStatus())
	}
	if g := ansi.Strip(m.ciGlyph(skippedJob.AggregateStatus())); g != "○" {
		t.Fatalf("expected empty circle '○' for skipped job, got %q", g)
	}

	v := m.View()
	if !strings.Contains(v.Content, "Checkout") || !strings.Contains(v.Content, "Compile") || !strings.Contains(v.Content, "Test") {
		t.Fatalf("expected completed, running, and queued steps all visible in detail pane, got:\n%s", v.Content)
	}
}

func TestSelectionFollowsPinnedItemAcrossResort(t *testing.T) {
	m := newTestModel()
	// Select PR #102 (index 1).
	m, _ = m.selectItem(1)
	if m.tabs[TabPRs].selected != 1 || m.prs[m.tabs[TabPRs].selected].Number != 102 {
		t.Fatalf("expected PR #102 selected at index 1")
	}

	// Simulate a poll where a new PR #103 arrives at top and #102 moves to index 2.
	updated, _ := m.Update(prsLoadedMsg{
		gen:   m.tabs[TabPRs].gen,
		query: m.query,
		prs: []gh.PullRequest{
			{Repo: "acme/app", Number: 103, Title: "Brand new PR", Enriched: true},
			m.prs[0], // #101
			m.prs[1], // #102
		},
	})
	m = updated.(Model)
	if m.tabs[TabPRs].selected != 2 || m.prs[m.tabs[TabPRs].selected].Number != 102 {
		t.Fatalf("expected focus to stay pinned to PR #102 at index 2, got idx=%d num=%d",
			m.tabs[TabPRs].selected, m.prs[m.tabs[TabPRs].selected].Number)
	}

	// Same for Actions runs when another run updates and shifts order.
	m.activeTab = TabActions
	m.actions = []gh.WorkflowRun{
		{ID: 10, Repo: "acme/app", Name: "CI"},
		{ID: 20, Repo: "acme/app", Name: "Deploy"},
	}
	m, _ = m.selectItem(1) // pin to Deploy (ID 20)
	updated, _ = m.Update(actionsLoadedMsg{
		gen: m.tabs[TabActions].gen,
		runs: []gh.WorkflowRun{
			{ID: 20, Repo: "acme/app", Name: "Deploy", Status: "completed", Conclusion: "success"},
			{ID: 10, Repo: "acme/app", Name: "CI"},
		},
	})
	m = updated.(Model)
	if m.tabs[TabActions].selected != 0 || m.actions[m.tabs[TabActions].selected].ID != 20 {
		t.Fatalf("expected focus to follow Deploy (ID 20) to index 0, got idx=%d id=%d",
			m.tabs[TabActions].selected, m.actions[m.tabs[TabActions].selected].ID)
	}
}

func TestUnresolvedReviewThreadsNotGreen(t *testing.T) {
	m := newTestModel()
	m.width = 100
	m.height = 28

	pr := gh.PullRequest{
		Repo:                    "acme/app",
		Number:                  201,
		Title:                   "Approved PR with unresolved comment",
		MergeableState:          "blocked",
		Enriched:                true,
		Reviews:                 []gh.Review{{Author: "alice", State: "APPROVED"}},
		ReviewComments:          3,
		ReviewThreadsTotal:      3,
		ReviewThreadsResolved:   2,
		ReviewThreadsUnresolved: 1,
	}

	// Master review column should show yellow ○ (not green ✓) when unresolved threads remain.
	if g := ansi.Strip(m.prReviewGlyph(pr)); g != "○" {
		t.Fatalf("expected '○' in review column when unresolved threads remain, got %q", g)
	}

	// Merge conflicts (dirty) must NOT override the Reviews column.
	dirtyPR := gh.PullRequest{
		Repo:           "acme/app",
		Number:         202,
		MergeableState: "dirty",
		Reviews:        []gh.Review{{Author: "alice", State: "APPROVED"}},
	}
	if g := ansi.Strip(m.prReviewGlyph(dirtyPR)); g != "✓" {
		t.Fatalf("expected approved dirty PR to keep '✓' in Reviews column, got %q", g)
	}
	if g := ansi.Strip(m.prConflictGlyph(dirtyPR)); g != "✗" {
		t.Fatalf("expected dirty PR to show '✗' in Conflicts column, got %q", g)
	}

	// Comments summary card should show 2/3 and include yellow bar segment (not all green).
	card := m.renderPRMergeCard(pr, 60)
	var joined strings.Builder
	for _, l := range card {
		joined.WriteString(l.text)
		joined.WriteByte('\n')
	}
	if !strings.Contains(ansi.Strip(joined.String()), "2/3") {
		t.Fatalf("expected '2/3' resolved/total count in Comments card, got:\n%s", ansi.Strip(joined.String()))
	}
	bar := renderCommentsBar(pr, 12)
	allGreen := styleGreen.Render(strings.Repeat("━", 12))
	if bar == allGreen {
		t.Fatalf("expected Comments bar NOT to be all green when unresolved threads > 0")
	}
}

func TestResolveIconsAutoDetection(t *testing.T) {
	envMap := func(kv map[string]string) func(string) string {
		return func(k string) string { return kv[k] }
	}
	if ic := resolveIcons("auto", envMap(map[string]string{"TERM_PROGRAM": "ghostty"})); ic != nerdIcons {
		t.Errorf("expected nerdIcons for ghostty")
	}
	if ic := resolveIcons("auto", envMap(map[string]string{"GHOSTTY_RESOURCES_DIR": "/Applications/Ghostty.app"})); ic != nerdIcons {
		t.Errorf("expected nerdIcons when GHOSTTY_RESOURCES_DIR is set")
	}
	if ic := resolveIcons("auto", envMap(map[string]string{"TERM_PROGRAM": "Apple_Terminal"})); ic != unicodeIcons {
		t.Errorf("expected unicodeIcons for Apple_Terminal, got %+v", ic)
	}
	if ic := resolveIcons("auto", envMap(nil)); ic != unicodeIcons {
		t.Errorf("expected unicodeIcons for unknown terminal")
	}
	if ic := resolveIcons("nerd", envMap(map[string]string{"TERM_PROGRAM": "Apple_Terminal"})); ic != nerdIcons {
		t.Errorf("expected explicit nerd override to win")
	}
	if ic := resolveIcons("unicode", envMap(map[string]string{"TERM_PROGRAM": "ghostty"})); ic != unicodeIcons {
		t.Errorf("expected explicit unicode override to win")
	}
}

func TestWrapTextHTMLWithoutNewlines(t *testing.T) {
	body := `<!-- header --><p>First paragraph with <b>bold</b> &amp; entities.</p><p>Second paragraph line.</p><!-- footer -->`
	lines := wrapText(body, 30)
	if len(lines) < 3 {
		t.Fatalf("expected HTML without newlines to wrap into multiple lines, got %q", lines)
	}
	joined := strings.Join(lines, "\n")
	if strings.Contains(joined, "<p>") || strings.Contains(joined, "<!--") {
		t.Fatalf("expected HTML tags and comments stripped, got %q", joined)
	}
	if !strings.Contains(strings.Join(lines, " "), "bold & entities") {
		t.Fatalf("expected HTML entities unescaped, got %q", joined)
	}
}

func TestApplyQueryClearsPreviousResultsAndShowsError(t *testing.T) {
	m := newTestModel()
	m.prs = []gh.PullRequest{{Repo: "acme/app", Number: 7, Title: "Old PR"}}
	m.issues = []gh.Issue{{Repo: "acme/app", Number: 3, Title: "Old issue"}}
	m.actions = []gh.WorkflowRun{{Repo: "acme/app", ID: 99, Name: "CI"}}

	m, _ = m.applyQuery("repo:nonexistent/nope is:open")
	if len(m.prs) != 0 || len(m.issues) != 0 || len(m.actions) != 0 {
		t.Fatalf("expected applyQuery to clear previous items, got prs=%d issues=%d actions=%d", len(m.prs), len(m.issues), len(m.actions))
	}

	// Simulate 422 Validation Failed response for the invalid repo query.
	next, _ := m.Update(prsLoadedMsg{
		gen:   m.tabs[TabPRs].gen,
		query: m.query,
		err: &gh.APIError{
			StatusCode: 422,
			Message:    "Validation Failed: The listed users and repositories cannot be searched",
		},
	})
	m = next.(Model)

	if len(m.prs) != 0 {
		t.Fatalf("expected PR list to remain empty on error, got %d", len(m.prs))
	}
	listLines := m.renderPRList(50)
	var listText strings.Builder
	for _, l := range listLines {
		listText.WriteString(l.text)
		listText.WriteByte('\n')
	}
	if !strings.Contains(listText.String(), "Validation Failed") {
		t.Fatalf("expected error message in PR list pane, got %q", listText.String())
	}
	detailLines := m.renderDetailPane(50)
	var detailText strings.Builder
	for _, l := range detailLines {
		detailText.WriteString(l.text)
		detailText.WriteByte('\n')
	}
	if !strings.Contains(detailText.String(), "Validation Failed") {
		t.Fatalf("expected error message in detail pane, got %q", detailText.String())
	}
}

func TestActionsListShowsStaticRunDurationForCompletedRuns(t *testing.T) {
	now := time.Now()
	m := newTestModel()
	m.activeTab = TabActions
	m.queryRepos = []string{"acme/app"}
	m.actions = []gh.WorkflowRun{
		{
			ID:           1,
			Repo:         "acme/app",
			Name:         "CI",
			HeadBranch:   "main",
			Status:       "completed",
			Conclusion:   "success",
			CreatedAt:    now.Add(-20 * time.Minute),
			RunStartedAt: now.Add(-3*time.Minute - 25*time.Second),
			UpdatedAt:    now.Add(-10 * time.Second), // finished 10s ago after running 3m15s
		},
		{
			ID:         2,
			Repo:       "acme/app",
			Name:       "Deploy",
			HeadBranch: "main",
			Status:     "queued",
			CreatedAt:  now.Add(-45 * time.Second),
			UpdatedAt:  now.Add(-45 * time.Second),
		},
	}

	lines := m.renderActionsList(50)
	if len(lines) != 2 {
		t.Fatalf("expected 2 action rows, got %d", len(lines))
	}
	if !strings.Contains(lines[0].text, "3m15s") {
		t.Fatalf("expected completed run row to show static duration 3m15s, got %q", lines[0].text)
	}
	if strings.Contains(lines[0].text, "10s") {
		t.Fatalf("expected completed run row NOT to show age since UpdatedAt (10s), got %q", lines[0].text)
	}
	if strings.Contains(lines[1].text, "45s") {
		t.Fatalf("expected queued run row NOT to show ticking timer, got %q", lines[1].text)
	}

	if got := formatDuration(now.Add(-65*time.Minute), now); got != "1h05m" {
		t.Fatalf("formatDuration(65m) = %q, want 1h05m", got)
	}
}

func TestPRConflictGlyphBehindAndDirty(t *testing.T) {
	m := newTestModel()
	if got := m.prConflictGlyph(gh.PullRequest{MergeableState: "dirty"}); got != styleRed.Render("✗") {
		t.Errorf("dirty glyph = %q, want red ✗", got)
	}
	if got := m.prConflictGlyph(gh.PullRequest{MergeableState: "behind"}); got != styleYellow.Render("!") {
		t.Errorf("behind glyph = %q, want yellow !", got)
	}
	if got := m.prConflictGlyph(gh.PullRequest{MergeableState: "clean"}); got != styleMuted.Render(iconMutedDot) {
		t.Errorf("clean glyph = %q, want muted dot", got)
	}
}

func TestFooterShowsSyncingWhileLoading(t *testing.T) {
	m := newTestModel()
	m.activeTab = TabActions
	m.tabs[TabActions].lastSync = time.Now().Add(-42 * time.Second)
	m.tabs[TabActions].loading = true

	line, _ := m.renderFooter(60)
	if !strings.Contains(line, "syncing") {
		t.Fatalf("expected footer to show syncing while loading, got %q", line)
	}

	m.tabs[TabActions].loading = false
	line, _ = m.renderFooter(60)
	if !strings.Contains(line, "ago") {
		t.Fatalf("expected footer to show lastSync age when idle, got %q", line)
	}
}
