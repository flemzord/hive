package engine

import (
	"regexp"
	"strings"
)

var (
	markdownItem    = regexp.MustCompile(`^([-*+]|([0-9]{1,9})[.)])(?: +|$)`)
	markdownHeading = regexp.MustCompile(`^#{1,6}(?: |$)`)
	markdownRule    = regexp.MustCompile(`^(?:(?:\* *){3,}|(?:- *){3,}|(?:_ *){3,})$`)
	markdownTable   = regexp.MustCompile(`^\|? *:?-+:? *(?:\| *:?-+:? *)*\|?$`)
)

// Nesting beyond this depth is read as text to bound the work per line.
const markdownDepth = 64

// withoutCode drops Markdown code spans and closed code fences. Ambiguous
// text is kept: an extra notification is visible, a lost one is not.
func withoutCode(text string) string {
	var out, block strings.Builder
	var open []int      // Enclosing containers: the width of a list item, or 0 for a quote.
	var fence string    // Opening delimiter. Its lines stay in block until it closes.
	var previous string // Content of the last line in block, which starts at last.
	var last int
	var paragraph, table bool
	flush := func() {
		writeWithoutSpans(&out, block.String())
		block.Reset()
	}
	for line := range strings.Lines(text) {
		rest := strings.ReplaceAll(strings.TrimRight(line, " \t\r\n"), "\t", "    ")
		kept := 0
		for kept < len(open) {
			inner, ok := insideContainer(rest, open[kept])
			if !ok {
				break
			}
			rest = inner
			kept++
		}
		inside := kept == len(open)
		if fence != "" && inside {
			block.WriteString(line)
			content, indent := unindent(rest)
			if indent <= 3 && strings.HasPrefix(content, fence) && fenceDelimiter(content) == content {
				block.Reset()
				out.WriteByte('\n')
				fence = ""
			}
			continue
		}
		containers, rest := openContainers(open[:kept], rest, paragraph && inside)
		content, indent := unindent(rest)
		inside = inside && len(containers) == kept
		code := indent > 3
		delimiter := ""
		if !code {
			delimiter = fenceDelimiter(content)
		}
		// These blocks end a paragraph and hold a single line.
		single := content == "" || !code && (markdownHeading.MatchString(content) || markdownRule.MatchString(content) ||
			paragraph && inside && (strings.Trim(content, "=") == "" || strings.Trim(content, "-") == ""))
		plain := delimiter == "" && !single
		if table && inside && plain && !code {
			writeRow(&out, content)
			continue
		}
		if paragraph && inside && plain && !code && strings.ContainsAny(content, "|:") &&
			markdownTable.MatchString(content) && len(cells(previous)) == len(cells(content)) {
			writeWithoutSpans(&out, block.String()[:last])
			writeRow(&out, previous)
			block.Reset()
			paragraph, table = false, true
			continue
		}
		// A code span cannot cross into another block. A paragraph goes on even
		// when its next line leaves out the markers of its containers.
		if !paragraph || !plain || len(containers) > kept {
			flush()
			open, fence, table = containers, delimiter, false
			paragraph = plain && !code
		}
		previous, last = content, block.Len()
		block.WriteString(line)
	}
	flush()
	return out.String()
}

func unindent(s string) (string, int) {
	content := strings.TrimLeft(s, " ")
	return content, len(s) - len(content)
}

// insideContainer returns what a line holds inside a container, or false when
// the line is outside it.
func insideContainer(line string, width int) (string, bool) {
	content, indent := unindent(line)
	switch {
	case width == 0:
		if indent > 3 || !strings.HasPrefix(content, ">") {
			return "", false
		}
		return strings.TrimPrefix(content[1:], " "), true
	case content == "":
		return "", true
	case indent < width:
		return "", false
	}
	return line[width:], true
}

// openContainers adds the quotes and list items that start on a line.
func openContainers(open []int, line string, paragraph bool) ([]int, string) {
	for len(open) < markdownDepth {
		if inner, ok := insideContainer(line, 0); ok {
			open, line, paragraph = append(open, 0), inner, false
			continue
		}
		content, indent := unindent(line)
		m := markdownItem.FindStringSubmatch(content)
		if indent > 3 || m == nil || markdownRule.MatchString(content) {
			break
		}
		if paragraph && (m[0] == content || m[2] != "" && m[2] != "1") {
			break // Such an item cannot interrupt a paragraph.
		}
		width := len(m[0])
		if width == len(m[1]) || width > len(m[1])+4 {
			width = len(m[1]) + 1 // The item is empty or starts with indented code.
		}
		open, line, paragraph = append(open, indent+width), content[min(width, len(content)):], false
	}
	return open, line
}

// cells splits a table row at the pipes that are not escaped.
func cells(row string) []string {
	var out []string
	start := 0
	for i := 0; i < len(row); i++ {
		switch row[i] {
		case '\\':
			i++
		case '|':
			out = append(out, row[start:i])
			start = i + 1
		}
	}
	out = append(out, row[start:])
	if len(out) > 1 && strings.TrimSpace(out[0]) == "" {
		out = out[1:]
	}
	if len(out) > 1 && strings.TrimSpace(out[len(out)-1]) == "" {
		out = out[:len(out)-1]
	}
	return out
}

// writeRow handles each cell alone: a code span cannot cross into another.
func writeRow(out *strings.Builder, row string) {
	for _, cell := range cells(row) {
		writeWithoutSpans(out, cell)
		out.WriteByte('\n')
	}
}

func fenceDelimiter(s string) string {
	if s == "" || (s[0] != '`' && s[0] != '~') {
		return ""
	}
	n := len(s) - len(strings.TrimLeft(s, s[:1]))
	if n < 3 || (s[0] == '`' && strings.Contains(s[n:], "`")) {
		return ""
	}
	return s[:n]
}

// A code span ends at the next run of exactly as many backticks. Remember
// unmatched lengths so that hostile text cannot trigger repeated scans.
func writeWithoutSpans(out *strings.Builder, text string) {
	unmatched := map[int]bool{}
	for len(text) > 0 {
		i := strings.IndexAny(text, "\\`")
		if i < 0 {
			out.WriteString(text)
			return
		}
		out.WriteString(text[:i])
		text = text[i:]
		if text[0] == '\\' {
			n := min(2, len(text))
			out.WriteString(text[:n])
			text = text[n:]
			continue
		}
		n := backticks(text)
		end := -1
		if !unmatched[n] {
			end = spanEnd(text[n:], n)
			unmatched[n] = end < 0
		}
		out.WriteString(text[:n]) // Keep a boundary between surrounding words.
		text = text[n:]
		if end >= 0 {
			text = text[end:]
		}
	}
}

func backticks(s string) int { return len(s) - len(strings.TrimLeft(s, "`")) }

// spanEnd returns the offset after the closing delimiter, or -1.
func spanEnd(s string, n int) int {
	for offset := 0; ; {
		i := strings.IndexByte(s[offset:], '`')
		if i < 0 {
			return -1
		}
		offset += i
		run := backticks(s[offset:])
		offset += run
		if run == n {
			return offset
		}
	}
}
