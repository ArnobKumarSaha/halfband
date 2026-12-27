package markdown

import (
	"html"
	"html/template"
	"regexp"
	"strings"
)

var (
	codeRe   = regexp.MustCompile("`([^`]+)`")
	boldRe   = regexp.MustCompile(`\*\*(.+?)\*\*`)
	italicRe = regexp.MustCompile(`\*([^*\s][^*]*)\*`)
	linkRe   = regexp.MustCompile(`\[([^\]]+)\]\((https?://[^\s)]+)\)`)
	insRe    = regexp.MustCompile(`&lt;/?ins&gt;`)
	itemRe   = regexp.MustCompile(`^\s*(?:[-*]|\d+\.)\s+(.*)$`)
	numberRe = regexp.MustCompile(`^\s*\d+\.\s`)
)

// Everything is escaped before any tag is added, so user text cannot inject markup.
func inline(s string) string {
	s = html.EscapeString(s)
	s = insRe.ReplaceAllString(s, "")
	s = codeRe.ReplaceAllString(s, "<code>$1</code>")
	s = linkRe.ReplaceAllString(s, `<a href="$2" rel="noopener noreferrer nofollow">$1</a>`)
	s = boldRe.ReplaceAllString(s, "<strong>$1</strong>")
	return italicRe.ReplaceAllString(s, "<em>$1</em>")
}

func Render(text string) template.HTML {
	var b strings.Builder
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); {
		line := lines[i]
		switch {
		case strings.TrimSpace(line) == "":
			i++
		case strings.HasPrefix(line, "#"):
			b.WriteString("<h4>" + inline(strings.TrimSpace(strings.TrimLeft(line, "#"))) + "</h4>")
			i++
		case IsRow(line):
			i = renderTable(&b, lines, i)
		case itemRe.MatchString(line):
			i = renderList(&b, lines, i)
		default:
			b.WriteString("<p>")
			for first := true; i < len(lines) && isText(lines[i]); i++ {
				if !first {
					b.WriteString("<br>")
				}
				b.WriteString(inline(strings.TrimSpace(lines[i])))
				first = false
			}
			b.WriteString("</p>")
		}
	}
	return template.HTML(b.String())
}

func isText(line string) bool {
	return strings.TrimSpace(line) != "" && !IsRow(line) && !strings.HasPrefix(line, "#") && !itemRe.MatchString(line)
}

func renderList(b *strings.Builder, lines []string, i int) int {
	tag := "ul"
	if numberRe.MatchString(lines[i]) {
		tag = "ol"
	}
	b.WriteString("<" + tag + ">")
	for i < len(lines) && itemRe.MatchString(lines[i]) {
		b.WriteString("<li>" + inline(itemRe.FindStringSubmatch(lines[i])[1]))
		for i++; i < len(lines) && isText(lines[i]); i++ {
			b.WriteString(" " + inline(strings.TrimSpace(lines[i])))
		}
		b.WriteString("</li>")
	}
	b.WriteString("</" + tag + ">")
	return i
}

func renderTable(b *strings.Builder, lines []string, i int) int {
	b.WriteString(`<div class="scroll"><table>`)
	if i+1 < len(lines) && IsDivider(lines[i+1]) {
		b.WriteString("<thead><tr>")
		for _, c := range SplitRow(lines[i]) {
			b.WriteString("<th>" + inline(c) + "</th>")
		}
		b.WriteString("</tr></thead>")
		i += 2
	}
	b.WriteString("<tbody>")
	for ; i < len(lines) && IsRow(lines[i]); i++ {
		b.WriteString("<tr>")
		for _, c := range SplitRow(lines[i]) {
			b.WriteString("<td>" + inline(c) + "</td>")
		}
		b.WriteString("</tr>")
	}
	b.WriteString("</tbody></table></div>")
	return i
}
