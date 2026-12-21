package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// dotDotLinkSettings makes the Claude settings file a symlink whose target walks
// through a missing directory before `..` and returns the path of the real file
// a lexical collapse would select. The kernel cannot resolve the link, so it is
// dangling; only the lexical collapse names the existing file.
func dotDotLinkSettings(t *testing.T, home string) (settings, collapsed string) {
	t.Helper()
	settings = claudeSettings(home)
	mkdir(t, filepath.Dir(settings))
	collapsed = filepath.Join(home, ".claude", "elsewhere.json")
	writeFile(t, collapsed, `{"hooks": {}}`+"\n")
	if err := os.Symlink("missing/../elsewhere.json", settings); err != nil {
		t.Fatal(err)
	}
	return settings, collapsed
}

// TestEvents_InstallRefusesDotDotInASymlinkTarget: a `..` inside a symlink
// target is refused exactly like a configured `..` path — exit 1, the message
// names the configured path and says the `..` was in a symlink target — and the
// file a lexical collapse would select is untouched.
func TestEvents_InstallRefusesDotDotInASymlinkTarget(t *testing.T) {
	f, o := eventsRig(t, "claude")
	settings, collapsed := dotDotLinkSettings(t, f.home)
	const personal = `{"hooks": {}}` + "\n"

	r := runEnv(t, o, installArgs("--cli", "claude")...)
	if r.exit != 1 {
		t.Fatalf("install exit = %d, want 1: %s%s", r.exit, r.stdout, r.stderr)
	}
	if !strings.Contains(r.stderr, settings) {
		t.Errorf("the refusal must name the configured path %q: %q", settings, r.stderr)
	}
	if !strings.Contains(r.stderr, "not allowed in an events path") || !strings.Contains(r.stderr, "symlink target") {
		t.Errorf("the refusal must say `..` is not allowed, including in a symlink target: %q", r.stderr)
	}
	if after := readFile(t, collapsed); after != personal {
		t.Errorf("a refused install modified the collapsed file:\n%s", after)
	}
}

// TestEvents_RmRefusesDotDotInASymlinkTarget: rm refuses the same link target,
// leaving the directory's owned file untouched. The link target `../hooks-real`
// resolves from ~/.copilot to ~/hooks-real, so the fixture lives there — exactly
// where a reader that followed the link would go.
func TestEvents_RmRefusesDotDotInASymlinkTarget(t *testing.T) {
	f, o := eventsRig(t, "copilot")
	realDir := filepath.Join(f.home, "hooks-real")
	mkdir(t, realDir)
	mkdir(t, filepath.Join(f.home, ".copilot"))
	managed := filepath.Join(realDir, "gig-hexokit.json")
	const installed = `{"version": 1, "hooks": {"preToolUse": [{"type": "command", "command": "/bin/sh -c 'true' gig-events:hexokit"}]}}` + "\n"
	writeFile(t, managed, installed)
	configured := filepath.Join(f.home, ".copilot", "hooks")
	if err := os.Symlink("../hooks-real", configured); err != nil {
		t.Fatal(err)
	}

	r := runEnv(t, o, "events", "rm", "--by", "hexokit", "--cli", "copilot")
	if r.exit != 1 {
		t.Fatalf("rm exit = %d, want 1: %s%s", r.exit, r.stdout, r.stderr)
	}
	if !strings.Contains(r.stderr, configured) || !strings.Contains(r.stderr, "not allowed in an events path") || !strings.Contains(r.stderr, "symlink target") {
		t.Errorf("the refusal must name %q and say `..` is not allowed in a symlink target: %q", configured, r.stderr)
	}
	if after := readFile(t, managed); after != installed {
		t.Errorf("a refused rm touched the owned file:\n%s", after)
	}
	if info, err := os.Stat(realDir); err != nil || !info.IsDir() {
		t.Errorf("a refused rm removed the link target directory: %v", err)
	}
}

// TestEvents_LsStatusDoctorReportDotDotInASymlinkTarget: the refusal is a row
// on every read-only surface: ls is found=false with the error in detail, status
// exits 1 on the installed CLI, and doctor warns without failing.
func TestEvents_LsStatusDoctorReportDotDotInASymlinkTarget(t *testing.T) {
	f, o := eventsRig(t, "claude")
	dotDotLinkSettings(t, f.home)

	ls := runEnv(t, o, "events", "ls", "claude", "--json")
	if ls.exit != 0 {
		t.Fatalf("ls exit = %d, want 0: %s%s", ls.exit, ls.stdout, ls.stderr)
	}
	rows := eventsRows(t, ls)
	if len(rows) != 1 {
		t.Fatalf("rows = %v", rows)
	}
	if rows[0]["found"] != false {
		t.Errorf("a `..` link target must not report found: %v", rows[0])
	}
	if detail, _ := rows[0]["detail"].(string); !strings.Contains(detail, "not allowed in an events path") || !strings.Contains(detail, "symlink target") {
		t.Errorf("the row must carry the refusal in detail: %v", rows[0])
	}

	s := runEnv(t, o, "events", "status", "--json")
	if s.exit != 1 {
		t.Fatalf("status exit = %d, want 1 (an installed CLI has a stale row): %s%s", s.exit, s.stdout, s.stderr)
	}
	var found bool
	for _, row := range eventsRows(t, s) {
		if row["cli"] != "claude" {
			continue
		}
		if detail, _ := row["detail"].(string); strings.Contains(detail, "not allowed in an events path") && strings.Contains(detail, "symlink target") {
			found = true
		}
	}
	if !found {
		t.Errorf("status must report the refusal as a detail row: %v", eventsRows(t, s))
	}

	d := runEnv(t, o, "doctor", "--json")
	if d.exit != 0 {
		t.Fatalf("doctor exit = %d, want 0: %s%s", d.exit, d.stdout, d.stderr)
	}
	status, detail, ok := eventsDoctorCheck(t, d, "hooks:claude")
	if !ok || status != "warn" || !strings.Contains(detail, "not allowed in an events path") {
		t.Errorf("hooks:claude = %q %q (present %v), want warn naming the refusal", status, detail, ok)
	}
}

// TestEvents_LsSharedPathKeepsResolutionError: a shared (conflicted) path's row
// carries both diagnostics — the resolution error and the conflict message — so
// neither hides the other.
func TestEvents_LsSharedPathKeepsResolutionError(t *testing.T) {
	f, o := eventsRig(t, "claude")
	settings := claudeSettings(f.home)
	mkdir(t, filepath.Dir(settings))
	if err := os.Symlink(settings, settings); err != nil {
		t.Fatal(err)
	}
	writeCLI(t, f.home, "myclaude", "description: a second claude\nextends: claude\nstart: [claude]\n")

	r := runEnv(t, o, "events", "ls", "myclaude", "--json")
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
	detail, _ := rows[0]["detail"].(string)
	if !strings.Contains(detail, "shares the events config") {
		t.Errorf("the row must carry the conflict message: %v", rows[0])
	}
	if !strings.Contains(detail, "symlink") {
		t.Errorf("the row must also carry the resolution error: %v", rows[0])
	}
}
