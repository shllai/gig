package tomledit

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// BasicString renders s as a quoted TOML basic string, escaping control chars.
func BasicString(s string) string {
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

// IsBareKeyByte reports whether c is valid inside an unquoted TOML bare key.
func IsBareKeyByte(c byte) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

// IsBareKey reports whether s is a non-empty TOML bare key.
func IsBareKey(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !IsBareKeyByte(s[i]) {
			return false
		}
	}
	return true
}

// FormatKey formats s as a bare key when possible or a TOML basic string.
func FormatKey(s string) string {
	if IsBareKey(s) {
		return s
	}
	return BasicString(s)
}

// DecodeValueString decodes a single-line TOML string starting at s[start].
func DecodeValueString(s string, start int) (string, int, error) {
	if start >= len(s) {
		return "", start, fmt.Errorf("a TOML value is missing")
	}
	switch s[start] {
	case '"':
		if strings.HasPrefix(s[start:], `"""`) {
			return "", start, fmt.Errorf("a multiline TOML string cannot be inspected safely")
		}
		return DecodeBasicString(s, start)
	case '\'':
		if strings.HasPrefix(s[start:], "'''") {
			return "", start, fmt.Errorf("a multiline TOML string cannot be inspected safely")
		}
		return DecodeLiteralString(s, start)
	}
	return "", start, fmt.Errorf("the value is not a TOML string")
}

// DecodeSingleString decodes a single-line TOML string value followed only by
// optional whitespace and an optional `#` comment.
func DecodeSingleString(s string) (string, bool) {
	s = strings.TrimLeft(s, " \t")
	val, end, err := DecodeValueString(s, 0)
	if err != nil {
		return "", false
	}
	tail := strings.TrimLeft(s[end:], " \t")
	if tail != "" && tail[0] != '#' {
		return "", false
	}
	return val, true
}

// DecodeBasicString decodes a single-line TOML basic string starting at s[start].
func DecodeBasicString(s string, start int) (string, int, error) {
	var b strings.Builder
	for i := start + 1; i < len(s); {
		switch c := s[i]; c {
		case '"':
			return b.String(), i + 1, nil
		case '\\':
			r, next, err := decodeBasicEscape(s, i)
			if err != nil {
				return "", 0, err
			}
			b.WriteRune(r)
			i = next
		default:
			if isControlByte(c) {
				return "", 0, fmt.Errorf("a TOML string holds a control character")
			}
			b.WriteByte(c)
			i++
		}
	}
	return "", 0, fmt.Errorf("a TOML string has no end on its line")
}

// DecodeLiteralString decodes a single-line TOML literal string starting at s[start].
func DecodeLiteralString(s string, start int) (string, int, error) {
	for i := start + 1; i < len(s); i++ {
		if s[i] == '\'' {
			return s[start+1 : i], i + 1, nil
		}
		if isControlByte(s[i]) {
			return "", 0, fmt.Errorf("a TOML string holds a control character")
		}
	}
	return "", 0, fmt.Errorf("a TOML string has no end on its line")
}

func decodeBasicEscape(s string, i int) (rune, int, error) {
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
		return decodeHexEscape(s, i+2, width)
	}
	return 0, 0, fmt.Errorf("a TOML string has an invalid escape")
}

func decodeHexEscape(s string, start, width int) (rune, int, error) {
	if start+width > len(s) {
		return 0, 0, fmt.Errorf("a TOML unicode escape is truncated")
	}
	v, err := strconv.ParseUint(s[start:start+width], 16, 32)
	if err != nil {
		return 0, 0, fmt.Errorf("a TOML unicode escape is invalid")
	}
	r := rune(v)
	if !utf8.ValidRune(r) {
		return 0, 0, fmt.Errorf("a TOML unicode escape is not a valid code point")
	}
	return r, start + width, nil
}

// ScanMultiline scans a multiline TOML string starting at lines[lineIdx][start:].
func ScanMultiline(lines []string, lineIdx, start int, capture bool) (string, int, error) {
	if lineIdx >= len(lines) {
		return "", lastLine(lines, lineIdx), fmt.Errorf("a multiline TOML string is truncated")
	}
	first := lines[lineIdx]
	if start+3 > len(first) {
		return "", lastLine(lines, lineIdx), fmt.Errorf("a multiline TOML string is truncated")
	}
	delim := first[start : start+3]
	basic := delim == `"""`
	if !basic && delim != "'''" {
		return "", lineIdx, fmt.Errorf("the value is not a TOML multiline string")
	}
	quote := delim[0]
	var b strings.Builder
	i := start + 3
	if i == len(first) {
		lineIdx++
		i = 0
	}
	trimNext := false
	for ; lineIdx < len(lines); lineIdx++ {
		line := lines[lineIdx]
		if trimNext {
			trimmed := strings.TrimLeft(line, " \t")
			if trimmed == "" {
				continue
			}
			i = len(line) - len(trimmed)
			trimNext = false
		}
		for i < len(line) {
			c := line[i]
			if basic && c == '\\' {
				k := i + 1
				for k < len(line) && (line[k] == ' ' || line[k] == '\t') {
					k++
				}
				if k == len(line) {
					trimNext = true
					break
				}
				r, next, err := decodeBasicEscape(line, i)
				if err != nil {
					return "", lineIdx, err
				}
				if capture {
					b.WriteRune(r)
				}
				i = next
				continue
			}
			if c == quote {
				run := 1
				for i+run < len(line) && line[i+run] == quote {
					run++
				}
				switch {
				case run >= 6:
					return "", lineIdx, fmt.Errorf("a TOML multiline string closes with %d quotes; at most five may close it", run)
				case run >= 3:
					if capture {
						for k := 0; k < run-3; k++ {
							b.WriteByte(quote)
						}
					}
					if err := checkMultilineTail(line, i+run); err != nil {
						return "", lineIdx, err
					}
					return b.String(), lineIdx, nil
				default:
					if capture {
						for k := 0; k < run; k++ {
							b.WriteByte(quote)
						}
					}
					i += run
				}
				continue
			}
			if isControlByte(c) {
				return "", lineIdx, fmt.Errorf("a TOML multiline string holds a control character")
			}
			if capture {
				b.WriteByte(c)
			}
			i++
		}
		if trimNext {
			i = 0
			continue
		}
		if capture {
			b.WriteByte('\n')
		}
		i = 0
	}
	return "", lastLine(lines, lineIdx), fmt.Errorf("a TOML multiline string has no end")
}

// DecodeMultilineString scans and decodes a multiline TOML string.
func DecodeMultilineString(lines []string, lineIdx, start int) (string, int, error) {
	return ScanMultiline(lines, lineIdx, start, true)
}

func lastLine(lines []string, lineIdx int) int {
	if len(lines) == 0 {
		return lineIdx
	}
	return len(lines) - 1
}

func checkMultilineTail(line string, end int) error {
	rest := strings.TrimLeft(line[end:], " \t")
	if rest != "" && rest[0] != '#' {
		return fmt.Errorf("unexpected text after a multiline TOML string")
	}
	return nil
}

func isControlByte(c byte) bool { return (c < 0x20 && c != '\t') || c == 0x7f }

// ParseKeySegment parses one bare or quoted TOML key segment.
func ParseKeySegment(s string) (key, rest string, ok bool, err error) {
	if s == "" {
		return "", "", false, nil
	}
	switch s[0] {
	case '"':
		v, end, derr := DecodeBasicString(s, 0)
		if derr != nil {
			return "", "", false, derr
		}
		return v, s[end:], true, nil
	case '\'':
		v, end, derr := DecodeLiteralString(s, 0)
		if derr != nil {
			return "", "", false, derr
		}
		return v, s[end:], true, nil
	}
	i := 0
	for i < len(s) && IsBareKeyByte(s[i]) {
		i++
	}
	if i == 0 {
		return "", "", false, nil
	}
	return s[:i], s[i:], true, nil
}

// ParseKeyParts parses a dotted TOML key path at the start of s.
func ParseKeyParts(s string) (parts []string, rest string, ok bool, err error) {
	if s == "" {
		return nil, "", false, nil
	}
	for {
		key, r, kok, kerr := ParseKeySegment(s)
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

// ParseTableHeaderParts parses `[key]` or `[[key]]` into its dotted segments.
func ParseTableHeaderParts(line string) (parts []string, isArray, ok bool) {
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
		seg, rest, kok, kerr := ParseKeySegment(s)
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

// ParseTableHeader returns the joined table header path.
func ParseTableHeader(line string) (name string, isArray, ok bool) {
	parts, isArray, ok := ParseTableHeaderParts(line)
	return strings.Join(parts, "."), isArray, ok
}

// ParseStringArray parses a single-line or multiline array of TOML strings.
func ParseStringArray(lines []string, startLine int, afterEq string) ([]string, bool) {
	var b strings.Builder
	b.WriteString(afterEq)
	for i := startLine; i < len(lines); i++ {
		if i > startLine {
			b.WriteByte('\n')
			b.WriteString(lines[i])
		}
		if vals, closed, ok := tryParseStringArray(b.String()); closed {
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
		s = skipArrayWS(s)
		if s == "" {
			return nil, false, false
		}
		if s[0] == ']' {
			return out, true, true
		}
		val, end, err := DecodeValueString(s, 0)
		if err != nil {
			return nil, true, false
		}
		out = append(out, val)
		s = skipArrayWS(s[end:])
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

func skipArrayWS(s string) string {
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

// stripInlineComment drops a trailing `# ...` comment occurring outside quotes.
func stripInlineComment(s string) string {
	inBasic := false
	inLiteral := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case inBasic:
			if c == '\\' {
				i++
			} else if c == '"' {
				inBasic = false
			}
		case inLiteral:
			if c == '\'' {
				inLiteral = false
			}
		case c == '"':
			inBasic = true
		case c == '\'':
			inLiteral = true
		case c == '#':
			return s[:i]
		}
	}
	return s
}

// ParseInlineTable extracts keys and string values from a single-line TOML
// inline table `{ k = "v", ... }`, ignoring any trailing `#` comment.
func ParseInlineTable(s string) (map[string]string, []string, bool) {
	s = strings.TrimSpace(stripInlineComment(s))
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
		parts, rest, kok, kerr := ParseKeyParts(inner)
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
			v, end, err := DecodeBasicString(rest, 0)
			if err != nil {
				return nil, nil, false
			}
			kv[k] = v
			rest = strings.TrimLeft(rest[end:], " \t")
		} else if strings.HasPrefix(rest, `'`) {
			v, end, err := DecodeLiteralString(rest, 0)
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
