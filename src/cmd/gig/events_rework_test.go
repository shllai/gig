package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestEvents_RmInAnEmptyHomeWritesNoConfig: rm (and its dry-run) in a home with
// no agent configs must report every CLI absent and leave every config path
// missing — a missing file is empty input, not a file to create.
func TestEvents_RmInAnEmptyHomeWritesNoConfig(t *testing.T) {
	f, o := eventsRig(t) // nothing installed; rm is not PATH-gated
	for _, dryRun := range []bool{true, false} {
		args := []string{"events", "rm", "--by", "hexokit", "--json"}
		if dryRun {
			args = append(args, "--dry-run")
		}
		r := runEnv(t, o, args...)
		if r.exit != 0 {
			t.Fatalf("dry-run=%v: exit %d: %s", dryRun, r.exit, r.stderr)
		}
		rows := eventsJSON(t, r)["clis"].([]any)
		if len(rows) == 0 {
			t.Fatalf("dry-run=%v: rm must visit every CLI with events", dryRun)
		}
		for _, raw := range rows {
			row := raw.(map[string]any)
			if row["action"] != "absent" {
				t.Errorf("dry-run=%v: %s action = %v, want absent", dryRun, row["cli"], row["action"])
			}
		}
	}
	for _, rel := range []string{".claude", ".codex", ".gemini", ".copilot", ".kimi-code", ".pi", filepath.Join(".config", "opencode")} {
		if _, err := os.Stat(filepath.Join(f.home, rel)); !os.IsNotExist(err) {
			t.Errorf("rm in an empty home created %s: %v", rel, err)
		}
	}
}

// TestEvents_DanglingLeafSymlinkSharesOneIdentity: two definitions reaching one
// config file through a symlink whose target does not exist yet and through
// that target directly are the same path, so the shared conflict is reported.
func TestEvents_DanglingLeafSymlinkSharesOneIdentity(t *testing.T) {
	f, o := eventsRig(t)
	target := filepath.Join(f.home, "shared", "hooks.json") // does not exist yet
	link := filepath.Join(f.home, "link.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{"via-link": link, "via-target": target} {
		writeCLI(t, f.home, name, fmt.Sprintf("extends: claude\nstart: [claude]\nevents:\n  path: %q\n", path))
	}
	rows := eventsRows(t, runEnv(t, o, "events", "status", "--json"))
	for _, name := range []string{"via-link", "via-target"} {
		found := false
		for _, row := range rows {
			if row["cli"] == name && strings.Contains(row["detail"].(string), "shares the events config") {
				found = true
			}
		}
		if !found {
			t.Errorf("a dangling leaf symlink and its target must share one identity, %s has no conflict row: %v", name, rows)
		}
	}
}

// TestEventsClaude_ExtraHandlerFieldIsStale: status compares the whole handler
// object, so a field install does not write makes the entry stale, and a
// reinstall rewrites it instead of reporting unchanged.
func TestEventsClaude_ExtraHandlerFieldIsStale(t *testing.T) {
	f, o := eventsRig(t, "claude")
	if r := runEnv(t, o, installArgs("--cli", "claude")...); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	path := claudeSettings(f.home)
	body := readFile(t, path)
	edited := strings.Replace(body, `"type": "command",`, `"type": "command",`+"\n      \"timeout\": 60,", 1)
	if edited == body {
		t.Fatalf("the fixture has no handler to extend:\n%s", body)
	}
	os.WriteFile(path, []byte(edited), 0o644)

	if r := runEnv(t, o, "events", "status"); r.exit != 1 {
		t.Errorf("an extra handler field must be stale, exit = %d", r.exit)
	}
	if d := runEnv(t, o, "doctor", "--json"); true {
		if status, _, ok := eventsDoctorCheck(t, d, "hooks:claude"); !ok || status != "warn" {
			t.Errorf("hooks:claude = %q (present %v), want warn", status, ok)
		}
	}
	r := runEnv(t, o, installArgs("--cli", "claude", "--json")...)
	if r.exit != 0 {
		t.Fatalf("reinstall: %s", r.stderr)
	}
	if got := eventsJSON(t, r)["clis"].([]any)[0].(map[string]any)["action"]; got == "unchanged" {
		t.Errorf("a reinstall over an altered handler must rewrite it, action = %v", got)
	}
	if after := readFile(t, path); strings.Contains(after, `"timeout": 60`) {
		t.Errorf("the reinstall left the extra field in place:\n%s", after)
	}
}

// TestEventsAgy_ExtraHandlerFieldIsStale: the same whole-object comparison
// applies to agy's flat handlers.
func TestEventsAgy_ExtraHandlerFieldIsStale(t *testing.T) {
	f, o := eventsRig(t, "agy")
	if r := runEnv(t, o, installArgs("--cli", "agy")...); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	path := agyHooks(f.home)
	body := readFile(t, path)
	edited := strings.Replace(body, `"timeout": 30`, `"timeout": 30,`+"\n      \"extra\": true", 1)
	if edited == body {
		t.Fatalf("the fixture has no handler to extend:\n%s", body)
	}
	os.WriteFile(path, []byte(edited), 0o644)

	if r := runEnv(t, o, "events", "status"); r.exit != 1 {
		t.Errorf("an extra handler field must be stale, exit = %d", r.exit)
	}
	r := runEnv(t, o, installArgs("--cli", "agy", "--json")...)
	if r.exit != 0 {
		t.Fatalf("reinstall: %s", r.stderr)
	}
	if got := eventsJSON(t, r)["clis"].([]any)[0].(map[string]any)["action"]; got == "unchanged" {
		t.Errorf("a reinstall over an altered handler must rewrite it, action = %v", got)
	}
	if after := readFile(t, path); strings.Contains(after, `"extra": true`) {
		t.Errorf("the reinstall left the extra field in place:\n%s", after)
	}
}

// TestEvents_StatusReportsMalformedGigNamedEntriesWithoutRecord: a gig-named
// whole file that is truncated (no managed mark) or not a regular file is a
// row even when no tool was recorded, and it is never overwritten or removed.
func TestEvents_StatusReportsMalformedGigNamedEntriesWithoutRecord(t *testing.T) {
	t.Run("opencode truncated plugin", func(t *testing.T) {
		f, o := eventsRig(t, "opencode")
		path := writeFile(t, opencodePluginFile(f.home, "orphan"), "// truncated\n")
		r := runEnv(t, o, "events", "status", "--json")
		if r.exit != 1 {
			t.Fatalf("exit = %d, want 1: %s", r.exit, r.stderr)
		}
		if !hasProblemRow(t, r, "opencode", "orphan") {
			t.Errorf("a gig-named plugin without the managed header must be a row: %v", eventsRows(t, r))
		}
		if r := runEnv(t, o, "events", "install", "--by", "orphan", "--cli", "opencode", "--", "/bin/sh", "-c", "true", "{moment}"); r.exit != 1 {
			t.Errorf("install over an unowned gig-named file exit = %d, want 1", r.exit)
		}
		if body := readFile(t, path); body != "// truncated\n" {
			t.Errorf("an unowned file must be left untouched, got %q", body)
		}
	})

	t.Run("hook-file directory", func(t *testing.T) {
		f, o := eventsRig(t, "copilot")
		dir := copilotHookFile(f.home, "orphan")
		mkdir(t, dir)
		r := runEnv(t, o, "events", "status", "--json")
		if r.exit != 1 {
			t.Fatalf("exit = %d, want 1: %s", r.exit, r.stderr)
		}
		if !hasProblemRow(t, r, "copilot", "orphan") {
			t.Errorf("a directory at a gig-named hook file must be a row: %v", eventsRows(t, r))
		}
		if r := runEnv(t, o, "events", "install", "--by", "orphan", "--cli", "copilot", "--", "/bin/sh", "-c", "true", "{moment}"); r.exit != 1 {
			t.Errorf("install over a directory at gig's name exit = %d, want 1", r.exit)
		}
		if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
			t.Errorf("the directory at gig's name must be left untouched: %v", err)
		}
	})
}

// hasProblemRow reports whether cli has an error row for tool.
func hasProblemRow(t *testing.T, r result, cli, tool string) bool {
	t.Helper()
	for _, row := range eventsRows(t, r) {
		if row["cli"] == cli && row["tool"] == tool && row["present"] == true && row["detail"].(string) != "" {
			return true
		}
	}
	return false
}

// TestEventsKimi_MalformedMarkersAreText: a marker-shaped line whose tool name
// is missing or invalid is an ordinary comment now — ownership comes from the
// tables' content — so it never refuses the file.
func TestEventsKimi_MalformedMarkersAreText(t *testing.T) {
	for _, body := range []string{
		"# >>> gig events:\n",
		"# >>> gig events: >>>\n",
		"# >>> gig events:hexokit >>>\n",
		"# <<< gig events:\n",
		"# <<< gig events: <<<\n",
		"# >>> gig events: betatool >>>\n# >>> gig events: alphatool >>>\n# <<< gig events: alphatool <<<\n# <<< gig events: betatool <<<\n",
		"# >>> gig events: untermtool >>>\n",
		"# >>> gig events: duptool >>>\n# <<< gig events: duptool <<<\n# >>> gig events: duptool >>>\n# <<< gig events: duptool <<<\n",
	} {
		f, o := eventsRig(t, "kimi")
		path := writeFile(t, kimiConfig(f.home), body)
		if r := runEnv(t, o, installArgs("--cli", "kimi")...); r.exit != 0 {
			t.Errorf("%q: install exit = %d, want 0: %s", body, r.exit, r.stderr)
		}
		if after := readFile(t, path); after == body {
			t.Errorf("%q: install must write its block, the file is untouched", body)
		}
		if r := runEnv(t, o, "events", "rm", "--by", "hexokit", "--cli", "kimi"); r.exit != 0 {
			t.Errorf("%q: rm exit = %d, want 0: %s", body, r.exit, r.stderr)
		}
	}
}
