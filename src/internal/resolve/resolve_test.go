package resolve

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sahil87/gig/internal/clis"
	"github.com/sahil87/gig/internal/hooks"
	"github.com/sahil87/gig/internal/presets"
	"github.com/sahil87/gig/internal/roles"
)

func defs(t *testing.T) *clis.Set {
	t.Helper()
	s, err := clis.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// noPresets loads the shipped presets only: an empty config root and cwd.
func noPresets(t *testing.T) *presets.Set {
	t.Helper()
	s, err := presets.Load(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestResolve_BuiltinAssignment(t *testing.T) {
	d := defs(t)
	cases := []struct {
		role, cli, model, effort string
		flags                    Flags
	}{
		{"session", "claude", "opus", "high", Flags{}},
		{"worker", "claude", "sonnet", "high", Flags{}},
		{"review", "claude", "opus", "high", Flags{}},
		{"fast", "claude", "sonnet", "medium", Flags{}},
		{"foo", "claude", "sonnet", "high", Flags{}},
		{"review", "codex", "gpt-5.6-sol", "xhigh", Flags{CLI: "codex"}},
		{"review", "claude", "m", "e", Flags{Model: "m", Effort: "e"}},
		{"review", "codex", "m", "xhigh", Flags{CLI: "codex", Model: "m"}},
	}
	for _, c := range cases {
		out, err := Resolve(c.role, c.flags, d, noPresets(t), "/x/proj", Deps{})
		if err != nil {
			t.Fatal(err)
		}
		got := out.Decision
		if got.CLI != c.cli || got.Model != c.model || got.Effort != c.effort {
			t.Errorf("%s %+v: got %s/%s/%s, want %s/%s/%s", c.role, c.flags, got.CLI, got.Model, got.Effort, c.cli, c.model, c.effort)
		}
	}
}

func TestResolve_OriginsAndWarnings(t *testing.T) {
	out, err := Resolve("foo", Flags{Effort: "low"}, defs(t), noPresets(t), "/x/proj", Deps{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Decision.Registered || len(out.Warnings) != 1 || !strings.Contains(out.Warnings[0], `"foo"`) {
		t.Errorf("registered %v warnings %v", out.Decision.Registered, out.Warnings)
	}
	o := out.Decision.Origin
	if o.CLI != LayerPreset || o.Model != LayerCLI || o.Effort != LayerFlag {
		t.Errorf("origin = %+v", o)
	}
	if got := out.Decision.Command.Start[4]; got != "proj" {
		t.Errorf("start = %v, want {dir} = proj", out.Decision.Command.Start)
	}
}

func TestResolve_EffortOnEffortlessCLI(t *testing.T) {
	out, err := Resolve("worker", Flags{CLI: "kimi", Effort: "high"}, defs(t), noPresets(t), "/x", Deps{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Decision.Effort != "" || out.Decision.Origin.Effort != "" || len(out.Warnings) != 1 {
		t.Errorf("decision %+v warnings %v", out.Decision, out.Warnings)
	}
}

func TestResolve_EffortFlagWarnings(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "clis", "no-placeholder.yaml"),
		"description: no effort placeholder\nstart: [fake]\ncan: {effort: [low]}\n")
	writeFile(t, filepath.Join(root, "clis", "unlisted.yaml"), `description: CLI with no effort list
start: [fake, --effort, "{effort}"]
`)
	writeFile(t, filepath.Join(root, "clis", "default-effort.yaml"), `description: CLI with an unlisted default
start: [fake, --effort, "{effort}"]
can: {effort: [low]}
roles:
  review: {effort: default-effort}
`)
	writeFile(t, filepath.Join(root, "presets", "mine.yaml"),
		"roles:\n  review: {cli: claude, effort: saved-effort}\n")
	defs, err := clis.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := presets.Load(root, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name          string
		flags         Flags
		effort, warn  string
		checkCommands bool
	}{
		{"unlisted", Flags{Effort: "ultra"}, "ultra",
			`CLI "claude" does not list effort "ultra" (lists: low, medium, high, xhigh, max); passing it through`, true},
		{"listed", Flags{Effort: "max"}, "max", "", true},
		{"kimi", Flags{CLI: "kimi", Effort: "high"}, "", `CLI "kimi" takes no effort; --effort ignored`, false},
		{"listed levels without placeholder", Flags{CLI: "no-placeholder", Effort: "ultra"}, "",
			`CLI "no-placeholder" takes no effort; --effort ignored`, false},
		{"empty effort list", Flags{CLI: "unlisted", Effort: "ultra"}, "ultra", "", false},
		{"preset effort", Flags{Preset: "mine"}, "saved-effort", "", true},
		{"definition effort", Flags{CLI: "default-effort"}, "default-effort", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := Resolve("review", tc.flags, defs, ps, "/x", Deps{})
			if err != nil {
				t.Fatal(err)
			}
			if got := out.Decision.Effort; got != tc.effort {
				t.Errorf("effort = %q, want %q", got, tc.effort)
			}
			var wantWarnings []string
			if tc.warn != "" {
				wantWarnings = []string{tc.warn}
			}
			if !reflect.DeepEqual(out.Warnings, wantWarnings) {
				t.Errorf("warnings = %q, want %q", out.Warnings, wantWarnings)
			}
			if tc.checkCommands {
				for _, argv := range [][]string{out.Decision.Command.Start, out.Decision.Command.Run} {
					if len(argv) < 2 || !reflect.DeepEqual(argv[len(argv)-2:], []string{"--effort", tc.effort}) {
						t.Errorf("argv = %q, want --effort %s", argv, tc.effort)
					}
				}
			}
		})
	}
}

func TestResolve_UnknownCLI(t *testing.T) {
	if _, err := Resolve("worker", Flags{CLI: "nope"}, defs(t), noPresets(t), "/x", Deps{}); err == nil || !strings.Contains(err.Error(), `unknown CLI "nope"`) {
		t.Errorf("err = %v", err)
	}
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSelectPreset_OrderAndOrigins(t *testing.T) {
	root, repo := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(repo, ".git", "HEAD"), "")
	writeFile(t, filepath.Join(repo, "gig.yaml"), "preset: pi-gemini\n")
	writeFile(t, filepath.Join(root, "config.yaml"), "preset: claude-codex-kimi\n")
	ps, err := presets.Load(root, repo)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		flag, name, origin, path string
	}{
		{"codex", "codex", OriginFlag, ""},
		{"", "claude-codex-kimi", OriginConfig, ""},
	}
	for _, c := range cases {
		sel, _, err := selectPreset(c.flag, ps, hooks.Outcome{})
		if err != nil || sel.name != c.name || sel.origin != c.origin || sel.path != c.path {
			t.Errorf("flag %q: %+v, %v; want %s from %s", c.flag, sel, err, c.name, c.origin)
		}
	}
	// Without config.yaml the repo's preset applies, and it knows its path.
	ps, err = presets.Load(t.TempDir(), repo)
	if err != nil {
		t.Fatal(err)
	}
	sel, warnings, err := selectPreset("", ps, hooks.Outcome{})
	if err != nil || sel.name != "pi-gemini" || sel.origin != OriginRepo || sel.path != filepath.Join(repo, "gig.yaml") || len(warnings) != 0 {
		t.Errorf("repo: %+v, %v, %v", sel, warnings, err)
	}
	// With nothing named, the shipped claude is built in.
	sel, _, err = selectPreset("", noPresets(t), hooks.Outcome{})
	if err != nil || sel.name != "claude" || sel.origin != OriginBuiltin {
		t.Errorf("default: %+v, %v", sel, err)
	}
}

func TestSelectPreset_UndefinedNamesSkipAndFlagFails(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "config.yaml"), "preset: nope\n")
	ps, err := presets.Load(root, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sel, warnings, err := selectPreset("", ps, hooks.Outcome{})
	if err != nil || sel.name != "claude" || len(warnings) != 1 ||
		warnings[0] != `config.yaml names preset "nope", which is not defined; skipped` {
		t.Errorf("%+v, %v, %v", sel, warnings, err)
	}
	if _, _, err := selectPreset("nope", ps, hooks.Outcome{}); err == nil || err.Error() != `unknown preset "nope" (known: antigravity, claude, claude-codex-kimi, codex, opencode-muse, pi-gemini)` {
		t.Errorf("err = %v", err)
	}
	if _, _, err := selectPreset("bad/name", ps, hooks.Outcome{}); err == nil || !strings.Contains(err.Error(), "invalid preset name") {
		t.Errorf("err = %v", err)
	}
}

func TestResolve_PresetModelComesFromTheRoleOnly(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "presets", "pin.yaml"), "extends: claude\nroles:\n  worker: { model: haiku }\n")
	ps, err := presets.Load(root, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for role, want := range map[string]string{"worker": "haiku", "review": "opus", "fast": "sonnet"} {
		out, err := Resolve(role, Flags{Preset: "pin"}, defs(t), ps, "/x", Deps{})
		if err != nil {
			t.Fatal(err)
		}
		if out.Decision.Model != want || out.Decision.Preset != "pin" {
			t.Errorf("%s: model %q preset %q, want %q", role, out.Decision.Model, out.Decision.Preset, want)
		}
	}
}

// fakeRunner is a HookRunner that returns a canned outcome and records how it
// was called; resolve itself starts no process.
type fakeRunner struct {
	out    hooks.Outcome
	calls  int
	role   string
	cwd    string
	usable func(string) bool
}

func (f *fakeRunner) Run(role, cwd string, usable func(string) bool) hooks.Outcome {
	f.calls++
	f.role, f.cwd, f.usable = role, cwd, usable
	return f.out
}

func layerNames(sources []Source) []string {
	var names []string
	for _, s := range sources {
		names = append(names, s.Layer)
	}
	return names
}

// R8, R14: a hook's preset wins over config.yaml; the runner gets the role,
// the cwd and a predicate for usable presets; the hook layer carries the hook.
func TestResolve_HookWinsOverConfig(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "config.yaml"), "preset: pi-gemini\n")
	ps, err := presets.Load(root, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{out: hooks.Outcome{Winner: &hooks.Answer{Hook: "hexokit", Preset: "claude-codex-kimi", Source: "group g"}}}
	out, err := Resolve("review", Flags{}, defs(t), ps, "/x/proj", Deps{Hooks: runner})
	if err != nil {
		t.Fatal(err)
	}
	if out.Decision.Preset != "claude-codex-kimi" || out.Decision.CLI != "codex" {
		t.Errorf("decision = %+v", out.Decision)
	}
	o := out.Decision.Origin
	if o.Preset != OriginHook || o.PresetHook != "hexokit" || o.PresetDetail != "group g" {
		t.Errorf("origin = %+v", o)
	}
	if got, want := layerNames(out.Sources), []string{"flag", "hook", "config", "repo", "preset", "cli"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("layers = %v, want %v", got, want)
	}
	want := Source{Layer: LayerHook, Name: "hexokit", Detail: "group g", Set: map[string]string{"preset": "claude-codex-kimi"}}
	if !reflect.DeepEqual(out.Sources[1], want) {
		t.Errorf("hook layer = %+v, want %+v", out.Sources[1], want)
	}
	if runner.calls != 1 || runner.role != "review" || runner.cwd != "/x/proj" {
		t.Errorf("runner called %d times with role %q cwd %q", runner.calls, runner.role, runner.cwd)
	}
	if !runner.usable("codex") || runner.usable("nope") {
		t.Error("the usable predicate must answer from the loaded presets")
	}
}

// R8, R14: --preset starts no hook and leaves the hook layer empty.
func TestResolve_FlagPresetRunsNoHook(t *testing.T) {
	runner := &fakeRunner{out: hooks.Outcome{Winner: &hooks.Answer{Hook: "h", Preset: "codex"}}}
	out, err := Resolve("worker", Flags{Preset: "claude"}, defs(t), noPresets(t), "/x", Deps{Hooks: runner})
	if err != nil {
		t.Fatal(err)
	}
	if runner.calls != 0 || out.Decision.Preset != "claude" || out.Decision.Origin.Preset != OriginFlag {
		t.Errorf("calls %d, decision %+v", runner.calls, out.Decision)
	}
	if want := (Source{Layer: LayerHook, Set: map[string]string{}}); !reflect.DeepEqual(out.Sources[1], want) {
		t.Errorf("hook layer = %+v, want %+v", out.Sources[1], want)
	}
}

// R14: with no runner at all the hook layer is still there, empty.
func TestResolve_NoHooksKeepsAnEmptyHookLayer(t *testing.T) {
	out, err := Resolve("worker", Flags{}, defs(t), noPresets(t), "/x", Deps{})
	if err != nil {
		t.Fatal(err)
	}
	if want := (Source{Layer: LayerHook, Set: map[string]string{}}); !reflect.DeepEqual(out.Sources[1], want) {
		t.Errorf("hook layer = %+v, want %+v", out.Sources[1], want)
	}
}

// R14: a hook that named an undefined preset stays visible in the hook layer
// while the next source supplies the preset; its warning comes before the
// config skip warning.
func TestResolve_UndefinedHookPresetFallsThrough(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "config.yaml"), "preset: gone\n")
	ps, err := presets.Load(root, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{out: hooks.Outcome{
		Undefined: &hooks.Answer{Hook: "a", Preset: "nope", Source: "s"},
		Warnings:  []string{`hook "a" names preset "nope", which is not defined; skipped`},
	}}
	out, err := Resolve("worker", Flags{}, defs(t), ps, "/x", Deps{Hooks: runner})
	if err != nil {
		t.Fatal(err)
	}
	if out.Decision.Preset != "claude" || out.Decision.Origin.Preset != OriginBuiltin {
		t.Errorf("decision = %+v", out.Decision)
	}
	want := Source{Layer: LayerHook, Name: "a", Detail: "s", Set: map[string]string{"preset": "nope"}}
	if !reflect.DeepEqual(out.Sources[1], want) {
		t.Errorf("hook layer = %+v, want %+v", out.Sources[1], want)
	}
	if len(out.Warnings) != 2 || !strings.Contains(out.Warnings[0], `hook "a"`) || !strings.Contains(out.Warnings[1], "config.yaml") {
		t.Errorf("warnings = %v, want the hook's first", out.Warnings)
	}
}

// R2: a role is registered when Deps.Known says so; only an unknown role warns.
func TestResolve_KnownRolesAreRegistered(t *testing.T) {
	known := func(r string) bool { return r == "triage" || roles.IsShipped(r) }
	out, err := Resolve("triage", Flags{}, defs(t), noPresets(t), "/x", Deps{Known: known})
	if err != nil {
		t.Fatal(err)
	}
	d := out.Decision
	if !d.Registered || len(out.Warnings) != 0 || d.CLI != "claude" || d.Model != "sonnet" || d.Effort != "high" {
		t.Errorf("decision %+v warnings %v; want a registered worker-like role", d, out.Warnings)
	}
	out, err = Resolve("ghost", Flags{}, defs(t), noPresets(t), "/x", Deps{Known: known})
	if err != nil {
		t.Fatal(err)
	}
	if out.Decision.Registered || len(out.Warnings) != 1 || !strings.Contains(out.Warnings[0], `role "ghost" is not registered; resolving it as a worker`) {
		t.Errorf("registered %v warnings %v", out.Decision.Registered, out.Warnings)
	}
}

// selectPreset: the hook stage sits between --preset and config.yaml.
func TestSelectPreset_HookBetweenFlagAndConfig(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "config.yaml"), "preset: pi-gemini\n")
	ps, err := presets.Load(root, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := hooks.Outcome{Winner: &hooks.Answer{Hook: "h", Preset: "codex", Source: "s"}}
	sel, _, err := selectPreset("", ps, h)
	if err != nil || sel.name != "codex" || sel.origin != OriginHook || sel.hook != "h" || sel.detail != "s" {
		t.Errorf("hook: %+v, %v", sel, err)
	}
	sel, _, err = selectPreset("claude", ps, h)
	if err != nil || sel.name != "claude" || sel.origin != OriginFlag {
		t.Errorf("flag: %+v, %v", sel, err)
	}
}

func TestResolve_Approval(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "clis", "noapp.yaml"), "description: no approval\nstart: [noapp]\n")
	d, err := clis.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	ps := noPresets(t)

	t.Run("default resolves to bypass from cli layer", func(t *testing.T) {
		out, err := Resolve("worker", Flags{}, d, ps, "/x/proj", Deps{})
		if err != nil {
			t.Fatal(err)
		}
		if out.Decision.Approval != clis.ApprovalBypass || out.Decision.Origin.Approval != LayerCLI {
			t.Errorf("approval = %q origin = %q", out.Decision.Approval, out.Decision.Origin.Approval)
		}
		if got := out.Sources[5].Set[FieldApproval]; got != clis.ApprovalBypass {
			t.Errorf("cli layer approval = %q, want bypass", got)
		}
	})

	t.Run("flag ask preserves -p on claude run", func(t *testing.T) {
		out, err := Resolve("worker", Flags{Approval: clis.ApprovalAsk}, d, ps, "/x/proj", Deps{})
		if err != nil {
			t.Fatal(err)
		}
		if out.Decision.Approval != clis.ApprovalAsk || out.Decision.Origin.Approval != LayerFlag {
			t.Errorf("approval = %q origin = %q", out.Decision.Approval, out.Decision.Origin.Approval)
		}
		if got := out.Sources[0].Set[FieldApproval]; got != clis.ApprovalAsk {
			t.Errorf("flag layer approval = %q, want ask", got)
		}
		wantStart := []string{"claude", "-n", "proj", "--model", "sonnet", "--effort", "high"}
		wantRun := []string{"claude", "-p", "--model", "sonnet", "--effort", "high"}
		if !reflect.DeepEqual(out.Decision.Command.Start, wantStart) {
			t.Errorf("start = %v, want %v", out.Decision.Command.Start, wantStart)
		}
		if !reflect.DeepEqual(out.Decision.Command.Run, wantRun) {
			t.Errorf("run = %v, want %v", out.Decision.Command.Run, wantRun)
		}
	})

	t.Run("flag plan emits plan args", func(t *testing.T) {
		out, err := Resolve("worker", Flags{Approval: clis.ApprovalPlan}, d, ps, "/x/proj", Deps{})
		if err != nil {
			t.Fatal(err)
		}
		wantStart := []string{"claude", "--permission-mode", "plan", "-n", "proj", "--model", "sonnet", "--effort", "high"}
		if !reflect.DeepEqual(out.Decision.Command.Start, wantStart) {
			t.Errorf("start = %v, want %v", out.Decision.Command.Start, wantStart)
		}
	})

	t.Run("unsupported mode errors naming CLI and supported modes", func(t *testing.T) {
		_, err := Resolve("worker", Flags{CLI: "codex", Approval: clis.ApprovalPlan}, d, ps, "/x", Deps{})
		if err == nil || !strings.Contains(err.Error(), "codex") || !strings.Contains(err.Error(), "bypass, ask") {
			t.Errorf("err = %v", err)
		}
		_, err = Resolve("worker", Flags{CLI: "pi", Approval: clis.ApprovalAsk}, d, ps, "/x", Deps{})
		if err == nil || !strings.Contains(err.Error(), "pi") || !strings.Contains(err.Error(), "bypass") {
			t.Errorf("err = %v", err)
		}
	})

	t.Run("CLI without approval block", func(t *testing.T) {
		out, err := Resolve("worker", Flags{CLI: "noapp"}, d, ps, "/x", Deps{})
		if err != nil {
			t.Fatal(err)
		}
		if out.Decision.Approval != "" || out.Decision.Origin.Approval != "" {
			t.Errorf("approval = %q origin = %q", out.Decision.Approval, out.Decision.Origin.Approval)
		}
		if _, err := Resolve("worker", Flags{CLI: "noapp", Approval: clis.ApprovalAsk}, d, ps, "/x", Deps{}); err == nil || !strings.Contains(err.Error(), "does not declare approval modes") {
			t.Errorf("err = %v", err)
		}
	})

	t.Run("unknown approval mode errors", func(t *testing.T) {
		if _, err := Resolve("worker", Flags{Approval: "yolo"}, d, ps, "/x", Deps{}); err == nil || !strings.Contains(err.Error(), "bypass, ask, plan") {
			t.Errorf("err = %v", err)
		}
	})
}

func TestResolve_CommandACP(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "clis", "noacp.yaml"), "description: no acp\nstart: [noacp]\n")
	writeFile(t, filepath.Join(root, "clis", "customacp.yaml"), "description: custom acp\nstart: [custom]\nacp:\n  argv: [custom-acp, --stdio]\n  adapter: true\n  env:\n    EXTRA: $EXTRA_SRC\n")
	d, err := clis.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	ps := noPresets(t)

	out, err := Resolve("worker", Flags{CLI: "opencode"}, d, ps, "/x/proj", Deps{})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Decision.Can.ACP {
		t.Error("opencode Can.ACP = false, want true")
	}
	if want := []string{"opencode", "acp"}; !reflect.DeepEqual(out.Decision.Command.ACP, want) {
		t.Errorf("opencode Command.ACP = %v, want %v", out.Decision.Command.ACP, want)
	}

	out, err = Resolve("worker", Flags{CLI: "claude"}, d, ps, "/x/proj", Deps{})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Decision.Can.ACP || !reflect.DeepEqual(out.Decision.Command.ACP, []string{"claude-agent-acp"}) {
		t.Errorf("claude Can.ACP=%v Command.ACP=%v", out.Decision.Can.ACP, out.Decision.Command.ACP)
	}

	out, err = Resolve("worker", Flags{CLI: "noacp"}, d, ps, "/x/proj", Deps{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Decision.Can.ACP || len(out.Decision.Command.ACP) != 0 {
		t.Errorf("noacp Can.ACP=%v Command.ACP=%v, want false/empty", out.Decision.Can.ACP, out.Decision.Command.ACP)
	}

	out, err = Resolve("worker", Flags{CLI: "customacp"}, d, ps, "/x/proj", Deps{})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Decision.Can.ACP || !reflect.DeepEqual(out.Decision.Command.ACP, []string{"custom-acp", "--stdio"}) {
		t.Errorf("customacp Can.ACP=%v Command.ACP=%v", out.Decision.Can.ACP, out.Decision.Command.ACP)
	}
	if out.Decision.ACPEnv["EXTRA"] != "$EXTRA_SRC" {
		t.Errorf("customacp ACPEnv = %v, want EXTRA=$EXTRA_SRC", out.Decision.ACPEnv)
	}
}
