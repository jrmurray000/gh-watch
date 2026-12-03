package ui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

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
	m.prs = []gh.PullRequest{
		{
			Repo:      "acme/app",
			Number:    101,
			Title:     "Add ETag cache for fast live CI polling",
			Author:    "alice",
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

func TestNarrowRenderWidthAndMultiExpand(t *testing.T) {
	m := newTestModel()

	// Render initial view and check line widths don't exceed 40 cols.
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

	// Row 3 is the pinned column header with gh-dash Review and Checks icons on the left of Title.
	revIdx := strings.Index(lines[3], iconHeaderReview)
	ciIdx := strings.Index(lines[3], iconHeaderChecks)
	titleIdx := strings.Index(lines[3], "Title")
	if revIdx < 0 || ciIdx < 0 || titleIdx < 0 || !(revIdx < ciIdx && ciIdx < titleIdx) {
		t.Fatalf("expected column header order %s < %s < Title on row 3, got %q", iconHeaderReview, iconHeaderChecks, lines[3])
	}

	// Click row 4 (first PR: header=0, filter=1, divider=2, colHeader=3, PR#101=4)
	cmd := v.OnMouse(tea.MouseClickMsg{X: 5, Y: 4, Button: tea.MouseLeft})
	if cmd == nil {
		t.Fatalf("expected click on PR #101 row to return a cmd")
	}
	msg := cmd()
	updated, _ := m.Update(msg)
	m = updated.(Model)
	if !m.expanded["acme/app#101"] {
		t.Fatalf("expected PR #101 to be expanded")
	}

	// Now expand PR #102 as well — both should remain expanded simultaneously.
	m, _ = m.toggleExpandByKey("acme/app#102")
	if !m.expanded["acme/app#101"] || !m.expanded["acme/app#102"] {
		t.Fatalf("expected both PR #101 and PR #102 to be expanded simultaneously, got %v", m.expanded)
	}

	// Verify [Open ↗] button is present and clickable in expanded view.
	v2 := m.View()
	foundOpen := false
	for y, line := range strings.Split(v2.Content, "\n") {
		if strings.Contains(line, "Open ↗") {
			c := v2.OnMouse(tea.MouseClickMsg{X: 5, Y: y, Button: tea.MouseLeft})
			if c != nil {
				if act, ok := c().(uiActionMsg); ok && act.kind == actionOpenURL && act.value == "https://github.com/acme/app/pull/101" {
					foundOpen = true
					break
				}
			}
		}
	}
	if !foundOpen {
		t.Fatalf("expected clickable [Open ↗] button for PR #101")
	}
}

func TestActionsRepoSelectorWhenNoRepoInQuery(t *testing.T) {
	m := newTestModel()
	m.query = "is:open author:@me"
	m.activeTab = TabActions
	m.selectedRepo = "acme/app"

	v := m.View()
	if !strings.Contains(v.Content, "Repo:") || !strings.Contains(v.Content, "acme/app") {
		t.Fatalf("expected Repo selector when query has no repo: qualifier, got:\n%s", v.Content)
	}
}

func TestFooterRelativeTimeAndClickRefresh(t *testing.T) {
	m := newTestModel()
	m.lastSync = time.Now().Add(-12 * time.Second)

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

	// Ctrl+C must quit even when filter input is focused.
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if cmd == nil {
		t.Fatalf("expected ctrl+c to return Quit cmd while filter is active")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatalf("expected tea.QuitMsg from ctrl+c, got %T", cmd())
	}

	// Ctrl+Z must suspend even when filter input is focused.
	_, cmd = m.Update(tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl})
	if cmd == nil {
		t.Fatalf("expected ctrl+z to return Suspend cmd")
	}
	if _, ok := cmd().(tea.SuspendMsg); !ok {
		t.Fatalf("expected tea.SuspendMsg from ctrl+z, got %T", cmd())
	}
}
