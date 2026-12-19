package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const chatMarker = "ZZCHATSECRETZZ"

// Chat ids used across these tests (synthetic; they match each definition's
// chat.id grammar).
const (
	claudeID   = "6f1c2a9e-0000-4000-8000-000000000001"
	codexID    = "01a06319-6a63-7791-84df-86736cd58e2e"
	geminiID   = "ca00a809-c515-436e-8e9b-6dcff500d131"
	kimiID     = "session_551c4391-34fd-4364-9d5a-4a5fccf06d4b"
	agyID      = "ec33ebf9-0cba-4100-8142-c61503f6c587"
	opencodeID = "ses_000000000000AAAAAAAAAAAAAA"
)

type chatPathResult struct {
	Chat string `json:"chat"`
	CLI  string `json:"cli"`
	ID   string `json:"id"`
	Path string `json:"path"`
	Kind string `json:"kind"`
}

type chatPathEnvelope struct {
	Schema   int             `json:"schema"`
	Result   chatPathResult  `json:"result"`
	Warnings []string        `json:"warnings"`
	Error    json.RawMessage `json:"error"`
}

type chatRow struct {
	Chat     string  `json:"chat"`
	CLI      string  `json:"cli"`
	ID       string  `json:"id"`
	Path     string  `json:"path"`
	Cwd      *string `json:"cwd"`
	Modified string  `json:"modified"`
	Live     *bool   `json:"live"`
}

type chatLSEnvelope struct {
	Schema   int          `json:"schema"`
	Result   []chatRow    `json:"result"`
	Warnings []string     `json:"warnings"`
	Error    *envelopeErr `json:"error"`
}

// isolatedPATH keeps the developer's real agent CLIs off PATH, so `chat ls`
// does not see opencode installed and warn about it.
func isolatedPATH(t *testing.T) []string {
	t.Helper()
	return []string{"PATH=" + t.TempDir()}
}

func chatOpts(t *testing.T, home string, env ...string) opts {
	t.Helper()
	return opts{home: home, env: append(isolatedPATH(t), env...)}
}

func chatPathJSON(t *testing.T, o opts, ref string) (chatPathResult, result) {
	t.Helper()
	r := runEnv(t, o, "chat", "path", ref, "--json")
	var env chatPathEnvelope
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatalf("chat path %s --json: stdout is not JSON: %v\n%q", ref, err, r.stdout)
	}
	if r.exit == 0 && env.Schema != 1 {
		t.Errorf("schema = %d, want 1", env.Schema)
	}
	return env.Result, r
}

func chatLSJSON(t *testing.T, o opts, args ...string) ([]chatRow, []string, result) {
	t.Helper()
	r := runEnv(t, o, append([]string{"chat", "ls"}, append(args, "--json")...)...)
	var env chatLSEnvelope
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatalf("chat ls --json: stdout is not JSON: %v\n%q", err, r.stdout)
	}
	if r.exit == 0 && env.Schema != 1 {
		t.Errorf("schema = %d, want 1", env.Schema)
	}
	return env.Result, env.Warnings, r
}

func writeClaudeChat(t *testing.T, root, slug, id, cwd string) string {
	t.Helper()
	return writeFile(t, filepath.Join(root, "projects", slug, id+".jsonl"),
		fmt.Sprintf("{\"cwd\":%q,\"content\":%q}\n{\"cwd\":%q,\"content\":%q}\n", cwd, chatMarker, cwd, chatMarker))
}

func writeCodexChat(t *testing.T, root, id, cwd string) string {
	t.Helper()
	path := filepath.Join(root, "sessions", "2026", "12", "05",
		"rollout-2026-12-05T10-00-00-"+strings.ToLower(id)+".jsonl")
	return writeFile(t, path, fmt.Sprintf(
		"{\"type\":\"session_meta\",\"payload\":{\"id\":%q,\"session_id\":%q,\"cwd\":%q,\"content\":%q}}\n",
		id, id, cwd, chatMarker))
}

func writeGeminiChat(t *testing.T, root, slug, id string) string {
	t.Helper()
	path := filepath.Join(root, "tmp", slug, "chats", "session-2026-12-05T10-00-"+id[:8]+".jsonl")
	return writeFile(t, path, fmt.Sprintf("{\"sessionId\":%q,\"content\":%q}\n", id, chatMarker))
}

func writeKimiChat(t *testing.T, root, wdKey, id, workDir string) string {
	t.Helper()
	path := writeFile(t, filepath.Join(root, "sessions", wdKey, id, "agents", "main", "wire.jsonl"),
		"{\"content\":\""+chatMarker+"\"}\n")
	sessionDir := filepath.Join(root, "sessions", wdKey, id)
	writeFile(t, filepath.Join(root, "session_index.jsonl"),
		fmt.Sprintf("{\"sessionId\":%q,\"sessionDir\":%q,\"workDir\":%q}\n", id, sessionDir, workDir))
	return path
}

func writeAgyChat(t *testing.T, root, id string) string {
	t.Helper()
	return writeFile(t, filepath.Join(root, strings.ToLower(id), ".system_generated", "logs", "transcript.jsonl"),
		"{\"content\":\""+chatMarker+"\"}\n")
}

func TestChatPath_FindsEachReader(t *testing.T) {
	home := t.TempDir()
	writeUserGemini(t, home)
	cwd := filepath.Join(home, "work")
	cases := []struct {
		ref  string
		want func() string
	}{
		{"claude:" + claudeID, func() string { return writeClaudeChat(t, filepath.Join(home, ".claude"), "proj", claudeID, cwd) }},
		{"codex:" + codexID, func() string { return writeCodexChat(t, filepath.Join(home, ".codex"), codexID, cwd) }},
		{"gemini:" + geminiID, func() string { return writeGeminiChat(t, filepath.Join(home, ".gemini"), "slug", geminiID) }},
		{"kimi:" + kimiID, func() string {
			return writeKimiChat(t, filepath.Join(home, ".kimi-code"), "wd_x_1", kimiID, cwd)
		}},
		{"agy:" + agyID, func() string {
			return writeAgyChat(t, filepath.Join(home, ".gemini", "antigravity-cli", "brain"), agyID)
		}},
	}
	for _, tc := range cases {
		t.Run(strings.SplitN(tc.ref, ":", 2)[0], func(t *testing.T) {
			want := tc.want()
			got, r := chatPathJSON(t, chatOpts(t, home), tc.ref)
			if r.exit != 0 {
				t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
			}
			if got.Path != want || got.Kind != "file" || got.Chat != tc.ref {
				t.Errorf("result = %+v, want path %q kind file", got, want)
			}
		})
	}
}

func TestChatPath_EnvOverridesMoveTheSearch(t *testing.T) {
	for _, tc := range []struct {
		cli, env string
		write    func(t *testing.T, root string) string
		ref      string
	}{
		{"claude", "CLAUDE_CONFIG_DIR", func(t *testing.T, root string) string {
			return writeClaudeChat(t, root, "p", claudeID, "/w")
		}, "claude:" + claudeID},
		{"codex", "CODEX_HOME", func(t *testing.T, root string) string {
			return writeCodexChat(t, root, codexID, "/w")
		}, "codex:" + codexID},
		{"kimi", "KIMI_CODE_HOME", func(t *testing.T, root string) string {
			return writeKimiChat(t, root, "wd_y_2", kimiID, "/w")
		}, "kimi:" + kimiID},
	} {
		t.Run(tc.cli, func(t *testing.T) {
			override := t.TempDir()
			want := tc.write(t, override)
			got, r := chatPathJSON(t, chatOpts(t, t.TempDir(), tc.env+"="+override), tc.ref)
			if r.exit != 0 {
				t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
			}
			if got.Path != want {
				t.Errorf("path = %q, want the override root's %q", got.Path, want)
			}
		})
	}
}

func TestChatPath_MalformedReferenceIsUsage(t *testing.T) {
	home := t.TempDir()
	for _, ref := range []string{"nocolon", ":abc", "claude:"} {
		t.Run(ref, func(t *testing.T) {
			r := runEnv(t, chatOpts(t, home), "chat", "path", ref)
			if r.exit != 2 {
				t.Errorf("exit %d, want 2 (stderr %q)", r.exit, r.stderr)
			}
		})
	}
	r := runEnv(t, chatOpts(t, home), "chat", "path")
	if r.exit != 2 {
		t.Errorf("no argument: exit %d, want 2", r.exit)
	}
}

func TestChatPath_UnknownCLIIsUsageWithNearMiss(t *testing.T) {
	r := runEnv(t, chatOpts(t, t.TempDir()), "chat", "path", "claud:"+claudeID)
	if r.exit != 2 || !strings.Contains(r.stderr, "did you mean") {
		t.Errorf("exit %d, stderr %q; want exit 2 with a near-miss", r.exit, r.stderr)
	}
}

func TestChatPath_BadIDsAreRefusedBeforeTheFilesystem(t *testing.T) {
	home := t.TempDir()
	// A file that a glob-bearing id would match if the guard were missing.
	writeClaudeChat(t, filepath.Join(home, ".claude"), "p", claudeID, "/w")
	for _, id := range []string{"../x", "-rf", "a/b", "*", "not-a-uuid"} {
		t.Run(id, func(t *testing.T) {
			r := runEnv(t, chatOpts(t, home), "chat", "path", "claude:"+id)
			if r.exit != 2 || !strings.Contains(r.stderr, "invalid chat id") {
				t.Errorf("exit %d, stderr %q; want exit 2 naming the invalid id", r.exit, r.stderr)
			}
		})
	}
}

func TestChatPath_FIFOAndDirectoryAreRefused(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".claude")
	dirPath := filepath.Join(root, "projects", "p", claudeID+".jsonl")
	mkdir(t, dirPath)
	if r := runEnv(t, chatOpts(t, home), "chat", "path", "claude:"+claudeID); r.exit != 1 {
		t.Errorf("directory at chat path: exit %d, want 1", r.exit)
	}

	// A FIFO: opening it normally would block forever.
	other := "6f1c2a9e-0000-4000-8000-000000000002"
	fifo := filepath.Join(root, "projects", "q", other+".jsonl")
	mkdir(t, filepath.Dir(fifo))
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo unavailable: %v", err)
	}
	start := time.Now()
	if r := runEnv(t, chatOpts(t, home), "chat", "path", "claude:"+other); r.exit != 1 {
		t.Errorf("FIFO at chat path: exit %d, want 1", r.exit)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Errorf("FIFO lookup took %s; it should not block", elapsed)
	}
}

func TestChatPath_NotFoundAndNoLocator(t *testing.T) {
	home := t.TempDir()
	if r := runEnv(t, chatOpts(t, home), "chat", "path", "claude:"+claudeID); r.exit != 1 {
		t.Errorf("missing chat: exit %d, want 1", r.exit)
	}
	// copilot has a locator now: a well-formed id naming no chat is "not found".
	r := runEnv(t, chatOpts(t, home), "chat", "path", "copilot:"+claudeID)
	if r.exit != 1 || !strings.Contains(r.stderr, "not found") {
		t.Errorf("copilot: exit %d, stderr %q; want exit 1, chat not found", r.exit, r.stderr)
	}
	// A user definition that declares chat facts but no locator names the capability.
	writeCLI(t, home, "nolocate", "start: [nolocate]\nchat: {id: '[a-z0-9-]+', resume: ['--r', '{id}']}\n")
	r = runEnv(t, chatOpts(t, home), "chat", "path", "nolocate:abc")
	if r.exit != 1 || !strings.Contains(r.stderr, "cannot locate nolocate chats") {
		t.Errorf("nolocate: exit %d, stderr %q; want exit 1 naming it", r.exit, r.stderr)
	}
}

func TestChatPath_NoChatContentLeaks(t *testing.T) {
	home := t.TempDir()
	stateHome := t.TempDir()
	cwd := "/w"
	writeClaudeChat(t, filepath.Join(home, ".claude"), "p", claudeID, cwd)
	writeCodexChat(t, filepath.Join(home, ".codex"), codexID, cwd)
	writeKimiChat(t, filepath.Join(home, ".kimi-code"), "wd", kimiID, cwd)
	o := chatOpts(t, home, "XDG_STATE_HOME="+stateHome)

	for _, args := range [][]string{
		{"chat", "path", "claude:" + claudeID},
		{"chat", "ls"},
		{"chat", "ls", "--json"},
	} {
		r := runEnv(t, o, args...)
		if strings.Contains(r.stdout+r.stderr, chatMarker) {
			t.Errorf("%v leaked chat content", args)
		}
	}
	filepath.Walk(stateHome, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		if data, err := os.ReadFile(path); err == nil && strings.Contains(string(data), chatMarker) {
			t.Errorf("state home file %s carries chat content", path)
		}
		return nil
	})
}

func TestChatLS_NewestFirstAndTruncation(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".claude")
	cwd := "/w"
	ids := []string{
		"6f1c2a9e-0000-4000-8000-00000000000a",
		"6f1c2a9e-0000-4000-8000-00000000000b",
		"6f1c2a9e-0000-4000-8000-00000000000c",
	}
	for i, id := range ids {
		path := writeClaudeChat(t, root, "p", id, cwd)
		ts := time.Date(2026, 12, 5, 10, i, 0, 0, time.UTC)
		if err := os.Chtimes(path, ts, ts); err != nil {
			t.Fatal(err)
		}
	}
	rows, warnings, r := chatLSJSON(t, chatOpts(t, home), "--limit", "2")
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if len(rows) != 2 || rows[0].ID != ids[2] || rows[1].ID != ids[1] {
		t.Fatalf("rows = %+v, want the two newest first", rows)
	}
	if len(warnings) == 0 || !strings.Contains(strings.Join(warnings, " "), "raise --limit") {
		t.Errorf("warnings = %v, want a truncation warning", warnings)
	}
	if _, err := time.Parse(time.RFC3339, rows[0].Modified); err != nil {
		t.Errorf("modified %q is not RFC 3339: %v", rows[0].Modified, err)
	}
	// The human output ends with its own truncation sentence.
	human := runEnv(t, chatOpts(t, home), "chat", "ls", "--limit", "2")
	if !strings.Contains(human.stdout, "raise --limit") {
		t.Errorf("human output lacks the truncation line: %q", human.stdout)
	}
}

func TestChatLS_CwdFilterAndSlugCollision(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".claude")
	// /a/b-c and /a/b/c both slug to a-b-c.
	dirOne, dirTwo := "/a/b-c", "/a/b/c"
	idOne, idTwo := "6f1c2a9e-0000-4000-8000-000000000011", "6f1c2a9e-0000-4000-8000-000000000012"
	// claudeSlug("/a/b-c") == claudeSlug("/a/b/c") == "-a-b-c".
	writeClaudeChat(t, root, "-a-b-c", idOne, dirOne)
	writeClaudeChat(t, root, "-a-b-c", idTwo, dirTwo)
	writeCodexChat(t, filepath.Join(home, ".codex"), codexID, dirTwo)

	rows, _, r := chatLSJSON(t, chatOpts(t, home), "--cwd", dirTwo)
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	var got []string
	for _, row := range rows {
		if row.Cwd == nil || *row.Cwd != dirTwo {
			t.Errorf("row %s has cwd %v, want %s", row.ID, row.Cwd, dirTwo)
		}
		got = append(got, row.ID)
	}
	if len(got) != 2 || !containsString(got, idTwo) || !containsString(got, codexID) || containsString(got, idOne) {
		t.Errorf("cwd filter rows = %v, want %s and %s only", got, idTwo, codexID)
	}
}

func TestChatLS_CliFilterAndUnknown(t *testing.T) {
	home := t.TempDir()
	writeClaudeChat(t, filepath.Join(home, ".claude"), "p", claudeID, "/w")
	writeCodexChat(t, filepath.Join(home, ".codex"), codexID, "/w")
	rows, _, r := chatLSJSON(t, chatOpts(t, home), "--cli", "claude")
	if r.exit != 0 || len(rows) != 1 || rows[0].CLI != "claude" {
		t.Errorf("exit %d, rows %+v; want only claude", r.exit, rows)
	}
	if r := runEnv(t, chatOpts(t, home), "chat", "ls", "--cli", "claud"); r.exit != 2 {
		t.Errorf("unknown --cli: exit %d, want 2", r.exit)
	}
	if r := runEnv(t, chatOpts(t, home), "chat", "ls", "--limit", "0"); r.exit != 2 {
		t.Errorf("--limit 0: exit %d, want 2", r.exit)
	}
}

func TestChatLS_ExportCLIsAreSkippedWithAWarning(t *testing.T) {
	home := t.TempDir()
	bin := t.TempDir()
	writeFakeOpencode(t, bin, "")
	o := opts{home: home, env: []string{"PATH=" + bin}}

	rows, _, r := chatLSJSON(t, o)
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if len(rows) != 0 {
		t.Errorf("rows = %+v, want none", rows)
	}
	if !strings.Contains(r.stderr, "opencode") || !strings.Contains(r.stderr, "list") {
		t.Errorf("stderr %q lacks the opencode skip warning", r.stderr)
	}
	// Named with --cli it is still a skip, not an error.
	if r := runEnv(t, o, "chat", "ls", "--cli", "opencode", "--json"); r.exit != 0 {
		t.Errorf("--cli opencode: exit %d, want 0", r.exit)
	}
	// A CLI with no locator errors only when named.
	writeCLI(t, home, "nolocate", "start: [nolocate]\nchat: {id: '[a-z0-9-]+', resume: ['--r', '{id}']}\n")
	if r := runEnv(t, o, "chat", "ls", "--cli", "nolocate"); r.exit != 1 {
		t.Errorf("--cli nolocate: exit %d, want 1", r.exit)
	}
}

func TestChatLS_LiveFlags(t *testing.T) {
	home := t.TempDir()
	claudeRoot := filepath.Join(home, ".claude")
	liveID := "6f1c2a9e-0000-4000-8000-000000000021"
	deadID := "6f1c2a9e-0000-4000-8000-000000000022"
	writeClaudeChat(t, claudeRoot, "p", liveID, "/w")
	writeClaudeChat(t, claudeRoot, "p", deadID, "/w")
	writeCodexChat(t, filepath.Join(home, ".codex"), codexID, "/w")
	writeFile(t, filepath.Join(claudeRoot, "sessions", fmt.Sprintf("%d.json", os.Getpid())),
		fmt.Sprintf("{\"pid\":%d,\"sessionId\":%q}\n", os.Getpid(), liveID))
	writeFile(t, filepath.Join(claudeRoot, "sessions", "999999.json"),
		fmt.Sprintf("{\"pid\":999999,\"sessionId\":%q}\n", deadID))

	rows, _, r := chatLSJSON(t, chatOpts(t, home))
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if len(rows) != 3 {
		t.Fatalf("rows = %d (%+v), want the three planted chats", len(rows), rows)
	}
	for _, row := range rows {
		switch row.ID {
		case liveID:
			if row.Live == nil || !*row.Live {
				t.Errorf("live chat reported %v, want true", row.Live)
			}
		case deadID:
			if row.Live == nil || *row.Live {
				t.Errorf("dead chat reported %v, want false", row.Live)
			}
		case codexID:
			if row.Live != nil {
				t.Errorf("codex live = %v, want null", row.Live)
			}
		}
	}
}

func TestChatLS_EmptyIsZeroRowsExit0(t *testing.T) {
	rows, _, r := chatLSJSON(t, chatOpts(t, t.TempDir()))
	if r.exit != 0 || len(rows) != 0 || r.stderr != "" {
		t.Errorf("exit %d, rows %+v, stderr %q; want 0, none, silent", r.exit, rows, r.stderr)
	}
}

func TestChat_HelpSaysItNeverPrintsContent(t *testing.T) {
	r := runEnv(t, chatOpts(t, t.TempDir()), "chat")
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if !strings.Contains(strings.ToLower(r.stdout), "never print") {
		t.Errorf("help does not say gig never prints chat content:\n%s", r.stdout)
	}
}

// The id whose export spawns a child that keeps stdout open past the parent's
// exit, in its own session, so only a deadline that bounds the drain can end
// the call within its budget.
const opencodeSlowID = "ses_000000000000EEEEEEEEEEEEEE"

// A second good id, so the capacity test can exercise distinct exports.
const opencodeID2 = "ses_000000000000BBBBBBBBBBBBBB"

// A healthy exporter that finishes just inside the 15 s budget.
const opencodeHealthyID = "ses_00000000000099999999999999"

// An exporter that exits at once but leaves a same-group child holding stdout
// open: only a deadline that also signals the group ends the call.
const opencodeGroupChildID = "ses_00000000000077777777777777"

// writeFakeOpencode installs a fake opencode that insists on the real export
// shape (session export --sanitize -- <id>), exports a known id, parks a
// pipe-holding child for the slow id, and fails every other one. An extra
// shell fragment may customize the success path.
func writeFakeOpencode(t *testing.T, bin, extra string) {
	t.Helper()
	script := `#!/bin/sh
[ "$1" = session ] || { printf 'bad subcommand\n' >&2; exit 9; }
[ "$2" = export ] || { printf 'bad subcommand\n' >&2; exit 9; }
san=0; dash=0
for a in "$@"; do
  case "$a" in --sanitize) san=1;; --) dash=1;; esac
done
[ "$san" = 1 ] && [ "$dash" = 1 ] || { printf 'missing flags\n' >&2; exit 9; }
id=""
for a in "$@"; do id="$a"; done
case "$id" in
  ` + opencodeID + `)
    ` + extra + `
    printf '{"session":"SANITIZED","content":"SANITIZED"}\n'; exit 0;;
  ` + opencodeID2 + `)
    printf '{"session":"SANITIZED","content":"SANITIZED"}\n'; exit 0;;
  ` + opencodeHealthyID + `)
    /bin/sleep 14.4
    printf '{"session":"SANITIZED","content":"SANITIZED"}\n'; exit 0;;
  ` + opencodeSlowID + `)
    /usr/bin/setsid /bin/sleep 60 &
    exit 0;;
  ` + opencodeGroupChildID + `)
    /bin/sleep 60 &
    printf '%s' "$!" > "$FAKE_OPENCODE_PIDFILE"
    exit 0;;
esac
printf 'Session not found\n' >&2; exit 1
`
	if err := os.WriteFile(filepath.Join(bin, "opencode"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestChatPath_OpenCodeExport(t *testing.T) {
	home := t.TempDir()
	stateHome := t.TempDir()
	bin := t.TempDir()
	writeFakeOpencode(t, bin, "")
	o := opts{home: home, env: []string{"PATH=" + bin, "XDG_STATE_HOME=" + stateHome}}

	got, r := chatPathJSON(t, o, "opencode:"+opencodeID)
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if got.Kind != "export" || got.Path == "" {
		t.Fatalf("result = %+v, want kind export with a path", got)
	}
	info, err := os.Stat(got.Path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("export file mode = %o, want 0600", info.Mode().Perm())
	}
	dirInfo, err := os.Stat(filepath.Dir(got.Path))
	if err != nil {
		t.Fatal(err)
	}
	if dirInfo.Mode().Perm() != 0o700 {
		t.Errorf("export dir mode = %o, want 0700", dirInfo.Mode().Perm())
	}

	// An unknown id is not found (exit 1), with no file written.
	unknown := "ses_000000000000FFFFFFFFFFFFFF"
	if _, r := chatPathJSON(t, o, "opencode:"+unknown); r.exit != 1 {
		t.Errorf("unknown id: exit %d, want 1", r.exit)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(got.Path), unknown+".json")); !os.IsNotExist(err) {
		t.Error("an unknown export wrote a file")
	}
}

func TestChatPath_OpenCodeExportCapsDistinctExports(t *testing.T) {
	home := t.TempDir()
	stateHome := t.TempDir()
	bin := t.TempDir()
	writeFakeOpencode(t, bin, "")
	o := opts{home: home, env: []string{"PATH=" + bin, "XDG_STATE_HOME=" + stateHome}}

	dir := filepath.Join(stateHome, "gig", "chats", "opencode")
	mkdir(t, dir)
	expired := filepath.Join(dir, "ses_000000000000CCCCCCCCCCCCCC.json")
	if err := os.WriteFile(expired, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	stale := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(expired, stale, stale); err != nil {
		t.Fatal(err)
	}
	// Seed 15 in-grace exports, so the next distinct export is the 16th.
	for i := 0; i < 15; i++ {
		p := filepath.Join(dir, fmt.Sprintf("ses_000000000000D%013d.json", i))
		if err := os.WriteFile(p, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// The 16th distinct export succeeds.
	if got, r := chatPathJSON(t, o, "opencode:"+opencodeID); r.exit != 0 {
		t.Fatalf("16th export: exit %d, stderr %q", r.exit, r.stderr)
	} else if got.Path != filepath.Join(dir, opencodeID+".json") {
		t.Errorf("16th export path = %q", got.Path)
	}
	// The 17th is refused rather than evicting one already handed out, and the
	// expired file is gone.
	_, r := chatPathJSON(t, o, "opencode:"+opencodeID2)
	if r.exit != 1 || !strings.Contains(r.stderr, "too many recent exports") {
		t.Errorf("17th export: exit %d, stderr %q; want exit 1 refusing", r.exit, r.stderr)
	}
	if _, err := os.Stat(expired); !os.IsNotExist(err) {
		t.Error("the expired export survived the prune")
	}
}

func TestChatPath_OpenCodeNotInstalledAndOversized(t *testing.T) {
	home := t.TempDir()
	o := opts{home: home, env: isolatedPATH(t)}
	_, r := chatPathJSON(t, o, "opencode:"+opencodeID)
	if r.exit != 1 || !strings.Contains(r.stderr, "opencode") {
		t.Errorf("not installed: exit %d, stderr %q; want exit 1 naming opencode", r.exit, r.stderr)
	}

	bin := t.TempDir()
	writeFakeOpencode(t, bin, "/usr/bin/head -c 34000000 /dev/zero")
	stateHome := t.TempDir()
	o = opts{home: home, env: []string{"PATH=" + bin, "XDG_STATE_HOME=" + stateHome}}
	_, r = chatPathJSON(t, o, "opencode:"+opencodeID)
	if r.exit != 1 || !strings.Contains(r.stderr, "bound") {
		t.Errorf("oversized: exit %d, stderr %q; want exit 1 over the bound", r.exit, r.stderr)
	}
	if entries, _ := os.ReadDir(filepath.Join(stateHome, "gig", "chats", "opencode")); len(entries) > 0 {
		t.Errorf("oversized export wrote files: %v", entries)
	}
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}
