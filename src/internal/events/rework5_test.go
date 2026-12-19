package events

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestResolveWritePath_RefusesDotDotAfterASymlinkedDirectory: a relative symlink
// target containing `..` is refused (manual rework round 9), even when the link
// is reached through a symlinked directory. After a symlinked component the
// kernel's reading of `..` and a lexical collapse can name different files, so
// gig refuses rather than guess which one was meant.
func TestResolveWritePath_RefusesDotDotAfterASymlinkedDirectory(t *testing.T) {
	root := t.TempDir()
	realDir := filepath.Join(root, "deep", "a", "b", "conf")
	collapsed := filepath.Join(root, "deep", "a", "shared", "settings.json")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(collapsed), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(collapsed, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	// ~/.claude is a directory symlink, and the settings file inside its real
	// target is a relative symlink whose target contains `..`.
	if err := os.Symlink(realDir, filepath.Join(home, ".claude")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../shared/settings.json", filepath.Join(realDir, "settings.json")); err != nil {
		t.Fatal(err)
	}
	configured := filepath.Join(home, ".claude", "settings.json")

	got, err := resolveWritePath(configured)
	if err == nil {
		t.Fatalf("resolved to %q, want a `..`-in-a-symlink-target refusal", got)
	}
	if !strings.Contains(err.Error(), configured) || !strings.Contains(err.Error(), "symlink target") {
		t.Errorf("the refusal %q must name the configured path and its symlink target", err)
	}
	if body, rerr := os.ReadFile(collapsed); rerr != nil || string(body) != "{}\n" {
		t.Errorf("resolution touched the collapsed target file: %q, %v", body, rerr)
	}
}

// TestParseJSON_RefusesDuplicateObjectMembers: a duplicate member name makes the
// document's meaning depend on which copy a reader picks, so it is malformed —
// ownership must never see only one of two members.
func TestParseJSON_RefusesDuplicateObjectMembers(t *testing.T) {
	for _, body := range []string{
		`{"a": 1, "a": 2}`,
		`{"hooks": {}, "hooks": {}}`,
		`{"a": {"b": 1, "b": 1}}`,
	} {
		if _, err := parseEmptyObject(body); err == nil {
			t.Errorf("parseEmptyObject(%q) accepted a duplicate object member", body)
		}
	}
}

// TestTOMLBasicString_EscapesEveryControlCharacter: a TOML basic string may not
// hold a raw control character; each is escaped so a substituted definition
// value can never produce a config a TOML parser rejects.
func TestTOMLBasicString_EscapesEveryControlCharacter(t *testing.T) {
	got := tomlBasicString("a\nb\tc\rd\be\ff\x01g\x7f\"\\")
	if len(got) < 2 || got[0] != '"' || got[len(got)-1] != '"' {
		t.Fatalf("tomlBasicString = %q, want a quoted basic string", got)
	}
	for i := 0; i < len(got); i++ {
		if got[i] < 0x20 || got[i] == 0x7f {
			t.Fatalf("tomlBasicString left a raw control byte at %d: %q", i, got)
		}
	}
	for _, want := range []string{`\n`, `\t`, `\r`, `\b`, `\f`, `\u0001`, `\u007F`, `\"`, `\\`} {
		if !strings.Contains(got, want) {
			t.Errorf("tomlBasicString(%q) lacks the escape %s: %q", "control characters", want, got)
		}
	}
}

// TestCanonicalNode_ComparesDecodedTypedValues: equality is over decoded values
// with their JSON types, so an escaped spelling of the same string is equal and
// the number 30 never equals the string "30".
func TestCanonicalNode_ComparesDecodedTypedValues(t *testing.T) {
	a, err := parseEmptyObject(`{"command": "a > b"}`)
	if err != nil {
		t.Fatal(err)
	}
	b, err := parseEmptyObject(`{"command": "a > b"}`)
	if err != nil {
		t.Fatal(err)
	}
	if canonicalNode(a) != canonicalNode(b) {
		t.Error("value-equal JSON escapes must compare equal")
	}
	number, _ := parseEmptyObject(`{"timeout": 30}`)
	text, _ := parseEmptyObject(`{"timeout": "30"}`)
	if canonicalNode(number) == canonicalNode(text) {
		t.Error("the number 30 and the string \"30\" must differ")
	}
	one, _ := parseEmptyObject(`{"enabled": false}`)
	two, _ := parseEmptyObject(`{"enabled": false, "extra": 1}`)
	if canonicalNode(one) == canonicalNode(two) {
		t.Error("an extra field must be a difference")
	}
}

// TestEncodeJSON_RefusesAPastTheCapDocument: the read cap is enforced while the
// document is being formatted, so an oversized edit is refused without first
// building it whole.
func TestEncodeJSON_RefusesAPastTheCapDocument(t *testing.T) {
	root := objNode()
	root.Set("x", strNode(strings.Repeat("x", MaxConfigSize)))
	if _, err := encodeJSON(root, "  ", true); err == nil {
		t.Fatal("a document past the read cap must be refused")
	}
	small := objNode()
	small.Set("x", strNode("y"))
	if _, err := encodeJSON(small, "  ", true); err != nil {
		t.Fatalf("a small document must encode: %v", err)
	}
}
