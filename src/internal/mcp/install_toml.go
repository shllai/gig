package mcp

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/sahil87/gig/internal/clis"
)

type tomlInstaller struct{}

type tomlTableSpan struct {
	start, end int
	bodyEnd    int
	parts      []string
	isArray    bool
}

type tomlServerData struct {
	owner      string
	command    string
	args       []string
	hasArgs    bool
	url        string
	env        map[string]string
	envKeys    []string
	headerKeys []string
	extraKeys  bool
	spans      []tomlTableSpan
}

func scanTOMLTableSpans(lines []string, ctx tomlContext) []tomlTableSpan {
	type hdr struct {
		line    int
		parts   []string
		isArray bool
	}
	var hdrs []hdr
	for i, line := range lines {
		if !ctx.topLevel[i] {
			continue
		}
		parts, isArray, ok := parseTOMLTableHeaderParts(line)
		if ok {
			hdrs = append(hdrs, hdr{i, parts, isArray})
		}
	}
	spans := make([]tomlTableSpan, len(hdrs))
	for i, h := range hdrs {
		end := len(lines)
		if i+1 < len(hdrs) {
			end = hdrs[i+1].line
		}
		bodyEnd := h.line + 1
		for l := h.line + 1; l < end; l++ {
			if !ctx.topLevel[l] {
				continue
			}
			trimmed := strings.TrimLeft(lines[l], " \t")
			if trimmed == "" || trimmed[0] == '#' {
				continue
			}
			nextTop := l + 1
			for nextTop < end && !ctx.topLevel[nextTop] {
				nextTop++
			}
			bodyEnd = nextTop
		}
		spans[i] = tomlTableSpan{start: h.line, end: end, bodyEnd: bodyEnd, parts: h.parts, isArray: h.isArray}
	}
	return spans
}

func parseTOMLServers(lines []string, ctx tomlContext, dotKey string) (order []string, data map[string]*tomlServerData, err error) {
	keyParts := strings.Split(dotKey, ".")
	spans := scanTOMLTableSpans(lines, ctx)
	data = map[string]*tomlServerData{}
	ensure := func(name string) *tomlServerData {
		if d, ok := data[name]; ok {
			return d
		}
		d := &tomlServerData{env: map[string]string{}}
		data[name] = d
		order = append(order, name)
		return d
	}

	// Check root-level dotted keys (e.g. mcp_servers.linear.command = "...").
	firstHeader := len(lines)
	if len(spans) > 0 {
		firstHeader = spans[0].start
	}
	for i := 0; i < firstHeader; i++ {
		if !ctx.topLevel[i] {
			continue
		}
		trimmed := strings.TrimLeft(lines[i], " \t")
		if trimmed == "" || trimmed[0] == '#' {
			continue
		}
		parts, rest, kok, kerr := parseTOMLKeyParts(trimmed)
		if kerr != nil || !kok || !strings.HasPrefix(strings.TrimLeft(rest, " \t"), "=") {
			continue
		}
		if len(parts) > len(keyParts) && slices.Equal(parts[:len(keyParts)], keyParts) {
			d := ensure(parts[len(keyParts)])
			d.extraKeys = true
		}
	}

	for _, sp := range spans {
		if len(sp.parts) < len(keyParts) || !slices.Equal(sp.parts[:len(keyParts)], keyParts) {
			continue
		}
		if len(sp.parts) == len(keyParts) {
			// Direct keys inside [mcp_servers]
			if err := parseDirectKeyTable(lines, ctx, sp, ensure); err != nil {
				return nil, nil, err
			}
			continue
		}
		srvName := sp.parts[len(keyParts)]
		d := ensure(srvName)
		d.spans = append(d.spans, sp)
		sub := sp.parts[len(keyParts)+1:]
		switch {
		case len(sub) == 0 && !sp.isArray:
			parseServerMainTable(lines, ctx, sp, d)
		case len(sub) == 1 && sub[0] == "env" && !sp.isArray:
			parseServerEnvTable(lines, ctx, sp, d)
		case len(sub) == 1 && (sub[0] == "http_headers" || sub[0] == "headers") && !sp.isArray:
			parseServerHeadersTable(lines, ctx, sp, d)
		default:
			d.extraKeys = true
		}
	}
	return order, data, nil
}

func parseDirectKeyTable(lines []string, ctx tomlContext, sp tomlTableSpan, ensure func(string) *tomlServerData) error {
	for i := sp.start + 1; i < sp.end; i++ {
		if !ctx.topLevel[i] {
			continue
		}
		trimmed := strings.TrimLeft(lines[i], " \t")
		if trimmed == "" || trimmed[0] == '#' {
			continue
		}
		parts, rest, kok, kerr := parseTOMLKeyParts(trimmed)
		if kerr != nil || !kok {
			continue
		}
		rest = strings.TrimLeft(rest, " \t")
		if !strings.HasPrefix(rest, "=") {
			continue
		}
		d := ensure(parts[0])
		d.extraKeys = true
		if len(parts) == 1 {
			if kv, _, ok := parseTOMLInlineTable(rest[1:]); ok {
				if owner := kv[OwnerField]; owner != "" {
					d.owner = owner
				}
			}
		}
	}
	return nil
}

func parseServerMainTable(lines []string, ctx tomlContext, sp tomlTableSpan, d *tomlServerData) {
	for i := sp.start + 1; i < sp.end; i++ {
		if !ctx.topLevel[i] {
			continue
		}
		trimmed := strings.TrimLeft(lines[i], " \t")
		if trimmed == "" || trimmed[0] == '#' {
			continue
		}
		parts, rest, kok, kerr := parseTOMLKeyParts(trimmed)
		if kerr != nil || !kok {
			continue
		}
		rest = strings.TrimLeft(rest, " \t")
		if !strings.HasPrefix(rest, "=") {
			continue
		}
		valText := strings.TrimLeft(rest[1:], " \t")
		key := strings.Join(parts, ".")
		switch key {
		case OwnerField:
			if v, ok := decodeTOMLSingleString(valText); ok {
				d.owner = v
			}
		case "command":
			if v, ok := decodeTOMLSingleString(valText); ok {
				d.command = v
			} else {
				d.extraKeys = true
			}
		case "args":
			d.hasArgs = true
			if arr, ok := parseTOMLStringArray(lines, i, valText); ok {
				d.args = arr
			} else {
				d.extraKeys = true
			}
		case "url":
			if v, ok := decodeTOMLSingleString(valText); ok {
				d.url = v
			} else {
				d.extraKeys = true
			}
		case "env":
			if kv, keys, ok := parseTOMLInlineTable(valText); ok {
				for _, k := range keys {
					d.envKeys = append(d.envKeys, k)
					if v, has := kv[k]; has {
						d.env[k] = v
					}
				}
			}
			d.extraKeys = true // inline env differs from [mcp_servers.<name>.env] subtable
		case "headers", "http_headers":
			if _, keys, ok := parseTOMLInlineTable(valText); ok {
				d.headerKeys = append(d.headerKeys, keys...)
			}
			d.extraKeys = true
		default:
			d.extraKeys = true
		}
	}
}

func parseServerEnvTable(lines []string, ctx tomlContext, sp tomlTableSpan, d *tomlServerData) {
	for i := sp.start + 1; i < sp.end; i++ {
		if !ctx.topLevel[i] {
			continue
		}
		trimmed := strings.TrimLeft(lines[i], " \t")
		if trimmed == "" || trimmed[0] == '#' {
			continue
		}
		parts, rest, kok, kerr := parseTOMLKeyParts(trimmed)
		if kerr != nil || !kok || len(parts) != 1 {
			continue
		}
		rest = strings.TrimLeft(rest, " \t")
		if !strings.HasPrefix(rest, "=") {
			continue
		}
		k := parts[0]
		d.envKeys = append(d.envKeys, k)
		if v, ok := decodeTOMLSingleString(rest[1:]); ok {
			d.env[k] = v
		} else {
			d.extraKeys = true
		}
	}
}

func parseServerHeadersTable(lines []string, ctx tomlContext, sp tomlTableSpan, d *tomlServerData) {
	for i := sp.start + 1; i < sp.end; i++ {
		if !ctx.topLevel[i] {
			continue
		}
		trimmed := strings.TrimLeft(lines[i], " \t")
		if trimmed == "" || trimmed[0] == '#' {
			continue
		}
		parts, rest, kok, kerr := parseTOMLKeyParts(trimmed)
		if kerr != nil || !kok || len(parts) != 1 {
			continue
		}
		rest = strings.TrimLeft(rest, " \t")
		if !strings.HasPrefix(rest, "=") {
			continue
		}
		d.headerKeys = append(d.headerKeys, parts[0])
	}
}

func formatTOMLServerHeader(dotKey, name string, sub ...string) string {
	segs := strings.Split(dotKey, ".")
	parts := make([]string, 0, len(segs)+1+len(sub))
	for _, s := range segs {
		parts = append(parts, formatTOMLKey(s))
	}
	parts = append(parts, formatTOMLKey(name))
	for _, s := range sub {
		parts = append(parts, formatTOMLKey(s))
	}
	return "[" + strings.Join(parts, ".") + "]"
}

func renderTOMLServerBlock(dotKey, name, tool string, spec ServerSpec) string {
	var b strings.Builder
	b.WriteString(formatTOMLServerHeader(dotKey, name) + "\n")
	switch spec.Transport {
	case TransportStdio:
		fmt.Fprintf(&b, "command = %s\n", tomlBasicString(spec.Argv[0]))
		if len(spec.Argv) > 1 {
			elems := make([]string, len(spec.Argv)-1)
			for i, a := range spec.Argv[1:] {
				elems[i] = tomlBasicString(a)
			}
			fmt.Fprintf(&b, "args = [%s]\n", strings.Join(elems, ", "))
		}
	case TransportHTTP:
		fmt.Fprintf(&b, "url = %s\n", tomlBasicString(spec.URL))
	}
	fmt.Fprintf(&b, "%s = %s\n", OwnerField, tomlBasicString(tool))
	if len(spec.Env) > 0 {
		b.WriteString("\n" + formatTOMLServerHeader(dotKey, name, "env") + "\n")
		keys := make([]string, 0, len(spec.Env))
		for k := range spec.Env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "%s = %s\n", formatTOMLKey(k), tomlBasicString(spec.Env[k]))
		}
	}
	return b.String()
}

func tomlCanonicalKey(owner, command string, args []string, url string, env map[string]string, extra bool) string {
	if extra {
		return "\x00extra"
	}
	var b strings.Builder
	b.WriteString(owner)
	b.WriteByte(0)
	b.WriteString(command)
	b.WriteByte(0)
	for _, a := range args {
		b.WriteString(a)
		b.WriteByte(1)
	}
	b.WriteByte(0)
	b.WriteString(url)
	b.WriteByte(0)
	if len(env) > 0 {
		keys := make([]string, 0, len(env))
		for k := range env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			b.WriteString(k)
			b.WriteByte('=')
			b.WriteString(env[k])
			b.WriteByte(1)
		}
	}
	return b.String()
}

func desiredTOMLKey(tool string, spec ServerSpec) string {
	switch spec.Transport {
	case TransportStdio:
		return tomlCanonicalKey(tool, spec.Argv[0], spec.Argv[1:], "", spec.Env, false)
	case TransportHTTP:
		return tomlCanonicalKey(tool, "", nil, spec.URL, spec.Env, false)
	default:
		return "\x00unknown"
	}
}

func (d *tomlServerData) toPresentEntry(name string) presentEntry {
	summary := ServerSummary{
		Name:      name,
		Transport: TransportUnknown,
		Owner:     OwnerUser,
	}
	if d.owner != "" {
		summary.Owner = d.owner
	}
	if len(d.envKeys) > 0 {
		keys := slices.Clone(d.envKeys)
		sort.Strings(keys)
		summary.EnvKeys = slices.Compact(keys)
	}
	if len(d.headerKeys) > 0 {
		keys := slices.Clone(d.headerKeys)
		sort.Strings(keys)
		summary.HeaderKeys = slices.Compact(keys)
	}
	if d.command != "" {
		summary.Transport = TransportStdio
		summary.Command = append([]string{d.command}, d.args...)
	} else if d.url != "" {
		summary.Transport = TransportHTTP
		summary.URL = RedactURL(d.url)
	}
	return presentEntry{
		Summary: summary,
		Owner:   d.owner,
		RawKey:  tomlCanonicalKey(d.owner, d.command, d.args, d.url, d.env, d.extraKeys),
	}
}

func removeTOMLSpans(content string, spans []tomlTableSpan) (next string, insertAt int, parts []string, style string) {
	parts = tomlParts(content)
	style = tomlTermStyle(parts)
	lines := make([]string, len(parts))
	for i, p := range parts {
		lines[i] = tomlLineText(p)
	}
	drop := make([]bool, len(parts))
	insertOriginal := -1
	for _, sp := range spans {
		if insertOriginal < 0 || sp.start < insertOriginal {
			insertOriginal = sp.start
		}
		for i := sp.start; i < sp.bodyEnd; i++ {
			drop[i] = true
		}
	}
	// If any removed span was at the end of the file (nothing non-blank after it),
	// drop blank lines immediately preceding it so removal restores EOF cleanly.
	for _, sp := range spans {
		hasAfter := false
		for i := sp.bodyEnd; i < len(parts); i++ {
			if !drop[i] && !isBlankTOML(lines[i]) {
				hasAfter = true
				break
			}
		}
		if !hasAfter {
			for i := sp.start - 1; i >= 0 && !drop[i] && isBlankTOML(lines[i]); i-- {
				drop[i] = true
			}
		}
	}
	var keep []int
	for i := range parts {
		if !drop[i] {
			keep = append(keep, i)
		}
	}
	keep = collapseTOMLBlankGaps(lines, keep)
	outParts := make([]string, len(keep))
	for i, idx := range keep {
		outParts[i] = parts[idx]
	}
	insertAt = -1
	if insertOriginal >= 0 {
		insertAt = 0
		for _, idx := range keep {
			if idx >= insertOriginal {
				break
			}
			insertAt++
		}
	}
	return strings.Join(outParts, ""), insertAt, outParts, style
}

func collapseTOMLBlankGaps(lines []string, keep []int) []int {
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
			if !isBlankTOML(lines[keep[j]]) {
				break
			}
			left++
		}
		right := 0
		for j := i; j < len(keep); j++ {
			if keep[j] != keep[i]+right {
				break
			}
			if !isBlankTOML(lines[keep[j]]) {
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

func insertTOMLServerBlock(parts []string, at int, block, style string) string {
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
	out := make([]string, 0, len(parts)+len(blockParts)+1)
	out = append(out, parts[:at]...)
	if len(out) > 0 {
		last := out[len(out)-1]
		if !tomlTerminated(last) {
			out[len(out)-1] = last + style
		}
		// Ensure a blank separator line if the preceding line has non-blank content.
		if !isBlankTOML(tomlLineText(out[len(out)-1])) {
			out = append(out, style)
		}
	}
	out = append(out, blockParts...)
	if at < len(parts) {
		// Ensure a blank separator line before following non-blank content.
		if parts[at] != "" && !isBlankTOML(tomlLineText(parts[at])) {
			out = append(out, style)
		}
		out = append(out, parts[at:]...)
	}
	return strings.Join(out, "")
}

func (tomlInstaller) Install(def *clis.Definition, tool, name string, spec ServerSpec, dryRun bool) (installResult, error) {
	path, err := ExpandMCPPath(def)
	if err != nil {
		return installResult{Path: path}, err
	}
	block := renderTOMLServerBlock(def.MCP.Key, name, tool, spec)
	wantKey := desiredTOMLKey(tool, spec)

	changed, err := withConfig(path, dryRun, 0o600, func(cur []byte, exists bool) ([]byte, error) {
		if !exists || strings.TrimSpace(string(cur)) == "" {
			return []byte(block), nil
		}
		parts := tomlParts(string(cur))
		lines := make([]string, len(parts))
		for i, p := range parts {
			lines[i] = tomlLineText(p)
		}
		ctx, err := tomlContexts(lines)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		_, data, err := parseTOMLServers(lines, ctx, def.MCP.Key)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		var oldSpans []tomlTableSpan
		if existing, ok := data[name]; ok {
			switch {
			case existing.owner == "":
				return nil, fmt.Errorf("server %q already exists in %s and is user-owned; refusing to overwrite", name, path)
			case existing.owner != tool:
				return nil, fmt.Errorf("server %q in %s is owned by %q; refusing to overwrite", name, path, existing.owner)
			case existing.toPresentEntry(name).RawKey == wantKey && len(existing.spans) > 0:
				return cur, nil
			}
			if len(existing.spans) == 0 {
				return nil, fmt.Errorf("server %q in %s uses dotted keys; refusing to overwrite", name, path)
			}
			oldSpans = existing.spans
		}
		_, insertAt, remParts, style := removeTOMLSpans(string(cur), oldSpans)
		if len(oldSpans) == 0 {
			insertAt = -1
		}
		return []byte(insertTOMLServerBlock(remParts, insertAt, block, style)), nil
	})
	if err != nil {
		return installResult{Path: path}, err
	}
	return installResult{Path: path, Action: installAction(changed, dryRun)}, nil
}

func (tomlInstaller) Remove(def *clis.Definition, tool, name string, dryRun bool) (removeResult, error) {
	path, err := ExpandMCPPath(def)
	if err != nil {
		return removeResult{Path: path}, err
	}
	removed := 0
	changed, err := withConfig(path, dryRun, 0o600, func(cur []byte, exists bool) ([]byte, error) {
		if !exists || strings.TrimSpace(string(cur)) == "" {
			return cur, nil
		}
		parts := tomlParts(string(cur))
		lines := make([]string, len(parts))
		for i, p := range parts {
			lines[i] = tomlLineText(p)
		}
		ctx, err := tomlContexts(lines)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		order, data, err := parseTOMLServers(lines, ctx, def.MCP.Key)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		var spans []tomlTableSpan
		for _, srv := range order {
			if name != "" && srv != name {
				continue
			}
			d := data[srv]
			if d.owner == tool && len(d.spans) > 0 {
				removed++
				spans = append(spans, d.spans...)
			}
		}
		if removed == 0 {
			return cur, nil
		}
		next, _, _, _ := removeTOMLSpans(string(cur), spans)
		return []byte(next), nil
	})
	if err != nil {
		return removeResult{Path: path}, err
	}
	return removeResult{Path: path, Action: removeAction(changed, dryRun), Removed: removed}, nil
}

func (tomlInstaller) Present(def *clis.Definition) (snapshot, error) {
	path, err := ExpandMCPPath(def)
	if err != nil {
		return snapshot{Path: path, Entries: map[string]presentEntry{}, Problem: err.Error()}, nil
	}
	body, exists, err := readConfig(path)
	snap := snapshot{Path: path, Found: exists, Entries: map[string]presentEntry{}}
	if err != nil {
		snap.Problem = err.Error()
		return snap, nil
	}
	if !exists || strings.TrimSpace(body) == "" {
		return snap, nil
	}
	parts := tomlParts(body)
	lines := make([]string, len(parts))
	for i, p := range parts {
		lines[i] = tomlLineText(p)
	}
	ctx, err := tomlContexts(lines)
	if err != nil {
		snap.Problem = fmt.Sprintf("%s: %v", path, err)
		return snap, nil
	}
	order, data, err := parseTOMLServers(lines, ctx, def.MCP.Key)
	if err != nil {
		snap.Problem = fmt.Sprintf("%s: %v", path, err)
		return snap, nil
	}
	snap.Order = order
	for _, srv := range order {
		snap.Entries[srv] = data[srv].toPresentEntry(srv)
	}
	return snap, nil
}

func (tomlInstaller) CurrentEntry(entry presentEntry, _ *clis.Definition, tool, _ string, spec ServerSpec) bool {
	return entry.RawKey == desiredTOMLKey(tool, spec)
}

func init() { registerInstaller(clis.MCPInstallerTOMLTable, func() installer { return tomlInstaller{} }) }
