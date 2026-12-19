package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

type jkind int

const (
	jScalar jkind = iota
	jObject
	jArray
)

type jnode struct {
	kind    jkind
	raw     string
	members []jmember
	elems   []*jnode
}

type jmember struct {
	keyRaw string
	key    string
	val    *jnode
}

func jsonQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func strNode(s string) *jnode { return &jnode{kind: jScalar, raw: jsonQuote(s)} }
func objNode() *jnode         { return &jnode{kind: jObject} }
func arrNode() *jnode         { return &jnode{kind: jArray} }

func (n *jnode) get(key string) *jnode {
	if n == nil || n.kind != jObject {
		return nil
	}
	for _, m := range n.members {
		if m.key == key {
			return m.val
		}
	}
	return nil
}

func (n *jnode) set(key string, val *jnode) {
	for i := range n.members {
		if n.members[i].key == key {
			n.members[i].val = val
			return
		}
	}
	n.members = append(n.members, jmember{keyRaw: jsonQuote(key), key: key, val: val})
}

func (n *jnode) del(key string) bool {
	for i := range n.members {
		if n.members[i].key == key {
			n.members = append(n.members[:i], n.members[i+1:]...)
			return true
		}
	}
	return false
}

type jsonParser struct {
	data []byte
	i    int
}

func parseJSON(data []byte) (*jnode, error) {
	p := &jsonParser{data: data}
	p.skipWS()
	n, err := p.value()
	if err != nil {
		return nil, err
	}
	p.skipWS()
	if p.i != len(p.data) {
		return nil, fmt.Errorf("unexpected data after top-level JSON value at byte %d", p.i)
	}
	return n, nil
}

func (p *jsonParser) skipWS() {
	for p.i < len(p.data) {
		switch p.data[p.i] {
		case ' ', '\t', '\n', '\r':
			p.i++
		default:
			return
		}
	}
}

func (p *jsonParser) value() (*jnode, error) {
	if p.i >= len(p.data) {
		return nil, fmt.Errorf("unexpected end of input at byte %d", p.i)
	}
	switch p.data[p.i] {
	case '{':
		return p.object()
	case '[':
		return p.array()
	case '"':
		return p.str()
	default:
		return p.literal()
	}
}

func (p *jsonParser) str() (*jnode, error) {
	start := p.i
	p.i++
	for p.i < len(p.data) {
		switch b := p.data[p.i]; {
		case b == '\\':
			if err := p.escape(); err != nil {
				return nil, err
			}
		case b == '"':
			p.i++
			return &jnode{kind: jScalar, raw: string(p.data[start:p.i])}, nil
		case b < 0x20:
			return nil, fmt.Errorf("unescaped control character at byte %d", p.i)
		default:
			p.i++
		}
	}
	return nil, fmt.Errorf("unterminated string starting at byte %d", start)
}

func (p *jsonParser) escape() error {
	if p.i+1 >= len(p.data) {
		return fmt.Errorf("unterminated escape at byte %d", p.i)
	}
	switch p.data[p.i+1] {
	case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
		p.i += 2
		return nil
	case 'u':
		if p.i+5 >= len(p.data) {
			return fmt.Errorf("truncated unicode escape at byte %d", p.i)
		}
		for k := 2; k <= 5; k++ {
			c := p.data[p.i+k]
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
				return fmt.Errorf("invalid unicode escape at byte %d", p.i)
			}
		}
		p.i += 6
		return nil
	}
	return fmt.Errorf("invalid escape at byte %d", p.i)
}

var jsonNumberRE = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)

func (p *jsonParser) literal() (*jnode, error) {
	start := p.i
	for p.i < len(p.data) {
		switch p.data[p.i] {
		case ' ', '\t', '\n', '\r', ',', '}', ']':
			goto done
		}
		p.i++
	}
done:
	raw := string(p.data[start:p.i])
	switch raw {
	case "":
		return nil, fmt.Errorf("unexpected character at byte %d", start)
	case "true", "false", "null":
		return &jnode{kind: jScalar, raw: raw}, nil
	}
	if !jsonNumberRE.MatchString(raw) {
		return nil, fmt.Errorf("invalid JSON literal at byte %d", start)
	}
	return &jnode{kind: jScalar, raw: raw}, nil
}

func (p *jsonParser) object() (*jnode, error) {
	n := objNode()
	p.i++
	p.skipWS()
	if p.i < len(p.data) && p.data[p.i] == '}' {
		p.i++
		return n, nil
	}
	seen := map[string]bool{}
	for {
		p.skipWS()
		if p.i >= len(p.data) || p.data[p.i] != '"' {
			return nil, fmt.Errorf("expected an object key at byte %d", p.i)
		}
		keyStart := p.i
		key, err := p.str()
		if err != nil {
			return nil, err
		}
		var decoded string
		if err := json.Unmarshal([]byte(key.raw), &decoded); err != nil {
			return nil, fmt.Errorf("invalid object key at byte %d: %w", keyStart, err)
		}
		if seen[decoded] {
			return nil, fmt.Errorf("duplicate object member at byte %d", keyStart)
		}
		seen[decoded] = true
		p.skipWS()
		if p.i >= len(p.data) || p.data[p.i] != ':' {
			return nil, fmt.Errorf("expected ':' after an object key at byte %d", p.i)
		}
		p.i++
		p.skipWS()
		val, err := p.value()
		if err != nil {
			return nil, err
		}
		n.members = append(n.members, jmember{keyRaw: key.raw, key: decoded, val: val})
		p.skipWS()
		if p.i >= len(p.data) {
			return nil, fmt.Errorf("unterminated object at byte %d", p.i)
		}
		switch p.data[p.i] {
		case ',':
			p.i++
		case '}':
			p.i++
			return n, nil
		default:
			return nil, fmt.Errorf("expected ',' or '}' in an object at byte %d", p.i)
		}
	}
}

func (p *jsonParser) array() (*jnode, error) {
	n := arrNode()
	p.i++
	p.skipWS()
	if p.i < len(p.data) && p.data[p.i] == ']' {
		p.i++
		return n, nil
	}
	for {
		p.skipWS()
		v, err := p.value()
		if err != nil {
			return nil, err
		}
		n.elems = append(n.elems, v)
		p.skipWS()
		if p.i >= len(p.data) {
			return nil, fmt.Errorf("unterminated array at byte %d", p.i)
		}
		switch p.data[p.i] {
		case ',':
			p.i++
		case ']':
			p.i++
			return n, nil
		default:
			return nil, fmt.Errorf("expected ',' or ']' in an array at byte %d", p.i)
		}
	}
}

func detectIndent(data []byte) string {
	for _, line := range strings.Split(string(data), "\n") {
		if line == "" {
			continue
		}
		if line[0] == ' ' || line[0] == '\t' {
			i := 0
			for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
				i++
			}
			return line[:i]
		}
	}
	return "  "
}

type jsonWriter struct {
	b    strings.Builder
	max  int
	over bool
}

func (w *jsonWriter) writeString(s string) {
	if w.over {
		return
	}
	if w.max > 0 && w.b.Len()+len(s) > w.max {
		w.over = true
		return
	}
	w.b.WriteString(s)
}

func (w *jsonWriter) writeByte(c byte) {
	if w.over {
		return
	}
	if w.max > 0 && w.b.Len()+1 > w.max {
		w.over = true
		return
	}
	w.b.WriteByte(c)
}

func encodeJSON(n *jnode, unit string, trailingNewline bool) ([]byte, error) {
	w := &jsonWriter{max: MaxConfigSize}
	encodeNode(n, unit, 0, w)
	if trailingNewline {
		w.writeByte('\n')
	}
	if w.over {
		return nil, fmt.Errorf("the formatted config would be larger than %d bytes; refusing", MaxConfigSize)
	}
	return []byte(w.b.String()), nil
}

func encodeNode(n *jnode, unit string, depth int, w *jsonWriter) {
	pad := strings.Repeat(unit, depth+1)
	closePad := strings.Repeat(unit, depth)
	switch n.kind {
	case jScalar:
		w.writeString(n.raw)
	case jObject:
		if len(n.members) == 0 {
			w.writeString("{}")
			return
		}
		w.writeString("{\n")
		for i, m := range n.members {
			w.writeString(pad)
			w.writeString(m.keyRaw)
			w.writeString(": ")
			encodeNode(m.val, unit, depth+1, w)
			if i < len(n.members)-1 {
				w.writeByte(',')
			}
			w.writeByte('\n')
		}
		w.writeString(closePad)
		w.writeByte('}')
	case jArray:
		if len(n.elems) == 0 {
			w.writeString("[]")
			return
		}
		w.writeString("[\n")
		for i, e := range n.elems {
			w.writeString(pad)
			encodeNode(e, unit, depth+1, w)
			if i < len(n.elems)-1 {
				w.writeByte(',')
			}
			w.writeByte('\n')
		}
		w.writeString(closePad)
		w.writeByte(']')
	}
}

func parseEmptyObject(body string) (*jnode, error) {
	if strings.TrimSpace(body) == "" {
		return objNode(), nil
	}
	n, err := parseJSON([]byte(body))
	if err != nil {
		return nil, err
	}
	if n.kind != jObject {
		return nil, errors.New("top-level JSON value is not an object")
	}
	return n, nil
}

func scalarString(n *jnode) string {
	if n == nil || n.kind != jScalar || !strings.HasPrefix(n.raw, `"`) {
		return ""
	}
	var s string
	if json.Unmarshal([]byte(n.raw), &s) != nil {
		return ""
	}
	return s
}

func stringArray(n *jnode) ([]string, bool) {
	if n == nil || n.kind != jArray {
		return nil, false
	}
	out := make([]string, 0, len(n.elems))
	for _, el := range n.elems {
		if el.kind != jScalar || !strings.HasPrefix(el.raw, `"`) {
			return nil, false
		}
		out = append(out, scalarString(el))
	}
	return out, true
}

func canonicalNode(n *jnode) string {
	var b strings.Builder
	writeCanonical(&b, n)
	return b.String()
}

func canonicalScalar(raw string) string {
	if !strings.HasPrefix(raw, `"`) {
		return raw
	}
	var s string
	if json.Unmarshal([]byte(raw), &s) != nil {
		return raw
	}
	return jsonQuote(s)
}

func writeCanonical(b *strings.Builder, n *jnode) {
	if n == nil {
		return
	}
	switch n.kind {
	case jScalar:
		b.WriteString(canonicalScalar(n.raw))
	case jObject:
		members := append([]jmember(nil), n.members...)
		sort.SliceStable(members, func(i, j int) bool { return members[i].key < members[j].key })
		b.WriteByte('{')
		for i, m := range members {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(jsonQuote(m.key))
			b.WriteByte(':')
			writeCanonical(b, m.val)
		}
		b.WriteByte('}')
	case jArray:
		b.WriteByte('[')
		for i, e := range n.elems {
			if i > 0 {
				b.WriteByte(',')
			}
			writeCanonical(b, e)
		}
		b.WriteByte(']')
	}
}
