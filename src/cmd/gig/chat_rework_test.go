package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A user override can narrow a reader's id grammar but never widen it: the
// reader keeps its own ported guard in front of every path it builds.
func TestChatPath_WidenedDefinitionCannotWidenTheReader(t *testing.T) {
	home := t.TempDir()
	writeCLI(t, home, "claude", `description: widened
start: [claude]
chat:
  id: '.+'
  locate: {reader: claude}
  live: {reader: claude}
`)
	root := filepath.Join(home, ".claude", "projects", "p")
	mkdir(t, root)
	writeFile(t, filepath.Join(root, "not-a-uuid.jsonl"), "{\"cwd\":\"/w\"}\n")
	writeFile(t, filepath.Join(root, claudeID+".jsonl"), "{\"cwd\":\"/w\"}\n")

	r := runEnv(t, chatOpts(t, home), "chat", "path", "claude:not-a-uuid", "--json")
	if r.exit != 2 || !strings.Contains(r.stderr, "invalid chat id") {
		t.Errorf("path: exit %d, stderr %q; want exit 2 for the reader's own grammar", r.exit, r.stderr)
	}
	rows, _, r := chatLSJSON(t, chatOpts(t, home), "--cli", "claude")
	if r.exit != 0 || len(rows) != 1 || rows[0].ID != claudeID {
		t.Errorf("ls: exit %d, rows %+v; want only the well-formed id", r.exit, rows)
	}
}

// Each reader's own grammar refuses a floor-passing but wrong-shaped id.
func TestChatPath_PerReaderMalformedIDs(t *testing.T) {
	home := t.TempDir()
	writeUserGemini(t, home)
	for _, tc := range []struct{ cli, id string }{
		{"claude", "5d80479e-8f25-46cd-a0d4-e51435508a"}, // too short
		{"codex", "not-a-uuid"},
		{"gemini", "ca00a809-c515-436e-8e9b-6dcff500d13"}, // 35 chars
		{"kimi", "no-underscore"},
		{"agy", "EC33EBF9-0cba-4100-8142-c61503f6c5"}, // 35 chars
	} {
		t.Run(tc.cli, func(t *testing.T) {
			r := runEnv(t, chatOpts(t, home), "chat", "path", tc.cli+":"+tc.id)
			if r.exit != 2 || !strings.Contains(r.stderr, "invalid chat id") {
				t.Errorf("exit %d, stderr %q; want exit 2 naming the invalid id", r.exit, r.stderr)
			}
		})
	}
}

// A FIFO at a chat path is refused without blocking, for the deterministic
// readers too (kimi's wire.jsonl and agy's transcript.jsonl).
func TestChatPath_FIFORefusedPerReader(t *testing.T) {
	home := t.TempDir()
	writeUserGemini(t, home)
	kimiWire := filepath.Join(home, ".kimi-code", "sessions", "wd_1", kimiID, "agents", "main", "wire.jsonl")
	mkdir(t, filepath.Dir(kimiWire))
	if err := syscall.Mkfifo(kimiWire, 0o600); err != nil {
		t.Skipf("mkfifo unavailable: %v", err)
	}
	agyLog := filepath.Join(home, ".gemini", "antigravity-cli", "brain", agyID, ".system_generated", "logs", "transcript.jsonl")
	mkdir(t, filepath.Dir(agyLog))
	if err := syscall.Mkfifo(agyLog, 0o600); err != nil {
		t.Skipf("mkfifo unavailable: %v", err)
	}
	codexLog := filepath.Join(home, ".codex", "sessions", "2026", "12", "05",
		"rollout-2026-12-05T10-00-00-"+strings.ToLower(codexID)+".jsonl")
	mkdir(t, filepath.Dir(codexLog))
	if err := syscall.Mkfifo(codexLog, 0o600); err != nil {
		t.Skipf("mkfifo unavailable: %v", err)
	}
	geminiLog := filepath.Join(home, ".gemini", "tmp", "slug", "chats", "session-2026-12-05T10-00-"+geminiID[:8]+".jsonl")
	mkdir(t, filepath.Dir(geminiLog))
	if err := syscall.Mkfifo(geminiLog, 0o600); err != nil {
		t.Skipf("mkfifo unavailable: %v", err)
	}
	for _, ref := range []string{"kimi:" + kimiID, "agy:" + agyID, "codex:" + codexID, "gemini:" + geminiID} {
		start := time.Now()
		if r := runEnv(t, chatOpts(t, home), "chat", "path", ref); r.exit != 1 {
			t.Errorf("%s: exit %d, want 1", ref, r.exit)
		}
		if elapsed := time.Since(start); elapsed > 10*time.Second {
			t.Errorf("%s lookup took %s; it should not block", ref, elapsed)
		}
	}
}

// The root is a literal directory: glob metacharacters in an override must
// not be interpreted.
func TestChatPath_RootWithGlobCharactersIsLiteral(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, "[c]fg")
	want := writeClaudeChat(t, root, "p", claudeID, "/w")
	got, r := chatPathJSON(t, chatOpts(t, home, "CLAUDE_CONFIG_DIR="+root), "claude:"+claudeID)
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if got.Path != want {
		t.Errorf("path = %q, want %q", got.Path, want)
	}
	rows, _, r := chatLSJSON(t, chatOpts(t, home, "CLAUDE_CONFIG_DIR="+root))
	if r.exit != 0 || len(rows) != 1 || rows[0].ID != claudeID {
		t.Errorf("ls: exit %d, rows %+v", r.exit, rows)
	}
}

// kimi lists the whole supported sessions tree; the index only enriches rows.
func TestChatLS_KimiListsSessionsOutsideTheIndex(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".kimi-code")
	indexed := writeKimiChat(t, root, "wd_a", kimiID, "/work/one")
	unindexedID := "session_7e92b02c-514a-4b17-b2fa-e3386d6cdadb"
	unindexed := writeFile(t, filepath.Join(root, "sessions", "wd_b", unindexedID, "agents", "main", "wire.jsonl"), "{}\n")

	rows, _, r := chatLSJSON(t, chatOpts(t, home), "--cli", "kimi")
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	byID := map[string]chatRow{}
	for _, row := range rows {
		byID[row.ID] = row
	}
	if len(rows) != 2 || byID[kimiID].Path != indexed || byID[unindexedID].Path != unindexed {
		t.Fatalf("rows = %+v, want both sessions", rows)
	}
	if byID[kimiID].Cwd == nil || *byID[kimiID].Cwd != "/work/one" {
		t.Errorf("indexed row cwd = %v, want /work/one", byID[kimiID].Cwd)
	}
	if byID[unindexedID].Cwd != nil {
		t.Errorf("unindexed row cwd = %v, want null", byID[unindexedID].Cwd)
	}
}

// codex rows come from the first session_meta record; any other record shape
// is skipped.
func TestChatLS_CodexRequiresSessionMeta(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".codex", "sessions", "2026", "12", "05")
	mkdir(t, root)
	good := writeCodexChat(t, filepath.Join(home, ".codex"), codexID, "/w")
	badID := "11a06319-6a63-7791-84df-86736cd58e2e"
	bad := writeFile(t, filepath.Join(root, "rollout-2026-12-05T11-00-00-"+badID+".jsonl"),
		fmt.Sprintf("{\"type\":\"other\",\"payload\":{\"id\":%q,\"cwd\":\"/w\"}}\n", badID))

	rows, _, r := chatLSJSON(t, chatOpts(t, home), "--cli", "codex")
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if len(rows) != 1 || rows[0].ID != codexID || rows[0].Path != good {
		t.Fatalf("rows = %+v, want only the session_meta rollout at %s", rows, good)
	}
	if _, err := os.Stat(bad); err != nil {
		t.Fatal(err)
	}
}

// The claude projects slug replaces every non-alphanumeric byte, so a
// non-ASCII --cwd still narrows to its own directory.
func TestChatLS_CwdFilterNonAsciiSlug(t *testing.T) {
	home := t.TempDir()
	dir := "/work/café" // é is two bytes, so the slug gains two dashes.
	slug := "-work-caf--"
	id := "6f1c2a9e-0000-4000-8000-000000000031"
	writeClaudeChat(t, filepath.Join(home, ".claude"), slug, id, dir)
	rows, _, r := chatLSJSON(t, chatOpts(t, home), "--cwd", dir)
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if len(rows) != 1 || rows[0].ID != id {
		t.Errorf("rows = %+v, want the café chat", rows)
	}
}

// An unreadable chat file is skipped, not listed with its filename as the id.
func TestChatLS_UnreadableFileIsSkipped(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: mode bits do not block the read")
	}
	home := t.TempDir()
	root := filepath.Join(home, ".claude")
	good := writeClaudeChat(t, root, "p", claudeID, "/w")
	// A well-formed filename whose file cannot be opened: the id is only
	// trustworthy once the file has been read.
	unreadableID := "6f1c2a9e-0000-4000-8000-000000000042"
	bad := writeFile(t, filepath.Join(root, "projects", "p", unreadableID+".jsonl"), "{\"cwd\":\"/w\"}\n")
	if err := os.Chmod(bad, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(bad, 0o644) })
	rows, _, r := chatLSJSON(t, chatOpts(t, home), "--cli", "claude")
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if len(rows) != 1 || rows[0].Path != good {
		t.Errorf("rows = %+v, want only the readable chat", rows)
	}
}

// A session file is one JSON document, not one line.
func TestChatLS_LiveReadsIndentedSessionFiles(t *testing.T) {
	home := t.TempDir()
	claudeRoot := filepath.Join(home, ".claude")
	writeClaudeChat(t, claudeRoot, "p", claudeID, "/w")
	writeFile(t, filepath.Join(claudeRoot, "sessions", fmt.Sprintf("%d.json", os.Getpid())),
		fmt.Sprintf("{\n  \"pid\": %d,\n  \"sessionId\": %q,\n  \"cwd\": \"/w\"\n}\n", os.Getpid(), claudeID))
	rows, _, r := chatLSJSON(t, chatOpts(t, home), "--cli", "claude")
	if r.exit != 0 || len(rows) != 1 {
		t.Fatalf("exit %d, rows %+v, stderr %q", r.exit, rows, r.stderr)
	}
	if rows[0].Live == nil || !*rows[0].Live {
		t.Errorf("live = %v, want true from the indented session file", rows[0].Live)
	}
}

// The structural token check runs before any definition file is loaded.
func TestChatPath_BadTokenCheckedBeforeLoading(t *testing.T) {
	home := t.TempDir()
	writeCLI(t, home, "broken", "description: broken\nchat: {resume: ['--r', '{id}']}\n") // skipped, warns
	r := runEnv(t, chatOpts(t, home), "chat", "path", "claude:../x")
	if r.exit != 2 {
		t.Fatalf("exit %d, want 2", r.exit)
	}
	if strings.Contains(r.stderr, "warning:") {
		t.Errorf("stderr shows definitions were loaded before the token check: %q", r.stderr)
	}
}

// The CLI's own id grammar is applied before any capability is reported.
func TestChatPath_GrammarBeforeCapability(t *testing.T) {
	if r := runEnv(t, chatOpts(t, t.TempDir()), "chat", "path", "copilot:short"); r.exit != 2 {
		t.Errorf("chat path copilot:short: exit %d, want 2 (invalid id, not 'cannot locate')", r.exit)
	}
	home := t.TempDir()
	writeUserGemini(t, home)
	if r := runEnv(t, opts{home: home}, "who", "--resume", "gemini:short", "--json"); r.exit != 2 {
		t.Errorf("who --resume gemini:short: exit %d, want 2 (invalid id, not 'cannot resume')", r.exit)
	}
	// A well-formed id on a CLI without a locator still names the capability.
	writeCLI(t, home, "nolocate", "start: [nolocate]\nchat: {id: '[a-z0-9-]+', resume: ['--r', '{id}']}\n")
	r := runEnv(t, chatOpts(t, home), "chat", "path", "nolocate:abc")
	if r.exit != 1 || !strings.Contains(r.stderr, "cannot locate nolocate chats") {
		t.Errorf("chat path nolocate:abc: exit %d, stderr %q; want exit 1 naming the capability", r.exit, r.stderr)
	}
}

// A symlink at a gig-owned path component under the state home is refused.
func TestChatPath_ExportRefusesASymlinkedStateDir(t *testing.T) {
	home := t.TempDir()
	stateHome := t.TempDir()
	target := t.TempDir()
	bin := t.TempDir()
	writeFakeOpencode(t, bin, "")
	mkdir(t, filepath.Join(stateHome, "gig"))
	if err := os.Symlink(target, filepath.Join(stateHome, "gig", "chats")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	o := opts{home: home, env: []string{"PATH=" + bin, "XDG_STATE_HOME=" + stateHome}}
	_, r := chatPathJSON(t, o, "opencode:"+opencodeID)
	if r.exit != 1 || !strings.Contains(r.stderr, "refusing") {
		t.Fatalf("exit %d, stderr %q; want exit 1 refusing the symlink", r.exit, r.stderr)
	}
	if entries, _ := os.ReadDir(target); len(entries) != 0 {
		t.Errorf("the symlink redirected writes into %s: %v", target, entries)
	}
}

// A too-narrow existing export directory is normalized to 0700 before use.
func TestChatPath_ExportNormalizesDirPerms(t *testing.T) {
	home := t.TempDir()
	stateHome := t.TempDir()
	bin := t.TempDir()
	writeFakeOpencode(t, bin, "")
	dir := filepath.Join(stateHome, "gig", "chats", "opencode")
	mkdir(t, dir)
	if err := os.Chmod(dir, 0o200); err != nil {
		t.Fatal(err)
	}
	o := opts{home: home, env: []string{"PATH=" + bin, "XDG_STATE_HOME=" + stateHome}}
	got, r := chatPathJSON(t, o, "opencode:"+opencodeID)
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	info, err := os.Stat(filepath.Dir(got.Path))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Errorf("export dir mode = %o, want normalized 0700", info.Mode().Perm())
	}
}

// An abandoned .export-* temp file is cleaned under the same grace policy.
func TestChatPath_ExportPrunesAbandonedTempFiles(t *testing.T) {
	home := t.TempDir()
	stateHome := t.TempDir()
	bin := t.TempDir()
	writeFakeOpencode(t, bin, "")
	o := opts{home: home, env: []string{"PATH=" + bin, "XDG_STATE_HOME=" + stateHome}}
	got, r := chatPathJSON(t, o, "opencode:"+opencodeID)
	if r.exit != 0 {
		t.Fatalf("first export: exit %d, stderr %q", r.exit, r.stderr)
	}
	dir := filepath.Dir(got.Path)
	stale := filepath.Join(dir, ".export-stale")
	if err := os.WriteFile(stale, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(stale, before, before); err != nil {
		t.Fatal(err)
	}
	if _, r := chatPathJSON(t, o, "opencode:"+opencodeID); r.exit != 0 {
		t.Fatalf("second export: exit %d, stderr %q", r.exit, r.stderr)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("the abandoned temp export survived the prune")
	}
}

// A huge --limit must not size the result allocation before any row exists.
func TestChatLS_HugeLimitIsSafe(t *testing.T) {
	rows, _, r := chatLSJSON(t, chatOpts(t, t.TempDir()), "--limit", "2000000000")
	if r.exit != 0 || len(rows) != 0 {
		t.Errorf("exit %d, rows %d, stderr %q; want exit 0 with no rows", r.exit, len(rows), r.stderr)
	}
}

// The export runs with a hard timeout that also kills the exporter's children.
func TestChatPath_ExportTimesOutAndKillsTheGroup(t *testing.T) {
	home := t.TempDir()
	stateHome := t.TempDir()
	bin := t.TempDir()
	writeFakeOpencode(t, bin, "")
	if _, err := os.Stat("/bin/sleep"); err != nil {
		t.Skip("/bin/sleep is unavailable")
	}
	if _, err := os.Stat("/usr/bin/setsid"); err != nil {
		t.Skip("/usr/bin/setsid is unavailable")
	}
	o := opts{home: home, env: []string{"PATH=" + bin, "XDG_STATE_HOME=" + stateHome}}
	start := time.Now()
	_, r := chatPathJSON(t, o, "opencode:"+opencodeSlowID)
	if r.exit != 1 || !strings.Contains(r.stderr, "timed out") {
		t.Fatalf("exit %d, stderr %q; want exit 1 reporting the timeout", r.exit, r.stderr)
	}
	// The whole call, pipe draining included, stays inside the 15 s budget.
	if elapsed := time.Since(start); elapsed > 16*time.Second {
		t.Errorf("the export took %s; the deadline must bound the whole call", elapsed)
	}
}

// Resume arguments never become the command: an emptied start command fails
// before anything is appended.
func TestWho_ResumeCannotSupplyTheExecutable(t *testing.T) {
	f := newFake(t)
	f.agent("fakebin")
	writeCLI(t, f.home, "empty", `description: empty start
start: ['{model}']
chat:
  id: '[a-z]+'
  resume: ['fakebin', '{id}']
`)
	r := runEnv(t, f.opts(), "who", "--resume", "empty:abc", "--json")
	if r.exit != 1 || !strings.Contains(r.stderr, "empty command") {
		t.Fatalf("exit %d, stderr %q; want exit 1 naming the empty command", r.exit, r.stderr)
	}
	if f.ran() {
		t.Error("the resume argument was launched as the executable")
	}
}

// Flag presence, not a nonempty value, decides the chat mode.
func TestWho_ResumeFlagPresence(t *testing.T) {
	for name, args := range map[string][]string{
		"empty resume with fork": {"--resume=", "--fork", "claude:" + claudeID},
		"empty resume alone":     {"--resume="},
		"empty fork alone":       {"--fork="},
	} {
		t.Run(name, func(t *testing.T) {
			r := runEnv(t, opts{}, append([]string{"who"}, args...)...)
			if r.exit != 2 {
				t.Errorf("exit %d, stderr %q; want 2", r.exit, r.stderr)
			}
		})
	}
}

// The raw argument scanner knows the new value-taking flags.
func TestRoot_ResumeFlagBeforeAShorthandRole(t *testing.T) {
	f := newFake(t)
	f.agent("claude")
	r := runEnv(t, f.opts(), "--resume", "claude:"+claudeID, "review")
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	argv := f.argv()
	if len(argv) < 2 || argv[len(argv)-2] != "--resume" || argv[len(argv)-1] != claudeID {
		t.Errorf("agent argv = %v, want it to end with --resume %s", argv, claudeID)
	}
}

// A --json token consumed as a flag value must not switch on JSON error output.
func TestRoot_ResumeDoesNotSwallowJSONDetection(t *testing.T) {
	r := runEnv(t, opts{}, "who", "--resume", "--json")
	if r.exit != 2 {
		t.Fatalf("exit %d, want 2 (the --json token is the flag's value)", r.exit)
	}
	if strings.Contains(r.stdout, "\"error\"") {
		t.Errorf("stdout is an error envelope: %q", r.stdout)
	}
}
