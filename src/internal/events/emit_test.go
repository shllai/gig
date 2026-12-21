package events

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sahil87/gig/internal/clis"
)

func loadTestDefs(t *testing.T) *clis.Set {
	t.Helper()
	defs, err := clis.Load(t.TempDir())
	if err != nil {
		t.Fatalf("clis.Load: %v", err)
	}
	return defs
}

func TestNormalizeEvent_ClaudeCodexAgyPi(t *testing.T) {
	defs := loadTestDefs(t)
	now := time.Date(2026, 12, 20, 3, 45, 12, 345678900, time.UTC)
	pid := 48123

	t.Run("claude tool_start", func(t *testing.T) {
		def, err := defs.Lookup("claude")
		if err != nil {
			t.Fatal(err)
		}
		stdin := []byte(`{"session_id":"6f1c2a9e-0000-4000-8000-000000000001","source":"startup","tool_name":"Bash"}`)
		ev := NormalizeEvent("claude", "tool_start", stdin, def, &pid, now)
		if ev.Schema != 1 || ev.CLI != "claude" || ev.Moment != "tool_start" {
			t.Errorf("header = %+v", ev)
		}
		if ev.SessionID != "6f1c2a9e-0000-4000-8000-000000000001" {
			t.Errorf("session_id = %q", ev.SessionID)
		}
		if ev.Chat != "claude:6f1c2a9e-0000-4000-8000-000000000001" {
			t.Errorf("chat = %q", ev.Chat)
		}
		if ev.Source != "startup" || ev.MidTurn || ev.Idle || ev.Cancelled {
			t.Errorf("flags = source:%q mid_turn:%v idle:%v cancelled:%v", ev.Source, ev.MidTurn, ev.Idle, ev.Cancelled)
		}
		if ev.PID == nil || *ev.PID != 48123 {
			t.Errorf("pid = %v, want 48123", ev.PID)
		}
		if ev.ObservedAt != "2026-12-20T03:45:12.345Z" {
			t.Errorf("observed_at = %q", ev.ObservedAt)
		}
		if ev.Raw["tool_name"] != "Bash" {
			t.Errorf("raw = %v", ev.Raw)
		}
	})

	t.Run("codex session_start mid_turn compact", func(t *testing.T) {
		def, err := defs.Lookup("codex")
		if err != nil {
			t.Fatal(err)
		}
		stdin := []byte(`{"session_id":"550e8400-e29b-41d4-a716-446655440000","source":"compact"}`)
		ev := NormalizeEvent("codex", "session_start", stdin, def, nil, now)
		if !ev.MidTurn || ev.Source != "compact" {
			t.Errorf("codex compact = mid_turn:%v source:%q, want true/compact", ev.MidTurn, ev.Source)
		}
		if ev.Chat != "codex:550e8400-e29b-41d4-a716-446655440000" {
			t.Errorf("chat = %q", ev.Chat)
		}
		if ev.PID != nil {
			t.Errorf("pid = %v, want nil", ev.PID)
		}

		// Non-mid-turn source.
		evStart := NormalizeEvent("codex", "session_start", []byte(`{"session_id":"550e8400-e29b-41d4-a716-446655440000","source":"startup"}`), def, nil, now)
		if evStart.MidTurn {
			t.Error("startup source should have mid_turn=false")
		}
	})

	t.Run("agy idle fullyIdle and USER_CANCELED", func(t *testing.T) {
		def, err := defs.Lookup("agy")
		if err != nil {
			t.Fatal(err)
		}
		stdin := []byte(`{"conversationId":"550e8400-e29b-41d4-a716-446655440000","fullyIdle":false,"terminationReason":"USER_CANCELED"}`)
		ev := NormalizeEvent("agy", "idle", stdin, def, nil, now)
		if ev.Idle || !ev.Cancelled || ev.SessionID != "550e8400-e29b-41d4-a716-446655440000" {
			t.Errorf("agy canceled = %+v", ev)
		}

		evTrue := NormalizeEvent("agy", "idle", []byte(`{"conversationId":"abc-123","fullyIdle":true}`), def, nil, now)
		if !evTrue.Idle || evTrue.Cancelled {
			t.Errorf("agy fullyIdle=true = %+v", evTrue)
		}
		// "abc-123" fails agy's UUID chat.id regex -> session_id kept, chat empty.
		if evTrue.SessionID != "abc-123" || evTrue.Chat != "" {
			t.Errorf("agy invalid chat id = session_id:%q chat:%q", evTrue.SessionID, evTrue.Chat)
		}
	})

	t.Run("pi ordinary idle without idle_field", func(t *testing.T) {
		def, err := defs.Lookup("pi")
		if err != nil {
			t.Fatal(err)
		}
		ev := NormalizeEvent("pi", "idle", []byte(`{"session_id":"550e8400-e29b-41d4-a716-446655440000"}`), def, nil, now)
		if !ev.Idle {
			t.Error("pi idle should be true")
		}
		evTurn := NormalizeEvent("pi", "turn_start", []byte(`{}`), def, nil, now)
		if evTurn.Idle {
			t.Error("non-idle moment should have idle=false")
		}
	})

	t.Run("invalid or empty JSON omits raw", func(t *testing.T) {
		def, _ := defs.Lookup("claude")
		for _, in := range [][]byte{nil, []byte(""), []byte("not json"), []byte("[1,2,3]"), []byte("null")} {
			ev := NormalizeEvent("claude", "idle", in, def, nil, now)
			if ev.Raw != nil {
				t.Errorf("input %q produced non-nil raw: %v", in, ev.Raw)
			}
			b, err := json.Marshal(ev)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(b, []byte(`"raw"`)) {
				t.Errorf("marshaled JSON for %q must omit raw: %s", in, b)
			}
		}
	})
}

type failReader struct{}

func (failReader) Read([]byte) (int, error) {
	return 0, errors.New("stdin must not be read when no subscriber matches")
}

func TestEmit_FastPathsAndCaps(t *testing.T) {
	defs := loadTestDefs(t)
	root := t.TempDir()

	// Zero subscribers: Stdin must not be read.
	Emit(EmitOptions{
		CLI:       "claude",
		Moment:    "idle",
		Stdin:     failReader{},
		Root:      root,
		LookupDef: defs.Lookup,
		EnvLookup: func(string) string { return "" },
	})

	// Subscribe only to codex; emit for claude -> still zero matching subscribers -> Stdin not read.
	if err := WriteSubscriber(root, "codex-only", Subscriber{
		Argv: []string{"false"},
		CLIs: []string{"codex"},
	}); err != nil {
		t.Fatal(err)
	}
	Emit(EmitOptions{
		CLI:       "claude",
		Moment:    "idle",
		Stdin:     failReader{},
		Root:      root,
		LookupDef: defs.Lookup,
		EnvLookup: func(string) string { return "" },
	})

	// Subscribe to claude, test GIG_HOOKS_DISABLED short-circuit without reading stdin.
	if err := WriteSubscriber(root, "claude-sub", Subscriber{
		Argv:    []string{"false"},
		Moments: []string{"idle"},
		CLIs:    []string{"claude"},
	}); err != nil {
		t.Fatal(err)
	}
	Emit(EmitOptions{
		CLI:       "claude",
		Moment:    "idle",
		Stdin:     failReader{},
		Root:      root,
		LookupDef: defs.Lookup,
		EnvLookup: func(k string) string {
			if k == "GIG_HOOKS_DISABLED" {
				return "1"
			}
			return ""
		},
	})

	// Oversized (>1 MiB) stdin is truncated cleanly and does not fail delivery.
	outFile := filepath.Join(t.TempDir(), "out.json")
	subScript := filepath.Join(t.TempDir(), "capture.sh")
	if err := os.WriteFile(subScript, []byte("#!/bin/sh\ncat > \""+outFile+"\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := WriteSubscriber(root, "claude-sub", Subscriber{
		Argv: []string{subScript},
	}); err != nil {
		t.Fatal(err)
	}
	oversized := bytes.Repeat([]byte("A"), MaxEmitStdin+4096)
	Emit(EmitOptions{
		CLI:       "claude",
		Moment:    "idle",
		Stdin:     bytes.NewReader(oversized),
		Root:      root,
		LookupDef: defs.Lookup,
		EnvLookup: func(string) string { return "" },
	})
	captured, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("subscriber did not receive event: %v", err)
	}
	var got NormalizedEvent
	if err := json.Unmarshal(captured, &got); err != nil {
		t.Fatalf("subscriber received invalid JSON: %v\n%s", err, captured)
	}
	if got.CLI != "claude" || got.Moment != "idle" || !got.Idle || got.Raw != nil {
		t.Errorf("unexpected normalized event for oversized non-JSON: %+v", got)
	}
	if strings.Contains(string(captured), "AAAA") {
		t.Error("oversized raw non-JSON bytes leaked into output")
	}
}
