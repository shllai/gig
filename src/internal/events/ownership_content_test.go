package events

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/sahil87/gig/internal/clis"
)

// TestOwnershipSurvivesACLIRewrite is the generic, enforced rule: every
// installer that shares a file with the person or the CLI decides ownership from
// the entry's own content, so a CLI rewrite — comments dropped, entries
// reordered — must leave present/current/install/remove working.
//
// It runs the shipped CLI definitions (claude, codex, agy, copilot,
// kimi) through clis.Load, not one synthetic definition per reader. The
// whole-file JS installers (opencode-plugin, pi-extension) are exempt from the
// comment-stripping half: they write a file only gig writes, whose first-line
// mark is in a file no CLI rewrites. hook-file's owned file is likewise gig's,
// but its JSON arrays are still reordered here so the entry-level comparison is
// exercised.
func TestOwnershipSurvivesACLIRewrite(t *testing.T) {
	set, err := clis.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	argv := []string{"true", "{moment}"}
	for _, name := range []string{"claude", "codex", "agy", "copilot", "kimi"} {
		t.Run(name, func(t *testing.T) {
			base, err := set.Lookup(name)
			if err != nil {
				t.Fatal(err)
			}
			def := definitionAt(base, t.TempDir())
			inst, err := For(def)
			if err != nil {
				t.Fatal(err)
			}
			path := def.Events.Path
			seedPerson(t, def, path)

			wantAlpha := BuildEntries(def, "alpha", argv)
			for _, tool := range []string{"alpha", "beta"} {
				if _, err := inst.Install(def, tool, argv, false); err != nil {
					t.Fatalf("install %s: %v", tool, err)
				}
			}
			beforeFull := extractFullEntries(t, def, path)

			rewriteConfig(t, def, path)

			snap, err := inst.Present(def)
			if err != nil {
				t.Fatal(err)
			}
			if snap.Problems[problemAll] != "" {
				t.Fatalf("rewritten config refused: %s", snap.Problems[problemAll])
			}
			for _, tool := range []string{"alpha", "beta"} {
				if !contains(snap.Tools, tool) {
					t.Errorf("Present Tools = %v, want %s", snap.Tools, tool)
				}
				// hook-file compares the whole owned file canonically, so an array
				// reorder reads stale — a documented byte-level limitation (the file
				// is gig's and no CLI rewrites it). Install and remove are still
				// verified per hook below.
				if def.Events.Installer.Reader == clis.InstallerHookFile {
					continue
				}
				if !inst.CurrentFrom(snap, def, tool, argv) {
					t.Errorf("%s is not current after the rewrite", tool)
				}
			}

			if _, err := inst.Install(def, "alpha", argv, false); err != nil {
				t.Fatalf("re-install alpha: %v", err)
			}
			after := extractEntries(t, def, path)
			if !sameEntrySet(after["alpha"], wantAlpha) {
				t.Errorf("after re-install, alpha = %v, want exactly %v", entryKeys(after["alpha"]), entryKeys(wantAlpha))
			}
			afterFull := extractFullEntries(t, def, path)
			if !sameStringSet(afterFull["beta"], beforeFull["beta"]) {
				t.Errorf("re-install changed beta's full entries: %v -> %v", beforeFull["beta"], afterFull["beta"])
			}
			if !sameStringSet(afterFull["person"], beforeFull["person"]) {
				t.Errorf("re-install changed the person's full entries: %v -> %v", beforeFull["person"], afterFull["person"])
			}

			res, err := inst.Remove(def, "alpha", false)
			if err != nil {
				t.Fatalf("remove alpha: %v", err)
			}
			if res.Removed != len(wantAlpha) {
				t.Errorf("Removed = %d, want %d", res.Removed, len(wantAlpha))
			}
			final := extractEntries(t, def, path)
			if len(final["alpha"]) != 0 {
				t.Errorf("remove left alpha entries: %v", entryKeys(final["alpha"]))
			}
			finalFull := extractFullEntries(t, def, path)
			if !sameStringSet(finalFull["beta"], beforeFull["beta"]) {
				t.Errorf("remove changed beta's full entries: %v -> %v", beforeFull["beta"], finalFull["beta"])
			}
			if !sameStringSet(finalFull["person"], beforeFull["person"]) {
				t.Errorf("remove changed the person's full entries: %v -> %v", beforeFull["person"], finalFull["person"])
			}
			snap, err = inst.Present(def)
			if err != nil {
				t.Fatal(err)
			}
			if contains(snap.Tools, "alpha") {
				t.Errorf("Present still lists alpha: %v", snap.Tools)
			}
		})
	}
}

// definitionAt returns a copy of base whose events config lives under dir, in a
// shape its installer expects (a file, or a directory for hook-file).
func definitionAt(base *clis.Definition, dir string) *clis.Definition {
	def := *base
	events := *base.Events
	if events.Installer != nil && events.Installer.Reader == clis.InstallerHookFile {
		events.Path = filepath.Join(dir, "hooks")
	} else {
		events.Path = filepath.Join(dir, "config")
	}
	def.Events = &events
	return &def
}

// seedPerson writes a person-owned hook in the shape the installer shares a file
// with.
func seedPerson(t *testing.T, def *clis.Definition, path string) {
	t.Helper()
	switch def.Events.Installer.Reader {
	case clis.InstallerNestedJSON:
		writeTOML(t, path, `{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "echo mine"}]}]}}`+"\n")
	case clis.InstallerNamedJSON:
		writeTOML(t, path, `{"mine": {"Stop": [{"type": "command", "command": "echo mine"}]}}`+"\n")
	case clis.InstallerHookFile:
		writeTOML(t, filepath.Join(path, "mine.json"), `{"version": 1, "hooks": {"Stop": [{"type": "command", "command": "echo mine"}]}}`+"\n")
	case clis.InstallerTOMLBlock:
		writeTOML(t, path, "default_model = \"kimi-k2\"\n"+tomlTable("Stop", "", "echo mine"))
	}
}

// rewriteConfig transforms the config the way a CLI would.
func rewriteConfig(t *testing.T, def *clis.Definition, path string) {
	t.Helper()
	switch def.Events.Installer.Reader {
	case clis.InstallerNestedJSON, clis.InstallerNamedJSON:
		rewriteJSON(t, path)
	case clis.InstallerHookFile:
		for _, name := range []string{"gig-alpha.json", "gig-beta.json"} {
			rewriteJSON(t, filepath.Join(path, name))
		}
	case clis.InstallerTOMLBlock:
		rewriteTOML(t, path)
	}
}

// extractEntries reads the config and returns every hook it holds, keyed by tool
// (or "person" for the unmarked fixture hook). It is the field-by-field view the
// generic rule compares before and after a rewrite.
func extractEntries(t *testing.T, def *clis.Definition, path string) map[string][]Entry {
	t.Helper()
	out := map[string][]Entry{}
	switch def.Events.Installer.Reader {
	case clis.InstallerNestedJSON:
		root := readJSONObject(t, path)
		hooks, _ := root["hooks"].(map[string]any)
		for event, rawGroups := range hooks {
			groups, _ := rawGroups.([]any)
			for _, rawGroup := range groups {
				group, _ := rawGroup.(map[string]any)
				matcher, matcherPresent := group["matcher"]
				handlers, _ := group["hooks"].([]any)
				for _, rawHandler := range handlers {
					handler, _ := rawHandler.(map[string]any)
					cmd, _ := handler["command"].(string)
					if tool := toolOrPerson(cmd); tool != "" {
						out[tool] = append(out[tool], Entry{Event: event, Matcher: stringValue(matcher), MatcherPresent: matcherPresent, Command: cmd})
					}
				}
			}
		}
	case clis.InstallerNamedJSON:
		root := readJSONObject(t, path)
		for key, rawVal := range root {
			tool := namedTool(key)
			if tool == "" {
				continue
			}
			obj, _ := rawVal.(map[string]any)
			for event, rawArr := range obj {
				arr, _ := rawArr.([]any)
				for _, rawElem := range arr {
					elem, _ := rawElem.(map[string]any)
					if handlers, ok := elem["hooks"].([]any); ok {
						matcher, matcherPresent := elem["matcher"]
						for _, rawHandler := range handlers {
							handler, _ := rawHandler.(map[string]any)
							out[tool] = append(out[tool], Entry{Event: event, Matcher: stringValue(matcher), MatcherPresent: matcherPresent, Command: stringValue(handler["command"])})
						}
						continue
					}
					out[tool] = append(out[tool], Entry{Event: event, Command: stringValue(elem["command"])})
				}
			}
		}
	case clis.InstallerHookFile:
		entries, err := os.ReadDir(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			tool := hookFileTool(entry.Name())
			if tool == "" {
				continue
			}
			root := readJSONObject(t, filepath.Join(path, entry.Name()))
			hooks, _ := root["hooks"].(map[string]any)
			for event, rawArr := range hooks {
				arr, _ := rawArr.([]any)
				for _, rawHandler := range arr {
					handler, _ := rawHandler.(map[string]any)
					matcher, matcherPresent := handler["matcher"]
					out[tool] = append(out[tool], Entry{Event: event, Matcher: stringValue(matcher), MatcherPresent: matcherPresent, Command: stringValue(handler["command"])})
				}
			}
		}
	case clis.InstallerTOMLBlock:
		lines := strings.Split(readBody(t, path), "\n")
		tables, err := scanTOMLTables(lines)
		if err != nil {
			t.Fatal(err)
		}
		for _, tb := range tables {
			tool := tb.owner
			if tool == "" {
				tool = toolOrPerson(tb.command)
			}
			if tool == "" {
				continue
			}
			out[tool] = append(out[tool], Entry{Event: tb.event, Matcher: tb.matcher, MatcherPresent: tb.matcherPresent, Command: tb.command})
		}
	}
	return out
}

// toolOrPerson is MarkedTool plus the fixture person hook.
func toolOrPerson(command string) string {
	if tool := MarkedTool(command); tool != "" {
		return tool
	}
	if command == "echo mine" {
		return "person"
	}
	return ""
}

func namedTool(key string) string {
	if tool, ok := strings.CutPrefix(key, "gig-"); ok && ValidTool(tool) {
		return tool
	}
	if key == "mine" {
		return "person"
	}
	return ""
}

func hookFileTool(name string) string {
	if tool, ok := strings.CutPrefix(name, "gig-"); ok && strings.HasSuffix(tool, ".json") {
		tool = strings.TrimSuffix(tool, ".json")
		if ValidTool(tool) {
			return tool
		}
	}
	if name == "mine.json" {
		return "person"
	}
	return ""
}

func readJSONObject(t *testing.T, path string) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(readBody(t, path)), &out); err != nil {
		t.Fatalf("%s is not a JSON object: %v", path, err)
	}
	return out
}

func stringValue(v any) string {
	s, _ := v.(string)
	return s
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// extractFullEntries returns a full-field representation of every hook: the
// whole handler, group and table, so losing a type, timeout, matcher or extra key
// is caught (not just the event/matcher/command tuple).
func extractFullEntries(t *testing.T, def *clis.Definition, path string) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	switch def.Events.Installer.Reader {
	case clis.InstallerNestedJSON:
		root, err := parseEmptyObject(readBody(t, path))
		if err != nil {
			t.Fatalf("%s is not JSON: %v", path, err)
		}
		hooks := root.get("hooks")
		if hooks == nil || hooks.kind != jObject {
			return out
		}
		for _, ev := range hooks.members {
			if ev.val.kind != jArray {
				continue
			}
			for _, g := range ev.val.elems {
				if g.kind != jObject {
					continue
				}
				hs := g.get("hooks")
				if hs == nil || hs.kind != jArray {
					continue
				}
				for _, h := range hs.elems {
					tool := toolOrPerson(scalarString(h.get("command")))
					if tool != "" {
						out[tool] = append(out[tool], ev.key+"\x00"+canonicalNode(g))
					}
				}
			}
		}
	case clis.InstallerNamedJSON:
		root, err := parseEmptyObject(readBody(t, path))
		if err != nil {
			t.Fatalf("%s is not JSON: %v", path, err)
		}
		for _, m := range root.members {
			tool := namedTool(m.key)
			if tool == "" || m.val.kind != jObject {
				continue
			}
			for _, ev := range m.val.members {
				if ev.val.kind != jArray {
					continue
				}
				for _, elem := range ev.val.elems {
					out[tool] = append(out[tool], m.key+"\x00"+ev.key+"\x00"+canonicalNode(elem))
				}
			}
		}
	case clis.InstallerHookFile:
		entries, err := os.ReadDir(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			tool := hookFileTool(entry.Name())
			if tool == "" {
				continue
			}
			root, err := parseEmptyObject(readBody(t, filepath.Join(path, entry.Name())))
			if err != nil {
				t.Fatalf("%s is not JSON: %v", entry.Name(), err)
			}
			hooks := root.get("hooks")
			if hooks == nil || hooks.kind != jObject {
				continue
			}
			for _, ev := range hooks.members {
				if ev.val.kind != jArray {
					continue
				}
				for _, h := range ev.val.elems {
					out[tool] = append(out[tool], ev.key+"\x00"+canonicalNode(h))
				}
			}
		}
	case clis.InstallerTOMLBlock:
		lines := strings.Split(readBody(t, path), "\n")
		tables, err := scanTOMLTables(lines)
		if err != nil {
			t.Fatal(err)
		}
		for _, tb := range tables {
			tool := tb.owner
			if tool == "" {
				tool = toolOrPerson(tb.command)
			}
			if tool == "" {
				continue
			}
			out[tool] = append(out[tool], strings.Join(lines[tb.start:tb.bodyEnd], "\n"))
		}
	}
	return out
}

// sameStringSet compares two string lists as multisets.
func sameStringSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	as := append([]string(nil), a...)
	bs := append([]string(nil), b...)
	sort.Strings(as)
	sort.Strings(bs)
	for i := range as {
		if as[i] != bs[i] {
			return false
		}
	}
	return true
}

// sameEntrySet compares two entry lists as multisets over event, matcher presence
// and value, and command.
func sameEntrySet(a, b []Entry) bool {
	as, bs := entryKeys(a), entryKeys(b)
	if len(as) != len(bs) {
		return false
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

func entryKeys(entries []Entry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Event + "\x00" + boolMark(e.MatcherPresent) + e.Matcher + "\x00" + e.Command
	}
	return out
}

// rewriteJSON reorders a JSON config the way another writer might: arrays are
// reversed and object keys are re-emitted in sorted order.
func rewriteJSON(t *testing.T, path string) {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(readBody(t, path)), &v); err != nil {
		t.Fatalf("%s is not JSON: %v", path, err)
	}
	out, err := json.MarshalIndent(reverseArrays(v), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(out, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

func reverseArrays(v any) any {
	switch x := v.(type) {
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[len(x)-1-i] = reverseArrays(e)
		}
		return out
	case map[string]any:
		for k, e := range x {
			x[k] = reverseArrays(e)
		}
		return x
	default:
		return v
	}
}

// rewriteTOML strips comments and moves every table below the top-level keys in
// reverse order, the way kimi-code rewrites config.toml.
func rewriteTOML(t *testing.T, path string) {
	t.Helper()
	lines := strings.Split(readBody(t, path), "\n")
	outside, err := tomlOutsideMultiline(lines)
	if err != nil {
		t.Fatal(err)
	}
	var top, cur []string
	var blocks [][]string
	started := false
	for i, line := range lines {
		if outside[i] && strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue // a rewrite drops every comment
		}
		if outside[i] {
			if _, _, ok := parseTOMLTableHeader(line); ok {
				if started {
					blocks = append(blocks, cur)
				}
				started, cur = true, nil
			}
		}
		if started {
			cur = append(cur, line)
		} else {
			top = append(top, line)
		}
	}
	if started {
		blocks = append(blocks, cur)
	}
	out := top
	for i := len(blocks) - 1; i >= 0; i-- {
		out = append(out, blocks[i]...)
	}
	if err := os.WriteFile(path, []byte(strings.Join(out, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
}
