package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func codexHooks(home string) string  { return filepath.Join(home, ".codex", "hooks.json") }
func codexConfig(home string) string { return filepath.Join(home, ".codex", "config.toml") }

func TestEventsCodex_InstallAndHomeOverride(t *testing.T) {
	f, o := eventsRig(t, "codex")
	r := runEnv(t, o, installArgs("--cli", "codex")...)
	if r.exit != 0 {
		t.Fatalf("exit %d: %s", r.exit, r.stderr)
	}
	if !strings.Contains(r.stderr, "Codex") && !strings.Contains(r.stderr, "/hooks") {
		t.Errorf("install must print the /hooks trust note on stderr: %q", r.stderr)
	}
	entries := nestedEntries(t, codexHooks(f.home))
	if len(gigCommands(entries, "hexokit")) == 0 {
		t.Fatal("no codex entries written")
	}
	// CODEX_HOME moves the file.
	custom := t.TempDir()
	o2 := o
	o2.env = append(append([]string{}, o.env...), "CODEX_HOME="+custom)
	if r := runEnv(t, o2, "events", "install", "--by", "hexokit", "--cli", "codex", "--", "/bin/sh", "-c", "true", "{moment}"); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	if _, err := os.Stat(filepath.Join(custom, "hooks.json")); err != nil {
		t.Errorf("CODEX_HOME override not honored: %v", err)
	}
	if body := readFile(t, filepath.Join(custom, "config.toml")); !strings.Contains(body, "codex_hooks = true") {
		t.Errorf("CODEX_HOME config.toml lacks codex_hooks = true:\n%s", body)
	}
}

func TestEventsCodex_ConfigTomlAutoEnableAndRevert(t *testing.T) {
	t.Run("creates section preserving existing keys and reverts cleanly", func(t *testing.T) {
		f, o := eventsRig(t, "codex")
		orig := "[model]\nname = \"gpt-6\"\n# user comment\n"
		cfgPath := writeFile(t, codexConfig(f.home), orig)

		if r := runEnv(t, o, installArgs("--cli", "codex")...); r.exit != 0 {
			t.Fatalf("install: %s", r.stderr)
		}
		body := readFile(t, cfgPath)
		if !strings.Contains(body, "[features]") || !strings.Contains(body, "codex_hooks = true") || !strings.Contains(body, "# user comment") {
			t.Errorf("config.toml after install:\n%s", body)
		}
		rec := readFile(t, filepath.Join(f.home, ".config", "gig", "events.d", "hexokit.yaml"))
		if !strings.Contains(rec, "codex_config_enabled: true") {
			t.Errorf("events.d record lacks codex_config_enabled: true:\n%s", rec)
		}

		// Idempotent re-install preserves codex_config_enabled: true.
		if r := runEnv(t, o, installArgs("--cli", "codex")...); r.exit != 0 {
			t.Fatalf("reinstall: %s", r.stderr)
		}
		rec = readFile(t, filepath.Join(f.home, ".config", "gig", "events.d", "hexokit.yaml"))
		if !strings.Contains(rec, "codex_config_enabled: true") {
			t.Errorf("reinstall dropped codex_config_enabled: true:\n%s", rec)
		}

		if r := runEnv(t, o, "events", "rm", "--by", "hexokit"); r.exit != 0 {
			t.Fatalf("rm: %s", r.stderr)
		}
		if got := readFile(t, cfgPath); got != orig {
			t.Errorf("config.toml after rm:\n%q\nwant:\n%q", got, orig)
		}
	})

	t.Run("pre-existing user true is never reverted", func(t *testing.T) {
		f, o := eventsRig(t, "codex")
		orig := "[features]\ncodex_hooks = true\n"
		cfgPath := writeFile(t, codexConfig(f.home), orig)

		if r := runEnv(t, o, installArgs("--cli", "codex")...); r.exit != 0 {
			t.Fatalf("install: %s", r.stderr)
		}
		rec := readFile(t, filepath.Join(f.home, ".config", "gig", "events.d", "hexokit.yaml"))
		if strings.Contains(rec, "codex_config_enabled: true") {
			t.Errorf("record must not claim ownership of pre-existing true:\n%s", rec)
		}
		if r := runEnv(t, o, "events", "rm", "--by", "hexokit"); r.exit != 0 {
			t.Fatalf("rm: %s", r.stderr)
		}
		if got := readFile(t, cfgPath); got != orig {
			t.Errorf("rm touched user's pre-existing true:\n%q", got)
		}
	})

	t.Run("explicit false flips to true and restores false", func(t *testing.T) {
		f, o := eventsRig(t, "codex")
		orig := "[features]\nother = 1\ncodex_hooks = false # off\n"
		cfgPath := writeFile(t, codexConfig(f.home), orig)

		if r := runEnv(t, o, installArgs("--cli", "codex")...); r.exit != 0 {
			t.Fatalf("install: %s", r.stderr)
		}
		if got := readFile(t, cfgPath); got != "[features]\nother = 1\ncodex_hooks = true # off\n" {
			t.Errorf("after install:\n%q", got)
		}
		if r := runEnv(t, o, "events", "rm", "--by", "hexokit"); r.exit != 0 {
			t.Fatalf("rm: %s", r.stderr)
		}
		if got := readFile(t, cfgPath); got != orig {
			t.Errorf("after rm:\n%q\nwant:\n%q", got, orig)
		}
	})

	t.Run("multi-tool handoff keeps enabled until last tool removed", func(t *testing.T) {
		f, o := eventsRig(t, "codex")
		cfgPath := codexConfig(f.home)

		if r := runEnv(t, o, "events", "install", "--by", "toolA", "--cli", "codex", "--", "/bin/sh", "-c", "true", "{moment}"); r.exit != 0 {
			t.Fatalf("install toolA: %s", r.stderr)
		}
		if r := runEnv(t, o, "events", "install", "--by", "toolB", "--cli", "codex", "--", "/bin/sh", "-c", "true", "{moment}"); r.exit != 0 {
			t.Fatalf("install toolB: %s", r.stderr)
		}

		// Remove toolA: config.toml stays true and ownership hands off to toolB.
		if r := runEnv(t, o, "events", "rm", "--by", "toolA"); r.exit != 0 {
			t.Fatalf("rm toolA: %s", r.stderr)
		}
		if body := readFile(t, cfgPath); !strings.Contains(body, "codex_hooks = true") {
			t.Errorf("config.toml after rm toolA lost codex_hooks = true:\n%s", body)
		}
		recB := readFile(t, filepath.Join(f.home, ".config", "gig", "events.d", "toolB.yaml"))
		if !strings.Contains(recB, "codex_config_enabled: true") {
			t.Errorf("toolB record did not receive ownership handoff:\n%s", recB)
		}

		// Remove toolB: config.toml reverts cleanly.
		if r := runEnv(t, o, "events", "rm", "--by", "toolB"); r.exit != 0 {
			t.Fatalf("rm toolB: %s", r.stderr)
		}
		if body := readFile(t, cfgPath); strings.Contains(body, "codex_hooks") || strings.Contains(body, "[features]") {
			t.Errorf("config.toml after rm toolB still has codex_hooks:\n%s", body)
		}
	})

	t.Run("dry-run writes neither config.toml nor events.d", func(t *testing.T) {
		f, o := eventsRig(t, "codex")
		secret := "[api]\nnote = \"SECRET-TOML-VALUE\"\n"
		cfgPath := writeFile(t, codexConfig(f.home), secret)

		r := runEnv(t, o, installArgs("--cli", "codex", "--dry-run")...)
		if r.exit != 0 {
			t.Fatalf("dry-run exit %d: %s", r.exit, r.stderr)
		}
		if strings.Contains(r.stdout+r.stderr, "SECRET-TOML-VALUE") {
			t.Error("dry-run printed config.toml content")
		}
		if got := readFile(t, cfgPath); got != secret {
			t.Error("dry-run modified config.toml")
		}
		if _, err := os.Stat(filepath.Join(f.home, ".config", "gig", "events.d", "hexokit.yaml")); err == nil {
			t.Error("dry-run created events.d record")
		}
	})
}

func TestEvents_OneCLIRefusedOthersProceed(t *testing.T) {
	f, o := eventsRig(t, "claude", "codex")
	writeFile(t, claudeSettings(f.home), "{bad\n") // malformed
	r := runEnv(t, o, "events", "install", "--by", "hexokit", "--cli", "claude", "--cli", "codex", "--", "/bin/sh", "-c", "true", "{moment}")
	if r.exit != 1 {
		t.Fatalf("exit = %d, want 1", r.exit)
	}
	if !strings.Contains(r.stderr, "claude: failed") || !strings.Contains(r.stderr, claudeSettings(f.home)) {
		t.Errorf("claude's refusal must reach stderr with the path: %q", r.stderr)
	}
	entries := nestedEntries(t, codexHooks(f.home))
	if len(gigCommands(entries, "hexokit")) == 0 {
		t.Error("codex should still be written when claude is refused")
	}
}
