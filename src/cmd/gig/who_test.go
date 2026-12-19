package main

import (
	"encoding/json"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// whoResult mirrors `result` of the `gig who --json` envelope.
type whoResult struct {
	Role       string `json:"role"`
	Registered bool   `json:"registered"`
	Preset     string `json:"preset"`
	CLI        string `json:"cli"`
	Model      string `json:"model"`
	Effort     string `json:"effort"`
	Command    struct {
		Start  []string `json:"start"`
		Run    []string `json:"run"`
		ACP    []string `json:"acp"`
		Prompt string   `json:"prompt"`
	} `json:"command"`
	Env map[string]string `json:"env"`
	Can struct {
		Run      bool     `json:"run"`
		Effort   []string `json:"effort"`
		Approval []string `json:"approval"`
		Resume   bool     `json:"resume"`
		Fork     bool     `json:"fork"`
		ACP      bool     `json:"acp"`
		Native   bool     `json:"native"`
	} `json:"can"`
	Approval    string `json:"approval"`
	SkillPrefix string `json:"skill_prefix"`
	Chat        string `json:"chat"`
	StartPrompt string `json:"start_prompt"`
}

type whoSource struct {
	Layer  string            `json:"layer"`
	Name   string            `json:"name"`
	Path   string            `json:"path"`
	Detail string            `json:"detail"`
	Set    map[string]string `json:"set"`
}

type whoEnvelope struct {
	Schema   int             `json:"schema"`
	Result   whoResult       `json:"result"`
	Sources  []whoSource     `json:"sources"`
	Warnings []string        `json:"warnings"`
	Error    json.RawMessage `json:"error"`
}

// whoJSON runs `gig who <args> --json`, requires exit 0 and decodes stdout.
func whoJSON(t *testing.T, o opts, args ...string) (whoEnvelope, result) {
	t.Helper()
	r := runEnv(t, o, append([]string{"who"}, append(args, "--json")...)...)
	if r.exit != 0 {
		t.Fatalf("gig who %v: exit %d, stderr %q, stdout %q", args, r.exit, r.stderr, r.stdout)
	}
	var env whoEnvelope
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatalf("gig who %v: stdout is not one JSON object: %v\n%s", args, err, r.stdout)
	}
	if env.Schema != 1 {
		t.Errorf("schema = %d, want 1", env.Schema)
	}
	return env, r
}

// src returns sources[i], failing the test (not panicking) when the envelope
// carries fewer layers.
func src(t *testing.T, env whoEnvelope, i int) whoSource {
	t.Helper()
	if i >= len(env.Sources) {
		t.Fatalf("sources has %d layers, want index %d: %+v", len(env.Sources), i, env.Sources)
	}
	return env.Sources[i]
}

// tail returns the preset and cli layers (sources[4:]).
func tail(t *testing.T, env whoEnvelope) []whoSource {
	t.Helper()
	src(t, env, 5)
	return env.Sources[4:]
}

// errorEnvelope decodes the --json error envelope from stdout.
func errorEnvelope(t *testing.T, r result) (code, message string) {
	t.Helper()
	var env struct {
		Schema int `json:"schema"`
		Error  struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatalf("stdout is not an error envelope: %v\n%q", err, r.stdout)
	}
	if env.Schema != 1 || env.Result != nil {
		t.Errorf("error envelope = %s, want schema 1 and no result", r.stdout)
	}
	return env.Error.Code, env.Error.Message
}

// The three CLIs that joined the roster ship no role model, so an empty model
// and effort drop with their flags, just as kimi's do.
func TestWho_TwoNewCLIs(t *testing.T) {
	cases := []struct {
		cli           string
		start, run    []string
		modeledStart  []string
		modeledRun    []string
		model, effort string
	}{
		{
			cli:   "copilot",
			start: []string{"copilot", "--yolo"}, run: []string{"copilot", "--yolo", "-s"},
			modeledStart: []string{"copilot", "--yolo", "--model", "cp", "--reasoning-effort", "high"},
			modeledRun:   []string{"copilot", "--yolo", "-s", "--model", "cp", "--reasoning-effort", "high"},
			model:        "cp", effort: "high",
		},
		{
			cli:   "opencode",
			start: []string{"opencode", "--auto"}, run: []string{"opencode", "run", "--auto"},
			modeledStart: []string{"opencode", "--auto", "-m", "oc"},
			modeledRun:   []string{"opencode", "run", "--auto", "-m", "oc"}, model: "oc",
		},
	}
	for _, tc := range cases {
		t.Run(tc.cli, func(t *testing.T) {
			env, _ := whoJSON(t, opts{}, "worker", "--cli", tc.cli)
			if got := env.Result.Command.Start; !reflect.DeepEqual(got, tc.start) {
				t.Errorf("start = %v, want %v", got, tc.start)
			}
			if got := env.Result.Command.Run; !reflect.DeepEqual(got, tc.run) {
				t.Errorf("run = %v, want %v", got, tc.run)
			}
			args := []string{"worker", "--cli", tc.cli, "--model", tc.model}
			if tc.effort != "" {
				args = append(args, "--effort", tc.effort)
			}
			env, _ = whoJSON(t, opts{}, args...)
			if got := env.Result.Command.Start; !reflect.DeepEqual(got, tc.modeledStart) {
				t.Errorf("modeled start = %v, want %v", got, tc.modeledStart)
			}
			if got := env.Result.Command.Run; !reflect.DeepEqual(got, tc.modeledRun) {
				t.Errorf("modeled run = %v, want %v", got, tc.modeledRun)
			}
		})
	}
}

func TestWho_DefaultRoleIsSession(t *testing.T) {
	o := opts{home: t.TempDir(), dir: t.TempDir()} // same {dir} for both lookups
	a, _ := whoJSON(t, o)
	b, _ := whoJSON(t, o, "session")
	if !reflect.DeepEqual(a, b) {
		t.Errorf("`gig who` = %+v\n`gig who session` = %+v", a, b)
	}
	if a.Result.Role != "session" || !a.Result.Registered {
		t.Errorf("role = %q registered = %v", a.Result.Role, a.Result.Registered)
	}
}

func TestWho_OrchestratorDefaults(t *testing.T) {
	for _, tc := range []struct {
		cli  string
		want pick
	}{
		{"", pick{"claude", "sonnet", "medium"}},
		{"claude", pick{"claude", "sonnet", "medium"}},
		{"codex", pick{"codex", "gpt-6.3-astra", "medium"}},
		{"agy", pick{"agy", "gemini-4-carbon", "medium"}},
		{"kimi", pick{"kimi", "", ""}},
	} {
		args := []string{"orchestrator"}
		if tc.cli != "" {
			args = append(args, "--cli", tc.cli)
		}
		env, r := whoJSON(t, opts{}, args...)
		if got := picked(env); got != tc.want {
			t.Errorf("%v: got %+v, want %+v", args, got, tc.want)
		}
		if env.Result.Role != "orchestrator" || env.Result.Preset != "claude" || !env.Result.Registered ||
			!reflect.DeepEqual(env.Warnings, []string{}) || r.stderr != "" || env.Error != nil || len(env.Sources) != 6 {
			t.Errorf("%v: unexpected response %s, stderr %q", args, r.stdout, r.stderr)
		}
	}
	r := run(t, "who", "orchestrator")
	if r.exit != 0 || r.stderr != "" || !regexp.MustCompile(`(?m)^role {2,}orchestrator {2,}shipped$`).MatchString(r.stdout) {
		t.Errorf("human result: exit %d, stdout %q, stderr %q", r.exit, r.stdout, r.stderr)
	}
}

func TestWho_RoleTable(t *testing.T) {
	cases := []struct {
		args               []string
		cli, model, effort string
	}{
		{[]string{"session"}, "claude", "opus", "high"},
		{[]string{"worker"}, "claude", "sonnet", "high"},
		{[]string{"review"}, "claude", "opus", "high"},
		{[]string{"fast"}, "claude", "sonnet", "medium"},
		{[]string{"session", "--cli", "codex"}, "codex", "gpt-6.3-astra", "high"},
		{[]string{"worker", "--cli", "codex"}, "codex", "gpt-6.3-astra", "high"},
		{[]string{"review", "--cli", "codex"}, "codex", "gpt-5.6-sol", "xhigh"},
		{[]string{"fast", "--cli", "codex"}, "codex", "gpt-5.6-luna", "low"},
		{[]string{"session", "--cli", "agy"}, "agy", "gemini-4-carbon", "high"},
		{[]string{"worker", "--cli", "agy"}, "agy", "gemini-4-carbon", "high"},
		{[]string{"review", "--cli", "agy"}, "agy", "gemini-4-carbon", "high"},
		{[]string{"fast", "--cli", "agy"}, "agy", "gemini-3.8-flash", "low"},
	}
	for _, c := range cases {
		t.Run(strings.Join(c.args, "_"), func(t *testing.T) {
			env, _ := whoJSON(t, opts{}, c.args...)
			got := env.Result
			if got.CLI != c.cli || got.Model != c.model || got.Effort != c.effort {
				t.Errorf("got %s/%s/%s, want %s/%s/%s", got.CLI, got.Model, got.Effort, c.cli, c.model, c.effort)
			}
			if got.Preset != "claude" {
				t.Errorf("preset = %q, want the built-in claude", got.Preset)
			}
		})
	}
}

func TestWho_FlagsOverride(t *testing.T) {
	env, _ := whoJSON(t, opts{}, "review", "--model", "m1", "--effort", "low")
	if r := env.Result; r.CLI != "claude" || r.Model != "m1" || r.Effort != "low" {
		t.Errorf("got %s/%s/%s, want claude/m1/low", r.CLI, r.Model, r.Effort)
	}
	want := []string{"claude", "--permission-mode", "bypassPermissions", "-n"}
	if got := env.Result.Command.Start[:4]; !reflect.DeepEqual(got, want) {
		t.Errorf("start prefix = %v, want %v", got, want)
	}
	if !contains(env.Result.Command.Start, "m1") || !contains(env.Result.Command.Start, "low") {
		t.Errorf("start %v lacks the overridden model and effort", env.Result.Command.Start)
	}

	// --cli re-derives; --model on top of it keeps that CLI's own effort.
	env, _ = whoJSON(t, opts{}, "review", "--cli", "codex", "--model", "m2")
	if r := env.Result; r.CLI != "codex" || r.Model != "m2" || r.Effort != "xhigh" {
		t.Errorf("got %s/%s/%s, want codex/m2/xhigh", r.CLI, r.Model, r.Effort)
	}
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func TestWho_UnknownRoleResolvesAsWorker(t *testing.T) {
	env, r := whoJSON(t, opts{}, "foo")
	got := env.Result
	if got.Role != "foo" || got.Registered {
		t.Errorf("role = %q registered = %v, want foo / false", got.Role, got.Registered)
	}
	if got.CLI != "claude" || got.Model != "sonnet" || got.Effort != "high" {
		t.Errorf("got %s/%s/%s, want the worker's claude/sonnet/high", got.CLI, got.Model, got.Effort)
	}
	const warn = `warning: role "foo" is not registered; resolving it as a worker`
	if !strings.Contains(r.stderr, warn) {
		t.Errorf("stderr = %q, want it to contain %q", r.stderr, warn)
	}
	if len(env.Warnings) != 1 || !strings.Contains(env.Warnings[0], `role "foo" is not registered`) {
		t.Errorf("warnings = %v", env.Warnings)
	}
}

func TestWho_InvalidRoleNameIsUsageError(t *testing.T) {
	for _, bad := range []string{"has space", "bad/name", ".hidden"} {
		r := runEnv(t, opts{}, "who", bad)
		if r.exit != 2 || r.stdout != "" || r.stderr == "" {
			t.Errorf("who %q: exit %d, stdout %q, stderr %q; want exit 2 with only stderr", bad, r.exit, r.stdout, r.stderr)
		}
	}
	r := runEnv(t, opts{}, "who", "bad/name", "--json")
	code, msg := errorEnvelope(t, r)
	if r.exit != 2 || code != "usage" || !strings.Contains(msg, "bad/name") {
		t.Errorf("exit %d, code %q, message %q", r.exit, code, msg)
	}
}

func TestWho_EnvelopeShape(t *testing.T) {
	env, r := whoJSON(t, opts{}, "review", "--cli", "codex")
	if r.stderr != "" {
		t.Errorf("stderr = %q, want empty", r.stderr)
	}
	got := env.Result
	if got.Role != "review" || !got.Registered || got.Preset != "claude" ||
		got.CLI != "codex" || got.Model != "gpt-5.6-sol" || got.Effort != "xhigh" {
		t.Errorf("result = %+v", got)
	}
	wantStart := []string{"codex", "--dangerously-bypass-approvals-and-sandbox", "-m", "gpt-5.6-sol", "-c", "model_reasoning_effort=xhigh"}
	wantRun := []string{"codex", "exec", "--dangerously-bypass-approvals-and-sandbox", "-m", "gpt-5.6-sol", "-c", "model_reasoning_effort=xhigh"}
	if !reflect.DeepEqual(got.Command.Start, wantStart) || !reflect.DeepEqual(got.Command.Run, wantRun) || got.Command.Prompt != "stdin" {
		t.Errorf("command = %+v", got.Command)
	}
	if got.Env == nil || len(got.Env) != 0 {
		t.Errorf("env = %v, want {}", got.Env)
	}
	if !got.Can.Run || !got.Can.Resume || !got.Can.Fork || got.Can.Native || !reflect.DeepEqual(got.Can.Effort, []string{"low", "medium", "high", "xhigh"}) {
		t.Errorf("can = %+v", got.Can)
	}
	if got.SkillPrefix != "$" {
		t.Errorf("skill_prefix = %q, want $", got.SkillPrefix)
	}

	// sources: flag, hook, config, repo, preset, cli — in precedence order,
	// shadowed values kept; hook, config and repo are present (empty) even when
	// nothing names a preset.
	want := []whoSource{
		{Layer: "flag", Set: map[string]string{"cli": "codex"}},
		{Layer: "hook", Set: map[string]string{}},
		{Layer: "config", Set: map[string]string{}},
		{Layer: "repo", Set: map[string]string{}},
		{Layer: "preset", Name: "claude", Set: map[string]string{"cli": "claude"}},
		{Layer: "cli", Name: "codex", Set: map[string]string{"model": "gpt-5.6-sol", "effort": "xhigh", "approval": "bypass"}},
	}
	if !reflect.DeepEqual(env.Sources, want) {
		t.Errorf("sources = %+v\nwant     %+v", env.Sources, want)
	}

	// warnings is always present as an array, even when empty.
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(r.stdout), &raw); err != nil {
		t.Fatal(err)
	}
	if string(raw["warnings"]) != "[]" {
		t.Errorf("warnings = %s, want []", raw["warnings"])
	}
	if _, ok := raw["error"]; ok {
		t.Error("success envelope must not carry error")
	}
}

func TestWho_SourcesWithNoFlagsKeepsEmptyFlagLayer(t *testing.T) {
	env, _ := whoJSON(t, opts{}, "worker")
	layers := []string{"flag", "hook", "config", "repo", "preset", "cli"}
	if len(env.Sources) != len(layers) {
		t.Fatalf("sources = %+v", env.Sources)
	}
	for i, l := range layers {
		if env.Sources[i].Layer != l {
			t.Fatalf("sources[%d].layer = %q, want %q (order flag, hook, config, repo, preset, cli): %+v", i, env.Sources[i].Layer, l, env.Sources)
		}
	}
	for _, i := range []int{0, 1, 2, 3} {
		if env.Sources[i].Set == nil || len(env.Sources[i].Set) != 0 {
			t.Errorf("sources[%d] (%s).set = %v, want {}", i, env.Sources[i].Layer, env.Sources[i].Set)
		}
	}
	if got := src(t, env, 4).Set["cli"]; got != "claude" {
		t.Errorf("preset.set.cli = %q", got)
	}
}

func TestWho_FlagLayerRecordsModelAndEffort(t *testing.T) {
	env, _ := whoJSON(t, opts{}, "worker", "--model", "m9", "--effort", "low")
	want := map[string]string{"model": "m9", "effort": "low"}
	if !reflect.DeepEqual(src(t, env, 0).Set, want) {
		t.Errorf("flag.set = %v, want %v", src(t, env, 0).Set, want)
	}
	// The cli layer still lists what it supplied, shadowed.
	cli := src(t, env, 5)
	if cli.Set["model"] != "sonnet" || cli.Set["effort"] != "high" {
		t.Errorf("cli.set = %v, want shadowed sonnet/high", cli.Set)
	}
}

func TestWho_UnknownCLI(t *testing.T) {
	r := runEnv(t, opts{}, "who", "--cli", "nope")
	if r.exit != 1 || r.stdout != "" {
		t.Fatalf("exit %d, stdout %q", r.exit, r.stdout)
	}
	if !strings.Contains(r.stderr, `gig: unknown CLI "nope" (known: agy, claude, codex, copilot, kimi, opencode, pi)`) {
		t.Errorf("stderr = %q", r.stderr)
	}

	r = runEnv(t, opts{}, "who", "--cli", "nope", "--json")
	code, msg := errorEnvelope(t, r)
	if r.exit != 1 || code != "operational" || !strings.Contains(msg, `unknown CLI "nope"`) {
		t.Errorf("exit %d, code %q, message %q", r.exit, code, msg)
	}
	if !strings.Contains(r.stderr, `unknown CLI "nope"`) {
		t.Errorf("--json must still print the message on stderr, got %q", r.stderr)
	}
}

func TestWho_UsageErrors(t *testing.T) {
	cases := [][]string{
		{"who", "--bogus"},
		{"who", "a", "b"},
	}
	for _, args := range cases {
		r := runEnv(t, opts{}, args...)
		if r.exit != 2 || r.stdout != "" || r.stderr == "" {
			t.Errorf("gig %v: exit %d, stdout %q, stderr %q; want exit 2, stderr only", args, r.exit, r.stdout, r.stderr)
		}
		r = runEnv(t, opts{}, append(args, "--json")...)
		code, msg := errorEnvelope(t, r)
		if r.exit != 2 || code != "usage" || msg == "" || r.stderr == "" {
			t.Errorf("gig %v --json: exit %d, code %q, message %q, stderr %q", args, r.exit, code, msg, r.stderr)
		}
	}
	for _, flag := range []string{"--cli", "--preset"} {
		if r := runEnv(t, opts{}, "who", flag); r.exit != 2 || r.stdout != "" {
			t.Errorf("%s without a value: exit %d, stdout %q", flag, r.exit, r.stdout)
		}
	}
	// --json anywhere in the arguments, including before the bad flag.
	r := runEnv(t, opts{}, "who", "--json", "--bogus")
	if code, _ := errorEnvelope(t, r); r.exit != 2 || code != "usage" {
		t.Errorf("--json first: exit %d, code %q", r.exit, code)
	}
}

func TestWho_HumanLayout(t *testing.T) {
	r := runEnv(t, opts{}, "who", "review", "--cli", "codex")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	lines := strings.Split(strings.TrimRight(r.stdout, "\n"), "\n")
	if len(lines) != 9 {
		t.Fatalf("want 9 lines, got %d:\n%s", len(lines), r.stdout)
	}
	cols := []struct{ field, value, source string }{
		{"role", "review", "shipped"},
		{"preset", "claude", "built-in"},
		{"cli", "codex", "--cli"},
		{"model", "gpt-5.6-sol", "cli codex"},
		{"effort", "xhigh", "cli codex"},
		{"prompt", "stdin", "cli codex"},
		{"approval", "bypass", "cli codex"},
	}
	sourceCol := -1
	for i, c := range cols {
		re := regexp.MustCompile(`^` + regexp.QuoteMeta(c.field) + ` {2,}` + regexp.QuoteMeta(c.value) + ` {2,}` + regexp.QuoteMeta(c.source) + `$`)
		if !re.MatchString(lines[i]) {
			t.Errorf("line %d = %q, want field %q value %q source %q", i, lines[i], c.field, c.value, c.source)
			continue
		}
		idx := strings.LastIndex(lines[i], c.source)
		if sourceCol == -1 {
			sourceCol = idx
		} else if idx != sourceCol {
			t.Errorf("line %d: source starts at column %d, others at %d (columns must align)", i, idx, sourceCol)
		}
	}
	if want := "start      codex --dangerously-bypass-approvals-and-sandbox -m gpt-5.6-sol -c model_reasoning_effort=xhigh"; lines[7] != want {
		t.Errorf("start line = %q\nwant        %q", lines[7], want)
	}
	if want := "run        codex exec --dangerously-bypass-approvals-and-sandbox -m gpt-5.6-sol -c model_reasoning_effort=xhigh"; lines[8] != want {
		t.Errorf("run line = %q\nwant       %q", lines[8], want)
	}
}

func TestWho_HumanLayoutSourcesAndQuoting(t *testing.T) {
	// A flag-supplied model with a space is shell-quoted on the start line.
	r := runEnv(t, opts{}, "who", "fast", "--model", "my model")
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if !regexp.MustCompile(`(?m)^model {2,}my model {2,}--model$`).MatchString(r.stdout) {
		t.Errorf("model line missing or wrong source:\n%s", r.stdout)
	}
	if !regexp.MustCompile(`(?m)^start {6}claude .* --model 'my model' `).MatchString(r.stdout) {
		t.Errorf("start line must shell-quote 'my model':\n%s", r.stdout)
	}
	if !regexp.MustCompile(`(?m)^effort {2,}medium {2,}cli claude$`).MatchString(r.stdout) {
		t.Errorf("effort line should come from cli claude:\n%s", r.stdout)
	}

	// An unknown role is labelled unregistered, with the warning on stderr only.
	r = runEnv(t, opts{}, "who", "foo")
	if !regexp.MustCompile(`(?m)^role {2,}foo {2,}unregistered$`).MatchString(r.stdout) {
		t.Errorf("role line:\n%s", r.stdout)
	}
	if strings.Contains(r.stdout, "warning") || !strings.Contains(r.stderr, "warning:") {
		t.Errorf("warnings belong on stderr only: stdout %q stderr %q", r.stdout, r.stderr)
	}

	// Empty values print "-" with source "cli default"; kimi ships no model.
	r = runEnv(t, opts{}, "who", "worker", "--cli", "kimi")
	for _, field := range []string{"model", "effort"} {
		if !regexp.MustCompile(`(?m)^` + field + ` {2,}- {2,}cli default$`).MatchString(r.stdout) {
			t.Errorf("%s line must be `-` / `cli default`:\n%s", field, r.stdout)
		}
	}
}

const ultraEffortWarning = `CLI "claude" does not list effort "ultra" (lists: low, medium, high, xhigh, max); passing it through`

func TestWho_EffortFlagWarnings(t *testing.T) {
	f := newFake(t)
	f.agent("claude")
	f.agent("kimi")
	r := runEnv(t, f.opts(), "who", "review", "--effort", "ultra")
	if r.exit != 0 || r.stderr != "warning: "+ultraEffortWarning+"\n" {
		t.Errorf("exit = %d, stderr = %q", r.exit, r.stderr)
	}
	if !regexp.MustCompile(`(?m)^effort +ultra +--effort$`).MatchString(r.stdout) {
		t.Errorf("who did not display the effort override:\n%s", r.stdout)
	}
	env, r := whoJSON(t, f.opts(), "review", "--effort", "ultra")
	if r.stderr != "warning: "+ultraEffortWarning+"\n" || !reflect.DeepEqual(env.Warnings, []string{ultraEffortWarning}) {
		t.Errorf("stderr = %q, envelope warnings = %q", r.stderr, env.Warnings)
	}
	for _, argv := range [][]string{env.Result.Command.Start, env.Result.Command.Run} {
		if len(argv) < 2 || !reflect.DeepEqual(argv[len(argv)-2:], []string{"--effort", "ultra"}) {
			t.Errorf("argv = %q, want --effort ultra", argv)
		}
	}
	var raw struct {
		Result map[string]json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &raw); err != nil {
		t.Fatal(err)
	}
	fields := []string{"role", "registered", "preset", "cli", "model", "effort", "command", "env", "can", "skill_prefix"}
	for _, field := range fields {
		if _, ok := raw.Result[field]; !ok {
			t.Errorf("who result omits %q", field)
		}
	}
	env, r = whoJSON(t, f.opts(), "review", "--effort", "max")
	if r.stderr != "" || len(env.Warnings) != 0 || env.Result.Effort != "max" {
		t.Errorf("listed effort: got %q, stderr %q, warnings %q", env.Result.Effort, r.stderr, env.Warnings)
	}
	env, r = whoJSON(t, f.opts(), "review", "--cli", "kimi", "--effort", "high")
	const ignored = `CLI "kimi" takes no effort; --effort ignored`
	if r.stderr != "warning: "+ignored+"\n" || !reflect.DeepEqual(env.Warnings, []string{ignored}) || env.Result.Effort != "" {
		t.Errorf("effortless CLI: got effort %q, stderr %q, warnings %q", env.Result.Effort, r.stderr, env.Warnings)
	}
}

func TestWho_EffortFlagWithNoListedLevels(t *testing.T) {
	f := newFake(t)
	f.agent("no-levels")
	writeCLI(t, f.home, "no-levels", `description: accepts effort without a list
start: [no-levels, --effort, "{effort}"]
run: [no-levels, --effort, "{effort}"]
`)
	env, r := whoJSON(t, f.opts(), "review", "--cli", "no-levels", "--effort", "ultra")
	if r.stderr != "" || len(env.Warnings) != 0 || env.Result.Effort != "ultra" {
		t.Errorf("effort = %q, stderr = %q, warnings = %q", env.Result.Effort, r.stderr, env.Warnings)
	}
	want := []string{"no-levels", "--effort", "ultra"}
	if !reflect.DeepEqual(env.Result.Command.Start, want) || !reflect.DeepEqual(env.Result.Command.Run, want) {
		t.Errorf("start = %q, run = %q, want both %q", env.Result.Command.Start, env.Result.Command.Run, want)
	}
}

func TestWho_EffortFlagUsesDefinitionWithCachedModel(t *testing.T) {
	m := newModelsEnv(t)
	m.writeEntryFor("codex", `{"reader":"codex"}`, 0,
		modelRow{ID: "gpt-6.2-sol", Efforts: []string{"ultra"}, Source: "tool"})
	env, r := whoJSON(t, m.opts(), "worker", "--cli", "codex", "--model", "gpt-6.2-sol", "--effort", "ultra")
	const want = `CLI "codex" does not list effort "ultra" (lists: low, medium, high, xhigh); passing it through`
	if !reflect.DeepEqual(env.Warnings, []string{want}) || r.stderr != "warning: "+want+"\n" {
		t.Errorf("stderr = %q, envelope warnings = %q", r.stderr, env.Warnings)
	}
	if n := m.runs("codex"); n != 0 {
		t.Errorf("codex ran %d times", n)
	}
}

// TestWho_AgyTakesEffort: agy 1.5.28 has a separate --effort flag, so an
// effort the definition lists resolves without a warning and reaches the argv,
// and one it does not list warns as it does for any CLI that lists levels.
func TestWho_AgyTakesEffort(t *testing.T) {
	env, r := whoJSON(t, opts{}, "worker", "--cli", "agy", "--effort", "high")
	if env.Result.Effort != "high" || r.stderr != "" || len(env.Warnings) != 0 {
		t.Errorf("effort = %q, stderr = %q, warnings = %v, want high and no warning", env.Result.Effort, r.stderr, env.Warnings)
	}
	want := []string{"agy", "--dangerously-skip-permissions", "--model", "gemini-4-carbon", "--effort", "high"}
	if !reflect.DeepEqual(env.Result.Command.Start, want) {
		t.Errorf("start = %v, want %v", env.Result.Command.Start, want)
	}
	if got := env.Result.Can.Effort; !reflect.DeepEqual(got, []string{"low", "medium", "high", "xhigh"}) {
		t.Errorf("can.effort = %v", got)
	}

	env, r = whoJSON(t, opts{}, "worker", "--cli", "agy", "--effort", "max")
	const unlisted = `CLI "agy" does not list effort "max" (lists: low, medium, high, xhigh); passing it through`
	if !reflect.DeepEqual(env.Warnings, []string{unlisted}) || r.stderr != "warning: "+unlisted+"\n" || env.Result.Effort != "max" {
		t.Errorf("effort %q, stderr %q, warnings %q, want the unlisted-effort warning", env.Result.Effort, r.stderr, env.Warnings)
	}
}

// TestWho_AgyFastRoleCommands: the fast role is a 3.8 flash model at low
// effort, passed as separate --model and --effort arguments to start and run.
func TestWho_AgyFastRoleCommands(t *testing.T) {
	env, _ := whoJSON(t, opts{}, "fast", "--cli", "agy")
	got := env.Result
	if got.Model != "gemini-3.8-flash" || got.Effort != "low" {
		t.Fatalf("model/effort = %s/%s", got.Model, got.Effort)
	}
	if want := []string{"agy", "--dangerously-skip-permissions", "--print-timeout", "120m", "--model", "gemini-3.8-flash", "--effort", "low"}; !reflect.DeepEqual(got.Command.Run, want) {
		t.Errorf("run = %v, want %v", got.Command.Run, want)
	}
}

func TestWho_KimiShipsNoModel(t *testing.T) {
	env, _ := whoJSON(t, opts{}, "worker", "--cli", "kimi")
	got := env.Result
	if got.Model != "" || got.Effort != "" {
		t.Errorf("model/effort = %q/%q, want both empty", got.Model, got.Effort)
	}
	if !reflect.DeepEqual(got.Command.Start, []string{"kimi", "--auto"}) {
		t.Errorf("start = %v, want [kimi --auto]", got.Command.Start)
	}
	if !reflect.DeepEqual(got.Command.Run, []string{"kimi"}) || got.Command.Prompt != "flag:-p" {
		t.Errorf("run = %v prompt = %q", got.Command.Run, got.Command.Prompt)
	}
	if got.SkillPrefix != "/" {
		t.Errorf("skill_prefix = %q", got.SkillPrefix)
	}
}

func TestWho_ShippedAgyCommands(t *testing.T) {
	env, _ := whoJSON(t, opts{}, "review", "--cli", "agy")
	got := env.Result.Command
	if !reflect.DeepEqual(got.Start, []string{"agy", "--dangerously-skip-permissions", "--model", "gemini-4-carbon", "--effort", "high"}) {
		t.Errorf("start = %v", got.Start)
	}
	wantRun := []string{"agy", "--dangerously-skip-permissions", "--print-timeout", "120m", "--model", "gemini-4-carbon", "--effort", "high"}
	if !reflect.DeepEqual(got.Run, wantRun) || got.Prompt != "flag:-p" {
		t.Errorf("run = %v prompt = %q", got.Run, got.Prompt)
	}
}

func TestWho_ClaudeStartNamesSessionAfterDir(t *testing.T) {
	dir := t.TempDir() + "/myproj"
	mkdir(t, dir)
	env, _ := whoJSON(t, opts{dir: dir}, "session")
	want := []string{"claude", "--permission-mode", "bypassPermissions", "-n", "myproj", "--model", "opus", "--effort", "high"}
	if !reflect.DeepEqual(env.Result.Command.Start, want) {
		t.Errorf("start = %v\nwant    %v", env.Result.Command.Start, want)
	}
	wantRun := []string{"claude", "-p", "--permission-mode", "bypassPermissions", "--model", "opus", "--effort", "high"}
	if !reflect.DeepEqual(env.Result.Command.Run, wantRun) {
		t.Errorf("run = %v\nwant  %v", env.Result.Command.Run, wantRun)
	}
	if !env.Result.Can.Native || env.Result.SkillPrefix != "/" {
		t.Errorf("can = %+v skill_prefix = %q", env.Result.Can, env.Result.SkillPrefix)
	}
}

func TestWho_WorkerEntryDoesNotFlowToOtherRoles(t *testing.T) {
	home := t.TempDir()
	writeCLI(t, home, "both", `description: worker and review entries
start: [both, "{model}"]
roles:
  worker: { model: w, effort: low }
  review: { model: r }
`)
	env, _ := whoJSON(t, opts{home: home}, "review", "--cli", "both")
	if env.Result.Model != "r" {
		t.Errorf("review model = %q, want its own entry r, not the worker's w", env.Result.Model)
	}
}

func TestWho_WorkerEntryFallbackForRolesWithoutOne(t *testing.T) {
	home := t.TempDir()
	writeCLI(t, home, "wonly", `description: worker entry only
start: [wonly, "{model}"]
roles:
  worker: { model: w, effort: low }
`)
	for _, role := range []string{"review", "fast", "worker", "foo"} {
		env, _ := whoJSON(t, opts{home: home}, role, "--cli", "wonly")
		if env.Result.Model != "w" || env.Result.Effort != "low" {
			t.Errorf("%s: model/effort = %q/%q, want w/low", role, env.Result.Model, env.Result.Effort)
		}
	}
	// session never borrows the worker's entry.
	env, _ := whoJSON(t, opts{home: home}, "session", "--cli", "wonly")
	if env.Result.Model != "" || env.Result.Effort != "" {
		t.Errorf("session: model/effort = %q/%q, want both empty", env.Result.Model, env.Result.Effort)
	}
	if got := env.Result.Command.Start; !reflect.DeepEqual(got, []string{"wonly"}) {
		t.Errorf("session start = %v, want the empty {model} argument dropped", got)
	}
}

func TestWho_OrchestratorDefinitionFallback(t *testing.T) {
	home := t.TempDir()
	o := opts{home: home}
	for _, tc := range []struct {
		name, entries string
		want          pick
	}{
		{"session-only", "  session: { model: s, effort: low }\n", pick{"session-only", "s", "low"}},
		{"worker-only", "  worker: { model: w, effort: high }\n", pick{"worker-only", "", ""}},
		{"partial", "  session: { model: s, effort: low }\n  orchestrator: { model: o }\n", pick{"partial", "o", ""}},
	} {
		writeCLI(t, home, tc.name, "start: [agent, '{model}', '{effort}']\nroles:\n"+tc.entries)
		env, r := whoJSON(t, o, "orchestrator", "--cli", tc.name)
		if got := picked(env); got != tc.want || r.stderr != "" {
			t.Errorf("%s: got %+v, stderr %q, want %+v with no warning", tc.name, got, r.stderr, tc.want)
		}
	}
}

func TestWho_NoRunMeansCannotRun(t *testing.T) {
	home := t.TempDir()
	writeCLI(t, home, "interactive", `description: no headless form
start: [interactive]
can: { run: true }
`)
	env, r := whoJSON(t, opts{home: home}, "worker", "--cli", "interactive")
	if env.Result.Can.Run {
		t.Error("can.run must be false when the definition has no run, whatever the file says")
	}
	var raw struct {
		Result struct {
			Command map[string]any `json:"command"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &raw); err != nil {
		t.Fatal(err)
	}
	if v, ok := raw.Result.Command["run"]; ok && v != nil {
		t.Errorf("command.run = %v, want absent or null", v)
	}

	h := runEnv(t, opts{home: home}, "who", "worker", "--cli", "interactive")
	if !regexp.MustCompile(`(?m)^run {6}-\s+\(CLI has no headless form\)$`).MatchString(h.stdout) {
		t.Errorf("human run line:\n%s", h.stdout)
	}
}

func TestWho_DoesNotTouchRealConfig(t *testing.T) {
	// The harness always points HOME at a temp dir; a user file there is seen,
	// and the same lookup in a different empty HOME does not see it.
	home := t.TempDir()
	writeCLI(t, home, "mine", "description: mine\nstart: [mine]\n")
	if r := runEnv(t, opts{home: home}, "who", "--cli", "mine"); r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if r := runEnv(t, opts{}, "who", "--cli", "mine"); r.exit != 1 {
		t.Errorf("a definition in another HOME must not be visible, exit %d", r.exit)
	}
}

func TestUnknownCommandIsUsageError(t *testing.T) {
	r := runEnv(t, opts{}, "bogus")
	if r.exit != 2 || r.stdout != "" || !strings.Contains(r.stderr, `unknown command "bogus"`) {
		t.Errorf("gig bogus: exit %d, stdout %q, stderr %q; want exit 2, stderr only", r.exit, r.stdout, r.stderr)
	}
	r = runEnv(t, opts{}, "bogus", "--json")
	code, msg := errorEnvelope(t, r)
	if r.exit != 2 || code != "usage" || !strings.Contains(msg, "bogus") {
		t.Errorf("gig bogus --json: exit %d, code %q, message %q", r.exit, code, msg)
	}
	// A flag ahead of the unknown command does not hide it.
	r = runEnv(t, opts{}, "bogus", "--cli", "x")
	if r.exit != 2 || r.stdout != "" || !strings.Contains(r.stderr, `unknown command "bogus"`) {
		t.Errorf("gig bogus --cli x: exit %d, stdout %q, stderr %q", r.exit, r.stdout, r.stderr)
	}
	for _, args := range [][]string{{"bogus", "-c", "x"}, {"-c", "x", "bogus"}, {"-cx", "bogus"}, {"-c=x", "bogus"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			assertNameError(t, run(t, args...), 2, "", `unknown command "bogus" for "gig"`)
		})
	}
}

func TestWho_ShortFlagsMatchLongFlags(t *testing.T) {
	for _, format := range []string{"text", "json"} {
		t.Run(format, func(t *testing.T) {
			f := newFake(t)
			args := []string{"who", "review"}
			if format == "json" {
				args = append(args, "--json")
			}
			want := runEnv(t, f.opts(), append(args, "--cli", "codex", "--model", "gpt-5.6-sol", "--effort", "xhigh", "--preset", "claude-codex-kimi")...)
			if want.exit != 0 || want.stdout == "" || want.stderr != "" {
				t.Fatalf("long flags = %+v, want a successful lookup", want)
			}
			for _, flags := range [][]string{
				{"-c", "codex", "-m", "gpt-5.6-sol", "-e", "xhigh", "-p", "claude-codex-kimi"},
				{"-ccodex", "-mgpt-5.6-sol", "-exhigh", "-pclaude-codex-kimi"},
				{"-c=codex", "-m=gpt-5.6-sol", "-e=xhigh", "-p=claude-codex-kimi"},
			} {
				if got := runEnv(t, f.opts(), append(args, flags...)...); got != want {
					t.Errorf("flags %q: got %+v, want %+v", flags, got, want)
				}
			}
		})
	}
}

func TestWho_EmptyAttachedShortValues(t *testing.T) {
	f := newFake(t)
	for _, flags := range []struct{ short, long string }{
		{"-p=", "--preset="}, {"-c=", "--cli="}, {"-m=", "--model="}, {"-e=", "--effort="},
	} {
		t.Run(flags.short, func(t *testing.T) {
			for _, prefix := range [][]string{{"who"}, {"who", "--json"}} {
				want := runEnv(t, f.opts(), append(prefix, flags.long)...)
				if want.exit != 0 || want.stdout == "" || want.stderr != "" {
					t.Fatalf("gig %v %s = %+v, want a successful lookup", prefix, flags.long, want)
				}
				if got := runEnv(t, f.opts(), append(prefix, flags.short)...); got != want {
					t.Errorf("gig %v %s = %+v, want the same result as %s (%+v)", prefix, flags.short, got, flags.long, want)
				}
			}
		})
	}
}

func TestEmptyAttachedShortValueIsOnlyRewrittenAsAFlag(t *testing.T) {
	f := newFake(t)
	want := runEnv(t, f.opts(), "who", "--cli=-c=", "--json")
	if code, msg := errorEnvelope(t, want); want.exit != 1 || code != "operational" || !strings.Contains(msg, `unknown CLI "-c="`) {
		t.Fatalf("expected an unknown CLI named -c=, got %+v", want)
	}
	for _, flag := range []string{"--cli", "-c"} {
		if got := runEnv(t, f.opts(), "who", flag, "-c=", "--json"); got != want {
			t.Errorf("%s -c= = %+v, want %+v", flag, got, want)
		}
	}
	assertNameError(t, runEnv(t, f.opts(), "models", "-p="), 2, "", "unknown shorthand flag: 'p' in -p=")
}

func TestJSONFlagDetection(t *testing.T) {
	// --json=<bool> is honoured: true forms print the envelope, false does not.
	for _, v := range []string{"1", "t", "TRUE", "true"} {
		r := runEnv(t, opts{}, "who", "--json="+v, "--bogus")
		if code, _ := errorEnvelope(t, r); r.exit != 2 || code != "usage" {
			t.Errorf("--json=%s: exit %d, code %q", v, r.exit, code)
		}
	}
	for _, v := range []string{"0", "false", "F"} {
		r := runEnv(t, opts{}, "who", "--json="+v, "--bogus")
		if r.exit != 2 || r.stdout != "" {
			t.Errorf("--json=%s: exit %d, stdout %q; want no envelope", v, r.exit, r.stdout)
		}
	}
	// A --json token consumed as an override value leaves envelope output off.
	for _, flag := range []string{"--cli", "--model", "--effort", "--preset", "-c", "-m", "-e", "-p"} {
		r := runEnv(t, opts{}, "who", flag, "--json")
		if r.stdout != "" && strings.HasPrefix(strings.TrimSpace(r.stdout), "{") {
			t.Errorf("who %s --json: stdout %q; --json was the flag's value, no envelope expected", flag, r.stdout)
		}
	}
	for _, flags := range [][]string{{"--cli", "--json"}, {"-c", "--json"}, {"-c=--json"}, {"-c--json"}} {
		r := run(t, append([]string{"who"}, flags...)...)
		if r.exit != 1 || r.stdout != "" || !strings.Contains(r.stderr, `unknown CLI "--json"`) {
			t.Errorf("who %q: exit %d, stdout %q, stderr %q", flags, r.exit, r.stdout, r.stderr)
		}
	}
	for _, flag := range []string{"-ccodex", "-c=codex"} {
		assertNameError(t, run(t, "who", flag, "--json", "--bogus"), 2, "usage", "unknown flag: --bogus")
	}
}

// R6: who, start and run refuse an alias before presets, hooks or stdin.
func TestAlias_WhoStartRunRefuse(t *testing.T) {
	for _, command := range []string{"who", "start", "run"} {
		for _, format := range []string{"text", "json"} {
			t.Run(command+"/"+format, func(t *testing.T) {
				f := newFake(t)
				f.agent("claude")
				o := f.opts()
				o.stdinFile = openPipe(t)
				args := []string{command, "quick"}
				code := ""
				if format == "json" {
					args = append(args, "--json")
					code = "usage"
				}
				assertNameError(t, runEnv(t, o, args...), 2, code,
					`unknown role "quick"; did you mean "fast"? ("quick" is a gig shorthand)`)
				f.wantNotRun()
			})
		}
	}
}

// R6: the refusal names the alias's role, which is session for think.
func TestAlias_RefusalNamesTheRole(t *testing.T) {
	assertNameError(t, run(t, "who", "think"), 2, "",
		`unknown role "think"; did you mean "session"? ("think" is a gig shorthand)`)
}

// R6: the alias refusal runs before preset selection and hook execution.
func TestAlias_RefusalSkipsHooksAndPresets(t *testing.T) {
	h := newHookFixture(t)
	h.answering("record", `{"preset":"claude-codex-kimi","source":"test"}`)
	assertNameError(t, runEnv(t, h.opts(), "who", "quick"), 2, "",
		`unknown role "quick"; did you mean "fast"? ("quick" is a gig shorthand)`)
	if h.ran("record") {
		t.Error("hook ran before the alias was refused")
	}
	assertNameError(t, runEnv(t, h.opts(), "who", "quick", "--preset", "nope"), 2, "",
		`unknown role "quick"; did you mean "fast"? ("quick" is a gig shorthand)`)
}

// R6: gig run with an alias refuses before reading stdin.
func TestAlias_RunThinkDoesNotReadStdin(t *testing.T) {
	f := newFake(t)
	f.agent("claude")
	o := f.opts()
	o.stdinFile = openPipe(t)
	assertNameError(t, runEnv(t, o, "run", "think"), 2, "",
		`unknown role "think"; did you mean "session"? ("think" is a gig shorthand)`)
	f.wantNotRun()
}

func TestWho_CommandACPAndCanACP(t *testing.T) {
	env, _ := whoJSON(t, opts{}, "worker", "-c", "opencode")
	if !env.Result.Can.ACP {
		t.Error("opencode can.acp = false, want true")
	}
	if want := []string{"opencode", "acp"}; !reflect.DeepEqual(env.Result.Command.ACP, want) {
		t.Errorf("opencode command.acp = %v, want %v", env.Result.Command.ACP, want)
	}

	env, _ = whoJSON(t, opts{}, "worker", "-c", "claude")
	if !env.Result.Can.ACP || !reflect.DeepEqual(env.Result.Command.ACP, []string{"claude-agent-acp"}) {
		t.Errorf("claude can.acp=%v command.acp=%v", env.Result.Can.ACP, env.Result.Command.ACP)
	}

	// User CLI without acp omits command.acp and sets can.acp to false.
	home := t.TempDir()
	writeCLI(t, home, "plain", "description: plain\nstart: [plain]\n")
	env, r := whoJSON(t, opts{home: home}, "worker", "-c", "plain")
	if env.Result.Can.ACP || len(env.Result.Command.ACP) != 0 {
		t.Errorf("plain can.acp=%v command.acp=%v, want false/empty", env.Result.Can.ACP, env.Result.Command.ACP)
	}
	var raw struct {
		Result struct {
			Command map[string]any `json:"command"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw.Result.Command["acp"]; ok {
		t.Errorf("plain command JSON must omit acp when can.acp is false: %s", r.stdout)
	}

	// Human `gig who` remains 9 lines.
	human := runEnv(t, opts{}, "who", "worker", "-c", "opencode")
	if human.exit != 0 || human.stderr != "" {
		t.Fatalf("human who: exit %d, stderr %q", human.exit, human.stderr)
	}
	lines := strings.Split(strings.TrimRight(human.stdout, "\n"), "\n")
	if len(lines) != 9 {
		t.Errorf("human who line count = %d, want 9:\n%s", len(lines), human.stdout)
	}
}
