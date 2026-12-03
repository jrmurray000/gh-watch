package ui

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/mattn/go-runewidth"

	gh "github.com/jrmurray000/gh-watch/internal/github"
)

func (m Model) renderDetailPane(w int) []renderedLine {
	if w < 12 {
		return nil
	}
	switch m.activeTab {
	case TabPRs:
		idx := m.selectedIdx[TabPRs]
		if idx < 0 || idx >= len(m.prs) {
			return []renderedLine{{text: styleMuted.Render(" Select a pull request to view details.")}}
		}
		return m.renderPRDetailPane(m.prs[idx], w)
	case TabIssues:
		idx := m.selectedIdx[TabIssues]
		if idx < 0 || idx >= len(m.issues) {
			return []renderedLine{{text: styleMuted.Render(" Select an issue to view details.")}}
		}
		return m.renderIssueDetailPane(m.issues[idx], w)
	case TabActions:
		idx := m.selectedIdx[TabActions]
		if idx < 0 || idx >= len(m.actions) {
			return []renderedLine{{text: styleMuted.Render(" Select a workflow run to view details.")}}
		}
		return m.renderActionDetailPane(m.actions[idx], w)
	default:
		return nil
	}
}

// renderDetailTopRow renders a left identifier and a right-aligned clickable [Open ↗] button.
func renderDetailTopRow(leftLabel, url string, w int) renderedLine {
	btn := styleOpenBtn.Render("Open ↗")
	btnW := lipgloss.Width(btn)
	avail := max(4, w-btnW-3)
	left := " " + styleMuted.Render(truncate(leftLabel, avail))
	lw := lipgloss.Width(left)
	pad := max(1, w-lw-btnW-1)
	line := left + strings.Repeat(" ", pad) + btn
	var regs []hitRegion
	if url != "" {
		regs = append(regs, hitRegion{
			x0: lw + pad, x1: lw + pad + btnW,
			action: uiActionMsg{kind: actionOpenURL, value: url},
		})
	}
	return renderedLine{text: line, regions: regs}
}

func (m Model) renderPRDetailPane(pr gh.PullRequest, w int) []renderedLine {
	var lines []renderedLine
	avail := max(8, w-2)

	// Header: repo#num + [Open ↗]
	idLabel := fmt.Sprintf("#%d", pr.Number)
	if pr.Repo != "" {
		idLabel = fmt.Sprintf("%s#%d", pr.Repo, pr.Number)
	}
	lines = append(lines, renderDetailTopRow(idLabel, pr.HTMLURL, w))

	// Full wrapped title
	for _, tl := range wrapText(pr.Title, avail) {
		lines = append(lines, renderedLine{text: " " + styleBold.Render(tl)})
	}

	// Author, branch, diff stats, state badges
	var metaParts []string
	if pr.Draft {
		metaParts = append(metaParts, "DRAFT")
	}
	if pr.MergeableState == "dirty" {
		metaParts = append(metaParts, "CONFLICT")
	} else if pr.MergeableState != "" && pr.MergeableState != "unknown" {
		metaParts = append(metaParts, pr.MergeableState)
	}
	if pr.Author != "" {
		metaParts = append(metaParts, "@"+pr.Author)
	}
	if pr.Enriched {
		metaParts = append(metaParts, fmt.Sprintf("+%d -%d", pr.Additions, pr.Deletions))
	}
	if pr.Comments > 0 {
		metaParts = append(metaParts, fmt.Sprintf("%d cmts", pr.Comments))
	}
	metaParts = append(metaParts, "upd "+formatAge(pr.UpdatedAt))
	for _, ml := range wrapText(strings.Join(metaParts, " • "), avail) {
		st := styleMuted
		if strings.Contains(ml, "CONFLICT") {
			st = styleBadgeWarn
		}
		lines = append(lines, renderedLine{text: " " + st.Render(ml)})
	}

	if pr.HeadRef != "" && pr.BaseRef != "" {
		branch := fmt.Sprintf("%s → %s", pr.HeadRef, pr.BaseRef)
		lines = append(lines, renderedLine{text: " " + styleMuted.Render(truncate(branch, avail))})
	}

	// Reviews section
	lines = append(lines, renderedLine{text: ""})
	lines = append(lines, renderedLine{text: " " + styleDetailSection.Render("Reviews")})
	if len(pr.Reviews) == 0 {
		lines = append(lines, renderedLine{text: "  " + styleMuted.Render("No reviews yet")})
	} else {
		var revParts []string
		for _, rv := range pr.Reviews {
			switch rv.State {
			case "APPROVED":
				revParts = append(revParts, styleGreen.Render("✓")+" @"+rv.Author)
			case "CHANGES_REQUESTED":
				revParts = append(revParts, styleRed.Render("!")+" @"+rv.Author)
			default:
				revParts = append(revParts, styleMuted.Render("○")+" @"+rv.Author)
			}
		}
		lines = append(lines, renderedLine{text: "  " + truncateStyled(strings.Join(revParts, "  "), max(6, avail-1))})
	}

	// Checks / Actions section
	lines = append(lines, renderedLine{text: ""})
	passed, total, pending, failed := pr.CheckCounts()
	checkHdr := "Checks"
	if total > 0 {
		checkHdr = fmt.Sprintf("Checks (%d/%d", passed, total)
		if failed > 0 {
			checkHdr += fmt.Sprintf(", %d fail", failed)
		}
		if pending > 0 {
			checkHdr += fmt.Sprintf(", %d run", pending)
		}
		checkHdr += ")"
	}
	lines = append(lines, renderedLine{text: " " + styleDetailSection.Render(truncate(checkHdr, avail))})

	if !pr.Enriched {
		lines = append(lines, renderedLine{text: "  " + throbberGlyph(m.spinnerFrame) + styleMuted.Render(" Loading checks…")})
	} else if total == 0 {
		lines = append(lines, renderedLine{text: "  " + styleMuted.Render("No checks reported")})
	} else {
		for _, ck := range pr.Checks {
			g := m.ciGlyph(ck.AggregateStatus())
			dur := ""
			if !ck.StartedAt.IsZero() {
				dur = formatDuration(ck.StartedAt, ck.UpdatedAt)
			}
			nameW := max(6, avail-4-runewidth.StringWidth(dur))
			row := "  " + g + " " + styleText.Render(padRight(ck.Name, nameW))
			if dur != "" {
				row += " " + styleMuted.Render(dur)
			}
			var regs []hitRegion
			if ck.HTMLURL != "" {
				regs = append(regs, hitRegion{
					x0: 0, x1: w,
					action: uiActionMsg{kind: actionOpenURL, value: ck.HTMLURL},
				})
			}
			lines = append(lines, renderedLine{text: row, regions: regs})
		}
	}

	// Optional PR description
	if bodyLines := wrapText(pr.Body, avail); len(bodyLines) > 0 {
		lines = append(lines, renderedLine{text: ""})
		lines = append(lines, renderedLine{text: " " + styleDetailSection.Render("Description")})
		limit := min(len(bodyLines), 24)
		for _, bl := range bodyLines[:limit] {
			lines = append(lines, renderedLine{text: " " + styleMuted.Render(bl)})
		}
	}

	return lines
}

func (m Model) renderIssueDetailPane(is gh.Issue, w int) []renderedLine {
	var lines []renderedLine
	avail := max(8, w-2)

	idLabel := fmt.Sprintf("#%d", is.Number)
	if is.Repo != "" {
		idLabel = fmt.Sprintf("%s#%d", is.Repo, is.Number)
	}
	lines = append(lines, renderDetailTopRow(idLabel, is.HTMLURL, w))

	// Full wrapped title
	for _, tl := range wrapText(is.Title, avail) {
		lines = append(lines, renderedLine{text: " " + styleBold.Render(tl)})
	}

	// State + author + timestamps + comments
	stateStr := styleGreen.Render("● open")
	if is.State == "closed" {
		stateStr = styleMuted.Render("✓ closed")
	}
	meta := fmt.Sprintf("@%s • %d cmts • upd %s", is.Author, is.Comments, formatAge(is.UpdatedAt))
	if !is.CreatedAt.IsZero() {
		meta += " • new " + formatAge(is.CreatedAt)
	}
	lines = append(lines, renderedLine{text: " " + stateStr + " " + styleMuted.Render(truncate(meta, max(6, avail-8)))})

	if len(is.Labels) > 0 {
		for _, ll := range wrapText("Labels: "+strings.Join(is.Labels, ", "), avail) {
			lines = append(lines, renderedLine{text: " " + styleAccent.Render(ll)})
		}
	}
	if len(is.Assignees) > 0 {
		for _, al := range wrapText("Assignees: @"+strings.Join(is.Assignees, ", @"), avail) {
			lines = append(lines, renderedLine{text: " " + styleMuted.Render(al)})
		}
	}
	if is.Milestone != "" {
		lines = append(lines, renderedLine{text: " " + styleMuted.Render(truncate("Milestone: "+is.Milestone, avail))})
	}

	// Description (full wrapped issue body)
	lines = append(lines, renderedLine{text: ""})
	lines = append(lines, renderedLine{text: " " + styleDetailSection.Render("Description")})
	bodyLines := wrapText(is.Body, avail)
	if len(bodyLines) == 0 {
		lines = append(lines, renderedLine{text: " " + styleMuted.Render("(No description provided)")})
	} else {
		limit := min(len(bodyLines), 60)
		for _, bl := range bodyLines[:limit] {
			lines = append(lines, renderedLine{text: " " + styleText.Render(bl)})
		}
	}

	return lines
}

func (m Model) renderActionDetailPane(run gh.WorkflowRun, w int) []renderedLine {
	var lines []renderedLine
	avail := max(8, w-2)

	idLabel := fmt.Sprintf("Run #%d", run.RunNumber)
	if run.RunAttempt > 1 {
		idLabel += fmt.Sprintf(" (try %d)", run.RunAttempt)
	}
	if run.Repo != "" {
		idLabel = shortRepo(run.Repo) + " • " + idLabel
	}
	lines = append(lines, renderDetailTopRow(idLabel, run.HTMLURL, w))

	// Workflow name + display title
	lines = append(lines, renderedLine{text: " " + styleBold.Render(truncate(run.Name, avail))})
	if run.DisplayTitle != "" && run.DisplayTitle != run.Name {
		for _, tl := range wrapText(run.DisplayTitle, avail) {
			lines = append(lines, renderedLine{text: " " + styleText.Render(tl)})
		}
	}

	// Metadata: status, branch, event, actor, duration
	statusLabel := run.Status
	if run.Conclusion != "" {
		statusLabel = run.Conclusion
	}
	var metaParts []string
	metaParts = append(metaParts, statusLabel)
	if run.HeadBranch != "" {
		metaParts = append(metaParts, run.HeadBranch)
	}
	if run.Event != "" {
		metaParts = append(metaParts, run.Event)
	}
	if run.Actor != "" {
		metaParts = append(metaParts, "@"+run.Actor)
	}
	if run.AggregateStatus() == gh.CIPending {
		metaParts = append(metaParts, formatDuration(run.CreatedAt, time.Time{}))
	} else if !run.CreatedAt.IsZero() && !run.UpdatedAt.IsZero() {
		metaParts = append(metaParts, formatDuration(run.CreatedAt, run.UpdatedAt))
	}
	for _, ml := range wrapText(strings.Join(metaParts, " • "), avail) {
		lines = append(lines, renderedLine{text: " " + styleMuted.Render(ml)})
	}

	// Jobs & Steps
	lines = append(lines, renderedLine{text: ""})
	jobsHdr := "Jobs"
	if run.JobsLoaded {
		jobsHdr = fmt.Sprintf("Jobs (%d)", len(run.Jobs))
	}
	lines = append(lines, renderedLine{text: " " + styleDetailSection.Render(jobsHdr)})

	if !run.JobsLoaded {
		lines = append(lines, renderedLine{text: "  " + throbberGlyph(m.spinnerFrame) + styleMuted.Render(" Loading jobs & steps…")})
		return lines
	}
	if len(run.Jobs) == 0 {
		lines = append(lines, renderedLine{text: "  " + styleMuted.Render("No jobs recorded")})
		return lines
	}

	for _, job := range run.Jobs {
		g := m.ciGlyph(job.AggregateStatus())
		dur := formatDuration(job.StartedAt, job.CompletedAt)

		stepSummary := ""
		if len(job.Steps) > 0 {
			done := 0
			for _, s := range job.Steps {
				if s.Status == "completed" {
					done++
				}
			}
			stepSummary = fmt.Sprintf("%d/%d", done, len(job.Steps))
		}

		rightMeta := strings.TrimSpace(stepSummary + " " + dur)
		nameMax := max(6, avail-4-runewidth.StringWidth(rightMeta))
		row := "  " + g + " " + styleBold.Render(padRight(job.Name, nameMax))
		if rightMeta != "" {
			row += " " + styleMuted.Render(rightMeta)
		}
		var regs []hitRegion
		if job.HTMLURL != "" {
			regs = append(regs, hitRegion{
				x0: 0, x1: w,
				action: uiActionMsg{kind: actionOpenURL, value: job.HTMLURL},
			})
		}
		lines = append(lines, renderedLine{text: row, regions: regs})

		// Show step-level details for failing or active jobs (and for all jobs when there are <= 2 jobs).
		showSteps := job.AggregateStatus() == gh.CIFailure || job.AggregateStatus() == gh.CIPending || len(run.Jobs) <= 2
		if showSteps && len(job.Steps) > 0 {
			for _, st := range job.Steps {
				stStatus := st.AggregateStatus()
				// For passing jobs when showing all, keep it concise; always show failing & active steps.
				if job.AggregateStatus() == gh.CIFailure && stStatus == gh.CISuccess {
					continue
				}
				if job.AggregateStatus() == gh.CIPending && stStatus == gh.CISuccess {
					continue
				}
				sg := m.ciGlyph(stStatus)
				sName := truncate(st.Name, max(6, avail-6))
				sStyle := styleMuted
				if stStatus == gh.CIFailure {
					sStyle = styleRed
				} else if stStatus == gh.CIPending {
					sStyle = styleText
				}
				lines = append(lines, renderedLine{
					text: "    " + sg + " " + sStyle.Render(sName),
				})
			}
		}
	}

	return lines
}
