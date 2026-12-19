package chats

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sahil87/gig/internal/clis"
)

func loadShippedCLI(t *testing.T, name string) *clis.Definition {
	t.Helper()
	set, err := clis.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	def, err := set.Lookup(name)
	if err != nil {
		t.Fatal(err)
	}
	return def
}

func assertHasPart(t *testing.T, turns []Turn, role, partType string, check func(Part) bool) {
	t.Helper()
	for _, tr := range turns {
		if tr.Role != role {
			continue
		}
		for _, p := range tr.Parts {
			if p.Type == partType && (check == nil || check(p)) {
				return
			}
		}
	}
	t.Errorf("missing part role=%s type=%s in turns: %+v", role, partType, turns)
}

func TestExportChat_AllSevenNonGeminiCLIs(t *testing.T) {
	t.Run("claude", func(t *testing.T) {
		home := t.TempDir()
		state := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("XDG_STATE_HOME", state)

		id := "6f1c2a9e-0000-4000-8000-000000000001"
		path := filepath.Join(home, ".claude", "projects", "-repo", id+".jsonl")
		writeFixtureLines(t, path,
			obj{"type": "file-history-snapshot", "snapshot": obj{}},
			obj{"type": "user", "timestamp": "2026-12-15T10:00:00Z", "cwd": "/repo", "isSidechain": false, "sessionId": id, "message": obj{"role": "user", "content": "Check main.go"}},
			obj{"type": "assistant", "timestamp": "2026-12-15T10:00:02Z", "cwd": "/repo", "isSidechain": false, "sessionId": id, "message": obj{
				"role": "assistant", "model": "claude-opus-4-6",
				"content": []obj{
					{"type": "thinking", "thinking": "Inspect main.go", "signature": "sig-secret-123"},
					{"type": "tool_use", "id": "toolu_1", "name": "Read", "input": obj{"file_path": "/repo/main.go"}},
				},
			}},
			obj{"type": "assistant", "timestamp": "2026-12-15T10:00:02Z", "cwd": "/repo", "isSidechain": true, "sessionId": id, "message": obj{"role": "assistant", "content": "sidechain"}},
			obj{"type": "user", "timestamp": "2026-12-15T10:00:03Z", "cwd": "/repo", "isSidechain": false, "sessionId": id, "message": obj{
				"role":    "user",
				"content": []obj{{"type": "tool_result", "tool_use_id": "toolu_1", "content": "package main"}},
			}},
		)

		res, err := ExportChat(ExportOptions{Def: loadShippedCLI(t, "claude"), ID: id})
		if err != nil {
			t.Fatal(err)
		}
		if res.Origin.Cwd != "/repo" || res.Origin.Model != "claude-opus-4-6" || !res.HasNative {
			t.Errorf("origin = %+v, hasNative=%v", res.Origin, res.HasNative)
		}
		b, err := LoadBundle(res.ID)
		if err != nil {
			t.Fatal(err)
		}
		assertHasPart(t, b.Turns, RoleUser, PartTypeText, func(p Part) bool { return p.Text == "Check main.go" })
		assertHasPart(t, b.Turns, RoleAssistant, PartTypeThinking, func(p Part) bool { return p.Text == "Inspect main.go" })
		assertHasPart(t, b.Turns, RoleAssistant, PartTypeToolUse, func(p Part) bool {
			return p.Name == "Read" && p.Input.(map[string]any)["file_path"] == "/repo/main.go"
		})
		assertHasPart(t, b.Turns, RoleUser, PartTypeToolResult, func(p Part) bool {
			return p.ToolUseID == "toolu_1" && p.Name == "Read" && p.Output == "package main"
		})
		trRaw, _ := os.ReadFile(b.TranscriptPath)
		if strings.Contains(string(trRaw), "sig-secret-123") || strings.Contains(string(trRaw), "sidechain") {
			t.Errorf("transcript leaked signature or sidechain:\n%s", trRaw)
		}

		// Also verify real sanitized claude_session.jsonl testdata.
		realData, err := os.ReadFile(filepath.Join("..", "..", "cmd", "gig", "testdata", "claude_session.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		parsedReal, err := parseClaudeExport("5d80479e-8f25-46cd-a0d4-e51435508af7", "", realData)
		if err != nil {
			t.Fatal(err)
		}
		assertHasPart(t, parsedReal.Turns, RoleUser, PartTypeToolResult, func(p Part) bool {
			return p.ToolUseID == "toolu_B" && strings.Contains(p.Output.(string), "SANITIZED line 2")
		})
		for _, tr := range parsedReal.Turns {
			for _, p := range tr.Parts {
				if strings.Contains(p.Text, "sidechain") {
					t.Errorf("real claude_session.jsonl kept sidechain traffic: %+v", p)
				}
			}
		}
	})

	t.Run("codex", func(t *testing.T) {
		home := t.TempDir()
		state := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("XDG_STATE_HOME", state)

		id := "01a06319-6a63-7791-84df-86736cd58e2e"
		path := filepath.Join(home, ".codex", "sessions", "2026", "12", "15", "rollout-2026-12-15T10-00-00-"+id+".jsonl")
		writeFixtureLines(t, path,
			obj{"timestamp": "2026-12-15T10:00:00Z", "type": "session_meta", "payload": obj{"id": id, "cwd": "/codex/repo"}},
			obj{"timestamp": "2026-12-15T10:00:01Z", "type": "turn_context", "payload": obj{"model": "gpt-6.3-astra", "cwd": "/codex/repo"}},
			obj{"timestamp": "2026-12-15T10:00:01Z", "type": "response_item", "payload": obj{"type": "message", "role": "user", "content": []obj{{"type": "input_text", "text": "Fix bug"}}}},
			obj{"timestamp": "2026-12-15T10:00:02Z", "type": "response_item", "payload": obj{"type": "reasoning", "summary": []obj{{"type": "summary_text", "text": "Checking tests"}}}},
			obj{"timestamp": "2026-12-15T10:00:03Z", "type": "response_item", "payload": obj{"type": "function_call", "call_id": "call_9", "name": "Bash", "arguments": `{"command":"go test"}`}},
			obj{"timestamp": "2026-12-15T10:00:04Z", "type": "response_item", "payload": obj{"type": "function_call_output", "call_id": "call_9", "output": "PASS"}},
			obj{"timestamp": "2026-12-15T10:00:05Z", "type": "response_item", "payload": obj{"type": "message", "role": "assistant", "content": []obj{{"type": "output_text", "text": "All tests pass."}}}},
		)

		res, err := ExportChat(ExportOptions{Def: loadShippedCLI(t, "codex"), ID: id})
		if err != nil {
			t.Fatal(err)
		}
		if res.Origin.Cwd != "/codex/repo" || res.Origin.Model != "gpt-6.3-astra" {
			t.Errorf("origin = %+v", res.Origin)
		}
		b, _ := LoadBundle(res.ID)
		assertHasPart(t, b.Turns, RoleUser, PartTypeText, func(p Part) bool { return p.Text == "Fix bug" })
		assertHasPart(t, b.Turns, RoleAssistant, PartTypeThinking, func(p Part) bool { return p.Text == "Checking tests" })
		assertHasPart(t, b.Turns, RoleAssistant, PartTypeToolUse, func(p Part) bool {
			return p.Name == "Bash" && p.Input.(map[string]any)["command"] == "go test"
		})
		assertHasPart(t, b.Turns, RoleUser, PartTypeToolResult, func(p Part) bool { return p.ToolUseID == "call_9" && p.Output == "PASS" })
		assertHasPart(t, b.Turns, RoleAssistant, PartTypeText, func(p Part) bool { return p.Text == "All tests pass." })
	})

	t.Run("pi", func(t *testing.T) {
		home := t.TempDir()
		state := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("XDG_STATE_HOME", state)

		id := "01a26976-af6d-7136-b12e-baf84c35a9cf"
		path := filepath.Join(home, ".pi", "agent", "sessions", "--pi-repo--", "2026-12-15T10-00-00-000Z_"+id+".jsonl")
		writeFixtureLines(t, path,
			obj{"type": "session", "id": id, "timestamp": "2026-12-15T10:00:00Z", "cwd": "/pi/repo"},
			obj{"type": "message", "timestamp": "2026-12-15T10:00:01Z", "message": obj{"role": "user", "content": []obj{{"type": "text", "text": "List files"}}}},
			obj{"type": "message", "timestamp": "2026-12-15T10:00:02Z", "message": obj{
				"role": "assistant", "provider": "anthropic", "model": "claude-sonnet-4-6",
				"content": []obj{
					{"type": "thinking", "thinking": "Run ls", "thinkingSignature": "opaque"},
					{"type": "toolCall", "id": "pi_1", "name": "bash", "arguments": obj{"command": "ls"}},
				},
			}},
			obj{"type": "message", "timestamp": "2026-12-15T10:00:03Z", "message": obj{
				"role": "toolResult", "toolCallId": "pi_1", "toolName": "bash", "isError": false,
				"content": []obj{{"type": "text", "text": "go.mod"}},
			}},
		)

		res, err := ExportChat(ExportOptions{Def: loadShippedCLI(t, "pi"), ID: id})
		if err != nil {
			t.Fatal(err)
		}
		if res.Origin.Cwd != "/pi/repo" || res.Origin.Model != "anthropic/claude-sonnet-4-6" {
			t.Errorf("origin = %+v", res.Origin)
		}
		b, _ := LoadBundle(res.ID)
		assertHasPart(t, b.Turns, RoleAssistant, PartTypeToolUse, func(p Part) bool { return p.Name == "bash" })
		assertHasPart(t, b.Turns, RoleUser, PartTypeToolResult, func(p Part) bool { return p.ToolUseID == "pi_1" && p.Output == "go.mod" })
	})

	t.Run("copilot", func(t *testing.T) {
		home := t.TempDir()
		state := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("XDG_STATE_HOME", state)

		id := "98c66a3f-9498-471e-90af-685027482971"
		dir := filepath.Join(home, ".copilot", "session-state", id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "workspace.yaml"), []byte("id: "+id+"\ncwd: /cop/repo\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		writeFixtureLines(t, filepath.Join(dir, "events.jsonl"),
			obj{"type": "session.start", "timestamp": "2026-12-15T10:00:00Z", "data": obj{"sessionId": id, "context": obj{"cwd": "/cop/repo"}}},
			obj{"type": "user.message", "timestamp": "2026-12-15T10:00:01Z", "data": obj{"content": "Hello copilot"}},
			obj{"type": "assistant.message", "timestamp": "2026-12-15T10:00:02Z", "data": obj{
				"content":      "Running view",
				"toolRequests": []obj{{"toolCallId": "tc_1", "name": "view", "arguments": obj{"path": "README.md"}}},
			}},
			obj{"type": "tool.execution_complete", "timestamp": "2026-12-15T10:00:03Z", "data": obj{
				"toolCallId": "tc_1", "success": true, "result": obj{"content": "# gig"},
			}},
			obj{"type": "session.usage_record", "timestamp": "2026-12-15T10:00:04Z", "data": obj{"usage": obj{"model": "gpt-5.1"}}},
		)

		res, err := ExportChat(ExportOptions{Def: loadShippedCLI(t, "copilot"), ID: id})
		if err != nil {
			t.Fatal(err)
		}
		if res.Origin.Cwd != "/cop/repo" || res.Origin.Model != "gpt-5.1" {
			t.Errorf("origin = %+v", res.Origin)
		}
		b, _ := LoadBundle(res.ID)
		if len(b.Manifest.NativeFiles) != 2 {
			t.Errorf("native files = %v, want events.jsonl and workspace.yaml", b.Manifest.NativeFiles)
		}
		assertHasPart(t, b.Turns, RoleAssistant, PartTypeToolUse, func(p Part) bool { return p.Name == "view" })
		assertHasPart(t, b.Turns, RoleUser, PartTypeToolResult, func(p Part) bool { return p.ToolUseID == "tc_1" && p.Output == "# gig" })
	})

	t.Run("opencode", func(t *testing.T) {
		home := t.TempDir()
		state := t.TempDir()
		bin := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("XDG_STATE_HOME", state)
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

		id := "ses_000000000000AAAAAAAAAAAAAA"
		exportJSON := filepath.Join(t.TempDir(), "oc.json")
		doc := obj{
			"info": obj{"id": id, "directory": "/oc/repo", "model": obj{"providerID": "openai", "id": "gpt-5"}},
			"messages": []obj{
				{"info": obj{"role": "user", "time": obj{"created": int64(1796306400000)}}, "parts": []obj{{"type": "text", "text": "Status?"}}},
				{
					"info": obj{"role": "assistant", "model": obj{"providerID": "anthropic", "id": "claude-sonnet-4-6"}, "time": obj{"completed": int64(1796306405000)}},
					"parts": []obj{
						{"type": "reasoning", "text": "Checking git status"},
						{"type": "tool", "callID": "oc_1", "tool": "bash", "state": obj{"status": "completed", "input": obj{"command": "git status"}, "output": "clean"}},
						{"type": "text", "text": "Working tree clean."},
					},
				},
			},
		}
		raw, _ := json.Marshal(doc)
		if err := os.WriteFile(exportJSON, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(bin, "opencode"), []byte("#!/bin/sh\ncat '"+exportJSON+"'\n"), 0o755); err != nil {
			t.Fatal(err)
		}

		res, err := ExportChat(ExportOptions{Def: loadShippedCLI(t, "opencode"), ID: id})
		if err != nil {
			t.Fatal(err)
		}
		if res.Origin.Cwd != "/oc/repo" || res.Origin.Model != "anthropic/claude-sonnet-4-6" {
			t.Errorf("origin = %+v", res.Origin)
		}
		b, _ := LoadBundle(res.ID)
		assertHasPart(t, b.Turns, RoleAssistant, PartTypeThinking, func(p Part) bool { return p.Text == "Checking git status" })
		assertHasPart(t, b.Turns, RoleAssistant, PartTypeToolUse, func(p Part) bool { return p.Name == "bash" })
		assertHasPart(t, b.Turns, RoleUser, PartTypeToolResult, func(p Part) bool { return p.ToolUseID == "oc_1" && p.Output == "clean" })
	})

	t.Run("kimi", func(t *testing.T) {
		home := t.TempDir()
		state := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("XDG_STATE_HOME", state)

		id := "session_551c4391-34fd-4364-9d5a-4a5fccf06d4b"
		sessionDir := filepath.Join(home, ".kimi-code", "sessions", "wd_1", id)
		wirePath := filepath.Join(sessionDir, "agents", "main", "wire.jsonl")
		writeFixtureLines(t, wirePath,
			obj{"type": "turn.prompt", "time": int64(1796980799000), "prompt": "Check logs"},
			obj{"type": "ContentPart", "time": int64(1796980800000), "payload": obj{"type": "think", "think": "Need grep"}},
			obj{"type": "ToolCall", "time": int64(1796980801000), "id": "k_1", "name": "Shell", "arguments": `{"command":"grep err"}`},
			obj{"type": "ToolResult", "time": int64(1796980802000), "tool_call_id": "k_1", "output": "0 errors"},
			obj{"type": "ContentPart", "time": int64(1796980803000), "payload": obj{"type": "text", "text": "No errors found."}},
			obj{"type": "usage.record", "time": int64(1796980804000), "model": "kimi-for-coding", "usageScope": "turn", "usage": obj{"inputOther": 100, "output": 20}},
		)
		writeFixtureLines(t, filepath.Join(home, ".kimi-code", "session_index.jsonl"),
			obj{"sessionId": id, "sessionDir": sessionDir, "workDir": "/kimi/repo"},
		)

		res, err := ExportChat(ExportOptions{Def: loadShippedCLI(t, "kimi"), ID: id})
		if err != nil {
			t.Fatal(err)
		}
		if res.Origin.Cwd != "/kimi/repo" || res.Origin.Model != "kimi-for-coding" {
			t.Errorf("origin = %+v", res.Origin)
		}
		b, _ := LoadBundle(res.ID)
		assertHasPart(t, b.Turns, RoleUser, PartTypeText, func(p Part) bool { return p.Text == "Check logs" })
		assertHasPart(t, b.Turns, RoleAssistant, PartTypeToolUse, func(p Part) bool { return p.Name == "Shell" })
		assertHasPart(t, b.Turns, RoleUser, PartTypeToolResult, func(p Part) bool { return p.ToolUseID == "k_1" && p.Output == "0 errors" })
	})

	t.Run("agy", func(t *testing.T) {
		home := t.TempDir()
		state := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("XDG_STATE_HOME", state)

		id := "ec33ebf9-0cba-4100-8142-c61503f6c587"
		path := filepath.Join(home, ".gemini", "antigravity-cli", "brain", id, ".system_generated", "logs", "transcript.jsonl")
		writeFixtureLines(t, path,
			obj{"type": "USER_INPUT", "created_at": "2026-12-15T10:00:00Z", "text": "Explain pkg"},
			obj{"type": "PLANNER_RESPONSE", "created_at": "2026-12-15T10:00:05Z", "model": "gemini-4-carbon-high", "thought": "Reading doc", "tool_calls": []obj{{"id": "ag_1", "name": "view_file", "args": obj{"path": "doc.md"}}}},
			obj{"type": "TOOL_RESPONSE", "created_at": "2026-12-15T10:00:06Z", "tool_call_id": "ag_1", "name": "view_file", "output": "docs"},
			obj{"type": "PLANNER_RESPONSE", "created_at": "2026-12-15T10:00:07Z", "model": "gemini-4-carbon-high", "response": "Here is the summary."},
		)

		res, err := ExportChat(ExportOptions{Def: loadShippedCLI(t, "agy"), ID: id})
		if err != nil {
			t.Fatal(err)
		}
		if res.Origin.Model != "gemini-4-carbon" {
			t.Errorf("origin model = %q, want gemini-4-carbon (effort suffix stripped)", res.Origin.Model)
		}
		b, _ := LoadBundle(res.ID)
		assertHasPart(t, b.Turns, RoleUser, PartTypeText, func(p Part) bool { return p.Text == "Explain pkg" })
		assertHasPart(t, b.Turns, RoleAssistant, PartTypeToolUse, func(p Part) bool { return p.Name == "view_file" })
		assertHasPart(t, b.Turns, RoleUser, PartTypeToolResult, func(p Part) bool { return p.ToolUseID == "ag_1" && p.Output == "docs" })
		assertHasPart(t, b.Turns, RoleAssistant, PartTypeText, func(p Part) bool { return p.Text == "Here is the summary." })
	})
}

func loadUserGeminiCLI(t *testing.T) *clis.Definition {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "clis")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `description: "Gemini CLI"
start: [gemini, --yolo]
chat:
  id: '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
  locate: { reader: gemini }
`
	if err := os.WriteFile(filepath.Join(dir, "gemini.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	set, err := clis.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	def, err := set.Lookup("gemini")
	if err != nil {
		t.Fatal(err)
	}
	return def
}

func TestExportChat_GeminiUnsupportedAndFlags(t *testing.T) {
	home := t.TempDir()
	state := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", state)

	if _, err := ExportChat(ExportOptions{Def: loadUserGeminiCLI(t), ID: "ca00a809-c515-436e-8e9b-6dcff500d131"}); err == nil || !strings.Contains(err.Error(), "gemini") {
		t.Errorf("expected gemini unsupported error, got %v", err)
	}

	id := "6f1c2a9e-0000-4000-8000-000000000009"
	path := filepath.Join(home, ".claude", "projects", "-repo", id+".jsonl")
	writeFixtureLines(t, path,
		obj{"type": "user", "timestamp": "2026-12-15T10:00:00Z", "cwd": "/repo", "message": obj{"role": "user", "content": "tok=ghp_1234567890abcdef1234567890abcdef1234"}},
	)
	if err := RecordLineage("claude:"+id, "261214-a1b2c3", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	outTgz := filepath.Join(t.TempDir(), "out.tar.gz")
	res, err := ExportChat(ExportOptions{
		Def:      loadShippedCLI(t, "claude"),
		ID:       id,
		NoNative: true,
		Redact:   true,
		Summary:  []byte("Handoff summary"),
		OutPath:  outTgz,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.HasNative || !res.HasSummary || !res.Redacted || res.Parent == nil || *res.Parent != "261214-a1b2c3" || res.Archive == nil {
		t.Errorf("unexpected export result: %+v", res)
	}
	if _, err := os.Stat(outTgz); err != nil {
		t.Errorf("archive missing at %s: %v", outTgz, err)
	}
}

func writeFixtureLines(t *testing.T, path string, recs ...obj) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, r := range recs {
		raw, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(raw)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}
