package main

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// anyWarning reports whether some warning contains every fragment.
func anyWarning(warnings []string, fragments ...string) bool {
	for _, w := range warnings {
		ok := true
		for _, f := range fragments {
			ok = ok && strings.Contains(w, f)
		}
		if ok {
			return true
		}
	}
	return false
}

// pick is the cli/model/effort a lookup resolved to.
type pick struct{ cli, model, effort string }

func picked(env whoEnvelope) pick {
	return pick{env.Result.CLI, env.Result.Model, env.Result.Effort}
}

// The six shipped presets resolve every role per the intake table.
func TestPresets_ShippedTable(t *testing.T) {
	table := map[string]map[string]pick{
		"antigravity": {
			"orchestrator": {"agy", "gemini-4-hydrogen", "medium"},
			"session":      {"agy", "gemini-4-neon", "high"}, "worker": {"agy", "gemini-4-hydrogen", "high"},
			"review": {"agy", "gemini-4-neon", "high"}, "fast": {"agy", "gemini-3.8-flash", "low"},
		},
		"claude": {
			"orchestrator": {"claude", "sonnet", "medium"},
			"session":      {"claude", "opus", "high"}, "worker": {"claude", "sonnet", "high"},
			"review": {"claude", "opus", "high"}, "fast": {"claude", "sonnet", "medium"},
		},
		"codex": {
			"orchestrator": {"codex", "gpt-6.3-astra", "medium"},
			"session":      {"codex", "gpt-6.3-astra", "high"}, "worker": {"codex", "gpt-6.3-astra", "high"},
			"review": {"codex", "gpt-5.6-sol", "xhigh"}, "fast": {"codex", "gpt-5.6-luna", "low"},
		},
		"claude-codex-kimi": {
			"orchestrator": {"claude", "sonnet", "medium"},
			"session":      {"claude", "opus", "high"}, "worker": {"codex", "gpt-6.3-astra", "high"},
			"review": {"codex", "gpt-5.6-sol", "xhigh"}, "fast": {"kimi", "", ""},
		},
		"pi-gemini": {
			"orchestrator": {"pi", "google-vertex/gemini-4-hydrogen", "medium"},
			"session":      {"pi", "google-vertex/gemini-4-neon", "high"}, "worker": {"pi", "google-vertex/gemini-4-hydrogen", "high"},
			"review": {"pi", "google-vertex/gemini-4-neon", "high"}, "fast": {"pi", "google-vertex/gemini-3.8-flash", "low"},
		},
		"opencode-muse": {
			"orchestrator": {"opencode", "openrouter/meta/muse-spark-1.3", ""},
			"session":      {"opencode", "openrouter/meta/muse-spark-1.3", ""}, "worker": {"opencode", "openrouter/meta/muse-spark-1.3", ""},
			"review": {"opencode", "openrouter/meta/muse-spark-1.3", ""}, "fast": {"opencode", "openrouter/meta/muse-glimmer-30b", ""},
		},
	}
	for name, roles := range table {
		for role, want := range roles {
			t.Run(name+"_"+role, func(t *testing.T) {
				env, _ := whoJSON(t, opts{}, role, "--preset", name)
				if got := picked(env); got != want {
					t.Errorf("got %+v, want %+v", got, want)
				}
				if env.Result.Preset != name {
					t.Errorf("result.preset = %q, want %q", env.Result.Preset, name)
				}
			})
		}
	}
}

func TestPresets_OrchestratorFollowsSessionCLI(t *testing.T) {
	home := t.TempDir()
	o := opts{home: home}
	writePreset(t, home, "pin", "extends: claude\nroles:\n  session: { model: haiku, effort: low }\n  worker: { model: worker-pin, effort: xhigh }\n")
	writePreset(t, home, "split", "roles:\n  session: { cli: codex }\n  worker: { cli: kimi }\n")
	writePreset(t, home, "worker-only", "roles:\n  worker: { cli: kimi }\n")
	writePreset(t, home, "own", "extends: split\nroles:\n  orchestrator: { cli: kimi, model: m }\n")
	writePreset(t, home, "tuned", "extends: split\nroles:\n  orchestrator: { model: m, effort: low }\n")
	writePreset(t, home, "implicit-claude", "roles:\n  worker: { cli: claude }\n  orchestrator: { model: haiku, effort: low }\n")
	cases := []struct {
		name string
		args []string
		want pick
	}{
		{"session pin", []string{"session", "--preset", "pin"}, pick{"claude", "haiku", "low"}},
		{"pins stay local", []string{"orchestrator", "--preset", "pin"}, pick{"claude", "sonnet", "medium"}},
		{"session CLI", []string{"orchestrator", "--preset", "split"}, pick{"codex", "gpt-6.3-astra", "medium"}},
		{"no session CLI", []string{"orchestrator", "--preset", "worker-only"}, pick{"claude", "sonnet", "medium"}},
		{"own CLI and model", []string{"orchestrator", "--preset", "own"}, pick{"kimi", "m", ""}},
		{"same CLI flag", []string{"orchestrator", "--preset", "tuned", "--cli", "codex"}, pick{"codex", "m", "low"}},
		{"different inherited CLI flag", []string{"orchestrator", "--preset", "tuned", "--cli", "claude"}, pick{"claude", "sonnet", "medium"}},
		{"implicit default CLI", []string{"orchestrator", "--preset", "implicit-claude"}, pick{"claude", "haiku", "low"}},
		{"flag names implicit default CLI", []string{"orchestrator", "--preset", "implicit-claude", "--cli", "claude"}, pick{"claude", "haiku", "low"}},
		{"flag changes implicit default CLI", []string{"orchestrator", "--preset", "implicit-claude", "--cli", "codex"}, pick{"codex", "gpt-6.3-astra", "medium"}},
		{"model flag", []string{"orchestrator", "--preset", "tuned", "--model", "override"}, pick{"codex", "override", "low"}},
		{"effort flag", []string{"orchestrator", "--preset", "tuned", "--effort", "high"}, pick{"codex", "m", "high"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env, _ := whoJSON(t, o, tc.args...)
			if got := picked(env); got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

// With no --preset and nothing configured, the shipped claude applies and is
// reported as built-in.
func TestPresets_DefaultIsClaude(t *testing.T) {
	env, r := whoJSON(t, opts{}, "worker")
	if env.Result.Preset != "claude" || r.stderr != "" {
		t.Errorf("preset %q, stderr %q", env.Result.Preset, r.stderr)
	}
}

func TestPresets_LookupOrderAndSources(t *testing.T) {
	home := t.TempDir()
	repo := gitRepo(t)
	gigYAML := writeFile(t, filepath.Join(repo, "gig.yaml"), "preset: pi-gemini\n")
	writeConfig(t, home, "preset: claude-codex-kimi\n")
	o := opts{home: home, dir: repo}

	// --preset beats config, which beats gig.yaml, which beats claude; every
	// layer shows, shadowed values included.
	env, _ := whoJSON(t, o, "worker", "--preset", "codex")
	if env.Result.Preset != "codex" || env.Result.CLI != "codex" {
		t.Errorf("--preset: %+v", env.Result)
	}
	want := []whoSource{
		{Layer: "flag", Set: map[string]string{"preset": "codex"}},
		{Layer: "hook", Set: map[string]string{}},
		{Layer: "config", Set: map[string]string{"preset": "claude-codex-kimi"}},
		{Layer: "repo", Path: gigYAML, Set: map[string]string{"preset": "pi-gemini"}},
		{Layer: "preset", Name: "codex", Set: map[string]string{"cli": "codex"}},
		{Layer: "cli", Name: "codex", Set: map[string]string{"model": "gpt-6.3-astra", "effort": "high", "approval": "bypass"}},
	}
	if !reflect.DeepEqual(env.Sources, want) {
		t.Errorf("sources = %+v\nwant     %+v", env.Sources, want)
	}

	env, _ = whoJSON(t, o, "worker")
	if env.Result.Preset != "claude-codex-kimi" || env.Result.CLI != "codex" {
		t.Errorf("config: %+v", env.Result)
	}
	if got := src(t, env, 0); got.Layer != "flag" || len(got.Set) != 0 {
		t.Errorf("flag layer without --preset = %+v, want empty set", got)
	}
	if got := src(t, env, 4); got.Layer != "preset" || got.Name != "claude-codex-kimi" {
		t.Errorf("preset layer = %+v", got)
	}

	if err := os.Remove(configPath(home)); err != nil {
		t.Fatal(err)
	}
	env, _ = whoJSON(t, o, "worker")
	if env.Result.Preset != "pi-gemini" || env.Result.CLI != "pi" {
		t.Errorf("gig.yaml: %+v", env.Result)
	}
	if got := src(t, env, 2); got.Layer != "config" || got.Set == nil || len(got.Set) != 0 {
		t.Errorf("config layer with no config.yaml = %+v, want empty set", got)
	}

	writeFile(t, gigYAML, "# no preset named\n")
	env, _ = whoJSON(t, o, "worker")
	if env.Result.Preset != "claude" {
		t.Errorf("fallback: %+v", env.Result)
	}
	if got := src(t, env, 3); got.Layer != "repo" || got.Path != gigYAML || got.Set == nil || len(got.Set) != 0 {
		t.Errorf("repo layer with a gig.yaml that names nothing = %+v, want path and empty set", got)
	}
}

func TestPresets_SourcesWithFlagConfigAndFlagPreset(t *testing.T) {
	home := t.TempDir()
	writeConfig(t, home, "preset: claude\n")
	env, _ := whoJSON(t, opts{home: home}, "review", "--preset", "claude-codex-kimi")
	want := []whoSource{
		{Layer: "flag", Set: map[string]string{"preset": "claude-codex-kimi"}},
		{Layer: "hook", Set: map[string]string{}},
		{Layer: "config", Set: map[string]string{"preset": "claude"}},
		{Layer: "repo", Set: map[string]string{}},
		{Layer: "preset", Name: "claude-codex-kimi", Set: map[string]string{"cli": "codex"}},
		{Layer: "cli", Name: "codex", Set: map[string]string{"model": "gpt-5.6-sol", "effort": "xhigh", "approval": "bypass"}},
	}
	if !reflect.DeepEqual(env.Sources, want) {
		t.Errorf("sources = %+v\nwant     %+v", env.Sources, want)
	}
	// Other flags stay in the flag layer next to preset.
	env, _ = whoJSON(t, opts{home: home}, "review", "--preset", "codex", "--model", "m1")
	if got := src(t, env, 0).Set; !reflect.DeepEqual(got, map[string]string{"preset": "codex", "model": "m1"}) {
		t.Errorf("flag.set = %v", got)
	}
}

func TestPresets_ConfigNamingUndefinedPresetWarnsAndFallsThrough(t *testing.T) {
	home := t.TempDir()
	repo := gitRepo(t)
	writeFile(t, filepath.Join(repo, "gig.yaml"), "preset: pi-gemini\n")
	writeConfig(t, home, "preset: nope\n")

	env, r := whoJSON(t, opts{home: home, dir: repo}, "worker")
	if env.Result.Preset != "pi-gemini" {
		t.Errorf("preset = %q, want the next source (gig.yaml)", env.Result.Preset)
	}
	const warn = `config.yaml names preset "nope", which is not defined; skipped`
	if !strings.Contains(r.stderr, "warning: "+warn) || !anyWarning(env.Warnings, warn) {
		t.Errorf("want warning %q on stderr and in warnings; stderr %q warnings %v", warn, r.stderr, env.Warnings)
	}
	// The layer still shows the value it holds.
	if got := src(t, env, 2); got.Layer != "config" || got.Set["preset"] != "nope" {
		t.Errorf("config layer = %+v, want the skipped value visible", got)
	}

	// With nothing else, it falls through to claude.
	env, r = whoJSON(t, opts{home: home}, "worker")
	if env.Result.Preset != "claude" || !strings.Contains(r.stderr, warn) {
		t.Errorf("preset %q, stderr %q", env.Result.Preset, r.stderr)
	}
}

func TestPresets_RepoNamingUndefinedPresetWarnsAndFallsThrough(t *testing.T) {
	repo := gitRepo(t)
	gigYAML := writeFile(t, filepath.Join(repo, "gig.yaml"), "preset: nope\n")
	env, r := whoJSON(t, opts{dir: repo}, "worker")
	if env.Result.Preset != "claude" {
		t.Errorf("preset = %q, want claude", env.Result.Preset)
	}
	if !anyWarning(env.Warnings, gigYAML, `names preset "nope", which is not defined; skipped`) {
		t.Errorf("warnings = %v, want one naming %s", env.Warnings, gigYAML)
	}
	if !strings.Contains(r.stderr, "warning: ") || !strings.Contains(r.stderr, gigYAML) {
		t.Errorf("stderr = %q", r.stderr)
	}
	if got := src(t, env, 3); got.Layer != "repo" || got.Set["preset"] != "nope" {
		t.Errorf("repo layer = %+v, want the skipped value visible", got)
	}
}

// Warnings are only emitted for sources actually tried.
func TestPresets_NoWarningForSourceNotTried(t *testing.T) {
	home := t.TempDir()
	repo := gitRepo(t)
	writeFile(t, filepath.Join(repo, "gig.yaml"), "preset: nope\n")
	writeConfig(t, home, "preset: codex\n")
	env, r := whoJSON(t, opts{home: home, dir: repo}, "worker")
	if env.Result.Preset != "codex" || len(env.Warnings) != 0 || r.stderr != "" {
		t.Errorf("preset %q, warnings %v, stderr %q; gig.yaml was never tried", env.Result.Preset, env.Warnings, r.stderr)
	}
	// --preset shadows both: neither bad value is tried.
	writeConfig(t, home, "preset: alsonope\n")
	env, r = whoJSON(t, opts{home: home, dir: repo}, "worker", "--preset", "claude-codex-kimi")
	if len(env.Warnings) != 0 || r.stderr != "" {
		t.Errorf("warnings %v, stderr %q; --preset shadows config and gig.yaml", env.Warnings, r.stderr)
	}
}

func TestPresets_UndefinedFlagPresetExits1(t *testing.T) {
	home := t.TempDir()
	writePreset(t, home, "mine", "roles: { worker: { cli: codex } }\n")
	r := runEnv(t, opts{home: home}, "who", "--preset", "nope")
	const want = `unknown preset "nope" (known: antigravity, claude, claude-codex-kimi, codex, mine, opencode-muse, pi-gemini)`
	if r.exit != 1 || r.stdout != "" || !strings.Contains(r.stderr, "gig: "+want) {
		t.Fatalf("exit %d, stdout %q, stderr %q; want exit 1 with %q", r.exit, r.stdout, r.stderr, want)
	}
	r = runEnv(t, opts{home: home}, "who", "--preset", "nope", "--json")
	code, msg := errorEnvelope(t, r)
	if r.exit != 1 || code != "operational" || msg != want {
		t.Errorf("exit %d, code %q, message %q", r.exit, code, msg)
	}
}

func TestPresets_InvalidFlagPresetNameIsUsageError(t *testing.T) {
	for _, name := range []string{"bad/name", "bad name", strings.Repeat("a", 65)} {
		r := runEnv(t, opts{}, "who", "--preset", name)
		if r.exit != 2 || r.stdout != "" || r.stderr == "" {
			t.Errorf("--preset %q: exit %d, stdout %q, stderr %q", name, r.exit, r.stdout, r.stderr)
		}
		r = runEnv(t, opts{}, "who", "--preset", name, "--json")
		if code, _ := errorEnvelope(t, r); r.exit != 2 || code != "usage" {
			t.Errorf("--preset %q --json: exit %d, code %q", name, r.exit, code)
		}
	}
	// --json is the flag's value, so no envelope is printed.
	r := runEnv(t, opts{}, "who", "--preset", "--json")
	if r.exit != 2 || r.stdout != "" {
		t.Errorf("who --preset --json: exit %d, stdout %q; want exit 2 and no envelope", r.exit, r.stdout)
	}
}

func TestPresets_HumanPresetLabels(t *testing.T) {
	row := func(out, field string) string {
		for _, l := range strings.Split(out, "\n") {
			if strings.HasPrefix(l, field+" ") {
				return l
			}
		}
		return ""
	}
	check := func(name, out, field, value, source string) {
		t.Helper()
		re := regexp.MustCompile(`^` + field + ` {2,}` + regexp.QuoteMeta(value) + ` {2,}` + regexp.QuoteMeta(source) + `$`)
		if l := row(out, field); !re.MatchString(l) {
			t.Errorf("%s: %s row = %q, want value %q source %q", name, field, l, value, source)
		}
	}

	home := t.TempDir()
	r := runEnv(t, opts{home: home}, "who")
	check("built-in", r.stdout, "preset", "claude", "built-in")

	writeConfig(t, home, "preset: codex\n")
	r = runEnv(t, opts{home: home}, "who")
	check("config", r.stdout, "preset", "codex", "config")
	check("config", r.stdout, "cli", "codex", "preset codex")
	check("config", r.stdout, "model", "gpt-6.3-astra", "cli codex")

	r = runEnv(t, opts{home: home}, "who", "--preset", "claude-codex-kimi", "fast")
	check("flag", r.stdout, "preset", "claude-codex-kimi", "--preset")
	check("flag", r.stdout, "cli", "kimi", "preset claude-codex-kimi")

	repo := gitRepo(t)
	gigYAML := writeFile(t, filepath.Join(repo, "gig.yaml"), "preset: claude-codex-kimi\n")
	r = runEnv(t, opts{dir: repo}, "who", "worker")
	check("repo", r.stdout, "preset", "claude-codex-kimi", "repo "+gigYAML)
	check("repo", r.stdout, "cli", "codex", "preset claude-codex-kimi")
}

// A pinned worker model does not flow to review or fast.
func TestPresets_PinnedWorkerModelDoesNotFlowToReview(t *testing.T) {
	home := t.TempDir()
	writePreset(t, home, "pin", "extends: claude\nroles:\n  worker: { model: haiku }\n")

	env, _ := whoJSON(t, opts{home: home}, "review", "--preset", "pin")
	if got := picked(env); got != (pick{"claude", "opus", "high"}) {
		t.Errorf("review = %+v, want claude's own review entry", got)
	}
	env, _ = whoJSON(t, opts{home: home}, "fast", "--preset", "pin")
	if got := picked(env); got != (pick{"claude", "sonnet", "medium"}) {
		t.Errorf("fast = %+v, want claude's own fast entry", got)
	}
	env, _ = whoJSON(t, opts{home: home}, "worker", "--preset", "pin")
	if got := picked(env); got != (pick{"claude", "haiku", "high"}) {
		t.Errorf("worker = %+v, want the pinned haiku", got)
	}
	// The pin shows in the preset layer for worker, with the inherited cli.
	if got := src(t, env, 4); got.Layer != "preset" || got.Name != "pin" ||
		!reflect.DeepEqual(got.Set, map[string]string{"cli": "claude", "model": "haiku"}) {
		t.Errorf("preset layer = %+v", got)
	}
	// For review the preset layer carries only the cli: the preset's model and
	// effort come from roles.review alone, never from roles.worker.
	env, _ = whoJSON(t, opts{home: home}, "review", "--preset", "pin")
	if got := src(t, env, 4); !reflect.DeepEqual(got.Set, map[string]string{"cli": "claude"}) {
		t.Errorf("review preset layer = %+v, want only the cli", got)
	}
}

// A preset's own model/effort for a role beat the CLI definition's entry.
func TestPresets_PresetModelAndEffortBeatCLIEntry(t *testing.T) {
	home := t.TempDir()
	writePreset(t, home, "tune", "roles:\n  review: { cli: codex, model: m1, effort: low }\n")
	env, _ := whoJSON(t, opts{home: home}, "review", "--preset", "tune")
	if got := picked(env); got != (pick{"codex", "m1", "low"}) {
		t.Errorf("got %+v", got)
	}
	want := []whoSource{
		{Layer: "preset", Name: "tune", Set: map[string]string{"cli": "codex", "model": "m1", "effort": "low"}},
		{Layer: "cli", Name: "codex", Set: map[string]string{"model": "gpt-5.6-sol", "effort": "xhigh", "approval": "bypass"}},
	}
	if !reflect.DeepEqual(tail(t, env), want) {
		t.Errorf("sources[4:] = %+v\nwant        %+v", tail(t, env), want)
	}
	// --cli replaces the CLI the preset chose, so its model/effort no longer apply.
	env, _ = whoJSON(t, opts{home: home}, "review", "--preset", "tune", "--cli", "claude")
	if got := picked(env); got != (pick{"claude", "opus", "high"}) {
		t.Errorf("with --cli claude: got %+v, want claude's review entry", got)
	}
	// Individual flags still win.
	env, _ = whoJSON(t, opts{home: home}, "review", "--preset", "tune", "--model", "m2")
	if got := picked(env); got != (pick{"codex", "m2", "low"}) {
		t.Errorf("with --model: got %+v", got)
	}
}

func TestPresets_ExtendsChildFieldsWin(t *testing.T) {
	home := t.TempDir()
	writePreset(t, home, "parent", "description: parent\nroles:\n  worker: { cli: codex, model: pm, effort: low }\n  review: { effort: medium }\n")
	writePreset(t, home, "child", "description: child\nextends: parent\nroles:\n  worker: { model: cm }\n")

	env, _ := whoJSON(t, opts{home: home}, "worker", "--preset", "child")
	// cli and effort are inherited per field; the model is the child's.
	if got := picked(env); got != (pick{"codex", "cm", "low"}) {
		t.Errorf("worker = %+v, want codex/cm/low", got)
	}
	env, _ = whoJSON(t, opts{home: home}, "review", "--preset", "child")
	// Role maps merge by key: review comes from the parent (cli via the worker fallback).
	if got := picked(env); got != (pick{"codex", "gpt-5.6-sol", "medium"}) {
		t.Errorf("review = %+v, want codex/gpt-5.6-sol/medium", got)
	}
}

func TestPresets_ExtendsChainOfFiveWorks(t *testing.T) {
	home := t.TempDir()
	writePreset(t, home, "p4", "extends: claude\n")
	writePreset(t, home, "p3", "extends: p4\n")
	writePreset(t, home, "p2", "extends: p3\nroles:\n  worker: { model: m2 }\n")
	writePreset(t, home, "p1", "extends: p2\nroles:\n  worker: { cli: codex }\n")
	env, r := whoJSON(t, opts{home: home}, "worker", "--preset", "p1")
	if got := picked(env); got != (pick{"codex", "m2", "high"}) {
		t.Errorf("worker = %+v, want codex/m2/high", got)
	}
	if r.stderr != "" {
		t.Errorf("a chain of five must not warn, stderr = %q", r.stderr)
	}
}

func TestPresets_ExtendsLongChainWarnsOnReadAndIsUnusable(t *testing.T) {
	home := t.TempDir()
	// q1 -> q2 -> q3 -> q4 -> q5 -> claude is six presets long.
	prev := "claude"
	for _, n := range []string{"q5", "q4", "q3", "q2", "q1"} {
		writePreset(t, home, n, "extends: "+prev+"\n")
		prev = n
	}
	r := runEnv(t, opts{home: home}, "who", "--preset", "q1")
	if r.exit != 1 || !strings.Contains(r.stderr, `unknown preset "q1"`) {
		t.Fatalf("exit %d, stderr %q; an over-long chain is unusable", r.exit, r.stderr)
	}
	if !strings.Contains(r.stderr, "warning:") || !strings.Contains(r.stderr, "q1") || !strings.Contains(r.stderr, "longer than 5") {
		t.Errorf("stderr = %q, want a warning naming q1 and the chain limit", r.stderr)
	}
	// The five-long tail is fine.
	if r := runEnv(t, opts{home: home}, "who", "--preset", "q2"); r.exit != 0 {
		t.Errorf("q2 is five long: exit %d, stderr %q", r.exit, r.stderr)
	}
}

func TestPresets_ExtendsCycleAndMissingParentWarnOnRead(t *testing.T) {
	home := t.TempDir()
	writePreset(t, home, "a", "extends: b\n")
	writePreset(t, home, "b", "extends: a\n")
	writePreset(t, home, "orphan", "extends: ghost\n")

	r := runEnv(t, opts{home: home}, "who", "--preset", "a")
	if r.exit != 1 || !strings.Contains(r.stderr, `unknown preset "a"`) || !strings.Contains(r.stderr, "cycle") {
		t.Errorf("cycle: exit %d, stderr %q", r.exit, r.stderr)
	}
	r = runEnv(t, opts{home: home}, "who", "--preset", "orphan")
	if r.exit != 1 || !strings.Contains(r.stderr, `unknown preset "orphan"`) || !strings.Contains(r.stderr, "ghost") {
		t.Errorf("missing parent: exit %d, stderr %q", r.exit, r.stderr)
	}

	// An unusable preset named in config.yaml is skipped like an undefined one.
	writeConfig(t, home, "preset: a\n")
	env, r := whoJSON(t, opts{home: home}, "worker")
	if env.Result.Preset != "claude" || !anyWarning(env.Warnings, `config.yaml names preset "a"`) {
		t.Errorf("preset %q, warnings %v", env.Result.Preset, env.Warnings)
	}

	// ls warns and omits the unusable presets.
	ls := runEnv(t, opts{home: home}, "preset", "ls", "--json")
	if ls.exit != 0 || !strings.Contains(ls.stderr, "cycle") || !strings.Contains(ls.stderr, "ghost") {
		t.Fatalf("ls: exit %d, stderr %q", ls.exit, ls.stderr)
	}
	for _, n := range []string{`"name": "a"`, `"name": "b"`, `"name": "orphan"`} {
		if strings.Contains(ls.stdout, n) {
			t.Errorf("ls lists unusable preset %s:\n%s", n, ls.stdout)
		}
	}
}

func TestPresets_ConfigYAMLUnknownKeyWarns(t *testing.T) {
	home := t.TempDir()
	writeConfig(t, home, "preset: codex\nfoo: 1\n")
	env, r := whoJSON(t, opts{home: home}, "worker")
	if env.Result.Preset != "codex" {
		t.Errorf("preset = %q, want codex", env.Result.Preset)
	}
	if !anyWarning(env.Warnings, `key "foo" ignored`) || !strings.Contains(r.stderr, `key "foo" ignored`) {
		t.Errorf("warnings %v, stderr %q", env.Warnings, r.stderr)
	}
}

func TestPresets_RepoGigYAMLDefinesAndSelectsPreset(t *testing.T) {
	repo := gitRepo(t)
	gigYAML := writeFile(t, filepath.Join(repo, "gig.yaml"), `preset: team
presets:
  team:
    extends: claude
    roles:
      review: { cli: codex, effort: high }
`)
	sub := filepath.Join(repo, "a", "b")
	mkdir(t, sub)
	env, _ := whoJSON(t, opts{dir: sub}, "review")
	if got := picked(env); got != (pick{"codex", "gpt-5.6-sol", "high"}) {
		t.Errorf("review = %+v, want codex/gpt-5.6-sol/high", got)
	}
	if env.Result.Preset != "team" {
		t.Errorf("preset = %q, want team", env.Result.Preset)
	}
	if got := src(t, env, 3); got.Layer != "repo" || got.Path != gigYAML || got.Set["preset"] != "team" {
		t.Errorf("repo layer = %+v", got)
	}
	// worker inherits claude.
	env, _ = whoJSON(t, opts{dir: sub}, "worker")
	if got := picked(env); got != (pick{"claude", "sonnet", "high"}) {
		t.Errorf("worker = %+v", got)
	}
}

func TestPresets_RepoGigYAMLUnknownKeyWarns(t *testing.T) {
	repo := gitRepo(t)
	writeFile(t, filepath.Join(repo, "gig.yaml"), "preset: codex\nfoo: 1\ntheme: dark\n")
	env, r := whoJSON(t, opts{dir: repo}, "worker")
	if env.Result.Preset != "codex" {
		t.Errorf("preset = %q; known keys still apply", env.Result.Preset)
	}
	for _, key := range []string{"foo", "theme"} {
		want := `gig.yaml: key "` + key + `" ignored`
		if !anyWarning(env.Warnings, want) || !strings.Contains(r.stderr, want) {
			t.Errorf("want warning %q; warnings %v, stderr %q", want, env.Warnings, r.stderr)
		}
	}
}

func TestPresets_UserPresetBeatsRepoPreset(t *testing.T) {
	home := t.TempDir()
	repo := gitRepo(t)
	writePreset(t, home, "team", "roles:\n  worker: { cli: agy }\n")
	writeFile(t, filepath.Join(repo, "gig.yaml"), "presets:\n  team:\n    roles:\n      worker: { cli: codex }\n")
	env, _ := whoJSON(t, opts{home: home, dir: repo}, "worker", "--preset", "team")
	if env.Result.CLI != "agy" {
		t.Errorf("cli = %q, want the user's definition (agy)", env.Result.CLI)
	}
}

func TestPresets_RepoPresetUsableWithFlag(t *testing.T) {
	repo := gitRepo(t)
	writeFile(t, filepath.Join(repo, "gig.yaml"), "presets:\n  team:\n    roles:\n      worker: { cli: codex }\n")
	env, _ := whoJSON(t, opts{dir: repo}, "worker", "--preset", "team")
	if env.Result.CLI != "codex" || env.Result.Preset != "team" {
		t.Errorf("result = %+v", env.Result)
	}
	// Outside the repo the name is unknown.
	if r := runEnv(t, opts{}, "who", "--preset", "team"); r.exit != 1 {
		t.Errorf("outside the repo: exit %d, want 1", r.exit)
	}
}

func TestPresets_RepoDiscoveryNearestWins(t *testing.T) {
	repo := gitRepo(t)
	writeFile(t, filepath.Join(repo, "gig.yaml"), "preset: codex\n")
	inner := filepath.Join(repo, "svc")
	writeFile(t, filepath.Join(inner, "gig.yaml"), "preset: pi-gemini\n")
	deep := filepath.Join(inner, "x", "y")
	mkdir(t, deep)
	if env, _ := whoJSON(t, opts{dir: deep}, "worker"); env.Result.Preset != "pi-gemini" {
		t.Errorf("preset = %q, want the nearest gig.yaml's pi-gemini", env.Result.Preset)
	}
	if env, _ := whoJSON(t, opts{dir: repo}, "worker"); env.Result.Preset != "codex" {
		t.Errorf("preset = %q, want the top-level gig.yaml's codex", env.Result.Preset)
	}
}

func TestPresets_RepoDiscoveryStopsAtGitTopLevel(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(parent, "gig.yaml"), "preset: codex\n")
	repo := filepath.Join(parent, "repo")
	mkdir(t, filepath.Join(repo, ".git"))
	sub := filepath.Join(repo, "sub")
	mkdir(t, sub)

	env, _ := whoJSON(t, opts{dir: sub}, "worker")
	if env.Result.Preset != "claude" {
		t.Errorf("preset = %q; a gig.yaml above the git top level must not be read", env.Result.Preset)
	}
	if got := src(t, env, 3); got.Layer != "repo" || got.Path != "" || len(got.Set) != 0 {
		t.Errorf("repo layer = %+v, want no path and an empty set", got)
	}
}

// A worktree's .git is a file; it still marks the top level.
func TestPresets_RepoDiscoveryGitFileMarksTopLevel(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(parent, "gig.yaml"), "preset: codex\n")
	repo := filepath.Join(parent, "wt")
	writeFile(t, filepath.Join(repo, ".git"), "gitdir: /elsewhere\n")
	if env, _ := whoJSON(t, opts{dir: repo}, "worker"); env.Result.Preset != "claude" {
		t.Errorf("preset = %q; a .git file is a top level too", env.Result.Preset)
	}
}

func TestPresets_RepoDiscoveryOutsideRepoChecksOnlyCwd(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gigYAML := writeFile(t, filepath.Join(dir, "gig.yaml"), "preset: codex\n")
	sub := filepath.Join(dir, "sub")
	mkdir(t, sub)

	if env, _ := whoJSON(t, opts{dir: sub}, "worker"); env.Result.Preset != "claude" {
		t.Errorf("preset = %q; outside a repo a parent's gig.yaml is not read", env.Result.Preset)
	}
	env, _ := whoJSON(t, opts{dir: dir}, "worker")
	if env.Result.Preset != "codex" || src(t, env, 3).Path != gigYAML {
		t.Errorf("preset %q, repo layer %+v; the working directory's own gig.yaml is read", env.Result.Preset, src(t, env, 3))
	}
}

func TestPresets_ShippedNamesAreReserved(t *testing.T) {
	// A repo preset named claude is ignored with a warning.
	repo := gitRepo(t)
	gigYAML := writeFile(t, filepath.Join(repo, "gig.yaml"),
		"presets:\n  claude:\n    roles:\n      worker: { cli: codex }\n")
	env, _ := whoJSON(t, opts{dir: repo}, "worker", "--preset", "claude")
	if env.Result.CLI != "claude" {
		t.Errorf("cli = %q, want the shipped claude", env.Result.CLI)
	}
	want := `preset "claude" in ` + gigYAML + ` ignored: shipped presets cannot be redefined`
	if !anyWarning(env.Warnings, want) {
		t.Errorf("warnings = %v, want %q", env.Warnings, want)
	}

	// So is a user file.
	home := t.TempDir()
	for name, wantCLI := range map[string]string{
		"antigravity":       "agy",
		"codex":             "codex",
		"claude-codex-kimi": "codex",
		"opencode-muse":     "opencode",
		"pi-gemini":         "pi",
	} {
		path := writePreset(t, home, name, "roles:\n  worker: { cli: claude }\n")
		env, r := whoJSON(t, opts{home: home}, "worker", "--preset", name)
		if env.Result.CLI != wantCLI {
			t.Errorf("%s: cli = %q, want the shipped %s", name, env.Result.CLI, wantCLI)
		}
		want := `preset "` + name + `" in ` + path + ` ignored: shipped presets cannot be redefined`
		if !anyWarning(env.Warnings, want) || !strings.Contains(r.stderr, "warning: "+want) {
			t.Errorf("%s: warnings %v, stderr %q; want %q", name, env.Warnings, r.stderr, want)
		}
	}
}

func TestPresets_InvalidUserFilesAreSkippedWithWarning(t *testing.T) {
	home := t.TempDir()
	cases := map[string]string{
		"unknownkey":  "colour: red\n",
		"badtype":     "roles: 5\n",
		"notyaml":     "roles: [unclosed\n",
		"badrolepick": "roles:\n  worker: { speed: fast }\n",
		"Bad Name":    "description: x\n",
	}
	paths := map[string]string{}
	for name, body := range cases {
		paths[name] = writePreset(t, home, name, body)
	}
	env, r := whoJSON(t, opts{home: home}, "worker")
	if env.Result.Preset != "claude" {
		t.Errorf("preset = %q", env.Result.Preset)
	}
	for name, path := range paths {
		if !anyWarning(env.Warnings, path) || !strings.Contains(r.stderr, path) {
			t.Errorf("%s: want a warning naming %s; warnings %v", name, path, env.Warnings)
		}
		if r := runEnv(t, opts{home: home}, "who", "--preset", name); r.exit == 0 {
			t.Errorf("--preset %q must not resolve an invalid file", name)
		}
	}
}

// A hand-written preset naming an unknown CLI loads (read checks are
// structural) and fails at resolve time like any unknown CLI.
func TestPresets_UnknownCLIInPresetSurfacesAtResolve(t *testing.T) {
	home := t.TempDir()
	writePreset(t, home, "weird", "roles:\n  worker: { cli: nope }\n")
	r := runEnv(t, opts{home: home}, "who", "worker", "--preset", "weird")
	if r.exit != 1 || !strings.Contains(r.stderr, `gig: unknown CLI "nope"`) {
		t.Errorf("exit %d, stderr %q", r.exit, r.stderr)
	}
	// A role the preset does not touch still works.
	if r := runEnv(t, opts{home: home}, "who", "session", "--preset", "weird"); r.exit != 0 {
		t.Errorf("session: exit %d, stderr %q", r.exit, r.stderr)
	}
}

func TestPresets_HelpMentionsPresetAndLookupOrder(t *testing.T) {
	help := runEnv(t, opts{}, "who", "--help").stdout
	if !strings.Contains(help, "--preset") {
		t.Errorf("who --help lacks --preset:\n%s", help)
	}
	for _, source := range []string{"config.yaml", "gig.yaml"} {
		if !strings.Contains(help, source) {
			t.Errorf("who --help should describe the lookup order, missing %s:\n%s", source, help)
		}
	}
	root := runEnv(t, opts{}, "--help").stdout
	if strings.Contains(root, "presets, starting agents") {
		t.Errorf("root help still says presets are not implemented:\n%s", root)
	}
	if !strings.Contains(root, "preset") {
		t.Errorf("root help does not mention presets:\n%s", root)
	}
}
