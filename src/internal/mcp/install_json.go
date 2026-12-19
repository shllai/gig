package mcp

import (
	"fmt"
	"sort"
	"strings"

	"github.com/sahil87/gig/internal/clis"
)

type jsonInstaller struct {
	opencode bool
}

func (j jsonInstaller) desiredNode(tool string, spec ServerSpec) *jnode {
	n := objNode()
	if j.opencode {
		switch spec.Transport {
		case TransportStdio:
			n.set("type", strNode("local"))
			cmd := arrNode()
			for _, a := range spec.Argv {
				cmd.elems = append(cmd.elems, strNode(a))
			}
			n.set("command", cmd)
			if len(spec.Env) > 0 {
				n.set("environment", envObjectNode(spec.Env))
			}
		case TransportHTTP:
			n.set("type", strNode("remote"))
			n.set("url", strNode(spec.URL))
		}
		n.set(OwnerField, strNode(tool))
		return n
	}

	switch spec.Transport {
	case TransportStdio:
		n.set("command", strNode(spec.Argv[0]))
		if len(spec.Argv) > 1 {
			args := arrNode()
			for _, a := range spec.Argv[1:] {
				args.elems = append(args.elems, strNode(a))
			}
			n.set("args", args)
		}
		if len(spec.Env) > 0 {
			n.set("env", envObjectNode(spec.Env))
		}
	case TransportHTTP:
		n.set("url", strNode(spec.URL))
	}
	n.set(OwnerField, strNode(tool))
	return n
}

func envObjectNode(env map[string]string) *jnode {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	obj := objNode()
	for _, k := range keys {
		obj.set(k, strNode(env[k]))
	}
	return obj
}

func parseSettings(path string, body []byte, exists bool) (*jnode, error) {
	if !exists || strings.TrimSpace(string(body)) == "" {
		return objNode(), nil
	}
	root, err := parseEmptyObject(string(body))
	if err != nil {
		return nil, fmt.Errorf("%s: existing config is not valid JSON: %w", path, err)
	}
	return root, nil
}

func encodeSettings(root *jnode, body string, exists bool) (string, error) {
	unit := "  "
	trailing := true
	if exists {
		unit = detectIndent([]byte(body))
		trailing = strings.HasSuffix(body, "\n")
	}
	data, err := encodeJSON(root, unit, trailing)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// navigatePath walks dot-separated segments from root. When create is true,
// missing segments become empty objects.
func navigatePath(root *jnode, dotKey string, create bool) (target *jnode, trail []*jnode, segs []string, err error) {
	segs = strings.Split(dotKey, ".")
	cur := root
	for i, seg := range segs {
		next := cur.get(seg)
		if next == nil {
			if !create {
				return nil, nil, segs, nil
			}
			next = objNode()
			cur.set(seg, next)
		} else if next.kind != jObject {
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
	desiredCanon := canonicalNode(desired)

	changed, err := withConfig(path, dryRun, 0o600, func(cur []byte, exists bool) ([]byte, error) {
		root, err := parseSettings(path, cur, exists)
		if err != nil {
			return nil, err
		}
		servers, _, _, err := navigatePath(root, def.MCP.Key, true)
		if err != nil {
			return nil, fmt.Errorf("%s: %w; refusing to change it", path, err)
		}
		if existing := servers.get(name); existing != nil {
			owner := ""
			if existing.kind == jObject {
				owner = scalarString(existing.get(OwnerField))
			}
			switch {
			case owner == "":
				return nil, fmt.Errorf("server %q already exists in %s and is user-owned; refusing to overwrite", name, path)
			case owner != tool:
				return nil, fmt.Errorf("server %q in %s is owned by %q; refusing to overwrite", name, path, owner)
			case canonicalNode(existing) == desiredCanon:
				return cur, nil
			}
		}
		servers.set(name, desired)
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
			if existing := servers.get(name); existing != nil && existing.kind == jObject && scalarString(existing.get(OwnerField)) == tool {
				servers.del(name)
				removed = 1
			}
		} else {
			kept := make([]jmember, 0, len(servers.members))
			for _, m := range servers.members {
				if m.val != nil && m.val.kind == jObject && scalarString(m.val.get(OwnerField)) == tool {
					removed++
					continue
				}
				kept = append(kept, m)
			}
			servers.members = kept
		}
		if removed == 0 {
			return cur, nil
		}
		// Clean up empty maps along the key path.
		curNode := servers
		for i := len(segs) - 1; i >= 0; i-- {
			if len(curNode.members) > 0 {
				break
			}
			parent := trail[i]
			parent.del(segs[i])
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
	for _, m := range servers.members {
		entry := j.summarizeServer(m.key, m.val)
		snap.Order = append(snap.Order, m.key)
		snap.Entries[m.key] = entry
	}
	return snap, nil
}

func (j jsonInstaller) summarizeServer(name string, val *jnode) presentEntry {
	summary := ServerSummary{
		Name:      name,
		Transport: TransportUnknown,
		Owner:     OwnerUser,
	}
	if val == nil || val.kind != jObject {
		return presentEntry{Summary: summary}
	}
	owner := scalarString(val.get(OwnerField))
	if owner != "" {
		summary.Owner = owner
	}
	summary.EnvKeys = collectObjectKeys(val.get("env"), val.get("environment"))
	summary.HeaderKeys = collectObjectKeys(val.get("headers"), val.get("http_headers"))

	if j.opencode {
		typ := scalarString(val.get("type"))
		if cmd, ok := stringArray(val.get("command")); ok && len(cmd) > 0 && (typ == "" || typ == "local") {
			summary.Transport = TransportStdio
			summary.Command = cmd
		} else if u := scalarString(val.get("url")); u != "" && (typ == "" || typ == "remote") {
			summary.Transport = TransportHTTP
			summary.URL = RedactURL(u)
		}
	} else {
		if cmd := scalarString(val.get("command")); cmd != "" {
			summary.Transport = TransportStdio
			argv := []string{cmd}
			if args, ok := stringArray(val.get("args")); ok {
				argv = append(argv, args...)
			}
			summary.Command = argv
		} else if u := firstNonEmpty(scalarString(val.get("url")), scalarString(val.get("serverUrl"))); u != "" {
			summary.Transport = TransportHTTP
			summary.URL = RedactURL(u)
		}
	}

	return presentEntry{
		Summary: summary,
		Owner:   owner,
		RawKey:  canonicalNode(val),
	}
}

func (j jsonInstaller) CurrentEntry(entry presentEntry, _ *clis.Definition, tool, _ string, spec ServerSpec) bool {
	return entry.RawKey == canonicalNode(j.desiredNode(tool, spec))
}

func collectObjectKeys(nodes ...*jnode) []string {
	seen := map[string]bool{}
	for _, n := range nodes {
		if n == nil || n.kind != jObject {
			continue
		}
		for _, m := range n.members {
			seen[m.key] = true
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
