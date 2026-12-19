package mcp

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	tomlNoString = iota
	tomlMultilineBasic
	tomlMultilineLiteral
)

type tomlContext struct {
	outside    []bool
	topLevel   []bool
	finalDepth int
}

func tomlParts(content string) []string { return strings.SplitAfter(content, "\n") }

func tomlLineText(part string) string {
	part = strings.TrimSuffix(part, "\n")
	return strings.TrimSuffix(part, "\r")
}

func tomlTerminated(part string) bool { return strings.HasSuffix(part, "\n") }

func tomlTermStyle(parts []string) string {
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

func isBlankTOML(line string) bool { return strings.TrimSpace(line) == "" }

func tomlBasicString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\b':
			b.WriteString(`\b`)
		case '\t':
			b.WriteString(`\t`)
		case '\n':
			b.WriteString(`\n`)
		case '\f':
			b.WriteString(`\f`)
		case '\r':
			b.WriteString(`\r`)
		default:
			if r < 0x20 || r == 0x7f {
				fmt.Fprintf(&b, `\u%04X`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func isTOMLControlByte(c byte) bool { return (c < 0x20 && c != '\t') || c == 0x7f }

func isTOMLBareKeyByte(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

func isTOMLBareKey(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isTOMLBareKeyByte(s[i]) {
			return false
		}
	}
	return true
}

func formatTOMLKey(s string) string {
	if isTOMLBareKey(s) {
		return s
	}
	return tomlBasicString(s)
}

func tomlContexts(lines []string) (tomlContext, error) {
	ctx := tomlContext{outside: make([]bool, len(lines)), topLevel: make([]bool, len(lines))}
	state, depth := tomlNoString, 0
	for i, line := range lines {
		ctx.outside[i] = state == tomlNoString
		ctx.topLevel[i] = state == tomlNoString && depth == 0
		if ctx.topLevel[i] {
			if _, _, ok := parseTOMLTableHeaderParts(line); ok {
				continue
			}
		}
		nextState, nextDepth, err := scanTOMLContext(line, state, depth)
		if err != nil {
			return ctx, fmt.Errorf("line %d: %w", i+1, err)
		}
		state, depth = nextState, nextDepth
	}
	ctx.finalDepth = depth
	if state == tomlMultilineBasic || state == tomlMultilineLiteral {
		return ctx, fmt.Errorf("line %d: a TOML multiline string has no end marker", len(lines))
	}
	if depth != 0 {
		return ctx, fmt.Errorf("line %d: the file ends inside an unfinished value", len(lines))
	}
	return ctx, nil
}

func scanTOMLContext(line string, state, depth int) (int, int, error) {
	for i := 0; i < len(line); {
		switch state {
		case tomlNoString:
			switch line[i] {
			case '#':
				return tomlNoString, depth, nil
			case '"':
				if strings.HasPrefix(line[i:], `"""`) {
					state = tomlMultilineBasic
					i += 3
					continue
				}
				close := findTOMLQuote(line, i+1, `"`, true)
				if close < 0 {
					return tomlNoString, depth, fmt.Errorf("a TOML string has no end on its line")
				}
				i = close + 1
			case '\'':
				if strings.HasPrefix(line[i:], "'''") {
					state = tomlMultilineLiteral
					i += 3
					continue
				}
				close := findTOMLQuote(line, i+1, `'`, false)
				if close < 0 {
					return tomlNoString, depth, fmt.Errorf("a TOML string has no end on its line")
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
		case tomlMultilineBasic:
			end, closed, err := findTOMLMultilineClose(line, i, '"', true)
			if err != nil {
				return tomlNoString, depth, err
			}
			if !closed {
				return tomlMultilineBasic, depth, nil
			}
			state, i = tomlNoString, end
		case tomlMultilineLiteral:
			end, closed, err := findTOMLMultilineClose(line, i, '\'', false)
			if err != nil {
				return tomlNoString, depth, err
			}
			if !closed {
				return tomlMultilineLiteral, depth, nil
			}
			state, i = tomlNoString, end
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
		run := j - i
		if run >= 6 {
			return 0, false, fmt.Errorf("a TOML multiline string closes with %d quotes", run)
		}
		if run >= 3 {
			return j, true, nil
		}
		i = j
	}
	return 0, false, nil
}

func decodeTOMLBasicString(s string, start int) (string, int, error) {
	var b strings.Builder
	for i := start + 1; i < len(s); {
		switch c := s[i]; c {
		case '"':
			return b.String(), i + 1, nil
		case '\\':
			r, next, err := decodeTOMLBasicEscape(s, i)
			if err != nil {
				return "", 0, err
			}
			b.WriteRune(r)
			i = next
		default:
			if isTOMLControlByte(c) {
				return "", 0, fmt.Errorf("a TOML string holds a control character")
			}
			b.WriteByte(c)
			i++
		}
	}
	return "", 0, fmt.Errorf("a TOML string has no end on its line")
}

func decodeTOMLLiteralString(s string, start int) (string, int, error) {
	for i := start + 1; i < len(s); i++ {
		if s[i] == '\'' {
			return s[start+1 : i], i + 1, nil
		}
		if isTOMLControlByte(s[i]) {
			return "", 0, fmt.Errorf("a TOML string holds a control character")
		}
	}
	return "", 0, fmt.Errorf("a TOML string has no end on its line")
}

func decodeTOMLBasicEscape(s string, i int) (rune, int, error) {
	if i+1 >= len(s) {
		return 0, 0, fmt.Errorf("a TOML string ends inside an escape")
	}
	switch s[i+1] {
	case 'b':
		return '\b', i + 2, nil
	case 't':
		return '\t', i + 2, nil
	case 'n':
		return '\n', i + 2, nil
	case 'f':
		return '\f', i + 2, nil
	case 'r':
		return '\r', i + 2, nil
	case '"':
		return '"', i + 2, nil
	case '\\':
		return '\\', i + 2, nil
	case 'e':
		return 0x1b, i + 2, nil
	case 'x', 'u', 'U':
		width := map[byte]int{'x': 2, 'u': 4, 'U': 8}[s[i+1]]
		if i+2+width > len(s) {
			return 0, 0, fmt.Errorf("a TOML unicode escape is truncated")
		}
		v, err := strconv.ParseUint(s[i+2:i+2+width], 16, 32)
		if err != nil {
			return 0, 0, fmt.Errorf("a TOML unicode escape is invalid")
		}
		r := rune(v)
		if !utf8.ValidRune(r) {
			return 0, 0, fmt.Errorf("a TOML unicode escape is not a valid code point")
		}
		return r, i + 2 + width, nil
	}
	return 0, 0, fmt.Errorf("a TOML string has an invalid escape")
}

func parseTOMLKeySegment(s string) (key, rest string, ok bool, err error) {
	if s == "" {
		return "", "", false, nil
	}
	switch s[0] {
	case '"':
		v, end, derr := decodeTOMLBasicString(s, 0)
		if derr != nil {
			return "", "", false, derr
		}
		return v, s[end:], true, nil
	case '\'':
		v, end, derr := decodeTOMLLiteralString(s, 0)
		if derr != nil {
			return "", "", false, derr
		}
		return v, s[end:], true, nil
	}
	i := 0
	for i < len(s) && isTOMLBareKeyByte(s[i]) {
		i++
	}
	if i == 0 {
		return "", "", false, nil
	}
	return s[:i], s[i:], true, nil
}

func parseTOMLKeyParts(s string) (parts []string, rest string, ok bool, err error) {
	if s == "" {
		return nil, "", false, nil
	}
	for {
		key, r, kok, kerr := parseTOMLKeySegment(s)
		if !kok {
			if len(parts) == 0 {
				return nil, "", false, kerr
			}
			return parts, s, true, nil
		}
		parts = append(parts, key)
		r = strings.TrimLeft(r, " \t")
		if strings.HasPrefix(r, ".") {
			s = strings.TrimLeft(r[1:], " \t")
			continue
		}
		return parts, r, true, nil
	}
}

func parseTOMLTableHeaderParts(line string) (parts []string, isArray, ok bool) {
	s := strings.TrimSpace(line)
	if !strings.HasPrefix(s, "[") {
		return nil, false, false
	}
	s = s[1:]
	if strings.HasPrefix(s, "[") {
		isArray = true
		s = s[1:]
	}
	s = strings.TrimLeft(s, " \t")
	var segs []string
	for {
		seg, rest, kok, kerr := parseTOMLKeySegment(s)
		if !kok || kerr != nil {
			return nil, false, false
		}
		segs = append(segs, seg)
		s = strings.TrimLeft(rest, " \t")
		if strings.HasPrefix(s, ".") {
			s = strings.TrimLeft(s[1:], " \t")
			continue
		}
		break
	}
	if isArray {
		if !strings.HasPrefix(s, "]]") {
			return nil, false, false
		}
		s = s[2:]
	} else {
		if !strings.HasPrefix(s, "]") {
			return nil, false, false
		}
		s = s[1:]
	}
	if s = strings.TrimLeft(s, " \t"); s != "" && s[0] != '#' {
		return nil, false, false
	}
	return segs, isArray, true
}

func decodeTOMLSingleString(s string) (string, bool) {
	s = strings.TrimLeft(s, " \t")
	if s == "" {
		return "", false
	}
	var val string
	var end int
	var err error
	switch s[0] {
	case '"':
		if strings.HasPrefix(s, `"""`) {
			return "", false
		}
		val, end, err = decodeTOMLBasicString(s, 0)
	case '\'':
		if strings.HasPrefix(s, "'''") {
			return "", false
		}
		val, end, err = decodeTOMLLiteralString(s, 0)
	default:
		return "", false
	}
	if err != nil {
		return "", false
	}
	tail := strings.TrimLeft(s[end:], " \t")
	if tail != "" && tail[0] != '#' {
		return "", false
	}
	return val, true
}

// parseTOMLStringArray extracts a single-line or multiline array of TOML strings.
func parseTOMLStringArray(lines []string, startLine int, afterEq string) ([]string, bool) {
	var b strings.Builder
	b.WriteString(afterEq)
	for i := startLine; i < len(lines); i++ {
		if i > startLine {
			b.WriteByte('\n')
			b.WriteString(lines[i])
		}
		text := b.String()
		if vals, closed, ok := tryParseStringArray(text); closed {
			return vals, ok
		}
	}
	return nil, false
}

func tryParseStringArray(text string) (vals []string, closed, ok bool) {
	s := strings.TrimLeft(text, " \t\n\r")
	if !strings.HasPrefix(s, "[") {
		return nil, true, false
	}
	s = s[1:]
	var out []string
	for {
		s = skipTOMLArrayWS(s)
		if s == "" {
			return nil, false, false
		}
		if s[0] == ']' {
			return out, true, true
		}
		var val string
		var end int
		var err error
		switch s[0] {
		case '"':
			val, end, err = decodeTOMLBasicString(s, 0)
		case '\'':
			val, end, err = decodeTOMLLiteralString(s, 0)
		default:
			return nil, true, false
		}
		if err != nil {
			return nil, true, false
		}
		out = append(out, val)
		s = skipTOMLArrayWS(s[end:])
		if s == "" {
			return nil, false, false
		}
		if s[0] == ',' {
			s = s[1:]
			continue
		}
		if s[0] == ']' {
			return out, true, true
		}
		return nil, true, false
	}
}

func skipTOMLArrayWS(s string) string {
	for len(s) > 0 {
		switch s[0] {
		case ' ', '\t', '\n', '\r':
			s = s[1:]
		case '#':
			if idx := strings.IndexByte(s, '\n'); idx >= 0 {
				s = s[idx+1:]
			} else {
				return ""
			}
		default:
			return s
		}
	}
	return ""
}

// parseTOMLInlineTableKeys extracts keys (and optional string values) from a
// single-line TOML inline table `{ k = "v", ... }`.
func parseTOMLInlineTable(s string) (map[string]string, []string, bool) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "{") || !strings.HasSuffix(s, "}") {
		return nil, nil, false
	}
	inner := strings.TrimSpace(s[1 : len(s)-1])
	if inner == "" {
		return map[string]string{}, nil, true
	}
	kv := map[string]string{}
	var keys []string
	for len(inner) > 0 {
		parts, rest, kok, kerr := parseTOMLKeyParts(inner)
		if !kok || kerr != nil || len(parts) == 0 {
			return nil, nil, false
		}
		rest = strings.TrimLeft(rest, " \t")
		if !strings.HasPrefix(rest, "=") {
			return nil, nil, false
		}
		rest = strings.TrimLeft(rest[1:], " \t")
		k := strings.Join(parts, ".")
		keys = append(keys, k)
		if strings.HasPrefix(rest, `"`) {
			v, end, err := decodeTOMLBasicString(rest, 0)
			if err != nil {
				return nil, nil, false
			}
			kv[k] = v
			rest = strings.TrimLeft(rest[end:], " \t")
		} else if strings.HasPrefix(rest, `'`) {
			v, end, err := decodeTOMLLiteralString(rest, 0)
			if err != nil {
				return nil, nil, false
			}
			kv[k] = v
			rest = strings.TrimLeft(rest[end:], " \t")
		} else {
			idx := strings.IndexByte(rest, ',')
			if idx < 0 {
				rest = ""
			} else {
				rest = rest[idx:]
			}
		}
		if rest == "" {
			break
		}
		if !strings.HasPrefix(rest, ",") {
			return nil, nil, false
		}
		inner = strings.TrimLeft(rest[1:], " \t")
	}
	return kv, keys, true
}
