package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func kimiConfig(home string) string { return filepath.Join(home, ".kimi-code", "config.toml") }

func TestEventsKimi_BlockRoundTrip(t *testing.T) {
	f, o := eventsRig(t, "kimi")
	original := "default_model = \"kimi-k2\"\n[permissions]\nmode = \"auto\"\n"
	path := writeFile(t, kimiConfig(f.home), original)
	if r := runEnv(t, o, installArgs("--cli", "kimi")...); r.exit != 0 {
		t.Fatalf("exit %d: %s", r.exit, r.stderr)
	}
	body, _ := os.ReadFile(path)
	s := string(body)
	for _, want := range []string{"# >>> gig events: hexokit >>>", "[[hooks]]", `event = "SessionStart"`, `command = "`, "# <<< gig events: hexokit <<<", "default_model", "mode = \"auto\""} {
		if !strings.Contains(s, want) {
			t.Errorf("kimi config lacks %q:\n%s", want, s)
		}
	}
	// Re-running is unchanged.
	r := runEnv(t, o, installArgs("--cli", "kimi", "--json")...)
	m := eventsJSON(t, r)
	if got := m["clis"].([]any)[0].(map[string]any)["action"]; got != "unchanged" {
		t.Errorf("second install action = %v, want unchanged", got)
	}
	// rm restores the file byte-for-byte.
	if r := runEnv(t, o, "events", "rm", "--by", "hexokit", "--cli", "kimi"); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	restored, _ := os.ReadFile(path)
	if string(restored) != original {
		t.Errorf("rm did not restore the TOML file:\n%q\nwant\n%q", restored, original)
	}
}

// TestEventsKimi_RewrittenFileIsStillGigs drives the content-ownership rule
// through the binary: install, simulate kimi's own rewrite (comments dropped,
// hooks tables moved to the top), then status must call the entries current,
// install must leave one copy, and rm must remove them and keep the person's
// content.
func TestEventsKimi_RewrittenFileIsStillGigs(t *testing.T) {
	f, o := eventsRig(t, "kimi")
	person := "default_model = \"kimi-k2\"\n[[hooks]]\nevent = \"Stop\"\ncommand = \"echo mine\"\n"
	path := writeFile(t, kimiConfig(f.home), person)
	if r := runEnv(t, o, installArgs("--cli", "kimi")...); r.exit != 0 {
		t.Fatalf("install exit %d: %s", r.exit, r.stderr)
	}

	rewriteKimiConfig(t, path)

	r := runEnv(t, o, "events", "status", "--json")
	if r.exit != 0 {
		t.Fatalf("status after a rewrite exit = %d, want 0: %s%s", r.exit, r.stdout, r.stderr)
	}
	var current bool
	for _, row := range eventsRows(t, r) {
		if row["cli"] == "kimi" && row["tool"] == "hexokit" && row["current"] == true {
			current = true
		}
	}
	if !current {
		t.Errorf("a rewritten file's entries must be current: %v", eventsRows(t, r))
	}

	// Re-install over the rewritten file: exactly one copy of each hook.
	r = runEnv(t, o, installArgs("--cli", "kimi", "--json")...)
	if r.exit != 0 {
		t.Fatalf("re-install exit %d: %s", r.exit, r.stderr)
	}
	body := readFile(t, path)
	if got := strings.Count(body, "gig-events:hexokit"); got != 13 {
		t.Errorf("hexokit appears %d times after re-install, want 13:\n%s", got, body)
	}
	if got := strings.Count(body, "# >>> gig events: hexokit >>>"); got != 1 {
		t.Errorf("begin marker appears %d times, want 1", got)
	}
	if !strings.Contains(body, "echo mine") {
		t.Error("re-install lost the person's hook")
	}

	// rm removes every owned table and keeps the person's content.
	r = runEnv(t, o, "events", "rm", "--by", "hexokit", "--cli", "kimi", "--json")
	if r.exit != 0 {
		t.Fatalf("rm exit %d: %s", r.exit, r.stderr)
	}
	m := eventsJSON(t, r)
	if got := m["clis"].([]any)[0].(map[string]any)["removed"]; got != float64(13) {
		t.Errorf("removed = %v, want 13", got)
	}
	body = readFile(t, path)
	if strings.Contains(body, "gig-events:hexokit") {
		t.Errorf("rm left a hexokit hook:\n%s", body)
	}
	if !strings.Contains(body, "echo mine") || !strings.Contains(body, "default_model") {
		t.Errorf("rm lost the person's content:\n%s", body)
	}
}

// rewriteKimiConfig simulates kimi-code saving its config: every comment line is
// dropped and the [[hooks]] tables are moved just below the top-level keys, in
// reverse order.
func rewriteKimiConfig(t *testing.T, path string) {
	t.Helper()
	lines := strings.Split(readFile(t, path), "\n")
	var top, cur []string
	var blocks [][]string
	inBlock := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			continue // kimi drops comments
		}
		if strings.HasPrefix(trimmed, "[[hooks]]") {
			if inBlock {
				blocks = append(blocks, cur)
			}
			inBlock, cur = true, []string{line}
			continue
		}
		if inBlock && strings.HasPrefix(trimmed, "[") {
			blocks = append(blocks, cur)
			inBlock, cur = false, nil
			top = append(top, line)
			continue
		}
		if inBlock {
			cur = append(cur, line)
		} else {
			top = append(top, line)
		}
	}
	if inBlock {
		blocks = append(blocks, cur)
	}
	out := top
	for i := len(blocks) - 1; i >= 0; i-- {
		out = append(out, blocks[i]...)
	}
	if err := os.WriteFile(path, []byte(strings.Join(out, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestEventsKimi_TwoToolsAndMalformedBlock(t *testing.T) {
	f, o := eventsRig(t, "kimi")
	path := writeFile(t, kimiConfig(f.home), "x = 1\n")
	for _, tool := range []string{"hexokit", "fab"} {
		if r := runEnv(t, o, "events", "install", "--by", tool, "--cli", "kimi", "--", "/bin/sh", "-c", "true", "{moment}"); r.exit != 0 {
			t.Fatal(r.stderr)
		}
	}
	body, _ := os.ReadFile(path)
	if !strings.Contains(string(body), "# >>> gig events: hexokit >>>") || !strings.Contains(string(body), "# >>> gig events: fab >>>") {
		t.Error("both tools' blocks must coexist")
	}
	if r := runEnv(t, o, "events", "rm", "--by", "fab", "--cli", "kimi"); r.exit != 0 {
		t.Fatal(r.stderr)
	}
	body, _ = os.ReadFile(path)
	if strings.Contains(string(body), "gig events: fab") || !strings.Contains(string(body), "gig events: hexokit") {
		t.Error("rm of fab must remove only fab's block")
	}

	// A begin without an end is only a label now: install processes the file by
	// content and writes one fresh block.
	broken := "# >>> gig events: hexokit >>>\n[[hooks]]\n"
	writeFile(t, kimiConfig(f.home), broken)
	r := runEnv(t, o, installArgs("--cli", "kimi")...)
	if r.exit != 0 {
		t.Fatalf("an unpaired marker must not refuse the file, exit = %d: %s", r.exit, r.stderr)
	}
	after, _ := os.ReadFile(kimiConfig(f.home))
	if got := strings.Count(string(after), "# >>> gig events: hexokit >>>"); got != 1 {
		t.Errorf("install wrote %d begin markers, want 1:\n%s", got, after)
	}
}
