package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type exportEnvelope struct {
	Schema int `json:"schema"`
	Result struct {
		ID         string  `json:"id"`
		Path       string  `json:"path"`
		Archive    *string `json:"archive"`
		Parent     *string `json:"parent"`
		TurnCount  int     `json:"turn_count"`
		Digest     string  `json:"digest"`
		Redacted   bool    `json:"redacted"`
		HasNative  bool    `json:"has_native"`
		HasSummary bool    `json:"has_summary"`
		ExportedAt string  `json:"exported_at"`
		Origin     struct {
			CLI   string `json:"cli"`
			ID    string `json:"id"`
			Cwd   string `json:"cwd"`
			Model string `json:"model"`
		} `json:"origin"`
	} `json:"result"`
	Warnings []string     `json:"warnings"`
	Error    *envelopeErr `json:"error"`
}

type importEnvelope struct {
	Schema int `json:"schema"`
	Result struct {
		Mode           string  `json:"mode"`
		CLI            string  `json:"cli"`
		ID             *string `json:"id"`
		Chat           *string `json:"chat"`
		Path           string  `json:"path"`
		FromExport     string  `json:"from_export"`
		Cwd            string  `json:"cwd"`
		TranscriptPath string  `json:"transcript_path"`
		SummaryPath    *string `json:"summary_path"`
		Prompt         *string `json:"prompt"`
	} `json:"result"`
	Warnings []string     `json:"warnings"`
	Error    *envelopeErr `json:"error"`
}

func setupRichClaudeChat(t *testing.T, home, id, cwd, secret string) string {
	t.Helper()
	path := filepath.Join(home, ".claude", "projects", "-repo", id+".jsonl")
	body := jsonl(t,
		rec{"type": "user", "uuid": "u1", "timestamp": "2026-12-15T10:00:00Z", "cwd": cwd, "isSidechain": false, "sessionId": id, "message": rec{"role": "user", "content": "Inspect config " + secret}},
		rec{"type": "assistant", "uuid": "a1", "timestamp": "2026-12-15T10:00:02Z", "cwd": cwd, "isSidechain": false, "sessionId": id, "message": rec{
			"role": "assistant", "model": "claude-opus-4-6",
			"content": []rec{
				{"type": "tool_use", "id": "call_1", "name": "Read", "input": rec{"file_path": cwd + "/config.yaml"}},
			},
		}},
		rec{"type": "user", "uuid": "u2", "timestamp": "2026-12-15T10:00:03Z", "cwd": cwd, "isSidechain": false, "sessionId": id, "message": rec{
			"role":    "user",
			"content": []rec{{"type": "tool_result", "tool_use_id": "call_1", "content": "port: 8080"}},
		}},
	)
	return writeFile(t, path, body)
}

func TestChatExportImport_EndToEndCrossMachineAndLifecycle(t *testing.T) {
	homeA := t.TempDir()
	stateA := filepath.Join(homeA, "state")
	repoA := filepath.Join(homeA, "repoA")
	mkdir(t, repoA)
	setupRichClaudeChat(t, homeA, claudeID, repoA, "ghp_1234567890abcdef1234567890abcdef1234")

	oA := chatOpts(t, homeA, "XDG_STATE_HOME="+stateA)
	tgz := filepath.Join(t.TempDir(), "handoff.tar.gz")

	// Export with summary from stdin, --redact, and --out tarball.
	oExp := oA
	oExp.stdin = "Completed initial config check."
	r := runEnv(t, oExp, "chat", "export", "claude:"+claudeID, "--summary", "-", "--redact", "--out", tgz, "--json")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("chat export: exit=%d stderr=%q stdout=%q", r.exit, r.stderr, r.stdout)
	}
	var expEnv exportEnvelope
	if err := json.Unmarshal([]byte(r.stdout), &expEnv); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, r.stdout)
	}
	res := expEnv.Result
	if expEnv.Schema != 1 || res.TurnCount != 3 || !res.Redacted || !res.HasNative || !res.HasSummary || res.Archive == nil {
		t.Fatalf("unexpected export result: %+v", expEnv)
	}

	// ls, show, render on machine A.
	lsR := runEnv(t, oA, "chat", "export", "ls", "--json")
	if lsR.exit != 0 || !strings.Contains(lsR.stdout, res.ID) {
		t.Fatalf("export ls: exit=%d stdout=%q stderr=%q", lsR.exit, lsR.stdout, lsR.stderr)
	}

	showR := runEnv(t, oA, "chat", "export", "show", res.ID, "--json")
	if showR.exit != 0 || !strings.Contains(showR.stdout, res.Digest) {
		t.Fatalf("export show: exit=%d stdout=%q stderr=%q", showR.exit, showR.stdout, showR.stderr)
	}
	if strings.Contains(showR.stdout, "Inspect config") || strings.Contains(showR.stdout, "port: 8080") {
		t.Errorf("export show leaked conversation text:\n%s", showR.stdout)
	}

	renderR := runEnv(t, oA, "chat", "export", "render", res.ID)
	if renderR.exit != 0 {
		t.Fatalf("export render: exit=%d stderr=%q", renderR.exit, renderR.stderr)
	}
	for _, want := range []string{"## Summary", "Completed initial config check.", "Tool Call: `Read`", "port: 8080", "[REDACTED]"} {
		if !strings.Contains(renderR.stdout, want) {
			t.Errorf("render missing %q:\n%s", want, renderR.stdout)
		}
	}
	if strings.Contains(renderR.stdout, "ghp_1234567890abcdef") {
		t.Errorf("render leaked unredacted secret:\n%s", renderR.stdout)
	}

	// Transfer tarball to machine B and import into codex (cross-CLI canonical) and kimi (prompt fallback).
	homeB := t.TempDir()
	stateB := filepath.Join(homeB, "state")
	repoB := filepath.Join(homeB, "repoB")
	mkdir(t, repoB)
	oB := chatOpts(t, homeB, "XDG_STATE_HOME="+stateB)

	impCodexR := runEnv(t, oB, "chat", "import", tgz, "--cli", "codex", "--cwd", repoB, "--json")
	if impCodexR.exit != 0 || impCodexR.stderr != "" {
		t.Fatalf("chat import codex: exit=%d stderr=%q stdout=%q", impCodexR.exit, impCodexR.stderr, impCodexR.stdout)
	}
	var impEnv importEnvelope
	if err := json.Unmarshal([]byte(impCodexR.stdout), &impEnv); err != nil {
		t.Fatal(err)
	}
	if impEnv.Result.Mode != "canonical" || impEnv.Result.Chat == nil || impEnv.Result.FromExport != res.ID {
		t.Fatalf("unexpected codex import: %+v", impEnv.Result)
	}

	// Imported chat is immediately locatable via `gig chat path`.
	pathRes, pathR := chatPathJSON(t, oB, *impEnv.Result.Chat)
	if pathR.exit != 0 || pathRes.Path != impEnv.Result.Path {
		t.Fatalf("chat path after import: exit=%d res=%+v stderr=%q", pathR.exit, pathRes, pathR.stderr)
	}

	// Re-exporting the imported codex chat preserves parent lineage.
	reExpR := runEnv(t, oB, "chat", "export", *impEnv.Result.Chat, "--json")
	if reExpR.exit != 0 {
		t.Fatalf("re-export failed: exit=%d stderr=%q", reExpR.exit, reExpR.stderr)
	}
	var reExpEnv exportEnvelope
	if err := json.Unmarshal([]byte(reExpR.stdout), &reExpEnv); err != nil {
		t.Fatal(err)
	}
	if reExpEnv.Result.Parent == nil || *reExpEnv.Result.Parent != res.ID {
		t.Errorf("re-export parent = %v, want %q", reExpEnv.Result.Parent, res.ID)
	}

	// Import into kimi -> prompt fallback.
	impKimiR := runEnv(t, oB, "chat", "import", res.ID, "--cli", "kimi", "--cwd", repoB, "--json")
	if impKimiR.exit != 0 {
		t.Fatalf("chat import kimi: exit=%d stderr=%q", impKimiR.exit, impKimiR.stderr)
	}
	var kimiEnv importEnvelope
	if err := json.Unmarshal([]byte(impKimiR.stdout), &kimiEnv); err != nil {
		t.Fatal(err)
	}
	if kimiEnv.Result.Mode != "prompt" || kimiEnv.Result.Chat != nil || kimiEnv.Result.Prompt == nil {
		t.Fatalf("unexpected kimi prompt result: %+v", kimiEnv.Result)
	}

	// Human modes + render --out + render --json.
	humanLS := runEnv(t, oA, "chat", "export", "ls")
	if humanLS.exit != 0 || !strings.Contains(humanLS.stdout, "ORIGIN") || !strings.Contains(humanLS.stdout, res.ID) {
		t.Errorf("human export ls: %+v", humanLS)
	}
	humanShow := runEnv(t, oA, "chat", "export", "show", res.ID)
	if humanShow.exit != 0 || !strings.Contains(humanShow.stdout, res.Digest) {
		t.Errorf("human export show: %+v", humanShow)
	}
	outMD := filepath.Join(t.TempDir(), "out.md")
	renderOutR := runEnv(t, oA, "chat", "export", "render", res.ID, "--out", outMD, "--json")
	if renderOutR.exit != 0 || !strings.Contains(renderOutR.stdout, outMD) {
		t.Errorf("render --out --json: %+v", renderOutR)
	}
	if !strings.Contains(readFile(t, outMD), "## Summary") {
		t.Errorf("rendered file missing summary: %s", readFile(t, outMD))
	}
	humanImport := runEnv(t, oB, "chat", "import", res.ID, "--cli", "claude", "--cwd", repoB)
	if humanImport.exit != 0 || !strings.Contains(humanImport.stdout, "claude:") || !strings.Contains(humanImport.stdout, "(native)") {
		t.Errorf("human import: %+v", humanImport)
	}

	// help-dump exposes export and import subcommands.
	dump := runEnv(t, oA, "help-dump")
	if dump.exit != 0 || !strings.Contains(dump.stdout, `"export"`) || !strings.Contains(dump.stdout, `"import"`) || !strings.Contains(dump.stdout, `"render"`) {
		t.Errorf("help-dump missing chat export/import: %s", dump.stdout)
	}

	// rm removes the snapshot and subsequent show exits 1.
	rmR := runEnv(t, oA, "chat", "export", "rm", res.ID, "--json")
	if rmR.exit != 0 {
		t.Fatalf("export rm: exit=%d stderr=%q", rmR.exit, rmR.stderr)
	}
	afterRm := runEnv(t, oA, "chat", "export", "show", res.ID)
	if afterRm.exit != 1 {
		t.Errorf("show after rm: exit=%d, want 1", afterRm.exit)
	}
}

func TestChatExportImport_ExitCodesAndCompletions(t *testing.T) {
	home := t.TempDir()
	state := filepath.Join(home, "state")
	o := chatOpts(t, home, "XDG_STATE_HOME="+state)

	// Usage errors (exit 2).
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"export no args", []string{"chat", "export"}},
		{"export bad ref", []string{"chat", "export", "nocolon"}},
		{"export ls limit 0", []string{"chat", "export", "ls", "--limit", "0"}},
		{"export show bad id", []string{"chat", "export", "show", "not-an-id"}},
		{"export rm bad id", []string{"chat", "export", "rm", "../bad"}},
		{"export render bad format", []string{"chat", "export", "render", "261215-abc123", "--format", "html"}},
		{"export empty summary", []string{"chat", "export", "claude:" + claudeID, "--summary", ""}},
		{"export empty out", []string{"chat", "export", "claude:" + claudeID, "--out", ""}},
		{"import missing cli", []string{"chat", "import", "261215-abc123"}},
		{"import unknown cli", []string{"chat", "import", "261215-abc123", "--cli", "claud"}},
		{"import bad mode", []string{"chat", "import", "261215-abc123", "--cli", "claude", "--mode", "bogus"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := runEnv(t, o, tc.args...)
			if r.exit != 2 {
				t.Errorf("%s: exit=%d want 2 (stdout=%q stderr=%q)", tc.name, r.exit, r.stdout, r.stderr)
			}
		})
	}

	// Operational errors (exit 1).
	gemHome := t.TempDir()
	writeUserGemini(t, gemHome)
	gemO := chatOpts(t, gemHome, "XDG_STATE_HOME="+filepath.Join(gemHome, "state"))
	for _, tc := range []struct {
		name string
		o    opts
		args []string
	}{
		{"export gemini unsupported", gemO, []string{"chat", "export", "gemini:" + geminiID}},
		{"export show missing", o, []string{"chat", "export", "show", "261215-zzzzzz"}},
		{"export rm missing", o, []string{"chat", "export", "rm", "261215-zzzzzz"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := runEnv(t, tc.o, tc.args...)
			if r.exit != 1 {
				t.Errorf("%s: exit=%d want 1 (stdout=%q stderr=%q)", tc.name, r.exit, r.stdout, r.stderr)
			}
		})
	}

	// Completions: export IDs + import flags.
	setupRichClaudeChat(t, home, claudeID, home, "ok")
	expR := runEnv(t, o, "chat", "export", "claude:"+claudeID, "--json")
	if expR.exit != 0 {
		t.Fatal(expR.stderr)
	}
	var expEnv exportEnvelope
	_ = json.Unmarshal([]byte(expR.stdout), &expEnv)

	checkCompletion(t, o, []string{expEnv.Result.ID}, ":4", "chat", "export", "show", "")
	checkCompletion(t, o, []string{expEnv.Result.ID}, ":4", "chat", "export", "rm", "")
	checkCompletion(t, o, []string{expEnv.Result.ID}, ":4", "chat", "export", "render", "")
	checkCompletion(t, o, []string{"agy", "claude", "codex", "copilot", "kimi", "opencode", "pi"}, ":4", "chat", "import", "--cli", "")
	checkCompletion(t, o, []string{"auto", "canonical", "native", "prompt"}, ":4", "chat", "import", "--mode", "")
}

func TestChatExport_NoDuplicateWarningAndReadOnlyLsLeavesStateClean(t *testing.T) {
	home := t.TempDir()
	state := filepath.Join(home, "state")
	o := chatOpts(t, home, "XDG_STATE_HOME="+state)

	// Read-only `chat export ls` on fresh HOME must not create <state>/gig/exports/.
	lsR := runEnv(t, o, "chat", "export", "ls")
	if lsR.exit != 0 || lsR.stderr != "" {
		t.Fatalf("export ls on fresh HOME: exit=%d stderr=%q", lsR.exit, lsR.stderr)
	}
	if _, err := os.Stat(filepath.Join(state, "gig", "exports")); !os.IsNotExist(err) {
		t.Errorf("chat export ls created %s", filepath.Join(state, "gig", "exports"))
	}

	// A broken user CLI definition emits one warning; chat export must print it
	// once on stderr (not twice) while including it in --json warnings.
	writeCLI(t, home, "broken", "description: broken\nstart: [broken]\nprompt: bogus\n")
	setupRichClaudeChat(t, home, claudeID, home, "ok")
	r := runEnv(t, o, "chat", "export", "claude:"+claudeID, "--json")
	if r.exit != 0 {
		t.Fatalf("export with warning: exit=%d stderr=%q", r.exit, r.stderr)
	}
	if count := strings.Count(r.stderr, "broken.yaml"); count != 1 {
		t.Errorf("stderr mentioned broken.yaml %d times, want 1:\n%s", count, r.stderr)
	}
	var env exportEnvelope
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatal(err)
	}
	if len(env.Warnings) != 1 || !strings.Contains(env.Warnings[0], "broken.yaml") {
		t.Errorf("json warnings = %v, want broken.yaml once", env.Warnings)
	}
}
