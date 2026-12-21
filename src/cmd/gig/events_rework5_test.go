package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// replaceEnv removes key from env and appends key=value, so a test can override
// a variable eventsRig set without leaving a duplicate behind.
func replaceEnv(env []string, key, value string) []string {
	out := make([]string, 0, len(env)+1)
	for _, e := range env {
		if strings.HasPrefix(e, key+"=") {
			continue
		}
		out = append(out, e)
	}
	return append(out, key+"="+value)
}

// TestEventsClaude_RefusesADotDotSymlinkedTarget: the config is reached through
// a directory symlink and the settings file is a relative symlink whose target
// contains `..`. Round 9 refuses any `..` met in a symlink target, so the
// install exits 1 and changes neither the link's target nor the lexically
// collapsed path.
func TestEventsClaude_RefusesADotDotSymlinkedTarget(t *testing.T) {
	root := t.TempDir()
	realDir := filepath.Join(root, "deep", "a", "b", "conf")
	want := filepath.Join(root, "deep", "a", "shared", "settings.json")
	mkdir(t, realDir)
	writeFile(t, want, "{}\n")
	home := filepath.Join(root, "home")
	mkdir(t, home)
	if err := os.Symlink(realDir, filepath.Join(home, ".claude")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../shared/settings.json", filepath.Join(realDir, "settings.json")); err != nil {
		t.Fatal(err)
	}

	f, o := eventsRig(t, "claude")
	o.home = home
	o.env = replaceEnv(o.env, "CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	configured := filepath.Join(home, ".claude", "settings.json")
	r := runEnv(t, o, installArgs("--cli", "claude")...)
	if r.exit != 1 {
		t.Fatalf("exit %d, want 1 (a `..` in a symlink target must be refused): %s%s", r.exit, r.stdout, r.stderr)
	}
	if !strings.Contains(r.stderr, configured) || !strings.Contains(r.stderr, "not allowed in an events path") || !strings.Contains(r.stderr, "symlink target") {
		t.Errorf("the refusal must name %q and say `..` is not allowed in a symlink target: %q", configured, r.stderr)
	}
	if body := readFile(t, want); body != "{}\n" {
		t.Errorf("a refused install updated the link target:\n%s", body)
	}
	if _, err := os.Stat(filepath.Join(root, "shared", "settings.json")); !os.IsNotExist(err) {
		t.Error("a refused install wrote to the lexically collapsed path")
	}
	_ = f
}

// TestEvents_RefusesDuplicateJSONMembers: a config with a duplicate object member
// is malformed. Install refuses it untouched and status reports an error row.
func TestEvents_RefusesDuplicateJSONMembers(t *testing.T) {
	f, o := eventsRig(t, "claude")
	dup := `{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "echo mine"}]}]}, "hooks": {"Stop": [{"hooks": [{"type": "command", "command": "echo other"}]}]}}` + "\n"
	path := writeFile(t, claudeSettings(f.home), dup)
	if r := runEnv(t, o, installArgs("--cli", "claude")...); r.exit != 1 {
		t.Fatalf("install exit = %d, want 1: %s", r.exit, r.stderr)
	}
	if after := readFile(t, path); after != dup {
		t.Error("a duplicate-member config must be left untouched")
	}
	s := runEnv(t, o, "events", "status", "--json")
	if s.exit != 1 {
		t.Fatalf("status exit = %d, want 1: %s", s.exit, s.stdout)
	}
	var found bool
	for _, row := range eventsRows(t, s) {
		if row["cli"] == "claude" && row["present"] == true && strings.Contains(row["detail"].(string), "duplicate") {
			found = true
		}
	}
	if !found {
		t.Errorf("status must report the duplicate-member config: %v", eventsRows(t, s))
	}
}

// TestEventsAgy_InvalidGigKeyIsNotGigs: a top-level key is gig's only when it is
// `gig-` plus a valid tool name. Personal text under a `gig-` prefix is never
// listed as a tool.
func TestEventsAgy_InvalidGigKeyIsNotGigs(t *testing.T) {
	f, o := eventsRig(t, "agy")
	body := `{"gig-personal key": {"Stop": [{"type": "command", "command": "echo mine"}]}}` + "\n"
	writeFile(t, agyHooks(f.home), body)

	r := runEnv(t, o, "events", "ls", "agy", "--json")
	if r.exit != 0 {
		t.Fatalf("ls exit %d: %s", r.exit, r.stderr)
	}
	rows := eventsRows(t, r)
	if len(rows) != 1 {
		t.Fatalf("ls rows = %v", rows)
	}
	if tools, _ := rows[0]["tools"].([]any); len(tools) != 0 {
		t.Errorf("tools = %v, want none: a key that is not gig-<valid name> is not gig's", tools)
	}
	if strings.Contains(r.stdout, "personal") {
		t.Error("an invalid gig key suffix leaked into ls output")
	}

	s := runEnv(t, o, "events", "status", "--json")
	if s.exit != 0 {
		t.Fatalf("status exit %d, want 0 (no tool is present): %s", s.exit, s.stdout)
	}
	for _, row := range eventsRows(t, s) {
		if tool, _ := row["tool"].(string); strings.Contains(tool, "personal") {
			t.Errorf("an invalid gig key was listed as a tool: %v", row)
		}
	}
}

// TestEventsKimi_PayloadControlCharacterIsRefused: a payload value with a
// newline is refused when the definition loads, so install can never write a
// TOML basic string a parser would reject.
func TestEventsKimi_PayloadControlCharacterIsRefused(t *testing.T) {
	f, o := eventsRig(t, "kimi")
	writeCLI(t, f.home, "mykimi", `start: [kimi]
events:
  installer: {reader: toml-block}
  path: "~/mykimi/config.toml"
  moments:
    idle: [{event: Stop}]
  payload:
    chat_field: |
      session
      id
`)
	r := runEnv(t, o, "events", "install", "--by", "hexokit", "--cli", "mykimi", "--", "hook", "{chat_field}")
	if r.exit != 1 {
		t.Fatalf("exit = %d, want 1 (a control character in a substituted value must be refused): %s%s", r.exit, r.stdout, r.stderr)
	}
	if !strings.Contains(r.stderr, "control character") {
		t.Errorf("the refusal must name the control character: %q", r.stderr)
	}
	if _, err := os.Stat(filepath.Join(f.home, "mykimi", "config.toml")); !os.IsNotExist(err) {
		t.Error("a refused definition must write nothing")
	}
}

// TestEventsAgy_GroupLevelFieldIsCompared: agy's owned value is the whole
// gig-<tool> object, so a group-level field install does not write is stale.
func TestEventsAgy_GroupLevelFieldIsCompared(t *testing.T) {
	f, o := eventsRig(t, "agy")
	if r := runEnv(t, o, installArgs("--cli", "agy")...); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	path := agyHooks(f.home)
	body := readFile(t, path)
	edited := strings.Replace(body, `"gig-hexokit": {`, `"gig-hexokit": {`+"\n    \"enabled\": false,", 1)
	if edited == body {
		t.Fatalf("the fixture has no owned group to extend:\n%s", body)
	}
	os.WriteFile(path, []byte(edited), 0o644)

	if r := runEnv(t, o, "events", "status"); r.exit != 1 {
		t.Errorf("a group-level field install does not write must be stale, exit = %d", r.exit)
	}
	if d := runEnv(t, o, "doctor", "--json"); true {
		if status, _, ok := eventsDoctorCheck(t, d, "hooks:agy"); !ok || status != "warn" {
			t.Errorf("hooks:agy = %q (present %v), want warn", status, ok)
		}
	}
	r := runEnv(t, o, installArgs("--cli", "agy", "--json")...)
	if r.exit != 0 {
		t.Fatalf("reinstall: %s", r.stderr)
	}
	if got := eventsJSON(t, r)["clis"].([]any)[0].(map[string]any)["action"]; got == "unchanged" {
		t.Errorf("a reinstall over an extra group field must rewrite it, action = %v", got)
	}
	if after := readFile(t, path); strings.Contains(after, "enabled") {
		t.Errorf("the reinstall left the extra group field in place:\n%s", after)
	}
}

// TestEventsClaude_GroupLevelFieldIsCompared: a nested-json matcher group with a
// field install does not write is stale, not only the handlers within it.
func TestEventsClaude_GroupLevelFieldIsCompared(t *testing.T) {
	f, o := eventsRig(t, "claude")
	if r := runEnv(t, o, installArgs("--cli", "claude")...); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	path := claudeSettings(f.home)
	body := readFile(t, path)
	needle := "      {\n        \"hooks\": ["
	edited := strings.Replace(body, needle, "      {\n        \"note\": \"extra\",\n        \"hooks\": [", 1)
	if edited == body {
		t.Fatalf("the fixture has no group to extend:\n%s", body)
	}
	os.WriteFile(path, []byte(edited), 0o644)

	if r := runEnv(t, o, "events", "status"); r.exit != 1 {
		t.Errorf("a group-level field install does not write must be stale, exit = %d", r.exit)
	}
	r := runEnv(t, o, installArgs("--cli", "claude", "--json")...)
	if r.exit != 0 {
		t.Fatalf("reinstall: %s", r.stderr)
	}
	if got := eventsJSON(t, r)["clis"].([]any)[0].(map[string]any)["action"]; got == "unchanged" {
		t.Errorf("a reinstall over an extra group field must rewrite it, action = %v", got)
	}
	if after := readFile(t, path); strings.Contains(after, "extra") {
		t.Errorf("the reinstall left the extra group field in place:\n%s", after)
	}
}

// TestEventsClaude_ValueEquivalentEscapeIsCurrent: status compares decoded JSON
// values, so an escaped spelling of the same command is current, not stale.
func TestEventsClaude_ValueEquivalentEscapeIsCurrent(t *testing.T) {
	f, o := eventsRig(t, "claude")
	if r := runEnv(t, o, installArgs("--cli", "claude")...); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	path := claudeSettings(f.home)
	body := readFile(t, path)
	edited := strings.Replace(body, ">/dev/null", "\\u003e/dev/null", 1)
	if edited == body {
		t.Fatalf("the fixture has no command to escape:\n%s", body)
	}
	os.WriteFile(path, []byte(edited), 0o644)

	if r := runEnv(t, o, "events", "status"); r.exit != 0 {
		t.Errorf("a value-equivalent escape must be current, exit = %d: %s", r.exit, r.stdout)
	}
	if d := runEnv(t, o, "doctor", "--json"); true {
		if status, _, ok := eventsDoctorCheck(t, d, "hooks:claude"); !ok || status != "ok" {
			t.Errorf("hooks:claude = %q (present %v), want ok", status, ok)
		}
	}
	if r := runEnv(t, o, installArgs("--cli", "claude", "--json")...); r.exit != 0 {
		t.Fatalf("reinstall: %s", r.stderr)
	} else if got := eventsJSON(t, r)["clis"].([]any)[0].(map[string]any)["action"]; got != "unchanged" {
		t.Errorf("a value-equivalent escape must reinstall as unchanged, action = %v", got)
	}
}

// TestEventsClaude_MalformedHooksShapeIsAnErrorRow: a config whose structure
// install refuses yields a status error row counted as stale, and install and rm
// refuse the same file untouched.
func TestEventsClaude_MalformedHooksShapeIsAnErrorRow(t *testing.T) {
	f, o := eventsRig(t, "claude")
	body := `{"hooks": []}` + "\n"
	path := writeFile(t, claudeSettings(f.home), body)
	for _, args := range [][]string{
		installArgs("--cli", "claude"),
		{"events", "rm", "--by", "hexokit", "--cli", "claude"},
	} {
		if r := runEnv(t, o, args...); r.exit != 1 {
			t.Errorf("%v exit = %d, want 1", args, r.exit)
		}
	}
	if after := readFile(t, path); after != body {
		t.Error("a config install refuses must be left untouched")
	}

	s := runEnv(t, o, "events", "status", "--json")
	if s.exit != 1 {
		t.Fatalf("status exit = %d, want 1: %s", s.exit, s.stdout)
	}
	var rows []map[string]any
	for _, row := range eventsRows(t, s) {
		if row["cli"] == "claude" {
			rows = append(rows, row)
		}
	}
	if len(rows) != 1 || rows[0]["present"] != true || rows[0]["detail"].(string) == "" {
		t.Errorf("want one file-level error row for claude, got %v", rows)
	}
}

// TestEventsCopilot_DryRunAndLiveRefuseAnOverLongChain: the removal path checks
// the same deterministic limits in preview as when it runs, so --dry-run never
// promises a removal the live command refuses.
func TestEventsCopilot_DryRunAndLiveRefuseAnOverLongChain(t *testing.T) {
	f, o := eventsRig(t, "copilot")
	hookDir := filepath.Dir(copilotHookFile(f.home, "hexokit"))
	mkdir(t, hookDir)
	owned := filepath.Join(hookDir, "target.json")
	writeFile(t, owned, `{"version": "1", "hooks": {"Stop": [{"type": "command", "command": "/bin/sh -c 'true' gig-events:hexokit"}]}}`+"\n")
	cur := owned
	// One link longer than fileio.go's maxSymlinkHops (16), while the kernel
	// still follows the chain.
	const overBound = 17
	for i := 1; i <= overBound; i++ {
		next := filepath.Join(hookDir, fmt.Sprintf("link-%d", i))
		if err := os.Symlink(cur, next); err != nil {
			t.Fatal(err)
		}
		cur = next
	}
	if err := os.Symlink(cur, copilotHookFile(f.home, "hexokit")); err != nil {
		t.Fatal(err)
	}

	dry := runEnv(t, o, "events", "rm", "--by", "hexokit", "--cli", "copilot", "--dry-run")
	if dry.exit != 1 {
		t.Errorf("dry-run exit = %d, want 1 (the over-long chain must be refused in preview)", dry.exit)
	}
	live := runEnv(t, o, "events", "rm", "--by", "hexokit", "--cli", "copilot")
	if live.exit != 1 {
		t.Errorf("live exit = %d, want 1", live.exit)
	}
}
