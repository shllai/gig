package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// TestEvents_UnknownTargetDoesNotAbortTheOthers: an explicit unknown --cli is a
// failed row for that CLI only; the valid targets are still written.
func TestEvents_UnknownTargetDoesNotAbortTheOthers(t *testing.T) {
	f, o := eventsRig(t, "claude")
	r := runEnv(t, o, "events", "install", "--by", "hexokit", "--cli", "claud", "--cli", "claude", "--", "/bin/sh", "-c", "true", "{moment}")
	if r.exit != 1 {
		t.Fatalf("exit = %d, want 1", r.exit)
	}
	if !strings.Contains(r.stderr, "claud") {
		t.Errorf("the unknown target must be reported on stderr: %q", r.stderr)
	}
	entries := nestedEntries(t, claudeSettings(f.home))
	if len(gigCommands(entries, "hexokit")) == 0 {
		t.Error("the valid claude target must still be written")
	}
}

// TestEvents_SharedConfigPath: a definition that inherits another's events path
// shares its config file, and neither side can be told apart by its mark. The
// rule is the same everywhere: install and rm refuse every such target with a
// message naming the other CLI, and status and ls report the conflict.
func TestEvents_SharedConfigPath(t *testing.T) {
	f, o := eventsRig(t, "claude")
	writeCLI(t, f.home, "myclaude", "extends: claude\nstart: [claude]\n")
	f.agent("myclaude")
	r := runEnv(t, o, installArgs("--cli", "myclaude", "--cli", "claude", "--json")...)
	if r.exit != 1 {
		t.Fatalf("exit = %d, want 1", r.exit)
	}
	m := eventsJSON(t, r)
	conflicted := 0
	for _, raw := range m["clis"].([]any) {
		row := raw.(map[string]any)
		if row["action"] == "failed" && strings.Contains(row["error"].(string), "shares the events config") {
			if row["cli"] == "myclaude" || row["cli"] == "claude" {
				conflicted++
			}
		}
	}
	if conflicted != 2 {
		t.Errorf("both sides of a shared config must be refused, got %d rows: %v", conflicted, m["clis"])
	}
	// Neither config was touched and no record was written for the refused
	// explicit request.
	if _, err := os.Stat(claudeSettings(f.home)); !os.IsNotExist(err) {
		t.Error("a refused install must write nothing")
	}
	if _, err := os.Stat(filepath.Join(f.home, ".config", "gig", "events.d", "hexokit.yaml")); !os.IsNotExist(err) {
		t.Error("a wholly refused explicit request must not touch the registration")
	}
	// status and ls report the conflict instead of inspecting the shared file.
	rows := eventsRows(t, runEnv(t, o, "events", "status", "--json"))
	for _, cli := range []string{"claude", "myclaude"} {
		var found bool
		for _, row := range rows {
			if row["cli"] == cli && strings.Contains(row["detail"].(string), "shares the events config") {
				found = true
			}
		}
		if !found {
			t.Errorf("status must report the conflict for %s: %v", cli, rows)
		}
	}
	lsRows := eventsRows(t, runEnv(t, o, "events", "ls", "claude", "--json"))
	if len(lsRows) != 1 || !strings.Contains(lsRows[0]["detail"].(string), "myclaude") {
		t.Errorf("ls must report the conflict: %v", lsRows)
	}
	// rm refuses the shared target the same way.
	if r := runEnv(t, o, "events", "rm", "--by", "hexokit", "--cli", "claude"); r.exit != 1 {
		t.Errorf("rm on a shared config must be refused, exit = %d", r.exit)
	}
}

// TestEventsClaude_InstallKeepsAPreexistingEmptyEventArray: an event array the
// tool never touches survives install (and rm) untouched.
func TestEventsClaude_InstallKeepsAPreexistingEmptyEventArray(t *testing.T) {
	f, o := eventsRig(t, "claude")
	original := "{\n  \"hooks\": {\n    \"Stop\": [],\n    \"Unused\": []\n  }\n}\n"
	path := writeFile(t, claudeSettings(f.home), original)
	if r := runEnv(t, o, installArgs("--cli", "claude")...); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	after, _ := os.ReadFile(path)
	if !strings.Contains(string(after), "\"Unused\": []") {
		t.Errorf("an untouched empty event array was dropped:\n%s", after)
	}
	if !strings.Contains(string(after), "\"Stop\": [") {
		t.Errorf("the Stop array must survive and hold gig's group:\n%s", after)
	}
	// rm empties Stop (the intake deletes an event with no groups left) but the
	// untouched array stays.
	if r := runEnv(t, o, "events", "rm", "--by", "hexokit", "--cli", "claude"); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	final, _ := os.ReadFile(path)
	if !strings.Contains(string(final), "\"Unused\": []") {
		t.Errorf("rm dropped the person's untouched empty array:\n%s", final)
	}
}

// TestEventsClaude_ReinstallAfterAnotherToolIsUnchanged: when the tool's own
// entries already match, a re-run must not rewrite the file or move its
// handlers behind the other tool's.
func TestEventsClaude_ReinstallAfterAnotherToolIsUnchanged(t *testing.T) {
	f, o := eventsRig(t, "claude")
	if r := runEnv(t, o, installArgs("--cli", "claude")...); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	if r := runEnv(t, o, "events", "install", "--by", "fab", "--cli", "claude", "--", "/bin/sh", "-c", "true", "{moment}"); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	path := claudeSettings(f.home)
	before, _ := os.ReadFile(path)
	r := runEnv(t, o, installArgs("--cli", "claude", "--json")...)
	m := eventsJSON(t, r)
	if got := m["clis"].([]any)[0].(map[string]any)["action"]; got != "unchanged" {
		t.Fatalf("reinstall action = %v, want unchanged", got)
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Errorf("an unchanged reinstall rewrote the file or moved its handlers")
	}
}

// TestEventsClaude_RefusesBareJSONLiterals: a settings file holding an invalid
// JSON literal is refused, not rewritten.
func TestEventsClaude_RefusesBareJSONLiterals(t *testing.T) {
	for _, body := range []string{"{\"a\": True}\n", "{\"a\": nul}\n", "{\"a\": \"x\\q\"}\n"} {
		f, o := eventsRig(t, "claude")
		path := writeFile(t, claudeSettings(f.home), body)
		r := runEnv(t, o, installArgs("--cli", "claude")...)
		if r.exit != 1 {
			t.Fatalf("install into %q: exit %d, want 1", body, r.exit)
		}
		after, _ := os.ReadFile(path)
		if string(after) != body {
			t.Errorf("a malformed file must be left untouched, got %q", after)
		}
		if !strings.Contains(r.stderr, path) {
			t.Errorf("the refusal must name the file: %q", r.stderr)
		}
	}
}

// TestEvents_StatusReportsAMalformedConfigAsStale: the problem reaches the row
// and the exit code, instead of reading as missing entries.
func TestEvents_StatusReportsAMalformedConfigAsStale(t *testing.T) {
	f, o := eventsRig(t, "claude")
	if r := runEnv(t, o, installArgs("--cli", "claude")...); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	writeFile(t, claudeSettings(f.home), "{\"a\": True}\n") // corrupt it afterwards
	r := runEnv(t, o, "events", "status", "--json")
	if r.exit != 1 {
		t.Fatalf("exit = %d, want 1", r.exit)
	}
	rows := eventsRows(t, r)
	found := false
	for _, row := range rows {
		if row["cli"] == "claude" && row["present"] == true && strings.Contains(row["detail"].(string), "not valid JSON") {
			found = true
		}
	}
	if !found {
		t.Errorf("no stale row names the problem: %v", rows)
	}
	// doctor shows the same problem as a warning and still exits 0.
	d := runEnv(t, o, "doctor", "--json")
	if d.exit != 0 {
		t.Errorf("doctor exit = %d, want 0", d.exit)
	}
	status, _, ok := eventsDoctorCheck(t, d, "hooks:claude")
	if !ok || status != "warn" {
		t.Errorf("hooks:claude = %q (present %v), want warn", status, ok)
	}
}

// TestEvents_NoTargetWritesNoRecord: a run with no usable target wrote nothing,
// so it must not record the registration (R14a). Status stays clean and exits 0.
func TestEvents_NoTargetWritesNoRecord(t *testing.T) {
	f, o := eventsRig(t) // nothing installed
	r := runEnv(t, o, installArgs()...)
	if r.exit != 0 {
		t.Fatalf("exit = %d, stderr %q", r.exit, r.stderr)
	}
	record := filepath.Join(f.home, ".config", "gig", "events.d", "hexokit.yaml")
	if _, err := os.Stat(record); !os.IsNotExist(err) {
		t.Errorf("a run that wrote or confirmed nothing must not write the record: %v", err)
	}
	s := runEnv(t, o, "events", "status")
	if s.exit != 0 {
		t.Errorf("status exit = %d, want 0", s.exit)
	}
}

// TestEvents_RecordFailureFailsTheRun: an events.d that cannot be written is an
// error, not a silent success.
func TestEvents_RecordFailureFailsTheRun(t *testing.T) {
	f, o := eventsRig(t, "claude")
	// A plain file where the events.d directory belongs: the record cannot be
	// written, and neither can the directory be created.
	writeFile(t, filepath.Join(f.home, ".config", "gig", "events.d"), "not a directory")
	r := runEnv(t, o, installArgs("--cli", "claude")...)
	if r.exit != 1 {
		t.Fatalf("exit = %d, want 1", r.exit)
	}
	if !strings.Contains(r.stderr, "record") {
		t.Errorf("the record failure must be reported: %q", r.stderr)
	}
}

// TestEvents_RecordFifoDoesNotHang: a FIFO at a record's name is skipped with a
// warning instead of blocking status.
func TestEvents_RecordFifoDoesNotHang(t *testing.T) {
	f, o := eventsRig(t, "claude")
	dir := filepath.Join(f.home, ".config", "gig", "events.d")
	mkdir(t, dir)
	if err := syscall.Mkfifo(filepath.Join(dir, "hexokit.yaml"), 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	r := runEnv(t, o, "events", "status")
	if r.exit != 0 {
		t.Fatalf("status exit = %d, want 0 (fail-open): %s", r.exit, r.stderr)
	}
	if !strings.Contains(r.stderr, "hexokit.yaml") {
		t.Errorf("the skipped record must be named: %q", r.stderr)
	}
}

// TestEvents_StatusEmptyResultIsAnArray: a clean home reports empty clis and
// subscribers arrays, not null.
func TestEvents_StatusEmptyResultIsAnArray(t *testing.T) {
	_, o := eventsRig(t)
	r := runEnv(t, o, "events", "status", "--json")
	if r.exit != 0 {
		t.Fatalf("exit %d: %s", r.exit, r.stderr)
	}
	if !strings.Contains(r.stdout, `"clis": []`) || !strings.Contains(r.stdout, `"subscribers": []`) {
		t.Errorf("result must carry empty clis and subscribers arrays: %s", r.stdout)
	}
}

// TestEventsAgy_HandEditedTimeoutIsStale: status compares the handler facts,
// not just the commands.
func TestEventsAgy_HandEditedTimeoutIsStale(t *testing.T) {
	f, o := eventsRig(t, "agy")
	if r := runEnv(t, o, installArgs("--cli", "agy")...); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	path := agyHooks(f.home)
	body, _ := os.ReadFile(path)
	edited := strings.Replace(string(body), `"timeout": 30`, `"timeout": 31`, 1)
	if edited == string(body) {
		t.Fatalf("the fixture has no timeout to edit:\n%s", body)
	}
	os.WriteFile(path, []byte(edited), 0o644)
	r := runEnv(t, o, "events", "status", "--json")
	if r.exit != 1 {
		t.Fatalf("a changed timeout must be stale, exit = %d", r.exit)
	}
	for _, row := range eventsRows(t, r) {
		if row["cli"] == "agy" && row["tool"] == "hexokit" && row["current"] != false {
			t.Errorf("agy row = %v, want current false", row)
		}
	}
}

// TestEventsClaude_HandEditedHandlerTypeIsStale: a handler whose type was
// hand-edited away from a command handler is stale.
func TestEventsClaude_HandEditedHandlerTypeIsStale(t *testing.T) {
	f, o := eventsRig(t, "claude")
	if r := runEnv(t, o, installArgs("--cli", "claude")...); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	path := claudeSettings(f.home)
	data, _ := os.ReadFile(path)
	edited := strings.Replace(string(data), `"type": "command"`, `"type": "other"`, 1)
	os.WriteFile(path, []byte(edited), 0o644)
	r := runEnv(t, o, "events", "status")
	if r.exit != 1 {
		t.Fatalf("a changed handler type must be stale, exit = %d", r.exit)
	}
}

// TestEventsKimi_ForeignMarkerInsideABlockIsALabel: comments never decide
// ownership, so a block that encloses another tool's markers is processed by
// content rather than refused.
func TestEventsKimi_ForeignMarkerInsideABlockIsALabel(t *testing.T) {
	f, o := eventsRig(t, "kimi")
	body := "# >>> gig events: hexokit >>>\n[[hooks]]\n# >>> gig events: fab >>>\n# <<< gig events: fab <<<\n# <<< gig events: hexokit <<<\nkeep = 1\n"
	path := writeFile(t, kimiConfig(f.home), body)
	if r := runEnv(t, o, installArgs("--cli", "kimi")...); r.exit != 0 {
		t.Fatalf("install exit = %d, want 0: %s", r.exit, r.stderr)
	}
	after, _ := os.ReadFile(path)
	if !strings.Contains(string(after), "keep = 1") {
		t.Errorf("install lost the person's content:\n%s", after)
	}
	if r := runEnv(t, o, "events", "rm", "--by", "hexokit", "--cli", "kimi"); r.exit != 0 {
		t.Errorf("rm exit = %d, want 0: %s", r.exit, r.stderr)
	}
}

// TestEventsCopilot_RmNeverUnlinksASymlinkedHooksDirectory: the person's
// directory stays reachable through its symlink.
func TestEventsCopilot_RmNeverUnlinksASymlinkedHooksDirectory(t *testing.T) {
	f, o := eventsRig(t, "copilot")
	realDir := t.TempDir()
	writeFile(t, filepath.Join(realDir, "mine.json"), "{\"version\":1,\"hooks\":{}}")
	hooksDir := filepath.Join(f.home, ".copilot", "hooks")
	mkdir(t, filepath.Dir(hooksDir))
	if err := os.Symlink(realDir, hooksDir); err != nil {
		t.Fatal(err)
	}
	if r := runEnv(t, o, installArgs("--cli", "copilot")...); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	if r := runEnv(t, o, "events", "rm", "--by", "hexokit", "--cli", "copilot"); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	info, err := os.Lstat(hooksDir)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the symlinked hooks directory was unlinked: %v", err)
	}
	if _, err := os.Stat(filepath.Join(realDir, "mine.json")); err != nil {
		t.Fatalf("the person's file became unreachable: %v", err)
	}
}

// TestEvents_DryRunCreatesNothing: a dry-run must not even create the config's
// parent directory.
func TestEvents_DryRunCreatesNothing(t *testing.T) {
	f, o := eventsRig(t, "copilot")
	r := runEnv(t, o, installArgs("--cli", "copilot", "--dry-run")...)
	if r.exit != 0 {
		t.Fatalf("exit %d: %s", r.exit, r.stderr)
	}
	if _, err := os.Stat(filepath.Join(f.home, ".copilot", "hooks")); !os.IsNotExist(err) {
		t.Errorf("dry-run created the hooks directory: %v", err)
	}
}

// TestEvents_ConcurrentInstallsKeepBothTools: gig's own read–modify–write cycles
// on one config are serialized, so two installs running at once cannot drop
// each other's entries.
func TestEvents_ConcurrentInstallsKeepBothTools(t *testing.T) {
	f, o := eventsRig(t, "claude")
	writeFile(t, claudeSettings(f.home), "{\"hooks\": {}}\n")
	p1 := startEnv(t, o, "events", "install", "--by", "hexokit", "--cli", "claude", "--", "/bin/sh", "-c", "true", "{moment}")
	p2 := startEnv(t, o, "events", "install", "--by", "fab", "--cli", "claude", "--", "/bin/sh", "-c", "true", "{moment}")
	r1, r2 := p1.wait(), p2.wait()
	if r1.exit != 0 || r2.exit != 0 {
		t.Fatalf("installs failed: %d/%d %q %q", r1.exit, r2.exit, r1.stderr, r2.stderr)
	}
	entries := nestedEntries(t, claudeSettings(f.home))
	if len(gigCommands(entries, "hexokit")) == 0 || len(gigCommands(entries, "fab")) == 0 {
		t.Fatal("one concurrent install lost the other's entries")
	}
}

// TestEventsKimi_NestedBlocksAreLabels: markers are labels, so a nested block is
// no longer ambiguous — every operation processes the file by content and the
// person's text survives.
func TestEventsKimi_NestedBlocksAreLabels(t *testing.T) {
	f, o := eventsRig(t, "kimi")
	nested := "# >>> gig events: beta >>>\nperson = \"keep me\"\n# >>> gig events: hexokit >>>\n[[hooks]]\n# <<< gig events: hexokit <<<\n# <<< gig events: beta <<<\n"
	path := writeFile(t, kimiConfig(f.home), nested)
	for _, args := range [][]string{
		{"events", "rm", "--by", "hexokit", "--cli", "kimi"},
		{"events", "rm", "--by", "beta", "--cli", "kimi"},
		{"events", "install", "--by", "beta", "--cli", "kimi", "--", "/bin/sh", "-c", "true", "{moment}"},
	} {
		if r := runEnv(t, o, args...); r.exit != 0 {
			t.Errorf("%v exit = %d, want 0: %s", args, r.exit, r.stderr)
		}
	}
	after, _ := os.ReadFile(path)
	if !strings.Contains(string(after), `person = "keep me"`) {
		t.Errorf("the person's text was lost:\n%s", after)
	}
}

// TestEvents_DryRunLeavesNoLockAndRmPrunes: the advisory lock lives under
// gig's state home, so a dry-run creates nothing in the CLI's directory and a
// removal can prune the directory it emptied.
func TestEvents_DryRunLeavesNoLockAndRmPrunes(t *testing.T) {
	f, o := eventsRig(t, "copilot")
	r := runEnv(t, o, installArgs("--cli", "copilot", "--dry-run")...)
	if r.exit != 0 {
		t.Fatalf("dry-run exit %d: %s", r.exit, r.stderr)
	}
	hooksDir := filepath.Join(f.home, ".copilot", "hooks")
	if _, err := os.Stat(hooksDir); !os.IsNotExist(err) {
		t.Fatalf("dry-run created something in the CLI's directory: %v", err)
	}
	if r := runEnv(t, o, installArgs("--cli", "copilot")...); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	if r := runEnv(t, o, "events", "rm", "--by", "hexokit", "--cli", "copilot"); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	// The emptied hooks directory is pruned: no lock file was left behind.
	if _, err := os.Stat(hooksDir); !os.IsNotExist(err) {
		t.Errorf("the emptied hooks directory was not pruned: %v", err)
	}
}

// TestEvents_DryRunRefusesAnOversizedEdit: the size cap applies to the preview
// too, so a dry-run never promises a write the real install would refuse.
func TestEvents_DryRunRefusesAnOversizedEdit(t *testing.T) {
	f, o := eventsRig(t, "claude")
	pad := strings.Repeat("a", 4*1024*1024-200)
	writeFile(t, claudeSettings(f.home), "{\"pad\": \""+pad+"\"}\n")
	r := runEnv(t, o, installArgs("--cli", "claude", "--dry-run")...)
	if r.exit != 1 {
		t.Fatalf("dry-run exit = %d, want 1 (the edit would exceed the read cap)", r.exit)
	}
	if !strings.Contains(r.stderr, "larger than") {
		t.Errorf("the refusal must explain the cap: %q", r.stderr)
	}
}

// TestEvents_WhollyRefusedExplicitRequestKeepsTheRecord: a mistyped --cli must
// not replace a working tool's registration.
func TestEvents_WhollyRefusedExplicitRequestKeepsTheRecord(t *testing.T) {
	f, o := eventsRig(t, "claude")
	if r := runEnv(t, o, installArgs("--cli", "claude")...); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	record := filepath.Join(f.home, ".config", "gig", "events.d", "hexokit.yaml")
	before := readFile(t, record)
	r := runEnv(t, o, "events", "install", "--by", "hexokit", "--cli", "claud", "--", "/bin/sh", "-c", "true", "other", "{moment}")
	if r.exit != 1 {
		t.Fatalf("exit = %d, want 1", r.exit)
	}
	if after := readFile(t, record); after != before {
		t.Errorf("the registration was replaced by a wholly refused request:\n%s\nwant\n%s", after, before)
	}
	if s := runEnv(t, o, "events", "status"); s.exit != 0 {
		t.Errorf("the working hooks must stay current, exit %d", s.exit)
	}
}

// TestEventsCopilot_ReinstallBehindASymlink: a symlink at gig's own file name
// whose target is missing reads as missing — install writes the resolved
// target, and after rm removes the target a reinstall writes it again instead
// of failing.
func TestEventsCopilot_ReinstallBehindASymlink(t *testing.T) {
	f, o := eventsRig(t, "copilot")
	target := filepath.Join(t.TempDir(), "dotfile.json") // does not exist yet
	link := copilotHookFile(f.home, "hexokit")
	mkdir(t, filepath.Dir(link))
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if r := runEnv(t, o, installArgs("--cli", "copilot")...); r.exit != 0 {
		t.Fatalf("install behind a symlink to a missing target: %s", r.stderr)
	}
	if body := readFile(t, target); !strings.Contains(body, "gig-events:hexokit") {
		t.Errorf("the resolved target was not written:\n%s", body)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the symlink was replaced: %v", err)
	}
	if r := runEnv(t, o, "events", "rm", "--by", "hexokit", "--cli", "copilot"); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("the owned target was not removed: %v", err)
	}
	// The symlink now dangles: a reinstall treats the missing target as empty.
	if r := runEnv(t, o, installArgs("--cli", "copilot")...); r.exit != 0 {
		t.Fatalf("reinstall behind a dangling symlink: %s", r.stderr)
	}
	if body := readFile(t, target); !strings.Contains(body, "gig-events:hexokit") {
		t.Errorf("the resolved target was not rewritten:\n%s", body)
	}
}

// TestEvents_StatusProblemsAreAttributedToTheAffectedToolOnly: a broken
// sibling file never makes a healthy tool stale, and a config-wide problem is
// reported even with no record.
func TestEvents_StatusProblemsAreAttributedToTheAffectedToolOnly(t *testing.T) {
	f, o := eventsRig(t, "copilot")
	for _, tool := range []string{"hexokit", "fab"} {
		if r := runEnv(t, o, "events", "install", "--by", tool, "--cli", "copilot", "--", "/bin/sh", "-c", "true", "{moment}"); r.exit != 0 {
			t.Fatalf("install %s: %s", tool, r.stderr)
		}
	}
	// Corrupt only fab's file.
	writeFile(t, copilotHookFile(f.home, "fab"), "{broken\n")
	r := runEnv(t, o, "events", "status", "--json")
	if r.exit != 1 {
		t.Fatalf("exit = %d, want 1 (fab is broken)", r.exit)
	}
	rows := eventsRows(t, r)
	for _, row := range rows {
		if row["tool"] == "hexokit" && row["current"] != true {
			t.Errorf("a healthy sibling must stay current: %v", row)
		}
		if row["tool"] == "fab" && row["present"] != true {
			t.Errorf("fab's broken file must be an error row, not missing: %v", row)
		}
	}
}

// TestEvents_StatusReportsAConfigProblemWithoutAnyRecord: a malformed config
// surfaces even when no tool was ever installed.
func TestEvents_StatusReportsAConfigProblemWithoutAnyRecord(t *testing.T) {
	f, o := eventsRig(t, "claude")
	writeFile(t, claudeSettings(f.home), "{\"a\": True}\n")
	r := runEnv(t, o, "events", "status", "--json")
	if r.exit != 1 {
		t.Fatalf("exit = %d, want 1", r.exit)
	}
	rows := eventsRows(t, r)
	if len(rows) != 1 || rows[0]["cli"] != "claude" || !strings.Contains(rows[0]["detail"].(string), "not valid JSON") {
		t.Errorf("want one error row for claude, got %v", rows)
	}
}

// TestEventsAgy_TimeoutJSONTypeIsCompared: the number 30 and the string "30"
// are different entries.
func TestEventsAgy_TimeoutJSONTypeIsCompared(t *testing.T) {
	f, o := eventsRig(t, "agy")
	if r := runEnv(t, o, installArgs("--cli", "agy")...); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	path := agyHooks(f.home)
	body := readFile(t, path)
	edited := strings.Replace(body, `"timeout": 30`, `"timeout": "30"`, 1)
	if edited == body {
		t.Fatalf("the fixture has no timeout to edit:\n%s", body)
	}
	os.WriteFile(path, []byte(edited), 0o644)
	if r := runEnv(t, o, "events", "status"); r.exit != 1 {
		t.Fatalf("a changed JSON type must be stale, exit = %d", r.exit)
	}
}

// TestEventsClaude_TypeEditedHandlerIsStillOwned: the mark decides ownership,
// so install replaces a type-edited handler and rm removes it.
func TestEventsClaude_TypeEditedHandlerIsStillOwned(t *testing.T) {
	f, o := eventsRig(t, "claude")
	if r := runEnv(t, o, installArgs("--cli", "claude")...); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	path := claudeSettings(f.home)
	edited := strings.Replace(readFile(t, path), `"type": "command"`, `"type": "other"`, 1)
	os.WriteFile(path, []byte(edited), 0o644)

	// A reinstall replaces the edited handler in place instead of duplicating.
	r := runEnv(t, o, installArgs("--cli", "claude", "--json")...)
	if r.exit != 0 {
		t.Fatalf("reinstall: %s", r.stderr)
	}
	entries := nestedEntries(t, path)
	if len(gigCommands(entries, "hexokit")) != 13 {
		t.Errorf("after a reinstall there are %d gig handlers, want 13 (no duplicate)", len(gigCommands(entries, "hexokit")))
	}
	if s := runEnv(t, o, "events", "status"); s.exit != 0 {
		t.Errorf("the reinstalled entries must be current, exit %d", s.exit)
	}
	// rm removes them all, edited type included.
	if rm := runEnv(t, o, "events", "rm", "--by", "hexokit", "--cli", "claude"); rm.exit != 0 {
		t.Fatal(rm.stderr)
	}
	entries = nestedEntries(t, path)
	if left := len(gigCommands(entries, "hexokit")); left != 0 {
		t.Errorf("rm left %d of the tool's handlers behind", left)
	}
}

// TestEvents_RmUnknownTargetIsRefused: rm reports an unknown --cli like
// install does.
func TestEvents_RmUnknownTargetIsRefused(t *testing.T) {
	_, o := eventsRig(t, "claude")
	if r := runEnv(t, o, installArgs("--cli", "claude")...); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	r := runEnv(t, o, "events", "rm", "--by", "hexokit", "--cli", "claud")
	if r.exit != 1 {
		t.Fatalf("exit = %d, want 1", r.exit)
	}
	if !strings.Contains(r.stderr, "claud") {
		t.Errorf("the unknown target must be named: %q", r.stderr)
	}
	// The valid hooks are untouched.
	if s := runEnv(t, o, "events", "status"); s.exit != 0 {
		t.Errorf("status exit %d, want 0", s.exit)
	}
}

// TestEvents_StatusDiagnosticsAreIsolated: no host CLI leaks into the rig (the
// PATH holds only the fakes), so the report is reproducible.
func TestEvents_StatusDiagnosticsAreIsolated(t *testing.T) {
	f, o := eventsRig(t, "claude")
	r := runEnv(t, o, "events", "ls", "--json")
	if r.exit != 0 {
		t.Fatal(r.stderr)
	}
	for _, row := range eventsRows(t, r) {
		if row["cli"] != "claude" {
			t.Errorf("only the fake claude may be listed as installed, got %v", row["cli"])
		}
	}
	_ = f
}
