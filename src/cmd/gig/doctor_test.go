package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func doctorAgents(t *testing.T, missing ...string) *fakeEnv {
	t.Helper()
	f := newFake(t)
	for _, name := range []string{"agy", "claude", "codex", "copilot", "kimi", "opencode", "pi"} {
		if !slices.Contains(missing, name) {
			f.agent(name)
		}
	}
	return f
}

func doctorResult(t *testing.T, o opts, code int, flags ...string) result {
	t.Helper()
	r := runEnv(t, o, append([]string{"doctor"}, flags...)...)
	if r.exit != code || r.stderr != "" {
		t.Fatalf("doctor %v: exit %d, stderr %q, stdout %q; want exit %d and empty stderr", flags, r.exit, r.stderr, r.stdout, code)
	}
	return r
}

type doctorCheck struct {
	Name, Status, Detail string
}

type doctorSource struct {
	Source, Name, Outcome string
	Used                  bool
}

type doctorResponse struct {
	Checks []doctorCheck
	Here   *struct {
		Role, Preset string
		Sources      []doctorSource
	}
}

func doctorJSON(t *testing.T, o opts, code int) doctorResponse {
	t.Helper()
	return parseDoctorJSON(t, doctorResult(t, o, code, "--json"), o.noHome)
}

func parseDoctorJSON(t *testing.T, r result, noHere bool) doctorResponse {
	t.Helper()
	var env map[string]json.RawMessage
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatalf("doctor must emit one JSON envelope: %v\n%s", err, r.stdout)
	}
	if len(env) != 3 || string(env["schema"]) != "1" || string(env["warnings"]) != "[]" {
		t.Fatalf("unexpected doctor envelope: %s", r.stdout)
	}
	var report doctorResponse
	dec := json.NewDecoder(strings.NewReader(string(env["result"])))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&report); err != nil || len(report.Checks) == 0 {
		t.Fatalf("unexpected doctor result: %v\n%s", err, r.stdout)
	}
	checkDoctorHereJSON(t, env["result"], noHere)
	return report
}

func checkDoctorHereJSON(t *testing.T, raw json.RawMessage, noHere bool) {
	t.Helper()
	var body map[string]json.RawMessage
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	if noHere {
		if string(body["here"]) != "null" {
			t.Errorf("here must be present and null when the roster is unavailable: %s", raw)
		}
		return
	}
	var here struct {
		Sources []map[string]json.RawMessage `json:"sources"`
	}
	if err := json.Unmarshal(body["here"], &here); err != nil || len(here.Sources) == 0 {
		t.Fatalf("missing Here sources: %v\n%s", err, raw)
	}
	winners := 0
	for _, source := range here.Sources {
		switch string(source["used"]) {
		case "true":
			winners++
		case "false":
		default:
			t.Errorf("used must be an explicit boolean: %s", raw)
		}
		name, named := source["name"]
		if string(source["source"]) == `"hook"` {
			var hookName string
			if err := json.Unmarshal(name, &hookName); err != nil || hookName == "" {
				t.Errorf("hook source must have a name: %s", raw)
			}
		} else if named {
			t.Errorf("only hook sources carry name: %s", raw)
		}
	}
	if winners != 1 {
		t.Errorf("want exactly one used source, got %d: %s", winners, raw)
	}
}

func requireDoctorCheck(t *testing.T, report doctorResponse, name, status, detail string) {
	t.Helper()
	var matches []doctorCheck
	for _, check := range report.Checks {
		if check.Name == name {
			matches = append(matches, check)
		}
	}
	if len(matches) != 1 || matches[0].Status != status || !strings.Contains(matches[0].Detail, detail) {
		t.Errorf("%s: got %+v, want one %s containing %q", name, matches, status, detail)
	}
}

func requireDoctorLine(t *testing.T, output, pattern string) {
	t.Helper()
	if !regexp.MustCompile("(?m)^" + pattern + "$").MatchString(output) {
		t.Errorf("missing line matching %q in:\n%s", pattern, output)
	}
}

func TestDoctor_AllOK(t *testing.T) {
	f := doctorAgents(t)
	o := f.opts("PATH=" + f.bin)
	r := doctorResult(t, o, 0)
	checks, here, found := strings.Cut(r.stdout, "\n\nHere\n")
	if !found || here == "" {
		t.Fatalf("missing Here section: %s", r.stdout)
	}
	lines := strings.Split(checks, "\n")
	for _, line := range lines[:len(lines)-1] {
		if !strings.HasPrefix(line, "OK ") {
			t.Errorf("want an OK check, got %q", line)
		}
	}
	if lines[len(lines)-1] != "23 checks: 23 ok, 0 warn, 0 fail" {
		t.Errorf("summary: %s", checks)
	}

	report := doctorJSON(t, o, 0)
	var names []string
	for _, c := range report.Checks {
		names = append(names, c.Name)
		if c.Status != "ok" || c.Detail == "" {
			t.Errorf("check = %+v, want ok with detail", c)
		}
	}
	want := []string{"config-root", "cli:agy", "cli:claude", "cli:codex", "cli:copilot", "cli:kimi", "cli:opencode", "cli:pi",
		"version:agy", "version:claude", "version:codex", "version:copilot", "version:kimi", "version:opencode", "version:pi",
		"auth:claude",
		"files:clis", "files:presets", "files:roles.d", "files:context.d", "config.yaml", "gig.yaml", "model-cache"}
	if !slices.Equal(names, want) {
		t.Errorf("checks = %v, want %v", names, want)
	}
}

func TestDoctor_MissingUsedAndUnusedCLIs(t *testing.T) {
	f := doctorAgents(t, "codex")
	o := f.opts("PATH=" + f.bin)
	r := doctorResult(t, o, 0)
	requireDoctorLine(t, r.stdout, `WARN +cli codex +.*"codex".*`)
	writePreset(t, o.home, "mine", "roles: {worker: {cli: codex}}\n")
	writeConfig(t, o.home, "preset: mine\n")
	r = doctorResult(t, o, 1)
	requireDoctorLine(t, r.stdout, `FAIL +cli codex +.*"codex".*worker.*`)
	requireDoctorCheck(t, doctorJSON(t, o, 1), "cli:codex", "fail", "worker")
}

func TestDoctor_ReportsTheLaunchLookupReason(t *testing.T) {
	f := doctorAgents(t, "claude")
	writeFile(t, filepath.Join(f.dir, "claude"), "#!/bin/sh\nexit 0\n")
	if err := os.Chmod(filepath.Join(f.dir, "claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	o := f.opts("PATH=.:"+f.bin, "GODEBUG=execerrdot=1")
	start := runEnv(t, o, "start", "session")
	reason := strings.TrimSpace(strings.TrimPrefix(start.stderr, "gig: "))
	if start.exit != 1 || start.stdout != "" || !strings.Contains(reason, "use an absolute path") {
		t.Fatalf("launch lookup = %+v", start)
	}
	report := doctorJSON(t, o, 1)
	requireDoctorCheck(t, report, "cli:claude", "fail", reason)
	requireDoctorCheck(t, report, "cli:claude", "fail", "session")
}

func TestDoctor_EnvironmentReferences(t *testing.T) {
	f := doctorAgents(t)
	writeCLI(t, f.home, "moonshot", moonshotDef)
	o := f.opts("PATH=" + f.bin)
	requireDoctorCheck(t, doctorJSON(t, o, 0), "env:moonshot", "warn", "$MOONSHOT_API_KEY")
	writePreset(t, o.home, "mine", "roles: {worker: {cli: moonshot}}\n")
	writeConfig(t, o.home, "preset: mine\n")
	r := doctorResult(t, f.opts("PATH="+f.bin, "MOONSHOT_API_KEY="), 1)
	requireDoctorLine(t, r.stdout, `FAIL +env moonshot +.*\$MOONSHOT_API_KEY.*worker.*`)
	requireDoctorCheck(t, doctorJSON(t, o, 1), "env:moonshot", "fail", "$MOONSHOT_API_KEY")
	const secret = "fake-moonshot-value-for-test"
	o = f.opts("PATH="+f.bin, "MOONSHOT_API_KEY="+secret)
	human := doctorResult(t, o, 0)
	requireDoctorLine(t, human.stdout, `OK +env moonshot +.*`)
	machine := doctorResult(t, o, 0, "--json")
	for _, r := range []result{human, machine} {
		if strings.Contains(r.stdout+r.stderr, secret) {
			t.Error("doctor printed the value of a referenced variable")
		}
	}
	requireDoctorCheck(t, doctorJSON(t, o, 0), "env:moonshot", "ok", "$MOONSHOT_API_KEY")
}

func TestDoctor_IgnoresEnvToggleLiterals(t *testing.T) {
	f := doctorAgents(t)
	writeCLI(t, f.home, "toggle-only", "description: t\nstart: [claude]\nenv: { SOME_FLAG: \"1\" }\n")
	writeCLI(t, f.home, "mixed", "description: m\nstart: [claude]\nenv: { SOME_FLAG: \"1\", API_KEY: \"$MIXED_API_KEY\" }\n")
	o := f.opts("PATH=" + f.bin)
	report := doctorJSON(t, o, 0)
	requireDoctorCheck(t, report, "env:mixed", "warn", "$MIXED_API_KEY")
	for _, check := range report.Checks {
		if check.Name == "env:pi" || check.Name == "env:toggle-only" {
			t.Errorf("unexpected toggle-only env check: %+v", check)
		}
		if check.Name == "env:mixed" && (strings.Contains(check.Detail, "SOME_FLAG") || strings.Contains(check.Detail, "1")) {
			t.Errorf("env:mixed detail leaked toggle literal: %+v", check)
		}
	}
}

func TestDoctor_ReportsLoaderAndConfigurationWarnings(t *testing.T) {
	f := doctorAgents(t)
	o := f.opts("PATH=" + f.bin)
	broken := writePreset(t, o.home, "broken", "roles: [")
	writeConfig(t, o.home, "preset: gone\n")
	writeFile(t, hookFilePath(o.home, "missing"), "argv: [missing-hook-binary]\n")
	r := doctorResult(t, o, 0)
	for _, pattern := range []string{
		`WARN +presets/ +skipping .*broken.yaml: .+`,
		`WARN +config.yaml +names preset "gone", which is not defined`,
		`WARN +hook missing +"missing-hook-binary".+`,
		`[0-9]+ checks: [0-9]+ ok, 3 warn, 0 fail`,
	} {
		requireDoctorLine(t, r.stdout, pattern)
	}
	report := doctorJSON(t, o, 0)
	requireDoctorCheck(t, report, "files:presets", "warn", "skipping "+broken)
	requireDoctorCheck(t, report, "config.yaml", "warn", `"gone"`)
	requireDoctorCheck(t, report, "hook:missing", "warn", "missing-hook-binary")

	machine := writeConfig(t, o.home, "preset: [")
	repo := writeFile(t, filepath.Join(o.dir, "gig.yaml"), "preset: also-gone\n")
	badCLI := writeCLI(t, o.home, "bad", "start: []\n")
	badRoles := writeRoles(t, o.home, "bad", "roles: [")
	badHook := writeFile(t, hookFilePath(o.home, "bad"), "argv: []\n")
	report = doctorJSON(t, o, 0)
	requireDoctorCheck(t, report, "files:presets", "warn", "skipping "+broken)
	requireDoctorCheck(t, report, "files:clis", "warn", "skipping "+badCLI)
	requireDoctorCheck(t, report, "files:roles.d", "warn", "skipping "+badRoles)
	requireDoctorCheck(t, report, "files:context.d", "warn", "skipping "+badHook)
	requireDoctorCheck(t, report, "config.yaml", "warn", "skipping "+machine)
	requireDoctorCheck(t, report, "gig.yaml", "warn", "also-gone")
	if report.Here == nil || len(report.Here.Sources) != 4 || report.Here.Sources[2].Outcome != `named "also-gone" (not defined)` {
		t.Errorf("Here does not explain the undefined preset from %s: %+v", repo, report.Here)
	}

	writeFile(t, repo, "preset: [")
	report = doctorJSON(t, o, 0)
	requireDoctorCheck(t, report, "gig.yaml", "warn", "skipping "+repo)
	requireDoctorCheck(t, report, "files:presets", "warn", "skipping "+broken)
}

func TestDoctor_Here(t *testing.T) {
	f := doctorAgents(t)
	h := newHookFixture(t)
	h.home = f.home
	h.register("silent", h.script("silent", "exit 0"))
	o := h.opts("PATH=" + f.bin + ":/usr/bin:/bin")
	r := doctorResult(t, o, 0)
	requireDoctorLine(t, r.stdout, ` +hook silent +nothing to say`)
	requireDoctorLine(t, r.stdout, `\* +built-in +named "claude"`)
	report := doctorJSON(t, o, 0)
	want := []doctorSource{
		{Source: "hook", Name: "silent", Outcome: "nothing to say"},
		{Source: "config", Outcome: "names no preset"},
		{Source: "repo", Outcome: "none found"},
		{Source: "built-in", Outcome: `named "claude"`, Used: true},
	}
	if report.Here == nil || report.Here.Role != "session" || report.Here.Preset != "claude" ||
		!slices.Equal(report.Here.Sources, want) {
		t.Errorf("Here = %+v, want session and claude with sources %+v", report.Here, want)
	}
}

func TestDoctor_HereUsesOnlyTheRosterHookRuns(t *testing.T) {
	f := doctorAgents(t)
	h := newHookFixture(t)
	h.home = f.home
	h.register("a-winner", h.script("a-winner", `echo run >> "$GIG_HOOK_REC/count"
echo '{"preset":"claude-codex-kimi","source":"group infra"}'`))
	h.answering("b-unused", `{"preset":"codex"}`)
	writeRoles(t, f.home, "test", "roles: {triage: {}}\n")
	o := h.opts("PATH=" + f.bin + ":/usr/bin:/bin")
	r := doctorResult(t, o, 0)
	requireDoctorLine(t, r.stdout, `\* +hook a-winner \(group infra\) +named "claude-codex-kimi"`)
	requireDoctorLine(t, r.stdout, ` +hook b-unused +not asked`)
	if n := strings.Count(h.recorded("count"), "run\n"); n != len(shippedRoleNames)+1 || h.ran("b-unused") {
		t.Errorf("a-winner ran %d times, b-unused ran: %t", n, h.ran("b-unused"))
	}
}

func TestDoctor_HereReportsTimeout(t *testing.T) {
	f := doctorAgents(t)
	h := newHookFixture(t)
	h.home = f.home
	h.register("slow", h.script("slow", "sleep 5"))
	o := h.opts("PATH=" + f.bin + ":/usr/bin:/bin")
	r := doctorResult(t, o, 0)
	requireDoctorLine(t, r.stdout, ` +hook slow +timed out`)
	requireDoctorLine(t, r.stdout, `\* +built-in +named "claude"`)
}

func TestDoctor_ContinuesAfterRoleFails(t *testing.T) {
	f := doctorAgents(t, "codex")
	o := f.opts("PATH=" + f.bin)
	writePreset(t, o.home, "mine", "roles: {session: {cli: nonexistent}, worker: {cli: codex}}\n")
	writeConfig(t, o.home, "preset: mine\n")
	report := doctorJSON(t, o, 1)
	requireDoctorCheck(t, report, "role:session", "fail", `unknown CLI "nonexistent"`)
	requireDoctorCheck(t, report, "cli:codex", "fail", "worker")
	requireDoctorCheck(t, report, "model-cache", "ok", "(absent)")
	if report.Here == nil || report.Here.Preset != "mine" || len(report.Here.Sources) == 0 || !report.Here.Sources[0].Used {
		t.Errorf("Here lost the session's preset selection: %+v", report.Here)
	}
}

func TestDoctor_DoesNotDiscoverOrChangeState(t *testing.T) {
	m := newModelsEnv(t)
	for _, name := range []string{"agy", "claude", "kimi"} {
		m.script(name, "exit 0")
	}
	path := m.good("probe")
	m.cli("probe", path)
	state := filepath.Join(m.home, "custom-state")
	o := m.opts("PATH="+m.tools, "XDG_STATE_HOME="+state)
	before := snapshotFiles(t, m.home)
	doctorResult(t, o, 0)
	doctorJSON(t, o, 0)
	// The version probe runs each installed CLI once; discovery never runs.
	if m.runs("probe") != 0 {
		t.Error("doctor ran a discovery command")
	}
	// The test runs doctor twice; each run probes the four installed CLIs once
	// for version plus active-roster claude once for auth.
	if got := m.runs("codex") + m.runs("claude") + m.runs("agy") + m.runs("kimi"); got != 10 {
		t.Errorf("doctor ran the installed CLIs %d times, want 8 version probes + 2 claude auth probes", got)
	}
	if !reflect.DeepEqual(snapshotFiles(t, m.home), before) || exists(state) {
		t.Error("doctor changed HOME or created the state directory")
	}
}

func TestDoctor_ConfigRootAndCacheAreDirectories(t *testing.T) {
	f := doctorAgents(t)
	state := filepath.Join(f.home, "state")
	o := f.opts("PATH="+f.bin, "XDG_STATE_HOME="+state)
	root := writeFile(t, filepath.Join(f.home, ".config", "gig"), "not a directory")
	cache := writeFile(t, filepath.Join(state, "gig", "models"), "not a directory")
	report := doctorJSON(t, o, 1)
	requireDoctorCheck(t, report, "config-root", "fail", root)
	requireDoctorCheck(t, report, "model-cache", "warn", cache)
}

func TestDoctor_WarnsOnUnreadableUserDirectories(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read directories with no permission bits")
	}
	f := doctorAgents(t)
	o := f.opts("PATH=" + f.bin)
	root := filepath.Join(o.home, ".config", "gig")
	dirs := []string{"clis", "presets", "roles.d", "context.d"}
	absent := doctorJSON(t, o, 0)
	for _, name := range dirs {
		requireDoctorCheck(t, absent, "files:"+name, "ok", "all read")
		dir := filepath.Join(root, name)
		writeFile(t, filepath.Join(dir, "unreadable.yaml"), "example: data\n")
		if err := os.Chmod(dir, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	}
	report := doctorJSON(t, o, 0)
	for _, name := range dirs {
		requireDoctorCheck(t, report, "files:"+name, "warn", filepath.Join(root, name)+": permission denied")
	}
	before := runEnv(t, o, "who")
	if before.exit != 0 || before.stderr != "" || !strings.Contains(before.stdout, "built-in") {
		t.Errorf("ordinary lookup with unreadable directories = %+v", before)
	}
	roster := runEnv(t, o, "who", "--all")
	if roster.exit != 0 || roster.stderr != "" || !strings.Contains(roster.stdout, "session") {
		t.Errorf("roster with unreadable directories = %+v", roster)
	}
}

func TestDoctor_ReportsDanglingDirectorySymlinks(t *testing.T) {
	f := doctorAgents(t)
	state := filepath.Join(f.home, "state")
	o := f.opts("PATH="+f.bin, "XDG_STATE_HOME="+state)
	root := filepath.Join(f.home, ".config", "gig")
	cache := filepath.Join(state, "gig", "models")
	for _, path := range []string{root, cache} {
		mkdir(t, filepath.Dir(path))
		if err := os.Symlink("missing", path); err != nil {
			t.Fatal(err)
		}
	}
	report := doctorJSON(t, o, 1)
	requireDoctorCheck(t, report, "config-root", "fail", root)
	requireDoctorCheck(t, report, "model-cache", "warn", cache)
}

func TestDoctor_ReportsDanglingUserDirectories(t *testing.T) {
	f := doctorAgents(t)
	o := f.opts("PATH=" + f.bin)
	root := filepath.Join(o.home, ".config", "gig")
	mkdir(t, root)
	dirs := []string{"clis", "presets", "roles.d", "context.d"}
	for _, name := range dirs {
		if err := os.Symlink("missing", filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	report := doctorJSON(t, o, 0)
	for _, name := range dirs {
		requireDoctorCheck(t, report, "files:"+name, "warn", filepath.Join(root, name)+": no such file or directory")
	}
	lookup := runEnv(t, o, "who")
	if lookup.exit != 0 || lookup.stderr != "" || !strings.Contains(lookup.stdout, "built-in") {
		t.Errorf("ordinary lookup with dangling user directories = %+v", lookup)
	}
}

func TestDoctor_DistinguishesDanglingMachineConfigFromAbsent(t *testing.T) {
	f := doctorAgents(t)
	o := f.opts("PATH=" + f.bin)
	absent := runEnv(t, o, "who", "--json")
	requireDoctorCheck(t, doctorJSON(t, o, 0), "config.yaml", "ok", "names no preset")
	path := configPath(o.home)
	mkdir(t, filepath.Dir(path))
	if err := os.Symlink("missing", path); err != nil {
		t.Fatal(err)
	}
	requireDoctorCheck(t, doctorJSON(t, o, 0), "config.yaml", "warn", path+": no such file or directory")
	if r := runEnv(t, o, "who", "--json"); r != absent || r.exit != 0 || r.stderr != "" {
		t.Errorf("ordinary lookup through dangling config = %+v, want %+v", r, absent)
	}
}

func TestDoctor_KeepsPathWarningsWhenAHookRemovesLinks(t *testing.T) {
	f := doctorAgents(t)
	h := newHookFixture(t)
	h.home = f.home
	top := gitRepo(t)
	writeFile(t, filepath.Join(top, "gig.yaml"), "preset: codex\n")
	h.dir = filepath.Join(top, "nested")
	mkdir(t, h.dir)
	machine := configPath(h.home)
	mkdir(t, filepath.Dir(machine))
	clis := filepath.Join(filepath.Dir(machine), "clis")
	repo := filepath.Join(h.dir, "gig.yaml")
	for _, path := range []string{clis, machine, repo} {
		if err := os.Symlink("missing", path); err != nil {
			t.Fatal(err)
		}
	}
	h.register("change-paths", h.script("change-paths", `
for path do
    if [ -L "$path" ]; then unlink "$path" || exit; fi
done`), clis, machine, repo)
	report := doctorJSON(t, h.opts("PATH="+f.bin+":/usr/bin:/bin"), 0)
	for check, path := range map[string]string{"files:clis": clis, "config.yaml": machine, "gig.yaml": repo} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("hook did not remove %s: %v", path, err)
		}
		requireDoctorCheck(t, report, check, "warn", path+": no such file or directory")
	}
	if report.Here == nil || report.Here.Preset != "codex" {
		t.Errorf("want the ancestor's preset, got %+v", report.Here)
	}
}

func TestDoctor_KeepsAbsentPathResultsWhenAHookCreatesPaths(t *testing.T) {
	f := doctorAgents(t)
	h := newHookFixture(t)
	h.home = f.home
	machine := configPath(h.home)
	clis := filepath.Join(filepath.Dir(machine), "clis")
	h.register("change-paths", h.script("change-paths", `
mkdir -p "$1" && printf '%s\n' 'preset: codex' > "$2"`), clis, machine)
	report := doctorJSON(t, h.opts("PATH="+f.bin+":/usr/bin:/bin"), 0)
	if info, err := os.Stat(clis); err != nil || !info.IsDir() {
		t.Fatalf("hook did not create the clis directory: %v", err)
	}
	if got := readFile(t, machine); got != "preset: codex\n" {
		t.Fatalf("hook wrote config.yaml = %q", got)
	}
	requireDoctorCheck(t, report, "files:clis", "ok", "all read")
	requireDoctorCheck(t, report, "config.yaml", "ok", "names no preset")
}

func TestDoctor_KeepsRootAndCacheResultsWhenAHookRepairsPaths(t *testing.T) {
	f := doctorAgents(t)
	h := newHookFixture(t)
	h.home = f.home
	root := filepath.Dir(configPath(h.home))
	state := filepath.Join(h.home, "state")
	cache := filepath.Join(state, "gig", "models")
	mkdir(t, filepath.Dir(cache))
	if err := os.Symlink("missing", cache); err != nil {
		t.Fatal(err)
	}
	h.register("repair-paths", h.script("repair-paths", `
chmod u+r "$1" || exit
if [ -L "$2" ]; then unlink "$2" || exit; fi`), root, cache)
	wantExit := 0
	if os.Geteuid() != 0 {
		wantExit = 1
		t.Cleanup(func() { _ = os.Chmod(root, 0o700) })
		if err := os.Chmod(root, 0o100); err != nil {
			t.Fatal(err)
		}
	}
	o := h.opts("PATH="+f.bin+":/usr/bin:/bin", "XDG_STATE_HOME="+state)
	r := runEnv(t, o, "doctor", "--json")
	if _, err := os.ReadDir(root); err != nil {
		t.Fatalf("hook did not restore read access: %v", err)
	}
	if _, err := os.Lstat(cache); !os.IsNotExist(err) {
		t.Fatalf("hook did not remove the cache link: %v", err)
	}
	if r.exit != wantExit || r.stderr != "" {
		t.Errorf("doctor exit = %d, stderr = %q, want exit %d and empty stderr", r.exit, r.stderr, wantExit)
	}
	report := parseDoctorJSON(t, r, false)
	if wantExit == 1 {
		requireDoctorCheck(t, report, "config-root", "fail", root+": permission denied")
	}
	requireDoctorCheck(t, report, "model-cache", "warn", cache+" is a dangling symbolic link")
	if report.Checks[0].Name != "config-root" || report.Checks[len(report.Checks)-1].Name != "model-cache" {
		t.Errorf("config-root and model-cache are out of order: %+v", report.Checks)
	}
}

func TestDoctor_UsesExecutablePathsFromBeforeTheHooks(t *testing.T) {
	f := doctorAgents(t)
	h := newHookFixture(t)
	h.home = f.home
	f.agent("agent-before")
	writeCLI(t, h.home, "template", "start: ['agent-{model}']\n")
	writeCLI(t, h.home, "added", "start: ['agent-added']\n")
	writePreset(t, h.home, "mine", "roles: {session: {cli: template, model: before}}\n")
	mutates := h.script("change-binaries", `
unlink "$1" && printf '#!/bin/sh\nexit 0\n' > "$2" && chmod +x "$2" && unlink "$0" || exit
printf '%s\n' '{"preset":"mine"}'`)
	removed := filepath.Join(f.bin, "agent-before")
	added := filepath.Join(f.bin, "agent-added")
	h.register("change-binaries", mutates, removed, added)
	o := h.opts("PATH=" + f.bin + ":/usr/bin:/bin")
	r := runEnv(t, o, "doctor", "--json")
	if exists(removed) || exists(mutates) || !exists(added) {
		t.Fatalf("hook did not change the executable paths: %+v", r)
	}
	if r.exit != 0 || r.stderr != "" {
		t.Errorf("doctor exit = %d, stderr = %q, want exit 0 and empty stderr", r.exit, r.stderr)
	}
	report := parseDoctorJSON(t, r, false)
	if report.Here == nil || report.Here.Preset != "mine" {
		t.Errorf("hook did not select mine for session: %+v", report.Here)
	}
	requireDoctorCheck(t, report, "cli:template", "ok", removed)
	requireDoctorCheck(t, report, "cli:added", "warn", "agent-added")
	requireDoctorCheck(t, report, "hook:change-binaries", "ok", mutates)
}

func TestDoctor_ReportsSkippedRepoPathsAndKeepsTheAncestorPreset(t *testing.T) {
	for _, variant := range []string{"dangling", "directory", "inaccessible target"} {
		t.Run(variant, func(t *testing.T) {
			f := doctorAgents(t)
			top := gitRepo(t)
			writeFile(t, filepath.Join(top, "gig.yaml"), "preset: codex\n")
			o := f.opts("PATH=" + f.bin)
			o.dir = filepath.Join(top, "nested")
			mkdir(t, o.dir)
			before := runEnv(t, o, "who", "--json")
			path := filepath.Join(o.dir, "gig.yaml")
			var reason string
			switch variant {
			case "dangling":
				if err := os.Symlink("missing", path); err != nil {
					t.Fatal(err)
				}
				reason = "no such file or directory"
			case "directory":
				mkdir(t, path)
				reason = "regular file"
			case "inaccessible target":
				if os.Geteuid() == 0 {
					t.Skip("root can search directories with no permission bits")
				}
				blocked := filepath.Join(o.dir, "blocked")
				target := writeFile(t, filepath.Join(blocked, "preset.yaml"), "preset: claude\n")
				t.Cleanup(func() { _ = os.Chmod(blocked, 0o700) })
				if err := os.Chmod(blocked, 0o000); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, path); err != nil {
					t.Fatal(err)
				}
				reason = "permission denied"
			}
			report := doctorJSON(t, o, 0)
			requireDoctorCheck(t, report, "gig.yaml", "warn", path)
			requireDoctorCheck(t, report, "gig.yaml", "warn", reason)
			if report.Here == nil || report.Here.Preset != "codex" {
				t.Errorf("want the ancestor's preset, got %+v", report.Here)
			}
			if r := runEnv(t, o, "who", "--json"); r != before || r.exit != 0 || r.stderr != "" {
				t.Errorf("ordinary lookup with unusable nearest entry = %+v, want %+v", r, before)
			}
		})
	}
}

func TestDoctor_ReportsConfigurationAndCachePermissionErrors(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory and file permissions")
	}
	f := doctorAgents(t)
	state := filepath.Join(f.home, "state")
	o := f.opts("PATH="+f.bin, "XDG_STATE_HOME="+state)
	o.dir = gitRepo(t)
	machine := writeConfig(t, o.home, "preset: claude\n")
	repo := writeFile(t, filepath.Join(o.dir, "gig.yaml"), "preset: claude\n")
	cache := filepath.Join(state, "gig", "models")
	mkdir(t, cache)
	for path, mode := range map[string]os.FileMode{machine: 0o000, repo: 0o000, cache: 0o500} {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	report := doctorJSON(t, o, 0)
	for name, path := range map[string]string{"config.yaml": machine, "gig.yaml": repo, "model-cache": cache} {
		requireDoctorCheck(t, report, name, "warn", path+": permission denied")
	}
	lookup := runEnv(t, o, "who")
	if lookup.exit != 0 || !strings.Contains(lookup.stderr, "skipping "+machine) || !strings.Contains(lookup.stderr, "skipping "+repo) {
		t.Errorf("ordinary lookup lost its existing unreadable-file warnings: %+v", lookup)
	}
	root := filepath.Dir(machine)
	t.Cleanup(func() { _ = os.Chmod(root, 0o700) })
	if err := os.Chmod(root, 0o000); err != nil {
		t.Fatal(err)
	}
	requireDoctorCheck(t, doctorJSON(t, o, 1), "config-root", "fail", root+": permission denied")
}

func TestDoctor_FindsPlaceholderExecutable(t *testing.T) {
	f := doctorAgents(t)
	cwd := filepath.Join(f.dir, "sample")
	mkdir(t, cwd)
	f.agent("agent-sample")
	writeCLI(t, f.home, "template", "start: ['agent-{dir}']\n")
	writeCLI(t, f.home, "unused-template", "start: ['agent-{dir}']\n")
	writePreset(t, f.home, "mine", "roles: {session: {cli: template}}\n")
	writeConfig(t, f.home, "preset: mine\n")
	o := f.opts("PATH=" + f.bin + ":/usr/bin:/bin")
	o.dir = cwd
	if r := runEnv(t, o, "start", "session"); r.exit != 0 || r.stderr != "err" || r.stdout != "out" {
		t.Fatalf("launch = %+v", r)
	}
	report := doctorJSON(t, o, 0)
	for _, name := range []string{"template", "unused-template"} {
		requireDoctorCheck(t, report, "cli:"+name, "ok", filepath.Join(f.bin, "agent-sample"))
	}
}

func TestDoctor_ChecksTheExecutableOfEveryRoleUsingACLI(t *testing.T) {
	f := doctorAgents(t)
	f.agent("agent-session")
	writeCLI(t, f.home, "template", "start: ['agent-{role}']\n")
	writePreset(t, f.home, "mine", "roles: {session: {cli: template}, orchestrator: {cli: claude}, worker: {cli: template}, review: {cli: claude}, fast: {cli: claude}}\n")
	writeConfig(t, f.home, "preset: mine\n")
	o := f.opts("PATH=" + f.bin)
	report := doctorJSON(t, o, 1)
	requireDoctorCheck(t, report, "cli:template", "fail", `"agent-worker"`)
	for _, c := range report.Checks {
		if c.Name == "cli:template" && (!strings.Contains(c.Detail, "worker") || strings.Contains(c.Detail, "session")) {
			t.Errorf("only the worker executable is missing: %+v", c)
		}
	}
	f.agent("agent-worker")
	requireDoctorCheck(t, doctorJSON(t, o, 0), "cli:template", "ok", filepath.Join(f.bin, "agent-session"))
}

func TestDoctor_NoHome(t *testing.T) {
	o := opts{noHome: true, env: []string{"PATH=" + t.TempDir()}}
	r := doctorResult(t, o, 1)
	requireDoctorLine(t, r.stdout, `FAIL +config root +.*\$HOME is not set.*`)
	requireDoctorLine(t, r.stdout, `1 checks: 0 ok, 0 warn, 1 fail`)
	if strings.Count(r.stdout, "\n") != 2 {
		t.Errorf("want only the config-root check and summary: %q", r.stdout)
	}
	report := doctorJSON(t, o, 1)
	if len(report.Checks) != 1 || report.Here != nil {
		t.Errorf("want only one check and a null Here: %+v", report)
	}
}

func TestDoctor_FromRemovedWorkingDirectory(t *testing.T) {
	f := doctorAgents(t)
	h := newHookFixture(t)
	h.home = f.home
	writeCLI(t, h.home, "needs-dir", "start: ['agent-{dir}']\n")
	writeCLI(t, h.home, "drops-dir", "start: ['agent-{dir}-{model}', actual]\n")
	f.agent("actual")
	writeConfig(t, h.home, "preset: codex\n")
	h.register("unused", h.script("unused", "exit 0"))
	o := h.opts("PATH=" + f.bin + ":/usr/bin:/bin")
	for _, flags := range [][]string{nil, {"--json"}} {
		r := runFromRemovedWorkingDirectory(t, o, append([]string{"doctor"}, flags...)...)
		if r.exit != 1 || r.stderr != "" {
			t.Errorf("doctor %v: exit = %d, stderr = %q, want exit 1 and empty stderr", flags, r.exit, r.stderr)
		}
		if len(flags) == 0 {
			requireDoctorLine(t, r.stdout, `FAIL +working directory +.*cannot read the working directory.*`)
			requireDoctorLine(t, r.stdout, `OK +cli drops-dir +.*actual`)
			requireDoctorLine(t, r.stdout, `\d+ checks: \d+ ok, \d+ warn, 1 fail`)
			if strings.Contains(r.stdout, "\nHere\n") {
				t.Errorf("unexpected Here section: %q", r.stdout)
			}
			continue
		}
		report := parseDoctorJSON(t, r, true)
		requireDoctorCheck(t, report, "working-directory", "fail", "cannot read the working directory")
		requireDoctorCheck(t, report, "config-root", "ok", filepath.Dir(configPath(h.home)))
		for _, cli := range []string{"agy", "claude", "codex", "copilot", "kimi", "opencode", "pi"} {
			requireDoctorCheck(t, report, "cli:"+cli, "ok", filepath.Join(f.bin, cli))
		}
		requireDoctorCheck(t, report, "cli:drops-dir", "ok", filepath.Join(f.bin, "actual"))
		requireDoctorCheck(t, report, "cli:needs-dir", "warn", "getwd")
		for _, dir := range []string{"clis", "presets", "roles.d", "context.d"} {
			requireDoctorCheck(t, report, "files:"+dir, "ok", "all read")
		}
		requireDoctorCheck(t, report, "config.yaml", "ok", `names preset "codex"`)
		requireDoctorCheck(t, report, "hook:unused", "ok", filepath.Join(h.bin, "unused"))
		requireDoctorCheck(t, report, "model-cache", "ok", "(absent)")
		for _, c := range report.Checks {
			if c.Name == "gig.yaml" || strings.HasPrefix(c.Name, "role:") {
				t.Errorf("unexpected directory-dependent check: %+v", c)
			}
		}
	}
	if h.ran("unused") {
		t.Error("doctor ran a hook without a working directory")
	}
	r := runFromRemovedWorkingDirectory(t, o, "who", "--json")
	code, message := errorEnvelope(t, r)
	if r.exit != 1 || code != "operational" || !strings.Contains(message, "cannot read the working directory") || !strings.Contains(r.stderr, message) {
		t.Errorf("who changed its working-directory error: %+v", r)
	}
}

// --- version checks (GA Part 5) ---

// fakeVersion writes a script at dir/name that runs body.
func fakeVersion(t *testing.T, dir, name, body string) {
	t.Helper()
	path := writeFile(t, filepath.Join(dir, name), "#!/bin/sh\n"+body+"\n")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func verifiedCLI(t *testing.T, home, name, verified string) {
	t.Helper()
	writeCLI(t, home, name, "description: probe\nstart: ["+name+"]\nprocess: { binary: "+name+" }\nverified: \""+verified+"\"\n")
}

func TestDoctor_VersionCheckStatuses(t *testing.T) {
	cases := []struct{ name, body, status, detail string }{
		{"newer", `printf '1.2.3 (fake)\n'`, "warn", "1.2.3, newer than the verified 1.0.0"},
		{"equal", `printf '1.0.0\n'`, "ok", "1.0.0 (verified 1.0.0)"},
		{"missing-segment-equals-zero", `printf '1.0\n'`, "ok", "1.0 (verified 1.0.0)"},
		{"older", `printf 'v0.9.9\n'`, "ok", "0.9.9 (verified 1.0.0)"},
		{"no-token", `printf 'no version here\n'`, "warn", `could not read a version from "probe --version"`},
		{"nonzero-exit", `printf '1.2.3\n'; exit 3`, "warn", "exited with status 3"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := doctorAgents(t) // the shipped CLIs stay ok on their fake versions
			fakeVersion(t, f.bin, "probe", c.body)
			verifiedCLI(t, f.home, "probe", "1.0.0")
			o := f.opts()
			report := doctorJSON(t, o, 0)
			requireDoctorCheck(t, report, "version:probe", c.status, c.detail)
			requireDoctorCheck(t, report, "version:claude", "ok", "(verified 2.1.352)")
		})
	}
}

func TestDoctor_VersionCheckFallsBackToStderr(t *testing.T) {
	f := doctorAgents(t)
	fakeVersion(t, f.bin, "probe", `printf 'probe 1.0.0\n' >&2`)
	verifiedCLI(t, f.home, "probe", "1.0.0")
	requireDoctorCheck(t, doctorJSON(t, f.opts("PATH="+f.bin), 0), "version:probe", "ok", "1.0.0 (verified 1.0.0)")
}

func TestDoctor_VersionProbeTimesOut(t *testing.T) {
	f := doctorAgents(t)
	fakeVersion(t, f.bin, "slow", "/bin/sleep 5")
	verifiedCLI(t, f.home, "slow", "1.0.0")
	start := time.Now()
	report := doctorJSON(t, f.opts("PATH="+f.bin), 0)
	elapsed := time.Since(start)
	requireDoctorCheck(t, report, "version:slow", "warn", `could not read a version from "slow --version": timed out after 2s`)
	if elapsed > 5*time.Second {
		t.Errorf("doctor took %v; the version probe budget is 2s", elapsed)
	}
}

// A helper the version command leaves behind must not hold the probe past the
// budget: the pipe wait is bounded once the command itself has exited.
func TestDoctor_VersionProbeBoundsPipeWait(t *testing.T) {
	f := doctorAgents(t)
	fakeVersion(t, f.bin, "bg", `/bin/sh -c '/bin/sleep 5 &'; printf '1.0.0\n'`)
	verifiedCLI(t, f.home, "bg", "1.0.0")
	start := time.Now()
	report := doctorJSON(t, f.opts(), 0)
	elapsed := time.Since(start)
	requireDoctorCheck(t, report, "version:bg", "ok", "1.0.0 (verified 1.0.0)")
	if elapsed > 1500*time.Millisecond {
		t.Errorf("doctor took %v; the probe must not wait on a helper's output pipe", elapsed)
	}
}

// The cap discards the tail of a chatty version command. A token straddling
// the cap is not complete, so it must not be compared: "1.20" truncated to
// "1.2" would otherwise report OK against a verified 1.2.
func TestDoctor_VersionTokenTruncatedByOutputCapIsNotCompared(t *testing.T) {
	f := doctorAgents(t)
	fakeVersion(t, f.bin, "probe", `printf '%65533s1.20\n' ''`)
	verifiedCLI(t, f.home, "probe", "1.2")
	requireDoctorCheck(t, doctorJSON(t, f.opts(), 0), "version:probe", "warn", "output exceeded 64 KiB")
}

// Bytes dropped after a complete first line do not make its token partial.
func TestDoctor_VersionTokenCompleteWithinTruncatedOutput(t *testing.T) {
	f := doctorAgents(t)
	fakeVersion(t, f.bin, "probe", `printf '1.2.3\n'; printf '%70000s' ''`)
	verifiedCLI(t, f.home, "probe", "1.0.0")
	requireDoctorCheck(t, doctorJSON(t, f.opts(), 0), "version:probe", "warn", "1.2.3, newer than the verified 1.0.0")
}

// R11 § Reading at the output cap, rules 1–3: a truncated first line decides
// the read on its own; stderr is consulted only when stdout has no non-empty
// line and was not truncated.
func TestDoctor_VersionReadingAtTheOutputCap(t *testing.T) {
	cases := []struct{ name, body, verified, detail string }{
		// Rule 3: only whitespace was kept, so the first non-empty stdout line
		// is unknown. Warn naming the cap; the stderr token must not be used.
		{
			"unknown-first-line-does-not-read-stderr",
			`printf '%65536s' ''; printf '1.20\n'; printf 'diagnostic 1.2\n' >&2`,
			"1.2",
			"output exceeded 64 KiB",
		},
		// Rule 2: the kept bytes show the token ends (a '.' followed by a
		// space), even though the line runs past the cap.
		{
			"token-end-visible-on-a-long-line",
			`printf 'CLI 1.20. Build '; printf '%70000s' ''`,
			"1.0.0",
			"1.20, newer than the verified 1.0.0",
		},
		// Rule 2: a '.' that is the last kept byte may be a cut-off segment.
		{
			"trailing-dot-at-the-cap-is-unreliable",
			`printf '%65534s' ''; printf '1.2.0'`,
			"1.2",
			"output exceeded 64 KiB",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := doctorAgents(t)
			fakeVersion(t, f.bin, "probe", c.body)
			verifiedCLI(t, f.home, "probe", c.verified)
			requireDoctorCheck(t, doctorJSON(t, f.opts(), 0), "version:probe", "warn", c.detail)
		})
	}
}

// Rule 3: a complete first stdout line with no token ends the read; a version
// printed to stderr is not consulted.
func TestDoctor_VersionCompleteFirstLineWithoutTokenDoesNotReadStderr(t *testing.T) {
	f := doctorAgents(t)
	fakeVersion(t, f.bin, "probe", `printf 'banner line\n'; printf '1.2.3\n' >&2`)
	verifiedCLI(t, f.home, "probe", "1.0.0")
	requireDoctorCheck(t, doctorJSON(t, f.opts(), 0), "version:probe", "warn", "no version in the output")
}

// Rule 1: an untruncated stream's last line counts as complete even without a
// trailing newline.
func TestDoctor_VersionExactEOFIsComplete(t *testing.T) {
	f := doctorAgents(t)
	fakeVersion(t, f.bin, "probe", `printf '1.2.3'`)
	verifiedCLI(t, f.home, "probe", "1.0.0")
	requireDoctorCheck(t, doctorJSON(t, f.opts(), 0), "version:probe", "warn", "1.2.3, newer than the verified 1.0.0")
}

// Rule 4: the fallback to stderr applies when stdout is empty and untruncated.
func TestDoctor_VersionEmptyStdoutFallsBackToStderr(t *testing.T) {
	f := doctorAgents(t)
	fakeVersion(t, f.bin, "probe", `printf 'probe 1.0.0\n' >&2`)
	verifiedCLI(t, f.home, "probe", "1.0.0")
	requireDoctorCheck(t, doctorJSON(t, f.opts(), 0), "version:probe", "ok", "1.0.0 (verified 1.0.0)")
}

func TestDoctor_VersionComparisonDoesNotSaturate(t *testing.T) {
	f := doctorAgents(t)
	fakeVersion(t, f.bin, "huge", `printf '100000000000000000000.1\n'`)
	verifiedCLI(t, f.home, "huge", "99999999999999999999.1")
	report := doctorJSON(t, f.opts(), 0)
	requireDoctorCheck(t, report, "version:huge", "warn", "newer than the verified 99999999999999999999.1")
}

func TestDoctor_VersionRowNeedsInstalledAndVerified(t *testing.T) {
	f := doctorAgents(t)
	verifiedCLI(t, f.home, "ghost", "1.0.0") // no ghost binary on PATH
	writeCLI(t, f.home, "untracked", "description: u\nstart: [untracked]\n")
	f.agent("untracked") // installed, but no verified
	report := doctorJSON(t, f.opts("PATH="+f.bin), 0)
	for _, c := range report.Checks {
		if c.Name == "version:ghost" || c.Name == "version:untracked" {
			t.Errorf("unexpected row %+v: only installed CLIs with verified get one", c)
		}
	}
}

func TestDoctor_VersionRowComesAfterEnvAndBeforeFiles(t *testing.T) {
	f := doctorAgents(t)
	writeCLI(t, f.home, "moonshot", moonshotDef+"verified: \"1.0.0\"\n")
	report := doctorJSON(t, f.opts("PATH="+f.bin), 0)
	index := map[string]int{}
	for i, c := range report.Checks {
		index[c.Name] = i
	}
	if !(index["env:moonshot"] < index["version:claude"] && index["version:claude"] < index["files:clis"]) {
		t.Errorf("version row is out of place: %v", report.Checks)
	}
}

func TestDoctor_InvalidVerifiedIsSkippedWithTheFieldNamed(t *testing.T) {
	// A fake claude and an isolated PATH keep this test independent of the
	// host's agent CLIs: the built-in session preset needs claude to resolve.
	f := newFake(t)
	f.agent("claude")
	path := writeCLI(t, f.home, "badver", "description: b\nstart: [badver]\nverified: v1\n")
	report := doctorJSON(t, f.opts("PATH="+f.bin), 0)
	requireDoctorCheck(t, report, "files:clis", "warn", path)
	requireDoctorCheck(t, report, "files:clis", "warn", "verified")
}

func TestDocs_CLIMatrixMatchesShippedDefinitions(t *testing.T) {
	page := readFile(t, filepath.Join("..", "..", "..", "docs", "site", "clis.md"))
	files, err := filepath.Glob(filepath.Join("..", "..", "internal", "clis", "shipped", "*.yaml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no shipped definitions: %v", err)
	}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".yaml")
		var def struct {
			Process  struct{ Binary string }
			Verified string
		}
		if err := yaml.Unmarshal([]byte(readFile(t, file)), &def); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		row := ""
		for _, line := range strings.Split(page, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "| `"+name+"` |") {
				row = strings.TrimSpace(line)
				break
			}
		}
		if row == "" {
			t.Errorf("docs/site/clis.md has no row for shipped CLI %s", name)
			continue
		}
		cells := strings.Split(strings.Trim(row, "|"), "|")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		if binary := cells[1]; binary != "`"+def.Process.Binary+"`" {
			t.Errorf("%s row binary cell = %q, want %q", name, binary, "`"+def.Process.Binary+"`")
		}
		if verified := cells[len(cells)-1]; verified != def.Verified {
			t.Errorf("%s row verified cell = %q, want %q", name, verified, def.Verified)
		}
	}
}

func TestDoctor_Usage(t *testing.T) {
	for _, arg := range []string{"extra", "--bogus"} {
		r := run(t, "doctor", arg, "--json")
		code, _ := errorEnvelope(t, r)
		if r.exit != 2 || code != "usage" || !strings.HasPrefix(r.stderr, "gig: ") {
			t.Errorf("doctor %s: %+v, error code %q", arg, r, code)
		}
	}
}

func TestDoctor_AuthChecks(t *testing.T) {
	f := doctorAgents(t, "agy") // agy uninstalled
	// Make claude fail `claude auth status` -> unauthenticated
	writeFile(t, filepath.Join(f.bin, "claude"), "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then printf 'claude 0.0.1\\n'; exit 0; fi\nif [ \"$1\" = \"auth\" ] && [ \"$2\" = \"status\" ]; then exit 1; fi\nexit 0\n")
	if err := os.Chmod(filepath.Join(f.bin, "claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Make pi ready via file
	writeFile(t, filepath.Join(f.home, ".pi", "agent", "auth.json"), "{}")
	// Custom installed CLI with no auth.check -> omitted
	f.cli("noauth", "stdin", "")
	// Custom installed CLI with auth.check failing and NO login command -> "not signed in"
	f.agent("nologin")
	writeFile(t, filepath.Join(f.bin, "nologin"), "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then printf 'nologin 0.0.1\\n'; exit 0; fi\nexit 1\n")
	if err := os.Chmod(filepath.Join(f.bin, "nologin"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeCLI(t, f.home, "nologin", "description: nologin\nstart: [nologin]\nauth: { check: { argv: [nologin, check] } }\n")

	// Preset uses claude (session), pi (worker), noauth (fast), nologin (review).
	// codex is installed but unused; agy is uninstalled and unused.
	writePreset(t, f.home, "authmix", `roles:
  session: { cli: claude }
  worker:  { cli: pi }
  fast:    { cli: noauth }
  review:  { cli: nologin }
`)
	writeConfig(t, f.home, "preset: authmix\n")

	o := f.opts(
		"PATH="+f.bin,
		"ANTHROPIC_API_KEY=", "OPENAI_API_KEY=", "GEMINI_API_KEY=",
		"GOOGLE_APPLICATION_CREDENTIALS=", "OPENROUTER_API_KEY=",
		"CLAUDE_CONFIG_DIR=", "PI_CODING_AGENT_DIR=",
	)

	report := doctorJSON(t, o, 0) // non-fatal even with unauthenticated CLIs
	requireDoctorCheck(t, report, "auth:claude", "warn", "not signed in; run claude auth login")
	requireDoctorCheck(t, report, "auth:pi", "ok", "ready (file)")
	requireDoctorCheck(t, report, "auth:nologin", "warn", "not signed in")
	for _, c := range report.Checks {
		if c.Name == "auth:nologin" && strings.Contains(c.Detail, "run") {
			t.Errorf("auth:nologin detail = %q, want no run hint when login is unset", c.Detail)
		}
		if c.Name == "auth:codex" || c.Name == "auth:agy" || c.Name == "auth:noauth" {
			t.Errorf("unexpected auth check %+v", c)
		}
	}

	// Ordering: auth:<cli> is after version:/events: and before files:clis.
	index := map[string]int{}
	for i, c := range report.Checks {
		index[c.Name] = i
	}
	if !(index["version:pi"] < index["auth:claude"] && index["auth:claude"] < index["auth:pi"] && index["auth:pi"] < index["files:clis"]) {
		t.Errorf("auth row order wrong: %v", report.Checks)
	}

	// Help text mentions auth:<cli>.
	help := run(t, "doctor", "--help").stdout
	if !strings.Contains(help, "auth:<cli>") {
		t.Errorf("doctor --help lacks auth:<cli>:\n%s", help)
	}

	// Removed working directory -> empty roster -> no auth:<cli> rows.
	oRem := o
	oRem.env = append(slices.Clone(o.env), "PATH="+f.bin+":/usr/bin:/bin")
	rem := runFromRemovedWorkingDirectory(t, oRem, "doctor", "--json")
	remReport := parseDoctorJSON(t, rem, true)
	for _, c := range remReport.Checks {
		if strings.HasPrefix(c.Name, "auth:") {
			t.Errorf("unexpected auth check without working directory: %+v", c)
		}
	}
}

func TestDoctor_InstallAndUpgradeHints(t *testing.T) {
	// claude (unused under codex preset) and codex (used) are missing -> warn and fail install hints.
	// pi is installed at newer version (9.9.9 > 1.10.0), agy at equal (1.6.1 == 1.6.1), kimi at older (0.0.1 < 2.10.1).
	f := doctorAgents(t, "claude", "codex")
	fakeVersion(t, f.bin, "agy", `printf 'agy 1.6.1\n'`)
	fakeVersion(t, f.bin, "pi", `printf 'pi 9.9.9\n'`)

	// User CLIs: noinstall (missing, no install block), upgradeonly (missing, no install argv),
	// customold (installed at 0.5.0 < 1.0.0, install-only method without upgrade).
	writeCLI(t, f.home, "noinstall", "description: no install\nstart: [noinstall]\n")
	writeCLI(t, f.home, "upgradeonly", "description: upgrade only\nstart: [upgradeonly]\ninstall: { methods: [{ manager: brew, upgrade: [brew, upgrade, upgradeonly] }] }\n")
	fakeVersion(t, f.bin, "customold", `printf '0.5.0\n'`)
	writeCLI(t, f.home, "customold", "description: custom old\nstart: [customold]\nprocess: { binary: customold }\nverified: \"1.0.0\"\ninstall: { methods: [{ manager: brew, install: [brew, install, customold] }] }\n")

	writeConfig(t, f.home, "preset: codex\n")
	o := f.opts(
		"PATH="+f.bin,
		"OPENAI_API_KEY=", "ANTHROPIC_API_KEY=",
		"GOOGLE_APPLICATION_CREDENTIALS=", "GEMINI_API_KEY=",
		"COPILOT_GITHUB_TOKEN=", "GH_TOKEN=", "GITHUB_TOKEN=",
		"KIMI_API_KEY=", "MOONSHOT_API_KEY=", "OPENROUTER_API_KEY=",
	)

	report := doctorJSON(t, o, 1)
	requireDoctorCheck(t, report, "cli:claude", "warn", "; run gig clis install claude")
	requireDoctorCheck(t, report, "cli:codex", "fail", "; run gig clis install codex")
	requireDoctorCheck(t, report, "version:kimi", "ok", "0.0.1 (verified 2.10.1); run gig clis upgrade kimi")

	for _, c := range report.Checks {
		switch c.Name {
		case "cli:noinstall", "cli:upgradeonly":
			if strings.Contains(c.Detail, "run gig clis install") {
				t.Errorf("%s should not get an install hint: %+v", c.Name, c)
			}
		case "version:agy":
			if c.Status != "ok" || c.Detail != "1.6.1 (verified 1.6.1)" {
				t.Errorf("version:agy = %+v, want equal version with no hint", c)
			}
		case "version:pi":
			if c.Status != "warn" || strings.Contains(c.Detail, "run gig clis upgrade") {
				t.Errorf("version:pi = %+v, want warn with no hint", c)
			}
		case "version:customold":
			if c.Status != "ok" || c.Detail != "0.5.0 (verified 1.0.0)" {
				t.Errorf("version:customold = %+v, want ok with no hint", c)
			}
		}
	}

	human := doctorResult(t, o, 1)
	if !strings.Contains(human.stdout, "; run gig clis install claude") ||
		!strings.Contains(human.stdout, "; run gig clis install codex") ||
		!strings.Contains(human.stdout, "; run gig clis upgrade kimi") {
		t.Errorf("human doctor missing hints:\n%s", human.stdout)
	}

	help := run(t, "doctor", "--help").stdout
	if !strings.Contains(help, "gig clis install") || !strings.Contains(help, "gig clis upgrade") {
		t.Errorf("doctor --help lacks install/upgrade hints:\n%s", help)
	}
}

func TestDoctor_LegacyHooksDirNote(t *testing.T) {
	t.Run("absent hooks.d omitted", func(t *testing.T) {
		f := doctorAgents(t)
		o := f.opts("PATH=" + f.bin)
		report := doctorJSON(t, o, 0)
		requireDoctorCheck(t, report, "files:context.d", "ok", "all read")
		for _, c := range report.Checks {
			if c.Name == "files:hooks.d" {
				t.Errorf("unexpected files:hooks.d row when hooks.d is absent: %+v", c)
			}
		}
	})

	t.Run("legacy entry warns non-fatally", func(t *testing.T) {
		f := doctorAgents(t)
		o := f.opts("PATH=" + f.bin)
		writeFile(t, legacyHookFilePath(o.home, "hexokit"), "argv: [claude]\n")
		report := doctorJSON(t, o, 0)
		requireDoctorCheck(t, report, "files:context.d", "ok", "all read")
		requireDoctorCheck(t, report, "files:hooks.d", "warn", "hexokit")
		requireDoctorCheck(t, report, "files:hooks.d", "warn", "gig context add")
	})

	t.Run("malformed legacy file warns under files:hooks.d only", func(t *testing.T) {
		f := doctorAgents(t)
		o := f.opts("PATH=" + f.bin)
		bad := writeFile(t, legacyHookFilePath(o.home, "broken"), "argv: []\n")
		report := doctorJSON(t, o, 0)
		requireDoctorCheck(t, report, "files:context.d", "ok", "all read")
		requireDoctorCheck(t, report, "files:hooks.d", "warn", "skipping "+bad)
	})

	t.Run("dangling legacy hooks.d symlink warns non-fatally", func(t *testing.T) {
		f := doctorAgents(t)
		o := f.opts("PATH=" + f.bin)
		root := filepath.Join(o.home, ".config", "gig")
		mkdir(t, root)
		if err := os.Symlink("missing", filepath.Join(root, "hooks.d")); err != nil {
			t.Fatal(err)
		}
		report := doctorJSON(t, o, 0)
		requireDoctorCheck(t, report, "files:context.d", "ok", "all read")
		requireDoctorCheck(t, report, "files:hooks.d", "warn", filepath.Join(root, "hooks.d"))
	})
}
