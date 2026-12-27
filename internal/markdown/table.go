package markdown

import "strings"

type Table struct {
	Heading string
	Header  []string
	Rows    [][]string
}

func (t Table) Column(names ...string) int {
	for i, h := range t.Header {
		h = strings.ToLower(strings.TrimSpace(h))
		for _, n := range names {
			if h == n {
				return i
			}
		}
	}
	return -1
}

func Cell(row []string, i int) string {
	if i < 0 || i >= len(row) {
		return ""
	}
	return row[i]
}

func SplitRow(line string) []string {
	line = strings.TrimSpace(line)
	line = strings.TrimPrefix(line, "|")
	if strings.HasSuffix(line, "|") && !strings.HasSuffix(line, `\|`) {
		line = strings.TrimSuffix(line, "|")
	}
	var cells []string
	var b strings.Builder
	for i := 0; i < len(line); i++ {
		switch {
		case line[i] == '\\' && i+1 < len(line) && line[i+1] == '|':
			b.WriteByte('|')
			i++
		case line[i] == '|':
			cells = append(cells, strings.TrimSpace(b.String()))
			b.Reset()
		default:
			b.WriteByte(line[i])
		}
	}
	return append(cells, strings.TrimSpace(b.String()))
}

func EscapeCell(s string) string {
	return strings.ReplaceAll(strings.Join(strings.Fields(s), " "), "|", `\|`)
}

func IsRow(line string) bool { return strings.HasPrefix(strings.TrimSpace(line), "|") }

func IsDivider(line string) bool {
	line = strings.TrimSpace(line)
	return strings.Contains(line, "-") && strings.Contains(line, "|") && strings.Trim(line, "|-: ") == ""
}

func Tables(text string) []Table {
	var tables []Table
	heading := ""
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		if strings.HasPrefix(lines[i], "#") {
			heading = strings.TrimSpace(strings.TrimLeft(lines[i], "#"))
			continue
		}
		if !IsRow(lines[i]) {
			continue
		}
		t := Table{Heading: heading}
		if i+1 < len(lines) && IsDivider(lines[i+1]) {
			t.Header = SplitRow(lines[i])
			i += 2
		}
		for ; i < len(lines) && IsRow(lines[i]); i++ {
			if !IsDivider(lines[i]) {
				t.Rows = append(t.Rows, SplitRow(lines[i]))
			}
		}
		i--
		tables = append(tables, t)
	}
	return tables
}

type Section struct {
	Heading string
	Body    string
}

func Sections(text string) []Section {
	var out []Section
	var cur *Section
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if h, ok := strings.CutPrefix(line, "## "); ok {
			out = append(out, Section{Heading: strings.TrimSpace(h)})
			cur = &out[len(out)-1]
			continue
		}
		if cur != nil {
			cur.Body += line + "\n"
		}
	}
	for i := range out {
		out[i].Body = strings.TrimSpace(out[i].Body)
	}
	return out
}
