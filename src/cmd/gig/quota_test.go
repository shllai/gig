package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sahil87/gig/internal/quota"
)

type quotaEnvelope struct {
	Schema   int             `json:"schema"`
	Result   []quota.Result  `json:"result"`
	Sources  json.RawMessage `json:"sources"`
	Warnings []string        `json:"warnings"`
	Error    *envelopeErr    `json:"error"`
}

func quotaJSON(t *testing.T, o opts, args ...string) (quotaEnvelope, result) {
	t.Helper()
	r := runEnv(t, o, append([]string{"quota"}, append(args, "--json")...)...)
	var env quotaEnvelope
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatalf("quota %v --json: not JSON (%v)\nstdout=%q\nstderr=%q", args, err, r.stdout, r.stderr)
	}
	return env, r
}

func quotaRowOf(t *testing.T, rows []quota.Result, cli string) quota.Result {
	t.Helper()
	for _, row := range rows {
		if row.CLI == cli {
			return row
		}
	}
	t.Fatalf("missing quota row for %s in %+v", cli, rows)
	return quota.Result{}
}

func TestQuota_AllAndNamedJSON(t *testing.T) {
	home := t.TempDir()
	// Synthetic Codex rollout with local non-secret rate_limits.
	writeFile(t, filepath.Join(home, ".codex", "sessions", "2026", "12", "19", "rollout-2026-12-19T10-00-00-"+codexID+".jsonl"),
		`{"timestamp":"2026-12-19T10:00:00Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":100}},"rate_limits":{"plan_type":"pro","primary":{"used_percent":12.5,"window_minutes":10080,"resets_at":1798200000},"secondary":{"used_percent":4.0,"window_minutes":300,"resets_at":1797685200}}}}`+"\n")
	// Secret credential file must never be leaked.
	writeFile(t, filepath.Join(home, ".codex", "auth.json"), `{"token":"SECRET_CODEX_KEY_XYZ"}`)

	o := opts{env: []string{"HOME=" + home, "PATH=" + isolatedPATH(t)[0][5:], "CODEX_HOME="}}

	env, r := quotaJSON(t, o)
	if r.exit != 0 || r.stderr != "" || env.Schema != 1 || env.Sources != nil {
		t.Fatalf("exit=%d stderr=%q schema=%d sources=%s", r.exit, r.stderr, env.Schema, env.Sources)
	}
	if len(env.Result) != 7 {
		t.Fatalf("rows = %d, want 7 shipped CLIs", len(env.Result))
	}
	codexRow := quotaRowOf(t, env.Result, "codex")
	if !codexRow.Available || len(codexRow.Windows) != 2 || codexRow.Note != "plan: pro" {
		t.Errorf("codexRow = %+v", codexRow)
	}
	claudeRow := quotaRowOf(t, env.Result, "claude")
	if claudeRow.Available || len(claudeRow.Windows) != 0 || claudeRow.Windows == nil {
		t.Errorf("claudeRow = %+v", claudeRow)
	}
	if strings.Contains(r.stdout+r.stderr, "SECRET_CODEX_KEY_XYZ") {
		t.Fatal("secret leaked in quota output")
	}

	namedEnv, nr := quotaJSON(t, o, "codex")
	if nr.exit != 0 || len(namedEnv.Result) != 1 || namedEnv.Result[0].CLI != "codex" || !namedEnv.Result[0].Available {
		t.Errorf("named codex: exit=%d result=%+v", nr.exit, namedEnv.Result)
	}
}

func TestQuota_HumanTableAndCustomArgv(t *testing.T) {
	f := newFake(t)
	writeFile(t, filepath.Join(f.bin, "mycli"), "#!/bin/sh\nif [ \"$1\" = \"quota\" ]; then printf '{\"windows\":[{\"name\":\"daily\",\"used_percent\":25.0,\"window_minutes\":1440,\"reset_at\":\"2026-12-20T00:00:00Z\"}],\"note\":\"local\"}\\n'; exit 0; fi\nexit 0\n")
	if err := os.Chmod(filepath.Join(f.bin, "mycli"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeCLI(t, f.home, "mycli", "start: [mycli]\nquota: { argv: [mycli, quota] }\n")
	writeFile(t, filepath.Join(f.home, ".codex", "sessions", "2026", "12", "19", "rollout-1.jsonl"),
		`{"timestamp":"2026-12-19T10:00:00Z","type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":10}},"rate_limits":{"plan_type":"plus","primary":{"used_percent":12.5,"window_minutes":10080,"resets_at":1798200000}}}}`+"\n")

	o := f.opts("PATH="+f.bin, "CODEX_HOME=")
	r := runEnv(t, o, "quota")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit=%d stderr=%q", r.exit, r.stderr)
	}
	lines := strings.Split(strings.TrimRight(r.stdout, "\n"), "\n")
	if len(lines) != 9 { // header + 7 shipped + mycli
		t.Fatalf("want 9 lines, got %d:\n%s", len(lines), r.stdout)
	}
	if !reflect.DeepEqual(strings.Fields(lines[0]), []string{"CLI", "AVAILABLE", "WINDOWS", "RESET", "NOTE"}) {
		t.Fatalf("header = %q", lines[0])
	}
	if !strings.Contains(r.stdout, "primary 12.5% (7d)") || !strings.Contains(r.stdout, "daily 25.0% (1d)") {
		t.Errorf("human table missing expected window cells:\n%s", r.stdout)
	}
}

func TestQuota_ErrorsCompletionAndReservedName(t *testing.T) {
	o := opts{env: isolatedPATH(t)}
	r := runEnv(t, o, "quota", "codx")
	if r.exit != 1 || r.stdout != "" || !strings.Contains(r.stderr, "unknown CLI") || !strings.Contains(r.stderr, "codex") {
		t.Errorf("near-miss unknown CLI: exit=%d stdout=%q stderr=%q", r.exit, r.stdout, r.stderr)
	}
	noHome := runEnv(t, opts{noHome: true}, "quota")
	if noHome.exit != 1 || !strings.Contains(noHome.stderr, "$HOME") {
		t.Errorf("noHome: exit=%d stderr=%q", noHome.exit, noHome.stderr)
	}
	for _, args := range [][]string{{"quota", "a", "b"}, {"quota", "--bogus"}} {
		ur := runEnv(t, o, args...)
		if ur.exit != 2 || ur.stdout != "" || ur.stderr == "" {
			t.Errorf("usage %v: exit=%d stdout=%q stderr=%q", args, ur.exit, ur.stdout, ur.stderr)
		}
	}
	jr := runEnv(t, o, "quota", "--bogus", "--json")
	if jr.exit != 2 || !strings.Contains(jr.stdout, `"usage"`) {
		t.Errorf("--json usage error: exit=%d stdout=%q", jr.exit, jr.stdout)
	}
	checkCompletion(t, o, []string{"agy", "claude", "codex", "copilot", "kimi", "opencode", "pi"}, ":4", "quota", "")

	// `quota` is a command name so it cannot be registered as a tool role.
	f := newFake(t)
	rr := runEnv(t, f.opts(), "role", "add", "quota", "--by", "fab")
	if rr.exit != 1 {
		t.Errorf("role add quota: exit=%d, want 1", rr.exit)
	}
}

func TestResolvePathNeverRunsQuota(t *testing.T) {
	f := newFake(t)
	marker := filepath.Join(t.TempDir(), "quota-ran")
	writeFile(t, filepath.Join(f.bin, "myq"), "#!/bin/sh\nif [ \"$1\" = \"quota\" ]; then : > "+marker+"; echo '{\"windows\":[]}'; exit 0; fi\nprintf 'myq %s\\n' \"$*\"\n")
	if err := os.Chmod(filepath.Join(f.bin, "myq"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeCLI(t, f.home, "myq", "start: [myq]\nrun: [myq, run]\nquota: { argv: [myq, quota] }\n")
	o := f.opts("PATH=" + f.bin)

	if r := runEnv(t, o, "who", "session", "--cli", "myq"); r.exit != 0 {
		t.Fatalf("who: exit=%d stderr=%q", r.exit, r.stderr)
	}
	if r := runEnv(t, o, "start", "session", "--cli", "myq"); r.exit != 0 {
		t.Fatalf("start: exit=%d stderr=%q", r.exit, r.stderr)
	}
	oRun := o
	oRun.stdin = "hello"
	if r := runEnv(t, oRun, "run", "session", "--cli", "myq"); r.exit != 0 {
		t.Fatalf("run: exit=%d stderr=%q", r.exit, r.stderr)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("resolve path (who/start/run) executed quota.argv")
	}

	if r := runEnv(t, o, "quota", "myq"); r.exit != 0 {
		t.Fatalf("quota myq: exit=%d stderr=%q", r.exit, r.stderr)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("expected gig quota to execute quota.argv: %v", err)
	}
}

func TestClisShow_SurfacesQuotaOnCodexOnly(t *testing.T) {
	show := clisShowJSON(t, opts{}, "codex")
	var q struct {
		Reader string `json:"reader"`
	}
	if err := json.Unmarshal(show["quota"], &q); err != nil || q.Reader != "codex" {
		t.Errorf("codex clis show --json quota = %s (%v), want {\"reader\":\"codex\"}", show["quota"], err)
	}
	showClaude := clisShowJSON(t, opts{}, "claude")
	if !jsonEmpty(showClaude["quota"]) {
		t.Errorf("claude clis show --json quota = %s, want omitted", showClaude["quota"])
	}
	human := runEnv(t, opts{}, "clis", "show", "codex")
	if human.exit != 0 || !strings.Contains(human.stdout, "quota:") || !strings.Contains(human.stdout, "reader: codex") {
		t.Errorf("clis show codex human output missing quota:\n%s", human.stdout)
	}
}
