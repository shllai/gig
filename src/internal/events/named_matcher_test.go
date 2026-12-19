package events

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sahil87/gig/internal/clis"
)

// namedMatcherDef is a named-json definition with a flat moment (idle: Stop)
// and matcher moments (tool_start/tool_end), the shape agy 1.5.28 needs: tool
// events fire only as {"matcher": ..., "hooks": [...]} groups.
func namedMatcherDef(path string) *clis.Definition {
	def := eventDef("agy", path, clis.InstallerNamedJSON)
	def.Events.Moments = map[string][]clis.EventHook{
		"idle":       {{Event: "Stop"}},
		"tool_start": {{Event: "PreToolUse", Matcher: "*"}},
		"tool_end":   {{Event: "PostToolUse", Matcher: "*"}},
	}
	return def
}

func namedRig(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	return filepath.Join(t.TempDir(), "hooks.json")
}

var namedArgv = []string{"gig-hook", "{moment}"}

func readBody(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// TestNamedInstall_MatcherEntryIsANestedGroup: an entry with a matcher is one
// group {"matcher", "hooks": [handler]}, the handler carrying no matcher of its
// own; an entry without one stays a flat handler.
func TestNamedInstall_MatcherEntryIsANestedGroup(t *testing.T) {
	path := namedRig(t)
	def := namedMatcherDef(path)
	res, err := namedJSON{}.Install(def, "tool", namedArgv, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Entries) != 3 {
		t.Fatalf("entries = %+v", res.Entries)
	}
	doc, err := parseJSON([]byte(readBody(t, path)))
	if err != nil {
		t.Fatal(err)
	}
	owned := doc.Get("gig-tool")
	if owned == nil {
		t.Fatalf("gig-tool missing:\n%s", readBody(t, path))
	}
	for _, event := range []string{"PreToolUse", "PostToolUse"} {
		arr := owned.Get(event)
		if arr == nil || len(arr.Elems) != 1 {
			t.Fatalf("%s = %v", event, arr)
		}
		group := arr.Elems[0]
		if scalarString(group.Get("matcher")) != "*" || group.Get("type") != nil || group.Get("command") != nil || group.Get("timeout") != nil {
			t.Errorf("%s group = %s, want only matcher and hooks", event, canonicalNode(group))
		}
		inner := group.Get("hooks")
		if inner == nil || inner.Kind != jArray || len(inner.Elems) != 1 {
			t.Fatalf("%s hooks = %v", event, inner)
		}
		h := inner.Elems[0]
		if scalarString(h.Get("type")) != "command" || h.Get("matcher") != nil || h.Get("timeout") == nil ||
			!strings.HasSuffix(scalarString(h.Get("command")), " gig-events:tool") {
			t.Errorf("%s handler = %s", event, canonicalNode(h))
		}
		if kind, text := scalarTyped(h.Get("timeout")); kind != "number" || text != "30" {
			t.Errorf("%s timeout = %s %s, want number 30", event, kind, text)
		}
	}
	stop := owned.Get("Stop")
	if stop == nil || len(stop.Elems) != 1 || stop.Elems[0].Get("hooks") != nil || scalarString(stop.Elems[0].Get("type")) != "command" {
		t.Errorf("Stop = %v, want one flat handler", stop)
	}
}

func TestNamedStatus_NestedInstallIsCurrentAndHandEditsAreStale(t *testing.T) {
	path := namedRig(t)
	def := namedMatcherDef(path)
	if _, err := (namedJSON{}).Install(def, "tool", namedArgv, false); err != nil {
		t.Fatal(err)
	}
	snap := mustPresent(t, namedJSON{}, def)
	if !(namedJSON{}).CurrentFrom(snap, def, "tool", namedArgv) {
		t.Fatalf("a fresh install must read as current:\n%s", readBody(t, path))
	}
	var pre *Entry
	for i, e := range snap.Entries["tool"] {
		if e.Event == "PreToolUse" {
			pre = &snap.Entries["tool"][i]
		}
	}
	if pre == nil || pre.Matcher != "*" || !pre.MatcherPresent || pre.Type != "command" || pre.Timeout != "30" {
		t.Fatalf("PreToolUse entry read back as %+v, want matcher * and its handler", pre)
	}

	body := readBody(t, path)
	for name, edited := range map[string]string{
		"timeout inside the group": strings.Replace(body, `"timeout": 30`, `"timeout": 31`, 1),
		"matcher changed":          strings.Replace(body, `"matcher": "*"`, `"matcher": "Bash"`, 1),
		"extra handler field":      strings.Replace(body, `"type": "command",`, `"type": "command", "async": true,`, 1),
	} {
		if edited == body {
			t.Fatalf("%s: the edit changed nothing in:\n%s", name, body)
		}
		if err := os.WriteFile(path, []byte(edited), 0o600); err != nil {
			t.Fatal(err)
		}
		if (namedJSON{}).CurrentFrom(mustPresent(t, namedJSON{}, def), def, "tool", namedArgv) {
			t.Errorf("%s must read as stale", name)
		}
	}
}

// TestNamedStatus_TheOldFlatMatcherShapeIsStale: the shape gig wrote before
// (a flat handler carrying a matcher field) never fires in agy, so status must
// ask for a reinstall.
func TestNamedStatus_TheOldFlatMatcherShapeIsStale(t *testing.T) {
	path := namedRig(t)
	def := namedMatcherDef(path)
	def.Events.Moments = map[string][]clis.EventHook{"tool_start": {{Event: "PreToolUse", Matcher: "*"}}}
	cmd := BuildEntries(def, "tool", namedArgv)[0].Command
	old := `{"gig-tool": {"PreToolUse": [{"type": "command", "command": ` + jsonQuote(cmd) + `, "timeout": 30, "matcher": "*"}]}}` + "\n"
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	snap := mustPresent(t, namedJSON{}, def)
	if got := snap.Entries["tool"]; len(got) != 1 || got[0].Matcher != "*" || !got[0].MatcherPresent {
		t.Fatalf("old shape read back as %+v", got)
	}
	if (namedJSON{}).CurrentFrom(snap, def, "tool", namedArgv) {
		t.Error("a flat handler with a matcher is not what install writes, so it must read as stale")
	}
}

func TestNamedRemove_CountsNestedHandlers(t *testing.T) {
	path := namedRig(t)
	def := namedMatcherDef(path)
	const person = "{\n  \"mine\": {\n    \"Stop\": [\n      {\n        \"type\": \"command\",\n        \"command\": \"echo mine\"\n      }\n    ]\n  }\n}\n"
	if err := os.WriteFile(path, []byte(person), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := (namedJSON{}).Install(def, "tool", namedArgv, false); err != nil {
		t.Fatal(err)
	}
	res, err := namedJSON{}.Remove(def, "tool", false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Removed != 3 || res.Action != ActionRemoved {
		t.Errorf("remove = %+v, want 3 handlers (two nested, one flat) removed", res)
	}
	if got := readBody(t, path); got != person {
		t.Errorf("rm must restore the person's file exactly:\n%s", got)
	}
}

// TestNamedInstall_FlatOnlyBytesAreUnchanged: with no matcher in a definition,
// the file install writes is byte-for-byte what it was before nested groups.
func TestNamedInstall_FlatOnlyBytesAreUnchanged(t *testing.T) {
	path := namedRig(t)
	def := eventDef("agy", path, clis.InstallerNamedJSON)
	def.Events.Moments = map[string][]clis.EventHook{
		"idle":       {{Event: "Stop"}},
		"turn_start": {{Event: "PreInvocation"}},
	}
	if _, err := (namedJSON{}).Install(def, "tool", namedArgv, false); err != nil {
		t.Fatal(err)
	}
	handler := func(moment string) string {
		for _, e := range BuildEntries(def, "tool", namedArgv) {
			if e.Moment == moment {
				return "      {\n        \"type\": \"command\",\n        \"command\": " + jsonQuote(e.Command) + ",\n        \"timeout\": 30\n      }\n"
			}
		}
		t.Fatalf("no entry for %s", moment)
		return ""
	}
	// Events are written in the definition's moment order: turn_start, then idle.
	want := "{\n  \"gig-tool\": {\n    \"PreInvocation\": [\n" + handler("turn_start") + "    ],\n    \"Stop\": [\n" + handler("idle") + "    ]\n  }\n}\n"
	if got := readBody(t, path); got != want {
		t.Errorf("flat-only install changed:\n got: %q\nwant: %q", got, want)
	}
	snap := mustPresent(t, namedJSON{}, def)
	if !(namedJSON{}).CurrentFrom(snap, def, "tool", namedArgv) {
		t.Error("a flat-only install must still read as current")
	}
	if res, err := (namedJSON{}).Remove(def, "tool", false); err != nil || res.Removed != 2 {
		t.Errorf("remove = %+v, %v, want 2 handlers", res, err)
	}
}

// TestNamedRemove_CountsEveryHandlerInAGroup: a group that holds two handlers
// counts as two, not one.
func TestNamedRemove_CountsEveryHandlerInAGroup(t *testing.T) {
	path := namedRig(t)
	def := namedMatcherDef(path)
	body := `{"gig-tool": {"PreToolUse": [{"matcher": "*", "hooks": [{"type": "command", "command": "a"}, {"type": "command", "command": "b"}]}], "Stop": [{"type": "command", "command": "c"}]}}` + "\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := namedJSON{}.Remove(def, "tool", true)
	if err != nil || res.Removed != 3 {
		t.Errorf("remove = %+v, %v, want 3 handlers", res, err)
	}
}
