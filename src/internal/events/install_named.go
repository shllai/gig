package events

import (
	"fmt"
	"strings"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/jsonedit"
)

// namedJSON installs into a named-hooks document (agy's hooks.json): the top
// level is a map of named hooks, and gig owns exactly the one key gig-<tool>.
type namedJSON struct{}

// hookTimeout is the per-handler timeout agy's handlers carry, written as the
// JSON number agy's schema expects.
const (
	hookTimeout     = "30"
	hookTimeoutKind = "number"
)

// A handler is flat ({type, command, timeout}) or sits in a nested group
// ({"matcher": m, "hooks": [handler]}). agy fires its tool events
// (PreToolUse/PostToolUse) only for nested groups, so an entry with a matcher
// is written as a group; every other entry stays flat.
const (
	groupMatcherKey = "matcher"
	groupHooksKey   = "hooks"
)

func namedKey(tool string) string { return "gig-" + tool }

func (namedJSON) Install(def *clis.Definition, tool string, argv []string, dryRun bool) (InstallResult, error) {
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
		root.Set(namedKey(tool), namedHookValue(desired))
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

func namedHookValue(entries []Entry) *jsonedit.Node {
	val := jsonedit.Obj()
	for _, e := range entries {
		arr := val.Get(e.Event)
		if arr == nil {
			arr = jsonedit.Arr()
			val.Set(e.Event, arr)
		}
		arr.Elems = append(arr.Elems, namedElementNode(e))
	}
	return val
}

// namedElementNode is what install writes into an event's array for one entry:
// a nested group when the entry has a matcher, else the flat handler.
func namedElementNode(e Entry) *jsonedit.Node {
	if e.Matcher == "" {
		return namedHandlerNode(e)
	}
	group := jsonedit.Obj()
	group.Set(groupMatcherKey, jsonedit.Str(e.Matcher))
	hooks := jsonedit.Arr()
	hooks.Elems = append(hooks.Elems, namedHandlerNode(e))
	group.Set(groupHooksKey, hooks)
	return group
}

// namedHandlerNode is the handler object install writes for one entry. It
// never carries the matcher: a matcher belongs to the group around it.
func namedHandlerNode(e Entry) *jsonedit.Node {
	h := jsonedit.Obj()
	h.Set("type", jsonedit.Str("command"))
	h.Set("command", jsonedit.Str(e.Command))
	h.Set("timeout", jsonedit.Raw(hookTimeout))
	return h
}

// namedEntryShape returns the entries as status compares them: the handler type
// and timeout install writes, the whole handler object and the whole owned
// `gig-<tool>` value around it (so a group-level field such as agy's `enabled`
// is a difference too).
func namedEntryShape(entries []Entry) []Entry {
	out := make([]Entry, len(entries))
	group := jsonedit.Canonical(namedHookValue(entries))
	for i, e := range entries {
		e.Type = "command"
		e.Timeout = hookTimeout
		e.TimeoutKind = hookTimeoutKind
		e.RawHandler = jsonedit.Canonical(namedHandlerNode(e))
		e.RawGroup = group
		out[i] = e
	}
	return out
}

func (namedJSON) Remove(def *clis.Definition, tool string, dryRun bool) (RemoveResult, error) {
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
		val := root.Get(namedKey(tool))
		if val == nil {
			return cur, nil
		}
		removed = countNamedHandlers(val)
		root.Del(namedKey(tool))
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

// countNamedHandlers counts the handlers under gig's named key: one for each
// flat handler and one for each handler inside a nested group.
func countNamedHandlers(val *jsonedit.Node) int {
	n := 0
	if val.Kind != jsonedit.Object {
		return 0
	}
	for _, ev := range val.Members {
		if ev.Val.Kind != jsonedit.Array {
			continue
		}
		for _, elem := range ev.Val.Elems {
			if hooks := groupHooks(elem); hooks != nil {
				n += len(hooks.Elems)
			} else {
				n++
			}
		}
	}
	return n
}

// groupHooks is the handler array of a nested group, or nil when elem is not
// one (a flat handler, or a group whose hooks is not an array).
func groupHooks(elem *jsonedit.Node) *jsonedit.Node {
	if hooks := elem.Get(groupHooksKey); hooks != nil && hooks.Kind == jsonedit.Array {
		return hooks
	}
	return nil
}

func (namedJSON) Present(def *clis.Definition) (Snapshot, error) {
	path, err := EventPath(def)
	if err != nil {
		return problemSnapshot(def, err), nil
	}
	// Resolve before reading: R9a refuses a `..` path or link target before the
	// config is opened, so a refused settings file is never read.
	target, found, err := resolveConfig(path)
	if err != nil {
		return problemSnapshot(def, err), nil
	}
	root, body, exists, err := readSettings(target)
	snap := Snapshot{Path: path, Found: found, Entries: map[string][]Entry{}, Problems: map[string]string{}}
	if err != nil {
		// Found reports existence independent of reading.
		snap.Problems[problemAll] = err.Error()
		return snap, nil
	}
	if exists {
		snap.Body = body
	}
	tools := map[string]bool{}
	for _, m := range root.Members {
		// A top-level key is gig's only when it is `gig-` plus a valid tool name;
		// any other `gig-` text is the person's and is never a tool.
		if tool, ok := strings.CutPrefix(m.Key, "gig-"); ok && ValidTool(tool) {
			tools[tool] = true
		}
	}
	for tool := range tools {
		snap.Entries[tool] = presentNamedEntries(root.Get(namedKey(tool)))
	}
	snap.Tools = sortedKeys(tools)
	return snap, nil
}

func (namedJSON) CurrentFrom(snap Snapshot, def *clis.Definition, tool string, argv []string) bool {
	return sameEntries(snap.Entries[tool], namedEntryShape(BuildEntries(def, tool, argv)))
}

// presentNamedEntries lists the handlers under gig's named key, flat or inside
// a nested group, carrying the handler type, the timeout with its JSON type,
// the whole handler object and the whole owned value around them, so any
// hand-edit at either level — an extra handler field or a group-level field
// install does not write — reads as stale. A handler in a group takes the
// group's matcher.
func presentNamedEntries(val *jsonedit.Node) []Entry {
	var out []Entry
	if val == nil || val.Kind != jsonedit.Object {
		return out
	}
	group := jsonedit.Canonical(val)
	for _, ev := range val.Members {
		if ev.Val.Kind != jsonedit.Array {
			continue
		}
		for _, elem := range ev.Val.Elems {
			if elem.Kind != jsonedit.Object {
				continue
			}
			if hooks := groupHooks(elem); hooks != nil {
				for _, h := range hooks.Elems {
					if h.Kind == jsonedit.Object {
						out = append(out, presentNamedHandler(ev.Key, elem.Get(groupMatcherKey), h, group))
					}
				}
				continue
			}
			out = append(out, presentNamedHandler(ev.Key, elem.Get(groupMatcherKey), elem, group))
		}
	}
	return out
}

// presentNamedHandler is the entry for one handler object h of event. matcher
// is the group's matcher, or the flat handler's own matcher field (the shape
// gig wrote before nested groups, which agy never fires for tool events).
func presentNamedHandler(event string, matcher, h *jsonedit.Node, group string) Entry {
	timeoutKind, timeout := scalarTyped(h.Get("timeout"))
	return Entry{
		Event:          event,
		Matcher:        matcher.ScalarString(),
		MatcherPresent: matcher != nil,
		Command:        h.Get("command").ScalarString(),
		Type:           handlerType(h.Get("type")),
		Timeout:        timeout,
		TimeoutKind:    timeoutKind,
		RawHandler:     jsonedit.Canonical(h),
		RawGroup:       group,
	}
}

// scalarTyped reports a scalar's JSON kind ("string" or "number" for anything
// unquoted) and its text, so values that differ only in type never compare
// equal.
func scalarTyped(n *jsonedit.Node) (kind, text string) {
	if n == nil || n.Kind != jsonedit.Scalar {
		return "", ""
	}
	if strings.HasPrefix(n.Raw, `"`) {
		return "string", n.ScalarString()
	}
	return "number", n.Raw
}

func init() { registerInstaller(clis.InstallerNamedJSON, func() installer { return namedJSON{} }) }
