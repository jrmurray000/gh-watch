package ui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestRenderMarkdownElementsAndWidth(t *testing.T) {
	md := `<!-- PR template comment -->
## Summary

Fixes **critical** bug in ` + "`TestWorkerGauge`" + ` with _emphasis_ and ~~old~~ behavior.
Preserves snake_case_identifier_name intact.
See [the design doc](https://example.com/very/long/url/that/should/be/hidden) and ![diagram](https://example.com/img.png).

- [x] Add unit tests
- [ ] Update changelog
- Regular bullet item that is long enough to wrap onto a second line cleanly

1. First numbered step
2. Second numbered step

> Important note from reviewer

` + "```go\nfunc foo[T any](x T) {\n    return\n}\n```" + `

| Column A | Column B |
| --- | --- |
| val1 | val2 |

---
`

	const maxW = 36
	lines := renderMarkdown(md, maxW)
	if len(lines) == 0 {
		t.Fatal("expected rendered markdown lines, got empty")
	}

	var plainLines []string
	for i, l := range lines {
		if w := lipgloss.Width(l); w > maxW {
			t.Errorf("line %d exceeds maxW=%d (got width %d): %q", i, maxW, w, ansi.Strip(l))
		}
		plainLines = append(plainLines, ansi.Strip(l))
	}
	joined := strings.Join(plainLines, "\n")

	// Comments, raw markdown markers, raw URLs, and table separators should be stripped.
	for _, unwanted := range []string{
		"PR template comment",
		"## Summary",
		"**critical**",
		"https://example.com/very/long/url",
		"| --- |",
		"```go",
	} {
		if strings.Contains(joined, unwanted) {
			t.Errorf("expected %q to be stripped/rendered, got:\n%s", unwanted, joined)
		}
	}

	// Expected legible TUI output elements.
	for _, want := range []string{
		"Summary",
		"critical",
		"TestWorkerGauge",
		"snake_case_identifier_name",
		"the design doc",
		"[diagram]",
		"☑ Add unit tests",
		"☐ Update changelog",
		"• Regular bullet",
		"1. First numbered step",
		"▎ Important note",
		"│ func foo[T any](x T) {",
		"Column A │ Column B",
		"val1 │ val2",
		"────",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("expected %q in rendered output, got:\n%s", want, joined)
		}
	}
}

func TestRenderMarkdownHTMLWithoutNewlines(t *testing.T) {
	body := `<!-- header --><p>First paragraph with <b>bold</b> &amp; entities.</p><p>Second paragraph.</p>`
	lines := renderMarkdown(body, 30)
	if len(lines) < 2 {
		t.Fatalf("expected multiple lines for HTML paragraphs, got %d", len(lines))
	}
	var plain []string
	for _, l := range lines {
		if w := lipgloss.Width(l); w > 30 {
			t.Errorf("line exceeds width 30: %q", ansi.Strip(l))
		}
		plain = append(plain, ansi.Strip(l))
	}
	joined := strings.Join(plain, " ")
	if strings.Contains(joined, "<p>") || strings.Contains(joined, "<!--") {
		t.Fatalf("expected HTML stripped, got %q", joined)
	}
	if !strings.Contains(joined, "bold & entities") {
		t.Fatalf("expected HTML entities unescaped, got %q", joined)
	}
}
