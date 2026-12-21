package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
)

// eventsEnvelope is the schema-1 shape every `gig events ... --json` prints.
type eventsEnvelope struct {
	Schema   int             `json:"schema"`
	Result   json.RawMessage `json:"result"`
	Warnings []string        `json:"warnings"`
	Error    *envelopeErr    `json:"error"`
}

// eventsRig installs fake agent binaries on a PATH that holds nothing else (the
// caller's PATH is not inherited, so a host CLI can never look installed) and
// clears every agent home variable so the definitions resolve under the temp
// HOME.
func eventsRig(t *testing.T, agents ...string) (*fakeEnv, opts) {
	t.Helper()
	f := newFake(t)
	for _, a := range agents {
		f.agent(a)
	}
	o := f.opts(agentHomeEnv()...)
	// A temp state home keeps the advisory locks inside the test's own tree, never
	// in the caller's ~/.local/state.
	o.env = append(o.env, "PATH="+f.bin, "XDG_STATE_HOME="+t.TempDir())
	return f, o
}

// agentHomeEnv clears the CLI home variables an inherited environment might set.
func agentHomeEnv() []string {
	return []string{"CLAUDE_CONFIG_DIR=", "CODEX_HOME=", "COPILOT_HOME=", "KIMI_CODE_HOME=", "XDG_CONFIG_HOME="}
}

func eventsJSON(t *testing.T, r result) map[string]any {
	t.Helper()
	var env eventsEnvelope
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatalf("not JSON: %v\n%s\nstderr: %s", err, r.stdout, r.stderr)
	}
	if env.Schema != 1 {
		t.Errorf("schema = %d, want 1", env.Schema)
	}
	var out map[string]any
	json.Unmarshal(env.Result, &out)
	return out
}

// eventsRows decodes a list-result envelope (ls as array, status as {clis}).
func eventsRows(t *testing.T, r result) []map[string]any {
	t.Helper()
	var env eventsEnvelope
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatalf("not JSON: %v\n%s\nstderr: %s", err, r.stdout, r.stderr)
	}
	var rows []map[string]any
	if err := json.Unmarshal(env.Result, &rows); err == nil {
		return rows
	}
	var obj struct {
		CLIs []map[string]any `json:"clis"`
	}
	if err := json.Unmarshal(env.Result, &obj); err != nil || obj.CLIs == nil {
		t.Fatalf("result is neither a row list nor {clis}: %v\n%s", err, env.Result)
	}
	return obj.CLIs
}

func readJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		t.Fatalf("%s is not JSON: %v\n%s", path, err, data)
	}
	return m
}

// nestedEntries lists every handler under hooks → event → group → handler.
func nestedEntries(t *testing.T, path string) []map[string]string {
	t.Helper()
	m := readJSON(t, path)
	hooks, _ := m["hooks"].(map[string]any)
	var out []map[string]string
	for event, rawGroups := range hooks {
		groups, _ := rawGroups.([]any)
		for _, rawGroup := range groups {
			group, _ := rawGroup.(map[string]any)
			matcher, _ := group["matcher"].(string)
			handlers, _ := group["hooks"].([]any)
			for _, rawHandler := range handlers {
				handler, _ := rawHandler.(map[string]any)
				command, _ := handler["command"].(string)
				out = append(out, map[string]string{"event": event, "matcher": matcher, "command": command})
			}
		}
	}
	return out
}

func gigCommands(entries []map[string]string, tool string) []string {
	var out []string
	for _, e := range entries {
		if strings.HasSuffix(e["command"], " gig-events:"+tool) {
			out = append(out, e["event"]+"|"+e["matcher"]+"|"+e["command"])
		}
	}
	return out
}

func claudeSettings(home string) string { return filepath.Join(home, ".claude", "settings.json") }

func installArgs(extra ...string) []string {
	args := []string{"events", "install", "--by", "hexokit"}
	args = append(args, extra...)
	return append(args, "--", "/bin/sh", "-c", "true", "{cli}", "{moment}")
}

func TestEventsClaude_InstallIntoEmptyConfig(t *testing.T) {
	f, o := eventsRig(t, "claude")
	r := runEnv(t, o, installArgs("--cli", "claude")...)
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	entries := nestedEntries(t, claudeSettings(f.home))
	if len(entries) != 13 { // 10 moments: 9 core + PreCompact, PostCompact, SubagentStart, SubagentStop
		t.Fatalf("entries = %d, want 13", len(entries))
	}
	for _, e := range entries {
		if !strings.HasPrefix(e["command"], "/bin/sh -c ") || !strings.HasSuffix(e["command"], " gig-events:hexokit") {
			t.Errorf("command = %q, want the marked /bin/sh form", e["command"])
		}
		if !strings.Contains(e["command"], `'claude'`) {
			t.Errorf("command = %q, want the substituted argv", e["command"])
		}
	}
	if _, err := os.Stat(filepath.Join(f.home, ".config", "gig", "events.d", "hexokit.yaml")); err != nil {
		t.Errorf("events.d record missing: %v", err)
	}
}

func TestEventsClaude_PreservesPersonAndRestoresBytes(t *testing.T) {
	for _, unit := range []string{"  ", "    "} {
		t.Run("indent="+unit, func(t *testing.T) {
			f, o := eventsRig(t, "claude")
			// A canonical (json.Indent-formatted) file must round-trip exactly.
			doc := map[string]any{
				"theme": "dark",
				"big":   json.Number("12345678901234567890"),
				"cmd":   "a && b",
				"hooks": map[string]any{
					"Stop": []any{map[string]any{
						"hooks": []any{map[string]any{"type": "command", "command": "echo mine"}},
					}},
				},
			}
			out, _ := json.MarshalIndent(doc, "", unit)
			original := strings.ReplaceAll(string(out), "\\u0026", "&") + "\n"
			path := writeFile(t, claudeSettings(f.home), original)
			if r := runEnv(t, o, installArgs("--cli", "claude")...); r.exit != 0 {
				t.Fatalf("install exit %d: %s%s", r.exit, r.stdout, r.stderr)
			}
			after, _ := os.ReadFile(path)
			for _, want := range []string{"12345678901234567890", "a && b", "echo mine", "gig-events:hexokit"} {
				if !strings.Contains(string(after), want) {
					t.Errorf("after install, %q is missing:\n%s", want, after)
				}
			}
			// The person's Stop handler comes before gig's group.
			if strings.Index(string(after), "echo mine") > strings.Index(string(after), "gig-events:hexokit") {
				t.Error("the person's handler must keep its position before gig's")
			}
			if r := runEnv(t, o, "events", "rm", "--by", "hexokit", "--cli", "claude"); r.exit != 0 {
				t.Fatalf("rm exit %d: %s%s", r.exit, r.stdout, r.stderr)
			}
			restored, _ := os.ReadFile(path)
			if string(restored) != original {
				t.Errorf("rm did not restore the file byte-for-byte:\n%s", restored)
			}
		})
	}
}

func TestEventsClaude_ReinstallIsUnchanged(t *testing.T) {
	f, o := eventsRig(t, "claude")
	if r := runEnv(t, o, installArgs("--cli", "claude")...); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	path := claudeSettings(f.home)
	first, _ := os.ReadFile(path)
	r := runEnv(t, o, installArgs("--cli", "claude", "--json")...)
	m := eventsJSON(t, r)
	clis := m["clis"].([]any)
	if got := clis[0].(map[string]any)["action"]; got != "unchanged" {
		t.Errorf("second install action = %v, want unchanged", got)
	}
	second, _ := os.ReadFile(path)
	if string(first) != string(second) {
		t.Error("an unchanged install must not rewrite the file")
	}
}

func TestEventsClaude_DryRunWritesNothingAndHidesContent(t *testing.T) {
	f, o := eventsRig(t, "claude")
	original := `{"secret": "SECRET-XYZ", "hooks": {}}` + "\n"
	path := writeFile(t, claudeSettings(f.home), original)
	r := runEnv(t, o, installArgs("--cli", "claude", "--dry-run")...)
	if r.exit != 0 {
		t.Fatalf("exit %d: %s", r.exit, r.stderr)
	}
	if !strings.Contains(r.stdout, "would write") || !strings.Contains(r.stdout, "session_start") {
		t.Errorf("dry-run output must name the planned entries: %s", r.stdout)
	}
	all := r.stdout + r.stderr
	if strings.Contains(all, "SECRET-XYZ") {
		t.Error("dry-run must never print the config file's content")
	}
	after, _ := os.ReadFile(path)
	if string(after) != original {
		t.Error("dry-run changed the config file")
	}
	if _, err := os.Stat(filepath.Join(f.home, ".config", "gig", "events.d", "hexokit.yaml")); err == nil {
		t.Error("dry-run must not write the events.d record")
	}
}

func TestEventsClaude_TwoToolsCoexistAndRemoveOnlyTheirOwn(t *testing.T) {
	f, o := eventsRig(t, "claude")
	person := `{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "echo mine"}]}]}}` + "\n"
	path := writeFile(t, claudeSettings(f.home), person)
	for _, tool := range []string{"hexokit", "fab"} {
		if r := runEnv(t, o, "events", "install", "--by", tool, "--cli", "claude", "--", "hook", "{moment}"); r.exit != 0 {
			t.Fatalf("install %s: %s", tool, r.stderr)
		}
	}
	entries := nestedEntries(t, path)
	if len(gigCommands(entries, "hexokit")) == 0 || len(gigCommands(entries, "fab")) == 0 {
		t.Fatal("both tools' entries must be present")
	}

	// Join a person's handler into the group holding hexokit's Stop entry.
	data, _ := os.ReadFile(path)
	var doc map[string]any
	json.Unmarshal(data, &doc)
	hooks := doc["hooks"].(map[string]any)
	for _, rawGroup := range hooks["Stop"].([]any) {
		group := rawGroup.(map[string]any)
		handlers := group["hooks"].([]any)
		if strings.Contains(handlers[0].(map[string]any)["command"].(string), "gig-events:hexokit") {
			group["hooks"] = append(handlers, map[string]any{"type": "command", "command": "echo shared-group"})
		}
	}
	out, _ := json.MarshalIndent(doc, "", "  ")
	os.WriteFile(path, append(out, '\n'), 0o644)

	if r := runEnv(t, o, "events", "rm", "--by", "hexokit", "--cli", "claude"); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	entries = nestedEntries(t, path)
	if len(gigCommands(entries, "fab")) == 0 {
		t.Error("rm of hexokit must leave fab's entries")
	}
	if len(gigCommands(entries, "hexokit")) != 0 {
		t.Error("rm must remove hexokit's entries")
	}
	after, _ := os.ReadFile(path)
	for _, want := range []string{"echo mine", "echo shared-group"} {
		if !strings.Contains(string(after), want) {
			t.Errorf("rm removed the person's handler %q", want)
		}
	}
}

func TestEventsClaude_StatusStale(t *testing.T) {
	f, o := eventsRig(t, "claude")
	if r := runEnv(t, o, installArgs("--cli", "claude")...); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	r := runEnv(t, o, "events", "status", "--json")
	if r.exit != 0 {
		t.Fatalf("fresh install status exit %d: %s", r.exit, r.stderr)
	}
	// Hand-edit one command.
	path := claudeSettings(f.home)
	data, _ := os.ReadFile(path)
	edited := strings.Replace(string(data), "'session_start'", "'bogus'", 1)
	os.WriteFile(path, []byte(edited), 0o644)
	r = runEnv(t, o, "events", "status", "--json")
	if r.exit != 1 {
		t.Fatalf("stale status exit = %d, want 1", r.exit)
	}
	rows := eventsRows(t, r)
	var stale bool
	for _, row := range rows {
		if row["current"] == false && row["present"] == true {
			stale = true
		}
	}
	if !stale {
		t.Error("no stale row reported")
	}
}

func TestEventsClaude_StatusDangling(t *testing.T) {
	f, o := eventsRig(t, "claude")
	hook := filepath.Join(f.bin, "myhook")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if r := runEnv(t, o, "events", "install", "--by", "hexokit", "--cli", "claude", "--", hook, "{moment}"); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	if r := runEnv(t, o, "events", "status"); r.exit != 0 {
		t.Fatalf("current status exit %d: %s", r.exit, r.stdout)
	}
	os.Remove(hook)
	r := runEnv(t, o, "events", "status")
	if r.exit != 1 {
		t.Fatalf("dangling status exit = %d, want 1", r.exit)
	}
	if !strings.Contains(r.stdout, "dangling") {
		t.Errorf("status output lacks dangling: %s", r.stdout)
	}
}

func TestEventsClaude_RefusesMalformedAndFifoWithoutHanging(t *testing.T) {
	t.Run("malformed", func(t *testing.T) {
		f, o := eventsRig(t, "claude")
		path := writeFile(t, claudeSettings(f.home), "{bad\n")
		r := runEnv(t, o, installArgs("--cli", "claude")...)
		if r.exit != 1 {
			t.Fatalf("exit = %d, want 1", r.exit)
		}
		after, _ := os.ReadFile(path)
		if string(after) != "{bad\n" {
			t.Error("a malformed file must be left untouched")
		}
	})
	t.Run("fifo", func(t *testing.T) {
		f, o := eventsRig(t, "claude")
		mkdir(t, filepath.Dir(claudeSettings(f.home)))
		if err := syscall.Mkfifo(claudeSettings(f.home), 0o600); err != nil {
			t.Skipf("mkfifo: %v", err)
		}
		r := runEnv(t, o, installArgs("--cli", "claude")...)
		if r.exit != 1 {
			t.Fatalf("fifo exit = %d, want 1 (no hang)", r.exit)
		}
	})
}

func TestEventsClaude_SymlinkSurvives(t *testing.T) {
	f, o := eventsRig(t, "claude")
	real := filepath.Join(t.TempDir(), "realfile.json")
	writeFile(t, real, "{\"hooks\": {}}\n")
	link := claudeSettings(f.home)
	mkdir(t, filepath.Dir(link))
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if r := runEnv(t, o, installArgs("--cli", "claude")...); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	info, err := os.Lstat(link)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the symlink was replaced: %v", err)
	}
	body, _ := os.ReadFile(real)
	if !strings.Contains(string(body), "gig-events:hexokit") {
		t.Error("the symlink target was not updated")
	}
}

func TestEvents_UsageErrors(t *testing.T) {
	_, o := eventsRig(t, "claude")
	long := strings.Repeat("a", 65)
	cases := [][]string{
		{"events", "install", "--", "hook"},                              // --by missing
		{"events", "install", "--by", long, "--", "hook"},                // 65 characters
		{"events", "install", "--by", "-tool", "--", "hook"},             // leading dash
		{"events", "install", "--by", "hexokit"},                         // no -- argv
		{"events", "install", "--by", "hexokit", "--", "hook", "{nope}"}, // unknown placeholder
		{"events", "install", "--by", "hexokit", "--", "hook", "a\x01b"}, // control char
		{"events", "install", "--by", "hexokit", "claude", "--", "hook"}, // positional before --
	}
	for _, args := range cases {
		r := runEnv(t, o, args...)
		if r.exit != 2 {
			t.Errorf("%v exit = %d, want 2 (stderr %q)", args, r.exit, r.stderr)
		}
	}
	// A 64-character tool name, and one with an underscore, are fine.
	for _, tool := range []string{strings.Repeat("a", 64), "Bad_Name"} {
		r := runEnv(t, o, "events", "rm", "--by", tool, "--dry-run")
		if r.exit != 0 {
			t.Errorf("--by %q: exit %d, want 0", tool, r.exit)
		}
	}
}

func TestEvents_UnknownCLIAndEventless(t *testing.T) {
	_, o := eventsRig(t, "claude")
	if r := runEnv(t, o, "events", "install", "--by", "hexokit", "--cli", "claud", "--", "hook"); r.exit != 1 {
		t.Errorf("unknown CLI exit = %d, want 1", r.exit)
	}
	if r := runEnv(t, o, "events", "ls", "bogus"); r.exit != 1 {
		t.Errorf("ls unknown exit = %d, want 1", r.exit)
	}
}

func TestEventsClaude_InstalledEntryExitsZeroAndIsSilent(t *testing.T) {
	f, o := eventsRig(t, "claude")
	if r := runEnv(t, o, "events", "install", "--by", "hexokit", "--cli", "claude", "--", "/bin/sh", "-c", "echo noisy; exit 3"); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	cmdString := ""
	for _, e := range nestedEntries(t, claudeSettings(f.home)) {
		if strings.HasSuffix(e["command"], " gig-events:hexokit") {
			cmdString = e["command"]
			break
		}
	}
	out, err := exec.Command("/bin/sh", "-c", cmdString).CombinedOutput()
	if err != nil || len(out) != 0 {
		t.Errorf("installed entry: err %v, output %q; want exit 0 and no output", err, out)
	}
}

func TestEventsLs(t *testing.T) {
	f, o := eventsRig(t, "claude", "codex")
	r := runEnv(t, o, "events", "ls", "--json")
	if r.exit != 0 {
		t.Fatalf("exit %d: %s", r.exit, r.stderr)
	}
	rows := eventsRows(t, r)
	for _, row := range rows {
		if row["cli"] == "claude" && row["installer"] != "nested-json" {
			t.Errorf("claude row = %v", row)
		}
		if row["cli"] == "kimi" {
			t.Error("ls must list only installed CLIs")
		}
	}
	// A named uninstalled CLI is still listed.
	r = runEnv(t, o, "events", "ls", "kimi", "--json")
	one := eventsRows(t, r)
	if len(one) != 1 || one[0]["cli"] != "kimi" {
		t.Errorf("named kimi row = %v", one)
	}
	_ = f
}

func TestHooksCommand_PrimaryAndHiddenEventsAlias(t *testing.T) {
	help := run(t, "--help")
	if help.exit != 0 {
		t.Fatalf("--help exit %d", help.exit)
	}
	if !regexp.MustCompile(`(?m)^  hooks\b`).MatchString(help.stdout) {
		t.Errorf("gig --help missing visible `hooks` command:\n%s", help.stdout)
	}
	if regexp.MustCompile(`(?m)^  events\b`).MatchString(help.stdout) {
		t.Errorf("gig --help must hide `events` alias:\n%s", help.stdout)
	}

	_, o := eventsRig(t, "claude")
	// Install via legacy `gig events install`, inspect via primary `gig hooks status` & `ls`, remove via `gig hooks rm`.
	if r := runEnv(t, o, "events", "install", "--by", "hexokit", "--cli", "claude", "--", "claude", "agent", "hook", "{cli}", "{moment}"); r.exit != 0 {
		t.Fatalf("events install: exit %d, stderr %q", r.exit, r.stderr)
	}
	hooksStatus := runEnv(t, o, "hooks", "status", "--json")
	eventsStatus := runEnv(t, o, "events", "status", "--json")
	if hooksStatus.exit != 0 || eventsStatus.exit != 0 || hooksStatus.stdout != eventsStatus.stdout {
		t.Fatalf("status mismatch:\nhooks (exit %d): %s\nevents (exit %d): %s", hooksStatus.exit, hooksStatus.stdout, eventsStatus.exit, eventsStatus.stdout)
	}
	hooksLs := runEnv(t, o, "hooks", "ls", "--json")
	eventsLs := runEnv(t, o, "events", "ls", "--json")
	if hooksLs.exit != 0 || eventsLs.exit != 0 || hooksLs.stdout != eventsLs.stdout {
		t.Fatalf("ls mismatch:\nhooks (exit %d): %s\nevents (exit %d): %s", hooksLs.exit, hooksLs.stdout, eventsLs.exit, eventsLs.stdout)
	}
	if r := runEnv(t, o, "hooks", "rm", "--by", "hexokit"); r.exit != 0 {
		t.Fatalf("hooks rm: exit %d, stderr %q", r.exit, r.stderr)
	}
}
