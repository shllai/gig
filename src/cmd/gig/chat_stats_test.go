package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	statsStamp = "2026-12-12T05:07:46Z"
)

type sessionStatsResult struct {
	Turns            int      `json:"turns"`
	InputTokens      int      `json:"input_tokens"`
	OutputTokens     int      `json:"output_tokens"`
	CacheReadTokens  int      `json:"cache_read_tokens"`
	CacheWriteTokens int      `json:"cache_write_tokens"`
	DurationMs       *int64   `json:"duration_ms"`
	EstimatedCostUSD *float64 `json:"estimated_cost_usd"`
	CostSource       *string  `json:"cost_source"`
}

type statsResult struct {
	Chat           string              `json:"chat"`
	CLI            string              `json:"cli"`
	ID             string              `json:"id"`
	Model          *string             `json:"model"`
	Effort         *string             `json:"effort"`
	UsedTokens     int                 `json:"used_tokens"`
	CapacityTokens *int                `json:"capacity_tokens"`
	CapacitySource *string             `json:"capacity_source"`
	OutputTokens   *int                `json:"output_tokens"`
	TPS            *float64            `json:"tps"`
	ObservedAt     string              `json:"observed_at"`
	Session        *sessionStatsResult `json:"session"`
}

type statsEnvelope struct {
	Schema   int             `json:"schema"`
	Result   statsResult     `json:"result"`
	Warnings []string        `json:"warnings"`
	Error    json.RawMessage `json:"error"`
}

// jsonl renders records as JSONL, each carrying the secret marker as content.
func jsonl(t *testing.T, records ...map[string]any) string {
	t.Helper()
	var b strings.Builder
	for _, rec := range records {
		rec["content"] = chatMarker
		out, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(out)
		b.WriteByte('\n')
	}
	return b.String()
}

type rec = map[string]any

func overwrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func noSecret(t *testing.T, r result) {
	t.Helper()
	if strings.Contains(r.stdout, chatMarker) || strings.Contains(r.stderr, chatMarker) {
		t.Errorf("chat content leaked\nstdout: %q\nstderr: %q", r.stdout, r.stderr)
	}
}

func statsJSON(t *testing.T, o opts, ref string) (statsResult, result) {
	t.Helper()
	r := runEnv(t, o, "chat", "stats", ref, "--json")
	noSecret(t, r)
	var env statsEnvelope
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatalf("chat stats %s --json: stdout is not JSON: %v\n%q", ref, err, r.stdout)
	}
	if r.exit == 0 && env.Schema != 1 {
		t.Errorf("schema = %d, want 1", env.Schema)
	}
	return env.Result, r
}

func writePiStatsChat(t *testing.T, home, id, body string) string {
	t.Helper()
	header := jsonl(t, rec{"type": "session", "id": id, "cwd": "/w"})
	return writeFile(t, filepath.Join(home, ".pi", "agent", "sessions", "--w--", "2026-12-12T05-00-00-000Z_"+id+".jsonl"), header+body)
}

// writeModelCache writes a model cache entry for a shipped CLI, as `gig models`
// would have left it (an old entry is still served).
func writeModelCache(t *testing.T, stateHome, cli, reader, rows string) {
	t.Helper()
	body := fmt.Sprintf(`{"schema":1,"cli":%q,"fetched_at":"2026-12-01T00:00:00Z","discover":{"reader":%q},"default":"","models":%s}`,
		cli, reader, rows)
	writeFile(t, filepath.Join(stateHome, "gig", "models", cli+".json"), body)
}

func statsOpts(t *testing.T, home string, env ...string) opts {
	t.Helper()
	return chatOpts(t, home, append([]string{"XDG_STATE_HOME=" + filepath.Join(home, "state")}, env...)...)
}

func TestChatStats_AllEightCLIs(t *testing.T) {
	home := t.TempDir()
	writeUserGemini(t, home)
	stateHome := filepath.Join(home, "state")
	writeModelCache(t, stateHome, "kimi", "kimi", `[{"id":"kimi-for-coding","label":"","efforts":[],"default":false,"source":"tool","context_window":300000}]`)

	opencodeBin := t.TempDir()
	exportFile := filepath.Join(t.TempDir(), "export.json")
	overwrite(t, exportFile, `{"info":{"model":{"id":"fallback"}},"messages":[{"type":"user","content":"`+chatMarker+`"},`+
		`{"type":"assistant","content":"`+chatMarker+`","model":{"id":"gpt-x#high","providerID":"acme"},`+
		`"tokens":{"input":1000,"output":100,"reasoning":20,"cache":{"read":50,"write":30}},`+
		`"time":{"created":1796306439000,"firstToken":1796306440000,"completed":1796306446000}}]}`)
	overwrite(t, filepath.Join(opencodeBin, "opencode"), "#!/bin/sh\n/bin/cat \"$FAKE_OPENCODE_EXPORT\"\n")
	if err := os.Chmod(filepath.Join(opencodeBin, "opencode"), 0o755); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name     string
		ref      string
		setup    func()
		used     int
		model    string
		effort   string
		capacity int // 0 = null
		output   int // -1 = null
		tps      float64
	}{
		{name: "claude", ref: "claude:" + claudeID, used: 1000 + 200 + 50 + 99, model: "claude-opus-4-5", effort: "high", capacity: 200000, output: 99,
			setup: func() {
				p := writeClaudeChat(t, filepath.Join(home, ".claude"), "p", claudeID, "/w")
				overwrite(t, p, jsonl(t, rec{"type": "assistant", "timestamp": statsStamp, "isSidechain": false, "effort": "high", "message": rec{
					"model": "claude-opus-4-5", "usage": rec{"input_tokens": 1000, "cache_read_input_tokens": 200, "cache_creation_input_tokens": 50, "output_tokens": 99}}}))
			}},
		{name: "codex", ref: "codex:" + codexID, used: 20235, model: "gpt-6.2-sol", effort: "xhigh", capacity: 258400, output: 60,
			setup: func() {
				p := writeCodexChat(t, filepath.Join(home, ".codex"), codexID, "/w")
				overwrite(t, p, jsonl(t,
					rec{"type": "turn_context", "payload": rec{"model": "gpt-6.2-sol", "effort": "xhigh"}},
					rec{"timestamp": statsStamp, "type": "event_msg", "payload": rec{"type": "token_count", "info": rec{
						"last_token_usage":  rec{"total_tokens": 20235, "output_tokens": 52, "reasoning_output_tokens": 8},
						"total_token_usage": rec{"total_tokens": 20235}, "model_context_window": 258400}}}))
			}},
		{name: "pi", ref: "pi:" + piID, used: 87379, model: "google-vertex/gemini-4-argon", effort: "high", capacity: 1000000, output: 758, tps: 25,
			setup: func() {
				writePiStatsChat(t, home, piID, jsonl(t,
					rec{"type": "thinking_level_change", "thinkingLevel": "high"},
					rec{"type": "message", "timestamp": statsStamp, "message": rec{
						"role": "assistant", "provider": "google-vertex", "model": "gemini-4-argon", "durationMs": 30320,
						"usage": rec{"input": 86621, "output": 758, "reasoning": 100, "totalTokens": 87379}}}))
			}},
		{name: "kimi", ref: "kimi:" + kimiID, used: 32489, model: "kimi-for-coding", effort: "medium", capacity: 300000, output: 311, tps: 31.1,
			setup: func() {
				p := writeKimiChat(t, filepath.Join(home, ".kimi-code"), "wd_x_1", kimiID, "/w")
				overwrite(t, p, jsonl(t,
					rec{"type": "profile.bind", "thinkingEffort": "medium"},
					rec{"type": "turn.prompt", "time": int64(1796980799000)},
					rec{"type": "usage.record", "model": "kimi-for-coding", "time": int64(1796980809000), "usageScope": "turn",
						"usage": rec{"inputOther": 21299, "inputCacheRead": 0, "inputCacheCreation": 0, "output": 311}},
					rec{"type": "token_counting.measured", "tokens": 32489, "time": int64(1796980809500)}))
			}},
		{name: "copilot", ref: "copilot:" + copilotID, used: 21923, model: "gpt-5.1", capacity: 922000, output: 100, tps: 25,
			setup: func() {
				writeCopilotChat(t, filepath.Join(home, ".copilot"), copilotID, jsonl(t,
					rec{"type": "session.usage_record", "timestamp": statsStamp, "data": rec{"usage": rec{
						"model": "gpt-5.1", "inputTokens": 21823, "outputTokens": 100, "reasoningTokens": 0, "maxPromptTokens": 922000,
						"duration": 5000, "timeToFirstTokenMs": 1000.0}}}), "")
			}},
		{name: "agy", ref: "agy:" + agyID, used: 9429 + 10 + 19, model: "gemini-4-carbon", effort: "high", capacity: 1000000, output: 19,
			setup: func() {
				p := writeAgyChat(t, filepath.Join(home, ".gemini", "antigravity-cli", "brain"), agyID)
				overwrite(t, p, jsonl(t, rec{"type": "PLANNER_RESPONSE", "created_at": statsStamp, "model": "gemini-4-carbon-high",
					"input_tokens": 9429, "cache_read_tokens": 10, "output_tokens": 19}))
			}},
		{name: "gemini", ref: "gemini:" + geminiID, used: 1080, model: "gemini-3-pro", capacity: 1000000, output: 80,
			setup: func() {
				p := writeGeminiChat(t, filepath.Join(home, ".gemini"), "slug", geminiID)
				overwrite(t, p, jsonl(t, rec{"sessionId": geminiID}, rec{"type": "gemini", "timestamp": statsStamp, "model": "gemini-3-pro",
					"tokens": rec{"input": 1000, "output": 50, "cached": 200, "thoughts": 30, "tool": 0, "total": 1080}}))
			}},
		{name: "opencode", ref: "opencode:" + opencodeID, used: 1200, model: "acme/gpt-x", effort: "high", output: 120, tps: 20,
			setup: func() {}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.setup()
			o := statsOpts(t, home)
			if tc.name == "opencode" {
				// gig runs the CLI's own sanitizing export, found on PATH.
				o.env = []string{"PATH=" + opencodeBin, "XDG_STATE_HOME=" + stateHome, "FAKE_OPENCODE_EXPORT=" + exportFile}
			}
			got, r := statsJSON(t, o, tc.ref)
			wantSource := map[string]string{"codex": "reported", "copilot": "reported", "kimi": "catalog", "claude": "catalog", "pi": "inferred", "agy": "inferred", "gemini": "inferred"}[tc.name]
			if (got.CapacitySource == nil) != (wantSource == "") || got.CapacitySource != nil && *got.CapacitySource != wantSource {
				t.Errorf("capacity_source = %v, want %q", got.CapacitySource, wantSource)
			}
			if r.exit != 0 {
				t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
			}
			if got.Chat != tc.ref || got.CLI != tc.name || got.ID != strings.TrimPrefix(tc.ref, tc.name+":") {
				t.Errorf("identity = %+v", got)
			}
			if got.UsedTokens != tc.used {
				t.Errorf("used_tokens = %d, want %d", got.UsedTokens, tc.used)
			}
			if got.Model == nil || *got.Model != tc.model {
				t.Errorf("model = %v, want %q", got.Model, tc.model)
			}
			switch {
			case tc.effort == "" && got.Effort != nil:
				t.Errorf("effort = %q, want null", *got.Effort)
			case tc.effort != "" && (got.Effort == nil || *got.Effort != tc.effort):
				t.Errorf("effort = %v, want %q", got.Effort, tc.effort)
			}
			switch {
			case tc.capacity == 0 && got.CapacityTokens != nil:
				t.Errorf("capacity_tokens = %d, want null", *got.CapacityTokens)
			case tc.capacity != 0 && (got.CapacityTokens == nil || *got.CapacityTokens != tc.capacity):
				t.Errorf("capacity_tokens = %v, want %d", got.CapacityTokens, tc.capacity)
			}
			if got.OutputTokens == nil || *got.OutputTokens != tc.output {
				t.Errorf("output_tokens = %v, want %d", got.OutputTokens, tc.output)
			}
			switch {
			case tc.tps == 0 && got.TPS != nil:
				t.Errorf("tps = %v, want null", *got.TPS)
			case tc.tps != 0 && (got.TPS == nil || *got.TPS != tc.tps):
				t.Errorf("tps = %v, want %v", got.TPS, tc.tps)
			}
			if _, err := time.Parse(time.RFC3339, got.ObservedAt); err != nil {
				t.Errorf("observed_at = %q is not RFC3339", got.ObservedAt)
			}
			if tc.name != "kimi" && tc.name != "opencode" && got.ObservedAt != statsStamp {
				t.Errorf("observed_at = %q, want %q", got.ObservedAt, statsStamp)
			}
		})
	}
}

func TestChatStats_JSONShapeHasEveryFieldEvenWhenNull(t *testing.T) {
	home := t.TempDir()
	p := writeClaudeChat(t, filepath.Join(home, ".claude"), "p", claudeID, "/w")
	overwrite(t, p, jsonl(t, rec{"type": "assistant", "timestamp": statsStamp, "message": rec{
		"model": "mystery", "usage": rec{"input_tokens": 10, "output_tokens": 5}}}))
	r := runEnv(t, statsOpts(t, home), "chat", "stats", "claude:"+claudeID, "--json")
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	var env map[string]json.RawMessage
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatal(err)
	}
	var result map[string]json.RawMessage
	if err := json.Unmarshal(env["result"], &result); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"chat", "cli", "id", "model", "effort", "used_tokens", "capacity_tokens", "capacity_source", "output_tokens", "tps", "observed_at"} {
		if _, ok := result[key]; !ok {
			t.Errorf("result lacks %q: %s", key, r.stdout)
		}
	}
	if string(result["effort"]) != "null" || string(result["capacity_tokens"]) != "null" || string(result["capacity_source"]) != "null" || string(result["tps"]) != "null" {
		t.Errorf("unknown effort, capacity and tps must be null: %s", r.stdout)
	}
	var warnings []string
	if err := json.Unmarshal(env["warnings"], &warnings); err != nil || len(warnings) != 0 {
		t.Errorf("warnings = %s", env["warnings"])
	}
}

func TestChatStats_HumanLine(t *testing.T) {
	home := t.TempDir()
	writePiStatsChat(t, home, piID, jsonl(t, rec{"type": "message", "timestamp": "2026-12-12T05:07:46Z", "message": rec{
		"role": "assistant", "provider": "google-vertex", "model": "gemini-4-argon", "thinkingLevel": "high",
		"usage": rec{"input": 86621, "output": 758, "totalTokens": 87379}}}))
	r := runEnv(t, statsOpts(t, home), "chat", "stats", "pi:"+piID)
	noSecret(t, r)
	want := "pi:" + piID + "  87379/1000000 (8.7%)  out=758  model=google-vertex/gemini-4-argon  effort=high  2026-12-12T05:07:46Z\n" +
		"session  turns=1  in=86621  out=758  cost=$0.1159\n"
	if r.exit != 0 || r.stdout != want {
		t.Errorf("exit %d\nstdout %q\nwant   %q", r.exit, r.stdout, want)
	}

	// Without a capacity the "/capacity (%)" part is omitted; with a tps it is added.
	// Unknown model omits cost=.
	other := "01a268a0-bbfd-77ea-ad8a-ce2112670001"
	writePiStatsChat(t, home, other, jsonl(t, rec{"type": "message", "timestamp": "2026-12-12T05:07:46Z", "message": rec{
		"role": "assistant", "model": "unknown-model", "durationMs": 4000,
		"usage": rec{"input": 100, "output": 100, "totalTokens": 200}}}))
	r = runEnv(t, statsOpts(t, home), "chat", "stats", "pi:"+other)
	want = "pi:" + other + "  200  out=100  model=unknown-model  tps=25  2026-12-12T05:07:46Z\n" +
		"session  turns=1  in=100  out=100  duration=4s\n"
	if r.exit != 0 || r.stdout != want {
		t.Errorf("exit %d\nstdout %q\nwant   %q", r.exit, r.stdout, want)
	}
}

func TestChatStats_NoMeasurementIsExit1(t *testing.T) {
	home := t.TempDir()
	cases := map[string]func(){
		"no assistant turn": func() {
			overwrite(t, writeClaudeChat(t, filepath.Join(home, ".claude"), "p", claudeID, "/w"), jsonl(t, rec{"type": "user"}))
		},
		"compaction after the last turn": func() {
			overwrite(t, writeClaudeChat(t, filepath.Join(home, ".claude"), "p", claudeID, "/w"), jsonl(t,
				rec{"type": "assistant", "timestamp": statsStamp, "message": rec{"model": "m", "usage": rec{"input_tokens": 10, "output_tokens": 5}}},
				rec{"type": "system", "subtype": "compact_boundary"}))
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			setup()
			r := runEnv(t, statsOpts(t, home), "chat", "stats", "claude:"+claudeID)
			noSecret(t, r)
			if r.exit != 1 || r.stdout != "" || !strings.Contains(r.stderr, "no") {
				t.Errorf("exit %d, stdout %q, stderr %q; want exit 1, empty stdout, a message", r.exit, r.stdout, r.stderr)
			}
			j := runEnv(t, statsOpts(t, home), "chat", "stats", "claude:"+claudeID, "--json")
			if j.exit != 1 || !strings.Contains(j.stdout, `"operational"`) {
				t.Errorf("--json: exit %d, stdout %q; want an operational error envelope", j.exit, j.stdout)
			}
			noSecret(t, j)
		})
	}
}

func TestChatStats_NotFoundNoLocatorAndUsage(t *testing.T) {
	home := t.TempDir()
	if r := runEnv(t, statsOpts(t, home), "chat", "stats", "claude:"+claudeID); r.exit != 1 || !strings.Contains(r.stderr, "not found") {
		t.Errorf("missing chat: exit %d, stderr %q", r.exit, r.stderr)
	}
	writeCLI(t, home, "nolocate", "start: [nolocate]\nchat: {id: '[a-z0-9-]+', resume: ['--r', '{id}']}\n")
	if r := runEnv(t, statsOpts(t, home), "chat", "stats", "nolocate:abc"); r.exit != 1 || !strings.Contains(r.stderr, "cannot locate nolocate chats") {
		t.Errorf("no locator: exit %d, stderr %q", r.exit, r.stderr)
	}
	for _, args := range [][]string{
		{"chat", "stats"},
		{"chat", "stats", "nocolon"},
		{"chat", "stats", ":abc"},
		{"chat", "stats", "claude:"},
		{"chat", "stats", "claude:" + claudeID, "extra"},
		{"chat", "stats", "claud:" + claudeID},
		{"chat", "stats", "nope:" + claudeID},
		{"chat", "stats", "claude:../x"},
		{"chat", "stats", "claude:not-a-uuid"},
		{"chat", "stats", "copilot:short"},
	} {
		t.Run(strings.Join(args[2:], " "), func(t *testing.T) {
			if r := runEnv(t, statsOpts(t, home), args...); r.exit != 2 {
				t.Errorf("exit %d, stderr %q; want 2", r.exit, r.stderr)
			}
		})
	}
	// A usage error under --json is an error envelope on stdout.
	r := runEnv(t, statsOpts(t, home), "chat", "stats", "nocolon", "--json")
	if r.exit != 2 || !strings.Contains(r.stdout, `"usage"`) {
		t.Errorf("--json usage error: exit %d, stdout %q", r.exit, r.stdout)
	}
}

func TestChatStats_OnlyTheTailIsRead(t *testing.T) {
	home := t.TempDir()
	// A transcript far larger than the tail bound whose last record is a turn:
	// the first (cut) line must not break parsing.
	var b strings.Builder
	big := jsonl(t, rec{"type": "user", "pad": strings.Repeat("y", 4096)})
	for b.Len() < 3<<20 {
		b.WriteString(big)
	}
	b.WriteString(jsonl(t, rec{"type": "assistant", "timestamp": statsStamp, "message": rec{
		"model": "claude-opus-4-5", "usage": rec{"input_tokens": 7, "output_tokens": 3}}}))
	overwrite(t, writeClaudeChat(t, filepath.Join(home, ".claude"), "p", claudeID, "/w"), b.String())
	got, r := statsJSON(t, statsOpts(t, home), "claude:"+claudeID)
	if r.exit != 0 || got.UsedTokens != 10 {
		t.Errorf("exit %d, result %+v, stderr %q", r.exit, got, r.stderr)
	}
}

func TestChatStats_NeverLeaksContentOnFailure(t *testing.T) {
	home := t.TempDir()
	overwrite(t, writeClaudeChat(t, filepath.Join(home, ".claude"), "p", claudeID, "/w"), "{\"content\":\""+chatMarker+"\"\n"+chatMarker+"\n")
	for _, args := range [][]string{
		{"chat", "stats", "claude:" + claudeID},
		{"chat", "stats", "claude:" + claudeID, "--json"},
	} {
		r := runEnv(t, statsOpts(t, home), args...)
		noSecret(t, r)
		if r.exit != 1 {
			t.Errorf("%v: exit %d, want 1", args, r.exit)
		}
	}
}

func TestChatStats_HelpAndCompletion(t *testing.T) {
	r := runEnv(t, opts{}, "chat", "stats", "--help")
	if r.exit != 0 || !strings.Contains(r.stdout, "<cli>:<id>") || !strings.Contains(r.stdout, "--json") {
		t.Errorf("help: exit %d, stdout %q", r.exit, r.stdout)
	}
	if h := runEnv(t, opts{}, "chat", "--help"); !strings.Contains(h.stdout, "stats") {
		t.Errorf("chat --help does not list stats: %q", h.stdout)
	}
}

func TestChatStats_CumulativeSessionJSONAndStreaming(t *testing.T) {
	home := t.TempDir()
	// Multi-turn > 2 MiB Claude transcript: turn 1 before the 2 MiB tail, turn 2 at end.
	var b strings.Builder
	b.WriteString(jsonl(t,
		rec{"type": "user", "timestamp": "2026-12-19T10:00:00Z"},
		rec{"type": "assistant", "timestamp": "2026-12-19T10:01:00Z", "isSidechain": false, "message": rec{
			"model": "claude-opus-4-6", "usage": rec{"input_tokens": 1000, "cache_read_input_tokens": 2000, "cache_creation_input_tokens": 500, "output_tokens": 100}}},
	))
	pad := jsonl(t, rec{"type": "user", "pad": strings.Repeat("y", 4096)})
	for b.Len() < 3<<20 {
		b.WriteString(pad)
	}
	b.WriteString(jsonl(t, rec{"type": "assistant", "timestamp": "2026-12-19T10:05:00Z", "isSidechain": false, "effort": "high", "message": rec{
		"model": "claude-opus-4-6", "usage": rec{"input_tokens": 2000, "cache_read_input_tokens": 3000, "cache_creation_input_tokens": 0, "output_tokens": 200}}}))
	overwrite(t, writeClaudeChat(t, filepath.Join(home, ".claude"), "p", claudeID, "/w"), b.String())

	got, r := statsJSON(t, statsOpts(t, home), "claude:"+claudeID)
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if got.UsedTokens != 5200 {
		t.Errorf("used_tokens = %d, want 5200 (latest turn)", got.UsedTokens)
	}
	if got.Session == nil {
		t.Fatal("session is nil")
	}
	if got.Session.Turns != 2 || got.Session.InputTokens != 3000 || got.Session.OutputTokens != 300 ||
		got.Session.CacheReadTokens != 5000 || got.Session.CacheWriteTokens != 500 {
		t.Errorf("session totals = %+v", got.Session)
	}
	if got.Session.DurationMs == nil || *got.Session.DurationMs != 300000 {
		t.Errorf("duration_ms = %v, want 300000", got.Session.DurationMs)
	}
	if got.Session.CostSource == nil || *got.Session.CostSource != "family_table" || got.Session.EstimatedCostUSD == nil {
		t.Errorf("cost = (%v, %v)", got.Session.CostSource, got.Session.EstimatedCostUSD)
	}
}

