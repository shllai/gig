package chats

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sahil87/gig/internal/clis"
	"gopkg.in/yaml.v3"
)

func TestImportChat_SameCLINativeAndCrossCLICanonical(t *testing.T) {
	home := t.TempDir()
	state := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", state)

	// Create a Claude fixture chat and export it.
	origID := "6f1c2a9e-0000-4000-8000-000000000001"
	claudePath := filepath.Join(home, ".claude", "projects", "-orig-repo", origID+".jsonl")
	writeFixtureLines(t, claudePath,
		obj{"type": "user", "uuid": "u1", "timestamp": "2026-12-15T10:00:00Z", "cwd": "/orig/repo", "isSidechain": false, "sessionId": origID, "message": obj{"role": "user", "content": "Inspect go.mod"}},
		obj{"type": "assistant", "uuid": "a1", "timestamp": "2026-12-15T10:00:02Z", "cwd": "/orig/repo", "isSidechain": false, "sessionId": origID, "message": obj{
			"role": "assistant", "model": "claude-opus-4-6",
			"content": []obj{
				{"type": "thinking", "thinking": "Need to read go.mod", "signature": "sig-123"},
				{"type": "tool_use", "id": "toolu_1", "name": "Read", "input": obj{"file_path": "/orig/repo/go.mod"}},
			},
		}},
		obj{"type": "user", "uuid": "u2", "timestamp": "2026-12-15T10:00:03Z", "cwd": "/orig/repo", "isSidechain": false, "sessionId": origID, "message": obj{
			"role":    "user",
			"content": []obj{{"type": "tool_result", "tool_use_id": "toolu_1", "content": "module github.com/sahil87/gig"}},
		}},
	)
	exp, err := ExportChat(ExportOptions{
		Def:     loadShippedCLI(t, "claude"),
		ID:      origID,
		Summary: []byte("Read go.mod summary."),
	})
	if err != nil {
		t.Fatal(err)
	}

	newCwd := filepath.Join(t.TempDir(), "dest-repo")
	if err := os.MkdirAll(newCwd, 0o755); err != nil {
		t.Fatal(err)
	}

	// Same-CLI auto -> native mode.
	claudeDef := loadShippedCLI(t, "claude")
	impClaude, err := ImportChat(ImportOptions{
		Source:    exp.ID,
		TargetDef: claudeDef,
		Cwd:       newCwd,
		Mode:      ImportModeAuto,
	})
	if err != nil {
		t.Fatal(err)
	}
	if impClaude.Mode != ImportModeNative || impClaude.ID == nil || *impClaude.ID == origID || impClaude.Chat == nil {
		t.Fatalf("unexpected claude import: %+v", impClaude)
	}
	loc, err := Locate(claudeDef, *impClaude.ID)
	if err != nil {
		t.Fatalf("Locate imported claude chat failed: %v", err)
	}
	if loc.Path != impClaude.Path {
		t.Errorf("located path %q != imported path %q", loc.Path, impClaude.Path)
	}
	_, gotCwd := (claudeReader{}).Describe(loc.Path)
	if gotCwd == nil || *gotCwd != newCwd {
		t.Errorf("remapped claude cwd = %v, want %q", gotCwd, newCwd)
	}

	// Cross-CLI auto -> canonical mode for codex, pi, copilot.
	for _, target := range []string{"codex", "pi", "copilot"} {
		t.Run("to_"+target, func(t *testing.T) {
			tDef := loadShippedCLI(t, target)
			res, err := ImportChat(ImportOptions{
				Source:    exp.ID,
				TargetDef: tDef,
				Cwd:       newCwd,
				Mode:      ImportModeAuto,
			})
			if err != nil {
				t.Fatalf("ImportChat(%s): %v", target, err)
			}
			if res.Mode != ImportModeCanonical || res.ID == nil || res.Chat == nil {
				t.Fatalf("%s import result = %+v", target, res)
			}
			loc, err := Locate(tDef, *res.ID)
			if err != nil {
				t.Fatalf("Locate %s:%s failed: %v", target, *res.ID, err)
			}
			raw, err := os.ReadFile(loc.Path)
			if err != nil {
				t.Fatal(err)
			}
			text := string(raw)
			if !strings.Contains(text, "Read go.mod summary.") || !strings.Contains(text, "/orig/repo/go.mod") || !strings.Contains(text, "module github.com/sahil87/gig") {
				t.Errorf("%s canonical file lost summary or tool I/O:\n%s", target, text)
			}
			if strings.Contains(text, "sig-123") {
				t.Errorf("%s canonical file leaked signature:\n%s", target, text)
			}
			// Re-exporting the imported session populates parent lineage!
			reExp, err := ExportChat(ExportOptions{Def: tDef, ID: *res.ID})
			if err != nil {
				t.Fatalf("re-export %s:%s failed: %v", target, *res.ID, err)
			}
			if reExp.Parent == nil || *reExp.Parent != exp.ID {
				t.Errorf("re-export parent = %v, want %q", reExp.Parent, exp.ID)
			}
		})
	}
}

func TestImportChat_AllFourNativeModes(t *testing.T) {
	home := t.TempDir()
	state := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", state)

	newCwd := filepath.Join(t.TempDir(), "moved-repo")
	if err := os.MkdirAll(newCwd, 0o755); err != nil {
		t.Fatal(err)
	}

	t.Run("codex_native", func(t *testing.T) {
		id := "01a06319-6a63-7791-84df-86736cd58e2e"
		p := filepath.Join(home, ".codex", "sessions", "2026", "12", "15", "rollout-2026-12-15T10-00-00-"+id+".jsonl")
		writeFixtureLines(t, p,
			obj{"timestamp": "2026-12-15T10:00:00Z", "type": "session_meta", "payload": obj{"id": id, "cwd": "/old"}},
			obj{"timestamp": "2026-12-15T10:00:01Z", "type": "turn_context", "payload": obj{"cwd": "/old", "model": "gpt-6.3-astra"}},
			obj{"timestamp": "2026-12-15T10:00:02Z", "type": "response_item", "payload": obj{"type": "message", "role": "user", "content": []obj{{"type": "input_text", "text": "hello"}}}},
		)
		def := loadShippedCLI(t, "codex")
		exp, err := ExportChat(ExportOptions{Def: def, ID: id})
		if err != nil {
			t.Fatal(err)
		}
		imp, err := ImportChat(ImportOptions{Source: exp.ID, TargetDef: def, Cwd: newCwd, Mode: ImportModeNative})
		if err != nil {
			t.Fatal(err)
		}
		loc, err := Locate(def, *imp.ID)
		if err != nil {
			t.Fatal(err)
		}
		gotID, gotCwd := (codexReader{}).Describe(loc.Path)
		if gotID != *imp.ID || gotCwd == nil || *gotCwd != newCwd {
			t.Errorf("codex Describe = (%q, %v), want (%q, %q)", gotID, gotCwd, *imp.ID, newCwd)
		}
	})

	t.Run("pi_native", func(t *testing.T) {
		id := "01a26976-af6d-7136-b12e-baf84c35a9cf"
		p := filepath.Join(home, ".pi", "agent", "sessions", "--old--", "2026-12-15T10-00-00-000Z_"+id+".jsonl")
		writeFixtureLines(t, p,
			obj{"type": "session", "id": id, "timestamp": "2026-12-15T10:00:00Z", "cwd": "/old"},
			obj{"type": "message", "timestamp": "2026-12-15T10:00:01Z", "message": obj{"role": "user", "content": []obj{{"type": "text", "text": "hi"}}}},
		)
		def := loadShippedCLI(t, "pi")
		exp, err := ExportChat(ExportOptions{Def: def, ID: id})
		if err != nil {
			t.Fatal(err)
		}
		imp, err := ImportChat(ImportOptions{Source: exp.ID, TargetDef: def, Cwd: newCwd, Mode: ImportModeNative})
		if err != nil {
			t.Fatal(err)
		}
		loc, err := Locate(def, *imp.ID)
		if err != nil {
			t.Fatal(err)
		}
		gotID, gotCwd := (piReader{}).Describe(loc.Path)
		if gotID != *imp.ID || gotCwd == nil || *gotCwd != newCwd {
			t.Errorf("pi Describe = (%q, %v), want (%q, %q)", gotID, gotCwd, *imp.ID, newCwd)
		}
	})

	t.Run("copilot_native", func(t *testing.T) {
		id := "98c66a3f-9498-471e-90af-685027482971"
		dir := filepath.Join(home, ".copilot", "session-state", id)
		_ = os.MkdirAll(dir, 0o755)
		_ = os.WriteFile(filepath.Join(dir, "workspace.yaml"), []byte("id: "+id+"\ncwd: /old\n"), 0o644)
		writeFixtureLines(t, filepath.Join(dir, "events.jsonl"),
			obj{"type": "session.start", "timestamp": "2026-12-15T10:00:00Z", "data": obj{"sessionId": id, "context": obj{"cwd": "/old"}}},
			obj{"type": "user.message", "timestamp": "2026-12-15T10:00:01Z", "data": obj{"content": "hi"}},
		)
		def := loadShippedCLI(t, "copilot")
		exp, err := ExportChat(ExportOptions{Def: def, ID: id})
		if err != nil {
			t.Fatal(err)
		}
		imp, err := ImportChat(ImportOptions{Source: exp.ID, TargetDef: def, Cwd: newCwd, Mode: ImportModeNative})
		if err != nil {
			t.Fatal(err)
		}
		loc, err := Locate(def, *imp.ID)
		if err != nil {
			t.Fatal(err)
		}
		gotID, gotCwd := (copilotReader{}).Describe(loc.Path)
		if gotID != *imp.ID || gotCwd == nil || *gotCwd != newCwd {
			t.Errorf("copilot Describe = (%q, %v), want (%q, %q)", gotID, gotCwd, *imp.ID, newCwd)
		}
	})
}

func TestImportChat_PromptFallbackAndCrossMachineTarball(t *testing.T) {
	homeA := t.TempDir()
	stateA := t.TempDir()
	t.Setenv("HOME", homeA)
	t.Setenv("XDG_STATE_HOME", stateA)

	b, err := SaveBundle(SaveOptions{
		Origin:  Origin{CLI: "claude", ID: "6f1c2a9e-0000-4000-8000-000000000001", Cwd: "/repo"},
		Turns:   []Turn{{Role: RoleUser, Parts: []Part{{Type: PartTypeText, Text: "Hello"}}}},
		Summary: []byte("Short handoff."),
		Now:     time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	tgz := filepath.Join(t.TempDir(), "transfer.tar.gz")
	if err := PackArchive(b.Dir, b.Manifest.ID, tgz); err != nil {
		t.Fatal(err)
	}

	// Switch to machine B.
	homeB := t.TempDir()
	stateB := t.TempDir()
	t.Setenv("HOME", homeB)
	t.Setenv("XDG_STATE_HOME", stateB)

	for _, target := range []string{"kimi", "opencode", "agy", "gemini"} {
		tDef := func() *clis.Definition {
			if target == "gemini" {
				return loadUserGeminiCLI(t)
			}
			return loadShippedCLI(t, target)
		}()
		res, err := ImportChat(ImportOptions{
			Source:    tgz,
			TargetDef: tDef,
			Cwd:       homeB,
			Mode:      ImportModeAuto,
		})
		if err != nil {
			t.Fatalf("%s prompt import failed: %v", target, err)
		}
		if res.Mode != ImportModePrompt || res.ID != nil || res.Chat != nil || res.Prompt == nil {
			t.Fatalf("%s unexpected prompt result: %+v", target, res)
		}
		if filepath.Base(res.Path) != TranscriptMDFileName {
			t.Errorf("%s path = %q, want transcript.md", target, res.Path)
		}
		mdBytes, err := os.ReadFile(res.Path)
		if err != nil || !strings.Contains(string(mdBytes), "Short handoff.") || !strings.Contains(string(mdBytes), "Hello") {
			t.Errorf("%s materialized transcript.md invalid: err=%v\n%s", target, err, mdBytes)
		}
		if !strings.Contains(*res.Prompt, res.Path) {
			t.Errorf("%s prompt %q does not reference %q", target, *res.Prompt, res.Path)
		}
	}

	// Explicit --mode prompt on claude touches nothing in ~/.claude.
	claudeRes, err := ImportChat(ImportOptions{
		Source:    b.Manifest.ID,
		TargetDef: loadShippedCLI(t, "claude"),
		Cwd:       homeB,
		Mode:      ImportModePrompt,
	})
	if err != nil || claudeRes.Mode != ImportModePrompt {
		t.Fatalf("claude --mode prompt: res=%+v err=%v", claudeRes, err)
	}
	if _, err := os.Stat(filepath.Join(homeB, ".claude")); !os.IsNotExist(err) {
		t.Error("prompt mode should not create ~/.claude")
	}

	// Error paths: --mode native on cross-CLI or --mode canonical on kimi.
	if _, err := ImportChat(ImportOptions{Source: b.Manifest.ID, TargetDef: loadShippedCLI(t, "codex"), Mode: ImportModeNative}); err == nil {
		t.Error("expected error for --mode native across CLIs")
	}
	if _, err := ImportChat(ImportOptions{Source: b.Manifest.ID, TargetDef: loadShippedCLI(t, "kimi"), Mode: ImportModeCanonical}); err == nil {
		t.Error("expected error for --mode canonical on kimi")
	}
	if _, err := ImportChat(ImportOptions{Source: b.Manifest.ID, TargetDef: loadShippedCLI(t, "claude"), Mode: "bogus"}); err == nil {
		t.Error("expected error for bogus mode")
	}
}

func TestImportChat_PiParentChainAndCrossCLIIntoClaudeAndCopilotYAML(t *testing.T) {
	home := t.TempDir()
	state := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", state)

	// Start with a Codex session with tool_use + tool_result + assistant reply.
	codexOrigID := "01a06319-6a63-7791-84df-86736cd58e2e"
	codexPath := filepath.Join(home, ".codex", "sessions", "2026", "12", "15", "rollout-2026-12-15T10-00-00-"+codexOrigID+".jsonl")
	writeFixtureLines(t, codexPath,
		obj{"timestamp": "2026-12-15T10:00:00Z", "type": "session_meta", "payload": obj{"id": codexOrigID, "cwd": "/src/codex"}},
		obj{"timestamp": "2026-12-15T10:00:01Z", "type": "response_item", "payload": obj{"type": "message", "role": "user", "content": []obj{{"type": "input_text", "text": "Run tests"}}}},
		obj{"timestamp": "2026-12-15T10:00:02Z", "type": "response_item", "payload": obj{"type": "function_call", "call_id": "c1", "name": "Bash", "arguments": `{"command":"go test ./..."}`}},
		obj{"timestamp": "2026-12-15T10:00:03Z", "type": "response_item", "payload": obj{"type": "function_call_output", "call_id": "c1", "output": "ok all"}},
		obj{"timestamp": "2026-12-15T10:00:04Z", "type": "response_item", "payload": obj{"type": "message", "role": "assistant", "content": []obj{{"type": "output_text", "text": "Tests passed."}}}},
	)

	// 1. codex -> pi (verify pi v3 parentId chain across all message entries).
	expCodex, err := ExportChat(ExportOptions{Def: loadShippedCLI(t, "codex"), ID: codexOrigID, Summary: []byte("Codex summary")})
	if err != nil {
		t.Fatal(err)
	}
	destCwd := filepath.Join(t.TempDir(), "repo: v2")
	if err := os.MkdirAll(destCwd, 0o755); err != nil {
		t.Fatal(err)
	}
	piDef := loadShippedCLI(t, "pi")
	impPi, err := ImportChat(ImportOptions{Source: expCodex.ID, TargetDef: piDef, Cwd: destCwd, Mode: ImportModeAuto})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Locate(piDef, *impPi.ID); err != nil {
		t.Fatalf("Locate pi after codex->pi: %v", err)
	}
	piBytes, err := os.ReadFile(impPi.Path)
	if err != nil {
		t.Fatal(err)
	}
	var piEntries []struct {
		Type     string  `json:"type"`
		ID       string  `json:"id"`
		ParentID *string `json:"parentId"`
		HasKey   bool
	}
	for _, line := range strings.Split(strings.TrimSpace(string(piBytes)), "\n") {
		var raw map[string]any
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			t.Fatal(err)
		}
		if raw["type"] != "message" {
			continue
		}
		var entry struct {
			Type     string  `json:"type"`
			ID       string  `json:"id"`
			ParentID *string `json:"parentId"`
		}
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatal(err)
		}
		_, hasParentKey := raw["parentId"]
		piEntries = append(piEntries, struct {
			Type     string  `json:"type"`
			ID       string  `json:"id"`
			ParentID *string `json:"parentId"`
			HasKey   bool
		}{entry.Type, entry.ID, entry.ParentID, hasParentKey})
	}
	if len(piEntries) < 4 {
		t.Fatalf("expected >= 4 pi message entries, got %d", len(piEntries))
	}
	for i, e := range piEntries {
		if !e.HasKey {
			t.Fatalf("pi entry %d missing parentId key", i)
		}
		if i == 0 && e.ParentID != nil {
			t.Errorf("pi entry 0 parentId = %v, want nil", *e.ParentID)
		}
		if i > 0 && (e.ParentID == nil || *e.ParentID != piEntries[i-1].ID) {
			t.Errorf("pi entry %d parentId = %v, want %q", i, e.ParentID, piEntries[i-1].ID)
		}
	}

	// 2. pi -> copilot (verify workspace.yaml parses cleanly even with ": " in cwd).
	expPi, err := ExportChat(ExportOptions{Def: piDef, ID: *impPi.ID})
	if err != nil {
		t.Fatal(err)
	}
	copDef := loadShippedCLI(t, "copilot")
	impCop, err := ImportChat(ImportOptions{Source: expPi.ID, TargetDef: copDef, Cwd: destCwd, Mode: ImportModeAuto})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Locate(copDef, *impCop.ID); err != nil {
		t.Fatalf("Locate copilot after pi->copilot: %v", err)
	}
	wsBytes, err := os.ReadFile(filepath.Join(filepath.Dir(impCop.Path), "workspace.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var wsDoc map[string]string
	if err := yaml.Unmarshal(wsBytes, &wsDoc); err != nil {
		t.Fatalf("workspace.yaml invalid YAML: %v\n%s", err, wsBytes)
	}
	if wsDoc["cwd"] != destCwd || wsDoc["id"] != *impCop.ID {
		t.Errorf("workspace.yaml = %+v, want cwd=%q id=%q", wsDoc, destCwd, *impCop.ID)
	}

	// 3. copilot -> claude (verify claudeWriter.WriteCanonical: parentUuid chain, sessionId, cwd, tool I/O, Locate).
	expCop, err := ExportChat(ExportOptions{Def: copDef, ID: *impCop.ID})
	if err != nil {
		t.Fatal(err)
	}
	claudeDef := loadShippedCLI(t, "claude")
	impClaude, err := ImportChat(ImportOptions{Source: expCop.ID, TargetDef: claudeDef, Cwd: destCwd, Mode: ImportModeAuto})
	if err != nil {
		t.Fatal(err)
	}
	if impClaude.Mode != ImportModeCanonical {
		t.Errorf("copilot -> claude mode = %q, want canonical", impClaude.Mode)
	}
	locClaude, err := Locate(claudeDef, *impClaude.ID)
	if err != nil {
		t.Fatalf("Locate claude after copilot->claude: %v", err)
	}
	claudeBytes, err := os.ReadFile(locClaude.Path)
	if err != nil {
		t.Fatal(err)
	}
	claudeText := string(claudeBytes)
	for _, want := range []string{"go test ./...", "ok all", "Tests passed.", *impClaude.ID} {
		if !strings.Contains(claudeText, want) {
			t.Errorf("claude canonical missing %q:\n%s", want, claudeText)
		}
	}
	var prevClaudeUUID *string
	for idx, line := range strings.Split(strings.TrimSpace(claudeText), "\n") {
		var rec struct {
			UUID       string  `json:"uuid"`
			ParentUUID *string `json:"parentUuid"`
			SessionID  string  `json:"sessionId"`
			Cwd        string  `json:"cwd"`
		}
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("claude line %d invalid JSON: %v", idx, err)
		}
		if rec.SessionID != *impClaude.ID || rec.Cwd != destCwd {
			t.Errorf("claude line %d sessionId/cwd = %q/%q, want %q/%q", idx, rec.SessionID, rec.Cwd, *impClaude.ID, destCwd)
		}
		if idx == 0 && rec.ParentUUID != nil {
			t.Errorf("claude line 0 parentUuid = %v, want nil", *rec.ParentUUID)
		}
		if idx > 0 && (rec.ParentUUID == nil || *rec.ParentUUID != *prevClaudeUUID) {
			t.Errorf("claude line %d parentUuid = %v, want %q", idx, rec.ParentUUID, *prevClaudeUUID)
		}
		u := rec.UUID
		prevClaudeUUID = &u
	}
}

func TestImportChat_CanonicalSchemasForRealCLIs(t *testing.T) {
	home := t.TempDir()
	state := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", state)

	b, err := SaveBundle(SaveOptions{
		Origin: Origin{CLI: "claude", ID: "6f1c2a9e-0000-4000-8000-000000000099", Cwd: "/src/repo"},
		Turns: []Turn{
			{Role: RoleUser, Ts: "2026-12-16T09:00:00Z", Parts: []Part{{Type: PartTypeText, Text: "Hello"}}},
			{Role: RoleAssistant, Ts: "2026-12-16T09:00:02Z", Parts: []Part{{Type: PartTypeText, Text: "Hi there"}}},
		},
		Now: time.Date(2026, 12, 16, 9, 0, 5, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	destCwd := filepath.Join(t.TempDir(), "target-repo")
	if err := os.MkdirAll(destCwd, 0o755); err != nil {
		t.Fatal(err)
	}

	t.Run("codex_session_meta_and_event_msg", func(t *testing.T) {
		def := loadShippedCLI(t, "codex")
		res, err := ImportChat(ImportOptions{Source: b.Manifest.ID, TargetDef: def, Cwd: destCwd, Mode: ImportModeCanonical})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(res.Path)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		if len(lines) != 5 {
			t.Fatalf("codex lines = %d, want 5 (1 session_meta + 2 event_msg + 2 response_item):\n%s", len(lines), raw)
		}
		var meta struct {
			Type    string         `json:"type"`
			Payload map[string]any `json:"payload"`
		}
		if err := json.Unmarshal([]byte(lines[0]), &meta); err != nil {
			t.Fatal(err)
		}
		if meta.Type != "session_meta" {
			t.Fatalf("line 0 type = %q, want session_meta", meta.Type)
		}
		for _, k := range []string{"id", "session_id", "timestamp", "cwd", "originator", "cli_version", "source"} {
			if v, ok := meta.Payload[k].(string); !ok || v == "" {
				t.Errorf("session_meta.payload[%q] = %v, want non-empty string", k, meta.Payload[k])
			}
		}
		// Re-exporting must yield 2 turns (event_msg must not duplicate response_item).
		reExp, err := ExportChat(ExportOptions{Def: def, ID: *res.ID})
		if err != nil {
			t.Fatal(err)
		}
		if reExp.TurnCount != 2 {
			t.Errorf("re-exported codex turn count = %d, want 2", reExp.TurnCount)
		}
	})

	t.Run("pi_assistant_usage_envelope", func(t *testing.T) {
		def := loadShippedCLI(t, "pi")
		res, err := ImportChat(ImportOptions{Source: b.Manifest.ID, TargetDef: def, Cwd: destCwd, Mode: ImportModeCanonical})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(res.Path)
		if err != nil {
			t.Fatal(err)
		}
		foundAssistant := false
		for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			var rec struct {
				Type    string         `json:"type"`
				Message map[string]any `json:"message"`
			}
			if err := json.Unmarshal([]byte(line), &rec); err != nil {
				t.Fatal(err)
			}
			if rec.Type != "message" || rec.Message["role"] != RoleAssistant {
				continue
			}
			foundAssistant = true
			usage, ok := rec.Message["usage"].(map[string]any)
			if !ok {
				t.Fatalf("pi assistant message missing usage object: %+v", rec.Message)
			}
			for _, k := range []string{"input", "output", "cacheRead", "cacheWrite", "totalTokens", "cost"} {
				if _, present := usage[k]; !present {
					t.Errorf("pi assistant usage missing %q: %+v", k, usage)
				}
			}
			if rec.Message["stopReason"] != "stop" {
				t.Errorf("pi assistant stopReason = %v, want stop", rec.Message["stopReason"])
			}
		}
		if !foundAssistant {
			t.Fatal("expected assistant message in pi canonical file")
		}
		// Zero usage must not fabricate a fake chat stats reading.
		if _, err := ReadStats(def, *res.ID, nil); !errors.Is(err, ErrNoMeasurement) {
			t.Errorf("ReadStats on imported pi session = %v, want ErrNoMeasurement", err)
		}
	})

	t.Run("copilot_event_uuid_envelope_and_parent_chain", func(t *testing.T) {
		def := loadShippedCLI(t, "copilot")
		res, err := ImportChat(ImportOptions{Source: b.Manifest.ID, TargetDef: def, Cwd: destCwd, Mode: ImportModeCanonical})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(res.Path)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		if len(lines) != 3 {
			t.Fatalf("copilot lines = %d, want 3:\n%s", len(lines), raw)
		}
		var prevID *string
		for idx, line := range lines {
			var ev struct {
				Type     string         `json:"type"`
				ID       string         `json:"id"`
				ParentID *string        `json:"parentId"`
				Data     map[string]any `json:"data"`
			}
			if err := json.Unmarshal([]byte(line), &ev); err != nil {
				t.Fatal(err)
			}
			if len(ev.ID) != 36 {
				t.Errorf("copilot line %d id = %q, want UUIDv4", idx, ev.ID)
			}
			if idx == 0 {
				if ev.ParentID != nil {
					t.Errorf("copilot line 0 parentId = %v, want nil", *ev.ParentID)
				}
				if ev.Data["producer"] != "copilot-agent" || ev.Data["version"] != float64(1) {
					t.Errorf("copilot session.start data = %+v", ev.Data)
				}
			} else {
				if ev.ParentID == nil || *ev.ParentID != *prevID {
					t.Errorf("copilot line %d parentId = %v, want %q", idx, ev.ParentID, *prevID)
				}
			}
			if ev.Type == "assistant.message" && ev.Data["messageId"] != ev.ID {
				t.Errorf("copilot assistant.message messageId = %v, want %q", ev.Data["messageId"], ev.ID)
			}
			id := ev.ID
			prevID = &id
		}
	})
}
