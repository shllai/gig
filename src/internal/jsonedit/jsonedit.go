// Package jsonedit implements an order-preserving JSON parser, tree editor,
// bounded encoder, and canonical comparator without HTML escaping.
package jsonedit

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Kind identifies a JSON node kind.
type Kind int

const (
	Scalar Kind = iota
	Object
	Array
)

// Member is one key/value pair inside a JSON Object node.
type Member struct {
	KeyRaw string
	Key    string // decoded key for matching
	Val    *Node
}

// Node is one value in an order-preserving JSON tree.
type Node struct {
	Kind    Kind
	Raw     string // Scalar: exact source text
	Members []Member
	Elems   []*Node
}

// Quote renders s as a JSON string without HTML escaping (preserving &, <, >).
func Quote(s string) string {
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

// Str constructs a string Scalar node.
func Str(s string) *Node { return &Node{Kind: Scalar, Raw: Quote(s)} }

// Raw constructs a Scalar node from raw JSON literal text.
func Raw(s string) *Node { return &Node{Kind: Scalar, Raw: s} }

// Obj constructs an empty Object node.
func Obj() *Node { return &Node{Kind: Object} }

// Arr constructs an empty Array node.
func Arr() *Node { return &Node{Kind: Array} }

// Get returns the member named key on an Object node, or nil.
func (n *Node) Get(key string) *Node {
	if n == nil || n.Kind != Object {
		return nil
	}
	for _, m := range n.Members {
		if m.Key == key {
			return m.Val
		}
	}
	return nil
}

// Set replaces key's value in place or appends it, preserving key order.
func (n *Node) Set(key string, val *Node) {
	for i := range n.Members {
		if n.Members[i].Key == key {
			n.Members[i].Val = val
			return
		}
	}
	n.Members = append(n.Members, Member{KeyRaw: Quote(key), Key: key, Val: val})
}

// Del removes key from an Object node and reports whether it was present.
func (n *Node) Del(key string) bool {
	for i := range n.Members {
		if n.Members[i].Key == key {
			n.Members = append(n.Members[:i], n.Members[i+1:]...)
			return true
		}
	}
	return false
}

// ScalarString decodes a string Scalar node, returning "" for non-strings.
func (n *Node) ScalarString() string {
	if n == nil || n.Kind != Scalar || !strings.HasPrefix(n.Raw, `"`) {
		return ""
	}
	var s string
	if json.Unmarshal([]byte(n.Raw), &s) != nil {
		return ""
	}
	return s
}

// StringArray decodes an Array node whose elements are all string scalars.
func (n *Node) StringArray() ([]string, bool) {
	if n == nil || n.Kind != Array {
		return nil, false
	}
	out := make([]string, 0, len(n.Elems))
	for _, el := range n.Elems {
		if el.Kind != Scalar || !strings.HasPrefix(el.Raw, `"`) {
			return nil, false
		}
		out = append(out, el.ScalarString())
	}
	return out, true
}

type parser struct {
	data []byte
	i    int
}

// Parse parses a JSON document into an order-preserving Node tree, refusing
// duplicate object members and trailing garbage.
func Parse(data []byte) (*Node, error) {
	p := &parser{data: data}
	p.skipWS()
	n, err := p.value()
	if err != nil {
		return nil, err
	}
	p.skipWS()
	if p.i != len(p.data) {
		return nil, fmt.Errorf("unexpected data after the top-level JSON value at byte %d", p.i)
	}
	return n, nil
}

// ParseEmptyObject parses body as a JSON object, treating empty or whitespace as `{}`.
func ParseEmptyObject(body string) (*Node, error) {
	if strings.TrimSpace(body) == "" {
		return Obj(), nil
	}
	n, err := Parse([]byte(body))
	if err != nil {
		return nil, err
	}
	if n.Kind != Object {
		return nil, errors.New("the top-level JSON value is not an object")
	}
	return n, nil
}

func (p *parser) skipWS() {
	for p.i < len(p.data) {
		switch p.data[p.i] {
		case ' ', '\t', '\n', '\r':
			p.i++
		default:
			return
		}
	}
}

func (p *parser) value() (*Node, error) {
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

func (p *parser) str() (*Node, error) {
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
			return &Node{Kind: Scalar, Raw: string(p.data[start:p.i])}, nil
		case b < 0x20:
			return nil, fmt.Errorf("unescaped control character at byte %d", p.i)
		default:
			p.i++
		}
	}
	return nil, fmt.Errorf("unterminated string starting at byte %d", start)
}

func (p *parser) escape() error {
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

var numberRE = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)

func (p *parser) literal() (*Node, error) {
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
		return &Node{Kind: Scalar, Raw: raw}, nil
	}
	if !numberRE.MatchString(raw) {
		return nil, fmt.Errorf("invalid JSON literal at byte %d", start)
	}
	return &Node{Kind: Scalar, Raw: raw}, nil
}

func (p *parser) object() (*Node, error) {
	n := Obj()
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
		if err := json.Unmarshal([]byte(key.Raw), &decoded); err != nil {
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
		n.Members = append(n.Members, Member{KeyRaw: key.Raw, Key: decoded, Val: val})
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

func (p *parser) array() (*Node, error) {
	n := Arr()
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
		n.Elems = append(n.Elems, v)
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

// DetectIndent returns the indent unit of the first indented line, or two spaces.
func DetectIndent(data []byte) string {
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

type writer struct {
	b    strings.Builder
	max  int
	over bool
}

func (w *writer) writeString(s string) {
	if w.over {
		return
	}
	if w.max > 0 && w.b.Len()+len(s) > w.max {
		w.over = true
		return
	}
	w.b.WriteString(s)
}

func (w *writer) writeByte(c byte) {
	if w.over {
		return
	}
	if w.max > 0 && w.b.Len()+1 > w.max {
		w.over = true
		return
	}
	w.b.WriteByte(c)
}

// Encode renders n with unit indentation and optional trailing newline,
// refusing output larger than maxBytes when maxBytes > 0.
func Encode(n *Node, unit string, trailingNewline bool, maxBytes int) ([]byte, error) {
	w := &writer{max: maxBytes}
	encodeNode(n, unit, 0, w)
	if trailingNewline {
		w.writeByte('\n')
	}
	if w.over {
		return nil, fmt.Errorf("the formatted config would be larger than %d bytes; refusing", maxBytes)
	}
	return []byte(w.b.String()), nil
}

func encodeNode(n *Node, unit string, depth int, w *writer) {
	pad := strings.Repeat(unit, depth+1)
	closePad := strings.Repeat(unit, depth)
	switch n.Kind {
	case Scalar:
		w.writeString(n.Raw)
	case Object:
		if len(n.Members) == 0 {
			w.writeString("{}")
			return
		}
		w.writeString("{\n")
		for i, m := range n.Members {
			w.writeString(pad)
			w.writeString(m.KeyRaw)
			w.writeString(": ")
			encodeNode(m.Val, unit, depth+1, w)
			if i < len(n.Members)-1 {
				w.writeByte(',')
			}
			w.writeByte('\n')
		}
		w.writeString(closePad)
		w.writeByte('}')
	case Array:
		if len(n.Elems) == 0 {
			w.writeString("[]")
			return
		}
		w.writeString("[\n")
		for i, e := range n.Elems {
			w.writeString(pad)
			encodeNode(e, unit, depth+1, w)
			if i < len(n.Elems)-1 {
				w.writeByte(',')
			}
			w.writeByte('\n')
		}
		w.writeString(closePad)
		w.writeByte(']')
	}
}

// Canonical renders n as a key-order-insensitive canonical string over decoded
// typed JSON values.
func Canonical(n *Node) string {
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
	return Quote(s)
}

func writeCanonical(b *strings.Builder, n *Node) {
	if n == nil {
		return
	}
	switch n.Kind {
	case Scalar:
		b.WriteString(canonicalScalar(n.Raw))
	case Object:
		members := append([]Member(nil), n.Members...)
		sort.SliceStable(members, func(i, j int) bool { return members[i].Key < members[j].Key })
		b.WriteByte('{')
		for i, m := range members {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(Quote(m.Key))
			b.WriteByte(':')
			writeCanonical(b, m.Val)
		}
		b.WriteByte('}')
	case Array:
		b.WriteByte('[')
		for i, e := range n.Elems {
			if i > 0 {
				b.WriteByte(',')
			}
			writeCanonical(b, e)
		}
		b.WriteByte(']')
	}
}
