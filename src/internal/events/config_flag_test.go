package events

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sahil87/gig/internal/clis"
)

func testConfigFlag(path string) *clis.EventConfigFlag {
	return &clis.EventConfigFlag{
		Path:    path,
		Section: "features",
		Key:     "codex_hooks",
	}
}

func TestConfigFlag_MissingFileCreateAndRevert(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "config.toml")
	cf := testConfigFlag(path)

	_, changed, flipped, prev, err := ensureConfigFlag(cf, false)
	if err != nil || !changed || !flipped || prev != "absent" {
		t.Fatalf("ensure: changed=%v flipped=%v prev=%q err=%v", changed, flipped, prev, err)
	}
	data, _ := os.ReadFile(path)
	if string(data) != "[features]\ncodex_hooks = true\n" {
		t.Errorf("created config.toml = %q", data)
	}

	revChanged, err := revertConfigFlag(cf, prev, false)
	if err != nil || !revChanged {
		t.Fatalf("revert: changed=%v err=%v", revChanged, err)
	}
	data, _ = os.ReadFile(path)
	if string(data) != "" {
		t.Errorf("reverted config.toml = %q, want empty", data)
	}
}

func TestConfigFlag_AppendsSectionAndPreservesExisting(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "config.toml")
	orig := "[model]\nname = \"gpt-6\"\n# user comment\n"
	if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	cf := testConfigFlag(path)

	_, changed, flipped, prev, err := ensureConfigFlag(cf, false)
	if err != nil || !changed || !flipped || prev != "absent" {
		t.Fatalf("ensure: changed=%v flipped=%v prev=%q err=%v", changed, flipped, prev, err)
	}
	body, _ := os.ReadFile(path)
	if !strings.Contains(string(body), orig) || !strings.Contains(string(body), "[features]\ncodex_hooks = true\n") {
		t.Errorf("config.toml = %q", body)
	}

	if _, err := revertConfigFlag(cf, prev, false); err != nil {
		t.Fatal(err)
	}
	restored, _ := os.ReadFile(path)
	if string(restored) != orig {
		t.Errorf("restored = %q, want %q", restored, orig)
	}
}

func TestConfigFlag_InsertsIntoExistingFeaturesAndKeepsOtherKeys(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "config.toml")
	orig := "[features]\nother = true\n\n[model]\nname = \"gpt-6\"\n"
	if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	cf := testConfigFlag(path)

	_, changed, flipped, prev, err := ensureConfigFlag(cf, false)
	if err != nil || !changed || !flipped || prev != "absent" {
		t.Fatalf("ensure: changed=%v flipped=%v prev=%q err=%v", changed, flipped, prev, err)
	}
	body, _ := os.ReadFile(path)
	want := "[features]\nother = true\ncodex_hooks = true\n\n[model]\nname = \"gpt-6\"\n"
	if string(body) != want {
		t.Errorf("after ensure:\n%q\nwant:\n%q", body, want)
	}

	if _, err := revertConfigFlag(cf, prev, false); err != nil {
		t.Fatal(err)
	}
	restored, _ := os.ReadFile(path)
	if string(restored) != orig {
		t.Errorf("restored:\n%q\nwant:\n%q", restored, orig)
	}
}

func TestConfigFlag_FlipsExplicitFalseAndRestoresComment(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "config.toml")
	orig := "[features]\nother = 1\ncodex_hooks = false # off\n"
	if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	cf := testConfigFlag(path)

	_, changed, flipped, prev, err := ensureConfigFlag(cf, false)
	if err != nil || !changed || !flipped || prev != "false" {
		t.Fatalf("ensure: changed=%v flipped=%v prev=%q err=%v", changed, flipped, prev, err)
	}
	body, _ := os.ReadFile(path)
	want := "[features]\nother = 1\ncodex_hooks = true # off\n"
	if string(body) != want {
		t.Errorf("after ensure = %q, want %q", body, want)
	}

	if _, err := revertConfigFlag(cf, prev, false); err != nil {
		t.Fatal(err)
	}
	restored, _ := os.ReadFile(path)
	if string(restored) != orig {
		t.Errorf("restored = %q, want %q", restored, orig)
	}
}

func TestConfigFlag_AlreadyTrueDoesNotFlip(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "config.toml")
	orig := "[features]\ncodex_hooks = true\n"
	if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	cf := testConfigFlag(path)

	_, changed, flipped, _, err := ensureConfigFlag(cf, false)
	if err != nil || changed || flipped {
		t.Fatalf("ensure: changed=%v flipped=%v err=%v", changed, flipped, err)
	}
}

func TestConfigFlag_RefusesDotDotAndMalformedTOML(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Run("dotdot via env", func(t *testing.T) {
		t.Setenv("CODEX_HOME", t.TempDir()+"/../escape")
		cf := testConfigFlag("${CODEX_HOME:-~/.codex}/config.toml")
		_, _, _, _, err := ensureConfigFlag(cf, false)
		var dd *DotDotPathError
		if !errors.As(err, &dd) {
			t.Errorf("err = %v, want DotDotPathError", err)
		}
	})

	t.Run("dotdot via symlink", func(t *testing.T) {
		dir := t.TempDir()
		link := filepath.Join(dir, "config.toml")
		if err := os.Symlink("../escape.toml", link); err != nil {
			t.Fatal(err)
		}
		cf := testConfigFlag(link)
		_, _, _, _, err := ensureConfigFlag(cf, false)
		var dd *DotDotPathError
		if !errors.As(err, &dd) {
			t.Errorf("err = %v, want DotDotPathError", err)
		}
	})

	t.Run("malformed toml", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.toml")
		orig := "[features]\nbad = \"unterminated\n"
		if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
			t.Fatal(err)
		}
		cf := testConfigFlag(path)
		if _, _, _, _, err := ensureConfigFlag(cf, false); err == nil {
			t.Fatal("expected error for malformed TOML")
		}
		after, _ := os.ReadFile(path)
		if string(after) != orig {
			t.Error("malformed config.toml was modified")
		}
	})
}

func TestRecord_BackwardCompatibleAndConfigFlagFields(t *testing.T) {
	root := t.TempDir()
	// Legacy record without codex_config_* fields still loads.
	if err := WriteRecord(root, "legacy", []string{"my-hook", "{moment}"}); err != nil {
		t.Fatal(err)
	}
	recs, warns := ReadFullRecords(root)
	if len(warns) != 0 || len(recs["legacy"].Argv) != 2 || recs["legacy"].CodexConfigEnabled {
		t.Errorf("legacy = %+v, warns = %v", recs["legacy"], warns)
	}

	// Full record persists codex_config_enabled and codex_config_prev.
	err := WriteFullRecord(root, "hexokit", Record{
		Argv:               []string{"xk", "{moment}"},
		CodexConfigEnabled: true,
		CodexConfigPrev:    "false",
	})
	if err != nil {
		t.Fatal(err)
	}
	recs, warns = ReadFullRecords(root)
	if len(warns) != 0 {
		t.Fatalf("warns = %v", warns)
	}
	got := recs["hexokit"]
	if !got.CodexConfigEnabled || got.CodexConfigPrev != "false" {
		t.Errorf("got = %+v", got)
	}
}

func TestConfigFlag_RevertRemovesEmptySectionBeforeAnotherSection(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "config.toml")
	orig := "[features]\ncodex_hooks = true\n\n[model]\nname = \"gpt-6\"\n"
	if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	cf := testConfigFlag(path)

	revChanged, err := revertConfigFlag(cf, "absent", false)
	if err != nil || !revChanged {
		t.Fatalf("revert: changed=%v err=%v", revChanged, err)
	}
	body, _ := os.ReadFile(path)
	want := "[model]\nname = \"gpt-6\"\n"
	if string(body) != want {
		t.Errorf("reverted:\n%q\nwant:\n%q", body, want)
	}
}

func TestConfigFlag_CRLFNoDoubleCR(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "config.toml")
	orig := "[model]\r\nname = \"gpt-6\"\r\n"
	if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	cf := testConfigFlag(path)

	_, changed, flipped, prev, err := ensureConfigFlag(cf, false)
	if err != nil || !changed || !flipped || prev != "absent" {
		t.Fatalf("ensure: changed=%v flipped=%v prev=%q err=%v", changed, flipped, prev, err)
	}
	body, _ := os.ReadFile(path)
	if strings.Contains(string(body), "\r\r\n") {
		t.Fatalf("CRLF corruption (double CR) in config.toml: %q", body)
	}
	want := "[model]\r\nname = \"gpt-6\"\r\n[features]\r\ncodex_hooks = true\r\n"
	if string(body) != want {
		t.Errorf("after ensure:\n%q\nwant:\n%q", body, want)
	}

	if _, err := revertConfigFlag(cf, prev, false); err != nil {
		t.Fatal(err)
	}
	restored, _ := os.ReadFile(path)
	if string(restored) != orig {
		t.Errorf("restored:\n%q\nwant:\n%q", restored, orig)
	}
}

func TestConfigFlag_ArrayTableDoesNotCollideWithSection(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "config.toml")
	orig := "[model]\nname = \"gpt-6\"\n\n[[features]]\ncodex_hooks = false\n"
	if err := os.WriteFile(path, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	cf := testConfigFlag(path)

	_, changed, flipped, prev, err := ensureConfigFlag(cf, false)
	if err != nil || !changed || !flipped || prev != "absent" {
		t.Fatalf("ensure: changed=%v flipped=%v prev=%q err=%v", changed, flipped, prev, err)
	}
	body, _ := os.ReadFile(path)
	want := orig + "[features]\ncodex_hooks = true\n"
	if string(body) != want {
		t.Errorf("after ensure:\n%q\nwant:\n%q", body, want)
	}

	if _, err := revertConfigFlag(cf, prev, false); err != nil {
		t.Fatal(err)
	}
	restored, _ := os.ReadFile(path)
	if string(restored) != orig {
		t.Errorf("restored:\n%q\nwant:\n%q", restored, orig)
	}
}
