package models

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/proc"
)

func fakeACPScript(t *testing.T, sessionResponse string) string {
	t.Helper()
	return script(t, `
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1,"agentInfo":{"name":"fake","version":"1.0"}}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":%s}\n' "$id" '`+sessionResponse+`'
      ;;
  esac
done
`)
}

func acpDef(name, scriptPath string, env, acpEnv map[string]string) *clis.Definition {
	return &clis.Definition{
		Name:     name,
		Start:    []string{name},
		Env:      env,
		Roles:    map[string]clis.RoleEntry{},
		Discover: &clis.Discover{Reader: clis.ReaderACP},
		ACP: &clis.ACP{
			Argv: []string{scriptPath, "--acp"},
			Env:  acpEnv,
		},
	}
}

func TestReaderTimeouts_ACPUsesTenSeconds(t *testing.T) {
	if got := readerTimeouts[clis.ReaderACP]; got != 10*time.Second {
		t.Errorf("readerTimeouts[ReaderACP] = %v, want 10s", got)
	}
}

func TestDiscoverACP_ExtractsModelsAndMergesEnv(t *testing.T) {
	lookupEnv(t)
	envLog := filepath.Join(t.TempDir(), "env.log")
	bin := script(t, `
printf 'BASE=%s EXTRA=%s\n' "$BASE_VAR" "$ACP_VAR" > "`+envLog+`"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}\n' "$id"
      ;;
    *'"method":"session/new"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"s1","configOptions":[{"id":"model","category":"model","currentValue":"m-two","options":[{"value":"m-one","name":"Model One","_meta":{"contextWindow":128000}},{"value":"m-two","name":"Model Two"}]},{"id":"effort","category":"thought_level","options":[{"value":"low","name":"Low"},{"value":"high","name":"High"}]}]}}\n' "$id"
      ;;
  esac
done
`)
	t.Setenv("SRC_BASE", "base-secret-val")
	t.Setenv("SRC_ACP", "acp-secret-val")
	def := acpDef("my-acp-cli", bin,
		map[string]string{"BASE_VAR": "$SRC_BASE"},
		map[string]string{"ACP_VAR": "$SRC_ACP"},
	)

	a := Lookup([]*clis.Definition{def}, Options{})[0]
	if a.From != FromDiscovered || a.Discovery != clis.ReaderACP || !a.Answered || len(a.Warnings) != 0 {
		t.Fatalf("answer = %+v", a)
	}
	if got := ids(a.Models); !reflect.DeepEqual(got, []string{"m-one", "m-two"}) {
		t.Fatalf("ids = %v, want [m-one m-two]", got)
	}
	m1, m2 := findRow(a.Models, "m-one"), findRow(a.Models, "m-two")
	if m1.Label != "Model One" || m1.ContextWindow == nil || *m1.ContextWindow != 128000 || !reflect.DeepEqual(m1.Efforts, []string{"low", "high"}) {
		t.Errorf("m1 = %+v", m1)
	}
	if !m2.Default || m2.Source != SourceTool {
		t.Errorf("m2 = %+v, want default tool row", m2)
	}

	logged, err := os.ReadFile(envLog)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(logged)) != "BASE=base-secret-val EXTRA=acp-secret-val" {
		t.Errorf("child env log = %q", string(logged))
	}
}

func TestDiscoverACP_EmptyModelsErrorsAndDoesNotPoisonCache(t *testing.T) {
	state := lookupEnv(t)
	bin := fakeACPScript(t, `{"sessionId":"s1","configOptions":[{"id":"mode","category":"mode","currentValue":"code","options":[{"value":"code","name":"Code"}]}]}`)
	def := acpDef("unauth", bin, nil, nil)
	def.Roles["worker"] = clis.RoleEntry{Model: "fallback-model"}

	a := Lookup([]*clis.Definition{def}, Options{})[0]
	if a.Answered || a.Err == nil || !strings.Contains(a.Err.Error(), "no models") {
		t.Fatalf("expected error on 0 models, got %+v", a)
	}
	if a.From != FromDefinition || !reflect.DeepEqual(ids(a.Models), []string{"fallback-model"}) {
		t.Errorf("fallback = %+v", a)
	}
	if _, err := os.Stat(filepath.Join(state, "models", "unauth.json")); !os.IsNotExist(err) {
		t.Errorf("0-model response poisoned cache: %v", err)
	}
}

func TestDiscoverACP_MissingEnvRefFailsCleanly(t *testing.T) {
	lookupEnv(t)
	bin := fakeACPScript(t, `{"sessionId":"s1"}`)
	def := acpDef("needsenv", bin, nil, map[string]string{"API_KEY": "$UNSET_ACP_VAR"})

	a := Lookup([]*clis.Definition{def}, Options{})[0]
	if a.Answered || a.Err == nil || !strings.Contains(a.Err.Error(), "$UNSET_ACP_VAR") {
		t.Fatalf("expected missing env ref error, got %+v", a)
	}
}

func TestDiscoverACP_ReaperAndContextCancelTeardown(t *testing.T) {
	lookupEnv(t)
	bin := script(t, "sleep 30\n")
	def := acpDef("slowacp", bin, nil, nil)

	ctx, cancel := context.WithCancel(context.Background())
	reaper := &proc.Reaper{}
	done := make(chan Answer, 1)
	go func() {
		done <- Lookup([]*clis.Definition{def}, Options{Context: ctx, Reaper: reaper})[0]
	}()

	time.Sleep(100 * time.Millisecond)
	cancel()
	if !reaper.Stop(2 * time.Second) {
		t.Fatal("reaper did not drain within 2s after context cancel")
	}
	a := <-done
	if a.Err == nil {
		t.Errorf("expected discovery error on cancel, got %+v", a)
	}
}

func TestDiscoverACP_SignsInWithMappedKey(t *testing.T) {
	lookupEnv(t)
	bin := script(t, `
signed=
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"method":"initialize"'*)
      printf '{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1,"authMethods":[{"id":"api-key"}]}}\n' "$id" ;;
    *'"method":"authenticate"'*)
      signed=1; printf '{"jsonrpc":"2.0","id":%s,"result":{}}\n' "$id" ;;
    *'"method":"session/new"'*)
      if [ -n "$signed" ]; then
        printf '{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"s1","configOptions":[{"id":"model","category":"model","options":[{"value":"m-one"}]}]}}\n' "$id"
      else
        printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32000,"message":"Authentication required"}}\n' "$id"
      fi ;;
  esac
done
`)
	t.Setenv("FAKE_API_KEY", "k")
	def := acpDef("my-acp-cli", bin, nil, nil)
	def.ACP.Auth = map[string]string{"FAKE_API_KEY": "api-key"}

	a := Lookup([]*clis.Definition{def}, Options{})[0]
	if got := ids(a.Models); !a.Answered || !reflect.DeepEqual(got, []string{"m-one"}) {
		t.Fatalf("answer = %+v", a)
	}
}
