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
	actionSelectItem
	actionOpenURL
	actionRefresh
	actionScrollMaster
	actionScrollDetail
	actionMergeArm
	actionMergeConfirm
	actionMergeCancel
	actionFocusDetail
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

// paneRect defines a rectangular terminal area [x0, x1) x [y0, y1) for wheel routing.
type paneRect struct {
	x0, y0, x1, y1 int
}

func (r paneRect) contains(x, y int) bool {
	return x >= r.x0 && x < r.x1 && y >= r.y0 && y < r.y1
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

func makeMouseHandler(regions []hitRegion, detailRect paneRect) func(tea.MouseMsg) tea.Cmd {
	return func(msg tea.MouseMsg) tea.Cmd {
		switch m := msg.(type) {
		case tea.MouseClickMsg:
			if m.Button != tea.MouseLeft {
				return nil
			}
			if act, ok := hitTest(regions, m.X, m.Y); ok {
				return func() tea.Msg { return act }
			}
			if detailRect.contains(m.X, m.Y) {
				return func() tea.Msg { return uiActionMsg{kind: actionFocusDetail} }
			}
		case tea.MouseWheelMsg:
			delta := 0
			if m.Button == tea.MouseWheelUp {
				delta = -3
			} else if m.Button == tea.MouseWheelDown {
				delta = 3
			}
			if delta == 0 {
				return nil
			}
			kind := actionScrollMaster
			if detailRect.contains(m.X, m.Y) {
				kind = actionScrollDetail
			}
			return func() tea.Msg {
				return uiActionMsg{kind: kind, index: delta}
			}
		}
		return nil
	}
}
