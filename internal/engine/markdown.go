package engine

import (
	"regexp"
	"strings"
)

// Split a line into quote markers, list markers and content.
var markdownLine = regexp.MustCompile(`^((?:[ \t]*>)*)[ \t]*((?:(?:[-*+]|[0-9]{1,9}[.)])[ \t]+)*)(.*)$`)

// withoutCode drops Markdown code spans and closed code fences. Ambiguous
// text is kept: an extra notification is visible, a lost one is not.
func withoutCode(text string) string {
	var out, block strings.Builder
	var fence string // Opening delimiter. Its lines stay in block until it closes.
	var depth, indent int
	var boundary, inItem, inList bool
	flush := func() {
		writeWithoutSpans(&out, block.String())
		block.Reset()
		fence = ""
	}
	for line := range strings.Lines(text) {
		trimmed := strings.TrimRight(line, " \t\r\n")
		m := markdownLine.FindStringSubmatch(trimmed)
		quotes, item, content := strings.Count(m[1], ">"), m[2] != "", m[3]
		column := len(trimmed) - len(content)
		if fence != "" && (quotes < depth || (inItem && content != "" && column < indent)) {
			flush() // The quote or list item ended before its fence.
		}
		delimiter := fenceDelimiter(content)
		if fence != "" {
			block.WriteString(line)
			if quotes == depth && !item && column <= indent+3 && delimiter == content && strings.HasPrefix(content, fence) {
				block.Reset()
				out.WriteByte('\n')
				fence = ""
			}
			continue
		}
		padding := column - len(m[1])
		inList = item || (inList && (content == "" || padding > 1))
		if !inList && padding > 3 {
			delimiter = "" // Indented code can show a fence without opening one.
		}
		// A code span cannot cross into another block.
		single := strings.HasPrefix(content, "#") || strings.HasPrefix(content, "|") || strings.Trim(content, "-*_= \t") == ""
		if boundary || single || delimiter != "" || item || quotes > depth {
			flush()
		}
		boundary, inItem = single, item
		fence, depth, indent = delimiter, quotes, column
		block.WriteString(line)
	}
	flush()
	return out.String()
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
