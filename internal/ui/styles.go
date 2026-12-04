package ui

import (
	"fmt"
	"html"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"
)

var (
	colorAccent  = lipgloss.Color("#7aa2f7")
	colorGreen   = lipgloss.Color("#9ece6a")
	colorYellow  = lipgloss.Color("#e0af68")
	colorRed     = lipgloss.Color("#f7768e")
	colorMuted   = lipgloss.Color("#787c99")
	colorSubtle  = lipgloss.Color("#414868")
	colorText    = lipgloss.Color("#c0caf5")
	colorBgSel   = lipgloss.Color("#364163")
	colorBgBtn   = lipgloss.Color("#33467c")
	colorBgTab   = lipgloss.Color("#3d59a1")
	colorBgMenu  = lipgloss.Color("#1f2335")

	styleTabActive   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#ffffff")).Background(colorBgTab).Padding(0, 1)
	styleTabInactive = lipgloss.NewStyle().Foreground(colorMuted).Padding(0, 1)
	styleDivider     = lipgloss.NewStyle().Foreground(colorSubtle)
	styleFilterBar   = lipgloss.NewStyle().Foreground(colorText)
	styleFilterFocus = lipgloss.NewStyle().Foreground(colorAccent).Bold(true)
	styleMuted       = lipgloss.NewStyle().Foreground(colorMuted)
	styleText        = lipgloss.NewStyle().Foreground(colorText)
	styleBold        = lipgloss.NewStyle().Foreground(colorText).Bold(true)
	styleRowSelected = lipgloss.NewStyle().Background(colorBgSel)
	styleSelTitle    = lipgloss.NewStyle().Foreground(lipgloss.Color("#ffffff")).Bold(true)
	styleSelMarker   = lipgloss.NewStyle().Foreground(colorAccent).Bold(true)
	styleOpenBtn     = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#ffffff")).Background(colorBgBtn).Padding(0, 1)
	styleMergeBtn    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#ffffff")).Background(lipgloss.Color("#238636")).Padding(0, 1)
	styleConfirmBtn  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#ffffff")).Background(lipgloss.Color("#b45309")).Padding(0, 1)
	styleCancelBtn   = lipgloss.NewStyle().Foreground(colorMuted).Background(colorBgSel).Padding(0, 1)
	styleChip        = lipgloss.NewStyle().Foreground(colorAccent).Background(colorBgSel).Padding(0, 1)
	styleMenuRow     = lipgloss.NewStyle().Foreground(colorText).Background(colorBgMenu)
	styleMenuActive  = lipgloss.NewStyle().Foreground(lipgloss.Color("#ffffff")).Background(colorBgTab).Bold(true)

	styleGreen  = lipgloss.NewStyle().Foreground(colorGreen)
	styleYellow = lipgloss.NewStyle().Foreground(colorYellow)
	styleRed    = lipgloss.NewStyle().Foreground(colorRed)
	styleAccent = lipgloss.NewStyle().Foreground(colorAccent)

	styleColHeader     = lipgloss.NewStyle().Foreground(colorMuted).Bold(true)
	styleDetailSection = lipgloss.NewStyle().Foreground(colorAccent).Bold(true)
	styleBadgeWarn     = lipgloss.NewStyle().Foreground(colorRed).Bold(true)
)

const (
	// Nerd Font column header icons matching dlvhdr/gh-dash.
	iconHeaderReview   = "󰯢"
	iconHeaderChecks   = ""
	iconHeaderConflict = ""
	iconHeaderIssue    = ""
	iconHeaderUpdated  = "󱦻"
	iconMutedDot       = "·"
)

type iconSet struct {
	review   string
	checks   string
	conflict string
	issue    string
	updated  string
	trail    string // "\u00a0" for Nerd Fonts (prevents Ghostty 2-cell expansion), " " for ASCII/Unicode
}

var (
	nerdIcons = iconSet{
		review:   iconHeaderReview,
		checks:   iconHeaderChecks,
		conflict: iconHeaderConflict,
		issue:    iconHeaderIssue,
		updated:  iconHeaderUpdated,
		trail:    " ",
	}
	unicodeIcons = iconSet{
		review:   "R",
		checks:   "C",
		conflict: "!",
		issue:    "S",
		updated:  "Age",
		trail:    " ",
	}
)

// resolveIcons picks Nerd Font headers for terminals known to bundle Nerd Font symbols
// (Ghostty, WezTerm, Kitty) and falls back to clean ASCII/Unicode headers everywhere else.
func resolveIcons(mode string, getenv func(string) string) iconSet {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "nerd":
		return nerdIcons
	case "unicode":
		return unicodeIcons
	}
	termProg := strings.ToLower(getenv("TERM_PROGRAM"))
	switch termProg {
	case "ghostty", "wezterm", "kitty":
		return nerdIcons
	}
	if getenv("GHOSTTY_RESOURCES_DIR") != "" || getenv("WEZTERM_EXECUTABLE") != "" || getenv("KITTY_WINDOW_ID") != "" {
		return nerdIcons
	}
	return unicodeIcons
}

// padCenterStyled centers a (possibly ANSI-styled) glyph inside a fixed column width w.
func padCenterStyled(s string, w int) string {
	sw := lipgloss.Width(s)
	if sw >= w {
		return s
	}
	left := (w - sw) / 2
	right := w - sw - left
	return strings.Repeat(" ", left) + s + strings.Repeat(" ", right)
}

// highlightRow renders an unbroken selection background across the entire row width w
// while preserving inner foreground colors, plus a leading accent indicator bar.
func highlightRow(s string, w int) string {
	const bgSelANSI = "\x1b[48;2;54;65;99m" // matches #364163
	// Replace leading space with accent bar '▎' (same 1-col width).
	if strings.HasPrefix(s, " ") {
		s = styleSelMarker.Render("▎") + s[1:]
	}
	// Re-apply selection background after full resets AND background-only resets (\x1b[49m).
	s = strings.ReplaceAll(s, "\x1b[0m", "\x1b[0m"+bgSelANSI)
	s = strings.ReplaceAll(s, "\x1b[m", "\x1b[m"+bgSelANSI)
	s = strings.ReplaceAll(s, "\x1b[49m", bgSelANSI)
	s = strings.ReplaceAll(s, ";49m", "m"+bgSelANSI)
	sw := lipgloss.Width(s)
	pad := ""
	if sw < w {
		pad = strings.Repeat(" ", w-sw)
	}
	return bgSelANSI + s + pad + "\x1b[0m"
}

// padLeftStyled right-aligns a (possibly ANSI-styled) string inside a fixed column width w.
func padLeftStyled(s string, w int) string {
	sw := lipgloss.Width(s)
	if sw >= w {
		return s
	}
	return strings.Repeat(" ", w-sw) + s
}

const throbberSteps = 32

var throbberFrames []string

func init() {
	// Precompute a 32-step sinusoidal brightness + size ramp between dim muted amber
	// (#4a412c, smaller dots near the nadir) and bright warm amber (#f5ca6c, full dot).
	const (
		r0, g0, b0 = 0x4a, 0x41, 0x2c
		r1, g1, b1 = 0xf5, 0xca, 0x6c
	)
	throbberFrames = make([]string, throbberSteps)
	for i := 0; i < throbberSteps; i++ {
		t := (1.0 - math.Cos(2*math.Pi*float64(i)/float64(throbberSteps))) / 2.0
		r := int(math.Round(r0 + (r1-r0)*t))
		g := int(math.Round(g0 + (g1-g0)*t))
		b := int(math.Round(b0 + (b1-b0)*t))
		hex := fmt.Sprintf("#%02x%02x%02x", r, g, b)

		glyph := "●"
		if t < 0.15 {
			glyph = "·"
		} else if t < 0.45 {
			glyph = "•"
		}
		throbberFrames[i] = lipgloss.NewStyle().Foreground(lipgloss.Color(hex)).Render(glyph)
	}
}

func throbberGlyph(frame int) string {
	idx := frame % len(throbberFrames)
	if idx < 0 {
		idx += len(throbberFrames)
	}
	return throbberFrames[idx]
}

// sanitizeInline strips ANSI/OSC escape sequences and replaces tabs/control characters
// so untrusted GitHub API text cannot corrupt terminal state or column widths.
func sanitizeInline(s string) string {
	s = ansi.Strip(s)
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			b.WriteByte(' ')
		case unicode.IsControl(r):
			continue
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// truncate sanitizes and cuts s to at most maxW terminal display columns, appending "…" if truncated.
func truncate(s string, maxW int) string {
	if maxW <= 0 {
		return ""
	}
	s = sanitizeInline(s)
	if runewidth.StringWidth(s) <= maxW {
		return s
	}
	if maxW == 1 {
		return "…"
	}
	var b strings.Builder
	w := 0
	for _, r := range s {
		rw := runewidth.RuneWidth(r)
		if w+rw > maxW-1 {
			break
		}
		b.WriteRune(r)
		w += rw
	}
	b.WriteRune('…')
	return b.String()
}

// padRight pads plain text with spaces to exact display width w (truncating if longer).
func padRight(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = truncate(s, w)
	sw := runewidth.StringWidth(s)
	if sw < w {
		return s + strings.Repeat(" ", w-sw)
	}
	return s
}

func formatAge(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := time.Since(t)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

func formatDuration(start, end time.Time) string {
	if start.IsZero() {
		return ""
	}
	if end.IsZero() {
		end = time.Now()
	}
	d := end.Sub(start)
	if d < 0 {
		d = 0
	}
	secs := int(d.Seconds())
	if secs < 60 {
		return fmt.Sprintf("%ds", secs)
	}
	return fmt.Sprintf("%dm%02ds", secs/60, secs%60)
}

var (
	reHTMLComment = regexp.MustCompile(`(?s)<!--.*?-->`)
	reHTMLBreak   = regexp.MustCompile(`(?i)</?(?:br|p|div|li|tr|h[1-6])\b[^>]*>`)
	reHTMLTag     = regexp.MustCompile(`</?[a-zA-Z][^>]*>`)
)

// wrapText cleans, sanitizes, and word-wraps markdown/HTML/plain text to fit within maxW terminal columns.
func wrapText(s string, maxW int) []string {
	if maxW <= 4 {
		return nil
	}
	s = ansi.Strip(s)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	// Strip HTML comments (without dropping non-comment content on the same line).
	s = reHTMLComment.ReplaceAllString(s, "")
	// Convert HTML block/break tags to newlines, strip remaining HTML tags, and unescape entities.
	if strings.Contains(s, "<") && strings.Contains(s, ">") {
		s = reHTMLBreak.ReplaceAllString(s, "\n")
		s = reHTMLTag.ReplaceAllString(s, "")
	}
	if strings.Contains(s, "&") {
		s = html.UnescapeString(s)
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}

	rawLines := strings.Split(s, "\n")
	var out []string
	prevBlank := false
	for _, raw := range rawLines {
		trimmed := strings.TrimSpace(sanitizeInline(raw))
		if trimmed == "" {
			if !prevBlank && len(out) > 0 {
				out = append(out, "")
				prevBlank = true
			}
			continue
		}
		prevBlank = false

		words := strings.Fields(trimmed)
		if len(words) == 0 {
			continue
		}
		cur := words[0]
		if runewidth.StringWidth(cur) > maxW {
			cur = truncate(cur, maxW)
		}
		for _, word := range words[1:] {
			w := word
			if runewidth.StringWidth(w) > maxW {
				w = truncate(w, maxW)
			}
			if runewidth.StringWidth(cur)+1+runewidth.StringWidth(w) <= maxW {
				cur += " " + w
			} else {
				out = append(out, cur)
				cur = w
			}
		}
		out = append(out, cur)
	}
	return out
}
