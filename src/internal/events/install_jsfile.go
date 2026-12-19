package events

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/sahil87/gig/internal/clis"
)

// jsFileInstaller installs into a CLI whose only hook surface is a JavaScript
// file it loads from a directory (an OpenCode plugin, a pi extension): gig owns
// the whole file <path>/gig-<tool>.js (mode 0644). The installers differ only
// in the body they generate; ownership, writing, removal and inspection are
// the same.
type jsFileInstaller struct {
	body func(def *clis.Definition, tool string, argv []string) string
}

// managedByLine is the first line of the file, marking it gig's.
func managedByLine(tool string) string {
	return "// managed-by: gig events --by " + tool + " — do not edit"
}

func jsFilePath(def *clis.Definition, tool string) (string, error) {
	dir, err := resolvedEventDir(def)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "gig-"+tool+".js"), nil
}

// jsFileConfiguredPath is the file path under the CONFIGURED directory
// (before symlink resolution). Only this directory may be pruned after a
// removal, so a symlink pointing at it is never left dangling.
func jsFileConfiguredPath(def *clis.Definition, tool string) (string, error) {
	dir, err := EventPath(def)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "gig-"+tool+".js"), nil
}

// jsStrings renders argv as a JavaScript array literal.
func jsStrings(argv []string) string {
	parts := make([]string, len(argv))
	for i, a := range argv {
		parts[i] = jsonQuote(a)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// jsTables renders the literals every generated file embeds: the caller's argv
// substituted per moment (ARGV), the payload field the session id goes under
// (CHAT_FIELD), and the native event → { moment, matcher } map (EVENTS). The
// file is generated from the definition, never shelled through.
func jsTables(def *clis.Definition, argv []string) string {
	var b strings.Builder
	b.WriteString("const ARGV = {\n")
	for _, moment := range def.SortedMoments() {
		fmt.Fprintf(&b, "  %s: %s,\n", jsonQuote(moment), jsStrings(substitute(argv, def, moment)))
	}
	b.WriteString("};\n\n")

	chatField := ""
	if def.Events.Payload != nil {
		chatField = def.Events.Payload.ChatField
	}
	fmt.Fprintf(&b, "const CHAT_FIELD = %s;\n\n", jsonQuote(chatField))
	if def.Events.DisableEnv != "" {
		fmt.Fprintf(&b, "const DISABLE_ENV = %s;\n\n", jsonQuote(def.Events.DisableEnv))
	}

	// native event -> list of { moment, matcher }.
	b.WriteString("const EVENTS = {\n")
	byEvent := map[string][]Entry{}
	var order []string
	for _, moment := range def.SortedMoments() {
		for _, h := range def.Events.Moments[moment] {
			if _, seen := byEvent[h.Event]; !seen {
				order = append(order, h.Event)
			}
			byEvent[h.Event] = append(byEvent[h.Event], Entry{Moment: moment, Matcher: h.Matcher})
		}
	}
	for _, event := range order {
		var items []string
		for _, e := range byEvent[event] {
			matcher := "null"
			if e.Matcher != "" {
				matcher = jsonQuote(e.Matcher)
			}
			items = append(items, fmt.Sprintf("{ moment: %s, matcher: %s }", jsonQuote(e.Moment), matcher))
		}
		fmt.Fprintf(&b, "  %s: [%s],\n", jsonQuote(event), strings.Join(items, ", "))
	}
	b.WriteString("};\n\n")
	return b.String()
}

// jsReport is the function every generated file uses to run the caller's
// command for one moment: it spawns argv with the payload on stdin, ignores the
// output and swallows every error, so a hook can never break the agent. It uses
// node:child_process (Bun- and node-compatible), so a file runs under plain
// node, which is how the tests drive it.
const jsReport = `async function report(moment, id) {
  try {
    const args = ARGV[moment];
    if (!args || args.length === 0) return;
    const { spawn } = await import("node:child_process");
    const child = spawn(args[0], args.slice(1), { stdio: ["pipe", "ignore", "ignore"] });
    child.on("error", () => {});
    child.stdin.on("error", () => {});
    child.stdin.end(JSON.stringify({ [CHAT_FIELD]: id }));
  } catch {
    // never fail the agent
  }
}

`

const jsReportGuarded = `async function report(moment, id) {
  try {
    if (DISABLE_ENV && process.env[DISABLE_ENV]) return;
    const args = ARGV[moment];
    if (!args || args.length === 0) return;
    const { spawn } = await import("node:child_process");
    const child = spawn(args[0], args.slice(1), { stdio: ["pipe", "ignore", "ignore"] });
    child.on("error", () => {});
    child.stdin.on("error", () => {});
    child.stdin.end(JSON.stringify({ [CHAT_FIELD]: id }));
  } catch {
    // never fail the agent
  }
}

`

func jsReportFor(disableEnv string) string {
	if disableEnv != "" {
		return jsReportGuarded
	}
	return jsReport
}

// jsFileOwned reports whether body is a file gig wrote for tool.
func jsFileOwned(body, tool string) bool {
	first, _, _ := strings.Cut(body, "\n")
	return strings.TrimSpace(first) == managedByLine(tool)
}

func (j jsFileInstaller) Install(def *clis.Definition, tool string, argv []string, dryRun bool) (InstallResult, error) {
	path, err := jsFilePath(def, tool)
	if err != nil {
		return InstallResult{Path: path}, err
	}
	desired := BuildEntries(def, tool, argv)
	newBody := j.body(def, tool, argv)
	changed, err := withConfig(path, dryRun, 0o644, func(cur []byte, exists bool) ([]byte, error) {
		if exists && !jsFileOwned(string(cur), tool) {
			return nil, fmt.Errorf("%s exists and is not owned by gig events --by %s; refusing to overwrite it", path, tool)
		}
		return []byte(newBody), nil
	})
	if err != nil {
		return InstallResult{Path: path}, err
	}
	return InstallResult{Path: path, Action: installAction(changed, dryRun), Entries: desired}, nil
}

func (j jsFileInstaller) Remove(def *clis.Definition, tool string, dryRun bool) (RemoveResult, error) {
	path, err := jsFilePath(def, tool)
	if err != nil {
		return RemoveResult{Path: path}, err
	}
	pruneAt, err := jsFileConfiguredPath(def, tool)
	if err != nil {
		return RemoveResult{Path: path}, err
	}
	removed := 0
	changed, err := withConfigAt(path, pruneAt, dryRun, 0o644, func(cur []byte, exists bool) ([]byte, error) {
		if !exists {
			return nil, nil
		}
		if !jsFileOwned(string(cur), tool) {
			return nil, fmt.Errorf("%s carries no gig events --by %s mark; leaving it untouched", path, tool)
		}
		removed = len(BuildEntries(def, tool, nil))
		return nil, nil
	})
	if err != nil {
		return RemoveResult{Path: path}, err
	}
	return RemoveResult{Path: path, Action: removeAction(changed, dryRun), Removed: removed}, nil
}

func (j jsFileInstaller) Present(def *clis.Definition) (Snapshot, error) {
	dir, err := resolvedEventDir(def)
	if err != nil {
		// A directory that cannot be resolved is a file-level problem for this
		// CLI only, so status and doctor keep reporting every other CLI.
		return problemSnapshot(def, err), nil
	}
	snap := Snapshot{Path: dir, Found: false, Bodies: map[string]string{}, Problems: map[string]string{}}
	entries, found, problem := hookDirEntries(dir)
	if problem != "" {
		snap.Problems[problemAll] = problem
		return snap, nil
	}
	if !found {
		return snap, nil
	}
	snap.Found = true
	tools := map[string]bool{}
	for _, f := range entries {
		name := f.Name()
		if !strings.HasPrefix(name, "gig-") || !strings.HasSuffix(name, ".js") {
			continue
		}
		tool := strings.TrimSuffix(strings.TrimPrefix(name, "gig-"), ".js")
		if !ValidTool(tool) {
			continue // not a name gig writes: not gig's file
		}
		file := filepath.Join(dir, name)
		if f.IsDir() {
			snap.Problems[tool] = fmt.Sprintf("%s is not a regular file", file)
			continue
		}
		body, exists, err := readConfig(file)
		if err != nil {
			snap.Problems[tool] = fmt.Sprintf("%s: %v", file, err)
			continue
		}
		if !exists {
			continue
		}
		// Only gig writes a plugin at this name, so one without the managed-by
		// line is a broken (truncated) file, not a healthy sibling.
		if !jsFileOwned(body, tool) {
			snap.Problems[tool] = fmt.Sprintf("%s has no gig events --by %s managed-by line", file, tool)
			continue
		}
		tools[tool] = true
		snap.Bodies[tool] = body
	}
	snap.Tools = sortedKeys(tools)
	return snap, nil
}

func (j jsFileInstaller) CurrentFrom(snap Snapshot, def *clis.Definition, tool string, argv []string) bool {
	body, owned := snap.Bodies[tool]
	if !owned {
		return false
	}
	return body == j.body(def, tool, argv)
}
