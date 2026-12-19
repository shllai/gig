package events

import (
	"fmt"
	"sort"
	"strings"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/jsonedit"
)

// nestedJSON installs hooks into a JSON settings file whose shape is
// hooks → <Event> → [{matcher?, hooks: [{type, command}]}]. It keeps every
// non-gig entry and its order.
type nestedJSON struct{}

// settingsRoot parses a settings body into an ordered tree. A missing or
// whitespace-only file is an empty object; anything else must parse.
func settingsRoot(path string, body []byte, exists bool) (*jsonedit.Node, error) {
	if !exists || strings.TrimSpace(string(body)) == "" {
		return jsonedit.Obj(), nil
	}
	root, err := jsonedit.ParseEmptyObject(string(body))
	if err != nil {
		return nil, fmt.Errorf("%s: existing config is not valid JSON: %w", path, err)
	}
	return root, nil
}

// readSettings reads and parses a CLI's config for a read-only snapshot. A
// missing file is an empty object; a read or parse problem is returned and
// reported by the caller rather than treated as fatal.
func readSettings(path string) (root *jsonedit.Node, body string, exists bool, err error) {
	body, exists, err = readConfig(path)
	if err != nil {
		return nil, "", false, err
	}
	root, err = settingsRoot(path, []byte(body), exists)
	if err != nil {
		return nil, "", exists, err
	}
	return root, body, exists, nil
}

func encodeSettings(root *jsonedit.Node, body string, exists bool) (string, error) {
	unit := "  "
	trailing := true
	if exists {
		unit = jsonedit.DetectIndent([]byte(body))
		trailing = strings.HasSuffix(body, "\n")
	}
	data, err := jsonedit.Encode(root, unit, trailing, MaxConfigSize)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// nestedShapeProblem returns the problem with a settings document's shape that
// install refuses to edit, or "" when the document is editable. One check
// serves install, rm and status, so a preview, a write and a report agree about
// a structure gig cannot safely change (for example `hooks` that is not an
// object, an event that is not an array, or a matcher group whose `hooks` is not
// an array). Errors name gig's own structure by position only — never a key or
// value from the person's config, which the event names would otherwise quote.
func nestedShapeProblem(root *jsonedit.Node) string {
	hooks := root.Get("hooks")
	if hooks == nil {
		return ""
	}
	if hooks.Kind != jsonedit.Object {
		return `"hooks" is not an object`
	}
	for i, ev := range hooks.Members {
		if ev.Val.Kind != jsonedit.Array {
			return fmt.Sprintf(`the hooks entry at position %d is not an array`, i+1)
		}
		for j, g := range ev.Val.Elems {
			if g.Kind != jsonedit.Object {
				continue
			}
			hs := g.Get("hooks")
			if hs != nil && hs.Kind != jsonedit.Array {
				return fmt.Sprintf(`the group at hooks entry %d position %d has a "hooks" field that is not an array`, i+1, j+1)
			}
		}
	}
	return ""
}

// handlerType reports a handler's type for comparison. An absent type is not a
// command handler here: install always writes "command", so a missing field is
// a hand-edit and must read as stale. A type that is not a string likewise can
// never equal what gig writes.
func handlerType(n *jsonedit.Node) string {
	if n == nil {
		return absentHandlerType
	}
	if n.Kind == jsonedit.Scalar && strings.HasPrefix(n.Raw, `"`) {
		return n.ScalarString()
	}
	return invalidHandlerType
}

// absentHandlerType and invalidHandlerType never equal a desired entry's type.
const (
	absentHandlerType  = "\x00absent-handler-type"
	invalidHandlerType = "\x00not-a-command-handler"
)

func (nestedJSON) Install(def *clis.Definition, tool string, argv []string, dryRun bool) (InstallResult, error) {
	path, err := EventPath(def)
	if err != nil {
		return InstallResult{Path: path}, err
	}
	desired := BuildEntries(def, tool, argv)
	changed, err := withConfig(path, dryRun, 0o600, func(cur []byte, exists bool) ([]byte, error) {
		root, err := settingsRoot(path, cur, exists)
		if err != nil {
			return nil, err
		}
		if problem := nestedShapeProblem(root); problem != "" {
			return nil, fmt.Errorf("%s: %s; refusing to change it", path, problem)
		}
		// Already exactly what install would write: keep the file (and the
		// tool's position beside another tool's) untouched.
		hooks := root.Get("hooks")
		if hooks != nil && sameEntries(presentNestedEntries(hooks, tool), nestedEntryShape(desired)) {
			return cur, nil
		}
		if hooks == nil {
			hooks = jsonedit.Obj()
		}
		stripNestedTool(hooks, tool)
		for _, e := range desired {
			if err := appendNested(hooks, e); err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}
		}
		if len(hooks.Members) > 0 {
			root.Set("hooks", hooks)
		}
		body, err := encodeSettings(root, string(cur), exists)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		return []byte(body), nil
	})
	if err != nil {
		return InstallResult{Path: path}, err
	}
	return InstallResult{Path: path, Action: installAction(changed, dryRun), Entries: desired}, nil
}

// installAction names what an edit that changed (or did not change) the file
// did.
func installAction(changed, dryRun bool) string {
	switch {
	case !changed:
		return ActionUnchanged
	case dryRun:
		return ActionWouldWrite
	default:
		return ActionWritten
	}
}

// removeAction names what a removal that changed (or did not change) the file
// did.
func removeAction(changed, dryRun bool) string {
	switch {
	case !changed:
		return ActionAbsent
	case dryRun:
		return ActionWouldRm
	default:
		return ActionRemoved
	}
}

// stripNestedTool removes every handler owned by tool from every event array
// and returns the number removed. An event array that holds none of the tool's
// handlers — including a pre-existing empty one — is left exactly as it is; an
// array left empty by the removal is deleted.
func stripNestedTool(hooks *jsonedit.Node, tool string) int {
	removed := 0
	var keptEvents []jsonedit.Member
	for _, ev := range hooks.Members {
		arr := ev.Val
		if arr.Kind != jsonedit.Array {
			keptEvents = append(keptEvents, ev)
			continue
		}
		var keptGroups []*jsonedit.Node
		dropped := 0
		for _, g := range arr.Elems {
			if g.Kind != jsonedit.Object {
				keptGroups = append(keptGroups, g)
				continue
			}
			hs := g.Get("hooks")
			if hs == nil || hs.Kind != jsonedit.Array {
				keptGroups = append(keptGroups, g)
				continue
			}
			var keptHandlers []*jsonedit.Node
			for _, h := range hs.Elems {
				if handlerOwnedBy(h, tool) {
					removed++
					continue
				}
				keptHandlers = append(keptHandlers, h)
			}
			switch {
			case len(keptHandlers) == len(hs.Elems):
				keptGroups = append(keptGroups, g)
			case len(keptHandlers) > 0:
				hs.Elems = keptHandlers
				keptGroups = append(keptGroups, g)
			default:
				dropped++
				// all handlers were gig's: drop the group
			}
		}
		if dropped == 0 {
			keptEvents = append(keptEvents, ev) // nothing of this tool's here: leave the event alone
			continue
		}
		if len(keptGroups) == 0 {
			continue // the removal emptied the event array: delete it
		}
		arr.Elems = keptGroups
		keptEvents = append(keptEvents, ev)
	}
	hooks.Members = keptEvents
	return removed
}

// handlerOwnedBy reports whether a handler is one gig installed for tool. The
// mark decides ownership — a hand-edited handler type does not un-own it, so
// install still replaces it and rm still removes it.
func handlerOwnedBy(h *jsonedit.Node, tool string) bool {
	if h == nil || h.Kind != jsonedit.Object {
		return false
	}
	return MarkedTool(h.Get("command").ScalarString()) == tool
}

// nestedGroupNode is the matcher group install writes for one entry.
func nestedGroupNode(e Entry) *jsonedit.Node {
	g := jsonedit.Obj()
	if e.Matcher != "" {
		g.Set("matcher", jsonedit.Str(e.Matcher))
	}
	hs := jsonedit.Arr()
	hs.Elems = append(hs.Elems, nestedHandlerNode(e))
	g.Set("hooks", hs)
	return g
}

func appendNested(hooks *jsonedit.Node, e Entry) error {
	arr := hooks.Get(e.Event)
	if arr == nil {
		arr = jsonedit.Arr()
		hooks.Set(e.Event, arr)
	} else if arr.Kind != jsonedit.Array {
		return fmt.Errorf("\"hooks.%s\" is not an array; refusing to change it", e.Event)
	}
	arr.Elems = append(arr.Elems, nestedGroupNode(e))
	return nil
}

// nestedHandlerNode is the handler object install writes for one entry.
func nestedHandlerNode(e Entry) *jsonedit.Node {
	h := jsonedit.Obj()
	h.Set("type", jsonedit.Str("command"))
	h.Set("command", jsonedit.Str(e.Command))
	return h
}

func (nestedJSON) Remove(def *clis.Definition, tool string, dryRun bool) (RemoveResult, error) {
	path, err := EventPath(def)
	if err != nil {
		return RemoveResult{Path: path}, err
	}
	removed := 0
	changed, err := withConfig(path, dryRun, 0o600, func(cur []byte, exists bool) ([]byte, error) {
		if !exists {
			return cur, nil
		}
		root, err := settingsRoot(path, cur, exists)
		if err != nil {
			return nil, err
		}
		if problem := nestedShapeProblem(root); problem != "" {
			return nil, fmt.Errorf("%s: %s; refusing to change it", path, problem)
		}
		hooks := root.Get("hooks")
		if hooks == nil {
			return cur, nil
		}
		removed = stripNestedTool(hooks, tool)
		if removed == 0 {
			return cur, nil
		}
		if len(hooks.Members) == 0 {
			root.Del("hooks")
		} else {
			root.Set("hooks", hooks)
		}
		body, err := encodeSettings(root, string(cur), exists)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		return []byte(body), nil
	})
	if err != nil {
		return RemoveResult{Path: path}, err
	}
	return RemoveResult{Path: path, Action: removeAction(changed, dryRun), Removed: removed}, nil
}

func (nestedJSON) Present(def *clis.Definition) (Snapshot, error) {
	path, err := EventPath(def)
	if err != nil {
		// A path that cannot be expanded or contains `..` is a file-level
		// problem for this CLI only, so status and doctor keep reporting the rest.
		return problemSnapshot(def, err), nil
	}
	// Resolve before reading: a `..` in the configured path or in a symlink
	// target is refused here, so the settings file is never opened or read. The
	// snapshot then reads the resolved target, the same file a write would edit.
	target, found, err := resolveConfig(path)
	if err != nil {
		// The configured path cannot be followed (a `..` refusal, a loop or an
		// over-limit chain): existence is false, with the resolution error in
		// detail.
		return problemSnapshot(def, err), nil
	}
	root, body, exists, err := readSettings(target)
	snap := Snapshot{Path: path, Found: found, Entries: map[string][]Entry{}, Problems: map[string]string{}}
	if err != nil {
		// Found reports existence independent of reading: an over-cap or
		// unreadable config is still found, with its problem in detail.
		snap.Problems[problemAll] = err.Error()
		return snap, nil
	}
	if exists {
		snap.Body = body
	}
	hooks := root.Get("hooks")
	if problem := nestedShapeProblem(root); problem != "" {
		snap.Problems[problemAll] = fmt.Sprintf("%s: %s", path, problem)
		return snap, nil
	}
	tools := map[string]bool{}
	if hooks != nil {
		for tool := range allMarkedTools(hooks) {
			tools[tool] = true
		}
	}
	for tool := range tools {
		snap.Entries[tool] = presentNestedEntries(hooks, tool)
	}
	snap.Tools = sortedKeys(tools)
	return snap, nil
}

// allMarkedTools lists the tools owning any handler under a hooks object.
func allMarkedTools(hooks *jsonedit.Node) map[string]bool {
	tools := map[string]bool{}
	for _, ev := range hooks.Members {
		if ev.Val.Kind != jsonedit.Array {
			continue
		}
		for _, g := range ev.Val.Elems {
			hs := g.Get("hooks")
			if hs == nil || hs.Kind != jsonedit.Array {
				continue
			}
			for _, h := range hs.Elems {
				if t := MarkedTool(h.Get("command").ScalarString()); t != "" {
					tools[t] = true
				}
			}
		}
	}
	return tools
}

func (nestedJSON) CurrentFrom(snap Snapshot, def *clis.Definition, tool string, argv []string) bool {
	return sameEntries(snap.Entries[tool], nestedEntryShape(BuildEntries(def, tool, argv)))
}

// presentNestedEntries lists the entries a tool owns under a hooks object,
// carrying the handler type, the whole handler object and the whole matcher
// group around them (with the group's hooks narrowed to this tool's handlers),
// so any altered field at either level — missing or extra, whichever JSON type —
// reads as stale.
func presentNestedEntries(hooks *jsonedit.Node, tool string) []Entry {
	var out []Entry
	for _, ev := range hooks.Members {
		if ev.Val.Kind != jsonedit.Array {
			continue
		}
		for _, g := range ev.Val.Elems {
			if g.Kind != jsonedit.Object {
				continue
			}
			matcherNode := g.Get("matcher")
			hs := g.Get("hooks")
			if hs == nil || hs.Kind != jsonedit.Array {
				continue
			}
			var owned []Entry
			for _, h := range hs.Elems {
				cmd := h.Get("command").ScalarString()
				if MarkedTool(cmd) != tool {
					continue
				}
				owned = append(owned, Entry{
					Event:          ev.Key,
					Matcher:        matcherNode.ScalarString(),
					MatcherPresent: matcherNode != nil,
					Command:        cmd,
					Type:           handlerType(h.Get("type")),
					RawHandler:     jsonedit.Canonical(h),
				})
			}
			if len(owned) == 0 {
				continue
			}
			group := jsonedit.Canonical(nestedGroupView(g, tool))
			for i := range owned {
				owned[i].RawGroup = group
			}
			out = append(out, owned...)
		}
	}
	return out
}

// nestedGroupView is the owned part of a matcher group: its fields as written
// (matcher, any other group-level field) with its hooks narrowed to the
// handlers this tool owns, so a person's handlers beside gig's do not make the
// group different from what install writes.
func nestedGroupView(g *jsonedit.Node, tool string) *jsonedit.Node {
	view := jsonedit.Obj()
	for _, m := range g.Members {
		if m.Key == "hooks" {
			continue
		}
		view.Members = append(view.Members, m)
	}
	hs := jsonedit.Arr()
	for _, h := range g.Get("hooks").Elems {
		if handlerOwnedBy(h, tool) {
			hs.Elems = append(hs.Elems, h)
		}
	}
	view.Set("hooks", hs)
	return view
}

// boolMark keeps a present/absent field pair distinguishable in a comparison
// key without colliding with the field's value.
func boolMark(present bool) string {
	if present {
		return "1\x00"
	}
	return "0\x00"
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// nestedEntryShape returns the entries as status compares them: the handler type
// install writes, the whole handler object and the matcher group around it.
func nestedEntryShape(entries []Entry) []Entry {
	out := make([]Entry, len(entries))
	for i, e := range entries {
		e.Type = "command"
		e.RawHandler = jsonedit.Canonical(nestedHandlerNode(e))
		e.RawGroup = jsonedit.Canonical(nestedGroupNode(e))
		out[i] = e
	}
	return out
}

// sameEntries compares two entry lists as multisets on event, matcher presence
// and value, command, handler type and timeout, and the whole handler and group
// objects (the moment is not recoverable from an installed entry).
func sameEntries(a, b []Entry) bool {
	key := func(e Entry) string {
		return e.Event + "\x00" + boolMark(e.MatcherPresent) + e.Matcher + "\x00" + e.Command + "\x00" + e.Type + "\x00" + e.Timeout + "\x00" + e.TimeoutKind + "\x00" + e.RawHandler + "\x00" + e.RawGroup
	}
	as := make([]string, len(a))
	bs := make([]string, len(b))
	for i, e := range a {
		as[i] = key(e)
	}
	for i, e := range b {
		bs[i] = key(e)
	}
	sort.Strings(as)
	sort.Strings(bs)
	return strings.Join(as, "\x01") == strings.Join(bs, "\x01")
}

func init() { registerInstaller(clis.InstallerNestedJSON, func() installer { return nestedJSON{} }) }
