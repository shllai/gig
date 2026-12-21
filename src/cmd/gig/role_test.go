package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// roleEntry mirrors one `gig role ls --json` element.
type roleEntry struct {
	Name   string   `json:"name"`
	Source string   `json:"source"`
	By     []string `json:"by"`
	About  string   `json:"about"`
}

// roleEnvelope is the success envelope of a `gig role` command.
type roleEnvelope struct {
	Schema   int             `json:"schema"`
	Result   json.RawMessage `json:"result"`
	Sources  json.RawMessage `json:"sources"`
	Warnings []string        `json:"warnings"`
}

// roleOK runs `gig role <args> --json`, requires exit 0 and decodes stdout.
func roleOK(t *testing.T, o opts, args ...string) (roleEnvelope, result) {
	t.Helper()
	r := runEnv(t, o, append(append([]string{"role"}, args...), "--json")...)
	if r.exit != 0 {
		t.Fatalf("gig role %v: exit %d, stderr %q, stdout %q", args, r.exit, r.stderr, r.stdout)
	}
	var env roleEnvelope
	if err := json.Unmarshal([]byte(r.stdout), &env); err != nil {
		t.Fatalf("gig role %v: stdout is not one JSON object: %v\n%s", args, err, r.stdout)
	}
	if env.Schema != 1 || env.Sources != nil || env.Warnings == nil {
		t.Errorf("gig role %v: envelope = %s; want schema 1, no sources, warnings array", args, r.stdout)
	}
	return env, r
}

func roleList(t *testing.T, o opts) []roleEntry {
	t.Helper()
	env, _ := roleOK(t, o, "ls")
	var list []roleEntry
	if err := json.Unmarshal(env.Result, &list); err != nil {
		t.Fatalf("role ls result is not an array: %v\n%s", err, env.Result)
	}
	return list
}

func roleNames(list []roleEntry) []string {
	var out []string
	for _, e := range list {
		out = append(out, e.Name)
	}
	return out
}

// roleFilePath is where a tool's registrations live under home.
func roleFilePath(home, tool string) string {
	return filepath.Join(home, ".config", "gig", "roles.d", tool+".yaml")
}

func writeRoles(t *testing.T, home, tool, body string) string {
	t.Helper()
	return writeFile(t, roleFilePath(home, tool), body)
}

var shippedRoleNames = []string{"session", "orchestrator", "worker", "review", "fast"}

// R4: the five shipped roles come first, in shipped order, owned by gig.
func TestRoleLs_ShippedRoles(t *testing.T) {
	list := roleList(t, opts{})
	want := []roleEntry{
		{"session", "shipped", []string{"gig"}, "who you talk to"},
		{"orchestrator", "shipped", []string{"gig"}, "who coordinates the work"},
		{"worker", "shipped", []string{"gig"}, "who does the work"},
		{"review", "shipped", []string{"gig"}, "who checks the work"},
		{"fast", "shipped", []string{"gig"}, "who does the small stuff"},
	}
	if !reflect.DeepEqual(list, want) {
		t.Errorf("role ls = %+v\nwant     %+v", list, want)
	}
}

// R4: a role registered by two tools is one entry with both owners; about is
// the first non-empty one in tool-name order.
func TestRoleLs_RegisteredRolesAndOwners(t *testing.T) {
	home := t.TempDir()
	writeRoles(t, home, "hexokit", "roles:\n  triage: { about: \"hexokit's triage\" }\n  operator: { about: \"the operator chat\" }\n")
	writeRoles(t, home, "fab", "roles:\n  triage: {}\n  ship: {}\n")
	list := roleList(t, opts{home: home})
	if got, want := roleNames(list), append(append([]string{}, shippedRoleNames...), "operator", "ship", "triage"); !reflect.DeepEqual(got, want) {
		t.Fatalf("names = %v, want %v", got, want)
	}
	byName := map[string]roleEntry{}
	for _, e := range list {
		byName[e.Name] = e
	}
	if got, want := byName["triage"], (roleEntry{"triage", "registered", []string{"fab", "hexokit"}, "hexokit's triage"}); !reflect.DeepEqual(got, want) {
		t.Errorf("triage = %+v, want %+v", got, want)
	}
	if got, want := byName["ship"], (roleEntry{"ship", "registered", []string{"fab"}, ""}); !reflect.DeepEqual(got, want) {
		t.Errorf("ship = %+v, want %+v", got, want)
	}
}

// R4: aligned NAME / SOURCE / BY / ABOUT columns under a header row.
func TestRoleLs_HumanColumns(t *testing.T) {
	home := t.TempDir()
	writeRoles(t, home, "fab", "roles:\n  triage: { about: sorts }\n")
	writeRoles(t, home, "hexokit", "roles:\n  triage: {}\n")
	r := runEnv(t, opts{home: home}, "role", "ls")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	lines := strings.Split(strings.TrimRight(r.stdout, "\n"), "\n")
	rows := []struct{ name, source, by, about string }{
		{"NAME", "SOURCE", "BY", "ABOUT"},
		{"session", "shipped", "gig", "who you talk to"},
		{"orchestrator", "shipped", "gig", "who coordinates the work"},
		{"worker", "shipped", "gig", "who does the work"},
		{"review", "shipped", "gig", "who checks the work"},
		{"fast", "shipped", "gig", "who does the small stuff"},
		{"triage", "registered", "fab,hexokit", "sorts"},
	}
	if len(lines) != len(rows) {
		t.Fatalf("want %d lines, got %d:\n%s", len(rows), len(lines), r.stdout)
	}
	aboutCol := -1
	for i, w := range rows {
		re := regexp.MustCompile(`^` + w.name + ` {2,}` + w.source + ` {2,}` + regexp.QuoteMeta(w.by) + ` {2,}` + w.about + `$`)
		if !re.MatchString(lines[i]) {
			t.Errorf("line %d = %q, want %v", i, lines[i], w)
			continue
		}
		col := strings.LastIndex(lines[i], w.about)
		if aboutCol == -1 {
			aboutCol = col
		} else if col != aboutCol {
			t.Errorf("line %d: ABOUT at column %d, others at %d", i, col, aboutCol)
		}
	}
}

// R5: add is idempotent, writes only the tool's own file, and replaces about.
func TestRoleAdd_IdempotentAndOnlyItsOwnFile(t *testing.T) {
	home := t.TempDir()
	other := writeRoles(t, home, "hexokit", "roles:\n  operator: {}\n")
	otherBefore := readFile(t, other)
	o := opts{home: home}

	r := runEnv(t, o, "role", "add", "triage", "--by", "fab")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	path := roleFilePath(home, "fab")
	if want := `registered role "triage" for "fab" (` + path + ")\n"; r.stdout != want {
		t.Errorf("stdout = %q, want %q", r.stdout, want)
	}
	first := readFile(t, path)
	if r := runEnv(t, o, "role", "add", "triage", "--by", "fab"); r.exit != 0 {
		t.Fatalf("second add: exit %d, stderr %q", r.exit, r.stderr)
	}
	if got := readFile(t, path); got != first {
		t.Errorf("re-adding changed the file:\n%s\n---\n%s", first, got)
	}
	if readFile(t, other) != otherBefore {
		t.Error("add touched another tool's file")
	}
	if got := dirFiles(t, filepath.Dir(path)); !reflect.DeepEqual(got, []string{"fab.yaml", "hexokit.yaml"}) {
		t.Errorf("roles.d holds %v", got)
	}

	// A different --about replaces the stored one.
	roleOK(t, o, "add", "triage", "--by", "fab", "--about", "sorts things")
	env, _ := roleOK(t, o, "add", "triage", "--by", "fab", "--about", "sorts better")
	var e roleEntry
	if err := json.Unmarshal(env.Result, &e); err != nil {
		t.Fatal(err)
	}
	if want := (roleEntry{"triage", "registered", []string{"fab"}, "sorts better"}); !reflect.DeepEqual(e, want) {
		t.Errorf("add result = %+v, want the role's ls entry %+v", e, want)
	}
}

// R5: --about may be exactly 256 characters.
func TestRoleAdd_AboutLimit(t *testing.T) {
	o := opts{home: t.TempDir()}
	if r := runEnv(t, o, "role", "add", "a", "--by", "fab", "--about", strings.Repeat("x", 256)); r.exit != 0 {
		t.Errorf("256 characters: exit %d, stderr %q", r.exit, r.stderr)
	}
	r := runEnv(t, o, "role", "add", "b", "--by", "fab", "--about", strings.Repeat("x", 257))
	if r.exit != 2 || r.stdout != "" || !strings.Contains(r.stderr, "256") {
		t.Errorf("257 characters: exit %d, stdout %q, stderr %q", r.exit, r.stdout, r.stderr)
	}
}

// R5: bad input is a usage error (exit 2) and writes nothing; --json prints
// the error envelope.
func TestRoleAdd_UsageErrors(t *testing.T) {
	cases := [][]string{
		{"role", "add", "triage"},                                   // no --by
		{"role", "add", "--by", "fab"},                              // no role
		{"role", "add", "a", "b", "--by", "fab"},                    // two roles
		{"role", "add", "bad/name", "--by", "fab"},                  // invalid role
		{"role", "add", "triage", "--by", "bad/tool"},               // invalid tool
		{"role", "add", "triage", "--by", "fab", "--about", "a\nb"}, // multi-line about
	}
	for _, args := range cases {
		home := t.TempDir()
		r := runEnv(t, opts{home: home}, args...)
		if r.exit != 2 || r.stdout != "" || r.stderr == "" {
			t.Errorf("gig %v: exit %d, stdout %q, stderr %q; want exit 2, stderr only", args, r.exit, r.stdout, r.stderr)
		}
		if exists(filepath.Join(home, ".config", "gig", "roles.d")) {
			t.Errorf("gig %v wrote roles.d", args)
		}
		r = runEnv(t, opts{home: home}, append(append([]string{}, args...), "--json")...)
		if code, msg := errorEnvelope(t, r); r.exit != 2 || code != "usage" || msg == "" {
			t.Errorf("gig %v --json: exit %d, code %q, message %q", args, r.exit, code, msg)
		}
	}
}

// R5: a shipped role cannot be registered: exit 1, nothing written.
func TestRoleAdd_RefusesShippedRole(t *testing.T) {
	for _, role := range []string{"review", "orchestrator"} {
		t.Run(role, func(t *testing.T) {
			home := t.TempDir()
			args := []string{"role", "add", role, "--by", "fab"}
			want := `"` + role + `" is a shipped role and cannot be registered`
			r := runEnv(t, opts{home: home}, args...)
			if r.exit != 1 || r.stdout != "" || !strings.Contains(r.stderr, want) {
				t.Errorf("exit %d, stdout %q, stderr %q", r.exit, r.stdout, r.stderr)
			}
			r = runEnv(t, opts{home: home}, append(args, "--json")...)
			if code, msg := errorEnvelope(t, r); r.exit != 1 || code != "operational" || msg != want {
				t.Errorf("--json: exit %d, code %q, message %q", r.exit, code, msg)
			}
			if exists(filepath.Join(home, ".config", "gig", "roles.d")) {
				t.Error("a refused add must not write")
			}
		})
	}
}

func TestRoleAdd_RefusesCommandNames(t *testing.T) {
	for _, name := range []string{"run", "doctor", "context", "hook", "hooks", "events", "help-dump", "help", "completion", "__complete", "__completeNoDesc"} {
		t.Run(name, func(t *testing.T) {
			o := opts{home: t.TempDir(), env: []string{"PATH=" + t.TempDir()}}
			args := []string{"role", "add", name, "--by", "t"}
			message := fmt.Sprintf("%q is a gig command and cannot be registered as a role", name)
			assertNameError(t, runEnv(t, o, args...), 1, "", message)
			if exists(filepath.Dir(roleFilePath(o.home, "t"))) {
				t.Error("a refused add must not create roles.d")
			}
			assertNameError(t, runEnv(t, o, append(args, "--json")...), 1, "operational", message)
			if exists(filepath.Dir(roleFilePath(o.home, "t"))) {
				t.Error("a refused JSON add must not create roles.d")
			}
		})
	}
}

func TestRole_PreexistingCommandName(t *testing.T) {
	f := newFake(t)
	f.agent("claude")
	o := f.opts()
	const initial = "roles: {models: {about: old registration}}\n"
	path := writeRoles(t, o.home, "t", initial)
	assertNameError(t, runEnv(t, o, "role", "add", "models", "--by", "t"), 1, "",
		`"models" is a gig command and cannot be registered as a role`)
	if got := readFile(t, path); got != initial {
		t.Errorf("a refused add changed the file to %q, want %q", got, initial)
	}

	env, r := whoJSON(t, o, "models")
	if !env.Result.Registered || r.stderr != "" || len(env.Warnings) != 0 {
		t.Errorf("registered %v, stderr %q, warnings %v", env.Result.Registered, r.stderr, env.Warnings)
	}
	if list := roleNames(roleList(t, o)); !contains(list, "models") {
		t.Errorf("role ls = %v, want it to list models", list)
	}
	if roster := runEnv(t, o, "who", "--all"); roster.exit != 0 || roster.stderr != "" ||
		!regexp.MustCompile(`(?m)^models\s+claude\s+`).MatchString(roster.stdout) {
		t.Errorf("gig who --all = %+v, want a models row with no warning", roster)
	}
	if got := runEnv(t, o, "run", "models"); got != (result{stdout: "out", stderr: "err"}) || !f.ran() {
		t.Errorf("gig run models = %+v, want the agent's output and exit 0", got)
	}

	roleOK(t, o, "add", "triage", "--by", "t")
	roleOK(t, o, "rm", "models", "--by", "t")
	if got := roleNames(roleList(t, o)); !reflect.DeepEqual(got, append(shippedRoleNames, "triage")) {
		t.Errorf("role ls = %v, want the shipped roles plus only triage", got)
	}
}

// R6: rm removes the pair, deletes the file when it was the last role, and
// reports what it did.
func TestRoleRm_RemovesAndDeletesEmptyFile(t *testing.T) {
	home := t.TempDir()
	writeRoles(t, home, "fab", "roles:\n  a: {}\n  b: {}\n")
	o := opts{home: home}

	r := runEnv(t, o, "role", "rm", "a", "--by", "fab")
	if r.exit != 0 || r.stdout != "removed role \"a\" for \"fab\"\n" || r.stderr != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q", r.exit, r.stdout, r.stderr)
	}
	if got := roleNames(roleList(t, o)); !reflect.DeepEqual(got, append(append([]string{}, shippedRoleNames...), "b")) {
		t.Errorf("after rm a: %v", got)
	}
	env, _ := roleOK(t, o, "rm", "b", "--by", "fab")
	var res struct {
		Name    string `json:"name"`
		By      string `json:"by"`
		Removed bool   `json:"removed"`
	}
	if err := json.Unmarshal(env.Result, &res); err != nil {
		t.Fatal(err)
	}
	if res.Name != "b" || res.By != "fab" || !res.Removed {
		t.Errorf("rm result = %+v", res)
	}
	if exists(roleFilePath(home, "fab")) {
		t.Error("roles.d/fab.yaml must be deleted when its last role goes")
	}
}

// R6: a role other tools still register stays known after one owner leaves.
func TestRoleRm_OtherOwnerKeepsTheRole(t *testing.T) {
	home := t.TempDir()
	writeRoles(t, home, "fab", "roles:\n  triage: {}\n")
	writeRoles(t, home, "hexokit", "roles:\n  triage: {}\n")
	o := opts{home: home}
	r := runEnv(t, o, "role", "rm", "triage", "--by", "fab")
	if r.exit != 0 || r.stderr != "" {
		t.Fatalf("exit %d, stderr %q", r.exit, r.stderr)
	}
	for _, e := range roleList(t, o) {
		if e.Name == "triage" && !reflect.DeepEqual(e.By, []string{"hexokit"}) {
			t.Errorf("triage = %+v", e)
		}
	}
}

func TestRoleRm_Errors(t *testing.T) {
	home := t.TempDir()
	writeRoles(t, home, "fab", "roles:\n  a: {}\n")
	o := opts{home: home}
	for _, c := range []struct {
		args []string
		exit int
		want string
	}{
		{[]string{"ghost", "--by", "fab"}, 1, `role "ghost" is not registered by "fab"`},
		{[]string{"a", "--by", "nobody"}, 1, `role "a" is not registered by "nobody"`},
		{[]string{"review", "--by", "fab"}, 1, "shipped"},
		{[]string{"a"}, 2, "--by"},
		{[]string{"bad/name", "--by", "fab"}, 2, "bad/name"},
		{[]string{"a", "--by", "bad/tool"}, 2, "bad/tool"},
	} {
		r := runEnv(t, o, append([]string{"role", "rm"}, c.args...)...)
		if r.exit != c.exit || r.stdout != "" || !strings.Contains(r.stderr, c.want) {
			t.Errorf("rm %v: exit %d, stdout %q, stderr %q; want exit %d naming %q", c.args, r.exit, r.stdout, r.stderr, c.exit, c.want)
		}
	}
	if !strings.Contains(readFile(t, roleFilePath(home, "fab")), "a:") {
		t.Error("a failed rm must not change the file")
	}
}

// R2, R3: a registered role is a valid preset key (refused before the add)
// and resolves as a registered role without a warning.
func TestRole_RegistrationMakesItValidAndKnown(t *testing.T) {
	home := t.TempDir()
	o := opts{home: home}

	before := runEnv(t, o, "preset", "set", "p", "triage.cli", "codex")
	if before.exit != 1 || !strings.Contains(before.stderr, `roles.triage: "triage" is not a known role (known: session, orchestrator, worker, review, fast)`) {
		t.Errorf("before add: exit %d, stderr %q", before.exit, before.stderr)
	}
	if exists(presetPath(home, "p")) {
		t.Error("a refused preset set must not write")
	}

	roleOK(t, o, "add", "triage", "--by", "fab")
	if r := runEnv(t, o, "preset", "set", "p", "triage.cli", "codex"); r.exit != 0 || !exists(presetPath(home, "p")) {
		t.Errorf("after add: exit %d, stderr %q", r.exit, r.stderr)
	}

	env, r := whoJSON(t, o, "triage")
	if !env.Result.Registered || r.stderr != "" || len(env.Warnings) != 0 {
		t.Errorf("registered %v, stderr %q, warnings %v", env.Result.Registered, r.stderr, env.Warnings)
	}
	// A registered role takes the worker's CLI entry (claude: sonnet/high).
	if got := env.Result; got.CLI != "claude" || got.Model != "sonnet" || got.Effort != "high" {
		t.Errorf("triage = %s/%s/%s, want the worker entry claude/sonnet/high", got.CLI, got.Model, got.Effort)
	}
	if h := runEnv(t, o, "who", "triage"); !regexp.MustCompile(`(?m)^role {2,}triage {2,}registered$`).MatchString(h.stdout) {
		t.Errorf("human who:\n%s", h.stdout)
	}
	if h := runEnv(t, o, "who", "review"); !regexp.MustCompile(`(?m)^role {2,}review {2,}shipped$`).MatchString(h.stdout) {
		t.Errorf("human who for a shipped role:\n%s", h.stdout)
	}
}

// R3: every preset write checks role keys against shipped + registered roles.
func TestRole_PresetWritesUseKnownRoles(t *testing.T) {
	home := t.TempDir()
	o := opts{home: home}
	roleOK(t, o, "add", "triage", "--by", "fab")
	put := runEnv(t, opts{home: home, stdin: `{"roles":{"triage":{"cli":"codex"}}}`}, "preset", "put", "viaput")
	if put.exit != 0 {
		t.Errorf("put with a registered role: exit %d, stderr %q", put.exit, put.stderr)
	}
	bad := runEnv(t, opts{home: home, stdin: `{"roles":{"ghost":{"cli":"codex"}}}`}, "preset", "put", "bad")
	if bad.exit != 1 || !strings.Contains(bad.stderr, `"ghost" is not a known role (known: session, orchestrator, worker, review, fast, triage)`) {
		t.Errorf("put with an unknown role: exit %d, stderr %q", bad.exit, bad.stderr)
	}
	if r := runEnv(t, o, "preset", "cp", "viaput", "copy"); r.exit != 0 {
		t.Errorf("cp: exit %d, stderr %q", r.exit, r.stderr)
	}
	if r := runEnv(t, o, "preset", "unset", "viaput", "triage.cli"); r.exit != 0 {
		t.Errorf("unset: exit %d, stderr %q", r.exit, r.stderr)
	}
	roleOK(t, o, "rm", "triage", "--by", "fab")
	if r := runEnv(t, o, "preset", "set", "again", "triage.cli", "codex"); r.exit != 1 {
		t.Errorf("after rm the role is unknown again: exit %d, stderr %q", r.exit, r.stderr)
	}
	if r := runEnv(t, o, "preset", "cp", "copy", "copy2"); r.exit != 1 {
		t.Errorf("cp of a preset assigning a role that is gone: exit %d, stderr %q", r.exit, r.stderr)
	}
}

// R6: removing the last registration while user presets still assign the role
// succeeds with a warning that names them; presets are not edited.
func TestRoleRm_WarnsWhenPresetsStillAssignTheRole(t *testing.T) {
	home := t.TempDir()
	o := opts{home: home}
	roleOK(t, o, "add", "triage", "--by", "fab")
	roleOK(t, o, "add", "triage", "--by", "hexokit")
	for _, p := range []string{"b", "a"} {
		if r := runEnv(t, o, "preset", "set", p, "triage.cli", "codex"); r.exit != 0 {
			t.Fatalf("preset set %s: exit %d, stderr %q", p, r.exit, r.stderr)
		}
	}
	before := readFile(t, presetPath(home, "a"))

	// hexokit still owns it: no warning yet.
	if r := runEnv(t, o, "role", "rm", "triage", "--by", "fab"); r.exit != 0 || r.stderr != "" {
		t.Fatalf("first rm: exit %d, stderr %q", r.exit, r.stderr)
	}
	env, r := roleOK(t, o, "rm", "triage", "--by", "hexokit")
	const warn = `role "triage" is no longer known; user presets still assign it: a, b`
	if !strings.Contains(r.stderr, "warning: "+warn) || len(env.Warnings) != 1 || env.Warnings[0] != warn {
		t.Errorf("stderr %q, warnings %v; want %q", r.stderr, env.Warnings, warn)
	}
	if readFile(t, presetPath(home, "a")) != before {
		t.Error("rm edited a preset")
	}
	if exists(roleFilePath(home, "fab")) || exists(roleFilePath(home, "hexokit")) {
		t.Error("the role files must be gone")
	}
	if w := runEnv(t, o, "who", "triage"); !strings.Contains(w.stderr, `role "triage" is not registered; resolving it as a worker`) {
		t.Errorf("who after rm: stderr %q", w.stderr)
	}
}

// R1: a malformed or partly invalid roles.d/ file warns and never fails a lookup.
func TestRole_MalformedRegistrationFileWarnsButLookupsWork(t *testing.T) {
	home := t.TempDir()
	writeRoles(t, home, "bad", ": : :")
	writeRoles(t, home, "fab", "roles:\n  review: {}\n  triage: { about: t }\n")
	o := opts{home: home}

	env, r := whoJSON(t, o, "triage")
	if !env.Result.Registered {
		t.Error("triage must resolve as registered")
	}
	for _, want := range []string{"bad.yaml", `roles.d/fab.yaml: "review" is a shipped role; ignored`} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("stderr lacks %q: %q", want, r.stderr)
		}
	}
	if len(env.Warnings) != 2 {
		t.Errorf("warnings = %v", env.Warnings)
	}
	// role ls reports the same warnings and still lists what is valid.
	ls, lr := roleOK(t, o, "ls")
	if len(ls.Warnings) != 2 || !strings.Contains(lr.stderr, "bad.yaml") {
		t.Errorf("role ls warnings = %v, stderr %q", ls.Warnings, lr.stderr)
	}
}

func TestRole_PreexistingOrchestratorRegistration(t *testing.T) {
	home := t.TempDir()
	writeRoles(t, home, "fab", "roles:\n  orchestrator: { about: legacy }\n  triage: {}\n")
	o := opts{home: home}
	const warn = `roles.d/fab.yaml: "orchestrator" is a shipped role; ignored`
	env, r := whoJSON(t, o, "orchestrator", "--preset", "claude-codex-kimi")
	if !env.Result.Registered || picked(env) != (pick{"claude", "sonnet", "medium"}) ||
		!reflect.DeepEqual(env.Warnings, []string{warn}) || !strings.Contains(r.stderr, warn) {
		t.Errorf("lookup: stdout %q, stderr %q", r.stdout, r.stderr)
	}
	list := roleList(t, o)
	if want := append(append([]string{}, shippedRoleNames...), "triage"); !reflect.DeepEqual(roleNames(list), want) {
		t.Fatalf("role names = %v, want %v", roleNames(list), want)
	}
	if want := (roleEntry{"orchestrator", "shipped", []string{"gig"}, "who coordinates the work"}); !reflect.DeepEqual(list[1], want) {
		t.Errorf("role entry = %+v, want %+v", list[1], want)
	}
}

// R1: a file whose name is not a valid tool name is skipped.
func TestRole_InvalidToolFileNameIsSkipped(t *testing.T) {
	home := t.TempDir()
	writeRoles(t, home, "bad tool", "roles:\n  triage: {}\n")
	_, r := whoJSON(t, opts{home: home}, "triage")
	if !strings.Contains(r.stderr, "bad tool") || !strings.Contains(r.stderr, `role "triage" is not registered`) {
		t.Errorf("stderr = %q", r.stderr)
	}
}

// A bare `gig role` prints help; so does `gig role --help` with the usual sections.
func TestRole_BareCommandPrintsHelp(t *testing.T) {
	r := run(t, "role")
	if r.exit != 0 || !strings.Contains(r.stdout, "ls") || !strings.Contains(r.stdout, "add") || !strings.Contains(r.stdout, "rm") {
		t.Errorf("exit %d, stdout %q", r.exit, r.stdout)
	}
	if !strings.Contains(strings.Join(strings.Fields(r.stdout), " "), "gig ships five roles (session, orchestrator, worker, review, fast)") {
		t.Errorf("role help lacks the shipped roster:\n%s", r.stdout)
	}
	root := run(t, "--help")
	if root.exit != 0 || !strings.Contains(root.stdout, "tools (fab, hexokit)") {
		t.Errorf("root help: exit %d, stdout %q", root.exit, root.stdout)
	}
	for _, sub := range []string{"ls", "add", "rm"} {
		h := run(t, "role", sub, "--help")
		if h.exit != 0 || !strings.Contains(h.stdout, "Examples:") || !strings.Contains(h.stdout, "--json") {
			t.Errorf("role %s --help: exit %d\n%s", sub, h.exit, h.stdout)
		}
		if sub == "add" && !strings.Contains(h.stdout, `gig role add hydrate --by fab --about "writes the docs after a change" --json`) {
			t.Errorf("role add help lacks the registration example:\n%s", h.stdout)
		}
	}
}

// No $HOME is an operational error, as for the other commands.
func TestRole_NoHome(t *testing.T) {
	r := runEnv(t, opts{noHome: true}, "role", "ls")
	if r.exit != 1 || !strings.Contains(r.stderr, "$HOME") {
		t.Errorf("exit %d, stderr %q", r.exit, r.stderr)
	}
}

// R5, R6: add and rm refuse a roles.d file the reader had to skip parts of,
// rather than rewriting it without them: exit 1, file unchanged.
func TestRole_AddRmRefuseAFileWithSkippedContent(t *testing.T) {
	home := t.TempDir()
	path := writeRoles(t, home, "fab", "roles:\n  review: {}\n  triage: {}\n")
	before := readFile(t, path)
	for _, args := range [][]string{
		{"role", "rm", "triage", "--by", "fab"},
		{"role", "add", "plan", "--by", "fab"},
	} {
		r := runEnv(t, opts{home: home}, args...)
		if r.exit != 1 || r.stdout != "" || !strings.Contains(r.stderr, "cannot update "+path) {
			t.Errorf("gig %v: exit %d, stdout %q, stderr %q", args, r.exit, r.stdout, r.stderr)
		}
		if readFile(t, path) != before {
			t.Errorf("gig %v changed the file", args)
		}
	}
}
