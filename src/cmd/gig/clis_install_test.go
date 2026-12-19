package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type installResultView struct {
	CLI      string   `json:"cli"`
	Target   string   `json:"target"`
	Binary   string   `json:"binary"`
	Action   string   `json:"action"`
	Manager  string   `json:"manager"`
	Argv     []string `json:"argv"`
	DryRun   bool     `json:"dry_run"`
	ExitCode *int     `json:"exit_code"`
}

type cliInstallEnvelope struct {
	Schema   int               `json:"schema"`
	Result   installResultView `json:"result"`
	Sources  json.RawMessage   `json:"sources"`
	Warnings []string          `json:"warnings"`
}

func writeFakeManager(t *testing.T, dir, name, rec string) {
	t.Helper()
	body := `#!/bin/sh
printf '%s\n' "$0" "$@" > "` + rec + `"
echo "fake ` + name + ` stdout"
echo "fake ` + name + ` stderr" >&2
exit "${FAKE_MGR_EXIT:-0}"
`
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestClisInstallAndUpgrade_DryRun(t *testing.T) {
	bin := t.TempDir()
	brewRec := filepath.Join(t.TempDir(), "brew.rec")
	npmRec := filepath.Join(t.TempDir(), "npm.rec")
	writeFakeManager(t, bin, "brew", brewRec)
	writeFakeManager(t, bin, "npm", npmRec)

	o := opts{env: []string{"PATH=" + bin}}

	// Human dry-run
	r := runEnv(t, o, "clis", "install", "claude", "--dry-run")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("dry-run human: exit=%d stderr=%q", r.exit, r.stderr)
	}
	if strings.TrimSpace(r.stdout) != "brew install --cask claude-code" {
		t.Errorf("dry-run stdout = %q, want brew install --cask claude-code", r.stdout)
	}

	// JSON dry-run
	jr := runEnv(t, o, "clis", "install", "claude", "--dry-run", "--json")
	if jr.exit != 0 || jr.stderr != "" {
		t.Fatalf("dry-run json: exit=%d stderr=%q", jr.exit, jr.stderr)
	}
	var env cliInstallEnvelope
	if err := json.Unmarshal([]byte(jr.stdout), &env); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, jr.stdout)
	}
	if env.Schema != 1 || env.Sources != nil {
		t.Errorf("envelope = %+v", env)
	}
	if env.Result.CLI != "claude" || env.Result.Target != "cli" || env.Result.Binary != "claude" ||
		env.Result.Action != "install" || env.Result.Manager != "brew" || !env.Result.DryRun || env.Result.ExitCode != nil {
		t.Errorf("result = %+v", env.Result)
	}
	if !reflect.DeepEqual(env.Result.Argv, []string{"brew", "install", "--cask", "claude-code"}) {
		t.Errorf("argv = %v", env.Result.Argv)
	}

	// --method npm --dry-run
	mr := runEnv(t, o, "clis", "install", "claude", "--method", "npm", "--dry-run")
	if mr.exit != 0 || strings.TrimSpace(mr.stdout) != "npm install -g @anthropic-ai/claude-code" {
		t.Errorf("--method npm dry-run = %+v", mr)
	}

	// --acp --dry-run --json
	ar := runEnv(t, o, "clis", "install", "claude", "--acp", "--dry-run", "--json")
	if ar.exit != 0 || ar.stderr != "" {
		t.Fatalf("acp dry-run: exit=%d stderr=%q", ar.exit, ar.stderr)
	}
	var acpEnv cliInstallEnvelope
	if err := json.Unmarshal([]byte(ar.stdout), &acpEnv); err != nil {
		t.Fatal(err)
	}
	if acpEnv.Result.Target != "acp" || acpEnv.Result.Binary != "claude-agent-acp" || acpEnv.Result.Manager != "npm" ||
		!reflect.DeepEqual(acpEnv.Result.Argv, []string{"npm", "install", "-g", "@agentclientprotocol/claude-agent-acp"}) {
		t.Errorf("acp result = %+v", acpEnv.Result)
	}

	// Upgrade --acp auto-selection: with brew+npm on PATH, codex --acp picks brew; with npm only, picks npm.
	upBoth := runEnv(t, o, "clis", "upgrade", "codex", "--acp", "--dry-run", "--json")
	if upBoth.exit != 0 {
		t.Fatalf("codex acp upgrade: %+v", upBoth)
	}
	var upBothEnv cliInstallEnvelope
	_ = json.Unmarshal([]byte(upBoth.stdout), &upBothEnv)
	if upBothEnv.Result.Manager != "brew" || upBothEnv.Result.Action != "upgrade" || upBothEnv.Result.Binary != "codex-acp" {
		t.Errorf("codex acp with brew+npm = %+v", upBothEnv.Result)
	}

	npmOnlyBin := t.TempDir()
	writeFakeManager(t, npmOnlyBin, "npm", npmRec)
	upNpm := runEnv(t, opts{env: []string{"PATH=" + npmOnlyBin}}, "clis", "upgrade", "codex", "--acp", "--dry-run", "--json")
	if upNpm.exit != 0 {
		t.Fatalf("codex acp upgrade npm-only: %+v", upNpm)
	}
	var upNpmEnv cliInstallEnvelope
	_ = json.Unmarshal([]byte(upNpm.stdout), &upNpmEnv)
	if upNpmEnv.Result.Manager != "npm" {
		t.Errorf("codex acp npm-only = %+v", upNpmEnv.Result)
	}

	// Dry-run must never execute any package manager.
	for _, rec := range []string{brewRec, npmRec} {
		if _, err := os.Stat(rec); !os.IsNotExist(err) {
			t.Errorf("dry-run executed fake manager (%s exists)", rec)
		}
	}
}

func TestClisInstallAndUpgrade_LiveExecutionAndExitCode(t *testing.T) {
	bin := t.TempDir()
	brewRec := filepath.Join(t.TempDir(), "brew.rec")
	writeFakeManager(t, bin, "brew", brewRec)
	o := opts{env: []string{"PATH=" + bin}}

	// Human live install (exit 0)
	r := runEnv(t, o, "clis", "install", "codex")
	if r.exit != 0 || r.stdout != "fake brew stdout\n" || r.stderr != "fake brew stderr\n" {
		t.Fatalf("live install: %+v", r)
	}
	gotArgv, err := os.ReadFile(brewRec)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(gotArgv), "install\n--cask\ncodex\n") {
		t.Errorf("brew recorded argv = %q", string(gotArgv))
	}

	// JSON live upgrade (exit 0) — stdout stays pure JSON, subprocess output goes to stderr.
	jr := runEnv(t, o, "clis", "upgrade", "codex", "--json")
	if jr.exit != 0 {
		t.Fatalf("live upgrade --json: %+v", jr)
	}
	if !strings.Contains(jr.stderr, "fake brew stdout") || !strings.Contains(jr.stderr, "fake brew stderr") {
		t.Errorf("expected subprocess output on stderr in --json mode, got %q", jr.stderr)
	}
	var env cliInstallEnvelope
	if err := json.Unmarshal([]byte(jr.stdout), &env); err != nil {
		t.Fatalf("stdout corrupted in --json mode: %v\n%s", err, jr.stdout)
	}
	if env.Result.DryRun || env.Result.ExitCode == nil || *env.Result.ExitCode != 0 ||
		!reflect.DeepEqual(env.Result.Argv, []string{"brew", "upgrade", "--cask", "codex"}) {
		t.Errorf("upgrade result = %+v", env.Result)
	}

	// Non-zero exit code propagation (human and --json)
	failOpts := opts{env: []string{"PATH=" + bin, "FAKE_MGR_EXIT=7"}}
	fr := runEnv(t, failOpts, "clis", "install", "codex")
	if fr.exit != 7 {
		t.Errorf("human non-zero exit = %d, want 7", fr.exit)
	}
	fjr := runEnv(t, failOpts, "clis", "upgrade", "codex", "--json")
	if fjr.exit != 7 {
		t.Errorf("json non-zero exit = %d, want 7", fjr.exit)
	}
	var failEnv cliInstallEnvelope
	if err := json.Unmarshal([]byte(fjr.stdout), &failEnv); err != nil {
		t.Fatalf("stdout not valid JSON on exit 7: %v\n%s", err, fjr.stdout)
	}
	if failEnv.Result.ExitCode == nil || *failEnv.Result.ExitCode != 7 {
		t.Errorf("fail exit_code = %v, want 7", failEnv.Result.ExitCode)
	}
}

func TestClisInstallAndUpgrade_Errors(t *testing.T) {
	bin := t.TempDir()
	writeFakeManager(t, bin, "brew", filepath.Join(t.TempDir(), "brew.rec"))
	o := opts{env: []string{"PATH=" + bin}}

	// Native ACP CLI with --acp exits 1
	r := runEnv(t, o, "clis", "install", "agy", "--acp")
	if r.exit != 1 || r.stdout != "" || !strings.Contains(r.stderr, "no separate ACP adapter") {
		t.Errorf("agy --acp: %+v", r)
	}
	rj := runEnv(t, o, "clis", "install", "agy", "--acp", "--json")
	if code, msg := errorEnvelope(t, rj); rj.exit != 1 || code != "operational" || !strings.Contains(msg, "no separate ACP adapter") {
		t.Errorf("agy --acp --json: exit=%d code=%q msg=%q", rj.exit, code, msg)
	}

	// Undeclared --method exits 1
	mr := runEnv(t, o, "clis", "install", "agy", "--method", "npm")
	if mr.exit != 1 || !strings.Contains(mr.stderr, "npm") || !strings.Contains(mr.stderr, "brew") {
		t.Errorf("undeclared method: %+v", mr)
	}

	// Unavailable --method on empty PATH exits 1
	empty := opts{env: []string{"PATH=" + t.TempDir()}}
	ur := runEnv(t, empty, "clis", "install", "claude", "--method", "brew")
	if ur.exit != 1 || !strings.Contains(ur.stderr, "not available") {
		t.Errorf("unavailable method: %+v", ur)
	}

	// Unknown CLI exits 1
	kr := runEnv(t, o, "clis", "install", "nonesuch")
	if kr.exit != 1 || !strings.Contains(kr.stderr, `unknown CLI "nonesuch"`) {
		t.Errorf("unknown cli: %+v", kr)
	}
	krj := runEnv(t, o, "clis", "upgrade", "nonesuch", "--json")
	if code, _ := errorEnvelope(t, krj); krj.exit != 1 || code != "operational" {
		t.Errorf("unknown cli --json: exit=%d code=%q", krj.exit, code)
	}

	// Usage errors exit 2
	for _, args := range [][]string{
		{"clis", "install"},
		{"clis", "upgrade"},
		{"clis", "install", "claude", "extra"},
		{"clis", "upgrade", "claude", "--bogus"},
	} {
		er := runEnv(t, o, args...)
		if er.exit != 2 || er.stdout != "" || er.stderr == "" {
			t.Errorf("gig %v: %+v, want exit 2", args, er)
		}
		erj := runEnv(t, o, append(args, "--json")...)
		if code, _ := errorEnvelope(t, erj); erj.exit != 2 || code != "usage" {
			t.Errorf("gig %v --json: exit=%d code=%q", args, erj.exit, code)
		}
	}
}

func TestClisInstallAndUpgrade_Completion(t *testing.T) {
	o := opts{env: isolatedPATH(t)}
	allCLIs := []string{"agy", "claude", "codex", "copilot", "kimi", "opencode", "pi"}
	checkCompletion(t, o, allCLIs, ":4", "clis", "install", "")
	checkCompletion(t, o, allCLIs, ":4", "clis", "upgrade", "")
	checkCompletion(t, o, nil, ":4", "clis", "install", "claude", "")
	checkCompletion(t, o, []string{"brew", "npm"}, ":4", "clis", "install", "claude", "--method", "")
	checkCompletion(t, o, []string{"npm"}, ":4", "clis", "install", "claude", "--acp", "--method", "")
	checkCompletion(t, o, []string{"brew"}, ":4", "clis", "upgrade", "agy", "--method", "")
	checkCompletion(t, o, []string{"brew", "npm", "uv", "bun", "pip", "cargo", "script", "binary"}, ":4", "clis", "install", "--method", "")
}

func TestTelemetry_ClisInstallAndUpgradeRecordNothing(t *testing.T) {
	binary := releaseBinary(t)
	f := newFake(t)
	f.uploader()
	writeFakeManager(t, f.bin, "brew", filepath.Join(t.TempDir(), "brew.rec"))
	noticeShownLongAgo(t, f.home)
	proxy, attempts := tripwire(t)
	o := f.opts(append(proxy, "PATH="+f.bin+string(os.PathListSeparator)+"/usr/bin:/bin")...)

	for _, args := range [][]string{
		{"clis", "install", "codex", "--dry-run"},
		{"clis", "install", "codex"},
		{"clis", "upgrade", "codex", "--json"},
	} {
		name := "gig " + strings.Join(args, " ")
		r := startBinaryEnv(t, o, binary, args...).wait()
		if r.exit != 0 {
			t.Fatalf("%s: exit=%d stderr=%q stdout=%q", name, r.exit, r.stderr, r.stdout)
		}
		wantNoTelemetryFiles(t, f.home, name)
		f.wantNoUploader(name)
		if n := attempts.Load(); n != 0 {
			t.Errorf("%s: %d connection attempts, want none", name, n)
		}
	}
}
