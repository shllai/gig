package quota

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sahil87/gig/internal/clis"
)

func alwaysInstalled(*clis.Definition) bool { return true }
func neverInstalled(*clis.Definition) bool  { return false }

func writeExec(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func writeRollout(t *testing.T, root, rel string, mod time.Time, lines ...string) string {
	t.Helper()
	p := filepath.Join(root, "sessions", rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, mod, mod); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCheckOne_NoQuotaSource(t *testing.T) {
	def := &clis.Definition{Name: "claude"}
	got := CheckOne(context.Background(), def, alwaysInstalled)
	if got.Available || len(got.Windows) != 0 || got.Windows == nil || !strings.Contains(got.Note, "no local non-secret quota source") {
		t.Errorf("got = %+v", got)
	}
	raw, _ := json.Marshal(got)
	if !strings.Contains(string(raw), `"windows":[]`) {
		t.Errorf("windows must serialize as [], got %s", raw)
	}
}

func TestCheckOne_CodexRolloutRateLimits(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", "")

	codexDef := &clis.Definition{Name: "codex", Quota: &clis.Quota{Reader: clis.QuotaReaderCodex}}
	// Empty home -> unavailable.
	empty := CheckOne(context.Background(), codexDef, alwaysInstalled)
	if empty.Available || len(empty.Windows) != 0 || empty.Windows == nil {
		t.Errorf("empty codex quota = %+v", empty)
	}

	// Secret credential file must never be read or echoed.
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".codex", "auth.json"), []byte(`{"token":"CODEX_AUTH_SECRET_999"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	codexRoot := filepath.Join(home, ".codex")
	t0 := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	// Older rollout has a snapshot; newest rollout has no snapshot yet -> should pick older rollout's snapshot!
	snapshot := `{"timestamp":"2026-12-19T10:00:00Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":100}},"rate_limits":{"plan_type":"pro","credits":{"balance":"SECRET_CREDITS"},"primary":{"used_percent":12.54,"window_minutes":300,"resets_at":1797685200},"secondary":{"used_percent":4.0,"window_minutes":10080,"resets_at":1798200000}}}}`
	writeRollout(t, codexRoot, "2026/12/19/rollout-old.jsonl", t0, `{"type":"session_meta"}`, snapshot)
	writeRollout(t, codexRoot, "2026/12/19/rollout-new.jsonl", t0.Add(time.Minute), `{"type":"session_meta","content":"CHAT_TEXT_SECRET"}`)

	got := CheckOne(context.Background(), codexDef, alwaysInstalled)
	if !got.Available || got.CLI != "codex" || len(got.Windows) != 2 {
		t.Fatalf("got = %+v", got)
	}
	if got.Windows[0].Name != "primary" || got.Windows[0].UsedPercent == nil || *got.Windows[0].UsedPercent != 12.5 ||
		got.Windows[0].WindowMinutes == nil || *got.Windows[0].WindowMinutes != 300 ||
		got.Windows[0].ResetAt != time.Unix(1797685200, 0).UTC().Format(time.RFC3339) {
		t.Errorf("primary window = %+v", got.Windows[0])
	}
	if got.Windows[1].Name != "secondary" || got.Windows[1].UsedPercent == nil || *got.Windows[1].UsedPercent != 4.0 ||
		got.Windows[1].WindowMinutes == nil || *got.Windows[1].WindowMinutes != 10080 {
		t.Errorf("secondary window = %+v", got.Windows[1])
	}
	if got.ResetAt != got.Windows[0].ResetAt {
		t.Errorf("ResetAt = %q, want earliest %q", got.ResetAt, got.Windows[0].ResetAt)
	}
	if got.Note != "plan: pro" {
		t.Errorf("Note = %q, want %q", got.Note, "plan: pro")
	}
	raw, _ := json.Marshal(got)
	for _, secret := range []string{"CODEX_AUTH_SECRET_999", "SECRET_CREDITS", "CHAT_TEXT_SECRET"} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("secret %q leaked into Result: %s", secret, raw)
		}
	}
}

func TestCheckOne_ArgvReader(t *testing.T) {
	bin := t.TempDir()
	okBin := writeExec(t, bin, "okq", `printf '{"windows":[{"name":"daily","used_percent":33.3,"window_minutes":1440,"reset_at":"2026-12-20T00:00:00Z"}],"note":"local cache"}\n'`)
	failBin := writeExec(t, bin, "failq", "echo STDOUT_SECRET_111\necho STDERR_SECRET_222 >&2\nexit 1\n")
	badJSON := writeExec(t, bin, "badq", "echo 'RAW_BAD_JSON_SECRET_333'\n")
	slowBin := writeExec(t, bin, "slowq", "sleep 15 &\nsleep 15\n")

	t.Run("not installed skips execution", func(t *testing.T) {
		def := &clis.Definition{Name: "custom", Quota: &clis.Quota{Argv: []string{okBin}}}
		got := CheckOne(context.Background(), def, neverInstalled)
		if got.Available || got.Note != "not installed" || len(got.Windows) != 0 {
			t.Errorf("got = %+v", got)
		}
	})

	t.Run("valid canonical JSON", func(t *testing.T) {
		def := &clis.Definition{Name: "custom", Quota: &clis.Quota{Argv: []string{okBin}}}
		got := CheckOne(context.Background(), def, alwaysInstalled)
		if !got.Available || len(got.Windows) != 1 || got.Windows[0].Name != "daily" || got.ResetAt != "2026-12-20T00:00:00Z" || got.Note != "local cache" {
			t.Errorf("got = %+v", got)
		}
	})

	t.Run("non-zero exit and invalid JSON fail open without echoing raw output", func(t *testing.T) {
		for _, p := range []string{failBin, badJSON} {
			def := &clis.Definition{Name: "custom", Quota: &clis.Quota{Argv: []string{p}}}
			got := CheckOne(context.Background(), def, alwaysInstalled)
			if got.Available || len(got.Windows) != 0 || got.Windows == nil || got.Note == "" {
				t.Errorf("fail-open got = %+v", got)
			}
			raw, _ := json.Marshal(got)
			for _, sec := range []string{"STDOUT_SECRET_111", "STDERR_SECRET_222", "RAW_BAD_JSON_SECRET_333"} {
				if strings.Contains(string(raw), sec) {
					t.Errorf("raw output %q echoed in %s", sec, raw)
				}
			}
		}
	})

	t.Run("timeout kills process group", func(t *testing.T) {
		def := &clis.Definition{Name: "slow", Quota: &clis.Quota{Argv: []string{slowBin}}}
		start := time.Now()
		got := CheckOne(context.Background(), def, alwaysInstalled)
		if got.Available || !strings.Contains(got.Note, "timed out") {
			t.Errorf("slow got = %+v", got)
		}
		if elapsed := time.Since(start); elapsed > 5*time.Second {
			t.Errorf("CheckOne took %v, want <= ~3s", elapsed)
		}
	})
}

func TestCheckAll_PreservesOrder(t *testing.T) {
	defs := []*clis.Definition{
		{Name: "a"},
		{Name: "b"},
		{Name: "c"},
	}
	res := CheckAll(context.Background(), defs, alwaysInstalled)
	var names []string
	for _, r := range res {
		names = append(names, r.CLI)
	}
	if !reflect.DeepEqual(names, []string{"a", "b", "c"}) {
		t.Errorf("names = %v, want [a b c]", names)
	}
}
