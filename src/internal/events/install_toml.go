package events

import (
	"fmt"
	"sort"
	"strings"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/tomledit"
)

// tomlBlock installs [[hooks]] tables inside a person-owned TOML file. Ownership
// is decided from each table's own decoded `command` mark — never from a
// comment — so a CLI that rewrites its config and drops every comment still
// leaves gig's hooks findable. Comment markers are still written as labels for
// humans, but they never decide anything.
type tomlBlock struct{}

// The header and key names the writer and the scanner share, so they can never
// drift apart.
const (
	tomlHooksHeader = "hooks"
	tomlKeyEvent    = "event"
	tomlKeyMatcher  = "matcher"
	tomlKeyCommand  = "command"
	tomlArrayHeader = "[[" + tomlHooksHeader + "]]"
)

func tomlBegin(tool string) string { return "# >>> gig events: " + tool + " >>>" }
func tomlEnd(tool string) string   { return "# <<< gig events: " + tool + " <<<" }

// tomlBlockText renders the marker block for the desired entries. It uses LF; the
// installer converts it to the file's own terminator style.
func tomlBlockText(tool string, entries []Entry) string {
	var b strings.Builder
	b.WriteString(tomlBegin(tool) + "\n")
	for _, e := range entries {
		b.WriteString(tomlArrayHeader + "\n")
		fmt.Fprintf(&b, "%s = %s\n", tomlKeyEvent, tomledit.BasicString(e.Event))
		if e.Matcher != "" {
			fmt.Fprintf(&b, "%s = %s\n", tomlKeyMatcher, tomledit.BasicString(e.Matcher))
		}
		fmt.Fprintf(&b, "%s = %s\n", tomlKeyCommand, tomledit.BasicString(e.Command))
		b.WriteString("\n")
	}
	b.WriteString(tomlEnd(tool) + "\n")
	return b.String()
}

// tomlHooksTable is one [[hooks]] element: its line span [start, end) and the
// keys that decide ownership and currency. bodyEnd is one past the last line of
// the complete value (the header when there are no keys).
type tomlHooksTable struct {
	start, end     int
	bodyEnd        int
	event          string
	matcher        string
	matcherPresent bool
	command        string
	extraKeys      bool
	owner          string
}

// scanTOMLTables finds every [[hooks]] table and its span.
func scanTOMLTables(lines []string) ([]tomlHooksTable, error) {
	ctx, err := tomledit.Contexts(lines)
	if err != nil {
		return nil, err
	}
	return scanTOMLTablesAt(lines, ctx)
}

func scanTOMLTablesAt(lines []string, ctx tomledit.Context) ([]tomlHooksTable, error) {
	type header struct {
		line    int
		parts   []string
		isArray bool
	}
	var headers []header
	for i, line := range lines {
		if !ctx.TopLevel[i] {
			continue
		}
		parts, isArray, ok := tomledit.ParseTableHeaderParts(line)
		if !ok {
			continue
		}
		if len(parts) >= 2 && parts[0] == tomlHooksHeader {
			return nil, fmt.Errorf("line %d: a hooks child table cannot be edited safely — refusing the file", i+1)
		}
		headers = append(headers, header{i, parts, isArray})
	}
	var tables []tomlHooksTable
	for hi, h := range headers {
		if !h.isArray || len(h.parts) != 1 || h.parts[0] != tomlHooksHeader {
			continue
		}
		end := len(lines)
		if hi+1 < len(headers) {
			end = headers[hi+1].line
		}
		tb, err := parseTOMLHooksTable(lines, ctx, h.line, end)
		if err != nil {
			return nil, err
		}
		tables = append(tables, tb)
	}
	return tables, nil
}

// parseTOMLHooksTable reads the keys of one hooks table.
func parseTOMLHooksTable(lines []string, ctx tomledit.Context, start, end int) (tomlHooksTable, error) {
	tb := tomlHooksTable{start: start, end: end, bodyEnd: start + 1}
	for i := start + 1; i < end; i++ {
		if !ctx.TopLevel[i] {
			continue
		}
		key, val, isString, ok, _, err := parseTOMLAssignmentAt(lines, i)
		if err != nil {
			return tb, err
		}
		if !ok {
			continue
		}
		switch key {
		case tomlKeyEvent:
			if isString {
				tb.event = val
			}
		case tomlKeyMatcher:
			tb.matcherPresent = true
			if isString {
				tb.matcher = val
			}
		case tomlKeyCommand:
			if isString {
				tb.command = val
			}
		default:
			tb.extraKeys = true
		}
		bodyEnd := i + 1
		for bodyEnd < end && !ctx.TopLevel[bodyEnd] {
			bodyEnd++
		}
		tb.bodyEnd = bodyEnd
		i = bodyEnd - 1
	}
	tb.owner = MarkedTool(tb.command)
	return tb, nil
}

// parseTOMLAssignmentAt parses the assignment starting on line i.
func parseTOMLAssignmentAt(lines []string, i int) (key, value string, isString, ok bool, next int, err error) {
	line := lines[i]
	s := strings.TrimLeft(line, " \t")
	if s == "" || s[0] == '#' {
		return "", "", false, false, i + 1, nil
	}
	parts, rest, kok, kerr := tomledit.ParseKeyParts(s)
	if !kok {
		if kerr != nil {
			return "", "", false, false, i + 1, fmt.Errorf("line %d: %w", i+1, kerr)
		}
		return "", "", false, false, i + 1, nil
	}
	rest = strings.TrimLeft(rest, " \t")
	if !strings.HasPrefix(rest, "=") {
		return "", "", false, false, i + 1, nil
	}
	rest = strings.TrimLeft(rest[1:], " \t")
	if rest == "" {
		return "", "", false, false, i + 1, fmt.Errorf("line %d: a TOML key has no value", i+1)
	}
	key = strings.Join(parts, ".")
	if rest[0] != '"' && rest[0] != '\'' {
		return key, "", false, true, i + 1, nil
	}
	if strings.HasPrefix(rest, `"""`) || strings.HasPrefix(rest, "'''") {
		start := len(line) - len(rest)
		if key == tomlKeyCommand {
			return "", "", false, false, i + 1, fmt.Errorf("line %d: a multiline command cannot be inspected safely", i+1)
		}
		capture := key == tomlKeyEvent || key == tomlKeyMatcher
		val, endLine, derr := tomledit.ScanMultiline(lines, i, start, capture)
		if derr != nil {
			return "", "", false, false, i + 1, fmt.Errorf("line %d: %w", endLine+1, derr)
		}
		if capture {
			return key, val, true, true, endLine + 1, nil
		}
		return key, "", false, true, endLine + 1, nil
	}
	val, end, derr := tomledit.DecodeValueString(rest, 0)
	if derr != nil {
		return "", "", false, false, i + 1, fmt.Errorf("line %d: %w", i+1, derr)
	}
	if after := strings.TrimLeft(rest[end:], " \t"); after != "" && after[0] != '#' {
		return "", "", false, false, i + 1, fmt.Errorf("line %d: unexpected text after a TOML string value", i+1)
	}
	return key, val, true, true, i + 1, nil
}

// tomlRemoval is one tool's owned tables and marker labels taken out of a file.
type tomlRemoval struct {
	parts    []string
	removed  int
	insertAt int
}

// removeOwnedTOML deletes every hooks table owned by tool and this tool's marker
// lines that no longer enclose content.
func removeOwnedTOML(content, tool string) (tomlRemoval, error) {
	parts := tomledit.Parts(content)
	lines := make([]string, len(parts))
	for i, p := range parts {
		lines[i] = tomledit.LineText(p)
	}
	ctx, err := tomledit.Contexts(lines)
	if err != nil {
		return tomlRemoval{}, err
	}
	tables, err := scanTOMLTablesAt(lines, ctx)
	if err != nil {
		return tomlRemoval{}, err
	}
	protected := make([]bool, len(parts))
	for i := len(parts); i > 0 && tomledit.IsBlank(lines[i-1]); i-- {
		protected[i-1] = true
	}
	owned := make([]bool, len(parts))
	removed := 0
	for _, tb := range tables {
		if tb.owner != tool {
			continue
		}
		removed++
		for i := tb.start; i < tb.bodyEnd; i++ {
			if ctx.Outside[i] && foreignGigMarker(lines[i], tool) {
				continue
			}
			owned[i] = true
		}
	}
	for i := range owned {
		if protected[i] {
			owned[i] = false
		}
	}
	surviving := make([]int, 0, len(parts))
	for i := range parts {
		if !owned[i] {
			surviving = append(surviving, i)
		}
	}
	keep := surviving
	insertOriginal := -1
	for {
		next, droppedBegin, changed := cleanupTOMLMarkersOnce(lines, ctx, keep, tool)
		keep = next
		if droppedBegin >= 0 && (insertOriginal < 0 || droppedBegin < insertOriginal) {
			insertOriginal = droppedBegin
		}
		if !changed {
			break
		}
	}
	keep = tomledit.CollapseBlankGaps(lines, keep, protected)
	out := make([]string, len(keep))
	for i, idx := range keep {
		out[i] = parts[idx]
	}
	insertAt := -1
	if insertOriginal >= 0 {
		insertAt = 0
		for _, idx := range keep {
			if idx >= insertOriginal {
				break
			}
			insertAt++
		}
	}
	return tomlRemoval{parts: out, removed: removed, insertAt: insertAt}, nil
}

func cleanupTOMLMarkersOnce(lines []string, ctx tomledit.Context, keep []int, tool string) (out []int, droppedBegin int, changed bool) {
	droppedBegin = -1
	drop := make(map[int]bool)
	note := func(idx int) {
		if droppedBegin < 0 || idx < droppedBegin {
			droppedBegin = idx
		}
	}
	type open struct {
		pos       int
		contentAt int
	}
	var stack []open
	content := 0
	for pos, idx := range keep {
		if !ctx.Outside[idx] {
			continue
		}
		switch strings.TrimSpace(lines[idx]) {
		case tomlBegin(tool):
			stack = append(stack, open{pos: pos, contentAt: content})
		case tomlEnd(tool):
			if len(stack) == 0 {
				drop[idx] = true
				continue
			}
			o := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if content == o.contentAt {
				for r := o.pos; r <= pos; r++ {
					drop[keep[r]] = true
				}
				note(keep[o.pos])
			}
		default:
			if !tomledit.IsBlank(lines[idx]) {
				content++
			}
		}
	}
	for _, o := range stack {
		drop[keep[o.pos]] = true
		note(keep[o.pos])
	}
	out = make([]int, 0, len(keep))
	for _, idx := range keep {
		if drop[idx] {
			changed = true
			continue
		}
		out = append(out, idx)
	}
	return out, droppedBegin, changed
}

func tomlMarkerTool(line string) (tool string, ok bool) {
	t := strings.TrimSpace(line)
	for _, m := range []struct{ prefix, suffix string }{
		{"# >>> gig events:", " >>>"},
		{"# <<< gig events:", " <<<"},
	} {
		rest, found := strings.CutPrefix(t, m.prefix)
		if !found {
			continue
		}
		rest, found = strings.CutPrefix(rest, " ")
		if !found {
			return "", false
		}
		name, found := strings.CutSuffix(rest, m.suffix)
		if !found || !ValidTool(name) {
			return "", false
		}
		return name, true
	}
	return "", false
}

func foreignGigMarker(line, tool string) bool {
	other, ok := tomlMarkerTool(line)
	return ok && other != tool
}

func tomlSafeInsert(lines []string, at int) bool {
	if at < 0 || at > len(lines) {
		return false
	}
	ctx, err := tomledit.Contexts(lines)
	if err != nil {
		return false
	}
	if at == len(lines) {
		return true
	}
	if !ctx.TopLevel[at] {
		return false
	}
	for i := at; i < len(lines); i++ {
		if tomledit.IsBlank(lines[i]) || tomledit.IsComment(lines[i]) {
			continue
		}
		_, _, ok := tomledit.ParseTableHeader(lines[i])
		return ok
	}
	return true
}

func insertTOMLBlock(parts []string, at int, block, style string) string {
	if style == "\r\n" {
		block = strings.ReplaceAll(block, "\n", "\r\n")
	}
	blockParts := strings.SplitAfter(block, "\n")
	if len(blockParts) > 0 && blockParts[len(blockParts)-1] == "" {
		blockParts = blockParts[:len(blockParts)-1]
	}
	if at < 0 || at > len(parts) {
		at = len(parts)
		if at > 0 && parts[at-1] == "" {
			at--
		}
	}
	out := make([]string, 0, len(parts)+len(blockParts))
	for i, p := range parts {
		if i == at && i > 0 && !tomledit.Terminated(out[len(out)-1]) {
			out[len(out)-1] += style
		}
		out = append(out, p)
	}
	if at == len(parts) && len(out) > 0 && !tomledit.Terminated(out[len(out)-1]) {
		out[len(out)-1] += style
	}
	joined := make([]string, 0, len(out)+len(blockParts))
	joined = append(joined, out[:at]...)
	joined = append(joined, blockParts...)
	joined = append(joined, out[at:]...)
	return strings.Join(joined, "")
}

func (tomlBlock) Install(def *clis.Definition, tool string, argv []string, dryRun bool) (InstallResult, error) {
	path, err := EventPath(def)
	if err != nil {
		return InstallResult{Path: path}, err
	}
	desired := BuildEntries(def, tool, argv)
	block := tomlBlockText(tool, desired)
	changed, err := withConfig(path, dryRun, 0o600, func(cur []byte, exists bool) ([]byte, error) {
		removal, err := removeOwnedTOML(string(cur), tool)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		at := removal.insertAt
		lines := make([]string, len(removal.parts))
		for i, p := range removal.parts {
			lines[i] = tomledit.LineText(p)
		}
		if !tomlSafeInsert(lines, at) {
			at = -1
		}
		return []byte(insertTOMLBlock(removal.parts, at, block, tomledit.TermStyle(removal.parts))), nil
	})
	if err != nil {
		return InstallResult{Path: path}, err
	}
	return InstallResult{Path: path, Action: installAction(changed, dryRun), Entries: desired}, nil
}

func (tomlBlock) Remove(def *clis.Definition, tool string, dryRun bool) (RemoveResult, error) {
	path, err := EventPath(def)
	if err != nil {
		return RemoveResult{Path: path}, err
	}
	removed := 0
	changed, err := withConfig(path, dryRun, 0o600, func(cur []byte, exists bool) ([]byte, error) {
		if !exists {
			return cur, nil
		}
		removal, err := removeOwnedTOML(string(cur), tool)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		removed = removal.removed
		return []byte(strings.Join(removal.parts, "")), nil
	})
	if err != nil {
		return RemoveResult{Path: path}, err
	}
	return RemoveResult{Path: path, Action: removeAction(changed, dryRun), Removed: removed}, nil
}

func (tomlBlock) Present(def *clis.Definition) (Snapshot, error) {
	path, err := EventPath(def)
	if err != nil {
		return problemSnapshot(def, err), nil
	}
	target, found, err := resolveConfig(path)
	if err != nil {
		return problemSnapshot(def, err), nil
	}
	content, exists, err := readConfig(target)
	snap := Snapshot{Path: path, Found: found, Entries: map[string][]Entry{}, Problems: map[string]string{}}
	if err != nil {
		snap.Problems[problemAll] = err.Error()
		return snap, nil
	}
	tools := map[string]bool{}
	if exists {
		snap.Body = content
		parts := tomledit.Parts(content)
		lines := make([]string, len(parts))
		for i, p := range parts {
			lines[i] = tomledit.LineText(p)
		}
		tables, err := scanTOMLTables(lines)
		if err != nil {
			snap.Problems[problemAll] = err.Error()
			return snap, nil
		}
		for _, tb := range tables {
			if tb.owner == "" {
				continue
			}
			tools[tb.owner] = true
			snap.Entries[tb.owner] = append(snap.Entries[tb.owner], tomlEntry(tb))
		}
	}
	snap.Tools = sortedKeys(tools)
	return snap, nil
}

func (tomlBlock) CurrentFrom(snap Snapshot, def *clis.Definition, tool string, argv []string) bool {
	if !snap.Found {
		return false
	}
	return sameTOMLHooks(snap.Entries[tool], BuildEntries(def, tool, argv))
}

func tomlEntry(tb tomlHooksTable) Entry {
	return Entry{
		Event:          tb.event,
		Matcher:        tb.matcher,
		MatcherPresent: tb.matcherPresent,
		Command:        tb.command,
		ExtraKeys:      tb.extraKeys,
	}
}

func sameTOMLHooks(got, want []Entry) bool {
	if len(got) != len(want) {
		return false
	}
	key := func(e Entry) string {
		return e.Event + "\x00" + boolMark(e.MatcherPresent) + e.Matcher + "\x00" + e.Command
	}
	as := make([]string, len(got))
	bs := make([]string, len(want))
	for i, e := range got {
		if e.ExtraKeys {
			return false
		}
		as[i] = key(e)
	}
	for i, e := range want {
		bs[i] = key(e)
	}
	sort.Strings(as)
	sort.Strings(bs)
	for i := range as {
		if as[i] != bs[i] {
			return false
		}
	}
	return true
}

func init() { registerInstaller(clis.InstallerTOMLBlock, func() installer { return tomlBlock{} }) }
