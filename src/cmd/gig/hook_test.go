package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

// hookFixture is a temp HOME, a bin/ directory of fake hook scripts, a record
// directory they write into and a resolved working directory.
type hookFixture struct {
	t         *testing.T
	home, bin string
	rec, dir  string
}

func newHookFixture(t *testing.T) *hookFixture {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &hookFixture{t: t, home: t.TempDir(), bin: t.TempDir(), rec: t.TempDir(), dir: dir}
}

// opts runs gig in the fixture's HOME and directory; GIG_HOOK_REC names the
// record directory and GIG_TEST_MARK is a marker the hooks echo back.
func (h *hookFixture) opts(env ...string) opts {
	return opts{home: h.home, dir: h.dir, env: append([]string{"GIG_HOOK_REC=" + h.rec, "GIG_TEST_MARK=m1"}, env...)}
}

// script writes an executable /bin/sh hook called name. Before running body it
// records that it ran, its stdin, its working directory and GIG_TEST_MARK
// under the record directory (ran-<name>, stdin-<name>, pwd-<name>,
// mark-<name>). It returns the script's absolute path.
func (h *hookFixture) script(name, body string) string {
	h.t.Helper()
	text := "#!/bin/sh\nrec=\"$GIG_HOOK_REC\"\n: > \"$rec/ran-" + name + "\"\n" +
		"cat > \"$rec/stdin-" + name + "\"\n" +
		"pwd -P > \"$rec/pwd-" + name + "\"\n" +
		"printf '%s' \"$GIG_TEST_MARK\" > \"$rec/mark-" + name + "\"\n" + body + "\n"
	path := filepath.Join(h.bin, name)
	if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
		h.t.Fatal(err)
	}
	return path
}

// register writes hooks.d/<name>.yaml with the given argv.
func (h *hookFixture) register(name string, argv ...string) string {
	h.t.Helper()
	enc, err := json.Marshal(argv) // JSON is valid YAML
	if err != nil {
		h.t.Fatal(err)
	}
	return writeFile(h.t, hookFilePath(h.home, name), "argv: "+string(enc)+"\n")
}

// answering installs and registers a hook that prints answer on stdout.
func (h *hookFixture) answering(name, answer string) {
	h.t.Helper()
	h.register(name, h.script(name, "printf '%s\\n' '"+answer+"'"))
}

func (h *hookFixture) ran(name string) bool { return exists(filepath.Join(h.rec, "ran-"+name)) }

func (h *hookFixture) recorded(file string) string {
	h.t.Helper()
	return readFile(h.t, filepath.Join(h.rec, file))
}

func hookFilePath(home, name string) string {
	return filepath.Join(home, ".config", "gig", "context.d", name+".yaml")
}

func legacyHookFilePath(home, name string) string {
	return filepath.Join(home, ".config", "gig", "hooks.d", name+".yaml")
}

// who runs `gig who <args> --json` in the fixture.
func (h *hookFixture) who(args ...string) (whoEnvelope, result) {
	h.t.Helper()
	return whoJSON(h.t, h.opts(), args...)
}

// R8, R9, R14: a hook's answer selects the preset and shows in sources[1].
func TestHook_AnswerSelectsPreset(t *testing.T) {
	h := newHookFixture(t)
	writeConfig(t, h.home, "preset: pi-gemini\n")
	h.answering("hexokit", `{"preset":"claude-codex-kimi","source":"group g"}`)
	env, r := h.who("worker")
	if env.Result.Preset != "claude-codex-kimi" || env.Result.CLI != "codex" || r.stderr != "" {
		t.Fatalf("result %+v, stderr %q", env.Result, r.stderr)
	}
	want := whoSource{Layer: "hook", Name: "hexokit", Detail: "group g", Set: map[string]string{"preset": "claude-codex-kimi"}}
	if got := src(t, env, 1); !reflect.DeepEqual(got, want) {
		t.Errorf("sources[1] = %+v, want %+v", got, want)
	}
	if got := src(t, env, 2); got.Layer != "config" || got.Set["preset"] != "pi-gemini" {
		t.Errorf("sources[2] = %+v, want the shadowed config layer", got)
	}
}

func TestHook_BuiltinMatchesExplicitPreset(t *testing.T) {
	h := newHookFixture(t)
	f := doctorAgents(t)
	h.home = f.home
	o := h.opts("XDG_STATE_HOME=" + t.TempDir())
	o.path = f.bin
	writeConfig(t, h.home, "preset: codex\n")
	h.answering("hexokit", `{"preset":"claude","source":"tab"}`)
	_, explicit := whoJSON(t, o, "session")
	explicitDoctor := doctorResult(t, o, 0)
	for _, answer := range []string{`{"builtin":true,"source":"tab"}`, `{"builtin":true,"preset":"","source":"tab"}`} {
		h.answering("hexokit", answer)
		env, r := whoJSON(t, o, "session")
		want := whoSource{Layer: "hook", Name: "hexokit", Detail: "tab", Set: map[string]string{"preset": "claude"}}
		if got := src(t, env, 1); env.Result.Preset != "claude" || !reflect.DeepEqual(got, want) || r.stderr != "" {
			t.Errorf("%s: preset %q, hook source %+v, stderr %q", answer, env.Result.Preset, got, r.stderr)
		}
		if r.stdout != explicit.stdout {
			t.Errorf("%s: who output differs from the explicit answer:\n%s\nwant:\n%s", answer, r.stdout, explicit.stdout)
		}
		if report := doctorResult(t, o, 0); report.stdout != explicitDoctor.stdout || report.stderr != explicitDoctor.stderr {
			t.Errorf("%s: doctor output differs from the explicit answer:\n%s\nstderr %q", answer, report.stdout, report.stderr)
		}
	}
}

func TestHook_BuiltinFalseIsSilent(t *testing.T) {
	h := newHookFixture(t)
	o := h.opts("XDG_STATE_HOME=" + t.TempDir())
	o.path = h.bin
	writeConfig(t, h.home, "preset: codex\n")
	h.answering("a", `{"builtin":false}`)
	env, r := whoJSON(t, o, "session")
	if env.Result.Preset != "codex" || r.stderr != "" || len(env.Warnings) != 0 || len(src(t, env, 1).Set) != 0 {
		t.Errorf("want silent fallback to config, got stdout %s and stderr %q", r.stdout, r.stderr)
	}
}

func TestHook_BuiltinInvalidAnswerTriesNextHook(t *testing.T) {
	for _, tc := range []struct{ name, answer, warning string }{
		{"string", `{"builtin":"yes"}`, `hook "a" printed invalid output; skipped`},
		{"null", `{"builtin":null}`, `hook "a" printed invalid output; skipped`},
		{"ambiguous", `{"builtin":true,"preset":"codex"}`, `hook "a" answered both preset and builtin; skipped`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHookFixture(t)
			o := h.opts("XDG_STATE_HOME=" + t.TempDir())
			o.path = h.bin
			h.answering("a", tc.answer)
			h.answering("b", `{"preset":"claude-codex-kimi"}`)
			env, r := whoJSON(t, o, "session")
			if env.Result.Preset != "claude-codex-kimi" || src(t, env, 1).Name != "b" || !h.ran("b") {
				t.Errorf("want b to select claude-codex-kimi, got %s", r.stdout)
			}
			if !reflect.DeepEqual(env.Warnings, []string{tc.warning}) || !strings.Contains(r.stderr, tc.warning) {
				t.Errorf("warnings %v, stderr %q, want %q", env.Warnings, r.stderr, tc.warning)
			}
		})
	}
}

func TestHook_BuiltinSkippedWithPresetFlag(t *testing.T) {
	h := newHookFixture(t)
	o := h.opts("XDG_STATE_HOME=" + t.TempDir())
	o.path = h.bin
	h.answering("a", `{"builtin":true}`)
	env, r := whoJSON(t, o, "session", "--preset", "codex")
	if h.ran("a") || env.Result.Preset != "codex" || r.stderr != "" {
		t.Errorf("want the flag to select codex without running a hook, got stdout %s and stderr %q", r.stdout, r.stderr)
	}
}

func TestHook_BuiltinHelp(t *testing.T) {
	r := run(t, "hook", "add", "-h")
	if r.exit != 0 || !strings.Contains(r.stdout, `"builtin": true`) {
		t.Errorf("hook add help must document the builtin answer: %+v", r)
	}
}

// R15: human who labels the preset row with the hook and its source text.
func TestHook_HumanLabels(t *testing.T) {
	h := newHookFixture(t)
	h.answering("hexokit", `{"preset":"claude-codex-kimi","source":"group g"}`)
	r := runEnv(t, h.opts(), "who", "worker")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	lines := strings.Split(r.stdout, "\n")
	if !regexp.MustCompile(`^role {2,}worker {2,}shipped$`).MatchString(lines[0]) ||
		!regexp.MustCompile(`^preset {2,}claude-codex-kimi {2,}hook hexokit \(group g\)$`).MatchString(lines[1]) {
		t.Fatalf("who:\n%s", r.stdout)
	}
	if strings.Index(lines[0], "shipped") != strings.Index(lines[1], "hook hexokit") {
		t.Errorf("source column does not align:\n%s", r.stdout)
	}

	// Without a source text the label is just the hook name.
	h.answering("hexokit", `{"preset":"claude-codex-kimi"}`)
	r = runEnv(t, h.opts(), "who", "worker")
	if !regexp.MustCompile(`(?m)^preset {2,}claude-codex-kimi {2,}hook hexokit$`).MatchString(r.stdout) {
		t.Errorf("who without source:\n%s", r.stdout)
	}
	env, _ := h.who("worker")
	if got := src(t, env, 1); got.Detail != "" || got.Name != "hexokit" {
		t.Errorf("hook layer = %+v, want no detail", got)
	}
}

// R8, R14: --preset starts no hook at all and leaves the hook layer empty.
func TestHook_FlagPresetRunsNoHook(t *testing.T) {
	h := newHookFixture(t)
	h.answering("a", `{"preset":"codex"}`)
	env, r := h.who("worker", "--preset", "claude")
	if env.Result.Preset != "claude" || r.stderr != "" {
		t.Errorf("result %+v, stderr %q", env.Result, r.stderr)
	}
	if h.ran("a") {
		t.Error("a hook was started although --preset was given")
	}
	if want := (whoSource{Layer: "hook", Set: map[string]string{}}); !reflect.DeepEqual(src(t, env, 1), want) {
		t.Errorf("hook layer = %+v, want %+v", src(t, env, 1), want)
	}
}

// R11: a hook with nothing to say adds no warning; each failing hook adds one
// warning and the lookup falls through to config.yaml.
func TestHook_SkippedHooksFallThroughToConfig(t *testing.T) {
	cases := []struct {
		name    string
		body    string // nothing: the script is replaced by a missing binary
		warning string // substring of the one warning; "" for none
	}{
		{"silent", `exit 0`, ""},
		{"whitespace", `printf '  \n'`, ""},
		{"empty preset", `echo '{"preset":""}'`, ""},
		{"no preset key", `echo '{"source":"s"}'`, ""},
		{"exit 1", `echo '{"preset":"claude"}'; exit 1`, `hook "h" exited with status 1; skipped`},
		{"not json", `echo 'not json'`, `hook "h" printed invalid output; skipped`},
		{"invalid name", `echo '{"preset":"a b"}'`, `hook "h" answered an invalid preset name; skipped`},
		{"missing binary", "", `hook "h" could not start`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHookFixture(t)
			writeConfig(t, h.home, "preset: codex\n")
			if c.body == "" {
				h.register("h", filepath.Join(h.bin, "no-such-hook"))
			} else {
				h.register("h", h.script("h", c.body))
			}
			env, r := h.who("worker")
			if env.Result.Preset != "codex" {
				t.Errorf("preset = %q, want codex from config.yaml", env.Result.Preset)
			}
			switch {
			case c.warning == "" && (len(env.Warnings) != 0 || r.stderr != ""):
				t.Errorf("warnings %v, stderr %q; want none", env.Warnings, r.stderr)
			case c.warning != "" && (len(env.Warnings) != 1 || !strings.Contains(env.Warnings[0], c.warning) || !strings.Contains(r.stderr, "warning: ")):
				t.Errorf("warnings %v, stderr %q; want one containing %q", env.Warnings, r.stderr, c.warning)
			}
			if got := src(t, env, 1); got.Layer != "hook" || got.Set == nil || len(got.Set) != 0 {
				t.Errorf("hook layer = %+v, want an empty set", got)
			}
		})
	}
}

// R10: a slow hook is killed at the limit, the lookup returns long before the
// hook would have finished, and the next source applies.
func TestHook_TimeoutFallsThrough(t *testing.T) {
	h := newHookFixture(t)
	writeConfig(t, h.home, "preset: codex\n")
	h.register("slow", h.script("slow", "sleep 5\necho '{\"preset\":\"claude\"}'"))
	start := time.Now()
	env, r := h.who("worker")
	if d := time.Since(start); d > 1500*time.Millisecond {
		t.Errorf("gig who took %v with a hook limited to 300ms", d)
	}
	if env.Result.Preset != "codex" || len(env.Warnings) != 1 || env.Warnings[0] != `hook "slow" took longer than 300ms; skipped` {
		t.Errorf("preset %q, warnings %v, stderr %q", env.Result.Preset, env.Warnings, r.stderr)
	}
}

// R8: hooks run in name order and the first answer wins; the second never runs.
func TestHook_FirstAnswerWinsAndLaterHooksNeverRun(t *testing.T) {
	h := newHookFixture(t)
	writeConfig(t, h.home, "preset: codex\n")
	h.answering("b", `{"preset":"pi-gemini"}`)
	h.answering("a", `{"preset":"claude-codex-kimi","source":"from a"}`)
	env, _ := h.who("worker")
	if env.Result.Preset != "claude-codex-kimi" {
		t.Errorf("preset = %q, want a's claude-codex-kimi", env.Result.Preset)
	}
	if got := src(t, env, 1); got.Name != "a" || got.Detail != "from a" {
		t.Errorf("hook layer = %+v", got)
	}
	if !h.ran("a") || h.ran("b") {
		t.Errorf("ran a=%v b=%v; want only a", h.ran("a"), h.ran("b"))
	}
}

// R8: a silent first hook lets the second answer.
func TestHook_SilentFirstHookLetsTheNextAnswer(t *testing.T) {
	h := newHookFixture(t)
	h.register("a", h.script("a", "exit 0"))
	h.answering("b", `{"preset":"pi-gemini"}`)
	env, r := h.who("worker")
	if env.Result.Preset != "pi-gemini" || r.stderr != "" || src(t, env, 1).Name != "b" {
		t.Errorf("preset %q, stderr %q, hook layer %+v", env.Result.Preset, r.stderr, src(t, env, 1))
	}
}

// R11: a hook naming an undefined preset warns and the next hook is tried.
func TestHook_UndefinedPresetTriesTheNextHook(t *testing.T) {
	h := newHookFixture(t)
	h.answering("a", `{"preset":"nope","source":"s"}`)
	h.answering("b", `{"preset":"codex"}`)
	env, r := h.who("worker")
	if env.Result.Preset != "codex" || src(t, env, 1).Name != "b" {
		t.Errorf("preset %q, hook layer %+v", env.Result.Preset, src(t, env, 1))
	}
	const warn = `hook "a" names preset "nope", which is not defined; skipped`
	if len(env.Warnings) != 1 || env.Warnings[0] != warn || !strings.Contains(r.stderr, "warning: "+warn) {
		t.Errorf("warnings %v, stderr %q", env.Warnings, r.stderr)
	}
}

// R11, R14: with no other hook the lookup falls through to config.yaml, and
// the hook layer still shows the hook and the name it gave.
func TestHook_UndefinedPresetAloneFallsThroughButStaysVisible(t *testing.T) {
	h := newHookFixture(t)
	writeConfig(t, h.home, "preset: codex\n")
	h.answering("a", `{"preset":"nope","source":"why"}`)
	env, _ := h.who("worker")
	if env.Result.Preset != "codex" {
		t.Errorf("preset = %q, want config.yaml's codex", env.Result.Preset)
	}
	want := whoSource{Layer: "hook", Name: "a", Detail: "why", Set: map[string]string{"preset": "nope"}}
	if got := src(t, env, 1); !reflect.DeepEqual(got, want) {
		t.Errorf("hook layer = %+v, want %+v", got, want)
	}
	if len(env.Warnings) != 1 {
		t.Errorf("warnings = %v", env.Warnings)
	}
	// Hook warnings come before the config skip warning.
	h.answering("a", `{"preset":"nope"}`)
	writeConfig(t, h.home, "preset: gone\n")
	env, _ = h.who("worker")
	if len(env.Warnings) != 2 || !strings.Contains(env.Warnings[0], `hook "a"`) || !strings.Contains(env.Warnings[1], "config.yaml") {
		t.Errorf("warnings = %v, want the hook's first", env.Warnings)
	}
	if env.Result.Preset != "claude" {
		t.Errorf("preset = %q, want the built-in claude", env.Result.Preset)
	}
}

// R9: the hook gets the caller's environment and working directory and the
// role and cwd as one JSON line on stdin; the role is as given, default session.
func TestHook_InvocationContract(t *testing.T) {
	h := newHookFixture(t)
	h.answering("a", `{"preset":"codex"}`)
	h.who("review")
	if got, want := h.recorded("stdin-a"), `{"role":"review","cwd":"`+h.dir+`"}`+"\n"; got != want {
		t.Errorf("stdin = %q, want %q", got, want)
	}
	if got := strings.TrimSpace(h.recorded("pwd-a")); got != h.dir {
		t.Errorf("pwd = %q, want the caller's %q", got, h.dir)
	}
	if got := h.recorded("mark-a"); got != "m1" {
		t.Errorf("GIG_TEST_MARK = %q, want m1: the hook must get the caller's environment", got)
	}
	h.who()
	if got, want := h.recorded("stdin-a"), `{"role":"session","cwd":"`+h.dir+`"}`+"\n"; got != want {
		t.Errorf("default role: stdin = %q, want %q", got, want)
	}
}

// R9: the hook's stderr is discarded, never echoed.
func TestHook_StderrIsDiscarded(t *testing.T) {
	h := newHookFixture(t)
	h.register("a", h.script("a", "echo SECRET-NOISE >&2\necho '{\"preset\":\"codex\"}'"))
	_, r := h.who("worker")
	if strings.Contains(r.stderr, "SECRET-NOISE") || strings.Contains(r.stdout, "SECRET-NOISE") {
		t.Errorf("hook stderr leaked: stdout %q stderr %q", r.stdout, r.stderr)
	}
}

// R9: argv is exec'd directly with no shell.
func TestHook_ArgvHasNoShell(t *testing.T) {
	h := newHookFixture(t)
	h.script("show", "printf '%s' \"$1\" > \"$rec/arg\"\necho '{\"preset\":\"codex\"}'")
	h.register("a", filepath.Join(h.bin, "show"), "$HOME;echo *")
	env, _ := h.who("worker")
	if env.Result.Preset != "codex" || h.recorded("arg") != "$HOME;echo *" {
		t.Errorf("preset %q, arg %q; the argument must arrive verbatim", env.Result.Preset, h.recorded("arg"))
	}
}

// R7: a malformed hooks.d/ file or an argv that is empty warns and never
// fails a lookup.
func TestHook_MalformedFilesWarnButLookupsWork(t *testing.T) {
	h := newHookFixture(t)
	writeFile(t, hookFilePath(h.home, "x"), "argv: []\n")
	writeFile(t, hookFilePath(h.home, "junk"), ": : :")
	writeFile(t, hookFilePath(h.home, "other"), "argv: [\"/bin/true\"]\ncolour: red\n")
	env, r := h.who("worker")
	if env.Result.Preset != "claude" {
		t.Errorf("preset = %q", env.Result.Preset)
	}
	for _, want := range []string{"x.yaml", "junk.yaml", "colour"} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("stderr lacks %q: %q", want, r.stderr)
		}
	}
	if len(env.Warnings) != 3 {
		t.Errorf("warnings = %v", env.Warnings)
	}
}

// Only who, start and run run hooks.
func TestHook_OtherCommandsNeverRunHooks(t *testing.T) {
	h := newHookFixture(t)
	h.answering("a", `{"preset":"codex"}`)
	for _, args := range [][]string{
		{"preset", "ls"}, {"preset", "show", "claude"}, {"role", "ls"}, {"clis"}, {"hook", "ls"},
	} {
		if r := runEnv(t, h.opts(), args...); r.exit != 0 {
			t.Fatalf("gig %v: exit %d, stderr %q", args, r.exit, r.stderr)
		}
		if h.ran("a") {
			t.Fatalf("gig %v ran a hook", args)
		}
	}
}

// R12: start and run resolve through the same hook stage as who.
func TestHook_AppliesToRunAndStart(t *testing.T) {
	f := newFake(t)
	f.cli("fake", "", "")
	writePreset(t, f.home, "hooked", "roles:\n  worker: { cli: fake }\n")
	h := &hookFixture{t: t, home: f.home, bin: t.TempDir(), rec: t.TempDir(), dir: f.dir}
	h.answering("a", `{"preset":"hooked"}`)

	o := f.opts("GIG_HOOK_REC=" + h.rec)
	o.stdin = "do it\n"
	r := runEnv(t, o, "run", "worker", "--", "--x")
	if r.exit != 0 || r.stdout != "out" {
		t.Fatalf("run: exit %d, stdout %q, stderr %q", r.exit, r.stdout, r.stderr)
	}
	f.wantArgv("--run", "--x")
	if !h.ran("a") || !strings.Contains(h.recorded("stdin-a"), `"role":"worker"`) {
		t.Error("run did not consult the hook with the role")
	}

	o = f.opts("GIG_HOOK_REC=" + h.rec)
	r = runEnv(t, o, "start", "worker", "--", "--y")
	if r.exit != 0 {
		t.Fatalf("start: exit %d, stderr %q", r.exit, r.stderr)
	}
	f.wantArgv("--start", "--y")

	// --preset beats the hook: the hook is not even started.
	if err := os.Remove(filepath.Join(h.rec, "ran-a")); err != nil {
		t.Fatal(err)
	}
	f.agent("claude")
	r = runEnv(t, f.opts("GIG_HOOK_REC="+h.rec), "start", "worker", "--preset", "claude")
	if r.exit != 0 || h.ran("a") {
		t.Errorf("--preset must start no hook: exit %d, stderr %q, ran %v", r.exit, r.stderr, h.ran("a"))
	}
}

// hookEntry mirrors one `gig hook ls --json` element.
type hookEntry struct {
	Name string   `json:"name"`
	Argv []string `json:"argv"`
	Path string   `json:"path"`
}

// hookOK runs `gig hook <args> --json`, requires exit 0 and returns the envelope.
func hookOK(t *testing.T, o opts, args ...string) (roleEnvelope, result) {
	t.Helper()
	// --json goes right after the subcommand: after `--` it would be the hook's.
	r := runEnv(t, o, append([]string{"hook", args[0], "--json"}, args[1:]...)...)
	if r.exit != 0 {
		t.Fatalf("gig hook %v: exit %d, stderr %q, stdout %q", args, r.exit, r.stderr, r.stdout)
	}
	var env roleEnvelope
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatalf("gig hook %v: stdout is not one JSON object: %v\n%s", args, err, r.stdout)
	}
	if env.Schema != 1 || env.Sources != nil || env.Warnings == nil {
		t.Errorf("gig hook %v: envelope = %s; want schema 1, no sources, warnings array", args, r.stdout)
	}
	return env, r
}

func hookList(t *testing.T, o opts) []hookEntry {
	t.Helper()
	env, _ := hookOK(t, o, "ls")
	var list []hookEntry
	if err := json.Unmarshal(env.Result, &list); err != nil {
		t.Fatalf("hook ls result is not an array: %v\n%s", err, env.Result)
	}
	return list
}

// R13: add writes hooks.d/<name>.yaml verbatim; ls --json lists it.
func TestHookAddLs(t *testing.T) {
	home := t.TempDir()
	o := opts{home: home}
	r := runEnv(t, o, "hook", "add", "hexokit", "--", "xk", "gig-context", "-v", "--json")
	path := hookFilePath(home, "hexokit")
	if r.exit != 0 || r.stderr != "" || r.stdout != `saved hook "hexokit" (`+path+")\n" {
		t.Fatalf("exit %d, stdout %q, stderr %q", r.exit, r.stdout, r.stderr)
	}
	want := []hookEntry{{"hexokit", []string{"xk", "gig-context", "-v", "--json"}, path}}
	if got := hookList(t, o); !reflect.DeepEqual(got, want) {
		t.Errorf("hook ls = %+v, want %+v", got, want)
	}
	if got := dirFiles(t, filepath.Dir(path)); !reflect.DeepEqual(got, []string{"hexokit.yaml"}) {
		t.Errorf("hooks.d holds %v; temp files must not be left behind", got)
	}
}

// R13: add --json prints {name, argv, path}; an existing name is replaced.
func TestHookAdd_JSONAndReplace(t *testing.T) {
	home := t.TempDir()
	o := opts{home: home}
	hookOK(t, o, "add", "x", "--", "old")
	env, _ := hookOK(t, o, "add", "x", "--", "new", "arg with space", "")
	var got hookEntry
	if err := json.Unmarshal(env.Result, &got); err != nil {
		t.Fatal(err)
	}
	want := hookEntry{"x", []string{"new", "arg with space", ""}, hookFilePath(home, "x")}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("add result = %+v, want %+v", got, want)
	}
	if list := hookList(t, o); !reflect.DeepEqual(list, []hookEntry{want}) {
		t.Errorf("ls = %+v: the same name must replace, argv stored verbatim", list)
	}
}

// R13: ls is in name (= run) order, with aligned NAME / COMMAND columns and
// the argv shell-quoted.
func TestHookLs_OrderAndHumanColumns(t *testing.T) {
	home := t.TempDir()
	o := opts{home: home}
	hookOK(t, o, "add", "b", "--", "xk", "two words")
	hookOK(t, o, "add", "a", "--", "first")
	hookOK(t, o, "add", "B", "--", "upper")
	var names []string
	for _, e := range hookList(t, o) {
		names = append(names, e.Name)
	}
	if !reflect.DeepEqual(names, []string{"B", "a", "b"}) {
		t.Errorf("order = %v, want byte-wise name order", names)
	}
	r := runEnv(t, o, "hook", "ls")
	lines := strings.Split(strings.TrimRight(r.stdout, "\n"), "\n")
	if r.exit != 0 || len(lines) != 4 {
		t.Fatalf("exit %d, stdout:\n%s", r.exit, r.stdout)
	}
	for i, re := range []string{`^NAME {2,}COMMAND$`, `^B {2,}upper$`, `^a {2,}first$`, `^b {2,}xk 'two words'$`} {
		if !regexp.MustCompile(re).MatchString(lines[i]) {
			t.Errorf("line %d = %q, want %s", i, lines[i], re)
		}
	}
	if strings.Index(lines[0], "COMMAND") != strings.Index(lines[1], "upper") {
		t.Errorf("columns do not align:\n%s", r.stdout)
	}
}

func TestHookLs_EmptyAndWarnings(t *testing.T) {
	home := t.TempDir()
	o := opts{home: home}
	if got := hookList(t, o); len(got) != 0 {
		t.Errorf("empty ls = %+v", got)
	}
	var raw map[string]json.RawMessage
	r := runEnv(t, o, "hook", "ls", "--json")
	if err := json.Unmarshal([]byte(r.stdout), &raw); err != nil || string(raw["result"]) != "[]" {
		t.Errorf("an empty list must be [] (err %v): %s", err, r.stdout)
	}
	writeFile(t, hookFilePath(home, "junk"), ": : :")
	env, r := hookOK(t, o, "ls")
	if len(env.Warnings) != 1 || !strings.Contains(r.stderr, "junk.yaml") {
		t.Errorf("warnings %v, stderr %q", env.Warnings, r.stderr)
	}
}

// R13: rm deletes the file; a missing hook is exit 1.
func TestHookRm(t *testing.T) {
	home := t.TempDir()
	o := opts{home: home}
	hookOK(t, o, "add", "x", "--", "tool")
	r := runEnv(t, o, "hook", "rm", "x")
	if r.exit != 0 || r.stdout != "removed hook \"x\"\n" || r.stderr != "" || exists(hookFilePath(home, "x")) {
		t.Fatalf("exit %d, stdout %q, stderr %q", r.exit, r.stdout, r.stderr)
	}
	r = runEnv(t, o, "hook", "rm", "x")
	if r.exit != 1 || r.stdout != "" || !strings.Contains(r.stderr, `hook "x" does not exist`) {
		t.Errorf("rm of a missing hook: exit %d, stdout %q, stderr %q", r.exit, r.stdout, r.stderr)
	}
	r = runEnv(t, o, "hook", "rm", "x", "--json")
	if code, msg := errorEnvelope(t, r); r.exit != 1 || code != "operational" || !strings.Contains(msg, "does not exist") {
		t.Errorf("--json: exit %d, code %q, message %q", r.exit, code, msg)
	}
	hookOK(t, o, "add", "y", "--", "tool")
	env, _ := hookOK(t, o, "rm", "y")
	var res struct {
		Name    string `json:"name"`
		Removed bool   `json:"removed"`
	}
	if err := json.Unmarshal(env.Result, &res); err != nil || res.Name != "y" || !res.Removed {
		t.Errorf("rm result = %s (err %v)", env.Result, err)
	}
}

// R13: add needs exactly one name before `--` and an argv after it; a bad
// name is a usage error too. Nothing is written.
func TestHookAdd_UsageErrors(t *testing.T) {
	cases := [][]string{
		{"hook", "add"},
		{"hook", "add", "x"},                   // no --
		{"hook", "add", "x", "--"},             // nothing after --
		{"hook", "add", "x", "y", "--", "t"},   // two positionals before --
		{"hook", "add", "--", "tool"},          // no name
		{"hook", "add", "bad/name", "--", "t"}, // invalid name
		{"hook", "add", "x", "tool"},           // argv without --
		{"hook", "rm"},
		{"hook", "rm", "a", "b"},
		{"hook", "rm", "bad/name"},
	}
	for _, args := range cases {
		home := t.TempDir()
		r := runEnv(t, opts{home: home}, args...)
		if r.exit != 2 || r.stdout != "" || r.stderr == "" {
			t.Errorf("gig %v: exit %d, stdout %q, stderr %q; want exit 2, stderr only", args, r.exit, r.stdout, r.stderr)
		}
		if exists(filepath.Join(home, ".config", "gig", "context.d")) || exists(filepath.Join(home, ".config", "gig", "hooks.d")) {
			t.Errorf("gig %v wrote context.d or hooks.d", args)
		}
	}
	// --json before the terminator: the error envelope.
	r := runEnv(t, opts{}, "hook", "add", "--json", "x")
	if code, msg := errorEnvelope(t, r); r.exit != 2 || code != "usage" || msg == "" {
		t.Errorf("--json: exit %d, code %q, message %q", r.exit, code, msg)
	}
}

// R13: add does not check that argv[0] exists; the missing binary is a
// warning at lookup time.
func TestHookAdd_DoesNotCheckTheBinary(t *testing.T) {
	home := t.TempDir()
	o := opts{home: home}
	if r := runEnv(t, o, "hook", "add", "x", "--", "/nonexistent/gig-hook"); r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	env, _ := whoJSON(t, o, "worker")
	if len(env.Warnings) != 1 || !strings.Contains(env.Warnings[0], `hook "x" could not start`) {
		t.Errorf("warnings = %v", env.Warnings)
	}
}

func TestHook_BareCommandPrintsHelpAndEachSubcommandHasExamples(t *testing.T) {
	r := run(t, "hook")
	if r.exit != 0 || !strings.Contains(r.stdout, "ls") || !strings.Contains(r.stdout, "add") || !strings.Contains(r.stdout, "rm") {
		t.Errorf("exit %d, stdout %q", r.exit, r.stdout)
	}
	for _, sub := range []string{"ls", "add", "rm"} {
		h := run(t, "hook", sub, "--help")
		if h.exit != 0 || !strings.Contains(h.stdout, "Examples:") || !strings.Contains(h.stdout, "--json") {
			t.Errorf("hook %s --help: exit %d\n%s", sub, h.exit, h.stdout)
		}
	}
	for _, cmd := range []string{"who", "start", "run"} {
		if help := run(t, cmd, "--help").stdout; !strings.Contains(strings.Join(strings.Fields(help), " "), "hook") {
			t.Errorf("%s --help does not list the hook in the preset order:\n%s", cmd, help)
		}
	}
}

func TestHook_NoHome(t *testing.T) {
	r := runEnv(t, opts{noHome: true}, "hook", "ls")
	if r.exit != 1 || !strings.Contains(r.stderr, "$HOME") {
		t.Errorf("exit %d, stderr %q", r.exit, r.stderr)
	}
}

func TestContextCommand_AddLsRm(t *testing.T) {
	home := t.TempDir()
	o := opts{home: home}
	r := runEnv(t, o, "context", "add", "hexokit", "--", "xk", "gig-context")
	path := hookFilePath(home, "hexokit")
	if r.exit != 0 || r.stderr != "" || !strings.Contains(r.stdout, path) {
		t.Fatalf("context add: exit %d, stdout %q, stderr %q", r.exit, r.stdout, r.stderr)
	}
	if !exists(path) {
		t.Fatalf("expected %s to exist", path)
	}

	r = runEnv(t, o, "context", "ls", "--json")
	if r.exit != 0 {
		t.Fatalf("context ls --json: exit %d, stderr %q", r.exit, r.stderr)
	}
	var env roleEnvelope
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatal(err)
	}
	var list []hookEntry
	if err := json.Unmarshal(env.Result, &list); err != nil {
		t.Fatal(err)
	}
	want := []hookEntry{{"hexokit", []string{"xk", "gig-context"}, path}}
	if !reflect.DeepEqual(list, want) {
		t.Errorf("context ls = %+v, want %+v", list, want)
	}

	r = runEnv(t, o, "context", "rm", "hexokit")
	if r.exit != 0 || exists(path) {
		t.Fatalf("context rm: exit %d, stderr %q, still exists=%v", r.exit, r.stderr, exists(path))
	}
}

func TestContextCommand_LegacyFallbackAndMigration(t *testing.T) {
	h := newHookFixture(t)
	script := h.script("legacy", `printf '{"preset":"codex","source":"from legacy"}\n'`)
	legacyPath := writeFile(t, legacyHookFilePath(h.home, "legacy"), "argv: ["+script+"]\n")

	// Loaded by `gig context ls`, `gig hook ls`, and `gig who`.
	for _, cmd := range []string{"context", "hook"} {
		r := runEnv(t, h.opts(), cmd, "ls", "--json")
		if r.exit != 0 {
			t.Fatalf("%s ls: exit %d, stderr %q", cmd, r.exit, r.stderr)
		}
		var env roleEnvelope
		if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
			t.Fatal(err)
		}
		var list []hookEntry
		if err := json.Unmarshal(env.Result, &list); err != nil {
			t.Fatal(err)
		}
		if len(list) != 1 || list[0].Name != "legacy" || list[0].Path != legacyPath {
			t.Errorf("%s ls = %+v, want legacy at %s", cmd, list, legacyPath)
		}
	}
	whoEnv, _ := h.who()
	if whoEnv.Result.Preset != "codex" {
		t.Errorf("gig who with legacy hooks.d file: preset = %q, want codex", whoEnv.Result.Preset)
	}

	// Re-adding migrates to context.d/ and deletes legacy hooks.d/ copy.
	r := runEnv(t, h.opts(), "context", "add", "legacy", "--", script, "--migrated")
	if r.exit != 0 {
		t.Fatalf("context add migrate: exit %d, stderr %q", r.exit, r.stderr)
	}
	if exists(legacyPath) {
		t.Errorf("legacy %s still exists after gig context add", legacyPath)
	}
	ctxPath := hookFilePath(h.home, "legacy")
	if !exists(ctxPath) {
		t.Errorf("migrated %s does not exist", ctxPath)
	}

	// Removing a hook present only in legacy hooks.d/ succeeds.
	legacyOnly := writeFile(t, legacyHookFilePath(h.home, "oldonly"), "argv: [/bin/true]\n")
	if r := runEnv(t, h.opts(), "context", "rm", "oldonly"); r.exit != 0 || exists(legacyOnly) {
		t.Fatalf("context rm legacy-only: exit %d, stderr %q, still exists=%v", r.exit, r.stderr, exists(legacyOnly))
	}
}

func TestContextCommand_HiddenHookAlias(t *testing.T) {
	help := run(t, "--help")
	if help.exit != 0 {
		t.Fatalf("--help exit %d", help.exit)
	}
	if !regexp.MustCompile(`(?m)^  context\b`).MatchString(help.stdout) {
		t.Errorf("gig --help missing visible `context` command:\n%s", help.stdout)
	}
	if regexp.MustCompile(`(?m)^  hook\b`).MatchString(help.stdout) {
		t.Errorf("gig --help must hide `hook` alias:\n%s", help.stdout)
	}
}
