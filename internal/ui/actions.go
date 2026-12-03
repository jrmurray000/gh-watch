package ui

import tea "charm.land/bubbletea/v2"

type actionKind int

const (
	actionNone actionKind = iota
	actionSwitchTab
	actionFocusFilter
	actionTogglePresetMenu
	actionSelectPreset
	actionToggleRepoMenu
	actionSelectRepo
	actionToggleExpand
	actionOpenURL
	actionRefresh
)

type uiActionMsg struct {
	kind  actionKind
	tab   Tab
	index int
	key   string
	value string
}

// hitRegion maps a horizontal span [x0, x1) on terminal row y to a click action.
type hitRegion struct {
	y      int
	x0, x1 int
	action uiActionMsg
}

// hitTest searches regions in reverse order so specific buttons (e.g. [Open ↗])
// take precedence over full-row targets.
func hitTest(regions []hitRegion, x, y int) (uiActionMsg, bool) {
	for i := len(regions) - 1; i >= 0; i-- {
		r := regions[i]
		if r.y == y && x >= r.x0 && x < r.x1 {
			return r.action, true
		}
	}
	return uiActionMsg{}, false
}

func makeMouseHandler(regions []hitRegion) func(tea.MouseMsg) tea.Cmd {
	return func(msg tea.MouseMsg) tea.Cmd {
		switch m := msg.(type) {
		case tea.MouseClickMsg:
			if m.Button != tea.MouseLeft {
				return nil
			}
			if act, ok := hitTest(regions, m.X, m.Y); ok {
				return func() tea.Msg { return act }
			}
		}
		return nil
	}
}
