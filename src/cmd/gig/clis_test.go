package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// cliEntry is one element of `gig clis --json` result.
type cliEntry struct {
	Name        string         `json:"name"`
	Source      string         `json:"source"`
	Path        string         `json:"path"`
	Description string         `json:"description"`
	Extends     string         `json:"extends"`
	Can         map[string]any `json:"can"`
	Installed   *bool          `json:"installed"`
}

type clisEnvelope struct {
	Schema   int        `json:"schema"`
	Result   []cliEntry `json:"result"`
	Warnings []string   `json:"warnings"`
}

// clisJSON runs `gig clis --json`, requires exit 0 and returns the parsed
// envelope plus the raw result.
func clisJSON(t *testing.T, o opts) (clisEnvelope, result) {
	t.Helper()
	r := runEnv(t, o, "clis", "--json")
	if r.exit != 0 {
		t.Fatalf("gig clis --json: exit %d, stderr %q", r.exit, r.stderr)
	}
	var env clisEnvelope
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, r.stdout)
	}
	if env.Schema != 1 {
		t.Errorf("schema = %d, want 1", env.Schema)
	}
	return env, r
}

func names(entries []cliEntry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name)
	}
	return out
}

func find(entries []cliEntry, name string) *cliEntry {
	for i := range entries {
		if entries[i].Name == name {
			return &entries[i]
		}
	}
	return nil
}

// --- config root (R1) ---

func TestConfigRoot_XDGConfigHomeIsNotHonored(t *testing.T) {
	home, xdg := t.TempDir(), t.TempDir()
	mkdir(t, filepath.Join(xdg, "gig", "clis"))
	if err := os.WriteFile(filepath.Join(xdg, "gig", "clis", "zzz.yaml"), []byte("description: z\nstart: [zzz]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeCLI(t, home, "yyy", "description: y\nstart: [yyy]\n")

	env, _ := clisJSON(t, opts{home: home, env: []string{"XDG_CONFIG_HOME=" + xdg}})
	if find(env.Result, "zzz") != nil {
		t.Error("a definition under $XDG_CONFIG_HOME was read; the root is fixed at $HOME/.config/gig")
	}
	if y := find(env.Result, "yyy"); y == nil || y.Source != "user" {
		t.Errorf("yyy = %+v, want a user definition from $HOME/.config/gig", y)
	}
}

func TestConfigRoot_UnsetHomeIsAnActionableError(t *testing.T) {
	for _, args := range [][]string{{"who"}, {"clis"}, {"clis", "show", "claude"}} {
		for _, o := range []opts{{noHome: true}, {env: []string{"HOME="}}} {
			r := runEnv(t, o, args...)
			if r.exit != 1 || r.stdout != "" {
				t.Errorf("gig %v: exit %d, stdout %q; want exit 1 and no stdout", args, r.exit, r.stdout)
			}
			if !strings.Contains(r.stderr, "$HOME is not set") || !strings.Contains(r.stderr, ".config/gig") {
				t.Errorf("gig %v: stderr = %q; want it to name $HOME and ~/.config/gig", args, r.stderr)
			}
		}
	}
	r := runEnv(t, opts{noHome: true}, "who", "--json")
	code, msg := errorEnvelope(t, r)
	if r.exit != 1 || code != "operational" || !strings.Contains(msg, "$HOME") {
		t.Errorf("exit %d, code %q, message %q", r.exit, code, msg)
	}
}

// --- shipped set and overrides (R4, R5) ---

func TestClis_ListsShippedDefinitions(t *testing.T) {
	env, r := clisJSON(t, opts{})
	if got := names(env.Result); !reflect.DeepEqual(got, []string{"agy", "claude", "codex", "copilot", "kimi", "opencode", "pi"}) {
		t.Errorf("names = %v, want the seven shipped CLIs (sorted)", got)
	}
	descriptions := map[string]string{
		"agy": "agy (Gemini)", "claude": "Claude Code", "codex": "OpenAI Codex CLI",
		"copilot":  "GitHub Copilot CLI; uses its default model unless a preset names one",
		"kimi":     "Kimi CLI; uses your default_model unless a preset names a model",
		"opencode": "OpenCode; uses its default model unless a preset names one",
		"pi":       "pi coding agent; uses its default model unless a preset names one",
	}
	for _, e := range env.Result {
		if e.Source != "shipped" || e.Path != "" {
			t.Errorf("%s: source %q path %q, want shipped with no path", e.Name, e.Source, e.Path)
		}
		if e.Description != descriptions[e.Name] || e.Can == nil {
			t.Errorf("%s: description %q can %v", e.Name, e.Description, e.Can)
		}
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(r.stdout), &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["sources"]; ok {
		t.Error("list commands omit sources")
	}
	if string(raw["warnings"]) != "[]" {
		t.Errorf("warnings = %s, want []", raw["warnings"])
	}
}

// --- process facts on the shipped roster (GA Part 2) ---

type processView struct {
	Binary  string   `json:"binary"`
	Comm    []string `json:"comm"`
	Host    string   `json:"host"`
	Version []string `json:"version"`
}

func clisShowJSON(t *testing.T, o opts, name string) map[string]json.RawMessage {
	t.Helper()
	r := runEnv(t, o, "clis", "show", name, "--json")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("clis show %s --json: exit %d, stderr %q", name, r.exit, r.stderr)
	}
	var env struct{ Result map[string]json.RawMessage }
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, r.stdout)
	}
	return env.Result
}

func processOf(t *testing.T, result map[string]json.RawMessage) processView {
	t.Helper()
	raw, ok := result["process"]
	if !ok {
		t.Fatalf("result carries no process: %v", result)
	}
	var p processView
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatalf("process is not JSON: %v", err)
	}
	return p
}

func TestClisShow_Process(t *testing.T) {
	want := map[string]processView{
		"claude":   {Binary: "claude", Comm: []string{"claude", "claude-code"}, Version: []string{"claude", "--version"}},
		"codex":    {Binary: "codex", Comm: []string{"codex"}, Version: []string{"codex", "--version"}},
		"copilot":  {Binary: "copilot", Comm: []string{"copilot"}, Version: []string{"copilot", "--version"}},
		"kimi":     {Binary: "kimi", Comm: []string{"kimi", "kimi-code"}, Version: []string{"kimi", "--version"}},
		"opencode": {Binary: "opencode", Comm: []string{"opencode"}, Version: []string{"opencode", "--version"}},
		"pi":       {Binary: "pi", Comm: []string{"pi"}, Version: []string{"pi", "--version"}},
		"agy":      {Binary: "agy", Comm: []string{"agy", "antigravity"}, Version: []string{"agy", "--version"}},
	}
	for name, w := range want {
		t.Run(name, func(t *testing.T) {
			if got := processOf(t, clisShowJSON(t, opts{}, name)); !reflect.DeepEqual(got, w) {
				t.Errorf("process = %+v, want %+v", got, w)
			}
		})
	}
	human := runEnv(t, opts{}, "clis", "show", "claude")
	if human.exit != 0 || !strings.Contains(human.stdout, "process:") || !strings.Contains(human.stdout, "claude-code") {
		t.Errorf("human show lacks the process facts: %+v\n%s", human, human.stdout)
	}
}

func TestClis_ProcessUserOverrideAndInheritance(t *testing.T) {
	home := t.TempDir()
	// A same-named user file replaces the shipped definition wholesale.
	writeCLI(t, home, "claude", `description: my claude
start: [myclaude]
process: { binary: myclaude, comm: [myclaude, mc] }
`)
	// A child that sets process replaces it whole; one that does not inherits.
	writeCLI(t, home, "kid", "description: k\nextends: codex\nprocess: { binary: kidbin }\n")
	writeCLI(t, home, "grandkid", "description: g\nextends: kid\n")

	got := processOf(t, clisShowJSON(t, opts{home: home}, "claude"))
	if want := (processView{Binary: "myclaude", Comm: []string{"myclaude", "mc"}, Version: []string{"myclaude", "--version"}}); !reflect.DeepEqual(got, want) {
		t.Errorf("same-named override = %+v, want %+v", got, want)
	}
	got = processOf(t, clisShowJSON(t, opts{home: home}, "kid"))
	if want := (processView{Binary: "kidbin", Comm: []string{"kidbin"}, Version: []string{"kidbin", "--version"}}); !reflect.DeepEqual(got, want) {
		t.Errorf("extends override = %+v, want %+v (comm and version default from binary)", got, want)
	}
	if got := processOf(t, clisShowJSON(t, opts{home: home}, "grandkid")); !reflect.DeepEqual(got, processView{Binary: "kidbin", Comm: []string{"kidbin"}, Version: []string{"kidbin", "--version"}}) {
		t.Errorf("extends inheritance = %+v, want the parent's process", got)
	}
	// A child with no process inherits the shipped definition's.
	writeCLI(t, home, "plain-kid", "description: p\nextends: kimi\n")
	if got := processOf(t, clisShowJSON(t, opts{home: home}, "plain-kid")); !reflect.DeepEqual(got.Binary, "kimi") {
		t.Errorf("plain-kid process = %+v, want kimi's", got)
	}
}

func TestClis_InvalidProcessIsSkippedWithTheFieldNamed(t *testing.T) {
	cases := []struct{ name, process, wantInWarning string }{
		{"missing-binary", "process: { comm: [x] }", "process.binary"},
		{"binary-with-slash", "process: { binary: a/b }", "process.binary"},
		{"empty-comm", "process: { binary: x, comm: [''] }", "process.comm"},
		{"comm-with-slash", "process: { binary: x, comm: [a/b] }", "process.comm"},
		{"host-with-space", "process: { binary: x, host: 'a b' }", "process.host"},
		{"empty-host", "process: { binary: x, host: '' }", "process.host"},
		{"empty-version", "process: { binary: x, version: [] }", "process.version"},
		{"empty-version-first", "process: { binary: x, version: ['', --version] }", "process.version"},
		{"version-placeholder", "process: { binary: x, version: [x, '{model}'] }", "process.version"},
		{"unknown-key", "process: { binary: x, path: /x }", "clis.rawProcess"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			path := writeCLI(t, home, c.name, "description: x\nstart: [x]\n"+c.process+"\n")
			env, r := clisJSON(t, opts{home: home})
			if find(env.Result, c.name) != nil {
				t.Errorf("%s was listed although its process is invalid", c.name)
			}
			if !strings.Contains(r.stderr, "warning:") || !strings.Contains(r.stderr, path) || !strings.Contains(r.stderr, c.wantInWarning) {
				t.Errorf("stderr = %q, want a warning naming %s and %q", r.stderr, path, c.wantInWarning)
			}
		})
	}
}

// --- the one read: gig clis --json --full (GA Part 3) ---

type fullEnvelope struct {
	Schema   int                          `json:"schema"`
	Result   []map[string]json.RawMessage `json:"result"`
	Warnings []string                     `json:"warnings"`
}

func fullJSON(t *testing.T, o opts) fullEnvelope {
	t.Helper()
	r := runEnv(t, o, "clis", "--json", "--full")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("gig clis --json --full: exit %d, stderr %q", r.exit, r.stderr)
	}
	var env fullEnvelope
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, r.stdout)
	}
	if env.Schema != 1 {
		t.Errorf("schema = %d, want 1", env.Schema)
	}
	return env
}

func rowName(t *testing.T, row map[string]json.RawMessage) string {
	t.Helper()
	var name string
	if err := json.Unmarshal(row["name"], &name); err != nil {
		t.Fatalf("row has no name: %v", row)
	}
	return name
}

func jsonEmpty(raw json.RawMessage) bool {
	switch strings.Join(strings.Fields(string(raw)), "") {
	case "", "null", `""`, "[]", "{}":
		return true
	}
	return false
}

func TestClisFull_CarriesEveryShippedKey(t *testing.T) {
	shipped := filepath.Join("..", "..", "internal", "clis", "shipped")
	files, err := filepath.Glob(filepath.Join(shipped, "*.yaml"))
	if err != nil || len(files) != 7 {
		t.Fatalf("want seven shipped definitions, got %v (%v)", files, err)
	}
	env := fullJSON(t, opts{})
	rows := map[string]map[string]json.RawMessage{}
	var order []string
	for _, row := range env.Result {
		name := rowName(t, row)
		rows[name] = row
		order = append(order, name)
	}
	if want := []string{"agy", "claude", "codex", "copilot", "kimi", "opencode", "pi"}; !reflect.DeepEqual(order, want) {
		t.Errorf("order = %v, want %v", order, want)
	}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".yaml")
		row, ok := rows[name]
		if !ok {
			t.Errorf("%s has no --full row", name)
			continue
		}
		var keys map[string]any
		if err := yaml.Unmarshal([]byte(readFile(t, file)), &keys); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		for key := range keys {
			if jsonEmpty(row[key]) {
				t.Errorf("%s: --full row lacks a non-empty %q: %s", name, key, row[key])
			}
		}
	}
}

func TestClisFull_RowEqualsClisShowPlusInstalled(t *testing.T) {
	env := fullJSON(t, opts{})
	for _, row := range env.Result {
		name := rowName(t, row)
		show := clisShowJSON(t, opts{}, name)
		if !reflect.DeepEqual(anyMap(t, row), anyMap(t, show)) {
			t.Errorf("%s: --full row differs from clis show --json:\nfull %v\nshow %v", name, row, show)
		}
		if _, ok := show["installed"]; !ok {
			t.Errorf("%s: clis show --json does not carry installed", name)
		}
	}
}

func anyMap(t *testing.T, raw map[string]json.RawMessage) map[string]any {
	t.Helper()
	out := map[string]any{}
	for k, v := range raw {
		var vv any
		if err := json.Unmarshal(v, &vv); err != nil {
			t.Fatalf("%s: %v", k, err)
		}
		out[k] = vv
	}
	return out
}

func TestClisFull_RequiresJSON(t *testing.T) {
	r := runEnv(t, opts{}, "clis", "--full")
	if r.exit != 2 || r.stdout != "" || !strings.Contains(r.stderr, "--full requires --json") {
		t.Errorf("exit %d, stdout %q, stderr %q; want exit 2 and a --full requires --json message", r.exit, r.stdout, r.stderr)
	}
	r = runEnv(t, opts{}, "clis", "--full", "--json")
	if r.exit != 0 {
		t.Errorf("--full with --json: exit %d, stderr %q", r.exit, r.stderr)
	}
}

// The whole seven-row output stays byte-identical to the build captured at the
// change's merge base in testdata/clis-before.json (with gemini retired): adding
// definition keys must never reshape the list contract other tools parse.
func TestClis_ExistingRowsAreByteIdenticalToTheGolden(t *testing.T) {
	r := runEnv(t, opts{env: []string{"PATH=" + t.TempDir()}}, "clis", "--json")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	before := readFile(t, filepath.Join("testdata", "clis-before.json"))
	if r.stdout != before {
		t.Errorf("gig clis --json changed:\nafter  %s\nbefore %s", r.stdout, before)
	}
	var env struct{ Result []struct{ Name string } }
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatal(err)
	}
	if len(env.Result) != 7 {
		t.Errorf("rows = %d, want the seven shipped CLIs", len(env.Result))
	}
}

func TestClis_ShippedYAMLKeepsProvenance(t *testing.T) {
	for name, tc := range map[string]struct {
		facts []string
		fab   bool
	}{
		"agy":      {[]string{"agy 1.5.28"}, true},
		"claude":   {[]string{"claude 2.1.332"}, true},
		"codex":    {[]string{"codex-cli 0.174.0"}, true},
		"copilot":  {[]string{"1.0.121"}, false},
		"kimi":     {[]string{"kimi 2.9.0", "ships no model", "default_model"}, true},
		"opencode": {[]string{"2.4.4"}, false},
		"pi":       {[]string{"pi 1.9.0", "pi --help"}, false},
	} {
		content := readFile(t, filepath.Join("..", "..", "internal", "clis", "shipped", name+".yaml"))
		var comments []string
		for _, line := range strings.Split(content, "\n") {
			if !strings.HasPrefix(line, "#") {
				break
			}
			comments = append(comments, line)
		}
		if tc.fab {
			tc.facts = append(tc.facts, "fab 2.31.1 defaults.yaml (clis."+name+")")
		}
		for _, fact := range tc.facts {
			if !strings.Contains(strings.Join(comments, " "), fact) {
				t.Errorf("%s leading comments lack %q", name, fact)
			}
		}
	}
}

func TestClis_JSONInstalledAndExistingFields(t *testing.T) {
	f := newFake(t)
	f.agent("claude")
	path := writeCLI(t, f.home, "moonshot", moonshotDef)
	env, r := clisJSON(t, f.opts("PATH="+f.bin))
	if r.stderr != "" {
		t.Errorf("stderr = %q", r.stderr)
	}
	for _, e := range env.Result {
		want := e.Name == "claude" || e.Name == "moonshot"
		if e.Installed == nil || *e.Installed != want {
			t.Errorf("%s: want installed: %t, got %s", e.Name, want, r.stdout)
		}
	}
	user := find(env.Result, "moonshot")
	claude := find(env.Result, "claude")
	if user == nil || claude == nil || user.Source != "user" || user.Path != path ||
		user.Description != "Claude Code against Moonshot" || user.Extends != "claude" ||
		!reflect.DeepEqual(user.Can, claude.Can) {
		t.Errorf("user definition lost existing fields: %+v", user)
	}
}

func TestClis_InstalledUsesDefinitionWithoutRunningHooks(t *testing.T) {
	f := newFake(t)
	h := newHookFixture(t)
	h.home = f.home
	cwd := filepath.Join(f.dir, "sample")
	mkdir(t, cwd)
	f.agent("agent-sample")
	f.agent("agent-session-native-low")
	f.agent("agent-fallback")
	writeCLI(t, f.home, "directory", "start: ['agent-{dir}']\n")
	writeCLI(t, f.home, "preset-model", `start: ['agent-{role}-{model}-{effort}']
roles:
  session: {model: native, effort: low}
  worker: {model: another, effort: high}
`)
	writeCLI(t, f.home, "empty-model", "start: ['agent-{model}', agent-fallback]\n")
	writePreset(t, f.home, "mine", "roles: {session: {cli: preset-model, model: from-hook, effort: high}}\n")
	h.answering("context", `{"preset":"mine"}`)
	o := h.opts("PATH="+f.bin+":/usr/bin:/bin", "GIG_FAKE_REC="+f.rec)
	o.dir = cwd
	env, r := clisJSON(t, o)
	if r.stderr != "" {
		t.Errorf("clis stderr = %q", r.stderr)
	}
	if h.ran("context") {
		t.Error("clis started a context hook")
	}
	for _, name := range []string{"directory", "preset-model", "empty-model"} {
		entry := find(env.Result, name)
		if entry == nil || entry.Installed == nil || !*entry.Installed {
			t.Errorf("%s: want installed: true, got %+v", name, entry)
		}
	}
}

func TestClis_InstalledUsesTheExecutableThatSurvivesSubstitution(t *testing.T) {
	f := doctorAgents(t)
	o := f.opts("PATH=" + f.bin + ":/usr/bin:/bin")
	o.dir = filepath.Join(f.dir, "sample")
	mkdir(t, o.dir)
	for _, tc := range []struct{ name, yaml, binary string }{
		{"fallback-dir", "start: ['{model}', 'agent-{dir}']\n", "agent-sample"},
		{"fallback-flag", "start: ['-optional', '{model}', actual]\n", "actual"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeCLI(t, f.home, tc.name, tc.yaml)
			f.agent(tc.binary)
			decision, _ := whoJSON(t, o, "session", "--cli", tc.name)
			if !reflect.DeepEqual(decision.Result.Command.Start, []string{tc.binary}) {
				t.Fatalf("resolved start = %q, want [%q]", decision.Result.Command.Start, tc.binary)
			}
			if r := runEnv(t, o, "start", "--cli", tc.name); r != (result{stdout: "out", stderr: "err"}) {
				t.Fatalf("launch = %+v", r)
			}
			env, _ := clisJSON(t, o)
			entry := find(env.Result, tc.name)
			if entry == nil || entry.Installed == nil || !*entry.Installed {
				t.Errorf("%s: want installed: true after successful launch, got %+v", tc.name, entry)
			}
			requireDoctorCheck(t, doctorJSON(t, o, 0), "cli:"+tc.name, "ok", tc.binary)
		})
	}
}

func TestClis_ListFromRemovedWorkingDirectory(t *testing.T) {
	f := doctorAgents(t)
	o := f.opts("PATH=" + f.bin + ":/usr/bin:/bin")
	human := runFromRemovedWorkingDirectory(t, o, "clis")
	if human.exit != 0 || human.stderr != "" || !strings.Contains(human.stdout, "INSTALLED") {
		t.Errorf("human clis from removed cwd = %+v", human)
	}
	checkJSON := func(wantCount int) {
		t.Helper()
		r := runFromRemovedWorkingDirectory(t, o, "clis", "--json")
		var env clisEnvelope
		if r.exit != 0 || r.stderr != "" || json.Unmarshal([]byte(r.stdout), &env) != nil || len(env.Result) != wantCount {
			t.Errorf("clis --json from removed cwd = %+v, want %d definitions", r, wantCount)
			return
		}
		for _, entry := range env.Result {
			want := entry.Name != "needs-dir"
			if entry.Installed == nil || *entry.Installed != want {
				t.Errorf("%s: want installed: %t from removed cwd, got %s", entry.Name, want, r.stdout)
			}
		}
	}
	checkJSON(7)
	writeCLI(t, f.home, "needs-dir", "start: ['agent-{dir}']\n")
	writeCLI(t, f.home, "drops-dir", "start: ['agent-{dir}-{model}', actual]\n")
	writeCLI(t, f.home, "session-only", "start: ['agent-{role}']\n")
	writeCLI(t, f.home, "bare-flag", "start: ['-optional', '{model}', actual]\n")
	f.agent("agent-session")
	f.agent("actual")
	checkJSON(11)
}

func TestClis_UserFileOverridesShippedAndAdds(t *testing.T) {
	home := t.TempDir()
	path := writeCLI(t, home, "codex", `description: my codex
start: [mycodex, --go, "{model}"]
roles:
  worker: { model: mine }
`)
	writeCLI(t, home, "extra", "description: an added one\nstart: [extra]\n")

	env, _ := clisJSON(t, opts{home: home})
	if got := names(env.Result); !reflect.DeepEqual(got, []string{"agy", "claude", "codex", "copilot", "extra", "kimi", "opencode", "pi"}) {
		t.Errorf("names = %v", got)
	}
	codex := find(env.Result, "codex")
	if codex.Source != "user" || codex.Path != path || codex.Description != "my codex" {
		t.Errorf("codex = %+v, want source user, path %s", codex, path)
	}
	if find(env.Result, "extra").Source != "user" || find(env.Result, "claude").Source != "shipped" {
		t.Errorf("sources wrong: %+v", env.Result)
	}

	who, _ := whoJSON(t, opts{home: home}, "worker", "--cli", "codex")
	if want := []string{"mycodex", "--go", "mine"}; !reflect.DeepEqual(who.Result.Command.Start, want) {
		t.Errorf("start = %v, want %v (wholesale override, no merge with shipped)", who.Result.Command.Start, want)
	}
	// Wholesale: the shipped review entry is gone, so review falls back to the user's worker entry.
	rev, _ := whoJSON(t, opts{home: home}, "review", "--cli", "codex")
	if rev.Result.Model != "mine" || rev.Result.Effort != "" {
		t.Errorf("review = %s/%s, want mine/empty", rev.Result.Model, rev.Result.Effort)
	}
}

func TestClis_InvalidUserFileFailsOpen(t *testing.T) {
	home := t.TempDir()
	path := writeCLI(t, home, "codex", "description: broken\nstart: [codex]\nprompt: carrier-pigeon\n")

	env, r := clisJSON(t, opts{home: home})
	if c := find(env.Result, "codex"); c == nil || c.Source != "shipped" {
		t.Errorf("codex = %+v, want the shipped definition to stay in effect", c)
	}
	if !strings.Contains(r.stderr, "warning:") || !strings.Contains(r.stderr, path) || !strings.Contains(r.stderr, "prompt") {
		t.Errorf("stderr = %q, want a warning naming %s and the prompt problem", r.stderr, path)
	}
	if len(env.Warnings) != 1 || !strings.Contains(env.Warnings[0], path) {
		t.Errorf("warnings = %v", env.Warnings)
	}
	// who still resolves with the shipped definition.
	who, _ := whoJSON(t, opts{home: home}, "worker", "--cli", "codex")
	if who.Result.Model != "gpt-6.3-astra" {
		t.Errorf("model = %q, want the shipped codex's gpt-6.3-astra", who.Result.Model)
	}
}

func TestClis_OnlyInvalidDefinitionIsUnknownAndNamesTheFile(t *testing.T) {
	home := t.TempDir()
	path := writeCLI(t, home, "broken", "description: broken\nstart: [broken, \"{tier}\"]\n")
	r := runEnv(t, opts{home: home}, "who", "--cli", "broken")
	if r.exit != 1 || r.stdout != "" {
		t.Fatalf("exit %d, stdout %q", r.exit, r.stdout)
	}
	if !strings.Contains(r.stderr, `unknown CLI "broken"`) || !strings.Contains(r.stderr, path) {
		t.Errorf("stderr = %q, want unknown CLI naming %s", r.stderr, path)
	}
}

// --- validation (R2, R3) ---

func TestClis_ValidationRefusesBadFiles(t *testing.T) {
	cases := []struct {
		name, file, body, wantInWarning string
	}{
		{"unknown-placeholder", "tier", "description: t\nstart: [tier, \"{tier}\"]\n", "{tier}"},
		{"unknown-placeholder-in-run", "tierrun", "description: t\nstart: [t]\nrun: [t, \"--x={nope}\"]\n", "{nope}"},
		{"literal-env", "lit", "description: l\nstart: [l]\nenv: { API_KEY: sk-secret-literal }\n", "API_KEY"},
		{"bad-prompt", "pigeon", "description: p\nstart: [p]\nprompt: carrier-pigeon\n", "prompt"},
		{"unknown-key", "typo", "description: t\nstrat: [t]\nstart: [t]\n", "strat"},
		{"empty-start", "nostart", "description: n\nstart: []\n", "start"},
		{"missing-start", "missing", "description: n\n", "start"},
		{"bad-name", "bad name", "description: n\nstart: [n]\n", "bad name"},
		{"not-yaml", "garbage", ":\n  - [unterminated\n", "garbage"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			path := writeCLI(t, home, c.file, c.body)
			env, r := clisJSON(t, opts{home: home})
			if got := names(env.Result); !reflect.DeepEqual(got, []string{"agy", "claude", "codex", "copilot", "kimi", "opencode", "pi"}) {
				t.Errorf("names = %v, the invalid file must be skipped", got)
			}
			if !strings.Contains(r.stderr, "warning:") || !strings.Contains(r.stderr, path) || !strings.Contains(r.stderr, c.wantInWarning) {
				t.Errorf("stderr = %q, want a warning naming %s and %q", r.stderr, path, c.wantInWarning)
			}
			if len(env.Warnings) != 1 {
				t.Errorf("warnings = %v, want exactly the skipped file", env.Warnings)
			}
			if strings.Contains(r.stderr+r.stdout, "sk-secret-literal") {
				t.Error("a literal env value must never be echoed")
			}
		})
	}
}

func TestClis_AcceptsNameBoundariesAndIgnoresOtherFiles(t *testing.T) {
	home := t.TempDir()
	long := strings.Repeat("a", 64)
	writeCLI(t, home, long, "description: l\nstart: [l]\n")
	writeCLI(t, home, "_under-score_9", "description: u\nstart: [u]\n")
	writeCLI(t, home, strings.Repeat("a", 65), "description: too long\nstart: [l]\n")
	if err := os.WriteFile(filepath.Join(home, ".config", "gig", "clis", "notes.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	env, r := clisJSON(t, opts{home: home})
	if find(env.Result, long) == nil || find(env.Result, "_under-score_9") == nil {
		t.Errorf("valid boundary names missing: %v", names(env.Result))
	}
	if find(env.Result, strings.Repeat("a", 65)) != nil {
		t.Error("a 65-character name must be refused")
	}
	if strings.Contains(r.stderr, "notes.txt") {
		t.Errorf("non-yaml files are ignored silently, stderr = %q", r.stderr)
	}
}

// --- placeholders (R7) ---

func TestWho_DirAndRoleSubstitute(t *testing.T) {
	home := t.TempDir()
	writeCLI(t, home, "echoer", "description: e\nstart: [echo, \"{dir}\", \"--role={role}\"]\nrun: [echo, \"{role}\"]\n")
	proj := filepath.Join(t.TempDir(), "proj")
	mkdir(t, proj)
	env, _ := whoJSON(t, opts{home: home, dir: proj}, "worker", "--cli", "echoer")
	if want := []string{"echo", "proj", "--role=worker"}; !reflect.DeepEqual(env.Result.Command.Start, want) {
		t.Errorf("start = %v, want %v", env.Result.Command.Start, want)
	}
	if want := []string{"echo", "worker"}; !reflect.DeepEqual(env.Result.Command.Run, want) {
		t.Errorf("run = %v, want %v", env.Result.Command.Run, want)
	}
	// An unregistered role substitutes its own name, not "worker".
	env, _ = whoJSON(t, opts{home: home, dir: proj}, "foo", "--cli", "echoer")
	if want := []string{"echo", "proj", "--role=foo"}; !reflect.DeepEqual(env.Result.Command.Start, want) {
		t.Errorf("start = %v, want %v", env.Result.Command.Start, want)
	}
}

func TestWho_EmptyPlaceholderDropsArgAndItsBareFlag(t *testing.T) {
	home := t.TempDir()
	writeCLI(t, home, "dropper", `description: drop rules
start: [d, --verbose, --model, "{model}", --effort, "{effort}", "--tag={effort}", "-c", "x={effort}", -n, "{dir}"]
roles:
  worker: { model: m }
`)
	proj := filepath.Join(t.TempDir(), "proj")
	mkdir(t, proj)
	env, _ := whoJSON(t, opts{home: home, dir: proj}, "worker", "--cli", "dropper")
	// --effort/{effort} both go, --tag={effort} goes alone (the argument before it
	// is not a bare flag), -c and x={effort} both go; --verbose is not directly
	// before an empty-placeholder argument, so it stays.
	want := []string{"d", "--verbose", "--model", "m", "-n", "proj"}
	if !reflect.DeepEqual(env.Result.Command.Start, want) {
		t.Errorf("start = %v\nwant    %v", env.Result.Command.Start, want)
	}
}

func TestWho_EmptyDropKeepsAFlagThatHasItsOwnPlaceholder(t *testing.T) {
	home := t.TempDir()
	writeCLI(t, home, "keeper", `description: keep
start: [k, "--name={dir}", "{effort}"]
`)
	proj := filepath.Join(t.TempDir(), "proj")
	mkdir(t, proj)
	env, _ := whoJSON(t, opts{home: home, dir: proj}, "worker", "--cli", "keeper")
	if want := []string{"k", "--name=proj"}; !reflect.DeepEqual(env.Result.Command.Start, want) {
		t.Errorf("start = %v, want %v", env.Result.Command.Start, want)
	}
}

// --- extends and env (R6) ---

const moonshotDef = `description: Claude Code against Moonshot
extends: claude
env: { ANTHROPIC_API_KEY: "$MOONSHOT_API_KEY" }
roles:
  worker: { model: kimi-k3 }
`

func TestWho_ExtendsAndEnvEndToEnd(t *testing.T) {
	home := t.TempDir()
	writeCLI(t, home, "claude-moonshot", moonshotDef)
	// A set variable's value must never appear anywhere in the output.
	o := opts{home: home, env: []string{"MOONSHOT_API_KEY=sk-super-secret"}}

	env, r := whoJSON(t, o, "worker", "--cli", "claude-moonshot")
	got := env.Result
	if got.CLI != "claude-moonshot" || got.Model != "kimi-k3" || got.Effort != "high" {
		t.Errorf("got %s/%s/%s, want claude-moonshot/kimi-k3/high (effort from claude's worker entry)", got.CLI, got.Model, got.Effort)
	}
	if got.Command.Start[0] != "claude" || !contains(got.Command.Start, "kimi-k3") || !contains(got.Command.Start, "bypassPermissions") {
		t.Errorf("start = %v, want claude's argv with kimi-k3", got.Command.Start)
	}
	if !reflect.DeepEqual(got.Env, map[string]string{"ANTHROPIC_API_KEY": "$MOONSHOT_API_KEY"}) {
		t.Errorf("env = %v, want the reference verbatim", got.Env)
	}
	if strings.Contains(r.stdout+r.stderr, "sk-super-secret") {
		t.Error("an environment value leaked into gig's output")
	}
	if !got.Can.Native {
		t.Error("can.native should be inherited from claude")
	}

	// session still resolves claude's own entry, merged per role.
	sess, _ := whoJSON(t, o, "session", "--cli", "claude-moonshot")
	if sess.Result.Model != "opus" || sess.Result.Effort != "high" {
		t.Errorf("session = %s/%s, want opus/high", sess.Result.Model, sess.Result.Effort)
	}

	// The human form also prints the reference, not the value.
	h := runEnv(t, o, "who", "worker", "--cli", "claude-moonshot")
	if strings.Contains(h.stdout+h.stderr, "sk-super-secret") {
		t.Error("human output leaked an environment value")
	}
}

func TestWho_ExtendsReplacesListsWhole(t *testing.T) {
	home := t.TempDir()
	writeCLI(t, home, "slim", `description: own argv
extends: codex
start: [slim, "{model}"]
`)
	env, _ := whoJSON(t, opts{home: home}, "review", "--cli", "slim")
	if want := []string{"slim", "gpt-5.6-sol"}; !reflect.DeepEqual(env.Result.Command.Start, want) {
		t.Errorf("start = %v, want %v (lists are replaced, not concatenated)", env.Result.Command.Start, want)
	}
	if env.Result.Command.Run == nil || env.Result.Command.Run[1] != "exec" {
		t.Errorf("run = %v, want codex's run inherited", env.Result.Command.Run)
	}
	if env.Result.SkillPrefix != "$" || env.Result.Effort != "xhigh" {
		t.Errorf("skill_prefix %q effort %q, want $ and xhigh inherited", env.Result.SkillPrefix, env.Result.Effort)
	}
}

func TestClis_ExtendsCycleIsRefused(t *testing.T) {
	home := t.TempDir()
	pa := writeCLI(t, home, "cyc-a", "description: a\nextends: cyc-b\nstart: [a]\n")
	pb := writeCLI(t, home, "cyc-b", "description: b\nextends: cyc-a\nstart: [b]\n")
	env, r := clisJSON(t, opts{home: home})
	if find(env.Result, "cyc-a") != nil || find(env.Result, "cyc-b") != nil {
		t.Errorf("cycle members must be refused: %v", names(env.Result))
	}
	if !strings.Contains(r.stderr, pa) || !strings.Contains(r.stderr, pb) || !strings.Contains(strings.ToLower(r.stderr), "cycle") {
		t.Errorf("stderr = %q, want warnings naming both files and a cycle", r.stderr)
	}
	// Self-extension is the shortest cycle.
	writeCLI(t, home, "selfie", "description: s\nextends: selfie\nstart: [s]\n")
	if env, _ = clisJSON(t, opts{home: home}); find(env.Result, "selfie") != nil {
		t.Error("a definition extending itself must be refused")
	}
}

func TestClis_ExtendsChainLimit(t *testing.T) {
	// Five definitions in a chain (c1 -> c2 -> c3 -> c4 -> claude) work; a sixth does not.
	home := t.TempDir()
	writeCLI(t, home, "c4", "description: c4\nextends: claude\n")
	writeCLI(t, home, "c3", "description: c3\nextends: c4\n")
	writeCLI(t, home, "c2", "description: c2\nextends: c3\n")
	writeCLI(t, home, "c1", "description: c1\nextends: c2\n")
	env, _ := clisJSON(t, opts{home: home})
	if find(env.Result, "c1") == nil {
		t.Errorf("a chain of five must work: %v", names(env.Result))
	}
	who, _ := whoJSON(t, opts{home: home}, "worker", "--cli", "c1")
	if who.Result.Model != "sonnet" {
		t.Errorf("model = %q, want sonnet through the chain", who.Result.Model)
	}

	writeCLI(t, home, "c0", "description: c0\nextends: c1\n")
	env, r := clisJSON(t, opts{home: home})
	if find(env.Result, "c0") != nil {
		t.Error("a chain of six must be refused")
	}
	if !strings.Contains(r.stderr, "c0") {
		t.Errorf("stderr = %q, want a warning naming c0", r.stderr)
	}
}

func TestClis_ExtendsUnknownParentIsRefused(t *testing.T) {
	home := t.TempDir()
	writeCLI(t, home, "orphan", "description: o\nextends: nonesuch\n")
	env, r := clisJSON(t, opts{home: home})
	if find(env.Result, "orphan") != nil || !strings.Contains(r.stderr, "nonesuch") {
		t.Errorf("names = %v, stderr = %q", names(env.Result), r.stderr)
	}
}

func TestClis_ListsExtendsAndUserSource(t *testing.T) {
	home := t.TempDir()
	path := writeCLI(t, home, "claude-moonshot", moonshotDef)
	env, _ := clisJSON(t, opts{home: home})
	m := find(env.Result, "claude-moonshot")
	if m == nil || m.Source != "user" || m.Path != path || m.Extends != "claude" {
		t.Errorf("entry = %+v", m)
	}
}

// --- gig clis (human) and gig clis show (R13) ---

func TestClis_HumanColumns(t *testing.T) {
	f := newFake(t)
	f.agent("claude")
	writeCLI(t, f.home, "mine", "description: my own\nstart: [mine]\n")
	r := runEnv(t, f.opts("PATH="+f.bin), "clis")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	lines := strings.Split(strings.TrimRight(r.stdout, "\n"), "\n")
	if len(lines) != 9 {
		t.Fatalf("want a header plus 8 CLIs, got %d lines:\n%s", len(lines), r.stdout)
	}
	if !reflect.DeepEqual(strings.Fields(lines[0]), []string{"NAME", "SOURCE", "INSTALLED", "DESCRIPTION"}) {
		t.Fatalf("header = %q, want NAME SOURCE INSTALLED DESCRIPTION", lines[0])
	}
	srcCol, descCol := strings.Index(lines[0], "SOURCE"), strings.Index(lines[0], "DESCRIPTION")
	var order []string
	for _, l := range lines[1:] {
		fields := strings.Fields(l)
		order = append(order, fields[0])
		want := "no"
		if fields[0] == "claude" {
			want = "yes"
		}
		if fields[2] != want {
			t.Errorf("row %q: want %q in INSTALLED", l, want)
		}
		if len(l) <= descCol || l[srcCol-1] != ' ' || l[descCol-1] != ' ' || l[srcCol] == ' ' || l[descCol] == ' ' {
			t.Errorf("columns not aligned with the header: %q", l)
		}
	}
	if !reflect.DeepEqual(order, []string{"agy", "claude", "codex", "copilot", "kimi", "mine", "opencode", "pi"}) {
		t.Errorf("order = %v, want sorted by name", order)
	}
	if !strings.Contains(lines[6], "user") || !strings.Contains(lines[6], "my own") || !strings.Contains(lines[1], "shipped") {
		t.Errorf("sources/descriptions missing:\n%s", r.stdout)
	}
}

func TestClisShow_JSONShape(t *testing.T) {
	r := runEnv(t, opts{}, "clis", "show", "codex", "--json")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	var env struct {
		Schema   int `json:"schema"`
		Result   map[string]json.RawMessage
		Sources  json.RawMessage
		Warnings []string
	}
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatal(err)
	}
	if env.Schema != 1 || env.Sources != nil {
		t.Errorf("schema %d sources %s", env.Schema, env.Sources)
	}
	for _, key := range []string{"name", "source", "description", "start", "run", "prompt", "roles", "can", "env", "skill_prefix", "process", "installed"} {
		if _, ok := env.Result[key]; !ok {
			t.Errorf("result lacks %q: %s", key, r.stdout)
		}
	}
	var start []string
	if err := json.Unmarshal(env.Result["start"], &start); err != nil {
		t.Fatal(err)
	}
	if !contains(start, "{model}") || !contains(start, "model_reasoning_effort={effort}") {
		t.Errorf("start = %v, placeholders must stay unsubstituted", start)
	}
	var src string
	_ = json.Unmarshal(env.Result["source"], &src)
	if src != "shipped" {
		t.Errorf("source = %q", src)
	}
	if _, ok := env.Result["path"]; ok {
		t.Error("shipped definitions carry no path")
	}
}

func TestClisShow_HumanForm(t *testing.T) {
	r := runEnv(t, opts{}, "clis", "show", "kimi")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if first := strings.SplitN(r.stdout, "\n", 2)[0]; first != "# kimi (shipped)" {
		t.Errorf("first line = %q", first)
	}
	for _, want := range []string{"start:", "- '{approval}'", "approval:", "- --auto", "prompt: flag:-p", "{model}", "skill_prefix:"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, r.stdout)
		}
	}

	home := t.TempDir()
	path := writeCLI(t, home, "claude-moonshot", moonshotDef)
	r = runEnv(t, opts{home: home}, "clis", "show", "claude-moonshot")
	if first := strings.SplitN(r.stdout, "\n", 2)[0]; first != fmt.Sprintf("# claude-moonshot (user: %s)", path) {
		t.Errorf("first line = %q", first)
	}
	// Flattened through extends: claude's argv and role entries appear, plus the env reference.
	for _, want := range []string{"bypassPermissions", "kimi-k3", "opus", "ANTHROPIC_API_KEY", "$MOONSHOT_API_KEY"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("flattened show lacks %q:\n%s", want, r.stdout)
		}
	}
}

func TestClisShow_ExtendsAndPathInJSON(t *testing.T) {
	home := t.TempDir()
	path := writeCLI(t, home, "claude-moonshot", moonshotDef)
	r := runEnv(t, opts{home: home}, "clis", "show", "claude-moonshot", "--json")
	var env struct {
		Result struct {
			Name    string            `json:"name"`
			Source  string            `json:"source"`
			Path    string            `json:"path"`
			Extends string            `json:"extends"`
			Start   []string          `json:"start"`
			Env     map[string]string `json:"env"`
			Roles   map[string]struct {
				Model string `json:"model"`
			} `json:"roles"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatalf("%v\n%s", err, r.stdout)
	}
	got := env.Result
	if got.Name != "claude-moonshot" || got.Source != "user" || got.Path != path || got.Extends != "claude" {
		t.Errorf("result = %+v", got)
	}
	if got.Roles["worker"].Model != "kimi-k3" || got.Roles["session"].Model != "opus" {
		t.Errorf("roles = %+v, want worker kimi-k3 and session opus merged in", got.Roles)
	}
	if got.Env["ANTHROPIC_API_KEY"] != "$MOONSHOT_API_KEY" || len(got.Start) == 0 || got.Start[0] != "claude" {
		t.Errorf("env %v start %v", got.Env, got.Start)
	}
}

func TestClisShow_Errors(t *testing.T) {
	r := runEnv(t, opts{}, "clis", "show", "nope")
	if r.exit != 1 || r.stdout != "" || !strings.Contains(r.stderr, `unknown CLI "nope"`) {
		t.Errorf("unknown: exit %d, stdout %q, stderr %q", r.exit, r.stdout, r.stderr)
	}
	r = runEnv(t, opts{}, "clis", "show", "nope", "--json")
	if code, _ := errorEnvelope(t, r); r.exit != 1 || code != "operational" {
		t.Errorf("unknown --json: exit %d, code %q", r.exit, code)
	}
	for _, args := range [][]string{{"clis", "show"}, {"clis", "show", "a", "b"}} {
		r = runEnv(t, opts{}, args...)
		if r.exit != 2 || r.stdout != "" || r.stderr == "" {
			t.Errorf("gig %v: exit %d, stdout %q, stderr %q; want exit 2", args, r.exit, r.stdout, r.stderr)
		}
		r = runEnv(t, opts{}, append(args, "--json")...)
		if code, _ := errorEnvelope(t, r); r.exit != 2 || code != "usage" {
			t.Errorf("gig %v --json: exit %d, code %q", args, r.exit, code)
		}
	}
	// clis itself takes no positional arguments besides the show subcommand.
	if r = runEnv(t, opts{}, "clis", "--bogus"); r.exit != 2 {
		t.Errorf("clis --bogus: exit %d", r.exit)
	}
}

func TestClis_EmptyRunListRemovesHeadlessForm(t *testing.T) {
	home := t.TempDir()
	writeCLI(t, home, "nohead", "description: no headless\nextends: claude\nrun: []\n")
	env, r := whoJSON(t, opts{home: home}, "worker", "--cli", "nohead")
	if env.Result.Can.Run {
		t.Error("can.run must be false when the child's run list is empty")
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
		t.Errorf("command.run = %v, want absent", v)
	}
	if len(env.Result.Command.Start) == 0 || env.Result.Command.Start[0] != "claude" {
		t.Errorf("start = %v, want claude's inherited", env.Result.Command.Start)
	}
}

// A user file that shadows a shipped name and fails only at flatten time is
// skipped as a whole; definitions extending that name resolve against the
// definition actually in effect (the shipped one, or an unknown parent).
func TestClis_FlattenTimeFailureDoesNotPoisonDependents(t *testing.T) {
	cases := []struct{ name, body string }{
		{"self-cycle", "description: shadow\nextends: claude\n"},
		{"unknown-parent", "description: shadow\nextends: nonesuch\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			shadow := writeCLI(t, home, "claude", c.body)
			writeCLI(t, home, "claude-moonshot", moonshotDef)

			env, r := clisJSON(t, opts{home: home})
			if cl := find(env.Result, "claude"); cl == nil || cl.Source != "shipped" {
				t.Errorf("claude = %+v, want the shipped definition in effect", cl)
			}
			if m := find(env.Result, "claude-moonshot"); m == nil || m.Source != "user" {
				t.Errorf("claude-moonshot = %+v, want it listed", m)
			}
			if len(env.Warnings) != 1 || !strings.Contains(env.Warnings[0], shadow) {
				t.Errorf("warnings = %v, want exactly one, naming %s", env.Warnings, shadow)
			}
			if strings.Contains(r.stderr, "claude-moonshot.yaml") {
				t.Errorf("stderr = %q, the dependent must not be skipped", r.stderr)
			}

			who, _ := whoJSON(t, opts{home: home}, "worker", "--cli", "claude-moonshot")
			got := who.Result
			if got.CLI != "claude-moonshot" || got.Model != "kimi-k3" || got.Effort != "high" ||
				!reflect.DeepEqual(got.Env, map[string]string{"ANTHROPIC_API_KEY": "$MOONSHOT_API_KEY"}) {
				t.Errorf("who = %+v", got)
			}
		})
	}
}

// With no shipped definition to fall back on, a failing user file is removed
// and its dependents fail as unknown-parent on their own.
func TestClis_FailingUserFileWithoutShippedFallbackRemovesItAndDependents(t *testing.T) {
	home := t.TempDir()
	writeCLI(t, home, "base", "description: b\nextends: nonesuch\n")
	writeCLI(t, home, "kid", "description: k\nextends: base\n")
	env, r := clisJSON(t, opts{home: home})
	if find(env.Result, "base") != nil || find(env.Result, "kid") != nil {
		t.Errorf("names = %v, want both gone", names(env.Result))
	}
	if !strings.Contains(r.stderr, "base.yaml") || !strings.Contains(r.stderr, "kid.yaml") {
		t.Errorf("stderr = %q, want warnings naming both files", r.stderr)
	}
}

// --- discover in `gig clis show` (G5) ---

func TestClisShow_DiscoverInJSON(t *testing.T) {
	home := t.TempDir()
	writeCLI(t, home, "lister", "description: lists models\nstart: [lister]\ndiscover: { argv: [lister, --json] }\n")
	writeCLI(t, home, "plain", "description: none\nstart: [plain]\n")
	show := func(name string) map[string]json.RawMessage {
		t.Helper()
		r := runEnv(t, opts{home: home}, "clis", "show", name, "--json")
		if r.exit != 0 || r.stderr != "" {
			t.Fatalf("show %s: exit %d, stderr %q", name, r.exit, r.stderr)
		}
		var env struct{ Result map[string]json.RawMessage }
		if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
			t.Fatal(err)
		}
		return env.Result
	}
	if got := string(show("claude")["discover"]); !strings.Contains(strings.Join(strings.Fields(got), ""), `{"reader":"claude"}`) {
		t.Errorf("claude discover = %s, want {reader: claude}", got)
	}
	if got := string(show("lister")["discover"]); !strings.Contains(strings.Join(strings.Fields(got), ""), `{"argv":["lister","--json"]}`) {
		t.Errorf("lister discover = %s", got)
	}
	if got := string(show("agy")["discover"]); !strings.Contains(strings.Join(strings.Fields(got), ""), `{"reader":"agy"}`) {
		t.Errorf("agy discover = %s, want {reader: agy}", got)
	}
	if _, ok := show("plain")["discover"]; ok {
		t.Errorf("plain has no discovery but its JSON carries discover")
	}
}

func TestClisShow_DiscoverInHumanYAML(t *testing.T) {
	r := runEnv(t, opts{}, "clis", "show", "claude")
	if r.exit != 0 || !strings.Contains(r.stdout, "discover:") || !strings.Contains(r.stdout, "reader: claude") {
		t.Errorf("claude: exit %d, want a discover: reader: claude entry:\n%s", r.exit, r.stdout)
	}
	if r := runEnv(t, opts{}, "clis", "show", "agy"); r.exit != 0 || !strings.Contains(r.stdout, "reader: agy") {
		t.Errorf("agy: exit %d, want a discover: reader: agy entry:\n%s", r.exit, r.stdout)
	}
	if r := runEnv(t, opts{}, "clis", "show", "copilot"); r.exit != 0 || !strings.Contains(r.stdout, "reader: acp") {
		t.Errorf("copilot: exit %d, want a discover: reader: acp entry:\n%s", r.exit, r.stdout)
	}
	if r := runEnv(t, opts{}, "clis", "show", "opencode"); r.exit != 0 || !strings.Contains(r.stdout, "reader: acp") {
		t.Errorf("opencode: exit %d, want a discover: reader: acp entry:\n%s", r.exit, r.stdout)
	}
	home := t.TempDir()
	writeCLI(t, home, "plain", "description: none\nstart: [plain]\n")
	if r := runEnv(t, opts{home: home}, "clis", "show", "plain"); strings.Contains(r.stdout, "discover") {
		t.Errorf("plain has no discovery but the output mentions it:\n%s", r.stdout)
	}
}

func TestClis_UserGeminiLoadsAndResolves(t *testing.T) {
	// Without a user file, gemini is absent from shipped CLIs and unknown to who.
	if r := runEnv(t, opts{}, "who", "--cli", "gemini"); r.exit != 1 || !strings.Contains(r.stderr, `unknown CLI "gemini"`) {
		t.Fatalf("expected unknown CLI gemini without user file: exit %d, stderr %q", r.exit, r.stderr)
	}

	home := t.TempDir()
	writeUserGemini(t, home)
	env, r := clisJSON(t, opts{home: home})
	if r.exit != 0 {
		t.Fatalf("clis --json: exit %d, stderr %q", r.exit, r.stderr)
	}
	g := find(env.Result, "gemini")
	if g == nil || g.Source != "user" {
		t.Fatalf("user gemini row = %+v, want source user", g)
	}
	who, wr := whoJSON(t, opts{home: home}, "worker", "--cli", "gemini")
	if wr.exit != 0 || who.Result.CLI != "gemini" {
		t.Fatalf("who --cli gemini: exit %d, stderr %q, res %+v", wr.exit, wr.stderr, who.Result)
	}
}

func TestClis_ListIsUnchangedByDiscover(t *testing.T) {
	r := runEnv(t, opts{}, "clis", "--json")
	if r.exit != 0 || strings.Contains(r.stdout, "discover") {
		t.Errorf("gig clis --json must not carry discover (exit %d):\n%s", r.exit, r.stdout)
	}
}

// can.resume, can.fork, can.export and can.import are derived from chat.*.
func TestClis_CanResumeAndForkAreDerived(t *testing.T) {
	r := runEnv(t, opts{env: []string{"PATH=" + t.TempDir()}}, "clis", "--json")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	var env struct {
		Result []struct {
			Name string `json:"name"`
			Can  struct {
				Resume bool `json:"resume"`
				Fork   bool `json:"fork"`
				Export bool `json:"export"`
				Import bool `json:"import"`
			} `json:"can"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatal(err)
	}
	want := map[string][4]bool{
		"agy":      {true, false, true, false},
		"claude":   {true, true, true, true},
		"codex":    {true, true, true, true},
		"copilot":  {true, false, true, true},
		"kimi":     {true, false, true, false},
		"opencode": {true, false, true, false},
		"pi":       {true, true, true, true},
	}
	for _, row := range env.Result {
		w, ok := want[row.Name]
		if !ok {
			t.Fatalf("unexpected CLI %s", row.Name)
		}
		if row.Can.Resume != w[0] || row.Can.Fork != w[1] || row.Can.Export != w[2] || row.Can.Import != w[3] {
			t.Errorf("%s: can.resume=%v can.fork=%v can.export=%v can.import=%v, want %v",
				row.Name, row.Can.Resume, row.Can.Fork, row.Can.Export, row.Can.Import, w)
		}
	}
}

// clis show --json carries the chat facts and the start prompt.
func TestClisShow_CarriesChatAndStartPrompt(t *testing.T) {
	r := runEnv(t, opts{env: []string{"PATH=" + t.TempDir()}}, "clis", "show", "claude", "--json")
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	var env struct {
		Result struct {
			Chat struct {
				ID     string `json:"id"`
				Locate struct {
					Reader string `json:"reader"`
				} `json:"locate"`
				Live struct {
					Reader string `json:"reader"`
				} `json:"live"`
				Resume []string `json:"resume"`
				Fork   []string `json:"fork"`
			} `json:"chat"`
			StartPrompt string `json:"start_prompt"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatal(err)
	}
	c := env.Result.Chat
	if c.ID == "" || c.Locate.Reader != "claude" || c.Live.Reader != "claude" {
		t.Errorf("chat = %+v", c)
	}
	if len(c.Resume) == 0 || len(c.Fork) == 0 {
		t.Errorf("chat resume/fork = %v / %v", c.Resume, c.Fork)
	}
	if env.Result.StartPrompt != "argument" {
		t.Errorf("start_prompt = %q, want argument", env.Result.StartPrompt)
	}
}

// TestClisShow_AgyFacts: what agy 1.5.28 was observed to do is data in the
// shipped definition: the composer glyph, the effort levels its models accept
// and the version the facts were checked against.
func TestClisShow_AgyFacts(t *testing.T) {
	var env struct {
		Result struct {
			Verified string `json:"verified"`
			Can      struct {
				Run    bool     `json:"run"`
				Effort []string `json:"effort"`
				Native bool     `json:"native"`
			} `json:"can"`
			Screen struct {
				Composer   []string `json:"composer"`
				PasteChips []string `json:"paste_chips"`
			} `json:"screen"`
		} `json:"result"`
	}
	r := runEnv(t, opts{}, "clis", "show", "agy", "--json")
	if r.exit != 0 {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatal(err)
	}
	got := env.Result
	if got.Verified != "1.6.1" {
		t.Errorf("verified = %q", got.Verified)
	}
	if !got.Can.Run || got.Can.Native || !reflect.DeepEqual(got.Can.Effort, []string{"low", "medium", "high", "xhigh"}) {
		t.Errorf("can = %+v", got.Can)
	}
	if !reflect.DeepEqual(got.Screen.Composer, []string{">"}) || len(got.Screen.PasteChips) != 1 {
		t.Errorf("screen = %+v, want composer [>] and the one paste chip", got.Screen)
	}
}

func TestClisShow_StaticFactsAndFullSurfacing(t *testing.T) {
	show := clisShowJSON(t, opts{}, "claude")
	for _, key := range []string{"meta", "home", "instructions", "commands"} {
		if jsonEmpty(show[key]) {
			t.Errorf("clis show claude --json lacks %q", key)
		}
	}
	copilotShow := clisShowJSON(t, opts{}, "copilot")
	if _, ok := copilotShow["commands"]; ok {
		t.Errorf("copilot should omit commands, got %s", copilotShow["commands"])
	}

	human := runEnv(t, opts{}, "clis", "show", "claude")
	if human.exit != 0 {
		t.Fatalf("exit %d, stderr %q", human.exit, human.stderr)
	}
	for _, want := range []string{"meta:", "display_name: Claude Code", "home:", "CLAUDE_CONFIG_DIR", "instructions:", "commands:"} {
		if !strings.Contains(human.stdout, want) {
			t.Errorf("clis show claude human output missing %q:\n%s", want, human.stdout)
		}
	}

	compact := runEnv(t, opts{}, "clis", "--json")
	if compact.exit != 0 {
		t.Fatalf("clis --json: exit %d, stderr %q", compact.exit, compact.stderr)
	}
	for _, forbidden := range []string{`"meta"`, `"home"`, `"instructions"`, `"commands"`, `"auth"`, `"install"`, `"quota"`} {
		if strings.Contains(compact.stdout, forbidden) {
			t.Errorf("compact gig clis --json must omit %s:\n%s", forbidden, compact.stdout)
		}
	}

	full := fullJSON(t, opts{})
	if len(full.Result) != 7 {
		t.Fatalf("full rows = %d, want 7", len(full.Result))
	}
	for _, row := range full.Result {
		name := rowName(t, row)
		for _, key := range []string{"meta", "home", "instructions", "install"} {
			if jsonEmpty(row[key]) {
				t.Errorf("%s: --full row lacks %q", name, key)
			}
		}
	}
}

func TestClisShow_InstallFactsSurfacing(t *testing.T) {
	for _, name := range []string{"claude", "codex", "pi"} {
		show := clisShowJSON(t, opts{}, name)
		if jsonEmpty(show["install"]) {
			t.Errorf("%s: clis show --json lacks install", name)
		}
		var inst struct {
			Methods    []any `json:"methods"`
			ACPAdapter *struct {
				Binary string `json:"binary"`
			} `json:"acp_adapter"`
		}
		if err := json.Unmarshal(show["install"], &inst); err != nil {
			t.Fatalf("%s: unmarshal install: %v", name, err)
		}
		if len(inst.Methods) == 0 || inst.ACPAdapter == nil || inst.ACPAdapter.Binary == "" {
			t.Errorf("%s: unexpected install = %s", name, show["install"])
		}
	}
	for _, name := range []string{"agy", "copilot", "opencode", "kimi"} {
		show := clisShowJSON(t, opts{}, name)
		var inst struct {
			Methods    []any `json:"methods"`
			ACPAdapter any   `json:"acp_adapter"`
		}
		if err := json.Unmarshal(show["install"], &inst); err != nil {
			t.Fatalf("%s: unmarshal install: %v", name, err)
		}
		if len(inst.Methods) == 0 || inst.ACPAdapter != nil {
			t.Errorf("%s: native ACP CLI should have methods and no acp_adapter, got %s", name, show["install"])
		}
	}

	human := runEnv(t, opts{}, "clis", "show", "claude")
	if human.exit != 0 {
		t.Fatalf("exit %d, stderr %q", human.exit, human.stderr)
	}
	for _, want := range []string{"install:", "manager: brew", "acp_adapter:", "binary: claude-agent-acp"} {
		if !strings.Contains(human.stdout, want) {
			t.Errorf("clis show claude human output missing %q:\n%s", want, human.stdout)
		}
	}
}

func TestClis_InvalidInstallFactsFailOpen(t *testing.T) {
	home := t.TempDir()
	path := writeCLI(t, home, "badinst", "start: [badinst]\ninstall: { methods: [{ manager: apt, install: [apt, install, badinst] }] }\n")
	env, r := clisJSON(t, opts{home: home})
	if find(env.Result, "badinst") != nil {
		t.Error("invalid badinst definition must be skipped")
	}
	if !strings.Contains(r.stderr, path) || !strings.Contains(r.stderr, "not a known manager") {
		t.Errorf("stderr = %q, want warning naming %s and invalid manager", r.stderr, path)
	}
}

func TestClis_InvalidStaticFactsFailOpen(t *testing.T) {
	home := t.TempDir()
	path := writeCLI(t, home, "badfacts", "start: [badfacts]\nhome: { default: 'relative/dir' }\n")
	env, r := clisJSON(t, opts{home: home})
	if find(env.Result, "badfacts") != nil {
		t.Error("invalid badfacts definition must be skipped")
	}
	if !strings.Contains(r.stderr, path) || !strings.Contains(r.stderr, "home.default") {
		t.Errorf("stderr = %q, want warning naming %s and home.default", r.stderr, path)
	}
}

func TestClisShow_ACPFactsSurfacing(t *testing.T) {
	for _, tc := range []struct {
		name    string
		argv    []string
		adapter bool
	}{
		{"agy", []string{"agy", "acp"}, false},
		{"claude", []string{"claude-agent-acp"}, true},
		{"codex", []string{"codex-acp"}, true},
		{"copilot", []string{"copilot", "--acp"}, false},
		{"kimi", []string{"kimi", "acp"}, false},
		{"opencode", []string{"opencode", "acp"}, false},
		{"pi", []string{"pi-acp"}, true},
	} {
		show := clisShowJSON(t, opts{}, tc.name)
		if jsonEmpty(show["acp"]) {
			t.Fatalf("%s: clis show --json lacks acp", tc.name)
		}
		var got struct {
			Argv    []string `json:"argv"`
			Adapter bool     `json:"adapter"`
		}
		if err := json.Unmarshal(show["acp"], &got); err != nil {
			t.Fatalf("%s: unmarshal acp: %v", tc.name, err)
		}
		if !reflect.DeepEqual(got.Argv, tc.argv) || got.Adapter != tc.adapter {
			t.Errorf("%s: acp = %+v, want argv=%v adapter=%v", tc.name, got, tc.argv, tc.adapter)
		}
		var can struct {
			ACP bool `json:"acp"`
		}
		if err := json.Unmarshal(show["can"], &can); err != nil || !can.ACP {
			t.Errorf("%s: can.acp = %v (%v), want true", tc.name, can.ACP, err)
		}
	}

	human := runEnv(t, opts{}, "clis", "show", "claude")
	if human.exit != 0 {
		t.Fatalf("exit %d, stderr %q", human.exit, human.stderr)
	}
	for _, want := range []string{"acp:", "claude-agent-acp", "adapter: true"} {
		if !strings.Contains(human.stdout, want) {
			t.Errorf("clis show claude human output missing %q:\n%s", want, human.stdout)
		}
	}

	full := fullJSON(t, opts{})
	for _, row := range full.Result {
		name := rowName(t, row)
		if jsonEmpty(row["acp"]) {
			t.Errorf("%s: --full row lacks acp", name)
		}
	}

	compact := runEnv(t, opts{}, "clis", "--json")
	if compact.exit != 0 {
		t.Fatalf("clis --json: exit %d, stderr %q", compact.exit, compact.stderr)
	}
	var env clisEnvelope
	if err := json.Unmarshal([]byte(compact.stdout), &env); err != nil {
		t.Fatal(err)
	}
	for _, e := range env.Result {
		if acpVal, ok := e.Can["acp"].(bool); !ok || !acpVal {
			t.Errorf("%s: compact clis --json can.acp = %v, want true", e.Name, e.Can["acp"])
		}
	}
}
