package main

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type switchTestResult struct {
	Mode   string `json:"mode"`
	Export string `json:"export_id"`
	Origin struct {
		CLI   string `json:"cli"`
		ID    string `json:"id"`
		Cwd   string `json:"cwd"`
		Host  string `json:"host"`
		Model string `json:"model"`
	} `json:"origin"`
	CLI            string            `json:"cli"`
	Model          string            `json:"model"`
	Effort         string            `json:"effort"`
	Chat           *string           `json:"chat"`
	Path           string            `json:"path"`
	Cwd            string            `json:"cwd"`
	Argv           []string          `json:"argv"`
	Env            map[string]string `json:"env"`
	StartPrompt    string            `json:"start_prompt"`
	Prompt         *string           `json:"prompt"`
	TranscriptPath string            `json:"transcript_path"`
	SummaryPath    *string           `json:"summary_path"`
}

type switchEnvelope struct {
	Schema   int              `json:"schema"`
	Result   switchTestResult `json:"result"`
	Raw      json.RawMessage  `json:"-"`
	Warnings []string         `json:"warnings"`
	Error    *envelopeErr     `json:"error"`
}

func runSwitchPrepareJSON(t *testing.T, o opts, args ...string) (switchEnvelope, map[string]json.RawMessage, result) {
	t.Helper()
	var fullArgs []string
	if dash := slices.Index(args, "--"); dash >= 0 {
		fullArgs = append([]string{"switch"}, args[:dash]...)
		fullArgs = append(fullArgs, "--prepare", "--json")
		fullArgs = append(fullArgs, args[dash:]...)
	} else {
		fullArgs = append([]string{"switch"}, args...)
		fullArgs = append(fullArgs, "--prepare", "--json")
	}
	r := runEnv(t, o, fullArgs...)
	if r.exit != 0 {
		t.Fatalf("gig %v: exit=%d stderr=%q stdout=%q", fullArgs, r.exit, r.stderr, r.stdout)
	}
	var env switchEnvelope
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatalf("gig %v: invalid json: %v\n%s", fullArgs, err, r.stdout)
	}
	if env.Schema != 1 || env.Warnings == nil {
		t.Fatalf("gig %v: invalid envelope: %+v", fullArgs, env)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(r.stdout), &top); err != nil {
		t.Fatal(err)
	}
	var rawResult map[string]json.RawMessage
	if err := json.Unmarshal(top["result"], &rawResult); err != nil {
		t.Fatal(err)
	}
	return env, rawResult, r
}

func setupSwitchFake(t *testing.T, clis ...string) (*fakeEnv, string) {
	t.Helper()
	f := newFake(t)
	for _, c := range clis {
		f.agent(c)
	}
	state := filepath.Join(f.home, "state")
	return f, state
}

func switchOpts(f *fakeEnv, state string, extraEnv ...string) opts {
	env := append([]string{"XDG_STATE_HOME=" + state}, extraEnv...)
	return f.opts(env...)
}

func setupAgyChat(t *testing.T, home, id string) string {
	t.Helper()
	p := filepath.Join(home, ".gemini", "antigravity-cli", "brain", strings.ToLower(id), ".system_generated", "logs", "transcript.jsonl")
	return writeFile(t, p, jsonl(t,
		rec{"role": "user", "content": "Inspect project"},
		rec{"role": "assistant", "content": "Looking at main.go"},
	))
}

func TestSwitch_LiveRefSameCLINative(t *testing.T) {
	f, state := setupSwitchFake(t, "claude")
	origRepo := filepath.Join(t.TempDir(), "orig-repo")
	wtRepo := filepath.Join(t.TempDir(), "wt-repo")
	mkdir(t, origRepo)
	mkdir(t, wtRepo)

	origPath := setupRichClaudeChat(t, f.home, claudeID, origRepo, "plain-text")
	origBytes := readFile(t, origPath)

	o := switchOpts(f, state)
	env, raw, r := runSwitchPrepareJSON(t, o, "claude:"+claudeID, "--cli", "claude", "--cwd", wtRepo)
	if r.stderr != "" {
		t.Errorf("unexpected stderr: %q", r.stderr)
	}
	f.wantNotRun()

	res := env.Result
	if res.Mode != "native" || res.CLI != "claude" || res.Origin.CLI != "claude" || res.Origin.ID != claudeID {
		t.Fatalf("unexpected result metadata: %+v", res)
	}
	if res.Chat == nil || !strings.HasPrefix(*res.Chat, "claude:") || *res.Chat == "claude:"+claudeID {
		t.Fatalf("chat = %v, want fresh claude:<uuid>", res.Chat)
	}
	if res.Cwd != wtRepo || res.StartPrompt != "argument" || res.Prompt != nil || res.SummaryPath != nil {
		t.Errorf("unexpected fields: cwd=%q start_prompt=%q prompt=%v summary=%v", res.Cwd, res.StartPrompt, res.Prompt, res.SummaryPath)
	}
	if !exists(res.Path) || !exists(res.TranscriptPath) {
		t.Errorf("missing created files: path=%q transcript=%q", res.Path, res.TranscriptPath)
	}
	if _, ok := raw["env"]; !ok || res.Env == nil {
		t.Errorf("env missing or nil: %s", raw["env"])
	}
	newID := strings.TrimPrefix(*res.Chat, "claude:")
	wantTail := []string{"-n", "wt-repo", "--model", "opus", "--effort", "high", "--resume", newID}
	if len(res.Argv) < len(wantTail) || !slices.Equal(res.Argv[len(res.Argv)-len(wantTail):], wantTail) {
		t.Errorf("argv = %q, want tail %q", res.Argv, wantTail)
	}
	// Source chat must remain completely untouched.
	if got := readFile(t, origPath); got != origBytes {
		t.Error("source chat was modified")
	}
	// Imported chat must be locatable and have remapped cwd.
	loc, locR := chatPathJSON(t, o, *res.Chat)
	if locR.exit != 0 || loc.Path != res.Path {
		t.Errorf("chat path %s: exit=%d loc=%+v", *res.Chat, locR.exit, loc)
	}
	if !strings.Contains(readFile(t, res.Path), wtRepo) {
		t.Errorf("imported native session missing remapped cwd %q", wtRepo)
	}
}

func TestSwitch_LiveRefCrossCLICanonical(t *testing.T) {
	f, state := setupSwitchFake(t, "claude", "codex", "pi")
	origRepo := filepath.Join(t.TempDir(), "orig")
	wtRepo := filepath.Join(t.TempDir(), "wt")
	mkdir(t, origRepo)
	mkdir(t, wtRepo)
	setupRichClaudeChat(t, f.home, claudeID, origRepo, "ok")
	setupAgyChat(t, f.home, agyID)

	o := switchOpts(f, state)

	// claude -> --preset codex -> canonical
	env, _, _ := runSwitchPrepareJSON(t, o, "claude:"+claudeID, "--preset", "codex", "--cwd", wtRepo)
	res := env.Result
	if res.Mode != "canonical" || res.CLI != "codex" || res.Model != "gpt-6.3-astra" || res.Effort != "high" {
		t.Fatalf("unexpected codex result: %+v", res)
	}
	if res.Chat == nil || !strings.HasPrefix(*res.Chat, "codex:") || res.StartPrompt != "argument" || res.Prompt != nil {
		t.Fatalf("unexpected codex chat/prompt: %+v", res)
	}
	newID := strings.TrimPrefix(*res.Chat, "codex:")
	wantArgv := []string{"codex", "--dangerously-bypass-approvals-and-sandbox", "-m", "gpt-6.3-astra", "-c", "model_reasoning_effort=high", "resume", newID}
	if !reflect.DeepEqual(res.Argv, wantArgv) {
		t.Errorf("codex argv = %q, want %q", res.Argv, wantArgv)
	}
	if !exists(res.Path) {
		t.Errorf("codex session missing at %q", res.Path)
	}

	// claude -> --cli pi -> canonical
	piEnv, _, _ := runSwitchPrepareJSON(t, o, "claude:"+claudeID, "--cli", "pi", "--cwd", wtRepo)
	piRes := piEnv.Result
	if piRes.Mode != "canonical" || piRes.CLI != "pi" || piRes.Chat == nil {
		t.Fatalf("pi result = %+v", piRes)
	}
	piID := strings.TrimPrefix(*piRes.Chat, "pi:")
	if len(piRes.Argv) < 2 || !slices.Equal(piRes.Argv[len(piRes.Argv)-2:], []string{"--session", piID}) {
		t.Errorf("pi argv = %q, want --session %s", piRes.Argv, piID)
	}

	// agy (no writer) -> --cli claude -> canonical
	agyEnv, _, _ := runSwitchPrepareJSON(t, o, "agy:"+agyID, "--cli", "claude", "--cwd", wtRepo)
	if agyEnv.Result.Mode != "canonical" || agyEnv.Result.CLI != "claude" || agyEnv.Result.Chat == nil {
		t.Errorf("agy->claude result = %+v", agyEnv.Result)
	}
}

func TestSwitch_PromptModeWithAndWithoutStartPrompt(t *testing.T) {
	f, state := setupSwitchFake(t, "claude", "opencode", "agy", "kimi")
	origRepo := filepath.Join(t.TempDir(), "orig")
	wtRepo := filepath.Join(t.TempDir(), "wt")
	mkdir(t, origRepo)
	mkdir(t, wtRepo)
	setupRichClaudeChat(t, f.home, claudeID, origRepo, "ok")
	o := switchOpts(f, state)

	// opencode: flag:--prompt
	ocEnv, _, _ := runSwitchPrepareJSON(t, o, "claude:"+claudeID, "--cli", "opencode", "--cwd", wtRepo)
	oc := ocEnv.Result
	if oc.Mode != "prompt" || oc.Chat != nil || oc.Prompt == nil || oc.StartPrompt != "flag:--prompt" {
		t.Fatalf("opencode result = %+v", oc)
	}
	if filepath.Base(oc.Path) != "transcript.md" || !exists(oc.Path) {
		t.Errorf("opencode transcript.md missing at %q", oc.Path)
	}
	if len(oc.Argv) < 2 || oc.Argv[len(oc.Argv)-2] != "--prompt" || oc.Argv[len(oc.Argv)-1] != *oc.Prompt {
		t.Errorf("opencode argv = %q, want trailing [--prompt %q]", oc.Argv, *oc.Prompt)
	}

	// agy: flag:--prompt-interactive
	agyEnv, _, _ := runSwitchPrepareJSON(t, o, "claude:"+claudeID, "--cli", "agy", "--cwd", wtRepo)
	agy := agyEnv.Result
	if agy.Mode != "prompt" || agy.StartPrompt != "flag:--prompt-interactive" || agy.Prompt == nil {
		t.Fatalf("agy result = %+v", agy)
	}
	if len(agy.Argv) < 2 || agy.Argv[len(agy.Argv)-2] != "--prompt-interactive" || agy.Argv[len(agy.Argv)-1] != *agy.Prompt {
		t.Errorf("agy argv = %q, want trailing [--prompt-interactive %q]", agy.Argv, *agy.Prompt)
	}

	// kimi: start_prompt == "" -> prompt omitted from argv, start_prompt emitted as "".
	kEnv, kRaw, _ := runSwitchPrepareJSON(t, o, "claude:"+claudeID, "--cli", "kimi", "--cwd", wtRepo)
	k := kEnv.Result
	if k.Mode != "prompt" || k.Chat != nil || k.Prompt == nil || k.StartPrompt != "" {
		t.Fatalf("kimi result = %+v", k)
	}
	if got := string(kRaw["start_prompt"]); got != `""` {
		t.Errorf("raw start_prompt = %s, want \"\"", got)
	}
	for _, a := range k.Argv {
		if a == *k.Prompt || strings.Contains(a, "transcript.md") {
			t.Errorf("kimi argv must not include prompt: %q", k.Argv)
		}
	}
}

func TestSwitch_ExportIDBundleDirAndArchiveSourcesAndDefaultTarget(t *testing.T) {
	fA, stateA := setupSwitchFake(t, "claude", "codex")
	repoA := filepath.Join(t.TempDir(), "repoA")
	mkdir(t, repoA)
	setupRichClaudeChat(t, fA.home, claudeID, repoA, "ok")
	oA := switchOpts(fA, stateA)

	tgz := filepath.Join(t.TempDir(), "handoff.tar.gz")
	expR := runEnv(t, oA, "chat", "export", "claude:"+claudeID, "--out", tgz, "--json")
	if expR.exit != 0 {
		t.Fatal(expR.stderr)
	}
	var expEnv exportEnvelope
	_ = json.Unmarshal([]byte(expR.stdout), &expEnv)
	exportID := expEnv.Result.ID
	bundleDir := expEnv.Result.Path

	// 1. Stored export ID with no --preset and no --cli -> defaults to origin.cli (claude).
	env1, _, _ := runSwitchPrepareJSON(t, oA, exportID, "--cwd", repoA)
	if env1.Result.CLI != "claude" || env1.Result.Mode != "native" || env1.Result.Export != exportID {
		t.Errorf("export ID default target = %+v", env1.Result)
	}

	// 2. External bundle directory with --preset codex.
	fB, stateB := setupSwitchFake(t, "claude", "codex")
	repoB := filepath.Join(t.TempDir(), "repoB")
	mkdir(t, repoB)
	oB := switchOpts(fB, stateB)
	env2, _, _ := runSwitchPrepareJSON(t, oB, bundleDir, "--preset", "codex", "--cwd", repoB)
	if env2.Result.CLI != "codex" || env2.Result.Mode != "canonical" || env2.Result.Export != exportID {
		t.Errorf("bundle dir switch = %+v", env2.Result)
	}

	// 3. .tar.gz archive on fresh machine C with no --preset and no --cli -> peeks origin.cli (claude).
	fC, stateC := setupSwitchFake(t, "claude", "codex")
	oC := switchOpts(fC, stateC)
	env3, _, _ := runSwitchPrepareJSON(t, oC, tgz, "--cwd", repoB)
	if env3.Result.CLI != "claude" || env3.Result.Mode != "native" || env3.Result.Export != exportID {
		t.Errorf("tar.gz default target = %+v", env3.Result)
	}

	// 4. Archive whose origin.cli is unknown on machine D falls back to normal role resolution.
	fD, stateD := setupSwitchFake(t, "claude", "codex")
	oD := switchOpts(fD, stateD)
	fX, stateX := setupSwitchFake(t, "claude")
	writeCLI(t, fX.home, "exotic", "description: exotic\nstart: [claude]\nchat:\n  id: '^[0-9a-f-]+$'\n  locate: {reader: claude}\n  export: {reader: claude}\n")
	setupRichClaudeChat(t, fX.home, claudeID, repoA, "ok")
	exoticTgz := filepath.Join(t.TempDir(), "exotic.tar.gz")
	if r := runEnv(t, switchOpts(fX, stateX), "chat", "export", "exotic:"+claudeID, "--out", exoticTgz); r.exit != 0 {
		t.Fatalf("exotic export failed: %+v", r)
	}
	writeConfig(t, fD.home, "preset: codex\n")
	env4, _, _ := runSwitchPrepareJSON(t, oD, exoticTgz, "--cwd", repoB)
	if env4.Result.CLI != "codex" || env4.Result.Mode != "canonical" {
		t.Errorf("unknown origin fallback = %+v, want codex canonical", env4.Result)
	}
}

func TestSwitch_FlagsRoleOverridesCwdExtraArgsSummaryRedactAndHumanPrepare(t *testing.T) {
	f, state := setupSwitchFake(t, "claude", "codex", "opencode")
	repo := gitRepo(t)
	wt := filepath.Join(t.TempDir(), "wt-proj")
	mkdir(t, wt)
	writeFile(t, filepath.Join(wt, "gig.yaml"), "preset: wtp\npresets:\n  wtp:\n    roles:\n      worker: { cli: claude, model: wt-model }\n")
	setupRichClaudeChat(t, f.home, claudeID, repo, "ghp_1234567890abcdef1234567890abcdef1234")
	o := switchOpts(f, state)

	// --cwd wt discovers wt/gig.yaml and substitutes {dir} = wt-proj.
	wtEnv, _, _ := runSwitchPrepareJSON(t, o, "claude:"+claudeID, "--role", "worker", "--cwd", wt)
	if wtEnv.Result.CLI != "claude" || wtEnv.Result.Model != "wt-model" || !slices.Contains(wtEnv.Result.Argv, "wt-proj") {
		t.Errorf("wt/gig.yaml resolution = %+v", wtEnv.Result)
	}

	// --role worker --preset claude-codex-kimi resolves codex, overrides -m/-e, attaches --summary, --redact, and -- <extra>.
	sumFile := writeFile(t, filepath.Join(t.TempDir(), "sum.md"), "Handoff with ghp_1234567890abcdef1234567890abcdef1234\n")
	env, _, _ := runSwitchPrepareJSON(t, o, "claude:"+claudeID,
		"--role", "worker", "--preset", "claude-codex-kimi", "-m", "gpt-5.6-sol", "-e", "low", "--cwd", wt,
		"--summary", sumFile, "--redact", "--", "--extra-flag", "val")
	res := env.Result
	if res.CLI != "codex" || res.Model != "gpt-5.6-sol" || res.Effort != "low" || res.SummaryPath == nil {
		t.Fatalf("unexpected result: %+v", res)
	}
	if n := len(res.Argv); n < 4 || res.Argv[n-2] != "--extra-flag" || res.Argv[n-1] != "val" {
		t.Errorf("argv = %q, want trailing [--extra-flag val]", res.Argv)
	}
	if strings.Contains(readFile(t, *res.SummaryPath), "ghp_1234567890abcdef") {
		t.Errorf("summary was not redacted: %s", readFile(t, *res.SummaryPath))
	}

	// Prompt mode puts extra args before the prompt flag.
	pEnv, _, _ := runSwitchPrepareJSON(t, o, "claude:"+claudeID, "--cli", "opencode", "--cwd", wt, "--", "--agent", "plan")
	pArgv := pEnv.Result.Argv
	if len(pArgv) < 4 || !slices.Equal(pArgv[len(pArgv)-4:len(pArgv)-1], []string{"--agent", "plan", "--prompt"}) {
		t.Errorf("prompt mode argv = %q, want [--agent plan --prompt <prompt>]", pArgv)
	}

	// Human --prepare (no --json).
	hr := runEnv(t, o, "switch", "claude:"+claudeID, "--cli", "codex", "--cwd", wt, "--prepare")
	if hr.exit != 0 || hr.stderr != "" {
		t.Fatalf("human --prepare: exit=%d stderr=%q", hr.exit, hr.stderr)
	}
	for _, want := range []string{"canonical", "codex", wt, "resume"} {
		if !strings.Contains(hr.stdout, want) {
			t.Errorf("human --prepare missing %q:\n%s", want, hr.stdout)
		}
	}
}

func TestSwitch_EnvUnexpandedOnPrepareAndValidatedBeforeWrites(t *testing.T) {
	f, state := setupSwitchFake(t, "claude")
	writeCLI(t, f.home, "claude-sec", `description: claude with env
extends: claude
env: { API_KEY: "$SRC_SECRET" }
`)
	repo := filepath.Join(t.TempDir(), "repo")
	mkdir(t, repo)
	setupRichClaudeChat(t, f.home, claudeID, repo, "ok")

	// Set secret: --prepare --json returns unexpanded "$SRC_SECRET" and never leaks the value.
	oSet := switchOpts(f, state, "SRC_SECRET=super-secret-value")
	env, _, r := runSwitchPrepareJSON(t, oSet, "claude:"+claudeID, "--cli", "claude-sec", "--cwd", repo)
	if !maps.Equal(env.Result.Env, map[string]string{"API_KEY": "$SRC_SECRET"}) {
		t.Errorf("env = %+v, want {\"API_KEY\": \"$SRC_SECRET\"}", env.Result.Env)
	}
	if strings.Contains(r.stdout+r.stderr, "super-secret-value") {
		t.Error("secret value leaked in --prepare output")
	}

	// Unset secret: fails in Step A with zero export writes.
	fClean, stateClean := setupSwitchFake(t, "claude")
	writeCLI(t, fClean.home, "claude-sec", `description: claude with env
extends: claude
env: { API_KEY: "$SRC_SECRET" }
`)
	setupRichClaudeChat(t, fClean.home, claudeID, repo, "ok")
	failR := runEnv(t, switchOpts(fClean, stateClean), "switch", "claude:"+claudeID, "--cli", "claude-sec", "--cwd", repo, "--prepare", "--json")
	if failR.exit != 1 {
		t.Fatalf("unset env exit = %d, want 1 (stderr=%q)", failR.exit, failR.stderr)
	}
	if code, msg := errorEnvelope(t, failR); code != "operational" || !strings.Contains(msg, "SRC_SECRET") {
		t.Errorf("error envelope = (%q, %q)", code, msg)
	}
	if exists(filepath.Join(stateClean, "gig", "exports")) {
		t.Error("unset env error created exports directory")
	}
}

func TestSwitch_StepAZeroWriteValidationErrors(t *testing.T) {
	f, state := setupSwitchFake(t, "claude", "codex", "kimi")
	writeUserGemini(t, f.home)
	repo := filepath.Join(t.TempDir(), "repo")
	mkdir(t, repo)
	setupRichClaudeChat(t, f.home, claudeID, repo, "ok")
	setupGeminiChat(t, f.home, geminiID)

	// Create one existing export (with --no-native and normal) to test non-live errors.
	o := switchOpts(f, state)
	expNoNatR := runEnv(t, o, "chat", "export", "claude:"+claudeID, "--no-native", "--json")
	if expNoNatR.exit != 0 {
		t.Fatal(expNoNatR.stderr)
	}
	var expNoNat exportEnvelope
	_ = json.Unmarshal([]byte(expNoNatR.stdout), &expNoNat)
	noNatID := expNoNat.Result.ID

	tgz := filepath.Join(t.TempDir(), "b.tar.gz")
	expR := runEnv(t, o, "chat", "export", "claude:"+claudeID, "--out", tgz, "--json")
	if expR.exit != 0 {
		t.Fatal(expR.stderr)
	}
	var expFull exportEnvelope
	_ = json.Unmarshal([]byte(expR.stdout), &expFull)
	fullDir := expFull.Result.Path

	// Custom CLI with writer but no chat.resume.
	f.agent("noresume")
	writeCLI(t, f.home, "noresume", "description: no resume\nstart: [noresume]\nchat:\n  id: '^[0-9a-f-]+$'\n  import: {reader: claude}\n")

	// Missing binary CLI.
	writeCLI(t, f.home, "ghostcli", "description: ghost\nstart: [gig-test-missing-bin]\nchat:\n  id: '^[0-9a-f-]+$'\n  import: {reader: claude}\n  resume: [--r, '{id}']\n")

	sumFile := writeFile(t, filepath.Join(t.TempDir(), "s.md"), "summary\n")
	notDir := writeFile(t, filepath.Join(t.TempDir(), "file.txt"), "x")

	cases := []struct {
		name     string
		args     []string
		wantExit int
		wantCode string
		wantMsg  string
	}{
		{"missing source", []string{"switch"}, 2, "usage", "accepts 1 arg(s)"},
		{"extra positional", []string{"switch", "claude:" + claudeID, "extra"}, 2, "usage", "accepts 1 arg(s)"},
		{"invalid mode", []string{"switch", "claude:" + claudeID, "--mode", "bogus"}, 2, "usage", "invalid --mode"},
		{"empty cwd", []string{"switch", "claude:" + claudeID, "--cwd="}, 2, "usage", "--cwd requires"},
		{"empty summary", []string{"switch", "claude:" + claudeID, "--summary="}, 2, "usage", "--summary requires"},
		{"summary on export id", []string{"switch", noNatID, "--summary", sumFile}, 2, "usage", "only valid when switching from a live chat"},
		{"redact on export id", []string{"switch", noNatID, "--redact"}, 2, "usage", "only valid when switching from a live chat"},
		{"summary on dir", []string{"switch", fullDir, "--summary", sumFile}, 2, "usage", "only valid when switching from a live chat"},
		{"redact on tarball", []string{"switch", tgz, "--redact"}, 2, "usage", "only valid when switching from a live chat"},
		{"near-miss role", []string{"switch", "claude:" + claudeID, "--role", "sesion"}, 2, "usage", `did you mean "session"`},
		{"alias role", []string{"switch", "claude:" + claudeID, "--role", "quick"}, 2, "usage", "gig shorthand"},
		{"unknown preset", []string{"switch", "claude:" + claudeID, "--preset", "nope"}, 1, "operational", `unknown preset "nope"`},
		{"unknown cli", []string{"switch", "claude:" + claudeID, "--cli", "nope"}, 2, "usage", `unknown CLI "nope"`},
		{"missing binary on PATH", []string{"switch", "claude:" + claudeID, "--cli", "ghostcli"}, 1, "operational", "not on PATH"},
		{"missing cwd dir", []string{"switch", "claude:" + claudeID, "--cwd", filepath.Join(t.TempDir(), "missing")}, 1, "operational", "cwd"},
		{"cwd is a file", []string{"switch", "claude:" + claudeID, "--cwd", notDir}, 1, "operational", "not a directory"},
		{"gemini non-exportable", []string{"switch", "gemini:" + geminiID, "--cli", "claude"}, 1, "operational", "gemini"},
		{"native cross-cli", []string{"switch", "claude:" + claudeID, "--cli", "codex", "--mode", "native"}, 1, "operational", "native"},
		{"native on no-native bundle", []string{"switch", noNatID, "--cli", "claude", "--mode", "native"}, 1, "operational", "no native files"},
		{"canonical on kimi", []string{"switch", "claude:" + claudeID, "--cli", "kimi", "--mode", "canonical"}, 1, "operational", "canonical"},
		{"writer without resume", []string{"switch", "claude:" + claudeID, "--cli", "noresume", "--mode", "canonical"}, 1, "operational", "resume"},
	}

	exportsSnap := snapshotFiles(t, filepath.Join(state, "gig", "exports"))
	codexSnap := snapshotFiles(t, filepath.Join(f.home, ".codex"))

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := runEnv(t, o, append(tc.args, "--prepare", "--json")...)
			if r.exit != tc.wantExit {
				t.Fatalf("exit = %d, want %d (stderr=%q stdout=%q)", r.exit, tc.wantExit, r.stderr, r.stdout)
			}
			code, msg := errorEnvelope(t, r)
			if code != tc.wantCode {
				t.Errorf("code = %q, want %q (msg=%q)", code, tc.wantCode, msg)
			}
			if !strings.Contains(strings.ToLower(msg), strings.ToLower(tc.wantMsg)) {
				t.Errorf("msg = %q, want substring %q", msg, tc.wantMsg)
			}
			f.wantNotRun()
		})
	}

	if !maps.Equal(exportsSnap, snapshotFiles(t, filepath.Join(state, "gig", "exports"))) {
		t.Error("Step A validation failures modified <state>/gig/exports")
	}
	if !maps.Equal(codexSnap, snapshotFiles(t, filepath.Join(f.home, ".codex"))) {
		t.Error("Step A validation failures created files in ~/.codex")
	}
}

func TestSwitch_InteractiveExecChdirEnvAndKimiNotice(t *testing.T) {
	// 1. Live claude -> codex interactive exec with --cwd, expanded env, and same PID.
	f, state := setupSwitchFake(t, "claude", "codex")
	writeCLI(t, f.home, "codex-sec", "extends: codex\nenv: { CODEX_TOKEN: \"$MY_TOKEN\" }\n")
	origRepo := filepath.Join(t.TempDir(), "orig")
	wtRepo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mkdir(t, origRepo)
	setupRichClaudeChat(t, f.home, claudeID, origRepo, "ok")

	o := switchOpts(f, state, "MY_TOKEN=tok-123", "GIG_FAKE_ENVS=CODEX_TOKEN", "GIG_FAKE_EXIT=6")
	p := startEnv(t, o, "switch", "claude:"+claudeID, "--cli", "codex-sec", "--cwd", wtRepo, "--", "--extra")
	pid := p.pid()
	r := p.wait()
	if r.exit != 6 || r.stdout != "out" {
		t.Fatalf("exec codex: exit=%d stdout=%q stderr=%q", r.exit, r.stdout, r.stderr)
	}
	if got := strings.TrimSpace(f.read("pid")); got != strconv.Itoa(pid) {
		t.Errorf("agent pid = %s, want gig pid %d (exec)", got, pid)
	}
	if got := strings.TrimSpace(f.read("pwd")); got != wtRepo {
		t.Errorf("agent cwd = %q, want %q", got, wtRepo)
	}
	if got := f.read("env"); got != "CODEX_TOKEN=tok-123\n" {
		t.Errorf("agent env = %q, want CODEX_TOKEN=tok-123", got)
	}
	argv := f.argv()
	if len(argv) < 3 || argv[len(argv)-3] != "resume" || argv[len(argv)-1] != "--extra" {
		t.Errorf("agent argv = %q", argv)
	}

	// 2. Live claude -> kimi (mode == prompt && start_prompt == "") prints stderr notice with transcript.md and prompt.
	f2, state2 := setupSwitchFake(t, "claude", "kimi")
	setupRichClaudeChat(t, f2.home, claudeID, origRepo, "ok")
	o2 := switchOpts(f2, state2)
	r2 := runEnv(t, o2, "switch", "claude:"+claudeID, "--cli", "kimi", "--cwd", wtRepo)
	if r2.exit != 0 || r2.stdout != "out" {
		t.Fatalf("exec kimi: exit=%d stdout=%q stderr=%q", r2.exit, r2.stdout, r2.stderr)
	}
	if !strings.Contains(r2.stderr, "transcript.md") || !strings.Contains(r2.stderr, "Load and continue from the exported chat") {
		t.Errorf("kimi stderr missing prompt notice: %q", r2.stderr)
	}
	for _, a := range f2.argv() {
		if strings.Contains(a, "transcript.md") {
			t.Errorf("kimi argv unexpectedly received prompt: %q", f2.argv())
		}
	}
}

func TestSwitch_ReservedCommandName(t *testing.T) {
	o := opts{home: t.TempDir()}
	r := runEnv(t, o, "role", "add", "switch", "--by", "fab")
	if r.exit != 1 || !strings.Contains(r.stderr, `"switch" is a gig command`) {
		t.Errorf("role add switch: exit=%d stderr=%q", r.exit, r.stderr)
	}
	dump := runEnv(t, o, "help-dump")
	if dump.exit != 0 || !strings.Contains(dump.stdout, `"name":"switch"`) && !strings.Contains(dump.stdout, `"name": "switch"`) {
		t.Errorf("help-dump missing switch: %s", dump.stdout)
	}
}

func setupGeminiChat(t *testing.T, home, id string) string {
	t.Helper()
	return writeGeminiChat(t, filepath.Join(home, ".gemini"), "proj", id)
}
