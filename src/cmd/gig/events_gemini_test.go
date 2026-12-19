package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func geminiSettings(home string) string {
	return filepath.Join(home, ".gemini", "settings.json")
}

func TestEventsGemini_Install(t *testing.T) {
	f, o := eventsRig(t, "gemini")
	writeUserGemini(t, f.home)
	if r := runEnv(t, o, installArgs("--cli", "gemini")...); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	entries := nestedEntries(t, geminiSettings(f.home))
	foundToolPermission := false
	for _, e := range entries {
		if e["event"] == "Notification" && e["matcher"] == "ToolPermission" {
			foundToolPermission = true
		}
	}
	if !foundToolPermission {
		t.Error("gemini's Notification/ToolPermission entry is missing")
	}
}

func TestEventsGemini_DryRunAndCoexistence(t *testing.T) {
	f, o := eventsRig(t, "gemini")
	writeUserGemini(t, f.home)
	original := `{"secret": "SECRET-XYZ", "hooks": {}}` + "\n"
	path := writeFile(t, geminiSettings(f.home), original)
	r := runEnv(t, o, installArgs("--cli", "gemini", "--dry-run")...)
	if r.exit != 0 {
		t.Fatalf("dry-run exit %d: %s", r.exit, r.stderr)
	}
	if strings.Contains(r.stdout+r.stderr, "SECRET-XYZ") {
		t.Error("dry-run must never print the config's content")
	}
	after, _ := os.ReadFile(path)
	if string(after) != original {
		t.Error("dry-run changed the config file")
	}
	// Two tools coexist, and each removes only its own entries.
	for _, tool := range []string{"hexokit", "fab"} {
		if r := runEnv(t, o, "events", "install", "--by", tool, "--cli", "gemini", "--", "/bin/sh", "-c", "true", "{moment}"); r.exit != 0 {
			t.Fatalf("install %s: %s", tool, r.stderr)
		}
	}
	entries := nestedEntries(t, path)
	if len(gigCommands(entries, "hexokit")) == 0 || len(gigCommands(entries, "fab")) == 0 {
		t.Fatal("both tools' entries must be present")
	}
	if r := runEnv(t, o, "events", "rm", "--by", "fab", "--cli", "gemini"); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	entries = nestedEntries(t, path)
	if len(gigCommands(entries, "hexokit")) == 0 || len(gigCommands(entries, "fab")) != 0 {
		t.Error("rm of fab must leave hexokit's entries and remove only fab's")
	}
	if s := runEnv(t, o, "events", "status"); s.exit != 0 {
		t.Fatalf("the remaining tool must be current, exit %d: %s", s.exit, s.stdout)
	}
}

// TestEvents_StatusMatrix: every installer reports a stale entry after a hand
// edit and a dangling entry after the recorded command stops resolving.
func TestEvents_StatusMatrix(t *testing.T) {
	cases := []struct {
		cli    string
		config func(home string) string
	}{
		{"gemini", geminiSettings},
		{"codex", codexHooks},
		{"agy", agyHooks},
		{"kimi", kimiConfig},
		{"copilot", func(home string) string { return copilotHookFile(home, "hexokit") }},
		{"opencode", func(home string) string { return opencodePluginFile(home, "hexokit") }},
		{"pi", func(home string) string { return piExtensionFile(home, "hexokit") }},
	}
	for _, c := range cases {
		t.Run(c.cli, func(t *testing.T) {
			f, o := eventsRig(t, c.cli)
			if c.cli == "gemini" {
				writeUserGemini(t, f.home)
			}
			hook := filepath.Join(f.bin, "hk")
			if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			if r := runEnv(t, o, "events", "install", "--by", "hexokit", "--cli", c.cli, "--", hook, "{moment}"); r.exit != 0 {
				t.Fatal(r.stderr)
			}
			if s := runEnv(t, o, "events", "status"); s.exit != 0 {
				t.Fatalf("fresh install must be current, exit %d", s.exit)
			}
			// Stale: hand-edit the config.
			path := c.config(f.home)
			body := readFile(t, path)
			edited := strings.Replace(body, "hk", "hand-edited", 1)
			if edited == body {
				edited = strings.Replace(body, "hexokit", "hand-edited", 1)
			}
			os.WriteFile(path, []byte(edited), 0o644)
			if s := runEnv(t, o, "events", "status"); s.exit != 1 {
				t.Fatalf("a hand edit must be stale, exit %d", s.exit)
			}
			os.WriteFile(path, []byte(body), 0o644)
			// Dangling: the recorded command stops resolving.
			os.Remove(hook)
			dangling := runEnv(t, o, "events", "status")
			if dangling.exit != 1 {
				t.Fatalf("a removed command must be dangling, exit %d", dangling.exit)
			}
			if !strings.Contains(dangling.stdout, "dangling") {
				t.Errorf("status output lacks dangling: %s", dangling.stdout)
			}
		})
	}
}
