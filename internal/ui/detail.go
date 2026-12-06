package ui

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/mattn/go-runewidth"

	gh "github.com/jrmurray000/gh-watch/internal/github"
)

func renderDetailError(errMsg string, w int) []renderedLine {
	avail := max(8, w-2)
	lines := []renderedLine{
		{text: " " + styleRed.Render("✗ Error")},
	}
	for _, l := range wrapText(errMsg, avail) {
		lines = append(lines, renderedLine{text: " " + styleMuted.Render(l)})
	}
	return lines
}

func (m Model) renderDetailPane(w int) []renderedLine {
	if w < 12 {
		return nil
	}
	switch m.activeTab {
	case TabPRs:
		idx := m.tabs[TabPRs].selected
		if idx < 0 || idx >= len(m.prs) {
			if m.tabs[TabPRs].err != "" {
				return renderDetailError(m.tabs[TabPRs].err, w)
			}
			return []renderedLine{{text: styleMuted.Render(" Select a pull request to view details.")}}
		}
		return m.renderPRDetailPane(m.prs[idx], w)
	case TabIssues:
		idx := m.tabs[TabIssues].selected
		if idx < 0 || idx >= len(m.issues) {
			if m.tabs[TabIssues].err != "" {
				return renderDetailError(m.tabs[TabIssues].err, w)
			}
			return []renderedLine{{text: styleMuted.Render(" Select an issue to view details.")}}
		}
		return m.renderIssueDetailPane(m.issues[idx], w)
	case TabActions:
		idx := m.tabs[TabActions].selected
		if idx < 0 || idx >= len(m.actions) {
			if m.tabs[TabActions].err != "" {
				return renderDetailError(m.tabs[TabActions].err, w)
			}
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

	// Author, diff stats, comments, updated age (mergeability is summarized in the card below)
	var metaParts []string
	if pr.Draft {
		metaParts = append(metaParts, "DRAFT")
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
		lines = append(lines, renderedLine{text: " " + styleMuted.Render(ml)})
	}

	if pr.HeadRef != "" && pr.BaseRef != "" {
		branch := fmt.Sprintf("%s → %s", pr.HeadRef, pr.BaseRef)
		lines = append(lines, renderedLine{text: " " + styleMuted.Render(truncate(branch, avail))})
	}

	// Mergeability + Checks / Comments / Approvals summary card
	lines = append(lines, renderedLine{text: ""})
	lines = append(lines, m.renderPRMergeCard(pr, w)...)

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
		limit := min(len(bodyLines), 200)
		for _, bl := range bodyLines[:limit] {
			lines = append(lines, renderedLine{text: " " + styleMuted.Render(bl)})
		}
	}

	return lines
}

// renderPRMergeCard renders a GitHub-style mergeability summary header and a 3-column
// progress bar card for Checks, Comments, and Approvals.
func (m Model) renderPRMergeCard(pr gh.PullRequest, w int) []renderedLine {
	// Need at least 26 cols for a clean 3-column bordered card.
	innerW := w - 4 // " ╭" + innerW + "╮ "
	if innerW < 23 {
		statusGlyph, statusText, _ := m.prMergeabilitySummary(pr)
		return []renderedLine{{text: " " + statusGlyph + " " + truncateStyled(statusText, max(6, w-4))}}
	}

	// Distribute innerW across 3 columns separated by two "│" dividers.
	colsTotal := innerW - 2
	c1 := colsTotal / 3
	c2 := colsTotal / 3
	c3 := colsTotal - c1 - c2

	bdr := styleDivider.Render

	topBorder := " " + bdr("╭"+strings.Repeat("─", innerW)+"╮")
	midBorder := " " + bdr("├"+strings.Repeat("─", c1)+"┬"+strings.Repeat("─", c2)+"┬"+strings.Repeat("─", c3)+"┤")
	botBorder := " " + bdr("╰"+strings.Repeat("─", c1)+"┴"+strings.Repeat("─", c2)+"┴"+strings.Repeat("─", c3)+"╯")

	// Mergeability summary line (+ clickable green [Merge] button when ready)
	statusGlyph, statusText, ready := m.prMergeabilitySummary(pr)
	var summaryRegs []hitRegion
	var summaryContent string
	prKey := pr.Key()

	if ready {
		_, mergeLabel := m.mergeMethodForRepo(pr.Repo)
		var rightCtrl string
		var rightW int
		switch {
		case m.mergingKey == prKey:
			rightCtrl = throbberGlyph(m.spinnerFrame) + " " + styleMuted.Render("Merging…")
			rightW = lipgloss.Width(rightCtrl)
		case m.mergeArmedKey == prKey:
			// Place Cancel in Merge's exact right-hand slot so double-clicking Merge
			// lands on Cancel instead of accidentally confirming the merge.
			mergeW := lipgloss.Width(styleMergeBtn.Render(mergeLabel))
			confirmBtn := styleConfirmBtn.Render("Confirm?")
			cancelInner := padCenterStyled("✕", max(1, mergeW-2))
			cancelBtn := styleCancelBtn.Render(cancelInner)
			confirmW := lipgloss.Width(confirmBtn)
			cancelW := lipgloss.Width(cancelBtn)
			rightCtrl = confirmBtn + " " + cancelBtn
			rightW = confirmW + 1 + cancelW
			btnStartX := 2 + innerW - rightW - 1
			summaryRegs = append(summaryRegs,
				hitRegion{
					x0: btnStartX, x1: btnStartX + confirmW,
					action: uiActionMsg{kind: actionMergeConfirm, key: prKey},
				},
				hitRegion{
					x0: btnStartX + confirmW + 1, x1: btnStartX + rightW,
					action: uiActionMsg{kind: actionMergeCancel},
				},
			)
		default:
			mergeBtn := styleMergeBtn.Render(mergeLabel)
			rightW = lipgloss.Width(mergeBtn)
			rightCtrl = mergeBtn
			btnStartX := 2 + innerW - rightW - 1
			summaryRegs = append(summaryRegs, hitRegion{
				x0: btnStartX, x1: btnStartX + rightW,
				action: uiActionMsg{kind: actionMergeArm, key: prKey},
			})
		}

		leftAvail := max(4, innerW-rightW-5)
		leftPart := " " + statusGlyph + " " + truncateStyled(statusText, leftAvail)
		lw := lipgloss.Width(leftPart)
		gap := max(1, innerW-lw-rightW-1)
		summaryContent = leftPart + strings.Repeat(" ", gap) + rightCtrl + " "
	} else {
		summaryContent = " " + statusGlyph + " " + truncateStyled(statusText, max(4, innerW-4))
	}
	summaryLine := " " + bdr("│") + padStyledToWidth(summaryContent, innerW) + bdr("│")

	// Column 1: Checks
	passed, total, pending, failed := pr.CheckCounts()
	checksCount := ""
	if total > 0 {
		checksCount = fmt.Sprintf("%d/%d", passed, total)
	}
	checksLbl := formatCardLabel("Checks", checksCount, c1)
	checksBar := renderChecksBar(passed, pending, failed, total, max(2, c1-2))

	// Column 2: Comments (resolved/total review threads when present)
	commentsCount := fmt.Sprintf("%d", pr.Comments+pr.ReviewComments)
	if pr.ReviewThreadsTotal > 0 {
		commentsCount = fmt.Sprintf("%d/%d", pr.ReviewThreadsResolved, pr.ReviewThreadsTotal)
	}
	commentsLbl := formatCardLabel("Comments", commentsCount, c2)
	commentsBar := renderCommentsBar(pr, max(2, c2-2))

	// Column 3: Approvals
	approvals := 0
	changesReq := 0
	for _, r := range pr.Reviews {
		switch r.State {
		case "APPROVED":
			approvals++
		case "CHANGES_REQUESTED":
			changesReq++
		}
	}
	apprTitle := "Approvals"
	if c3 < 11 {
		apprTitle = "Appr"
	}
	apprLbl := formatCardLabel(apprTitle, fmt.Sprintf("%d", approvals), c3)
	apprBar := renderApprovalsBar(approvals, changesReq, max(2, c3-2))

	labelRow := " " + bdr("│") +
		padStyledToWidth(checksLbl, c1) + bdr("│") +
		padStyledToWidth(commentsLbl, c2) + bdr("│") +
		padStyledToWidth(apprLbl, c3) + bdr("│")

	barRow := " " + bdr("│") +
		" " + checksBar + " " + bdr("│") +
		" " + commentsBar + " " + bdr("│") +
		" " + apprBar + " " + bdr("│")

	return []renderedLine{
		{text: topBorder},
		{text: summaryLine, regions: summaryRegs},
		{text: midBorder},
		{text: labelRow},
		{text: barRow},
		{text: botBorder},
	}
}

func (m Model) prMergeabilitySummary(pr gh.PullRequest) (string, string, bool) {
	if m.mergedKeys[pr.Key()] {
		return styleGreen.Render("✓"), styleGreen.Render("Merged"), false
	}
	if strings.EqualFold(pr.State, "closed") {
		return styleMuted.Render("✓"), styleMuted.Render("Closed"), false
	}
	if pr.Draft {
		return styleMuted.Render("○"), styleMuted.Render("Draft pull request"), false
	}
	if pr.MergeableState == "dirty" {
		return styleRed.Render("✗"), styleRed.Render("Merge conflicts"), false
	}
	if pr.ReviewState() == gh.ReviewChangesRequested {
		return styleRed.Render("!"), styleRed.Render("Changes requested"), false
	}
	if pr.CIState() == gh.CIFailure || pr.MergeableState == "unstable" {
		return styleRed.Render("✗"), styleRed.Render("Checks failing"), false
	}
	if pr.CIState() == gh.CIPending {
		return throbberGlyph(m.spinnerFrame), styleYellow.Render("Checks running"), false
	}
	if pr.CIState() == gh.CIQueued {
		return styleYellow.Render("○"), styleYellow.Render("Checks queued"), false
	}
	switch pr.MergeableState {
	case "clean", "has_hooks":
		return styleGreen.Render("✓"), styleBold.Render("Ready to merge"), true
	case "behind":
		return styleYellow.Render("○"), styleYellow.Render("Branch out of date"), false
	case "blocked":
		return styleYellow.Render("○"), styleYellow.Render("Merge blocked"), false
	default:
		// "" or "unknown": GitHub is still computing mergeability in the background.
		return throbberGlyph(m.spinnerFrame), styleMuted.Render("Checking mergeability…"), false
	}
}

func formatCardLabel(title, count string, colW int) string {
	avail := max(2, colW-2)
	if count == "" || runewidth.StringWidth(title)+1+runewidth.StringWidth(count) > avail {
		return " " + styleBold.Render(truncate(title, avail))
	}
	gap := avail - runewidth.StringWidth(title) - runewidth.StringWidth(count)
	return " " + styleBold.Render(title) + strings.Repeat(" ", gap) + styleMuted.Render(count)
}

func renderChecksBar(passed, pending, failed, total, barW int) string {
	if total <= 0 {
		return styleDivider.Render(strings.Repeat("─", barW))
	}
	passW := (passed * barW) / total
	failW := (failed * barW) / total
	pendW := (pending * barW) / total
	if passed > 0 && passW == 0 {
		passW = 1
	}
	if failed > 0 && failW == 0 {
		failW = 1
	}
	if pending > 0 && pendW == 0 {
		pendW = 1
	}
	for passW+failW+pendW > barW {
		if pendW > 0 {
			pendW--
		} else if passW > 0 {
			passW--
		} else if failW > 0 {
			failW--
		}
	}
	remW := max(0, barW-passW-failW-pendW)
	return styleGreen.Render(strings.Repeat("━", passW)) +
		styleYellow.Render(strings.Repeat("━", pendW)) +
		styleRed.Render(strings.Repeat("━", failW)) +
		styleDivider.Render(strings.Repeat("─", remW))
}

func renderCommentsBar(pr gh.PullRequest, barW int) string {
	// When we have review thread resolution data, render resolved (green) vs unresolved (yellow/amber).
	if pr.ReviewThreadsTotal > 0 {
		if pr.ReviewThreadsUnresolved == 0 {
			return styleGreen.Render(strings.Repeat("━", barW))
		}
		resW := (pr.ReviewThreadsResolved * barW) / pr.ReviewThreadsTotal
		unresW := (pr.ReviewThreadsUnresolved * barW) / pr.ReviewThreadsTotal
		if pr.ReviewThreadsResolved > 0 && resW == 0 {
			resW = 1
		}
		if pr.ReviewThreadsUnresolved > 0 && unresW == 0 {
			unresW = 1
		}
		for resW+unresW > barW {
			if resW > 0 {
				resW--
			} else if unresW > 0 {
				unresW--
			}
		}
		remW := max(0, barW-resW-unresW)
		return styleGreen.Render(strings.Repeat("━", resW)) +
			styleYellow.Render(strings.Repeat("━", unresW)) +
			styleDivider.Render(strings.Repeat("─", remW))
	}

	// Fallback when no inline review threads exist.
	totalComments := pr.Comments + pr.ReviewComments
	if totalComments == 0 {
		return styleGreen.Render(strings.Repeat("━", barW))
	}
	if pr.ReviewState() == gh.ReviewChangesRequested {
		return styleYellow.Render(strings.Repeat("━", barW))
	}
	return styleGreen.Render(strings.Repeat("━", barW))
}

func renderApprovalsBar(approvals, changesReq, barW int) string {
	if changesReq > 0 {
		return styleRed.Render(strings.Repeat("━", barW))
	}
	if approvals > 0 {
		return styleGreen.Render(strings.Repeat("━", barW))
	}
	return styleDivider.Render(strings.Repeat("─", barW))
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
		limit := min(len(bodyLines), 400)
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
	if run.IsCompleted() {
		if d := formatDuration(run.StartedAt(), run.UpdatedAt); d != "" {
			metaParts = append(metaParts, d)
		}
	} else if run.AggregateStatus() == gh.CIPending {
		if d := formatDuration(run.StartedAt(), time.Time{}); d != "" {
			metaParts = append(metaParts, d)
		}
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
		var dur string
		if !job.CompletedAt.IsZero() {
			dur = formatDuration(job.StartedAt, job.CompletedAt)
		} else if job.AggregateStatus() == gh.CIPending {
			dur = formatDuration(job.StartedAt, time.Time{})
		}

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

		// Show all steps (including completed ones) for failing, active, or small-job runs.
		showSteps := job.AggregateStatus() == gh.CIFailure || job.AggregateStatus().IsActive() || len(run.Jobs) <= 2
		if showSteps && len(job.Steps) > 0 {
			for _, st := range job.Steps {
				stStatus := st.AggregateStatus()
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
