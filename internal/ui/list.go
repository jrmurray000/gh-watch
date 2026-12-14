package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/mattn/go-runewidth"

	gh "github.com/jrmurray000/gh-watch/internal/github"
)

func (m Model) renderMasterList(w int) []renderedLine {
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

func renderListError(errMsg string, w int) []renderedLine {
	avail := max(8, w-3)
	wrapped := wrapText(errMsg, avail)
	if len(wrapped) == 0 {
		return []renderedLine{{text: styleRed.Render(" ✗ " + truncate(errMsg, avail))}}
	}
	lines := make([]renderedLine, 0, len(wrapped))
	for i, l := range wrapped {
		prefix := "   "
		if i == 0 {
			prefix = " ✗ "
		}
		lines = append(lines, renderedLine{text: styleRed.Render(prefix + l)})
	}
	return lines
}

func (m Model) renderPRList(w int) []renderedLine {
	if len(m.prs) == 0 {
		if m.tabs[TabPRs].loading {
			return []renderedLine{{text: " " + throbberGlyph(m.spinnerFrame) + styleMuted.Render(truncate(" Loading pull requests…", w-3))}}
		}
		if m.tabs[TabPRs].err != "" {
			return renderListError(m.tabs[TabPRs].err, w)
		}
		return []renderedLine{{text: styleMuted.Render(" " + truncate("No pull requests match filter.", w-1))}}
	}

	const (
		iconColW = 2
		ageColW  = 5
	)
	showAge := w >= 52
	rightW := 0
	if showAge {
		rightW = ageColW
	}
	leftW := 1 + iconColW*3 + 1
	titleColW := max(6, w-leftW-rightW)

	crossRepo := len(m.queryRepos) != 1
	var lines []renderedLine
	for i, pr := range m.prs {
		isSel := i == m.tabs[TabPRs].selected

		revGlyph := m.prReviewGlyph(pr)
		ciGlyph := m.prCIGlyph(pr)
		conflictGlyph := m.prConflictGlyph(pr)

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
		if isSel {
			titleStyle = styleSelTitle
		}

		rowText := " " +
			padStyledToWidth(revGlyph, iconColW) +
			padStyledToWidth(ciGlyph, iconColW) +
			padStyledToWidth(conflictGlyph, iconColW) +
			" " +
			styleMuted.Render(prefix) +
			titleStyle.Render(title)
		if showAge {
			rowText += padLeftStyled(styleMuted.Render(formatAge(pr.UpdatedAt))+" ", ageColW)
		}
		if isSel {
			rowText = highlightRow(rowText, w)
		}

		lines = append(lines, renderedLine{
			text: rowText,
			regions: []hitRegion{{
				x0: 0, x1: w,
				action: uiActionMsg{kind: actionSelectItem, index: i, key: pr.Key()},
			}},
		})
	}
	return lines
}

func (m Model) renderIssueList(w int) []renderedLine {
	if len(m.issues) == 0 {
		if m.tabs[TabIssues].loading {
			return []renderedLine{{text: " " + throbberGlyph(m.spinnerFrame) + styleMuted.Render(truncate(" Loading issues…", w-3))}}
		}
		if m.tabs[TabIssues].err != "" {
			return renderListError(m.tabs[TabIssues].err, w)
		}
		return []renderedLine{{text: styleMuted.Render(" " + truncate("No issues match filter.", w-1))}}
	}

	const (
		iconColW = 2
		ageColW  = 5
	)
	leftW := 1 + iconColW + 1
	titleColW := max(6, w-leftW-ageColW)

	crossRepo := len(m.queryRepos) != 1
	var lines []renderedLine
	for i, is := range m.issues {
		isSel := i == m.tabs[TabIssues].selected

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

		titleStyle := styleText
		if isSel {
			titleStyle = styleSelTitle
		}
		rowText := " " +
			padStyledToWidth(glyph, iconColW) +
			" " +
			styleMuted.Render(prefix) +
			titleStyle.Render(title) +
			padLeftStyled(styleMuted.Render(formatAge(is.UpdatedAt))+" ", ageColW)
		if isSel {
			rowText = highlightRow(rowText, w)
		}

		lines = append(lines, renderedLine{
			text: rowText,
			regions: []hitRegion{{
				x0: 0, x1: w,
				action: uiActionMsg{kind: actionSelectItem, index: i, key: is.Key()},
			}},
		})
	}
	return lines
}

func (m Model) renderActionsList(w int) []renderedLine {
	if len(m.actionsRepos()) == 0 {
		return []renderedLine{{
			text: styleMuted.Render(" " + truncate("Select a repo above or add repo:owner/name", w-1)),
		}}
	}
	if len(m.actions) == 0 {
		if m.tabs[TabActions].loading {
			return []renderedLine{{text: " " + throbberGlyph(m.spinnerFrame) + styleMuted.Render(truncate(" Loading workflow runs…", w-3))}}
		}
		if m.tabs[TabActions].err != "" {
			return renderListError(m.tabs[TabActions].err, w)
		}
		return []renderedLine{{text: styleMuted.Render(" " + truncate("No workflow runs found.", w-1))}}
	}

	const (
		iconColW = 2
		durColW  = 7
	)
	leftW := 1 + iconColW + 1
	titleColW := max(6, w-leftW-durColW)

	var lines []renderedLine
	for i, run := range m.actions {
		isSel := i == m.tabs[TabActions].selected

		glyph := m.ciGlyph(run.AggregateStatus())
		var dur string
		if run.IsCompleted() {
			dur = formatDuration(run.StartedAt(), run.UpdatedAt)
		} else if run.AggregateStatus() == gh.CIPending {
			dur = formatDuration(run.StartedAt(), time.Time{})
		}

		label := run.Name
		if run.HeadBranch != "" {
			label = fmt.Sprintf("%s (%s)", run.Name, run.HeadBranch)
		}
		title := padRight(label, titleColW)

		titleStyle := styleText
		if isSel {
			titleStyle = styleSelTitle
		}
		rowText := " " +
			padStyledToWidth(glyph, iconColW) +
			" " +
			titleStyle.Render(title) +
			padLeftStyled(styleMuted.Render(dur)+" ", durColW)
		if isSel {
			rowText = highlightRow(rowText, w)
		}

		lines = append(lines, renderedLine{
			text: rowText,
			regions: []hitRegion{{
				x0: 0, x1: w,
				action: uiActionMsg{kind: actionSelectItem, index: i, key: run.Key()},
			}},
		})
	}
	return lines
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
	case gh.CIQueued:
		return styleYellow.Render("○")
	case gh.CISuccess:
		return styleGreen.Render("✓")
	case gh.CISkipped:
		return styleMuted.Render("○")
	case gh.CIFailure:
		return styleRed.Render("✗")
	default:
		return styleMuted.Render("○")
	}
}

func (m Model) prConflictGlyph(pr gh.PullRequest) string {
	switch pr.MergeableState {
	case "dirty":
		return styleRed.Render("✗")
	case "behind":
		return styleYellow.Render("!")
	default:
		return styleMuted.Render(iconMutedDot)
	}
}

func (m Model) prReviewGlyph(pr gh.PullRequest) string {
	switch pr.ReviewState() {
	case gh.ReviewApproved:
		if pr.ReviewThreadsUnresolved > 0 {
			return styleYellow.Render("○")
		}
		return styleGreen.Render("✓")
	case gh.ReviewChangesRequested:
		return styleRed.Render("!")
	case gh.ReviewPending:
		return styleYellow.Render("○")
	default:
		if pr.ReviewThreadsUnresolved > 0 {
			return styleYellow.Render("○")
		}
		return styleMuted.Render(iconMutedDot)
	}
}

func shortRepo(repo string) string {
	if idx := strings.Index(repo, "/"); idx >= 0 && idx+1 < len(repo) {
		return repo[idx+1:]
	}
	return repo
}
