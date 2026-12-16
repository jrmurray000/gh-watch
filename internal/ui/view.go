package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jrmurray000/gh-watch/internal/config"
)

type renderedLine struct {
	text    string
	regions []hitRegion // y will be filled in once placed on screen
}

// View renders the responsive master-detail TUI (left/right when wide, top/bottom when narrow)
// using layoutMetrics as the single source of truth for split dimensions and mouse hitboxes.
func (m Model) View() tea.View {
	lm := m.layoutMetrics()
	w := lm.width
	h := lm.height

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

	// Row 0: Tab bar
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
	if m.activeTab == TabActions && len(m.queryRepos) == 0 {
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

	// Top divider
	pushLine(styleDivider.Render(strings.Repeat("─", w)))

	splitDivStyle := styleDivider
	if m.focusDetail {
		splitDivStyle = styleAccent
	}

	if lm.wide {
		masterLines := m.buildMasterBlock(lm.masterW, lm.masterH)
		detailLines := m.buildDetailBlock(lm.detailW, lm.detailH)
		sep := splitDivStyle.Render("│")

		for i := 0; i < lm.bodyHeight; i++ {
			ml := masterLines[i]
			dl := detailLines[i]

			leftStr := padStyledToWidth(ml.text, lm.masterW)
			rightStr := padStyledToWidth(dl.text, lm.detailW)

			var combinedRegs []hitRegion
			combinedRegs = append(combinedRegs, ml.regions...)
			for _, dr := range dl.regions {
				dr.x0 += lm.masterW + 1
				dr.x1 += lm.masterW + 1
				combinedRegs = append(combinedRegs, dr)
			}
			pushLine(leftStr+sep+rightStr, combinedRegs...)
		}
	} else {
		for _, ml := range m.buildMasterBlock(lm.masterW, lm.masterH) {
			pushLine(ml.text, ml.regions...)
		}
		pushLine(splitDivStyle.Render(strings.Repeat("─", w)))
		for _, dl := range m.buildDetailBlock(lm.detailW, lm.detailH) {
			pushLine(dl.text, dl.regions...)
		}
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
	v.OnMouse = makeMouseHandler(regions, lm.detailRect)
	v.WindowTitle = "gh-watch"
	return v
}

func (m Model) buildMasterBlock(w, h int) []renderedLine {
	if h <= 0 {
		return nil
	}
	out := make([]renderedLine, 0, h)
	out = append(out, renderedLine{text: m.renderColumnHeader(w)})

	listH := h - 1
	if listH <= 0 {
		return out
	}

	rows := m.renderMasterList(w)
	maxScroll := max(0, len(rows)-listH)
	scroll := m.tabs[m.activeTab].scroll
	if scroll > maxScroll {
		scroll = maxScroll
	}
	if scroll < 0 {
		scroll = 0
	}
	sel := m.tabs[m.activeTab].selected
	if sel >= scroll+listH {
		scroll = min(maxScroll, sel-listH+1)
	}

	end := min(len(rows), scroll+listH)
	for i := scroll; i < end; i++ {
		out = append(out, rows[i])
	}
	for len(out) < h {
		out = append(out, renderedLine{text: ""})
	}
	return out
}

func (m Model) buildDetailBlock(w, h int) []renderedLine {
	if h <= 0 {
		return nil
	}
	all := m.renderDetailPane(w)
	maxScroll := max(0, len(all)-h)
	scroll := m.detailScroll
	if scroll > maxScroll {
		scroll = maxScroll
	}
	if scroll < 0 {
		scroll = 0
	}

	out := make([]renderedLine, 0, h)
	end := min(len(all), scroll+h)
	for i := scroll; i < end; i++ {
		out = append(out, all[i])
	}
	for len(out) < h {
		out = append(out, renderedLine{text: ""})
	}
	return out
}

func padStyledToWidth(s string, w int) string {
	sw := lipgloss.Width(s)
	if sw < w {
		return s + strings.Repeat(" ", w-sw)
	}
	return s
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
		lbl := td.label
		if td.tab != m.activeTab && m.tabs[td.tab].err != "" {
			lbl += "!"
		}
		var rendered string
		if td.tab == m.activeTab {
			rendered = styleTabActive.Render(lbl)
		} else {
			rendered = styleTabInactive.Render(lbl)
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
	inputAvail := max(6, w-presetW-3)

	var left string
	if m.filterActive {
		left = styleFilterFocus.Render("/") + " " + m.filterInput.View()
	} else {
		qText := truncate(m.query, inputAvail)
		left = styleAccent.Render("⌕") + " " + styleFilterBar.Render(qText)
	}

	leftW := lipgloss.Width(left)
	pad := max(1, w-leftW-presetW)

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
		iconColW = 2
		ageColW  = 5
		durColW  = 7
	)
	ic := m.icons
	iconCell := func(glyph string) string {
		return styleColHeader.Render(glyph) + ic.trail
	}
	switch m.activeTab {
	case TabPRs:
		showAge := w >= 52
		rightW := 0
		if showAge {
			rightW = ageColW
		}
		leftW := 1 + iconColW*3 + 1
		titleW := max(6, w-leftW-rightW)
		line := " " +
			iconCell(ic.review) +
			iconCell(ic.checks) +
			iconCell(ic.conflict) +
			" " +
			styleColHeader.Render(padRight("Title", titleW))
		if showAge {
			line += padLeftStyled(styleColHeader.Render(ic.updated)+ic.trail, ageColW)
		}
		return line
	case TabIssues:
		leftW := 1 + iconColW + 1
		titleW := max(6, w-leftW-ageColW)
		return " " +
			iconCell(ic.issue) +
			" " +
			styleColHeader.Render(padRight("Title", titleW)) +
			padLeftStyled(styleColHeader.Render(ic.updated)+ic.trail, ageColW)
	case TabActions:
		leftW := 1 + iconColW + 1
		titleW := max(6, w-leftW-durColW)
		return " " +
			iconCell(ic.checks) +
			" " +
			styleColHeader.Render(padRight("Workflow", titleW)) +
			padLeftStyled(styleColHeader.Render(ic.updated)+ic.trail, durColW)
	default:
		return ""
	}
}

func (m Model) renderFooter(w int) (string, []hitRegion) {
	st := m.tabs[m.activeTab]
	if st.err != "" {
		errText := styleRed.Render(" ✗ " + truncate(st.err, max(8, w-4)))
		return errText, []hitRegion{{x0: 0, x1: w, action: uiActionMsg{kind: actionRefresh}}}
	}
	if m.statusNotice != "" {
		notice := styleGreen.Render(" " + truncate(m.statusNotice, max(8, w-2)))
		return notice, []hitRegion{{x0: 0, x1: w, action: uiActionMsg{kind: actionRefresh}}}
	}

	var left string
	var syncPlain string
	if st.loading {
		syncPlain = "syncing"
		left = " " + throbberGlyph(m.spinnerFrame) + styleMuted.Render(" syncing")
	} else {
		syncPlain = "↻ syncing"
		if !st.lastSync.IsZero() {
			syncPlain = "↻ " + formatAge(st.lastSync) + " ago"
		}
		left = styleMuted.Render(" " + syncPlain)
	}

	quota := fmt.Sprintf("API %d", m.rateLimit.CoreRemaining)
	quotaStyle := styleMuted
	if m.rateLimit.CoreLimit > 0 && m.rateLimit.CoreRemaining < 200 {
		quotaStyle = styleYellow
	}

	right := quotaStyle.Render(quota + " ")
	lw := lipgloss.Width(left)
	rw := lipgloss.Width(right)

	var line string
	if lw+rw+1 <= w {
		line = left + strings.Repeat(" ", w-lw-rw) + right
	} else {
		line = truncate(syncPlain, w)
	}

	return line, []hitRegion{{
		x0: 0, x1: lw + 1,
		action: uiActionMsg{kind: actionRefresh},
	}}
}

func truncateStyled(s string, maxW int) string {
	if lipgloss.Width(s) <= maxW {
		return s
	}
	return styleMuted.Render(truncate(ansi.Strip(s), maxW))
}
