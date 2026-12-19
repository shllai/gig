package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sahil87/gig/internal/auth"
)

type authEnvelope struct {
	Schema   int             `json:"schema"`
	Result   []auth.Result   `json:"result"`
	Sources  json.RawMessage `json:"sources"`
	Warnings []string        `json:"warnings"`
	Error    *envelopeErr    `json:"error"`
}

func authJSON(t *testing.T, o opts, args ...string) (authEnvelope, result) {
	t.Helper()
	r := runEnv(t, o, append([]string{"auth", "status"}, append(args, "--json")...)...)
	var env authEnvelope
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatalf("auth status %v --json: not JSON (%v)\nstdout=%q\nstderr=%q", args, err, r.stdout, r.stderr)
	}
	return env, r
}

func authRowOf(t *testing.T, rows []auth.Result, cli string) auth.Result {
	t.Helper()
	for _, row := range rows {
		if row.CLI == cli {
			return row
		}
	}
	t.Fatalf("missing auth row for %s in %+v", cli, rows)
	return auth.Result{}
}

func TestAuthStatus_AllAndNamedJSON(t *testing.T) {
	f := newFake(t)
	// claude: installed with credential file -> ready (file)
	f.agent("claude")
	writeFile(t, filepath.Join(f.home, ".claude", ".credentials.json"), `{"token":"SUPER_SECRET_TOKEN_12345"}`)

	// codex: installed, no env/file, `codex login status` exits 1 -> unauthenticated
	writeFile(t, filepath.Join(f.bin, "codex"), "#!/bin/sh\nif [ \"$1\" = \"login\" ] && [ \"$2\" = \"status\" ]; then echo STDOUT_SECRET_67890; echo STDERR_SECRET_ABCDE >&2; exit 1; fi\nexit 0\n")
	if err := os.Chmod(filepath.Join(f.bin, "codex"), 0o755); err != nil {
		t.Fatal(err)
	}

	// pi: not installed
	o := f.opts(
		"PATH="+f.bin,
		"ANTHROPIC_API_KEY=", "OPENAI_API_KEY=", "GEMINI_API_KEY=",
		"GOOGLE_APPLICATION_CREDENTIALS=", "OPENROUTER_API_KEY=",
		"COPILOT_GITHUB_TOKEN=", "GH_TOKEN=", "GITHUB_TOKEN=",
		"KIMI_API_KEY=", "MOONSHOT_API_KEY=",
		"CLAUDE_CONFIG_DIR=", "CODEX_HOME=", "COPILOT_HOME=",
		"PI_CODING_AGENT_DIR=", "KIMI_CODE_HOME=", "OPENCODE_CONFIG_DIR=",
		"XDG_DATA_HOME=", "XDG_CONFIG_HOME=",
	)

	env, r := authJSON(t, o)
	if r.exit != 0 || r.stderr != "" || env.Schema != 1 || env.Sources != nil {
		t.Fatalf("exit=%d stderr=%q schema=%d sources=%s", r.exit, r.stderr, env.Schema, env.Sources)
	}
	if len(env.Result) != 7 {
		t.Fatalf("rows = %d, want 7 shipped CLIs", len(env.Result))
	}

	claudeRow := authRowOf(t, env.Result, "claude")
	if !claudeRow.Installed || claudeRow.Status != "ready" || claudeRow.Method != "file" {
		t.Errorf("claude row = %+v, want installed ready via file", claudeRow)
	}

	codexRow := authRowOf(t, env.Result, "codex")
	if !codexRow.Installed || codexRow.Status != "unauthenticated" || codexRow.Method != "" || !reflect.DeepEqual(codexRow.Login, []string{"codex", "login"}) {
		t.Errorf("codex row = %+v, want unauthenticated with login [codex login]", codexRow)
	}

	piRow := authRowOf(t, env.Result, "pi")
	if piRow.Installed || piRow.Status != "not_installed" || piRow.Method != "" {
		t.Errorf("pi row = %+v, want not_installed", piRow)
	}

	// Never leak file contents or command stdout/stderr.
	for _, secret := range []string{"SUPER_SECRET_TOKEN_12345", "STDOUT_SECRET_67890", "STDERR_SECRET_ABCDE"} {
		if strings.Contains(r.stdout+r.stderr, secret) {
			t.Errorf("secret %q leaked in output", secret)
		}
	}

	// Named lookup returns a 1-element list.
	namedEnv, nr := authJSON(t, o, "claude")
	if nr.exit != 0 || len(namedEnv.Result) != 1 || namedEnv.Result[0].CLI != "claude" {
		t.Errorf("named claude: exit=%d result=%+v", nr.exit, namedEnv.Result)
	}
}

func TestAuthStatus_HumanTableAndNoSecretEnvLeak(t *testing.T) {
	f := newFake(t)
	f.agent("claude")
	writeFile(t, filepath.Join(f.home, ".claude", ".credentials.json"), `{"k":"v"}`)
	o := f.opts(
		"PATH="+f.bin,
		"ANTHROPIC_API_KEY=ENV_SECRET_VALUE_999",
		"OPENAI_API_KEY=", "GEMINI_API_KEY=", "GOOGLE_APPLICATION_CREDENTIALS=", "OPENROUTER_API_KEY=",
		"COPILOT_GITHUB_TOKEN=", "GH_TOKEN=", "GITHUB_TOKEN=", "KIMI_API_KEY=", "MOONSHOT_API_KEY=",
		"CLAUDE_CONFIG_DIR=", "CODEX_HOME=", "COPILOT_HOME=", "PI_CODING_AGENT_DIR=", "KIMI_CODE_HOME=",
		"XDG_DATA_HOME=", "XDG_CONFIG_HOME=",
	)
	r := runEnv(t, o, "auth", "status")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit=%d stderr=%q", r.exit, r.stderr)
	}
	if strings.Contains(r.stdout+r.stderr, "ENV_SECRET_VALUE_999") {
		t.Fatal("env secret value leaked in human output")
	}
	lines := strings.Split(strings.TrimRight(r.stdout, "\n"), "\n")
	if len(lines) != 8 {
		t.Fatalf("want header + 7 rows, got %d:\n%s", len(lines), r.stdout)
	}
	if !reflect.DeepEqual(strings.Fields(lines[0]), []string{"CLI", "INSTALLED", "STATUS", "METHOD", "LOGIN"}) {
		t.Fatalf("header = %q", lines[0])
	}
	flat := strings.Join(strings.Fields(r.stdout), " ")
	if !strings.Contains(flat, "claude yes ready env claude auth login") {
		t.Errorf("human table missing expected claude row:\n%s", r.stdout)
	}
	if !strings.Contains(r.stdout, "not_installed   -") {
		t.Errorf("human table missing '-' for empty method:\n%s", r.stdout)
	}
}

func TestAuthStatus_ErrorsAndCompletion(t *testing.T) {
	o := opts{env: isolatedPATH(t)}
	for _, name := range []string{"nope", ""} {
		r := runEnv(t, o, "auth", "status", name)
		if r.exit != 1 || r.stdout != "" || !strings.Contains(r.stderr, "unknown CLI") {
			t.Errorf("unknown CLI %q: exit=%d stdout=%q stderr=%q", name, r.exit, r.stdout, r.stderr)
		}
	}
	noHome := runEnv(t, opts{noHome: true}, "auth", "status")
	if noHome.exit != 1 || !strings.Contains(noHome.stderr, "$HOME") {
		t.Errorf("noHome: exit=%d stderr=%q", noHome.exit, noHome.stderr)
	}
	for _, args := range [][]string{{"auth", "status", "a", "b"}, {"auth", "status", "--bogus"}} {
		r := runEnv(t, o, args...)
		if r.exit != 2 || r.stdout != "" || r.stderr == "" {
			t.Errorf("usage %v: exit=%d stdout=%q stderr=%q", args, r.exit, r.stdout, r.stderr)
		}
	}
	checkCompletion(t, o, []string{"agy", "claude", "codex", "copilot", "kimi", "opencode", "pi"}, ":4", "auth", "status", "")
}

func TestResolvePathNeverRunsAuthCheck(t *testing.T) {
	f := newFake(t)
	marker := filepath.Join(t.TempDir(), "auth-ran")
	writeFile(t, filepath.Join(f.bin, "claude"), "#!/bin/sh\nif [ \"$1\" = \"auth\" ] && [ \"$2\" = \"status\" ]; then : > "+marker+"; exit 0; fi\nprintf 'claude %s\\n' \"$*\"\n")
	if err := os.Chmod(filepath.Join(f.bin, "claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	o := f.opts(
		"PATH="+f.bin,
		"ANTHROPIC_API_KEY=",
		"CLAUDE_CONFIG_DIR=",
	)

	if r := runEnv(t, o, "who", "session", "--cli", "claude"); r.exit != 0 {
		t.Fatalf("who: exit=%d stderr=%q", r.exit, r.stderr)
	}
	if r := runEnv(t, o, "start", "session", "--cli", "claude"); r.exit != 0 {
		t.Fatalf("start: exit=%d stderr=%q", r.exit, r.stderr)
	}
	oRun := o
	oRun.stdin = "hello"
	if r := runEnv(t, oRun, "run", "session", "--cli", "claude"); r.exit != 0 {
		t.Fatalf("run: exit=%d stderr=%q", r.exit, r.stderr)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("resolve path (who/start/run) executed auth.check.argv")
	}

	// Prove the marker works when `gig auth status claude` runs.
	if r := runEnv(t, o, "auth", "status", "claude"); r.exit != 0 {
		t.Fatalf("auth status: exit=%d stderr=%q", r.exit, r.stderr)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("expected auth status to run auth.check.argv: %v", err)
	}
}
