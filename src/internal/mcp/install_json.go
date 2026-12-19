package mcp

import (
	"fmt"
	"sort"
	"strings"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/jsonedit"
)

type jsonInstaller struct {
	opencode bool
}

func (j jsonInstaller) desiredNode(tool string, spec ServerSpec) *jsonedit.Node {
	n := jsonedit.Obj()
	if j.opencode {
		switch spec.Transport {
		case TransportStdio:
			n.Set("type", jsonedit.Str("local"))
			cmd := jsonedit.Arr()
			for _, a := range spec.Argv {
				cmd.Elems = append(cmd.Elems, jsonedit.Str(a))
			}
			n.Set("command", cmd)
			if len(spec.Env) > 0 {
				n.Set("environment", envObjectNode(spec.Env))
			}
		case TransportHTTP:
			n.Set("type", jsonedit.Str("remote"))
			n.Set("url", jsonedit.Str(spec.URL))
		}
		n.Set(OwnerField, jsonedit.Str(tool))
		return n
	}

	switch spec.Transport {
	case TransportStdio:
		n.Set("command", jsonedit.Str(spec.Argv[0]))
		if len(spec.Argv) > 1 {
			args := jsonedit.Arr()
			for _, a := range spec.Argv[1:] {
				args.Elems = append(args.Elems, jsonedit.Str(a))
			}
			n.Set("args", args)
		}
		if len(spec.Env) > 0 {
			n.Set("env", envObjectNode(spec.Env))
		}
	case TransportHTTP:
		n.Set("url", jsonedit.Str(spec.URL))
	}
	n.Set(OwnerField, jsonedit.Str(tool))
	return n
}

func envObjectNode(env map[string]string) *jsonedit.Node {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	obj := jsonedit.Obj()
	for _, k := range keys {
		obj.Set(k, jsonedit.Str(env[k]))
	}
	return obj
}

func parseSettings(path string, body []byte, exists bool) (*jsonedit.Node, error) {
	if !exists || strings.TrimSpace(string(body)) == "" {
		return jsonedit.Obj(), nil
	}
	root, err := jsonedit.ParseEmptyObject(string(body))
	if err != nil {
		return nil, fmt.Errorf("%s: existing config is not valid JSON: %w", path, err)
	}
	return root, nil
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

// navigatePath walks dot-separated segments from root. When create is true,
// missing segments become empty objects.
func navigatePath(root *jsonedit.Node, dotKey string, create bool) (target *jsonedit.Node, trail []*jsonedit.Node, segs []string, err error) {
	segs = strings.Split(dotKey, ".")
	cur := root
	for i, seg := range segs {
		next := cur.Get(seg)
		if next == nil {
			if !create {
				return nil, nil, segs, nil
			}
			next = jsonedit.Obj()
			cur.Set(seg, next)
		} else if next.Kind != jsonedit.Object {
			return nil, nil, segs, fmt.Errorf("%q is not a JSON object", strings.Join(segs[:i+1], "."))
		}
		trail = append(trail, cur)
		cur = next
	}
	return cur, trail, segs, nil
}

func (j jsonInstaller) Install(def *clis.Definition, tool, name string, spec ServerSpec, dryRun bool) (installResult, error) {
	path, err := ExpandMCPPath(def)
	if err != nil {
		return installResult{Path: path}, err
	}
	desired := j.desiredNode(tool, spec)
	desiredCanon := jsonedit.Canonical(desired)

	changed, err := withConfig(path, dryRun, 0o600, func(cur []byte, exists bool) ([]byte, error) {
		root, err := parseSettings(path, cur, exists)
		if err != nil {
			return nil, err
		}
		servers, _, _, err := navigatePath(root, def.MCP.Key, true)
		if err != nil {
			return nil, fmt.Errorf("%s: %w; refusing to change it", path, err)
		}
		if existing := servers.Get(name); existing != nil {
			owner := ""
			if existing.Kind == jsonedit.Object {
				owner = existing.Get(OwnerField).ScalarString()
			}
			switch {
			case owner == "":
				return nil, fmt.Errorf("server %q already exists in %s and is user-owned; refusing to overwrite", name, path)
			case owner != tool:
				return nil, fmt.Errorf("server %q in %s is owned by %q; refusing to overwrite", name, path, owner)
			case jsonedit.Canonical(existing) == desiredCanon:
				return cur, nil
			}
		}
		servers.Set(name, desired)
		body, err := encodeSettings(root, string(cur), exists)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		return []byte(body), nil
	})
	if err != nil {
		return installResult{Path: path}, err
	}
	return installResult{Path: path, Action: installAction(changed, dryRun)}, nil
}

func (j jsonInstaller) Remove(def *clis.Definition, tool, name string, dryRun bool) (removeResult, error) {
	path, err := ExpandMCPPath(def)
	if err != nil {
		return removeResult{Path: path}, err
	}
	removed := 0
	changed, err := withConfig(path, dryRun, 0o600, func(cur []byte, exists bool) ([]byte, error) {
		if !exists {
			return cur, nil
		}
		root, err := parseSettings(path, cur, exists)
		if err != nil {
			return nil, err
		}
		servers, trail, segs, err := navigatePath(root, def.MCP.Key, false)
		if err != nil {
			return nil, fmt.Errorf("%s: %w; refusing to change it", path, err)
		}
		if servers == nil {
			return cur, nil
		}
		if name != "" {
			if existing := servers.Get(name); existing != nil && existing.Kind == jsonedit.Object && existing.Get(OwnerField).ScalarString() == tool {
				servers.Del(name)
				removed = 1
			}
		} else {
			kept := make([]jsonedit.Member, 0, len(servers.Members))
			for _, m := range servers.Members {
				if m.Val != nil && m.Val.Kind == jsonedit.Object && m.Val.Get(OwnerField).ScalarString() == tool {
					removed++
					continue
				}
				kept = append(kept, m)
			}
			servers.Members = kept
		}
		if removed == 0 {
			return cur, nil
		}
		// Clean up empty maps along the key path.
		curNode := servers
		for i := len(segs) - 1; i >= 0; i-- {
			if len(curNode.Members) > 0 {
				break
			}
			parent := trail[i]
			parent.Del(segs[i])
			curNode = parent
		}
		body, err := encodeSettings(root, string(cur), exists)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		return []byte(body), nil
	})
	if err != nil {
		return removeResult{Path: path}, err
	}
	return removeResult{Path: path, Action: removeAction(changed, dryRun), Removed: removed}, nil
}

func (j jsonInstaller) Present(def *clis.Definition) (snapshot, error) {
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
	if !exists {
		return snap, nil
	}
	root, err := parseSettings(path, []byte(body), exists)
	if err != nil {
		snap.Problem = err.Error()
		return snap, nil
	}
	servers, _, _, err := navigatePath(root, def.MCP.Key, false)
	if err != nil {
		snap.Problem = fmt.Sprintf("%s: %v", path, err)
		return snap, nil
	}
	if servers == nil {
		return snap, nil
	}
	for _, m := range servers.Members {
		entry := j.summarizeServer(m.Key, m.Val)
		snap.Order = append(snap.Order, m.Key)
		snap.Entries[m.Key] = entry
	}
	return snap, nil
}

func (j jsonInstaller) summarizeServer(name string, val *jsonedit.Node) presentEntry {
	summary := ServerSummary{
		Name:      name,
		Transport: TransportUnknown,
		Owner:     OwnerUser,
	}
	if val == nil || val.Kind != jsonedit.Object {
		return presentEntry{Summary: summary}
	}
	owner := val.Get(OwnerField).ScalarString()
	if owner != "" {
		summary.Owner = owner
	}
	summary.EnvKeys = collectObjectKeys(val.Get("env"), val.Get("environment"))
	summary.HeaderKeys = collectObjectKeys(val.Get("headers"), val.Get("http_headers"))

	if j.opencode {
		typ := val.Get("type").ScalarString()
		if cmd, ok := val.Get("command").StringArray(); ok && len(cmd) > 0 && (typ == "" || typ == "local") {
			summary.Transport = TransportStdio
			summary.Command = cmd
		} else if u := val.Get("url").ScalarString(); u != "" && (typ == "" || typ == "remote") {
			summary.Transport = TransportHTTP
			summary.URL = RedactURL(u)
		}
	} else {
		if cmd := val.Get("command").ScalarString(); cmd != "" {
			summary.Transport = TransportStdio
			argv := []string{cmd}
			if args, ok := val.Get("args").StringArray(); ok {
				argv = append(argv, args...)
			}
			summary.Command = argv
		} else if u := firstNonEmpty(val.Get("url").ScalarString(), val.Get("serverUrl").ScalarString()); u != "" {
			summary.Transport = TransportHTTP
			summary.URL = RedactURL(u)
		}
	}

	return presentEntry{
		Summary: summary,
		Owner:   owner,
		RawKey:  jsonedit.Canonical(val),
	}
}

func (j jsonInstaller) CurrentEntry(entry presentEntry, _ *clis.Definition, tool, _ string, spec ServerSpec) bool {
	return entry.RawKey == jsonedit.Canonical(j.desiredNode(tool, spec))
}

func collectObjectKeys(nodes ...*jsonedit.Node) []string {
	seen := map[string]bool{}
	for _, n := range nodes {
		if n == nil || n.Kind != jsonedit.Object {
			continue
		}
		for _, m := range n.Members {
			seen[m.Key] = true
		}
	}
	if len(seen) == 0 {
		return nil
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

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

func init() {
	registerInstaller(clis.MCPInstallerJSONMap, func() installer { return jsonInstaller{opencode: false} })
	registerInstaller(clis.MCPInstallerOpenCodeJSON, func() installer { return jsonInstaller{opencode: true} })
}
