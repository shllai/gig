package launch

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/sahil87/gig/internal/acp"
	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/resolve"
)

func streamDecision(acpArgv []string, env, acpEnv map[string]string) resolve.Decision {
	return resolve.Decision{
		CLI:    "fake",
		Role:   "worker",
		Model:  "m1",
		Effort: "high",
		Command: resolve.Command{
			Start:  []string{"agentx", "--start"},
			Run:    []string{"agentx", "--run"},
			ACP:    acpArgv,
			Prompt: clis.PromptStdin,
		},
		Env:    env,
		ACPEnv: acpEnv,
		Can:    clis.Can{Run: true, ACP: len(acpArgv) > 0},
	}
}

func decodeNDJSON(t *testing.T, data string) []acp.StreamEvent {
	t.Helper()
	var events []acp.StreamEvent
	for _, line := range strings.Split(strings.TrimSpace(data), "\n") {
		if line == "" {
			continue
		}
		var ev acp.StreamEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("invalid NDJSON line %q: %v", line, err)
		}
		if ev.Schema != acp.SchemaVersion {
			t.Errorf("schema = %d, want %d on %q", ev.Schema, acp.SchemaVersion, line)
		}
		events = append(events, ev)
	}
	return events
}

func TestPrepareStream_SelectsACPAndFallsBackToCLI(t *testing.T) {
	dir := t.TempDir()
	agentx := filepath.Join(dir, "agentx")
	acpBin := filepath.Join(dir, "agentx-acp")
	for _, p := range []string{agentx, acpBin} {
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)

	// With agentx-acp on PATH -> ACP transport, merged env (ACP overrides base).
	d := streamDecision(
		[]string{"agentx-acp", "--stdio"},
		map[string]string{"SHARED": "$BASE_VAL", "BASE_ONLY": "1"},
		map[string]string{"SHARED": "$ACP_VAL", "ACP_ONLY": "$ACP_SRC"},
	)
	sl, err := PrepareStream(d, []string{"--extra"}, []string{"BASE_VAL=base", "ACP_VAL=acp", "ACP_SRC=src"}, dir)
	if err != nil {
		t.Fatalf("PrepareStream ACP: %v", err)
	}
	if sl.Transport() != acp.TransportACP {
		t.Errorf("transport = %q, want acp", sl.Transport())
	}
	if !reflect.DeepEqual(sl.Argv(), []string{"agentx-acp", "--stdio", "--extra"}) {
		t.Errorf("acp argv = %v", sl.Argv())
	}
	if !reflect.DeepEqual(sl.Env(), []string{"BASE_VAL=base", "ACP_VAL=acp", "ACP_SRC=src", "ACP_ONLY=src", "BASE_ONLY=1", "SHARED=acp"}) {
		t.Errorf("merged env = %v", sl.Env())
	}

	// Remove agentx-acp -> transparent fallback to CLI transport.
	if err := os.Remove(acpBin); err != nil {
		t.Fatal(err)
	}
	sl, err = PrepareStream(d, []string{"--extra"}, []string{"BASE_VAL=base"}, dir)
	if err != nil {
		t.Fatalf("PrepareStream fallback: %v", err)
	}
	if sl.Transport() != acp.TransportCLI {
		t.Errorf("transport = %q, want cli", sl.Transport())
	}
	if !reflect.DeepEqual(sl.Argv(), []string{"agentx", "--run", "--extra"}) {
		t.Errorf("cli argv = %v", sl.Argv())
	}
}

func TestPrepareStream_MissingACPEnvRefFailsCleanly(t *testing.T) {
	dir := onlyOnPath(t, "agentx-acp")
	_ = dir
	d := streamDecision([]string{"agentx-acp"}, nil, map[string]string{"TOKEN": "$MISSING_TOKEN"})
	_, err := PrepareStream(d, nil, []string{"SECRET=dont-leak"}, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "$MISSING_TOKEN") || !strings.Contains(err.Error(), "TOKEN") {
		t.Fatalf("err = %v, want missing $MISSING_TOKEN", err)
	}
	if strings.Contains(err.Error(), "dont-leak") {
		t.Errorf("error leaked env value: %v", err)
	}
}

func TestStreamCLI_UTF8BoundarySafeChunkingAndStderrExit(t *testing.T) {
	dir := t.TempDir()
	// Script writes multi-byte UTF-8 split across separate writes with a delay
	// so partial runes arrive in distinct reads, plus stderr, and exits 7.
	script := filepath.Join(dir, "agentx")
	body := `#!/bin/sh
printf '\360\237'
/bin/sleep 0.05
printf '\232\200 héllo\n'
printf 'child err\n' >&2
exit 7
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)

	d := streamDecision(nil, nil, nil)
	sl, err := PrepareStream(d, nil, os.Environ(), dir)
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	prompt := "go"
	code, err := sl.Run(context.Background(), strings.NewReader(""), &stdout, &stderr, "0.2.0", &prompt)
	if err != nil {
		t.Fatalf("Run err: %v", err)
	}
	if code != 7 {
		t.Errorf("exit code = %d, want 7", code)
	}
	if stderr.String() != "child err\n" {
		t.Errorf("stderr = %q, want child err\\n", stderr.String())
	}

	events := decodeNDJSON(t, stdout.String())
	if len(events) < 3 {
		t.Fatalf("events = %+v", events)
	}
	if events[0].Type != acp.EventStart || events[0].Transport != acp.TransportCLI {
		t.Errorf("first event = %+v", events[0])
	}
	var textBuf strings.Builder
	for _, ev := range events[1 : len(events)-1] {
		if ev.Type != acp.EventText {
			t.Errorf("unexpected middle event: %+v", ev)
		}
		if !utf8.ValidString(ev.Text) {
			t.Errorf("text event split UTF-8 rune: %q (%x)", ev.Text, []byte(ev.Text))
		}
		textBuf.WriteString(ev.Text)
	}
	if textBuf.String() != "🚀 héllo\n" {
		t.Errorf("reconstructed text = %q, want %q", textBuf.String(), "🚀 héllo\n")
	}
	last := events[len(events)-1]
	if last.Type != acp.EventDone || last.ExitCode == nil || *last.ExitCode != 7 || last.StopReason != acp.StopReasonError {
		t.Errorf("last event = %+v", last)
	}
}

func TestStreamCLI_SpawnFailureEmitsNoOrphanStart(t *testing.T) {
	dir := t.TempDir()
	badBin := filepath.Join(dir, "agentx")
	// Non-ELF/no-shebang invalid executable passes LookPath(+x) but fails cmd.Start() with ENOEXEC.
	if err := os.WriteFile(badBin, []byte{0x00, 0x01, 0x02, 0x03}, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)

	d := streamDecision(nil, nil, nil)
	sl, err := PrepareStream(d, nil, os.Environ(), dir)
	if err != nil {
		t.Fatalf("PrepareStream: %v", err)
	}
	var stdout, stderr bytes.Buffer
	prompt := "go"
	_, err = sl.Run(context.Background(), strings.NewReader(""), &stdout, &stderr, "0.2.0", &prompt)
	if err == nil {
		t.Fatal("expected spawn error, got nil")
	}
	if stdout.Len() != 0 {
		t.Errorf("spawn failure emitted orphan stdout: %q", stdout.String())
	}
}

func TestExplainAuth(t *testing.T) {
	s := &StreamLaunch{decision: resolve.Decision{
		CLI: "agy", Login: []string{"agy", "login"}, ACPAuth: map[string]string{"GEMINI_API_KEY": "gemini-api-key"},
	}}
	got := s.explainAuth(&acp.RPCError{Method: "session/new", Code: -32000, Message: "Authentication required"}).Error()
	want := "acp session/new: rpc error -32000: Authentication required; agy is not signed in: run `agy login` or set GEMINI_API_KEY in gig's environment"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	other := &acp.RPCError{Method: "session/new", Code: -32603, Message: "Internal error"}
	if got := s.explainAuth(other); got != error(other) {
		t.Errorf("unrelated error changed to %v", got)
	}
}
