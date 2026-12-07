package ui

import (
	"html"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"
)

var (
	styleMdH1        = lipgloss.NewStyle().Foreground(colorAccent).Bold(true)
	styleMdH2        = lipgloss.NewStyle().Foreground(lipgloss.Color("#e0e6ff")).Bold(true)
	styleMdH3        = lipgloss.NewStyle().Foreground(colorText).Bold(true)
	styleMdBold      = lipgloss.NewStyle().Foreground(lipgloss.Color("#e0e6ff")).Bold(true)
	styleMdItalic    = lipgloss.NewStyle().Foreground(colorText).Italic(true)
	styleMdStrike    = lipgloss.NewStyle().Foreground(colorMuted).Strikethrough(true)
	styleMdCode      = lipgloss.NewStyle().Foreground(lipgloss.Color("#7dcfff"))
	styleMdCodeBlock = lipgloss.NewStyle().Foreground(lipgloss.Color("#a9b1d6"))
	styleMdLink      = lipgloss.NewStyle().Foreground(colorAccent).Underline(true)
	styleMdQuote     = lipgloss.NewStyle().Foreground(colorMuted).Italic(true)

	reOrderedList = regexp.MustCompile(`^(\d+[.)])\s+(.*)$`)
	reTableSep    = regexp.MustCompile(`^\s*\|?(\s*:?-+:?\s*\|)+\s*:?-+:?\s*\|?\s*$`)
)

type mdSpan struct {
	text  string
	style lipgloss.Style
}

// renderMarkdown converts GitHub-flavored Markdown (and embedded HTML) into
// TUI-legible, ANSI-styled lines guaranteed to fit within maxW terminal columns.
func renderMarkdown(src string, maxW int) []string {
	if maxW <= 4 {
		return nil
	}
	src = strings.ReplaceAll(src, "\r\n", "\n")
	src = reHTMLComment.ReplaceAllString(src, "")
	if strings.TrimSpace(src) == "" {
		return nil
	}

	rawLines := strings.Split(src, "\n")
	var out []string
	appendBlank := func() {
		if len(out) > 0 && out[len(out)-1] != "" {
			out = append(out, "")
		}
	}

	var paraBuf []string
	flushPara := func() {
		if len(paraBuf) == 0 {
			return
		}
		joined := strings.Join(paraBuf, " ")
		paraBuf = nil
		spans := parseInlineMarkdown(joined, styleText)
		out = append(out, wrapStyledSpans(spans, "", "", maxW)...)
	}

	inCode := false
	codeFence := ""

	for i := 0; i < len(rawLines); i++ {
		raw := rawLines[i]
		trimmed := strings.TrimSpace(raw)

		// Toggle fenced code blocks (``` or ~~~).
		if !inCode {
			if fence, lang, ok := parseCodeFence(trimmed); ok {
				flushPara()
				inCode = true
				codeFence = fence
				if lang != "" {
					out = append(out, styleDivider.Render("│ ")+styleMuted.Render(truncate(lang, max(4, maxW-2))))
				}
				continue
			}
		} else {
			if isClosingFence(trimmed, codeFence) {
				inCode = false
				codeFence = ""
				continue
			}
			codeLine := sanitizeCodeLine(raw)
			out = append(out, wrapCodeLine(codeLine, maxW)...)
			continue
		}

		// Clean inline/block HTML outside code fences.
		cleaned := cleanHTMLLine(raw)
		if strings.Contains(cleaned, "\n") {
			// HTML block tags expanded into multiple lines: splice them into processing.
			sub := strings.Split(cleaned, "\n")
			rest := append(sub, rawLines[i+1:]...)
			rawLines = append(rawLines[:i], rest...)
			i--
			continue
		}
		raw = cleaned
		trimmed = strings.TrimSpace(raw)

		// Blank line separates blocks.
		if trimmed == "" {
			flushPara()
			appendBlank()
			continue
		}

		// Horizontal rule (---, ***, ___).
		if isHorizontalRule(trimmed) {
			flushPara()
			out = append(out, styleDivider.Render(strings.Repeat("─", min(maxW, 32))))
			continue
		}

		// ATX Heading (# to ######).
		if level, headingText, ok := parseHeading(trimmed); ok {
			flushPara()
			appendBlank()
			hStyle := styleMdH3
			switch level {
			case 1:
				hStyle = styleMdH1
			case 2:
				hStyle = styleMdH2
			}
			spans := parseInlineMarkdown(headingText, hStyle)
			out = append(out, wrapStyledSpans(spans, "", "", maxW)...)
			continue
		}

		// Blockquote (> ...).
		if strings.HasPrefix(trimmed, ">") {
			flushPara()
			quoteText := strings.TrimSpace(strings.TrimPrefix(trimmed, ">"))
			if quoteText == "" {
				out = append(out, styleDivider.Render("▎"))
				continue
			}
			bar := styleDivider.Render("▎ ")
			spans := parseInlineMarkdown(quoteText, styleMdQuote)
			out = append(out, wrapStyledSpans(spans, bar, bar, maxW)...)
			continue
		}

		// Markdown table separator row (| --- | --- |): skip noise.
		if reTableSep.MatchString(trimmed) {
			flushPara()
			continue
		}

		// Markdown table row (| a | b |).
		if strings.HasPrefix(trimmed, "|") && strings.Count(trimmed, "|") >= 2 {
			flushPara()
			out = append(out, renderTableRow(trimmed, maxW)...)
			continue
		}

		// Task list & unordered list (- [x], - [ ], -, *, +).
		if indent, marker, body, ok := parseUnorderedList(raw); ok {
			flushPara()
			pad := strings.Repeat(" ", indent)
			firstPrefix := pad + marker + " "
			contPrefix := pad + "  "
			spans := parseInlineMarkdown(body, styleText)
			out = append(out, wrapStyledSpans(spans, firstPrefix, contPrefix, maxW)...)
			continue
		}

		// Ordered list (1. item, 2) item).
		if indent, numStr, body, ok := parseOrderedList(raw); ok {
			flushPara()
			pad := strings.Repeat(" ", indent)
			firstPrefix := pad + styleMuted.Render(numStr) + " "
			contPrefix := pad + strings.Repeat(" ", runewidth.StringWidth(numStr)+1)
			spans := parseInlineMarkdown(body, styleText)
			out = append(out, wrapStyledSpans(spans, firstPrefix, contPrefix, maxW)...)
			continue
		}

		// Regular paragraph text (soft-wrapped across consecutive plain lines).
		paraBuf = append(paraBuf, sanitizeInline(trimmed))
	}

	flushPara()

	// Trim trailing blank lines.
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

func parseCodeFence(trimmed string) (fence, lang string, ok bool) {
	if len(trimmed) < 3 {
		return "", "", false
	}
	ch := trimmed[0]
	if ch != '`' && ch != '~' {
		return "", "", false
	}
	n := 0
	for n < len(trimmed) && trimmed[n] == ch {
		n++
	}
	if n < 3 {
		return "", "", false
	}
	rest := strings.TrimSpace(trimmed[n:])
	// Inline triple backticks on a single line (e.g. ```code```) aren't a fenced block.
	if ch == '`' && strings.Contains(rest, "`") {
		return "", "", false
	}
	if fields := strings.Fields(rest); len(fields) > 0 {
		lang = sanitizeInline(fields[0])
	}
	return strings.Repeat(string(ch), n), lang, true
}

func isClosingFence(trimmed, openFence string) bool {
	if len(openFence) == 0 || len(trimmed) < len(openFence) {
		return false
	}
	ch := openFence[0]
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] != ch {
			return false
		}
	}
	return true
}

func isHorizontalRule(trimmed string) bool {
	if len(trimmed) < 3 {
		return false
	}
	var marker rune
	count := 0
	for _, r := range trimmed {
		if r == ' ' || r == '\t' {
			continue
		}
		if r != '-' && r != '*' && r != '_' {
			return false
		}
		if marker == 0 {
			marker = r
		} else if r != marker {
			return false
		}
		count++
	}
	return count >= 3
}

func parseHeading(trimmed string) (level int, text string, ok bool) {
	n := 0
	for n < len(trimmed) && trimmed[n] == '#' && n < 6 {
		n++
	}
	if n == 0 || n >= len(trimmed) || trimmed[n] != ' ' {
		return 0, "", false
	}
	rest := strings.TrimSpace(trimmed[n+1:])
	rest = strings.TrimRight(rest, " #")
	if rest == "" {
		return 0, "", false
	}
	return n, rest, true
}

func leadingIndent(raw string) int {
	spaces := 0
	for _, r := range raw {
		switch r {
		case ' ':
			spaces++
		case '\t':
			spaces += 2
		default:
			return min(spaces/2*2, 4)
		}
	}
	return min(spaces/2*2, 4)
}

func parseUnorderedList(raw string) (indent int, marker, body string, ok bool) {
	trimmed := strings.TrimLeft(raw, " \t")
	if len(trimmed) < 2 {
		return 0, "", "", false
	}
	if (trimmed[0] != '-' && trimmed[0] != '*' && trimmed[0] != '+') || trimmed[1] != ' ' {
		return 0, "", "", false
	}
	rest := strings.TrimSpace(trimmed[2:])
	indent = leadingIndent(raw)
	switch {
	case strings.HasPrefix(rest, "[x] ") || strings.HasPrefix(rest, "[X] "):
		return indent, styleGreen.Render("☑"), strings.TrimSpace(rest[4:]), true
	case strings.HasPrefix(rest, "[ ] "):
		return indent, styleMuted.Render("☐"), strings.TrimSpace(rest[4:]), true
	default:
		return indent, styleAccent.Render("•"), rest, true
	}
}

func parseOrderedList(raw string) (indent int, numStr, body string, ok bool) {
	trimmed := strings.TrimLeft(raw, " \t")
	m := reOrderedList.FindStringSubmatch(trimmed)
	if len(m) != 3 {
		return 0, "", "", false
	}
	return leadingIndent(raw), m[1], strings.TrimSpace(m[2]), true
}

func cleanHTMLLine(s string) string {
	s = ansi.Strip(s)
	if strings.Contains(s, "<") && strings.Contains(s, ">") {
		s = reHTMLBreak.ReplaceAllString(s, "\n")
		s = reHTMLTag.ReplaceAllString(s, "")
	}
	if strings.Contains(s, "&") {
		s = html.UnescapeString(s)
	}
	return s
}

func sanitizeCodeLine(s string) string {
	s = ansi.Strip(s)
	s = strings.ReplaceAll(s, "\t", "  ")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func wrapCodeLine(line string, maxW int) []string {
	gutter := styleDivider.Render("│ ")
	avail := max(4, maxW-2)
	if line == "" {
		return []string{styleDivider.Render("│")}
	}
	if runewidth.StringWidth(line) <= avail {
		return []string{gutter + styleMdCodeBlock.Render(line)}
	}
	var out []string
	var cur strings.Builder
	curW := 0
	for _, r := range line {
		rw := runewidth.RuneWidth(r)
		if curW+rw > avail && curW > 0 {
			out = append(out, gutter+styleMdCodeBlock.Render(cur.String()))
			cur.Reset()
			curW = 0
		}
		cur.WriteRune(r)
		curW += rw
	}
	if cur.Len() > 0 {
		out = append(out, gutter+styleMdCodeBlock.Render(cur.String()))
	}
	return out
}

func renderTableRow(trimmed string, maxW int) []string {
	inner := strings.Trim(trimmed, "|")
	rawCells := strings.Split(inner, "|")
	var spans []mdSpan
	for i, cell := range rawCells {
		if i > 0 {
			spans = append(spans, mdSpan{text: " │ ", style: styleDivider})
		}
		spans = append(spans, parseInlineMarkdown(strings.TrimSpace(cell), styleText)...)
	}
	return wrapStyledSpans(spans, "", "", maxW)
}

// parseInlineMarkdown parses inline code, images, links, bold, italic, and strikethrough
// into styled spans without breaking snake_case identifiers.
func parseInlineMarkdown(s string, base lipgloss.Style) []mdSpan {
	s = sanitizeInline(s)
	var spans []mdSpan
	var plain strings.Builder

	flushPlain := func() {
		if plain.Len() > 0 {
			spans = append(spans, mdSpan{text: plain.String(), style: base})
			plain.Reset()
		}
	}

	n := len(s)
	i := 0
	for i < n {
		// Backslash escape (\*, \_, \`, \[, \\).
		if s[i] == '\\' && i+1 < n && isEscapableMarkdown(s[i+1]) {
			plain.WriteByte(s[i+1])
			i += 2
			continue
		}

		// Inline code: `code`
		if s[i] == '`' {
			if end := strings.IndexByte(s[i+1:], '`'); end >= 0 {
				code := s[i+1 : i+1+end]
				if code != "" {
					flushPlain()
					spans = append(spans, mdSpan{text: code, style: styleMdCode})
					i += end + 2
					continue
				}
			}
		}

		// Image: ![alt](url)
		if s[i] == '!' && i+1 < n && s[i+1] == '[' {
			if label, nextIdx, ok := parseMarkdownLink(s, i+1); ok {
				flushPlain()
				if label == "" {
					label = "image"
				}
				spans = append(spans, mdSpan{text: "[" + label + "]", style: styleMuted})
				i = nextIdx
				continue
			}
		}

		// Link: [label](url)
		if s[i] == '[' {
			if label, nextIdx, ok := parseMarkdownLink(s, i); ok {
				flushPlain()
				if label == "" {
					label = "link"
				}
				spans = append(spans, mdSpan{text: label, style: styleMdLink})
				i = nextIdx
				continue
			}
		}

		// Bold: **text** or __text__
		if i+1 < n && ((s[i] == '*' && s[i+1] == '*') || (s[i] == '_' && s[i+1] == '_' && isWordBoundaryBefore(s, i))) {
			delim := s[i : i+2]
			if end := findClosingDelim(s, i+2, delim, delim[0] == '_'); end > i+2 {
				flushPlain()
				spans = append(spans, mdSpan{text: s[i+2 : end], style: styleMdBold})
				i = end + 2
				continue
			}
		}

		// Strikethrough: ~~text~~
		if i+1 < n && s[i] == '~' && s[i+1] == '~' {
			if end := strings.Index(s[i+2:], "~~"); end > 0 {
				flushPlain()
				spans = append(spans, mdSpan{text: s[i+2 : i+2+end], style: styleMdStrike})
				i = i + 2 + end + 2
				continue
			}
		}

		// Italic: *text* or _text_ (respecting word boundaries for _ so snake_case is preserved)
		if s[i] == '*' || (s[i] == '_' && isWordBoundaryBefore(s, i)) {
			delim := s[i : i+1]
			if i+1 < n && s[i+1] != ' ' && s[i+1] != s[i] {
				if end := findClosingDelim(s, i+1, delim, delim[0] == '_'); end > i+1 && s[end-1] != ' ' {
					flushPlain()
					spans = append(spans, mdSpan{text: s[i+1 : end], style: styleMdItalic})
					i = end + 1
					continue
				}
			}
		}

		r, size := utf8.DecodeRuneInString(s[i:])
		plain.WriteRune(r)
		i += size
	}

	flushPlain()
	return spans
}

func isEscapableMarkdown(b byte) bool {
	switch b {
	case '\\', '`', '*', '_', '{', '}', '[', ']', '(', ')', '#', '+', '-', '.', '!', '~':
		return true
	}
	return false
}

func isWordBoundaryBefore(s string, idx int) bool {
	if idx == 0 {
		return true
	}
	r, _ := utf8.DecodeLastRuneInString(s[:idx])
	return !unicode.IsLetter(r) && !unicode.IsDigit(r)
}

func isWordBoundaryAfter(s string, idx int) bool {
	if idx >= len(s) {
		return true
	}
	r, _ := utf8.DecodeRuneInString(s[idx:])
	return !unicode.IsLetter(r) && !unicode.IsDigit(r)
}

func findClosingDelim(s string, start int, delim string, checkBoundary bool) int {
	pos := start
	for pos < len(s) {
		rel := strings.Index(s[pos:], delim)
		if rel < 0 {
			return -1
		}
		end := pos + rel
		if !checkBoundary || isWordBoundaryAfter(s, end+len(delim)) {
			return end
		}
		pos = end + len(delim)
	}
	return -1
}

// parseMarkdownLink parses "[label](url)" starting at s[start] == '['.
func parseMarkdownLink(s string, start int) (label string, nextIdx int, ok bool) {
	closeBracket := strings.IndexByte(s[start+1:], ']')
	if closeBracket < 0 {
		return "", start, false
	}
	closeBracket += start + 1
	if closeBracket+1 >= len(s) || s[closeBracket+1] != '(' {
		return "", start, false
	}
	// Balance parentheses in URLs like https://en.wikipedia.org/wiki/Foo_(bar).
	depth := 1
	j := closeBracket + 2
	for j < len(s) && depth > 0 {
		switch s[j] {
		case '(':
			depth++
		case ')':
			depth--
		}
		if depth > 0 {
			j++
		}
	}
	if depth != 0 {
		return "", start, false
	}
	return strings.TrimSpace(s[start+1 : closeBracket]), j + 1, true
}

// wrapStyledSpans word-wraps styled spans into lines fitting within maxW display columns.
// firstPrefix is prepended to the first emitted line; contPrefix is prepended to subsequent lines.
func wrapStyledSpans(spans []mdSpan, firstPrefix, contPrefix string, maxW int) []string {
	type wordToken struct {
		text  string
		style lipgloss.Style
		w     int
		space bool
	}

	var tokens []wordToken
	for _, sp := range spans {
		// Split span into alternating whitespace and non-whitespace runs.
		i := 0
		for i < len(sp.text) {
			r, size := utf8.DecodeRuneInString(sp.text[i:])
			isSp := unicode.IsSpace(r)
			j := i + size
			for j < len(sp.text) {
				r2, sz2 := utf8.DecodeRuneInString(sp.text[j:])
				if unicode.IsSpace(r2) != isSp {
					break
				}
				j += sz2
			}
			chunk := sp.text[i:j]
			if isSp {
				tokens = append(tokens, wordToken{text: " ", style: sp.style, w: 1, space: true})
			} else {
				tokens = append(tokens, wordToken{text: chunk, style: sp.style, w: runewidth.StringWidth(chunk)})
			}
			i = j
		}
	}

	firstPrefixW := lipgloss.Width(firstPrefix)
	contPrefixW := lipgloss.Width(contPrefix)

	var lines []string
	var cur strings.Builder
	var runBuf strings.Builder
	var runStyle lipgloss.Style
	hasRun := false
	curW := 0
	isFirst := true
	linePrefix := firstPrefix
	lineAvail := max(4, maxW-firstPrefixW)

	flushRun := func() {
		if !hasRun || runBuf.Len() == 0 {
			return
		}
		cur.WriteString(runStyle.Render(runBuf.String()))
		runBuf.Reset()
		hasRun = false
	}

	writeStyled := func(text string, st lipgloss.Style) {
		if hasRun && stylesEqual(runStyle, st) {
			runBuf.WriteString(text)
			return
		}
		flushRun()
		runStyle = st
		runBuf.WriteString(text)
		hasRun = true
	}

	flushLine := func() {
		flushRun()
		lines = append(lines, linePrefix+cur.String())
		cur.Reset()
		curW = 0
		if isFirst {
			isFirst = false
			linePrefix = contPrefix
			lineAvail = max(4, maxW-contPrefixW)
		}
	}

	pendingSpace := false
	for _, tok := range tokens {
		if tok.space {
			if curW > 0 {
				pendingSpace = true
			}
			continue
		}

		need := tok.w
		if pendingSpace {
			need++
		}

		if curW > 0 && curW+need > lineAvail {
			flushLine()
			pendingSpace = false
		}

		if pendingSpace && curW > 0 {
			if hasRun && stylesEqual(runStyle, tok.style) {
				runBuf.WriteByte(' ')
			} else {
				flushRun()
				cur.WriteByte(' ')
			}
			curW++
			pendingSpace = false
		}

		// If a single token exceeds lineAvail (e.g. long URL), hard-truncate it cleanly.
		if tok.w > lineAvail {
			t := truncate(tok.text, lineAvail)
			writeStyled(t, tok.style)
			curW += runewidth.StringWidth(t)
		} else {
			writeStyled(tok.text, tok.style)
			curW += tok.w
		}
	}

	flushRun()
	if cur.Len() > 0 || len(lines) == 0 {
		lines = append(lines, linePrefix+cur.String())
	}
	return lines
}

func stylesEqual(a, b lipgloss.Style) bool {
	return a.String() == b.String() && a.Render("x") == b.Render("x")
}
