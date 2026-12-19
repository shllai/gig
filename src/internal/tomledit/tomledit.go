// Package tomledit implements line-preserving TOML scanning, string/key
// decoding, and blank-gap cleanup shared by gig's events and mcp installers.
package tomledit

import (
	"fmt"
	"strings"
)

// String states tracked while scanning TOML lines.
const (
	NoString = iota
	MultilineBasic
	MultilineLiteral
)

// Context records per-line TOML lexical state: Outside indicates the line
// begins outside any multiline string, and TopLevel indicates it begins outside
// strings and outside any multiline array or inline table.
type Context struct {
	Outside  []bool
	TopLevel []bool
}

// Parts splits content into lines that retain their original line-ending bytes.
func Parts(content string) []string { return strings.SplitAfter(content, "\n") }

// LineText returns a line part without its trailing LF or CRLF terminator.
func LineText(part string) string {
	part = strings.TrimSuffix(part, "\n")
	return strings.TrimSuffix(part, "\r")
}

// Terminated reports whether a part ends with a newline.
func Terminated(part string) bool { return strings.HasSuffix(part, "\n") }

// TermStyle returns the file's line-ending style ("\r\n" or "\n").
func TermStyle(parts []string) string {
	for _, p := range parts {
		if strings.HasSuffix(p, "\r\n") {
			return "\r\n"
		}
		if strings.HasSuffix(p, "\n") {
			return "\n"
		}
	}
	return "\n"
}

// IsBlank reports whether line contains only whitespace.
func IsBlank(line string) bool { return strings.TrimSpace(line) == "" }

// IsComment reports whether line starts with a TOML `#` comment.
func IsComment(line string) bool { return strings.HasPrefix(strings.TrimSpace(line), "#") }

// CollapseBlankGaps trims excess blank lines joined by a cut, keeping the
// longer of the two runs (or protected lines when protected is non-nil).
func CollapseBlankGaps(lines []string, keep []int, protected []bool) []int {
	isProtected := func(idx int) bool {
		return protected != nil && idx < len(protected) && protected[idx]
	}
	drop := make(map[int]bool)
	for i := 1; i < len(keep); i++ {
		if keep[i] == keep[i-1]+1 {
			continue
		}
		left := 0
		for j := i - 1; j >= 0; j-- {
			if j < i-1 && keep[j] != keep[j+1]-1 {
				break
			}
			if !IsBlank(lines[keep[j]]) || isProtected(keep[j]) {
				break
			}
			left++
		}
		right := 0
		for j := i; j < len(keep); j++ {
			if keep[j] != keep[i]+right {
				break
			}
			if !IsBlank(lines[keep[j]]) || isProtected(keep[j]) {
				break
			}
			right++
		}
		if left > 0 && right > 0 {
			need := max(left, right)
			for d := 0; d < left+right-need; d++ {
				drop[keep[i]+d] = true
			}
		}
	}
	out := make([]int, 0, len(keep))
	for _, idx := range keep {
		if !drop[idx] {
			out = append(out, idx)
		}
	}
	return out
}

// Contexts classifies every line in lines, rejecting unclosed multiline
// strings or unfinished brackets/braces.
func Contexts(lines []string) (Context, error) {
	ctx := Context{Outside: make([]bool, len(lines)), TopLevel: make([]bool, len(lines))}
	state, depth := NoString, 0
	for i, line := range lines {
		ctx.Outside[i] = state == NoString
		ctx.TopLevel[i] = state == NoString && depth == 0
		if ctx.TopLevel[i] {
			if _, _, ok := ParseTableHeader(line); ok {
				continue
			}
		}
		nextState, nextDepth, err := ScanContext(line, state, depth)
		if err != nil {
			return ctx, fmt.Errorf("line %d: %w", i+1, err)
		}
		state, depth = nextState, nextDepth
	}
	switch state {
	case MultilineBasic, MultilineLiteral:
		return ctx, fmt.Errorf("line %d: a TOML multiline string has no end marker — refusing the file", len(lines))
	}
	if depth != 0 {
		return ctx, fmt.Errorf("line %d: the file ends inside an unfinished value — refusing the file", len(lines))
	}
	return ctx, nil
}

// ScanStrings advances the TOML string state across a single line.
func ScanStrings(line string, state int) (int, error) {
	next, _, err := ScanContext(line, state, 0)
	return next, err
}

// ScanContext advances the TOML string state and bracket depth across line.
func ScanContext(line string, state, depth int) (int, int, error) {
	for i := 0; i < len(line); {
		switch state {
		case NoString:
			switch line[i] {
			case '#':
				return NoString, depth, nil
			case '"':
				if strings.HasPrefix(line[i:], `"""`) {
					state = MultilineBasic
					i += 3
					continue
				}
				close := findTOMLQuote(line, i+1, `"`, true)
				if close < 0 {
					return NoString, depth, fmt.Errorf("a TOML string has no end on its line — refusing the file")
				}
				i = close + 1
			case '\'':
				if strings.HasPrefix(line[i:], "'''") {
					state = MultilineLiteral
					i += 3
					continue
				}
				close := findTOMLQuote(line, i+1, `'`, false)
				if close < 0 {
					return NoString, depth, fmt.Errorf("a TOML string has no end on its line — refusing the file")
				}
				i = close + 1
			case '[', '{':
				depth++
				i++
			case ']', '}':
				if depth > 0 {
					depth--
				}
				i++
			default:
				i++
			}
		case MultilineBasic:
			end, closed, err := findTOMLMultilineClose(line, i, '"', true)
			if err != nil {
				return NoString, depth, err
			}
			if !closed {
				return MultilineBasic, depth, nil
			}
			state, i = NoString, end
		case MultilineLiteral:
			end, closed, err := findTOMLMultilineClose(line, i, '\'', false)
			if err != nil {
				return NoString, depth, err
			}
			if !closed {
				return MultilineLiteral, depth, nil
			}
			state, i = NoString, end
		}
	}
	return state, depth, nil
}

func findTOMLQuote(line string, start int, delim string, escapes bool) int {
	for i := start; i+len(delim) <= len(line); i++ {
		if escapes && line[i] == '\\' {
			i++
			continue
		}
		if strings.HasPrefix(line[i:], delim) {
			return i
		}
	}
	return -1
}

func findTOMLMultilineClose(line string, start int, quote byte, escapes bool) (end int, closed bool, err error) {
	for i := start; i < len(line); {
		if escapes && line[i] == '\\' {
			i += 2
			continue
		}
		if line[i] != quote {
			i++
			continue
		}
		j := i
		for j < len(line) && line[j] == quote {
			j++
		}
		switch run := j - i; {
		case run >= 6:
			return 0, false, fmt.Errorf("a TOML multiline string closes with %d quotes; at most five may close it — refusing the file", run)
		case run >= 3:
			return j, true, nil
		default:
			i = j
		}
	}
	return 0, false, nil
}
