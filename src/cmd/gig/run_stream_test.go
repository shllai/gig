package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
)

type streamEventJSON struct {
	Schema         int    `json:"schema"`
	Type           string `json:"type"`
	CLI            string `json:"cli"`
	Role           string `json:"role"`
	Model          string `json:"model"`
	Effort         string `json:"effort"`
	Transport      string `json:"transport"`
	SessionID      string `json:"session_id"`
	Text           string `json:"text"`
	ID             string `json:"id"`
	Name           string `json:"name"`
	Title          string `json:"title"`
	Status         string `json:"status"`
	InputTokens    *int   `json:"input_tokens"`
	OutputTokens   *int   `json:"output_tokens"`
	CapacityTokens *int   `json:"capacity_tokens"`
	ExitCode       *int   `json:"exit_code"`
	StopReason     string `json:"stop_reason"`
	Message        string `json:"message"`
}

func parseStreamEvents(t *testing.T, stdout string) []streamEventJSON {
	t.Helper()
	var events []streamEventJSON
	for _, line := range strings.Split(strings.TrimSpace(stdout), "\n") {
		if line == "" {
			continue
		}
		var ev streamEventJSON
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("invalid NDJSON line %q: %v", line, err)
		}
		if ev.Schema != 1 {
			t.Errorf("schema = %d, want 1 in %q", ev.Schema, line)
		}
		events = append(events, ev)
	}
	return events
}

// installFakeACP writes a fake ACP stdio server script at <f.bin>/<name> that
// logs received JSON-RPC frames to <f.rec>/acp.log and streams thought, tool,
// permission request, text, and usage events.
func installFakeACP(t *testing.T, f *fakeEnv, name string) {
	t.Helper()
	script := `#!/bin/sh
rec="$GIG_FAKE_REC"
for a in "$@"; do printf '%s\0' "$a" >> "$rec/argv"; done
if [ -n "$GIG_FAKE_ACP_WAIT" ]; then
  : > "$rec/ready"
fi
while IFS= read -r line; do
  printf '%s\n' "$line" >> "$rec/acp.log"
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1,"agentInfo":{"name":"fake-acp","version":"1.0"}}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"ses_fake_1","configOptions":[{"id":"model","category":"model","currentValue":"m-def","options":[{"value":"m-def","name":"Default"}]},{"id":"mode","category":"mode","currentValue":"code","options":[{"value":"code","name":"Code"},{"value":"plan","name":"Plan"}]},{"id":"permissions","category":"permissions","currentValue":"ask","options":[{"value":"ask","name":"Ask"},{"value":"on","name":"On"}]}]}}\n' "$id"
      ;;
    *'"method":"session/set_config_option"'*|*'"method":"session/set_model"'*|*'"method":"session/set_mode"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id"
      ;;
    *'"method":"session/prompt"'*)
      if [ -n "$GIG_FAKE_ACP_WAIT" ]; then
        continue
      fi
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses_fake_1","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"thinking"}}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses_fake_1","update":{"sessionUpdate":"tool_call","toolCallId":"c1","kind":"read","title":"Read README.md","status":"in_progress"}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses_fake_1","update":{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"completed"}}}\n'
      printf '{"jsonrpc":"2.0","id":77,"method":"session/request_permission","params":{"sessionId":"ses_fake_1","toolCall":{"toolCallId":"c2","title":"Run shell"},"options":[{"optionId":"allow_once","name":"Allow","kind":"allow_once"},{"optionId":"reject_once","name":"Reject","kind":"reject_once"}]}}\n'
      IFS= read -r perm_reply
      printf 'PERM:%s\n' "$perm_reply" >> "$rec/acp.log"
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses_fake_1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Summary done."}}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"ses_fake_1","update":{"sessionUpdate":"usage_update","used":120,"size":200000}}}\n'
      printf '{"jsonrpc":"2.0","id":%s,"result":{"stopReason":"end_turn","usage":{"inputTokens":120,"outputTokens":40,"capacityTokens":200000}}}\n' "$id"
      ;;
    *'"method":"session/cancel"'*)
      echo CANCELLED >> "$rec/acp.log"
      exit 0
      ;;
  esac
done
`
	if err := os.WriteFile(filepath.Join(f.bin, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestRunStream_ACPTransportEventsAndApproval(t *testing.T) {
	for _, approval := range []string{"bypass", "ask"} {
		t.Run("approval-"+approval, func(t *testing.T) {
			f := newFake(t)
			installFakeACP(t, f, "opencode")
			r := runEnv(t, f.opts(), "run", "worker", "-c", "opencode", "--approval", approval, "--stream", "summarize")
			if r.exit != 0 {
				t.Fatalf("exit %d, stderr=%q, stdout=%q", r.exit, r.stderr, r.stdout)
			}
			events := parseStreamEvents(t, r.stdout)
			var types []string
			for _, ev := range events {
				types = append(types, ev.Type)
			}
			wantTypes := []string{"start", "thought", "tool_start", "tool_end", "text", "usage", "usage", "done"}
			if approval == "ask" {
				wantTypes = []string{"start", "thought", "tool_start", "tool_end", "error", "text", "usage", "usage", "done"}
			}
			if !reflect.DeepEqual(types, wantTypes) {
				t.Fatalf("types = %v, want %v\nstdout:\n%s", types, wantTypes, r.stdout)
			}
			start := events[0]
			if start.CLI != "opencode" || start.Role != "worker" || start.Transport != "acp" || start.SessionID != "ses_fake_1" {
				t.Errorf("start = %+v", start)
			}
			done := events[len(events)-1]
			if done.ExitCode == nil || *done.ExitCode != 0 || done.StopReason != "end_turn" {
				t.Errorf("done = %+v", done)
			}
			acpLog := f.read("acp.log")
			if approval == "bypass" {
				if !strings.Contains(acpLog, `"optionId":"allow_once"`) {
					t.Errorf("bypass permission log:\n%s", acpLog)
				}
			} else {
				if !strings.Contains(acpLog, `"optionId":"reject_once"`) {
					t.Errorf("ask permission log:\n%s", acpLog)
				}
			}
		})
	}
}

func TestRunStream_FallbackToCLIWhenACPBinaryAbsent(t *testing.T) {
	f := newFake(t)
	// Install claude, do NOT install claude-agent-acp on PATH.
	f.agent("claude")
	r := runEnv(t, f.opts("GIG_FAKE_EXIT=0"), "run", "worker", "-c", "claude", "--stream", "summarize")
	if r.exit != 0 || r.stderr != "err" {
		t.Fatalf("exit %d, stderr %q, stdout %q", r.exit, r.stderr, r.stdout)
	}
	events := parseStreamEvents(t, r.stdout)
	if len(events) != 3 {
		t.Fatalf("events = %+v, want [start text done]", events)
	}
	if events[0].Type != "start" || events[0].Transport != "cli" || events[0].CLI != "claude" || events[0].SessionID != "" {
		t.Errorf("start = %+v", events[0])
	}
	if events[1].Type != "text" || events[1].Text != "out" {
		t.Errorf("text = %+v", events[1])
	}
	if events[2].Type != "done" || events[2].ExitCode == nil || *events[2].ExitCode != 0 || events[2].StopReason != "end_turn" {
		t.Errorf("done = %+v", events[2])
	}

	// Non-zero exit propagation.
	r = runEnv(t, f.opts("GIG_FAKE_EXIT=9"), "run", "worker", "-c", "claude", "--stream", "summarize")
	if r.exit != 9 {
		t.Fatalf("exit = %d, want 9", r.exit)
	}
	events = parseStreamEvents(t, r.stdout)
	last := events[len(events)-1]
	if last.Type != "done" || last.ExitCode == nil || *last.ExitCode != 9 || last.StopReason != "error" {
		t.Errorf("non-zero done = %+v", last)
	}
}

func TestRunStream_SignalForwarding(t *testing.T) {
	t.Run("acp", func(t *testing.T) {
		f := newFake(t)
		installFakeACP(t, f, "opencode")
		p := startEnv(t, f.opts("GIG_FAKE_ACP_WAIT=1"), "run", "worker", "-c", "opencode", "--stream", "wait")
		ready := filepath.Join(f.rec, "ready")
		deadline := time.Now().Add(10 * time.Second)
		for {
			if _, err := os.Stat(ready); err == nil {
				break
			}
			if time.Now().After(deadline) {
				p.cmd.Process.Kill()
				t.Fatalf("ACP server never ready: %+v", p.wait())
			}
			time.Sleep(10 * time.Millisecond)
		}
		if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		r := p.wait()
		if r.exit != 128+int(syscall.SIGTERM) {
			t.Errorf("exit = %d, want %d (stderr=%q)", r.exit, 128+int(syscall.SIGTERM), r.stderr)
		}
		events := parseStreamEvents(t, r.stdout)
		last := events[len(events)-1]
		if last.Type != "done" || last.StopReason != "cancelled" || last.ExitCode == nil || *last.ExitCode != r.exit {
			t.Errorf("done = %+v", last)
		}
	})

	t.Run("cli", func(t *testing.T) {
		f := newFake(t)
		f.agent("claude")
		p := startEnv(t, f.opts("GIG_FAKE_WAIT=1", "GIG_FAKE_TERM_EXIT=4"), "run", "worker", "-c", "claude", "--stream", "wait")
		ready := filepath.Join(f.rec, "ready")
		deadline := time.Now().Add(10 * time.Second)
		for {
			if _, err := os.Stat(ready); err == nil {
				break
			}
			if time.Now().After(deadline) {
				p.cmd.Process.Kill()
				t.Fatalf("CLI agent never ready: %+v", p.wait())
			}
			time.Sleep(10 * time.Millisecond)
		}
		if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		r := p.wait()
		if r.exit != 4 {
			t.Errorf("exit = %d, want 4 (stderr=%q)", r.exit, r.stderr)
		}
		events := parseStreamEvents(t, r.stdout)
		last := events[len(events)-1]
		if last.Type != "done" || last.ExitCode == nil || *last.ExitCode != 4 {
			t.Errorf("done = %+v", last)
		}
	})
}

func TestRunStream_PreLaunchErrorsAndNonStreamByteIdentical(t *testing.T) {
	f := newFake(t)
	f.agent("claude")
	writeCLI(t, f.home, "needsacp", `description: needs acp env
start: [claude]
run: [claude, -p]
acp:
  argv: [claude]
  env:
    ACP_TOKEN: $MISSING_ACP_TOKEN
`)
	r := runEnv(t, f.opts(), "run", "worker", "-c", "needsacp", "--stream", "--json", "hi")
	if r.exit != 1 {
		t.Fatalf("exit = %d, want 1", r.exit)
	}
	code, msg := errorEnvelope(t, r)
	if code != "operational" || !strings.Contains(msg, "$MISSING_ACP_TOKEN") {
		t.Errorf("error envelope = %q / %q", code, msg)
	}

	// Without --stream, gig run is byte-identical.
	plain := runEnv(t, f.opts(), "run", "worker", "-c", "claude", "summarize")
	if plain != (result{stdout: "out", stderr: "err", exit: 0}) {
		t.Errorf("non-stream run = %+v", plain)
	}
}
