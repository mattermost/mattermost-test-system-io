package htmlpage

import (
	"html"
	"html/template"
	"strings"
)

// renderSafeTriageMarkdown renders the constrained GitHub step summary Markdown subset
// (headings, blockquotes, pipe tables, lists, details/summary, inline code/bold/safe links)
// with all raw HTML neutralized via html.EscapeString.
func renderSafeTriageMarkdown(raw string) template.HTML {
	src := strings.ReplaceAll(strings.TrimSpace(raw), "\r\n", "\n")
	if src == "" {
		return ""
	}
	lines := strings.Split(src, "\n")
	var sb strings.Builder
	detailsDepth := 0
	remainingTableCells := maxTriageTableCells

	for i := 0; i < len(lines); {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" {
			i++
			continue
		}
		if handled, next := renderTriageDetailsTag(&sb, trimmed, &detailsDepth); handled {
			i += next
			continue
		}
		if tag, text, ok := parseTriageHeading(trimmed); ok {
			sb.WriteByte('<')
			sb.WriteString(tag)
			sb.WriteByte('>')
			sb.WriteString(renderSafeInlineMarkdown(text))
			sb.WriteString("</")
			sb.WriteString(tag)
			sb.WriteString(">\n")
			i++
			continue
		}
		if strings.HasPrefix(trimmed, ">") {
			i = renderTriageBlockquote(&sb, lines, i)
			continue
		}
		if isPipeTableHeader(lines, i) {
			i = renderTriageTable(&sb, lines, i, &remainingTableCells)
			continue
		}
		if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") {
			i = renderTriageList(&sb, lines, i)
			continue
		}
		i = renderTriageParagraph(&sb, lines, i)
	}
	for detailsDepth > 0 {
		sb.WriteString("</details>\n")
		detailsDepth--
	}
	return template.HTML(sb.String()) //nolint:gosec // G203: all user/LLM text escaped and links strictly allowlisted
}

func renderTriageDetailsTag(sb *strings.Builder, trimmed string, depth *int) (bool, int) {
	if hasPrefixFoldASCII(trimmed, "<details>") {
		sb.WriteString("<details class=\"kpi-triage-details\">\n")
		*depth++
		rest := strings.TrimSpace(trimmed[len("<details>"):])
		if rest != "" {
			if handled, _ := renderTriageDetailsTag(sb, rest, depth); !handled {
				sb.WriteString("<p>")
				sb.WriteString(renderSafeInlineMarkdown(rest))
				sb.WriteString("</p>\n")
			}
		}
		return true, 1
	}
	if hasPrefixFoldASCII(trimmed, "<summary>") {
		if closeIdx := indexFoldASCII(trimmed, "</summary>"); closeIdx >= 0 {
			inner := strings.TrimSpace(trimmed[len("<summary>"):closeIdx])
			sb.WriteString("<summary>")
			sb.WriteString(renderSafeInlineMarkdown(inner))
			sb.WriteString("</summary>\n")
			rest := strings.TrimSpace(trimmed[closeIdx+len("</summary>"):])
			if rest != "" {
				if handled, _ := renderTriageDetailsTag(sb, rest, depth); !handled {
					sb.WriteString("<p>")
					sb.WriteString(renderSafeInlineMarkdown(rest))
					sb.WriteString("</p>\n")
				}
			}
			return true, 1
		}
	}
	if hasPrefixFoldASCII(trimmed, "</details>") {
		if *depth > 0 {
			sb.WriteString("</details>\n")
			*depth--
		}
		rest := strings.TrimSpace(trimmed[len("</details>"):])
		if rest != "" {
			if handled, _ := renderTriageDetailsTag(sb, rest, depth); !handled {
				sb.WriteString("<p>")
				sb.WriteString(renderSafeInlineMarkdown(rest))
				sb.WriteString("</p>\n")
			}
		}
		return true, 1
	}
	if *depth > 0 {
		if closeIdx := indexFoldASCII(trimmed, "</details>"); closeIdx >= 0 {
			before := strings.TrimSpace(trimmed[:closeIdx])
			if before != "" {
				sb.WriteString("<p>")
				sb.WriteString(renderSafeInlineMarkdown(before))
				sb.WriteString("</p>\n")
			}
			_, _ = renderTriageDetailsTag(sb, trimmed[closeIdx:], depth)
			return true, 1
		}
	}
	return false, 0
}

func renderTriageBlockquote(sb *strings.Builder, lines []string, start int) int {
	var parts []string
	i := start
	for i < len(lines) {
		t := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(t, ">") {
			break
		}
		parts = append(parts, renderSafeInlineMarkdown(strings.TrimSpace(strings.TrimPrefix(t, ">"))))
		i++
	}
	sb.WriteString("<blockquote>")
	sb.WriteString(strings.Join(parts, "<br/>"))
	sb.WriteString("</blockquote>\n")
	return i
}

func renderTriageList(sb *strings.Builder, lines []string, start int) int {
	sb.WriteString("<ul>\n")
	i := start
	for i < len(lines) {
		t := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(t, "- ") && !strings.HasPrefix(t, "* ") {
			break
		}
		sb.WriteString("<li>")
		sb.WriteString(renderSafeInlineMarkdown(strings.TrimSpace(t[2:])))
		sb.WriteString("</li>\n")
		i++
	}
	sb.WriteString("</ul>\n")
	return i
}

func parseTriageHeading(trimmed string) (tag, text string, ok bool) {
	switch {
	case strings.HasPrefix(trimmed, "#### "):
		return "h5", strings.TrimSpace(trimmed[5:]), true
	case strings.HasPrefix(trimmed, "### "):
		return "h5", strings.TrimSpace(trimmed[4:]), true
	case strings.HasPrefix(trimmed, "## "):
		return "h4", strings.TrimSpace(trimmed[3:]), true
	case strings.HasPrefix(trimmed, "# "):
		return "h4", strings.TrimSpace(trimmed[2:]), true
	default:
		return "", "", false
	}
}

func renderTriageParagraph(sb *strings.Builder, lines []string, start int) int {
	var parts []string
	i := start
	for i < len(lines) {
		t := strings.TrimSpace(lines[i])
		if t == "" {
			break
		}
		if i > start && (strings.HasPrefix(t, "#") || strings.HasPrefix(t, ">") ||
			strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* ") ||
			isDetailsLine(t) || isPipeTableHeader(lines, i)) {
			break
		}
		parts = append(parts, renderSafeInlineMarkdown(t))
		i++
	}
	if len(parts) > 0 {
		sb.WriteString("<p>")
		sb.WriteString(strings.Join(parts, " "))
		sb.WriteString("</p>\n")
	}
	return i
}

func isDetailsLine(trimmed string) bool {
	return hasPrefixFoldASCII(trimmed, "<details>") || hasPrefixFoldASCII(trimmed, "<summary>") || hasPrefixFoldASCII(trimmed, "</details>")
}

func isPipeTableHeader(lines []string, idx int) bool {
	if idx+1 >= len(lines) {
		return false
	}
	row := strings.TrimSpace(lines[idx])
	sep := strings.TrimSpace(lines[idx+1])
	if !strings.HasPrefix(row, "|") || !strings.HasPrefix(sep, "|") {
		return false
	}
	cells := splitPipeCells(sep)
	if len(cells) == 0 {
		return false
	}
	for _, c := range cells {
		c = strings.TrimSpace(c)
		if c == "" {
			return false
		}
		for _, r := range c {
			if r != '-' && r != ':' {
				return false
			}
		}
	}
	return true
}

const (
	maxTriageTableCols  = 64
	maxTriageTableCells = 4000
)

func renderTriageTable(sb *strings.Builder, lines []string, start int, remainingCells *int) int {
	headers := splitPipeCells(lines[start])
	truncated := false
	if len(headers) > maxTriageTableCols {
		headers = headers[:maxTriageTableCols]
		truncated = true
	}
	i := start + 2
	if *remainingCells < len(headers) {
		*remainingCells = 0
		for i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), "|") {
			i++
		}
		sb.WriteString("<p class=\"kpi-muted-text\">Table truncated to display limit.</p>\n")
		return i
	}
	sb.WriteString("<div class=\"kpi-table-scroll\"><table class=\"kpi-table kpi-triage-md-table\">\n<caption class=\"kpi-sr-only\">Table from triage summary</caption>\n<thead><tr>")
	for _, h := range headers {
		sb.WriteString("<th scope=\"col\">")
		sb.WriteString(renderSafeInlineMarkdown(h))
		sb.WriteString("</th>")
	}
	sb.WriteString("</tr></thead>\n<tbody>\n")
	*remainingCells -= len(headers)
	for i < len(lines) {
		t := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(t, "|") {
			break
		}
		if *remainingCells < len(headers) {
			truncated = true
			*remainingCells = 0
			for i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), "|") {
				i++
			}
			break
		}
		cells := splitPipeCells(t)
		sb.WriteString("<tr>")
		for idx := range headers {
			cell := ""
			if idx < len(cells) {
				cell = cells[idx]
			}
			sb.WriteString("<td>")
			sb.WriteString(renderSafeInlineMarkdown(cell))
			sb.WriteString("</td>")
		}
		sb.WriteString("</tr>\n")
		*remainingCells -= len(headers)
		i++
	}
	sb.WriteString("</tbody></table></div>\n")
	if truncated {
		sb.WriteString("<p class=\"kpi-muted-text\">Table truncated to display limit.</p>\n")
	}
	return i
}

func splitPipeCells(line string) []string {
	t := strings.TrimSpace(line)
	t = strings.TrimPrefix(t, "|")
	t = strings.TrimSuffix(t, "|")
	parts := strings.Split(t, "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func renderSafeInlineMarkdown(s string) string {
	var sb strings.Builder
	for i := 0; i < len(s); {
		switch s[i] {
		case '`':
			if end := strings.IndexByte(s[i+1:], '`'); end >= 0 {
				sb.WriteString("<code>")
				sb.WriteString(html.EscapeString(s[i+1 : i+1+end]))
				sb.WriteString("</code>")
				i += end + 2
				continue
			}
		case '*':
			if i+1 < len(s) && s[i+1] == '*' {
				if end := strings.Index(s[i+2:], "**"); end >= 0 {
					sb.WriteString("<strong>")
					sb.WriteString(renderSafeInlineMarkdown(s[i+2 : i+2+end]))
					sb.WriteString("</strong>")
					i += end + 4
					continue
				}
			}
		case '[':
			if closeBracket := strings.IndexByte(s[i+1:], ']'); closeBracket >= 0 {
				afterBracket := i + 1 + closeBracket + 1
				if afterBracket < len(s) && s[afterBracket] == '(' {
					if closeParen := strings.IndexByte(s[afterBracket+1:], ')'); closeParen >= 0 {
						label := s[i+1 : i+1+closeBracket]
						rawHref := strings.TrimSpace(s[afterBracket+1 : afterBracket+1+closeParen])
						if href, ext, ok := allowTriageMarkdownHref(rawHref); ok {
							sb.WriteString(`<a href="`)
							sb.WriteString(html.EscapeString(href))
							sb.WriteString(`" class="kpi-inline-link"`)
							if ext {
								sb.WriteString(` target="_blank" rel="noopener noreferrer"`)
							}
							sb.WriteByte('>')
							sb.WriteString(html.EscapeString(label))
							sb.WriteString("</a>")
							i = afterBracket + 1 + closeParen + 1
							continue
						}
					}
				}
			}
		}
		sb.WriteString(html.EscapeString(s[i : i+1]))
		i++
	}
	return sb.String()
}

func allowTriageMarkdownHref(raw string) (href string, external bool, ok bool) {
	if isSafeLocalReportHref(raw) || (!hasASCIIControl(raw) && (strings.HasPrefix(raw, "/kpi/") || raw == kpiPathOverview)) {
		return raw, false, true
	}
	if ext := safeExternalURL(&raw); ext != "" {
		return ext, true, true
	}
	return "", false, false
}
