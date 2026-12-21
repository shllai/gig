package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// eventSymlinkChain makes n symlinks under dir, the first pointing at target,
// and returns the last one.
func eventSymlinkChain(t *testing.T, dir, prefix string, n int, target string) string {
	t.Helper()
	cur := target
	for i := 1; i <= n; i++ {
		next := filepath.Join(dir, fmt.Sprintf("%s-%d", prefix, i))
		if err := os.Symlink(cur, next); err != nil {
			t.Fatal(err)
		}
		cur = next
	}
	return cur
}

// TestEvents_InstallRefusesDotDotPath: an events path with a `..` component is
// refused with exit 1, the message names the expanded path, and a file at the
// lexically collapsed location is untouched.
func TestEvents_InstallRefusesDotDotPath(t *testing.T) {
	f, o := eventsRig(t, "claude")
	collapsed := filepath.Join(f.home, "claude-settings.json")
	const personal = `{"hooks": {}}` + "\n"
	writeFile(t, collapsed, personal)
	// A directory the old lexical prune could have removed; it must survive.
	unrelated := filepath.Join(f.home, "hooks")
	mkdir(t, unrelated)
	writeCLI(t, f.home, "myclaude", "extends: claude\nstart: [claude]\nevents:\n  path: \"~/claude/../claude-settings.json\"\n")

	r := runEnv(t, o, installArgs("--cli", "myclaude")...)
	if r.exit != 1 {
		t.Fatalf("install exit = %d, want 1: %s%s", r.exit, r.stdout, r.stderr)
	}
	wantPath := f.home + "/claude/../claude-settings.json"
	if !strings.Contains(r.stderr, wantPath) || !strings.Contains(r.stderr, "not allowed in an events path") {
		t.Errorf("the refusal must name %q and say `..` is not allowed: %q", wantPath, r.stderr)
	}
	if after := readFile(t, collapsed); after != personal {
		t.Errorf("a refused install touched the collapsed file:\n%s", after)
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Errorf("a refused install removed an unrelated directory: %v", err)
	}
}

// TestEvents_RmRefusesDotDotPath: rm refuses a `..` events path with exit 1 and
// touches nothing. An installed gig handler sits under the hooks directory the
// configured path would reach, so ordinary rm would remove it; the refusal must
// leave both it and its parent alone.
func TestEvents_RmRefusesDotDotPath(t *testing.T) {
	f, o := eventsRig(t, "copilot")
	// Seed a real installed handler: rm has something of its own to remove.
	if r := runEnv(t, o, installArgs("--cli", "copilot")...); r.exit != 0 {
		t.Fatalf("seed install exit = %d, want 0: %s%s", r.exit, r.stdout, r.stderr)
	}
	hooksDir := filepath.Join(f.home, ".copilot", "hooks")
	managed := filepath.Join(hooksDir, "gig-hexokit.json")
	installed := readFile(t, managed)
	if !strings.Contains(installed, "gig-events:hexokit") {
		t.Fatalf("the seeded file carries no gig handler:\n%s", installed)
	}
	writeCLI(t, f.home, "mycopilot", "extends: copilot\nstart: [copilot]\nevents:\n  path: \"~/.copilot/x/../hooks\"\n")

	r := runEnv(t, o, "events", "rm", "--by", "hexokit", "--cli", "mycopilot")
	if r.exit != 1 {
		t.Fatalf("rm exit = %d, want 1: %s%s", r.exit, r.stdout, r.stderr)
	}
	if !strings.Contains(r.stderr, "not allowed in an events path") {
		t.Errorf("the refusal must say `..` is not allowed: %q", r.stderr)
	}
	if after := readFile(t, managed); after != installed {
		t.Errorf("a refused rm touched the owned file:\n%s", after)
	}
	if _, err := os.Stat(hooksDir); err != nil {
		t.Errorf("a refused rm removed the hooks directory: %v", err)
	}
}

// TestEvents_LsReportsDotDotPathDetail: a `..` events path is a detail row for
// that CLI, not an error for the whole command.
func TestEvents_LsReportsDotDotPathDetail(t *testing.T) {
	f, o := eventsRig(t, "claude")
	writeCLI(t, f.home, "myclaude", "extends: claude\nstart: [claude]\nevents:\n  path: \"~/a/../settings.json\"\n")

	r := runEnv(t, o, "events", "ls", "myclaude", "--json")
	if r.exit != 0 {
		t.Fatalf("ls exit = %d, want 0: %s%s", r.exit, r.stdout, r.stderr)
	}
	rows := eventsRows(t, r)
	if len(rows) != 1 {
		t.Fatalf("rows = %v", rows)
	}
	if rows[0]["found"] != false {
		t.Errorf("a `..` path must not report found: %v", rows[0])
	}
	if detail, _ := rows[0]["detail"].(string); !strings.Contains(detail, "not allowed in an events path") {
		t.Errorf("the row must carry the refusal in detail: %v", rows[0])
	}
}

// TestEvents_StatusAndDoctorReportDotDotPath: status counts a `..` path as stale
// on an installed CLI (exit 1) and doctor warns without failing.
func TestEvents_StatusAndDoctorReportDotDotPath(t *testing.T) {
	f, o := eventsRig(t, "claude")
	f.agent("myclaude") // installed, so the stale row is a failure
	writeCLI(t, f.home, "myclaude", "extends: claude\nstart: [claude]\nevents:\n  path: \"~/a/../settings.json\"\n")

	s := runEnv(t, o, "events", "status", "--json")
	if s.exit != 1 {
		t.Fatalf("status exit = %d, want 1: %s%s", s.exit, s.stdout, s.stderr)
	}
	var found bool
	for _, row := range eventsRows(t, s) {
		if row["cli"] != "myclaude" {
			continue
		}
		if detail, _ := row["detail"].(string); strings.Contains(detail, "not allowed in an events path") {
			found = true
		}
	}
	if !found {
		t.Errorf("status must report the `..` path as a detail row: %v", eventsRows(t, s))
	}

	d := runEnv(t, o, "doctor", "--json")
	if d.exit != 0 {
		t.Fatalf("doctor exit = %d, want 0: %s%s", d.exit, d.stdout, d.stderr)
	}
	status, detail, ok := eventsDoctorCheck(t, d, "hooks:myclaude")
	if !ok || status != "warn" || !strings.Contains(detail, "not allowed in an events path") {
		t.Errorf("hooks:myclaude = %q %q (present %v), want warn naming the `..` path", status, detail, ok)
	}
}

// TestEvents_LsDirectoryResolutionErrorIsDetail: a whole-file CLI's directory
// that crosses more symlinks than gig follows is not found, and the resolution
// error is the row detail rather than silence.
func TestEvents_LsDirectoryResolutionErrorIsDetail(t *testing.T) {
	f, o := eventsRig(t, "copilot")
	realDir := t.TempDir()
	chain := eventSymlinkChain(t, t.TempDir(), "link", 17, realDir)
	writeCLI(t, f.home, "mycopilot", "extends: copilot\nstart: [copilot]\nevents:\n  path: \""+chain+"\"\n")

	r := runEnv(t, o, "events", "ls", "mycopilot", "--json")
	if r.exit != 0 {
		t.Fatalf("ls exit = %d, want 0: %s%s", r.exit, r.stdout, r.stderr)
	}
	rows := eventsRows(t, r)
	if len(rows) != 1 {
		t.Fatalf("rows = %v", rows)
	}
	if rows[0]["found"] != false {
		t.Errorf("an over-limit chain must not report found: %v", rows[0])
	}
	if detail, _ := rows[0]["detail"].(string); !strings.Contains(detail, "symlink") {
		t.Errorf("the resolution error must be the row detail: %v", rows[0])
	}
}

// TestEvents_LsSelfReferencingSettingsLinkIsNotFound: a settings file reached
// through a self-referencing link is not found, with the resolution error in
// detail.
func TestEvents_LsSelfReferencingSettingsLinkIsNotFound(t *testing.T) {
	f, o := eventsRig(t, "claude")
	settings := claudeSettings(f.home)
	mkdir(t, filepath.Dir(settings))
	if err := os.Symlink(settings, settings); err != nil {
		t.Fatal(err)
	}

	r := runEnv(t, o, "events", "ls", "claude", "--json")
	if r.exit != 0 {
		t.Fatalf("ls exit = %d, want 0: %s%s", r.exit, r.stdout, r.stderr)
	}
	rows := eventsRows(t, r)
	if len(rows) != 1 {
		t.Fatalf("rows = %v", rows)
	}
	if rows[0]["found"] != false {
		t.Errorf("a self-referencing settings link must not report found: %v", rows[0])
	}
	if detail, _ := rows[0]["detail"].(string); detail == "" {
		t.Errorf("the resolution error must be the row detail: %v", rows[0])
	}
}
