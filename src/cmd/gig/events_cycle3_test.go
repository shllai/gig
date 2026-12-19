package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestEvents_RefusedSoleTargetKeepsTheRecord: a registration the run replaces
// only when a target actually ended written or unchanged. A sole Copilot target
// refused for an unowned file must leave the working Claude registration alone.
func TestEvents_RefusedSoleTargetKeepsTheRecord(t *testing.T) {
	f, o := eventsRig(t, "claude", "copilot")
	if r := runEnv(t, o, installArgs("--cli", "claude")...); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	record := filepath.Join(f.home, ".config", "gig", "events.d", "hexokit.yaml")
	before := readFile(t, record)
	// A person's file at gig's Copilot name is not owned: the install refuses it.
	writeFile(t, copilotHookFile(f.home, "hexokit"), "{\"version\":1,\"hooks\":{}}\n")
	r := runEnv(t, o, "events", "install", "--by", "hexokit", "--cli", "copilot", "--", "/bin/sh", "-c", "true", "other", "{moment}")
	if r.exit != 1 {
		t.Fatalf("exit = %d, want 1: %s", r.exit, r.stderr)
	}
	if after := readFile(t, record); after != before {
		t.Errorf("a wholly refused request replaced the registration:\n%s\nwant\n%s", after, before)
	}
	if s := runEnv(t, o, "events", "status"); s.exit != 0 {
		t.Errorf("the working Claude hooks must stay current, exit %d", s.exit)
	}

	// The same holds without --cli: a run whose every target was refused writes
	// no record at all.
	f2, o2 := eventsRig(t, "copilot")
	writeFile(t, copilotHookFile(f2.home, "hexokit"), "{\"version\":1,\"hooks\":{}}\n")
	if r := runEnv(t, o2, installArgs()...); r.exit != 1 {
		t.Fatalf("exit = %d, want 1: %s", r.exit, r.stderr)
	}
	record2 := filepath.Join(f2.home, ".config", "gig", "events.d", "hexokit.yaml")
	if _, err := os.Stat(record2); !os.IsNotExist(err) {
		t.Error("a run that wrote or confirmed nothing must not record the registration")
	}
}

// TestEvents_SharedPathThroughASymlinkedDirectory: two definitions reaching one
// config file by a real and a symlinked route are the same path, so the shared
// conflict is reported — and both text and JSON surfaces name the other CLI.
func TestEvents_SharedPathThroughASymlinkedDirectory(t *testing.T) {
	f, o := eventsRig(t, "claude")
	real := filepath.Join(f.home, ".claude-real")
	mkdir(t, real)
	if err := os.Symlink(real, filepath.Join(f.home, ".claude")); err != nil {
		t.Fatal(err)
	}
	writeCLI(t, f.home, "myclaude", "extends: claude\nstart: [claude]\nevents:\n  path: \"~/.claude-real/settings.json\"\n")

	r := runEnv(t, o, installArgs("--cli", "claude", "--json")...)
	if r.exit != 1 {
		t.Fatalf("exit = %d, want 1 (the symlinked route shares claude's config): %s", r.exit, r.stderr)
	}
	m := eventsJSON(t, r)
	row := m["clis"].([]any)[0].(map[string]any)
	if row["action"] != "failed" || !strings.Contains(row["error"].(string), "shares the events config") {
		t.Errorf("install row = %v, want a shared-config refusal", row)
	}
	if _, err := os.Stat(filepath.Join(real, "settings.json")); !os.IsNotExist(err) {
		t.Error("a refused install must write nothing through the symlinked route")
	}
	// The advice offers a distinct events.path, which works even when the
	// definition inherits its events block.
	if !strings.Contains(row["error"].(string), "distinct events.path") {
		t.Errorf("the refusal must offer a distinct events.path: %v", row["error"])
	}

	// JSON status names the conflict.
	rows := eventsRows(t, runEnv(t, o, "events", "status", "--json"))
	var found bool
	for _, srow := range rows {
		if srow["cli"] == "claude" && strings.Contains(srow["detail"].(string), "myclaude") {
			found = true
		}
	}
	if !found {
		t.Errorf("status must name the conflicting CLI: %v", rows)
	}
	// Plain text status and ls print the detail column, so the conflict is
	// visible without --json.
	if plain := runEnv(t, o, "events", "status"); !strings.Contains(plain.stdout, "shares the events config") {
		t.Errorf("plain status omits the detail: %q", plain.stdout)
	}
	if plain := runEnv(t, o, "events", "ls", "claude"); !strings.Contains(plain.stdout, "shares the events config") {
		t.Errorf("plain ls omits the detail: %q", plain.stdout)
	}
}

// TestEventsKimi_TwoBlocksForOneToolCollapse: two blocks for one tool are no
// longer ambiguous — every table is owned by its content, so install removes both
// and writes one fresh block.
func TestEventsKimi_TwoBlocksForOneToolCollapse(t *testing.T) {
	f, o := eventsRig(t, "kimi")
	block := "# >>> gig events: hexokit >>>\n[[hooks]]\nevent = \"SessionStart\"\ncommand = \"/bin/sh -c 'true' gig-events:hexokit\"\n# <<< gig events: hexokit <<<\n"
	path := writeFile(t, kimiConfig(f.home), block+block)
	if r := runEnv(t, o, installArgs("--cli", "kimi")...); r.exit != 0 {
		t.Fatalf("install exit = %d, want 0: %s", r.exit, r.stderr)
	}
	after := readFile(t, path)
	if got := strings.Count(after, "gig-events:hexokit"); got != 13 {
		t.Errorf("install left %d hexokit hooks, want 13:\n%s", got, after)
	}
	if got := strings.Count(after, "# >>> gig events: hexokit >>>"); got != 1 {
		t.Errorf("install left %d begin markers, want 1", got)
	}
	if r := runEnv(t, o, "events", "rm", "--by", "hexokit", "--cli", "kimi"); r.exit != 0 {
		t.Errorf("rm exit = %d, want 0: %s", r.exit, r.stderr)
	}
}

// TestEventsKimi_MarkerNameIsText: a marker whose name is not valid is an
// ordinary comment, never a diagnostic.
func TestEventsKimi_MarkerNameIsText(t *testing.T) {
	f, o := eventsRig(t, "kimi")
	writeFile(t, kimiConfig(f.home), "# >>> gig events: SECRET TOKEN >>>\n")
	for _, args := range [][]string{
		installArgs("--cli", "kimi"),
		{"events", "rm", "--by", "hexokit", "--cli", "kimi"},
	} {
		r := runEnv(t, o, args...)
		if r.exit != 0 {
			t.Fatalf("%v exit = %d, want 0: %s", args, r.exit, r.stderr)
		}
		if strings.Contains(r.stderr, "SECRET") {
			t.Errorf("%v disclosed the marker's text: %q", args, r.stderr)
		}
	}
}

// TestEvents_StatusReportsAGigNamedFileProblemWithoutRecord: a malformed file
// at gig's own name is reported even when no tool was ever recorded, and a
// regular file where the hooks directory belongs is reported too.
func TestEvents_StatusReportsAGigNamedFileProblemWithoutRecord(t *testing.T) {
	f, o := eventsRig(t, "copilot")
	writeFile(t, copilotHookFile(f.home, "orphan"), "{broken\n")
	r := runEnv(t, o, "events", "status", "--json")
	if r.exit != 1 {
		t.Fatalf("exit = %d, want 1", r.exit)
	}
	found := false
	for _, row := range eventsRows(t, r) {
		if row["cli"] == "copilot" && row["tool"] == "orphan" && row["present"] == true &&
			strings.Contains(row["detail"].(string), "not valid JSON") {
			found = true
		}
	}
	if !found {
		t.Errorf("the malformed gig-named file must be a row: %v", eventsRows(t, r))
	}

	// A regular file at the hooks-directory path is not a directory.
	f2, o2 := eventsRig(t, "copilot")
	writeFile(t, filepath.Join(f2.home, ".copilot", "hooks"), "not a directory\n")
	r = runEnv(t, o2, "events", "status", "--json")
	if r.exit != 1 {
		t.Fatalf("non-directory path: exit = %d, want 1", r.exit)
	}
	found = false
	for _, row := range eventsRows(t, r) {
		if row["cli"] == "copilot" && strings.Contains(row["detail"].(string), "not a directory") {
			found = true
		}
	}
	if !found {
		t.Errorf("a non-directory hooks path must be reported: %v", eventsRows(t, r))
	}
}

// TestEvents_StatusConfigWideErrorIsOneFileRow: when a config cannot be parsed,
// ownership is unknowable, so status emits one file-level row instead of
// claiming every registered tool is present in that CLI.
func TestEvents_StatusConfigWideErrorIsOneFileRow(t *testing.T) {
	f, o := eventsRig(t, "claude", "copilot")
	if r := runEnv(t, o, installArgs("--cli", "copilot")...); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	writeFile(t, claudeSettings(f.home), "{\"a\": True}\n")
	r := runEnv(t, o, "events", "status", "--json")
	if r.exit != 1 {
		t.Fatalf("exit = %d, want 1", r.exit)
	}
	var claudeRows []map[string]any
	for _, row := range eventsRows(t, r) {
		if row["cli"] == "claude" {
			claudeRows = append(claudeRows, row)
		}
	}
	if len(claudeRows) != 1 {
		t.Fatalf("want one file-level row for claude, got %v", claudeRows)
	}
	row := claudeRows[0]
	if row["tool"] == "hexokit" {
		t.Errorf("a registered tool must not be reported present in an unreadable config: %v", row)
	}
	if row["present"] != true || !strings.Contains(row["detail"].(string), "not valid JSON") {
		t.Errorf("the row must carry the parse problem: %v", row)
	}
}

// TestEventsAgy_FieldPresenceIsCompared: a handler missing its type, and a
// handler carrying a matcher of another type than install writes, are both
// stale. An absent field never compares equal to a written one.
func TestEventsAgy_FieldPresenceIsCompared(t *testing.T) {
	f, o := eventsRig(t, "agy")
	if r := runEnv(t, o, installArgs("--cli", "agy")...); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	path := agyHooks(f.home)
	body := readFile(t, path)

	// A missing handler type differs from the "command" install writes.
	noType := strings.Replace(body, "\"type\": \"command\",", "", 1)
	if noType == body {
		t.Fatalf("the fixture has no handler type to remove:\n%s", body)
	}
	os.WriteFile(path, []byte(noType), 0o644)
	if r := runEnv(t, o, "events", "status"); r.exit != 1 {
		t.Errorf("a missing handler type must be stale, exit = %d", r.exit)
	}
	// Doctor warns about it (never fails the events check itself).
	d := runEnv(t, o, "doctor", "--json")
	if status, _, ok := eventsDoctorCheck(t, d, "events:agy"); !ok || status != "warn" {
		t.Errorf("events:agy = %q (present %v), want warn", status, ok)
	}

	// A matcher of another JSON type differs from no matcher.
	if r := runEnv(t, o, installArgs("--cli", "agy")...); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	body = readFile(t, path)
	withMatcher := strings.Replace(body, "\"type\": \"command\",", "\"type\": \"command\",\n      \"matcher\": 5,", 1)
	os.WriteFile(path, []byte(withMatcher), 0o644)
	if r := runEnv(t, o, "events", "status"); r.exit != 1 {
		t.Errorf("a numeric matcher must be stale, exit = %d", r.exit)
	}
}

// TestEvents_RmReportsOneRowPerCLI: an unrestricted rm visits every CLI with
// events once. A CLI whose binary left PATH is still visited (removal is not
// PATH-gated) and must not also appear as an install-only skip.
func TestEvents_RmReportsOneRowPerCLI(t *testing.T) {
	f, o := eventsRig(t, "claude")
	if r := runEnv(t, o, installArgs("--cli", "claude")...); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	// Claude is gone from PATH; rm must still reach its config.
	o.env = []string{
		"PATH=" + t.TempDir(),
		"CLAUDE_CONFIG_DIR=", "CODEX_HOME=", "COPILOT_HOME=", "KIMI_CODE_HOME=", "XDG_CONFIG_HOME=",
		"XDG_STATE_HOME=" + t.TempDir(),
		"GIG_FAKE_REC=" + f.rec,
	}
	r := runEnv(t, o, "events", "rm", "--by", "hexokit", "--json")
	if r.exit != 0 {
		t.Fatalf("rm exit = %d: %s", r.exit, r.stderr)
	}
	rows := eventsJSON(t, r)["clis"].([]any)
	var claudeRows []map[string]any
	for _, raw := range rows {
		row := raw.(map[string]any)
		if row["cli"] == "claude" {
			claudeRows = append(claudeRows, row)
		}
	}
	if len(claudeRows) != 1 {
		t.Fatalf("want exactly one claude row, got %v", claudeRows)
	}
	if claudeRows[0]["action"] != "removed" {
		t.Errorf("claude action = %v, want removed", claudeRows[0]["action"])
	}
}
