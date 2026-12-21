//go:build linux

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// reachableDotDotSettings makes the Claude settings file a symlink whose target
// contains a `..` yet still resolves — through real directories — to an existing
// hooks file, so the kernel could follow it and a reader would move the target's
// access time. R9a refuses such a link target before any file is read.
func reachableDotDotSettings(t *testing.T, home string) (settings, target string) {
	t.Helper()
	settings = claudeSettings(home)
	mkdir(t, filepath.Dir(settings))
	// The kernel resolves `sub/..` only when `sub` really exists.
	mkdir(t, filepath.Join(home, ".claude", "sub"))
	mkdir(t, filepath.Join(home, ".claude", "real"))
	target = filepath.Join(home, ".claude", "real", "settings.json")
	writeFile(t, target, `{"hooks": {}}`+"\n")
	if err := os.Symlink("sub/../real/settings.json", settings); err != nil {
		t.Fatal(err)
	}
	return settings, target
}

// pinAccessTime makes path look unread and returns the instant its access time
// must still hold after a run. A filesystem that does not record reads cannot
// prove the point, so the test skips there.
func pinAccessTime(t *testing.T, path string) time.Time {
	t.Helper()
	if !atimeObservable(t, filepath.Dir(path)) {
		t.Skip("this filesystem does not update access times")
	}
	old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(path, old, time.Now()); err != nil {
		t.Fatal(err)
	}
	return old
}

// assertNotRead fails when a surface opened the refused target: its access time
// moved off the pinned instant.
func assertNotRead(t *testing.T, path string, pinned time.Time) {
	t.Helper()
	if got := accessTime(t, path); !got.Equal(pinned) {
		t.Errorf("the refused settings target was read: its access time moved from %s to %s", pinned, got)
	}
}

// TestEvents_LsDoesNotReadDotDotSymlinkTarget: `events ls` reports the R9a
// refusal for a reachable `..` link target and never opens the settings file.
func TestEvents_LsDoesNotReadDotDotSymlinkTarget(t *testing.T) {
	f, o := eventsRig(t, "claude")
	_, target := reachableDotDotSettings(t, f.home)
	pinned := pinAccessTime(t, target)

	r := runEnv(t, o, "events", "ls", "claude", "--json")
	if r.exit != 0 {
		t.Fatalf("ls exit = %d, want 0: %s%s", r.exit, r.stdout, r.stderr)
	}
	rows := eventsRows(t, r)
	if len(rows) != 1 {
		t.Fatalf("rows = %v", rows)
	}
	if rows[0]["found"] != false {
		t.Errorf("a `..` link target must not report found: %v", rows[0])
	}
	if detail, _ := rows[0]["detail"].(string); !strings.Contains(detail, "not allowed in an events path") || !strings.Contains(detail, "symlink target") {
		t.Errorf("the row must carry the refusal in detail: %v", rows[0])
	}
	assertNotRead(t, target, pinned)
}

// TestEvents_StatusDoesNotReadDotDotSymlinkTarget: `events status` reports the
// refusal as a stale row and never opens the settings file.
func TestEvents_StatusDoesNotReadDotDotSymlinkTarget(t *testing.T) {
	f, o := eventsRig(t, "claude")
	_, target := reachableDotDotSettings(t, f.home)
	pinned := pinAccessTime(t, target)

	s := runEnv(t, o, "events", "status", "--json")
	if s.exit != 1 {
		t.Fatalf("status exit = %d, want 1: %s%s", s.exit, s.stdout, s.stderr)
	}
	var found bool
	for _, row := range eventsRows(t, s) {
		if row["cli"] != "claude" {
			continue
		}
		if detail, _ := row["detail"].(string); strings.Contains(detail, "not allowed in an events path") {
			found = true
		}
	}
	if !found {
		t.Errorf("status must report the refusal as a detail row: %v", eventsRows(t, s))
	}
	assertNotRead(t, target, pinned)
}

// TestDoctor_DoesNotReadDotDotSymlinkTarget: `gig doctor` warns for the refusal
// without failing and never opens the settings file.
func TestDoctor_DoesNotReadDotDotSymlinkTarget(t *testing.T) {
	f, o := eventsRig(t, "claude")
	_, target := reachableDotDotSettings(t, f.home)
	pinned := pinAccessTime(t, target)

	d := runEnv(t, o, "doctor", "--json")
	if d.exit != 0 {
		t.Fatalf("doctor exit = %d, want 0: %s%s", d.exit, d.stdout, d.stderr)
	}
	status, detail, ok := eventsDoctorCheck(t, d, "hooks:claude")
	if !ok || status != "warn" || !strings.Contains(detail, "not allowed in an events path") {
		t.Errorf("hooks:claude = %q %q (present %v), want warn naming the refusal", status, detail, ok)
	}
	assertNotRead(t, target, pinned)
}
